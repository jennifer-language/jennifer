// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package protobuflib

import (
	"bytes"
	"encoding/hex"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

func unhex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

// The goldens are `protoc --encode` output (protoc 3 text format input in the
// comment) for the message in testdata/t.proto.
var goldens = []struct {
	text  string
	hex   string
	field field
}{
	{"Test1 a: 150", "089601", field{number: 1, wire: wireVarint, value: 150}},
	{"i32: -1", "08ffffffffffffffffff01", field{number: 1, wire: wireVarint, value: math.MaxUint64}},
	{"i64: -9223372036854775808", "1080808080808080808001", field{number: 2, wire: wireVarint, value: 1 << 63}},
	{"u32: 4294967295", "18ffffffff0f", field{number: 3, wire: wireVarint, value: math.MaxUint32}},
	{"u64: 18446744073709551615", "20ffffffffffffffffff01", field{number: 4, wire: wireVarint, value: math.MaxUint64}},
	{"s32: -2147483648", "28ffffffff0f", field{number: 5, wire: wireVarint, value: zigzag(math.MinInt32)}},
	{"s32: 2147483647", "28feffffff0f", field{number: 5, wire: wireVarint, value: zigzag(math.MaxInt32)}},
	{"s64: -9223372036854775808", "30ffffffffffffffffff01", field{number: 6, wire: wireVarint, value: zigzag(math.MinInt64)}},
	{"s64: 9223372036854775807", "30feffffffffffffffff01", field{number: 6, wire: wireVarint, value: zigzag(math.MaxInt64)}},
	{"s64: -1", "3001", field{number: 6, wire: wireVarint, value: 1}},
	{"b: true", "3801", field{number: 7, wire: wireVarint, value: 1}},
	{"f: 1.5", "450000c03f", field{number: 8, wire: wireFixed32, value: uint64(math.Float32bits(1.5))}},
	{"d: -2.25", "4900000000000002c0", field{number: 9, wire: wireFixed64, value: math.Float64bits(-2.25)}},
	{"fx32: 4294967295", "55ffffffff", field{number: 10, wire: wireFixed32, value: math.MaxUint32}},
	{"fx64: 18446744073709551615", "59ffffffffffffffff", field{number: 11, wire: wireFixed64, value: math.MaxUint64}},
	{"sfx32: -2", "65feffffff", field{number: 12, wire: wireFixed32, value: 0xfffffffe}},
	{"sfx64: -3", "69fdffffffffffffff", field{number: 13, wire: wireFixed64, value: 0xfffffffffffffffd}},
	{`s: "héllo"`, "720668c3a96c6c6f", field{number: 14, wire: wireBytes, data: []byte("héllo")}},
	{`by: "\x00\xff"`, "7a0200ff", field{number: 15, wire: wireBytes, data: []byte{0, 0xff}}},
	{`inner { name: "x" id: 7 }`, "8201050a01781007", field{number: 16, wire: wireBytes, data: []byte{0x0a, 0x01, 0x78, 0x10, 0x07}}},
	{"packed: [3, 270, 86942, -1]", "8a0110038e029ea705ffffffffffffffffff01", field{number: 17, wire: wireBytes, data: unhexMust("038e029ea705ffffffffffffffffff01")}},
	{"psint: [-1, 1, -64]", "9a010301027f", field{number: 19, wire: wireBytes, data: []byte{1, 2, 0x7f}}},
	{"pdouble: [1.0, -0.5]", "a20110000000000000f03f000000000000e0bf", field{number: 20, wire: wireBytes, data: unhexMust("000000000000f03f000000000000e0bf")}},
	{"pfx: [1, 4294967295]", "aa010801000000ffffffff", field{number: 21, wire: wireBytes, data: unhexMust("01000000ffffffff")}},
	{"pbool: [true, false, true]", "b20103010001", field{number: 22, wire: wireBytes, data: []byte{1, 0, 1}}},
	{"big: 1", "f8ffffff0f01", field{number: maxFieldNumber, wire: wireVarint, value: 1}},
}

func unhexMust(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func TestGoldenDecodeEncode(t *testing.T) {
	for _, g := range goldens {
		b := unhex(t, g.hex)
		fs, err := decodeMessage(b)
		if err != nil {
			t.Errorf("%s: decode: %v", g.text, err)
			continue
		}
		if len(fs) != 1 || !fieldEqual(fs[0], g.field) {
			t.Errorf("%s: decoded %+v, want %+v", g.text, fs, g.field)
		}
		if out := encodeMessage([]field{g.field}); !bytes.Equal(out, b) {
			t.Errorf("%s: encoded %x, want %s", g.text, out, g.hex)
		}
	}
}

// TestUnpackedRepeated: an unpacked repeated field is one record per element,
// in wire order, beside any other field.
func TestUnpackedRepeated(t *testing.T) {
	fs, err := decodeMessage(unhex(t, "900101900102"+"089601"))
	if err != nil {
		t.Fatal(err)
	}
	want := []field{{number: 18, value: 1}, {number: 18, value: 2}, {number: 1, value: 150}}
	if len(fs) != 3 {
		t.Fatalf("got %d fields", len(fs))
	}
	for i := range want {
		if !fieldEqual(fs[i], want[i]) {
			t.Errorf("field %d: %+v, want %+v", i, fs[i], want[i])
		}
	}
}

func fieldEqual(a, b field) bool {
	return a.number == b.number && a.wire == b.wire && a.value == b.value && bytes.Equal(a.data, b.data)
}

func TestZigzag(t *testing.T) {
	for _, c := range []struct {
		n int64
		u uint64
	}{{0, 0}, {-1, 1}, {1, 2}, {-2, 3}, {2147483647, 4294967294}, {-2147483648, 4294967295},
		{math.MaxInt64, math.MaxUint64 - 1}, {math.MinInt64, math.MaxUint64}} {
		if got := zigzag(c.n); got != c.u {
			t.Errorf("zigzag(%d) = %d, want %d", c.n, got, c.u)
		}
		if got := unzigzag(c.u); got != c.n {
			t.Errorf("unzigzag(%d) = %d, want %d", c.u, got, c.n)
		}
	}
}

func TestReadVarint(t *testing.T) {
	for _, c := range []struct {
		hex  string
		v    uint64
		next int
		err  string
	}{
		{"00", 0, 1, ""},
		{"9601", 150, 2, ""},
		{"ffffffffffffffffff01", math.MaxUint64, 10, ""},
		{"8000", 0, 2, ""}, // non-minimal, valid
		{"", 0, 0, "truncated varint"},
		{"96", 0, 0, "truncated varint"},
		{"ffffffffffffffffff", 0, 0, "truncated varint"},
		{"ffffffffffffffffff02", 0, 0, "overflows 64 bits"},
		{"ffffffffffffffffff8001", 0, 0, "longer than 10 bytes"},
		{"8080808080808080808000", 0, 0, "longer than 10 bytes"},
	} {
		v, next, err := readVarint(unhex(t, c.hex), 0)
		switch {
		case c.err != "":
			if err == nil || !strings.Contains(err.msg, c.err) || err.kind != "protobuf" || err.offset != 0 {
				t.Errorf("%s: got %d %d %v, want error %q", c.hex, v, next, err, c.err)
			}
		case err != nil || v != c.v || next != c.next:
			t.Errorf("%s: got %d %d %v, want %d %d", c.hex, v, next, err, c.v, c.next)
		}
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, c := range []struct {
		hex    string
		msg    string
		offset int
	}{
		{"0096", "field number 0", 0},                             // tag 0x00
		{"089601" + "00", "field number 0 at offset 3", 3},        // after a good field
		{"80808080f0ff", "truncated varint at offset 0", 0},       // truncated tag
		{"8080808040" + "00", "above 536870911", 0},               // field number 2^31
		{"0896", "field 1 at offset 0: truncated varint", 0},      // truncated varint value
		{"08ffffffffffffffffff8001", "longer than 10 bytes", 0},   // overlong value
		{"0d000000", "truncated fixed32", 0},                      // 3 of 4 bytes
		{"0900000000000000", "truncated fixed64", 0},              // 7 of 8 bytes
		{"0a05abcd", "length 5 is past the end of the input", 0},  // short payload
		{"0affffffffffffffff7f", "past the end of the input", 0},  // huge length, no alloc
		{"089601" + "0b", "group wire type 3", 3},                 // start group
		{"0c", "group wire type 4", 0},                            // end group
		{"0e", "invalid wire type 6", 0},                          // wire type 6
		{"0f", "invalid wire type 7", 0},                          // wire type 7
		{"0a", "field 1 at offset 0: length truncated varint", 0}, // missing length
	} {
		_, err := decodeMessage(unhex(t, c.hex))
		if err == nil {
			t.Errorf("%s: no error, want %q", c.hex, c.msg)
			continue
		}
		if err.kind != "protobuf" || !strings.Contains(err.msg, c.msg) || err.offset != c.offset {
			t.Errorf("%s: got kind %q %q offset %d, want %q offset %d", c.hex, err.kind, err.msg, err.offset, c.msg, c.offset)
		}
	}
}

// TestFieldNumberLimitTag: the largest field number decodes; one above it
// (tag 0x1_0000_0000, a 5-byte varint) does not.
func TestFieldNumberLimitTag(t *testing.T) {
	ok := appendVarint(nil, uint64(maxFieldNumber)<<3)
	ok = append(ok, 1)
	if fs, err := decodeMessage(ok); err != nil || fs[0].number != maxFieldNumber {
		t.Errorf("max field number: %v %v", fs, err)
	}
	bad := appendVarint(nil, uint64(maxFieldNumber+1)<<3)
	bad = append(bad, 1)
	if _, err := decodeMessage(bad); err == nil || !strings.Contains(err.msg, "above 536870911") {
		t.Errorf("field number 2^29: %v", err)
	}
}

func TestFieldBudget(t *testing.T) {
	saved := maxFields
	maxFields = 3
	defer func() { maxFields = saved }()
	if _, err := decodeMessage(unhex(t, "080108020803")); err != nil {
		t.Fatalf("3 fields: %v", err)
	}
	_, err := decodeMessage(unhex(t, "08010802080308040805"))
	if err == nil || err.kind != "limit" || err.offset != 6 {
		t.Fatalf("4 fields under a budget of 3: %+v", err)
	}
}

// TestDecodedDataIsCopied: a decoded payload shares no backing with the input.
func TestDecodedDataIsCopied(t *testing.T) {
	in := unhex(t, "0a03616263")
	fs, err := decodeMessage(in)
	if err != nil {
		t.Fatal(err)
	}
	fs[0].data[0] = 'X'
	if in[2] != 'a' {
		t.Error("decoded data aliases the input")
	}
	if cap(fs[0].data) != 3 {
		t.Errorf("data capacity %d, want 3", cap(fs[0].data))
	}
}

// TestRoundTripRandom: random valid field lists survive encode -> decode, and
// random bytes either decode to fields that re-encode to a decodable message
// with the same fields, or fail with a protobuf error (never a panic).
func TestRoundTripRandom(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	wires := []int{wireVarint, wireFixed64, wireBytes, wireFixed32}
	for i := 0; i < 2000; i++ {
		n := r.Intn(8)
		fs := make([]field, n)
		for j := range fs {
			f := field{number: 1 + r.Int63n(maxFieldNumber), wire: wires[r.Intn(4)]}
			switch f.wire {
			case wireVarint, wireFixed64:
				f.value = r.Uint64() >> uint(r.Intn(64))
			case wireFixed32:
				f.value = uint64(r.Uint32())
			case wireBytes:
				f.data = make([]byte, r.Intn(300))
				r.Read(f.data)
			}
			fs[j] = f
		}
		got, err := decodeMessage(encodeMessage(fs))
		if err != nil {
			t.Fatalf("round trip %d: %v", i, err)
		}
		if len(got) != len(fs) {
			t.Fatalf("round trip %d: %d fields, want %d", i, len(got), len(fs))
		}
		for j := range fs {
			if !fieldEqual(got[j], fs[j]) {
				t.Fatalf("round trip %d field %d: %+v, want %+v", i, j, got[j], fs[j])
			}
		}
	}
	for i := 0; i < 20000; i++ {
		b := make([]byte, r.Intn(40))
		r.Read(b)
		fs, err := decodeMessage(b)
		if err != nil {
			if err.kind != "protobuf" || err.offset < 0 || err.offset >= len(b) {
				t.Fatalf("%x: kind %q offset %d", b, err.kind, err.offset)
			}
			continue
		}
		again, err := decodeMessage(encodeMessage(fs))
		if err != nil || !reflect.DeepEqual(normal(again), normal(fs)) {
			t.Fatalf("%x: re-encode changed %+v to %+v (%v)", b, fs, again, err)
		}
	}
}

// normal maps empty payloads to nil so DeepEqual compares content.
func normal(fs []field) []field {
	out := make([]field, len(fs))
	for i, f := range fs {
		if len(f.data) == 0 {
			f.data = nil
		}
		out[i] = f
	}
	return out
}

func FuzzDecode(f *testing.F) {
	for _, g := range goldens {
		f.Add(unhexMust(g.hex))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		fs, err := decodeMessage(b)
		if err != nil {
			return
		}
		again, err := decodeMessage(encodeMessage(fs))
		if err != nil || !reflect.DeepEqual(normal(again), normal(fs)) {
			t.Fatalf("re-encode changed %+v to %+v (%v)", fs, again, err)
		}
	})
}
