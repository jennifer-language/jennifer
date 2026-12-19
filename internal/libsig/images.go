// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("images", "images")
	add("images", "-- note: Immutable: edit `pixels`, rebuild with `fromPixels`. A `Color{}` without `a` is transparent.")
	add("images", `
decode(bytes, images.DecodeOptions?) images.Image -- Decodes PNG, JPEG or GIF bytes (format detected, first GIF frame), refusing images over the pixel cap (default or the options').
decodeWith(bytes, images.DecodeOptions) images.Image -- Deprecated alias of images.decode with options (removed in 0.32.0).
owned info(bytes) images.Info -- Returns the format and size from the image header alone, without decoding the pixels.
owned encode(string, images.Image, images.EncodeOptions?) bytes -- Encodes the image as "png", "jpeg" (quality 90 or the options') or "gif".
owned encodeWith(string, images.Image, images.EncodeOptions) bytes -- Deprecated alias of images.encode with options (removed in 0.32.0).
create(int, int, images.Color?) images.Image -- Returns a new image of the width and height filled with the color, transparent by default.
fromPixels(int, int, bytes) images.Image -- Builds an image of the width and height from raw RGBA bytes, 4 per pixel, row by row.
owned pixels(images.Image) bytes -- Returns a copy of the raw RGBA bytes of the image, row by row from the top left.
owned colorPixels(images.Image) bytes -- Returns the RGB bytes of the image, 3 per pixel, alpha left out.
owned alphaPixels(images.Image) bytes -- Returns the alpha byte of each pixel of the image, row by row.
width(images.Image) int -- Returns the width of the image in pixels.
height(images.Image) int -- Returns the height of the image in pixels.
owned pixel(images.Image, int, int) images.Color -- Returns the color of the pixel at x, y; a position outside the image is an error.
owned rgb(int, int, int) images.Color -- Returns an opaque color from red, green and blue channels 0 to 255.
owned hex(string) images.Color -- Parses a "#rgb", "#rrggbb" or "#rrggbbaa" color, opaque without alpha.
crop(images.Image, int, int, int, int) images.Image -- Returns the rectangle at x, y of the width and height, which must lie inside the image.
resize(images.Image, int, int, images.ResizeOptions?) images.Image -- Scales the image to exactly the width and height (0 for one keeps the aspect ratio), with the options' filter.
fit(images.Image, int, int, images.ResizeOptions?) images.Image -- Scales the image down to fit the box keeping the aspect ratio, never enlarging it, with the options' filter.
resizeWith(images.Image, int, int, images.ResizeOptions) images.Image -- Deprecated alias of images.resize with options (removed in 0.32.0).
fitWith(images.Image, int, int, images.ResizeOptions) images.Image -- Deprecated alias of images.fit with options (removed in 0.32.0).
rotate(images.Image, int) images.Image -- Rotates the image clockwise by a multiple of 90 degrees, counter-clockwise when negative.
flip(images.Image, string) images.Image -- Mirrors the image "horizontal" (left-right) or "vertical" (top-bottom).
grayscale(images.Image) images.Image -- Converts the image to luminance (Rec. 601 weights), keeping alpha.
threshold(images.Image, int) images.Image -- Converts the image to black and white, luminance at or above the level (0 to 256) becoming white.
dither(images.Image) images.Image -- Converts the image to black and white by Floyd-Steinberg error diffusion.
fill(images.Image, int, int, int, int, images.Color) images.Image -- Paints the rectangle at x, y of the width and height with the color, clipped and alpha-blended.
draw(images.Image, images.Image, int, int) images.Image -- Composites the source image over the destination with its top left at x, y, clipped and alpha-blended.
`)
}
