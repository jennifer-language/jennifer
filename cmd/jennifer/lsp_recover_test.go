// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// lspDecl is a top-level declaration of a file: its name and where it
// starts and ends (byte offsets).
type lspDecl struct {
	name       string
	start, end int
	def        bool // a top-level `def`, which reads the same inside a block
}

// parseFile parses a file's own text, its include directives dropped (the
// included files are intact; only this text is broken), and returns its
// lex and parse errors.
func parseFile(src string) (*parser.Program, []lspErrPos) {
	raw, lexErrs := lexer.TokenizeRecover(src, "")
	var code []lexer.Token
	for _, t := range raw {
		if !isTriviaToken(t.Type) {
			code = append(code, t)
		}
	}
	prog, perrs := parseAlone(code, lexErrs)
	var errs []lspErrPos
	for _, e := range lexErrs {
		errs = append(errs, lspErrPos{e.Line, e.Col, e.Msg})
	}
	for _, e := range perrs {
		errs = append(errs, lspErrPos{e.Line, e.Col, e.Msg})
	}
	return prog, errs
}

type lspErrPos struct {
	line, col int
	msg       string
}

// fileDecls lists the named top-level declarations of a source that parses.
func fileDecls(t *testing.T, path, src string) []lspDecl {
	t.Helper()
	prog, errs := parseFile(src)
	if len(errs) > 0 {
		t.Fatalf("%s does not parse: %v", path, errs[0])
	}
	ix := textIndex{text: src, lines: lineStarts(src)}
	var out []lspDecl
	for _, n := range topDecls(prog, "") {
		name, def := "", false
		switch d := n.(type) {
		case *parser.MethodDef:
			name = d.Name
		case *parser.StructDef:
			name = d.Name
		case *parser.EnumDef:
			name = d.Name
		case *parser.DefineStmt:
			name, def = d.VarName, true
		default:
			continue
		}
		sl, sc := n.Start()
		el, ec := n.End()
		out = append(out, lspDecl{name, ix.offset(sl, sc), ix.offset(el, ec), def})
	}
	return out
}

// literalAt reports whether byte offset off of src falls inside a string
// literal or a block comment.
func literalAt(src string, off int) bool {
	raw, _ := lexer.TokenizeRecover(src, "")
	ix := textIndex{text: src, lines: lineStarts(src)}
	for _, t := range raw {
		switch t.Type {
		case lexer.TOKEN_STRING, lexer.TOKEN_STRING_INTERP, lexer.TOKEN_COMMENT_BLOCK:
			if a, b := ix.offset(t.Line, t.Col), ix.offset(t.EndLine, t.EndCol); a < off && off < b {
				return true
			}
		}
	}
	return false
}

// closesMore reports whether text closes more braces than it opens.
func closesMore(text string) bool {
	raw, _ := lexer.TokenizeRecover(text, "")
	depth := 0
	for _, t := range raw {
		switch t.Type {
		case lexer.TOKEN_LBRACE:
			depth++
		case lexer.TOKEN_RBRACE:
			depth--
		}
	}
	return depth < 0
}

// corpusFiles are the bundled module sources (not their tests).
func corpusFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../../modules/*.j")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.j") {
			continue
		}
		abs, _ := filepath.Abs(f)
		out = append(out, abs)
	}
	sort.Strings(out)
	return out
}

// recoveryPoints are n cut offsets spread over src, each on a character
// boundary.
func recoveryPoints(src string, n int) []int {
	var out []int
	for k := 1; k <= n; k++ {
		off := len(src) * k / (n + 1)
		for off > 0 && !utf8.RuneStart(src[off]) {
			off--
		}
		out = append(out, off)
	}
	return out
}

// includedBefore reports whether a diagnostic from an included file is
// published on an include directive before line. parseFile parses the file
// without its includes, the server with them: an open block the cut leaves is
// then closed by the first declaration of a file included above the error
// parseFile finds, which the server reports on that include instead.
func includedBefore(diags []lspDiagnostic, line int) bool {
	for _, d := range diags {
		if strings.Contains(d.Message, ".inc.j:") && d.Range.Start.Line < line {
			return true
		}
	}
	return false
}

// checkBroken opens text as path's content and checks the server's answer:
// every error the recovering parser finds is published at its position,
// and each wanted declaration is in the outline.
func checkBroken(t *testing.T, c *lspClient, uri string, version int, text string, want []string, what string) {
	t.Helper()
	diags := c.change(uri, version, text)
	at := map[[2]int]bool{}
	for _, d := range diags {
		at[[2]int{d.Range.Start.Line, d.Range.Start.Character}] = true
	}
	ix := textIndex{text: text, lines: lineStarts(text)}
	_, errs := parseFile(text)
	if len(errs) == 0 {
		return // the cut left a file that parses
	}
	if len(diags) == 0 {
		t.Errorf("%s: no diagnostics for %d errors", what, len(errs))
	}
	for k, e := range errs {
		if k >= parser.MaxErrors {
			break
		}
		p := ix.toLSP(e.line, e.col)
		if !at[[2]int{p.Line, p.Character}] && !includedBefore(diags, p.Line) {
			t.Errorf("%s: error %d:%d %q not published (got %+v)", what, e.line, e.col, e.msg, diags)
			break
		}
	}
	syms := decode[[]lspSymbol](t, c.request("textDocument/documentSymbol", map[string]any{"textDocument": map[string]any{"uri": uri}}))
	have := map[string]bool{}
	for _, s := range syms {
		have[s.Name] = true
	}
	for _, name := range want {
		if !have[name] {
			t.Errorf("%s: declaration %s lost (outline has %d symbols)", what, name, len(syms))
		}
	}
}

// Recovery on a corpus of the bundled modules broken while being typed:
// cut off at many points, and with the rest of one line deleted. Every
// error is published, the declarations before the break are kept (and,
// for a broken line, those after the declaration it is in), and the
// server answers each change: never a crash or a hang.
func TestLSPRecoveryCorpus(t *testing.T) {
	points := 5
	if testing.Short() {
		points = 2
	}
	// The files are checked in a copy, so their includes are read from the
	// test's temporary directory.
	dir := t.TempDir()
	files := corpusFiles(t)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := startLSP(t, nil)
	version := 1
	for _, f := range files {
		path := filepath.Join(dir, filepath.Base(f))
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		decls := fileDecls(t, path, src)
		uri, _ := c.open(path, src)
		for _, cut := range recoveryPoints(src, points) {
			version++
			// Truncated at cut.
			var before []string
			for _, d := range decls {
				if d.end <= cut {
					before = append(before, d.name)
				}
			}
			checkBroken(t, c, uri, version, src[:cut], before, fmt.Sprintf("%s cut at %d", filepath.Base(path), cut))
			// The rest of the line at cut deleted.
			eol := strings.IndexByte(src[cut:], '\n')
			if eol < 0 {
				continue
			}
			version++
			// The declarations after the one the break is in: those that
			// start after the enclosing declaration ends. A break inside a
			// string or block comment (which may span lines) makes the lexer
			// read everything after it the other way round, so there only
			// the declarations before it are expected.
			// A deleted `}` leaves the declaration open, and a `def` after
			// it is then a local of that declaration: only the other kinds
			// (`func`, `def struct`, `def enum`, which a block cannot hold)
			// are expected after it.
			inLiteral := literalAt(src, cut)
			unclosed := closesMore(src[cut : cut+eol])
			var enclosingEnd int
			for _, d := range decls {
				if d.start <= cut && cut < d.end {
					enclosingEnd = d.end
				}
			}
			var want []string
			for _, d := range decls {
				after := (enclosingEnd > 0 && d.start >= enclosingEnd) || (enclosingEnd == 0 && d.start > cut+eol)
				if d.end <= cut || (after && !inLiteral && !(unclosed && d.def)) {
					want = append(want, d.name)
				}
			}
			checkBroken(t, c, uri, version, src[:cut]+src[cut+eol:], want, fmt.Sprintf("%s line cut at %d", filepath.Base(path), cut))
		}
		c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uri}})
		c.diagnostics(uri)
	}
}
