// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("convert", "convert")
	add("convert", `
toInt(int|float|string|bool) int -- Converts an integral number, a base-10 string or a bool (true is 1) to an int; throws on a fractional float or unparsable string.
toInt(string, int) int -- Parses the string as bare digits in radix 2, 8, 10 or 16 (no 0x / 0o / 0b prefix).
toFloat(int|float|string|bool) float -- Converts a number, a decimal string or a bool (true is 1.0) to a float; NaN, Inf and hex strings throw.
toString(any) string -- Returns the display form of any value; never fails.
toBool(bool|int|float|string) bool -- Converts only canonical values (0 / 1, 0.0 / 1.0, "true" / "false") to a bool; anything else throws.
typeOf(any) string -- Returns the value's kind as a string, such as "int", "float", "list", "map" or "object".
objectType(any) string -- Returns the registered type name of an opaque object, such as "json.Value"; throws on a non-object.
toCodepoint(string) int -- Returns the Unicode code point of a string holding exactly one rune; throws otherwise.
fromCodepoint(int) string -- Returns the one-rune string for the code point; throws on a negative, out-of-range or surrogate value.
`)
}
