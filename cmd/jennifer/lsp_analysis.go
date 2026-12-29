// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// lspAnalysis is one document's analysis, made on demand after each change:
// the whole file is lexed, preprocessed and parsed again (with recovery) and
// lint runs over it when it parses.
type lspAnalysis struct {
	real    string // the document's path, symlinks resolved (the AST's file names)
	baseDir string
	run     lintRun
	// prog is run.prog, or, when the preprocessor failed, the file parsed
	// alone with its include directives dropped (for symbols and navigation).
	prog *parser.Program
	// extra are the parse errors of that fallback parse, reported beside the
	// preprocessor's error.
	extra []*parser.ParseError
	// code is the file's own token stream without trivia; unit the stream
	// of the whole unit (includes expanded, a test overlay's module in
	// front), nil when the preprocessor failed.
	code []lexer.Token
	unit []lexer.Token
	cfg  lint.Config
	ix   *lint.Index
	uses *nameUses
}

// analysis returns d's analysis, making it when the text changed.
func (s *lspServer) analysis(d *lspDoc) *lspAnalysis {
	if d.an != nil {
		return d.an
	}
	an := &lspAnalysis{real: module.RealPath(d.path)}
	an.baseDir = filepath.Dir(an.real)
	an.run = lintText(d.text, an.real, an.baseDir, s.opts)
	for _, t := range an.run.raw {
		if !isTriviaToken(t.Type) {
			an.code = append(an.code, t)
		}
	}
	an.prog = an.run.prog
	if an.prog == nil {
		an.prog, an.extra = parseAlone(an.code, an.run.lexErrs)
	} else {
		an.unit = an.run.unit
	}
	if an.run.checked {
		an.cfg = an.run.cfg
	} else {
		an.cfg = lint.DefaultConfig()
		an.cfg.Modules, an.cfg.Bundled = lintModules(an.prog, an.baseDir, s.opts)
		an.cfg.LibStructs, an.cfg.LibConsts, an.cfg.Libraries = lintLibSurface()
	}
	d.an = an
	return an
}

// index returns the analysis's binding index, built on first use.
func (an *lspAnalysis) index() *lint.Index {
	if an.ix == nil {
		an.ix = lint.BuildIndex(an.prog, an.cfg)
	}
	return an.ix
}

func isTriviaToken(t lexer.TokenType) bool {
	switch t {
	case lexer.TOKEN_COMMENT_LINE, lexer.TOKEN_COMMENT_BLOCK, lexer.TOKEN_COMMENT_SHEBANG, lexer.TOKEN_BLANK_LINE:
		return true
	}
	return false
}

// parseAlone parses a file's code tokens without its includes: the fallback
// when the preprocessor refused the file, so its declarations still show.
func parseAlone(code []lexer.Token, lexErrs []*lexer.LexError) (*parser.Program, []*parser.ParseError) {
	var toks []lexer.Token
	for i := 0; i < len(code); i++ {
		t := code[i]
		if t.Type == lexer.TOKEN_INCLUDE {
			// Drop `include "x";` (or as much of it as is there).
			j := i + 1
			if j < len(code) && code[j].Type == lexer.TOKEN_STRING {
				j++
			}
			if j < len(code) && code[j].Type == lexer.TOKEN_SEMI {
				j++
			}
			i = j - 1
			continue
		}
		toks = append(toks, t)
	}
	if len(toks) == 0 || toks[len(toks)-1].Type != lexer.TOKEN_EOF {
		toks = append(toks, lexer.Token{Type: lexer.TOKEN_EOF})
	}
	prog, errs := parser.ParseAllTokens(toks, lexErrs...)
	var parseOnly []*parser.ParseError
	for _, e := range errs {
		if !e.Lex {
			parseOnly = append(parseOnly, e)
		}
	}
	return prog, parseOnly
}

// ---- Diagnostics ----

type lspDiagnostic struct {
	Range    lspRange `json:"range"`
	Severity int      `json:"severity"`
	Code     string   `json:"code"`
	Source   string   `json:"source"`
	Message  string   `json:"message"`
	Tags     []int    `json:"tags,omitempty"`
}

// diagnostics converts the analysis's findings for d. A source error in an
// included file is shown on the directive that includes it; other findings
// in other files are left to those files.
func (s *lspServer) diagnostics(d *lspDoc) []lspDiagnostic {
	an := s.analysis(d)
	ix := s.index(d)
	out := []lspDiagnostic{}
	if an.run.err != nil {
		out = append(out, lspDiagnostic{
			Range: ix.rangeOf(1, 1, 1, 1), Severity: 1, Code: "config", Source: "jennifer",
			Message: an.run.err.Error(),
		})
	}
	diags := append([]lint.Diagnostic(nil), an.run.diags...)
	var l003 *lint.Diagnostic
	for i := range diags {
		if diags[i].ID == "L003" {
			l003 = &diags[i]
		}
	}
	for _, e := range an.extra {
		if l003 != nil && e.Line == l003.Line && e.Col == l003.Col {
			continue
		}
		diags = append(diags, sourceErrorDiag("L002", e, an.real))
	}
	for _, dg := range diags {
		var r lspRange
		msg := dg.Message
		if dg.File != an.real && dg.File != "" {
			if !strings.HasPrefix(dg.ID, "L00") {
				continue
			}
			r = s.includeRange(an, ix, dg.File)
			msg = filepath.Base(dg.File) + ":" + strconv.Itoa(dg.Line) + ":" + strconv.Itoa(dg.Col) + ": " + msg
		} else {
			r = diagRange(an, ix, dg.Line, dg.Col)
		}
		ld := lspDiagnostic{Range: r, Severity: lspSeverity(dg.Severity), Code: dg.ID, Source: "jennifer", Message: msg}
		switch dg.ID {
		case "L301":
			ld.Tags = []int{2} // deprecated
		case "L101", "L102", "L106":
			ld.Tags = []int{1} // unnecessary
		}
		out = append(out, ld)
	}
	return out
}

func lspSeverity(s lint.Severity) int {
	switch s {
	case lint.SeverityError:
		return 1
	case lint.SeverityWarning:
		return 2
	}
	return 3
}

// diagRange is a finding's range: the token that starts at its position, or
// the identifier there, or an empty range.
func diagRange(an *lspAnalysis, ix textIndex, line, col int) lspRange {
	if line < 1 {
		line, col = 1, 1
	}
	if i := tokenStartingAt(an.run.raw, line, col); i >= 0 {
		t := an.run.raw[i]
		if t.Type != lexer.TOKEN_EOF && (t.EndLine > t.Line || t.EndCol > t.Col) {
			return ix.rangeOf(t.Line, t.Col, t.EndLine, t.EndCol)
		}
	}
	text := []rune(ix.lineText(line))
	end := col
	for end-1 < len(text) && end >= 1 && isIdentRune(text[end-1]) {
		end++
	}
	return ix.rangeOf(line, col, line, end)
}

func isIdentRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// tokenStartingAt is the index of the token starting at (line, col), or -1.
func tokenStartingAt(toks []lexer.Token, line, col int) int {
	i := sort.Search(len(toks), func(i int) bool {
		t := toks[i]
		return t.Line > line || (t.Line == line && t.Col >= col)
	})
	if i < len(toks) && toks[i].Line == line && toks[i].Col == col {
		return i
	}
	return -1
}

// includeRange is the range of the include directive that brings file in,
// or the file's first character.
func (s *lspServer) includeRange(an *lspAnalysis, ix textIndex, file string) lspRange {
	for i, t := range an.code {
		if t.Type != lexer.TOKEN_INCLUDE || i+1 >= len(an.code) || an.code[i+1].Type != lexer.TOKEN_STRING {
			continue
		}
		str := an.code[i+1]
		target := module.RealPath(module.Join(an.baseDir, str.Lexeme))
		if target == file || strings.HasPrefix(file, strings.TrimSuffix(target, ".j")) {
			return ix.rangeOf(t.Line, t.Col, str.EndLine, str.EndCol)
		}
	}
	return ix.rangeOf(1, 1, 1, 1)
}

// ---- Other files ----

// lspFile is a file the server reads for navigation: an open document's
// current text, else the file on disk.
type lspFile struct {
	path string
	text string
	toks []lexer.Token // code tokens
}

// file returns the text and code tokens of path; ok=false when it cannot be
// read.
func (s *lspServer) file(path string) (*lspFile, bool) {
	for _, d := range s.docs {
		if module.RealPath(d.path) == path {
			an := s.analysis(d)
			return &lspFile{path: path, text: d.text, toks: an.code}, true
		}
	}
	b, err := readSourceBeside(path)
	if err != nil {
		return nil, false
	}
	raw, _ := lexer.TokenizeRecover(string(b), path)
	f := &lspFile{path: path, text: string(b)}
	for _, t := range raw {
		if !isTriviaToken(t.Type) {
			f.toks = append(f.toks, t)
		}
	}
	return f, true
}

// textIndexFor indexes a file's text with the session's position unit.
func (s *lspServer) textIndexFor(text string) textIndex {
	return textIndex{text: text, lines: lineStarts(text), marks: lineMarks{}, utf8: s.utf8}
}
