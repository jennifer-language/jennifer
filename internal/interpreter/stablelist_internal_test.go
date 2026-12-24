// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// stampStableLists marks a `lists` callback call when the callback cannot
// write the list, so that the copy is made only where it is needed.
func TestStampStableLists(t *testing.T) {
	const head = `use lists;
		def g as list of int init [1, 2];
		def k as int init 0;
		func pure(x as int) { return $x; }
		func other(x as int) { $k = $k + 1; return $x; }
		func writes(x as int) { $g[0] = 9; return $x; }
		func calls(x as int) { return writes($x); }
		func getG() { return $g; }
		def held as func init pure;
	`
	cases := []struct {
		call string
		want bool
	}{
		{`lists.map($g, pure);`, true},
		{`lists.map($g, other);`, true},
		{`lists.map($g, func(x as int) { return $x; });`, true},
		{`lists.map([1, 2], writes);`, true},
		{`lists.map(getG(), pure);`, true},
		{`lists.map($g, writes);`, false},
		{`lists.map($g, calls);`, false},
		{`lists.map(getG(), other);`, false},
		{`lists.map($g, func(x as int) { $g[0] = 9; return $x; });`, false},
		{`lists.map($g, $held);`, false},
	}
	for _, c := range cases {
		prog, err := parser.Parse(head + c.call)
		if err != nil {
			t.Fatalf("%s: parse: %v", c.call, err)
		}
		in := New()
		in.RegisterNamespaced("lists", "map", func(runtime.BuiltinCtx, []runtime.Value) (runtime.Value, error) {
			return runtime.Null(), nil
		})
		if err := in.Run(prog); err != nil {
			t.Fatalf("%s: run: %v", c.call, err)
		}
		call := prog.TopLevel[len(prog.TopLevel)-1].(*parser.ExprStmt).Expr.(*parser.QualifiedCallExpr)
		if call.StableList != c.want {
			t.Errorf("%s: StableList = %v, want %v", c.call, call.StableList, c.want)
		}
	}
}
