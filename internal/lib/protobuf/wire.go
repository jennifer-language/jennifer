// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package protobuflib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/limits"
)

// The Protocol Buffers wire format, schema-free: a message is a run of
// (tag, value) records, the tag a varint holding field number << 3 | wire type.
// This file is the byte codec; protobuflib.go is the Jennifer-facing surface.

// Wire types. 3 and 4 (start / end group) are proto2's deprecated groups,
// refused by name; 6 and 7 are unassigned.
const (
	wireVarint     = 0
	wireFixed64    = 1
	wireBytes      = 2
	wireStartGroup = 3
	wireEndGroup   = 4
	wireFixed32    = 5
)

// maxFieldNumber is the largest field number the format allows (2^29 - 1).
const maxFieldNumber = 1<<29 - 1

// maxVarintLen is the longest a 64-bit varint can be.
const maxVarintLen = 10

// fieldNodes is what one decoded Field costs against the decode node budget
// (limits.MaxDecodedNodes). A Field is a list element and a struct of four
// fields, about 300 bytes at the decode peak against the 80 to 200 bytes of a
// json / toml node, so it counts as two nodes and the budget bounds memory as
// it does for those decoders.
const fieldNodes = 2

// maxFields is the per-decode field-count budget (1M on the default build,
// 128K on jennifer-tiny): the node budget over fieldNodes. decodeWith's
// maxFields lowers it for one call. Every field costs
// at least two input bytes, so the input size bounds the work too, and the
// budget bounds the Field list it builds.
var maxFields = limits.MaxDecodedNodes / fieldNodes

// maxPackedValues caps the values one asPacked returns: each is a single
// list element, one node. It has no option: every value takes at least one
// byte of the field's data, so a caller bounds the count by len(field.data).
var maxPackedValues = limits.MaxDecodedNodes

// field is one decoded or to-be-encoded record: value holds a varint or the
// raw bits of a fixed32 / fixed64, data a length-delimited payload.
type field struct {
	number int64
	wire   int
	value  uint64
	data   []byte
}

// wireError is a failure reading wire data: kind "protobuf" for malformed
// input, "limit" for the field budget; offset is the byte offset of the
// failing field (or varint) in the input.
type wireError struct {
	kind   string
	msg    string
	offset int
}

func (e *wireError) Error() string { return e.msg }

func malformed(offset int, format string, a ...any) *wireError {
	return &wireError{kind: "protobuf", msg: fmt.Sprintf(format, a...), offset: offset}
}

// wireName is the Field.wire string of a wire type.
func wireName(w int) string {
	switch w {
	case wireVarint:
		return "varint"
	case wireFixed64:
		return "fixed64"
	case wireBytes:
		return "bytes"
	case wireFixed32:
		return "fixed32"
	}
	return ""
}

// wireByName is the inverse of wireName; ok is false for an unknown name.
func wireByName(s string) (int, bool) {
	switch s {
	case "varint":
		return wireVarint, true
	case "fixed64":
		return wireFixed64, true
	case "bytes":
		return wireBytes, true
	case "fixed32":
		return wireFixed32, true
	}
	return 0, false
}

// readVarint reads the varint at b[off:]: its value and the offset after it.
// A varint that runs past the end is truncated; one longer than 10 bytes, or
// whose 10th byte carries more than the 64th bit, does not fit 64 bits.
// Non-minimal encodings (padding 0x80 bytes) are valid protobuf and accepted.
func readVarint(b []byte, off int) (uint64, int, *wireError) {
	var v uint64
	for i := 0; i < maxVarintLen; i++ {
		if off+i >= len(b) {
			return 0, 0, malformed(off, "truncated varint at offset %d", off)
		}
		c := b[off+i]
		if i == maxVarintLen-1 && c > 1 {
			if c&0x80 != 0 {
				return 0, 0, malformed(off, "varint at offset %d is longer than %d bytes", off, maxVarintLen)
			}
			return 0, 0, malformed(off, "varint at offset %d overflows 64 bits", off)
		}
		v |= uint64(c&0x7f) << (7 * uint(i))
		if c < 0x80 {
			return v, off + i + 1, nil
		}
	}
	// Unreachable: the 10th byte either ends the varint or is refused above.
	return 0, 0, malformed(off, "varint at offset %d is longer than %d bytes", off, maxVarintLen)
}

// appendVarint appends v as a minimal varint.
func appendVarint(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

// varintLen is the length of v's minimal varint.
func varintLen(v uint64) int {
	n := 1
	for v >= 0x80 {
		v >>= 7
		n++
	}
	return n
}

// zigzag maps a signed value to the unsigned sint32 / sint64 encoding.
func zigzag(n int64) uint64 { return uint64(n<<1) ^ uint64(n>>63) }

// unzigzag inverts zigzag.
func unzigzag(u uint64) int64 { return int64(u>>1) ^ -int64(u&1) }

// decodeMessage reads every field of one message level, in wire order. A
// length-delimited payload is copied out (its own backing, capacity = length),
// so a Field shares nothing with the input or with another Field.
//
// A first pass checks the input and counts the fields, so the list is
// allocated once at its final size: growing it by append would allocate
// several times the list's own size on a large input.
func decodeMessage(b []byte) ([]field, *wireError) {
	n, err := walkMessage(b, maxFields, nil)
	if err != nil {
		return nil, err
	}
	out := make([]field, 0, n)
	walkMessage(b, maxFields, func(f field) { out = append(out, f) })
	return out, nil
}

// walkMessage checks every field of b and returns how many there are; more
// than budget fields is a "limit" error. With a non-nil emit it also hands
// each field to emit, its payload copied out; a second walk of input a first
// one accepted cannot fail. With a nil emit it allocates nothing.
func walkMessage(b []byte, budget int, emit func(field)) (int, *wireError) {
	count := 0
	off := 0
	for off < len(b) {
		start := off
		tag, next, err := readVarint(b, off)
		if err != nil {
			return 0, err
		}
		num := tag >> 3
		wt := int(tag & 7)
		if num == 0 {
			return 0, malformed(start, "field number 0 at offset %d", start)
		}
		if num > maxFieldNumber {
			return 0, malformed(start, "field number %d at offset %d is above %d", num, start, maxFieldNumber)
		}
		if count >= budget {
			return 0, &wireError{kind: "limit", msg: fmt.Sprintf("more than %d fields (offset %d)", budget, start), offset: start}
		}
		f := field{number: int64(num), wire: wt}
		off = next
		switch wt {
		case wireVarint:
			v, n, err := readVarint(b, off)
			if err != nil {
				return 0, malformed(start, "field %d at offset %d: %s", num, start, err.msg)
			}
			f.value, off = v, n
		case wireFixed64:
			if len(b)-off < 8 {
				return 0, malformed(start, "field %d at offset %d: truncated fixed64", num, start)
			}
			f.value = le64(b[off:])
			off += 8
		case wireFixed32:
			if len(b)-off < 4 {
				return 0, malformed(start, "field %d at offset %d: truncated fixed32", num, start)
			}
			f.value = uint64(le32(b[off:]))
			off += 4
		case wireBytes:
			n, after, err := readVarint(b, off)
			if err != nil {
				return 0, malformed(start, "field %d at offset %d: length %s", num, start, err.msg)
			}
			// Checked against what is left before anything is allocated.
			if n > uint64(len(b)-after) {
				return 0, malformed(start, "field %d at offset %d: length %d is past the end of the input (%d bytes left)", num, start, n, len(b)-after)
			}
			if emit != nil {
				f.data = make([]byte, int(n))
				copy(f.data, b[after:after+int(n)])
			}
			off = after + int(n)
		case wireStartGroup, wireEndGroup:
			return 0, malformed(start, "field %d at offset %d uses the group wire type %d (deprecated proto2 groups are not supported)", num, start, wt)
		default:
			return 0, malformed(start, "field %d at offset %d has invalid wire type %d", num, start, wt)
		}
		if emit != nil {
			emit(f)
		}
		count++
	}
	return count, nil
}

// encodedLen is the encoded size of f.
func encodedLen(f field) int {
	n := varintLen(uint64(f.number)<<3 | uint64(f.wire))
	switch f.wire {
	case wireVarint:
		n += varintLen(f.value)
	case wireFixed64:
		n += 8
	case wireFixed32:
		n += 4
	case wireBytes:
		n += varintLen(uint64(len(f.data))) + len(f.data)
	}
	return n
}

// appendField appends f's encoding. f must be valid (checked by the caller).
func appendField(dst []byte, f field) []byte {
	dst = appendVarint(dst, uint64(f.number)<<3|uint64(f.wire))
	switch f.wire {
	case wireVarint:
		dst = appendVarint(dst, f.value)
	case wireFixed64:
		dst = putLE64(dst, f.value)
	case wireFixed32:
		dst = putLE32(dst, uint32(f.value))
	case wireBytes:
		dst = appendVarint(dst, uint64(len(f.data)))
		dst = append(dst, f.data...)
	}
	return dst
}

// encodeMessage writes fields in order into one exactly-sized buffer.
func encodeMessage(fields []field) []byte {
	n := 0
	for _, f := range fields {
		n += encodedLen(f)
	}
	out := make([]byte, 0, n)
	for _, f := range fields {
		out = appendField(out, f)
	}
	return out
}

func le32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func le64(b []byte) uint64 {
	return uint64(le32(b)) | uint64(le32(b[4:]))<<32
}

func putLE32(dst []byte, v uint32) []byte {
	return append(dst, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

func putLE64(dst []byte, v uint64) []byte {
	return putLE32(putLE32(dst, uint32(v)), uint32(v>>32))
}
