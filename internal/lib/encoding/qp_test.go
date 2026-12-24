// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package encodinglib

import (
	"bytes"
	"math/rand"
	"strings"
	"testing"
)

// Quoted-printable gives back the bytes it was given: a CRLF stays a line
// break, a lone CR or LF is escaped, no line is over 76 columns.
func TestQuotedPrintableRoundTripsBytes(t *testing.T) {
	check := func(in string) string {
		t.Helper()
		text, err := textEncode("quoted-printable", []byte(in))
		if err != nil {
			t.Fatal(err)
		}
		back, err := textDecode("quoted-printable", text)
		if err != nil || string(back) != in {
			t.Fatalf("%q -> %q -> %q (%v)", in, text, back, err)
		}
		for _, line := range strings.Split(text, "\r\n") {
			if len(line) > 76 || strings.ContainsAny(line, "\r\n") {
				t.Fatalf("%q: line %q", in, line)
			}
		}
		return text
	}
	for in, want := range map[string]string{
		"a\nb\rc\r\nd": "a=0Ab=0Dc\r\nd",
		"\r\r\n\n":     "=0D\r\n=0A",
		"x \r\ny\t":    "x=20\r\ny=09",
		"\r\n\r\n":     "\r\n\r\n",
		"":             "",
	} {
		if got := check(in); got != want {
			t.Errorf("%q encodes as %q, want %q", in, got, want)
		}
	}
	r := rand.New(rand.NewSource(1))
	alphabet := []byte("ab= \t\r\n\r\n.\x00\xff")
	for range 5000 {
		in := make([]byte, r.Intn(200))
		for i := range in {
			in[i] = alphabet[r.Intn(len(alphabet))]
		}
		check(string(in))
	}
}

// A line of any length decodes, whatever Go's reader buffers.
func TestQuotedPrintableLongLine(t *testing.T) {
	long := strings.Repeat("a", 10_000)
	for _, tail := range []string{"", "\n", "\r\nb", "=\r\nb"} {
		got, err := textDecode("quoted-printable", "x\r\n"+long+tail)
		if want := "x\r\n" + long + strings.TrimPrefix(tail, "=\r\n"); err != nil || !bytes.Equal(got, []byte(want)) {
			t.Errorf("tail %q: %d bytes, %v", tail, len(got), err)
		}
	}
}

// Only a space or a tab around a cookie is trimmed. Other white space is part
// of the name, which is then another cookie than the protected one.
func TestParseCookiesTrimsOnlySpaceAndTab(t *testing.T) {
	const good = "__Host-session"
	for _, ws := range []string{"\u2000", "\u00a0", "\u0085", "\u3000", "\v", "\f"} {
		v, err := parseCookies(ws + good + "=evil; \t" + good + "=good \t")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range v.Map() {
			if e.Key.Str() == good && e.Value.Str() != "good" {
				t.Errorf("%q in front of the first name: read %q", ws, e.Value.Str())
			}
		}
		if len(v.Map()) != 2 {
			t.Errorf("%q in front of the first name: %d cookies, want 2", ws, len(v.Map()))
		}
	}
}
