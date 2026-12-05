// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package tomllib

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
		[]runtime.Value{sv("dt = 1979-05-27T07:32:00.5\nd = 1979-05-27\nt = 07:32:00\n")})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/dt", "/d", "/t"} {
		checkOwned(t, in, "asLocal", doc, sv(p))
	}
}
