// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package encodinglib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
)

// fromText reads only the ascii85 text toText writes.
func TestASCII85Canonical(t *testing.T) {
	for _, s := range []string{"", "z", "zz", "5l", "87cURD]i,\"Ebo80", "s8W-!", "!!"} {
		b, err := textDecode("ascii85", s)
		if err != nil {
			t.Errorf("%q: %v", s, err)
			continue
		}
		if back, _ := textEncode("ascii85", b); back != s {
			t.Errorf("%q came back as %q", s, back)
		}
	}
	for _, s := range []string{
		"!!!!!",         // z
		"5m",            // spare bits of the last group
		"!! !!!", "zz ", // a space
		"z\n", "ab\tcde", // white space
		"ab\u0001cde", "z\x00", // control bytes
		"s8W-\"", "uuuuu", // past 2^32-1
		"!", "!!z", "v", // no ascii85 at all
	} {
		if b, err := textDecode("ascii85", s); dataerr.KindOf(err) != dataKind {
			t.Errorf("%q: %x, %v; want kind %q", s, b, err, dataKind)
		}
	}
}
