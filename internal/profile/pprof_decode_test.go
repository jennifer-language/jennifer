// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package profile_test

import (
	"regexp"
	"strconv"
	"testing"
)

// pprofDoc is the part of a decoded profile.proto the tests read.
type pprofDoc struct {
	sampleTypes []string // "type/unit"
	samples     []pprofSample
	locs        map[uint64]pprofLoc
	defaultType string
	periodType  string
	period      int64
}

type pprofSample struct {
	locs   []uint64
	values []int64
}

type pprofLoc struct {
	fn, file string
	line     int
}

// pbField is one decoded protobuf field: a varint or a length-delimited body.
type pbField struct {
	num  int
	v    uint64
	body []byte
}

func pbFields(t *testing.T, b []byte) []pbField {
	t.Helper()
	var out []pbField
	for len(b) > 0 {
		key, n := pbVarint(t, b)
		b = b[n:]
		f := pbField{num: int(key >> 3)}
		switch key & 7 {
		case 0:
			f.v, n = pbVarint(t, b)
			b = b[n:]
		case 2:
			l, n := pbVarint(t, b)
			b = b[n:]
			if uint64(len(b)) < l {
				t.Fatal("pprof: truncated field")
			}
			f.body, b = b[:l], b[l:]
		default:
			t.Fatalf("pprof: unexpected wire type %d", key&7)
		}
		out = append(out, f)
	}
	return out
}

func pbVarint(t *testing.T, b []byte) (uint64, int) {
	t.Helper()
	var x uint64
	for k := 0; k < len(b) && k < 10; k++ {
		x |= uint64(b[k]&0x7f) << (7 * k)
		if b[k] < 0x80 {
			return x, k + 1
		}
	}
	t.Fatal("pprof: bad varint")
	return 0, 0
}

// pbPacked decodes a packed repeated varint field.
func pbPacked(t *testing.T, b []byte) []uint64 {
	var out []uint64
	for len(b) > 0 {
		v, n := pbVarint(t, b)
		out = append(out, v)
		b = b[n:]
	}
	return out
}

// decodePprof decodes an uncompressed profile.proto message.
func decodePprof(t *testing.T, raw []byte) pprofDoc {
	t.Helper()
	var strs []string
	type fn struct{ name, file int }
	funcs := map[uint64]fn{}
	type loc struct {
		fn   uint64
		line int
	}
	locs := map[uint64]loc{}
	var types [][2]uint64
	var periodType [2]uint64
	var doc pprofDoc
	var defType uint64
	vt := func(b []byte) [2]uint64 {
		var r [2]uint64
		for _, f := range pbFields(t, b) {
			if f.num == 1 || f.num == 2 {
				r[f.num-1] = f.v
			}
		}
		return r
	}
	for _, f := range pbFields(t, raw) {
		switch f.num {
		case 1:
			types = append(types, vt(f.body))
		case 2:
			var s pprofSample
			for _, g := range pbFields(t, f.body) {
				switch g.num {
				case 1:
					s.locs = append(s.locs, pbPacked(t, g.body)...)
				case 2:
					for _, v := range pbPacked(t, g.body) {
						s.values = append(s.values, int64(v))
					}
				}
			}
			doc.samples = append(doc.samples, s)
		case 4:
			var id uint64
			var l loc
			for _, g := range pbFields(t, f.body) {
				switch g.num {
				case 1:
					id = g.v
				case 4:
					for _, h := range pbFields(t, g.body) {
						switch h.num {
						case 1:
							l.fn = h.v
						case 2:
							l.line = int(h.v)
						}
					}
				}
			}
			locs[id] = l
		case 5:
			var id uint64
			var x fn
			for _, g := range pbFields(t, f.body) {
				switch g.num {
				case 1:
					id = g.v
				case 2:
					x.name = int(g.v)
				case 4:
					x.file = int(g.v)
				}
			}
			funcs[id] = x
		case 6:
			strs = append(strs, string(f.body))
		case 11:
			periodType = vt(f.body)
		case 12:
			doc.period = int64(f.v)
		case 14:
			defType = f.v
		}
	}
	str := func(i uint64) string {
		if i >= uint64(len(strs)) {
			t.Fatalf("pprof: string index %d out of range", i)
		}
		return strs[i]
	}
	for _, ty := range types {
		doc.sampleTypes = append(doc.sampleTypes, str(ty[0])+"/"+str(ty[1]))
	}
	doc.defaultType = str(defType)
	doc.periodType = str(periodType[0]) + "/" + str(periodType[1])
	doc.locs = map[uint64]pprofLoc{}
	for id, l := range locs {
		f, ok := funcs[l.fn]
		if !ok {
			t.Fatalf("pprof: location %d names missing function %d", id, l.fn)
		}
		doc.locs[id] = pprofLoc{fn: str(uint64(f.name)), file: str(uint64(f.file)), line: l.line}
	}
	for _, s := range doc.samples {
		for _, id := range s.locs {
			if _, ok := locs[id]; !ok {
				t.Fatalf("pprof: sample names missing location %d", id)
			}
		}
	}
	return doc
}

func mustRegexp(t *testing.T, s string) *regexp.Regexp {
	t.Helper()
	re, err := regexp.Compile(s)
	if err != nil {
		t.Fatal(err)
	}
	return re
}

func itoa(n int) string { return strconv.Itoa(n) }
