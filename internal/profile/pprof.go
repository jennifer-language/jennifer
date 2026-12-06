// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package profile

import (
	"compress/gzip"
	"io"

	"jennifer-lang.dev/jennifer/internal/protowire"
)

// pprof.go emits a pprof-compatible profile (gzipped protobuf) with the
// project's own wire encoder (internal/protowire, the one the `protobuf`
// library encodes with), keeping the near-zero-dependency stance - no
// google/pprof import. The profile.proto fields this needs are ValueType,
// Sample, Location, Line, Function, and the string table. `go tool pprof` and
// https://www.speedscope.app/ consume the result, so we ship no renderer of
// our own.

// pbuf builds one protobuf message on protowire.
type pbuf struct{ buf []byte }

func (p *pbuf) varint(x uint64) { p.buf = protowire.AppendVarint(p.buf, x) }

func (p *pbuf) uint64Field(field int, v uint64) {
	p.buf = protowire.AppendField(p.buf, protowire.Field{Number: int64(field), Wire: protowire.Varint, Value: v})
}

func (p *pbuf) int64Field(field int, v int64) { p.uint64Field(field, uint64(v)) }

// msgField writes a length-delimited field (embedded message or packed bytes).
func (p *pbuf) msgField(field int, b []byte) {
	p.buf = protowire.AppendField(p.buf, protowire.Field{Number: int64(field), Wire: protowire.Bytes, Data: b})
}

func (p *pbuf) stringField(field int, s string) { p.msgField(field, []byte(s)) }

// packedUint64 / packedInt64 write proto3 packed repeated scalar fields.
func (p *pbuf) packedUint64(field int, vals []uint64) {
	var inner pbuf
	for _, v := range vals {
		inner.varint(v)
	}
	p.msgField(field, inner.buf)
}

func (p *pbuf) packedInt64(field int, vals []int64) {
	var inner pbuf
	for _, v := range vals {
		inner.varint(uint64(v))
	}
	p.msgField(field, inner.buf)
}

// stringTable interns strings for the pprof string_table (index 0 is "").
type stringTable struct {
	list []string
	idx  map[string]int64
}

func newStringTable() *stringTable {
	st := &stringTable{idx: map[string]int64{}}
	st.intern("")
	return st
}

func (st *stringTable) intern(s string) int64 {
	if i, ok := st.idx[s]; ok {
		return i
	}
	i := int64(len(st.list))
	st.list = append(st.list, s)
	st.idx[s] = i
	return i
}

// valueType builds a ValueType message: type (field 1) and unit (field 2),
// both string-table indices.
func valueType(typeIdx, unitIdx int64) []byte {
	var p pbuf
	p.int64Field(1, typeIdx)
	p.int64Field(2, unitIdx)
	return p.buf
}

// label builds a Label message: key (field 1) and str (field 2) string idxs.
func label(keyIdx, strIdx int64) []byte {
	var p pbuf
	p.int64Field(1, keyIdx)
	p.int64Field(2, strIdx)
	return p.buf
}

// Pprof writes a gzipped pprof Profile. For the statement profile the sample
// values are [hits, self_ns, wait_ns, cum_ns], with self the default sample type
// (so `go tool pprof -top` ranks functions by the SELF the table's
// --by=function shows); for --allocs they are [count, bytes]
// under the `alloc_objects` / `alloc_space` sample types (the names
// `go tool pprof -sample_index=alloc_objects|alloc_space` reads), with a `kind`
// label distinguishing eager copies and spawn copies and a `type` label naming
// the copied value's type; for --sample see pprofSamples. Each location is
// one source position; its function
// is the Jennifer function the table names (`<top level>` outside one), so
// `-top` groups by function and `-lines` by statement.
func (c *Collector) Pprof(w io.Writer) error {
	st := newStringTable()
	var prof pbuf
	fi := c.funcIndex()

	if c.mode == ModeSample {
		c.pprofSamples(&prof, st, fi)
		return writeGzipProfile(w, &prof, st)
	}

	// Sample types (field 1).
	if c.mode == ModeAllocs {
		prof.msgField(1, valueType(st.intern("alloc_objects"), st.intern("count")))
		prof.msgField(1, valueType(st.intern("alloc_space"), st.intern("bytes")))
	} else {
		prof.msgField(1, valueType(st.intern("hits"), st.intern("count")))
		prof.msgField(1, valueType(st.intern("self"), st.intern("nanoseconds")))
		prof.msgField(1, valueType(st.intern("wait"), st.intern("nanoseconds")))
		prof.msgField(1, valueType(st.intern("cum"), st.intern("nanoseconds")))
	}

	// One Function (field 5) per Jennifer function and file, one Location
	// (field 4) per source position.
	type fnKey struct{ file, name string }
	funcIDs := map[fnKey]uint64{}
	var locID uint64
	addLoc := func(p posKey) uint64 {
		name, startLine := topLevelName, 0
		if r, ok := fi.region(p); ok && r.name != "" {
			name, startLine = r.name, r.line
		}
		k := fnKey{p.file, name}
		id, ok := funcIDs[k]
		if !ok {
			id = uint64(len(funcIDs) + 1)
			funcIDs[k] = id
			var fn pbuf
			fn.uint64Field(1, id)
			fn.int64Field(2, st.intern(name))   // name
			fn.int64Field(3, st.intern(name))   // system_name
			fn.int64Field(4, st.intern(p.file)) // filename
			fn.int64Field(5, int64(startLine))  // start_line
			prof.msgField(5, fn.buf)
		}
		var ln pbuf
		ln.uint64Field(1, id) // function_id
		ln.int64Field(2, int64(p.line))
		var loc pbuf
		locID++
		loc.uint64Field(1, locID) // id
		loc.msgField(4, ln.buf)   // line
		prof.msgField(4, loc.buf)
		return locID
	}

	if c.mode == ModeAllocs {
		emit := func(e *eventSample, kind string) {
			id := addLoc(e.posKey)
			var s pbuf
			s.packedUint64(1, []uint64{id})
			s.packedInt64(2, []int64{e.count, e.bytes})
			s.msgField(3, label(st.intern("kind"), st.intern(kind)))
			if e.typ != "" {
				s.msgField(3, label(st.intern("type"), st.intern(e.typ)))
			}
			prof.msgField(2, s.buf)
		}
		for _, e := range c.eventsSorted(c.eager) {
			emit(e, "eager")
		}
		for _, e := range c.eventsSorted(c.spawn) {
			emit(e, "spawn")
		}
	} else {
		var totalSelf int64
		for _, r := range c.stmtSorted() {
			id := addLoc(r.posKey)
			var s pbuf
			s.packedUint64(1, []uint64{id})
			s.packedInt64(2, []int64{r.hits, int64(r.self), int64(r.wait), int64(r.cum)})
			prof.msgField(2, s.buf)
			totalSelf += int64(r.self)
		}
		prof.int64Field(10, totalSelf)         // duration_nanos
		prof.int64Field(14, st.intern("self")) // default_sample_type
	}

	return writeGzipProfile(w, &prof, st)
}

// writeGzipProfile appends the string table (field 6, last, after all
// interning) to prof and writes it gzipped to w.
func writeGzipProfile(w io.Writer, prof *pbuf, st *stringTable) error {
	for _, s := range st.list {
		prof.stringField(6, s)
	}
	gz := gzip.NewWriter(w)
	if _, err := gz.Write(prof.buf); err != nil {
		return err
	}
	return gz.Close()
}
