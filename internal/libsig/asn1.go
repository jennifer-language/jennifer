// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("asn1", "asn1")
	add("asn1", `
decode(bytes, asn1.DecodeOptions?) asn1.Value -- Parses one BER element into an opaque tree under the options' lower depth and node caps; trailing bytes or malformed input throw kind "asn1".
decodeWith(bytes, asn1.DecodeOptions) asn1.Value -- Deprecated alias of asn1.decode with the options (removed in 0.32.0).
owned encode(asn1.Value) bytes -- Returns the DER encoding of the value, writing SET children in ascending encoding order.
typeOf(asn1.Value, string?) string -- Returns the universal type name ("integer", "sequence", ...) or the tag class of the element at the optional child-index pointer.
tagClass(asn1.Value, string?) string -- Returns the tag class ("universal", "application", "context", "private") of the element at the optional pointer.
tagNumber(asn1.Value, string?) int -- Returns the numeric tag of the element at the optional pointer.
isConstructed(asn1.Value, string?) bool -- Reports whether the element at the optional pointer holds children rather than content.
get(asn1.Value, string?) asn1.Value -- Returns the sub-element at the child-index pointer (such as "/2/1") as an asn1.Value.
has(asn1.Value, string) bool -- Reports whether the child-index pointer resolves within the value.
length(asn1.Value, string?) int -- Returns the child count of the constructed element at the optional pointer; a primitive throws.
asInt(asn1.Value, string?) int -- Returns an INTEGER or ENUMERATED element at the optional pointer as an int; wider than 64 bits throws.
asBool(asn1.Value, string?) bool -- Returns a BOOLEAN element at the optional pointer as a bool.
asString(asn1.Value, string?) string -- Returns a UTF8String, PrintableString, IA5String or OCTET STRING element as text; invalid UTF-8 throws.
owned asBytes(asn1.Value, string?) bytes -- Returns the raw content octets of the primitive element at the optional pointer.
asOid(asn1.Value, string?) string -- Returns an OBJECT IDENTIFIER element at the optional pointer as a dotted string.
isNull(asn1.Value, string?) bool -- Reports whether the element at the optional pointer is NULL.
integer(int) asn1.Value -- Builds an INTEGER element from the int.
enumerated(int) asn1.Value -- Builds an ENUMERATED element from the int.
boolean(bool) asn1.Value -- Builds a BOOLEAN element.
null() asn1.Value -- Builds a NULL element.
octetString(bytes) asn1.Value -- Builds an OCTET STRING element from the bytes.
utf8String(string) asn1.Value -- Builds a UTF8String element from the string.
printableString(string) asn1.Value -- Builds a PrintableString element; characters outside its set (letters, digits, space and '()+,-./:=?) throw.
ia5String(string) asn1.Value -- Builds an IA5String element; non-ASCII characters throw.
oid(string) asn1.Value -- Builds an OBJECT IDENTIFIER element from a dotted string such as "1.3.6.1".
sequence(list of asn1.Value) asn1.Value -- Builds a SEQUENCE element from the list of elements in order.
set(list of asn1.Value) asn1.Value -- Builds a SET element from the list; encode writes its children in DER SET OF order.
tagged(string, int, asn1.Value) asn1.Value -- Wraps the value in an EXPLICIT constructed tag of the given class and number, keeping its own tag.
retag(string, int, asn1.Value) asn1.Value -- Applies an IMPLICIT tag: replaces the value's outer tag with the given class and number, keeping its content.
`)
}
