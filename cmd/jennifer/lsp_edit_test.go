// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import "testing"

// minimalEdit's one edit, applied to old, gives new: also when old is a
// prefix of new (the formatter adding the final newline) or the other way
// round, at a multi-byte character and after a CR.
func TestMinimalEditApplies(t *testing.T) {
	for _, tc := range []struct{ old, new string }{
		{"def x as int init 1;", "def x as int init 1;\n"},
		{"def s as string init \"é\";", "def s as string init \"é\";\n"},
		{"a\r\nb", "a\r\nb\r\n"},
		{"a\r\nb\r\n", "a\r\nc\r\n"},
		{"a\nb\n", "a\n"},
		{"x é y\n", "x è y\n"},
		{"", "a\n"},
		{"a\n", ""},
	} {
		for _, utf8 := range []bool{false, true} {
			ix := textIndex{text: tc.old, lines: lineStarts(tc.old), utf8: utf8}
			edits := minimalEdit(ix, tc.old, tc.new)
			if len(edits) != 1 {
				t.Fatalf("%q -> %q: %d edits", tc.old, tc.new, len(edits))
			}
			e := edits[0]
			a := ix.offset(ix.fromLSP(e.Range.Start))
			b := ix.offset(ix.fromLSP(e.Range.End))
			if got := tc.old[:a] + e.NewText + tc.old[b:]; got != tc.new {
				t.Errorf("%q -> %q (utf8 %v): edit %+v gives %q", tc.old, tc.new, utf8, e, got)
			}
		}
	}
}
