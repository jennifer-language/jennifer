// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package imageslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned. An image is a native object the checks cannot see
// into, so its pixel buffer is passed along as an extra argument: a pixels
// result that handed it out would share that backing.
func TestOwnedResults(t *testing.T) {
	img := checker(3, 2)
	pix := runtime.BytesVal(payload(t, img).img.Pix)
	png := ownedtest.Call(t, encodeFn, str("png"), img)
	cases := []struct {
		name  string
		fn    runtime.Builtin
		args  []runtime.Value
		extra []runtime.Value
	}{
		{"info", infoFn, []runtime.Value{png}, nil},
		{"encode png", encodeFn, []runtime.Value{str("png"), img}, []runtime.Value{pix}},
		{"encode jpeg", encodeWithFn, []runtime.Value{str("jpeg"), img, encodeOpts(num(80))}, []runtime.Value{pix}},
		{"encode gif", encodeFn, []runtime.Value{str("gif"), img}, []runtime.Value{pix}},
		{"pixels", pixelsFn, []runtime.Value{img}, []runtime.Value{pix}},
		{"colorPixels", colorPixelsFn, []runtime.Value{img}, []runtime.Value{pix}},
		{"alphaPixels", alphaPixelsFn, []runtime.Value{img}, []runtime.Value{pix}},
		{"pixel", pixelFn, []runtime.Value{img, num(1), num(1)}, nil},
		{"rgb", rgbFn, []runtime.Value{num(1), num(2), num(3)}, nil},
		{"hex", hexFn, []runtime.Value{str("#102030")}, nil},
	}
	for _, c := range cases {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), append(c.args, c.extra...)...)
	}
}
