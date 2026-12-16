// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("msgpack", "msgpack")
	addErrorStruct("msgpack", "MsgpackError")
	add("msgpack", `
# shared document surface (internal/lib/doctree)
typeOf(msgpack.Value, string?) string -- Returns the type name of the node at the optional JSON Pointer path ("int", "map", ...), or "missing" when a well-formed path does not resolve.
get(msgpack.Value, string?) msgpack.Value -- Returns the node at the optional JSON Pointer path as a msgpack.Value sharing the sub-tree; a path that does not resolve throws.
has(msgpack.Value, string) bool -- Reports whether the JSON Pointer path resolves to a node; a malformed path throws.
owned keys(msgpack.Value, string?) list of string -- Returns the keys of the map at the optional JSON Pointer path in document order, an integer key in decimal; a node that is not a map throws.
owned keyKinds(msgpack.Value, string?) list of string -- Returns "int" or "string" for each key of the map at the optional JSON Pointer path, in keys order.
length(msgpack.Value, string?) int -- Returns the element count of the list or member count of the map at the optional JSON Pointer path; a scalar throws.
asInt(msgpack.Value, string?) int -- Returns the int node at the optional JSON Pointer path; a float node throws, and an integer outside int64 throws kind "msgpack".
asFloat(msgpack.Value, string?) float -- Returns the number at the optional JSON Pointer path as a float, an integer only when exact (else kind "msgpack"); a non-finite float throws.
asString(msgpack.Value, string?) string -- Returns the string node at the optional JSON Pointer path; a node of another type throws.
owned asBytes(msgpack.Value, string?) bytes -- Returns the bin node at the optional JSON Pointer path as bytes; a node of another type throws.
owned asFloats(msgpack.Value, string?) list of float -- Returns the list at the optional JSON Pointer path as a list of float, each element read as asFloat reads it; the first bad element throws.
owned asInts(msgpack.Value, string?) list of int -- Returns the list at the optional JSON Pointer path as a list of int, each element read as asInt reads it; the first bad element throws.
owned asStrings(msgpack.Value, string?) list of string -- Returns the list at the optional JSON Pointer path as a list of string; the first element that is not a string throws.
asBool(msgpack.Value, string?) bool -- Returns the bool node at the optional JSON Pointer path; a node of another type throws.
asDecimal(msgpack.Value, string?) decimal.Decimal -- Returns the number at the optional JSON Pointer path as a decimal.Decimal, every digit of an integer kept, even outside int64.
isNull(msgpack.Value, string?) bool -- Reports whether the node at the optional JSON Pointer path is null.
isDatetime(msgpack.Value, string?) bool -- Reports whether the node at the optional JSON Pointer path is a timestamp-extension datetime that asDatetime reads.
owned asDatetime(msgpack.Value, string?) time.Time -- Returns the timestamp at the optional JSON Pointer path as a UTC time.Time; another node type or an instant outside its range throws.
list(list of any?) msgpack.Value -- Returns a new msgpack.Value list, empty or converted in one step from a Jennifer list.
map(map of any to any?) msgpack.Value -- Returns a new msgpack.Value map, empty or converted in one step from a Jennifer map, int keys kept as integers.
scalar(any) msgpack.Value -- Returns one scalar value as a msgpack.Value; a list or map throws (list and map build those).
set(msgpack.Value, string, any) msgpack.Value -- Returns a copy with the value upserted at the map key or replacing the in-range list index at the path; "" replaces the whole.
setIntKey(msgpack.Value, string, int, any) msgpack.Value -- Returns a copy with the integer key upserted to the value in the map at the path.
insert(msgpack.Value, string, any) msgpack.Value -- Returns a copy with the value inserted into the list before the index at the path, or at its end for "-".
append(msgpack.Value, string, any) msgpack.Value -- Returns a copy with the value pushed onto the end of the list at the path.
remove(msgpack.Value, string) msgpack.Value -- Returns a copy without the map member or list element at the path; a path that does not resolve throws.
move(msgpack.Value, string, string) msgpack.Value -- Returns a copy with the subtree at the first path removed and set at the second path.
decode(bytes, msgpack.DecodeOptions?) msgpack.Value -- Decodes exactly one MessagePack object under the options' lower depth and node caps; malformed input or trailing bytes throw a MsgpackError.
decodeWith(bytes, msgpack.DecodeOptions) msgpack.Value -- Deprecated alias of msgpack.decode with the options (removed in 0.32.0).
owned encode(any) bytes -- Encodes a msgpack.Value or native value as MessagePack, each value in its smallest format.
`)
}
