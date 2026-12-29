// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package listslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// grabCtx runs a one-line program to obtain a BuiltinCtx bound to an
// interpreter, which ctx.Invoke needs for the higher-order builtins.
func grabCtx(t *testing.T) runtime.BuiltinCtx {
	t.Helper()
	in := interpreter.New()
	var got runtime.BuiltinCtx
	in.RegisterNamespaced("grabctx", "grab", func(ctx runtime.BuiltinCtx, _ []runtime.Value) (runtime.Value, error) {
		got = ctx
		return runtime.Null(), nil
	})
	prog, err := parser.Parse("use grabctx;\ngrabctx.grab();\n")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v", err)
	}
	return got
}

// TestOwnedResults covers every lists builtin registered with
// RegisterNamespacedOwned, on nested bytes and list elements, the no-op
// shapes (empty and one-element lists) and callbacks that return one shared
// value for every element.
func TestOwnedResults(t *testing.T) {
	ctx := grabCtx(t)
	bv := func(s string) runtime.Value { return runtime.BytesVal([]byte(s)) }
	bytesT := types.PrimitiveType(types.TypeBytes)
	xs := runtime.ListVal(bytesT, []runtime.Value{bv("ab"), bv("cd"), bv("ef")})
	one := runtime.ListVal(bytesT, []runtime.Value{bv("gh")})
	empty := runtime.ListVal(bytesT, nil)
	nested := runtime.GenericListVal([]runtime.Value{
		runtime.GenericListVal([]runtime.Value{bv("x"), bv("y")}),
		runtime.GenericListVal([]runtime.Value{bv("z")}),
	})
	ints := intList(3, 1, 2)
	// shared stands for a global a callback returns for every element.
	shared := runtime.GenericListVal([]runtime.Value{bv("shared")})
	constFn := runtime.BuiltinFuncVal("t.const", func(_ runtime.BuiltinCtx, _ []runtime.Value) (runtime.Value, error) {
		return shared, nil
	})
	idFn := runtime.BuiltinFuncVal("t.id", func(_ runtime.BuiltinCtx, a []runtime.Value) (runtime.Value, error) {
		return a[0], nil
	})
	trueFn := runtime.BuiltinFuncVal("t.true", func(_ runtime.BuiltinCtx, _ []runtime.Value) (runtime.Value, error) {
		return runtime.BoolVal(true), nil
	})
	lenFn := runtime.BuiltinFuncVal("t.len", func(_ runtime.BuiltinCtx, a []runtime.Value) (runtime.Value, error) {
		return runtime.IntVal(int64(len(a[0].Bytes()))), nil
	})
	zeroFn := runtime.BuiltinFuncVal("t.zero", func(_ runtime.BuiltinCtx, _ []runtime.Value) (runtime.Value, error) {
		return runtime.IntVal(0), nil
	})
	call := func(fn listFn, args ...runtime.Value) func() runtime.Value {
		return func() runtime.Value {
			v, err := fn(ctx, args)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			return v
		}
	}
	for _, c := range []struct {
		name string
		fn   listFn
		args []runtime.Value
	}{
		{"push", pushFn, []runtime.Value{xs, bv("new")}},
		{"push nested", pushFn, []runtime.Value{nested, nested}},
		{"push empty", pushFn, []runtime.Value{empty, bv("new")}},
		{"reverse", reverseFn, []runtime.Value{nested}},
		{"reverse one", reverseFn, []runtime.Value{one}},
		{"sort", sortFn, []runtime.Value{ints}},
		{"sort one", sortFn, []runtime.Value{intList(1)}},
		{"concat", concatFn, []runtime.Value{xs, xs}},
		{"concat empty", concatFn, []runtime.Value{xs, empty}},
		{"concat nested", concatFn, []runtime.Value{runtime.GenericListVal(nil), nested}},
		{"replicate", replicateFn, []runtime.Value{nested, runtime.IntVal(3)}},
		{"replicate once", replicateFn, []runtime.Value{xs, runtime.IntVal(1)}},
		{"shuffle", shuffleFn, []runtime.Value{nested}},
		{"shuffle one", shuffleFn, []runtime.Value{one}},
		{"unique", uniqueFn, []runtime.Value{nested}},
		{"unique one", uniqueFn, []runtime.Value{one}},
		{"runs", runsFn, []runtime.Value{runtime.ListVal(bytesT, []runtime.Value{bv("ab"), bv("ab"), bv("cd")})}},
		{"runs nested", runsFn, []runtime.Value{nested}},
		{"runs one", runsFn, []runtime.Value{one}},
		{"runs empty", runsFn, []runtime.Value{empty}},
		{"range", rangeFn, []runtime.Value{runtime.IntVal(0), runtime.IntVal(5), runtime.IntVal(1)}},
		{"map shared result", mapFn, []runtime.Value{xs, constFn, shared}},
		{"map identity", mapFn, []runtime.Value{nested, idFn}},
		{"filter", filterFn, []runtime.Value{nested, trueFn}},
		{"filter empty", filterFn, []runtime.Value{empty, trueFn}},
		{"reduce shared result", reduceFn, []runtime.Value{xs, constFn, bv("init"), shared}},
		{"reduce empty", reduceFn, []runtime.Value{empty, constFn, nested}},
		{"sortBy", sortByFn, []runtime.Value{xs, lenFn}},
		{"sortBy one", sortByFn, []runtime.Value{one, lenFn}},
		{"sortBy empty", sortByFn, []runtime.Value{empty, lenFn}},
		{"sortWith", sortWithFn, []runtime.Value{nested, zeroFn}},
		{"sortWith one", sortWithFn, []runtime.Value{one, zeroFn}},
		{"first", firstFn, []runtime.Value{nested}},
		{"last", lastFn, []runtime.Value{nested}},
		{"find", findFn, []runtime.Value{nested, trueFn}},
	} {
		// The builtin takes the leading arguments its arity names; a trailing
		// extra (shared) is only checked for aliasing.
		n := len(c.args)
		switch c.name {
		case "map shared result":
			n = 2
		case "reduce shared result":
			n = 3
		}
		ownedtest.Check(t, c.name, call(c.fn, c.args[:n]...), c.args...)
	}
}
