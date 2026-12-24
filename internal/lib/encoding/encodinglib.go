// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package encodinglib implements Jennifer's `encoding` library:
// byte/string introspection helpers, hex/base64 round-trip,
// and a codec table for converting Jennifer strings into single-byte
// encodings (and back).
//
// `encode` / `decode` are the one place where text becomes bytes in a
// named encoding and back: the Unicode forms (utfcodecs.go) and the
// single-byte tables. `convert.bytesFromString` / `stringFromBytes`,
// a UTF-8-only pair, were removed in 0.28.0.
//
// The library ships `"ascii"`, `"iso-8859-1"`, `"windows-1252"`, and
// `"ebcdic"` (IBM-1047) as hand-written codecs, plus `"iso-8859-15"`
// and the ISO-8859-{2..16} / Windows-{1250..1258} families generated
// from the Unicode Consortium mapping files (codecs_gen.go).
//
// The Go package is named encodinglib to avoid colliding with Go's
// standard `encoding` package, which this implementation depends on.
package encodinglib

import (
	"bufio"
	"bytes"
	"encoding/ascii85"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/quotedprintable"
	"strings"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix and `use` name.
const LibraryName = "encoding"

// dataKind is the error kind for malformed input: text that does not decode
// in its format, bytes invalid in their codec, a malformed form or multipart
// body. Misuse (wrong arguments, an unknown format or codec, a string a codec
// cannot encode) stays "runtime".
const dataKind = "encoding"

// Install registers the encoding surface.
func Install(in runtime.Registry) {
	in.RegisterNamespaced(LibraryName, "isAscii", isAsciiFn)
	in.RegisterNamespaced(LibraryName, "lenBytes", lenBytesFn)
	in.RegisterNamespaced(LibraryName, "lenRunes", lenRunesFn)

	in.RegisterNamespaced(LibraryName, "toText", toTextFn)
	in.RegisterNamespacedOwned(LibraryName, "fromText", fromTextFn)

	in.RegisterNamespacedOwned(LibraryName, "encode", encodeFn)
	in.RegisterNamespaced(LibraryName, "decode", decodeFn)
	in.RegisterNamespacedOwned(LibraryName, "codecs", codecsFn)

	installForm(in)
}

// ----- introspection helpers -----------------------------------------

// isAsciiFn returns true iff every byte in `b` is < 0x80.
func isAsciiFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("encoding.isAscii expects 1 argument (bytes), got %d", len(args))
	}
	if args[0].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("encoding.isAscii: argument must be bytes, got %s", args[0].Kind)
	}
	for _, by := range args[0].Bytes() {
		if by >= 0x80 {
			return runtime.BoolVal(false), nil
		}
	}
	return runtime.BoolVal(true), nil
}

// lenBytesFn returns the UTF-8 byte length of a Jennifer string. Pair
// this with `len(s)` (rune count) when the difference matters.
func lenBytesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("encoding.lenBytes expects 1 argument (string), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("encoding.lenBytes: argument must be string, got %s", args[0].Kind)
	}
	return runtime.IntVal(int64(len(args[0].Str()))), nil
}

// lenRunesFn returns the rune count of UTF-8 encoded bytes; errors
// positionally on invalid UTF-8.
func lenRunesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("encoding.lenRunes expects 1 argument (bytes), got %d", len(args))
	}
	if args[0].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("encoding.lenRunes: argument must be bytes, got %s", args[0].Kind)
	}
	if !utf8.Valid(args[0].Bytes()) {
		return runtime.Null(), dataerr.New(dataKind, "encoding.lenRunes: input is not valid UTF-8")
	}
	return runtime.IntVal(int64(utf8.RuneCount(args[0].Bytes()))), nil
}

// ----- binary-to-text encodings (toText / fromText) -----------------
//
// Hex, base64 (standard, RFC 4648 section 4), and base64-url (RFC
// 4648 section 5) live in a small format table rather than getting
// one verb each. Two reasons:
//   - Jennifer's letters-only identifier rule rejects digits in
//     method names, so `encoding.base64` would not parse.
//   - The codec-table shape already used by `encoding.encode/decode`
//     carries over (stance #1).

// textFormatList is the rendered known-format string for error messages.
const textFormatList = `"hex", "base32", "base32-hex", "base64", "base64-url", "ascii85", "z85", "quoted-printable", "uri-percent", "uri-form"`

// Format names are exact, like the charset codec names (see lookupCodec):
// `"BASE64"` is an error.
func textEncode(format string, b []byte) (string, error) {
	switch format {
	case "hex":
		return hex.EncodeToString(b), nil
	case "base32":
		return base32.StdEncoding.EncodeToString(b), nil
	case "base32-hex":
		return base32.HexEncoding.EncodeToString(b), nil
	case "base64":
		return base64.StdEncoding.EncodeToString(b), nil
	case "base64-url":
		return base64.URLEncoding.EncodeToString(b), nil
	case "ascii85":
		dst := make([]byte, ascii85.MaxEncodedLen(len(b)))
		return string(dst[:ascii85.Encode(dst, b)]), nil
	case "z85":
		return z85Encode(b)
	case "quoted-printable":
		return qpEncode(b)
	case "uri-percent":
		return percentEncode(b), nil
	case "uri-form":
		return formEncode(b), nil
	}
	return "", fmt.Errorf("unknown text format %q; known: %s", format, textFormatList)
}

// textDecode decodes s in format. Bad text is a data error (kind
// "encoding"); an unknown format name is misuse.
func textDecode(format string, s string) ([]byte, error) {
	out, err := decodeText(format, s)
	if err == errUnknownTextFormat {
		return nil, fmt.Errorf("unknown text format %q; known: %s", format, textFormatList)
	}
	return out, dataerr.Wrap(dataKind, err)
}

var errUnknownTextFormat = errors.New("unknown text format")

func decodeText(format string, s string) ([]byte, error) {
	switch format {
	case "hex":
		out, err := hex.DecodeString(s)
		if err != nil {
			return nil, err
		}
		return out, nil
	case "base32":
		return canonicalDecode(format, s, base32.StdEncoding.DecodeString, base32.StdEncoding.EncodeToString)
	case "base32-hex":
		return canonicalDecode(format, s, base32.HexEncoding.DecodeString, base32.HexEncoding.EncodeToString)
	case "base64":
		return canonicalDecode(format, s, base64.StdEncoding.DecodeString, base64.StdEncoding.EncodeToString)
	case "base64-url":
		return canonicalDecode(format, s, base64.URLEncoding.DecodeString, base64.URLEncoding.EncodeToString)
	case "ascii85":
		if err := checkASCII85Groups(s); err != nil {
			return nil, err
		}
		dst := make([]byte, 4*len(s)+4)
		ndst, _, err := ascii85.Decode(dst, []byte(s), true)
		if err != nil {
			return nil, err
		}
		return dst[:ndst], nil
	case "z85":
		return z85Decode(s)
	case "quoted-printable":
		if err := checkQPEscapes(s); err != nil {
			return nil, err
		}
		out, err := io.ReadAll(quotedprintable.NewReader(bufio.NewReaderSize(strings.NewReader(s), longestLine(s)+1)))
		if err != nil {
			return nil, err
		}
		return out, nil
	case "uri-percent":
		return percentDecode(s)
	case "uri-form":
		return formDecode(s)
	}
	return nil, errUnknownTextFormat
}

// qpEncode writes a CRLF as a line break and any other byte so that it decodes
// to itself: a lone CR or LF is no line break in a MIME body (RFC 2045 6.7),
// so it is escaped. Go's writer on its own turns both into CRLF, or (Binary)
// escapes CRLF too.
func qpEncode(b []byte) (string, error) {
	var buf bytes.Buffer
	w := quotedprintable.NewWriter(&buf)
	crlf := []byte("\r\n")
	for {
		line, rest, found := bytes.Cut(b, crlf)
		w.Binary = true
		if _, err := w.Write(line); err != nil {
			return "", err
		}
		if !found {
			break
		}
		w.Binary = false
		if _, err := w.Write(crlf); err != nil {
			return "", err
		}
		b = rest
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// longestLine is the length of the longest line of s, its LF included. Go's
// quoted-printable reader fails on a line longer than its buffer, which it
// takes from the reader it is given.
func longestLine(s string) int {
	longest := 0
	for s != "" {
		n := strings.IndexByte(s, '\n') + 1
		if n == 0 {
			n = len(s)
		}
		longest = max(longest, n)
		s = s[n:]
	}
	return longest
}

// checkQPEscapes refuses a "=" that is neither an escape of two hex digits
// (either case; RFC 2045 6.7 has decoders accept lowercase) nor a soft line
// break: "=", optional spaces or tabs (transport padding), then LF, CRLF or
// the end of the text. Go's reader keeps a malformed "=XX" as literal text.
func checkQPEscapes(s string) error {
	for i := 0; i < len(s); i++ {
		if s[i] != '=' {
			continue
		}
		if i+2 < len(s) && isHexDigit(s[i+1]) && isHexDigit(s[i+2]) {
			i += 2
			continue
		}
		j := i + 1
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		if j == len(s) || s[j] == '\n' || (s[j] == '\r' && j+1 < len(s) && s[j+1] == '\n') {
			continue
		}
		end := i + 3
		if end > len(s) {
			end = len(s)
		}
		return fmt.Errorf("quoted-printable text has a malformed escape %q at byte %d (want =XX or a soft line break)", s[i:end], i)
	}
	return nil
}

func isHexDigit(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// canonicalDecode decodes base64 / base32 text and accepts only its one
// canonical spelling (strict at boundaries). Go's decoders skip CR and LF
// anywhere and ignore the unused low bits of the last character, so many
// strings would decode to the same bytes: a token used as a replay or
// revocation key could be respelled past the check. Line-wrapped text (MIME,
// PEM) is unwrapped by the caller first.
func canonicalDecode(format, s string, decode func(string) ([]byte, error), encode func([]byte) string) ([]byte, error) {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return nil, fmt.Errorf("%s text contains a line break at byte %d; remove line breaks before decoding", format, i)
	}
	out, err := decode(s)
	if err != nil {
		return nil, err
	}
	if encode(out) != s {
		return nil, fmt.Errorf("%s text is not in canonical form (padding, or unused bits in the last character)", format)
	}
	return out, nil
}

// ----- percent (RFC 3986 URL) encoding --------------------------------
//
// Component encoding: every byte that is not unreserved (A-Za-z0-9-._~) is
// escaped as %XX (uppercase hex, space -> %20), which is safe in any URL
// position. The `url` module builds its parse / query surface on top of this.

const upperHexDigits = "0123456789ABCDEF"

// isUnreserved reports whether c is an RFC 3986 unreserved character (left
// literal by percent-encoding).
func isUnreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' || c == '~'
}

func percentEncode(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if isUnreserved(c) {
			sb.WriteByte(c)
			continue
		}
		sb.WriteByte('%')
		sb.WriteByte(upperHexDigits[c>>4])
		sb.WriteByte(upperHexDigits[c&0x0f])
	}
	return sb.String()
}

// percentDecode reverses percent-encoding: a %XX triple decodes to one byte,
// every other byte passes through. `+` stays literal (RFC 3986, not form
// encoding). A malformed % escape is an error - strict, like the codec family.
func percentDecode(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		if s[i] != '%' {
			out = append(out, s[i])
			i++
			continue
		}
		if i+2 >= len(s) {
			return nil, fmt.Errorf("percent decode: truncated %% escape at offset %d", i)
		}
		hi, ok1 := pctHexVal(s[i+1])
		lo, ok2 := pctHexVal(s[i+2])
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("percent decode: invalid %% escape %q", s[i:i+3])
		}
		out = append(out, hi<<4|lo)
		i += 3
	}
	return out, nil
}

func pctHexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// ----- form (application/x-www-form-urlencoded) -----------------------
//
// Like percent, but a space becomes "+" (and decodes back from "+"), matching
// how query strings are serialized by URLSearchParams / urlencode / url.Values.

func formEncode(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		switch {
		case c == ' ':
			sb.WriteByte('+')
		case isUnreserved(c):
			sb.WriteByte(c)
		default:
			sb.WriteByte('%')
			sb.WriteByte(upperHexDigits[c>>4])
			sb.WriteByte(upperHexDigits[c&0x0f])
		}
	}
	return sb.String()
}

// formDecode reverses form encoding: "+" is a space, "%XX" a byte, everything
// else literal. A literal "+" that was itself encoded arrives as "%2B" and so
// decodes to "+", not a space.
func formDecode(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		switch {
		case s[i] == '+':
			out = append(out, ' ')
			i++
		case s[i] != '%':
			out = append(out, s[i])
			i++
		default:
			if i+2 >= len(s) {
				return nil, fmt.Errorf("form decode: truncated %% escape at offset %d", i)
			}
			hi, ok1 := pctHexVal(s[i+1])
			lo, ok2 := pctHexVal(s[i+2])
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("form decode: invalid %% escape %q", s[i:i+3])
			}
			out = append(out, hi<<4|lo)
			i += 3
		}
	}
	return out, nil
}

// ----- z85 (ZeroMQ Base85, RFC 32) -----------------------------------
//
// No Go stdlib codec. 4 bytes <-> 5 chars over a source-safe 85-char
// alphabet, no padding: encode input must be a multiple of 4 bytes,
// decode input a multiple of 5 chars.

const z85Alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ.-:+=^!/*?&<>()[]{}@%$#"

var z85Reverse = func() [256]int16 {
	var r [256]int16
	for i := range r {
		r[i] = -1
	}
	for i := 0; i < len(z85Alphabet); i++ {
		r[z85Alphabet[i]] = int16(i)
	}
	return r
}()

func z85Encode(b []byte) (string, error) {
	if len(b)%4 != 0 {
		return "", fmt.Errorf("z85: input length must be a multiple of 4, got %d", len(b))
	}
	var sb strings.Builder
	sb.Grow(len(b) / 4 * 5)
	for i := 0; i < len(b); i += 4 {
		n := uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3])
		var chunk [5]byte
		for j := 4; j >= 0; j-- {
			chunk[j] = z85Alphabet[n%85]
			n /= 85
		}
		sb.Write(chunk[:])
	}
	return sb.String(), nil
}

func z85Decode(s string) ([]byte, error) {
	if len(s)%5 != 0 {
		return nil, fmt.Errorf("z85: input length must be a multiple of 5, got %d", len(s))
	}
	out := make([]byte, 0, len(s)/5*4)
	for i := 0; i < len(s); i += 5 {
		var n uint64
		for j := 0; j < 5; j++ {
			idx := z85Reverse[s[i+j]]
			if idx < 0 {
				return nil, fmt.Errorf("z85: invalid character %q at position %d", s[i+j], i+j)
			}
			n = n*85 + uint64(idx)
		}
		if n > 0xFFFFFFFF {
			return nil, fmt.Errorf("z85: group at position %d exceeds 32 bits", i)
		}
		out = append(out, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	}
	return out, nil
}

// toTextFn implements `encoding.toText(format, b) -> string`.
func toTextFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("encoding.toText expects 2 arguments (format, bytes), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("encoding.toText: format must be string, got %s", args[0].Kind)
	}
	if args[1].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("encoding.toText: second argument must be bytes, got %s", args[1].Kind)
	}
	out, err := textEncode(args[0].Str(), args[1].Bytes())
	if err != nil {
		return runtime.Null(), fmt.Errorf("encoding.toText: %v", err)
	}
	return runtime.StringVal(out), nil
}

// fromTextFn implements `encoding.fromText(format, s) -> bytes`.
func fromTextFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("encoding.fromText expects 2 arguments (format, string), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("encoding.fromText: format must be string, got %s", args[0].Kind)
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("encoding.fromText: second argument must be string, got %s", args[1].Kind)
	}
	out, err := textDecode(args[0].Str(), args[1].Str())
	if err != nil {
		return runtime.Null(), fmt.Errorf("encoding.fromText: %w", err)
	}
	return runtime.BytesVal(out), nil
}

// ----- codec table ---------------------------------------------------

// encodeFn implements `encoding.encode(codec, s) -> bytes`.
func encodeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("encoding.encode expects 2 arguments (codec, string), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("encoding.encode: codec must be string, got %s", args[0].Kind)
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("encoding.encode: second argument must be string, got %s", args[1].Kind)
	}
	c, ok := lookupCodec(args[0].Str())
	if !ok {
		return runtime.Null(), fmt.Errorf("encoding.encode: unknown codec %q; known: %s",
			args[0].Str(), knownCodecList())
	}
	out, err := c.encodeFn(args[1].Str())
	if err != nil {
		return runtime.Null(), fmt.Errorf("encoding.encode (%s): %v", c.canonical, err)
	}
	return runtime.BytesVal(out), nil
}

// decodeFn implements `encoding.decode(codec, b) -> string`.
func decodeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("encoding.decode expects 2 arguments (codec, bytes), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("encoding.decode: codec must be string, got %s", args[0].Kind)
	}
	if args[1].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("encoding.decode: second argument must be bytes, got %s", args[1].Kind)
	}
	c, ok := lookupCodec(args[0].Str())
	if !ok {
		return runtime.Null(), fmt.Errorf("encoding.decode: unknown codec %q; known: %s",
			args[0].Str(), knownCodecList())
	}
	out, err := c.decodeFn(args[1].Bytes())
	if err != nil {
		return runtime.Null(), fmt.Errorf("encoding.decode (%s): %w", c.canonical, dataerr.Wrap(dataKind, err))
	}
	return runtime.StringVal(out), nil
}

// codecsFn implements `encoding.codecs() -> list of string`. Returns
// the canonical codec names in registration order.
func codecsFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 0 {
		return runtime.Null(), fmt.Errorf("encoding.codecs expects 0 arguments, got %d", len(args))
	}
	out := make([]runtime.Value, len(canonicalCodecOrder))
	for i, name := range canonicalCodecOrder {
		out[i] = runtime.StringVal(name)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeString), out), nil
}

// checkASCII85Groups refuses a group of five characters whose value passes
// 2^32-1 (`s8W-"` and above): ascii85.Decode accumulates it in a uint32 and
// returns the wrapped bytes. A final short group is padded with `u` as the
// decoder pads it. White space is skipped and `z` stands for a zero group, as
// in the decoder; other bytes are left to the decoder's own error.
func checkASCII85Groups(s string) error {
	var v uint64
	n := 0
	check := func() error {
		if v > 0xFFFFFFFF {
			return fmt.Errorf("ascii85: group %d decodes past 32 bits", (n+4)/5)
		}
		return nil
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c <= ' ':
			// The decoder skips every byte up to the space, so the check
			// does too: stopping at one would let a group after it overflow.
			continue
		case c == 'z' && n%5 == 0:
			continue
		case c < '!' || c > 'u':
			return nil
		}
		v = v*85 + uint64(c-'!')
		n++
		if n%5 == 0 {
			if err := check(); err != nil {
				return err
			}
			v = 0
		}
	}
	if r := n % 5; r > 0 {
		for ; r < 5; r++ {
			v = v*85 + 84
		}
		return check()
	}
	return nil
}
