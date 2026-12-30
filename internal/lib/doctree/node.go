// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package doctree is the compact document tree behind the `json`, `toml` and
// `yaml` libraries' opaque `Value`. A decoded document is held as a tree of
// Nodes - a 40-byte struct per value - rather than as interpreter Values (48
// bytes each, so 96 bytes per map member before its strings, plus an index
// per map), so a document's in-memory size is a small multiple of its text.
//
// The tree is immutable once built: accessors read it, the write surface copies
// only the spine it edits, so every handle, its copies, and any sub-tree a `get`
// hands out share structure safely, across goroutines too. (A decoder that has
// to grow containers out of order uses a Builder on containers it alone holds,
// then seals the result.)
//
// The package also carries everything the three libraries share above the
// tree: JSON Pointer addressing, the non-mutating write verbs, the read
// accessors, and their registration (Lib). Each library keeps only its own
// decoder and encoder.
package doctree

import (
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// Kind is a node's type.
type Kind uint8

const (
	KindNull Kind = iota
	KindBool
	KindInt
	KindFloat
	KindString
	// KindBytes is binary data (a YAML `!!binary` scalar); the bytes are held
	// in the node's string.
	KindBytes
	// KindDatetime is a date-time kept as its verbatim text plus a
	// library-defined form tag (TOML's four forms; YAML's one timestamp).
	KindDatetime
	KindList
	KindMap
	// KindBigInt is an integer outside int64, kept as its exact decimal digits
	// (an optional '-' then no leading zero) in the node's string. typeOf
	// reports it as "int"; asInt refuses it and asDecimal reads it exactly.
	KindBigInt
)

// Node is one document value. Scalars keep their payload inline: num holds a
// bool (0 / 1), an int64, a float64's bits, or a datetime's form tag; str holds
// a string, the bytes of a bytes value, a datetime's text, or a float's
// source text (FloatText). A list or map
// points at its container, so copying a Node (into a sub-tree handle, or a
// rebuilt spine) never copies its children.
type Node struct {
	k   Kind
	num uint64
	str string
	c   *container
}

// container holds a list's elements, or a map's members in document order:
// keys[i] names elems[i]. order is set for a map with more than
// indexThreshold members: the member indices sorted by key, so a key lookup is
// a binary search (4 bytes per member) rather than a linear scan. height is
// the container's nesting depth (1 + its deepest child container's), kept so a
// depth check is O(1) even on a tree whose subtrees are shared many times.
// Containers are never mutated once their node is handed out (see Builder);
// the one exception is growth past the end, described at tail.
type container struct {
	elems []Node
	keys  []string
	// ikeys, when set, is parallel to keys: true where the member's key is an
	// integer (kept as its decimal text in keys). Only the cbor and msgpack
	// decoders and their setIntKey allocate it; nil means every key is a
	// string, so json / toml / yaml trees never carry one.
	ikeys  []bool
	order  []uint32
	height uint32
	// size is the node count of the expanded tree (this container, every
	// descendant container and scalar, a shared subtree counted at each
	// place it appears), saturating at sizeSaturate. Kept so a write that
	// shares subtrees can't build a value whose encode or comparison is
	// exponential (CheckSize).
	size uint64
	// tail is 1 when this list may append into the spare capacity of its
	// elems backing array instead of copying it (listAppend). Only a list
	// whose backing the append path allocated starts with it set, and the
	// first append to claim it (an atomic swap to 0) hands it to the longer
	// list it returns. Every other holder of the backing sees only its own
	// elems[:len], so writing past the end of it changes nothing they can
	// read, and a chain of appends costs amortised O(1) each.
	tail uint32
}

// newContainer builds a container over its slices, computing its height and
// expanded size.
func newContainer(elems []Node, keys []string, order []uint32) *container {
	h, n := measure(elems)
	return &container{elems: elems, keys: keys, order: order, height: h, size: n}
}

// measure is the height and expanded size of a container holding elems.
func measure(elems []Node) (uint32, uint64) {
	var h uint32
	n := uint64(1)
	for _, e := range elems {
		if e.c != nil && e.c.height > h {
			h = e.c.height
		}
		n = addSize(n, e.size())
	}
	return h + 1, n
}

// reach is how far a child raises its container's height: 1 for a scalar,
// 1 + its own height for a container.
func reach(e Node) uint32 {
	if e.c == nil {
		return 1
	}
	return e.c.height + 1
}

// measureReplace is the height and expanded size of c with old replaced by nw
// (or, with no nw, removed; with no old, added), derived from c's own instead
// of re-reading every element: a write to one member of a wide container
// would otherwise touch all of its children. It falls back to a full measure
// of elems, the new container's element slice, only when the old element was
// the one setting the height and the new one is lower, or the size saturated.
func measureReplace(c *container, elems []Node, old, nw *Node) (uint32, uint64) {
	if c.size >= sizeSaturate {
		return measure(elems)
	}
	size := c.size
	h := c.height
	if old != nil {
		size -= old.size()
		if reach(*old) >= h && (nw == nil || reach(*nw) < h) {
			return measure(elems)
		}
	}
	if nw != nil {
		size = addSize(size, nw.size())
		if r := reach(*nw); r > h {
			h = r
		}
	}
	return h, size
}

// sizeSaturate is where an expanded size stops counting: far above any limit
// it is compared with, and far below overflow.
const sizeSaturate = 1 << 62

// addSize adds expanded sizes, saturating at sizeSaturate.
func addSize(a, b uint64) uint64 {
	if a >= sizeSaturate || b >= sizeSaturate-a {
		return sizeSaturate
	}
	return a + b
}

// ExpandedSize is n's node count with every shared subtree counted at each
// place it appears (1 for a scalar), saturating far above any limit: what a
// decode of the same document would have materialised.
func (n Node) ExpandedSize() uint64 { return n.size() }

// size is n's expanded node count: 1 for a scalar.
func (n Node) size() uint64 {
	if n.c == nil {
		return 1
	}
	return n.c.size
}

// indexThreshold is the member count above which a map carries a sorted
// lookup index; below it a linear scan is as fast and costs nothing.
const indexThreshold = 8

// Null returns the null node.
func Null() Node { return Node{k: KindNull} }

// Bool returns a bool node.
func Bool(b bool) Node {
	if b {
		return Node{k: KindBool, num: 1}
	}
	return Node{k: KindBool}
}

// Int returns an int node.
func Int(n int64) Node { return Node{k: KindInt, num: uint64(n)} }

// Float returns a float node.
func Float(f float64) Node { return Node{k: KindFloat, num: math.Float64bits(f)} }

// FloatText returns a float node that keeps the text it was read from, so the
// json encoder can write it back digit for digit (`5.40`) and asDecimal reads
// every digit. The text does not take part in Equal. The caller has checked
// that it is a number in its format's grammar and that f is its value.
func FloatText(f float64, text string) Node {
	return Node{k: KindFloat, num: math.Float64bits(f), str: text}
}

// BigInt returns an integer node from its decimal digits (an optional sign,
// then ASCII digits; the caller has checked the grammar). The digits are kept
// normalised (no '+', no leading zero), so two big ints compare by string; a
// value that fits int64 becomes an Int node.
func BigInt(digits string) Node {
	neg := strings.HasPrefix(digits, "-")
	body := strings.TrimLeft(strings.TrimLeft(digits, "+-"), "0")
	if len(body) <= 19 {
		if i, err := strconv.ParseInt(digits, 10, 64); err == nil {
			return Int(i)
		}
	}
	if neg {
		body = "-" + body
	}
	return Node{k: KindBigInt, str: body}
}

// maxFloatDigits is the digit count of the largest finite float64
// (1.8e308): an integer with more digits has no float value.
const maxFloatDigits = 309

// ShortNumber is a number's text as an error message shows it: whole up to
// 40 characters, else its first 40 and the digit count, so a hostile
// million-digit number does not become a megabyte message.
func ShortNumber(s string) string {
	if len(s) <= 40 {
		return s
	}
	digits := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			digits++
		}
	}
	return s[:40] + "... (" + strconv.Itoa(digits) + " digits)"
}

// String returns a string node.
func String(s string) Node { return Node{k: KindString, str: s} }

// Bytes returns a bytes node holding a copy of b.
func Bytes(b []byte) Node { return Node{k: KindBytes, str: string(b)} }

// Datetime returns a datetime node: the verbatim text plus the owning
// library's form tag.
func Datetime(text string, form uint8) Node {
	return Node{k: KindDatetime, num: uint64(form), str: text}
}

// List builds a list over elems (taken by reference: the caller must not
// modify the slice afterwards).
func List(elems []Node) Node {
	return Node{k: KindList, c: newContainer(elems, nil, nil)}
}

// Map builds a map over parallel keys / elems (taken by reference), indexing
// it when it is large. The keys must be distinct.
func Map(keys []string, elems []Node) Node {
	return Node{k: KindMap, c: newContainer(elems, keys, buildOrder(keys))}
}

// MapIntKeys builds a map like Map whose members' key kinds are given by
// intKey (parallel to keys, true for an integer key held as its decimal text;
// nil when every key is a string). The keys must be distinct as text: a map
// cannot hold both the integer 1 and the string "1".
func MapIntKeys(keys []string, intKey []bool, elems []Node) Node {
	c := newContainer(elems, keys, buildOrder(keys))
	for _, ik := range intKey {
		if ik {
			c.ikeys = intKey
			break
		}
	}
	return Node{k: KindMap, c: c}
}

// IntKey reports whether a map's i-th key is an integer (its text is the
// decimal digits).
func (n Node) IntKey(i int) bool { return n.c.ikeys != nil && n.c.ikeys[i] }

// buildOrder returns the sorted-by-key index for a large key set, or nil.
func buildOrder(keys []string) []uint32 {
	if len(keys) <= indexThreshold {
		return nil
	}
	order := make([]uint32, len(keys))
	for i := range order {
		order[i] = uint32(i)
	}
	sort.Slice(order, func(a, b int) bool { return keys[order[a]] < keys[order[b]] })
	return order
}

// Kind returns the node's type.
func (n Node) Kind() Kind { return n.k }

// BoolVal is a bool node's value.
func (n Node) BoolVal() bool { return n.num != 0 }

// IntVal is an int node's value.
func (n Node) IntVal() int64 { return int64(n.num) }

// FloatVal is a float node's value.
func (n Node) FloatVal() float64 { return math.Float64frombits(n.num) }

// Str is a string node's value, a bytes node's bytes, a datetime's text, or a
// float's source text ("" when it has none).
func (n Node) Str() string { return n.str }

// Form is a datetime node's form tag.
func (n Node) Form() uint8 { return uint8(n.num) }

// IsContainer reports whether n is a list or a map.
func (n Node) IsContainer() bool { return n.k == KindList || n.k == KindMap }

// Len is a container's element / member count (0 for a scalar).
func (n Node) Len() int {
	if n.c == nil {
		return 0
	}
	return len(n.c.elems)
}

// Elem is a container's i-th element (a map's i-th member value, in document
// order).
func (n Node) Elem(i int) Node { return n.c.elems[i] }

// Key is a map's i-th key, in document order.
func (n Node) Key(i int) string { return n.c.keys[i] }

// Elems is a container's element slice. It is shared with the tree: callers
// must not modify it.
func (n Node) Elems() []Node {
	if n.c == nil {
		return nil
	}
	return n.c.elems
}

// Keys is a map's key slice, in document order. It is shared with the tree:
// callers must not modify it.
func (n Node) Keys() []string {
	if n.c == nil {
		return nil
	}
	return n.c.keys
}

// Find returns the position of key in a map node, or -1.
func (n Node) Find(key string) int {
	c := n.c
	if c == nil {
		return -1
	}
	if c.order == nil {
		for i, k := range c.keys {
			if k == key {
				return i
			}
		}
		return -1
	}
	j := sort.Search(len(c.order), func(i int) bool { return c.keys[c.order[i]] >= key })
	if j < len(c.order) && c.keys[c.order[j]] == key {
		return int(c.order[j])
	}
	return -1
}

// TypeName is the node's type in Jennifer's vocabulary (list / map, as
// convert.typeOf reports them, never "array" / "object" / "table").
func (n Node) TypeName() string {
	switch n.k {
	case KindNull:
		return "null"
	case KindBool:
		return "bool"
	case KindInt, KindBigInt:
		return "int"
	case KindFloat:
		return "float"
	case KindString:
		return "string"
	case KindBytes:
		return "bytes"
	case KindDatetime:
		return "datetime"
	case KindList:
		return "list"
	case KindMap:
		return "map"
	}
	return "unknown"
}

// Equal reports whether two nodes hold the same value, with the language's
// `==` rules: numbers compare exactly across int / float (1 == 1.0), and map
// member order does not matter.
func (n Node) Equal(o Node) bool {
	if (n.k == KindInt || n.k == KindFloat) && (o.k == KindInt || o.k == KindFloat) {
		return n.ScalarValue().Equal(o.ScalarValue())
	}
	if n.k == KindBigInt || o.k == KindBigInt {
		return bigIntEqual(n, o)
	}
	if n.k != o.k {
		return false
	}
	switch n.k {
	case KindNull:
		return true
	case KindBool:
		return n.num == o.num
	case KindString, KindBytes:
		return n.str == o.str
	case KindDatetime:
		return n.str == o.str && n.num == o.num
	case KindList:
		if n.c == o.c {
			return true
		}
		if n.Len() != o.Len() {
			return false
		}
		for i := range n.c.elems {
			if !n.c.elems[i].Equal(o.c.elems[i]) {
				return false
			}
		}
		return true
	case KindMap:
		if n.c == o.c {
			return true
		}
		if n.Len() != o.Len() {
			return false
		}
		for i, k := range n.c.keys {
			j := o.Find(k)
			if j < 0 || n.IntKey(i) != o.IntKey(j) || !n.c.elems[i].Equal(o.c.elems[j]) {
				return false
			}
		}
		return true
	}
	return false
}

// hashInto adds n to h, in step with Equal.
func (n Node) hashInto(h *runtime.Hasher) {
	switch n.k {
	case KindInt:
		runtime.HashInto(h, runtime.IntVal(n.IntVal()))
		return
	case KindFloat:
		if f := n.FloatVal(); f > -(1<<63) && f < 1<<63 {
			runtime.HashInto(h, runtime.FloatVal(f))
			return
		}
		// A float this large can equal a big int; the two hash alike.
		h.Word(uint64(KindBigInt))
		return
	}
	h.Word(uint64(n.k))
	switch n.k {
	case KindBool:
		h.Word(n.num)
	case KindString, KindBytes:
		h.Str(n.str)
	case KindDatetime:
		h.Word(n.num)
		h.Str(n.str)
	case KindList:
		h.Word(uint64(n.Len()))
		for i := range n.Len() {
			n.Elem(i).hashInto(h)
		}
	case KindMap:
		h.Word(uint64(n.Len()))
		var sum uint64
		for i := range n.Len() {
			sub := *h
			sub.Str(n.Key(i))
			n.Elem(i).hashInto(&sub)
			sum += sub.Sum()
		}
		h.Word(sum)
	}
}

// bigIntEqual is Equal where at least one side is a big int. Its digits are
// never parsed past maxFloatDigits (big.Int.SetString is quadratic): two big
// ints compare their normalised strings, a big int never equals an int (it
// lies outside int64), and against a float it is parsed only when a float
// can hold its magnitude.
func bigIntEqual(n, o Node) bool {
	if n.k != KindBigInt {
		n, o = o, n
	}
	switch o.k {
	case KindBigInt:
		return n.str == o.str
	case KindFloat:
		f := o.FloatVal()
		if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
			return false
		}
		b := n.bigIntSmall()
		if b == nil {
			return false
		}
		fi, _ := new(big.Float).SetFloat64(f).Int(nil)
		return fi.Cmp(b) == 0
	}
	return false
}

// bigIntSmall is a big int node's value when it has at most maxFloatDigits
// digits (cheap to parse), else nil.
func (n Node) bigIntSmall() *big.Int {
	if len(strings.TrimPrefix(n.str, "-")) > maxFloatDigits {
		return nil
	}
	b, ok := new(big.Int).SetString(n.str, 10)
	if !ok {
		return nil
	}
	return b
}

// ScalarValue renders a scalar node as the interpreter Value an `as*`
// accessor returns. Containers and datetimes have no plain scalar form
// (callers check the kind); they render as null. A string is copied out: a
// decoded string may be a slice of the whole input text, which a short value
// kept by the program must not hold alive.
func (n Node) ScalarValue() runtime.Value {
	switch n.k {
	case KindBool:
		return runtime.BoolVal(n.BoolVal())
	case KindInt:
		return runtime.IntVal(n.IntVal())
	case KindFloat:
		return runtime.FloatVal(n.FloatVal())
	case KindString:
		return runtime.StringVal(strings.Clone(n.str))
	case KindBytes:
		return runtime.BytesVal([]byte(n.str))
	}
	return runtime.Null()
}

// Height is n's container nesting depth: 0 for a scalar, 1 for a container of
// scalars, and so on.
func (n Node) Height() int {
	if n.c == nil {
		return 0
	}
	return int(n.c.height)
}

// ExceedsDepth reports whether n's container nesting is deeper than budget
// levels. O(1): containers carry their height.
func (n Node) ExceedsDepth(budget int) bool {
	return n.Height() > budget
}
