// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"strings"
	"testing"
)

// The bytes re-lexed from interpolation slots are bounded per file, however
// many strings they are spread over.
func TestSlotBudgetPerFile(t *testing.T) {
	const depth = 8
	nested := func(payload int) string {
		return strings.Repeat(`"{`, depth) + `'` + strings.Repeat("a", payload) + `'` + strings.Repeat(`}"`, depth)
	}
	one := "def s as string init " + nested(60_000) + ";\n" // re-lexes about 0.5 MB
	if _, err := Parse(one); err != nil {
		t.Fatalf("one string: %v", err)
	}
	_, err := Parse(strings.Repeat(one, 20))
	if err == nil || !strings.Contains(err.Error(), "nested string interpolation re-lexes more than") {
		t.Fatalf("twenty strings: %v", err)
	}
	// Slots that do not nest never reach the bound.
	flat := "def s as string init \"{'" + strings.Repeat("a", 60_000) + "'}\";\n"
	if _, err := Parse(strings.Repeat(flat, 60)); err != nil {
		t.Fatalf("flat slots: %v", err)
	}
}
