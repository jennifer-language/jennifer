// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package xmllib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// checkOwned checks the M30.6 owned-result guarantee of the builtin name: a
// binding site stores its result without a copy (RegisterNamespacedOwned).
func checkOwned(t *testing.T, in *interpreter.Interpreter, name string, args ...runtime.Value) {
	t.Helper()
	fn := in.LookupNamespacedBuiltin(LibraryName, name)
	ownedtest.Check(t, LibraryName+"."+name, ownedtest.Func(t, fn, args...), args...)
}

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned.
func TestOwnedResults(t *testing.T) {
	in := interpreter.New()
	Install(in)
	sv := runtime.StringVal
	doc, err := in.LookupNamespacedBuiltin(LibraryName, "decode")(runtime.BuiltinCtx{},
		[]runtime.Value{sv(`<r a="1" b="2">t<x n="1"/><y><x n="2"/></y></r>`)})
	if err != nil {
		t.Fatal(err)
	}
	checkOwned(t, in, "attrs", doc)
	checkOwned(t, in, "children", doc)
	checkOwned(t, in, "findAll", doc, sv("x"))
	checkOwned(t, in, "findAll", doc, sv("*/x"))
	checkOwned(t, in, "findAll", doc, sv("none"))
	// The argument document still reads the same after a result was
	// overwritten.
	kids, _ := childrenFn(runtime.BuiltinCtx{}, []runtime.Value{doc})
	ownedtest.Mutate(kids)
	if got, _ := attrsFn(runtime.BuiltinCtx{}, []runtime.Value{doc}); len(got.List()) != 2 {
		t.Errorf("xml.attrs after overwriting children: %v", got)
	}
	again, _ := childrenFn(runtime.BuiltinCtx{}, []runtime.Value{doc})
	if len(again.List()) != 2 || again.List()[0].Kind != runtime.KindObject {
		t.Errorf("xml.children after overwriting a previous result: %v", again)
	}
}
