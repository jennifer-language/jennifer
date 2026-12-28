// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lexer

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/limits"
)

// maxTokens is the per-file token-stream budget. It defaults to limits.MaxTokens
// and is a package var (not the const directly) only so a test can lower it to
// exercise the budget without generating millions of tokens; production code
// never writes it.
var maxTokens = limits.MaxTokens

// Lexer turns a Jennifer source string into a stream of tokens.
// It tracks line and column for error reporting; column is 1-based.
// File is attached to every produced token for cross-file diagnostics.
type Lexer struct {
	src  []rune
	pos  int
	line int
	col  int
	file string
	// tokPos / tokLine / tokCol mark where the token (or block comment) being
	// read began, so the recovering tokenizer can drop the rest of its line
	// after a lex error.
	tokPos  int
	tokLine int
	tokCol  int
}

func New(source string) *Lexer {
	return &Lexer{src: []rune(source), pos: 0, line: 1, col: 1}
}

// checkSource refuses a source text the lexer would otherwise change or
// misread: bytes that are not valid UTF-8 (a []rune conversion turns each into
// U+FFFD, so a Latin-1 file ran with altered strings and `fmt` rewrote it), and
// a carriage return with no line feed after it (an old Mac line ending: it ends
// no line, so a `#` comment ran on to the end of the file).
func checkSource(source, file string) error {
	if off := limits.InvalidUTF8At(source); off >= 0 {
		line, col := positionAt(source, off)
		return &LexError{File: file, Line: line, Col: col, Msg: fmt.Sprintf("invalid UTF-8 (byte 0x%02X); a source file must be UTF-8", source[off])}
	}
	for i := strings.IndexByte(source, '\r'); i >= 0; {
		if i+1 >= len(source) || source[i+1] != '\n' {
			line, col := positionAt(source, i)
			return &LexError{File: file, Line: line, Col: col, Msg: "a carriage return without a line feed after it; use LF or CRLF line endings"}
		}
		j := strings.IndexByte(source[i+1:], '\r')
		if j < 0 {
			break
		}
		i += 1 + j
	}
	return nil
}

// positionAt is the 1-based line and column (in runes) of byte offset off.
func positionAt(source string, off int) (line, col int) {
	before := source[:off]
	line = 1 + strings.Count(before, "\n")
	if k := strings.LastIndexByte(before, '\n'); k >= 0 {
		before = before[k+1:]
	}
	return line, 1 + utf8.RuneCountInString(before)
}

// isASCIIDigit reports whether r is an ASCII digit. Number literals use this
// rather than unicode.IsDigit so non-ASCII digits (e.g. U+0663) produce a clean
// lex error instead of surfacing later as a confusing strconv failure.
func isASCIIDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

// NewWithFile is like New but tags every produced token with the given file name.
func NewWithFile(source, file string) *Lexer {
	l := New(source)
	l.file = file
	return l
}

// LexError carries a source position so the parser/interpreter can surface useful messages.
type LexError struct {
	Msg  string
	File string
	Line int
	Col  int
	// AtEOF: the source ended inside a string literal or block comment, so
	// more input could complete it (the REPL reads another line).
	AtEOF bool
}

func (e *LexError) Error() string {
	if e.File != "" {
		return fmt.Sprintf("lex error at %s:%d:%d: %s", e.File, e.Line, e.Col, e.Msg)
	}
	return fmt.Sprintf("lex error at %d:%d: %s", e.Line, e.Col, e.Msg)
}

// Position implements the positioned-error interface used by the CLI to
// extract a file/line/col without parsing the error string.
func (e *LexError) Position() (file string, line, col int) {
	return e.File, e.Line, e.Col
}

// Tokenize runs the lexer to completion and returns the full token list (terminated by TOKEN_EOF).
func Tokenize(source string) ([]Token, error) {
	return TokenizeWithFile(source, "")
}

// TokenizeWithFile is like Tokenize but tags every produced token with the file name.
// Use it when the source comes from a known file so cross-file diagnostics work.
func TokenizeWithFile(source, file string) ([]Token, error) {
	// Strip a single leading UTF-8 BOM (U+FEFF): BOM-writing editors would
	// otherwise make the whole file unlexable and defeat shebang detection.
	// Only a file's start: an interpolation slot (TokenizeAt) keeps its text.
	source = strings.TrimPrefix(source, "\uFEFF")
	if err := checkSource(source, file); err != nil {
		return nil, err
	}
	return NewWithFile(source, file).tokenizeAll()
}

// TokenizeAt lexes source as if it began at the given absolute line / col of file.
// The interpolation sub-parser uses it so an expression pulled out of a `{...}`
// slot lexes with positions that point at its real spot in the source file - so
// error carets and resolver annotations land correctly, not at 1:1 of a fragment.
func TokenizeAt(source, file string, line, col int) ([]Token, error) {
	l := NewWithFile(source, file)
	l.line = line
	l.col = col
	return l.tokenizeAll()
}

// MaxRecoverErrors bounds the errors TokenizeRecover collects; it stops lexing
// after that many (the parser's ParseAll reports "too many errors" past 100).
const MaxRecoverErrors = 101

// TokenizeRecover lexes source like TokenizeWithFile but does not stop at the
// first lex error: it records the error, drops the rest of the line the failed
// token (or block comment) starts on, and lexes on from the next line. So an
// unterminated string or comment ends at the end of its line. The returned
// stream always ends with TOKEN_EOF and holds every token lexed without error;
// errs is empty for a source TokenizeWithFile accepts, and its first entry is
// the error TokenizeWithFile returns. A source that is not valid UTF-8, or has
// a bare carriage return, is reported and then lexed anyway. Lexing stops after
// MaxRecoverErrors errors or at the token budget.
func TokenizeRecover(source, file string) (toks []Token, errs []*LexError) {
	source = strings.TrimPrefix(source, "\uFEFF")
	if err := checkSource(source, file); err != nil {
		errs = append(errs, err.(*LexError))
	}
	l := NewWithFile(source, file)
	toks = make([]Token, 0, l.tokenCapHint())
	for {
		tok, err := l.Next()
		if err != nil {
			le, ok := err.(*LexError)
			if !ok {
				le = &LexError{File: file, Msg: err.Error(), Line: l.tokLine, Col: l.tokCol}
			}
			errs = append(errs, le)
			if len(errs) >= MaxRecoverErrors {
				break
			}
			l.skipLineFrom(l.tokPos, l.tokLine, l.tokCol)
			continue
		}
		if l.file != "" {
			tok.File = l.file
		}
		if len(toks) >= maxTokens {
			errs = append(errs, &LexError{
				File: tok.File,
				Msg:  fmt.Sprintf("token budget exceeded (over %d tokens); the source file is too large to lex", maxTokens),
				Line: tok.Line, Col: tok.Col,
			})
			break
		}
		toks = append(toks, tok)
		if tok.Type == TOKEN_EOF {
			return toks, errs
		}
	}
	// Stopped early: close the stream with an EOF at the current position.
	toks = append(toks, Token{Type: TOKEN_EOF, Line: l.line, Col: l.col, EndLine: l.line, EndCol: l.col, File: file})
	return toks, errs
}

// tokenCapHint sizes the token slice up front: source code runs at about one
// token per 4 to 8 characters (the bundled modules: 0.15 per character, at most
// 0.25), so one allocation of a quarter of the length nearly always holds the
// stream, where growing by appending copied it about log2(n) times.
func (l *Lexer) tokenCapHint() int {
	return min(len(l.src)/4+16, maxTokens+1)
}

// skipLineFrom rewinds to a failed token's start and skips to the end of that
// line (the newline itself is left for the trivia scan). The token's first
// character is never a newline, so this always moves past it.
func (l *Lexer) skipLineFrom(pos, line, col int) {
	l.pos, l.line, l.col = pos, line, col
	if l.pos < len(l.src) {
		l.advance()
	}
	for l.pos < len(l.src) && l.src[l.pos] != '\n' {
		l.advance()
	}
}

// tokenizeAll drives Next to completion, tagging tokens with the lexer's file and
// enforcing the token budget. Shared by TokenizeWithFile and TokenizeAt.
func (l *Lexer) tokenizeAll() ([]Token, error) {
	out := make([]Token, 0, l.tokenCapHint())
	for {
		tok, err := l.Next()
		if err != nil {
			return nil, err
		}
		if l.file != "" {
			tok.File = l.file
		}
		// Token budget: a small, dense file amplifies to millions of Token
		// structs (~100x the input bytes), which the parser then walks again.
		// Cap the stream so a token bomb is a catchable lex error, not an OOM.
		if len(out) >= maxTokens {
			return nil, &LexError{
				File: tok.File,
				Msg:  fmt.Sprintf("token budget exceeded (over %d tokens); the source file is too large to lex", maxTokens),
				Line: tok.Line, Col: tok.Col,
			}
		}
		out = append(out, tok)
		if tok.Type == TOKEN_EOF {
			return out, nil
		}
	}
}

// Next returns the next token. At end of input it repeatedly returns TOKEN_EOF.
//
// Comments and blank lines are emitted as trivia tokens
// (TOKEN_COMMENT_*, TOKEN_BLANK_LINE) rather than silently skipped, so
// the formatter can round-trip them. Regular whitespace between
// non-trivia tokens is still skipped; blank lines (a line containing
// only whitespace) emit one TOKEN_BLANK_LINE per run, mirroring the
// style rule "never more than one consecutive blank line". A `#!` on
// line 1 produces TOKEN_COMMENT_SHEBANG so `jennifer fmt` can re-emit
// it verbatim at the file head.
func (l *Lexer) Next() (Token, error) {
	tok, err := l.next()
	if err == nil {
		tok.EndLine, tok.EndCol = l.line, l.col
	}
	return tok, err
}

// next reads one token; Next stamps its end position.
func (l *Lexer) next() (Token, error) {
	if tok, ok, err := l.nextTrivia(); err != nil {
		return Token{}, err
	} else if ok {
		return tok, nil
	}
	if l.pos >= len(l.src) {
		return Token{Type: TOKEN_EOF, Line: l.line, Col: l.col}, nil
	}

	startLine, startCol := l.line, l.col
	startPos := l.pos
	l.tokPos, l.tokLine, l.tokCol = startPos, startLine, startCol
	ch := l.src[l.pos]

	switch {
	case ch == '{':
		l.advance()
		return Token{Type: TOKEN_LBRACE, Lexeme: "{", Line: startLine, Col: startCol}, nil
	case ch == '}':
		l.advance()
		return Token{Type: TOKEN_RBRACE, Lexeme: "}", Line: startLine, Col: startCol}, nil
	case ch == '(':
		l.advance()
		return Token{Type: TOKEN_LPAREN, Lexeme: "(", Line: startLine, Col: startCol}, nil
	case ch == ')':
		l.advance()
		return Token{Type: TOKEN_RPAREN, Lexeme: ")", Line: startLine, Col: startCol}, nil
	case ch == '[':
		l.advance()
		return Token{Type: TOKEN_LBRACKET, Lexeme: "[", Line: startLine, Col: startCol}, nil
	case ch == ']':
		l.advance()
		return Token{Type: TOKEN_RBRACKET, Lexeme: "]", Line: startLine, Col: startCol}, nil
	case ch == ';':
		l.advance()
		return Token{Type: TOKEN_SEMI, Lexeme: ";", Line: startLine, Col: startCol}, nil
	case ch == ':':
		l.advance()
		return Token{Type: TOKEN_COLON, Lexeme: ":", Line: startLine, Col: startCol}, nil
	case ch == '?':
		l.advance()
		return Token{Type: TOKEN_QUESTION, Lexeme: "?", Line: startLine, Col: startCol}, nil
	case ch == ',':
		l.advance()
		return Token{Type: TOKEN_COMMA, Lexeme: ",", Line: startLine, Col: startCol}, nil
	case ch == '=':
		l.advance()
		if next, ok := l.peek(0); ok && next == '=' {
			l.advance()
			return Token{Type: TOKEN_EQ, Lexeme: "==", Line: startLine, Col: startCol}, nil
		}
		return Token{Type: TOKEN_ASSIGN, Lexeme: "=", Line: startLine, Col: startCol}, nil
	case ch == '!':
		l.advance()
		if next, ok := l.peek(0); ok && next == '=' {
			l.advance()
			return Token{Type: TOKEN_NEQ, Lexeme: "!=", Line: startLine, Col: startCol}, nil
		}
		// A bare `!` is not an operator in Jennifer: logical negation is the word
		// `not`, and `!=` is the only use of `!`. Point at both.
		return Token{}, &LexError{File: l.file, Msg: "unexpected character '!'; use `not` for logical negation, or `!=` for inequality", Line: startLine, Col: startCol}
	case ch == '<':
		l.advance()
		if next, ok := l.peek(0); ok && next == '=' {
			l.advance()
			return Token{Type: TOKEN_LE, Lexeme: "<=", Line: startLine, Col: startCol}, nil
		}
		if next, ok := l.peek(0); ok && next == '<' {
			l.advance()
			return Token{Type: TOKEN_SHL, Lexeme: "<<", Line: startLine, Col: startCol}, nil
		}
		return Token{Type: TOKEN_LT, Lexeme: "<", Line: startLine, Col: startCol}, nil
	case ch == '>':
		l.advance()
		if next, ok := l.peek(0); ok && next == '=' {
			l.advance()
			return Token{Type: TOKEN_GE, Lexeme: ">=", Line: startLine, Col: startCol}, nil
		}
		if next, ok := l.peek(0); ok && next == '>' {
			l.advance()
			return Token{Type: TOKEN_SHR, Lexeme: ">>", Line: startLine, Col: startCol}, nil
		}
		return Token{Type: TOKEN_GT, Lexeme: ">", Line: startLine, Col: startCol}, nil
	case ch == '&':
		l.advance()
		return Token{Type: TOKEN_BIT_AND, Lexeme: "&", Line: startLine, Col: startCol}, nil
	case ch == '|':
		l.advance()
		return Token{Type: TOKEN_BIT_OR, Lexeme: "|", Line: startLine, Col: startCol}, nil
	case ch == '^':
		l.advance()
		return Token{Type: TOKEN_BIT_XOR, Lexeme: "^", Line: startLine, Col: startCol}, nil
	case ch == '~':
		l.advance()
		return Token{Type: TOKEN_BIT_NOT, Lexeme: "~", Line: startLine, Col: startCol}, nil
	case ch == '+':
		l.advance()
		return Token{Type: TOKEN_PLUS, Lexeme: "+", Line: startLine, Col: startCol}, nil
	case ch == '-':
		l.advance()
		return Token{Type: TOKEN_MINUS, Lexeme: "-", Line: startLine, Col: startCol}, nil
	case ch == '*':
		l.advance()
		return Token{Type: TOKEN_STAR, Lexeme: "*", Line: startLine, Col: startCol}, nil
	case ch == '/':
		l.advance()
		if next, ok := l.peek(0); ok && next == '/' {
			l.advance()
			return Token{Type: TOKEN_DIV, Lexeme: "//", Line: startLine, Col: startCol}, nil
		}
		return Token{Type: TOKEN_SLASH, Lexeme: "/", Line: startLine, Col: startCol}, nil
	case ch == '%':
		l.advance()
		return Token{Type: TOKEN_PERCENT, Lexeme: "%", Line: startLine, Col: startCol}, nil
	case ch == '.':
		l.advance()
		if next, ok := l.peek(0); ok && next == '.' {
			l.advance()
			if next, ok := l.peek(0); ok && next == '.' {
				l.advance()
				return Token{Type: TOKEN_ELLIPSIS, Lexeme: "...", Line: startLine, Col: startCol}, nil
			}
			return Token{Type: TOKEN_DOTDOT, Lexeme: "..", Line: startLine, Col: startCol}, nil
		}
		return Token{Type: TOKEN_DOT, Lexeme: ".", Line: startLine, Col: startCol}, nil
	case ch == '"' || ch == '\'':
		tok, err := l.readString(ch, startLine, startCol)
		return l.withRaw(startPos, tok, err)
	case ch == '$':
		return l.readVarRef(startLine, startCol)
	case isASCIIDigit(ch):
		tok, err := l.readNumber(startLine, startCol)
		return l.withRaw(startPos, tok, err)
	case isIdentStart(ch):
		return l.readIdentifierOrKeyword(startLine, startCol)
	}

	return Token{}, &LexError{File: l.file, Msg: fmt.Sprintf("unexpected character %q", ch), Line: startLine, Col: startCol}
}

func (l *Lexer) advance() {
	if l.pos >= len(l.src) {
		return
	}
	if l.src[l.pos] == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	l.pos++
}

func (l *Lexer) peek(offset int) (rune, bool) {
	idx := l.pos + offset
	if idx < 0 || idx >= len(l.src) {
		return 0, false
	}
	return l.src[idx], true
}

// nextTrivia consumes leading non-token material until it either
// (a) produces one trivia token (comment or blank line), or
// (b) reaches a non-trivia position (returns ok=false so the caller
//
//	can read a regular token).
//
// Non-newline whitespace is silently skipped. Newlines are tracked
// so a line containing only whitespace can be reported as a blank
// line; consecutive blank lines collapse into one TOKEN_BLANK_LINE.
// The shebang `#!` on line 1 col 1 is emitted as
// TOKEN_COMMENT_SHEBANG; any other `#` is TOKEN_COMMENT_LINE.
// `/* ... */` is TOKEN_COMMENT_BLOCK and may nest (depth counter).
func (l *Lexer) nextTrivia() (Token, bool, error) {
	// First, count any leading newlines (skipping intervening spaces /
	// tabs / carriage returns) so we can decide whether a blank line
	// is present. We need at least two newlines to call something a
	// blank line - one terminates the previous logical line, any
	// further newline (with only whitespace between) is a blank.
	startLine, startCol := l.line, l.col
	newlines := 0
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		if ch == '\n' {
			newlines++
			l.advance()
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' {
			l.advance()
			continue
		}
		break
	}
	if newlines >= 2 {
		// Emit one blank-line token. Subsequent newlines (after we
		// already consumed them above) collapse into the same one.
		return Token{Type: TOKEN_BLANK_LINE, Line: startLine, Col: startCol}, true, nil
	}
	// No blank line. We may now be at a comment or at a normal token.
	if l.pos >= len(l.src) {
		return Token{}, false, nil
	}
	ch := l.src[l.pos]
	if ch == '#' {
		return l.readLineComment(), true, nil
	}
	if ch == '/' {
		if next, ok := l.peek(1); ok && next == '*' {
			return l.readBlockComment()
		}
		// `//` is the integer-division operator, not a comment.
	}
	return Token{}, false, nil
}

// readLineComment consumes a `#`-introduced line comment and returns
// the matching token. A `#!` on line 1 col 1 is reported as
// TOKEN_COMMENT_SHEBANG so the formatter can re-emit the shebang
// verbatim at the file head. Lexeme includes the leading `#` (or
// `#!`) so a verbatim round-trip is possible.
func (l *Lexer) readLineComment() Token {
	startLine, startCol := l.line, l.col
	isShebang := startLine == 1 && startCol == 1
	if isShebang {
		if next, ok := l.peek(1); !ok || next != '!' {
			isShebang = false
		}
	}
	var b strings.Builder
	for l.pos < len(l.src) && l.src[l.pos] != '\n' {
		b.WriteRune(l.src[l.pos])
		l.advance()
	}
	kind := TOKEN_COMMENT_LINE
	if isShebang {
		kind = TOKEN_COMMENT_SHEBANG
	}
	return Token{Type: kind, Lexeme: b.String(), Line: startLine, Col: startCol}
}

// readBlockComment consumes a `/* ... */` block comment. Nested
// block comments are legal; the scanner uses a depth counter
// (increment on `/*`, decrement on `*/`, exit when depth hits 0).
// Unterminated comments still error positionally at the outermost
// `/*` so the message points at where the user meant to start.
func (l *Lexer) readBlockComment() (Token, bool, error) {
	startLine, startCol := l.line, l.col
	l.tokPos, l.tokLine, l.tokCol = l.pos, startLine, startCol
	var b strings.Builder
	b.WriteRune('/')
	b.WriteRune('*')
	l.advance() // /
	l.advance() // *
	depth := 1
	for depth > 0 {
		if l.pos >= len(l.src) {
			return Token{}, false, &LexError{File: l.file, Msg: "unterminated block comment", Line: startLine, Col: startCol, AtEOF: true}
		}
		ch := l.src[l.pos]
		if ch == '/' {
			if next, ok := l.peek(1); ok && next == '*' {
				b.WriteRune('/')
				b.WriteRune('*')
				l.advance()
				l.advance()
				depth++
				// Cap nesting like the parser's structural depth: a pathologically
				// deep `/* /* ... */ */` nest is consumed into one giant comment
				// token, so bound it to a catchable lex error (defense in depth
				// alongside the token budget).
				if depth > limits.MaxNestingDepth {
					return Token{}, false, &LexError{File: l.file, Msg: fmt.Sprintf("block comment nesting exceeds %d levels", limits.MaxNestingDepth), Line: startLine, Col: startCol}
				}
				continue
			}
		}
		if ch == '*' {
			if next, ok := l.peek(1); ok && next == '/' {
				b.WriteRune('*')
				b.WriteRune('/')
				l.advance()
				l.advance()
				depth--
				continue
			}
		}
		b.WriteRune(ch)
		l.advance()
	}
	return Token{Type: TOKEN_COMMENT_BLOCK, Lexeme: b.String(), Line: startLine, Col: startCol}, true, nil
}

// withRaw stamps a successfully-lexed number/string token with its exact source
// spelling (from startPos to the current position). On a lex error the token is
// passed through untouched.
func (l *Lexer) withRaw(startPos int, tok Token, err error) (Token, error) {
	if err == nil {
		tok.Raw = string(l.src[startPos:l.pos])
	}
	return tok, err
}

// readString dispatches on the opening quote. A single-quoted literal is RAW: no
// escape processing and no interpolation - its content runs verbatim (backslashes,
// braces, and newlines included) to the next single quote, so `'\d+'` is a
// five-character string, `'{"port": 8080}'` is literal JSON, and a multi-line
// block needs no ceremony. A double-quoted literal is COOKED: escapes are
// processed and an unescaped `{expr}` is a string-interpolation slot (write `\{` /
// `\}` for a literal brace). To embed a single quote, use the cooked form:
// "it's". Both forms report an unterminated literal (EOF before the closing quote)
// as a positioned error.
func (l *Lexer) readString(quote rune, startLine, startCol int) (Token, error) {
	l.advance() // opening quote
	if quote == '\'' {
		return l.readRawString(startLine, startCol)
	}
	return l.readCookedString(startLine, startCol)
}

// readRawString reads a single-quoted raw literal: every byte to the next `'` is
// literal (no escapes, no interpolation). l.pos is just past the opening quote.
func (l *Lexer) readRawString(startLine, startCol int) (Token, error) {
	var b strings.Builder
	for {
		if l.pos >= len(l.src) {
			return Token{}, &LexError{File: l.file, Msg: "unterminated string literal", Line: startLine, Col: startCol, AtEOF: true}
		}
		ch := l.src[l.pos]
		if ch == '\'' {
			l.advance()
			return Token{Type: TOKEN_STRING, Lexeme: b.String(), Line: startLine, Col: startCol}, nil
		}
		b.WriteRune(ch)
		l.advance()
	}
}

// readCookedString reads a double-quoted cooked literal, decomposing it into
// literal chunks and `{expr}` interpolation slots. l.pos is just past the opening
// quote. If the string has no slots it returns a plain TOKEN_STRING (Lexeme = the
// decoded value); with one or more slots it returns TOKEN_STRING_INTERP carrying
// the ordered parts. `\{` / `\}` are literal braces; a bare unescaped `}` outside
// a slot is a positioned error (it points the user at `\}`).
func (l *Lexer) readCookedString(startLine, startCol int) (Token, error) {
	var lit strings.Builder
	var parts []StringPart
	hasExpr := false
	flush := func() {
		if lit.Len() > 0 {
			parts = append(parts, StringPart{Text: lit.String()})
			lit.Reset()
		}
	}
	for {
		if l.pos >= len(l.src) {
			return Token{}, &LexError{File: l.file, Msg: "unterminated string literal", Line: startLine, Col: startCol, AtEOF: true}
		}
		ch := l.src[l.pos]
		switch {
		case ch == '"':
			l.advance()
			// Common case: a cooked string with no slots is a plain TOKEN_STRING -
			// return the accumulated literal directly, allocating no `parts` slice.
			if !hasExpr {
				return Token{Type: TOKEN_STRING, Lexeme: lit.String(), Line: startLine, Col: startCol}, nil
			}
			flush()
			return Token{Type: TOKEN_STRING_INTERP, Parts: parts, Line: startLine, Col: startCol}, nil
		case ch == '\\':
			r, err := l.readCookedEscape(startLine, startCol)
			if err != nil {
				return Token{}, err
			}
			lit.WriteRune(r)
		case ch == '{':
			// A cooked string is a single top-level token, so the token budget
			// doesn't bound its slots; cap them against the same budget so an
			// adversarial `"{a}{a}...{a}"` can't amplify one token into an unbounded
			// Parts slice (and that many sub-parses) - a catchable lex error, not OOM.
			if len(parts) >= maxTokens {
				return Token{}, &LexError{File: l.file, Msg: fmt.Sprintf("interpolated string exceeds %d slots; the literal is too large", maxTokens), Line: startLine, Col: startCol}
			}
			l.advance() // consume the opening brace
			exprLine, exprCol := l.line, l.col
			src, err := l.scanInterpSlot(startLine, startCol)
			if err != nil {
				return Token{}, err
			}
			flush()
			parts = append(parts, StringPart{IsExpr: true, Text: src, Line: exprLine, Col: exprCol})
			hasExpr = true
		case ch == '}':
			return Token{}, &LexError{File: l.file, Msg: "unexpected `}` in string literal; write `\\}` for a literal `}`", Line: l.line, Col: l.col}
		default:
			lit.WriteRune(ch)
			l.advance()
		}
	}
}

// readCookedEscape consumes a backslash escape in a cooked string and returns the
// decoded rune. On entry l.pos is at the `\`. `\u` / `\U` delegate to the
// fixed-width Unicode helper; `\{` / `\}` are literal braces (the interpolation
// escape); every other letter is the small fixed escape set.
func (l *Lexer) readCookedEscape(startLine, startCol int) (rune, error) {
	l.advance() // backslash
	if l.pos >= len(l.src) {
		return 0, &LexError{File: l.file, Msg: "unterminated escape in string", Line: startLine, Col: startCol, AtEOF: true}
	}
	esc := l.src[l.pos]
	switch esc {
	case 'n':
		l.advance()
		return '\n', nil
	case 'r':
		l.advance()
		return '\r', nil
	case 't':
		l.advance()
		return '\t', nil
	case '\\':
		l.advance()
		return '\\', nil
	case '"':
		l.advance()
		return '"', nil
	case '\'':
		l.advance()
		return '\'', nil
	case '{':
		l.advance()
		return '{', nil
	case '}':
		l.advance()
		return '}', nil
	case '0':
		l.advance()
		return 0, nil
	case 'u':
		return l.readUnicodeEscape(4) // consumes 'u' + 4 hex digits
	case 'U':
		return l.readUnicodeEscape(8) // consumes 'U' + 8 hex digits
	default:
		return 0, &LexError{File: l.file, Msg: fmt.Sprintf("unknown escape sequence \\%c", esc), Line: l.line, Col: l.col}
	}
}

// scanInterpSlot reads the expression source of a `{expr}` slot, starting just
// past the opening brace, and returns it (exclusive of the closing brace).
// strLine / strCol point at the enclosing string's opening quote, for the
// unterminated-slot error.
func (l *Lexer) scanInterpSlot(strLine, strCol int) (string, error) {
	var b strings.Builder
	if err := l.copySlot(&b, strLine, strCol, 0); err != nil {
		return "", err
	}
	s := b.String()
	return s[:len(s)-1], nil // without the closing brace
}

// copySlot copies a slot's text verbatim into b, from just past its opening
// brace through its closing brace. Braces balance (a `{...}` map literal in the
// slot nests); a nested string literal is copied whole, its own slots included
// (copyNestedString), and so are comments, so a brace or quote inside either
// never disturbs the depth count. nest counts the strings this slot sits in.
func (l *Lexer) copySlot(b *strings.Builder, strLine, strCol, nest int) error {
	depth := 1 // the opening brace has already been consumed
	lineComment := false
	for {
		if l.pos >= len(l.src) {
			msg := "unterminated interpolation slot `{` in string literal"
			if lineComment {
				msg += " (a `#` comment in a slot runs to the end of the line, past `}`; use `/* */`)"
			}
			return &LexError{File: l.file, Msg: msg, Line: strLine, Col: strCol, AtEOF: true}
		}
		ch := l.src[l.pos]
		switch ch {
		case '{':
			depth++
			if depth > limits.MaxNestingDepth {
				return &LexError{File: l.file, Msg: fmt.Sprintf("interpolation slot nesting exceeds %d levels", limits.MaxNestingDepth), Line: strLine, Col: strCol}
			}
			b.WriteRune(ch)
			l.advance()
		case '}':
			b.WriteRune(ch)
			l.advance()
			depth--
			if depth == 0 {
				return nil
			}
		case '"', '\'':
			if err := l.copyNestedString(b, ch, nest); err != nil {
				return err
			}
		case '#':
			// A line comment runs to the end of the line, braces and all.
			lineComment = true
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				b.WriteRune(l.src[l.pos])
				l.advance()
			}
		case '/':
			if l.pos+1 < len(l.src) && l.src[l.pos+1] == '*' {
				if err := l.copyBlockComment(b); err != nil {
					return err
				}
				continue
			}
			b.WriteRune(ch)
			l.advance()
		case '\\':
			// A backslash only ever appears inside a string literal, which
			// copyNestedString handles. A bare `\` in slot code (a `\"` from the old
			// habit of escaping a quote in a cooked string) is invalid: copy it and
			// the next char verbatim so the sub-lexer reports the stray backslash at
			// its own position (use a raw `'...'` string inside a slot instead), not
			// mistake the following quote for a nested-string start.
			b.WriteRune(ch)
			l.advance()
			if l.pos < len(l.src) {
				b.WriteRune(l.src[l.pos])
				l.advance()
			}
		default:
			b.WriteRune(ch)
			l.advance()
		}
	}
}

// copyBlockComment copies a `/* ... */` comment (which nests) verbatim into b.
func (l *Lexer) copyBlockComment(b *strings.Builder) error {
	line, col := l.line, l.col
	depth := 0
	for l.pos < len(l.src) {
		if l.src[l.pos] == '/' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '*' {
			depth++
			b.WriteString("/*")
			l.advance()
			l.advance()
			continue
		}
		if l.src[l.pos] == '*' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '/' {
			depth--
			b.WriteString("*/")
			l.advance()
			l.advance()
			if depth == 0 {
				return nil
			}
			continue
		}
		b.WriteRune(l.src[l.pos])
		l.advance()
	}
	return &LexError{File: l.file, Msg: "unterminated block comment in interpolation slot", Line: line, Col: col, AtEOF: true}
}

// copyNestedString copies a string literal that appears inside an interpolation
// slot verbatim into b, from its opening quote through its matching close quote,
// so its braces / quotes do not disturb the slot's brace balancing. Cooked-string
// escapes are honored (an escaped quote does not end the literal), and a cooked
// string's own `{...}` slots are copied whole (copySlot), so a quote inside one
// does not end the string. The sub-lexer re-lexes the copied text later.
func (l *Lexer) copyNestedString(b *strings.Builder, quote rune, nest int) error {
	strLine, strCol := l.line, l.col
	raw := quote == '\''
	b.WriteRune(quote)
	l.advance() // opening quote
	for {
		if l.pos >= len(l.src) {
			return &LexError{File: l.file, Msg: "unterminated string literal in interpolation slot", Line: strLine, Col: strCol, AtEOF: true}
		}
		ch := l.src[l.pos]
		b.WriteRune(ch)
		if !raw && ch == '\\' {
			l.advance()
			if l.pos >= len(l.src) {
				return &LexError{File: l.file, Msg: "unterminated escape in string", Line: strLine, Col: strCol, AtEOF: true}
			}
			b.WriteRune(l.src[l.pos])
			l.advance()
			continue
		}
		l.advance()
		if !raw && ch == '{' {
			if nest+1 > limits.MaxNestingDepth {
				return &LexError{File: l.file, Msg: fmt.Sprintf("interpolation slot nesting exceeds %d levels", limits.MaxNestingDepth), Line: strLine, Col: strCol}
			}
			if err := l.copySlot(b, strLine, strCol, nest+1); err != nil {
				return err
			}
			continue
		}
		if ch == quote {
			return nil
		}
	}
}

func (l *Lexer) readVarRef(startLine, startCol int) (Token, error) {
	l.advance() // $
	if l.pos >= len(l.src) || !isIdentStart(l.src[l.pos]) {
		return Token{}, &LexError{File: l.file, Msg: "expected identifier after '$'", Line: startLine, Col: startCol}
	}
	var b strings.Builder
	for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
		b.WriteRune(l.src[l.pos])
		l.advance()
		// Stop the moment the run passes the 64-char cap: keep the message and
		// the retained lexeme bounded instead of building (and %q-ing) a
		// megabyte-long name only to reject it.
		if b.Len() > 64 {
			return Token{}, &LexError{File: l.file, Msg: fmt.Sprintf("variable name \"%.40s...\" exceeds 64 characters", b.String()), Line: startLine, Col: startCol}
		}
	}
	name := b.String()
	return Token{Type: TOKEN_VARREF, Lexeme: name, Line: startLine, Col: startCol}, nil
}

func (l *Lexer) readNumber(startLine, startCol int) (Token, error) {
	// Non-decimal integer prefixes. `0x`, `0o`, `0b` followed by
	// at least one digit of the right base; `_` may appear between digits
	// as a visual separator. The lexeme stored on the token includes the
	// prefix so the parser can pick the base back out, but excludes the
	// `_` separators (parser-side ParseInt sees clean digits).
	if l.pos+1 < len(l.src) && l.src[l.pos] == '0' {
		switch l.src[l.pos+1] {
		case 'x', 'X':
			return l.readBasedInt(startLine, startCol, 16, "0x", isHexDigit)
		case 'o', 'O':
			return l.readBasedInt(startLine, startCol, 8, "0o", isOctDigit)
		case 'b', 'B':
			return l.readBasedInt(startLine, startCol, 2, "0b", isBinDigit)
		}
	}
	// Decimal int / float. `_` is accepted between digits (`1_000_000`) but
	// not as the first / last character of the integer-or-mantissa part and
	// never adjacent to the `.`.
	digits, err := l.readSeparatedDigits(startLine, startCol, isASCIIDigit, "decimal")
	if err != nil {
		return Token{}, err
	}
	lexeme := digits
	isFloat := false
	if l.pos+1 < len(l.src) && l.src[l.pos] == '.' && isASCIIDigit(l.src[l.pos+1]) {
		l.advance() // consume the `.`
		fraction, err := l.readSeparatedDigits(startLine, startCol, isASCIIDigit, "decimal")
		if err != nil {
			return Token{}, err
		}
		lexeme += "." + fraction
		isFloat = true
	}
	// Optional decimal exponent: `[eE][+-]?digits`. Its presence makes the
	// literal a float even without a fractional part (`1e10`), the scientific-
	// notation form (`6.022e23`, `1.6e-19`). A digit followed by `e`/`E` has no
	// other valid reading, so a missing exponent digit is a positioned lex error
	// rather than a downstream juxtaposition surprise. The exponent takes no `_`
	// separators. Hex / octal / binary literals return earlier, so `e` there
	// stays a base digit, never an exponent marker.
	if l.pos < len(l.src) && (l.src[l.pos] == 'e' || l.src[l.pos] == 'E') {
		expStart := l.pos
		l.advance() // consume e / E
		if l.pos < len(l.src) && (l.src[l.pos] == '+' || l.src[l.pos] == '-') {
			l.advance()
		}
		if l.pos >= len(l.src) || !isASCIIDigit(l.src[l.pos]) {
			return Token{}, &LexError{File: l.file, Msg: "exponent in float literal requires at least one digit", Line: startLine, Col: startCol}
		}
		for l.pos < len(l.src) && isASCIIDigit(l.src[l.pos]) {
			l.advance()
		}
		// Slice the scanned exponent in one shot (O(1)) rather than growing a
		// string char by char - a giant exponent must not be quadratic. The
		// source spelling (`e`/`E`, sign) is kept verbatim; strconv.ParseFloat
		// in the parser accepts either case.
		lexeme += string(l.src[expStart:l.pos])
		isFloat = true
	}
	if isFloat {
		return Token{Type: TOKEN_FLOAT, Lexeme: lexeme, Line: startLine, Col: startCol}, nil
	}
	return Token{Type: TOKEN_INT, Lexeme: lexeme, Line: startLine, Col: startCol}, nil
}

// readBasedInt reads a `0x...` / `0o...` / `0b...` integer literal. The
// caller has only peeked at the prefix; we advance past it here, then
// scan one or more digits of the requested base with `_` allowed
// between (but not at) digit positions. The returned lexeme carries the
// prefix back so the parser knows what base to use; underscores are
// stripped.
func (l *Lexer) readBasedInt(startLine, startCol, base int, prefix string, isDigit func(rune) bool) (Token, error) {
	l.advance() // 0
	l.advance() // x/o/b
	if l.pos >= len(l.src) || !isDigit(l.src[l.pos]) {
		return Token{}, &LexError{File: l.file, Msg: fmt.Sprintf("expected %s digit after `%s`", baseName(base), prefix), Line: startLine, Col: startCol}
	}
	digits, err := l.readSeparatedDigits(startLine, startCol, isDigit, baseName(base))
	if err != nil {
		return Token{}, err
	}
	return Token{Type: TOKEN_INT, Lexeme: prefix + digits, Line: startLine, Col: startCol}, nil
}

// readSeparatedDigits scans a run of digits with `_` allowed between
// (but not at the start or end of) the run. The returned string is the
// digit characters with the underscores stripped, so callers can hand
// it to strconv.ParseInt directly.
func (l *Lexer) readSeparatedDigits(startLine, startCol int, isDigit func(rune) bool, kind string) (string, error) {
	var b strings.Builder
	prevWasUnderscore := false
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if isDigit(c) {
			b.WriteRune(c)
			prevWasUnderscore = false
			l.advance()
			continue
		}
		if c == '_' {
			if b.Len() == 0 {
				return "", &LexError{File: l.file, Msg: fmt.Sprintf("`_` digit separator may not start a %s literal", kind), Line: startLine, Col: startCol}
			}
			if prevWasUnderscore {
				return "", &LexError{File: l.file, Msg: "consecutive `_` in numeric literal", Line: startLine, Col: startCol}
			}
			prevWasUnderscore = true
			l.advance()
			continue
		}
		break
	}
	if prevWasUnderscore {
		return "", &LexError{File: l.file, Msg: fmt.Sprintf("`_` digit separator may not end a %s literal", kind), Line: startLine, Col: startCol}
	}
	return b.String(), nil
}

func isHexDigit(r rune) bool {
	return isASCIIDigit(r) || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}

// hexDigitValue returns the numeric value of a hex digit. The caller must have
// verified isHexDigit(r).
func hexDigitValue(r rune) int {
	switch {
	case r >= '0' && r <= '9':
		return int(r - '0')
	case r >= 'a' && r <= 'f':
		return int(r-'a') + 10
	default: // 'A'-'F'
		return int(r-'A') + 10
	}
}

// readUnicodeEscape reads a fixed-width hex Unicode escape inside a cooked
// string. On entry l.pos is at the escape letter ('u' or 'U'); it consumes that
// letter and exactly `width` hex digits and returns the code point. A short /
// non-hex digit run, a surrogate (U+D800..U+DFFF), or a value above U+10FFFF is
// a positioned lex error - matching convert.fromCodepoint's strict, canonical
// contract (no silent replacement character). `\u` takes 4 digits (the Basic
// Multilingual Plane); `\U` takes 8 (any plane, e.g. `\U0001F600`).
func (l *Lexer) readUnicodeEscape(width int) (rune, error) {
	letter := l.src[l.pos]
	escLine, escCol := l.line, l.col
	l.advance() // past 'u' / 'U'
	// Accumulate in int64, not rune (int32): a `\U` value can reach 0xFFFFFFFF,
	// which overflows int32 to a negative rune and would slip past the range
	// check below (silently becoming U+FFFD). int64 holds the true value so the
	// bound is checked before any narrowing to rune.
	var v int64
	for i := 0; i < width; i++ {
		if l.pos >= len(l.src) || !isHexDigit(l.src[l.pos]) {
			return 0, &LexError{
				File: l.file,
				Msg:  fmt.Sprintf("\\%c escape needs exactly %d hex digits", letter, width),
				Line: escLine, Col: escCol,
			}
		}
		v = v*16 + int64(hexDigitValue(l.src[l.pos]))
		l.advance()
	}
	if v > 0x10FFFF || (v >= 0xD800 && v <= 0xDFFF) {
		return 0, &LexError{
			File: l.file,
			Msg:  fmt.Sprintf("\\%c escape U+%04X is not a valid Unicode code point", letter, v),
			Line: escLine, Col: escCol,
		}
	}
	return rune(v), nil
}

func isOctDigit(r rune) bool {
	return r >= '0' && r <= '7'
}

func isBinDigit(r rune) bool {
	return r == '0' || r == '1'
}

func baseName(base int) string {
	switch base {
	case 2:
		return "binary"
	case 8:
		return "octal"
	case 16:
		return "hex"
	}
	return "decimal"
}

func (l *Lexer) readIdentifierOrKeyword(startLine, startCol int) (Token, error) {
	var b strings.Builder
	// Bare IDENTs may include `_` in the middle to support constant names
	// like MAX_RETRIES. The parser enforces per-context rules: a constant is
	// uppercase letters and digits in single-`_`-separated chunks, each
	// starting with a letter (MAX_RETRIES, SHA256); variables, methods and
	// parameters reject `_` entirely.
	for l.pos < len(l.src) && isIdentPartLoose(l.src[l.pos]) {
		b.WriteRune(l.src[l.pos])
		l.advance()
		// No keyword is longer than 64 chars, so a run past the cap is an
		// over-long identifier: stop now rather than scan (and later %q) an
		// arbitrarily long lexeme just to reject it. The message is truncated.
		if b.Len() > 64 {
			return Token{}, &LexError{File: l.file, Msg: fmt.Sprintf("identifier \"%.40s...\" exceeds 64 characters", b.String()), Line: startLine, Col: startCol}
		}
	}
	name := b.String()
	if tt, ok := lookupKeyword(name); ok {
		return Token{Type: tt, Lexeme: name, Line: startLine, Col: startCol}, nil
	}
	// Trailing `_` is never legal in any identifier kind.
	if name[len(name)-1] == '_' {
		return Token{}, &LexError{File: l.file, Msg: fmt.Sprintf("identifier %q may not end with `_`", name), Line: startLine, Col: startCol}
	}
	return Token{Type: TOKEN_IDENT, Lexeme: name, Line: startLine, Col: startCol}, nil
}

// isIdentStart: identifiers (variable / method / constant / parameter
// names, plus library names) must start with a letter. Digits and `_`
// are explicitly rejected as the first character - a token that starts with
// a digit is always a number, which keeps the lexer unambiguous.
func isIdentStart(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

// isIdentPart: variable references (`$name`) and similar contexts. After the
// leading letter, interior / trailing ASCII digits are allowed (so `$x2`,
// `sha256`), but `_` is not - that stays a constant-only separator, enforced
// by the looser rule below.
func isIdentPart(r rune) bool {
	return isIdentStart(r) || isASCIIDigit(r)
}

// isIdentPartLoose: bare-IDENT continuation. Accepts digits (interior /
// trailing) and `_` so the lexer can produce both `sha256` and constant names
// like MAX_RETRIES / SHA256 as a single token. The trailing-`_` and per-context
// rules (uppercase-with-digits for constants, no `_` at all for variables /
// methods / parameters) are enforced by the lexer's trailing-character check
// and by the parser at the relevant def sites.
func isIdentPartLoose(r rune) bool {
	return isIdentStart(r) || isASCIIDigit(r) || r == '_'
}
