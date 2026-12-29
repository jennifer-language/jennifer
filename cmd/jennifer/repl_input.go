// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"bufio"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/limits"
)

// replInput collects the lines of one submission until they are complete. It
// lexes each line once: only a string or block comment that stays open over
// several lines is lexed again, when a line that may close it arrives.
type replInput struct {
	buf   strings.Builder
	state inputState
	open  int    // where the text not lexed yet starts: the open string's or comment's first line
	close string // what must appear before that text can lex; "" when any line may do
}

// inputState is what the tokens so far say about being complete.
type inputState struct {
	depth int             // open brackets less closed ones
	last  lexer.TokenType // the last token that is no comment
	any   bool            // whether there is one
}

// add counts the tokens of one more piece of the input.
func (s *inputState) add(tokens []lexer.Token) {
	for _, t := range tokens {
		switch t.Type {
		case lexer.TOKEN_EOF, lexer.TOKEN_COMMENT_LINE, lexer.TOKEN_COMMENT_BLOCK,
			lexer.TOKEN_COMMENT_SHEBANG, lexer.TOKEN_BLANK_LINE:
			continue
		case lexer.TOKEN_LBRACE, lexer.TOKEN_LPAREN, lexer.TOKEN_LBRACKET:
			s.depth++
		case lexer.TOKEN_RBRACE, lexer.TOKEN_RPAREN, lexer.TOKEN_RBRACKET:
			s.depth--
		}
		s.last, s.any = t.Type, true
	}
}

// complete reports whether the tokens form a self-contained input:
//   - All `{` / `(` / `[` must be closed.
//   - The last token must be `;` or `}` (the two statement terminators), or
//     there must be none at all (evaluating blank or comment-only input is a
//     no-op).
//
// Unbalanced *closing* delimiters are deliberately left to the parser to
// diagnose, since they cannot be fixed by reading more input.
func (s *inputState) complete() bool {
	return s.depth <= 0 && (!s.any || s.last == lexer.TOKEN_SEMI || s.last == lexer.TOKEN_RBRACE)
}

func (r *replInput) empty() bool { return r.buf.Len() == 0 }

func (r *replInput) text() string { return r.buf.String() }

func (r *replInput) reset() { *r = replInput{} }

// errInputTooLarge reports a submission past limits.MaxSourceBytes.
var errInputTooLarge = fmt.Errorf("input is too large (over %d bytes)", limits.MaxSourceBytes)

// add appends a line. done is true when the input is complete or, at the end
// of the input stream (atEOF), when no more can come; the caller then lexes the
// text as a whole. A lex error other than a string or comment still open is
// done too: that lex reports it.
func (r *replInput) add(line string, atEOF bool) (done bool, err error) {
	if len(line) > limits.MaxSourceBytes-r.buf.Len() {
		return false, errInputTooLarge
	}
	r.buf.WriteString(line)
	if r.close != "" && !strings.Contains(line, r.close) && !atEOF {
		return false, nil
	}
	piece := r.buf.String()[r.open:]
	tokens, lerr := lexer.TokenizeWithFile(piece, replFileTag)
	var le *lexer.LexError
	if errors.As(lerr, &le) && le.AtEOF && !atEOF {
		r.close = closerAt(piece, le.Line, le.Col)
		return false, nil
	}
	if lerr != nil {
		return true, nil
	}
	r.open, r.close = r.buf.Len(), ""
	r.state.add(tokens)
	return r.state.complete() || atEOF, nil
}

// closerAt is what closes the string or block comment that starts at a lexer
// position of text.
func closerAt(text string, line, col int) string {
	for ; line > 1; line-- {
		_, text, _ = strings.Cut(text, "\n")
	}
	for ; col > 1 && text != ""; col-- {
		_, w := utf8.DecodeRuneInString(text)
		text = text[w:]
	}
	switch {
	case strings.HasPrefix(text, `"`):
		return `"`
	case strings.HasPrefix(text, "'"):
		return "'"
	case strings.HasPrefix(text, "/*"):
		return "*/"
	}
	return ""
}

// readPipedLine reads one line with its newline, or what is left before the
// end of the input. A line past limits.MaxSourceBytes is refused.
func readPipedLine(r *bufio.Reader) (string, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(part) > limits.MaxSourceBytes-len(line) {
			return "", errInputTooLarge
		}
		line = append(line, part...)
		if err != bufio.ErrBufferFull {
			return string(line), err
		}
	}
}
