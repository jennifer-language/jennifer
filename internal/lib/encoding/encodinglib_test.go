// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package encodinglib

import (
	"bytes"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// callFn invokes a builtin with the given Values, returning the
// result Value. Failure shape: t.Fatal so individual cases stay tidy.
func callFn(t *testing.T, fn runtime.Builtin, args ...runtime.Value) runtime.Value {
	t.Helper()
	v, err := fn(runtime.BuiltinCtx{}, args)
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	return v
}

// expectErr invokes a builtin expecting an error and returns the
// error message for substring checks.
func expectErr(t *testing.T, fn runtime.Builtin, args ...runtime.Value) string {
	t.Helper()
	_, err := fn(runtime.BuiltinCtx{}, args)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	return err.Error()
}

// ----- introspection ------------------------------------------------

func TestIsAscii(t *testing.T) {
	if v := callFn(t, isAsciiFn, runtime.BytesVal([]byte("hello"))); v.Bool() != true {
		t.Errorf(`isAscii("hello") = %v, want true`, v.Bool())
	}
	if v := callFn(t, isAsciiFn, runtime.BytesVal([]byte{0x80})); v.Bool() != false {
		t.Errorf(`isAscii(0x80) = %v, want false`, v.Bool())
	}
	if v := callFn(t, isAsciiFn, runtime.BytesVal(nil)); v.Bool() != true {
		t.Errorf(`isAscii(empty) = %v, want true`, v.Bool())
	}
}

func TestLenBytesVsLenRunes(t *testing.T) {
	// "café" is 5 UTF-8 bytes (c, a, f, 0xC3 0xA9) but 4 runes.
	bytesVal := callFn(t, lenBytesFn, runtime.StringVal("café"))
	if bytesVal.Int() != 5 {
		t.Errorf(`lenBytes("café") = %d, want 5`, bytesVal.Int())
	}
	runesVal := callFn(t, lenRunesFn, runtime.BytesVal([]byte("café")))
	if runesVal.Int() != 4 {
		t.Errorf(`lenRunes("café".bytes) = %d, want 4`, runesVal.Int())
	}
}

func TestLenRunesRejectsInvalidUTF8(t *testing.T) {
	msg := expectErr(t, lenRunesFn, runtime.BytesVal([]byte{0xFF, 0xFE}))
	if !strings.Contains(msg, "valid UTF-8") {
		t.Errorf("err does not mention UTF-8 validity: %v", msg)
	}
}

// ----- toText / fromText (hex, base64, base64-url) ------------------

func TestToTextHexRoundTrip(t *testing.T) {
	enc := callFn(t, toTextFn, runtime.StringVal("hex"), runtime.BytesVal([]byte{0xDE, 0xAD, 0xBE, 0xEF}))
	if enc.Str() != "deadbeef" {
		t.Errorf("hex got %q, want %q", enc.Str(), "deadbeef")
	}
	dec := callFn(t, fromTextFn, runtime.StringVal("hex"), runtime.StringVal("DEADBEEF"))
	if !bytes.Equal(dec.Bytes(), []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Errorf("fromText hex (uppercase) = %x, want deadbeef", dec.Bytes())
	}
}

func TestToTextEmptyRoundTrip(t *testing.T) {
	for _, fmtName := range []string{"hex", "base64", "base64-url", "quoted-printable"} {
		enc := callFn(t, toTextFn, runtime.StringVal(fmtName), runtime.BytesVal(nil))
		if enc.Str() != "" {
			t.Errorf("toText(%q, empty) = %q, want empty", fmtName, enc.Str())
		}
		dec := callFn(t, fromTextFn, runtime.StringVal(fmtName), runtime.StringVal(""))
		if len(dec.Bytes()) != 0 {
			t.Errorf("fromText(%q, empty) = %x, want empty", fmtName, dec.Bytes())
		}
	}
}

func TestBase32Ascii85Z85RoundTrip(t *testing.T) {
	src := []byte("Hello, World") // 12 bytes - also a valid z85 length (multiple of 4)
	for _, f := range []string{"base32", "base32-hex", "ascii85", "z85"} {
		enc := callFn(t, toTextFn, runtime.StringVal(f), runtime.BytesVal(src))
		dec := callFn(t, fromTextFn, runtime.StringVal(f), runtime.StringVal(enc.Str()))
		if string(dec.Bytes()) != string(src) {
			t.Errorf("%s round-trip: got %q, want %q", f, dec.Bytes(), src)
		}
	}
}

func TestZ85CanonicalVector(t *testing.T) {
	// The RFC 32 canonical test vector.
	in := []byte{0x86, 0x4F, 0xD2, 0x6F, 0xB5, 0x59, 0xF7, 0x5B}
	enc := callFn(t, toTextFn, runtime.StringVal("z85"), runtime.BytesVal(in))
	if enc.Str() != "HelloWorld" {
		t.Errorf("z85(RFC 32 vector) = %q, want %q", enc.Str(), "HelloWorld")
	}
	dec := callFn(t, fromTextFn, runtime.StringVal("z85"), runtime.StringVal("HelloWorld"))
	if !bytes.Equal(dec.Bytes(), in) {
		t.Errorf("z85 decode = % x, want % x", dec.Bytes(), in)
	}
}

func TestZ85Errors(t *testing.T) {
	// encode: input length must be a multiple of 4
	if _, err := toTextFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal("z85"), runtime.BytesVal([]byte("abc"))}); err == nil {
		t.Error("z85 encode of 3 bytes should error")
	}
	// decode: input length must be a multiple of 5
	if _, err := fromTextFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal("z85"), runtime.StringVal("abcd")}); err == nil {
		t.Error("z85 decode of 4 chars should error")
	}
	// decode: character outside the z85 alphabet (space)
	if _, err := fromTextFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal("z85"), runtime.StringVal("Hello Worl")}); err == nil {
		t.Error("z85 decode with an invalid character should error")
	}
}

func TestToTextQuotedPrintable(t *testing.T) {
	// RFC 2045: `=` -> `=3D`, printable ASCII stays literal, 8-bit bytes -> `=XX`.
	in := []byte("a = caf\xc3\xa9") // "a = café" (é is UTF-8 C3 A9)
	enc := callFn(t, toTextFn, runtime.StringVal("quoted-printable"), runtime.BytesVal(in))
	if enc.Str() != "a =3D caf=C3=A9" {
		t.Errorf("QP encode = %q, want %q", enc.Str(), "a =3D caf=C3=A9")
	}
	dec := callFn(t, fromTextFn, runtime.StringVal("quoted-printable"), runtime.StringVal(enc.Str()))
	if string(dec.Bytes()) != string(in) {
		t.Errorf("QP round-trip = %q, want %q", dec.Bytes(), in)
	}
	// format names are exact (strict): a non-canonical spelling errors,
	// unlike the charset codec names, which normalise.
	if _, err := toTextFn(runtime.BuiltinCtx{},
		[]runtime.Value{runtime.StringVal("QUOTED_PRINTABLE"), runtime.BytesVal(in)}); err == nil {
		t.Error("expected an error for a non-canonical format name (formats are exact)")
	}
}

func TestToTextQuotedPrintableSoftWrap(t *testing.T) {
	// A long all-printable run is soft-wrapped to <= 76 columns, and decode
	// unwinds the `=`+CRLF soft breaks back to the original bytes.
	in := bytes.Repeat([]byte("a"), 200)
	enc := callFn(t, toTextFn, runtime.StringVal("quoted-printable"), runtime.BytesVal(in))
	for _, line := range strings.Split(enc.Str(), "\r\n") {
		if len(line) > 76 {
			t.Errorf("QP line exceeds 76 columns: %d (%q)", len(line), line)
		}
	}
	dec := callFn(t, fromTextFn, runtime.StringVal("quoted-printable"), runtime.StringVal(enc.Str()))
	if !bytes.Equal(dec.Bytes(), in) {
		t.Error("QP soft-wrap did not round-trip")
	}
}

func TestFromTextHexRejectsOddLength(t *testing.T) {
	msg := expectErr(t, fromTextFn, runtime.StringVal("hex"), runtime.StringVal("abc"))
	if !strings.Contains(msg, "encoding.fromText") {
		t.Errorf("err lacks fn name: %v", msg)
	}
}

func TestToTextBase64StandardRoundTrip(t *testing.T) {
	// "Hello" -> "SGVsbG8=" (RFC 4648 standard).
	enc := callFn(t, toTextFn, runtime.StringVal("base64"), runtime.BytesVal([]byte("Hello")))
	if enc.Str() != "SGVsbG8=" {
		t.Errorf("base64 got %q, want SGVsbG8=", enc.Str())
	}
	dec := callFn(t, fromTextFn, runtime.StringVal("base64"), runtime.StringVal("SGVsbG8="))
	if string(dec.Bytes()) != "Hello" {
		t.Errorf("fromText base64 got %q, want Hello", string(dec.Bytes()))
	}
}

// TestBase64UrlSafeDistinguishes confirms the format string routes to
// the right alphabet. Input bytes 0xFF 0xFE produce different strings
// under the two variants because the standard alphabet uses `+` and
// `/` while url-safe uses `-` and `_`.
func TestBase64UrlSafeDistinguishes(t *testing.T) {
	input := []byte{0xFF, 0xFE}
	std := callFn(t, toTextFn, runtime.StringVal("base64"), runtime.BytesVal(input)).Str()
	url := callFn(t, toTextFn, runtime.StringVal("base64-url"), runtime.BytesVal(input)).Str()
	if std == url {
		t.Fatalf("standard and url-safe produced same output: %q", std)
	}
	if !strings.ContainsAny(std, "+/") {
		t.Errorf("standard output %q missing +/ chars", std)
	}
	if strings.ContainsAny(url, "+/") {
		t.Errorf("url-safe output %q contains +/", url)
	}
	dec := callFn(t, fromTextFn, runtime.StringVal("base64-url"), runtime.StringVal(url))
	if !bytes.Equal(dec.Bytes(), input) {
		t.Errorf("url-safe round-trip mismatch: %x vs %x", dec.Bytes(), input)
	}
}

func TestToTextUnknownFormat(t *testing.T) {
	msg := expectErr(t, toTextFn, runtime.StringVal("morse"), runtime.BytesVal(nil))
	if !strings.Contains(msg, `unknown text format "morse"`) {
		t.Errorf("err does not name the bad format: %v", msg)
	}
}

// ----- codec table --------------------------------------------------

func TestCodecsLists(t *testing.T) {
	v := callFn(t, codecsFn)
	if v.Kind != runtime.KindList {
		t.Fatalf("codecs() = %v", v)
	}
	// The Unicode forms lead the list, then the two hand-written codecs;
	// the generated ISO-8859 / Windows codecs follow, in registration order.
	head := []string{"utf-8", "utf-16", "utf-16le", "utf-16be", "utf-32", "utf-32le", "utf-32be",
		"ascii", "ebcdic", "iso-8859-1", "iso-8859-2"}
	if len(v.List()) < len(head) {
		t.Fatalf("codecs() returned %d entries", len(v.List()))
	}
	for i, s := range head {
		if v.List()[i].Str() != s {
			t.Errorf("codecs()[%d] = %q, want %q", i, v.List()[i].Str(), s)
		}
	}
}

func TestISO885915(t *testing.T) {
	// Latin-9: EURO at 0xA4, and Latin-1 code points elsewhere unchanged
	// (e.g. é at 0xE9).
	enc := callFn(t, encodeFn, runtime.StringVal("iso-8859-15"), runtime.StringVal("€é"))
	if len(enc.Bytes()) != 2 || enc.Bytes()[0] != 0xA4 || enc.Bytes()[1] != 0xE9 {
		t.Errorf("iso-8859-15 encode = % x, want a4 e9", enc.Bytes())
	}
	dec := callFn(t, decodeFn, runtime.StringVal("iso-8859-15"), runtime.BytesVal([]byte{0xA4, 0xE9}))
	if dec.Str() != "€é" {
		t.Errorf("iso-8859-15 decode = %q, want euro+e-acute", dec.Str())
	}
}

func TestGeneratedCodecs(t *testing.T) {
	// Spot-check generated tables against known Unicode mappings.
	cases := []struct {
		codec string
		b     byte
		want  string
	}{
		{"iso-8859-2", 0xA1, "Ą"},   // LATIN CAPITAL LETTER A WITH OGONEK
		{"iso-8859-7", 0xC1, "Α"},   // GREEK CAPITAL LETTER ALPHA
		{"windows-1251", 0xC0, "А"}, // CYRILLIC CAPITAL LETTER A
	}
	for _, tc := range cases {
		dec := callFn(t, decodeFn, runtime.StringVal(tc.codec), runtime.BytesVal([]byte{tc.b}))
		if dec.Str() != tc.want {
			t.Errorf("%s 0x%02X = %q, want %q", tc.codec, tc.b, dec.Str(), tc.want)
		}
	}
	// 7 Unicode forms + 4 base codecs + iso-8859-15 + 21 generated + macintosh = 34.
	if list := callFn(t, codecsFn); len(list.List()) != 34 {
		t.Errorf("codec count = %d, want 34", len(list.List()))
	}
}

func TestCodecNamesAreExact(t *testing.T) {
	// The canonical names resolve...
	for _, name := range []string{"ascii", "iso-8859-1", "windows-1252", "ebcdic"} {
		c, ok := lookupCodec(name)
		if !ok {
			t.Errorf("canonical %q not found", name)
			continue
		}
		if c.canonical != name {
			t.Errorf("%q -> %q", name, c.canonical)
		}
	}
	// ...and nothing else does: no case-folding, no separator-stripping, no
	// IANA aliases. Strict, unlike a general charset library.
	for _, bad := range []string{"ASCII", "latin-1", "us-ascii", "latin_1", "ISO-8859-1", "iso88591", "cp1252", "MS 1252", "IBM-1047"} {
		if _, ok := lookupCodec(bad); ok {
			t.Errorf("%q resolved, but codec names are exact-match only", bad)
		}
	}
}

func TestEncodeDecodeAsciiRoundTrip(t *testing.T) {
	enc := callFn(t, encodeFn, runtime.StringVal("ascii"), runtime.StringVal("hello"))
	if !bytes.Equal(enc.Bytes(), []byte("hello")) {
		t.Errorf("encode ascii: %x", enc.Bytes())
	}
	dec := callFn(t, decodeFn, runtime.StringVal("ascii"), runtime.BytesVal([]byte("hello")))
	if dec.Str() != "hello" {
		t.Errorf("decode ascii: %q", dec.Str())
	}
}

func TestAsciiRejectsHighRune(t *testing.T) {
	msg := expectErr(t, encodeFn, runtime.StringVal("ascii"), runtime.StringVal("café"))
	if !strings.Contains(msg, "ASCII") {
		t.Errorf("err lacks ASCII mention: %v", msg)
	}
}

func TestAsciiRejectsHighByteOnDecode(t *testing.T) {
	msg := expectErr(t, decodeFn, runtime.StringVal("ascii"), runtime.BytesVal([]byte{'h', 'i', 0xE9}))
	if !strings.Contains(msg, "ASCII") {
		t.Errorf("err lacks ASCII mention: %v", msg)
	}
}

func TestLatin1RoundTrip(t *testing.T) {
	// "café" -> 0x63 0x61 0x66 0xE9 in Latin-1.
	enc := callFn(t, encodeFn, runtime.StringVal("iso-8859-1"), runtime.StringVal("café"))
	if !bytes.Equal(enc.Bytes(), []byte{0x63, 0x61, 0x66, 0xE9}) {
		t.Errorf("encode latin-1: %x", enc.Bytes())
	}
	dec := callFn(t, decodeFn, runtime.StringVal("iso-8859-1"), runtime.BytesVal([]byte{0x63, 0x61, 0x66, 0xE9}))
	if dec.Str() != "café" {
		t.Errorf("decode latin-1: %q", dec.Str())
	}
}

func TestLatin1RejectsBmpRune(t *testing.T) {
	// € has no byte in ISO-8859-1; encode errors, naming the codec and rune.
	msg := expectErr(t, encodeFn, runtime.StringVal("iso-8859-1"), runtime.StringVal("€100"))
	if !strings.Contains(msg, "iso-8859-1") || !strings.Contains(msg, "U+20AC") {
		t.Errorf("err lacks codec/rune mention: %v", msg)
	}
}

func TestWindows1252EuroDecode(t *testing.T) {
	// 0x80 in Windows-1252 is EURO SIGN; same byte in Latin-1 is a
	// C1 control char. This is the textbook reason the two codecs
	// are distinct.
	dec := callFn(t, decodeFn, runtime.StringVal("windows-1252"), runtime.BytesVal([]byte{0x80, '1', '0', '0'}))
	if dec.Str() != "€100" {
		t.Errorf("decode 0x80 = %q, want €100", dec.Str())
	}
	enc := callFn(t, encodeFn, runtime.StringVal("windows-1252"), runtime.StringVal("€100"))
	if !bytes.Equal(enc.Bytes(), []byte{0x80, '1', '0', '0'}) {
		t.Errorf("encode €100 = %x", enc.Bytes())
	}
}

func TestWindows1252UndefinedByte(t *testing.T) {
	// 0x81 is one of the five canonical-undefined positions.
	msg := expectErr(t, decodeFn, runtime.StringVal("windows-1252"), runtime.BytesVal([]byte{0x81}))
	if !strings.Contains(msg, "no mapping") {
		t.Errorf("err lacks mapping language: %v", msg)
	}
}

func TestEbcdicHelloRoundTrip(t *testing.T) {
	// EBCDIC IBM-1047: "Hello" = 0xC8 0x85 0x93 0x93 0x96
	enc := callFn(t, encodeFn, runtime.StringVal("ebcdic"), runtime.StringVal("Hello"))
	want := []byte{0xC8, 0x85, 0x93, 0x93, 0x96}
	if !bytes.Equal(enc.Bytes(), want) {
		t.Errorf("encode Hello -> %x, want %x", enc.Bytes(), want)
	}
	dec := callFn(t, decodeFn, runtime.StringVal("ebcdic"), runtime.BytesVal(want))
	if dec.Str() != "Hello" {
		t.Errorf("decode = %q", dec.Str())
	}
}

func TestEbcdicLatin1Range(t *testing.T) {
	// EBCDIC IBM-1047 covers Latin-1 so "café" must round-trip.
	enc := callFn(t, encodeFn, runtime.StringVal("ebcdic"), runtime.StringVal("café"))
	dec := callFn(t, decodeFn, runtime.StringVal("ebcdic"), runtime.BytesVal(enc.Bytes()))
	if dec.Str() != "café" {
		t.Errorf("ebcdic café round-trip: enc=%x dec=%q", enc.Bytes(), dec.Str())
	}
}

func TestUnknownCodec(t *testing.T) {
	msg := expectErr(t, encodeFn, runtime.StringVal("klingon"), runtime.StringVal("hi"))
	if !strings.Contains(msg, `unknown codec "klingon"`) {
		t.Errorf("err lacks unknown-codec phrasing: %v", msg)
	}
	if !strings.Contains(msg, "ascii") {
		t.Errorf("err does not list known codecs: %v", msg)
	}
}

func TestEncodeWrongScalarType(t *testing.T) {
	msg := expectErr(t, encodeFn, runtime.StringVal("ascii"), runtime.BytesVal(nil))
	if !strings.Contains(msg, "must be string") {
		t.Errorf("err lacks type complaint: %v", msg)
	}
}

func TestDecodeWrongScalarType(t *testing.T) {
	msg := expectErr(t, decodeFn, runtime.StringVal("ascii"), runtime.StringVal("hi"))
	if !strings.Contains(msg, "must be bytes") {
		t.Errorf("err lacks type complaint: %v", msg)
	}
}

// TestFromTextStrictQuotedPrintable pins M29.42: every "=" is an escape of
// two hex digits (upper or lower case) or a soft line break (optional
// trailing spaces / tabs, then LF, CRLF or the end of the text); anything
// else is kind "encoding".
func TestFromTextStrictQuotedPrintable(t *testing.T) {
	good := []struct{ in, want string }{
		{"a=3Db", "a=b"},
		{"a=3db", "a=b"},
		{"caf=C3=a9", "caf\xc3\xa9"},
		{"a=\r\nb", "ab"},
		{"a=\nb", "ab"},
		{"a= \t\r\nb", "ab"},
		{"abc=", "abc"},
		{"abc= \t", "abc"},
		{"x=3D=", "x="},
	}
	for _, c := range good {
		got, err := textDecode("quoted-printable", c.in)
		if err != nil || string(got) != c.want {
			t.Errorf("%q: got %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	bad := []struct{ in, want string }{
		{"a=ZZb", `malformed escape "=ZZ" at byte 1`},
		{"a=4", `malformed escape "=4" at byte 1`},
		{"a=4g", `malformed escape "=4g" at byte 1`},
		{"a= b", `malformed escape "= b" at byte 1`},
		{"a=\rb", `malformed escape "=\rb" at byte 1`},
	}
	for _, c := range bad {
		_, err := textDecode("quoted-printable", c.in)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %v, want %q", c.in, err, c.want)
			continue
		}
		if k := dataerr.KindOf(err); k != "encoding" {
			t.Errorf("%q: kind %q, want encoding", c.in, k)
		}
	}
}

// TestHexCase pins M29.42's hex decision: decode accepts upper and lower case
// (case carries no bits), encode writes lowercase.
func TestHexCase(t *testing.T) {
	for _, in := range []string{"deadbeef", "DEADBEEF", "DeAdBeEf"} {
		got, err := textDecode("hex", in)
		if err != nil || string(got) != "\xde\xad\xbe\xef" {
			t.Errorf("%q: got %x, %v", in, got, err)
		}
	}
	enc, err := textEncode("hex", []byte{0xde, 0xad, 0xbe, 0xef})
	if err != nil || enc != "deadbeef" {
		t.Errorf("toText hex: got %q, %v; want deadbeef", enc, err)
	}
}

// TestFromTextCanonicalOnly pins strict base32 / base64 decoding: a line
// break, unused bits set in the last character, and missing or extra padding
// are errors, so one byte string has exactly one accepted spelling.
func TestFromTextCanonicalOnly(t *testing.T) {
	bad := []struct{ format, in, want string }{
		{"base64", "aGVs\r\nbG8=", "line break at byte 4"},
		{"base64-url", "aGVs\nbG8=", "line break at byte 4"},
		{"base32", "NBSW\nY3DP", "line break at byte 4"},
		{"base32-hex", "\nDHIMOOR8", "line break at byte 0"},
		{"base64", "aGVsbG9=", "not in canonical form"},     // "hello" is aGVsbG8=
		{"base64-url", "YWJ=", "not in canonical form"},     // "ab" is YWI=
		{"base32", "MFRB====", "not in canonical form"},     // "ab" is MFRA====
		{"base32-hex", "C5H1====", "not in canonical form"}, // "ab" is C5H0====
		{"base64", "aGVsbG8", "illegal"},                    // missing padding
		{"base64", "aGVsbG8==", "illegal"},                  // extra padding
	}
	for _, c := range bad {
		_, err := textDecode(c.format, c.in)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %q: got %v, want an error containing %q", c.format, c.in, err, c.want)
		}
	}
	good := []struct{ format, in, want string }{
		{"base64", "aGVsbG8=", "hello"},
		{"base64-url", "YWI=", "ab"},
		{"base32", "MFRA====", "ab"},
		{"base32-hex", "C5H0====", "ab"},
		{"base64", "", ""},
	}
	for _, c := range good {
		got, err := textDecode(c.format, c.in)
		if err != nil || string(got) != c.want {
			t.Errorf("%s %q: got %q, %v; want %q", c.format, c.in, got, err, c.want)
		}
	}
}
