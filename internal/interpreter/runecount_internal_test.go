// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"testing"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// Slices and concatenations carry the rune count over from their operands
// instead of recounting; the count must still equal a fresh count, including
// where invalid UTF-8 on both sides of a `+` joins into one rune.
func TestDerivedStringsKeepExactRuneCounts(t *testing.T) {
	in := New()
	pairs := [][2]string{
		{"abc", "def"},
		{"grüß", "€x"},
		{"\xe2\x82", "\xac"}, // the halves of "€"
		{"a\xe2", "\x82\xacb"},
		{"", "\x80"},
		{"ü", ""},
	}
	for _, p := range pairs {
		v, err := in.evalArithmetic(parser.OpAdd, runtime.StringVal(p[0]), runtime.StringVal(p[1]), "", 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := v.RuneLen(), utf8.RuneCountInString(p[0]+p[1]); got != want || !v.RuneCountCached() && want != 0 {
			t.Errorf("%q + %q: rune count %d, want %d", p[0], p[1], got, want)
		}
	}
	for _, s := range []string{"abcdef", "grüß€x"} {
		n := utf8.RuneCountInString(s)
		for lo := 0; lo <= n; lo++ {
			for hi := lo; hi <= n; hi++ {
				src := `def s as string init "` + s + `"; def t as string init $s[` + itoa(lo) + `..` + itoa(hi) + `];`
				prog, err := parser.Parse(src)
				if err != nil {
					t.Fatal(err)
				}
				in := New()
				if err := in.Run(prog); err != nil {
					t.Fatal(err)
				}
				b, _ := in.global.Get("t")
				if got, want := b.RuneLen(), utf8.RuneCountInString(b.Str()); got != want {
					t.Errorf("%q[%d..%d]: rune count %d, want %d", s, lo, hi, got, want)
				}
			}
		}
	}
}

func itoa(n int) string { return string(rune('0' + n)) }

// matchLitFields pairs literal fields with declared ones in any order and
// names the first unknown field; fieldIndex survives a hint left by another
// struct shape.
func TestLiteralPairingAndFieldHints(t *testing.T) {
	decls := []parser.StructField{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	lits := []parser.StructLitField{{Name: "c"}, {Name: "a"}}
	idx, unknown := matchLitFields(lits, decls, make([]int, 0, 1))
	if unknown != nil || len(idx) != 3 || idx[0] != 1 || idx[1] != -1 || idx[2] != 0 {
		t.Fatalf("pairing = %v, unknown %v", idx, unknown)
	}
	_, unknown = matchLitFields([]parser.StructLitField{{Name: "a"}, {Name: "z"}}, decls, nil)
	if unknown == nil || unknown.Name != "z" {
		t.Fatalf("unknown field = %v, want z", unknown)
	}
	fields := []runtime.StructField{{Name: "x"}, {Name: "y"}}
	hint := int32(7) // out of range, from a wider struct
	if k := fieldIndex(fields, "y", &hint); k != 1 || hint != 1 {
		t.Fatalf("fieldIndex = %d, hint %d", k, hint)
	}
	hint = 0 // in range, wrong name
	if k := fieldIndex(fields, "y", &hint); k != 1 {
		t.Fatalf("fieldIndex with a stale hint = %d", k)
	}
	if k := fieldIndex(fields, "q", &hint); k != -1 {
		t.Fatalf("fieldIndex of a missing field = %d", k)
	}
}
