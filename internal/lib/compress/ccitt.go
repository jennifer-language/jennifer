// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"strings"
	"sync"

	"jennifer-lang.dev/jennifer/internal/dataerr"
)

// CCITT Group 4 (ITU-T T.6) as PDF's CCITTFaxDecode (/K below 0) and TIFF's
// compression 4 use it (M33.24), decoding only. A row is coded as the columns
// where its colour changes, each relative to the row above ("vertical"), as a
// pair of run lengths ("horizontal"), or by skipping a run above ("pass"). The
// row above the first is white.

// The code words of T.4 tables 2 and 3: the runs of 0 to 63 of each colour,
// their make-up codes for 64, 128, ... 1728, and those for 1792 to 2560, which
// both share.
const (
	ccittWhite = "00110101 000111 0111 1000 1011 1100 1110 1111 10011 10100 00111 01000 001000 " +
		"000011 110100 110101 101010 101011 0100111 0001100 0001000 0010111 0000011 " +
		"0000100 0101000 0101011 0010011 0100100 0011000 00000010 00000011 00011010 " +
		"00011011 00010010 00010011 00010100 00010101 00010110 00010111 00101000 " +
		"00101001 00101010 00101011 00101100 00101101 00000100 00000101 00001010 " +
		"00001011 01010010 01010011 01010100 01010101 00100100 00100101 01011000 " +
		"01011001 01011010 01011011 01001010 01001011 00110010 00110011 00110100"
	ccittWhiteLong = "11011 10010 010111 0110111 00110110 00110111 01100100 01100101 01101000 " +
		"01100111 011001100 011001101 011010010 011010011 011010100 011010101 " +
		"011010110 011010111 011011000 011011001 011011010 011011011 010011000 " +
		"010011001 010011010 011000 010011011"
	ccittBlack = "0000110111 010 11 10 011 0011 0010 00011 000101 000100 0000100 0000101 " +
		"0000111 00000100 00000111 000011000 0000010111 0000011000 0000001000 " +
		"00001100111 00001101000 00001101100 00000110111 00000101000 00000010111 " +
		"00000011000 000011001010 000011001011 000011001100 000011001101 000001101000 " +
		"000001101001 000001101010 000001101011 000011010010 000011010011 " +
		"000011010100 000011010101 000011010110 000011010111 000001101100 " +
		"000001101101 000011011010 000011011011 000001010100 000001010101 " +
		"000001010110 000001010111 000001100100 000001100101 000001010010 " +
		"000001010011 000000100100 000000110111 000000111000 000000100111 " +
		"000000101000 000001011000 000001011001 000000101011 000000101100 " +
		"000001011010 000001100110 000001100111"
	ccittBlackLong = "0000001111 000011001000 000011001001 000001011011 000000110011 000000110100 " +
		"000000110101 0000001101100 0000001101101 0000001001010 0000001001011 " +
		"0000001001100 0000001001101 0000001110010 0000001110011 0000001110100 " +
		"0000001110101 0000001110110 0000001110111 0000001010010 0000001010011 " +
		"0000001010100 0000001010101 0000001011010 0000001011011 0000001100100 " +
		"0000001100101"
	ccittLong = "00000001000 00000001100 00000001101 000000010010 000000010011 000000010100 " +
		"000000010101 000000010110 000000010111 000000011100 000000011101 " +
		"000000011110 000000011111"
)

const (
	ccittWindow = 13 // the longest run code, in bits
	ccittEOL    = 0x001001
	// ccittMaxColumns bounds a row to 2 MiB, and the two lists of colour
	// changes a page is read with to 64 MiB each, so that one row cannot pass
	// memory when the caller lifts the output cap. A lower cap bounds the
	// lists too: a row that does not fit is refused before it is read.
	ccittMaxColumns = 1 << 24
)

// ccittRuns gives a run by the next 13 bits, white then black: the run length
// * 16 + the code's length, 0 where no code starts. Built on first use.
var ccittRuns = sync.OnceValue(func() *[2][1 << ccittWindow]uint16 {
	var t [2][1 << ccittWindow]uint16
	add := func(colour int, codes string, run, step int) {
		for _, code := range strings.Fields(codes) {
			first := 0
			for _, c := range code {
				first = first<<1 | int(c-'0')
			}
			free := ccittWindow - len(code)
			for i := first << free; i < (first+1)<<free; i++ {
				t[colour][i] = uint16(run<<4 | len(code))
			}
			run += step
		}
	}
	add(0, ccittWhite, 0, 1)
	add(0, ccittWhiteLong, 64, 64)
	add(1, ccittBlack, 0, 1)
	add(1, ccittBlackLong, 64, 64)
	for colour := range t {
		add(colour, ccittLong, 1792, 64)
	}
	return &t
})

// ccittOptions is how a page is coded: the ccittg4 fields of UnpackOptions.
type ccittOptions struct {
	columns   int
	rows      int64 // 0 reads to the end-of-block code
	blackIs1  bool
	byteAlign bool
}

// ccittReader reads codes from data, the first bit the highest of a byte.
type ccittReader struct {
	data []byte
	pos  int64 // in bits
}

// peek is the next n (at most 24) bits, zeros past the end of the data.
func (r *ccittReader) peek(n int) int {
	var v uint32
	for i := range int64(4) {
		v <<= 8
		if k := r.pos>>3 + i; k < int64(len(r.data)) {
			v |= uint32(r.data[k])
		}
	}
	return int(v << (r.pos & 7) >> (32 - n))
}

// past reports that a code was read that ends after the data.
func (r *ccittReader) past() bool { return r.pos > int64(len(r.data))*8 }

// damaged is the error for a code at pos that row y cannot hold; near the end
// of the data it may be cut off instead.
func (r *ccittReader) damaged(y int64) error {
	if r.pos+ccittWindow > int64(len(r.data))*8 {
		return dataerr.New(dataKind, "the ccittg4 data ends early or is damaged in row %d", y)
	}
	return dataerr.New(dataKind, "the ccittg4 data is damaged in row %d", y)
}

// run reads one run length of a colour (0 white, 1 black): any number of
// make-up codes and the code of 0 to 63 that ends them. A run past limit is
// damaged data.
func (r *ccittReader) run(colour, limit int, y int64) (int, error) {
	n := 0
	for {
		code := int(ccittRuns()[colour][r.peek(ccittWindow)])
		if code == 0 || n+code>>4 > limit {
			return 0, r.damaged(y)
		}
		r.pos += int64(code & 15)
		if r.past() {
			return 0, r.damaged(y)
		}
		n += code >> 4
		if code>>4 < 64 {
			return n, nil
		}
	}
}

// align moves to the next byte boundary, over fill bits that must be 0.
func (r *ccittReader) align(y int64) error {
	if fill := int(-r.pos & 7); fill > 0 {
		if r.peek(fill) != 0 {
			return dataerr.New(dataKind, "the ccittg4 fill bits before row %d are not 0", y)
		}
		r.pos += int64(fill)
	}
	return nil
}

// row reads row y into cur, the columns where the colour changes in strictly
// ascending order, the first to black; above is the row before it.
func (r *ccittReader) row(above, cur []int32, width int, y int64) ([]int32, error) {
	at := -1 // the last change; -1 is the white pixel before the row
	p := 0   // the first change above right of `at`
	change := func(i int) int {
		if i < len(above) {
			return int(above[i])
		}
		return width
	}
	for at < width {
		for p < len(above) && int(above[p]) <= at {
			p++
		}
		// b1: the first change above, right of `at`, to the other colour. An
		// even index changes to black.
		colour := len(cur) & 1
		b1 := p
		if b1&1 != colour {
			b1++
		}
		var delta, size int
		switch w := r.peek(7); {
		case w >= 0x40: // 1
			size = 1
		case w >= 0x30: // 011
			delta, size = 1, 3
		case w >= 0x20: // 010
			delta, size = -1, 3
		case w >= 0x10: // 001: a run of this colour and one of the other
			r.pos += 3
			at = max(at, 0)
			for k := range 2 {
				n, err := r.run(colour^k, width-at, y)
				if err != nil {
					return nil, err
				}
				at += n
				if at == width {
					// The end of the row; a white run reaching it is
					// followed by an empty black one.
					continue
				}
				// An empty run inside a row is no change: the runs on
				// either side of it are one.
				if last := len(cur) - 1; last >= 0 && int(cur[last]) == at {
					cur = cur[:last]
				} else {
					cur = append(cur, int32(at))
				}
			}
			continue
		case w >= 0x08: // 0001: this colour goes on under the next run above
			r.pos += 4
			at = change(b1 + 1)
			if at >= width || r.past() {
				return nil, r.damaged(y)
			}
			continue
		case w >= 0x06: // 000011
			delta, size = 2, 6
		case w >= 0x04: // 000010
			delta, size = -2, 6
		case w == 0x03: // 0000011
			delta, size = 3, 7
		case w == 0x02: // 0000010
			delta, size = -3, 7
		default:
			return nil, r.damaged(y)
		}
		next := change(b1) + delta
		if next <= at || next > width {
			return nil, r.damaged(y)
		}
		r.pos += int64(size)
		if r.past() {
			return nil, r.damaged(y)
		}
		if next < width {
			cur = append(cur, int32(next))
		}
		at = next
	}
	return cur, nil
}

// ccittDecode decompresses a page into packed rows, 8 pixels to a byte, the
// first in the highest bit; the bits after a row's last pixel are 0. Output
// past limit is a *capError.
func ccittDecode(data []byte, o ccittOptions, limit int64) ([]byte, error) {
	r := &ccittReader{data: data}
	stride := int64(o.columns+7) / 8
	if o.rows > limit/stride {
		return nil, &capError{limit}
	}
	var out []byte
	var above, cur []int32
	for y := int64(0); ; y++ {
		if o.byteAlign {
			if err := r.align(y); err != nil {
				return nil, err
			}
		}
		// The end-of-block code: required without a row count, allowed after
		// the last row with one.
		end := r.peek(24) == ccittEOL
		if end && o.rows > 0 && y < o.rows {
			return nil, dataerr.New(dataKind, "the ccittg4 data ends after %d of %d rows", y, o.rows)
		}
		if end {
			r.pos += 24
		}
		if end || o.rows > 0 && y == o.rows {
			break
		}
		if r.pos >= int64(len(data))*8 {
			return nil, dataerr.New(dataKind, "the ccittg4 data ends after %d rows without an end-of-block code", y)
		}
		if int64(len(out)) > limit-stride {
			return nil, &capError{limit}
		}
		var err error
		if cur, err = r.row(above, cur[:0], o.columns, y); err != nil {
			return nil, err
		}
		out = ccittDraw(out, cur, o.columns, int(stride), o.blackIs1)
		above, cur = cur, above
	}
	if rest := int64(len(data)) - (r.pos+7)/8; rest > 0 {
		return nil, dataerr.New(dataKind, "%d byte(s) after the end of the ccittg4 data", rest)
	}
	return out, nil
}

// ccittDraw appends one packed row to out, from the columns where its colour
// changes.
func ccittDraw(out []byte, row []int32, width, stride int, blackIs1 bool) []byte {
	start := len(out)
	out = append(out, make([]byte, stride)...)
	line := out[start:]
	for i := 0; i < len(row); i += 2 {
		to := width
		if i+1 < len(row) {
			to = int(row[i+1])
		}
		setBits(line, int(row[i]), to)
	}
	if !blackIs1 {
		for i := range line {
			line[i] = ^line[i]
		}
		if used := width & 7; used != 0 {
			line[stride-1] &= 0xFF << (8 - used)
		}
	}
	return out
}

// setBits sets the pixels from to to-1 of a packed row.
func setBits(line []byte, from, to int) {
	first, last := from>>3, (to-1)>>3
	head, tail := byte(0xFF)>>(from&7), byte(0xFF)<<(7-(to-1)&7)
	if first == last {
		line[first] |= head & tail
		return
	}
	line[first] |= head
	for i := first + 1; i < last; i++ {
		line[i] = 0xFF
	}
	line[last] |= tail
}
