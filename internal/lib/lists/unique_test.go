// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package listslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestUnique: the first occurrence of each value stays in its place; == is
// the equality, so 1 and 1.0 are one value; compound elements compare
// structurally; the input is not changed.
func TestUnique(t *testing.T) {
	got := runLists(t, `
use io;
use lists;
def struct P {
    x as int,
    y as int
};
def xs as list of int init [3, 1, 3, 2, 1, 3];
def u as list of int init lists.unique($xs);
io.printf("%d %d %d %d | %d\n", len($u), $u[0], $u[1], $u[2], len($xs));
def words as list of string init lists.unique(["b", "a", "b", "", ""]);
io.printf("%d %s%s\n", len($words), $words[0], $words[1]);
def ps as list of P init lists.unique([P{x: 1, y: 2}, P{x: 1, y: 2}, P{x: 2, y: 1}]);
io.printf("%d\n", len($ps));
def nested as list of list of int init lists.unique([[1], [1, 2], [1], []]);
io.printf("%d\n", len($nested));
def empty as list of int init [];
io.printf("%d\n", len(lists.unique($empty)));
`)
	want := "3 3 1 2 | 6\n" +
		"3 ba\n" +
		"2\n" +
		"3\n" +
		"0\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestUniqueMixedNumbers: an int and a float it equals are one value, as
// == has them; the first one stays.
func TestUniqueMixedNumbers(t *testing.T) {
	xs := genericList(intList(1, 2).List())
	xs.SetList(append(xs.List(), runtime.FloatVal(1.0), runtime.FloatVal(2.5), runtime.FloatVal(-0.0), runtime.IntVal(0)))
	u := okCall(t, uniqueFn, xs)
	if n := len(u.List()); n != 4 {
		t.Fatalf("len = %d, want 4 (1, 2, 2.5, -0.0): %s", n, u.Display())
	}
	if u.List()[0].Kind.String() != "int" {
		t.Errorf("first kept 1 is %s, want the int", u.List()[0].Kind)
	}
	errCall(t, "unique(non-list)", uniqueFn, runtime.IntVal(1))
	errCall(t, "unique() arity", uniqueFn)
}

// TestUniqueLarge: 200,000 elements, 100,000 distinct; the hash path keeps
// it linear (comparing each with every kept one is 5e9 comparisons).
func TestUniqueLarge(t *testing.T) {
	vs := make([]int64, 200000)
	for i := range vs {
		vs[i] = int64(i % 100000)
	}
	u := okCall(t, uniqueFn, intList(vs...))
	if n := len(u.List()); n != 100000 {
		t.Fatalf("len = %d, want 100000", n)
	}
}
