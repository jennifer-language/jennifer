// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("images", "images")
	add("images", `
decode(bytes) images.Image
decodeWith(bytes, images.DecodeOptions) images.Image
owned info(bytes) images.Info
owned encode(string, images.Image, int?) bytes
owned encodeWith(string, images.Image, images.EncodeOptions) bytes
create(int, int, images.Color?) images.Image
fromPixels(int, int, bytes) images.Image
owned pixels(images.Image) bytes
owned colorPixels(images.Image) bytes
owned alphaPixels(images.Image) bytes
width(images.Image) int
height(images.Image) int
owned pixel(images.Image, int, int) images.Color
owned rgb(int, int, int) images.Color
owned hex(string) images.Color
crop(images.Image, int, int, int, int) images.Image
resize(images.Image, int, int, string?) images.Image
fit(images.Image, int, int, string?) images.Image
resizeWith(images.Image, int, int, images.ResizeOptions) images.Image
fitWith(images.Image, int, int, images.ResizeOptions) images.Image
rotate(images.Image, int) images.Image
flip(images.Image, string) images.Image
grayscale(images.Image) images.Image
threshold(images.Image, int) images.Image
dither(images.Image) images.Image
fill(images.Image, int, int, int, int, images.Color) images.Image
draw(images.Image, images.Image, int, int) images.Image
`)
}
