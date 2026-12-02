// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package hashlib

import (
	"fmt"
	"sort"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every hash builtin registered with
// RegisterNamespacedOwned, for every algorithm and for empty input.
func TestOwnedResults(t *testing.T) {
	ctx := interpreter.BuiltinCtx{}
	must := func(v interpreter.Value, err error) interpreter.Value {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return v
	}
	algos := make([]string, 0, len(algoCtor))
	for a := range algoCtor {
		algos = append(algos, a)
	}
	sort.Strings(algos)
	key := interpreter.BytesVal([]byte("key"))
	for _, algo := range algos {
		for _, in := range []string{"message", ""} {
			a := interpreter.StringVal(algo)
			msg := interpreter.BytesVal([]byte(in))
			label := fmt.Sprintf("%s %q", algo, in)
			ownedtest.Check(t, "compute "+label, ownedtest.Func(t, computeFn, a, msg), a, msg)
			ownedtest.Check(t, "hmac "+label, ownedtest.Func(t, hmacFn, a, msg, key), a, msg, key)
			ownedtest.Check(t, "finalize "+label, func() interpreter.Value {
				s := must(streamFn(ctx, []interpreter.Value{a}))
				must(updateFn(ctx, []interpreter.Value{s, msg}))
				return must(finalizeFn(ctx, []interpreter.Value{s}))
			}, a, msg)
		}
	}
}
