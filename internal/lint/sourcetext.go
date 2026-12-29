// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/lexer"
)

// sourcetext.go holds the checks that read what the parser does not see: the
// characters of the source and its comments.

// eachSource calls fn with the linted file's tag and text, then with those of
// each file it includes.
func (c *checkCtx) eachSource(fn func(file, text string)) {
	fn(c.sourceFile, c.source)
	files := make([]string, 0, len(c.cfg.Included))
	for f := range c.cfg.Included {
		if f != c.sourceFile {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	for _, f := range files {
		fn(f, c.cfg.Included[f])
	}
}

// bidiControls are the characters that set or change the direction text is
// displayed in, with their Unicode names.
var bidiControls = map[rune]string{
	'\u061C': "Arabic letter mark",
	'\u200E': "left-to-right mark",
	'\u200F': "right-to-left mark",
	'\u202A': "left-to-right embedding",
	'\u202B': "right-to-left embedding",
	'\u202C': "pop directional formatting",
	'\u202D': "left-to-right override",
	'\u202E': "right-to-left override",
	'\u2066': "left-to-right isolate",
	'\u2067': "right-to-left isolate",
	'\u2068': "first strong isolate",
	'\u2069': "pop directional isolate",
}

// checkBidiControl (L127) reports a line that holds a Unicode bidirectional
// control character, in a comment or a string: it is invisible and can make the
// line display in another order than it runs in.
func checkBidiControl(c *checkCtx) {
	c.eachSource(func(file, text string) {
		isBidi := func(r rune) bool { return bidiControls[r] != "" }
		line := 1
		text = strings.TrimPrefix(text, "\uFEFF")
		for {
			at := strings.IndexFunc(text, isBidi)
			if at < 0 {
				return
			}
			line += strings.Count(text[:at], "\n")
			start := strings.LastIndexByte(text[:at], '\n') + 1
			r, _ := utf8.DecodeRuneInString(text[at:])
			c.reportAt("L127", file, line, utf8.RuneCountInString(text[start:at])+1, fmt.Sprintf(
				"U+%04X (%s) can make this line display in another order than it runs in; remove it, or write it as `\\u%04X` in a \"...\" string",
				r, bidiControls[r], r))
			end := strings.IndexByte(text[at:], '\n')
			if end < 0 {
				return
			}
			text = text[at+end+1:]
			line++
		}
	})
}

// checkMisplacedPragma (L304) reports a `# pragma-jennifer-*` line after the
// first statement: a requirement counts only in the header.
func checkMisplacedPragma(c *checkCtx) {
	for _, t := range c.misplacedPragmas() {
		c.reportAt("L304", t.File, t.Line, t.Col, "`# pragma-jennifer-*` directive outside the header block; move it above the first statement")
	}
}

// misplacedPragmas lists the comments on a line of their own that open the
// pragma marker below their file's first statement.
func (c *checkCtx) misplacedPragmas() []lexer.Token {
	var out []lexer.Token
	codeLine := map[string]int{} // per file: the line its last code token ends on
	for _, t := range c.tokens {
		switch t.Type {
		case lexer.TOKEN_COMMENT_LINE:
			last, code := codeLine[t.File]
			body := strings.TrimSpace(strings.TrimPrefix(t.Lexeme, "#"))
			if code && t.Line != last && strings.HasPrefix(body, "pragma-jennifer-") {
				out = append(out, t)
			}
		case lexer.TOKEN_COMMENT_BLOCK, lexer.TOKEN_COMMENT_SHEBANG, lexer.TOKEN_BLANK_LINE, lexer.TOKEN_EOF:
		default:
			codeLine[t.File] = tokenEndLine(t)
		}
	}
	return out
}
