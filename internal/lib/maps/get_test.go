// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mapslib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// TestGet: the stored value for a present key, the fallback for a missing
// one, per value type, including a stored value equal to the fallback.
func TestGet(t *testing.T) {
	sv := runtime.StringVal
	strT := types.PrimitiveType(types.TypeString)
	intT := types.PrimitiveType(types.TypeInt)
	listT := types.Type{Kind: types.TypeList, Element: &intT}
	mapT := types.Type{Kind: types.TypeMap, KeyType: &strT, ValType: &intT}
	ints := func(xs ...int64) runtime.Value {
		out := make([]runtime.Value, len(xs))
		for i, x := range xs {
			out[i] = runtime.IntVal(x)
		}
		return runtime.ListVal(intT, out)
	}
	inner := runtime.MapVal(strT, intT, []runtime.MapEntry{{Key: sv("n"), Value: runtime.IntVal(1)}})
	for _, c := range []struct {
		name        string
		vt          types.Type
		stored, alt runtime.Value
	}{
		{"int", intT, runtime.IntVal(7), runtime.IntVal(0)},
		{"float", types.PrimitiveType(types.TypeFloat), runtime.FloatVal(1.5), runtime.FloatVal(0)},
		{"string", strT, sv("v"), sv("")},
		{"bool", types.PrimitiveType(types.TypeBool), runtime.BoolVal(true), runtime.BoolVal(false)},
		{"bytes", types.PrimitiveType(types.TypeBytes), runtime.BytesVal([]byte("b")), runtime.BytesVal(nil)},
		{"list", listT, ints(1, 2), ints()},
		{"map", mapT, inner, runtime.MapVal(strT, intT, nil)},
		{"equal to fallback", intT, runtime.IntVal(0), runtime.IntVal(0)},
	} {
		m := runtime.MapVal(strT, c.vt, []runtime.MapEntry{{Key: sv("k"), Value: c.stored}})
		got, err := getFn(runtime.BuiltinCtx{}, []runtime.Value{m, sv("k"), c.alt})
		if err != nil || !got.Equal(c.stored) {
			t.Errorf("%s present: got %s, err %v; want %s", c.name, got.Display(), err, c.stored.Display())
		}
		got, err = getFn(runtime.BuiltinCtx{}, []runtime.Value{m, sv("missing"), c.alt})
		if err != nil || !got.Equal(c.alt) {
			t.Errorf("%s missing: got %s, err %v; want %s", c.name, got.Display(), err, c.alt.Display())
		}
	}
}

// TestGetFallbackType: a fallback that is not the map's value type is refused,
// whether or not the key is present; a generic map takes any fallback.
func TestGetFallbackType(t *testing.T) {
	sv := runtime.StringVal
	m := strIntMap([2]interface{}{"a", 1})
	for _, k := range []string{"a", "z"} {
		_, err := getFn(runtime.BuiltinCtx{}, []runtime.Value{m, sv(k), sv("zero")})
		if err == nil || !strings.Contains(err.Error(), "fallback must be int") {
			t.Errorf("get(m, %q, \"zero\") err = %v", k, err)
		}
	}
	g := mapOf(sv("a"), runtime.IntVal(1))
	if got, err := getFn(runtime.BuiltinCtx{}, []runtime.Value{g, sv("z"), sv("zero")}); err != nil || got.Str() != "zero" {
		t.Errorf("generic map: got %s, err %v", got.Display(), err)
	}
	for _, args := range [][]runtime.Value{{m, sv("a")}, {runtime.IntVal(1), sv("a"), runtime.IntVal(0)}} {
		if _, err := getFn(runtime.BuiltinCtx{}, args); err == nil {
			t.Errorf("get(%d args) accepted bad input", len(args))
		}
	}
}

// TestGetOwned: the result shares no storage with the map or the fallback.
func TestGetOwned(t *testing.T) {
	bv := func(s string) runtime.Value { return runtime.BytesVal([]byte(s)) }
	sv := runtime.StringVal
	m := runtime.GenericMapVal([]runtime.MapEntry{
		{Key: sv("a"), Value: runtime.GenericListVal([]runtime.Value{bv("x")})},
		{Key: sv("b"), Value: runtime.GenericMapVal([]runtime.MapEntry{{Key: sv("c"), Value: bv("y")}})},
	})
	alt := runtime.GenericListVal([]runtime.Value{bv("z")})
	for _, c := range []struct {
		name string
		key  string
	}{{"present list", "a"}, {"present map", "b"}, {"missing", "none"}} {
		args := []runtime.Value{m, sv(c.key), alt}
		ownedtest.Check(t, c.name, ownedtest.Func(t, getFn, args...), args...)
	}
}
