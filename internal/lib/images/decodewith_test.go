// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package imageslib

import (
	"math"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func decodeOpts(maxPixels int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "DecodeOptions", []runtime.StructField{
		{Name: "maxPixels", Value: runtime.IntVal(maxPixels)},
	})
}

// decode's options: maxPixels is 0 for the default, a negative value
// throws "runtime", math.MAX_INT decodes without a cap, a reached cap is
// "limit".
func TestDecodeOptions(t *testing.T) {
	png := call(t, encodeFn, str("png"), checker(4, 3))
	want := call(t, decodeFn, png)
	for _, m := range []int64{0, 12, math.MaxInt64} {
		got := call(t, decodeFn, png, decodeOpts(m))
		if !payload(t, got).EqualNative(payload(t, want)) {
			t.Errorf("maxPixels %d: image differs from images.decode's", m)
		}
	}
	_, err := decodeFn(runtime.BuiltinCtx{}, []Value{png, decodeOpts(11)})
	if k := errorKind(t, err); k != "limit" {
		t.Errorf("maxPixels 11: kind %q, want limit", k)
	}
	_, err = decodeFn(runtime.BuiltinCtx{}, []Value{png, decodeOpts(-1)})
	if err == nil || dataerr.KindOf(err) != "" {
		t.Errorf("maxPixels -1: %v, want a runtime error", err)
	}
	fails(t, decodeFn, "images.decode: options must be an images.DecodeOptions, got int", png, num(12))
	fails(t, decodeFn, "images.decode expects 1 or 2 arguments", png, decodeOpts(0), num(1))
}

// encode, resize and fit take their options struct as an optional last
// argument, and refuse another type and one argument more.
func TestOptionalOptions(t *testing.T) {
	m := checker(8, 6)
	// The default options are the plain call.
	same := func(name string, a, b Value) {
		t.Helper()
		if !payload(t, a).EqualNative(payload(t, b)) {
			t.Errorf("%s: the call with empty options differs from the plain call", name)
		}
	}
	sameBytes := func(name string, a, b Value) {
		t.Helper()
		if string(a.Bytes()) != string(b.Bytes()) {
			t.Errorf("%s: the bytes differ", name)
		}
	}
	sameBytes("encode", call(t, encodeFn, str("jpeg"), m, encodeOpts(num(0))), call(t, encodeFn, str("jpeg"), m))
	same("resize", call(t, resizeFn, m, num(4), num(3), resizeOpts(str("catmullrom"))), call(t, resizeFn, m, num(4), num(3)))
	same("fit", call(t, fitFn, m, num(4), num(4), resizeOpts(str("catmullrom"))), call(t, fitFn, m, num(4), num(4)))

	fails(t, encodeFn, "images.encode: options must be an images.EncodeOptions", str("jpeg"), m, num(80))
	fails(t, resizeFn, "images.resize: options must be an images.ResizeOptions", m, num(4), num(3), str("nearest"))
	fails(t, fitFn, "images.fit: options must be an images.ResizeOptions", m, num(4), num(4), str("nearest"))
	fails(t, encodeFn, "images.encode expects 2 or 3 arguments", str("jpeg"), m, encodeOpts(num(0)), num(1))
	fails(t, resizeFn, "images.resize expects 3 or 4 arguments", m, num(4), num(3), resizeOpts(str("")), num(1))
	fails(t, fitFn, "images.fit expects 3 or 4 arguments", m, num(4), num(4), resizeOpts(str("")), num(1))
	fails(t, resizeFn, "images.resize: unknown filter", m, num(4), num(3), resizeOpts(str("lanczos")))
	// filter declares the default "catmullrom" (M32.12): an explicit "" is an
	// unknown filter.
	fails(t, resizeFn, `images.resize: unknown filter ""`, m, num(4), num(3), resizeOpts(str("")))
	fails(t, fitFn, `images.fit: unknown filter ""`, m, num(4), num(4), resizeOpts(str("")))
}
