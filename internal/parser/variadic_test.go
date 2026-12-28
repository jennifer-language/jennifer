// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"strings"
	"testing"
)

func TestVariadicSyntax(t *testing.T) {
	const src = "func f(a as int, ...xs as list of int) { }\nf(1, ...$ys);\nm.g(...[1]);\n$h(...$ys);\ndef k as func(int, ...list of int) as int;"
	prog, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	got := Sprint(prog)
	for _, want := range []string{"...xs as list of int", "Call(f, Int(1), ...", "QCall(m.g, ...", "func(int, ...list of int) as int"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	if !prog.TopLevel[2].(*ExprStmt).Expr.(*CallValueExpr).Spread {
		t.Error("the call of a func value lost its spread")
	}
}

func TestVariadicSyntaxErrors(t *testing.T) {
	for src, want := range map[string]string{
		`func f(...x as int) { }`:                   "variadic parameter \"x\" must be a list, as in `...x as list of int`",
		`func f(...x as list of int, y as int) { }`: `only the last parameter may be variadic`,
		`func f(...x? as list of int) { }`:          `cannot be variadic and optional`,
		`func f(o? as O, ...x as list of int) { }`:  `only the last parameter may be optional`,
		`func f(...x as list of int, o? as O) { }`:  `only the last parameter may be variadic`,
		`f(...$a, 1);`:                        "a spread argument `...list` must be the last one",
		`m.f(...$a, ...$b);`:                  "a spread argument `...list` must be the last one",
		`def f as func(...int);`:              "must be a list, as in `...list of int`",
		`def f as func(...list of int, int);`: `only the last parameter of a`,
		`def f as func(...list of int?);`:     `only the last parameter of a`,
		`def x as list of int init [...$a];`:  `unexpected token ELLIPSIS`,
		`def x as list of int init 1...3;`:    `got ELLIPSIS`,
	} {
		if _, err := Parse(src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", src, err, want)
		}
	}
}
