// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package imageslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned. An image is a native object the checks cannot see
// into, so its pixel buffer is passed along as an extra argument: a pixels
// result that handed it out would share that backing.
func TestOwnedResults(t *testing.T) {
	img := checker(3, 2)
	pix := interpreter.BytesVal(payload(t, img).img.Pix)
	png := ownedtest.Call(t, encodeFn, str("png"), img)
	cases := []struct {
		name  string
		fn    interpreter.Builtin
		args  []interpreter.Value
		extra []interpreter.Value
	}{
		{"info", infoFn, []interpreter.Value{png}, nil},
		{"encode png", encodeFn, []interpreter.Value{str("png"), img}, []interpreter.Value{pix}},
		{"encode jpeg", encodeFn, []interpreter.Value{str("jpeg"), img, num(80)}, []interpreter.Value{pix}},
		{"encode gif", encodeFn, []interpreter.Value{str("gif"), img}, []interpreter.Value{pix}},
		{"pixels", pixelsFn, []interpreter.Value{img}, []interpreter.Value{pix}},
		{"colorPixels", colorPixelsFn, []interpreter.Value{img}, []interpreter.Value{pix}},
		{"alphaPixels", alphaPixelsFn, []interpreter.Value{img}, []interpreter.Value{pix}},
		{"pixel", pixelFn, []interpreter.Value{img, num(1), num(1)}, nil},
		{"rgb", rgbFn, []interpreter.Value{num(1), num(2), num(3)}, nil},
		{"hex", hexFn, []interpreter.Value{str("#102030")}, nil},
	}
	for _, c := range cases {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), append(c.args, c.extra...)...)
	}
}
