// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
)

const variadicSrc = `use path;
func sum(...xs as list of int) as int { return len($xs); }
func two(a as int, ...ys as list of int) as int { return $a + len($ys); }
func maxOf[T ordered](first as T, ...rest as list of T) as T { return $first; }
func one(a as int) as int { return $a; }
func more(...zs as list of int) as list of int { $zs[] = 1; return $zs; }
def ss as list of string init ["q"];
def nn as list of int init [1];
`

// L109, L110 and L111 count and type the arguments a variadic parameter
// collects and the list a call spreads.
func TestVariadicFunctions(t *testing.T) {
	for _, c := range []struct{ src, id, want string }{
		{`two();`, "L109", "function `two` takes at least 1 argument(s), got 0"},
		{`two(...$nn);`, "L109", "takes the spread list as argument 2, got it as argument 1"},
		{`one(...$nn);`, "L109", "has no variadic parameter to spread a list into"},
		{`path.join(...$ss);`, "L109", "library function `path.join` takes no spread argument"},
		{`sum(1, "a");`, "L110", "argument 2 to `sum` must be int, got string"},
		{`sum(...$ss);`, "L110", "argument 1 to `sum` must be list of int, got list of string"},
		{`two(1, ...["a"]);`, "L110", "this element is string"},
		{`maxOf(1, 2, 3.5);`, "L110", "argument 3 to `maxOf` must be int, got float"},
		{`def x as int init maxOf("a", "b");`, "L111", "cannot initialize int"},
	} {
		diags := lintSrc(t, variadicSrc+c.src, only(c.id), lint.DefaultConfig())
		if len(diags) != 1 || !strings.Contains(diags[0].Message, c.want) {
			t.Errorf("%s: %v, want %s %q", c.src, diags, c.id, c.want)
		}
	}
	clean := variadicSrc + `sum(); sum(1, 2, 3); sum(...$nn); two(1); two(1, ...$nn);
def m as int init maxOf(1, ...$nn);
def f as func(...list of int) as int init sum;
def g as func(int, int) as int init sum;
`
	for _, d := range lintSrc(t, clean, only("L109", "L110", "L111", "L126", "L205"), lint.DefaultConfig()) {
		t.Errorf("clean source: %v", d)
	}
}
