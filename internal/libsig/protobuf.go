// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("protobuf", "protobuf")
	addErrorStruct("protobuf", "ProtobufError")
	add("protobuf", `
owned decode(bytes) list of protobuf.Field
owned decodeWith(bytes, protobuf.DecodeOptions) list of protobuf.Field
owned encode(list of protobuf.Field) bytes
find(list of protobuf.Field, int) list of protobuf.Field
first(list of protobuf.Field, int) protobuf.Field
asSint(protobuf.Field) int
asUint64(protobuf.Field) int
asBool(protobuf.Field) bool
asFloat(protobuf.Field) float
asDouble(protobuf.Field) float
asString(protobuf.Field) string
owned asPacked(string, protobuf.Field) list of int|list of float|list of bool
owned asPackedText(string, protobuf.Field) list of string
asText(string, protobuf.Field) string
varintField(int, int) protobuf.Field
sintField(int, int) protobuf.Field
fixed32Field(int, int) protobuf.Field
fixed64Field(int, int) protobuf.Field
floatField(int, float) protobuf.Field
doubleField(int, float) protobuf.Field
boolField(int, bool) protobuf.Field
owned stringField(int, string) protobuf.Field
owned bytesField(int, bytes) protobuf.Field
owned messageField(int, list of protobuf.Field) protobuf.Field
owned packedField(string, int, list of any) protobuf.Field
owned varintBytes(int) bytes
readVarint(bytes, int) protobuf.VarintRead
owned readDelimited(bytes, int) protobuf.DelimitedRead
owned delimited(bytes) bytes
`)
}
