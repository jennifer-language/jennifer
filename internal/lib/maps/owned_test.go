// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mapslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOwnedResults covers every maps builtin registered with
// RegisterNamespacedOwned, on bytes and list values, including the no-op
// shapes (merge with an empty map, without an empty key list).
func TestOwnedResults(t *testing.T) {
	bv := func(s string) runtime.Value { return runtime.BytesVal([]byte(s)) }
	sv := runtime.StringVal
	strT := parser.PrimitiveType(parser.TypeString)
	bytesT := parser.PrimitiveType(parser.TypeBytes)
	m := runtime.MapVal(strT, bytesT, []runtime.MapEntry{
		{Key: sv("a"), Value: bv("one")},
		{Key: sv("b"), Value: bv("two")},
	})
	m.BuildMapIndex()
	m2 := runtime.MapVal(strT, bytesT, []runtime.MapEntry{
		{Key: sv("b"), Value: bv("TWO")},
		{Key: sv("c"), Value: bv("three")},
	})
	empty := runtime.MapVal(strT, bytesT, nil)
	// Bytes keys and list values: keys and values must both be copied.
	bm := runtime.GenericMapVal([]runtime.MapEntry{
		{Key: bv("k1"), Value: runtime.GenericListVal([]runtime.Value{bv("x")})},
		{Key: bv("k2"), Value: runtime.GenericListVal([]runtime.Value{bv("y")})},
	})
	noKeys := runtime.ListVal(strT, nil)
	for _, c := range []struct {
		name string
		fn   runtime.Builtin
		args []runtime.Value
	}{
		{"keys", keysFn, []runtime.Value{bm}},
		{"keys empty", keysFn, []runtime.Value{empty}},
		{"values", valuesFn, []runtime.Value{bm}},
		{"values strings to bytes", valuesFn, []runtime.Value{m}},
		{"delete", deleteFn, []runtime.Value{m, sv("a")}},
		{"delete bytes key", deleteFn, []runtime.Value{bm, bv("k1")}},
		{"without", withoutFn, []runtime.Value{m, runtime.ListVal(strT, []runtime.Value{sv("b")})}},
		{"without nothing", withoutFn, []runtime.Value{bm, noKeys}},
		{"merge", mergeFn, []runtime.Value{m, m2}},
		{"merge empty b", mergeFn, []runtime.Value{m, empty}},
		{"merge empty a", mergeFn, []runtime.Value{empty, m2}},
		{"merge itself", mergeFn, []runtime.Value{bm, bm}},
		{"intersect", intersectFn, []runtime.Value{m, m2}},
		{"intersect itself", intersectFn, []runtime.Value{bm, bm}},
		{"intersect empty", intersectFn, []runtime.Value{m, empty}},
	} {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), c.args...)
	}
	// The result's index is its own: an upsert into a merge result does not
	// reach the argument's index.
	r, _ := mergeFn(runtime.BuiltinCtx{}, []runtime.Value{m, empty})
	r.UpsertKey(sv("z"), bv("new"))
	if m.LookupKey(sv("z")) >= 0 || len(m.Map()) != 2 {
		t.Errorf("merge: an upsert into the result reached the argument")
	}
}
