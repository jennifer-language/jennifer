// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"fmt"
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOwnedResults covers every compress builtin registered with
// RegisterNamespacedOwned, for every algorithm and for empty input. The
// pooled compressors and decompressors must not hand out a buffer they keep.
func TestOwnedResults(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	must := func(v runtime.Value, err error) runtime.Value {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return v
	}
	opts := runtime.NamespacedStructVal(LibraryName, "UnpackOptions", []runtime.StructField{
		{Name: "maxBytes", Value: runtime.IntVal(0)},
		{Name: "lateChange", Value: runtime.BoolVal(false)},
	})
	for _, algo := range []string{"gzip", "zlib", "deflate", "lzw"} {
		for _, in := range []string{"compressible compressible compressible", ""} {
			a := str(algo)
			raw := b(in)
			packed := must(packFn(ctx, []runtime.Value{a, raw}))
			label := fmt.Sprintf("%s %q", algo, in)
			ownedtest.Check(t, "pack "+label, ownedtest.Func(t, packFn, a, raw), a, raw)
			ownedtest.Check(t, "unpack "+label, ownedtest.Func(t, unpackFn, a, packed), a, packed)
			ownedtest.Check(t, "unpack opts "+label, ownedtest.Func(t, unpackFn, a, packed, opts), a, packed, opts)
			if algo == "lzw" {
				continue // no streaming form
			}
			// A stream per call: finalize returns the stream's buffer, which
			// leaves the registry with it.
			ownedtest.Check(t, "finalize "+label, func() runtime.Value {
				s := must(streamFn(ctx, []runtime.Value{a}))
				must(updateFn(ctx, []runtime.Value{s, raw}))
				return must(finalizeFn(ctx, []runtime.Value{s}))
			}, a, raw)
		}
	}
	columns := unpackWith(intField("columns", 5203))
	page := runtime.BytesVal(unhexed(t, libtiffG4))
	ownedtest.Check(t, "unpack ccittg4", ownedtest.Func(t, unpackFn, str("ccittg4"), page, columns), page, columns)
	literal := runtime.BytesVal([]byte{1, 'a', 'b', 128})
	for _, algo := range []string{"packbits", "runlength"} {
		ownedtest.Check(t, "unpack "+algo, ownedtest.Func(t, unpackFn, str(algo), literal), literal)
	}
}
