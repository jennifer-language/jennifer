// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package listslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// grabCtx runs a one-line program to obtain a BuiltinCtx bound to an
// interpreter, which ctx.Invoke needs for the higher-order builtins.
func grabCtx(t *testing.T) interpreter.BuiltinCtx {
	t.Helper()
	in := interpreter.New()
	var got interpreter.BuiltinCtx
	in.RegisterNamespaced("grabctx", "grab", func(ctx interpreter.BuiltinCtx, _ []interpreter.Value) (interpreter.Value, error) {
		got = ctx
		return interpreter.Null(), nil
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
	bv := func(s string) interpreter.Value { return interpreter.BytesVal([]byte(s)) }
	bytesT := parser.PrimitiveType(parser.TypeBytes)
	xs := interpreter.ListVal(bytesT, []interpreter.Value{bv("ab"), bv("cd"), bv("ef")})
	one := interpreter.ListVal(bytesT, []interpreter.Value{bv("gh")})
	empty := interpreter.ListVal(bytesT, nil)
	nested := interpreter.GenericListVal([]interpreter.Value{
		interpreter.GenericListVal([]interpreter.Value{bv("x"), bv("y")}),
		interpreter.GenericListVal([]interpreter.Value{bv("z")}),
	})
	ints := intList(3, 1, 2)
	// shared stands for a global a callback returns for every element.
	shared := interpreter.GenericListVal([]interpreter.Value{bv("shared")})
	constFn := interpreter.BuiltinFuncVal("t.const", func(_ interpreter.BuiltinCtx, _ []interpreter.Value) (interpreter.Value, error) {
		return shared, nil
	})
	idFn := interpreter.BuiltinFuncVal("t.id", func(_ interpreter.BuiltinCtx, a []interpreter.Value) (interpreter.Value, error) {
		return a[0], nil
	})
	trueFn := interpreter.BuiltinFuncVal("t.true", func(_ interpreter.BuiltinCtx, _ []interpreter.Value) (interpreter.Value, error) {
		return interpreter.BoolVal(true), nil
	})
	lenFn := interpreter.BuiltinFuncVal("t.len", func(_ interpreter.BuiltinCtx, a []interpreter.Value) (interpreter.Value, error) {
		return interpreter.IntVal(int64(len(a[0].Bytes()))), nil
	})
	zeroFn := interpreter.BuiltinFuncVal("t.zero", func(_ interpreter.BuiltinCtx, _ []interpreter.Value) (interpreter.Value, error) {
		return interpreter.IntVal(0), nil
	})
	call := func(fn listFn, args ...interpreter.Value) func() interpreter.Value {
		return func() interpreter.Value {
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
		args []interpreter.Value
	}{
		{"push", pushFn, []interpreter.Value{xs, bv("new")}},
		{"push nested", pushFn, []interpreter.Value{nested, nested}},
		{"push empty", pushFn, []interpreter.Value{empty, bv("new")}},
		{"reverse", reverseFn, []interpreter.Value{nested}},
		{"reverse one", reverseFn, []interpreter.Value{one}},
		{"sort", sortFn, []interpreter.Value{ints}},
		{"sort one", sortFn, []interpreter.Value{intList(1)}},
		{"concat", concatFn, []interpreter.Value{xs, xs}},
		{"concat empty", concatFn, []interpreter.Value{xs, empty}},
		{"concat nested", concatFn, []interpreter.Value{empty, nested}},
		{"replicate", replicateFn, []interpreter.Value{nested, interpreter.IntVal(3)}},
		{"replicate once", replicateFn, []interpreter.Value{xs, interpreter.IntVal(1)}},
		{"shuffle", shuffleFn, []interpreter.Value{nested}},
		{"shuffle one", shuffleFn, []interpreter.Value{one}},
		{"range", rangeFn, []interpreter.Value{interpreter.IntVal(0), interpreter.IntVal(5), interpreter.IntVal(1)}},
		{"map shared result", mapFn, []interpreter.Value{xs, constFn, shared}},
		{"map identity", mapFn, []interpreter.Value{nested, idFn}},
		{"filter", filterFn, []interpreter.Value{nested, trueFn}},
		{"filter empty", filterFn, []interpreter.Value{empty, trueFn}},
		{"reduce shared result", reduceFn, []interpreter.Value{xs, constFn, bv("init"), shared}},
		{"reduce empty", reduceFn, []interpreter.Value{empty, constFn, nested}},
		{"sortBy", sortByFn, []interpreter.Value{xs, lenFn}},
		{"sortBy one", sortByFn, []interpreter.Value{one, lenFn}},
		{"sortBy empty", sortByFn, []interpreter.Value{empty, lenFn}},
		{"sortWith", sortWithFn, []interpreter.Value{nested, zeroFn}},
		{"sortWith one", sortWithFn, []interpreter.Value{one, zeroFn}},
		{"first", firstFn, []interpreter.Value{nested}},
		{"last", lastFn, []interpreter.Value{nested}},
		{"find", findFn, []interpreter.Value{nested, trueFn}},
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
