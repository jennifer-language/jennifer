// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mapslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestIntersect: a's entries whose key is in b, with a's values in a's order;
// b's values are not read; the arguments are not changed.
func TestIntersect(t *testing.T) {
	sv := runtime.StringVal
	iv := runtime.IntVal
	a := mapOf(sv("x"), iv(1), sv("y"), iv(2), sv("z"), iv(3))
	b := mapOf(sv("z"), iv(30), sv("w"), iv(40), sv("x"), iv(10))
	r, err := intersectFn(runtime.BuiltinCtx{}, []runtime.Value{a, b})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Display(); got != `{"x": 1, "z": 3}` {
		t.Errorf("intersect = %s", got)
	}
	if len(a.Map()) != 3 || len(b.Map()) != 3 {
		t.Errorf("an argument changed: %s %s", a.Display(), b.Display())
	}
	if r.LookupKey(sv("z")) != 1 || r.LookupKey(sv("y")) >= 0 {
		t.Errorf("lookups on the result are wrong")
	}
	// 1 and 1.0 are one key, as == has them.
	n, _ := intersectFn(runtime.BuiltinCtx{}, []runtime.Value{mapOf(iv(1), sv("a")), mapOf(runtime.FloatVal(1.0), sv("b"))})
	if len(n.Map()) != 1 {
		t.Errorf("int key vs equal float key: %s", n.Display())
	}
	for _, args := range [][]runtime.Value{{a}, {a, iv(1)}, {iv(1), a}} {
		if _, err := intersectFn(runtime.BuiltinCtx{}, args); err == nil {
			t.Errorf("intersect(%d args) accepted bad input", len(args))
		}
	}
}

// TestIntersectLarge: 100,000 keys each; index-aware lookups keep it linear.
func TestIntersectLarge(t *testing.T) {
	a, b := bigMap(100000), bigMap(100000)
	r, err := intersectFn(runtime.BuiltinCtx{}, []runtime.Value{a, b})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Map()) != 100000 {
		t.Errorf("len = %d", len(r.Map()))
	}
}
