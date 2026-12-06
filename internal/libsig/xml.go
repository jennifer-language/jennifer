// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("xml", "xml")
	add("xml", `
decode(string) xml.Value
decodeWith(string, xml.DecodeOptions) xml.Value
encode(xml.Value) string
encodePretty(xml.Value) string
typeOf(xml.Value) string
tag(xml.Value) string
text(xml.Value) string
attr(xml.Value, string) string
hasAttr(xml.Value, string) bool
owned attrs(xml.Value) list of string
owned children(xml.Value) list of xml.Value
get(xml.Value, string, map of string to string?) xml.Value
owned findAll(xml.Value, string, map of string to string?) list of xml.Value
has(xml.Value, string, map of string to string?) bool
localName(xml.Value) string
namespace(xml.Value) string
lookupPrefix(xml.Value, string) string
attrNS(xml.Value, string, string) string
hasAttrNS(xml.Value, string, string) bool
element(string) xml.Value
elementNS(string, string) xml.Value
setAttr(xml.Value, string, string) xml.Value
setAttrNS(xml.Value, string, string, string) xml.Value
setText(xml.Value, string) xml.Value
append(xml.Value, xml.Value) xml.Value
reader(string|bytes) xml.Reader
readerWith(string|bytes, xml.DecodeOptions) xml.Reader
next(xml.Reader) xml.Event
nextElement(xml.Reader, string, map of string to string?) xml.Event
close(xml.Reader) null
`)
}
