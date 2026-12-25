// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo || tinygo_devtools

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/lexer"
	sqllib "jennifer-lang.dev/jennifer/internal/lib/sql"
	termlib "jennifer-lang.dev/jennifer/internal/lib/term"
	testinglib "jennifer-lang.dev/jennifer/internal/lib/testing"
	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/preproc"
	"jennifer-lang.dev/jennifer/internal/profile"
	"jennifer-lang.dev/jennifer/internal/reqcheck"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// Exit codes mirror `jennifer lint`: 0 all pass, 1 one or more failed, 2 the
// runner itself failed (parse / IO / bad flags).
const (
	testExitPass    = 0
	testExitFail    = 1
	testExitFailure = 2
)

// runTest implements `jennifer test [flags] FILE.j`: it discovers the
// zero-arg test methods in FILE.j (by the `test*` convention, narrowed by
// --filter),
// runs each through the testing runner with optional setUp/tearDown hooks,
// and prints a report. --testing-single runs exactly one method (the subprocess
// mode --isolated fires per test).
func runTest(args []string) int {
	opts, ok := parseTestArgs(args)
	if !ok {
		return testExitFailure
	}
	if opts.showHelp {
		testUsage(stdout)
		return testExitPass
	}

	// --coverage and --profile install a statement profiler and run in-process
	// (the per-test subprocesses of --isolated each have their own counters, so
	// the two don't compose - profiling always runs in-process).
	var cov *profile.Collector
	if opts.coverage || opts.profile {
		cov = profile.NewCollector(profile.ModeStatement, 0)
	}

	// A machine-readable report (TAP, JUnit, JSON coverage) owns stdout, so
	// the tested program's own output goes to stderr.
	var progOut io.Writer
	if opts.format == "tap" || opts.format == "junit" || (opts.coverage && opts.coverageFormat == "json") {
		progOut = os.Stderr
	}
	// The tests run in this process, so what they leave behind goes with it as
	// under `run`: a raw terminal, open sql handles, and the subprocess of an
	// isolated test when a signal ends the runner.
	defer termlib.RestoreAll()
	defer sqllib.CloseAll()
	var child isolatedChild
	defer installTestSignals(child.kill)()

	in, prog, code := loadForTestProg(opts.path, cov, progOut)
	if in == nil {
		return code
	}

	// Single-method mode: the per-test subprocess used by --isolated.
	if opts.single != "" {
		return runSingleTest(in, opts.single)
	}

	tests := discoverTests(in, opts.filter)
	if len(tests) == 0 {
		// An empty suite is a runner-level failure by default: a gate that runs
		// overlays and checks the exit status must not pass one with nothing in
		// it. --allow-empty opts back into success for a deliberately empty file.
		what := "no test functions found (default convention: names starting with `test`)"
		if opts.filter != nil {
			what = fmt.Sprintf("no test functions match --filter=%s", opts.filter)
		}
		if opts.allowEmpty {
			fmt.Fprintf(os.Stderr, "jennifer test: %s\n", what)
			return testExitPass
		}
		fmt.Fprintf(os.Stderr, "jennifer test: %s; pass --allow-empty to accept an empty suite\n", what)
		return testExitFailure
	}

	hasSetUp := hasMethod(in, "setUp")
	hasTearDown := hasMethod(in, "tearDown")

	recs := make([]testinglib.Record, 0, len(tests))
	for _, name := range tests {
		if opts.isolated && cov == nil {
			recs = append(recs, runIsolatedTest(&child, opts.path, name, opts.timeout))
		} else {
			recs = append(recs, runInProcessTest(in, name, hasSetUp, hasTearDown))
		}
	}

	termlib.RestoreAll() // before the report, which a raw terminal would garble
	report, err := testinglib.RenderReport(recs, opts.format)
	if err != nil {
		fmt.Fprintf(os.Stderr, "jennifer test: %s\n", err.Error())
		return testExitFailure
	}
	// A machine-readable coverage report owns stdout (like `profile --format=
	// pprof`), so the human test report moves to stderr and the JSON parses.
	if opts.coverage && opts.coverageFormat == "json" {
		fmt.Fprint(os.Stderr, report)
	} else {
		fmt.Fprint(stdout, report)
	}

	if opts.coverage {
		creport, err := renderCoverage(prog, cov.StatementHits(), opts.coverageFormat)
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer test: %s\n", err.Error())
			return testExitFailure
		}
		fmt.Fprint(stdout, creport)
	}
	// The statement profile (hits and wall-clock time per source position, the
	// `jennifer profile` table) goes to stderr, so the test report and a json
	// coverage report keep stdout.
	if opts.profile {
		fmt.Fprintln(os.Stderr)
		view := profile.View{SysDir: module.RealPath(module.ResolveSysmoddir("", os.Getenv).Dir)}
		if wd, err := os.Getwd(); err == nil {
			view.WorkDir = module.RealPath(wd)
		}
		cov.SetView(view)
		cov.Table(os.Stderr)
	}

	for _, r := range recs {
		if !r.Passed {
			return testExitFail
		}
	}
	return testExitPass
}

// loadForTest parses, prepares, and runs FILE.j's top level so its methods are
// hoisted and reachable by name. Returns the ready interpreter, or nil plus an
// exit code on failure.
func loadForTest(path string) (*interpreter.Interpreter, int) {
	in, _, code := loadForTestProg(path, nil, nil)
	return in, code
}

// loadForTestProg is loadForTest plus two coverage hooks: it installs the given
// statement profiler (if non-nil) before running, so hits are captured from the
// file's top-level init onward, and it returns the parsed program so a caller
// can enumerate the executable positions (the coverage denominator).
func loadForTestProg(path string, cov *profile.Collector, out io.Writer) (*interpreter.Interpreter, *parser.Program, int) {
	src, label, absPath, baseDir, ok := loadProgramSource(path)
	if !ok {
		return nil, nil, testExitFailure
	}
	if err := reqcheck.CheckRequirements(src, label); err != nil {
		fmt.Fprintf(os.Stderr, "jennifer test: %s\n", err)
		return nil, nil, testExitFailure
	}
	tokens, err := lexer.TokenizeWithFile(src, absPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return nil, nil, testExitFailure
	}
	tokens, err = preproc.Process(tokens, baseDir, absPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return nil, nil, testExitFailure
	}
	// White-box module overlay: running `jennifer test MODULE_test.j`
	// splices the sibling `MODULE.j` in front of the test file, so the test
	// methods reach the module's private names by bare identifier and slot
	// numbering covers both. The combined program is run as the module it
	// tests (module context), so the module's `export` markers are legal.
	moduleContext := false
	if base := overlayBaseFor(absPath); base != "" {
		// The module under test must be one this build can load, as an import of
		// it checks. Lint splices the same file without this check.
		if baseSrc, err := readSource(base); err == nil {
			if err := reqcheck.CheckRequirements(string(baseSrc), base); err != nil {
				fmt.Fprintf(os.Stderr, "jennifer test: %s\n", err)
				return nil, nil, testExitFailure
			}
		}
		baseToks, ok := tokenizeForSplice(base)
		if !ok {
			return nil, nil, testExitFailure
		}
		if !moduleDeclaresItsNamespaces(base, baseToks) {
			return nil, nil, testExitFailure
		}
		tokens = spliceTokens(baseToks, tokens)
		moduleContext = true
	}
	prog, err := parser.ParseTokens(tokens)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return nil, nil, testExitFailure
	}
	in := interpreter.New()
	if out != nil {
		in.Out = out
	}
	installLibraries(in)
	// Enable `import "..."` so a module that itself imports sibling modules can
	// be tested through its overlay: local imports resolve relative to the test
	// file's directory (a shipped overlay's sibling module), bare names through
	// the default system module dir. Harmless for a file with no imports.
	sm, smErr := setupSysmoddir("")
	if smErr != nil {
		fmt.Fprintf(os.Stderr, "jennifer test: %v\n", smErr)
		return nil, nil, testExitFailure
	}
	in.EnableModules(baseDir, []string{sm.Dir}, loadModuleProgram, installLibraries)
	in.SetVendorRoot(module.FindVendorRoot("", baseDir))
	if moduleContext {
		in.SetModuleContext(true)
	}
	if cov != nil {
		// Statement profiling captures the coverage hits from top-level init on.
		in.SetProfiler(cov, true, false, false)
	}
	if err := in.Run(prog); err != nil {
		fmt.Fprintf(os.Stderr, "%s: setting up test file: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return nil, nil, testExitFailure
	}
	return in, prog, testExitPass
}

// overlayBaseFor returns the module file a `_test.j` overlay tests: for
// `.../MODULE_test.j` it is `.../MODULE.j` when that sibling exists, else "".
// A file not ending in `_test.j` has no base (returns "").
func overlayBaseFor(absPath string) string {
	const suffix = "_test.j"
	if !strings.HasSuffix(absPath, suffix) {
		return ""
	}
	base := strings.TrimSuffix(absPath, suffix) + ".j"
	if info, err := os.Stat(base); err == nil && info.Mode().IsRegular() {
		return base
	}
	return ""
}

// moduleDeclaresItsNamespaces checks a module under test on its own for a
// namespace it references but never declares (lint's L112), reporting each to
// stderr. The overlay splice puts the test file's `use` / `import`s in scope
// for the module's code, so a module that forgot one would pass its suite and
// then fail the first time it is really imported; checking the module alone
// first fails the run instead. A module that does not parse is left to the
// normal path, which reports the parse error.
func moduleDeclaresItsNamespaces(path string, toks []lexer.Token) bool {
	prog, err := parser.ParseTokens(toks)
	if err != nil {
		return true
	}
	src, _ := readSource(path)
	diags := lint.Check(prog, toks, string(src), path, map[string]bool{"L112": true}, lint.DefaultConfig())
	for _, d := range diags {
		fmt.Fprintf(os.Stderr, "%s:%d:%d: %s; the module under test must declare it itself (the test file's `use` / `import` does not reach a real import of the module) [%s]\n",
			d.File, d.Line, d.Col, d.Message, d.ID)
		printErrorContext(string(src), path, &lint.PositionError{File: d.File, Line: d.Line, Col: d.Col})
	}
	return len(diags) == 0
}

// tokenizeForSplice reads, lexes, and preprocesses a file for splicing into
// another token stream, reporting any error to stderr.
func tokenizeForSplice(path string) ([]lexer.Token, bool) {
	src, err := readSource(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "jennifer test: %v\n", err)
		return nil, false
	}
	toks, err := lexer.TokenizeWithFile(string(src), path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", path, err.Error())
		printErrorContext(string(src), path, err)
		return nil, false
	}
	toks, err = preproc.Process(toks, filepath.Dir(path), path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", path, err.Error())
		printErrorContext(string(src), path, err)
		return nil, false
	}
	return toks, true
}

// spliceTokens concatenates two token streams into one program: the base's
// trailing EOF is dropped so the overlay's tokens continue the same stream.
func spliceTokens(base, overlay []lexer.Token) []lexer.Token {
	if n := len(base); n > 0 && base[n-1].Type == lexer.TOKEN_EOF {
		base = base[:n-1]
	}
	return append(base, overlay...)
}

// runSingleTest runs one method and prints a single concise result line
// (returning 0 on pass, 1 on fail). It is the per-test subprocess --isolated
// fires: on failure the parent captures this one line as the test's message.
// setUp and tearDown run around it. Unknown method names are rejected.
func runSingleTest(in *interpreter.Interpreter, name string) int {
	if !hasMethod(in, name) {
		fmt.Fprintf(os.Stderr, "jennifer test: no function %q in the source file\n", name)
		return testExitFailure
	}
	// The hooks run around the test as they do in process.
	rec := runInProcessTest(in, name, hasMethod(in, "setUp"), hasMethod(in, "tearDown"))
	if rec.Passed {
		fmt.Fprintf(stdout, "PASS %s (%d ms)\n", name, rec.Ms)
		return testExitPass
	}
	pos := ""
	if rec.File != "" {
		pos = fmt.Sprintf(" %s:%d:%d", rec.File, rec.Line, rec.Col)
	}
	fmt.Fprintf(stdout, "[%s]%s %s\n", rec.ErrorKind, pos, rec.ErrorMessage)
	return testExitFail
}

// runInProcessTest runs setUp (if present), the test, then tearDown (if
// present) in the shared interpreter. A setUp failure fails the test without
// running its body.
func runInProcessTest(in *interpreter.Interpreter, name string, hasSetUp, hasTearDown bool) testinglib.Record {
	if hasSetUp {
		if _, err := in.CallByName("setUp"); err != nil {
			k, m, f, l, c := runtime.ClassifyError(err)
			return testinglib.Record{Name: name, Passed: false, ErrorKind: k, ErrorMessage: "setUp: " + m, File: f, Line: l, Col: c}
		}
	}
	rec := timeCall(in, name)
	if hasTearDown {
		// A tearDown error doesn't override a passing test result but is
		// surfaced so it isn't silently swallowed.
		if _, err := in.CallByName("tearDown"); err != nil && rec.Passed {
			k, m, f, l, c := runtime.ClassifyError(err)
			rec.Passed = false
			rec.ErrorKind, rec.ErrorMessage, rec.File, rec.Line, rec.Col = k, "tearDown: "+m, f, l, c
		}
	}
	failOnTaskErrors(in, &rec)
	return rec
}

// failOnTaskErrors waits for the tasks a passing test left unobserved, as a
// program running to its end does, and fails the test with the first error one
// of them ended with. After a failed test it waits for nothing: a test that
// failed early may leave a task blocked for good (a server never asked), so
// its tasks are given up (AbandonTaskErrors). Either scan marks them observed,
// so the next test does not report or wait for them again.
func failOnTaskErrors(in *interpreter.Interpreter, rec *testinglib.Record) {
	if !rec.Passed {
		in.AbandonTaskErrors()
		return
	}
	errs := in.TakeTaskErrors(true)
	if len(errs) == 0 || !rec.Passed {
		return
	}
	k, m, f, l, c := runtime.ClassifyError(errs[0])
	rec.Passed = false
	rec.ErrorKind, rec.ErrorMessage, rec.File, rec.Line, rec.Col = k, "unwaited spawn error: "+m, f, l, c
}

// isolatedChild is the subprocess of the isolated test that is running. kill
// ends it for a signal that ends the runner, and keeps mu: the runner then
// neither starts another test nor reports this one before it dies.
type isolatedChild struct {
	mu   sync.Mutex
	proc *os.Process
}

// run runs cmd to its end.
func (c *isolatedChild) run(cmd *exec.Cmd) error {
	c.mu.Lock()
	if err := cmd.Start(); err != nil {
		c.mu.Unlock()
		return err
	}
	c.proc = cmd.Process
	c.mu.Unlock()
	err := cmd.Wait()
	c.mu.Lock()
	c.proc = nil
	c.mu.Unlock()
	return err
}

func (c *isolatedChild) kill() {
	c.mu.Lock()
	if c.proc != nil {
		_ = c.proc.Kill()
	}
}

// isolatedOutputKeep is how much of an isolated test's output is kept, from its
// start and again from its end.
const isolatedOutputKeep = 64 << 10

// clippedOutput keeps the first and the last isolatedOutputKeep bytes written
// to it, so a test that prints without end cannot fill the runner's memory.
type clippedOutput struct {
	head, tail []byte
	dropped    int64
}

func (o *clippedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if room := isolatedOutputKeep - len(o.head); room > 0 {
		k := min(room, len(p))
		o.head = append(o.head, p[:k]...)
		p = p[k:]
	}
	o.tail = append(o.tail, p...)
	// Trimmed at twice the size kept, so each byte is moved once at most.
	if over := len(o.tail) - isolatedOutputKeep; over > isolatedOutputKeep {
		o.dropped += int64(over)
		o.tail = append(o.tail[:0], o.tail[over:]...)
	}
	return n, nil
}

func (o *clippedOutput) String() string {
	tail, dropped := o.tail, o.dropped
	if over := len(tail) - isolatedOutputKeep; over > 0 {
		tail, dropped = tail[over:], dropped+int64(over)
	}
	if dropped == 0 {
		return string(o.head) + string(tail)
	}
	return strings.ToValidUTF8(fmt.Sprintf("%s\n... %d bytes of output left out ...\n%s", o.head, dropped, tail), "\uFFFD")
}

// runIsolatedTest fires this binary as a subprocess to run one test with a
// clean interpreter state, recording the child's exit code and output.
// Coarser than in-process (no structured kind/position), the trade for
// isolation.
func runIsolatedTest(child *isolatedChild, path, name string, timeout time.Duration) testinglib.Record {
	self, err := os.Executable()
	if err != nil {
		return testinglib.Record{Name: name, Passed: false, ErrorKind: "isolated", ErrorMessage: "cannot locate self: " + err.Error()}
	}
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	start := time.Now()
	cmd := exec.CommandContext(ctx, self, "test", "--testing-single="+name, path)
	cmd.WaitDelay = time.Second
	setParentDeathSignal(cmd)
	var out clippedOutput
	cmd.Stdout, cmd.Stderr = &out, &out // one writer: exec copies both from one goroutine
	runErr := child.run(cmd)
	rec := testinglib.Record{Name: name, Ms: time.Since(start).Milliseconds(), Passed: runErr == nil}
	if ctx.Err() == context.DeadlineExceeded {
		rec.Passed = false
		rec.ErrorKind = "timeout"
		rec.ErrorMessage = fmt.Sprintf("still running after %d ms; stopped", timeout.Milliseconds())
		return rec
	}
	if !rec.Passed {
		rec.ErrorKind = "isolated"
		rec.ErrorMessage = strings.TrimSpace(out.String())
	}
	return rec
}

// timeCall invokes a zero-arg method, timing it and classifying any error.
func timeCall(in *interpreter.Interpreter, name string) testinglib.Record {
	start := time.Now()
	_, err := in.CallByName(name)
	rec := testinglib.Record{Name: name, Ms: time.Since(start).Milliseconds()}
	if err == nil {
		rec.Passed = true
	} else {
		rec.ErrorKind, rec.ErrorMessage, rec.File, rec.Line, rec.Col = runtime.ClassifyError(err)
	}
	return rec
}

// discoverTests returns the sorted test method names: those with the `test`
// prefix, narrowed by the filter when one is given. The filter never adds a
// function outside the prefix, so `--filter=Por` cannot pick up a helper such
// as `readPor` and call it without its arguments.
func discoverTests(in *interpreter.Interpreter, filter *regexp.Regexp) []string {
	var tests []string
	for _, name := range in.MethodNames() {
		match := strings.HasPrefix(name, "test")
		if match && filter != nil {
			match = filter.MatchString(name)
		}
		if match {
			tests = append(tests, name)
		}
	}
	sort.Strings(tests)
	return tests
}

func hasMethod(in *interpreter.Interpreter, name string) bool {
	for _, n := range in.MethodNames() {
		if n == name {
			return true
		}
	}
	return false
}

type testOptions struct {
	path           string
	format         string
	filter         *regexp.Regexp
	isolated       bool
	allowEmpty     bool
	single         string
	showHelp       bool
	coverage       bool
	coverageFormat string
	profile        bool
	timeout        time.Duration // per test, --isolated only; 0 = none
}

// testValuedFlags take a value, as `--flag=VALUE` or `--flag VALUE` (the form
// every other subcommand accepts). `--coverage` is not among them: its value
// is optional, so `--coverage json` would read as a file named json.
var testValuedFlags = map[string]bool{
	"--format": true, "--filter": true, "--timeout": true, "--testing-single": true,
}

// joinTestFlagValues rewrites `--flag VALUE` into `--flag=VALUE` for the
// valued flags, so the parser below sees one form. A valued flag with nothing
// after it is a usage error.
func joinTestFlagValues(args []string) ([]string, error) {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if testValuedFlags[a] {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("%s needs a value", a)
			}
			out = append(out, a+"="+args[i+1])
			i++
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

func parseTestArgs(args []string) (testOptions, bool) {
	opts := testOptions{format: "text", coverageFormat: "text"}
	args, err := joinTestFlagValues(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "jennifer test: %v\n", err)
		testUsage(os.Stderr)
		return opts, false
	}
	var positionals []string
	for _, a := range args {
		switch {
		case a == "-h" || a == "--help":
			opts.showHelp = true
			return opts, true
		case a == "--coverage":
			opts.coverage = true
		case a == "--profile":
			opts.profile = true
		case strings.HasPrefix(a, "--coverage="):
			opts.coverage = true
			opts.coverageFormat = strings.TrimPrefix(a, "--coverage=")
		case strings.HasPrefix(a, "--format="):
			opts.format = strings.TrimPrefix(a, "--format=")
		case strings.HasPrefix(a, "--filter="):
			re, err := regexp.Compile(strings.TrimPrefix(a, "--filter="))
			if err != nil {
				fmt.Fprintf(os.Stderr, "jennifer test: invalid --filter regex: %v\n", err)
				return opts, false
			}
			opts.filter = re
		case a == "--isolated":
			if !canSpawnSelf {
				fmt.Fprintln(os.Stderr, "jennifer test: --isolated starts a process per test, which the constrained (TinyGo) build cannot do; use the default `jennifer` binary")
				return opts, false
			}
			opts.isolated = true
		case a == "--allow-empty":
			opts.allowEmpty = true
		case strings.HasPrefix(a, "--timeout="):
			ms, err := strconv.ParseInt(strings.TrimPrefix(a, "--timeout="), 10, 64)
			if err != nil || ms < 1 || ms > int64(24*time.Hour/time.Millisecond) {
				fmt.Fprintf(os.Stderr, "jennifer test: --timeout takes milliseconds from 1 to 86400000, got %q\n", strings.TrimPrefix(a, "--timeout="))
				return opts, false
			}
			opts.timeout = time.Duration(ms) * time.Millisecond
		case strings.HasPrefix(a, "--testing-single="):
			opts.single = strings.TrimPrefix(a, "--testing-single=")
		case a == "-" || !strings.HasPrefix(a, "-"):
			positionals = append(positionals, a)
		default:
			fmt.Fprintf(os.Stderr, "jennifer test: unknown flag %q\n", a)
			testUsage(os.Stderr)
			return opts, false
		}
	}
	switch opts.format {
	case "text", "tap", "junit":
	default:
		fmt.Fprintf(os.Stderr, "jennifer test: unknown --format %q (want text, tap, or junit)\n", opts.format)
		return opts, false
	}
	switch opts.coverageFormat {
	case "text", "json":
	default:
		fmt.Fprintf(os.Stderr, "jennifer test: unknown --coverage format %q (want text or json)\n", opts.coverageFormat)
		return opts, false
	}
	// A test running in this process cannot be stopped from outside; a
	// subprocess can.
	if opts.timeout > 0 && !opts.isolated {
		fmt.Fprintln(os.Stderr, "jennifer test: --timeout needs --isolated (a test in the shared interpreter cannot be stopped)")
		return opts, false
	}
	// --coverage and --profile run in process (they override --isolated), so a
	// timeout there would be silently dropped.
	if opts.timeout > 0 && (opts.coverage || opts.profile) {
		fmt.Fprintln(os.Stderr, "jennifer test: --timeout cannot be combined with --coverage or --profile, which run the tests in process")
		return opts, false
	}
	if len(positionals) != 1 {
		fmt.Fprintln(os.Stderr, "jennifer test: expected exactly one source file")
		testUsage(os.Stderr)
		return opts, false
	}
	opts.path = positionals[0]
	// Each isolated test is a subprocess that reads the file again; stdin is
	// read once, by this process.
	if opts.isolated && opts.path == "-" {
		fmt.Fprintln(os.Stderr, "jennifer test: --isolated cannot read the source from stdin (-); pass a file")
		return opts, false
	}
	return opts, true
}

func testUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: jennifer test [--filter=REGEX] [--format=text|tap|junit] [--isolated [--timeout=MS]] [--allow-empty] [--coverage[=text|json]] [--profile] <file.j>")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Discover and run the test functions in a Jennifer source file.")
	fmt.Fprintln(w, "  default            run functions whose name starts with `test`")
	fmt.Fprintln(w, "  --filter=REGEX     of those, run only the ones whose name matches the regex")
	fmt.Fprintln(w, "  --format=FMT       text (default), tap, or junit report")
	fmt.Fprintln(w, "  --isolated         run each test in a fresh interpreter subprocess")
	fmt.Fprintln(w, "  --timeout=MS       with --isolated: fail a test still running after MS ms")
	fmt.Fprintln(w, "  --allow-empty      exit 0 when no test function is found (default: exit 2)")
	fmt.Fprintln(w, "  --coverage[=FMT]   also report statement coverage: text (default) or json")
	fmt.Fprintln(w, "                     (json owns stdout; the test report moves to stderr)")
	fmt.Fprintln(w, "  --profile          also write the statement profile (hits + time per")
	fmt.Fprintln(w, "                     source position, as `jennifer profile`) to stderr")
	fmt.Fprintln(w, "  setUp / tearDown functions, if present, run around each test")
	fmt.Fprintln(w, "Exit: 0 all pass, 1 failures, 2 runner error or no tests found.")
}
