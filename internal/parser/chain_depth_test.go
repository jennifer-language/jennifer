// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"strings"
	"testing"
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
