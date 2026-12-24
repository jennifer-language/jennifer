// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package asn1lib is the `asn1` library: ASN.1 BER decode / DER encode over an
// opaque `asn1.Value`, the byte-level foundation for the LDAP / SNMP clients
// (and, later, X.509 / PKCS surfaces). It is designed like the other
// opaque-value libraries (`json` / `toml` / `xml` / `yaml`): `decode` yields an
// `asn1.Value` (a KindObject) that callers walk with `(node, pointer)`
// accessors, and there is no coercion into a typed struct. Where those libraries
// address by JSON Pointer over map keys and list indices, an ASN.1 tree is a
// nest of ordered elements, so a pointer's tokens are child indices ("/0/2" is
// the first child's third child). Values are built with typed constructors
// (`integer`, `octetString`, `sequence`, `tagged`, ...) and serialised with
// `encode`.
//
// The byte codec is in asn1codec.go; this file is the Jennifer-facing surface.
package asn1lib

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// LibraryName is the namespace prefix (`asn1.`) and the `use` name.
const LibraryName = "asn1"

// Install registers the asn1 surface.
func Install(in runtime.Registry) {
	// An asn1.Value displays as a compact structural summary (elem.DisplayNative).
	in.RegisterNamespacedObject(LibraryName, "Value", nil)

	in.RegisterNamespaced(LibraryName, "decode", decodeFn)
	// Options of decode (and its deprecated alias decodeWith): caps, each at most asn1.decode's and 0 for that default.
	in.RegisterNamespacedStruct(LibraryName, "DecodeOptions", doctree.DecodeOptionFields())
	in.RegisterNamespaced(LibraryName, "decodeWith", decodeWithFn)
	in.RegisterNamespacedOwned(LibraryName, "encode", encodeFn)

	// Read accessors (node[, pointer]).
	in.RegisterNamespaced(LibraryName, "typeOf", typeOfFn)
	in.RegisterNamespaced(LibraryName, "tagClass", tagClassFn)
	in.RegisterNamespaced(LibraryName, "tagNumber", tagNumberFn)
	in.RegisterNamespaced(LibraryName, "isConstructed", isConstructedFn)
	in.RegisterNamespaced(LibraryName, "get", getFn)
	in.RegisterNamespaced(LibraryName, "has", hasFn)
	in.RegisterNamespaced(LibraryName, "length", lengthFn)
	in.RegisterNamespaced(LibraryName, "asInt", asIntFn)
	in.RegisterNamespaced(LibraryName, "asBool", asBoolFn)
	in.RegisterNamespaced(LibraryName, "asString", asStringFn)
	in.RegisterNamespacedOwned(LibraryName, "asBytes", asBytesFn)
	in.RegisterNamespaced(LibraryName, "asOid", asOidFn)
	in.RegisterNamespaced(LibraryName, "isNull", isNullFn)

	// Build constructors + encode.
	in.RegisterNamespaced(LibraryName, "integer", integerFn)
	in.RegisterNamespaced(LibraryName, "enumerated", enumeratedFn)
	in.RegisterNamespaced(LibraryName, "boolean", booleanFn)
	in.RegisterNamespaced(LibraryName, "null", nullFn)
	in.RegisterNamespaced(LibraryName, "octetString", octetStringFn)
	in.RegisterNamespaced(LibraryName, "utf8String", utf8StringFn)
	in.RegisterNamespaced(LibraryName, "printableString", printableStringFn)
	in.RegisterNamespaced(LibraryName, "ia5String", ia5StringFn)
	in.RegisterNamespaced(LibraryName, "oid", oidFn)
	in.RegisterNamespaced(LibraryName, "sequence", sequenceFn)
	in.RegisterNamespaced(LibraryName, "set", setFn)
	in.RegisterNamespaced(LibraryName, "tagged", taggedFn)
	in.RegisterNamespaced(LibraryName, "retag", retagFn)
}

// wrap wraps an element tree as an asn1.Value so a walk stays opaque.
func wrap(e *elem) runtime.Value {
	return runtime.NativeObjectVal(LibraryName, "Value", e)
}

// takeElem unwraps an asn1.Value argument to its element tree. The zero value
// of `def x as asn1.Value;` has no payload and is reported as empty.
func takeElem(fnName string, v runtime.Value) (*elem, error) {
	if p, ok := v.AsNativeObject(LibraryName, "Value"); ok {
		if e, ok := p.(*elem); ok {
			return e, nil
		}
	}
	if _, ok := v.AsObject(LibraryName, "Value"); ok {
		return nil, fmt.Errorf("%s: asn1.Value is empty", fnName)
	}
	return nil, fmt.Errorf("%s: argument must be an asn1.Value, got %s", fnName, v.Kind)
}

// nodeAt resolves the shared (node[, pointer]) shape to one element.
func nodeAt(fnName string, args []runtime.Value) (*elem, error) {
	if len(args) < 1 || len(args) > 2 {
		return nil, fmt.Errorf("%s expects 1 or 2 arguments (asn1.Value[, pointer]), got %d", fnName, len(args))
	}
	node, err := takeElem(fnName, args[0])
	if err != nil {
		return nil, err
	}
	ptr := ""
	if len(args) == 2 {
		if args[1].Kind != runtime.KindString {
			return nil, fmt.Errorf("%s: pointer must be string, got %s", fnName, args[1].Kind)
		}
		ptr = args[1].Str()
	}
	return resolvePointer(fnName, node, ptr)
}

// resolvePointer walks a child-index pointer ("/0/2") from node to a descendant.
func resolvePointer(fnName string, node *elem, ptr string) (*elem, error) {
	if ptr == "" {
		return node, nil
	}
	if ptr[0] != '/' {
		return nil, fmt.Errorf("%s: pointer %q must be empty or start with '/'", fnName, ptr)
	}
	cur := node
	for _, tok := range strings.Split(ptr[1:], "/") {
		// Digits only, no sign and no leading zero, as a JSON Pointer index.
		idx, ok := doctree.ArrayIndex(tok)
		if !ok {
			return nil, fmt.Errorf("%s: pointer token %q is not a child index", fnName, tok)
		}
		if !elemConstructed(cur) {
			return nil, fmt.Errorf("%s: cannot index into a primitive element", fnName)
		}
		ch := elemChildren(cur)
		if idx >= len(ch) {
			return nil, fmt.Errorf("%s: child index %d out of range (%d children)", fnName, idx, len(ch))
		}
		cur = ch[idx]
	}
	return cur, nil
}

// requireUniversal checks that an element is a universal primitive of the given
// tag before a leaf extractor reads its content.
func requireUniversal(fnName string, node *elem, tag int, want string) error {
	if elemClass(node) != classUniversal || elemTag(node) != tag || elemConstructed(node) {
		return fmt.Errorf("%s: element is %s, not %s", fnName, typeName(elemClass(node), elemTag(node)), want)
	}
	return nil
}

// ---- decode / encode ----

func decodeFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) == 2 {
		return decodeOpts(ctx, "asn1.decode", args)
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("asn1.decode expects 1 or 2 arguments (bytes, asn1.DecodeOptions?), got %d", len(args))
	}
	if args[0].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("asn1.decode: argument must be bytes, got %s", args[0].Kind)
	}
	elem, err := decodeTree(args[0].Bytes())
	if err != nil {
		return runtime.Null(), err
	}
	return wrap(elem), nil
}

// decodeWithFn is `asn1.decodeWith`, the deprecated alias of decode with
// options.
func decodeWithFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return decodeOpts(ctx, "asn1.decodeWith", args)
}

// decodeOpts is `asn1.decode(bytes, asn1.DecodeOptions)` (fn names the call):
// decode under lower caps than decode's.
func decodeOpts(_ runtime.BuiltinCtx, fn string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (bytes, asn1.DecodeOptions), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("%s: argument 1 must be bytes, got %s", fn, args[0].Kind)
	}
	caps, err := doctree.ReadDecodeOptions(fn, LibraryName, args[1], defaultCaps())
	if err != nil {
		return runtime.Null(), err
	}
	elem, err := decodeTreeCaps(fn, args[0].Bytes(), caps)
	if err != nil {
		return runtime.Null(), err
	}
	return wrap(elem), nil
}

func encodeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("asn1.encode expects 1 argument (asn1.Value), got %d", len(args))
	}
	elem, err := takeElem("asn1.encode", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	out, err := encodeTree(elem)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BytesVal(out), nil
}

// ---- read accessors ----

func typeOfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.typeOf", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(typeName(elemClass(node), elemTag(node))), nil
}

func tagClassFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.tagClass", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(classString(elemClass(node))), nil
}

func tagNumberFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.tagNumber", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.IntVal(int64(elemTag(node))), nil
}

func isConstructedFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.isConstructed", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BoolVal(elemConstructed(node)), nil
}

func getFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.get", args)
	if err != nil {
		return runtime.Null(), err
	}
	return wrap(node), nil
}

func hasFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("asn1.has expects 2 arguments (asn1.Value, pointer), got %d", len(args))
	}
	node, err := takeElem("asn1.has", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("asn1.has: pointer must be string, got %s", args[1].Kind)
	}
	_, rerr := resolvePointer("asn1.has", node, args[1].Str())
	return runtime.BoolVal(rerr == nil), nil
}

func lengthFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.length", args)
	if err != nil {
		return runtime.Null(), err
	}
	if !elemConstructed(node) {
		return runtime.Null(), fmt.Errorf("asn1.length: element is primitive (%s), not a container", typeName(elemClass(node), elemTag(node)))
	}
	return runtime.IntVal(int64(len(elemChildren(node)))), nil
}

func asIntFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.asInt", args)
	if err != nil {
		return runtime.Null(), err
	}
	if elemClass(node) != classUniversal || elemConstructed(node) || (elemTag(node) != tagInteger && elemTag(node) != tagEnumerated) {
		return runtime.Null(), fmt.Errorf("asn1.asInt: element is %s, not integer or enumerated", typeName(elemClass(node), elemTag(node)))
	}
	n, err := decodeIntContent(elemContent(node))
	if err != nil {
		return runtime.Null(), fmt.Errorf("asn1.asInt: %w", err)
	}
	return runtime.IntVal(n), nil
}

func asBoolFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.asBool", args)
	if err != nil {
		return runtime.Null(), err
	}
	if err := requireUniversal("asn1.asBool", node, tagBoolean, "boolean"); err != nil {
		return runtime.Null(), err
	}
	b := elemContent(node)
	if len(b) != 1 {
		return runtime.Null(), dataerr.New("asn1", "asn1.asBool: boolean content must be exactly one octet, got %d", len(b))
	}
	return runtime.BoolVal(b[0] != 0), nil
}

func asStringFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.asString", args)
	if err != nil {
		return runtime.Null(), err
	}
	if elemClass(node) != classUniversal || elemConstructed(node) {
		return runtime.Null(), fmt.Errorf("asn1.asString: element is %s, not a string type", typeName(elemClass(node), elemTag(node)))
	}
	switch elemTag(node) {
	case tagUTF8String, tagPrintableString, tagIA5String, tagOctetString:
		// ok
	default:
		return runtime.Null(), fmt.Errorf("asn1.asString: element is %s, not a string type", typeName(elemClass(node), elemTag(node)))
	}
	b := elemContent(node)
	if err := checkAlphabet(elemTag(node), b); err != nil {
		return runtime.Null(), err
	}
	if !utf8.Valid(b) {
		// A text type holding bytes that are not text is malformed data; an
		// OCTET STRING read as text is the program's choice (misuse).
		if elemTag(node) == tagOctetString {
			return runtime.Null(), fmt.Errorf("asn1.asString: content is not valid UTF-8 (use asBytes for raw octets)")
		}
		return runtime.Null(), dataerr.New("asn1", "asn1.asString: content is not valid UTF-8 (use asBytes for raw octets)")
	}
	return runtime.StringVal(string(b)), nil
}

func asBytesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.asBytes", args)
	if err != nil {
		return runtime.Null(), err
	}
	if elemConstructed(node) {
		return runtime.Null(), fmt.Errorf("asn1.asBytes: element is constructed (%s); it has children, not raw content", typeName(elemClass(node), elemTag(node)))
	}
	return runtime.BytesVal(append([]byte(nil), elemContent(node)...)), nil
}

func asOidFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.asOid", args)
	if err != nil {
		return runtime.Null(), err
	}
	if err := requireUniversal("asn1.asOid", node, tagOID, "oid"); err != nil {
		return runtime.Null(), err
	}
	s, err := decodeOID(elemContent(node))
	if err != nil {
		return runtime.Null(), fmt.Errorf("asn1.asOid: %w", err)
	}
	return runtime.StringVal(s), nil
}

func isNullFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	node, err := nodeAt("asn1.isNull", args)
	if err != nil {
		return runtime.Null(), err
	}
	isNull := elemClass(node) == classUniversal && elemTag(node) == tagNull && !elemConstructed(node)
	return runtime.BoolVal(isNull), nil
}

// ---- build constructors ----

func oneInt(fnName string, args []runtime.Value) (int64, error) {
	if len(args) != 1 {
		return 0, fmt.Errorf("%s expects 1 argument (int), got %d", fnName, len(args))
	}
	if args[0].Kind != runtime.KindInt {
		return 0, fmt.Errorf("%s: argument must be int, got %s", fnName, args[0].Kind)
	}
	return args[0].Int(), nil
}

func integerFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	n, err := oneInt("asn1.integer", args)
	if err != nil {
		return runtime.Null(), err
	}
	return wrap(makeElem(classUniversal, tagInteger, false, encodeIntContent(n), nil)), nil
}

func enumeratedFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	n, err := oneInt("asn1.enumerated", args)
	if err != nil {
		return runtime.Null(), err
	}
	return wrap(makeElem(classUniversal, tagEnumerated, false, encodeIntContent(n), nil)), nil
}

func booleanFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 || args[0].Kind != runtime.KindBool {
		return runtime.Null(), fmt.Errorf("asn1.boolean expects 1 bool argument")
	}
	b := byte(0)
	if args[0].Bool() {
		b = 0xff
	}
	return wrap(makeElem(classUniversal, tagBoolean, false, []byte{b}, nil)), nil
}

func nullFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 0 {
		return runtime.Null(), fmt.Errorf("asn1.null expects no arguments, got %d", len(args))
	}
	return wrap(makeElem(classUniversal, tagNull, false, nil, nil)), nil
}

func oneBytes(fnName string, args []runtime.Value) ([]byte, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("%s expects 1 argument (bytes), got %d", fnName, len(args))
	}
	if args[0].Kind != runtime.KindBytes {
		return nil, fmt.Errorf("%s: argument must be bytes, got %s", fnName, args[0].Kind)
	}
	return append([]byte(nil), args[0].Bytes()...), nil
}

func octetStringFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	b, err := oneBytes("asn1.octetString", args)
	if err != nil {
		return runtime.Null(), err
	}
	return wrap(makeElem(classUniversal, tagOctetString, false, b, nil)), nil
}

func oneString(fnName string, args []runtime.Value) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("%s expects 1 argument (string), got %d", fnName, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return "", fmt.Errorf("%s: argument must be string, got %s", fnName, args[0].Kind)
	}
	return args[0].Str(), nil
}

func utf8StringFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	s, err := oneString("asn1.utf8String", args)
	if err != nil {
		return runtime.Null(), err
	}
	return wrap(makeElem(classUniversal, tagUTF8String, false, []byte(s), nil)), nil
}

func printableStringFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	s, err := oneString("asn1.printableString", args)
	if err != nil {
		return runtime.Null(), err
	}
	for i := 0; i < len(s); i++ {
		if !isPrintableChar(s[i]) {
			return runtime.Null(), fmt.Errorf("asn1.printableString: byte %d (%q) is outside the PrintableString set (A-Z a-z 0-9 space '()+,-./:=?)", i, s[i])
		}
	}
	return wrap(makeElem(classUniversal, tagPrintableString, false, []byte(s), nil)), nil
}

func ia5StringFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	s, err := oneString("asn1.ia5String", args)
	if err != nil {
		return runtime.Null(), err
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return runtime.Null(), fmt.Errorf("asn1.ia5String: byte %d (0x%02x) is not ASCII", i, s[i])
		}
	}
	return wrap(makeElem(classUniversal, tagIA5String, false, []byte(s), nil)), nil
}

// isPrintableChar reports whether c is in the X.680 PrintableString set.
func isPrintableChar(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte(" '()+,-./:=?", c) >= 0
}

func oidFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	s, err := oneString("asn1.oid", args)
	if err != nil {
		return runtime.Null(), err
	}
	content, err := encodeOID(s)
	if err != nil {
		return runtime.Null(), fmt.Errorf("asn1.oid: %v", err)
	}
	return wrap(makeElem(classUniversal, tagOID, false, content, nil)), nil
}

// childElems unwraps a Jennifer `list of asn1.Value` into element trees.
func childElems(fnName string, v runtime.Value) ([]*elem, error) {
	if v.Kind != runtime.KindList {
		return nil, fmt.Errorf("%s: argument must be a list of asn1.Value, got %s", fnName, v.Kind)
	}
	out := make([]*elem, len(v.List()))
	for i, e := range v.List() {
		elem, err := takeElem(fnName, e)
		if err != nil {
			return nil, fmt.Errorf("%s: element %d is not an asn1.Value", fnName, i)
		}
		out[i] = elem
	}
	return out, nil
}

func containerFn(fnName string, tag int, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (list of asn1.Value), got %d", fnName, len(args))
	}
	children, err := childElems(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return wrap(makeElem(classUniversal, tag, true, nil, children)), nil
}

func sequenceFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return containerFn("asn1.sequence", tagSequence, args)
}

func setFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return containerFn("asn1.set", tagSet, args)
}

// classAndTag reads the (class string, tag int, value) argument prefix shared by
// tagged / retag.
func classAndTag(fnName string, args []runtime.Value) (int, int, *elem, error) {
	if len(args) != 3 {
		return 0, 0, nil, fmt.Errorf("%s expects 3 arguments (class, tagNumber, value), got %d", fnName, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return 0, 0, nil, fmt.Errorf("%s: class must be a string, got %s", fnName, args[0].Kind)
	}
	class, err := className(args[0].Str())
	if err != nil {
		return 0, 0, nil, fmt.Errorf("%s: %v", fnName, err)
	}
	if args[1].Kind != runtime.KindInt || args[1].Int() < 0 || args[1].Int() > maxTagNumber {
		return 0, 0, nil, fmt.Errorf("%s: tagNumber must be between 0 and %d", fnName, maxTagNumber)
	}
	if class == classUniversal && args[1].Int() == 0 {
		return 0, 0, nil, fmt.Errorf("%s: universal tag 0 marks the end of an indefinite-length element and holds no value", fnName)
	}
	inner, err := takeElem(fnName, args[2])
	if err != nil {
		return 0, 0, nil, err
	}
	return class, int(args[1].Int()), inner, nil
}

// taggedFn wraps a value in an EXPLICIT [class tagNumber] constructed element -
// the outer tag holds the value as its single child, its own tag intact.
func taggedFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	class, tag, inner, err := classAndTag("asn1.tagged", args)
	if err != nil {
		return runtime.Null(), err
	}
	if class == classUniversal {
		if err := checkForm("asn1.tagged", tag, true); err != nil {
			return runtime.Null(), dataerr.Wrap("asn1", err)
		}
	}
	return wrap(makeElem(class, tag, true, nil, []*elem{inner})), nil
}

// retagFn replaces a value's outer tag with [class tagNumber], keeping its
// content and constructed-ness - IMPLICIT tagging (as SNMP PDUs and many LDAP
// fields use).
func retagFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	class, tag, inner, err := classAndTag("asn1.retag", args)
	if err != nil {
		return runtime.Null(), err
	}
	// Content read under another tag becomes a typed value only when decode
	// would have accepted it under this one.
	if class == classUniversal {
		if err := checkForm("asn1.retag", tag, elemConstructed(inner)); err != nil {
			return runtime.Null(), dataerr.Wrap("asn1", err)
		}
		if !elemConstructed(inner) {
			if err := checkPrimitive("asn1.retag", tag, elemContent(inner)); err != nil {
				return runtime.Null(), dataerr.Wrap("asn1", err)
			}
		}
	}
	return wrap(makeElem(class, tag, elemConstructed(inner), elemContent(inner), elemChildren(inner))), nil
}

// ---- display ----

// describe writes a compact structural summary of an element, bounded in depth
// and breadth so a large tree stays readable.
func describe(sb *strings.Builder, node *elem, depth int) {
	name := typeName(elemClass(node), elemTag(node))
	if elemClass(node) != classUniversal {
		name = fmt.Sprintf("%s[%d]", name, elemTag(node))
	}
	if elemConstructed(node) {
		sb.WriteString(name)
		sb.WriteString(" {")
		if depth >= 6 {
			sb.WriteString(" ... }")
			return
		}
		ch := elemChildren(node)
		for i, c := range ch {
			if i >= 16 {
				sb.WriteString(fmt.Sprintf(" ... %d more", len(ch)-i))
				break
			}
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte(' ')
			describe(sb, c, depth+1)
		}
		sb.WriteString(" }")
		return
	}
	// Primitive: name plus a short rendering of the content.
	sb.WriteString(name)
	switch {
	case elemClass(node) == classUniversal && elemTag(node) == tagNull:
		return
	case elemClass(node) == classUniversal && elemTag(node) == tagBoolean && len(elemContent(node)) == 1:
		sb.WriteString(fmt.Sprintf(" %t", elemContent(node)[0] != 0))
	case elemClass(node) == classUniversal && (elemTag(node) == tagInteger || elemTag(node) == tagEnumerated):
		if n, err := decodeIntContent(elemContent(node)); err == nil {
			sb.WriteString(fmt.Sprintf(" %d", n))
		}
	case elemClass(node) == classUniversal && elemTag(node) == tagOID:
		if s, err := decodeOID(elemContent(node)); err == nil {
			sb.WriteString(" " + s)
		}
	default:
		sb.WriteString(fmt.Sprintf(" (%d bytes)", len(elemContent(node))))
	}
}

// checkAlphabet refuses PrintableString and IA5String content outside the
// type's character set (X.680 41): a NUL or a non-ASCII byte read as text.
func checkAlphabet(tag int, b []byte) error {
	for i, c := range b {
		ok := true
		switch tag {
		case tagPrintableString:
			ok = c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(" '()+,-./:=?", c) >= 0
		case tagIA5String:
			ok = c < 0x80
		}
		if !ok {
			return dataerr.New("asn1", "asn1.asString: byte 0x%02X at offset %d is outside the %s character set", c, i, typeName(classUniversal, tag))
		}
	}
	return nil
}
