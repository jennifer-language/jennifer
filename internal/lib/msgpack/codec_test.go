// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package msgpacklib

import (
	"bytes"
	"encoding/hex"
	"math"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/limits"
)

func unhex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

func decodeHex(t testing.TB, s string) (node, *codecError) {
	t.Helper()
	return decodeAll(unhex(t, s), defaultCaps())
}

func diag(n node) string { return doctree.Diag(n, diagTimestamp) }

var (
	s31  = strings.Repeat("a", 31)
	s32  = strings.Repeat("a", 32)
	s256 = strings.Repeat("a", 256)
	h31  = strings.Repeat("61", 31)
	h32  = strings.Repeat("61", 32)
	h256 = strings.Repeat("61", 256)
	n15  = "[" + strings.TrimSuffix(strings.Repeat("0, ", 15), ", ") + "]"
	n16  = "[" + strings.TrimSuffix(strings.Repeat("0, ", 16), ", ") + "]"
)

// formats walks the spec's format table: each value in its smallest format,
// decoded to the diagnostic and encoded back to the same bytes.
var formats = []struct{ diag, hex string }{
	{"null", "c0"},
	{"false", "c2"},
	{"true", "c3"},
	// positive fixint, uint 8 / 16 / 32 / 64 at each boundary
	{"0", "00"},
	{"127", "7f"},
	{"128", "cc80"},
	{"255", "ccff"},
	{"256", "cd0100"},
	{"65535", "cdffff"},
	{"65536", "ce00010000"},
	{"4294967295", "ceffffffff"},
	{"4294967296", "cf0000000100000000"},
	{"9223372036854775807", "cf7fffffffffffffff"},
	// negative fixint, int 8 / 16 / 32 / 64
	{"-1", "ff"},
	{"-32", "e0"},
	{"-33", "d0df"},
	{"-128", "d080"},
	{"-129", "d1ff7f"},
	{"-32768", "d18000"},
	{"-32769", "d2ffff7fff"},
	{"-2147483648", "d280000000"},
	{"-2147483649", "d3ffffffff7fffffff"},
	{"-9223372036854775808", "d38000000000000000"},
	// float 32 when exact, else float 64
	{"1.5", "ca3fc00000"},
	{"-0.0", "ca80000000"},
	{"Infinity", "ca7f800000"},
	{"NaN", "ca7fc00000"},
	{"1.1", "cb3ff199999999999a"},
	{"1e+300", "cb7e37e43c8800759c"},
	// fixstr, str 8 / 16
	{`""`, "a0"},
	{`"a"`, "a161"},
	{`"` + s31 + `"`, "bf" + h31},
	{`"` + s32 + `"`, "d920" + h32},
	{`"` + s256 + `"`, "da0100" + h256},
	{"\"ü\"", "a2c3bc"},
	// bin 8 / 16
	{"h''", "c400"},
	{"h'010203'", "c403010203"},
	{"h'" + strings.Repeat("00", 256) + "'", "c50100" + strings.Repeat("00", 256)},
	// fixarray, array 16
	{"[]", "90"},
	{"[1, [2, 3]]", "9201920203"},
	{n15, "9f" + strings.Repeat("00", 15)},
	{n16, "dc0010" + strings.Repeat("00", 16)},
	// fixmap, map 16; order kept
	{"{}", "80"},
	{`{"b": 1, "a": 2}`, "82a16201a16102"},
	{`{1: 2, 3: -7, -1: 1}`, "83010203f9ff01"},
	{`{"compact": true, "schema": 0}`, "82a7636f6d70616374c3a6736368656d6100"},
	// timestamp 32 / 64 / 96
	{`timestamp("1970-01-01T00:00:00Z")`, "d6ff00000000"},
	{`timestamp("2013-03-21T20:04:00Z")`, "d6ff514b67b0"},
	{`timestamp("2106-02-07T06:28:15Z")`, "d6ffffffffff"},
	{`timestamp("2013-03-21T20:04:00.5Z")`, "d7ff77359400514b67b0"},
	{`timestamp("2106-02-07T06:28:16Z")`, "d7ff0000000100000000"},
	{`timestamp("1969-12-31T23:59:59Z")`, "c70cff00000000ffffffffffffffff"},
	{`timestamp("1969-12-31T23:59:59.999999999Z")`, "c70cff3b9ac9ffffffffffffffffff"},
	{`timestamp(253402300800, 0)`, "c70cff000000000000003afff44180"},
}

func TestFormats(t *testing.T) {
	for _, c := range formats {
		n, err := decodeHex(t, c.hex)
		if err != nil {
			t.Errorf("%s: decode: %v", c.hex, err)
			continue
		}
		if got := diag(n); got != c.diag {
			t.Errorf("%s: decoded to %s, want %s", c.hex, got, c.diag)
		}
		out, eerr := encodeNode(n)
		if eerr != nil {
			t.Errorf("%s: encode: %v", c.diag, eerr)
			continue
		}
		if got := hex.EncodeToString(out); got != c.hex {
			t.Errorf("%s: encoded to %s, want %s", c.diag, got, c.hex)
		}
	}
}

// TestWiderFormats: values in a wider format than needed decode; encode
// writes the smallest.
func TestWiderFormats(t *testing.T) {
	cases := []struct{ hex, diag, enc string }{
		{"cc01", "1", "01"},
		{"cf0000000000000001", "1", "01"},
		{"d0ff", "-1", "ff"},
		{"d3ffffffffffffffff", "-1", "ff"},
		{"d00a", "10", "0a"},
		{"cb3ff8000000000000", "1.5", "ca3fc00000"},
		{"d90161", `"a"`, "a161"},
		{"db0000000161", `"a"`, "a161"},
		{"c6000000020102", "h'0102'", "c4020102"},
		{"dd0000000101", "[1]", "9101"},
		{"df00000001a16101", `{"a": 1}`, "81a16101"},
		{"de0001a16101", `{"a": 1}`, "81a16101"},
		// A timestamp in any container of the right length.
		{"c704ff514b67b0", `timestamp("2013-03-21T20:04:00Z")`, "d6ff514b67b0"},
		{"d7ff00000000514b67b0", `timestamp("2013-03-21T20:04:00Z")`, "d6ff514b67b0"},
		{"c70cff0000000000000000514b67b0", `timestamp("2013-03-21T20:04:00Z")`, "d6ff514b67b0"},
	}
	for _, c := range cases {
		n, err := decodeHex(t, c.hex)
		if err != nil {
			t.Errorf("%s: decode: %v", c.hex, err)
			continue
		}
		if got := diag(n); got != c.diag {
			t.Errorf("%s: decoded to %s, want %s", c.hex, got, c.diag)
		}
		out, _ := encodeNode(n)
		if got := hex.EncodeToString(out); got != c.enc {
			t.Errorf("%s: encoded to %s, want %s", c.hex, got, c.enc)
		}
	}
}

func TestMalformed(t *testing.T) {
	cases := []struct{ hex, want string }{
		{"cfffffffffffffffff", "uint 64 18446744073709551615 does not fit int64"},
		{"cf8000000000000000", "does not fit int64"},
		{"", "empty input"},
		{"c1", "0xc1 is never used"},
		{"0000", "trailing bytes"},
		{"cc", "unexpected end of input"},
		{"cd01", "unexpected end of input"},
		{"cb3ff0", "unexpected end of input"},
		{"a2c3", "str declares 2 bytes but only 1 remain"},
		{"dbffffffff", "str declares 4294967295 bytes"},
		{"c6ffffffff", "bin declares 4294967295 bytes"},
		{"ddffffffff", "array declares 4294967295 items"},
		{"dfffffffff", "map declares 4294967295 members"},
		{"93", "array declares 3 items"},
		{"9201", "array declares 2 items"},
		{"a2c328", "not valid UTF-8"},
		{"d40100", "unsupported extension type 1"},
		{"d58000ff", "unsupported extension type -128"},
		{"c70005", "unsupported extension type 5"},
		{"d5ff0000", "timestamp extension has 2 data bytes"},
		{"d8ff00000000000000000000000000000000", "timestamp extension has 16 data bytes"},
		{"d7fffffffffc00000000", "nanoseconds 1073741823 exceed 999999999"},
		{"c70cff3b9aca00000000000000000000", "nanoseconds 1000000000 exceed 999999999"},
		{"c70cff00", "ext declares 12 bytes"},
		{"d4", "unexpected end of input"},
		{"82a16101a16102", `duplicate map key "a"`},
		{"8201010102", "duplicate map key 1"},
		{"820101a13101", `both the integer key 1 and the string key "1"`},
		{"81c001", "map key is a nil"},
		{"81c40101", "map key is a bin"},
		{"81ca3f80000001", "map key is a float"},
		{"819001", "map key is a array"},
		{"818001", "map key is a map"},
		{"81d6ff0000000001", "map key is a ext"},
		{"81c101", "0xc1 is never used"},
		{"81cfffffffffffffffff01", "does not fit int64"},
		{"81a2c32801", "not valid UTF-8"},
	}
	for _, c := range cases {
		_, err := decodeHex(t, c.hex)
		if err == nil {
			t.Errorf("%s: decoded, want an error containing %q", c.hex, c.want)
			continue
		}
		if err.limit {
			t.Errorf("%s: a limit error (%v), want malformed", c.hex, err)
		}
		if !strings.Contains(err.msg, c.want) {
			t.Errorf("%s: error %q, want it to contain %q", c.hex, err.msg, c.want)
		}
	}
}

func TestErrorOffset(t *testing.T) {
	_, err := decodeHex(t, "930102c1")
	if err == nil || err.offset != 3 {
		t.Fatalf("got %v, want an error at offset 3", err)
	}
}

func TestLimits(t *testing.T) {
	deep := strings.Repeat("91", limits.MaxNestingDepth+1) + "00"
	_, err := decodeHex(t, deep)
	if err == nil || !err.limit || !strings.Contains(err.msg, "level limit") {
		t.Fatalf("deep: got %v, want a depth limit", err)
	}
	if _, err := decodeHex(t, strings.Repeat("91", limits.MaxNestingDepth)+"00"); err != nil {
		t.Fatalf("depth at the cap: %v", err)
	}
	caps := doctree.DecodeCaps{Depth: 10, Nodes: 5}
	if _, err := decodeAll(unhex(t, "9501020304050607"), caps); err == nil || !err.limit {
		t.Fatalf("budget: got %v, want a limit", err)
	}
	if _, err := decodeAll(unhex(t, "9401020304"), caps); err != nil {
		t.Fatalf("within budget: %v", err)
	}
	if _, err := decodeAll(unhex(t, "83010102020303"), doctree.DecodeCaps{Depth: 10, Nodes: 3}); err == nil || !err.limit {
		t.Fatalf("map budget: got %v, want a limit", err)
	}
}

func TestFloatWidth(t *testing.T) {
	cases := []struct {
		f   float64
		hex string
	}{
		{0.1, "cb3fb999999999999a"},
		{float64(float32(0.1)), "ca3dcccccd"},
		{math.SmallestNonzeroFloat64, "cb0000000000000001"},
		{math.Inf(-1), "caff800000"},
	}
	for _, c := range cases {
		out, _ := encodeNode(doctree.Float(c.f))
		if got := hex.EncodeToString(out); got != c.hex {
			t.Errorf("%v: %s, want %s", c.f, got, c.hex)
		}
	}
}

// A decoded instant outside the time.Time range is a data error, "msgpack".
func TestInstantOutOfRange(t *testing.T) {
	for _, h := range []string{"c70cff000000007fffffffffffffff"} {
		n, derr := decodeHex(t, h)
		if derr != nil {
			t.Fatalf("%s: %v", h, derr)
		}
		if _, err := asTime(n); dataerr.KindOf(err) != ErrorKind {
			t.Errorf("%s: %v: kind %q, want %q", h, err, dataerr.KindOf(err), ErrorKind)
		}
	}
}

// FuzzDecode: whatever decodes re-encodes, and that encoding decodes to the
// same value and encodes to the same bytes.
func FuzzDecode(f *testing.F) {
	for _, c := range formats {
		f.Add(unhex(f, c.hex))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		caps := doctree.DecodeCaps{Depth: 64, Nodes: 10000}
		n, err := decodeAll(b, caps)
		if err != nil {
			return
		}
		out, eerr := encodeNode(n)
		if eerr != nil {
			t.Fatalf("encode of a decoded value: %v", eerr)
		}
		if len(out) > len(b) {
			t.Fatalf("encoding %x is longer than the input %x", out, b)
		}
		n2, err := decodeAll(out, caps)
		if err != nil {
			t.Fatalf("re-decode of %x: %v", out, err)
		}
		if diag(n) != diag(n2) {
			t.Fatalf("round trip changed %s to %s", diag(n), diag(n2))
		}
		out2, _ := encodeNode(n2)
		if !bytes.Equal(out, out2) {
			t.Fatalf("not stable: %x then %x", out, out2)
		}
	})
}
