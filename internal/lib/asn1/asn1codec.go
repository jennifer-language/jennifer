// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// The BER decoder / DER encoder that backs the `asn1` library. It is
// hand-rolled (Go's stdlib `encoding/asn1` is DER-only and reflect-bound, so it
// covers neither the BER indefinite lengths LDAP / SNMP permit nor the opaque
// value model), which keeps the library dependency-free and TinyGo-clean.
//
// A decoded element is a native Go `elem` (class, tag, constructed, content for a
// primitive, children for a constructed element), the payload of an opaque
// `asn1.Value` (KindObject) so no Jennifer operator or field access can reach
// it. Elements are immutable once built and may be shared by several trees. The
// codec here converts between those element trees and the wire bytes; the
// accessors and constructors in asn1lib.go read and build them.
package asn1lib

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// Tag classes (the top two bits of the identifier octet).
const (
	classUniversal   = 0
	classApplication = 1
	classContext     = 2
	classPrivate     = 3
)

// Universal tag numbers this library names and builds.
const (
	tagBoolean         = 1
	tagInteger         = 2
	tagBitString       = 3
	tagOctetString     = 4
	tagNull            = 5
	tagOID             = 6
	tagEnumerated      = 10
	tagUTF8String      = 12
	tagSequence        = 16
	tagSet             = 17
	tagPrintableString = 19
	tagIA5String       = 22
	tagUTCTime         = 23
	tagGeneralizedTime = 24
)

// maxTagNumber caps a tag number both where decode reads a high-tag-number
// identifier (bounding the continuation-byte loop) and where a builder accepts
// one, so a value a program can build is a value decode can read back. It is far
// beyond any real tag (universal tags are < 40; application / context tags a
// handful) yet well short of the point the base-128 encoding grows unwieldy.
const maxTagNumber = 1 << 24

// maxOIDArc caps a single OID sub-identifier, enforced by both encodeOID and
// decodeOID so a value the library builds is always one it can read back. It is
// far past any real arc (the largest registered arcs are well under 2^32) yet
// leaves the base-128 accumulation comfortably inside uint64.
const maxOIDArc = 1<<57 - 1

// maxNodes bounds how many elements one decode will materialise, so a crafted
// input of many tiny (2-byte) elements is a catchable error rather than an
// amplified tree. An element costs about 100 bytes at the decode peak (the
// 56-byte elem, its share of the parent's children slice, primitive content),
// so the shared limits.MaxDecodedNodes bound keeps the tree to a few hundred MB
// on the default binary and a few tens of MB on jennifer-tiny - far past any
// real message (an SNMP PDU is dozens of elements, an LDAP PDU or X.509
// certificate a few thousand). The nesting depth is bounded separately by
// limits.MaxNestingDepth. A var only so a test can lower it.
var maxNodes = limits.MaxDecodedNodes

// elem is one ASN.1 element. content is set for a primitive element, children
// for a constructed one. An elem is never mutated after construction. height is
// the depth of its deepest descendant below it; decode and the builders keep it
// within limits.MaxNestingDepth, which bounds every walk of a tree.
type elem struct {
	class       uint8
	constructed bool
	height      uint16
	tag         int32
	content     []byte
	children    []*elem
}

// makeElem builds one element.
func makeElem(class, tag int, constructed bool, content []byte, children []*elem) *elem {
	e := &elem{class: uint8(class), constructed: constructed, tag: int32(tag), content: content, children: children}
	for _, ch := range children {
		e.height = max(e.height, ch.height+1)
	}
	return e
}

// makeContainer is makeElem for a builder's constructed element, which may not
// nest deeper than encode writes and decode reads.
func makeContainer(fn string, class, tag int, children []*elem) (*elem, error) {
	e := makeElem(class, tag, true, nil, children)
	if e.height > limits.MaxNestingDepth {
		return nil, limits.Capf("%s: nesting deeper than the %d-level limit", fn, limits.MaxNestingDepth)
	}
	return e, nil
}

func elemClass(e *elem) int        { return int(e.class) }
func elemTag(e *elem) int          { return int(e.tag) }
func elemConstructed(e *elem) bool { return e.constructed }
func elemContent(e *elem) []byte   { return e.content }
func elemChildren(e *elem) []*elem { return e.children }

// EqualNative reports whether other holds a structurally equal tree (the
// language's `==` on two asn1.Value handles).
func (e *elem) EqualNative(other runtime.NativeObject) bool {
	o, ok := other.(*elem)
	return ok && elemEqual(e, o)
}

// elemEqual compares two trees.
func elemEqual(a, b *elem) bool {
	return elemEqualMemo(a, b, map[[2]*elem]bool{})
}

// elemEqualMemo is elemEqual remembering the pairs it found equal. The builders
// share children, so a value built as sequence([a, a]) level on level has
// exponentially many paths over few distinct nodes; each pair is compared
// once.
func elemEqualMemo(a, b *elem, equal map[[2]*elem]bool) bool {
	if a == b || equal[[2]*elem{a, b}] {
		return true
	}
	if a.class != b.class || a.tag != b.tag || a.constructed != b.constructed || a.height != b.height ||
		!bytes.Equal(a.content, b.content) || len(a.children) != len(b.children) {
		return false
	}
	for i := range a.children {
		if !elemEqualMemo(a.children[i], b.children[i], equal) {
			return false
		}
	}
	equal[[2]*elem{a, b}] = true
	return true
}

// DisplayNative renders a compact structural summary (see describe).
func (e *elem) DisplayNative() string {
	var sb strings.Builder
	describe(&sb, e, 0)
	return sb.String()
}

// ---- decode (BER) ----

// decodeTree parses exactly one top-level element from data. Trailing bytes are
// rejected (an ASN.1 value is a single element). Every error but a reached cap
// ("limit") is malformed input, kind "asn1".
func decodeTree(data []byte) (*elem, error) {
	return decodeTreeCaps("asn1.decode", data, defaultCaps())
}

// defaultCaps are asn1.decode's caps (read at call time: tests lower maxNodes).
func defaultCaps() doctree.DecodeCaps {
	return doctree.DecodeCaps{Depth: limits.MaxNestingDepth, Nodes: maxNodes}
}

// decodeState is one decode's element count and caps.
type decodeState struct {
	fn       string // the call, for the cap messages
	nodes    int
	maxDepth int
	maxNodes int
}

// decodeTreeCaps is decodeTree under the given caps (asn1.DecodeOptions); fn
// names the call in the trailing-bytes message.
func decodeTreeCaps(fn string, data []byte, caps doctree.DecodeCaps) (*elem, error) {
	st := &decodeState{fn: fn, maxDepth: caps.Depth, maxNodes: caps.Nodes}
	elem, rest, err := decodeOne(data, 0, st)
	if err != nil {
		return nil, dataerr.Wrap("asn1", err)
	}
	if len(rest) != 0 {
		return nil, dataerr.New("asn1", "%s: %d trailing byte(s) after the top-level element", fn, len(rest))
	}
	return elem, nil
}

// decodeOne parses one BER element from data, returning it and the unconsumed
// remainder. depth guards recursion; st counts materialised elements.
func decodeOne(data []byte, depth int, st *decodeState) (*elem, []byte, error) {
	if depth > st.maxDepth {
		return nil, nil, limits.Capf("%s: nesting deeper than the %d-level limit", st.fn, st.maxDepth)
	}
	st.nodes++
	if st.nodes > st.maxNodes {
		return nil, nil, limits.Capf("%s: more than %d elements (input rejected as a decode bomb)", st.fn, st.maxNodes)
	}
	if len(data) < 2 {
		return nil, nil, fmt.Errorf("asn1.decode: truncated element (need at least an identifier and a length octet)")
	}

	// Identifier octet(s).
	b0 := data[0]
	class := int(b0 >> 6)
	constructed := b0&0x20 != 0
	tag := int(b0 & 0x1f)
	i := 1
	if tag == 0x1f {
		// High-tag-number form: base-128 continuation octets. Accumulate in
		// uint64 (width-independent, so a 32-bit int cannot wrap) and cap *after*
		// each shift, so the accepted tag never exceeds maxTagNumber - keeping
		// decode symmetric with the builders, which reject the same bound.
		var t uint64
		for {
			if i >= len(data) {
				return nil, nil, fmt.Errorf("asn1.decode: truncated high-tag-number identifier")
			}
			c := data[i]
			// X.690 8.1.2.4.2: the first continuation octet is never 0x80 (a
			// padded tag number names the same tag twice).
			if t == 0 && c == 0x80 {
				return nil, nil, fmt.Errorf("asn1.decode: high-tag-number identifier padded with a leading 0x80 octet")
			}
			i++
			t = t<<7 | uint64(c&0x7f)
			if t > maxTagNumber {
				return nil, nil, fmt.Errorf("asn1.decode: tag number too large")
			}
			if c&0x80 == 0 {
				break
			}
		}
		// The high form is only for tag numbers of 31 and above.
		if t < 0x1f {
			return nil, nil, fmt.Errorf("asn1.decode: tag %d written in the high-tag-number form", t)
		}
		tag = int(t)
	}
	// Tag 0 of the universal class is the end-of-contents marker, which only
	// ends an indefinite-length element (consumed by that element's loop).
	if class == classUniversal && tag == 0 {
		return nil, nil, fmt.Errorf("asn1.decode: end-of-contents octets outside an indefinite-length element")
	}
	if class == classUniversal {
		if err := checkForm("asn1.decode", tag, constructed); err != nil {
			return nil, nil, err
		}
	}

	// Length octet(s).
	if i >= len(data) {
		return nil, nil, fmt.Errorf("asn1.decode: missing length octet")
	}
	l0 := data[i]
	i++
	indefinite := false
	contentLen := 0
	if l0&0x80 == 0 {
		contentLen = int(l0)
	} else {
		n := int(l0 & 0x7f)
		if n == 0 {
			indefinite = true
		} else {
			if n > 8 {
				return nil, nil, fmt.Errorf("asn1.decode: length field of %d octets is unsupported", n)
			}
			// Accumulate in uint64 (width-independent, so a 32-bit int cannot
			// overflow), and bail the moment the length cannot fit the buffer -
			// which also keeps the int() conversion below safe on every platform.
			var length uint64
			for k := 0; k < n; k++ {
				if i >= len(data) {
					return nil, nil, fmt.Errorf("asn1.decode: truncated long-form length")
				}
				length = length<<8 | uint64(data[i])
				i++
				if length > uint64(len(data)) {
					return nil, nil, fmt.Errorf("asn1.decode: length exceeds the available data")
				}
			}
			contentLen = int(length)
		}
	}

	if indefinite {
		if !constructed {
			return nil, nil, fmt.Errorf("asn1.decode: indefinite length on a primitive element")
		}
		rest := data[i:]
		var children []*elem
		for {
			if len(rest) >= 2 && rest[0] == 0 && rest[1] == 0 {
				rest = rest[2:]
				break
			}
			if len(rest) == 0 {
				return nil, nil, fmt.Errorf("asn1.decode: unterminated indefinite-length element")
			}
			child, r, err := decodeOne(rest, depth+1, st)
			if err != nil {
				return nil, nil, err
			}
			children = append(children, child)
			rest = r
		}
		return makeElem(class, tag, true, nil, children), rest, nil
	}

	// Definite length: the content must fit in what remains.
	if contentLen > len(data)-i {
		return nil, nil, fmt.Errorf("asn1.decode: element length %d exceeds the %d available bytes", contentLen, len(data)-i)
	}
	content := data[i : i+contentLen]
	rest := data[i+contentLen:]

	if constructed {
		var children []*elem
		cdata := content
		for len(cdata) > 0 {
			child, r, err := decodeOne(cdata, depth+1, st)
			if err != nil {
				return nil, nil, err
			}
			children = append(children, child)
			cdata = r
		}
		return makeElem(class, tag, true, nil, children), rest, nil
	}
	if class == classUniversal {
		if err := checkPrimitive("asn1.decode", tag, content); err != nil {
			return nil, nil, err
		}
	}
	// Primitive: copy the content out of the input slice.
	return makeElem(class, tag, false, append([]byte(nil), content...), nil), rest, nil
}

// checkForm refuses a universal type in the form X.690 forbids in BER as in
// DER: a constructed BOOLEAN, INTEGER, ENUMERATED, NULL or OID (8.2.1, 8.3.1,
// 8.4, 8.8.1, 8.19.1), a primitive SEQUENCE or SET (8.9.1, 8.11.1). fn names
// the call in the message.
func checkForm(fn string, tag int, constructed bool) error {
	switch tag {
	case tagBoolean, tagInteger, tagEnumerated, tagNull, tagOID:
		if constructed {
			return fmt.Errorf("%s: constructed %s", fn, typeName(classUniversal, tag))
		}
	case tagSequence, tagSet:
		if !constructed {
			return fmt.Errorf("%s: primitive %s", fn, typeName(classUniversal, tag))
		}
	}
	return nil
}

// checkPrimitive refuses universal primitive content X.690 forbids in BER as in
// DER, so two byte strings never name the same value and every typed reader
// sees well-formed content: a BOOLEAN of other than one octet (8.2.1), a NULL
// with content (8.8.2), an empty INTEGER / ENUMERATED or one with a redundant
// leading octet (8.3), an empty OID, a sub-identifier padded with a leading
// 0x80 octet or one cut short (8.19.2). fn names the call in the message.
func checkPrimitive(fn string, tag int, content []byte) error {
	switch tag {
	case tagBoolean:
		if len(content) != 1 {
			return fmt.Errorf("%s: BOOLEAN with %d content octets", fn, len(content))
		}
	case tagNull:
		if len(content) != 0 {
			return fmt.Errorf("%s: NULL with %d content octets", fn, len(content))
		}
	case tagInteger, tagEnumerated:
		if len(content) == 0 {
			return fmt.Errorf("%s: %s with no content octets", fn, typeName(classUniversal, tag))
		}
		if len(content) > 1 && ((content[0] == 0x00 && content[1]&0x80 == 0) || (content[0] == 0xff && content[1]&0x80 != 0)) {
			return fmt.Errorf("%s: %s with a redundant leading octet", fn, typeName(classUniversal, tag))
		}
	case tagOID:
		if len(content) == 0 {
			return fmt.Errorf("%s: OID with no content octets", fn)
		}
		start := true
		for _, c := range content {
			if start && c == 0x80 {
				return fmt.Errorf("%s: OID sub-identifier padded with a leading 0x80 octet", fn)
			}
			start = c&0x80 == 0
		}
		if !start {
			return fmt.Errorf("%s: truncated OID sub-identifier", fn)
		}
	}
	return nil
}

// ---- encode (DER) ----

// encodeTree serialises an element tree to DER definite lengths in two passes:
// measure computes every element's content length, then write emits into one
// buffer of the exact size, so each byte is copied once whatever the depth.
// SET children are emitted in ascending order of their encodings (X.690 11.6).
func encodeTree(e *elem) ([]byte, error) {
	enc := encoder{seen: map[*elem]measured{}}
	m, err := enc.measure(e)
	if err != nil {
		return nil, err
	}
	if m.total > limits.MaxAllocBytes {
		return nil, limits.Capf("asn1.encode: encoding exceeds the %d-byte limit", limits.MaxAllocBytes)
	}
	return enc.write(make([]byte, 0, m.total), e), nil
}

// measured is one element's content length and full encoded size.
type measured struct {
	content, total int
}

// encoder memoises measure per element: builders may share one elem between
// several parents, so a tree of n distinct elements is measured in O(n) even
// when its encoding repeats them.
type encoder struct {
	seen map[*elem]measured
}

// measure returns e's sizes; it rejects a size overflow.
func (enc *encoder) measure(e *elem) (measured, error) {
	m, ok := enc.seen[e]
	if !ok {
		if e.constructed {
			for _, ch := range e.children {
				cm, err := enc.measure(ch)
				if err != nil {
					return m, err
				}
				if m.content, ok = limits.AddInt(m.content, cm.total); !ok {
					return m, limits.Capf("asn1.encode: encoding size overflows")
				}
			}
		} else {
			m.content = len(e.content)
		}
		if m.total, ok = limits.AddInt(headerLen(e, m.content), m.content); !ok {
			return m, limits.Capf("asn1.encode: encoding size overflows")
		}
		enc.seen[e] = m
	}
	return m, nil
}

// headerLen is the size of e's identifier and length octets for content length n.
func headerLen(e *elem, n int) int {
	h := 1
	if e.tag >= 0x1f {
		h += len(base128(uint64(e.tag)))
	}
	return h + len(encodeLength(n))
}

// write appends e's encoding to out; measure must have run on e.
func (enc *encoder) write(out []byte, e *elem) []byte {
	id := e.class << 6
	if e.constructed {
		id |= 0x20
	}
	if e.tag < 0x1f {
		out = append(out, id|byte(e.tag))
	} else {
		out = append(out, id|0x1f)
		out = append(out, base128(uint64(e.tag))...)
	}
	out = append(out, encodeLength(enc.seen[e].content)...)
	if !e.constructed {
		return append(out, e.content...)
	}
	if e.class == classUniversal && e.tag == tagSet && len(e.children) > 1 {
		// DER orders a SET's elements by their encodings. Write them in place
		// and reorder only when they are out of order, so a nested SET's
		// content is not copied once per level it sits below.
		start := len(out)
		ends := make([]int, len(e.children))
		for i, ch := range e.children {
			out = enc.write(out, ch)
			ends[i] = len(out)
		}
		part := func(b []byte, i int) []byte {
			lo := start
			if i > 0 {
				lo = ends[i-1]
			}
			return b[lo-start : ends[i]-start]
		}
		region := out[start:]
		sorted := true
		for i := 1; i < len(ends) && sorted; i++ {
			sorted = bytes.Compare(part(region, i-1), part(region, i)) <= 0
		}
		if sorted {
			return out
		}
		src := append([]byte(nil), region...)
		order := make([]int, len(ends))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(a, b int) bool { return bytes.Compare(part(src, order[a]), part(src, order[b])) < 0 })
		w := region[:0]
		for _, i := range order {
			w = append(w, part(src, i)...)
		}
		return out
	}
	for _, ch := range e.children {
		out = enc.write(out, ch)
	}
	return out
}

// encodeLength renders a definite length in DER short or long form.
func encodeLength(n int) []byte {
	if n < 0x80 {
		return []byte{byte(n)}
	}
	var tmp []byte
	for n > 0 {
		tmp = append([]byte{byte(n & 0xff)}, tmp...)
		n >>= 8
	}
	return append([]byte{0x80 | byte(len(tmp))}, tmp...)
}

// ---- primitive content codecs ----

// encodeIntContent renders n as a minimal two's-complement big-endian integer,
// the DER INTEGER / ENUMERATED content.
func encodeIntContent(n int64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(n))
	i := 0
	for i < 7 {
		// A leading 0x00 is redundant while the next byte stays positive; a
		// leading 0xff is redundant while the next byte stays negative.
		if b[i] == 0x00 && b[i+1]&0x80 == 0 {
			i++
		} else if b[i] == 0xff && b[i+1]&0x80 != 0 {
			i++
		} else {
			break
		}
	}
	return append([]byte(nil), b[i:]...)
}

// decodeIntContent reads a two's-complement big-endian INTEGER / ENUMERATED that
// fits in int64. Empty content is malformed data (kind "asn1"); a wider value
// is well-formed, just not an int (misuse of asInt, read it with asBytes).
func decodeIntContent(b []byte) (int64, error) {
	if len(b) == 0 {
		return 0, dataerr.New("asn1", "empty integer content")
	}
	if len(b) > 8 {
		return 0, fmt.Errorf("integer does not fit in a 64-bit int")
	}
	var n int64
	if b[0]&0x80 != 0 {
		n = -1 // sign-extend a negative value
	}
	for _, c := range b {
		n = n<<8 | int64(c)
	}
	return n, nil
}

// base128 renders v as base-128 with continuation bits (all but the last octet
// have the high bit set) - the encoding of an OID sub-identifier and of a
// high-form tag number.
func base128(v uint64) []byte {
	if v == 0 {
		return []byte{0}
	}
	var tmp []byte
	for v > 0 {
		tmp = append(tmp, byte(v&0x7f))
		v >>= 7
	}
	out := make([]byte, len(tmp))
	for i := range tmp {
		out[i] = tmp[len(tmp)-1-i]
		if i < len(tmp)-1 {
			out[i] |= 0x80
		}
	}
	return out
}

// encodeOID renders a dotted OID string ("1.3.6.1.2.1") as its content octets.
func encodeOID(dotted string) ([]byte, error) {
	parts := strings.Split(dotted, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("OID %q needs at least two arcs", dotted)
	}
	arcs := make([]uint64, len(parts))
	for i, p := range parts {
		a, err := strconv.ParseUint(p, 10, 64)
		if err != nil || (len(p) > 1 && p[0] == '0') {
			return nil, fmt.Errorf("OID arc %q is not a non-negative integer without leading zeros", p)
		}
		if a > maxOIDArc {
			return nil, fmt.Errorf("OID arc %d exceeds the maximum sub-identifier", a)
		}
		arcs[i] = a
	}
	if arcs[0] > 2 {
		return nil, fmt.Errorf("OID first arc must be 0, 1, or 2 (got %d)", arcs[0])
	}
	if arcs[0] < 2 && arcs[1] >= 40 {
		return nil, fmt.Errorf("OID second arc must be < 40 when the first is 0 or 1 (got %d)", arcs[1])
	}
	out := base128(arcs[0]*40 + arcs[1])
	for _, a := range arcs[2:] {
		out = append(out, base128(a)...)
	}
	return out, nil
}

// decodeOID renders OID content octets back to a dotted string. Empty or
// truncated content is malformed data (kind "asn1"); an arc past maxOIDArc is
// well-formed but beyond what asOid renders.
func decodeOID(b []byte) (string, error) {
	if len(b) == 0 {
		return "", dataerr.New("asn1", "empty OID content")
	}
	var arcs []uint64
	i := 0
	for i < len(b) {
		var v uint64
		for {
			if i >= len(b) {
				return "", dataerr.New("asn1", "truncated OID sub-identifier")
			}
			c := b[i]
			i++
			// No arc past what encodeOID accepts decodes (the first
			// sub-identifier carries the first two arcs): checked before the
			// shift, so it cannot wrap, and after it.
			limit := uint64(maxOIDArc)
			if len(arcs) == 0 {
				limit += 80
			}
			if v > limit>>7 {
				return "", fmt.Errorf("OID sub-identifier too large")
			}
			v = v<<7 | uint64(c&0x7f)
			if v > limit {
				return "", fmt.Errorf("OID sub-identifier too large")
			}
			if c&0x80 == 0 {
				break
			}
		}
		arcs = append(arcs, v)
	}
	first := arcs[0]
	var a0, a1 uint64
	if first < 80 {
		a0, a1 = first/40, first%40
	} else {
		a0, a1 = 2, first-80
	}
	var sb strings.Builder
	sb.WriteString(strconv.FormatUint(a0, 10))
	sb.WriteByte('.')
	sb.WriteString(strconv.FormatUint(a1, 10))
	for _, a := range arcs[1:] {
		sb.WriteByte('.')
		sb.WriteString(strconv.FormatUint(a, 10))
	}
	return sb.String(), nil
}

// typeName gives an element a friendly type string: the universal type name, or
// the class ("application" / "context" / "private") for a non-universal tag.
func typeName(class, tag int) string {
	if class != classUniversal {
		switch class {
		case classApplication:
			return "application"
		case classContext:
			return "context"
		case classPrivate:
			return "private"
		}
	}
	switch tag {
	case tagBoolean:
		return "boolean"
	case tagInteger:
		return "integer"
	case tagBitString:
		return "bitString"
	case tagOctetString:
		return "octetString"
	case tagNull:
		return "null"
	case tagOID:
		return "oid"
	case tagEnumerated:
		return "enumerated"
	case tagUTF8String:
		return "utf8String"
	case tagSequence:
		return "sequence"
	case tagSet:
		return "set"
	case tagPrintableString:
		return "printableString"
	case tagIA5String:
		return "ia5String"
	case tagUTCTime:
		return "utcTime"
	case tagGeneralizedTime:
		return "generalizedTime"
	}
	return "universal"
}

// className maps a class string ("context" / "application" / "private" /
// "universal") to its numeric class, for the tagged / retag constructors.
func className(s string) (int, error) {
	switch s {
	case "universal":
		return classUniversal, nil
	case "application":
		return classApplication, nil
	case "context":
		return classContext, nil
	case "private":
		return classPrivate, nil
	}
	return 0, fmt.Errorf("unknown tag class %q (want \"universal\", \"application\", \"context\", or \"private\")", s)
}

// classString is the inverse of className.
func classString(class int) string {
	switch class {
	case classUniversal:
		return "universal"
	case classApplication:
		return "application"
	case classContext:
		return "context"
	case classPrivate:
		return "private"
	}
	return "universal"
}
