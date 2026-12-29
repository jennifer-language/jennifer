// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix && !tinygo

package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lexer"
)

// fmt: a binary `-` after a keyword-named field, the indent before a blank
// line, CR in comments, an empty file, a comment inside a for header.
func TestFmtEdgeCases(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"minus after a keyword field",
			"def x as int init $p.len - 1;\ndef y as int init $p.list - $p.len - 2;\n",
			"def x as int init $p.len - 1;\ndef y as int init $p.list - $p.len - 2;\n"},
		{"no spaces on a blank line",
			"func f() {\n    # note\n\n    return 1;\n}\n",
			"func f() {\n    # note\n\n    return 1;\n}\n"},
		{"CRLF comments",
			"# comment\r\n/* blk\r\n c */\r\ndef x as int init 1;\r\n",
			"# comment\n/* blk\n c */\ndef x as int init 1;\n"},
		{"empty file", "", ""},
		{"comment in a for header",
			"func f() {\n    for (def i as int init 0; # c\n        $i < 3; $i = $i + 1) {\n    }\n}\n",
			"func f() {\n    for (def i as int init 0; # c\n        $i < 3; $i = $i + 1) {\n    }\n}\n"},
	}
	for _, c := range cases {
		if got := fmtSource(t, c.src); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// fmt -w refuses a hard-linked file: the atomic rename would detach the
// other links, which would keep the old text.
func TestFmtRefusesHardLinkedFile(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.j"), filepath.Join(dir, "b.j")
	if err := os.WriteFile(a, []byte("def x as int init 1 ;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(a, b); err != nil {
		t.Skip("no hard links here")
	}
	if code := runFmt([]string{"-w", a}); code == 0 {
		t.Error("fmt -w on a hard-linked file succeeded")
	}
	if got, _ := os.ReadFile(b); string(got) != "def x as int init 1 ;\n" {
		t.Errorf("the other link changed: %q", got)
	}
}

// A failed write to stdout is a failure, not a success.
func TestCheckedStdoutFails(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	old := stdout
	defer func() { stdout = old }()
	stdout = &checkedWriter{w: w}
	_, _ = io.WriteString(stdout, "x")
	w.Close()
	if code := exitChecked("fmt", 0); code != 2 {
		t.Errorf("exit = %d after a failed write, want 2", code)
	}
}

// Argument strictness: an explicit empty --env, -I as run takes it in serve,
// and nothing but a verbose flag after version.
func TestArgumentStrictness(t *testing.T) {
	for _, args := range [][]string{{"--env=", "x.j"}, {"--env", "", "x.j"}} {
		if _, _, _, _, _, _, err := parseRunArgs(args); err == nil {
			t.Errorf("run %q accepted", args)
		}
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "app.j")
	if err := os.WriteFile(file, []byte("def x as int init 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, f, err := parseServeArgs([]string{"-I=inc", file}); err != nil || len(f.includes) != 1 || f.includes[0] != "inc" {
		t.Errorf("serve -I=inc: %v, includes %q", err, f.includes)
	}
	if _, _, _, err := parseServeArgs([]string{"-Iinc", file}); err == nil {
		t.Error("serve -Iinc accepted (run refuses it)")
	}
	bin := profileBinary(t)
	for _, args := range [][]string{{"version", "extra"}, {"-v", "-x"}, {"version", "-v", "-v"}} {
		var ee *exec.ExitError
		if err := exec.Command(bin, args...).Run(); !errors.As(err, &ee) || ee.ExitCode() != 2 {
			t.Errorf("jennifer %q: %v, want exit 2", args, err)
		}
	}
}

// REPL input: an open `[`, string or block comment reads another line; a
// multi-line submission enters history line by line.
func TestReplContinuesOpenInput(t *testing.T) {
	toks, err := lexer.TokenizeWithFile("def xs as list of int init [\n{\"a\": 1}\n", "<repl>")
	if err != nil {
		t.Fatal(err)
	}
	var st inputState
	st.add(toks)
	if st.complete() {
		t.Error("an open `[` ending in `}` was taken as complete")
	}
	for _, src := range []string{"def s as string init 'a\n", "/* open\n"} {
		_, err := lexer.TokenizeWithFile(src, "<repl>")
		var le *lexer.LexError
		if !errors.As(err, &le) || !le.AtEOF {
			t.Errorf("%q: %v, want an error at the end of input", src, err)
		}
	}
	h := newReplHistory()
	h.Add("if (true) {\n1;\n}")
	if len(h.entries) != 3 || strings.Contains(strings.Join(h.entries, ""), "\n") {
		t.Errorf("history entries = %q, want one per line", h.entries)
	}
}

// Leading unmatched closers do not buy openers past fmt's nesting cap.
func TestFmtNestingCapIgnoresLeadingClosers(t *testing.T) {
	n := 3000
	src := strings.Repeat("}", n) + strings.Repeat("{", n) + "\n" + strings.Repeat("}", n)
	toks, err := lexer.TokenizeWithFile(src, "x.j")
	if err != nil {
		t.Fatal(err)
	}
	if _, deep := tooDeepBracket(toks); !deep {
		t.Error("3000 openers after 3000 closers passed the nesting cap")
	}
}

// A CRLF shebang loses its CR (the kernel would look for `jennifer\r`).
func TestFmtShebangCRLF(t *testing.T) {
	got := fmtSource(t, "#!/usr/bin/env jennifer\r\nuse io;\r\n")
	if strings.Contains(got, "\r") {
		t.Errorf("CR kept: %q", got)
	}
}

// --timeout is refused where the tests run in process.
func TestTimeoutRefusedInProcess(t *testing.T) {
	for _, args := range [][]string{
		{"--isolated", "--timeout=100", "--coverage", "x_test.j"},
		{"--isolated", "--timeout=100", "--profile", "x_test.j"},
	} {
		if _, ok := parseTestArgs(args); ok {
			t.Errorf("%q accepted", args)
		}
	}
}

// A valued flag takes `--flag VALUE` as well as `--flag=VALUE`, as in every
// other subcommand; a valued flag with nothing after it is refused.
func TestTestFlagsTakeASeparateValue(t *testing.T) {
	joined, ok := parseTestArgs([]string{"--format=tap", "--filter=Pass", "--isolated", "--timeout=500", "x_test.j"})
	if !ok {
		t.Fatal("the = form was refused")
	}
	spaced, ok := parseTestArgs([]string{"--format", "tap", "--filter", "Pass", "--isolated", "--timeout", "500", "x_test.j"})
	if !ok {
		t.Fatal("the space form was refused")
	}
	if spaced.format != joined.format || spaced.filter.String() != joined.filter.String() ||
		spaced.timeout != joined.timeout || spaced.path != joined.path {
		t.Errorf("forms differ: %+v vs %+v", spaced, joined)
	}
	for _, args := range [][]string{{"x_test.j", "--filter"}, {"x_test.j", "--format"}} {
		if _, ok := parseTestArgs(args); ok {
			t.Errorf("%q accepted", args)
		}
	}
}

// The error-context line cache rereads a file that changed on disk.
func TestContextLineSeesAnEditedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.j")
	if err := os.WriteFile(path, []byte("one\nold line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := contextLine(path, "", 2); got != "old line" {
		t.Fatalf("first read: %q", got)
	}
	if err := os.WriteFile(path, []byte("one\nthe new, longer line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := contextLine(path, "", 2); got != "the new, longer line" {
		t.Errorf("after the edit: %q", got)
	}
}

// An empty directory value is refused, in either spelling, by run and serve.
func TestEmptyDirFlagsRefused(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x.j")
	if err := os.WriteFile(file, []byte("def x as int init 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Every subcommand taking a directory flag, each flag in both forms
	// and with its value missing.
	var empty [][]string
	for _, flag := range []string{"--vendor", "--sysmoddir", "-I"} {
		empty = append(empty, []string{flag + "=", file}, []string{flag, "", file}, []string{flag})
	}
	parsers := map[string]func([]string) bool{
		"run":     func(a []string) bool { _, _, _, _, _, _, err := parseRunArgs(a); return err == nil },
		"serve":   func(a []string) bool { _, _, _, err := parseServeArgs(a); return err == nil },
		"lint":    func(a []string) bool { _, ok := parseLintArgs(a); return ok },
		"debug":   func(a []string) bool { _, ok := parseDebugArgs(a); return ok },
		"profile": func(a []string) bool { _, ok := parseProfileArgs(a); return ok },
		"fix":     func(a []string) bool { _, ok := parseFixArgs(a); return ok },
		// lsp takes lint's flags and no file; it refuses before reading
		// stdin, and is called only with values it refuses.
		"lsp": func(a []string) bool {
			if len(a) > 1 && a[len(a)-1] == file {
				a = a[:len(a)-1]
			}
			return runLSP(a) != 2
		},
	}
	for cmd, accepted := range parsers {
		for _, args := range empty {
			if accepted(args) {
				t.Errorf("%s %q: accepted, want a usage error", cmd, args)
			}
		}
		if cmd != "lsp" && !accepted([]string{"--vendor=v", "--sysmoddir", "s", "-I", "i", file}) {
			t.Errorf("%s with values refused", cmd)
		}
	}
	// The path flags naming a file.
	for _, args := range [][]string{{"--commands=", file}, {"--commands", "", file}} {
		if _, ok := parseDebugArgs(args); ok {
			t.Errorf("debug %q accepted", args)
		}
	}
	for _, args := range [][]string{{"--out=", file}, {"--out", "", file}} {
		if _, ok := parseProfileArgs(args); ok {
			t.Errorf("profile %q accepted", args)
		}
	}
	if _, _, f, err := parseServeArgs([]string{"--vendor=v", "--sysmoddir", "s", file}); err != nil || f.vendor != "v" || f.sysmoddir != "s" {
		t.Errorf("serve with values: %+v, %v", f, err)
	}
}
