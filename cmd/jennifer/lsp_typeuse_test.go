// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sharedNames gives a struct, a function, a field, a parameter and two enums'
// variants the same name, which the language allows.
const sharedNames = `use io;
def struct Circle { r as int };
def struct Box { Circle as int, all as list of Circle };
def enum Shape { Circle, Square };
def enum Other { Circle, Dot };
func Circle(Circle as int) as int { return $Circle; }
func none[T]() as list of T { def x as list of T init []; return $x; }
func area(s as Shape, o as Other) as int {
    def c as Circle init Circle{r: 1 + len(none[Circle]())};
    match ($s) {
        when Circle { return $c.r; }
        when Square { return 2; }
    }
    match ($o) {
        when Circle { return Circle(3); }
        when Dot { return 4; }
    }
    return 0;
}
def b as Box init Box{Circle: 1, all: [Circle{r: 2}]};
io.printf("%d %d {$b.Circle}\n", area(Shape.Circle, Other.Dot), $b.Circle);
`

func TestLSPRenameSharedName(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	uri, _ := c.open(filepath.Join(dir, "a.j"), sharedNames)
	rename := func(needle string, off int) string {
		t.Helper()
		edit := decode[lspWorkspaceEdit](t, c.request("textDocument/rename", map[string]any{
			"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, sharedNames, needle, 0, off, false), "newName": "Disc"}))
		return applyEdits(t, sharedNames, edit.Changes[uri])
	}
	asStruct := strings.NewReplacer(
		"struct Circle", "struct Disc", "list of Circle", "list of Disc", "c as Circle", "c as Disc",
		"init Circle{", "init Disc{", "none[Circle]", "none[Disc]", "[Circle{r", "[Disc{r").Replace(sharedNames)
	if got := rename("struct Circle", 8); got != asStruct {
		t.Errorf("rename the struct at its declaration:\n%s", got)
	}
	if got := rename("c as Circle", 6); got != asStruct {
		t.Errorf("rename the struct at a use:\n%s", got)
	}
	asFunc := strings.NewReplacer("func Circle", "func Disc", "return Circle(3)", "return Disc(3)").Replace(sharedNames)
	if got := rename("func Circle", 6); got != asFunc {
		t.Errorf("rename the function:\n%s", got)
	}
	// A variant is not renamed, and its own uses are those of its enum.
	if _, e := c.call("textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, sharedNames, "Shape { Circle", 0, 9, false), "newName": "Disc"}); e == nil {
		t.Error("renaming a variant at its declaration was not refused")
	}
	for _, tc := range []struct {
		needle string
		off    int
		want   int
	}{
		{"Shape { Circle", 9, 3},
		{"when Circle { return $c", 6, 3},
		{"when Circle { return Circle", 6, 2},
	} {
		got := decode[[]lspLocation](t, c.request("textDocument/references", map[string]any{
			"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, sharedNames, tc.needle, 0, tc.off, false),
			"context": map[string]any{"includeDeclaration": true}}))
		if len(got) != tc.want {
			t.Errorf("references at %q: %d, want %d: %+v", tc.needle, len(got), tc.want, got)
		}
	}
}

// A conversion on a long line gives the same positions with and without the
// line's marks.
func TestLSPTextIndexMarks(t *testing.T) {
	line := strings.Repeat("aé𝄞b, ", 400)
	text := "\uFEFFx\n" + line + "\r\n" + line
	for _, u8 := range []bool{false, true} {
		plain := textIndex{text: text, lines: lineStarts(text), utf8: u8}
		marked := plain
		marked.marks = lineMarks{}
		for ln := 0; ln <= 4; ln++ {
			for col := 0; col < 2420; col += 7 {
				if a, b := plain.toLSP(ln, col), marked.toLSP(ln, col); a != b {
					t.Fatalf("toLSP(%d, %d): %v, want %v", ln, col, b, a)
				}
				if a, b := plain.offset(ln, col), marked.offset(ln, col); a != b {
					t.Fatalf("offset(%d, %d): %d, want %d", ln, col, b, a)
				}
				p := lspPosition{Line: ln, Character: col}
				al, ac := plain.fromLSP(p)
				if bl, bc := marked.fromLSP(p); al != bl || ac != bc {
					t.Fatalf("fromLSP(%v): %d:%d, want %d:%d", p, bl, bc, al, ac)
				}
			}
		}
		for off := 0; off <= len(text); off += 5 {
			al, ac := plain.posAt(off)
			if bl, bc := marked.posAt(off); al != bl || ac != bc {
				t.Fatalf("posAt(%d): %d:%d, want %d:%d", off, bl, bc, al, ac)
			}
		}
	}
}

func TestLSPSemanticTokensLongLine(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	uri, _ := c.open(filepath.Join(dir, "a.j"), "def xs as list of int init ["+strings.Repeat("1, ", 20000)+"1];\n")
	start := time.Now()
	c.request("textDocument/semanticTokens/full", map[string]any{"textDocument": map[string]any{"uri": uri}})
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("a line of 40,000 tokens took %v", d)
	}
}
