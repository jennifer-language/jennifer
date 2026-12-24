// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package cborlib

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strconv"
	stdtime "time"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/lib/doctree"
)

type node = doctree.Node

// Datetime node forms: tag 0 keeps its RFC 3339 text; tag 1 keeps its epoch
// seconds as decimal text, integer or float, so encode writes back the same
// item.
const (
	formRFC3339    = 0
	formEpochInt   = 1
	formEpochFloat = 2
)

// codecError is a decode failure: malformed input at a byte offset, or a
// reached cap (limit), which the library raises as a plain Error{kind:
// "limit"}.
type codecError struct {
	msg    string
	offset int
	limit  bool
}

func (e *codecError) Error() string { return e.msg }

// Major types.
const (
	majUint   = 0
	majNeg    = 1
	majBytes  = 2
	majText   = 3
	majArray  = 4
	majMap    = 5
	majTag    = 6
	majSimple = 7
)

var majorNames = [8]string{"unsigned integer", "negative integer", "byte string", "text string", "array", "map", "tag", "simple value or float"}

// decoder reads one CBOR data item from b.
type decoder struct {
	b        []byte
	pos      int
	depth    int
	nodes    int
	maxDepth int
	maxNodes int
	reserve  int // slots left to preallocate; see room
}

// head is one initial byte plus its argument. indef is set for additional
// information 31 (an indefinite length, or the break code in major type 7).
type head struct {
	major byte
	ai    byte
	arg   uint64
	indef bool
	at    int // offset of the initial byte
}

func (d *decoder) errAt(at int, format string, a ...any) *codecError {
	return &codecError{msg: fmt.Sprintf(format, a...) + " at offset " + strconv.Itoa(at), offset: at}
}

func (d *decoder) capAt(at int, format string, a ...any) *codecError {
	e := d.errAt(at, format, a...)
	e.limit = true
	return e
}

// decodeAll decodes b as exactly one data item.
func decodeAll(b []byte, caps doctree.DecodeCaps) (node, *codecError) {
	d := &decoder{b: b, maxDepth: caps.Depth, maxNodes: caps.Nodes, reserve: len(b)}
	if len(b) == 0 {
		return node{}, d.errAt(0, "empty input")
	}
	n, err := d.item()
	if err != nil {
		return node{}, err
	}
	if d.pos != len(b) {
		return node{}, d.errAt(d.pos, "%d trailing bytes after the data item", len(b)-d.pos)
	}
	return n, nil
}

// readHead reads an initial byte and its argument.
func (d *decoder) readHead() (head, *codecError) {
	h := head{at: d.pos}
	if d.pos >= len(d.b) {
		return h, d.errAt(d.pos, "unexpected end of input")
	}
	ib := d.b[d.pos]
	d.pos++
	h.major, h.ai = ib>>5, ib&0x1f
	switch {
	case h.ai < 24:
		h.arg = uint64(h.ai)
	case h.ai <= 27:
		size := 1 << (h.ai - 24)
		if len(d.b)-d.pos < size {
			return h, d.errAt(h.at, "unexpected end of input in a %d-byte argument", size)
		}
		var v uint64
		for _, c := range d.b[d.pos : d.pos+size] {
			v = v<<8 | uint64(c)
		}
		d.pos += size
		h.arg = v
	case h.ai <= 30:
		return h, d.errAt(h.at, "reserved additional information %d", h.ai)
	default:
		switch h.major {
		case majUint, majNeg, majTag:
			return h, d.errAt(h.at, "additional information 31 (indefinite length) is not valid for major type %d (%s)", h.major, majorNames[h.major])
		}
		h.indef = true
	}
	return h, nil
}

// enter counts one node and checks the node budget.
func (d *decoder) count(at int) *codecError {
	d.nodes++
	if d.nodes > d.maxNodes {
		return d.capAt(at, "document exceeds the %d-node limit", d.maxNodes)
	}
	return nil
}

// item decodes one data item.
func (d *decoder) item() (node, *codecError) {
	h, err := d.readHead()
	if err != nil {
		return node{}, err
	}
	if h.major == majSimple && h.indef {
		return node{}, d.errAt(h.at, "unexpected break code")
	}
	if err := d.count(h.at); err != nil {
		return node{}, err
	}
	switch h.major {
	case majUint, majNeg:
		i, err := d.intOf(h)
		if err != nil {
			return node{}, err
		}
		return doctree.Int(i), nil
	case majBytes:
		b, err := d.stringBody(h)
		if err != nil {
			return node{}, err
		}
		return doctree.Bytes(b), nil
	case majText:
		b, err := d.stringBody(h)
		if err != nil {
			return node{}, err
		}
		return doctree.String(string(b)), nil
	case majArray:
		return d.array(h)
	case majMap:
		return d.mapItem(h)
	case majTag:
		return d.tagged(h)
	}
	return d.simple(h)
}

// intOf is a major type 0 / 1 head's integer; one outside int64 is an error.
func (d *decoder) intOf(h head) (int64, *codecError) {
	if h.arg > math.MaxInt64 {
		if h.major == majUint {
			return 0, d.errAt(h.at, "integer %d does not fit int64", h.arg)
		}
		return 0, d.errAt(h.at, "integer -1-%d does not fit int64", h.arg)
	}
	if h.major == majUint {
		return int64(h.arg), nil
	}
	return -1 - int64(h.arg), nil
}

// need checks that n more bytes (or items of at least one byte each) can
// follow, before anything is allocated for them.
func (d *decoder) need(h head, n uint64, what string) *codecError {
	if n > uint64(len(d.b)-d.pos) {
		return d.errAt(h.at, "%s declares %d %s but only %d bytes remain", majorNames[h.major], n, what, len(d.b)-d.pos)
	}
	return nil
}

// stringBody reads a byte or text string's content, joining the chunks of an
// indefinite-length one. Text (each chunk, as RFC 8949 requires) must be valid
// UTF-8.
func (d *decoder) stringBody(h head) ([]byte, *codecError) {
	if !h.indef {
		return d.chunk(h)
	}
	var out []byte
	for {
		c, err := d.readHead()
		if err != nil {
			return nil, err
		}
		if c.major == majSimple && c.indef {
			if out == nil {
				out = []byte{}
			}
			return out, nil
		}
		if c.major != h.major || c.indef {
			return nil, d.errAt(c.at, "an indefinite-length %s chunk must be a definite-length %s", majorNames[h.major], majorNames[h.major])
		}
		b, err := d.chunk(c)
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
	}
}

// chunk reads a definite-length string's content.
func (d *decoder) chunk(h head) ([]byte, *codecError) {
	if err := d.need(h, h.arg, "bytes"); err != nil {
		return nil, err
	}
	b := d.b[d.pos : d.pos+int(h.arg)]
	d.pos += int(h.arg)
	if h.major == majText && !utf8.Valid(b) {
		return nil, d.errAt(h.at, "text string is not valid UTF-8")
	}
	return b, nil
}

// room is the capacity to preallocate for a container declaring n items or
// members. Each one takes at least one input byte, so the declared counts of
// a valid document add up to less than its length: every container shares one
// budget of len(input) slots. Nested headers that each claim the rest of the
// input pass the per-level checks, but only the first gets its reservation;
// the others grow as their items are read.
func (d *decoder) room(n uint64) int {
	if n > uint64(d.reserve) {
		n = uint64(d.reserve)
	}
	d.reserve -= int(n)
	return int(n)
}

// push enters a container, checking the nesting cap.
func (d *decoder) push(at int) *codecError {
	if d.depth >= d.maxDepth {
		return d.capAt(at, "document nests deeper than the %d-level limit", d.maxDepth)
	}
	d.depth++
	return nil
}

// isBreak consumes a break code if one is next.
func (d *decoder) isBreak() bool {
	if d.pos < len(d.b) && d.b[d.pos] == 0xff {
		d.pos++
		return true
	}
	return false
}

func (d *decoder) array(h head) (node, *codecError) {
	if err := d.push(h.at); err != nil {
		return node{}, err
	}
	defer func() { d.depth-- }()
	if h.indef {
		elems := []node{}
		for !d.isBreak() {
			e, err := d.item()
			if err != nil {
				return node{}, err
			}
			elems = append(elems, e)
		}
		return doctree.List(elems), nil
	}
	if err := d.need(h, h.arg, "items"); err != nil {
		return node{}, err
	}
	if h.arg > uint64(d.maxNodes-d.nodes) {
		return node{}, d.capAt(h.at, "document exceeds the %d-node limit", d.maxNodes)
	}
	elems := make([]node, 0, d.room(h.arg))
	for i := uint64(0); i < h.arg; i++ {
		e, err := d.item()
		if err != nil {
			return node{}, err
		}
		elems = append(elems, e)
	}
	return doctree.List(elems), nil
}

// keySet detects duplicate map keys: a scan of a small map, a set past
// smallMap members.
type keySet struct {
	keys  []string
	ikeys []bool
	idx   map[string]int
}

const smallMap = 16

// add records key; it returns the position of an earlier member with the
// same text, or -1.
func (s *keySet) add(key string, intKey bool) int {
	if s.idx == nil {
		for i, k := range s.keys {
			if k == key {
				return i
			}
		}
		if len(s.keys) >= smallMap {
			s.idx = make(map[string]int, 2*len(s.keys))
			for i, k := range s.keys {
				s.idx[k] = i
			}
		}
	} else if i, ok := s.idx[key]; ok {
		return i
	}
	if s.idx != nil {
		s.idx[key] = len(s.keys)
	}
	s.keys = append(s.keys, key)
	s.ikeys = append(s.ikeys, intKey)
	return -1
}

func (d *decoder) mapItem(h head) (node, *codecError) {
	if err := d.push(h.at); err != nil {
		return node{}, err
	}
	defer func() { d.depth-- }()
	var ks keySet
	var elems []node
	if h.indef {
		elems = []node{}
	} else {
		// Each member is at least two bytes.
		if h.arg > uint64(len(d.b)-d.pos)/2 {
			return node{}, d.errAt(h.at, "map declares %d members but only %d bytes remain", h.arg, len(d.b)-d.pos)
		}
		if h.arg > uint64(d.maxNodes-d.nodes) {
			return node{}, d.capAt(h.at, "document exceeds the %d-node limit", d.maxNodes)
		}
		n := d.room(h.arg)
		elems = make([]node, 0, n)
		ks.keys = make([]string, 0, n)
		ks.ikeys = make([]bool, 0, n)
	}
	for i := uint64(0); h.indef || i < h.arg; i++ {
		if h.indef && d.isBreak() {
			break
		}
		at := d.pos
		key, intKey, err := d.key()
		if err != nil {
			return node{}, err
		}
		if j := ks.add(key, intKey); j >= 0 {
			if ks.ikeys[j] == intKey {
				return node{}, d.errAt(at, "duplicate map key %s", keyText(key, intKey))
			}
			return node{}, d.errAt(at, "map holds both the integer key %s and the string key %q", key, key)
		}
		if h.indef && d.pos < len(d.b) && d.b[d.pos] == 0xff {
			return node{}, d.errAt(d.pos, "indefinite-length map ends after a key with no value")
		}
		v, err := d.item()
		if err != nil {
			return node{}, err
		}
		elems = append(elems, v)
	}
	return doctree.MapIntKeys(ks.keys, ks.ikeys, elems), nil
}

func keyText(key string, intKey bool) string {
	if intKey {
		return key
	}
	return strconv.Quote(key)
}

// key reads a map key: a text string or an integer within int64.
func (d *decoder) key() (string, bool, *codecError) {
	h, err := d.readHead()
	if err != nil {
		return "", false, err
	}
	switch h.major {
	case majText:
		b, err := d.stringBody(h)
		if err != nil {
			return "", false, err
		}
		return string(b), false, nil
	case majUint, majNeg:
		i, err := d.intOf(h)
		if err != nil {
			return "", false, err
		}
		return strconv.FormatInt(i, 10), true, nil
	}
	if h.major == majSimple && h.indef {
		return "", false, d.errAt(h.at, "unexpected break code")
	}
	return "", false, d.errAt(h.at, "map key is a %s; only text strings and integers are supported", majorNames[h.major])
}

// tagged decodes a tag: 0 and 1 become a datetime, 2 / 3 (bignums) an int
// when they fit int64, and the self-describe tag 55799 at the start of the
// input is dropped. Any other tag is an error.
func (d *decoder) tagged(h head) (node, *codecError) {
	switch h.arg {
	case 55799:
		if h.at != 0 {
			return node{}, d.errAt(h.at, "tag 55799 (self-describe) is only allowed at the start of the input")
		}
		return d.item()
	case 0:
		c, err := d.readHead()
		if err != nil {
			return node{}, err
		}
		if c.major != majText {
			return node{}, d.errAt(c.at, "tag 0 (date/time text) must enclose a text string, got a %s", majorNames[c.major])
		}
		b, err := d.stringBody(c)
		if err != nil {
			return node{}, err
		}
		if _, perr := stdtime.Parse(stdtime.RFC3339Nano, string(b)); perr != nil {
			return node{}, d.errAt(c.at, "tag 0: %q is not an RFC 3339 date/time", string(b))
		}
		return doctree.Datetime(string(b), formRFC3339), nil
	case 1:
		c, err := d.readHead()
		if err != nil {
			return node{}, err
		}
		switch {
		case c.major == majUint || c.major == majNeg:
			i, err := d.intOf(c)
			if err != nil {
				return node{}, err
			}
			return doctree.Datetime(strconv.FormatInt(i, 10), formEpochInt), nil
		case c.major == majSimple && c.ai >= 25 && c.ai <= 27:
			f := floatOf(c)
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return node{}, d.errAt(c.at, "tag 1 (epoch date/time) encloses a non-finite float")
			}
			return doctree.Datetime(strconv.FormatFloat(f, 'g', -1, 64), formEpochFloat), nil
		}
		return node{}, d.errAt(c.at, "tag 1 (epoch date/time) must enclose an integer or a float, got a %s", majorNames[c.major])
	case 2, 3:
		c, err := d.readHead()
		if err != nil {
			return node{}, err
		}
		if c.major != majBytes {
			return node{}, d.errAt(c.at, "tag %d (bignum) must enclose a byte string, got a %s", h.arg, majorNames[c.major])
		}
		b, err := d.stringBody(c)
		if err != nil {
			return node{}, err
		}
		b = bytes.TrimLeft(b, "\x00")
		var u uint64
		if len(b) <= 8 {
			for _, x := range b {
				u = u<<8 | uint64(x)
			}
		}
		if len(b) > 8 || u > math.MaxInt64 {
			return node{}, d.errAt(h.at, "tag %d bignum does not fit int64", h.arg)
		}
		if h.arg == 2 {
			return doctree.Int(int64(u)), nil
		}
		return doctree.Int(-1 - int64(u)), nil
	}
	return node{}, d.errAt(h.at, "unsupported tag %s", strconv.FormatUint(h.arg, 10))
}

// simple decodes major type 7: false / true / null and the floats.
func (d *decoder) simple(h head) (node, *codecError) {
	switch h.ai {
	case 20:
		return doctree.Bool(false), nil
	case 21:
		return doctree.Bool(true), nil
	case 22:
		return doctree.Null(), nil
	case 23:
		return node{}, d.errAt(h.at, "undefined is not supported")
	case 24:
		if h.arg < 32 {
			return node{}, d.errAt(h.at, "simple value %d in a one-byte argument is not well-formed", h.arg)
		}
		return node{}, d.errAt(h.at, "unsupported simple value %d", h.arg)
	case 25, 26, 27:
		return doctree.Float(floatOf(h)), nil
	}
	return node{}, d.errAt(h.at, "unsupported simple value %d", h.ai)
}

// floatOf is a half / single / double float head's value.
func floatOf(h head) float64 {
	switch h.ai {
	case 25:
		return halfToFloat(uint16(h.arg))
	case 26:
		return float64(math.Float32frombits(uint32(h.arg)))
	}
	return math.Float64frombits(h.arg)
}

func halfToFloat(h uint16) float64 {
	exp := int(h>>10) & 0x1f
	mant := float64(h & 0x3ff)
	var v float64
	switch exp {
	case 0:
		v = math.Ldexp(mant, -24)
	case 31:
		if mant == 0 {
			v = math.Inf(1)
		} else {
			v = math.NaN()
		}
	default:
		v = math.Ldexp(mant+1024, exp-25)
	}
	if h&0x8000 != 0 {
		return -v
	}
	return v
}

// floatToHalf returns f as a half float when that holds it exactly. Every NaN
// becomes the canonical 0x7e00.
func floatToHalf(f float64) (uint16, bool) {
	switch {
	case math.IsNaN(f):
		return 0x7e00, true
	case math.IsInf(f, 1):
		return 0x7c00, true
	case math.IsInf(f, -1):
		return 0xfc00, true
	}
	f32 := float32(f)
	if float64(f32) != f {
		return 0, false
	}
	bits := math.Float32bits(f32)
	sign := uint16(bits>>16) & 0x8000
	exp := int(bits>>23&0xff) - 127
	mant := bits & 0x7fffff
	switch {
	case bits&0x7fffffff == 0:
		return sign, true
	case exp >= -14 && exp <= 15:
		if mant&0x1fff != 0 {
			return 0, false
		}
		return sign | uint16(exp+15)<<10 | uint16(mant>>13), true
	case exp >= -24 && exp < -14:
		full := mant | 1<<23
		shift := uint(-exp - 1)
		if full&(1<<shift-1) != 0 {
			return 0, false
		}
		return sign | uint16(full>>shift), true
	}
	return 0, false
}

// ----- encode --------------------------------------------------------------

// encoder writes RFC 8949 core deterministic encoding (section 4.2.1):
// shortest heads and floats, definite lengths, map keys sorted by their
// encoded bytes.
type encoder struct {
	buf []byte
}

func (e *encoder) head(major byte, arg uint64) {
	m := major << 5
	switch {
	case arg < 24:
		e.buf = append(e.buf, m|byte(arg))
	case arg <= math.MaxUint8:
		e.buf = append(e.buf, m|24, byte(arg))
	case arg <= math.MaxUint16:
		e.buf = append(e.buf, m|25)
		e.buf = binary.BigEndian.AppendUint16(e.buf, uint16(arg))
	case arg <= math.MaxUint32:
		e.buf = append(e.buf, m|26)
		e.buf = binary.BigEndian.AppendUint32(e.buf, uint32(arg))
	default:
		e.buf = append(e.buf, m|27)
		e.buf = binary.BigEndian.AppendUint64(e.buf, arg)
	}
}

func (e *encoder) int(i int64) {
	if i >= 0 {
		e.head(majUint, uint64(i))
	} else {
		e.head(majNeg, uint64(^i))
	}
}

func (e *encoder) float(f float64) {
	if h, ok := floatToHalf(f); ok {
		e.buf = append(e.buf, 0xf9)
		e.buf = binary.BigEndian.AppendUint16(e.buf, h)
		return
	}
	if f32 := float32(f); float64(f32) == f {
		e.buf = append(e.buf, 0xfa)
		e.buf = binary.BigEndian.AppendUint32(e.buf, math.Float32bits(f32))
		return
	}
	e.buf = append(e.buf, 0xfb)
	e.buf = binary.BigEndian.AppendUint64(e.buf, math.Float64bits(f))
}

func (e *encoder) text(s string) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("string is not valid UTF-8 (write binary data as bytes)")
	}
	e.head(majText, uint64(len(s)))
	e.buf = append(e.buf, s...)
	return nil
}

// node writes n. Recursion is bounded by the tree's nesting cap.
func (e *encoder) node(n node) error {
	switch n.Kind() {
	case doctree.KindNull:
		e.buf = append(e.buf, 0xf6)
	case doctree.KindBool:
		if n.BoolVal() {
			e.buf = append(e.buf, 0xf5)
		} else {
			e.buf = append(e.buf, 0xf4)
		}
	case doctree.KindInt:
		e.int(n.IntVal())
	case doctree.KindFloat:
		e.float(n.FloatVal())
	case doctree.KindString:
		return e.text(n.Str())
	case doctree.KindBytes:
		e.head(majBytes, uint64(len(n.Str())))
		e.buf = append(e.buf, n.Str()...)
	case doctree.KindDatetime:
		return e.datetime(n)
	case doctree.KindList:
		e.head(majArray, uint64(n.Len()))
		for _, c := range n.Elems() {
			if err := e.node(c); err != nil {
				return err
			}
		}
	case doctree.KindMap:
		return e.mapNode(n)
	default:
		return fmt.Errorf("integer %s does not fit int64", doctree.ShortNumber(n.Str()))
	}
	return nil
}

func (e *encoder) datetime(n node) error {
	switch n.Form() {
	case formEpochInt:
		i, err := strconv.ParseInt(n.Str(), 10, 64)
		if err != nil {
			return err
		}
		e.head(majTag, 1)
		e.int(i)
	case formEpochFloat:
		f, err := strconv.ParseFloat(n.Str(), 64)
		if err != nil {
			return err
		}
		e.head(majTag, 1)
		e.float(f)
	default:
		e.head(majTag, 0)
		return e.text(n.Str())
	}
	return nil
}

// mapNode writes a map with its members ordered by their encoded keys.
func (e *encoder) mapNode(n node) error {
	count := n.Len()
	keys := make([][]byte, count)
	var ke encoder
	for i := 0; i < count; i++ {
		ke.buf = nil
		if n.IntKey(i) {
			k, err := strconv.ParseInt(n.Key(i), 10, 64)
			if err != nil {
				return err
			}
			ke.int(k)
		} else if err := ke.text(n.Key(i)); err != nil {
			return fmt.Errorf("map key: %w", err)
		}
		keys[i] = ke.buf
	}
	order := make([]int, count)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return bytes.Compare(keys[order[a]], keys[order[b]]) < 0 })
	e.head(majMap, uint64(count))
	for _, i := range order {
		e.buf = append(e.buf, keys[i]...)
		if err := e.node(n.Elem(i)); err != nil {
			return err
		}
	}
	return nil
}

// encodeNode is n's deterministic encoding.
func encodeNode(n node) ([]byte, error) {
	e := &encoder{buf: []byte{}}
	if err := e.node(n); err != nil {
		return nil, err
	}
	return e.buf, nil
}

// ----- datetimes -----------------------------------------------------------

// minNanoSec and maxNanoSec bound the epoch seconds a time.Time holds.
var (
	minNanoSec = stdtime.Unix(0, math.MinInt64).Unix()
	maxNanoSec = stdtime.Unix(0, math.MaxInt64).Unix()
)

// asTime converts a datetime node to a Go time.
func asTime(n node) (stdtime.Time, error) {
	switch n.Form() {
	case formEpochInt:
		i, err := strconv.ParseInt(n.Str(), 10, 64)
		if err != nil {
			return stdtime.Time{}, err
		}
		if i < minNanoSec || i > maxNanoSec {
			return stdtime.Time{}, dataerr.New(ErrorKind, "epoch seconds %d are outside the time.Time range (1677-09-21 .. 2262-04-11)", i)
		}
		return stdtime.Unix(i, 0).UTC(), nil
	case formEpochFloat:
		f, err := strconv.ParseFloat(n.Str(), 64)
		if err != nil {
			return stdtime.Time{}, err
		}
		if f < float64(minNanoSec) || f > float64(maxNanoSec) {
			return stdtime.Time{}, dataerr.New(ErrorKind, "epoch seconds %s are outside the time.Time range (1677-09-21 .. 2262-04-11)", n.Str())
		}
		sec := math.Floor(f)
		nsec := math.Round((f - sec) * 1e9)
		return stdtime.Unix(int64(sec), int64(nsec)).UTC(), nil
	}
	return stdtime.Parse(stdtime.RFC3339Nano, n.Str())
}

// diagDatetime renders a datetime node in diagnostic notation.
func diagDatetime(n node) string {
	switch n.Form() {
	case formEpochInt:
		return "1(" + n.Str() + ")"
	case formEpochFloat:
		f, _ := strconv.ParseFloat(n.Str(), 64)
		return "1(" + doctree.FormatFloat(f) + ")"
	}
	return `0("` + n.Str() + `")`
}
