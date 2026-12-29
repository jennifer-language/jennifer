// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo || tinygo_devtools

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/preproc"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/stdlib"
	"jennifer-lang.dev/jennifer/internal/types"
)

// Exit codes, mirroring gofmt -l / shellcheck: 0 clean, 1 findings at or
// above the severity floor, 2 the linter invocation itself failed (bad flags,
// unreadable file, bad `--checks` / config). A lex / preprocess / parse error in
// the *target* is not a failure - it is rendered as a source-error finding (L001
// / L002 / L003) in the chosen format, so it exits 1, not 2.
const (
	lintExitClean   = 0
	lintExitFinding = 1
	lintExitFailure = 2
)

// runLint implements `jennifer lint [--checks=IDS] [--format=FMT] <file.j>`.
// It reports patterns that are compile-legal but suspect; see internal/lint
// and docs/technical/cli_lint.md for the check catalog.
func runLint(args []string) int {
	opts, ok := parseLintArgs(args)
	if !ok {
		return lintExitFailure
	}
	if opts.showHelp {
		lintUsage(stdout)
		return lintExitClean
	}
	// A module dir that is not there would silently turn off every check
	// into imported modules; refuse it as `run` does.
	if err := module.ResolveSysmoddir(opts.sysmoddir, os.Getenv).Validate(os.Stat); err != nil {
		fmt.Fprintf(os.Stderr, "jennifer lint: %v\n", err)
		return lintExitFailure
	}
	// Compute findings per file, then emit. `--format=json` aggregates every
	// file's findings into ONE array - a stream of per-file `[...]` documents
	// is not valid JSON - while human and github stream per file (line-oriented
	// formats where per-file output concatenates cleanly). The worst outcome
	// wins (failure > finding > clean).
	worst := lintExitClean
	var jsonAll []lint.Diagnostic
	longLines := map[string]bool{}
	for _, path := range opts.paths {
		diags, src, absPath, failed := lintComputeDiags(path, opts)
		if failed {
			if lintExitFailure > worst {
				worst = lintExitFailure
			}
			continue
		}
		diags = dropRepeatedLongLines(diags, longLines)
		if opts.format == "json" {
			jsonAll = append(jsonAll, diags...)
		} else {
			renderDiagnostics(diags, opts.format, src, absPath)
		}
		for _, d := range diags {
			if d.Severity >= lint.SeverityFloor && lintExitFinding > worst {
				worst = lintExitFinding
			}
		}
	}
	if opts.format == "json" {
		renderJSON(jsonAll)
	}
	return worst
}

// dropRepeatedLongLines removes an L203 finding already reported in this run:
// a file included by several linted files, or linted itself and included too,
// has its long lines reported once. reported collects the file:line keys.
func dropRepeatedLongLines(diags []lint.Diagnostic, reported map[string]bool) []lint.Diagnostic {
	kept := diags[:0]
	for _, d := range diags {
		if d.ID == "L203" {
			k := fmt.Sprintf("%s:%d", d.File, d.Line)
			if reported[k] {
				continue
			}
			reported[k] = true
		}
		kept = append(kept, d)
	}
	return kept
}

// lintComputeDiags lexes / preprocesses / parses / checks one path and returns
// its findings, source, and file tag, plus failed=true for an invocation
// failure (IO, bad extension, or bad --checks / .jennifer-lint) that has
// already been reported to stderr. Rendering is the caller's job so it can
// aggregate JSON across files. Selection is resolved per file so a
// `.jennifer-lint` alongside each file applies.
func lintComputeDiags(path string, opts lintOptions) (diags []lint.Diagnostic, src, absPath string, failed bool) {
	src, _, absPath, baseDir, loaded := loadProgramSource(path)
	if !loaded {
		return nil, src, absPath, true // IO / bad extension: an invocation failure
	}
	run := lintText(src, absPath, baseDir, opts)
	if run.err != nil {
		// A bad --checks / .jennifer-lint is an invocation problem with no
		// source position, so it stays a stderr exit-2 failure.
		fmt.Fprintf(os.Stderr, "jennifer lint: %s\n", run.err.Error())
		return nil, src, absPath, true
	}
	if run.checked && isIncludeFragment(absPath) {
		fmt.Fprintf(os.Stderr, "jennifer lint: note: %s is an include fragment; names it takes from the file that includes it are not checked (L107 / L108 / L112 / L121) - lint that file\n", path)
	}
	return run.diags, src, absPath, false
}

// lintRun is what lintText found in one source.
type lintRun struct {
	diags []lint.Diagnostic
	// raw is the file's own token stream, trivia kept; lexErrs its lex errors.
	raw     []lexer.Token
	lexErrs []*lexer.LexError
	// prog is the parsed program (includes expanded, a test overlay's module
	// spliced in front), partial when the parse recovered from errors; nil
	// when the preprocessor failed. checked is set when it parsed and
	// resolved and the checks ran with cfg.
	prog *parser.Program
	// unit is the token stream prog was parsed from.
	unit    []lexer.Token
	checked bool
	cfg     lint.Config
	// err is an invocation failure: a bad --checks or `.jennifer-lint`.
	err error
}

// lintText checks src as the file absPath (in baseDir): `jennifer lint` and
// the language server (lsp.go) share it.
func lintText(src, absPath, baseDir string, opts lintOptions) lintRun {
	var run lintRun
	// Lex / preprocess / parse errors are format-honest source findings (L0nn),
	// not stderr bail-outs, so a --format=json pipeline always gets valid output
	// that says why the file couldn't be checked. Keep the raw token stream
	// (trivia intact) for the suppression pass; preproc.Process compacts trivia
	// out of its input in place, so hand it a copy.
	//
	// Lexing and parsing recover from errors, so a broken file reports every
	// lex error (L001) and parse error (L002) it has, not just the first; a
	// preprocess error (L003) still stops the file.
	rawTokens, lexErrs := lexer.TokenizeRecover(src, absPath)
	run.raw, run.lexErrs = rawTokens, lexErrs
	procInput := make([]lexer.Token, len(rawTokens))
	copy(procInput, rawTokens)
	tokens, err := preproc.Process(procInput, baseDir, absPath)
	if err != nil {
		diags := lexErrorDiags(lexErrs, absPath)
		run.diags = append(diags, sourceErrorDiag("L003", err, absPath))
		return run
	}
	// White-box module overlay: linting `MODULE_test.j` splices the sibling
	// `MODULE.j` in front of the test file - exactly as `jennifer test` does - so
	// scope analysis sees the module's private consts / structs / enums / methods.
	// Without it the resolver reports false positives that `test` never hits (e.g. a
	// `when Variant(bind)` binder over a module-private enum goes unrecognised,
	// leaving the bound name "undefined"). Findings anchored to a base-module file
	// are dropped afterwards: those are reported when the module is linted directly.
	baseFiles := map[string]bool{}
	if base := overlayBaseFor(absPath); base != "" {
		if baseToks, ok := tokenizeForSplice(base); ok {
			for _, t := range baseToks {
				if t.File != "" {
					baseFiles[t.File] = true
				}
			}
			tokens = spliceTokens(baseToks, tokens)
		}
	}
	prog, parseErrs := parser.ParseAllTokens(tokens, lexErrs...)
	run.prog, run.unit = prog, tokens
	if len(parseErrs) > 0 {
		run.diags = parseErrorDiags(parseErrs, absPath)
		return run
	}
	// Scope analysis is where undefined names, shadowing and enum-match
	// checking (variant names, duplicate coverage, exhaustiveness) live. Without
	// it `lint` passed clean on a file `run` refuses to load - the opposite of
	// what a pre-commit check is for. Cross-module enum matches still need the
	// modules loaded, so those are reported by `run` / `test`, not here.
	// A parameter named like a global is left to L302, which reports them all.
	if err := parser.ResolveForLint(prog); err != nil {
		run.diags = []lint.Diagnostic{sourceErrorDiag("L002", err, absPath)}
		return run
	}

	// A finding can anchor to an `include`d file (its path rides on the spliced
	// tokens), but `# lint-disable` directives live in comments the preprocessor
	// strips. Re-lex each distinct included file with trivia intact and append
	// its raw tokens, so a directive in an include can suppress its own findings.
	// The same texts feed L203, which checks an include's lines as well; the
	// spliced base module of an overlay is left out, as its findings are.
	suppressTokens := rawTokens
	included := map[string]string{}
	seenFile := map[string]bool{absPath: true}
	for _, t := range tokens {
		if t.File == "" || seenFile[t.File] {
			continue
		}
		seenFile[t.File] = true
		incSrc, rerr := lintReadFile(t.File)
		if rerr != nil {
			continue
		}
		incToks, lerr := lexer.TokenizeWithFile(string(incSrc), t.File)
		if lerr != nil {
			continue
		}
		suppressTokens = append(suppressTokens, incToks...)
		if !baseFiles[t.File] {
			included[t.File] = string(incSrc)
		}
	}

	dotfile, hasDotfile := findDotfile(baseDir)
	enabled, err := lint.ResolveSelection(opts.checks, opts.hasChecks, dotfile, hasDotfile)
	if err != nil {
		run.err = err
		return run
	}

	if isIncludeFragment(absPath) {
		enabled = withoutFragmentChecks(enabled)
	}

	cfg := lint.DefaultConfig()
	cfg.Modules, cfg.Bundled = lintModules(prog, baseDir, opts)
	cfg.DeprecatedExports = lint.ModuleDeprecations(cfg.Modules, lintReadFile)
	cfg.LibStructs, cfg.LibConsts, cfg.Libraries = lintLibSurface()
	cfg.UnitTypes = includerTypes(absPath)
	cfg.Included = included
	diags := lint.Check(prog, suppressTokens, src, absPath, enabled, cfg)
	if len(baseFiles) > 0 {
		// Drop findings that landed in the spliced base module (or its includes);
		// they belong to `lint MODULE.j`, not to linting the overlay.
		kept := diags[:0]
		for _, d := range diags {
			if !baseFiles[d.File] {
				kept = append(kept, d)
			}
		}
		diags = kept
	}
	run.diags, run.checked, run.cfg = diags, true, cfg
	return run
}

// includeDirectiveRE matches an `include "path";` directive.
var includeDirectiveRE = regexp.MustCompile(`(?m)^\s*include\s+"([^"]+)"\s*;`)

// lintFileCache, when set, keeps the files lintText reads besides its own
// source (included files for their `# lint-disable` directives, imported
// modules for their docblocks), for the language server.
var lintFileCache map[string][]byte

// lintReadFile is readSourceBeside through lintFileCache.
func lintReadFile(path string) ([]byte, error) {
	if lintFileCache == nil {
		return readSourceBeside(path)
	}
	if b, ok := lintFileCache[path]; ok {
		return b, nil
	}
	b, err := readSourceBeside(path)
	if err == nil {
		lintFileCache[path] = b
	}
	return b, err
}

// lintIncluderCache, when set, keeps includerTypes' answer per file: the
// language server checks a file on every change, and the search reads every
// `.j` file around it.
var lintIncluderCache map[string][]string

// includerTypes returns the struct and enum names of the unit a file belongs
// to when it is only included (see findIncluder). Linted alone, such a file
// names the unit's types bare, and L121 resolves them through these (M31.15).
// nil when no such file includes it, or its unit does not parse.
func includerTypes(absPath string) []string {
	if lintIncluderCache != nil {
		if names, ok := lintIncluderCache[absPath]; ok {
			return names
		}
		names := includerTypesUncached(absPath)
		lintIncluderCache[absPath] = names
		return names
	}
	return includerTypesUncached(absPath)
}

func includerTypesUncached(absPath string) []string {
	prog, _ := includerProgram(absPath)
	if prog == nil {
		return nil
	}
	var names []string
	for _, sd := range prog.Structs {
		names = append(names, sd.Name)
	}
	for _, ed := range prog.Enums {
		names = append(names, ed.Name)
	}
	return names
}

// findIncluder returns the file that `include`s absPath: a `.j` file in its
// own directory or up to levels directories above (a deck's `src/<deck>.j`
// over `src/topics/`), and that file's directory; "" when there is none.
func findIncluder(absPath string, levels int) (includer, dir string) {
	eachIncluder(absPath, levels, func(cand, d string) bool {
		includer, dir = cand, d
		return false
	})
	return includer, dir
}

// eachIncluder calls visit with every file findIncluder would accept, and its
// directory, nearest directory first, until visit returns false.
func eachIncluder(absPath string, levels int, visit func(cand, dir string) bool) {
	d := filepath.Dir(absPath)
	for i := 0; i <= levels; i, d = i+1, filepath.Dir(d) {
		cands, _ := filepath.Glob(filepath.Join(d, "*.j"))
		for _, cand := range cands {
			if cand == absPath {
				continue
			}
			if slices.Contains(includeTargets(cand), absPath) && !visit(cand, d) {
				return
			}
		}
	}
}

// fileIncludes is what includeTargets read from one file, good while the file
// keeps its size and modification time.
type fileIncludes struct {
	size    int64
	mtime   time.Time
	targets []string
}

// includeTargetCache keeps includeTargets' answers for the process: each file
// linted or fixed looks at every `.j` file around it.
var includeTargetCache = map[string]fileIncludes{}

// includeTargets returns the paths the file at path `include`s, none when it
// cannot be read.
func includeTargets(path string) []string {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if c, ok := includeTargetCache[path]; ok && c.size == info.Size() && c.mtime.Equal(info.ModTime()) {
		return c.targets
	}
	src, err := readSourceBeside(path)
	if err != nil {
		return nil
	}
	c := fileIncludes{size: info.Size(), mtime: info.ModTime()}
	for _, m := range includeDirectiveRE.FindAllStringSubmatch(string(src), -1) {
		c.targets = append(c.targets, filepath.Clean(filepath.Join(filepath.Dir(path), m[1])))
	}
	includeTargetCache[path] = c
	return c.targets
}

// includerProgram parses the unit that includes absPath (see findIncluder)
// and returns it with its directory; nil when no file includes it or the
// unit does not parse.
func includerProgram(absPath string) (*parser.Program, string) {
	cand, d := findIncluder(absPath, 1)
	if cand == "" {
		return nil, ""
	}
	src, err := readSourceBeside(cand)
	if err != nil {
		return nil, ""
	}
	toks, err := lexer.TokenizeWithFile(string(src), cand)
	if err != nil {
		return nil, ""
	}
	toks, err = preproc.Process(toks, d, cand)
	if err != nil {
		return nil, ""
	}
	prog, err := parser.ParseTokens(toks)
	if err != nil {
		return nil, ""
	}
	return prog, d
}

// isIncludeFragment reports whether path names an include fragment: a part of a
// multi-file module (`NAME.inc.j`) that is only `include`d, never run or
// imported on its own, so it may call methods and read constants and
// namespaces that the including file defines.
func isIncludeFragment(path string) bool {
	return strings.HasSuffix(filepath.Base(path), ".inc.j")
}

// withoutFragmentChecks returns the selection minus the checks that resolve
// names a fragment takes from its including file (an undefined call, an
// undefined bare name, an undeclared namespace). Linted alone those would flag
// every borrowed name; linting the including file covers them, since the
// fragment is spliced into it.
func withoutFragmentChecks(enabled map[string]bool) map[string]bool {
	out := make(map[string]bool, len(enabled))
	for id, on := range enabled {
		out[id] = on
	}
	for _, id := range []string{"L107", "L108", "L112", "L121"} {
		delete(out, id)
	}
	return out
}

var (
	libSurfaceOnce    sync.Once
	libSurfaceStructs map[string]*parser.StructDef
	libSurfaceConsts  map[string]types.Type
	libSurfaceLibs    []string
)

// lintLibSurface returns the standard library's registered struct types and
// constant types (keyed "lib.Name") and the library names, read once from an
// interpreter with every library installed, so lint types a library struct's
// fields and a library constant exactly as registered and checks each `use`.
func lintLibSurface() (map[string]*parser.StructDef, map[string]types.Type, []string) {
	libSurfaceOnce.Do(func() {
		in := interpreter.New()
		stdlib.InstallAll(in)
		libSurfaceLibs = in.KnownLibraries()
		libSurfaceStructs = map[string]*parser.StructDef{}
		for k, def := range in.NSStructs {
			libSurfaceStructs[k.NS+"."+k.Name] = def
		}
		libSurfaceConsts = map[string]types.Type{}
		for k, v := range in.NSConstants {
			if t, ok := constType(v); ok {
				libSurfaceConsts[k.NS+"."+k.Name] = t
			}
		}
	})
	return libSurfaceStructs, libSurfaceConsts, libSurfaceLibs
}

// constType returns the static type of a library constant's value: a scalar's
// kind, a struct's identity, a collection with its recorded element type (open
// when none is recorded). ok=false for any other kind.
func constType(v runtime.Value) (types.Type, bool) {
	switch v.Kind {
	case runtime.KindInt:
		return types.Type{Kind: types.TypeInt}, true
	case runtime.KindFloat:
		return types.Type{Kind: types.TypeFloat}, true
	case runtime.KindString:
		return types.Type{Kind: types.TypeString}, true
	case runtime.KindBool:
		return types.Type{Kind: types.TypeBool}, true
	case runtime.KindBytes:
		return types.Type{Kind: types.TypeBytes}, true
	case runtime.KindStruct, runtime.KindObject:
		if v.StructNS() == "" || v.ModPath() != "" {
			return types.Type{}, false
		}
		return types.Type{Kind: types.TypeStruct, StructNS: v.StructNS(), StructName: v.StructName()}, true
	case runtime.KindList:
		return types.Type{Kind: types.TypeList, Element: v.ElemTyp()}, true
	case runtime.KindMap:
		if v.KeyTyp() == nil || v.ValTyp() == nil {
			return types.Type{Kind: types.TypeMap}, true
		}
		return types.Type{Kind: types.TypeMap, KeyType: v.KeyTyp(), ValType: v.ValTyp()}, true
	}
	return types.Type{}, false
}

// lintModuleCache, when set, keeps the modules lintModules parsed by path
// across files: `jennifer fix` analyzes each file several times.
var lintModuleCache map[string]*parser.Program

// lintModules resolves and parses each `import`ed module the way `run` would
// (relative to the program's directory, then the system module dir and any -I
// dirs, `@` decks under the vendor root), keyed by the prefix the import binds,
// so L109 / L110 / L111 / L113 / L114 can check calls and literals into it. An import that does not
// resolve or parse is left out: `run` reports that, and lint stays quiet about
// what it cannot see. The second map marks the prefixes of modules that live
// in the system module dir (see lint.Config.Bundled).
func lintModules(prog *parser.Program, baseDir string, opts lintOptions) (map[string]*parser.Program, map[string]bool) {
	if len(prog.ModuleImports) == 0 {
		return nil, nil
	}
	sm := module.ResolveSysmoddir(opts.sysmoddir, os.Getenv)
	search := append([]string{sm.Dir}, opts.includes...)
	vendorRoot := module.FindVendorRoot(opts.vendor, baseDir)
	mods := map[string]*parser.Program{}
	bundled := map[string]bool{}
	// One program per resolved file: a module imported under two prefixes (a
	// `_test.j` overlay and the module it tests, say) has one set of types.
	byPath := map[string]*parser.Program{}
	for _, mi := range prog.ModuleImports {
		path, err := module.Resolve(mi.Path, baseDir, search, vendorRoot)
		if err != nil {
			continue
		}
		mp := byPath[path]
		if mp == nil && lintModuleCache != nil {
			mp = lintModuleCache[path]
		}
		if mp == nil {
			mp, err = loadModuleProgramWith(path, false)
			if err != nil {
				continue
			}
			if lintModuleCache != nil {
				lintModuleCache[path] = mp
			}
		}
		byPath[path] = mp
		alias := mi.AsName
		if alias == "" {
			alias = strings.TrimSuffix(filepath.Base(mi.Path), ".j")
		}
		mods[alias] = mp
		bundled[alias] = module.InDir(path, sm.Dir)
	}
	return mods, bundled
}

// sourceErrorDiag turns a positioned lex / preprocess / parse error into an
// L0nn source finding (severity error) so it flows through the same rendering
// and aggregation as any other finding.
func sourceErrorDiag(id string, err error, absPath string) lint.Diagnostic {
	file, line, col := absPath, 0, 0
	if p, ok := err.(interface{ Position() (string, int, int) }); ok {
		if f, l, c := p.Position(); f != "" {
			file, line, col = f, l, c
		} else {
			line, col = l, c
		}
	}
	return lint.SourceErrorDiagnostic(id, file, line, col, stripPositionPrefix(err.Error(), file, line, col))
}

// lexErrorDiags turns the recovering lexer's errors into L001 findings.
func lexErrorDiags(errs []*lexer.LexError, absPath string) []lint.Diagnostic {
	var diags []lint.Diagnostic
	for _, e := range errs {
		diags = append(diags, sourceErrorDiag("L001", e, absPath))
	}
	return diags
}

// parseErrorDiags turns a recovering parse's errors into findings in source
// order (by file in order of appearance, then position): L001 for a lex error,
// L002 for a parse error. The "too many errors" that ends a capped list stays
// last.
func parseErrorDiags(errs []*parser.ParseError, absPath string) []lint.Diagnostic {
	n := len(errs)
	if n > parser.MaxErrors {
		n = parser.MaxErrors
	}
	head := append([]*parser.ParseError(nil), errs[:n]...)
	fileOrder := map[string]int{}
	for _, e := range head {
		if _, ok := fileOrder[e.File]; !ok {
			fileOrder[e.File] = len(fileOrder)
		}
	}
	sort.SliceStable(head, func(i, j int) bool {
		a, b := head[i], head[j]
		if a.File != b.File {
			return fileOrder[a.File] < fileOrder[b.File]
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
	var diags []lint.Diagnostic
	for _, e := range append(head, errs[n:]...) {
		id := "L002"
		if e.Lex {
			id = "L001"
		}
		diags = append(diags, sourceErrorDiag(id, e, absPath))
	}
	return diags
}

// stripPositionPrefix drops the leading "FILE:LINE:COL: " that lexer / parser /
// preproc errors embed, leaving just the message (the position is carried in
// the finding's own fields).
func stripPositionPrefix(msg, file string, line, col int) string {
	marker := fmt.Sprintf("%s:%d:%d: ", file, line, col)
	if i := strings.Index(msg, marker); i >= 0 {
		return msg[i+len(marker):]
	}
	return msg
}

// lintOptions is the parsed command line.
type lintOptions struct {
	paths     []string
	checks    string
	hasChecks bool
	format    string
	showHelp  bool
	// Module resolution for `import`s, as `run` takes it: the system module dir
	// (--sysmoddir), extra search dirs (-I), and the vendor root (--vendor).
	sysmoddir string
	includes  []string
	vendor    string
}

// parseLintArgs parses the lint subcommand's flags. Supported:
// --checks=IDS, --format=human|json|github, the module-resolution flags
// --sysmoddir / -I / --vendor (as `run`), -h/--help, and one or more positional
// file paths. Errors print to stderr and return ok=false.
func parseLintArgs(args []string) (lintOptions, bool) {
	opts := lintOptions{format: "human"}
	var positionals []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		// The directory flags, `--flag=DIR` or `--flag DIR`.
		if flag := dirFlagName(a); flag != "" {
			dir, err := dirFlag(args, &i, flag)
			if err != nil {
				fmt.Fprintf(os.Stderr, "jennifer lint: %v\n", err)
				return opts, false
			}
			switch flag {
			case "--sysmoddir":
				opts.sysmoddir = dir
			case "--vendor":
				opts.vendor = dir
			default:
				opts.includes = append(opts.includes, dir)
			}
			continue
		}
		switch {
		case a == "-h" || a == "--help":
			opts.showHelp = true
			return opts, true
		case strings.HasPrefix(a, "--checks="):
			// One --checks, naming at least one ID: an empty spec or a second
			// flag silently ran every check, or only the last list.
			spec := strings.TrimPrefix(a, "--checks=")
			if opts.hasChecks {
				fmt.Fprintln(os.Stderr, "jennifer lint: --checks given twice; list every ID in one --checks")
				return opts, false
			}
			if strings.Trim(spec, ", ") == "" {
				fmt.Fprintln(os.Stderr, "jennifer lint: --checks needs at least one ID")
				return opts, false
			}
			opts.checks = spec
			opts.hasChecks = true
		case strings.HasPrefix(a, "--format="):
			opts.format = strings.TrimPrefix(a, "--format=")
		case a == "-":
			// The stdin convention, same as `run -`; a positional, not a flag.
			positionals = append(positionals, a)
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(os.Stderr, "jennifer lint: unknown flag %q\n", a)
			lintUsage(os.Stderr)
			return opts, false
		default:
			positionals = append(positionals, a)
		}
	}
	switch opts.format {
	case "human", "json", "github":
	default:
		fmt.Fprintf(os.Stderr, "jennifer lint: unknown --format %q (want human, json, or github)\n", opts.format)
		return opts, false
	}
	if len(positionals) < 1 {
		fmt.Fprintln(os.Stderr, "jennifer lint: expected at least one source file")
		lintUsage(os.Stderr)
		return opts, false
	}
	opts.paths = positionals
	return opts, true
}

// findDotfile searches startDir and its ancestors for a `.jennifer-lint`
// project config, returning the first found.
func findDotfile(startDir string) (string, bool) {
	dir := startDir
	for {
		if b, err := readSourceBeside(filepath.Join(dir, ".jennifer-lint")); err == nil {
			return string(b), true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// renderDiagnostics writes findings in the requested format to stdout.
func renderDiagnostics(diags []lint.Diagnostic, format, mainSrc, mainFile string) {
	switch format {
	case "json":
		renderJSON(diags)
	case "github":
		renderGitHub(diags)
	default:
		renderHuman(diags, mainSrc, mainFile)
	}
}

// renderHuman prints positioned diagnostics with source-context carets,
// matching the parse/runtime error rendering.
func renderHuman(diags []lint.Diagnostic, mainSrc, mainFile string) {
	for _, d := range diags {
		fmt.Fprintf(stdout, "%s:%d:%d: %s: %s [%s]\n",
			d.File, d.Line, d.Col, d.Severity, d.Message, d.ID)
		printErrorContextTo(stdout, mainSrc, mainFile, &lint.PositionError{
			File: d.File, Line: d.Line, Col: d.Col,
		})
	}
}

// renderJSON prints the findings as a single JSON array (valid JSON, so
// `jennifer lint --format=json | jq` works directly) for editor and CI
// integration. Empty output is `[]`.
func renderJSON(diags []lint.Diagnostic) {
	type finding struct {
		ID       string `json:"id"`
		File     string `json:"file"`
		Line     int    `json:"line"`
		Col      int    `json:"col"`
		Message  string `json:"message"`
		Severity string `json:"severity"`
	}
	out := make([]finding, 0, len(diags))
	for _, d := range diags {
		out = append(out, finding{d.ID, d.File, d.Line, d.Col, d.Message, d.Severity.String()})
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return
	}
	stdout.Write(b)
	stdout.Write([]byte("\n"))
}

// renderGitHub prints GitHub Actions workflow-command annotations. Property
// values (file) and the message data are escaped per the workflow-command
// spec so paths or messages containing special characters can't produce a
// malformed annotation.
func renderGitHub(diags []lint.Diagnostic) {
	for _, d := range diags {
		level := "warning"
		switch d.Severity {
		case lint.SeverityInfo:
			level = "notice"
		case lint.SeverityError:
			level = "error"
		}
		// The file/line/col properties drive GitHub's inline code annotation, but the
		// raw workflow log shows only the message - so repeat the position in the
		// message text, making a plain log line self-identifying when many files lint.
		msg := fmt.Sprintf("%s:%d:%d: [%s] %s", d.File, d.Line, d.Col, d.ID, d.Message)
		fmt.Fprintf(stdout, "::%s file=%s,line=%d,col=%d::%s\n",
			level, ghProp(d.File), d.Line, d.Col, ghData(msg))
	}
}

// ghData escapes the message portion of a workflow command (%, CR, LF).
func ghData(s string) string {
	s = strings.ReplaceAll(s, "%", "%25")
	s = strings.ReplaceAll(s, "\r", "%0D")
	s = strings.ReplaceAll(s, "\n", "%0A")
	return s
}

// ghProp escapes a workflow-command property value: everything ghData does,
// plus the property delimiters `:` and `,`. Order matters - `%` is escaped
// first (in ghData) so the escapes introduced here are not double-escaped.
func ghProp(s string) string {
	s = ghData(s)
	s = strings.ReplaceAll(s, ":", "%3A")
	s = strings.ReplaceAll(s, ",", "%2C")
	return s
}

// lintUsage prints the subcommand's help.
func lintUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: jennifer lint [--checks=IDS] [--format=human|json|github] [--sysmoddir DIR] [-I DIR]... [--vendor DIR] <file.j>...")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Report compile-legal but suspect patterns. Checks:")
	for _, c := range lint.Catalog() {
		fmt.Fprintf(w, "  %s  %-9s  %s\n", c.ID, c.Severity, c.Desc)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "--checks: comma-separated IDs to run, or !ID to exclude (one direction).")
	fmt.Fprintln(w, "A .jennifer-lint file at the tree root sets per-project defaults.")
	fmt.Fprintln(w, "Suppress inline with `# lint-disable: ID` or `# lint-disable-file: ID`.")
	fmt.Fprintln(w, "--sysmoddir / -I / --vendor resolve `import`s as `run` does, so calls and")
	fmt.Fprintln(w, "literals into a module are checked against its exported surface.")
}
