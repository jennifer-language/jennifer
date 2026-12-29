// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo || tinygo_devtools

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"jennifer-lang.dev/jennifer/internal/fix"
	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/preproc"
)

// Exit codes: 0 nothing left to do, 1 a rewrite is pending (the diff mode) or
// a site was left for review, 2 the command failed (bad flags, an unreadable
// file, a file that does not parse).
const (
	fixExitClean   = 0
	fixExitPending = 1
	fixExitFailure = 2
)

type fixOptions struct {
	write    bool
	showHelp bool
	paths    []string
	mods     lintOptions // the module-resolution flags, as lint takes them
}

// runFix implements `jennifer fix [-w] [--diff] <path>...` (M31.12): rewrite
// the uses of deprecated APIs with the rules of internal/fix, print the diff
// or write the files, and list what no rule could place.
func runFix(args []string) int {
	opts, ok := parseFixArgs(args)
	if !ok {
		return fixExitFailure
	}
	if opts.showHelp {
		fixUsage(stdout)
		return fixExitClean
	}
	if err := module.ResolveSysmoddir(opts.mods.sysmoddir, os.Getenv).Validate(os.Stat); err != nil {
		fmt.Fprintf(os.Stderr, "jennifer fix: %v\n", err)
		return fixExitFailure
	}
	files, err := fixFiles(opts.paths)
	if err != nil {
		fmt.Fprintf(os.Stderr, "jennifer fix: %v\n", err)
		return fixExitFailure
	}
	fx := &fixer{opts: opts, out: stdout, errw: os.Stderr}
	return fx.run(files)
}

// run fixes or reviews each file and returns the worst exit code.
func (fx *fixer) run(files []string) int {
	lintModuleCache = map[string]*parser.Program{}
	defer func() { lintModuleCache = nil }()
	worst := fixExitClean
	for _, f := range files {
		var code int
		if strings.HasSuffix(f, ".md") {
			code = fx.reviewMarkdown(f)
		} else {
			code = fx.fixFile(f)
		}
		if code > worst {
			worst = code
		}
	}
	return worst
}

// fixFiles expands the arguments: a file stands for itself, a directory for
// every `.j` and `.md` file and every script whose `#!` line runs jennifer
// under it, outside `vendor/` and hidden directories, in name order.
func fixFiles(paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			out = append(out, p)
			continue
		}
		var found []string
		err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if path != p && (name == "vendor" || strings.HasPrefix(name, ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(path, ".j") || strings.HasSuffix(path, ".md") ||
				(d.Type().IsRegular() && jenniferScript(path)) {
				found = append(found, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		sort.Strings(found)
		out = append(out, found...)
	}
	return out, nil
}

// jenniferScript reports whether path's first line is a `#!` line that runs
// jennifer (or jennifer-tiny), directly or through `env`. A file it cannot
// read is none.
func jenniferScript(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 256)
	n, _ := io.ReadFull(f, head)
	line, _, _ := strings.Cut(string(head[:n]), "\n")
	rest, ok := strings.CutPrefix(line, "#!")
	if !ok {
		return false
	}
	words := strings.Fields(rest)
	if len(words) > 0 && filepath.Base(words[0]) == "env" {
		words = words[1:]
		// env's own flags and assignments; `-S` may be joined to its string
		for len(words) > 0 {
			if cmd, ok := strings.CutPrefix(words[0], "-S"); ok && cmd != "" {
				words[0] = cmd
			} else if strings.HasPrefix(words[0], "-") || strings.Contains(words[0], "=") {
				words = words[1:]
			} else {
				break
			}
		}
	}
	if len(words) == 0 {
		return false
	}
	name := filepath.Base(words[0])
	return name == "jennifer" || name == "jennifer-tiny"
}

// fixer carries one run's options and output streams.
type fixer struct {
	opts      fixOptions
	out, errw io.Writer
	ns        *inheritedNames // ruleNamespaces, once loaded
}

func (fx *fixer) notef(format string, args ...any) {
	fmt.Fprintf(fx.errw, format+"\n", args...)
}

// fixFile rewrites one source file and reviews its docblock examples.
func (fx *fixer) fixFile(path string) int {
	if path == "-" {
		fx.notef("jennifer fix: reads files, not stdin")
		return fixExitFailure
	}
	src, _, absPath, baseDir, ok := loadProgramSource(path)
	if !ok {
		return fixExitFailure
	}
	floor, err := fixFloor(src, baseDir)
	if err != nil {
		fx.notef("%s: %v", path, err)
		return fixExitFailure
	}
	inh := fx.inherited(absPath)
	analyze := func(text string) ([]fix.Site, *fix.Env, error) {
		return fx.analyze(text, absPath, baseDir, inh, true)
	}
	res, err := fix.Rewrite(src, analyze, floor.Gate)
	if err != nil {
		fx.notef("%s: %v", path, err)
		return fixExitFailure
	}
	code := fixExitClean
	for _, n := range res.Notes {
		fx.notef("%s:%d:%d: %s: %s", path, n.Line, n.Col, n.Rule, n.Reason)
		code = fixExitPending
	}
	text, manifest, err := fixRaiseFloor(res.Text, floor, res.Applied)
	if err != nil {
		fx.notef("%s: %v", path, err)
		return fixExitFailure
	}
	if manifest != "" {
		fx.notef("%s: %s", path, manifest)
		code = fixExitPending
	}
	if c := fx.reviewDocExamples(path, absPath, baseDir, text, floor, inh); c > code {
		code = c
	}
	if text == src {
		return code
	}
	if !fx.opts.write {
		io.WriteString(fx.out, fix.UnifiedDiff("a/"+path, "b/"+path, src, text, 0))
		return fixExitPending
	}
	if err := writeFixed(path, src, text); err != nil {
		fx.notef("jennifer fix: writing %s: %v", path, err)
		return fixExitFailure
	}
	fx.notef("fixed %s (%d rewrites)", path, len(res.Applied))
	if fmtInPlace(path) != 0 {
		return fixExitFailure
	}
	return code
}

// fixRaiseFloor raises text's version pragma to the release the applied
// rules need, or inserts one, and names a deck manifest below it (never
// edited); `jennifer fix` and the language server's code actions share it.
func fixRaiseFloor(text string, floor fix.Floor, applied []*fix.Rule) (out, manifest string, err error) {
	if len(applied) == 0 {
		return text, "", nil
	}
	need := fix.Need(applied)
	if need == "" {
		return text, "", nil // the rules applied need no newer release
	}
	switch {
	case floor.PragmaLine == 0:
		text = fix.InsertPragma(text, need)
	case fix.Below(floor.Pragma, need):
		if text, err = fix.RaisePragma(text, floor.PragmaLine, need, floor.PragmaMax); err != nil {
			return "", "", err
		}
	}
	if floor.Manifest != "" && fix.Below(floor.Deck, need) {
		verb := "raise"
		if floor.Deck == "" {
			verb = "set"
		}
		manifest = fmt.Sprintf("the rewrite needs %s; %s engines.jennifer in %s to \">=%s\"", need, verb, floor.Manifest, need)
	}
	return text, manifest, nil
}

// writeFixed writes text over path, whose text was src, atomically, keeping its mode; a symlink
// rewrites its target.
func writeFixed(path, src, text string) error {
	target := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	mode := info.Mode().Perm()
	if mode&0o200 == 0 {
		return errors.New("the file is read-only")
	}
	if n := hardLinks(info); n > 1 {
		return fmt.Errorf("the file has %d hard links (the rename would detach them)", n)
	}
	return writeFileAtomic(target, src, text, mode)
}

// fixFloor is a file's floor: its version pragma and its deck's manifest.
func fixFloor(src, dir string) (fix.Floor, error) {
	floor, err := fix.ReadPragma(src)
	if err != nil {
		return floor, err
	}
	floor.Deck, floor.Manifest, err = fix.DeckFloor(dir)
	return floor, err
}

// inheritedNames are the `use`s and `import`s a file takes from elsewhere:
// an `include`d file from the unit that includes it, a snippet the
// namespaces the rules name.
type inheritedNames struct {
	imports []*parser.ImportStmt
	modules map[string]*parser.Program
	bundled map[string]bool
	modDecl []*parser.ModuleImportStmt
	// The unit's types: a topic file matches on an enum another one declares.
	structs []*parser.StructDef
	enums   []*parser.EnumDef
	globals []*parser.DefineStmt // and the top-level variables of its other files
}

// inherited returns the namespaces, types and top-level variables of the
// unit absPath belongs to without declaring them itself: the file that
// includes it (in its directory or up to two above; its top-level variables
// too), read with its own test overlay base when it is a `_test.j`
// (a topic's test file is included by the deck's test file), and for a test
// overlay of an included file, the unit of that file. nil when absPath is
// neither included nor an overlay of an included file.
func (fx *fixer) inherited(absPath string) *inheritedNames {
	var inh *inheritedNames
	for _, p := range []string{absPath, overlayBaseFor(absPath)} {
		if p == "" {
			continue
		}
		cand, dir := findIncluder(p, 2)
		if cand == "" {
			continue
		}
		prog := unitProgram(cand, dir)
		if prog == nil {
			continue
		}
		mods, bundled := lintModules(prog, dir, fx.opts.mods)
		one := &inheritedNames{imports: prog.Imports, modules: mods, bundled: bundled, modDecl: prog.ModuleImports,
			structs: prog.Structs, enums: prog.Enums}
		if p == absPath {
			// Only a file the unit includes shares its top-level variables:
			// a test overlay's module may be included by a program whose
			// globals the tests' locals would clash with.
			one.globals = topLevelDefines(prog)
		}
		if inh == nil {
			inh = one
			continue
		}
		inh = fx.mergeInherited(inh, one)
	}
	return inh
}

// unitProgram parses path with its includes, and a `_test.j` with its
// module spliced in front as `jennifer test` runs it; nil when it does not
// parse.
func unitProgram(path, dir string) *parser.Program {
	src, err := readSourceBeside(path)
	if err != nil {
		return nil
	}
	toks, err := lexer.TokenizeWithFile(string(src), path)
	if err != nil {
		return nil
	}
	if toks, err = preproc.Process(toks, dir, path); err != nil {
		return nil
	}
	if base := overlayBaseFor(path); base != "" {
		baseToks, err := fixSpliceBase(base)
		if err != nil {
			return nil
		}
		toks = spliceTokens(baseToks, toks)
	}
	prog, err := parser.ParseTokens(toks)
	if err != nil {
		return nil
	}
	return prog
}

// topLevelDefines are a program's top-level variable and constant
// declarations.
func topLevelDefines(prog *parser.Program) []*parser.DefineStmt {
	var out []*parser.DefineStmt
	for _, st := range prog.TopLevel {
		if d, ok := st.(*parser.DefineStmt); ok {
			out = append(out, d)
		}
	}
	return out
}

// ruleNamespaces are the libraries and bundled modules the rules name, the
// namespaces a snippet that declares none is read with (a docblock example
// or a Markdown block shows calls without their `use` / `import`).
func (fx *fixer) ruleNamespaces() *inheritedNames {
	if fx.ns != nil {
		return fx.ns
	}
	inh := &inheritedNames{}
	seen := map[string]bool{}
	prog := &parser.Program{}
	for _, r := range fix.Rules {
		switch {
		case r.Lib != "" && !seen[r.Lib]:
			seen[r.Lib] = true
			inh.imports = append(inh.imports, &parser.ImportStmt{Name: r.Lib})
		case r.Module != "" && !seen[r.Module]:
			seen[r.Module] = true
			prog.ModuleImports = append(prog.ModuleImports, &parser.ModuleImportStmt{Path: r.Module + ".j"})
		}
	}
	for _, lib := range []string{"net", "math"} {
		if !seen[lib] {
			seen[lib] = true
			inh.imports = append(inh.imports, &parser.ImportStmt{Name: lib})
		}
	}
	inh.modDecl = prog.ModuleImports
	sm := module.ResolveSysmoddir(fx.opts.mods.sysmoddir, os.Getenv)
	inh.modules, inh.bundled = lintModules(prog, sm.Dir, lintOptions{sysmoddir: fx.opts.mods.sysmoddir})
	fx.ns = inh
	return inh
}

// analyze parses text as the file absPath and returns the sites in it. With
// file set it is the file itself (its test overlay base spliced in front, its
// includes expanded); otherwise a snippet, parsed alone.
func (fx *fixer) analyze(text, absPath, baseDir string, inh *inheritedNames, file bool) ([]fix.Site, *fix.Env, error) {
	toks, lexErrs := lexer.TokenizeRecover(text, absPath)
	if len(lexErrs) > 0 {
		return nil, nil, lexErrs[0]
	}
	tokens, err := preproc.Process(append([]lexer.Token(nil), toks...), baseDir, absPath)
	if err != nil {
		return nil, nil, err
	}
	if file {
		if base := overlayBaseFor(absPath); base != "" {
			baseToks, err := fixSpliceBase(base)
			if err != nil {
				return nil, nil, err
			}
			tokens = spliceTokens(baseToks, tokens)
		}
	}
	prog, perrs := parser.ParseAllTokens(tokens)
	if len(perrs) > 0 {
		return nil, nil, perrs[0]
	}
	if inh != nil {
		inheritTypes(prog, inh)
	}
	// A snippet may use variables it never declares (`$s` of the text
	// around it); scope resolution is for whole files.
	if file {
		if err := parser.ResolveForLint(prog); err != nil {
			return nil, nil, err
		}
	}
	cfg := lint.DefaultConfig()
	cfg.Modules, cfg.Bundled = lintModules(prog, baseDir, fx.opts.mods)
	if inh != nil {
		bound := map[string]bool{}
		for _, im := range prog.Imports {
			bound[importPrefix(im)] = true
		}
		for p := range cfg.Modules {
			bound[p] = true
		}
		for _, mi := range prog.ModuleImports {
			if p, ok := modulePrefix(mi); ok {
				bound[p] = true
			}
		}
		for _, im := range inh.imports {
			if p := importPrefix(im); !bound[p] {
				bound[p] = true
				prog.Imports = append(prog.Imports, im)
			}
		}
		for _, mi := range inh.modDecl {
			p, ok := modulePrefix(mi)
			if !ok || bound[p] || inh.modules[p] == nil {
				continue
			}
			bound[p] = true
			prog.ModuleImports = append(prog.ModuleImports, mi)
			if cfg.Modules == nil {
				cfg.Modules, cfg.Bundled = map[string]*parser.Program{}, map[string]bool{}
			}
			cfg.Modules[p], cfg.Bundled[p] = inh.modules[p], inh.bundled[p]
		}
	}
	cfg.LibStructs, cfg.LibConsts, cfg.Libraries = lintLibSurface()
	var sites []fix.Site
	for _, s := range lint.FixSites(prog, cfg) {
		if s.Node().Filename() == absPath {
			sites = append(sites, s)
		}
	}
	return sites, fixEnv(prog), nil
}

// inheritTypes adds the unit's struct and enum declarations and top-level
// variables that prog does not make itself, so the resolver knows an enum's
// variants in a `match` and a variable another file of the unit declares.
func inheritTypes(prog *parser.Program, inh *inheritedNames) {
	have := map[string]bool{}
	for _, sd := range prog.Structs {
		have[sd.Name] = true
	}
	for _, ed := range prog.Enums {
		have[ed.Name] = true
	}
	for _, sd := range inh.structs {
		if !have[sd.Name] {
			have[sd.Name] = true
			prog.Structs = append(prog.Structs, sd)
		}
	}
	for _, ed := range inh.enums {
		if !have[ed.Name] {
			have[ed.Name] = true
			prog.Enums = append(prog.Enums, ed)
		}
	}
	// The statements take the unit's order, so an initializer reads only
	// what is declared above it: the file's own statements (and those of
	// what it splices in) go, file by file, where the unit has that file;
	// the unit's other variables in between. A file the unit does not have
	// goes last.
	defined := map[string]bool{}
	groups := map[string][]parser.Stmt{}
	var order []string
	for _, st := range prog.TopLevel {
		f := st.Filename()
		if _, ok := groups[f]; !ok {
			order = append(order, f)
		}
		groups[f] = append(groups[f], st)
		if d, ok := st.(*parser.DefineStmt); ok {
			defined[d.VarName] = true
		}
	}
	var out []parser.Stmt
	placed := map[string]bool{}
	for _, d := range inh.globals {
		f := d.Filename()
		if _, own := groups[f]; own {
			if !placed[f] {
				placed[f] = true
				out = append(out, groups[f]...)
			}
			continue
		}
		if !defined[d.VarName] {
			defined[d.VarName] = true
			out = append(out, d)
		}
	}
	for _, f := range order {
		if !placed[f] {
			out = append(out, groups[f]...)
		}
	}
	prog.TopLevel = out
}

// importPrefix is the namespace a `use` binds.
func importPrefix(im *parser.ImportStmt) string {
	if im.AsName != "" {
		return im.AsName
	}
	return im.Name
}

// modulePrefix is the namespace an `import` binds: its alias, or its file
// stem.
func modulePrefix(mi *parser.ModuleImportStmt) (string, bool) {
	if mi.AsName != "" {
		return mi.AsName, true
	}
	stem := strings.TrimSuffix(filepath.Base(mi.Path), ".j")
	return stem, stem != ""
}

// fixEnv collects what a rewrite looks up: the prefix of each library in
// scope and the top-level integer constants.
func fixEnv(prog *parser.Program) *fix.Env {
	env := &fix.Env{Libs: map[string]string{}, IntConsts: map[string]int64{}, Prog: prog}
	for _, im := range prog.Imports {
		env.Libs[im.Name] = importPrefix(im)
	}
	for _, st := range prog.TopLevel {
		d, ok := st.(*parser.DefineStmt)
		if !ok || !d.IsConst {
			continue
		}
		switch v := d.InitExpr.(type) {
		case *parser.IntLit:
			env.IntConsts[d.VarName] = v.Value
		case *parser.UnaryExpr:
			if lit, ok := v.Operand.(*parser.IntLit); ok && v.Op == parser.OpNeg {
				env.IntConsts[d.VarName] = -lit.Value
			}
		}
	}
	return env
}

// fixSpliceBase lexes and preprocesses the module a `_test.j` overlay tests.
func fixSpliceBase(path string) ([]lexer.Token, error) {
	src, err := readSource(path)
	if err != nil {
		return nil, err
	}
	toks, err := lexer.TokenizeWithFile(string(src), path)
	if err != nil {
		return nil, err
	}
	return preproc.Process(toks, filepath.Dir(path), path)
}

// reviewSnippet runs the rules over one snippet and prints what they would
// change, for review: snippets are never written. A snippet that does not
// parse is listed as not checked.
func (fx *fixer) reviewSnippet(path, absPath, baseDir string, sn fix.Snippet, gate fix.Gate, inh *inheritedNames) int {
	analyze := func(text string) ([]fix.Site, *fix.Env, error) {
		return fx.analyze(text, absPath, baseDir, inh, false)
	}
	res, err := fix.Rewrite(sn.Text, analyze, gate)
	if err != nil {
		if len(res.Applied) == 0 && res.Text == sn.Text {
			// Snippets are often fragments; one that does not parse is
			// skipped quietly unless a deprecated name occurs in it.
			if mentionsRule(sn.Text) {
				fx.notef("%s:%d: %s mentions a deprecated name but does not parse, not checked: %v", path, sn.Line, sn.What, err)
				return fixExitPending
			}
			return fixExitClean
		}
		fx.notef("%s:%d: %s: %v", path, sn.Line, sn.What, err)
		return fixExitFailure
	}
	code := fixExitClean
	for _, n := range res.Notes {
		fx.notef("%s:%d:%d: %s (%s): %s", path, sn.Line+n.Line-1, n.Col, n.Rule, sn.What, n.Reason)
		code = fixExitPending
	}
	if res.Text != sn.Text {
		label := fmt.Sprintf("%s (%s at line %d, review only)", path, sn.What, sn.Line)
		io.WriteString(fx.errw, fix.UnifiedDiff(label, label, sn.Text, res.Text, sn.Line-1))
		code = fixExitPending
	}
	return code
}

// mentionsRule reports whether text names what a rule rewrites under its
// default namespace: `csv.parseWith(`, `.caCert`.
func mentionsRule(text string) bool {
	for _, r := range fix.Rules {
		ns := r.Lib
		if ns == "" {
			ns = r.Module
		}
		switch {
		case r.Field != "":
			if strings.Contains(text, "."+r.Field) || strings.Contains(text, r.Field+":") {
				return true
			}
		case !r.Shape:
			if strings.Contains(text, ns+"."+r.Name+"(") {
				return true
			}
		}
	}
	return false
}

// reviewDocExamples reviews the `@example`s of text's docblocks.
func (fx *fixer) reviewDocExamples(path, absPath, baseDir, text string, floor fix.Floor, inh *inheritedNames) int {
	toks, _ := lexer.TokenizeRecover(text, absPath)
	code := fixExitClean
	var ns *inheritedNames
	for _, t := range toks {
		if t.Type != lexer.TOKEN_COMMENT_BLOCK {
			continue
		}
		for _, sn := range fix.DocExamples(t.Lexeme, t.Line) {
			if ns == nil {
				ns = fx.mergeInherited(inh, fx.ruleNamespaces())
			}
			if c := fx.reviewSnippet(path, absPath, baseDir, sn, floor.Gate, ns); c > code {
				code = c
			}
		}
	}
	return code
}

// mergeInherited puts a's names before b's.
func (fx *fixer) mergeInherited(a, b *inheritedNames) *inheritedNames {
	if a == nil {
		return b
	}
	out := &inheritedNames{
		imports: append(append([]*parser.ImportStmt(nil), a.imports...), b.imports...),
		modDecl: append(append([]*parser.ModuleImportStmt(nil), a.modDecl...), b.modDecl...),
		modules: map[string]*parser.Program{},
		bundled: map[string]bool{},
		structs: append(append([]*parser.StructDef(nil), a.structs...), b.structs...),
		enums:   append(append([]*parser.EnumDef(nil), a.enums...), b.enums...),
		globals: append(append([]*parser.DefineStmt(nil), a.globals...), b.globals...),
	}
	for _, m := range []*inheritedNames{b, a} {
		for p, prog := range m.modules {
			out.modules[p], out.bundled[p] = prog, m.bundled[p]
		}
	}
	return out
}

// reviewMarkdown reviews the `jennifer` code blocks of a Markdown file.
func (fx *fixer) reviewMarkdown(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		fx.notef("jennifer fix: %v", err)
		return fixExitFailure
	}
	absPath := module.RealPath(path)
	baseDir := filepath.Dir(absPath)
	blocks := fix.MarkdownBlocks(string(data))
	if len(blocks) == 0 {
		return fixExitClean
	}
	ns := fx.ruleNamespaces()
	all := func(*fix.Rule) (bool, string) { return true, "" }
	code := fixExitClean
	for _, b := range blocks {
		if c := fx.reviewSnippet(path, absPath, baseDir, b, all, ns); c > code {
			code = c
		}
	}
	return code
}

// parseFixArgs parses `-w` / `--write`, `-d` / `--diff`, the module flags
// `--sysmoddir` / `-I` / `--vendor` and the paths.
func parseFixArgs(args []string) (fixOptions, bool) {
	var opts fixOptions
	diff := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		dirArg := func(flag string) (string, bool) {
			v, err := dirFlag(args, &i, flag)
			if err != nil {
				fmt.Fprintf(os.Stderr, "jennifer fix: %v\n", err)
				return "", false
			}
			return v, true
		}
		var ok bool
		switch {
		case a == "-h" || a == "--help":
			opts.showHelp = true
			return opts, true
		case a == "-w" || a == "--write":
			opts.write = true
		case a == "-d" || a == "--diff":
			diff = true
		case a == "--sysmoddir" || strings.HasPrefix(a, "--sysmoddir="):
			if opts.mods.sysmoddir, ok = dirArg("--sysmoddir"); !ok {
				return opts, false
			}
		case a == "--vendor" || strings.HasPrefix(a, "--vendor="):
			if opts.mods.vendor, ok = dirArg("--vendor"); !ok {
				return opts, false
			}
		case a == "-I" || strings.HasPrefix(a, "-I="):
			var dir string
			if dir, ok = dirArg("-I"); !ok {
				return opts, false
			}
			opts.mods.includes = append(opts.mods.includes, dir)
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(os.Stderr, "jennifer fix: unknown flag %q\n", a)
			fixUsage(os.Stderr)
			return opts, false
		default:
			opts.paths = append(opts.paths, a)
		}
	}
	if diff && opts.write {
		fmt.Fprintln(os.Stderr, "jennifer fix: -w and --diff exclude each other")
		return opts, false
	}
	if len(opts.paths) == 0 {
		fmt.Fprintln(os.Stderr, "jennifer fix: expected at least one file or directory")
		fixUsage(os.Stderr)
		return opts, false
	}
	return opts, true
}

// fixUsage prints the subcommand's help with the rule table.
func fixUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: jennifer fix [--diff | -w | --write] [--sysmoddir DIR] [-I DIR]... [--vendor DIR] <file|dir>...")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Rewrite uses of deprecated APIs. --diff (the default) prints a unified diff;")
	fmt.Fprintln(w, "-w / --write writes the files and formats them. A directory stands for its")
	fmt.Fprintln(w, ".j and .md files and the scripts whose #! line runs jennifer. Markdown")
	fmt.Fprintln(w, "`jennifer` blocks and docblock @example sections are reviewed on stderr, never")
	fmt.Fprintln(w, "written. Exit 0 nothing to do, 1 a rewrite or a listed site is pending, 2")
	fmt.Fprintln(w, "failure. Rules:")
	for _, r := range fix.Rules {
		ns := r.Lib
		if ns == "" {
			ns = r.Module
		}
		fmt.Fprintf(w, "  %-34s %-8s -> %s  (%s, removed in %s)\n", r.ID(), r.Kind, strings.ReplaceAll(r.To, "{p}", ns), r.Since, r.Removed)
	}
}
