// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package msgpacklib

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	stdtime "time"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/lib/doctree"
)

type node = doctree.Node

// codecError is a decode failure: malformed input at a byte offset, or a
// reached cap (limit), which the library raises as a plain Error{kind:
// "limit"}.
type codecError struct {
	msg    string
	offset int
	limit  bool
}

func (e *codecError) Error() string { return e.msg }

type decoder struct {
	b        []byte
	pos      int
	depth    int
	nodes    int
	maxDepth int
	maxNodes int
	reserve  int // slots left to preallocate; see room
}

func (d *decoder) errAt(at int, format string, a ...any) *codecError {
	return &codecError{msg: fmt.Sprintf(format, a...) + " at offset " + strconv.Itoa(at), offset: at}
}

func (d *decoder) capAt(at int, format string, a ...any) *codecError {
	e := d.errAt(at, format, a...)
	e.limit = true
	return e
}

// decodeAll decodes b as exactly one object.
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
		return node{}, d.errAt(d.pos, "%d trailing bytes after the object", len(b)-d.pos)
	}
	return n, nil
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

// take returns the next n bytes, checking they are there before anything is
// allocated for them.
func (d *decoder) take(at int, n uint64, what string) ([]byte, *codecError) {
	if n > uint64(len(d.b)-d.pos) {
		return nil, d.errAt(at, "%s declares %d bytes but only %d remain", what, n, len(d.b)-d.pos)
	}
	b := d.b[d.pos : d.pos+int(n)]
	d.pos += int(n)
	return b, nil
}

// uint reads a size-byte big-endian unsigned integer.
func (d *decoder) uint(at, size int) (uint64, *codecError) {
	if len(d.b)-d.pos < size {
		return 0, d.errAt(at, "unexpected end of input")
	}
	var v uint64
	for _, c := range d.b[d.pos : d.pos+size] {
		v = v<<8 | uint64(c)
	}
	d.pos += size
	return v, nil
}

// typeName names a format byte's family for error messages.
func typeName(c byte) string {
	switch {
	case c <= 0x7f || c >= 0xe0 || (c >= 0xcc && c <= 0xd3):
		return "int"
	case c <= 0x8f || c == 0xde || c == 0xdf:
		return "map"
	case c <= 0x9f || c == 0xdc || c == 0xdd:
		return "array"
	case c <= 0xbf || (c >= 0xd9 && c <= 0xdb):
		return "str"
	case c == 0xc0:
		return "nil"
	case c == 0xc2 || c == 0xc3:
		return "bool"
	case c >= 0xc4 && c <= 0xc6:
		return "bin"
	case c == 0xca || c == 0xcb:
		return "float"
	}
	return "ext"
}

// intValue reads an integer of any format whose first byte c was just read.
// ok is false when c is not an integer format.
func (d *decoder) intValue(at int, c byte) (int64, bool, *codecError) {
	switch {
	case c <= 0x7f:
		return int64(c), true, nil
	case c >= 0xe0:
		return int64(int8(c)), true, nil
	case c >= 0xcc && c <= 0xcf:
		v, err := d.uint(at, 1<<(c-0xcc))
		if err != nil {
			return 0, true, err
		}
		if v > math.MaxInt64 {
			return 0, true, d.errAt(at, "uint 64 %d does not fit int64", v)
		}
		return int64(v), true, nil
	case c >= 0xd0 && c <= 0xd3:
		size := 1 << (c - 0xd0)
		v, err := d.uint(at, size)
		if err != nil {
			return 0, true, err
		}
		shift := 64 - 8*uint(size)
		return int64(v<<shift) >> shift, true, nil
	}
	return 0, false, nil
}

func (d *decoder) count(at int) *codecError {
	d.nodes++
	if d.nodes > d.maxNodes {
		return d.capAt(at, "document exceeds the %d-node limit", d.maxNodes)
	}
	return nil
}

func (d *decoder) push(at int) *codecError {
	if d.depth >= d.maxDepth {
		return d.capAt(at, "document nests deeper than the %d-level limit", d.maxDepth)
	}
	d.depth++
	return nil
}

// strBody reads a str of n bytes, which must be valid UTF-8.
func (d *decoder) strBody(at int, n uint64) (string, *codecError) {
	b, err := d.take(at, n, "str")
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", d.errAt(at, "str is not valid UTF-8")
	}
	return string(b), nil
}

// strLen returns a str format's length, ok false for another format.
func (d *decoder) strLen(at int, c byte) (uint64, bool, *codecError) {
	switch {
	case c >= 0xa0 && c <= 0xbf:
		return uint64(c & 0x1f), true, nil
	case c >= 0xd9 && c <= 0xdb:
		n, err := d.uint(at, 1<<(c-0xd9))
		return n, true, err
	}
	return 0, false, nil
}

// item decodes one object.
func (d *decoder) item() (node, *codecError) {
	at := d.pos
	if d.pos >= len(d.b) {
		return node{}, d.errAt(at, "unexpected end of input")
	}
	c := d.b[d.pos]
	d.pos++
	if err := d.count(at); err != nil {
		return node{}, err
	}
	if i, ok, err := d.intValue(at, c); ok {
		if err != nil {
			return node{}, err
		}
		return doctree.Int(i), nil
	}
	if n, ok, err := d.strLen(at, c); ok {
		if err != nil {
			return node{}, err
		}
		s, err := d.strBody(at, n)
		if err != nil {
			return node{}, err
		}
		return doctree.String(s), nil
	}
	switch {
	case c >= 0x80 && c <= 0x8f:
		return d.mapItem(at, uint64(c&0x0f))
	case c >= 0x90 && c <= 0x9f:
		return d.array(at, uint64(c&0x0f))
	}
	switch c {
	case 0xc0:
		return doctree.Null(), nil
	case 0xc1:
		return node{}, d.errAt(at, "format byte 0xc1 is never used")
	case 0xc2:
		return doctree.Bool(false), nil
	case 0xc3:
		return doctree.Bool(true), nil
	case 0xc4, 0xc5, 0xc6:
		n, err := d.uint(at, 1<<(c-0xc4))
		if err != nil {
			return node{}, err
		}
		b, err := d.take(at, n, "bin")
		if err != nil {
			return node{}, err
		}
		return doctree.Bytes(b), nil
	case 0xc7, 0xc8, 0xc9:
		n, err := d.uint(at, 1<<(c-0xc7))
		if err != nil {
			return node{}, err
		}
		return d.ext(at, n)
	case 0xca:
		v, err := d.uint(at, 4)
		if err != nil {
			return node{}, err
		}
		return doctree.Float(float64(math.Float32frombits(uint32(v)))), nil
	case 0xcb:
		v, err := d.uint(at, 8)
		if err != nil {
			return node{}, err
		}
		return doctree.Float(math.Float64frombits(v)), nil
	case 0xd4, 0xd5, 0xd6, 0xd7, 0xd8:
		return d.ext(at, 1<<(c-0xd4))
	case 0xdc, 0xdd:
		n, err := d.uint(at, 2<<(c-0xdc))
		if err != nil {
			return node{}, err
		}
		return d.array(at, n)
	case 0xde, 0xdf:
		n, err := d.uint(at, 2<<(c-0xde))
		if err != nil {
			return node{}, err
		}
		return d.mapItem(at, n)
	}
	return node{}, d.errAt(at, "unknown format byte 0x%02x", c)
}

// ext decodes an extension of n data bytes (its type byte next): the
// timestamp (type -1) becomes a datetime; any other type is an error.
func (d *decoder) ext(at int, n uint64) (node, *codecError) {
	if d.pos >= len(d.b) {
		return node{}, d.errAt(at, "unexpected end of input")
	}
	typ := int8(d.b[d.pos])
	d.pos++
	data, err := d.take(at, n, "ext")
	if err != nil {
		return node{}, err
	}
	if typ != -1 {
		return node{}, d.errAt(at, "unsupported extension type %d", typ)
	}
	var sec int64
	var nsec uint32
	switch len(data) {
	case 4:
		sec = int64(binary.BigEndian.Uint32(data))
	case 8:
		v := binary.BigEndian.Uint64(data)
		nsec, sec = uint32(v>>34), int64(v&(1<<34-1))
	case 12:
		nsec, sec = binary.BigEndian.Uint32(data), int64(binary.BigEndian.Uint64(data[4:]))
	default:
		return node{}, d.errAt(at, "timestamp extension has %d data bytes; it has 4, 8 or 12", len(data))
	}
	if nsec > 999999999 {
		return node{}, d.errAt(at, "timestamp nanoseconds %d exceed 999999999", nsec)
	}
	return timestamp(sec, nsec), nil
}

func (d *decoder) array(at int, n uint64) (node, *codecError) {
	if err := d.push(at); err != nil {
		return node{}, err
	}
	defer func() { d.depth-- }()
	if n > uint64(len(d.b)-d.pos) {
		return node{}, d.errAt(at, "array declares %d items but only %d bytes remain", n, len(d.b)-d.pos)
	}
	if n > uint64(d.maxNodes-d.nodes) {
		return node{}, d.capAt(at, "document exceeds the %d-node limit", d.maxNodes)
	}
	elems := make([]node, 0, d.room(n))
	for i := uint64(0); i < n; i++ {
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

func (d *decoder) mapItem(at int, n uint64) (node, *codecError) {
	if err := d.push(at); err != nil {
		return node{}, err
	}
	defer func() { d.depth-- }()
	// Each member is at least two bytes.
	if n > uint64(len(d.b)-d.pos)/2 {
		return node{}, d.errAt(at, "map declares %d members but only %d bytes remain", n, len(d.b)-d.pos)
	}
	if n > uint64(d.maxNodes-d.nodes) {
		return node{}, d.capAt(at, "document exceeds the %d-node limit", d.maxNodes)
	}
	c := d.room(n)
	ks := keySet{keys: make([]string, 0, c), ikeys: make([]bool, 0, c)}
	elems := make([]node, 0, c)
	for i := uint64(0); i < n; i++ {
		kat := d.pos
		key, intKey, err := d.key()
		if err != nil {
			return node{}, err
		}
		if j := ks.add(key, intKey); j >= 0 {
			if ks.ikeys[j] == intKey {
				if intKey {
					return node{}, d.errAt(kat, "duplicate map key %s", key)
				}
				return node{}, d.errAt(kat, "duplicate map key %q", key)
			}
			return node{}, d.errAt(kat, "map holds both the integer key %s and the string key %q", key, key)
		}
		v, err := d.item()
		if err != nil {
			return node{}, err
		}
		elems = append(elems, v)
	}
	return doctree.MapIntKeys(ks.keys, ks.ikeys, elems), nil
}

// key reads a map key: a str or an integer within int64.
func (d *decoder) key() (string, bool, *codecError) {
	at := d.pos
	if d.pos >= len(d.b) {
		return "", false, d.errAt(at, "unexpected end of input")
	}
	c := d.b[d.pos]
	d.pos++
	if i, ok, err := d.intValue(at, c); ok {
		if err != nil {
			return "", false, err
		}
		return strconv.FormatInt(i, 10), true, nil
	}
	if n, ok, err := d.strLen(at, c); ok {
		if err != nil {
			return "", false, err
		}
		s, err := d.strBody(at, n)
		return s, false, err
	}
	if c == 0xc1 {
		return "", false, d.errAt(at, "format byte 0xc1 is never used")
	}
	return "", false, d.errAt(at, "map key is a %s; only str and integer keys are supported", typeName(c))
}

// ----- timestamps ------------------------------------------------------------

// timestamp is a datetime node holding the instant as the 12 bytes of the
// timestamp 96 payload (nanoseconds, then seconds), one form per instant.
func timestamp(sec int64, nsec uint32) node {
	var b [12]byte
	binary.BigEndian.PutUint32(b[:4], nsec)
	binary.BigEndian.PutUint64(b[4:], uint64(sec))
	return doctree.Datetime(string(b[:]), 0)
}

// timestampParts reads a datetime node's seconds and nanoseconds.
func timestampParts(n node) (int64, uint32) {
	b := []byte(n.Str())
	if len(b) != 12 {
		return 0, 0
	}
	return int64(binary.BigEndian.Uint64(b[4:])), binary.BigEndian.Uint32(b[:4])
}

// minNanoSec and maxNanoSec bound the epoch seconds a time.Time holds.
var (
	minNanoSec = stdtime.Unix(0, math.MinInt64).Unix()
	maxNanoSec = stdtime.Unix(0, math.MaxInt64).Unix()
)

// asTime converts a timestamp to a Go time in UTC.
func asTime(n node) (stdtime.Time, error) {
	sec, nsec := timestampParts(n)
	if sec < minNanoSec || sec > maxNanoSec {
		return stdtime.Time{}, dataerr.New(ErrorKind, "timestamp seconds %d are outside the time.Time range (1677-09-21 .. 2262-04-11)", sec)
	}
	return stdtime.Unix(sec, int64(nsec)).UTC(), nil
}

// diagTimestamp renders a timestamp as RFC 3339 text in UTC when its year has
// four digits, else as its seconds and nanoseconds.
func diagTimestamp(n node) string {
	sec, nsec := timestampParts(n)
	if sec >= -62135596800 && sec <= 253402300799 {
		return `timestamp("` + stdtime.Unix(sec, int64(nsec)).UTC().Format(stdtime.RFC3339Nano) + `")`
	}
	return "timestamp(" + strconv.FormatInt(sec, 10) + ", " + strconv.FormatUint(uint64(nsec), 10) + ")"
}

// ----- encode --------------------------------------------------------------

// encoder writes each value in its smallest format; maps keep their order.
type encoder struct {
	buf []byte
}

func (e *encoder) int(i int64) {
	switch {
	case i >= 0 && i <= 0x7f:
		e.buf = append(e.buf, byte(i))
	case i >= -32 && i < 0:
		e.buf = append(e.buf, byte(int8(i)))
	case i > 0 && i <= math.MaxUint8:
		e.buf = append(e.buf, 0xcc, byte(i))
	case i > 0 && i <= math.MaxUint16:
		e.buf = append(e.buf, 0xcd)
		e.buf = binary.BigEndian.AppendUint16(e.buf, uint16(i))
	case i > 0 && i <= math.MaxUint32:
		e.buf = append(e.buf, 0xce)
		e.buf = binary.BigEndian.AppendUint32(e.buf, uint32(i))
	case i > 0:
		e.buf = append(e.buf, 0xcf)
		e.buf = binary.BigEndian.AppendUint64(e.buf, uint64(i))
	case i >= math.MinInt8:
		e.buf = append(e.buf, 0xd0, byte(int8(i)))
	case i >= math.MinInt16:
		e.buf = append(e.buf, 0xd1)
		e.buf = binary.BigEndian.AppendUint16(e.buf, uint16(int16(i)))
	case i >= math.MinInt32:
		e.buf = append(e.buf, 0xd2)
		e.buf = binary.BigEndian.AppendUint32(e.buf, uint32(int32(i)))
	default:
		e.buf = append(e.buf, 0xd3)
		e.buf = binary.BigEndian.AppendUint64(e.buf, uint64(i))
	}
}

// size writes a length header: fix (the fix format's base byte, its maximum
// fixMax), then the 8 / 16 / 32-bit formats from b8 (b8 0 when the type has no
// 8-bit form).
func (e *encoder) size(n int, fixBase byte, fixMax int, b8, b16 byte, what string) error {
	switch {
	case n <= fixMax:
		e.buf = append(e.buf, fixBase|byte(n))
	case b8 != 0 && n <= math.MaxUint8:
		e.buf = append(e.buf, b8, byte(n))
	case n <= math.MaxUint16:
		e.buf = append(e.buf, b16)
		e.buf = binary.BigEndian.AppendUint16(e.buf, uint16(n))
	case uint64(n) <= math.MaxUint32:
		e.buf = append(e.buf, b16+1)
		e.buf = binary.BigEndian.AppendUint32(e.buf, uint32(n))
	default:
		return fmt.Errorf("%s of %d exceeds the format's 2^32 - 1 limit", what, n)
	}
	return nil
}

func (e *encoder) str(s string) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("string is not valid UTF-8 (write binary data as bytes)")
	}
	if err := e.size(len(s), 0xa0, 31, 0xd9, 0xda, "a str"); err != nil {
		return err
	}
	e.buf = append(e.buf, s...)
	return nil
}

func (e *encoder) float(f float64) {
	if f32 := float32(f); math.Float64bits(float64(f32)) == math.Float64bits(f) {
		e.buf = append(e.buf, 0xca)
		e.buf = binary.BigEndian.AppendUint32(e.buf, math.Float32bits(f32))
		return
	}
	e.buf = append(e.buf, 0xcb)
	e.buf = binary.BigEndian.AppendUint64(e.buf, math.Float64bits(f))
}

// timestamp writes the smallest timestamp form that holds the instant.
func (e *encoder) timestamp(sec int64, nsec uint32) {
	switch {
	case sec>>34 == 0 && nsec == 0 && sec <= math.MaxUint32:
		e.buf = append(e.buf, 0xd6, 0xff)
		e.buf = binary.BigEndian.AppendUint32(e.buf, uint32(sec))
	case sec>>34 == 0:
		e.buf = append(e.buf, 0xd7, 0xff)
		e.buf = binary.BigEndian.AppendUint64(e.buf, uint64(nsec)<<34|uint64(sec))
	default:
		e.buf = append(e.buf, 0xc7, 12, 0xff)
		e.buf = binary.BigEndian.AppendUint32(e.buf, nsec)
		e.buf = binary.BigEndian.AppendUint64(e.buf, uint64(sec))
	}
}

// node writes n. Recursion is bounded by the tree's nesting cap.
func (e *encoder) node(n node) error {
	switch n.Kind() {
	case doctree.KindNull:
		e.buf = append(e.buf, 0xc0)
	case doctree.KindBool:
		if n.BoolVal() {
			e.buf = append(e.buf, 0xc3)
		} else {
			e.buf = append(e.buf, 0xc2)
		}
	case doctree.KindInt:
		e.int(n.IntVal())
	case doctree.KindFloat:
		e.float(n.FloatVal())
	case doctree.KindString:
		return e.str(n.Str())
	case doctree.KindBytes:
		if err := e.size(len(n.Str()), 0, -1, 0xc4, 0xc5, "a bin"); err != nil {
			return err
		}
		e.buf = append(e.buf, n.Str()...)
	case doctree.KindDatetime:
		e.timestamp(timestampParts(n))
	case doctree.KindList:
		if err := e.size(n.Len(), 0x90, 15, 0, 0xdc, "an array"); err != nil {
			return err
		}
		for _, c := range n.Elems() {
			if err := e.node(c); err != nil {
				return err
			}
		}
	case doctree.KindMap:
		if err := e.size(n.Len(), 0x80, 15, 0, 0xde, "a map"); err != nil {
			return err
		}
		for i := 0; i < n.Len(); i++ {
			if n.IntKey(i) {
				k, err := strconv.ParseInt(n.Key(i), 10, 64)
				if err != nil {
					return err
				}
				e.int(k)
			} else if err := e.str(n.Key(i)); err != nil {
				return fmt.Errorf("map key: %w", err)
			}
			if err := e.node(n.Elem(i)); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("integer %s does not fit int64", doctree.ShortNumber(n.Str()))
	}
	return nil
}

// encodeNode is n's MessagePack encoding.
func encodeNode(n node) ([]byte, error) {
	e := &encoder{buf: []byte{}}
	if err := e.node(n); err != nil {
		return nil, err
	}
	return e.buf, nil
}
