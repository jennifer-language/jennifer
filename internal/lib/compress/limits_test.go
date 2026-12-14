// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"math"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestUnpackMaxInt64Cap: maxBytes of MaxInt64 reads the whole stream.
// limit+1 must not wrap to MinInt64, which would make unpack return empty
// bytes.
func TestUnpackMaxInt64Cap(t *testing.T) {
	for _, algo := range []string{"gzip", "zlib", "deflate"} {
		p := pack(t, str(algo), b("compress me, please"))
		got, err := unpackWithFn(runtime.BuiltinCtx{}, []runtime.Value{str(algo), p, unpackOpts(math.MaxInt64)})
		if err != nil || string(got.Bytes()) != "compress me, please" {
			t.Fatalf("%s: got %q, %v", algo, got.Bytes(), err)
		}
	}
}
