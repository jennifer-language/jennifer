// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/dataerr"
)

// LZW as PDF's LZWDecode filter and TIFF's LZW compression use it (M30.27):
// MSB-first codes of 9 to 12 bits, 8-bit literals, a clear code 256 and an
// end code 257, the first free code 258. With "early change" (PDF's
// /EarlyChange 1, the default, and TIFF) the code width grows one code before
// the table needs it; Go's compress/lzw implements only the late form.

const (
	lzwClear    = 256
	lzwEnd      = 257
	lzwFirst    = 258
	lzwMaxWidth = 12
	lzwMaxCodes = 1 << lzwMaxWidth
)

// lzwWidth is the code width for the next code when `next` codes are in the
// table; early is 1 for early change, 0 for late.
func lzwWidth(next, early int) int {
	w := 9
	for w < lzwMaxWidth && next+early >= 1<<w {
		w++
	}
	return w
}

// lzwDecode decompresses data, refusing output past limit (a *capError). A
// code past the table, a stream without an end code, or bytes after the end
// code are data errors.
func lzwDecode(data []byte, early int, limit int64) ([]byte, error) {
	var (
		prefix [lzwMaxCodes]int32
		suffix [lzwMaxCodes]byte
		first  [lzwMaxCodes]byte
		length [lzwMaxCodes]int32
	)
	for i := 0; i < 256; i++ {
		prefix[i], suffix[i], first[i], length[i] = -1, byte(i), byte(i), 1
	}
	var out []byte
	var buf uint64
	nbits, pos := 0, 0
	next, prev := lzwFirst, -1
	scratch := make([]byte, 0, lzwMaxCodes)
	for {
		width := lzwWidth(next, early)
		for nbits < width && pos < len(data) {
			buf = buf<<8 | uint64(data[pos])
			pos++
			nbits += 8
		}
		if nbits < width {
			return nil, dataerr.New(dataKind, "the lzw data ends without an end code (257)")
		}
		code := int(buf>>(nbits-width)) & (1<<width - 1)
		nbits -= width
		buf &= 1<<nbits - 1
		switch {
		case code == lzwClear:
			next, prev = lzwFirst, -1
			continue
		case code == lzwEnd:
			if pos < len(data) {
				return nil, dataerr.New(dataKind, "%d byte(s) after the end of the lzw stream", len(data)-pos)
			}
			return out, nil
		}
		var entry int
		switch {
		case prev < 0:
			if code > 255 {
				return nil, dataerr.New(dataKind, "the lzw data starts with code %d, not a literal", code)
			}
			entry = code
		case code < next:
			entry = code
			if next < lzwMaxCodes {
				prefix[next], suffix[next], first[next], length[next] = int32(prev), first[code], first[prev], length[prev]+1
				next++
			}
		case code == next && next < lzwMaxCodes:
			// The code being defined: the previous string plus its own first byte.
			prefix[next], suffix[next], first[next], length[next] = int32(prev), first[prev], first[prev], length[prev]+1
			next++
			entry = code
		default:
			return nil, dataerr.New(dataKind, "lzw code %d is past the table (%d codes)", code, next)
		}
		n := int(length[entry])
		if int64(len(out)+n) > limit {
			return nil, &capError{limit}
		}
		scratch = scratch[:n]
		for c, i := entry, n-1; i >= 0; i-- {
			scratch[i] = suffix[c]
			c = int(prefix[c])
		}
		out = append(out, scratch...)
		prev = entry
	}
}

// lzwEncode compresses data in the early-change form PDF and TIFF read: a
// clear code first, a clear code again when the table reaches 4094 entries
// (as libtiff does, before 12-bit codes run out), and the end code last.
func lzwEncode(data []byte) []byte {
	const early = 1
	var out []byte
	var buf uint64
	nbits := 0
	emit := func(code, width int) {
		buf = buf<<width | uint64(code)
		nbits += width
		for nbits >= 8 {
			out = append(out, byte(buf>>(nbits-8)))
			nbits -= 8
		}
		buf &= 1<<nbits - 1
	}
	// The decoder adds a table entry for every code but the first of a
	// table, so it reads each code with the width of a table one entry
	// smaller than the encoder's (decoderNext).
	table := map[int]int{}
	next, fresh := lzwFirst, true
	put := func(code int) {
		emit(code, lzwWidth(decoderNext(next, fresh), early))
		fresh = false
	}
	put(lzwClear)
	fresh = true
	if len(data) > 0 {
		cur := int(data[0])
		for _, b := range data[1:] {
			key := cur<<8 | int(b)
			if code, ok := table[key]; ok {
				cur = code
				continue
			}
			put(cur)
			table[key] = next
			next++
			cur = int(b)
			if next >= 4094 {
				put(lzwClear)
				table = map[int]int{}
				next, fresh = lzwFirst, true
			}
		}
		put(cur)
		next++
	}
	put(lzwEnd)
	if nbits > 0 {
		out = append(out, byte(buf<<(8-nbits)))
	}
	return out
}

// decoderNext is the decoder's table size when it reads the encoder's next
// code: one entry behind, except before the first code of a table.
func decoderNext(next int, fresh bool) int {
	if fresh {
		return next
	}
	return next - 1
}

// lzwOptionsError names what lzw does not take.
func lzwOptionsError(fn, what string) error {
	return fmt.Errorf("%s: lzw has no %s", fn, what)
}
