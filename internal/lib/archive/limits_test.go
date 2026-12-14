// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package archivelib

import (
	"math"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestUnpackWithMaxInt64Caps: caps of MaxInt64 mean "no practical limit".
// limit+1 must not wrap to MinInt64, which would bring every member back
// empty (tar, zip) or read the tar.gz stream as zero entries.
func TestUnpackWithMaxInt64Caps(t *testing.T) {
	opts := func(entryBytes int64) runtime.Value {
		return runtime.NamespacedStructVal("archive", "UnpackOptions", []runtime.StructField{
			{Name: "maxTotalBytes", Value: runtime.IntVal(math.MaxInt64)},
			{Name: "maxEntryBytes", Value: runtime.IntVal(entryBytes)},
			{Name: "maxEntries", Value: runtime.IntVal(0)},
			{Name: "skipSpecial", Value: runtime.BoolVal(false)},
		})
	}
	es := []entry{{name: "a.txt", data: []byte("hello world"), mtime: 1700000000}}
	for _, format := range []string{"tar", "zip", "tar.gz"} {
		packed, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str(format), entriesVal(es)})
		if err != nil {
			t.Fatalf("%s pack: %v", format, err)
		}
		for _, eb := range []int64{0, math.MaxInt64} {
			v, err := unpackWithFn(runtime.BuiltinCtx{}, []runtime.Value{str(format), packed, opts(eb)})
			if err != nil {
				t.Fatalf("%s/%d: %v", format, eb, err)
			}
			if len(v.List()) != 1 {
				t.Fatalf("%s/%d: %d entries, want 1", format, eb, len(v.List()))
			}
			for _, f := range v.List()[0].Fields() {
				if f.Name == "data" && string(f.Value.Bytes()) != "hello world" {
					t.Fatalf("%s/%d: data %q", format, eb, f.Value.Bytes())
				}
			}
		}
	}
}
