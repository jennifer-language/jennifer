// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"strings"
	"testing"
)

// foldedStringBytes sums the folded strings held anywhere in e.
func foldedStringBytes(e Expr) int {
	b, ok := e.(*BinaryExpr)
	if !ok {
		return 0
	}
	n := foldedStringBytes(b.Left) + foldedStringBytes(b.Right)
	if s, ok := litString(b.Folded); ok {
		n += len(s)
	}
	return n
}

// A chain keeps one folded string, whichever way it nests.
func TestFoldedChainKeepsOneString(t *testing.T) {
	const parts, size = 400, 64
	lit := `"` + strings.Repeat("a", size) + `"`
	for name, src := range map[string]string{
		"left":  lit + strings.Repeat(" + "+lit, parts-1),
		"right": strings.Repeat(lit+" + (", parts-1) + lit + strings.Repeat(")", parts-1),
	} {
		e := firstStmtExpr(t, mustResolve(t, "def s as string init "+src+";"))
		s, ok := litString(e.(*BinaryExpr).Folded)
		if !ok || len(s) != parts*size {
			t.Fatalf("%s: folded %d bytes, want %d", name, len(s), parts*size)
		}
		if n := foldedStringBytes(e); n != parts*size {
			t.Errorf("%s: the chain holds %d folded bytes, want %d", name, n, parts*size)
		}
	}
}

// The part of a chain below a non-literal operand stays folded, and a string
// compared with another folds to the bool.
func TestFoldStringPrefix(t *testing.T) {
	prog := mustResolve(t, `def x as string init "c"; def s as string init "a" + "b" + $x; def b as bool init "a" + "b" == "ab";`)
	top := prog.TopLevel[1].(*DefineStmt).InitExpr.(*BinaryExpr)
	if s, _ := litString(top.Left.(*BinaryExpr).Folded); s != "ab" || top.Folded != nil {
		t.Errorf("prefix folded to %q, whole to %v", s, top.Folded)
	}
	if v, ok := litBool(prog.TopLevel[2].(*DefineStmt).InitExpr.(*BinaryExpr).Folded); !ok || !v {
		t.Error("comparison not folded to true")
	}
}

// Past the program's total the strings are left to the runtime.
func TestFoldTotalCap(t *testing.T) {
	r := &resolver{foldedBytes: maxFoldTotalBytes}
	b := &BinaryExpr{Op: OpAdd, Left: &StringLit{Value: "a"}, Right: &StringLit{Value: "b"}}
	if r.foldBinary(b); b.Folded != nil {
		t.Errorf("folded %v past the cap", b.Folded)
	}
	r.foldedBytes = 0
	if r.foldBinary(b); b.Folded == nil || r.foldedBytes != 2 {
		t.Errorf("folded %v, counted %d", b.Folded, r.foldedBytes)
	}
}
