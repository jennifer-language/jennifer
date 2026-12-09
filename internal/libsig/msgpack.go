// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("msgpack", "msgpack")
	addErrorStruct("msgpack", "MsgpackError")
	add("msgpack", `
# shared document surface (internal/lib/doctree)
typeOf(msgpack.Value, string?) string
get(msgpack.Value, string?) msgpack.Value
has(msgpack.Value, string) bool
owned keys(msgpack.Value, string?) list of string
owned keyKinds(msgpack.Value, string?) list of string
length(msgpack.Value, string?) int
asInt(msgpack.Value, string?) int
asFloat(msgpack.Value, string?) float
asString(msgpack.Value, string?) string
owned asBytes(msgpack.Value, string?) bytes
owned asFloats(msgpack.Value, string?) list of float
owned asInts(msgpack.Value, string?) list of int
owned asStrings(msgpack.Value, string?) list of string
asBool(msgpack.Value, string?) bool
asDecimal(msgpack.Value, string?) decimal.Decimal
isNull(msgpack.Value, string?) bool
isDatetime(msgpack.Value, string?) bool
owned asDatetime(msgpack.Value, string?) time.Time
list(list of any?) msgpack.Value
map(map of any to any?) msgpack.Value
scalar(any) msgpack.Value
set(msgpack.Value, string, any) msgpack.Value
setIntKey(msgpack.Value, string, int, any) msgpack.Value
insert(msgpack.Value, string, any) msgpack.Value
append(msgpack.Value, string, any) msgpack.Value
remove(msgpack.Value, string) msgpack.Value
move(msgpack.Value, string, string) msgpack.Value
decode(bytes) msgpack.Value
decodeWith(bytes, msgpack.DecodeOptions) msgpack.Value
owned encode(any) bytes
`)
}
