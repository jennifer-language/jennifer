// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("cbor", "cbor")
	addErrorStruct("cbor", "CborError")
	add("cbor", `
# shared document surface (internal/lib/doctree)
typeOf(cbor.Value, string?) string
get(cbor.Value, string?) cbor.Value
has(cbor.Value, string) bool
owned keys(cbor.Value, string?) list of string
owned keyKinds(cbor.Value, string?) list of string
length(cbor.Value, string?) int
asInt(cbor.Value, string?) int
asFloat(cbor.Value, string?) float
asString(cbor.Value, string?) string
owned asBytes(cbor.Value, string?) bytes
owned asFloats(cbor.Value, string?) list of float
owned asInts(cbor.Value, string?) list of int
owned asStrings(cbor.Value, string?) list of string
asBool(cbor.Value, string?) bool
asDecimal(cbor.Value, string?) decimal.Decimal
isNull(cbor.Value, string?) bool
isDatetime(cbor.Value, string?) bool
owned asDatetime(cbor.Value, string?) time.Time
list(list of any?) cbor.Value
map(map of any to any?) cbor.Value
scalar(any) cbor.Value
set(cbor.Value, string, any) cbor.Value
setIntKey(cbor.Value, string, int, any) cbor.Value
insert(cbor.Value, string, any) cbor.Value
append(cbor.Value, string, any) cbor.Value
remove(cbor.Value, string) cbor.Value
move(cbor.Value, string, string) cbor.Value
decode(bytes) cbor.Value
decodeWith(bytes, cbor.DecodeOptions) cbor.Value
owned encode(any) bytes
`)
}
