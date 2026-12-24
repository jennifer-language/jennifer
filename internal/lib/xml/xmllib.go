// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package xmllib is the `xml` library: hand-rolled XML encode / decode over an
// opaque `xml.Value`, designed like `json` and `toml`. `decode` parses a
// document into a KindObject holding the compact node tree (xmlnode.go); the
// accessors walk it by an XPath-style path; the small build surface
// (`element` / `setAttr` / `setText` / `append`) constructs a tree to encode.
// No `encoding/xml` (reflect-bound), so both binaries build it.
package xmllib

import (
	"fmt"
	"strings"
	"sync/atomic"

	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// Install registers the xml surface.
func Install(in runtime.Registry) {
	// An xml.Value displays as its (compact) XML (xmlValue.DisplayNative), so
	// `$v` at the REPL and `%v` show the document rather than an opaque
	// `<xml.Value>`. An uninitialised `def v as xml.Value;` holds an empty
	// text node.
	in.RegisterNamespacedObject(LibraryName, "Value", nil)
	in.SetNativeObjectZero(LibraryName, "Value", &xmlValue{root: textNode("")})

	in.RegisterNamespaced(LibraryName, "decode", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return decodeFn(args)
	})
	// Options of decode (and its deprecated alias decodeWith): caps, each at most xml.decode's and 0 for that default,
	// and the namespace bindings in scope at the root.
	in.RegisterNamespacedStruct(LibraryName, "DecodeOptions", doctree.DecodeOptionFields(types.Field{
		Name: "namespaces",
		Type: types.MapType(types.PrimitiveType(types.TypeString), types.PrimitiveType(types.TypeString)),
	}))
	in.RegisterNamespaced(LibraryName, "decodeWith", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return decodeWithFn(args)
	})
	in.RegisterNamespaced(LibraryName, "encode", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return encodeFn(args, false)
	})
	in.RegisterNamespaced(LibraryName, "encodePretty", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return encodeFn(args, true)
	})

	// The streaming reader (xmlreader.go).
	installReader(in)

	// Read accessors (xmlaccess.go).
	in.RegisterNamespaced(LibraryName, "typeOf", typeOfFn)
	in.RegisterNamespaced(LibraryName, "tag", tagFn)
	in.RegisterNamespaced(LibraryName, "text", textFn)
	in.RegisterNamespaced(LibraryName, "attr", attrFn)
	in.RegisterNamespaced(LibraryName, "hasAttr", hasAttrFn)
	in.RegisterNamespacedOwned(LibraryName, "attrs", attrsFn)
	in.RegisterNamespacedOwned(LibraryName, "children", childrenFn)
	in.RegisterNamespaced(LibraryName, "get", getFn)
	in.RegisterNamespacedOwned(LibraryName, "findAll", findAllFn)
	in.RegisterNamespaced(LibraryName, "has", hasFn)
	in.RegisterNamespaced(LibraryName, "localName", localNameFn)
	in.RegisterNamespaced(LibraryName, "namespace", namespaceFn)
	in.RegisterNamespaced(LibraryName, "lookupPrefix", lookupPrefixFn)
	in.RegisterNamespaced(LibraryName, "attrNS", attrNSFn)
	in.RegisterNamespaced(LibraryName, "hasAttrNS", hasAttrNSFn)

	// Build surface - non-mutating, each returns a fresh xml.Value.
	in.RegisterNamespaced(LibraryName, "element", elementFn)
	in.RegisterNamespaced(LibraryName, "elementNS", elementNSFn)
	in.RegisterNamespaced(LibraryName, "setAttr", setAttrFn)
	in.RegisterNamespaced(LibraryName, "setAttrNS", setAttrNSFn)
	in.RegisterNamespaced(LibraryName, "setText", setTextFn)
	in.RegisterNamespaced(LibraryName, "append", appendFn)
}

// decodeFn implements `xml.decode(text)`. Namespaces in scope at the root go
// through xml.decodeWith's DecodeOptions.namespaces.
func decodeFn(args []runtime.Value) (runtime.Value, error) {
	const fn = "xml.decode"
	if len(args) == 2 {
		return decodeOpts(fn, args)
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 or 2 arguments (string, xml.DecodeOptions?), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: argument must be string, got %s", fn, args[0].Kind)
	}
	return decodeWithNS(fn, args[0].Str(), runtime.Null(), defaultCaps())
}

// decodeWithFn implements `xml.decodeWith`, the deprecated alias of decode
// with options.
func decodeWithFn(args []runtime.Value) (runtime.Value, error) {
	return decodeOpts("xml.decodeWith", args)
}

// decodeOpts implements `xml.decode(text, xml.DecodeOptions)` (fn names the
// call): decode under lower caps than xml.decode's, with the options'
// namespaces in scope at the root.
func decodeOpts(fn string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (string, xml.DecodeOptions), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: argument 1 must be string, got %s", fn, args[0].Kind)
	}
	caps, err := doctree.ReadDecodeOptions(fn, LibraryName, args[1], defaultCaps())
	if err != nil {
		return runtime.Null(), err
	}
	ns := runtime.Null()
	for _, f := range args[1].Fields() {
		if f.Name == "namespaces" {
			ns = f.Value
		}
	}
	return decodeWithNS(fn, args[0].Str(), ns, caps)
}

// decodeWithNS decodes text under caps with the prefix map ns (a map of
// string to string; null or empty for none) in scope at the root: a fragment
// cut out of a larger document decodes against its root's declarations.
func decodeWithNS(fn, text string, ns runtime.Value, caps doctree.DecodeCaps) (runtime.Value, error) {
	seed, err := seedFrom(fn, ns)
	if err != nil {
		return runtime.Null(), err
	}
	tree, err := decodeXMLIn(text, seed, caps)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	return wrap(tree), nil
}

// seedFrom turns DecodeOptions.namespaces (a map of string to string; null or
// empty for none) into the bindings in scope at the root.
func seedFrom(fn string, ns runtime.Value) (*nsScope, error) {
	if ns.Kind == runtime.KindNull || (ns.Kind == runtime.KindMap && len(ns.Map()) == 0) {
		return nil, nil
	}
	m, err := prefixMap(fn, ns)
	if err != nil {
		return nil, err
	}
	seed, err := seedScope(m)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fn, err)
	}
	return seed, nil
}

// ---- encode ----

func encodeFn(args []runtime.Value, pretty bool) (runtime.Value, error) {
	verb := "xml.encode"
	if pretty {
		verb = "xml.encodePretty"
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (xml.Value), got %d", verb, len(args))
	}
	n, err := takeNode(verb, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	var sb strings.Builder
	if err := encodeNode(&sb, n, pretty, 0, &outScope{}); err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", verb, err)
	}
	return runtime.StringVal(sb.String()), nil
}

// outScope is the namespace bindings in force at the point encode (or decode)
// has reached: the declarations on the open elements, innermost last.
type outScope struct {
	b []nsBinding
	// at maps a prefix to the positions in b that bind it, innermost last,
	// so a lookup costs one map read however many bindings are in force. Built
	// once there are more than manyDecls: a few are scanned faster.
	at map[string][]int
}

type nsBinding struct {
	prefix, uri string
	id          int // the URI's number once decode needs it (decoder.uriID), else 0
}

func (s *outScope) push(prefix, uri string) {
	s.b = append(s.b, nsBinding{prefix: prefix, uri: uri})
	switch {
	case s.at != nil:
		s.at[prefix] = append(s.at[prefix], len(s.b)-1)
	case len(s.b) > manyDecls:
		s.at = make(map[string][]int, 2*len(s.b))
		for i, b := range s.b {
			s.at[b.prefix] = append(s.at[b.prefix], i)
		}
	}
}

// truncate drops the bindings pushed since b had length mark.
func (s *outScope) truncate(mark int) {
	if s.at != nil {
		for i := len(s.b) - 1; i >= mark; i-- {
			p := s.b[i].prefix
			s.at[p] = s.at[p][:len(s.at[p])-1]
		}
	}
	s.b = s.b[:mark]
}

// find is the position in b of the innermost binding of prefix, or -1.
func (s *outScope) find(prefix string) int {
	if s.at != nil {
		if st := s.at[prefix]; len(st) > 0 {
			return st[len(st)-1]
		}
		return -1
	}
	for i := len(s.b) - 1; i >= 0; i-- {
		if s.b[i].prefix == prefix {
			return i
		}
	}
	return -1
}

func (s *outScope) lookup(prefix string) (string, bool) {
	if i := s.find(prefix); i >= 0 {
		return s.b[i].uri, true
	}
	return (*nsScope)(nil).lookup(prefix)
}

// declarations returns the namespace declarations e needs beyond those written
// on it or its ancestors, and pushes them (with e's own) onto s. A decoded
// document needs none - its own xmlns attributes are kept - but a sub-tree
// encoded on its own, or an element built with xml.elementNS, does. A
// namespace-unaware element (xml.element) needs none: its name is verbatim.
func (s *outScope) declarations(e *element) ([]nsBinding, error) {
	mark := len(s.b)
	for _, a := range e.attrs {
		if p, decl := isNSDecl(a.name); decl {
			s.push(p, a.value)
		}
	}
	own := len(s.b) // e's own declarations are s.b[mark:own], the extra ones s.b[own:]
	need := func(prefix, uri string) error {
		if got, _ := s.lookup(prefix); got == uri {
			return nil
		}
		if i := s.find(prefix); i >= mark {
			if i < own {
				return fmt.Errorf("prefix %q on <%s> is declared as %s but names %s", prefix, e.name, s.b[i].uri, uri)
			}
			return fmt.Errorf("prefix %q on <%s> names both %s and %s", prefix, e.name, s.b[i].uri, uri)
		}
		s.push(prefix, uri)
		return nil
	}
	if e.aware {
		if p, _ := splitQName(e.name); p != "xml" {
			if err := need(p, e.ns); err != nil {
				return nil, err
			}
		}
	}
	for _, a := range e.attrs {
		p, _ := splitQName(a.name)
		if p == "" || p == "xml" || a.ns == "" || a.ns == xmlnsNamespace {
			continue
		}
		if err := need(p, a.ns); err != nil {
			return nil, err
		}
	}
	return s.b[own:], nil
}

// maxEncodeBytes caps the text one encode may build: indentation, and the
// namespace declarations a sub-tree's siblings each need, repeat per element.
// A variable so a test can lower it.
var maxEncodeBytes = limits.MaxStringBytes

// encodeNode writes n's XML image. Pretty-printing indents element-only
// content; an element containing any text child is emitted inline so its
// character data stays byte-exact. sc carries the namespace declarations in
// force, so an element gets an xmlns declaration only where it needs one.
func encodeNode(sb *strings.Builder, n node, pretty bool, depth int, sc *outScope) error {
	if sb.Len() > maxEncodeBytes {
		return limits.Capf("encoded text exceeds the %d-byte limit", maxEncodeBytes)
	}
	e := n.el
	if e == nil {
		// Before the depth check: only elements nest, as decode counts.
		escapeText(sb, n.text)
		return nil
	}
	// Guard the recursion: a tree built deep via xml.append in a loop (or a
	// value printed with %v) would otherwise overflow the Go stack, an
	// uncatchable crash. Matches the decode-side maxDepth; deeper than that
	// cannot come from decode anyway.
	if depth >= maxDepth {
		return limits.Capf("element nesting exceeds %d levels", maxDepth)
	}
	mark := len(sc.b)
	defer sc.truncate(mark)
	extra, err := sc.declarations(e)
	if err != nil {
		return err
	}
	sb.WriteByte('<')
	sb.WriteString(e.name)
	for _, a := range e.attrs {
		sb.WriteByte(' ')
		sb.WriteString(a.name)
		sb.WriteString(`="`)
		escapeAttr(sb, a.value)
		sb.WriteByte('"')
	}
	for _, x := range extra {
		sb.WriteString(" xmlns")
		if x.prefix != "" {
			sb.WriteByte(':')
			sb.WriteString(x.prefix)
		}
		sb.WriteString(`="`)
		escapeAttr(sb, x.uri)
		sb.WriteByte('"')
	}
	if len(e.children) == 0 {
		sb.WriteString("/>")
		return nil
	}
	sb.WriteByte('>')
	block := pretty && !hasTextChild(e.children)
	for _, c := range e.children {
		if block {
			newlineIndent(sb, depth+1)
		}
		if err := encodeNode(sb, c, pretty, depth+1, sc); err != nil {
			return err
		}
	}
	if block {
		newlineIndent(sb, depth)
	}
	sb.WriteString("</")
	sb.WriteString(e.name)
	sb.WriteByte('>')
	return nil
}

func hasTextChild(kids []node) bool {
	for _, c := range kids {
		if c.el == nil {
			return true
		}
	}
	return false
}

func newlineIndent(sb *strings.Builder, depth int) {
	sb.WriteByte('\n')
	for i := 0; i < depth*2; i++ {
		sb.WriteByte(' ')
	}
}

// escapeText escapes character data: `&`, `<`, and `>` (the last defensively,
// so `]]>` can never appear).
func escapeText(sb *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			sb.WriteString("&amp;")
		case '<':
			sb.WriteString("&lt;")
		case '>':
			sb.WriteString("&gt;")
		case '\r':
			// A raw CR would come back as LF (line-end normalization).
			sb.WriteString("&#13;")
		default:
			sb.WriteByte(s[i])
		}
	}
}

// escapeAttr escapes a (double-quoted) attribute value. Whitespace other than
// the plain space is emitted as a character reference: a compliant parser
// normalizes a *literal* tab / newline / CR in an attribute value to a space,
// so escaping them keeps the exact bytes across a round-trip (a reference is
// not normalized).
func escapeAttr(sb *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			sb.WriteString("&amp;")
		case '<':
			sb.WriteString("&lt;")
		case '"':
			sb.WriteString("&quot;")
		case '\t':
			sb.WriteString("&#9;")
		case '\n':
			sb.WriteString("&#10;")
		case '\r':
			sb.WriteString("&#13;")
		default:
			sb.WriteByte(s[i])
		}
	}
}

// ---- build surface ----

// checkChars refuses a value holding a character outside XML 1.0's Char
// production (a C0 control other than tab, LF and CR, U+FFFE, U+FFFF): no
// escape can write one, so encode's output would not be well-formed.
func checkChars(fn, what, s string) error {
	for i, r := range s {
		if !isXMLChar(r) {
			return fmt.Errorf("%s: %s holds U+%04X at byte %d, which XML does not allow", fn, what, r, i)
		}
	}
	return nil
}

// validName reports whether s is usable as an element or attribute name: the
// XML Name production over ASCII (a letter, `_` or `:` first, then also digits,
// `-` and `.`; any byte >= 0x80 is accepted as part of a non-ASCII letter) and
// a qualified name (at most one colon, not at either end). Without it a name
// like `!--` or `?x` would encode as markup.
func validName(s string) bool {
	return validQName(s) && validNameChars(s)
}

// validNameChars reports whether s is an XML Name by its characters: a
// letter, `_`, `:` or non-ASCII character first, then also digits, `-` and
// `.` (non-ASCII is taken as allowed rather than checked against the Unicode
// tables). Colon placement is validQName's.
func validNameChars(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_', c == ':', c >= 0x80:
		case i > 0 && (c >= '0' && c <= '9' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return true
}

// elementFn: xml.element(name) -> a fresh empty element.
func elementFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("xml.element expects 1 argument (name), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("xml.element: name must be string, got %s", args[0].Kind)
	}
	if !validName(args[0].Str()) {
		return runtime.Null(), fmt.Errorf("xml.element: %q is not a valid element name", args[0].Str())
	}
	return wrap(elementNode(args[0].Str(), nil, nil)), nil
}

// setAttrFn: xml.setAttr(node, name, value) -> the element with the attribute
// added or updated.
func setAttrFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("xml.setAttr expects 3 arguments (xml.Value, name, value), got %d", len(args))
	}
	n, err := takeNode("xml.setAttr", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if err := requireElement("xml.setAttr", n); err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindString || args[2].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("xml.setAttr: name and value must be strings")
	}
	if !validName(args[1].Str()) {
		return runtime.Null(), fmt.Errorf("xml.setAttr: %q is not a valid attribute name", args[1].Str())
	}
	// On a namespace-aware element (decoded, or built with elementNS) a
	// prefixed name must resolve through the prefixes in scope, or encode
	// would write a prefix nothing declares. A declaration (`xmlns:app`, for a
	// prefix used in text content, or declared once on a root) is checked by
	// the rules decode applies and joins the element's scope.
	ns := ""
	scope := n.el.scope
	if n.el.aware {
		if p, decl := isNSDecl(args[1].Str()); decl {
			uri := args[2].Str()
			switch {
			case p == "xmlns":
				return runtime.Null(), fmt.Errorf("xml.setAttr: the xmlns prefix must not be declared")
			case p == "xml" && uri != xmlNamespace:
				return runtime.Null(), fmt.Errorf("xml.setAttr: the xml prefix can only be bound to %s", xmlNamespace)
			case p != "xml" && (uri == xmlNamespace || uri == xmlnsNamespace):
				return runtime.Null(), fmt.Errorf("xml.setAttr: %s cannot be bound to a prefix", uri)
			case p != "" && uri == "":
				return runtime.Null(), fmt.Errorf("xml.setAttr: %s=\"\" is not allowed: a prefix cannot be undeclared", args[1].Str())
			}
			ns = xmlnsNamespace
			if p != "xml" {
				scope = &nsScope{prefix: p, uri: uri, parent: scope}
			}
		} else if p, _ := splitQName(args[1].Str()); p != "" {
			uri, ok := n.el.scope.lookup(p)
			if !ok {
				return runtime.Null(), fmt.Errorf("xml.setAttr: prefix %q is not declared on <%s>; use xml.setAttrNS(v, uri, %q, value)", p, n.el.name, args[1].Str())
			}
			ns = uri
		}
	}
	if err := checkChars("xml.setAttr", "the value", args[2].Str()); err != nil {
		return runtime.Null(), err
	}
	// Copy the attribute list so the shared source element is never mutated.
	attrs := make([]attr, len(n.el.attrs), len(n.el.attrs)+1)
	copy(attrs, n.el.attrs)
	replaced := false
	for i := range attrs {
		if attrs[i].name == args[1].Str() {
			attrs[i].value, attrs[i].ns = args[2].Str(), ns
			replaced = true
			break
		}
	}
	if !replaced {
		attrs = append(attrs, attr{name: args[1].Str(), value: args[2].Str(), ns: ns})
	}
	out := n.el.with(attrs, n.el.children)
	out.el.scope = scope
	return wrap(out), nil
}

// checkNSName validates a qualified name for elementNS / setAttrNS against the
// namespace it is to carry: a valid qualified name, no reserved xmlns prefix,
// xml only with its own namespace, and a prefix only with a non-empty URI.
func checkNSName(fn, what, uri, qname string) error {
	if !validName(qname) || !validQName(qname) {
		return fmt.Errorf("%s: %q is not a valid qualified %s name", fn, qname, what)
	}
	// The URI is written into an xmlns declaration.
	if err := checkChars(fn, "the namespace URI", uri); err != nil {
		return err
	}
	p, _ := splitQName(qname)
	switch {
	case p == "xmlns" || qname == "xmlns":
		return fmt.Errorf("%s: %q is reserved for namespace declarations", fn, qname)
	case p == "xml" && uri != xmlNamespace:
		return fmt.Errorf("%s: the xml prefix can only name %s", fn, xmlNamespace)
	case p != "xml" && (uri == xmlNamespace || uri == xmlnsNamespace):
		return fmt.Errorf("%s: %s is reserved", fn, uri)
	case p != "" && uri == "":
		return fmt.Errorf("%s: prefixed name %q needs a namespace URI", fn, qname)
	}
	return nil
}

// elementNSFn: xml.elementNS(uri, qname) -> a fresh empty element in namespace
// uri ("" for none). encode declares the prefix (or default namespace) it
// needs wherever it is not already in scope.
func elementNSFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("xml.elementNS expects 2 arguments (uri, qname), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString || args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("xml.elementNS: uri and qname must be strings")
	}
	uri, qname := args[0].Str(), args[1].Str()
	if err := checkNSName("xml.elementNS", "element", uri, qname); err != nil {
		return runtime.Null(), err
	}
	p, _ := splitQName(qname)
	var scope *nsScope
	if p != "xml" {
		scope = &nsScope{prefix: p, uri: uri}
	}
	return wrap(node{el: newElement(&element{name: qname, ns: uri, scope: scope, aware: true})}), nil
}

// setAttrNSFn: xml.setAttrNS(node, uri, qname, value) -> the element with the
// attribute named (uri, local part of qname) added or updated. A namespaced
// attribute needs a prefix (an unprefixed attribute is in no namespace).
func setAttrNSFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "xml.setAttrNS"
	if len(args) != 4 {
		return runtime.Null(), fmt.Errorf("%s expects 4 arguments (xml.Value, uri, qname, value), got %d", fn, len(args))
	}
	n, err := takeNode(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if err := requireElement(fn, n); err != nil {
		return runtime.Null(), err
	}
	for _, a := range args[1:] {
		if a.Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("%s: uri, qname and value must be strings", fn)
		}
	}
	uri, qname, value := args[1].Str(), args[2].Str(), args[3].Str()
	if err := checkNSName(fn, "attribute", uri, qname); err != nil {
		return runtime.Null(), err
	}
	if err := checkChars(fn, "the value", value); err != nil {
		return runtime.Null(), err
	}
	p, local := splitQName(qname)
	if p == "" && uri != "" {
		return runtime.Null(), fmt.Errorf("%s: an attribute in namespace %s needs a prefix", fn, uri)
	}
	attrs := make([]attr, 0, len(n.el.attrs)+1)
	replaced := false
	for _, a := range n.el.attrs {
		ap, al := splitQName(a.name)
		sameName := al == local && a.ns != xmlnsNamespace && ((uri == "" && ap == "") || (uri != "" && ap != "" && a.ns == uri))
		if sameName && !replaced {
			attrs = append(attrs, attr{name: qname, value: value, ns: uri})
			replaced = true
			continue
		}
		if a.name == qname {
			return runtime.Null(), fmt.Errorf("%s: <%s> already has an attribute %q in another namespace", fn, n.el.name, qname)
		}
		attrs = append(attrs, a)
	}
	if !replaced {
		attrs = append(attrs, attr{name: qname, value: value, ns: uri})
	}
	return wrap(n.el.with(attrs, n.el.children)), nil
}

// setTextFn: xml.setText(node, s) -> the element with its children replaced by
// a single text node.
func setTextFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("xml.setText expects 2 arguments (xml.Value, text), got %d", len(args))
	}
	n, err := takeNode("xml.setText", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if err := requireElement("xml.setText", n); err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("xml.setText: text must be string, got %s", args[1].Kind)
	}
	if err := checkChars("xml.setText", "the text", args[1].Str()); err != nil {
		return runtime.Null(), err
	}
	return wrap(n.el.with(n.el.attrs, []node{textNode(args[1].Str())})), nil
}

// appendFn: xml.append(parent, child) -> the parent element with child (an
// xml.Value element) appended to its children.
func appendFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("xml.append expects 2 arguments (parent, child), got %d", len(args))
	}
	parent, err := takeNode("xml.append", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if err := requireElement("xml.append", parent); err != nil {
		return runtime.Null(), err
	}
	child, err := takeNode("xml.append", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	// Bound the depth of a tree built by appending (decode bounds its own):
	// equality and encoding recurse once per level.
	if child.height()+1 > maxDepth {
		return runtime.Null(), limits.Capf("xml.append: the result would nest deeper than %d levels", maxDepth)
	}
	// Bound the expanded size: appending one value repeatedly shares it, and
	// encode / == walk every place it appears.
	size := addSize(parent.el.size, child.size())
	if size > uint64(maxDecodedNodes) {
		return runtime.Null(), limits.Capf("xml.append: result expands to more than %d nodes", maxDecodedNodes)
	}
	e := parent.el
	h := e.height
	if child.height()+1 > int(h) {
		h = uint32(child.height() + 1)
	}
	kids := e.children
	var next []node
	if n := len(kids); n < cap(kids) && atomic.CompareAndSwapUint32(&e.tail, 1, 0) {
		next = append(kids, child)
	} else {
		next = make([]node, n, 2*n+4)
		copy(next, kids)
		next = append(next, child)
	}
	return wrap(node{el: &element{name: e.name, ns: e.ns, scope: e.scope, attrs: e.attrs, children: next,
		aware: e.aware, height: h, size: size, tail: 1}}), nil
}
