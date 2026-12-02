// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mapslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// TestOwnedResults covers every maps builtin registered with
// RegisterNamespacedOwned, on bytes and list values, including the no-op
// shapes (merge with an empty map, without an empty key list).
func TestOwnedResults(t *testing.T) {
	bv := func(s string) interpreter.Value { return interpreter.BytesVal([]byte(s)) }
	sv := interpreter.StringVal
	strT := parser.PrimitiveType(parser.TypeString)
	bytesT := parser.PrimitiveType(parser.TypeBytes)
	m := interpreter.MapVal(strT, bytesT, []interpreter.MapEntry{
		{Key: sv("a"), Value: bv("one")},
		{Key: sv("b"), Value: bv("two")},
	})
	m.BuildMapIndex()
	m2 := interpreter.MapVal(strT, bytesT, []interpreter.MapEntry{
		{Key: sv("b"), Value: bv("TWO")},
		{Key: sv("c"), Value: bv("three")},
	})
	empty := interpreter.MapVal(strT, bytesT, nil)
	// Bytes keys and list values: keys and values must both be copied.
	bm := interpreter.GenericMapVal([]interpreter.MapEntry{
		{Key: bv("k1"), Value: interpreter.GenericListVal([]interpreter.Value{bv("x")})},
		{Key: bv("k2"), Value: interpreter.GenericListVal([]interpreter.Value{bv("y")})},
	})
	noKeys := interpreter.ListVal(strT, nil)
	for _, c := range []struct {
		name string
		fn   interpreter.Builtin
		args []interpreter.Value
	}{
		{"keys", keysFn, []interpreter.Value{bm}},
		{"keys empty", keysFn, []interpreter.Value{empty}},
		{"values", valuesFn, []interpreter.Value{bm}},
		{"values strings to bytes", valuesFn, []interpreter.Value{m}},
		{"delete", deleteFn, []interpreter.Value{m, sv("a")}},
		{"delete bytes key", deleteFn, []interpreter.Value{bm, bv("k1")}},
		{"without", withoutFn, []interpreter.Value{m, interpreter.ListVal(strT, []interpreter.Value{sv("b")})}},
		{"without nothing", withoutFn, []interpreter.Value{bm, noKeys}},
		{"merge", mergeFn, []interpreter.Value{m, m2}},
		{"merge empty b", mergeFn, []interpreter.Value{m, empty}},
		{"merge empty a", mergeFn, []interpreter.Value{empty, m2}},
		{"merge itself", mergeFn, []interpreter.Value{bm, bm}},
	} {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), c.args...)
	}
	// The result's index is its own: an upsert into a merge result does not
	// reach the argument's index.
	r, _ := mergeFn(interpreter.BuiltinCtx{}, []interpreter.Value{m, empty})
	r.UpsertKey(sv("z"), bv("new"))
	if m.LookupKey(sv("z")) >= 0 || len(m.Map()) != 2 {
		t.Errorf("merge: an upsert into the result reached the argument")
	}
}
