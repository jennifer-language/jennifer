// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lexer

import (
	"reflect"
	"strings"
	"testing"
)

// A source TokenizeWithFile accepts lexes the same in recovering mode.
func TestTokenizeRecoverCleanSource(t *testing.T) {
	for _, src := range []string{
		"#!/usr/bin/env jennifer\nuse io;\n\n/* c */ def s as string init \"a {$x} b\";\n",
		"def r as string init 'x\ny'; # tail\n",
		"\uFEFFfunc f() {}",
	} {
		want, err := TokenizeWithFile(src, "x.j")
		if err != nil {
			t.Fatal(err)
		}
		got, errs := TokenizeRecover(src, "x.j")
		if len(errs) != 0 || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: errs %v, tokens differ: %v", src, errs, !reflect.DeepEqual(got, want))
		}
	}
}

func lexemes(toks []Token) string {
	var parts []string
	for _, tk := range toks {
		switch tk.Type {
		case TOKEN_BLANK_LINE, TOKEN_EOF:
			continue
		}
		parts = append(parts, tk.Lexeme)
	}
	return strings.Join(parts, " ")
}

// Each lex error drops the rest of its line; lexing goes on, and the first
// error is TokenizeWithFile's.
func TestTokenizeRecoverErrors(t *testing.T) {
	cases := []struct {
		src     string
		errs    []string
		lexemes string
	}{
		{"a ! b;\nc;\n", []string{"lex error at x.j:1:3: unexpected character '!'; use `not` for logical negation, or `!=` for inequality"}, "a c ;"},
		{"a;\ndef s as string init 'abc\nb;\n", []string{"lex error at x.j:2:22: unterminated string literal"}, "a ; def s as string init b ;"},
		{"a;\n/* open\nb;\n", []string{"lex error at x.j:2:1: unterminated block comment"}, "a ; b ;"},
		{"a @;\nb #;\nc ?;\nd;", []string{
			"lex error at x.j:1:3: unexpected character '@'",
			"lex error at x.j:3:3: unexpected character '?'",
		}, "a b #; c d ;"},
		{"x\xff;\ny;", []string{
			"lex error at x.j:1:2: invalid UTF-8 (byte 0xFF); a source file must be UTF-8",
			"lex error at x.j:1:2: unexpected character '\uFFFD'",
		}, "x y ;"},
	}
	for _, c := range cases {
		toks, errs := TokenizeRecover(c.src, "x.j")
		var got []string
		for _, e := range errs {
			got = append(got, e.Error())
		}
		if strings.Join(got, "\n") != strings.Join(c.errs, "\n") {
			t.Errorf("%q: errors\n got  %q\n want %q", c.src, got, c.errs)
		}
		if l := lexemes(toks); l != c.lexemes {
			t.Errorf("%q: tokens %q, want %q", c.src, l, c.lexemes)
		}
		if toks[len(toks)-1].Type != TOKEN_EOF {
			t.Errorf("%q: stream does not end with EOF", c.src)
		}
		_, err := TokenizeWithFile(c.src, "x.j")
		if err == nil || err.Error() != got[0] {
			t.Errorf("%q: TokenizeWithFile %v, first recovered %q", c.src, err, got[0])
		}
	}
}

func TestTokenizeRecoverCap(t *testing.T) {
	toks, errs := TokenizeRecover(strings.Repeat("@\n", 500), "")
	if len(errs) != MaxRecoverErrors {
		t.Errorf("%d errors, want %d", len(errs), MaxRecoverErrors)
	}
	if toks[len(toks)-1].Type != TOKEN_EOF {
		t.Error("stream does not end with EOF")
	}
}
