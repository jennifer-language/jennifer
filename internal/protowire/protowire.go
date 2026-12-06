// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package protowire is the Protocol Buffers wire encoder, schema-free and
// dependency-free: varints, tags and (field number, wire type, value) records.
// The `protobuf` library encodes with it, and so does the profiler's pprof
// writer (internal/profile), so the project carries one encoder. Decoding,
// with its caps and error kinds, stays in the library.
package protowire

// Wire types. 3 and 4 (start / end group) are proto2's deprecated groups; 6 and
// 7 are unassigned.
const (
	Varint  = 0
	Fixed64 = 1
	Bytes   = 2
	Fixed32 = 5
)

// MaxVarintLen is the longest a 64-bit varint can be.
const MaxVarintLen = 10

// Field is one record: Value holds a varint or the raw bits of a fixed32 /
// fixed64, Data a length-delimited payload.
type Field struct {
	Number int64
	Wire   int
	Value  uint64
	Data   []byte
}

// AppendVarint appends v as a base-128 varint.
func AppendVarint(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

// VarintLen is the encoded size of v.
func VarintLen(v uint64) int {
	n := 1
	for v >= 0x80 {
		v >>= 7
		n++
	}
	return n
}

// AppendTag appends the tag of field number with wire type wire.
func AppendTag(dst []byte, number int64, wire int) []byte {
	return AppendVarint(dst, uint64(number)<<3|uint64(wire))
}

// EncodedLen is the encoded size of f.
func EncodedLen(f Field) int {
	n := VarintLen(uint64(f.Number)<<3 | uint64(f.Wire))
	switch f.Wire {
	case Varint:
		n += VarintLen(f.Value)
	case Fixed64:
		n += 8
	case Fixed32:
		n += 4
	case Bytes:
		n += VarintLen(uint64(len(f.Data))) + len(f.Data)
	}
	return n
}

// AppendField appends f's encoding. f must be valid: a field number in
// [1, 2^29 - 1] and one of the four wire types.
func AppendField(dst []byte, f Field) []byte {
	dst = AppendTag(dst, f.Number, f.Wire)
	switch f.Wire {
	case Varint:
		dst = AppendVarint(dst, f.Value)
	case Fixed64:
		dst = PutLE64(dst, f.Value)
	case Fixed32:
		dst = PutLE32(dst, uint32(f.Value))
	case Bytes:
		dst = AppendVarint(dst, uint64(len(f.Data)))
		dst = append(dst, f.Data...)
	}
	return dst
}

// Encode writes fields in order into one exactly-sized buffer.
func Encode(fields []Field) []byte {
	n := 0
	for _, f := range fields {
		n += EncodedLen(f)
	}
	out := make([]byte, 0, n)
	for _, f := range fields {
		out = AppendField(out, f)
	}
	return out
}

// PutLE32 appends v little-endian (a fixed32).
func PutLE32(dst []byte, v uint32) []byte {
	return append(dst, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

// PutLE64 appends v little-endian (a fixed64).
func PutLE64(dst []byte, v uint64) []byte {
	return PutLE32(PutLE32(dst, uint32(v)), uint32(v>>32))
}
