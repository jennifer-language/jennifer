// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/limits"
)

// A field chain's nesting charge ends with the chain, so the same expression
// is accepted as an initializer and as an expression statement.
func TestChainDepthIsTheSameInEveryPosition(t *testing.T) {
	chain := "$x" + strings.Repeat(".a", 990)
	parens := strings.Repeat("(", 20) + "1" + strings.Repeat(")", 20)
	head := "def struct S { a as int };\ndef x as S init S{a: 1};\n"
	for _, src := range []string{
		head + "def y as int init " + chain + " + " + parens + ";\n",
		head + chain + " + " + parens + ";\n",
	} {
		if _, err := Parse(src); err != nil {
			t.Errorf("%s...: %v", src[len(head):len(head)+30], err)
		}
	}
	if _, err := Parse(head + "$x" + strings.Repeat(".a", 1001) + ";\n"); err == nil {
		t.Error("a 1001-suffix chain was accepted")
	}
}

// A block inside an interpolation slot counts on from the nesting around
// the string, so slots within slots do not multiply the cap.
func TestSlotNestingCountsOn(t *testing.T) {
	blocks := func(n int, inner string) string {
		return strings.Repeat("if (true) {", n) + inner + strings.Repeat("}", n)
	}
	nested := func(per int) string {
		inner := `"{func() as string { ` + blocks(per, `return "x";`) + ` }}"`
		return blocks(per, "$s = "+inner+";")
	}
	half := limits.MaxNestingDepth / 2
	if _, err := Parse(nested(half - 10)); err != nil {
		t.Errorf("below the cap: %v", err)
	}
	if _, err := Parse(nested(half + 10)); err == nil || !strings.Contains(err.Error(), "nesting exceeds") {
		t.Errorf("blocks past the cap in total: got %v", err)
	}
}
