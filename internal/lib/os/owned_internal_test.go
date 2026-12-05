// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned.
func TestOwnedResults(t *testing.T) {
	t.Setenv("JENNIFER_OWNED_TEST", "value")
	name := runtime.StringVal("JENNIFER_OWNED_TEST")
	ownedtest.Check(t, "getEnvBytes", ownedtest.Func(t, getEnvBytesFn, name), name)
	ownedtest.Check(t, "argsBytes", ownedtest.Func(t, argsBytesFn))
	if !execSupported() {
		t.Skip("no subprocess support on this platform")
	}

	// stdout echoes stdin, so a result that kept the stdin buffer would show.
	argv := stringList("sh", "-c", "cat; printf err >&2")
	for _, stdin := range []runtime.Value{runtime.BytesVal([]byte("input")), runtime.StringVal("input")} {
		ownedtest.Check(t, "run", ownedtest.Func(t, runFn, argv, stdin), argv, stdin)
		ownedtest.Check(t, "runBytes", ownedtest.Func(t, runBytesFn, argv, stdin), argv, stdin)
	}

	// The wait builtins rebuild the result from the stored output on every
	// call, so two waits on one handle never share it.
	p := ownedtest.Call(t, spawnFn, stringList("sh", "-c", "printf out; printf err >&2"))
	defer releaseFn(runtime.BuiltinCtx{}, []runtime.Value{p})
	ms := runtime.IntVal(10_000)
	waits := []struct {
		name string
		fn   runtime.Builtin
		args []runtime.Value
	}{
		{"wait", waitFn, []runtime.Value{p}},
		{"waitBytes", waitBytesFn, []runtime.Value{p}},
		{"waitTimeout", waitTimeoutFn, []runtime.Value{p, ms}},
		{"waitBytesTimeout", waitBytesTimeoutFn, []runtime.Value{p, ms}},
	}
	for _, w := range waits {
		ownedtest.Check(t, w.name, ownedtest.Func(t, w.fn, w.args...), w.args...)
	}
}
