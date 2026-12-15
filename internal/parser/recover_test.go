// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/lexer"
)

// checkAgainstParse: ParseAll reports an error exactly when Parse does, and its
// first error has Parse's text.
func checkAgainstParse(t *testing.T, label, src string, errs []*ParseError) {
	t.Helper()
	_, err := Parse(src)
	if err == nil {
		if len(errs) > 0 {
			t.Errorf("%s: Parse accepts, ParseAll reports %v", label, errs[0])
		}
		return
	}
	if len(errs) == 0 {
		t.Errorf("%s: Parse fails (%v), ParseAll reports nothing", label, err)
		return
	}
	if errs[0].Error() != err.Error() {
		t.Errorf("%s: first error\n got  %s\n want %s", label, errs[0].Error(), err.Error())
	}
}

func methodNames(prog *Program) []string {
	var out []string
	for _, m := range prog.Methods {
		out = append(out, m.Name)
	}
	return out
}

func errTexts(errs []*ParseError) []string {
	var out []string
	for _, e := range errs {
		out = append(out, e.Error())
	}
	return out
}

func TestParseAllCases(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		errs    []string // the errors' text, in order
		methods []string // the methods the program keeps
		body    string   // Sprint of the first method's body statements, joined by " | "
	}{
		{
			name:    "missing semicolon keeps the next statement",
			src:     "func f() {\n  def x as int init 1\n  def y as int init 2;\n}\nfunc g() {}\n",
			errs:    []string{`parse error at 3:3: expected SEMI to terminate define, got DEF ("def")`},
			methods: []string{"f", "g"},
			body:    "Define($y as int = Int(2))",
		},
		{
			name:    "unclosed paren",
			src:     "func f() {\n  print(1, 2;\n  g();\n}\nfunc h() {}\n",
			errs:    []string{`parse error at 2:13: expected RPAREN to close call argument list, got SEMI (";")`},
			methods: []string{"f", "h"},
			body:    "ExprStmt(Call(g))",
		},
		{
			name:    "stray closing brace",
			src:     "func f() {}\n}\nfunc g() {}\n",
			errs:    []string{`parse error at 2:1: unexpected token RBRACE ("}") in expression`},
			methods: []string{"f", "g"},
		},
		{
			name:    "broken func header",
			src:     "func f(a as) {\n  g();\n}\nfunc h() {}\n",
			errs:    []string{`parse error at 1:12: expected type, got RPAREN (")")`},
			methods: []string{"h"},
		},
		{
			name: "two errors, both reported",
			src:  "func f() { def x as int init ; }\nfunc g() { $y = ; }\nfunc h() {}\n",
			errs: []string{
				`parse error at 1:30: unexpected token SEMI (";") in expression`,
				`parse error at 2:17: unexpected token SEMI (";") in expression`,
			},
			methods: []string{"f", "g", "h"},
		},
		{
			name:    "truncated inside nested blocks: one error, the function kept",
			src:     "func f() {\n  if (true) {\n    while (false) {\n      g();",
			errs:    []string{`parse error at 4:11: expected RBRACE to end block, got EOF ("")`},
			methods: []string{"f"},
			body:    "If(Bool(true), Block[While(Bool(false), Block[ExprStmt(Call(g))])])",
		},
		{
			name:    "unclosed function body before the next function",
			src:     "func f() {\n  g();\n\nfunc h() {\n  k();\n}\n",
			errs:    []string{`parse error at 4:1: functions can only be defined at the top level`},
			methods: []string{"f", "h"},
			body:    "ExprStmt(Call(g))",
		},
		{
			// `as func ...` is a type, so the broken `def` reads on into the
			// next line's function; recovery goes back to that line.
			name:    "a declaration broken off before its type keeps the next function",
			src:     "def const MAX as\n\nfunc f(a as int) {\n  g();\n}\nfunc h() {}\n",
			errs:    []string{"parse error at 3:6: expected INIT (constants require an `init` initializer), got IDENT (\"f\")"},
			methods: []string{"f", "h"},
			body:    "ExprStmt(Call(g))",
		},
		{
			name:    "error in a match arm value drops the match only",
			src:     "func f() {\n  match ($x) {\n    when 1 2 { a(); }\n    else { b(); }\n  }\n  c();\n}\n",
			errs:    []string{`parse error at 3:12: expected LBRACE to begin block, got INT ("2")`},
			methods: []string{"f"},
			body:    "ExprStmt(Call(c))",
		},
		{
			name:    "missing comma in a map literal",
			src:     "func f() {\n  def m as map of string to int init {\"a\": 1 \"b\": 2};\n  c();\n}\n",
			errs:    []string{`parse error at 2:46: expected RBRACE to close map literal, got STRING ("b")`},
			methods: []string{"f"},
			body:    "ExprStmt(Call(c))",
		},
		{
			name: "unterminated string: the rest of its line is dropped",
			src:  "func f() {}\ndef s as string init \"abc\nfunc g() {}\n",
			errs: []string{
				`lex error at 2:22: unterminated string literal`,
				`parse error at 3:1: unexpected token FUNC ("func") in expression`,
			},
			methods: []string{"f", "g"},
		},
		{
			name: "a string running into a `}` on a later line",
			src:  "func f() {\n  def s as string init \"abc;\n  g();\n}\nfunc h() {}\n",
			errs: []string{
				"lex error at 4:1: unexpected `}` in string literal; write `\\}` for a literal `}`",
			},
			methods: []string{"f", "h"},
			body:    "Define($s as string = Call(g))",
		},
		{
			name: "unterminated block comment ends at its line end",
			src:  "func f() {}\n/* note\nfunc g() {}\n",
			errs: []string{
				`lex error at 2:1: unterminated block comment`,
			},
			methods: []string{"f", "g"},
		},
		{
			name:    "error inside an interpolation slot",
			src:     "func f() {\n  print(\"{1 +}\");\n  g();\n}\n",
			errs:    []string{`parse error at 2:14: unexpected token EOF ("") in expression`},
			methods: []string{"f"},
			body:    "ExprStmt(Call(g))",
		},
		{
			name:    "top-level statement error resyncs at the next declaration",
			src:     "print(1 2);\ndef x as int init 3;\nfunc f() {}\n",
			errs:    []string{`parse error at 1:9: expected RPAREN to close call argument list, got INT ("2")`},
			methods: []string{"f"},
		},
	}
	for _, c := range cases {
		prog, errs := ParseAll(c.src)
		if got := errTexts(errs); strings.Join(got, "\n") != strings.Join(c.errs, "\n") {
			t.Errorf("%s: errors\n got  %q\n want %q", c.name, got, c.errs)
		}
		if got := methodNames(prog); strings.Join(got, ",") != strings.Join(c.methods, ",") {
			t.Errorf("%s: methods %v, want %v", c.name, got, c.methods)
		}
		if c.body != "" && len(prog.Methods) > 0 {
			var parts []string
			for _, st := range prog.Methods[0].Body.Stmts {
				parts = append(parts, Sprint(st))
			}
			if got := strings.Join(parts, " | "); got != c.body {
				t.Errorf("%s: body\n got  %s\n want %s", c.name, got, c.body)
			}
		}
		checkAgainstParse(t, c.name, c.src, errs)
	}
}

func TestParseAllErrorCap(t *testing.T) {
	src := strings.Repeat("def x as int init ;\n", 150) + "func f() {}\n"
	_, errs := ParseAll(src)
	if len(errs) != MaxErrors+1 {
		t.Fatalf("%d errors, want %d", len(errs), MaxErrors+1)
	}
	if last := errs[MaxErrors]; last.Msg != "too many errors" || last.Line != 101 {
		t.Errorf("last error %v", last)
	}
	// The lexer's errors count toward the cap too.
	_, errs = ParseAll(strings.Repeat("def s as string init \"x\n", 150))
	if len(errs) != MaxErrors+1 || errs[MaxErrors].Msg != "too many errors" {
		t.Errorf("lex errors: %d errors, last %v", len(errs), errs[len(errs)-1])
	}
}

func TestParseAllCleanSource(t *testing.T) {
	for name, src := range corpusFiles(t) {
		prog, errs := ParseAll(src)
		if len(errs) != 0 {
			t.Errorf("%s: %v", name, errs[0])
			continue
		}
		want, _ := Parse(src)
		if Sprint(prog) != Sprint(want) {
			t.Errorf("%s: ParseAll's program differs from Parse's", name)
		}
	}
}

func TestParseAllTokens(t *testing.T) {
	toks, lexErrs := lexer.TokenizeRecover("func f() { g( }\nfunc h() {}\n", "a.j")
	if len(lexErrs) != 0 {
		t.Fatal(lexErrs)
	}
	prog, errs := ParseAllTokens(toks)
	if len(errs) != 1 || errs[0].File != "a.j" || len(prog.Methods) != 2 {
		t.Errorf("errs %v, methods %v", errs, methodNames(prog))
	}
	if _, errs := ParseAllTokens(nil); len(errs) != 1 || errs[0].Msg != "token stream must be non-empty and end with EOF" {
		t.Errorf("empty stream: %v", errs)
	}
}

// decl identifies a top-level declaration for the corpus test.
type decl struct {
	kind, name string
	line, col  int
}

func topDecls(prog *Program) []struct {
	d            decl
	endL, endCol int
} {
	var out []struct {
		d            decl
		endL, endCol int
	}
	add := func(kind, name string, n Node) {
		l, c := n.Start()
		el, ec := n.End()
		out = append(out, struct {
			d            decl
			endL, endCol int
		}{decl{kind, name, l, c}, el, ec})
	}
	for _, n := range prog.Imports {
		add("use", n.Name, n)
	}
	for _, n := range prog.ModuleImports {
		add("import", n.Path, n)
	}
	for _, n := range prog.Methods {
		add("func", n.Name, n)
	}
	for _, n := range prog.Structs {
		add("struct", n.Name, n)
	}
	for _, n := range prog.Enums {
		add("enum", n.Name, n)
	}
	for _, n := range prog.TopLevel {
		add("stmt", "", n)
	}
	return out
}

// offsetOf is the byte offset of (line, rune col) in src.
func offsetOf(src string, line, col int) int {
	off := 0
	for l := 1; l < line; l++ {
		i := strings.IndexByte(src[off:], '\n')
		if i < 0 {
			return len(src)
		}
		off += i + 1
	}
	for c := 1; c < col && off < len(src); c++ {
		_, size := utf8.DecodeRuneInString(src[off:])
		off += size
	}
	return off
}

// TestParseAllCorpusMutations breaks each corpus file by truncating it and by
// deleting one token, at several points each: ParseAll never panics, reports
// an error exactly when Parse does (with Parse's text first), and keeps every
// top-level declaration that lies entirely before the break.
func TestParseAllCorpusMutations(t *testing.T) {
	const points = 12
	for name, src := range corpusFiles(t) {
		orig, err := Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		origDecls := topDecls(orig)
		toks, err := lexer.Tokenize(src)
		if err != nil {
			t.Fatal(err)
		}
		var sig []lexer.Token
		for _, tk := range toks {
			if !isTrivia(tk.Type) && tk.Type != lexer.TOKEN_EOF {
				sig = append(sig, tk)
			}
		}
		for k := 0; k < points; k++ {
			tk := sig[(k*len(sig))/points+len(sig)/(2*points)]
			start := offsetOf(src, tk.Line, tk.Col)
			end := offsetOf(src, tk.EndLine, tk.EndCol)
			for _, m := range []struct {
				kind string
				text string
			}{
				{"truncate", src[:start]},
				{"delete", src[:start] + src[end:]},
			} {
				label := fmt.Sprintf("%s %s at %d:%d (%s)", name, m.kind, tk.Line, tk.Col, tk.Lexeme)
				prog, errs := parseAllNoPanic(t, label, m.text)
				if prog == nil {
					continue
				}
				if len(errs) > MaxErrors+1 {
					t.Errorf("%s: %d errors", label, len(errs))
				}
				checkAgainstParse(t, label, m.text, errs)
				have := map[decl]bool{}
				for _, d := range topDecls(prog) {
					have[d.d] = true
				}
				for _, d := range origDecls {
					if before(d.endL, d.endCol, tk.Line, tk.Col) && !have[d.d] {
						t.Errorf("%s: lost %s %s at %d:%d", label, d.d.kind, d.d.name, d.d.line, d.d.col)
					}
				}
			}
		}
	}
}

func parseAllNoPanic(t *testing.T, label, src string) (prog *Program, errs []*ParseError) {
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: panic: %v", label, r)
			prog = nil
		}
	}()
	return ParseAll(src)
}

// FuzzParseAll: ParseAll never panics, ends, reports an error exactly when
// Parse does (Parse's text first) and stays within the cap.
func FuzzParseAll(f *testing.F) {
	for _, c := range rangeCases {
		f.Add(c.src)
	}
	for _, src := range []string{
		"func f() {\n  def x as int init 1\n  g();\n}\n",
		"func f() { print(1, 2; }\n}\nfunc g(a as) {}",
		"match ($x) { when 1 2 { } }",
		"def s as string init \"a {1 +} b\n/* x\n",
		"for (def i in 0..) { $xs[] = ; }",
	} {
		f.Add(src)
	}
	f.Fuzz(func(t *testing.T, src string) {
		_, errs := ParseAll(src)
		if len(errs) > MaxErrors+1 {
			t.Fatalf("%d errors", len(errs))
		}
		_, err := Parse(src)
		if (err == nil) != (len(errs) == 0) {
			t.Fatalf("Parse err %v, ParseAll %d errors", err, len(errs))
		}
		if err != nil && errs[0].Error() != err.Error() {
			t.Fatalf("first error %q, Parse %q", errs[0].Error(), err.Error())
		}
	})
}

// A `)` inside a map literal does not close the literal's `{`.
func TestParseAllParenInsideBraces(t *testing.T) {
	src := "func f() {\n  m({\"a\": g(1 2)});\n  c();\n}\nfunc h() {}\n"
	prog, errs := ParseAll(src)
	if len(errs) != 1 || len(prog.Methods) != 2 || len(prog.Methods[0].Body.Stmts) != 1 {
		t.Errorf("errs %v, methods %v", errTexts(errs), methodNames(prog))
	}
	checkAgainstParse(t, "paren in braces", src, errs)
}

// A `def struct` or `def enum` reached inside a block ends it, as `func` does:
// a block cannot hold one, so the block was left unclosed (here the function's
// `}` closed a struct literal cut short). The declaration is kept.
func TestParseAllTypeDeclEndsBlock(t *testing.T) {
	for _, kw := range []string{"struct Pre {\n    text as string\n};", "enum Pre { A, B };"} {
		src := "func f(n as int) {\n    return Pre{text: strings.join\n}\n\ndef " + kw + "\nfunc g() { return; }\n"
		prog, errs := ParseAll(src)
		if len(errs) == 0 {
			t.Fatalf("%q: no error", kw)
		}
		if len(prog.Structs)+len(prog.Enums) != 1 {
			t.Errorf("%q: the type declaration is lost: %v", kw, errTexts(errs))
		}
		if got := methodNames(prog); len(got) != 2 {
			t.Errorf("%q: methods %v", kw, got)
		}
	}
}
