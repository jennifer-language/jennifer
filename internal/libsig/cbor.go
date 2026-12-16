// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("cbor", "cbor")
	addErrorStruct("cbor", "CborError")
	add("cbor", `
# shared document surface (internal/lib/doctree)
typeOf(cbor.Value, string?) string -- Returns the type name of the node at the optional JSON Pointer path ("int", "map", ...), or "missing" when a well-formed path does not resolve.
get(cbor.Value, string?) cbor.Value -- Returns the node at the optional JSON Pointer path as a cbor.Value sharing the sub-tree; a path that does not resolve throws.
has(cbor.Value, string) bool -- Reports whether the JSON Pointer path resolves to a node; a malformed path throws.
owned keys(cbor.Value, string?) list of string -- Returns the keys of the map at the optional JSON Pointer path in document order, an integer key in decimal; a node that is not a map throws.
owned keyKinds(cbor.Value, string?) list of string -- Returns "int" or "string" for each key of the map at the optional JSON Pointer path, in keys order.
length(cbor.Value, string?) int -- Returns the element count of the list or member count of the map at the optional JSON Pointer path; a scalar throws.
asInt(cbor.Value, string?) int -- Returns the int node at the optional JSON Pointer path; a float node throws, and an integer outside int64 throws kind "cbor".
asFloat(cbor.Value, string?) float -- Returns the number at the optional JSON Pointer path as a float, an integer only when exact (else kind "cbor"); a non-finite float throws.
asString(cbor.Value, string?) string -- Returns the string node at the optional JSON Pointer path; a node of another type throws.
owned asBytes(cbor.Value, string?) bytes -- Returns the byte string at the optional JSON Pointer path as bytes; a node of another type throws.
owned asFloats(cbor.Value, string?) list of float -- Returns the list at the optional JSON Pointer path as a list of float, each element read as asFloat reads it; the first bad element throws.
owned asInts(cbor.Value, string?) list of int -- Returns the list at the optional JSON Pointer path as a list of int, each element read as asInt reads it; the first bad element throws.
owned asStrings(cbor.Value, string?) list of string -- Returns the list at the optional JSON Pointer path as a list of string; the first element that is not a string throws.
asBool(cbor.Value, string?) bool -- Returns the bool node at the optional JSON Pointer path; a node of another type throws.
asDecimal(cbor.Value, string?) decimal.Decimal -- Returns the number at the optional JSON Pointer path as a decimal.Decimal, every digit of an integer kept, even outside int64.
isNull(cbor.Value, string?) bool -- Reports whether the node at the optional JSON Pointer path is null.
isDatetime(cbor.Value, string?) bool -- Reports whether the node at the optional JSON Pointer path is a datetime (tag 0 or 1) that asDatetime reads.
owned asDatetime(cbor.Value, string?) time.Time -- Returns the datetime (tag 0 or 1) at the optional JSON Pointer path as a time.Time; another node type or an instant outside its range throws.
list(list of any?) cbor.Value -- Returns a new cbor.Value list, empty or converted in one step from a Jennifer list.
map(map of any to any?) cbor.Value -- Returns a new cbor.Value map, empty or converted in one step from a Jennifer map, int keys kept as integers.
scalar(any) cbor.Value -- Returns one scalar value as a cbor.Value; a list or map throws (list and map build those).
set(cbor.Value, string, any) cbor.Value -- Returns a copy with the value upserted at the map key or replacing the in-range list index at the path; "" replaces the whole.
setIntKey(cbor.Value, string, int, any) cbor.Value -- Returns a copy with the integer key upserted to the value in the map at the path.
insert(cbor.Value, string, any) cbor.Value -- Returns a copy with the value inserted into the list before the index at the path, or at its end for "-".
append(cbor.Value, string, any) cbor.Value -- Returns a copy with the value pushed onto the end of the list at the path.
remove(cbor.Value, string) cbor.Value -- Returns a copy without the map member or list element at the path; a path that does not resolve throws.
move(cbor.Value, string, string) cbor.Value -- Returns a copy with the subtree at the first path removed and set at the second path.
decode(bytes, cbor.DecodeOptions?) cbor.Value -- Decodes exactly one CBOR data item into a cbor.Value under the options' lower depth and node caps; malformed input or trailing bytes throw a CborError.
decodeWith(bytes, cbor.DecodeOptions) cbor.Value -- Deprecated alias of cbor.decode with the options (removed in 0.32.0).
owned encode(any) bytes -- Encodes a cbor.Value or native value as CBOR in RFC 8949 core deterministic encoding.
`)
}
