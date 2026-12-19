// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("xml", "xml")
	add("xml", "-- note: Path indices `name[k]` are 1-based; namespaced names need a prefix map argument.")
	add("xml", `
decode(string, xml.DecodeOptions?) xml.Value -- Parses an XML document into its root element under the options' caps and root prefix bindings; malformed XML throws kind "xml" with line and column.
decodeWith(string, xml.DecodeOptions) xml.Value -- Deprecated alias of xml.decode with the options (removed in 0.32.0).
encode(xml.Value) string -- Serializes the element as compact XML text.
encodePretty(xml.Value) string -- Serializes the element with 2-space indentation, keeping an element with text inline so its character data stays exact.
typeOf(xml.Value) string -- Returns "element" or "text" for the node.
tag(xml.Value) string -- Returns the element's tag name as written, prefix included; a text node throws.
text(xml.Value) string -- Returns the concatenated character data of the element's direct text children, or a text node's own string.
attr(xml.Value, string) string -- Returns the value of the named attribute; an absent attribute throws.
hasAttr(xml.Value, string) bool -- Reports whether the element has the named attribute.
owned attrs(xml.Value) list of string -- Returns the element's attribute names in document order.
owned children(xml.Value) list of xml.Value -- Returns the element children of the node, text children excluded.
get(xml.Value, string, map of string to string?) xml.Value -- Returns the first element matching the path, with an optional prefix-to-URI map; no match throws.
owned findAll(xml.Value, string, map of string to string?) list of xml.Value -- Returns every element matching the path, with an optional prefix-to-URI map; an empty list when none match.
has(xml.Value, string, map of string to string?) bool -- Reports whether the path matches at least one element, with an optional prefix-to-URI map; a malformed path throws.
localName(xml.Value) string -- Returns the element's tag name without its prefix.
namespace(xml.Value) string -- Returns the element's namespace URI, or "" for none.
lookupPrefix(xml.Value, string) string -- Returns the namespace URI the prefix is bound to at the element; an unbound prefix throws.
attrNS(xml.Value, string, string) string -- Returns the attribute with the namespace URI and local name, whatever its prefix; an absent attribute throws.
hasAttrNS(xml.Value, string, string) bool -- Reports whether the element has the attribute with the namespace URI and local name.
element(string) xml.Value -- Returns a new empty namespace-unaware element with the name as written.
elementNS(string, string) xml.Value -- Returns a new empty element in the namespace URI ("" for none) with the qualified name.
setAttr(xml.Value, string, string) xml.Value -- Returns a copy of the element with the named attribute added or updated.
setAttrNS(xml.Value, string, string, string) xml.Value -- Returns a copy of the element with the attribute of the namespace URI and qualified name added or updated.
setText(xml.Value, string) xml.Value -- Returns a copy of the element with its children replaced by one text node.
append(xml.Value, xml.Value) xml.Value -- Returns a copy of the parent element with the child element appended.
reader(string|bytes, xml.DecodeOptions?) xml.Reader -- Returns a streaming reader over the XML document that yields one event at a time, under the options as decode takes them.
readerWith(string|bytes, xml.DecodeOptions) xml.Reader -- Deprecated alias of xml.reader with the options (removed in 0.32.0).
next(xml.Reader) xml.Event -- Returns the reader's next event: "start", "text" or "end", then "eof" on every later call.
nextElement(xml.Reader, string, map of string to string?) xml.Event -- Skips to the next element matching the path step at any depth and returns it whole as an "element" event, or "eof".
close(xml.Reader) null -- Drops the reader's input early; a later call other than close throws kind "closed".
`)
}
