// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("binary", `
-- note: A value outside the size's range throws, never truncates.
owned make(int, int?) bytes -- Returns a buffer of the given length filled with zero bytes or the optional fill byte; at most 256 MiB (32 MiB on jennifer-tiny).
owned concat(bytes, bytes) bytes -- Returns the two byte sequences joined into one.
owned join(list of bytes, bytes?) bytes -- Concatenates every element of the list in O(n), with the optional separator between adjacent pieces.
indexOf(bytes, bytes, int?, int?) int -- Returns the absolute index of the first occurrence of the needle, optionally within [from, limit), or -1 if absent.
contains(bytes, bytes) bool -- Reports whether the needle occurs in the data.
owned split(bytes, bytes) list of bytes -- Splits the data at every occurrence of a non-empty separator, keeping empty pieces.
startsWith(bytes, bytes) bool -- Reports whether the data begins with the prefix.
endsWith(bytes, bytes) bool -- Reports whether the data ends with the suffix.
owned bitXor(bytes, bytes) bytes -- Returns the data XOR the non-empty key, the key repeated over the data; the result has the data's length.
owned bitAnd(bytes, bytes) bytes -- Returns the data AND the non-empty key, the key repeated over the data; the result has the data's length.
owned bitOr(bytes, bytes) bytes -- Returns the data OR the non-empty key, the key repeated over the data; the result has the data's length.
owned bitNot(bytes) bytes -- Returns the data with every bit inverted.
owned reverseBits(bytes) bytes -- Returns the data with the bits of every byte mirrored, the bytes keeping their order.
readInt(string, bytes, int, int) int -- Reads a signed integer of 1, 2, 4 or 8 bytes at the offset in "le" or "be" byte order.
readUint(string, bytes, int, int) int -- Reads an unsigned integer of 1, 2, 4 or 8 bytes at the offset; an 8-byte value above the int range throws.
readFloat(string, bytes, int, int) float -- Reads an IEEE 754 float of 4 or 8 bytes at the offset; a NaN or infinity throws.
owned readInts(string, bytes, int, int, int, int?) list of int -- Reads a count of signed integers of the given size from the offset, an optional stride apart (default the size).
owned readFloats(string, bytes, int, int, int, int?) list of float -- Reads a count of IEEE 754 floats of the given size from the offset, an optional stride apart (default the size).
owned fromInt(string, int, int) bytes -- Encodes the integer in 1, 2, 4 or 8 bytes, two's complement, in "le" or "be" order; out-of-range values throw.
owned fromUint(string, int, int) bytes -- Encodes the non-negative integer unsigned in 1, 2, 4 or 8 bytes in "le" or "be" order; out-of-range values throw.
owned fromFloat(string, float, int) bytes -- Encodes the float as a 4- or 8-byte IEEE 754 value in "le" or "be" order; NaN and infinity throw.
owned fromInts(string, list of int, int) bytes -- Encodes every integer of the list, two's complement in the given size, back to back.
owned fromFloats(string, list of float, int) bytes -- Encodes every float of the list as 4- or 8-byte IEEE 754 values, back to back.
owned setInt(string, bytes, int, int, int) bytes -- Returns a copy of the data with the signed integer written at the offset, as fromInt encodes it.
owned setUint(string, bytes, int, int, int) bytes -- Returns a copy of the data with the unsigned integer written at the offset, as fromUint encodes it.
owned setFloat(string, bytes, int, float, int) bytes -- Returns a copy of the data with the float written at the offset, as fromFloat encodes it.
`)
}
