// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("toml", "toml")
	add("toml", `
# shared document surface (internal/lib/doctree)
typeOf(toml.Value, string?) string -- Returns the type name of the node at the optional JSON Pointer path ("int", "map", "local-date", ...), or "missing" when a well-formed path does not resolve.
get(toml.Value, string?) toml.Value -- Returns the node at the optional JSON Pointer path as a toml.Value sharing the sub-tree; a path that does not resolve throws.
has(toml.Value, string) bool -- Reports whether the JSON Pointer path resolves to a node; a malformed path throws.
owned keys(toml.Value, string?) list of string -- Returns the keys of the table at the optional JSON Pointer path in document order; a node that is not a table throws.
length(toml.Value, string?) int -- Returns the element count of the list or member count of the map at the optional JSON Pointer path; a scalar throws.
asInt(toml.Value, string?) int -- Returns the int node at the optional JSON Pointer path; a float node throws, and an integer outside int64 throws kind "toml".
asFloat(toml.Value, string?) float -- Returns the number at the optional JSON Pointer path as a float, an integer only when exact (else kind "toml"); a non-finite float throws.
asString(toml.Value, string?) string -- Returns the string node at the optional JSON Pointer path; a node of another type throws.
owned asFloats(toml.Value, string?) list of float -- Returns the list at the optional JSON Pointer path as a list of float, each element read as asFloat reads it; the first bad element throws.
owned asInts(toml.Value, string?) list of int -- Returns the list at the optional JSON Pointer path as a list of int, each element read as asInt reads it; the first bad element throws.
owned asStrings(toml.Value, string?) list of string -- Returns the list at the optional JSON Pointer path as a list of string; the first element that is not a string throws.
asBool(toml.Value, string?) bool -- Returns the bool node at the optional JSON Pointer path; a node of another type throws.
asDecimal(toml.Value, string?) decimal.Decimal -- Returns the number at the optional JSON Pointer path as a decimal.Decimal, every digit of an integer kept, even outside int64.
isDatetime(toml.Value, string?) bool -- Reports whether the node at the optional JSON Pointer path is an offset date-time, the form asDatetime reads.
owned asDatetime(toml.Value, string?) time.Time -- Returns the offset date-time at the optional JSON Pointer path as a time.Time; a local form (read with asLocal) or another node throws.
owned asLocal(toml.Value, string?) toml.Local -- Returns the local date-time, date or time at the optional JSON Pointer path as a toml.Local, missing parts 0; another node throws.
list(list of any?) toml.Value -- Returns a new toml.Value array, empty or converted in one step from a Jennifer list.
map(map of string to any?) toml.Value -- Returns a new toml.Value table, empty or converted in one step from a Jennifer map in insertion order.
scalar(any) toml.Value -- Returns one scalar value as a toml.Value; a list or map throws (list and map build those).
set(toml.Value, string, any) toml.Value -- Returns a copy with the value upserted at the map key or replacing the in-range list index at the path; "" replaces the whole.
insert(toml.Value, string, any) toml.Value -- Returns a copy with the value inserted into the list before the index at the path, or at its end for "-".
append(toml.Value, string, any) toml.Value -- Returns a copy with the value pushed onto the end of the list at the path.
remove(toml.Value, string) toml.Value -- Returns a copy without the map member or list element at the path; a path that does not resolve throws.
move(toml.Value, string, string) toml.Value -- Returns a copy with the subtree at the first path removed and set at the second path.
decode(string, toml.DecodeOptions?) toml.Value -- Parses a TOML 1.0 document into a toml.Value under the options' lower depth and node caps; malformed text or an integer outside int64 throws kind "toml".
decodeWith(string, toml.DecodeOptions) toml.Value -- Deprecated alias of toml.decode with the options (removed in 0.32.0).
encode(any) string -- Encodes a toml.Value or native value as TOML text; the root must be a table, and a null throws.
encodePretty(any) string -- Encodes as encode does, with a blank line before each [table] and [[array]] section.
`)
}
