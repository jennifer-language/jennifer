// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("yaml", "yaml")
	add("yaml", "-- note: YAML 1.2: 1.1 numbers (`012`, `0b11`, `1_000`) throw, quote them.")
	add("yaml", `
# shared document surface (internal/lib/doctree)
typeOf(yaml.Value, string?) string -- Returns the type name of the node at the optional JSON Pointer path ("int", "map", ...), or "missing" when a well-formed path does not resolve.
get(yaml.Value, string?) yaml.Value -- Returns the node at the optional JSON Pointer path as a yaml.Value sharing the sub-tree; a path that does not resolve throws.
has(yaml.Value, string) bool -- Reports whether the JSON Pointer path resolves to a node; a malformed path throws.
owned keys(yaml.Value, string?) list of string -- Returns the keys of the map at the optional JSON Pointer path in document order; a node that is not a map throws.
length(yaml.Value, string?) int -- Returns the element count of the list or member count of the map at the optional JSON Pointer path; a scalar throws.
asInt(yaml.Value, string?) int -- Returns the int node at the optional JSON Pointer path; a float node throws, and an integer outside int64 throws kind "yaml".
asFloat(yaml.Value, string?) float -- Returns the number at the optional JSON Pointer path as a float, an integer only when exact (else kind "yaml"); a non-finite float throws.
asString(yaml.Value, string?) string -- Returns the string node at the optional JSON Pointer path; a node of another type throws.
owned asFloats(yaml.Value, string?) list of float -- Returns the list at the optional JSON Pointer path as a list of float, each element read as asFloat reads it; the first bad element throws.
owned asInts(yaml.Value, string?) list of int -- Returns the list at the optional JSON Pointer path as a list of int, each element read as asInt reads it; the first bad element throws.
owned asStrings(yaml.Value, string?) list of string -- Returns the list at the optional JSON Pointer path as a list of string; the first element that is not a string throws.
asBool(yaml.Value, string?) bool -- Returns the bool node at the optional JSON Pointer path; a node of another type throws.
asDecimal(yaml.Value, string?) decimal.Decimal -- Returns the number at the optional JSON Pointer path as a decimal.Decimal, every digit of an integer kept, even outside int64.
isNull(yaml.Value, string?) bool -- Reports whether the node at the optional JSON Pointer path is null.
isDatetime(yaml.Value, string?) bool -- Reports whether the node at the optional JSON Pointer path is a YAML timestamp.
owned asDatetime(yaml.Value, string?) time.Time -- Returns the YAML timestamp at the optional JSON Pointer path as a time.Time; another node type or an instant outside its range throws.
owned asBytes(yaml.Value, string?) bytes -- Returns the !!binary node at the optional JSON Pointer path as its decoded bytes; a node of another type throws.
list(list of any?) yaml.Value -- Returns a new yaml.Value list, empty or converted in one step from a Jennifer list.
map(map of string to any?) yaml.Value -- Returns a new yaml.Value map, empty or converted in one step from a Jennifer map in insertion order.
scalar(any) yaml.Value -- Returns one scalar value as a yaml.Value; a list or map throws (list and map build those).
set(yaml.Value, string, any) yaml.Value -- Returns a copy with the value upserted at the map key or replacing the in-range list index at the path; "" replaces the whole.
insert(yaml.Value, string, any) yaml.Value -- Returns a copy with the value inserted into the list before the index at the path, or at its end for "-".
append(yaml.Value, string, any) yaml.Value -- Returns a copy with the value pushed onto the end of the list at the path.
remove(yaml.Value, string) yaml.Value -- Returns a copy without the map member or list element at the path; a path that does not resolve throws.
move(yaml.Value, string, string) yaml.Value -- Returns a copy with the subtree at the first path removed and set at the second path.
decode(string, yaml.DecodeOptions?) yaml.Value -- Parses a single-document YAML string under the options' lower depth and node caps; a multi-document stream throws, an empty string is null.
decodeWith(string, yaml.DecodeOptions) yaml.Value -- Deprecated alias of yaml.decode with the options (removed in 0.32.0).
owned decodeAll(string) list of yaml.Value -- Parses every document of a ----separated YAML stream into a list of yaml.Value.
encode(any) string -- Encodes any encodable value, a yaml.Value included, as compact flow-style YAML.
encodePretty(any) string -- Encodes any encodable value as indented block-style YAML.
`)
}
