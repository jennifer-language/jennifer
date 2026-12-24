// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// `$g = N{kids: [$g]}` on a global takes $g's value instead of copying it, so
// building a chain stays linear, unless something else in the literal may
// write $g first.
func TestGlobalLiteralMoveMarks(t *testing.T) {
	const pre = `def struct N { kids as list of N, n as int };
def g as N init N{kids: [], n: 0};
func reads() { return $g.n; }
func writes() { $g.n = 5; return 1; }
func pure(x as int) { return $x + 1; }
`
	for src, want := range map[string]bool{
		`$g = N{kids: [$g], n: 1};`:        true,
		`$g = N{kids: [$g], n: pure(1)};`:  true,
		`$g = N{kids: [$g], n: writes()};`: false,
	} {
		prog, err := parser.Parse(pre + src)
		if err != nil {
			t.Fatal(err)
		}
		if err := New().Run(prog); err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		found := false
		parser.Inspect(prog, func(n parser.Node) bool {
			st, ok := n.(*parser.AssignStmt)
			if !ok {
				return true
			}
			parser.Inspect(st.Value, func(n parser.Node) bool {
				if v, ok := n.(*parser.VarExpr); ok && v.Name == "g" {
					found = true
					if v.Move != want || v.MoveGlobal != want {
						t.Errorf("%s: Move %v, MoveGlobal %v, want %v", src, v.Move, v.MoveGlobal, want)
					}
				}
				return true
			})
			return true
		})
		if !found {
			t.Errorf("%s: no read of $g found", src)
		}
	}
}
