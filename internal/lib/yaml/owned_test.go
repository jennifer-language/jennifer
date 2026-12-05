// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package yamllib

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
	doc := mustYaml(t, "decode", sv("a: &x !!binary aGVsbG8=\nb: *x\nc: !!binary \"\"\n"))
	checkOwned(t, in, "asBytes", doc, sv("/a"))
	checkOwned(t, in, "asBytes", doc, sv("/c"))
	checkOwned(t, in, "decodeAll", sv("a: &x [1, 2]\nb: *x\n---\n- !!binary aGk=\n"))
	checkOwned(t, in, "decodeAll", sv(""))
	// An alias and its anchor decode to one node: reading the bytes through
	// one must not change what the other reads.
	a := mustYaml(t, "asBytes", doc, sv("/a"))
	ownedtest.Mutate(a)
	if got := mustYaml(t, "asBytes", doc, sv("/b")); string(got.Bytes()) != "hello" {
		t.Errorf("yaml.asBytes: the alias reads %q after the anchor's result was overwritten", got.Bytes())
	}
}
