// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("json", "json")
	add("json", "-- note: Build with `list` / `map`, not a `set` per item. An int past int64 reads only via `asDecimal`. A decoded `5.40` encodes and `asDecimal`s as `5.40`.")
	add("json", `
# shared document surface (internal/lib/doctree)
typeOf(json.Value, string?) string -- Returns the type name of the node at the optional JSON Pointer path ("int", "map", ...), or "missing" when a well-formed path does not resolve.
get(json.Value, string?) json.Value -- Returns the node at the optional JSON Pointer path as a json.Value sharing the sub-tree; a path that does not resolve throws.
has(json.Value, string) bool -- Reports whether the JSON Pointer path resolves to a node; a malformed path throws.
owned keys(json.Value, string?) list of string -- Returns the keys of the map at the optional JSON Pointer path in document order; a node that is not a map throws.
length(json.Value, string?) int -- Returns the element count of the list or member count of the map at the optional JSON Pointer path; a scalar throws.
asInt(json.Value, string?) int -- Returns the int node at the optional JSON Pointer path; a float node throws, and an integer outside int64 throws kind "json".
asFloat(json.Value, string?) float -- Returns the number at the optional JSON Pointer path as a float, an integer only when exact (else kind "json"); a non-finite float throws.
asString(json.Value, string?) string -- Returns the string node at the optional JSON Pointer path; a node of another type throws.
asBool(json.Value, string?) bool -- Returns the bool node at the optional JSON Pointer path; a node of another type throws.
asDecimal(json.Value, string?) decimal.Decimal -- Returns the number at the optional JSON Pointer path as a decimal.Decimal, every digit of an integer kept, even outside int64.
isNull(json.Value, string?) bool -- Reports whether the node at the optional JSON Pointer path is null.
list(list of any?) json.Value -- Returns a new json.Value list, empty or converted in one step from a Jennifer list.
map(map of string to any?) json.Value -- Returns a new json.Value map, empty or converted in one step from a Jennifer map in insertion order.
scalar(any) json.Value -- Returns one scalar value as a json.Value; a list or map throws (list and map build those).
set(json.Value, string, any) json.Value -- Returns a copy with the value upserted at the map key or replacing the in-range list index at the path; "" replaces the whole.
insert(json.Value, string, any) json.Value -- Returns a copy with the value inserted into the list before the index at the path, or at its end for "-".
append(json.Value, string, any) json.Value -- Returns a copy with the value pushed onto the end of the list at the path.
remove(json.Value, string) json.Value -- Returns a copy without the map member or list element at the path; a path that does not resolve throws.
move(json.Value, string, string) json.Value -- Returns a copy with the subtree at the first path removed and set at the second path.
# json's own
owned asFloats(json.Value, string?) list of float -- Returns the list at the optional JSON Pointer path as a list of float, each element read as asFloat reads it; the first bad element throws.
owned asInts(json.Value, string?) list of int -- Returns the list at the optional JSON Pointer path as a list of int, each element read as asInt reads it; the first bad element throws.
owned asStrings(json.Value, string?) list of string -- Returns the list at the optional JSON Pointer path as a list of string; the first element that is not a string throws.
encode(any, json.EncodeOptions?) string -- Encodes any encodable value, a json.Value included, as JSON text: compact, or shaped by the options (indent, sorted keys, raw HTML, RFC 8785 canonical).
encodePretty(any) string -- Encodes any encodable value as JSON text indented by two spaces.
encodeWith(any, json.EncodeOptions) string -- Deprecated alias of json.encode with the options (removed in 0.32.0).
mergePatch(any, any) json.Value -- Returns the target with the RFC 7386 merge patch applied, a null member removing the key; either may be a json.Value or a native value.
decode(string, json.DecodeOptions?) json.Value -- Parses JSON text into a json.Value under the options' lower depth and node caps; malformed text, a repeated key or trailing content throws kind "json".
decodeWith(string, json.DecodeOptions) json.Value -- Deprecated alias of json.decode with the options (removed in 0.32.0).
`)
}
