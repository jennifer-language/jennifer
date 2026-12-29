// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package asn1lib

import (
	"errors"
	"testing"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// The builders stop at the depth encode writes and decode reads, and equal
// trees of any depth they build are equal.
func TestBuilderDepth(t *testing.T) {
	valueType := types.NamespacedStructType(LibraryName, "Value")
	seq := func(v runtime.Value) (runtime.Value, error) {
		return sequenceFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.ListVal(valueType, []runtime.Value{v})})
	}
	tag := func(v runtime.Value) (runtime.Value, error) {
		return taggedFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal("context"), runtime.IntVal(1), v})
	}
	deepest := func() runtime.Value {
		v, err := nullFn(runtime.BuiltinCtx{}, nil)
		for i := 0; err == nil && i < limits.MaxNestingDepth; i++ {
			v, err = seq(v)
		}
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	a, b := deepest(), deepest()
	ea, _ := takeElem("test", a)
	eb, _ := takeElem("test", b)
	if !ea.EqualNative(eb) {
		t.Error("equal trees at the depth limit differ")
	}
	enc, err := encodeTree(ea)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := decodeTree(enc); err != nil || !back.EqualNative(ea) {
		t.Errorf("round trip at the depth limit: %v", err)
	}
	for name, f := range map[string]func(runtime.Value) (runtime.Value, error){"sequence": seq, "tagged": tag} {
		var ce *limits.CapError
		if _, err := f(a); !errors.As(err, &ce) {
			t.Errorf("%s past the limit: %v, want a cap error", name, err)
		}
	}
}
