// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
)

const genericSrc = `func maxOf[T ordered](a as T, b as T) as T { if ($a > $b) { return $a; } return $b; }
func mapped[T, U](xs as list of T, f as func(T) as U) as list of U {
    def out as list of U;
    for (def x in $xs) { $out[] = $f($x); }
    return $out;
}
func none[T]() as list of T { return []; }
`

// L126 is the load check; L110 and L111 see a call's parameter and result types
// with the type parameters bound.
func TestGenericFunctions(t *testing.T) {
	for _, c := range []struct{ src, id, want string }{
		{`func f[T](a as T) as T { return $a + $a; }`, "L126", "needs the constraint `number`"},
		{`maxOf[int](1, 2);`, "L126", "the arguments already give"},
		{`def struct T { x as int };`, "L126", "has the name of a type"},
		{`maxOf(1, "b");`, "L110", "argument 2 to `maxOf` must be int, got string"},
		{`def x as int init maxOf("a", "b");`, "L111", "cannot initialize int"},
		{`def x as list of int init mapped([1], func(n as int) as string { return "a"; });`, "L111", "with list of string"},
		{`def x as list of int init none[string]();`, "L111", "with list of string"},
		{`none[Nope]();`, "L121", "unknown type `Nope`"},
	} {
		diags := lintSrc(t, genericSrc+c.src, only(c.id), lint.DefaultConfig())
		if len(diags) == 0 || !strings.Contains(diags[len(diags)-1].Message, c.want) {
			t.Errorf("%s: %v, want %s %q", c.src, diags, c.id, c.want)
		}
	}
	clean := genericSrc + `use json;
def n as int init maxOf(1, 2);
def s as list of string init mapped([1, 2], func(k as int) as string { return "a"; });
def v as list of json.Value init none[json.Value]();
def f as func(int, int) as int init maxOf;
`
	for _, d := range lintSrc(t, clean, only("L106", "L110", "L111", "L117", "L121", "L126"), lint.DefaultConfig()) {
		t.Errorf("clean source: %v", d)
	}
}
