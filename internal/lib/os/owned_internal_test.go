// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned.
func TestOwnedResults(t *testing.T) {
	t.Setenv("JENNIFER_OWNED_TEST", "value")
	name := interpreter.StringVal("JENNIFER_OWNED_TEST")
	ownedtest.Check(t, "getEnvBytes", ownedtest.Func(t, getEnvBytesFn, name), name)
	ownedtest.Check(t, "argsBytes", ownedtest.Func(t, argsBytesFn))
	if !execSupported() {
		t.Skip("no subprocess support on this platform")
	}

	// stdout echoes stdin, so a result that kept the stdin buffer would show.
	argv := stringList("sh", "-c", "cat; printf err >&2")
	for _, stdin := range []interpreter.Value{interpreter.BytesVal([]byte("input")), interpreter.StringVal("input")} {
		ownedtest.Check(t, "run", ownedtest.Func(t, runFn, argv, stdin), argv, stdin)
		ownedtest.Check(t, "runBytes", ownedtest.Func(t, runBytesFn, argv, stdin), argv, stdin)
	}

	// The wait builtins rebuild the result from the stored output on every
	// call, so two waits on one handle never share it.
	p := ownedtest.Call(t, spawnFn, stringList("sh", "-c", "printf out; printf err >&2"))
	defer releaseFn(interpreter.BuiltinCtx{}, []interpreter.Value{p})
	ms := interpreter.IntVal(10_000)
	waits := []struct {
		name string
		fn   interpreter.Builtin
		args []interpreter.Value
	}{
		{"wait", waitFn, []interpreter.Value{p}},
		{"waitBytes", waitBytesFn, []interpreter.Value{p}},
		{"waitTimeout", waitTimeoutFn, []interpreter.Value{p, ms}},
		{"waitBytesTimeout", waitBytesTimeoutFn, []interpreter.Value{p, ms}},
	}
	for _, w := range waits {
		ownedtest.Check(t, w.name, ownedtest.Func(t, w.fn, w.args...), w.args...)
	}
}
