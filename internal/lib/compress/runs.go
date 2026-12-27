// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"bytes"

	"jennifer-lang.dev/jennifer/internal/dataerr"
)

// runsDecode expands byte runs (M33.24): a length byte below 128 is followed
// by that many bytes + 1, one above 128 by a byte to repeat 257 - length
// times. 128 does nothing in "packbits" (TIFF's compression 32773) and ends
// the data in "runlength" (PDF's RunLengthDecode), where it is required and
// nothing may follow. Output past limit is a *capError.
func runsDecode(algo string, data []byte, limit int64) ([]byte, error) {
	var out []byte
	for pos := 0; pos < len(data); {
		length := int(data[pos])
		pos++
		if length == 128 {
			if algo == "packbits" {
				continue
			}
			if pos < len(data) {
				return nil, dataerr.New(dataKind, "%d byte(s) after the end of the runlength data", len(data)-pos)
			}
			return out, nil
		}
		size, take := length+1, length+1
		if length > 128 {
			size, take = 257-length, 1
		}
		if take > len(data)-pos {
			return nil, dataerr.New(dataKind, "the %s data ends inside a run", algo)
		}
		if int64(len(out)) > limit-int64(size) {
			return nil, &capError{limit}
		}
		if length > 128 {
			out = append(out, bytes.Repeat(data[pos:pos+1], size)...)
		} else {
			out = append(out, data[pos:pos+take]...)
		}
		pos += take
	}
	if algo == "runlength" {
		return nil, dataerr.New(dataKind, "the runlength data ends without an end byte (128)")
	}
	return out, nil
}
