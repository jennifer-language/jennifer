// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package cborlib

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

// appendixA are the RFC 8949 Appendix A examples this library maps, with
// their diagnostic notation. Each decodes to the diagnostic and, being in
// preferred serialization with sorted keys, encodes back to the same bytes.
var appendixA = []struct{ diag, hex string }{
	{"0", "00"},
	{"1", "01"},
	{"10", "0a"},
	{"23", "17"},
	{"24", "1818"},
	{"25", "1819"},
	{"100", "1864"},
	{"1000", "1903e8"},
	{"1000000", "1a000f4240"},
	{"1000000000000", "1b000000e8d4a51000"},
	{"-1", "20"},
	{"-10", "29"},
	{"-100", "3863"},
	{"-1000", "3903e7"},
	{"0.0", "f90000"},
	{"-0.0", "f98000"},
	{"1.0", "f93c00"},
	{"1.1", "fb3ff199999999999a"},
	{"1.5", "f93e00"},
	{"65504.0", "f97bff"},
	{"100000.0", "fa47c35000"},
	{"3.4028234663852886e+38", "fa7f7fffff"},
	{"1e+300", "fb7e37e43c8800759c"},
	{"5.960464477539063e-8", "f90001"},
	{"0.00006103515625", "f90400"},
	{"-4.0", "f9c400"},
	{"-4.1", "fbc010666666666666"},
	{"Infinity", "f97c00"},
	{"NaN", "f97e00"},
	{"-Infinity", "f9fc00"},
	{"false", "f4"},
	{"true", "f5"},
	{"null", "f6"},
	{`0("2013-03-21T20:04:00Z")`, "c074323031332d30332d32315432303a30343a30305a"},
	{"1(1363896240)", "c11a514b67b0"},
	{"1(1363896240.5)", "c1fb41d452d9ec200000"},
	{"h''", "40"},
	{"h'01020304'", "4401020304"},
	{`""`, "60"},
	{`"a"`, "6161"},
	{`"IETF"`, "6449455446"},
	{`"\"\\"`, "62225c"},
	{"\"ü\"", "62c3bc"},
	{"\"水\"", "63e6b0b4"},
	{"\"\U00010151\"", "64f0908591"},
	{"[]", "80"},
	{"[1, 2, 3]", "83010203"},
	{"[1, [2, 3], [4, 5]]", "8301820203820405"},
	{"[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25]",
		"98190102030405060708090a0b0c0d0e0f101112131415161718181819"},
	{"{}", "a0"},
	{"{1: 2, 3: 4}", "a201020304"},
	{`{"a": 1, "b": [2, 3]}`, "a26161016162820203"},
	{`["a", {"b": "c"}]`, "826161a161626163"},
	{`{"a": "A", "b": "B", "c": "C", "d": "D", "e": "E"}`, "a56161614161626142616361436164614461656145"},
}

func TestAppendixA(t *testing.T) {
	for _, c := range appendixA {
		n, err := decodeHex(t, c.hex)
		if err != nil {
			t.Errorf("%s: decode: %v", c.hex, err)
			continue
		}
		if got := doctree.Diag(n, diagDatetime); got != c.diag {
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

// TestAppendixADecodeOnly: the Appendix A items in a non-preferred form
// (wider floats, indefinite lengths) decode to the value; encode writes its
// preferred, definite form.
func TestAppendixADecodeOnly(t *testing.T) {
	cases := []struct{ hex, diag, enc string }{
		{"fa7f800000", "Infinity", "f97c00"},
		{"fa7fc00000", "NaN", "f97e00"},
		{"faff800000", "-Infinity", "f9fc00"},
		{"fb7ff0000000000000", "Infinity", "f97c00"},
		{"fb7ff8000000000000", "NaN", "f97e00"},
		{"fbfff0000000000000", "-Infinity", "f9fc00"},
		{"5f42010243030405ff", "h'0102030405'", "450102030405"},
		{"7f657374726561646d696e67ff", `"streaming"`, "6973747265616d696e67"},
		{"9fff", "[]", "80"},
		{"d9d9f700", "0", "00"},
		{"d9d9f782010a", "[1, 10]", "82010a"},
		{"9f018202039f0405ffff", "[1, [2, 3], [4, 5]]", "8301820203820405"},
		{"9f01820203820405ff", "[1, [2, 3], [4, 5]]", "8301820203820405"},
		{"83018202039f0405ff", "[1, [2, 3], [4, 5]]", "8301820203820405"},
		{"83019f0203ff820405", "[1, [2, 3], [4, 5]]", "8301820203820405"},
		{"9f0102030405060708090a0b0c0d0e0f101112131415161718181819ff",
			"[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25]",
			"98190102030405060708090a0b0c0d0e0f101112131415161718181819"},
		{"bf61610161629f0203ffff", `{"a": 1, "b": [2, 3]}`, "a26161016162820203"},
		{"826161bf61626163ff", `["a", {"b": "c"}]`, "826161a161626163"},
		// Keys sort by their encoded bytes: "Amt" before "Fun".
		{"bf6346756ef563416d7421ff", `{"Fun": true, "Amt": -2}`, "a263416d74216346756ef5"},
		// Bignums within int64 become plain integers.
		{"c2487fffffffffffffff", "9223372036854775807", "1b7fffffffffffffff"},
		{"c3487fffffffffffffff", "-9223372036854775808", "3b7fffffffffffffff"},
		{"c2420001", "1", "01"},
		{"c240", "0", "00"},
		// Non-shortest heads decode.
		{"1b0000000000000001", "1", "01"},
		{"f93c00", "1.0", "f93c00"},
	}
	for _, c := range cases {
		n, err := decodeHex(t, c.hex)
		if err != nil {
			t.Errorf("%s: decode: %v", c.hex, err)
			continue
		}
		if got := doctree.Diag(n, diagDatetime); got != c.diag {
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
		// Appendix A items outside what the library maps.
		{"1bffffffffffffffff", "does not fit int64"},
		{"c249010000000000000000", "bignum does not fit int64"},
		{"3bffffffffffffffff", "does not fit int64"},
		{"c349010000000000000000", "bignum does not fit int64"},
		{"c2488000000000000000", "bignum does not fit int64"},
		{"f7", "undefined"},
		{"f0", "unsupported simple value 16"},
		{"f8ff", "unsupported simple value 255"},
		{"d74401020304", "unsupported tag 23"},
		{"d818456449455446", "unsupported tag 24"},
		{"d82076687474703a2f2f7777772e6578616d706c652e636f6d", "unsupported tag 32"},
		{"d9d9f7d9d9f700", "tag 55799 (self-describe) is only allowed at the start"},
		{"81d9d9f700", "tag 55799 (self-describe) is only allowed at the start"},
		// Not well-formed.
		{"", "empty input"},
		{"18", "unexpected end of input"},
		{"1a0000", "unexpected end of input"},
		{"1c", "reserved additional information 28"},
		{"5d", "reserved additional information 29"},
		{"fe", "reserved additional information 30"},
		{"1f", "not valid for major type 0"},
		{"3f", "not valid for major type 1"},
		{"df", "not valid for major type 6"},
		{"ff", "unexpected break code"},
		{"f818", "not well-formed"},
		{"0000", "trailing bytes"},
		{"62c3", "declares 2 bytes but only 1 bytes remain"},
		{"5bffffffffffffffff", "declares 18446744073709551615 bytes"},
		{"9bffffffffffffffff", "declares 18446744073709551615 items"},
		{"bbffffffffffffffff", "map declares 18446744073709551615 members"},
		{"9a7fffffff00", "declares 2147483647 items"},
		{"83", "declares 3 items"},
		{"9f01", "unexpected end of input"},
		{"bf6161ff", "ends after a key with no value"},
		{"5f4101", "unexpected end of input"},
		{"5f6161ff", "chunk must be a definite-length byte string"},
		{"7f5f41ffff", "chunk must be a definite-length text string"},
		{"7f7f6161ffff", "chunk must be a definite-length text string"},
		// Invalid UTF-8: a whole string, and a code point split across chunks.
		{"62c328", "not valid UTF-8"},
		{"7f61c361bcff", "not valid UTF-8"},
		// Keys.
		{"a2616101616102", `duplicate map key "a"`},
		{"a201010102", "duplicate map key 1"},
		{"a20101613101", `both the integer key 1 and the string key "1"`},
		{"a1f601", "map key is a simple value or float"},
		{"a1410101", "map key is a byte string"},
		{"a1800101", "map key is a array"},
		{"a1c06161", "map key is a tag"},
		{"a11bffffffffffffffff01", "does not fit int64"},
		// Tag contents.
		{"c001", "tag 0 (date/time text) must enclose a text string"},
		{"c06161", "is not an RFC 3339 date/time"},
		{"c16161", "tag 1 (epoch date/time) must enclose an integer or a float"},
		{"c1f97c00", "non-finite float"},
		{"c26161", "tag 2 (bignum) must enclose a byte string"},
		{"c1c11a514b67b0", "must enclose an integer or a float, got a tag"},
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
	_, err := decodeHex(t, "830102f7")
	if err == nil || err.offset != 3 {
		t.Fatalf("got %v, want an error at offset 3", err)
	}
}

func TestLimits(t *testing.T) {
	deep := strings.Repeat("81", limits.MaxNestingDepth+1) + "00"
	_, err := decodeHex(t, deep)
	if err == nil || !err.limit || !strings.Contains(err.msg, "level limit") {
		t.Fatalf("deep: got %v, want a depth limit", err)
	}
	ok := strings.Repeat("81", limits.MaxNestingDepth) + "00"
	if _, err := decodeHex(t, ok); err != nil {
		t.Fatalf("depth at the cap: %v", err)
	}
	// Indefinite nesting counts the same.
	_, err = decodeHex(t, strings.Repeat("9f", limits.MaxNestingDepth+1))
	if err == nil || !err.limit {
		t.Fatalf("indefinite deep: got %v, want a limit", err)
	}
	// Node budget: a definite array declaring more items than the budget
	// allows is refused before allocation; an indefinite one at the count.
	caps := doctree.DecodeCaps{Depth: 10, Nodes: 5}
	if _, err := decodeAll(unhex(t, "8501020304050607"), caps); err == nil || !err.limit {
		t.Fatalf("budget: got %v, want a limit", err)
	}
	if _, err := decodeAll(unhex(t, "9f0102030405ff"), caps); err == nil || !err.limit {
		t.Fatalf("indefinite budget: got %v, want a limit", err)
	}
	if _, err := decodeAll(unhex(t, "8401020304"), caps); err != nil {
		t.Fatalf("within budget: %v", err)
	}
	if _, err := decodeAll(unhex(t, "a301010202030304"), doctree.DecodeCaps{Depth: 10, Nodes: 3}); err == nil || !err.limit {
		t.Fatalf("map budget: got %v, want a limit", err)
	}
}

func TestIntKeys(t *testing.T) {
	// A COSE key: {1: 2, 3: -7, -1: 1}.
	n, err := decodeHex(t, "a3010203262001")
	if err != nil {
		t.Fatal(err)
	}
	if got := doctree.Diag(n, diagDatetime); got != "{1: 2, 3: -7, -1: 1}" {
		t.Fatalf("diag %s", got)
	}
	v, werr := doctree.Resolve("t", n, "/-1")
	if werr != nil || v.IntVal() != 1 {
		t.Fatalf("/-1: %v %v", v, werr)
	}
	out, _ := encodeNode(n)
	// Sorted by encoded key: 01, 03, 20.
	if got := hex.EncodeToString(out); got != "a3010203262001" {
		t.Fatalf("encode %s", got)
	}
	// Mixed keys sort by encoded bytes: integers before text.
	n, err = decodeHex(t, "a26161010102")
	if err != nil {
		t.Fatal(err)
	}
	out, _ = encodeNode(n)
	if got := hex.EncodeToString(out); got != "a20102616101" {
		t.Fatalf("mixed encode %s", got)
	}
	// SetIntKey refuses a string key of the same text and replaces an int key.
	m := doctree.Map([]string{"1"}, []node{doctree.Int(5)})
	if _, err := doctree.SetIntKey("t", m, nil, 1, doctree.Int(6)); err == nil {
		t.Fatal("SetIntKey over a string key: want an error")
	}
	n, _ = decodeHex(t, "a10102")
	n2, serr := doctree.SetIntKey("t", n, nil, 1, doctree.Int(9))
	if serr != nil || doctree.Diag(n2, diagDatetime) != "{1: 9}" {
		t.Fatalf("SetIntKey replace: %v %s", serr, doctree.Diag(n2, diagDatetime))
	}
	if n.Equal(m) {
		t.Fatal("{1: 2} must not equal {\"1\": 5}")
	}
	if doctree.Map([]string{"1"}, []node{doctree.Int(2)}).Equal(n) {
		t.Fatal(`{"1": 2} must not equal {1: 2}`)
	}
}

func TestFloatWidths(t *testing.T) {
	cases := []struct {
		f   float64
		hex string
	}{
		{0.5, "f93800"},
		{-65504, "f9fbff"},
		{65536, "fa47800000"},
		{math.SmallestNonzeroFloat32, "fa00000001"},
		{6.103515625e-05 / 2, "f90200"},
		{1.0 / 3, "fb3fd5555555555555"},
		{float64(float32(0.1)), "fa3dcccccd"},
		{math.Float64frombits(0x7ff8000000000001), "f97e00"},
	}
	for _, c := range cases {
		out, _ := encodeNode(doctree.Float(c.f))
		if got := hex.EncodeToString(out); got != c.hex {
			t.Errorf("%v: %s, want %s", c.f, got, c.hex)
		}
	}
	// Every half value round-trips through its own encoding.
	for h := 0; h < 1<<16; h++ {
		f := halfToFloat(uint16(h))
		got, ok := floatToHalf(f)
		if !ok {
			t.Fatalf("half %04x (%v) not recognised as a half", h, f)
		}
		if math.IsNaN(f) {
			continue
		}
		if got != uint16(h) {
			t.Fatalf("half %04x (%v) encoded as %04x", h, f, got)
		}
	}
}

func TestEncodeInvalidUTF8(t *testing.T) {
	if _, err := encodeNode(doctree.String("\xff")); err == nil {
		t.Fatal("want an error for invalid UTF-8 text")
	}
}

// A decoded instant outside the time.Time range is a data error, "cbor".
func TestInstantOutOfRange(t *testing.T) {
	for _, h := range []string{"c11b7fffffffffffffff", "c1fb7e37e43c8800759c"} {
		n, derr := decodeHex(t, h)
		if derr != nil {
			t.Fatalf("%s: %v", h, derr)
		}
		if _, err := asTime(n); dataerr.KindOf(err) != ErrorKind {
			t.Errorf("%s: %v: kind %q, want %q", h, err, dataerr.KindOf(err), ErrorKind)
		}
	}
}

// FuzzDecode: whatever decodes re-encodes deterministically, and that
// encoding decodes to an equal value and encodes to the same bytes.
func FuzzDecode(f *testing.F) {
	for _, c := range appendixA {
		f.Add(unhex(f, c.hex))
	}
	f.Add(unhex(f, "bf6346756ef563416d7421ff"))
	f.Add(unhex(f, "a3010203262001"))
	f.Add(unhex(f, "5f42010243030405ff"))
	f.Fuzz(func(t *testing.T, b []byte) {
		n, err := decodeAll(b, doctree.DecodeCaps{Depth: 64, Nodes: 10000})
		if err != nil {
			return
		}
		out, eerr := encodeNode(n)
		if eerr != nil {
			t.Fatalf("encode of a decoded value: %v", eerr)
		}
		n2, err := decodeAll(out, doctree.DecodeCaps{Depth: 64, Nodes: 10000})
		if err != nil {
			t.Fatalf("re-decode of %x: %v", out, err)
		}
		if !sameNode(n, n2) {
			t.Fatalf("round trip changed %s to %s", doctree.Diag(n, diagDatetime), doctree.Diag(n2, diagDatetime))
		}
		out2, _ := encodeNode(n2)
		if !bytes.Equal(out, out2) {
			t.Fatalf("not deterministic: %x then %x", out, out2)
		}
	})
}

// sameNode is Equal with NaN equal to itself and floats compared by bits
// (so -0.0 differs from 0.0), map members matched by key and key kind.
func sameNode(a, b node) bool {
	if a.Kind() != b.Kind() {
		return false
	}
	switch a.Kind() {
	case doctree.KindFloat:
		return math.Float64bits(a.FloatVal()) == math.Float64bits(b.FloatVal()) ||
			(math.IsNaN(a.FloatVal()) && math.IsNaN(b.FloatVal()))
	case doctree.KindList:
		if a.Len() != b.Len() {
			return false
		}
		for i := 0; i < a.Len(); i++ {
			if !sameNode(a.Elem(i), b.Elem(i)) {
				return false
			}
		}
		return true
	case doctree.KindMap:
		if a.Len() != b.Len() {
			return false
		}
		for i := 0; i < a.Len(); i++ {
			j := b.Find(a.Key(i))
			if j < 0 || a.IntKey(i) != b.IntKey(j) || !sameNode(a.Elem(i), b.Elem(j)) {
				return false
			}
		}
		return true
	}
	return a.Equal(b)
}
