// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mapslib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// TestMergeChecksTypes: the second map's keys and values must match the types
// the first one records; a generic first map takes anything.
func TestMergeChecksTypes(t *testing.T) {
	str, num := types.PrimitiveType(types.TypeString), types.PrimitiveType(types.TypeInt)
	typed := func(k, v types.Type, kv ...runtime.Value) runtime.Value {
		m := mapOf(kv...)
		m.SetMapTypes(&k, &v)
		return m
	}
	a := typed(str, num, runtime.StringVal("x"), runtime.IntVal(1))
	for _, c := range []struct {
		name, want string
		b          runtime.Value
	}{
		{"same types", "", typed(str, num, runtime.StringVal("y"), runtime.IntVal(2))},
		{"generic, fits", "", mapOf(runtime.StringVal("y"), runtime.IntVal(2))},
		{"empty of another type", "", typed(num, str)},
		{"key", "map key must be string, got int", typed(num, num, runtime.IntVal(7), runtime.IntVal(2))},
		{"value", "cannot assign string to map value of declared type int", typed(str, str, runtime.StringVal("y"), runtime.StringVal("s"))},
		{"generic value", "cannot assign null to map value", mapOf(runtime.StringVal("y"), runtime.Null())},
	} {
		_, err := mergeFn(runtime.BuiltinCtx{}, []runtime.Value{a, c.b})
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := mergeFn(runtime.BuiltinCtx{}, []runtime.Value{mapOf(), a}); err != nil {
		t.Errorf("generic first map: %v", err)
	}
}
