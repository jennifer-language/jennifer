// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("binary", `
owned make(int, int?) bytes
owned concat(bytes, bytes) bytes
owned join(list of bytes, bytes?) bytes
indexOf(bytes, bytes, int?, int?) int
contains(bytes, bytes) bool
owned split(bytes, bytes) list of bytes
startsWith(bytes, bytes) bool
endsWith(bytes, bytes) bool
owned bitXor(bytes, bytes) bytes
owned bitAnd(bytes, bytes) bytes
owned bitOr(bytes, bytes) bytes
owned bitNot(bytes) bytes
readInt(string, bytes, int, int) int
readUint(string, bytes, int, int) int
readFloat(string, bytes, int, int) float
owned readInts(string, bytes, int, int, int, int?) list of int
owned readFloats(string, bytes, int, int, int, int?) list of float
owned fromInt(string, int, int) bytes
owned fromUint(string, int, int) bytes
owned fromFloat(string, float, int) bytes
owned fromInts(string, list of int, int) bytes
owned fromFloats(string, list of float, int) bytes
owned setInt(string, bytes, int, int, int) bytes
owned setUint(string, bytes, int, int, int) bytes
owned setFloat(string, bytes, int, float, int) bytes
`)
}
