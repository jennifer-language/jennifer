// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"fmt"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every compress builtin registered with
// RegisterNamespacedOwned, for every algorithm and for empty input. The
// pooled compressors and decompressors must not hand out a buffer they keep.
func TestOwnedResults(t *testing.T) {
	ctx := interpreter.BuiltinCtx{}
	must := func(v interpreter.Value, err error) interpreter.Value {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return v
	}
	opts := interpreter.NamespacedStructVal(LibraryName, "UnpackOptions", []interpreter.StructField{
		{Name: "maxBytes", Value: interpreter.IntVal(0)},
		{Name: "lateChange", Value: interpreter.BoolVal(false)},
	})
	for _, algo := range []string{"gzip", "zlib", "deflate", "lzw"} {
		for _, in := range []string{"compressible compressible compressible", ""} {
			a := str(algo)
			raw := b(in)
			packed := must(packFn(ctx, []interpreter.Value{a, raw}))
			label := fmt.Sprintf("%s %q", algo, in)
			ownedtest.Check(t, "pack "+label, ownedtest.Func(t, packFn, a, raw), a, raw)
			ownedtest.Check(t, "unpack "+label, ownedtest.Func(t, unpackFn, a, packed), a, packed)
			ownedtest.Check(t, "unpackWith "+label, ownedtest.Func(t, unpackWithFn, a, packed, opts), a, packed, opts)
			if algo == "lzw" {
				continue // no streaming form
			}
			// A stream per call: finalize returns the stream's buffer, which
			// leaves the registry with it.
			ownedtest.Check(t, "finalize "+label, func() interpreter.Value {
				s := must(streamFn(ctx, []interpreter.Value{a}))
				must(updateFn(ctx, []interpreter.Value{s, raw}))
				return must(finalizeFn(ctx, []interpreter.Value{s}))
			}, a, raw)
		}
	}
}
