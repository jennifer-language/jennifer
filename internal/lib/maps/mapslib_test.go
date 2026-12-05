// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mapslib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

func mapOf(pairs ...runtime.Value) runtime.Value {
	if len(pairs)%2 != 0 {
		panic("mapOf needs pairs")
	}
	entries := make([]runtime.MapEntry, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		entries = append(entries, runtime.MapEntry{Key: pairs[i], Value: pairs[i+1]})
	}
	return runtime.GenericMapVal(entries)
}

func TestKeysAndValuesPreserveInsertionOrder(t *testing.T) {
	m := mapOf(
		runtime.StringVal("b"), runtime.IntVal(2),
		runtime.StringVal("a"), runtime.IntVal(1),
		runtime.StringVal("c"), runtime.IntVal(3),
	)
	keys, _ := keysFn(runtime.BuiltinCtx{}, []runtime.Value{m})
	if got := []string{keys.List()[0].Str(), keys.List()[1].Str(), keys.List()[2].Str()}; !(got[0] == "b" && got[1] == "a" && got[2] == "c") {
		t.Errorf("keys out of order: %v", got)
	}
	vals, _ := valuesFn(runtime.BuiltinCtx{}, []runtime.Value{m})
	if got := []int64{vals.List()[0].Int(), vals.List()[1].Int(), vals.List()[2].Int()}; !(got[0] == 2 && got[1] == 1 && got[2] == 3) {
		t.Errorf("values out of order: %v", got)
	}
}

func TestDeleteIsNonMutating(t *testing.T) {
	m := mapOf(runtime.StringVal("x"), runtime.IntVal(1))
	_, _ = deleteFn(runtime.BuiltinCtx{}, []runtime.Value{m, runtime.StringVal("x")})
	if len(m.Map()) != 1 {
		t.Errorf("input mutated, len=%d", len(m.Map()))
	}
}

func TestDeleteMissingErrors(t *testing.T) {
	m := mapOf(runtime.StringVal("x"), runtime.IntVal(1))
	_, err := deleteFn(runtime.BuiltinCtx{}, []runtime.Value{m, runtime.StringVal("y")})
	if err == nil || !strings.Contains(err.Error(), "no entry for key") {
		t.Errorf("err = %v", err)
	}
}

func TestMergeOverlaysBOverA(t *testing.T) {
	a := mapOf(
		runtime.StringVal("x"), runtime.IntVal(1),
		runtime.StringVal("y"), runtime.IntVal(2),
	)
	b := mapOf(
		runtime.StringVal("y"), runtime.IntVal(99),
		runtime.StringVal("z"), runtime.IntVal(3),
	)
	out, err := mergeFn(runtime.BuiltinCtx{}, []runtime.Value{a, b})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(out.Map()) != 3 {
		t.Fatalf("len=%d", len(out.Map()))
	}
	if out.Map()[0].Value.Int() != 1 || out.Map()[1].Value.Int() != 99 || out.Map()[2].Value.Int() != 3 {
		t.Errorf("got %+v", out.Map())
	}
}
