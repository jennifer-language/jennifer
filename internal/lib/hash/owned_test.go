// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package hashlib

import (
	"fmt"
	"sort"
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOwnedResults covers every hash builtin registered with
// RegisterNamespacedOwned, for every algorithm and for empty input.
func TestOwnedResults(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	must := func(v runtime.Value, err error) runtime.Value {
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
	key := runtime.BytesVal([]byte("key"))
	for _, algo := range algos {
		for _, in := range []string{"message", ""} {
			a := runtime.StringVal(algo)
			msg := runtime.BytesVal([]byte(in))
			label := fmt.Sprintf("%s %q", algo, in)
			ownedtest.Check(t, "compute "+label, ownedtest.Func(t, computeFn, a, msg), a, msg)
			ownedtest.Check(t, "hmac "+label, ownedtest.Func(t, hmacFn, a, msg, key), a, msg, key)
			ownedtest.Check(t, "finalize "+label, func() runtime.Value {
				s := must(streamFn(ctx, []runtime.Value{a}))
				must(updateFn(ctx, []runtime.Value{s, msg}))
				return must(finalizeFn(ctx, []runtime.Value{s}))
			}, a, msg)
		}
	}
}
