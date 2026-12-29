// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"bufio"
	"io"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/limits"
)

func TestInputComplete(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want bool
	}{
		{"empty", "", true},
		{"whitespace only", "   \n\t", true},
		{"comment only", "# hi\n", true},
		{"single statement", "$x = 1;", true},
		{"missing semicolon", "$x = 1", false},
		{"unclosed brace", "func f() {", false},
		{"unclosed paren", "io.printf(1 + 2", false},
		{"closed block ends statement", "if (true) { $x = 1; }", true},
		{"open then closed brace", "func f() {\n  return 1;\n}", true},
		{"trailing semi after block", "func f() { return 1; };", true},
		{"semi inside string is ignored as terminator", "$x = \"hi;\";", true},
		{"unclosed semi inside string keeps brace open", "$x = \"hi;\"", false},
	}
	complete := func(tokens []lexer.Token) bool {
		var st inputState
		st.add(tokens)
		return st.complete()
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tokens, err := lexer.TokenizeWithFile(c.src, "<repl>")
			if err != nil {
				// A lex error means the REPL would surface it and reset -
				// "completeness" doesn't apply, but for these cases we don't
				// expect lex errors. Surface as failure to catch regressions.
				t.Fatalf("unexpected lex error: %v", err)
			}
			if got := complete(tokens); got != c.want {
				t.Errorf("complete(%q) = %v, want %v", c.src, got, c.want)
			}
		})
	}
}

// Input in lines is complete at the line that completes it, whatever stays
// open over the lines before, and its cost grows with its length.
func TestREPLInputByLine(t *testing.T) {
	for _, src := range []string{
		"func f() {\n  g(1);\n  if (true) {\n    h();\n  }\n}\n",
		"def s as string init \"a\nit's } ; b\n{$x[0]}\n\";\n",
		"def s as string init 'a\n\"b\" ;\n';\n",
		"/* a\n \" ;\n*/ f(\n1,\n2);\n",
		"def s as string init \"{f(\"a\nb\")}\nc\";\n",
		"f() # \" {\n;\n",
		"$x = 1 @\n",
		"def s as string init \"a\n\" + @;\n",
	} {
		var in replInput
		lines := strings.SplitAfter(strings.TrimSuffix(src, "\n"), "\n")
		for i, line := range lines {
			done, err := in.add(line, false)
			if err != nil {
				t.Fatal(err)
			}
			if done != (i == len(lines)-1) {
				t.Errorf("%q: done = %v after line %d of %d", src, done, i+1, len(lines))
				break
			}
		}
	}
	start := time.Now()
	for _, open := range []string{"def s as string init \"", "func f() {\n"} {
		var in replInput
		in.add(open, false)
		for i := 0; i < 20000; i++ {
			if done, _ := in.add("f(1, 2);\n", false); done {
				t.Fatalf("%q: complete after %d lines", open, i)
			}
		}
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("40,000 lines took %v", d)
	}
}

func TestREPLInputTooLarge(t *testing.T) {
	if testing.Short() {
		t.Skip("reads more than a source file may hold")
	}
	zeros := io.LimitReader(zeroReader{}, limits.MaxSourceBytes+10)
	if _, err := readPipedLine(bufio.NewReader(zeros)); err != errInputTooLarge {
		t.Errorf("an endless line: %v", err)
	}
	var in replInput
	in.add("/*", false)
	if _, err := in.add(strings.Repeat("a", limits.MaxSourceBytes-1), false); err != errInputTooLarge {
		t.Errorf("an endless comment: %v", err)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
