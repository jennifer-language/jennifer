// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package imageslib

import (
	"math"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/interpreter"
)

func decodeOpts(maxPixels int64) Value {
	return interpreter.NamespacedStructVal(LibraryName, "DecodeOptions", []interpreter.StructField{
		{Name: "maxPixels", Value: interpreter.IntVal(maxPixels)},
	})
}

// decodeWith's maxPixels is 0 for the default, a negative value
// throws "runtime", math.MAX_INT decodes without a cap, a reached cap is
// "limit".
func TestDecodeWith(t *testing.T) {
	png := call(t, encodeFn, str("png"), checker(4, 3))
	want := call(t, decodeFn, png)
	for _, m := range []int64{0, 12, math.MaxInt64} {
		got := call(t, decodeWithFn, png, decodeOpts(m))
		if !payload(t, got).EqualNative(payload(t, want)) {
			t.Errorf("maxPixels %d: image differs from images.decode's", m)
		}
	}
	_, err := decodeWithFn(interpreter.BuiltinCtx{}, []Value{png, decodeOpts(11)})
	if k := errorKind(t, err); k != "limit" {
		t.Errorf("maxPixels 11: kind %q, want limit", k)
	}
	_, err = decodeWithFn(interpreter.BuiltinCtx{}, []Value{png, decodeOpts(-1)})
	if err == nil || dataerr.KindOf(err) != "" {
		t.Errorf("maxPixels -1: %v, want a runtime error", err)
	}
	fails(t, decodeWithFn, "must be an images.DecodeOptions", png, num(12))
}

// The positional cap images.decode(data, maxPixels) is refused, naming
// images.decodeWith.
func TestDecodePositionalCapRemoved(t *testing.T) {
	png := call(t, encodeFn, str("png"), checker(4, 3))
	fails(t, decodeFn, "images.decodeWith(data, images.DecodeOptions{maxPixels: n})", png, num(12))
}
