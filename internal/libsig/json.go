// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("json", "json")
	add("json", `
# shared document surface (internal/lib/doctree)
typeOf(json.Value, string?) string
get(json.Value, string?) json.Value
has(json.Value, string) bool
owned keys(json.Value, string?) list of string
length(json.Value, string?) int
asInt(json.Value, string?) int
asFloat(json.Value, string?) float
asString(json.Value, string?) string
asBool(json.Value, string?) bool
asDecimal(json.Value, string?) decimal.Decimal
isNull(json.Value, string?) bool
list(list of any?) json.Value
map(map of string to any?) json.Value
scalar(any) json.Value
set(json.Value, string, any) json.Value
insert(json.Value, string, any) json.Value
append(json.Value, string, any) json.Value
remove(json.Value, string) json.Value
move(json.Value, string, string) json.Value
# json's own
owned asFloats(json.Value, string?) list of float
owned asInts(json.Value, string?) list of int
owned asStrings(json.Value, string?) list of string
encode(any) string
encodePretty(any) string
encodeWith(any, json.EncodeOptions) string
mergePatch(any, any) json.Value
decode(string) json.Value
decodeWith(string, json.DecodeOptions) json.Value
`)
}
