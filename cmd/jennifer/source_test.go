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
