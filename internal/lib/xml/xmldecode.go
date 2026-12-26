// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// The hand-rolled XML parser (no `encoding/xml`, no `reflect`, so TinyGo-clean
// - the same reason `json` and `toml` are hand-rolled). It reads a
// well-formed XML document char by char into the compact node tree defined in
// xmlnode.go: elements with ordered attributes and ordered children, text
// (character data), and CDATA (as text). Comments, processing instructions, an
// XML declaration, and a DOCTYPE are parsed and skipped. The five predefined
// entities and numeric character references are decoded; an unknown entity is
// an error. Names keep their prefix as written (`prefix:local`), and each
// element and attribute also records the namespace URI its prefix resolves to
// under the `xmlns` declarations in scope (Namespaces in XML 1.0); a document
// that is not namespace-well-formed is a decode error.
package xmllib

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/limits"
)

type decoder struct {
	s   string
	pos int
	// Memoized line/column for errf, advanced from lineOff to d.pos so repeated
	// calls are O(n) total, not O(n) each. This decoder does reset pos backward
	// in a few places (entity rescans), so errf guards for that and rescans.
	lineOff int
	line    int
	col     int
	nodes   int // elements / attributes / text nodes built so far, gated by addNodes
	// The caps: maxDepth / maxDecodedNodes, or lower (xml.DecodeOptions).
	capDepth int
	capNodes int
	// Shared scratch stacks: an element's children and attributes are pushed
	// here while it is open and copied out at exactly their final size when it
	// closes, so no per-element slice is left with append's spare capacity.
	kids  []node
	attrs []attr
	// ns holds the bindings in force at the element being read, marks[i] how
	// many of them lie outside the open element at depth i. Names resolve here
	// rather than by a walk of their scope's chain, which may be long.
	ns    outScope
	marks []int
	// uris numbers the namespace URIs of prefixed attributes, so expanded
	// names compare by number: a URI may be long and many attributes use it.
	uris map[string]int
}

// enter drops the bindings of the elements closed since the last start tag and
// opens the element at depth. The first one binds seed, the caller's
// namespaces.
func (d *decoder) enter(depth int, seed *nsScope) {
	if len(d.marks) == 0 {
		for s := seed; s != nil; s = s.parent {
			d.ns.push(s.prefix, s.uri) // each prefix once, so in any order
		}
	}
	if depth < len(d.marks) {
		d.ns.truncate(d.marks[depth])
		d.marks = d.marks[:depth]
	}
	d.marks = append(d.marks, len(d.ns.b))
}

// uriID is the number of the URI bound to prefix; each binding looks its URI
// up once. The implicit xml binding is 0.
func (d *decoder) uriID(prefix string) int {
	i := d.ns.find(prefix)
	if i < 0 {
		return 0
	}
	b := &d.ns.b[i]
	if b.id == 0 {
		id, ok := d.uris[b.uri]
		if !ok {
			if d.uris == nil {
				d.uris = map[string]int{}
			}
			id = len(d.uris) + 1
			d.uris[b.uri] = id
		}
		b.id = id
	}
	return b.id
}

// maxDecodedNodes bounds how many nodes (elements, attributes, text runs) one
// decode may build, so a document of millions of tiny elements is a catchable
// error rather than unbounded memory. A package var so tests can lower it.
var maxDecodedNodes = limits.MaxDecodedNodes

// addNodes charges n materialised nodes and errors once the running total passes
// the cap.
func (d *decoder) addNodes(n int) error {
	d.nodes += n
	if d.nodes > d.capNodes {
		return d.capf("document expands to more than %d nodes (input rejected as a decode bomb)", d.capNodes)
	}
	return nil
}

// maxDepth caps element nesting. parseElement/parseContent recurse one Go frame
// per level, and a Go stack overflow is a fatal, uncatchable crash (the
// interpreter has no recover()), so an unbounded depth would make any untrusted
// document a remote kill switch. The limit is shared with json/toml and the
// language parser, and is build-tag split so it stays below the constrained
// TinyGo binary's fixed-stack crash point (see internal/limits).
const maxDepth = limits.MaxNestingDepth

// errf builds a data error (kind "xml") tagged with the line/column of the
// current position. It advances a memoized (line, col) from lineOff to d.pos
// rather than rescanning from the start; a backward pos (entity rescan) falls
// back to a full rescan.
func (d *decoder) errf(format string, a ...any) error {
	if d.line == 0 || d.pos < d.lineOff {
		d.lineOff, d.line, d.col = 0, 1, 1
	}
	for d.lineOff < d.pos && d.lineOff < len(d.s) {
		if d.s[d.lineOff] == '\n' {
			d.line++
			d.col = 1
		} else {
			d.col++
		}
		d.lineOff++
	}
	// A name or entity quoted from the input is cut short: the message must
	// not carry megabytes of a hostile document.
	for i, v := range a {
		if s, ok := v.(string); ok && len(s) > maxQuoted {
			a[i] = s[:maxQuoted] + "..."
		}
	}
	return dataerr.New("xml", "%s at line %d, column %d", fmt.Sprintf(format, a...), d.line, d.col)
}

// maxQuoted bounds a string an error message quotes from the input.
const maxQuoted = 64

// capf is errf for a reached cap, kind "limit" (limits.CapError).
func (d *decoder) capf(format string, a ...any) error {
	return limits.Capf("%s", d.errf(format, a...).Error())
}

func (d *decoder) eof() bool  { return d.pos >= len(d.s) }
func (d *decoder) peek() byte { return d.s[d.pos] }

func (d *decoder) startsWith(prefix string) bool {
	return strings.HasPrefix(d.s[d.pos:], prefix)
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// isXMLChar reports whether r is allowed by XML 1.0's Char production: tab, LF,
// CR, then #x20..#xD7FF, #xE000..#xFFFD, #x10000..#x10FFFF. This excludes NUL
// and the other C0 controls (which utf8.ValidRune would otherwise accept), so a
// numeric reference like `&#0;` is rejected rather than injecting a control byte.
func isXMLChar(r rune) bool {
	switch {
	case r == 0x9 || r == 0xA || r == 0xD:
		return true
	case r >= 0x20 && r <= 0xD7FF:
		return true
	case r >= 0xE000 && r <= 0xFFFD:
		return true
	case r >= 0x10000 && r <= 0x10FFFF:
		return true
	default:
		return false
	}
}

// checkRawChars refuses a raw character outside XML 1.0's Char production
// anywhere in the document: a C0 control other than tab, LF and CR, or U+FFFE /
// U+FFFF. Such a document is not well-formed. (Character references are
// checked where they decode.)
func (d *decoder) checkRawChars() error {
	s := d.s
	if !utf8.ValidString(s) {
		for i := 0; i < len(s); {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				d.pos = i
				return d.errf("invalid UTF-8")
			}
			i += size
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		bad := c < 0x20 && c != '\t' && c != '\n' && c != '\r'
		if c == 0xEF && i+2 < len(s) && s[i+1] == 0xBF && (s[i+2] == 0xBE || s[i+2] == 0xBF) {
			bad = true
		}
		if bad {
			d.pos = i
			r, _ := utf8.DecodeRuneInString(s[i:])
			return d.errf("character U+%04X is not allowed in XML", r)
		}
	}
	return nil
}

func (d *decoder) skipSpace() {
	for !d.eof() && isSpace(d.peek()) {
		d.pos++
	}
}

// decodeXML parses a full document: an optional prolog, exactly one root
// element, and optional trailing misc.
func decodeXML(src string) (node, error) {
	return decodeXMLIn(src, nil, defaultCaps())
}

// defaultCaps are xml.decode's caps (read at call time: tests lower
// maxDecodedNodes).
func defaultCaps() doctree.DecodeCaps {
	return doctree.DecodeCaps{Depth: maxDepth, Nodes: maxDecodedNodes}
}

// decodeXMLIn parses src under caps with the namespace bindings in seed
// already in scope at the root - how a fragment cut out of a larger document
// decodes against its root's declarations.
func decodeXMLIn(src string, seed *nsScope, caps doctree.DecodeCaps) (node, error) {
	d := &decoder{s: src, capDepth: caps.Depth, capNodes: caps.Nodes}
	if err := d.checkRawChars(); err != nil {
		return node{}, err
	}
	if err := d.parseProlog(); err != nil {
		return node{}, err
	}
	root, err := d.parseElement(0, seed)
	if err != nil {
		return node{}, err
	}
	if err := d.skipMisc(false); err != nil {
		return node{}, err
	}
	if !d.eof() {
		return node{}, d.errf("unexpected content after the root element")
	}
	return root, nil
}

// parseProlog reads everything before the root element and leaves d.pos at
// its '<'.
func (d *decoder) parseProlog() error {
	// A byte-order mark may open the document (XML 1.0, 4.3.3), and the XML
	// declaration may only come right after it.
	if strings.HasPrefix(d.s, "\xEF\xBB\xBF") {
		d.pos = 3
	}
	if d.startsWith("<?xml") && d.pos+5 < len(d.s) && (isSpace(d.s[d.pos+5]) || d.s[d.pos+5] == '?') {
		if err := d.skipPI(true); err != nil {
			return err
		}
	}
	if err := d.skipMisc(true); err != nil {
		return err
	}
	if d.eof() || d.peek() != '<' {
		return d.errf("expected a root element")
	}
	return nil
}

// skipMisc skips whitespace, comments, and processing instructions between
// nodes. In the prolog (allowDoctype) it also skips an XML declaration and a
// DOCTYPE.
func (d *decoder) skipMisc(allowDoctype bool) error {
	doctype := false
	for !d.eof() {
		switch {
		case isSpace(d.peek()):
			d.pos++
		case d.startsWith("<!--"):
			if err := d.skipComment(); err != nil {
				return err
			}
		case d.startsWith("<?"):
			if err := d.skipPI(false); err != nil {
				return err
			}
		case allowDoctype && d.startsWith("<!DOCTYPE"):
			if doctype {
				return d.errf("a document has one DOCTYPE")
			}
			doctype = true
			if err := d.skipDoctype(); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	return nil
}

// skipComment skips `<!-- ... -->`. The body may not contain `--` nor end
// in `-` (XML 1.0, production 15).
func (d *decoder) skipComment() error {
	end := strings.Index(d.s[d.pos+4:], "-->")
	if end < 0 {
		return d.errf("unterminated comment")
	}
	body := d.s[d.pos+4 : d.pos+4+end]
	if i := strings.Index(body, "--"); i >= 0 || strings.HasSuffix(body, "-") {
		if i < 0 {
			i = len(body) - 1
		}
		d.pos += 4 + i
		return d.errf("'--' is not allowed inside a comment")
	}
	d.pos += 4 + end + 3
	return nil
}

// skipPI skips `<? ... ?>`. Its target names it; `xml` in any case is
// reserved, allowed only for the XML declaration at the very start (decl).
func (d *decoder) skipPI(decl bool) error {
	end := strings.Index(d.s[d.pos+2:], "?>")
	if end < 0 {
		return d.errf("unterminated processing instruction")
	}
	body := d.s[d.pos+2 : d.pos+2+end]
	target := body
	if i := strings.IndexAny(body, " \t\r\n"); i >= 0 {
		target = body[:i]
	}
	if !validNameChars(target) {
		return d.errf("processing instruction target %q is not a valid name", target)
	}
	if strings.EqualFold(target, "xml") && !decl {
		return d.errf("an XML declaration is only allowed at the very start of the document")
	}
	if decl {
		if err := checkXMLDecl(body[len("xml"):]); err != nil {
			return d.errf("malformed XML declaration: %v", err)
		}
	}
	d.pos += 2 + end + 2
	return nil
}

// checkXMLDecl checks the pseudo-attributes of an XML declaration (XML 1.0,
// production 23), given what follows `<?xml`: `version`, then optionally
// `encoding` and `standalone`, in that order, each after white space.
func checkXMLDecl(rest string) error {
	type attr struct {
		name string
		ok   func(string) bool
		req  bool
	}
	attrs := []attr{
		{"version", func(v string) bool {
			digits := strings.TrimPrefix(v, "1.")
			return digits != v && digits != "" && strings.Trim(digits, "0123456789") == ""
		}, true},
		{"encoding", func(v string) bool {
			if v == "" || !isASCIILetter(v[0]) {
				return false
			}
			for i := 1; i < len(v); i++ {
				c := v[i]
				if !isASCIILetter(c) && !(c >= '0' && c <= '9') && c != '.' && c != '_' && c != '-' {
					return false
				}
			}
			return true
		}, false},
		{"standalone", func(v string) bool { return v == "yes" || v == "no" }, false},
	}
	for _, a := range attrs {
		trimmed := strings.TrimLeft(rest, " \t\r\n")
		after, found := strings.CutPrefix(trimmed, a.name)
		if !found || trimmed == rest {
			if a.req {
				return fmt.Errorf("the declaration needs `%s`", a.name)
			}
			continue
		}
		after = strings.TrimLeft(after, " \t\r\n")
		after, found = strings.CutPrefix(after, "=")
		if !found {
			return fmt.Errorf("`%s` needs `=`", a.name)
		}
		after = strings.TrimLeft(after, " \t\r\n")
		if after == "" || (after[0] != '"' && after[0] != '\'') {
			return fmt.Errorf("`%s` needs a quoted value", a.name)
		}
		end := strings.IndexByte(after[1:], after[0])
		if end < 0 {
			return fmt.Errorf("`%s` has an unterminated value", a.name)
		}
		if v := after[1 : 1+end]; !a.ok(v) {
			return fmt.Errorf("`%s` has the invalid value %q", a.name, v)
		}
		rest = after[1+end+1:]
	}
	if strings.TrimLeft(rest, " \t\r\n") != "" {
		return fmt.Errorf("unexpected %q", rest)
	}
	return nil
}

func isASCIILetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// skipDoctype skips `<!DOCTYPE ... >` unparsed. Quoted literals (external
// IDs, entity values, attribute defaults) and, in the internal subset `[...]`,
// comments and processing instructions are skipped whole, so a `]` or `>`
// inside them does not end the DOCTYPE early: the root element found is the
// one a conforming parser sees.
func (d *decoder) skipDoctype() error {
	i := d.pos + len("<!DOCTYPE")
	// White space, then the root element's name (XML 1.0, production 28).
	j := i
	for j < len(d.s) && isSpace(d.s[j]) {
		j++
	}
	k := j
	for k < len(d.s) && !isSpace(d.s[k]) && d.s[k] != '>' && d.s[k] != '[' {
		k++
	}
	if j == i || k == j || !validNameChars(d.s[j:k]) {
		return d.errf("DOCTYPE needs white space and the root element's name")
	}
	inSubset := false
	for i < len(d.s) {
		c := d.s[i]
		switch {
		case c == '"' || c == '\'':
			end := strings.IndexByte(d.s[i+1:], c)
			if end < 0 {
				return d.errf("unterminated literal in DOCTYPE")
			}
			i += 1 + end + 1
			continue
		case inSubset && strings.HasPrefix(d.s[i:], "<!--"):
			end := strings.Index(d.s[i+4:], "-->")
			if end < 0 {
				return d.errf("unterminated comment in DOCTYPE")
			}
			i += 4 + end + 3
			continue
		case inSubset && strings.HasPrefix(d.s[i:], "<?"):
			end := strings.Index(d.s[i+2:], "?>")
			if end < 0 {
				return d.errf("unterminated processing instruction in DOCTYPE")
			}
			i += 2 + end + 2
			continue
		case c == '[' && !inSubset:
			inSubset = true
		case c == ']' && inSubset:
			inSubset = false
		case c == '>' && !inSubset:
			d.pos = i + 1
			return nil
		}
		i++
	}
	return d.errf("unterminated DOCTYPE")
}

// parseElement parses a start tag, its content, and its end tag (or a
// self-closing tag). d.pos is at the opening '<'. depth is the current nesting
// level, capped to keep the recursion from overflowing the Go stack; scope is
// the namespace bindings in scope at the parent.
func (d *decoder) parseElement(depth int, scope *nsScope) (node, error) {
	e, selfClose, err := d.parseStartTag(depth, scope)
	if err != nil {
		return node{}, err
	}
	if !selfClose {
		if e.children, err = d.parseContent(e.name, depth, e.scope); err != nil {
			return node{}, err
		}
	}
	return node{el: newElement(e)}, nil
}

// parseStartTag parses a start tag (or a self-closing tag) at d.pos, checks
// the depth cap and resolves its names; the element's content follows. The
// streaming reader (xmlreader.go) calls it directly.
func (d *decoder) parseStartTag(depth int, scope *nsScope) (*element, bool, error) {
	if depth >= d.capDepth {
		return nil, false, d.capf("element nesting exceeds %d levels", d.capDepth)
	}
	if err := d.addNodes(1); err != nil {
		return nil, false, err
	}
	start := d.pos
	d.pos++ // '<'
	name, err := d.parseName()
	if err != nil {
		return nil, false, err
	}
	attrs, selfClose, err := d.parseAttributes()
	if err != nil {
		return nil, false, err
	}
	e := &element{name: name, attrs: attrs, aware: true}
	if err := d.resolveNames(start, depth, e, scope); err != nil {
		return nil, false, err
	}
	return e, selfClose, nil
}

// seedScope turns a caller's prefix map (prefix -> URI, "" for the default
// namespace) into bindings, checked by the same rules as an xmlns declaration.
// Prefixes are bound in sorted order so the chain does not depend on map order.
func seedScope(ns map[string]string) (*nsScope, error) {
	prefixes := make([]string, 0, len(ns))
	for p := range ns {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	var scope *nsScope
	for _, p := range prefixes {
		uri := ns[p]
		switch {
		case p != "" && !validQName(p+":x"):
			return nil, fmt.Errorf("%q is not a valid namespace prefix", p)
		case p == "xmlns":
			return nil, fmt.Errorf("the xmlns prefix must not be bound")
		case p == "xml":
			if uri != xmlNamespace {
				return nil, fmt.Errorf("the xml prefix can only be bound to %s", xmlNamespace)
			}
			continue
		case uri == xmlNamespace || uri == xmlnsNamespace:
			return nil, fmt.Errorf("%s cannot be bound to prefix %q", uri, p)
		case p != "" && uri == "":
			return nil, fmt.Errorf("prefix %q needs a namespace URI", p)
		}
		scope = &nsScope{prefix: p, uri: uri, parent: scope}
	}
	return scope, nil
}

// resolveNames applies e's namespace declarations on top of the parent's
// bindings and resolves e's name and attribute names to namespace URIs,
// enforcing the namespace constraints of Namespaces in XML 1.0. A violation is
// reported at the start tag (start).
func (d *decoder) resolveNames(start, depth int, e *element, parent *nsScope) error {
	fail := func(format string, a ...any) error {
		d.pos = start
		return d.errf(format, a...)
	}
	scope := parent
	d.enter(depth, parent)
	decls := 0
	for i := range e.attrs {
		a := &e.attrs[i]
		if !validQName(a.name) {
			return fail("attribute name %q is not a valid qualified name (at most one ':', not at either end)", a.name)
		}
		p, decl := isNSDecl(a.name)
		if !decl {
			continue
		}
		a.ns = xmlnsNamespace
		switch {
		case p == "xmlns":
			return fail("the xmlns prefix must not be declared")
		case p == "xml":
			if a.value != xmlNamespace {
				return fail("the xml prefix can only be bound to %s", xmlNamespace)
			}
			continue // binding xml to its own namespace changes nothing
		case a.value == xmlNamespace:
			return fail("only the xml prefix may be bound to %s", xmlNamespace)
		case a.value == xmlnsNamespace:
			return fail("no prefix may be bound to %s", xmlnsNamespace)
		case p != "" && a.value == "":
			return fail("%s=\"\" is not allowed: a prefix cannot be undeclared", a.name)
		}
		scope = &nsScope{prefix: p, uri: a.value, parent: scope}
		d.ns.push(p, a.value)
		decls++
	}
	if decls > manyDecls {
		// One indexed link for all of them (the attribute check refused a
		// prefix declared twice, so none shadows another).
		index := make(map[string]string, decls)
		for s := scope; s != parent; s = s.parent {
			if _, inner := index[s.prefix]; !inner {
				index[s.prefix] = s.uri
			}
		}
		scope = &nsScope{parent: parent, index: index}
	}
	e.scope = scope
	if !validQName(e.name) {
		return fail("element name %q is not a valid qualified name (at most one ':', not at either end)", e.name)
	}
	prefix, _ := splitQName(e.name)
	if prefix == "xmlns" {
		return fail("element <%s> uses the reserved xmlns prefix", e.name)
	}
	uri, ok := d.ns.lookup(prefix)
	if !ok {
		return fail("namespace prefix %q of <%s> is not declared", prefix, e.name)
	}
	e.ns = uri
	prefixed := 0
	for i := range e.attrs {
		a := &e.attrs[i]
		if a.ns == xmlnsNamespace {
			continue
		}
		p, _ := splitQName(a.name)
		if p == "" {
			continue
		}
		if a.ns, ok = d.ns.lookup(p); !ok {
			return fail("namespace prefix %q of attribute %q is not declared", p, a.name)
		}
		prefixed++
	}
	if prefixed > 1 {
		return d.checkExpandedAttrs(fail, e.attrs)
	}
	return nil
}

// checkExpandedAttrs rejects two prefixed attributes of one element that name
// the same (namespace, local name) under different prefixes.
func (d *decoder) checkExpandedAttrs(fail func(string, ...any) error, attrs []attr) error {
	type expanded struct {
		uri   int
		local string
	}
	seen := make(map[expanded]string, len(attrs))
	for _, a := range attrs {
		p, local := splitQName(a.name)
		if p == "" || a.ns == xmlnsNamespace {
			continue
		}
		key := expanded{d.uriID(p), local}
		if other, dup := seen[key]; dup {
			return fail("attributes %q and %q are the same name {%s}%s", other, a.name, a.ns, local)
		}
		seen[key] = a.name
	}
	return nil
}

// parseName reads an element or attribute name: a run of characters up to
// whitespace or one of `/ > =`. A name may not contain `< & " '` (which
// terminate other syntax) - accepting them would let a malformed name round-trip
// through encode as un-escaped markup (e.g. a tag name `a&b` re-emitted as
// `<a&b>`, where `&b` reads as an entity to the next consumer).
func (d *decoder) parseName() (string, error) {
	start := d.pos
	for !d.eof() {
		c := d.peek()
		if isSpace(c) || c == '>' || c == '/' || c == '=' {
			break
		}
		if c == '<' || c == '&' || c == '"' || c == '\'' {
			return "", d.errf("invalid character %q in a name", string(c))
		}
		d.pos++
	}
	if d.pos == start {
		return "", d.errf("expected a name")
	}
	name := d.s[start:d.pos]
	if !validNameChars(name) {
		d.pos = start
		return "", d.errf("%q is not a valid XML name", name)
	}
	return name, nil
}

// parseAttributes reads zero or more `name="value"` pairs, returning whether
// the tag was self-closing (`/>`). The pairs are collected on the shared
// d.attrs stack and copied out at their final size.
func (d *decoder) parseAttributes() (attrs []attr, selfClose bool, err error) {
	base := len(d.attrs)
	// seen finds duplicates in O(1) once an element has many attributes; a
	// few are scanned directly on the stack, which needs no allocation.
	var seen map[string]bool
	defer func() { d.attrs = d.attrs[:base] }()
	for first := true; ; first = false {
		at := d.pos
		d.skipSpace()
		if d.eof() {
			return nil, false, d.errf("unterminated start tag")
		}
		switch d.peek() {
		case '>':
			d.pos++
			return d.takeAttrs(base), false, nil
		case '/':
			if d.pos+1 < len(d.s) && d.s[d.pos+1] == '>' {
				d.pos += 2
				return d.takeAttrs(base), true, nil
			}
			return nil, false, d.errf("expected '>' after '/'")
		}
		// An attribute follows whitespace (XML 1.0, production 40): the tag
		// name is only ever ended by one, but an attribute value's closing
		// quote is not, so `a="1"b="2"` would otherwise pass.
		if !first && d.pos == at {
			return nil, false, d.errf("expected whitespace before attribute")
		}
		aname, e := d.parseName()
		if e != nil {
			return nil, false, e
		}
		d.skipSpace()
		if d.eof() || d.peek() != '=' {
			return nil, false, d.errf("expected '=' after attribute %q", aname)
		}
		d.pos++
		d.skipSpace()
		aval, e := d.parseAttValue()
		if e != nil {
			return nil, false, e
		}
		if d.hasAttr(base, aname, &seen) {
			return nil, false, d.errf("duplicate attribute %q", aname)
		}
		if err := d.addNodes(1); err != nil {
			return nil, false, err
		}
		d.attrs = append(d.attrs, attr{name: aname, value: aval})
	}
}

// hasAttr reports whether the open element (attributes from base on) already
// has an attribute called name, and records name. Up to manyAttrs attributes
// it scans the stack; past that it builds *seen and looks up there, so an
// element with a huge attribute list stays linear.
func (d *decoder) hasAttr(base int, name string, seen *map[string]bool) bool {
	open := d.attrs[base:]
	if *seen == nil && len(open) < manyAttrs {
		for _, a := range open {
			if a.name == name {
				return true
			}
		}
		return false
	}
	if *seen == nil {
		*seen = make(map[string]bool, 2*len(open))
		for _, a := range open {
			(*seen)[a.name] = true
		}
	}
	if (*seen)[name] {
		return true
	}
	(*seen)[name] = true
	return false
}

// takeAttrs copies the open element's attributes off the shared stack.
func (d *decoder) takeAttrs(base int) []attr {
	if len(d.attrs) == base {
		return nil
	}
	return append([]attr(nil), d.attrs[base:]...)
}

// parseAttValue reads a quoted, entity-decoded attribute value.
func (d *decoder) parseAttValue() (string, error) {
	if d.eof() || (d.peek() != '"' && d.peek() != '\'') {
		return "", d.errf("attribute value must be quoted")
	}
	q := d.peek()
	d.pos++
	// Fast path: a value with no reference and no whitespace to normalize is a
	// plain substring of the input.
	for i := d.pos; i < len(d.s); i++ {
		c := d.s[i]
		if c == q {
			v := d.s[d.pos:i]
			d.pos = i + 1
			return v, nil
		}
		if c == '&' || c == '<' || c == '\t' || c == '\n' || c == '\r' {
			break
		}
	}
	var b strings.Builder
	for {
		if d.eof() {
			return "", d.errf("unterminated attribute value")
		}
		c := d.peek()
		switch {
		case c == q:
			d.pos++
			return b.String(), nil
		case c == '<':
			return "", d.errf("'<' is not allowed in an attribute value")
		case c == '&':
			r, e := d.parseReference()
			if e != nil {
				return "", e
			}
			b.WriteString(r)
		case c == '\t' || c == '\n' || c == ' ':
			// Attribute-value normalization: a literal whitespace character
			// becomes a space (a whitespace char *reference* is left as-is,
			// handled by the '&' case above).
			b.WriteByte(' ')
			d.pos++
		case c == '\r':
			// A literal CR (or CR-LF) normalizes to a single space.
			b.WriteByte(' ')
			d.pos++
			if !d.eof() && d.peek() == '\n' {
				d.pos++
			}
		default:
			b.WriteByte(c)
			d.pos++
		}
	}
}

// parseContent reads an element's children up to and including its `</name>`.
// depth is the nesting level of the owning element and scope its namespace
// bindings, both passed to child elements.
// The children are collected on the shared d.kids stack (a child element's own
// children sit above them while it is parsed) and copied out at their final size.
func (d *decoder) parseContent(name string, depth int, scope *nsScope) ([]node, error) {
	base := len(d.kids)
	defer func() { d.kids = d.kids[:base] }()
	for {
		if d.eof() {
			return nil, d.errf("element <%s> is not closed", name)
		}
		if d.peek() != '<' {
			txt, err := d.parseText()
			if err != nil {
				return nil, err
			}
			if err := d.addNodes(1); err != nil {
				return nil, err
			}
			d.kids = append(d.kids, textNode(txt))
			continue
		}
		switch {
		case d.startsWith("</"):
			if err := d.parseCloseTag(name); err != nil {
				return nil, err
			}
			if len(d.kids) == base {
				return nil, nil
			}
			return append([]node(nil), d.kids[base:]...), nil
		case d.startsWith("<!--"):
			if err := d.skipComment(); err != nil {
				return nil, err
			}
		case d.startsWith("<![CDATA["):
			txt, err := d.parseCDATA()
			if err != nil {
				return nil, err
			}
			if err := d.addNodes(1); err != nil {
				return nil, err
			}
			d.kids = append(d.kids, textNode(txt))
		case d.startsWith("<?"):
			if err := d.skipPI(false); err != nil {
				return nil, err
			}
		case d.startsWith("<!"):
			return nil, d.errf("unexpected declaration inside element <%s>", name)
		default:
			child, err := d.parseElement(depth+1, scope)
			if err != nil {
				return nil, err
			}
			d.kids = append(d.kids, child)
		}
	}
}

func (d *decoder) parseCloseTag(name string) error {
	d.pos += 2 // "</"
	cname, err := d.parseName()
	if err != nil {
		return err
	}
	d.skipSpace()
	if d.eof() || d.peek() != '>' {
		return d.errf("expected '>' in closing tag </%s>", cname)
	}
	d.pos++
	if cname != name {
		return d.errf("closing tag </%s> does not match <%s>", cname, name)
	}
	return nil
}

func (d *decoder) parseCDATA() (string, error) {
	const open = "<![CDATA["
	end := strings.Index(d.s[d.pos+len(open):], "]]>")
	if end < 0 {
		return "", d.errf("unterminated CDATA section")
	}
	txt := normalizeNewlines(d.s[d.pos+len(open) : d.pos+len(open)+end])
	d.pos += len(open) + end + 3
	return txt, nil
}

// normalizeNewlines turns CR LF and a lone CR into LF, as an XML processor
// must before anything else sees the text (XML 1.0, 2.11). A CR written as
// the reference `&#13;` is kept.
func normalizeNewlines(s string) string {
	if strings.IndexByte(s, '\r') < 0 {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// parseText reads character data up to the next '<', decoding references and
// normalizing line ends. `]]>` may not appear in it (XML 1.0, production 14).
func (d *decoder) parseText() (string, error) {
	start := d.pos
	end := strings.IndexByte(d.s[start:], '<')
	if end < 0 {
		end = len(d.s) - start
	}
	run := d.s[start : start+end]
	if i := strings.Index(run, "]]>"); i >= 0 {
		d.pos = start + i
		return "", d.errf("']]>' is not allowed in text (write ']]&gt;')")
	}
	// Fast path: a run with no reference or CR is a plain substring of the
	// input.
	if strings.IndexByte(run, '&') < 0 && strings.IndexByte(run, '\r') < 0 {
		d.pos = start + end
		return run, nil
	}
	var b strings.Builder
	b.Grow(len(run))
	for d.pos < start+end {
		// Copy up to the next reference in one write.
		i := strings.IndexByte(d.s[d.pos:start+end], '&')
		if i < 0 {
			b.WriteString(normalizeNewlines(d.s[d.pos : start+end]))
			d.pos = start + end
			break
		}
		b.WriteString(normalizeNewlines(d.s[d.pos : d.pos+i]))
		d.pos += i
		r, e := d.parseReference()
		if e != nil {
			return "", e
		}
		b.WriteString(r)
	}
	return b.String(), nil
}

// parseReference decodes an entity or character reference starting at '&'.
// maxReference bounds the `&...;` text parseReference reads.
const maxReference = 256

// refChars reports whether s holds only characters a reference may continue
// with (a name, `#`, hex digits), so a missing `;` means a long reference,
// not a stray `&`.
func refChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '#' || c == '_' || c == '-' || c == '.' || c == ':' ||
			c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80) {
			return false
		}
	}
	return true
}

func (d *decoder) parseReference() (string, error) {
	amp := d.pos
	// A reference is a name or a character number: short. Look for its `;`
	// nearby, not anywhere in the rest of the document.
	window := d.s[amp:min(len(d.s), amp+maxReference)]
	rel := strings.IndexByte(window, ';')
	if rel < 0 {
		if amp+maxReference < len(d.s) && refChars(window[1:]) {
			// Still a reference when the window ends: longer than read here.
			return "", d.capf("entity or character reference longer than %d bytes", maxReference)
		}
		return "", d.errf("unterminated entity reference")
	}
	ent := d.s[amp+1 : amp+rel]
	d.pos = amp + rel + 1
	switch ent {
	case "lt":
		return "<", nil
	case "gt":
		return ">", nil
	case "amp":
		return "&", nil
	case "apos":
		return "'", nil
	case "quot":
		return "\"", nil
	}
	if strings.HasPrefix(ent, "#") {
		var code int64
		var err error
		// `&#x` hex digits `;` or `&#` decimal digits `;` - no sign, no
		// space (strconv alone would take `&#+65;`).
		digits, base := ent[1:], 10
		if strings.HasPrefix(ent, "#x") {
			digits, base = ent[2:], 16
		}
		if !allDigits(digits, base) {
			err = fmt.Errorf("bad digits")
		} else {
			code, err = strconv.ParseInt(digits, base, 32)
		}
		if err != nil || code < 0 || code > utf8.MaxRune || !isXMLChar(rune(code)) {
			d.pos = amp
			return "", d.errf("invalid character reference &%s;", ent)
		}
		return string(rune(code)), nil
	}
	d.pos = amp
	return "", d.errf("unknown entity &%s;", ent)
}

// allDigits reports whether s is a non-empty run of digits in base 10 or 16.
func allDigits(s string, base int) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= '0' && c <= '9' || base == 16 && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F')
		if !ok {
			return false
		}
	}
	return true
}
