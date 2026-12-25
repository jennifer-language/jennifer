// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// An enum named in capitals parses as a constant whose field is taken; neither
// the constant check nor the module member check may report it.
func TestEnumNamedInCapitals(t *testing.T) {
	mod, err := parser.Parse(`export def enum RGB { Red, Mix { v as int } }; def enum HID { A };`)
	if err != nil {
		t.Fatal(err)
	}
	cfg := lint.DefaultConfig()
	cfg.Modules = map[string]*parser.Program{"m": mod}
	const head = `import "./m.j" as m; def enum CMY { Cyan };
`
	for _, c := range []struct {
		src  string
		want int
	}{
		{`def a as CMY init CMY.Cyan;`, 0},
		{`def a as m.RGB init m.RGB.Red;`, 0},
		{`def a as m.RGB init m.RGB.Mix{v: 1};`, 0},
		{`def a as int init NOPE.x;`, 1},
		{`def a as int init m.HID.A;`, 1},
		{`def a as int init m.NOPE.x;`, 1},
	} {
		if got := lintSrc(t, head+c.src, only("L108", "L114"), cfg); len(got) != c.want {
			t.Errorf("%s: %d findings, want %d: %v", c.src, len(got), c.want, got)
		}
	}
}
