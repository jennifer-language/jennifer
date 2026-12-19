// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("protobuf", "protobuf")
	addErrorStruct("protobuf", "ProtobufError")
	add("protobuf", "-- note: No schema: `decode` reads one level (nested: `decode($f.data)`).")
	add("protobuf", `
owned decode(bytes, protobuf.DecodeOptions?) list of protobuf.Field -- Decodes one message level into its fields in wire order under the options' lower maxFields; malformed wire data throws kind "protobuf".
owned decodeWith(bytes, protobuf.DecodeOptions) list of protobuf.Field -- Deprecated alias of protobuf.decode with the options (removed in 0.32.0).
owned encode(list of protobuf.Field) bytes -- Encodes the fields in order as protobuf wire bytes with minimal varints.
find(list of protobuf.Field, int) list of protobuf.Field -- Returns every occurrence of the field number in order, or an empty list if none.
first(list of protobuf.Field, int) protobuf.Field -- Returns the first occurrence of the field number; throws if there is none.
asSint(protobuf.Field) int -- Returns the signed reading of a field: zigzag sint32 / sint64 of a varint, sign-extended sfixed32 or sfixed64.
asUint64(protobuf.Field) int -- Returns a varint, fixed32 or fixed64 field as unsigned; a value of 2^63 or more throws.
asBool(protobuf.Field) bool -- Returns a varint field of 0 or 1 as a bool; any other value throws kind "protobuf".
asFloat(protobuf.Field) float -- Returns a fixed32 field as a float32 value; NaN or infinity throws.
asDouble(protobuf.Field) float -- Returns a fixed64 field as a double value; NaN or infinity throws.
asString(protobuf.Field) string -- Returns a length-delimited field as a string; invalid UTF-8 throws kind "protobuf".
owned asPacked(string, protobuf.Field) list of int|list of float|list of bool -- Reads a packed repeated scalar of the named kind ("int32", "double", "bool", ...); an unpacked field reads as one element.
owned asPackedText(string, protobuf.Field) list of string -- Reads a packed repeated scalar like asPacked, each value as the exact text asText writes.
asText(string, protobuf.Field) string -- Returns one field of the named scalar kind as exact text, including uint64 values, NaN and infinities other readers refuse.
varintField(int, int) protobuf.Field -- Builds a varint field (int32, int64, uint32, uint64, enum) for the field number; a negative value takes 10 bytes.
sintField(int, int) protobuf.Field -- Builds a zigzag-encoded sint32 / sint64 varint field for the field number.
fixed32Field(int, int) protobuf.Field -- Builds a fixed32 or sfixed32 field for the field number from a value in -2^31 to 2^32 - 1.
fixed64Field(int, int) protobuf.Field -- Builds a fixed64 / sfixed64 field for the field number from the value's raw 64 bits.
floatField(int, float) protobuf.Field -- Builds a fixed32 float field, rounding to the nearest float32; a value rounding to infinity throws.
doubleField(int, float) protobuf.Field -- Builds a fixed64 double field for the field number from a finite float.
boolField(int, bool) protobuf.Field -- Builds a varint field of 0 or 1 for the field number.
owned stringField(int, string) protobuf.Field -- Builds a length-delimited field holding the string's UTF-8 bytes.
owned bytesField(int, bytes) protobuf.Field -- Builds a length-delimited field holding the bytes.
owned messageField(int, list of protobuf.Field) protobuf.Field -- Builds a length-delimited field holding the encoded nested message.
owned packedField(string, int, list of any) protobuf.Field -- Builds a packed repeated scalar field of the named kind, range-checking each value.
owned varintBytes(int) bytes -- Returns the value's 64 bits encoded as a protobuf varint.
readVarint(bytes, int) protobuf.VarintRead -- Reads the varint at the offset, returning its value and the offset after it; malformed data throws kind "protobuf".
owned readDelimited(bytes, int) protobuf.DelimitedRead -- Reads the varint-length-prefixed message at the offset, returning its data and the offset after it.
owned delimited(bytes) bytes -- Returns the message prefixed with its length as a varint.
`)
}
