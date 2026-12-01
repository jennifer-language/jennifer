// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/limits"
)

// An entry source has the size cap an included file has: readSource refuses a
// file over limits.MaxSourceBytes from its stat, before reading it.
func TestReadSourceRefusesOversizedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.j")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// A sparse file: the size is what the cap looks at, no data is written.
	if err := f.Truncate(limits.MaxSourceBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := readSource(path); err == nil || !strings.Contains(err.Error(), "source is too large") {
		t.Fatalf("expected the source size error, got %v", err)
	}
	small := filepath.Join(t.TempDir(), "small.j")
	if err := os.WriteFile(small, []byte("use io;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := readSource(small); err != nil || string(b) != "use io;\n" {
		t.Fatalf("small file: %q, %v", b, err)
	}
}

// fmt refuses bracket nesting past the parser's cap instead of indenting every
// line inside it, which grows the output with the square of the depth.
func TestFmtRefusesDeepNesting(t *testing.T) {
	deep := strings.Repeat("if (true) { ", limits.MaxNestingDepth+1) + strings.Repeat("} ", limits.MaxNestingDepth+1)
	toks, err := lexer.TokenizeWithFile(deep, "<test>")
	if err != nil {
		t.Fatal(err)
	}
	if _, too := tooDeepBracket(toks); !too {
		t.Fatal("nesting past the cap should be refused")
	}
	ok := strings.Repeat("if (true) { ", 50) + strings.Repeat("} ", 50)
	if toks, err = lexer.TokenizeWithFile(ok, "<test>"); err != nil {
		t.Fatal(err)
	}
	if _, too := tooDeepBracket(toks); too {
		t.Fatal("nesting of 50 should format")
	}
}

// profile --out is checked before the run: never the program's own source,
// and a path that cannot be created fails before the program runs.
func TestProfileOutCheckedFirst(t *testing.T) {
	dir := t.TempDir()
	prog := filepath.Join(dir, "p.j")
	if err := os.WriteFile(prog, []byte("use io;\nio.printf(\"ran\\n\");\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runProfile([]string{"--out", prog, prog}); code != 2 {
		t.Errorf("--out the source: exit %d, want 2", code)
	}
	if b, _ := os.ReadFile(prog); !strings.Contains(string(b), "io.printf") {
		t.Fatal("the source was overwritten")
	}
	if code := runProfile([]string{"--out", filepath.Join(dir, "missing", "p.txt"), prog}); code != 2 {
		t.Errorf("--out in a missing dir: exit %d, want 2", code)
	}
}

// test --timeout needs --isolated; lint --checks must name an ID, once.
func TestTimeoutAndChecksFlags(t *testing.T) {
	if _, ok := parseTestArgs([]string{"--timeout=100", "x_test.j"}); ok {
		t.Error("--timeout without --isolated should be refused")
	}
	if _, ok := parseTestArgs([]string{"--timeout=0", "--isolated", "x_test.j"}); ok {
		t.Error("--timeout=0 should be refused")
	}
	for _, args := range [][]string{{"--checks=", "x.j"}, {"--checks=,,", "x.j"}, {"--checks=L101", "--checks=L102", "x.j"}} {
		if _, ok := parseLintArgs(args); ok {
			t.Errorf("lint %v should be refused", args)
		}
	}
}
