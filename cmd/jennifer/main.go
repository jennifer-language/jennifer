// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/dnsconf"
	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/lexer"
	metalib "jennifer-lang.dev/jennifer/internal/lib/meta"
	"jennifer-lang.dev/jennifer/internal/lib/os"
	sqllib "jennifer-lang.dev/jennifer/internal/lib/sql"
	termlib "jennifer-lang.dev/jennifer/internal/lib/term"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/preproc"
	"jennifer-lang.dev/jennifer/internal/reqcheck"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/stdlib"
	"jennifer-lang.dev/jennifer/internal/termtext"
	"jennifer-lang.dev/jennifer/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	// Baseline system module directory (env / build default),
	// unvalidated, so meta.SYSMODDIR has a value for every subcommand. The
	// program-running paths (run / repl) re-resolve with any --sysmoddir
	// flag and validate.
	metalib.SetSysmoddir(module.ResolveSysmoddir("", os.Getenv).Dir)
	setMemoryLimit()

	switch os.Args[1] {
	case "run":
		if len(os.Args) < 3 {
			usage()
			os.Exit(2)
		}
		// Interpreter flags (--sysmoddir, -I) precede the source file;
		// everything after the file is the user program's argv. Convention
		// (matches Python sys.argv, Go os.Args): index 0 of the
		// user-visible `os.ARGS` is the script path, the rest are the
		// user-supplied args.
		file, sysmoddirFlag, vendorFlag, envFlag, includes, userArgs, perr := parseRunArgs(os.Args[2:])
		if errors.Is(perr, errHelp) {
			runUsage(stdout)
			os.Exit(exitChecked("run", 0))
		}
		if perr != nil {
			fmt.Fprintf(os.Stderr, "%v\n", perr)
			usage()
			os.Exit(2)
		}
		// The run profile (--env=X) is pure sugar for setting JENNIFER_ENV before
		// Run: identical to `JENNIFER_ENV=X jennifer run ...`, so the module side
		// (dotenv's `.env.<profile>` selection) stays plain `.j` reading one env
		// var. The explicit flag overrides any inherited JENNIFER_ENV.
		if envFlag != "" {
			if !validRunProfile(envFlag) {
				fmt.Fprintf(os.Stderr, "jennifer run: invalid --env profile %q (allowed: letters, digits, `_`, `-`, 1-64 chars)\n", envFlag)
				os.Exit(2)
			}
			if err := os.Setenv("JENNIFER_ENV", envFlag); err != nil {
				fmt.Fprintf(os.Stderr, "jennifer run: could not set JENNIFER_ENV: %v\n", err)
				os.Exit(2)
			}
		}
		sm, err := setupSysmoddir(sysmoddirFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer: %v\n", err)
			os.Exit(2)
		}
		// Module search path: system module dir first, then each -I dir.
		searchDirs := append([]string{sm.Dir}, includes...)
		oslib.SetUserArgs(append([]string{file}, userArgs...))
		os.Exit(runFile(file, searchDirs, vendorFlag))
	case "repl":
		if len(os.Args) == 3 && isHelpFlag(os.Args[2]) {
			fmt.Fprintln(stdout, "usage: jennifer repl")
			fmt.Fprintln(stdout)
			fmt.Fprintln(stdout, "Start an interactive session; `:help` inside it lists its commands.")
			os.Exit(exitChecked("repl", 0))
		}
		if len(os.Args) != 2 {
			usage()
			os.Exit(2)
		}
		sm, err := setupSysmoddir("")
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer: %v\n", err)
			os.Exit(2)
		}
		// The REPL resolves bare-name module imports through the system module
		// dir (local `./` imports resolve against the cwd, set in runRepl).
		os.Exit(runRepl([]string{sm.Dir}))
	case "tokens":
		if len(os.Args) != 3 {
			usage()
			os.Exit(2)
		}
		os.Exit(exitChecked("tokens", dumpTokens(os.Args[2])))
	case "ast":
		if len(os.Args) != 3 {
			usage()
			os.Exit(2)
		}
		os.Exit(exitChecked("ast", dumpAST(os.Args[2])))
	case "fmt":
		os.Exit(exitChecked("fmt", runFmt(os.Args[2:])))
	case "lint":
		os.Exit(exitChecked("lint", runLint(os.Args[2:])))
	case "fix":
		os.Exit(exitChecked("fix", runFix(os.Args[2:])))
	case "doc":
		os.Exit(exitChecked("doc", runDoc(os.Args[2:])))
	case "profile":
		os.Exit(exitChecked("profile", runProfile(os.Args[2:])))
	case "lsp":
		os.Exit(exitChecked("lsp", runLSP(os.Args[2:])))
	case "debug":
		os.Exit(exitChecked("debug", runDebug(os.Args[2:])))
	case "test":
		os.Exit(exitChecked("test", runTest(os.Args[2:])))
	case "serve":
		os.Exit(runServe(os.Args[2:]))
	case "version", "--version", "-v":
		if len(os.Args) == 3 && isHelpFlag(os.Args[2]) {
			fmt.Fprintln(stdout, "usage: jennifer version [-v]")
			fmt.Fprintln(stdout)
			fmt.Fprintln(stdout, "Print the build version; -v (also -vv..., --verbose) adds the module-path layers.")
			os.Exit(exitChecked("version", 0))
		}
		for k, a := range os.Args[2:] {
			if k > 0 || !isVerboseFlag(a) {
				fmt.Fprintf(os.Stderr, "jennifer %s: unexpected argument %q (only one verbose flag is allowed)\n", os.Args[1], a)
				os.Exit(2)
			}
		}
		if len(os.Args) > 2 && isVerboseFlag(os.Args[2]) {
			printVersionVerbose()
		} else {
			fmt.Fprintln(stdout, version.Version)
		}
		os.Exit(exitChecked("version", 0))
	case "-h", "--help", "help":
		if os.Args[1] == "help" && len(os.Args) == 3 {
			// `jennifer help CMD` is `jennifer CMD --help`.
			if !isHelpCommand(os.Args[2]) {
				fmt.Fprintf(os.Stderr, "jennifer help: unknown command %q\n", os.Args[2])
				usage()
				os.Exit(2)
			}
			os.Args = []string{os.Args[0], os.Args[2], "--help"}
			main()
			return
		}
		if len(os.Args) > 2 {
			fmt.Fprintln(os.Stderr, "usage: jennifer help [command]")
			os.Exit(2)
		}
		usage()
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "jennifer: unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

// License info displayed by `jennifer help` and on usage errors.
// Keep in sync with the SPDX headers at the top of each source file.
const (
	licenseID   = "LGPL-3.0-only"
	copyright   = "Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>"
	description = "jennifer - Jennifer programming language interpreter"
)

func usage() {
	fmt.Fprintln(os.Stderr, description)
	fmt.Fprintln(os.Stderr, copyright)
	fmt.Fprintln(os.Stderr, "License: "+licenseID)
	fmt.Fprintln(os.Stderr, "Version: "+version.Version)
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "usage:")
	fmt.Fprintln(os.Stderr, "  jennifer run <file.j>    run a Jennifer program")
	fmt.Fprintln(os.Stderr, "  jennifer run --env=P <file.j>   (run profile P; sets JENNIFER_ENV)")
	fmt.Fprintln(os.Stderr, "  jennifer run -           read source from stdin")
	fmt.Fprintln(os.Stderr, "  jennifer repl            interactive REPL")
	// The development subcommands are build-tag split: the default binary
	// lists them; the constrained TinyGo build (which omits them) prints a
	// pointer at the default binary instead.
	printDevUsage(os.Stderr)
	fmt.Fprintln(os.Stderr, "  jennifer version         print the version and exit")
	fmt.Fprintln(os.Stderr, "  jennifer help [command]  show this message, or a command's help")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "`jennifer <command> --help` (or `jennifer help <command>`) lists a command's flags.")
}

// helpCommands are the commands `jennifer help CMD` forwards to `CMD --help`.
var helpCommands = []string{"run", "repl", "tokens", "ast", "fmt", "lint", "fix", "doc",
	"profile", "lsp", "debug", "test", "serve", "version"}

// isHelpCommand reports whether c is a command `jennifer help` knows.
func isHelpCommand(c string) bool {
	for _, k := range helpCommands {
		if c == k {
			return true
		}
	}
	return false
}

// errHelp is what an argument parser returns for `-h` / `--help`: the caller
// prints the subcommand's usage to stdout and exits 0.
var errHelp = errors.New("help requested")

// isHelpFlag reports whether a is `-h` or `--help`.
func isHelpFlag(a string) bool {
	return a == "-h" || a == "--help"
}

// runUsage prints `run`'s help.
func runUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: jennifer run [--sysmoddir DIR] [-I DIR]... [--vendor DIR] [--env=PROFILE] <file.j | -> [args...]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Run a Jennifer program. Flags come before the file; everything after it is")
	fmt.Fprintln(w, "the program's own arguments (`os.ARGS`). `-` reads the source from stdin.")
	fmt.Fprintln(w, "--env=PROFILE sets JENNIFER_ENV for the program.")
}

// parseRunArgs splits `run`'s arguments into the interpreter flags
// (--sysmoddir, --vendor, --env, and -I which extends the module search path),
// the source file, and the user program's argv. Flags precede the file; the
// first non-flag token (or `-` for stdin) is the file, and everything after it
// is passed through to the program untouched. `--env=X` is the run-profile
// sugar: the caller (main) validates the label with validRunProfile and sets
// JENNIFER_ENV=X in the process environment before Run, so it is identical to
// `JENNIFER_ENV=X jennifer run ...`.
func parseRunArgs(args []string) (file, sysmoddir, vendor, env string, includes, userArgs []string, err error) {
	fail := func(format string, a ...any) (string, string, string, string, []string, []string, error) {
		return "", "", "", "", nil, nil, fmt.Errorf(format, a...)
	}
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "-" || !strings.HasPrefix(a, "-") {
			return a, sysmoddir, vendor, env, includes, args[i+1:], nil
		}
		switch {
		case isHelpFlag(a):
			return "", "", "", "", nil, nil, errHelp
		case a == "--sysmoddir", strings.HasPrefix(a, "--sysmoddir="):
			if sysmoddir, err = dirFlag(args, &i, "--sysmoddir"); err != nil {
				return fail("jennifer run: %v", err)
			}
			i++
		case a == "--vendor", strings.HasPrefix(a, "--vendor="):
			if vendor, err = dirFlag(args, &i, "--vendor"); err != nil {
				return fail("jennifer run: %v", err)
			}
			i++
		case strings.HasPrefix(a, "--env="):
			env = strings.TrimPrefix(a, "--env=")
			i++
			if env == "" {
				return fail("jennifer run: --env needs a profile argument")
			}
		case a == "--env":
			if i+1 >= len(args) || args[i+1] == "" {
				return fail("jennifer run: --env needs a profile argument")
			}
			env, i = args[i+1], i+2
		case a == "-I", strings.HasPrefix(a, "-I="):
			var dir string
			if dir, err = dirFlag(args, &i, "-I"); err != nil {
				return fail("jennifer run: %v", err)
			}
			includes, i = append(includes, dir), i+1
		default:
			return fail("jennifer run: unknown flag %q", a)
		}
	}
	return fail("jennifer run: no source file given")
}

// validRunProfile reports whether an --env profile label is safe: `[A-Za-z0-9_-]`,
// 1 to 64 characters. It mirrors dotenv's own `validProfile`
// (`^[A-Za-z0-9_-]{1,64}$`), the first consumer of JENNIFER_ENV, so the flag and
// the module agree on what a profile may be spelled - and the strict shape blocks
// a `.env.<profile>` path-traversal from a hostile profile name.
func validRunProfile(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// setupSysmoddir resolves the system module directory from the layer
// precedence (--sysmoddir, then JENNIFER_SYSMODDIR, then the compile-time
// default), validates an explicitly-named one (a missing or non-directory
// CLI/env value refuses to start), and records the winner for
// meta.SYSMODDIR.
func setupSysmoddir(cliFlag string) (module.Sysmoddir, error) {
	sm := module.ResolveSysmoddir(cliFlag, os.Getenv)
	if err := sm.Validate(os.Stat); err != nil {
		return sm, err
	}
	metalib.SetSysmoddir(sm.Dir)
	return sm, nil
}

// printVersionVerbose backs `jennifer version -v`: the build version, the
// install prefix the build was made for, and every path the interpreter uses
// (the system module dir, the docs dir, the resolver's resolv.conf and hosts,
// the temp dir and the vendor root for `@scope/package` decks), each with
// where it came from: a flag, the environment, the build (PREFIX), or the
// system.
func printVersionVerbose() {
	fmt.Fprintln(stdout, "jennifer "+version.Version)
	fmt.Fprintf(stdout, "toolchain: %s\n", version.Toolchain())
	fmt.Fprintf(stdout, "prefix: %s (build)\n", version.Prefix)

	sm := module.ResolveSysmoddir("", os.Getenv)
	fmt.Fprintf(stdout, "system module dir: %s (%s)\n", sm.Dir, sysmoddirSource(sm.Source))
	fmt.Fprintf(stdout, "  build default: %s\n", module.CompileDefaultSysmoddir())
	if env := os.Getenv(module.SysmoddirEnv); env != "" {
		fmt.Fprintf(stdout, "  environment %s: %s\n", module.SysmoddirEnv, env)
	}
	fmt.Fprintf(stdout, "docs dir: %s (build)\n", version.DocDir())

	dc := dnsconf.Load()
	for _, line := range dc.Resolv.Describe("resolv.conf") {
		fmt.Fprintln(stdout, line)
	}
	for _, line := range dc.Hosts.Describe("hosts") {
		fmt.Fprintln(stdout, line)
	}
	if !dnsconf.CustomResolver {
		fmt.Fprintln(stdout, "  (jennifer-tiny has no network library; the files are not read)")
	}

	tmpSrc := "system default"
	if os.Getenv("TMPDIR") != "" {
		tmpSrc = "environment TMPDIR"
	}
	fmt.Fprintf(stdout, "temp dir: %s (%s)\n", os.TempDir(), tmpSrc)

	// Vendor root for `@scope/package` deck imports. Resolved relative to the
	// current directory (the upward `vendor/` walk), since there is no program
	// context here.
	cwd, _ := os.Getwd()
	if vr := module.FindVendorRoot("", cwd); vr != "" {
		src := "nearest vendor/ above cwd"
		if os.Getenv(module.VendorEnv) != "" {
			src = "environment " + module.VendorEnv
		}
		fmt.Fprintf(stdout, "vendor root: %s (%s)\n", vr, src)
	} else {
		fmt.Fprintf(stdout, "vendor root: (none; no %s and no vendor/ above cwd)\n", module.VendorEnv)
	}
	if env := os.Getenv(module.VendorEnv); env != "" {
		fmt.Fprintf(stdout, "  environment %s: %s\n", module.VendorEnv, env)
	}
}

// sysmoddirSource names a sysmoddir layer for `version -v`.
func sysmoddirSource(s module.Source) string {
	switch s {
	case module.SourceCLI:
		return "flag --sysmoddir"
	case module.SourceEnv:
		return "environment " + module.SysmoddirEnv
	}
	return "build"
}

// isVerboseFlag reports whether a `version` argument requests verbose output:
// --verbose, or -v repeated (-v, -vv, -vvv, ...). Verbosity has a single level;
// the repeats are accepted so `jennifer version -vvv` shows the verbose output
// rather than silently downgrading to the plain version line.
func isVerboseFlag(s string) bool {
	if s == "--verbose" {
		return true
	}
	if len(s) < 2 || s[0] != '-' {
		return false
	}
	for _, c := range s[1:] {
		if c != 'v' {
			return false
		}
	}
	return true
}

// loadModuleProgram is the interpreter's module loader: it reads, lexes,
// preprocesses, and parses a resolved module file into a program the loader
// then resolves and runs. Errors carry the module file's position.
func loadModuleProgram(path string) (*parser.Program, error) {
	return loadModuleProgramWith(path, true)
}

// loadModuleProgramWith is loadModuleProgram; checkRequirements false skips the
// `# pragma-jennifer-*` check, for tools that read a module without running it
// (lint): a module needing `net` is still a module `jennifer-tiny-dev lint` must
// see into, or its findings would differ from the default binary's.
func loadModuleProgramWith(path string, checkRequirements bool) (*parser.Program, error) {
	srcBytes, err := readSource(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read module %q: %v", path, err)
	}
	// Requirement header: each module self-checks its `# pragma-jennifer-*` floor /
	// capabilities against this build before it is lexed.
	if checkRequirements {
		if rerr := reqcheck.CheckRequirements(string(srcBytes), path); rerr != nil {
			return nil, rerr
		}
	}
	toks, err := lexer.TokenizeWithFile(string(srcBytes), path)
	if err != nil {
		return nil, err
	}
	toks, err = preproc.Process(toks, filepath.Dir(path), path)
	if err != nil {
		return nil, err
	}
	return parser.ParseTokens(toks)
}

// sourceExtensionOK reports whether a file at `path` holding `src` is an
// acceptable entry-point source. A Jennifer source normally must carry the `.j`
// extension, with one exception: a file whose first line is a `#!` shebang. Such
// a file is an executable script installed under a bare command name (e.g.
// /usr/bin/mytool with a `#!/usr/bin/env -S jennifer run` line), where a `.j`
// extension would be counterproductive - the shebang is the explicit "run me
// directly" marker, and `#` starts a Jennifer comment so the line is inert to the
// language. This relaxation applies only to the entry point given on the command
// line; `import` / `include` targets still always require `.j`. It lives here (not
// in the dev-tool-only dump.go) so both binaries can use it.
func sourceExtensionOK(path, src string) bool {
	return filepath.Ext(path) == ".j" || strings.HasPrefix(src, "#!")
}

// readSource reads a source file, or stdin for "-", refusing more than
// limits.MaxSourceBytes: the cap an `include`d file already has. A file's size
// is checked from its stat before the read, and the read itself is bounded too
// (a device or a file still growing).
func readSource(path string) ([]byte, error) {
	r := io.Reader(os.Stdin)
	label := "stdin"
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		label = path
		if info, err := f.Stat(); err == nil && info.Mode().IsRegular() && info.Size() > limits.MaxSourceBytes {
			return nil, fmt.Errorf("%s: source is too large (%d bytes; limit %d)", label, info.Size(), limits.MaxSourceBytes)
		}
		r = f
	}
	data, err := limits.ReadAll(r, limits.MaxSourceBytes)
	if errors.Is(err, limits.ErrTooLarge) {
		return nil, fmt.Errorf("%s: source is too large (over %d bytes)", label, limits.MaxSourceBytes)
	}
	if err != nil {
		if path == "-" {
			return nil, fmt.Errorf("reading stdin: %v", err)
		}
		return nil, err
	}
	return data, nil
}

// readSourceBeside is readSource for a file the user did not name: one found
// next to the source, or a source line shown again. Only a regular file is
// read, so a FIFO or a device of that name cannot block the tool.
func readSourceBeside(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	return readSource(path)
}

func runFile(path string, searchDirs []string, vendorFlag string) int {
	return runFileHook(path, searchDirs, vendorFlag, nil)
}

// runFileHook is runFile with an optional callback invoked once the source has
// parsed cleanly, just before execution begins. `jennifer serve` uses it to
// print its "running" banner only after a clean parse, so the banner never
// precedes a syntax error.
func runFileHook(path string, searchDirs []string, vendorFlag string, afterParse func()) int {
	var (
		src     string
		label   string // path used in error messages
		absPath string // file tag for tokens (preproc cycle check)
		baseDir string // base for relative file imports
	)
	if path == "-" {
		bytes, err := readSource("-")
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer: %v\n", err)
			return 1
		}
		src = string(bytes)
		label = "<stdin>"
		absPath = "<stdin>"
		// File imports from stdin resolve relative to the current working
		// directory - there's no source-file location to anchor against.
		cwd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer: %v\n", err)
			return 1
		}
		baseDir = cwd
	} else {
		srcBytes, err := readSource(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer: %v\n", err)
			return 1
		}
		src = string(srcBytes)
		// A `.j` extension is required, except for a `#!`-shebang executable script
		// installed under a bare command name (see sourceExtensionOK).
		if !sourceExtensionOK(path, src) {
			fmt.Fprintf(os.Stderr, "jennifer: source file must have a .j extension or a `#!` shebang line, got %q\n", path)
			return 2
		}
		label = path
		// Resolve the entry path's symlinks so its local imports / includes
		// resolve against the real file's directory - the same canonicalization
		// every imported module already gets. This is what makes a shebang tool
		// symlinked into a bin dir (`/usr/local/bin/tool -> /opt/tool/tool.j`)
		// find its siblings. `label` stays the invocation path for messages.
		abs := module.RealPath(path)
		absPath = abs
		baseDir = filepath.Dir(abs)
	}

	// Requirement header: refuse to run a program whose `# pragma-jennifer-*` floor
	// or capability is not met by this build, before lex / parse.
	if rerr := reqcheck.CheckRequirements(src, label); rerr != nil {
		fmt.Fprintf(os.Stderr, "jennifer: %s\n", rerr.Error())
		return 1
	}

	tokens, err := lexer.TokenizeWithFile(src, absPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return 1
	}
	tokens, err = preproc.Process(tokens, baseDir, absPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return 1
	}
	prog, err := parser.ParseTokens(tokens)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return 1
	}
	if afterParse != nil {
		afterParse()
	}
	// A `.j` script can put the terminal in raw mode via `term.makeRaw`. If it
	// aborts before `term.restore` - an uncaught error, `exit`, or a panic - the
	// shell would be left wedged (no echo, no line editing). Jennifer has no
	// `finally`, but the CLI has Go's defer: restore any raw-mode terminal on the
	// way out.
	defer termlib.RestoreAll()
	// Likewise sweep any sql handle a script leaked (a connection / cursor /
	// statement / open transaction) so the driver closes its pool connections and
	// rolls back server-side transactions cleanly at exit rather than on an abrupt
	// process teardown. No-op on jennifer-tiny (no sql).
	defer sqllib.CloseAll()
	// The defer above does not run when a terminating signal (SIGINT / SIGTERM /
	// SIGHUP) takes its default disposition, since that kills the process without
	// unwinding. installTermSignalRestore traps those: an *uncaught* one restores
	// the terminal and then re-raises to die as normal; a signal the script caught
	// via os.catchSignal is left to the script. SIGKILL remains uncoverable.
	stopTermRestore := installTermSignalRestore()
	defer stopTermRestore()
	in := interpreter.New()
	installLibraries(in)
	// Enable `import "..."` module resolution: local imports resolve
	// relative to this file's directory; bare names walk searchDirs (the
	// system module dir, then any -I dirs). Each module loads into a fresh
	// sub-interpreter that installLibraries populates.
	in.EnableModules(baseDir, searchDirs, loadModuleProgram, installLibraries)
	// `@scope/package` deck imports resolve under the vendor root: --vendor, else
	// JENNIFER_VENDOR, else the nearest `vendor/` above this file.
	in.SetVendorRoot(module.FindVendorRoot(vendorFlag, baseDir))
	// SIGUSR1 -> a live diagnostics snapshot from the interpreter (where is it
	// executing?), printed and then execution continues. No-op on non-Unix.
	stopDiag := installDiagSignal(in)
	defer stopDiag()
	runErr := in.Run(prog)

	// Report a fatal error *before* the exit-time task scan below: the scan
	// blocks on every still-running spawn, so a program that dies while a
	// worker loops forever (a server's accept loop) would otherwise hang with
	// the one message that explains it never printed. An `exit` is not an
	// error and prints nothing.
	if runErr != nil {
		if _, ok := runErr.(*runtime.ExitSignal); !ok {
			fmt.Fprintf(os.Stderr, "%s: %s\n", label, runErr.Error())
			printErrorContext(src, absPath, runErr)
		}
	}

	unwaitedExit, unwaited := exitTaskScan(in, runErr, label, src, absPath)

	if runErr != nil {
		// `exit;` / `exit EXPR;` - user-requested clean
		// termination from the main flow. Propagate the requested exit
		// code without printing a runtime error trace.
		if ex, ok := runErr.(*runtime.ExitSignal); ok {
			return ex.Code
		}
		return 1 // already reported above, before the task scan
	}
	if unwaitedExit != nil {
		return unwaitedExit.Code
	}
	if unwaited > 0 {
		return 1
	}
	return 0
}

// exitTaskScan is the exit-time loud-fail, shared by run and profile: a spawned
// task that ended with an error and was never task.wait'd / task.discard'd has
// its error printed to stderr. A program that ran to its end waits for tasks
// still in flight (they have not been observed either; dropping their outcome
// would be silent). One that ended by `exit` or an uncaught error reports only
// the tasks already finished: `exit` ends the whole program, so a task blocked
// where no cancellation reaches (net.accept, term.readByte) cannot hold it. It
// returns the `exit` an unwaited task ran (its code becomes the program's) and
// the number of other errors printed.
func exitTaskScan(in *interpreter.Interpreter, runErr error, label, src, absPath string) (*runtime.ExitSignal, int) {
	var errs []error
	if runErr != nil {
		errs = in.FinishedTaskErrors()
	} else {
		errs = in.UnwaitedTaskErrors()
	}
	var unwaitedExit *runtime.ExitSignal
	n := 0
	for _, e := range errs {
		if ex, ok := e.(*runtime.ExitSignal); ok {
			// An unwaited spawn invoked `exit EXPR;` - that exit code
			// becomes the program's exit code, dominating any other
			// unwaited error.
			if unwaitedExit == nil {
				unwaitedExit = ex
			}
			continue
		}
		fmt.Fprintf(os.Stderr, "%s: unwaited spawn error: %s\n", label, e.Error())
		printErrorContext(src, absPath, e)
		n++
	}
	return unwaitedExit, n
}

// installLibraries activates every standard library on a fresh interpreter.
// Shared by `run` and `profile` so the two never drift on which libraries a
// program can `use`.
func installLibraries(in *interpreter.Interpreter) {
	stdlib.InstallAll(in)
}

// positioned is the interface every Jennifer error type implements. It lets
// the CLI extract structured position info (file, line, col) without parsing
// the error's string form.
type positioned interface {
	Position() (file string, line, col int)
}

// printErrorContext shows the offending source line with a caret when the error
// carries a position. If the error originates in a different file than `src`
// (e.g. inside an imported `.j`), it loads that file and prints the snippet
// from there. Best-effort: silently does nothing if the file can't be read.
// Writes to os.Stderr; for callers that need a different destination (e.g.
// the REPL's CRLF-translating wrapper) use printErrorContextTo.
func printErrorContext(src, mainFile string, err error) {
	printErrorContextTo(os.Stderr, src, mainFile, err)
}

// printErrorContextTo is the writer-parametric form. The REPL uses it to
// route caret output through a crlfWriter when stdin is in raw mode.
// lineCache keeps the last file printErrorContextTo showed a line of: its
// text (read from disk for an included file) and where each line starts, so
// lint's many findings in one file cost a lookup each instead of a re-read
// and a split of the whole file.
var lineCache struct {
	sync.Mutex
	key, src string
	starts   []int
	file     os.FileInfo // the file read from disk (src == "" at the call), to see it change
}

// contextLine returns line n (1-based) of the file key, whose text is src, or
// read from key when src is "".
func contextLine(key, src string, n int) (string, bool) {
	lineCache.Lock()
	defer lineCache.Unlock()
	c := &lineCache
	var fi os.FileInfo
	if src == "" {
		// A file read from disk is reused only while it is unchanged: the REPL
		// can include a file again after it was edited.
		var err error
		if fi, err = os.Stat(key); err != nil {
			return "", false
		}
	}
	stale := c.starts == nil || c.key != key || (src != "" && c.src != src) ||
		(fi != nil && (c.file == nil || !os.SameFile(fi, c.file) || fi.Size() != c.file.Size() || !fi.ModTime().Equal(c.file.ModTime())))
	if stale {
		if src == "" {
			b, err := readSourceBeside(key)
			if err != nil {
				return "", false // can't load the included file: no snippet
			}
			src = string(b)
		}
		c.key, c.src, c.starts, c.file = key, src, []int{0}, fi
		for i := 0; i < len(src); i++ {
			if src[i] == '\n' {
				c.starts = append(c.starts, i+1)
			}
		}
	}
	if n < 1 || n > len(c.starts) {
		return "", false
	}
	end := len(c.src)
	if n < len(c.starts) {
		end = c.starts[n] - 1
	}
	return c.src[c.starts[n-1]:end], true
}

func printErrorContextTo(w io.Writer, src, mainFile string, err error) {
	p, ok := err.(positioned)
	if !ok {
		return
	}
	file, line, col := p.Position()
	if line == 0 && col == 0 {
		return
	}

	// If the error names a different file, load it. Otherwise use src.
	key, source := mainFile, src
	if file != "" && file != mainFile && file != "<stdin>" {
		key, source = file, ""
	}
	text, ok := contextLine(key, source, line)
	if !ok {
		return
	}
	srcLine, caretCol := clipToWindow(strings.TrimSuffix(text, "\r"), col)
	shown := termtext.Escape(srcLine)
	fmt.Fprintf(w, "  %s\n", shown)
	if col > 0 {
		if shown != srcLine {
			// An escape is wider than the character it stands for.
			caretCol = utf8.RuneCountInString(termtext.Escape(runePrefix(srcLine, caretCol-1))) + 1
		}
		fmt.Fprintf(w, "  %s^\n", caretIndent(shown, caretCol))
	}
}

// runePrefix returns the first n runes of s, all of it when it has fewer.
func runePrefix(s string, n int) string {
	for i := range s {
		if n <= 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// caretWindow is the number of runes of source context shown on either side of the
// error column when the offending line is very long. String interpolation makes a
// single line arbitrarily long easy to write (a one-line string of many `{expr}`
// slots is hundreds of KB on one line), so an unclipped context can dwarf the error
// message. 120 either side keeps a screenful of relevant context.
const caretWindow = 120

// clipToWindow returns the source line and caret column unchanged when the line is
// short, or a `...`-marked window of caretWindow runes either side of the 1-based
// error column when it is very long, with the caret column adjusted to point into
// that window. Rune-based (col is rune-counted, like the lexer), so it never splits
// a multi-byte character. Only pathologically long lines are clipped; ordinary long
// lines print in full.
func clipToWindow(srcLine string, col int) (string, int) {
	if len(srcLine) <= 2*caretWindow {
		return srcLine, col // no more runes than bytes
	}
	runes := lineRunes(srcLine)
	if len(runes) <= 2*caretWindow {
		return srcLine, col
	}
	errIdx := col - 1
	if errIdx < 0 {
		errIdx = 0
	}
	if errIdx > len(runes) {
		errIdx = len(runes)
	}
	start := errIdx - caretWindow
	if start < 0 {
		start = 0
	}
	end := errIdx + caretWindow + 1
	if end > len(runes) {
		end = len(runes)
	}
	var b strings.Builder
	prefix := 0
	if start > 0 {
		b.WriteString("...")
		prefix = 3
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		b.WriteString("...")
	}
	return b.String(), prefix + (errIdx - start) + 1
}

// runesCache keeps the last long line lineRunes split.
var runesCache struct {
	sync.Mutex
	line  string
	runes []rune
}

// lineRunes is []rune(line), kept for the next call: lint can report thousands
// of findings on one very long line. The caller must not change the result.
func lineRunes(line string) []rune {
	runesCache.Lock()
	defer runesCache.Unlock()
	if runesCache.runes == nil || runesCache.line != line {
		runesCache.line, runesCache.runes = line, []rune(line)
	}
	return runesCache.runes
}

// caretIndent builds the indent string that places a caret under column `col`
// (1-based, rune-counted - matching the lexer). Tabs in the source are
// replicated as tabs in the indent so the caret aligns regardless of the
// terminal's tab-stop width; other characters become single spaces.
func caretIndent(srcLine string, col int) string {
	var b strings.Builder
	i := 0
	for _, r := range srcLine {
		if i >= col-1 {
			break
		}
		if r == '\t' {
			b.WriteByte('\t')
		} else {
			b.WriteByte(' ')
		}
		i++
	}
	return b.String()
}
