// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// Generic and variadic functions at the prompt, where input is not resolved:
// each step is one input, with the value it shows or the error it reports.
func TestREPLGenericAndVariadic(t *testing.T) {
	in := interpreter.New()
	for _, s := range []struct{ src, value, err string }{
		{src: `func sum(...xs as list of int) as int { def s as int init 0; for (def x in $xs) { $s = $s + $x; } return $s; }`},
		{src: `def nums as list of int init [4, 5];`},
		{src: `sum();`, value: "0"},
		{src: `sum(1, 2, 3);`, value: "6"},
		{src: `sum(...$nums);`, value: "9"},
		{src: `sum(1, "a");`, err: `argument 2 to "sum" must be int, got string`},
		{src: `func maxOf[T ordered](first as T, ...rest as list of T) as T { def m as T init $first; for (def r in $rest) { if ($r > $m) { $m = $r; } } return $m; }`},
		{src: `maxOf(3, 9, 4);`, value: "9"},
		{src: `maxOf("a", "b");`, value: "b"},
		{src: `maxOf(1, ...$nums);`, value: "5"},
		{src: `maxOf[int](1, 2);`, err: "the arguments already give the type(s) of \"maxOf\": write maxOf(...) without [int]"},
		{src: `func empty[T]() as list of T { return []; }`},
		{src: `len(empty[string]());`, value: "0"},
		{src: `def f as func(...list of int) as int init sum;`},
		{src: `$f(...$nums);`, value: "9"},

		// A refused input defines nothing; what it redefined stays.
		{src: `func fresh[T](a as T) as T { return $a + $a; }`, err: "`+` on a value of type parameter \"T\" needs the constraint `number`: write [T number]"},
		{src: `fresh(1);`, err: `unknown function "fresh"`},
		{src: `func dbl[T number](a as T) as T { return $a + $a; }`},
		{src: `func dbl[T](a as T) as T { return $a + $a; }`, err: "`+` on a value of type parameter \"T\" needs the constraint `number`: write [T number]"},
		{src: `dbl(3);`, value: "6"},

		// A redefinition replaces the instances, also for an earlier caller.
		{src: `func calls() as int { return dbl(1); }`},
		{src: `calls();`, value: "2"},
		{src: `func dbl[T number](a as T) as T { return $a * $a; }`},
		{src: `calls();`, value: "1"},
		{src: `func dbl(...xs as list of int) as int { return 10 + len($xs); }`},
		{src: `calls();`, value: "11"},
	} {
		prog, err := parser.Parse(s.src)
		if err != nil {
			t.Fatalf("%s: %v", s.src, err)
		}
		v, err := in.EvalInteractive(prog)
		switch {
		case s.err != "":
			if err == nil || !strings.Contains(err.Error(), s.err) {
				t.Errorf("%s: %v, want %q", s.src, err, s.err)
			}
		case err != nil:
			t.Errorf("%s: %v", s.src, err)
		case s.value != "" && v.Display() != s.value:
			t.Errorf("%s = %s, want %s", s.src, v.Display(), s.value)
		}
	}
}
