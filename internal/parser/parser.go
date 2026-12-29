// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync/atomic"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/types"
)

// ParseError carries source position so the caller can produce useful messages.
type ParseError struct {
	Msg  string
	File string
	Line int
	Col  int
	// Lex marks a lexer error ParseAll reports alongside the parse errors; its
	// text reads "lex error at ...", exactly as the *lexer.LexError's.
	Lex bool
}

func (e *ParseError) Error() string {
	kind := "parse"
	if e.Lex {
		kind = "lex"
	}
	if e.File != "" {
		return fmt.Sprintf("%s error at %s:%d:%d: %s", kind, e.File, e.Line, e.Col, e.Msg)
	}
	return fmt.Sprintf("%s error at %d:%d: %s", kind, e.Line, e.Col, e.Msg)
}

// Position implements the positioned-error interface used by the CLI.
func (e *ParseError) Position() (file string, line, col int) {
	return e.File, e.Line, e.Col
}

// Parse tokenizes the source and returns a *Program AST. Does NOT
// run the scope-analysis pass; call Resolve(prog) separately
// when preparing a program for execution. Splitting the two lets
// grammar-level tests focus on parse trees without wiring up scope
// context for every fragment.
func Parse(source string) (*Program, error) {
	toks, err := lexer.Tokenize(source)
	if err != nil {
		return nil, err
	}
	// We own toks (the lexer just produced them; nobody else holds the slice), so
	// compact in place instead of allocating a second full-length slice.
	p := &parser{tokens: stripTriviaInPlace(toks)}
	return p.parseProgram()
}

// ParseTokens parses an already-lexed token stream. Trivia
// tokens (comments, blank lines) are stripped before parsing - they
// pass through the formatter on the raw lexer stream and don't reach
// here. Same scope-analysis contract as Parse: run Resolve(prog)
// yourself before execution.
func ParseTokens(toks []lexer.Token) (*Program, error) {
	stripped := stripTrivia(toks)
	// The parser indexes past the current token; a stream that is empty or does
	// not end with EOF would panic, so reject it as a parse error instead.
	if len(stripped) == 0 || stripped[len(stripped)-1].Type != lexer.TOKEN_EOF {
		return nil, &ParseError{Msg: "token stream must be non-empty and end with EOF"}
	}
	p := &parser{tokens: stripped}
	return p.parseProgram()
}

// MaxErrors is how many errors ParseAll and ParseAllTokens report; past it
// they add one "too many errors" error and stop.
const MaxErrors = 100

// ParseAll parses source like Parse but does not stop at the first error: it
// records each lex and parse error and resynchronises (see recover.go), so the
// program holds every declaration and statement that parsed. errs is empty
// exactly when Parse succeeds; otherwise its first entry has the text of the
// error Parse returns. Lex errors come first, then parse errors, each group in
// source order. At most MaxErrors errors, then one "too many errors". The
// program is never nil. Like Parse, it does not run Resolve.
func ParseAll(source string) (*Program, []*ParseError) {
	toks, lexErrs := lexer.TokenizeRecover(source, "")
	return parseAllTokens(stripTriviaInPlace(toks), lexErrs)
}

// ParseAllTokens is ParseAll over an already-lexed token stream: typically
// lexer.TokenizeRecover's, then the preprocessor's. lexErrs, the errors
// TokenizeRecover reported, are returned first (as ParseErrors with Lex set)
// and count toward the cap.
func ParseAllTokens(toks []lexer.Token, lexErrs ...*lexer.LexError) (*Program, []*ParseError) {
	return parseAllTokens(stripTrivia(toks), lexErrs)
}

func parseAllTokens(toks []lexer.Token, lexErrs []*lexer.LexError) (*Program, []*ParseError) {
	p := &parser{tokens: toks, recovering: true}
	for _, le := range lexErrs {
		p.recordErr(le)
	}
	if p.halted {
		// The lexer filled the cap: parse on for the program, record no more.
		p.halted, p.muted = false, true
	}
	if len(toks) == 0 || toks[len(toks)-1].Type != lexer.TOKEN_EOF {
		p.recordErr(&ParseError{Msg: "token stream must be non-empty and end with EOF"})
		return &Program{pos: pos{Line: 1, Col: 1}}, p.errs
	}
	return p.parseAll()
}

func isTrivia(t lexer.TokenType) bool {
	switch t {
	case lexer.TOKEN_COMMENT_LINE, lexer.TOKEN_COMMENT_BLOCK,
		lexer.TOKEN_COMMENT_SHEBANG, lexer.TOKEN_BLANK_LINE:
		return true
	}
	return false
}

// stripTrivia drops comment and blank-line tokens without mutating toks (the
// ParseTokens input is caller-owned). The parser doesn't model comments; the
// formatter consumes them from the raw lexer stream instead. A trivia-free slice
// is returned as-is (no copy); otherwise a fresh compacted slice - `toks[:0]`
// would compact the caller's backing array in place.
func stripTrivia(toks []lexer.Token) []lexer.Token {
	if !hasTrivia(toks) {
		return toks
	}
	out := make([]lexer.Token, 0, len(toks))
	for _, t := range toks {
		if !isTrivia(t.Type) {
			out = append(out, t)
		}
	}
	return out
}

// stripTriviaInPlace compacts toks in place, reusing its backing array. Safe only
// when the caller owns toks and does not read it afterward - the Parse(source)
// path, whose tokens the lexer just produced for us and nobody else holds. It
// avoids a second full-length token slice per parse. ParseTokens must not use it.
func stripTriviaInPlace(toks []lexer.Token) []lexer.Token {
	out := toks[:0]
	for _, t := range toks {
		if !isTrivia(t.Type) {
			out = append(out, t)
		}
	}
	return out
}

func hasTrivia(toks []lexer.Token) bool {
	for _, t := range toks {
		if isTrivia(t.Type) {
			return true
		}
	}
	return false
}

// fileState is the state of one parse that the root parser shares with the
// sub-parsers of interpolation slots.
type fileState struct {
	// slotBytes is how many more bytes may be lexed from slots, slotLimit the
	// amount it started at. Each `{expr}` slot is tokenised again by a
	// sub-parser; a slot that is itself an interpolated string repeats that, so
	// a nested `"{"{...}"}"` scans a copy of everything beneath it per level:
	// the cost is depth times payload, which exprDepth alone does not bound.
	slotBytes, slotLimit int
	// slotTokens counts the tokens lexed from slots, against limits.MaxTokens.
	// The lexer's token budget covers the main stream only, and each slot is
	// lexed again on its own, so without this a few strings full of slots could
	// hold any number of tokens.
	slotTokens int
	// aliases holds the names `use X as NAME;` and `import "..." as NAME;` give.
	aliases map[string]bool
}

// minSlotBytes is the least a file may re-lex from interpolation slots, so a
// small file may nest them deeply.
const minSlotBytes = 1 << 20

// shared returns the parse's fileState, built from the main token stream on
// first use. The slot budget is four times the slot text of that stream:
// lexing every slot once takes one share, each further nesting level at most
// another.
func (p *parser) shared() *fileState {
	if p.file != nil {
		return p.file
	}
	f := &fileState{aliases: map[string]bool{}}
	for k := range p.tokens {
		t := &p.tokens[k]
		switch t.Type {
		case lexer.TOKEN_STRING_INTERP:
			for _, sp := range t.Parts {
				if sp.IsExpr {
					f.slotLimit += 4 * len(sp.Text)
				}
			}
		case lexer.TOKEN_USE, lexer.TOKEN_IMPORT:
			if k+3 < len(p.tokens) && p.tokens[k+2].Type == lexer.TOKEN_AS {
				f.aliases[p.tokens[k+3].Lexeme] = true
			}
		}
	}
	f.slotLimit = max(minSlotBytes, f.slotLimit)
	f.slotBytes = f.slotLimit
	p.file = f
	return f
}

// isAlias reports whether the file gives a library or module the name name.
func (p *parser) isAlias(name string) bool { return p.shared().aliases[name] }

type parser struct {
	tokens []lexer.Token
	pos    int
	// seed, when non-nil, is a pre-parsed primary that parsePrimaryAtom returns
	// instead of consuming tokens. It lets tryParseIndexAssign hand an
	// already-parsed lvalue chain back into the expression ladder (a non-`=`
	// statement) without re-parsing the chain from scratch.
	seed Expr
	// exprDepth tracks structural expression nesting so parseExpr can reject
	// input that would overflow the Go stack (the interpreter has no recover();
	// a stack overflow is a fatal, uncatchable crash). See parseExpr.
	exprDepth int
	// stmtDepth and typeDepth are the statement-block and compound-type analogues
	// of exprDepth: nested `if`/`while`/`for`/`match`/`try` bodies recurse through
	// parseBlock, and `list of`/`map of` recurse through parseType, each with no
	// natural bound. Both descents (and the resolver + interpreter that rewalk the
	// same trees) would overflow the fixed TinyGo goroutine stack on deeply nested
	// generated input; the counters cap them at limits.MaxNestingDepth.
	stmtDepth int
	typeDepth int
	// file is what the root parser and its sub-parsers (one per `{expr}` slot)
	// share; see shared.
	file *fileState
	// noStructLit suppresses parsing a trailing `Name{...}` as a struct literal in
	// a header position where the `{` must instead open a block - specifically a
	// `match` subject and a `when` value. Zero value (false) = struct literals
	// allowed everywhere (the normal case). It is set true only while parsing a
	// `when` value list and cleared again on entering any bracketed sub-expression
	// (`( )`, `[ ]`, a call's args, a list / map / struct-literal body), where a
	// `{` is unambiguous - so `when (Point{x:1})` and `when f(Rec{n:1})` still
	// work. Mirrors Go's `exprLev` composite-literal rule.
	noStructLit bool
	// typeParams are the type parameters of the generic function being parsed:
	// a bare type name that is one of them is a TypeVar.
	typeParams []types.TypeParam

	// Error recovery, set only by ParseAll / ParseAllTokens (recover.go).
	// recovering turns a statement's or declaration's error into a recorded
	// error and a resync instead of a return. unwind is set when a block ends
	// without its `}` (at EOF, or at a keyword only the top level takes):
	// every enclosing block then returns what it holds, and errors on the way
	// out are not recorded, until the top level clears it. halted is set at
	// the error cap and stops the parse; muted drops further errors (the
	// lexer already filled the cap).
	recovering bool
	errs       []*ParseError
	unwind     bool
	halted     bool
	muted      bool
}

// allowStructLit clears noStructLit for the rest of the calling function
// (restoring the prior value on return). Call it right after consuming an opening
// bracket, where a `{` can only be a struct-literal body, never a block - so a
// `match`/`when` header suppression does not leak into the bracketed contents.
func (p *parser) allowStructLit() func() {
	saved := p.noStructLit
	p.noStructLit = false
	return func() { p.noStructLit = saved }
}

func (p *parser) peek() lexer.Token       { return p.tokens[p.pos] }
func (p *parser) peekN(n int) lexer.Token { return p.tokens[p.pos+n] }
func (p *parser) advance() lexer.Token {
	t := p.tokens[p.pos]
	if t.Type != lexer.TOKEN_EOF {
		p.pos++
	}
	return t
}

func (p *parser) check(tt lexer.TokenType) bool { return p.peek().Type == tt }

func (p *parser) match(tt lexer.TokenType) (lexer.Token, bool) {
	if p.check(tt) {
		return p.advance(), true
	}
	return lexer.Token{}, false
}

// describeLexeme bounds a token lexeme for an error diagnostic. A large string
// or numeric literal in an error-producing position would otherwise be echoed in
// full - a 1 MiB literal becomes a 1 MiB parse-error message the CLI then renders
// with carets. Keeps the first ~128 runes and marks the truncation. Identifiers
// are already 64-capped by the lexer, so this only bites string / number
// lexemes. The rune loop stops at the cap, so it never materialises a big []rune.
func describeLexeme(lex string) string {
	const maxRunes = 128
	n := 0
	for i := range lex {
		if n == maxRunes {
			return lex[:i] + "..."
		}
		n++
	}
	return lex
}

// numErrReason returns a bounded reason for a strconv parse failure without the
// offending numeral. A *strconv.NumError's Error() re-embeds the whole `Num`
// string ("...parsing \"7777...(1 MiB)...\": value out of range"), which would
// re-introduce the very lexeme describeLexeme just truncated; its `.Err` field is
// the short reason ("value out of range" / "invalid syntax") with no number.
func numErrReason(err error) string {
	if ne, ok := err.(*strconv.NumError); ok {
		return ne.Err.Error()
	}
	return describeLexeme(err.Error())
}

func (p *parser) expect(tt lexer.TokenType, ctx string) (lexer.Token, error) {
	t := p.peek()
	if t.Type != tt {
		msg := fmt.Sprintf("expected %s %s, got %s (%q)", tt, ctx, t.Type, describeLexeme(t.Lexeme))
		// When a name was expected but a reserved word turned up (`def when ...`,
		// `func to() ...`), name the cause - the bare "expected IDENT, got WHEN"
		// reads oddly far from "`when` cannot be a name".
		if tt == lexer.TOKEN_IDENT && isReservedWordToken(t) {
			msg = fmt.Sprintf("%s - `%s` is a reserved word and cannot be used as a name", msg, t.Lexeme)
		}
		return t, &ParseError{Msg: msg, File: t.File, Line: t.Line, Col: t.Col}
	}
	return p.advance(), nil
}

// isReservedWordToken reports whether t is a reserved word (a keyword or type
// keyword) sitting where an identifier was expected: its lexeme is
// identifier-shaped but its token type is not TOKEN_IDENT.
func isReservedWordToken(t lexer.Token) bool {
	if t.Type == lexer.TOKEN_IDENT || t.Lexeme == "" {
		return false
	}
	c := t.Lexeme[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// ---- Grammar ----
//
//   program     := { importStmt | methodDef } EOF
//   importStmt  := "import" IDENT ";"
//   methodDef   := "def" IDENT "(" ")" block
//   block       := "{" { statement } "}"
//   statement   := defineStmt | exprStmt
//   defineStmt  := "define" VARREF "as" type "init" expr ";"
//   exprStmt    := expr ";"
//   type        := "int" | "string"
//   expr        := addExpr
//   addExpr     := mulExpr { ("+"|"-") mulExpr }
//   mulExpr     := unary { ("*"|"/"|"%") unary }
//   unary       := primary           (no prefix operators at this level)
//   primary     := INT | STRING | VARREF | call | "(" expr ")"
//   call        := IDENT "(" [ expr { "," expr } ] ")"

func (p *parser) parseProgram() (*Program, error) {
	prog := &Program{pos: pos{Line: 1, Col: 1}}
	for {
		if t := p.peek(); t.Type == lexer.TOKEN_EOF {
			prog.setEnd(t.Line, t.Col)
			return prog, nil
		}
		if p.halted {
			eof := p.tokens[len(p.tokens)-1]
			prog.setEnd(eof.Line, eof.Col)
			return prog, nil
		}
		start, snap := p.pos, p.snapshot()
		if err := p.parseTopDecl(prog); err != nil {
			if !p.recovering {
				return nil, err
			}
			p.restore(snap)
			if !p.unwind {
				p.recordErr(err)
			}
			p.unwind = false
			p.sync(start, true)
		}
		p.unwind = false
	}
}

// parseTopDecl parses one top-level declaration or statement and appends it to
// prog, its range set.
func (p *parser) parseTopDecl(prog *Program) error {
	t := p.peek()
	switch t.Type {
	case lexer.TOKEN_USE:
		// Library import (`use NAME;`). An `include` is spliced away by
		// the preprocessor; a module `import` is the case below.
		imp, err := p.parseImport()
		if err != nil {
			return err
		}
		p.close(imp)
		prog.Imports = append(prog.Imports, imp)
	case lexer.TOKEN_IMPORT:
		// `import "path.j" [as NAME];` - a module import (the preprocessor
		// passes it through; the interpreter's loader resolves and runs it).
		m, err := p.parseModuleImport()
		if err != nil {
			return err
		}
		p.close(m)
		prog.ModuleImports = append(prog.ModuleImports, m)
	case lexer.TOKEN_EXPORT:
		// `export` publishes a module's `def const` / `def struct` /
		// `def enum` / `func`. It is only valid at the top level in front
		// of one of those four forms; anything else is a parse error.
		return p.parseExported(prog)
	case lexer.TOKEN_FUNC:
		// `func NAME() { ... }` - methods are hoisted so they can be
		// called regardless of textual order.
		m, err := p.parseMethodDef()
		if err != nil {
			return err
		}
		p.close(m)
		prog.Methods = append(prog.Methods, m)
	case lexer.TOKEN_DEFINE:
		// `def struct Name { ... };` is top-level only and hoisted
		// alongside methods. Plain `def NAME as T ...;` falls through
		// to parseStatement. Two-token lookahead distinguishes them.
		if p.peekN(1).Type == lexer.TOKEN_STRUCT {
			sd, err := p.parseStructDef()
			if err != nil {
				return err
			}
			p.close(sd)
			prog.Structs = append(prog.Structs, sd)
			return nil
		}
		if p.peekN(1).Type == lexer.TOKEN_ENUM {
			ed, err := p.parseEnumDef()
			if err != nil {
				return err
			}
			p.close(ed)
			prog.Enums = append(prog.Enums, ed)
			return nil
		}
		fallthrough
	default:
		// Any other top-level statement: def / assign / if / while / for / expr.
		st, err := p.parseStatement()
		if err != nil {
			return err
		}
		prog.TopLevel = append(prog.TopLevel, st)
	}
	return nil
}

// parseImport parses a `use NAME;` or `use NAME as ALIAS;` library import.
// (File imports are handled by the preprocessor and never reach the parser.)
//
// The optional `as ALIAS` clause renames the namespace at the use site: after
// `use bio as b;`, only `b.translate(...)` resolves; `bio.` errors with a
// "did you mean `b`?" hint. The alias follows the same identifier rule as
// any other Jennifer name (letters only, no `_`).
// parseModuleImport parses `import "path.j" [as NAME];`. The path is a
// quoted, `.j`-suffixed string; the optional `as NAME` names the module's
// namespace prefix (bare form derives it from the file stem in the
// interpreter). The preprocessor has already rejected the unquoted mistake.
func (p *parser) parseModuleImport() (*ModuleImportStmt, error) {
	imp, _ := p.match(lexer.TOKEN_IMPORT)
	path, err := p.expect(lexer.TOKEN_STRING, "a quoted module path after `import`")
	if err != nil {
		return nil, err
	}
	// A deck reference (`@scope/package/`) need not end in `.j`: the trailing
	// slash expands to the package-named entry file at resolve time. Every other
	// module path is a file and must end in `.j`.
	if !strings.HasSuffix(path.Lexeme, ".j") && !strings.HasPrefix(path.Lexeme, "@") {
		return nil, &ParseError{Msg: fmt.Sprintf("module path %q must end in `.j`", describeLexeme(path.Lexeme)), File: path.File, Line: path.Line, Col: path.Col}
	}
	m := &ModuleImportStmt{pos: pos{File: imp.File, Line: imp.Line, Col: imp.Col}, Path: path.Lexeme}
	if _, ok := p.match(lexer.TOKEN_AS); ok {
		alias, err := p.expect(lexer.TOKEN_IDENT, "after `as` in `import`")
		if err != nil {
			return nil, err
		}
		if containsUnderscore(alias.Lexeme) {
			return nil, &ParseError{Msg: fmt.Sprintf("module alias %q may not contain `_`", alias.Lexeme), File: alias.File, Line: alias.Line, Col: alias.Col}
		}
		m.AsName = alias.Lexeme
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "after `import` statement"); err != nil {
		return nil, err
	}
	return m, nil
}

func (p *parser) parseImport() (*ImportStmt, error) {
	use, _ := p.match(lexer.TOKEN_USE)
	// `use task;` activates the task library. `task` is a type
	// keyword so it doesn't land in the IDENT bucket; accept it here
	// as a one-off so the library name matches the namespace prefix
	// (`task.wait` at call sites). (`channel` is a contextual keyword,
	// lexed as IDENT, so `use channel;` needs no special case.)
	if t, ok := p.match(lexer.TOKEN_TASK); ok {
		imp := &ImportStmt{pos: pos{File: use.File, Line: use.Line, Col: use.Col}, Name: "task"}
		if _, ok := p.match(lexer.TOKEN_AS); ok {
			alias, err := p.expect(lexer.TOKEN_IDENT, "after `as` in `use`")
			if err != nil {
				return nil, err
			}
			if containsUnderscore(alias.Lexeme) {
				return nil, &ParseError{Msg: fmt.Sprintf("library alias %q may not contain `_`", alias.Lexeme), File: alias.File, Line: alias.Line, Col: alias.Col}
			}
			imp.AsName = alias.Lexeme
		}
		if _, err := p.expect(lexer.TOKEN_SEMI, "after `use` statement"); err != nil {
			return nil, err
		}
		_ = t
		return imp, nil
	}
	name, err := p.expect(lexer.TOKEN_IDENT, "after `use`")
	if err != nil {
		return nil, err
	}
	if containsUnderscore(name.Lexeme) {
		return nil, &ParseError{Msg: fmt.Sprintf("library name %q may not contain `_`", name.Lexeme), File: name.File, Line: name.Line, Col: name.Col}
	}
	imp := &ImportStmt{pos: pos{File: use.File, Line: use.Line, Col: use.Col}, Name: name.Lexeme}
	if _, ok := p.match(lexer.TOKEN_AS); ok {
		alias, err := p.expect(lexer.TOKEN_IDENT, "after `as` in `use`")
		if err != nil {
			return nil, err
		}
		if containsUnderscore(alias.Lexeme) {
			return nil, &ParseError{Msg: fmt.Sprintf("library alias %q may not contain `_`", alias.Lexeme), File: alias.File, Line: alias.Line, Col: alias.Col}
		}
		imp.AsName = alias.Lexeme
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "after `use` statement"); err != nil {
		return nil, err
	}
	return imp, nil
}

func (p *parser) parseMethodDef() (*MethodDef, error) {
	def, _ := p.match(lexer.TOKEN_FUNC)
	name, err := p.expect(lexer.TOKEN_IDENT, "after `func`")
	if err != nil {
		return nil, err
	}
	if containsUnderscore(name.Lexeme) {
		return nil, &ParseError{Msg: fmt.Sprintf("function name %q may not contain `_` (use camelCase: `myFunction`)", name.Lexeme), File: name.File, Line: name.Line, Col: name.Col}
	}
	tparams, err := p.parseTypeParams(name)
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_LPAREN, "after function name"); err != nil {
		return nil, err
	}
	// The names are types in the signature and the body, func literals in it
	// included. Functions do not nest, so one list is enough.
	p.typeParams = tparams
	m, err := p.parseFuncRest(def, name.Lexeme)
	p.typeParams = nil
	if err != nil {
		return nil, err
	}
	if len(tparams) > 0 {
		m.TypeParams = tparams
		m.instances = &instanceTable{}
		if err := checkTypeParamsUsed(m); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// parseFuncRest parses a function after its `(`: the parameters, the optional
// `as T` result and the body. A named declaration and a func literal (M32.4)
// share it.
func (p *parser) parseFuncRest(def lexer.Token, name string) (*MethodDef, error) {
	var params []Param
	if !p.check(lexer.TOKEN_RPAREN) {
		for {
			// `name as TYPE`, `name? as TYPE`, `...name as list of TYPE`
			dots, variadic := p.match(lexer.TOKEN_ELLIPSIS)
			if v := p.peek(); v.Type == lexer.TOKEN_VARREF {
				return nil, &ParseError{
					Msg:  fmt.Sprintf("parameter name has no `$`: write `%s as TYPE`", v.Lexeme),
					File: v.File, Line: v.Line, Col: v.Col,
				}
			}
			pname, err := p.expect(lexer.TOKEN_IDENT, "for parameter name")
			if err != nil {
				return nil, err
			}
			if containsUnderscore(pname.Lexeme) {
				return nil, &ParseError{Msg: fmt.Sprintf("parameter name %q may not contain `_` (use camelCase)", pname.Lexeme), File: pname.File, Line: pname.Line, Col: pname.Col}
			}
			q, optional := p.match(lexer.TOKEN_QUESTION)
			if optional && variadic {
				return nil, &ParseError{
					Msg:  fmt.Sprintf("parameter %q cannot be variadic and optional: a variadic parameter already takes no argument", pname.Lexeme),
					File: q.File, Line: q.Line, Col: q.Col,
				}
			}
			if _, err := p.expect(lexer.TOKEN_AS, "after parameter name"); err != nil {
				return nil, err
			}
			ptype, err := p.parseType()
			if err != nil {
				return nil, err
			}
			if variadic && ptype.Kind != TypeList {
				return nil, &ParseError{
					Msg:  fmt.Sprintf("variadic parameter %q must be a list, as in `...%s as list of %s`", pname.Lexeme, pname.Lexeme, ptype),
					File: dots.File, Line: dots.Line, Col: dots.Col,
				}
			}
			params = append(params, Param{Name: pname.Lexeme, Type: ptype, File: pname.File, Line: pname.Line, Col: pname.Col, Optional: optional, Variadic: variadic})
			if _, ok := p.match(lexer.TOKEN_COMMA); !ok {
				break
			}
		}
	}
	for _, prm := range params[:max(len(params)-1, 0)] {
		if prm.Optional {
			return nil, &ParseError{
				Msg:  fmt.Sprintf("parameter %q is optional but not the last: only the last parameter may be optional", prm.Name),
				File: prm.File, Line: prm.Line, Col: prm.Col,
			}
		}
		if prm.Variadic {
			return nil, &ParseError{
				Msg:  fmt.Sprintf("parameter %q is variadic but not the last: only the last parameter may be variadic", prm.Name),
				File: prm.File, Line: prm.Line, Col: prm.Col,
			}
		}
	}
	if _, err := p.expect(lexer.TOKEN_RPAREN, "to close parameter list"); err != nil {
		return nil, err
	}
	var ret *Type
	if _, ok := p.match(lexer.TOKEN_AS); ok {
		rt, err := p.parseType()
		if err != nil {
			return nil, err
		}
		ret = &rt
	}
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &MethodDef{pos: pos{File: def.File, Line: def.Line, Col: def.Col}, Name: name, Params: params, ReturnType: ret, Body: body}, nil
}

// parseExported consumes a leading `export` and the top-level declaration it
// marks - `func`, `def struct`, or `def const` - appending it to the program
// with Exported set. `export` in front of anything else (a mutable `def`, a
// statement, or nothing) is a positioned parse error. Whether a program may
// contain `export` at all (module vs script) is decided at load time, not
// here.
func (p *parser) parseExported(prog *Program) error {
	exp, _ := p.match(lexer.TOKEN_EXPORT)
	switch {
	case p.peek().Type == lexer.TOKEN_FUNC:
		m, err := p.parseMethodDef()
		if err != nil {
			return err
		}
		m.Exported = true
		p.closeExported(m, exp)
		prog.Methods = append(prog.Methods, m)
		return nil
	case p.peek().Type == lexer.TOKEN_DEFINE && p.peekN(1).Type == lexer.TOKEN_STRUCT:
		sd, err := p.parseStructDef()
		if err != nil {
			return err
		}
		sd.Exported = true
		p.closeExported(sd, exp)
		prog.Structs = append(prog.Structs, sd)
		return nil
	case p.peek().Type == lexer.TOKEN_DEFINE && p.peekN(1).Type == lexer.TOKEN_ENUM:
		ed, err := p.parseEnumDef()
		if err != nil {
			return err
		}
		ed.Exported = true
		p.closeExported(ed, exp)
		prog.Enums = append(prog.Enums, ed)
		return nil
	case p.peek().Type == lexer.TOKEN_DEFINE && p.peekN(1).Type == lexer.TOKEN_CONST:
		st, err := p.parseDefineLike()
		if err != nil {
			return err
		}
		d, ok := st.(*DefineStmt)
		if !ok || !d.IsConst {
			return &ParseError{Msg: "only `def const`, `def struct`, `def enum`, and `func` can be exported", File: exp.File, Line: exp.Line, Col: exp.Col}
		}
		d.Exported = true
		p.closeExported(d, exp)
		prog.TopLevel = append(prog.TopLevel, st)
		return nil
	default:
		return &ParseError{Msg: "`export` must precede a top-level `def const`, `def struct`, `def enum`, or `func`", File: exp.File, Line: exp.Line, Col: exp.Col}
	}
}

// parseStructDef parses `def struct Name { field as type, ... };`.
// The leading `def` and `struct` tokens are at the head of
// the program token stream; we consume both, then the name, then a
// brace-delimited comma-separated field list, then the closing `;`.
// Top-level only - parseProgram does the dispatch.
func (p *parser) parseStructDef() (*StructDef, error) {
	def, _ := p.match(lexer.TOKEN_DEFINE)
	if _, err := p.expect(lexer.TOKEN_STRUCT, "after `def`"); err != nil {
		return nil, err
	}
	name, err := p.expect(lexer.TOKEN_IDENT, "for struct name")
	if err != nil {
		return nil, err
	}
	if containsUnderscore(name.Lexeme) {
		return nil, &ParseError{Msg: fmt.Sprintf("struct name %q may not contain `_` (use PascalCase or camelCase)", name.Lexeme), File: name.File, Line: name.Line, Col: name.Col}
	}
	if _, err := p.expect(lexer.TOKEN_LBRACE, "after struct name"); err != nil {
		return nil, err
	}
	var fields []StructField
	seen := map[string]bool{}
	if !p.check(lexer.TOKEN_RBRACE) {
		for {
			if v := p.peek(); v.Type == lexer.TOKEN_VARREF {
				return nil, &ParseError{
					Msg:  fmt.Sprintf("field name has no `$`: write `%s as TYPE`", v.Lexeme),
					File: v.File, Line: v.Line, Col: v.Col,
				}
			}
			fname, err := p.expectFieldName("for struct field name")
			if err != nil {
				return nil, err
			}
			if containsUnderscore(fname.Lexeme) {
				return nil, &ParseError{Msg: fmt.Sprintf("struct field name %q may not contain `_` (use camelCase)", fname.Lexeme), File: fname.File, Line: fname.Line, Col: fname.Col}
			}
			if seen[fname.Lexeme] {
				return nil, &ParseError{Msg: fmt.Sprintf("struct field %q declared twice", fname.Lexeme), File: fname.File, Line: fname.Line, Col: fname.Col}
			}
			seen[fname.Lexeme] = true
			if _, err := p.expect(lexer.TOKEN_AS, "after struct field name"); err != nil {
				return nil, err
			}
			ftype, err := p.parseType()
			if err != nil {
				return nil, err
			}
			field := StructField{Name: fname.Lexeme, Type: ftype, File: fname.File, Line: fname.Line, Col: fname.Col}
			if _, ok := p.match(lexer.TOKEN_INIT); ok {
				from := p.pos
				if field.Default, err = p.parseExpr(); err != nil {
					return nil, err
				}
				field.DefaultText = tokenText(p.tokens[from:p.pos])
				field.DefaultMemo = &atomic.Value{}
			}
			fields = append(fields, field)
			if _, ok := p.match(lexer.TOKEN_COMMA); !ok {
				break
			}
			// Trailing comma before `}` is allowed.
			if p.check(lexer.TOKEN_RBRACE) {
				break
			}
		}
	}
	if _, err := p.expect(lexer.TOKEN_RBRACE, "to close struct field list"); err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate struct definition"); err != nil {
		return nil, err
	}
	return &StructDef{pos: pos{File: def.File, Line: def.Line, Col: def.Col}, Name: name.Lexeme, Fields: fields}, nil
}

// parseEnumDef parses `def enum Name { Variant [ { field as type, ... } ], ... };`.
// Each variant is a PascalCase identifier, optionally carrying a mini-struct
// field list. Mirrors parseStructDef's shape (name / field rules, trailing
// comma, duplicate detection).
func (p *parser) parseEnumDef() (*EnumDef, error) {
	def, _ := p.match(lexer.TOKEN_DEFINE)
	if _, err := p.expect(lexer.TOKEN_ENUM, "after `def`"); err != nil {
		return nil, err
	}
	name, err := p.expect(lexer.TOKEN_IDENT, "for enum name")
	if err != nil {
		return nil, err
	}
	if containsUnderscore(name.Lexeme) {
		return nil, &ParseError{Msg: fmt.Sprintf("enum name %q may not contain `_` (use PascalCase)", name.Lexeme), File: name.File, Line: name.Line, Col: name.Col}
	}
	if _, err := p.expect(lexer.TOKEN_LBRACE, "after enum name"); err != nil {
		return nil, err
	}
	var variants []EnumVariant
	seen := map[string]bool{}
	if p.check(lexer.TOKEN_RBRACE) {
		return nil, &ParseError{Msg: fmt.Sprintf("enum %q must declare at least one variant", name.Lexeme), File: name.File, Line: name.Line, Col: name.Col}
	}
	for {
		vname, err := p.expect(lexer.TOKEN_IDENT, "for enum variant name")
		if err != nil {
			return nil, err
		}
		if containsUnderscore(vname.Lexeme) {
			return nil, &ParseError{Msg: fmt.Sprintf("enum variant name %q may not contain `_` (use PascalCase)", vname.Lexeme), File: vname.File, Line: vname.Line, Col: vname.Col}
		}
		if seen[vname.Lexeme] {
			return nil, &ParseError{Msg: fmt.Sprintf("enum variant %q declared twice", vname.Lexeme), File: vname.File, Line: vname.Line, Col: vname.Col}
		}
		seen[vname.Lexeme] = true
		var fields []StructField
		// Optional payload: `{ field as type, ... }`. A payload-less variant
		// (`Empty`) has no brace.
		if p.check(lexer.TOKEN_LBRACE) {
			p.advance()
			fseen := map[string]bool{}
			if !p.check(lexer.TOKEN_RBRACE) {
				for {
					if v := p.peek(); v.Type == lexer.TOKEN_VARREF {
						return nil, &ParseError{
							Msg:  fmt.Sprintf("field name has no `$`: write `%s as TYPE`", v.Lexeme),
							File: v.File, Line: v.Line, Col: v.Col,
						}
					}
					fname, err := p.expectFieldName("for enum variant field name")
					if err != nil {
						return nil, err
					}
					if containsUnderscore(fname.Lexeme) {
						return nil, &ParseError{Msg: fmt.Sprintf("enum variant field name %q may not contain `_` (use camelCase)", fname.Lexeme), File: fname.File, Line: fname.Line, Col: fname.Col}
					}
					if fseen[fname.Lexeme] {
						return nil, &ParseError{Msg: fmt.Sprintf("enum variant field %q declared twice", fname.Lexeme), File: fname.File, Line: fname.Line, Col: fname.Col}
					}
					fseen[fname.Lexeme] = true
					if _, err := p.expect(lexer.TOKEN_AS, "after enum variant field name"); err != nil {
						return nil, err
					}
					ftype, err := p.parseType()
					if err != nil {
						return nil, err
					}
					field := StructField{Name: fname.Lexeme, Type: ftype, File: fname.File, Line: fname.Line, Col: fname.Col}
					if _, ok := p.match(lexer.TOKEN_INIT); ok {
						from := p.pos
						if field.Default, err = p.parseExpr(); err != nil {
							return nil, err
						}
						field.DefaultText = tokenText(p.tokens[from:p.pos])
						field.DefaultMemo = &atomic.Value{}
					}
					fields = append(fields, field)
					if _, ok := p.match(lexer.TOKEN_COMMA); !ok {
						break
					}
					if p.check(lexer.TOKEN_RBRACE) {
						break
					}
				}
			}
			if _, err := p.expect(lexer.TOKEN_RBRACE, "to close enum variant field list"); err != nil {
				return nil, err
			}
		}
		variants = append(variants, EnumVariant{Name: vname.Lexeme, Fields: fields, File: vname.File, Line: vname.Line, Col: vname.Col})
		if _, ok := p.match(lexer.TOKEN_COMMA); !ok {
			break
		}
		// Trailing comma before `}` is allowed.
		if p.check(lexer.TOKEN_RBRACE) {
			break
		}
	}
	if _, err := p.expect(lexer.TOKEN_RBRACE, "to close enum variant list"); err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate enum definition"); err != nil {
		return nil, err
	}
	return &EnumDef{pos: pos{File: def.File, Line: def.Line, Col: def.Col}, Name: name.Lexeme, Variants: variants}, nil
}

func (p *parser) parseBlock() (*Block, error) {
	// A block's statements are a normal context, also when the block sits in
	// one that suppresses struct literals (a `spawn { ... }` in a `when` value).
	defer p.allowStructLit()()
	lb, err := p.expect(lexer.TOKEN_LBRACE, "to begin block")
	if err != nil {
		return nil, err
	}
	if p.stmtDepth >= limits.MaxNestingDepth {
		return nil, &ParseError{
			Msg:  fmt.Sprintf("block nesting exceeds %d levels", limits.MaxNestingDepth),
			File: lb.File, Line: lb.Line, Col: lb.Col,
		}
	}
	p.stmtDepth++
	defer func() { p.stmtDepth-- }()
	block := &Block{pos: pos{File: lb.File, Line: lb.Line, Col: lb.Col}}
	for !p.check(lexer.TOKEN_RBRACE) && !p.check(lexer.TOKEN_EOF) {
		if p.recovering {
			if p.unwind || p.halted {
				p.close(block)
				return block, nil
			}
			if p.typeDeclNext() {
				// `def struct` / `def enum` inside a block: the block was left
				// unclosed. Reading it as a `def` would consume the declaration,
				// so report it here and leave it to the top level.
				t := p.peek()
				p.recordErr(&ParseError{
					Msg:  fmt.Sprintf("`def %s` is only valid at the top level: a `}` is missing before it", p.tokens[p.pos+1].Lexeme),
					File: t.File, Line: t.Line, Col: t.Col,
				})
				p.unwind = true
				p.close(block)
				return block, nil
			}
			if topLevelOnly(p.peek().Type) {
				// A declaration keyword inside a block: the block (and every
				// enclosing one) was left unclosed. Report what Parse reports
				// there, then let the top level take the declaration.
				if _, err := p.parseStatement(); err != nil {
					p.recordErr(err)
				}
				p.unwind = true
				p.close(block)
				return block, nil
			}
		}
		start, snap := p.pos, p.snapshot()
		st, err := p.parseStatement()
		if err != nil {
			if !p.recovering {
				return nil, err
			}
			p.restore(snap)
			if p.unwind || p.halted {
				p.close(block)
				return block, nil
			}
			p.recordErr(err)
			p.sync(start, false)
			continue
		}
		block.Stmts = append(block.Stmts, st)
	}
	if _, err := p.expect(lexer.TOKEN_RBRACE, "to end block"); err != nil {
		if !p.recovering {
			return nil, err
		}
		// Only at EOF: the loop above runs to a `}` or the end.
		if !p.unwind {
			p.recordErr(err)
		}
		p.unwind = true
	}
	p.close(block)
	return block, nil
}

// parseStatement parses one statement and sets its range: everything it
// consumed, through its `;` or closing `}`.
func (p *parser) parseStatement() (Stmt, error) {
	st, err := p.parseStatementBody()
	if err != nil {
		return nil, err
	}
	p.close(st)
	return st, nil
}

func (p *parser) parseStatementBody() (Stmt, error) {
	switch p.peek().Type {
	case lexer.TOKEN_DEFINE:
		return p.parseDefineLike()
	case lexer.TOKEN_FUNC:
		t := p.peek()
		return nil, &ParseError{Msg: "functions can only be defined at the top level", File: t.File, Line: t.Line, Col: t.Col}
	case lexer.TOKEN_IF:
		return p.parseIf()
	case lexer.TOKEN_WHILE:
		return p.parseWhile()
	case lexer.TOKEN_FOR:
		return p.parseFor()
	case lexer.TOKEN_REPEAT:
		return p.parseRepeat()
	case lexer.TOKEN_MATCH:
		return p.parseMatch()
	case lexer.TOKEN_BREAK:
		return p.parseBreak()
	case lexer.TOKEN_CONTINUE:
		return p.parseContinue()
	case lexer.TOKEN_RETURN:
		return p.parseReturn()
	case lexer.TOKEN_EXIT:
		return p.parseExit()
	case lexer.TOKEN_TRY:
		return p.parseTry()
	case lexer.TOKEN_THROW:
		return p.parseThrow()
	case lexer.TOKEN_DEFER, lexer.TOKEN_ERRDEFER:
		return p.parseDefer()
	case lexer.TOKEN_VARREF:
		// `$x = expr ;` is a simple assignment.
		if p.peekN(1).Type == lexer.TOKEN_ASSIGN {
			return p.parseAssign(true)
		}
		// `$xs[...] = expr ;` (or chained `$xs[i][j] = ...`) is an
		// index-assignment. `$p.field = expr;` (or chained) is a
		// field-assignment. Both share the same lvalue-chain
		// shape (VARREF followed by some mix of `[]` and `.field`),
		// so we use one tryParse for either.
		if p.peekN(1).Type == lexer.TOKEN_LBRACKET || p.peekN(1).Type == lexer.TOKEN_DOT {
			if stmt, ok, err := p.tryParseIndexAssign(); ok || err != nil {
				return stmt, err
			}
		}
	}
	// expression statement
	start := p.peek()
	expr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate statement"); err != nil {
		return nil, err
	}
	return &ExprStmt{pos: pos{File: start.File, Line: start.Line, Col: start.Col}, Expr: expr}, nil
}

// parseDefineLike handles `def` statements:
//
//	def NAME as T;
//	def NAME as T init EXPR;
//	def const NAME as T init EXPR;
//
// Methods use `func` and are handled by parseMethodDef.
func (p *parser) parseDefineLike() (Stmt, error) {
	def, _ := p.match(lexer.TOKEN_DEFINE)
	isConst := false
	if _, ok := p.match(lexer.TOKEN_CONST); ok {
		isConst = true
	}
	// The name is a bare IDENT. The `$` sigil is reserved for use-site
	// references to mutable variables. Catch the old-style `def $x ...`
	// here and produce a helpful error.
	if v := p.peek(); v.Type == lexer.TOKEN_VARREF {
		return nil, &ParseError{
			Msg:  fmt.Sprintf("drop the `$` here: write `def %s` (the `$` is only for use-site references)", v.Lexeme),
			File: v.File, Line: v.Line, Col: v.Col,
		}
	}
	if isConst {
		// constant: name is an IDENT, must be uppercase (with digits) in
		// `_`-separated chunks that each start with a letter
		name, err := p.expect(lexer.TOKEN_IDENT, "after `const`")
		if err != nil {
			return nil, err
		}
		if !isValidConstName(name.Lexeme) {
			return nil, &ParseError{Msg: fmt.Sprintf("constant name %q must be uppercase letters and digits in single-`_`-separated chunks, each chunk starting with a letter (e.g. MAX_RETRIES, SHA256); `_` must be followed by a letter, with no leading, trailing, or consecutive `_`", name.Lexeme), File: name.File, Line: name.Line, Col: name.Col}
		}
		if _, err := p.expect(lexer.TOKEN_AS, "after constant name"); err != nil {
			return nil, err
		}
		tt, err := p.parseType()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TOKEN_INIT, "(constants require an `init` initializer)"); err != nil {
			return nil, err
		}
		initExpr, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate constant define"); err != nil {
			return nil, err
		}
		return &DefineStmt{
			pos:      pos{File: def.File, Line: def.Line, Col: def.Col},
			IsConst:  true,
			VarName:  name.Lexeme,
			VarType:  tt,
			InitExpr: initExpr,
			Slot:     -1,
		}, nil
	}
	// variable - name is a bare IDENT
	name, err := p.expect(lexer.TOKEN_IDENT, "after `def`")
	if err != nil {
		return nil, err
	}
	if containsUnderscore(name.Lexeme) {
		return nil, &ParseError{Msg: fmt.Sprintf("variable name %q may not contain `_` (use camelCase; `_` is only allowed in constant names)", name.Lexeme), File: name.File, Line: name.Line, Col: name.Col}
	}
	if _, err := p.expect(lexer.TOKEN_AS, "after variable name"); err != nil {
		return nil, err
	}
	tt, err := p.parseType()
	if err != nil {
		return nil, err
	}
	var initExpr Expr
	if _, ok := p.match(lexer.TOKEN_INIT); ok {
		initExpr, err = p.parseExpr()
		if err != nil {
			return nil, err
		}
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate define"); err != nil {
		return nil, err
	}
	return &DefineStmt{
		pos:      pos{File: def.File, Line: def.Line, Col: def.Col},
		VarName:  name.Lexeme,
		VarType:  tt,
		InitExpr: initExpr,
		Slot:     -1,
	}, nil
}

// parseReturn parses `return;` or `return EXPR;`.
func (p *parser) parseReturn() (Stmt, error) {
	ret, _ := p.match(lexer.TOKEN_RETURN)
	stmt := &ReturnStmt{pos: pos{File: ret.File, Line: ret.Line, Col: ret.Col}}
	if !p.check(lexer.TOKEN_SEMI) {
		expr, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		stmt.Value = expr
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate return"); err != nil {
		return nil, err
	}
	return stmt, nil
}

// parseBreak parses `break;`. Loop-scope validity is enforced at
// runtime (not here) so an error in a deeply-nested misuse can carry
// the body-statement's position.
func (p *parser) parseBreak() (Stmt, error) {
	bk, _ := p.match(lexer.TOKEN_BREAK)
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate break"); err != nil {
		return nil, err
	}
	return &BreakStmt{pos: pos{File: bk.File, Line: bk.Line, Col: bk.Col}}, nil
}

// parseContinue parses `continue;`. Same shape and validation rule as
// parseBreak.
func (p *parser) parseContinue() (Stmt, error) {
	ct, _ := p.match(lexer.TOKEN_CONTINUE)
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate continue"); err != nil {
		return nil, err
	}
	return &ContinueStmt{pos: pos{File: ct.File, Line: ct.Line, Col: ct.Col}}, nil
}

// parseRepeat parses `repeat { ... } until (cond);` - the post-test
// loop. Body runs at least once; cond is re-evaluated AFTER each pass
// and stops the loop when true.
func (p *parser) parseRepeat() (Stmt, error) {
	rp, _ := p.match(lexer.TOKEN_REPEAT)
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_UNTIL, "after `repeat { ... }` body"); err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_LPAREN, "before `repeat ... until` condition"); err != nil {
		return nil, err
	}
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_RPAREN, "to close `repeat ... until` condition"); err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate `repeat ... until` statement"); err != nil {
		return nil, err
	}
	return &RepeatStmt{
		pos:  pos{File: rp.File, Line: rp.Line, Col: rp.Col},
		Body: body,
		Cond: cond,
	}, nil
}

// parseExit parses `exit;` or `exit EXPR;`. The optional EXPR is the
// process exit code; defaults to 0 when bare. Distinct from `return`
// (which is method-scoped); exit terminates the whole program.
func (p *parser) parseExit() (Stmt, error) {
	ex, _ := p.match(lexer.TOKEN_EXIT)
	stmt := &ExitStmt{pos: pos{File: ex.File, Line: ex.Line, Col: ex.Col}}
	if !p.check(lexer.TOKEN_SEMI) {
		expr, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		stmt.Code = expr
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate exit"); err != nil {
		return nil, err
	}
	return stmt, nil
}

// parseTry parses `try { ... } catch (NAME) { ... }`. The catch
// binding is a bare IDENT following the iteration-variable rule (no
// `_`, letters-only). No `finally` in v1.
func (p *parser) parseTry() (Stmt, error) {
	tk, _ := p.match(lexer.TOKEN_TRY)
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	catchTok, err := p.expect(lexer.TOKEN_CATCH, "after `try { ... }` body")
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_LPAREN, "before catch binding"); err != nil {
		return nil, err
	}
	name, err := p.expect(lexer.TOKEN_IDENT, "for catch binding name")
	if err != nil {
		return nil, err
	}
	if containsUnderscore(name.Lexeme) {
		return nil, &ParseError{
			Msg:  fmt.Sprintf("catch variable name %q may not contain `_` (use camelCase)", name.Lexeme),
			File: name.File, Line: name.Line, Col: name.Col,
		}
	}
	if _, err := p.expect(lexer.TOKEN_RPAREN, "to close catch binding"); err != nil {
		return nil, err
	}
	handler, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &TryStmt{
		pos:       pos{File: tk.File, Line: tk.Line, Col: tk.Col},
		Body:      body,
		CatchName: name.Lexeme,
		CatchBody: handler,
		CatchFile: catchTok.File,
		CatchLine: catchTok.Line,
		CatchCol:  catchTok.Col,
		CatchSlot: -1,
	}, nil
}

// parseThrow parses `throw EXPR;`. The EXPR may produce any value;
// convention is an `Error` struct.
func (p *parser) parseThrow() (Stmt, error) {
	tk, _ := p.match(lexer.TOKEN_THROW)
	expr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate throw"); err != nil {
		return nil, err
	}
	return &ThrowStmt{
		pos:   pos{File: tk.File, Line: tk.Line, Col: tk.Col},
		Value: expr,
	}, nil
}

// parseDefer parses `defer CALL(args);` and its error-path variant
// `errdefer CALL(args);`. The deferred thing must be a call - a user method
// (`defer cleanup();`) or a namespaced / module call (`defer fs.close($f);`).
// Anything else (a bare value, an operator expression, an index/field access)
// is a parse error: `defer` schedules a call, and the single-call form is what
// keeps a `return` / `throw` from hiding inside it. `errdefer` differs only at
// runtime (the call runs solely when the block exits with an error), so both
// keywords share this parse and the DeferStmt node.
func (p *parser) parseDefer() (Stmt, error) {
	onError := p.peek().Type == lexer.TOKEN_ERRDEFER
	keyword := "defer"
	if onError {
		keyword = "errdefer"
	}
	tk := p.advance()
	expr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	switch expr.(type) {
	case *CallExpr, *QualifiedCallExpr:
		// ok: a method call or a namespaced / module call.
	default:
		l, c := expr.Pos()
		return nil, &ParseError{
			Msg:  fmt.Sprintf("`%s` requires a function call, e.g. `%s fs.close($f);`", keyword, keyword),
			File: expr.Filename(), Line: l, Col: c,
		}
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate "+keyword); err != nil {
		return nil, err
	}
	return &DeferStmt{
		pos:     pos{File: tk.File, Line: tk.Line, Col: tk.Col},
		Call:    expr,
		OnError: onError,
	}, nil
}

// parseAppend parses the rest of an append statement once the lvalue chain
// `target` (rooted on vref) is followed by `[]`: the `[` `]`, the `=`, the
// value and the `;`. The empty slot is write-only, so `[]` without `=` is a
// parse error at the variable.
func (p *parser) parseAppend(vref lexer.Token, target Expr) (Stmt, bool, error) {
	p.advance() // [
	p.advance() // ]
	if _, ok := p.match(lexer.TOKEN_ASSIGN); !ok {
		return nil, false, &ParseError{
			Msg:  fmt.Sprintf("`$%s[]` is write-only (append form); reads are not allowed", vref.Lexeme),
			File: vref.File, Line: vref.Line, Col: vref.Col,
		}
	}
	if err := rejectSliceTarget(target); err != nil {
		return nil, false, err
	}
	val, err := p.parseExpr()
	if err != nil {
		return nil, false, err
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate append"); err != nil {
		return nil, false, err
	}
	return &AppendStmt{
		pos:    pos{File: vref.File, Line: vref.Line, Col: vref.Col},
		Target: target,
		Value:  val,
	}, true, nil
}

// tryParseIndexAssign attempts to parse `$xs[i]...[j] = expr ;` as an
// IndexAssignStmt, or `$xs[] = expr ;` as an AppendStmt.
// Returns (stmt, true, nil) on success. When the lvalue chain parses but no
// `=` follows, the chain was actually the start of an expression statement;
// rather than restore the position and re-parse, it continues the expression
// from the already-built chain (via parseExprFrom) and returns that ExprStmt.
// Errors during the lvalue chain itself are propagated.
//
// The append form `$xs[] = expr ;` (also chained: `$s.items[] = expr ;`,
// `$grid[y][] = expr ;`) is recognised by an empty `[]` at the end of the
// chain: an empty index has no read meaning (you can't read past-the-end), so
// any occurrence is an unambiguous append and must be followed by `=`.
func (p *parser) tryParseIndexAssign() (Stmt, bool, error) {
	vref, _ := p.match(lexer.TOKEN_VARREF)
	var target Expr = p.closeExpr(&VarExpr{pos: pos{File: vref.File, Line: vref.Line, Col: vref.Col}, Name: vref.Lexeme, Depth: -1, Slot: -1})
	// Consume any mix of `[expr]` and `.field` suffixes, each charged against
	// exprDepth as in parsePrimary, which releases the charge when the chain is
	// done; so is it here, before the rest of an expression statement, an
	// appended value or an assigned value is parsed.
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for {
		switch p.peek().Type {
		case lexer.TOKEN_LBRACKET, lexer.TOKEN_DOT:
			if err := p.deepenExpr(); err != nil {
				return nil, false, err
			}
		}
		switch p.peek().Type {
		case lexer.TOKEN_LBRACKET:
			if p.peekN(1).Type == lexer.TOKEN_RBRACKET {
				p.exprDepth = saved
				return p.parseAppend(vref, target)
			}
			sfx, err := p.parseBracketSuffix(target)
			if err != nil {
				return nil, false, err
			}
			target = sfx
			continue
		case lexer.TOKEN_DOT:
			dot := p.peek()
			p.advance()
			name, err := p.expectFieldName("after `.` for field name")
			if err != nil {
				return nil, false, err
			}
			fa := &FieldAccessExpr{
				pos:    pos{File: dot.File, Line: dot.Line, Col: dot.Col},
				Target: target,
				Field:  name.Lexeme,
			}
			target = p.closeFrom(fa, target)
			continue
		}
		break
	}
	if _, ok := p.match(lexer.TOKEN_ASSIGN); !ok {
		// Not an assignment: the lvalue chain we parsed is actually the start of
		// an expression statement. Continue the expression from the chain we
		// already built (seeding the ladder) instead of restoring the position
		// and re-parsing it from scratch.
		p.exprDepth = saved
		expr, err := p.parseExprFrom(target)
		if err != nil {
			return nil, false, err
		}
		if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate statement"); err != nil {
			return nil, false, err
		}
		return &ExprStmt{pos: pos{File: vref.File, Line: vref.Line, Col: vref.Col}, Expr: expr}, true, nil
	}
	p.exprDepth = saved
	if err := rejectSliceTarget(target); err != nil {
		return nil, false, err
	}
	val, err := p.parseExpr()
	if err != nil {
		return nil, false, err
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate assignment"); err != nil {
		return nil, false, err
	}
	// Pick the right stmt kind based on the leaf node we landed on.
	switch leaf := target.(type) {
	case *IndexExpr:
		return &IndexAssignStmt{
			pos:    pos{File: vref.File, Line: vref.Line, Col: vref.Col},
			Target: leaf,
			Value:  val,
		}, true, nil
	case *FieldAccessExpr:
		return &FieldAssignStmt{
			pos:    pos{File: vref.File, Line: vref.Line, Col: vref.Col},
			Target: leaf,
			Value:  val,
		}, true, nil
	}
	return nil, false, &ParseError{Msg: "expected index or field expression on left of `=`", File: vref.File, Line: vref.Line, Col: vref.Col}
}

// rejectSliceTarget returns an error when the lvalue chain target takes a slice
// anywhere: the write would go to a copy.
func rejectSliceTarget(target Expr) error {
	for {
		switch n := target.(type) {
		case *IndexExpr:
			target = n.Target
		case *FieldAccessExpr:
			target = n.Target
		case *SliceExpr:
			l, c := n.Pos()
			return &ParseError{
				Msg:  "slice assignment (`$xs[a..b] = ...`) is not supported; a slice is a read-only copy",
				File: n.Filename(), Line: l, Col: c,
			}
		default:
			return nil
		}
	}
}

// parseAssign parses `$x = expr;`. If consumeSemi is false (e.g. inside a
// for-loop step), the trailing `;` is not consumed.
func (p *parser) parseAssign(consumeSemi bool) (Stmt, error) {
	vref, _ := p.match(lexer.TOKEN_VARREF)
	if _, err := p.expect(lexer.TOKEN_ASSIGN, "in assignment"); err != nil {
		return nil, err
	}
	val, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if consumeSemi {
		if _, err := p.expect(lexer.TOKEN_SEMI, "to terminate assignment"); err != nil {
			return nil, err
		}
	}
	return &AssignStmt{pos: pos{File: vref.File, Line: vref.Line, Col: vref.Col}, VarName: vref.Lexeme, Value: val, Depth: -1, Slot: -1}, nil
}

func (p *parser) parseIf() (Stmt, error) {
	ift, _ := p.match(lexer.TOKEN_IF)
	cond, err := p.parseParenCond("if")
	if err != nil {
		return nil, err
	}
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	stmt := &IfStmt{pos: pos{File: ift.File, Line: ift.Line, Col: ift.Col}, Cond: cond, Then: body}
	for p.check(lexer.TOKEN_ELSEIF) {
		p.advance()
		c, err := p.parseParenCond("elseif")
		if err != nil {
			return nil, err
		}
		b, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		stmt.ElseIfs = append(stmt.ElseIfs, c)
		stmt.ElseIfBodies = append(stmt.ElseIfBodies, b)
	}
	if p.check(lexer.TOKEN_ELSE) {
		p.advance()
		b, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		stmt.Else = b
	}
	return stmt, nil
}

func (p *parser) parseWhile() (Stmt, error) {
	wt, _ := p.match(lexer.TOKEN_WHILE)
	cond, err := p.parseParenCond("while")
	if err != nil {
		return nil, err
	}
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &WhileStmt{pos: pos{File: wt.File, Line: wt.Line, Col: wt.Col}, Cond: cond, Body: body}, nil
}

// parseMatch parses `match (EXPR) { when V [, V]* { body } ... [else { body }]? }`.
// The subject is parenthesized (evaluated once at runtime); each `when` arm holds
// a comma-separated value list and a block; an optional `else` is the default and
// must come last. There is no fall-through and `match` is not a `break` target.
func (p *parser) parseMatch() (Stmt, error) {
	mt, _ := p.match(lexer.TOKEN_MATCH)
	subject, err := p.parseParenCond("match")
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_LBRACE, "to begin `match` body"); err != nil {
		return nil, err
	}
	stmt := &MatchStmt{pos: pos{File: mt.File, Line: mt.Line, Col: mt.Col}, Subject: subject}
	seenElse := false
	for {
		if p.check(lexer.TOKEN_WHEN) {
			if seenElse {
				t := p.peek()
				return nil, &ParseError{Msg: "a `when` arm cannot follow `else` in a `match` (else must be last)", File: t.File, Line: t.Line, Col: t.Col}
			}
			wt := p.advance()
			// A `when` value is a header expression: a trailing `{` opens the arm
			// block, so a bare `Name{...}` is not read as a struct literal here
			// (parenthesize a struct-literal value). Cleared again for the block.
			savedNSL := p.noStructLit
			p.noStructLit = true
			var values []Expr
			v, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			values = append(values, v)
			for p.check(lexer.TOKEN_COMMA) {
				p.advance()
				vn, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				values = append(values, vn)
			}
			p.noStructLit = savedNSL
			body, err := p.parseBlock()
			if err != nil {
				return nil, err
			}
			// BindSlot starts at the -1 "no resolved slot" sentinel so an arm the
			// resolver never rewrites (a spawn body, which is deliberately left
			// unresolved) binds its payload by name instead of writing slot 0.
			arm := MatchArm{pos: pos{File: wt.File, Line: wt.Line, Col: wt.Col}, Values: values, Body: body, BindSlot: -1}
			arm.setEnd(p.prevEnd())
			stmt.Arms = append(stmt.Arms, arm)
		} else if p.check(lexer.TOKEN_ELSE) {
			if seenElse {
				t := p.peek()
				return nil, &ParseError{Msg: "a `match` can have only one `else`", File: t.File, Line: t.Line, Col: t.Col}
			}
			p.advance()
			body, err := p.parseBlock()
			if err != nil {
				return nil, err
			}
			stmt.Else = body
			seenElse = true
		} else {
			break
		}
	}
	if _, err := p.expect(lexer.TOKEN_RBRACE, "to end `match` body (each arm is `when V { ... }` or `else { ... }`)"); err != nil {
		return nil, err
	}
	return stmt, nil
}

func (p *parser) parseFor() (Stmt, error) {
	ft, _ := p.match(lexer.TOKEN_FOR)
	if _, err := p.expect(lexer.TOKEN_LPAREN, "after `for`"); err != nil {
		return nil, err
	}
	// Disambiguate `for (def NAME in EXPR)` (for-each) from the C-style
	// `for (def NAME as TYPE init EXPR; cond; step)`. Both start with
	// `def IDENT`; the token after the IDENT decides:
	//   - `in`  -> for-each
	//   - `as`  -> regular for
	// Anything else is a parse error inside parseDefineLike or here.
	if p.check(lexer.TOKEN_DEFINE) && p.peekN(1).Type == lexer.TOKEN_IDENT && p.peekN(2).Type == lexer.TOKEN_IN {
		return p.parseForEachTail(ft)
	}
	// init: define-stmt | assign | empty
	var initStmt Stmt
	if p.check(lexer.TOKEN_DEFINE) {
		s, err := p.parseDefineLike() // consumes its own `;`
		if err != nil {
			return nil, err
		}
		p.close(s)
		initStmt = s
	} else if p.check(lexer.TOKEN_VARREF) && p.peekN(1).Type == lexer.TOKEN_ASSIGN {
		s, err := p.parseAssign(true) // consumes `;`
		if err != nil {
			return nil, err
		}
		p.close(s)
		initStmt = s
	} else if !p.check(lexer.TOKEN_SEMI) {
		t := p.peek()
		return nil, &ParseError{Msg: fmt.Sprintf("expected for-init (define or assignment), got %s (%q)", t.Type, t.Lexeme), File: t.File, Line: t.Line, Col: t.Col}
	} else {
		p.advance() // consume `;` for empty init
	}
	// cond: expr | empty
	var cond Expr
	if !p.check(lexer.TOKEN_SEMI) {
		c, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		cond = c
	}
	if _, err := p.expect(lexer.TOKEN_SEMI, "after for-condition"); err != nil {
		return nil, err
	}
	// step: assign | empty   (no trailing `;`, the `)` terminates it)
	var step Stmt
	if p.check(lexer.TOKEN_VARREF) && p.peekN(1).Type == lexer.TOKEN_ASSIGN {
		s, err := p.parseAssign(false)
		if err != nil {
			return nil, err
		}
		p.close(s)
		step = s
	} else if !p.check(lexer.TOKEN_RPAREN) {
		t := p.peek()
		return nil, &ParseError{Msg: fmt.Sprintf("expected for-step (assignment) or `)`, got %s (%q)", t.Type, t.Lexeme), File: t.File, Line: t.Line, Col: t.Col}
	}
	if _, err := p.expect(lexer.TOKEN_RPAREN, "to close for-header"); err != nil {
		return nil, err
	}
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &ForStmt{pos: pos{File: ft.File, Line: ft.Line, Col: ft.Col}, Init: initStmt, Cond: cond, Step: step, Body: body}, nil
}

// parseForEachTail finishes a `for (def NAME in EXPR) { body }` after
// the `for` and `(` have already been consumed by parseFor. The
// iteration variable name uses the same rule as a regular def (no
// underscores, [A-Za-z]{1,64}); the collection expression is anything
// that evaluates to a list or map at runtime.
func (p *parser) parseForEachTail(ft lexer.Token) (Stmt, error) {
	// Consume `def NAME in`.
	def, _ := p.match(lexer.TOKEN_DEFINE)
	_ = def
	name, err := p.expect(lexer.TOKEN_IDENT, "after `def` in for-each")
	if err != nil {
		return nil, err
	}
	if containsUnderscore(name.Lexeme) {
		return nil, &ParseError{
			Msg:  fmt.Sprintf("iteration variable name %q may not contain `_` (use camelCase)", name.Lexeme),
			File: name.File, Line: name.Line, Col: name.Col,
		}
	}
	if _, err := p.expect(lexer.TOKEN_IN, "after for-each variable"); err != nil {
		return nil, err
	}
	coll, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_RPAREN, "to close for-each header"); err != nil {
		return nil, err
	}
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &ForEachStmt{
		pos:      pos{File: ft.File, Line: ft.Line, Col: ft.Col},
		VarName:  name.Lexeme,
		Coll:     coll,
		Body:     body,
		IterSlot: -1,
	}, nil
}

func (p *parser) parseParenCond(ctx string) (Expr, error) {
	if _, err := p.expect(lexer.TOKEN_LPAREN, "after `"+ctx+"`"); err != nil {
		return nil, err
	}
	c, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TOKEN_RPAREN, "to close `"+ctx+"` condition"); err != nil {
		return nil, err
	}
	return c, nil
}

// parseType consumes a type expression. Primitives are a single keyword
// (`int`, `float`, `string`, `bool`, `bytes`, `null`); `func` is a function
// value; a bare or qualified name (`Point`, `json.Value`) is a struct, enum or
// library type. Compound types are recursive:
//
//	list of <TYPE>
//	map  of <TYPE> to <TYPE>
//	task of <TYPE>
//
// Nesting recurses one level per compound (`list of` / `map of`), bounded by
// typeDepth against limits.MaxNestingDepth so a deeply nested generated type
// cannot overflow the parser's, resolver's, or interpreter's Go stack (the
// resolver and the zero-value / MatchesDeclared logic rewalk this same tree).
func (p *parser) parseType() (Type, error) {
	t := p.peek()
	if p.typeDepth >= limits.MaxNestingDepth {
		return Type{}, &ParseError{
			Msg:  fmt.Sprintf("compound type nesting exceeds %d levels", limits.MaxNestingDepth),
			File: t.File, Line: t.Line, Col: t.Col,
		}
	}
	p.typeDepth++
	defer func() { p.typeDepth-- }()
	switch t.Type {
	case lexer.TOKEN_INT_TYPE:
		p.advance()
		return PrimitiveType(TypeInt), nil
	case lexer.TOKEN_FLOAT_TYPE:
		p.advance()
		return PrimitiveType(TypeFloat), nil
	case lexer.TOKEN_STRING_TYPE:
		p.advance()
		return PrimitiveType(TypeString), nil
	case lexer.TOKEN_BOOL_TYPE:
		p.advance()
		return PrimitiveType(TypeBool), nil
	case lexer.TOKEN_BYTES_TYPE:
		p.advance()
		return PrimitiveType(TypeBytes), nil
	case lexer.TOKEN_NULL:
		p.advance()
		return PrimitiveType(TypeNull), nil
	case lexer.TOKEN_LIST:
		p.advance()
		if _, err := p.expect(lexer.TOKEN_OF, "after `list`"); err != nil {
			return Type{}, err
		}
		elem, err := p.parseType()
		if err != nil {
			return Type{}, err
		}
		return ListType(elem), nil
	case lexer.TOKEN_MAP:
		p.advance()
		if _, err := p.expect(lexer.TOKEN_OF, "after `map`"); err != nil {
			return Type{}, err
		}
		keyT, err := p.parseType()
		if err != nil {
			return Type{}, err
		}
		if _, err := p.expect(lexer.TOKEN_TO, "after map key type"); err != nil {
			return Type{}, err
		}
		valT, err := p.parseType()
		if err != nil {
			return Type{}, err
		}
		return MapType(keyT, valT), nil
	case lexer.TOKEN_TASK:
		p.advance()
		if _, err := p.expect(lexer.TOKEN_OF, "after `task`"); err != nil {
			return Type{}, err
		}
		elem, err := p.parseType()
		if err != nil {
			return Type{}, err
		}
		return TaskType(elem), nil
	case lexer.TOKEN_FUNC:
		// `func` as a type: a first-class function value, dispatched with arity
		// and kinds checked at the callee as a named call is. An optional
		// signature, `func(string, int) as bool` (M30.21), makes a call through
		// the binding check the arguments and the result too.
		p.advance()
		ft := PrimitiveType(TypeFunc)
		if _, ok := p.match(lexer.TOKEN_LPAREN); !ok {
			return ft, nil
		}
		sig := &FuncSig{}
		if !p.check(lexer.TOKEN_RPAREN) {
			for {
				dots, variadic := p.match(lexer.TOKEN_ELLIPSIS)
				pt, err := p.parseType()
				if err != nil {
					return Type{}, err
				}
				if variadic {
					if pt.Kind != TypeList {
						return Type{}, &ParseError{Msg: fmt.Sprintf("the variadic parameter of a `func(...)` signature must be a list, as in `...list of %s`", pt), File: dots.File, Line: dots.Line, Col: dots.Col}
					}
					if !p.check(lexer.TOKEN_RPAREN) {
						return Type{}, &ParseError{Msg: "only the last parameter of a `func(...)` signature may be variadic, and not optional too", File: dots.File, Line: dots.Line, Col: dots.Col}
					}
					sig.Variadic = true
				}
				sig.Params = append(sig.Params, pt)
				if q, ok := p.match(lexer.TOKEN_QUESTION); ok {
					if !p.check(lexer.TOKEN_RPAREN) {
						return Type{}, &ParseError{Msg: "only the last parameter of a `func(...)` signature may be optional", File: q.File, Line: q.Line, Col: q.Col}
					}
					sig.Optional = true
				}
				if _, ok := p.match(lexer.TOKEN_COMMA); !ok {
					break
				}
			}
		}
		if _, err := p.expect(lexer.TOKEN_RPAREN, "to close a `func(...)` signature"); err != nil {
			return Type{}, err
		}
		if _, ok := p.match(lexer.TOKEN_AS); ok {
			rt, err := p.parseType()
			if err != nil {
				return Type{}, err
			}
			sig.Result = &rt
		}
		ft.Sig = sig
		return ft, nil
	case lexer.TOKEN_IDENT:
		p.advance()
		// `channel` is a **contextual** keyword: in type position, `channel of T`
		// is the channel type, but everywhere else `channel` stays an ordinary
		// identifier (so a field / param named `channel` keeps working). The `of`
		// disambiguates from a struct named `channel` (a struct type takes no
		// `of`). This is why `channel` is lexed as an IDENT, not reserved.
		if t.Lexeme == "channel" && p.check(lexer.TOKEN_OF) {
			p.advance() // of
			elem, err := p.parseType()
			if err != nil {
				return Type{}, err
			}
			return ChannelType(elem), nil
		}
		// Struct type reference. Bare IDENT (`def x as Name;`) names a
		// top-level user struct; `IDENT.IDENT` (`def x as os.Result;`)
		// names a library-registered namespaced struct. Both
		// resolve at run time against their respective hoisted tables,
		// producing a positioned error if the name isn't known.
		if p.check(lexer.TOKEN_DOT) && p.peekN(1).Type == lexer.TOKEN_IDENT {
			p.advance() // .
			name := p.advance()
			return NamespacedStructType(t.Lexeme, name.Lexeme), nil
		}
		for _, tp := range p.typeParams {
			if tp.Name == t.Lexeme {
				return Type{Kind: TypeVar, StructName: t.Lexeme}, nil
			}
		}
		return StructType(t.Lexeme), nil
	}
	return Type{}, &ParseError{Msg: fmt.Sprintf("expected type, got %s (%q)", t.Type, t.Lexeme), File: t.File, Line: t.Line, Col: t.Col}
}

// IsValidConstName reports whether s is spelled like a constant (the exported
// view of isValidConstName), so other passes - the linter's undefined-constant
// check - can tell a constant reference from a method-value reference by name.
func IsValidConstName(s string) bool { return isValidConstName(s) }

// isValidConstName reports whether s matches the constant naming rule:
// `[A-Z][A-Z0-9]*(_[A-Z][A-Z0-9]*)*` - one or more chunks separated by single
// `_` characters, where each chunk starts with an uppercase letter and then
// runs of uppercase letters and digits. Equivalently: the first character and
// the character after every `_` must be an uppercase letter (a chunk begins
// with a letter, never a digit or `_`); other characters may be uppercase or a
// digit; and every `_` must be immediately followed by that letter, never
// another `_` and never the end of the name. The lexer already refuses
// identifiers that start with `_` or end with `_`; this function additionally
// enforces the uppercase-plus-digit requirement and the "no consecutive `_`".
//
// Accepted:  A, MAX, MAX_RETRIES, HTTP_OK, SHA256, HTTP2, SCRAM_SHA256, A_B_C
// Rejected:  _MAX, MAX_, max_int, MAX__INT, AES_256 (write AES256), 2X
func isValidConstName(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '_' || s[len(s)-1] == '_' {
		return false
	}
	atChunkStart := true
	prevUnderscore := false
	for _, r := range s {
		if r == '_' {
			if prevUnderscore {
				return false
			}
			prevUnderscore = true
			atChunkStart = true
			continue
		}
		prevUnderscore = false
		if atChunkStart {
			// A chunk must begin with an uppercase letter (not a digit).
			if r < 'A' || r > 'Z' {
				return false
			}
			atChunkStart = false
			continue
		}
		// Interior of a chunk: uppercase letter or digit.
		if !((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

// containsUnderscore is used by variable / method / parameter validation:
// those kinds keep the letters-only rule `[A-Za-z]{1,64}`, so any `_` is
// a parse error. We check here rather than in the lexer because the lexer
// accepts `_` in bare IDENTs to support constants.
func containsUnderscore(s string) bool {
	for _, r := range s {
		if r == '_' {
			return true
		}
	}
	return false
}

// isPostDotName reports whether `t` can appear as the name slot of a
// qualified call (`prefix.NAME`) or qualified constant ref. After a
// `.` no statement keyword can start, so a reserved word is
// unambiguously a name there - `lists.map`, `fs.list`, `json.list` (the
// recorded keyword-spelled core names) all read fine. Lets reserved
// words coexist with library names that happen to spell the same way.
//
// The same rule covers struct field names: `def struct Line {
// from as Point, to as Point };` works even though `to` is a keyword
// (the `to` in `map of K to V`), because the field-name position is
// unambiguous between the surrounding `{` / `,` / `as` / `}` tokens.
func isPostDotName(t lexer.Token) bool {
	if t.Type == lexer.TOKEN_IDENT {
		return true
	}
	// Any token whose lexeme is a non-empty identifier-shaped word.
	// Built-in keywords all carry their spelling in t.Lexeme; type
	// tokens (TOKEN_INT_TYPE etc.) and operator tokens (`and`, `or`,
	// `not`) likewise. Punctuation tokens have lexemes like "{" or ","
	// that fail the first-letter check, so they're excluded.
	if t.Lexeme == "" {
		return false
	}
	c := t.Lexeme[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// expectFieldName consumes an identifier-shaped token for a struct
// field name. Accepts IDENT plus any keyword whose lexeme
// looks like an identifier - the field-name position is contextually
// unambiguous so reserved-word collisions don't apply.
func (p *parser) expectFieldName(ctx string) (lexer.Token, error) {
	t := p.peek()
	if isPostDotName(t) {
		p.advance()
		return t, nil
	}
	return lexer.Token{}, &ParseError{Msg: fmt.Sprintf("expected identifier %s, got %s (%q)", ctx, t.Type, t.Lexeme), File: t.File, Line: t.Line, Col: t.Col}
}

func (p *parser) parseExpr() (Expr, error) {
	// parseExpr is the single re-entry point for every nested expression - list
	// and map elements, struct-literal field values, call arguments, and grouped
	// parens all recurse back through here - so one counter bounds structural
	// nesting for all of them. The cap is the depth the constrained TinyGo
	// binary's fixed 4 MB stack survives (the decoders share the same limit); an
	// uncapped deeply-nested literal from stdin or a downloaded script would
	// otherwise crash the process outright rather than raise a catchable error.
	if p.exprDepth >= limits.MaxNestingDepth {
		t := p.peek()
		return nil, &ParseError{
			Msg:  fmt.Sprintf("expression nesting exceeds %d levels", limits.MaxNestingDepth),
			File: t.File, Line: t.Line, Col: t.Col,
		}
	}
	p.exprDepth++
	e, err := p.parseRange()
	p.exprDepth--
	if err != nil {
		return nil, err
	}
	p.close(e)
	return e, nil
}

// deepenExpr charges one operator level against exprDepth, erroring at the cap.
// The binary-operator loops and the prefix-operator recursions build one AST
// level per step without re-entering parseExpr, so without this a flat `a+a+...`
// chain or a `---...` run would build an AST deeper than MaxNestingDepth that a
// later recursive walk overflows the Go stack on. Callers restore the counter (a
// deferred reset in the loops, an explicit decrement in the prefix recursion).
func (p *parser) deepenExpr() error {
	if p.exprDepth >= limits.MaxNestingDepth {
		t := p.peek()
		return &ParseError{
			Msg:  fmt.Sprintf("expression nesting exceeds %d levels", limits.MaxNestingDepth),
			File: t.File, Line: t.Line, Col: t.Col,
		}
	}
	p.exprDepth++
	return nil
}

// parseRange parses a half-open range `lo..hi`. It sits at the top of
// the precedence ladder (looser than every operator), so the endpoints are full
// parseOr expressions and `a+1..b*2` parses as `(a+1)..(b*2)`. `..` is
// non-associative (`a..b..c` is rejected). Absent `..` it is transparent. The
// open slice forms (`[a..]` etc.) are parsed by the bracket suffix, not here - a
// bare range value needs both ends.
func (p *parser) parseRange() (Expr, error) {
	lo, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.peek().Type != lexer.TOKEN_DOTDOT {
		return lo, nil
	}
	p.advance() // consume `..`
	hi, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.peek().Type == lexer.TOKEN_DOTDOT {
		t := p.peek()
		return nil, &ParseError{Msg: "range `..` is non-associative; write `a..b`, not `a..b..c`", File: t.File, Line: t.Line, Col: t.Col}
	}
	l, c := lo.Pos()
	r := &RangeExpr{pos: pos{File: lo.Filename(), Line: l, Col: c}, Lo: lo, Hi: hi}
	p.closeFrom(r, lo)
	return r, nil
}

// parseBracketSuffix parses one `[...]` suffix after `target`: a plain index
// `[expr]`, or a half-open slice `[lo..hi]` / `[lo..]` / `[..hi]` / `[..]`
// The caller has confirmed `[` is current and (where relevant)
// rejected the append `[]` form. Endpoints parse at parseOr precedence (below
// `..`), so any int index expression is still accepted (incl. a bool-key
// comparison) and the `..` is detected here; a slice yields a read-only
// SliceExpr, a plain index an IndexExpr.
func (p *parser) parseBracketSuffix(target Expr) (Expr, error) {
	bra := p.peek()
	p.advance()                // consume [
	defer p.allowStructLit()() // an index/slice expr is a normal expression context
	var lo, hi Expr
	var err error
	if p.peek().Type != lexer.TOKEN_DOTDOT {
		if lo, err = p.parseOr(); err != nil {
			return nil, err
		}
	}
	if p.peek().Type == lexer.TOKEN_DOTDOT {
		p.advance() // consume ..
		if p.peek().Type != lexer.TOKEN_RBRACKET {
			if hi, err = p.parseOr(); err != nil {
				return nil, err
			}
		}
		if _, err := p.expect(lexer.TOKEN_RBRACKET, "to close slice expression"); err != nil {
			return nil, err
		}
		se := &SliceExpr{pos: pos{File: bra.File, Line: bra.Line, Col: bra.Col}, Target: target, Lo: lo, Hi: hi}
		p.closeFrom(se, target)
		return se, nil
	}
	if _, err := p.expect(lexer.TOKEN_RBRACKET, "to close index expression"); err != nil {
		return nil, err
	}
	ie := &IndexExpr{pos: pos{File: bra.File, Line: bra.Line, Col: bra.Col}, Target: target, Index: lo}
	p.closeFrom(ie, target)
	return ie, nil
}

// Precedence (lowest to highest):
//   or, and, not, comparison, addition, multiplication, unary -, primary.
// `not` is right-associative (so `not not x` works). Unary `-` is also
// right-associative.

func (p *parser) parseOr() (Expr, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for p.check(lexer.TOKEN_OR) {
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		p.advance()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = p.binary(OpOr, left, right)
	}
	return left, nil
}

func (p *parser) parseAnd() (Expr, error) {
	left, err := p.parseNot()
	if err != nil {
		return nil, err
	}
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for p.check(lexer.TOKEN_AND) {
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		p.advance()
		right, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		left = p.binary(OpAnd, left, right)
	}
	return left, nil
}

func (p *parser) parseNot() (Expr, error) {
	// A pending seed (parseExprFrom) is the already-parsed leading operand,
	// so the next token sits in binary-operator position: `$x[0] - 1` must
	// not read the `-` as a prefix operator. Skip the prefix match and let
	// the descent reach parsePrimaryAtom, which consumes the seed.
	if p.seed != nil {
		return p.parseComparison()
	}
	if t, ok := p.match(lexer.TOKEN_NOT); ok {
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		operand, err := p.parseNot()
		p.exprDepth--
		if err != nil {
			return nil, err
		}
		return p.closeExpr(&UnaryExpr{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Op: OpNot, Operand: operand}), nil
	}
	return p.parseComparison()
}

// Comparison is lower-precedence than additive, non-associative-ish: we accept
// a chain (`a < b == c`) syntactically but it's almost certainly a bug; for
// now we parse left-associatively and let semantics reject mixed-kind ops.
//
// Four rungs sit between comparison and additive for the bit
// operators (`|`, `^`, `&`, `<<` / `>>`) following Python's precedence:
//
//	comparison
//	  |   (bitwise OR)
//	  ^   (bitwise XOR)
//	  &   (bitwise AND)
//	  << >> (shifts)
//	additive (+ -)
//	multiplicative (* / // %)
//	unary (- ~ not)
//
// Each level recurses into the next tighter one. Python ordering avoids
// the C `x & 0xff == 0` footgun (which C parses as `x & (0xff == 0)`).
func (p *parser) parseComparison() (Expr, error) {
	left, err := p.parseBitOr()
	if err != nil {
		return nil, err
	}
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for {
		var op BinaryOp
		t := p.peek()
		switch t.Type {
		case lexer.TOKEN_LT:
			op = OpLt
		case lexer.TOKEN_GT:
			op = OpGt
		case lexer.TOKEN_LE:
			op = OpLe
		case lexer.TOKEN_GE:
			op = OpGe
		case lexer.TOKEN_EQ:
			op = OpEq
		case lexer.TOKEN_NEQ:
			op = OpNeq
		default:
			return left, nil
		}
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		p.advance()
		right, err := p.parseBitOr()
		if err != nil {
			return nil, err
		}
		left = p.binary(op, left, right)
	}
}

func (p *parser) parseBitOr() (Expr, error) {
	left, err := p.parseBitXor()
	if err != nil {
		return nil, err
	}
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for p.peek().Type == lexer.TOKEN_BIT_OR {
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		p.advance()
		right, err := p.parseBitXor()
		if err != nil {
			return nil, err
		}
		left = p.binary(OpBitOr, left, right)
	}
	return left, nil
}

func (p *parser) parseBitXor() (Expr, error) {
	left, err := p.parseBitAnd()
	if err != nil {
		return nil, err
	}
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for p.peek().Type == lexer.TOKEN_BIT_XOR {
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		p.advance()
		right, err := p.parseBitAnd()
		if err != nil {
			return nil, err
		}
		left = p.binary(OpBitXor, left, right)
	}
	return left, nil
}

func (p *parser) parseBitAnd() (Expr, error) {
	left, err := p.parseShift()
	if err != nil {
		return nil, err
	}
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for p.peek().Type == lexer.TOKEN_BIT_AND {
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		p.advance()
		right, err := p.parseShift()
		if err != nil {
			return nil, err
		}
		left = p.binary(OpBitAnd, left, right)
	}
	return left, nil
}

func (p *parser) parseShift() (Expr, error) {
	left, err := p.parseAdd()
	if err != nil {
		return nil, err
	}
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for {
		var op BinaryOp
		switch p.peek().Type {
		case lexer.TOKEN_SHL:
			op = OpShl
		case lexer.TOKEN_SHR:
			op = OpShr
		default:
			return left, nil
		}
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		p.advance()
		right, err := p.parseAdd()
		if err != nil {
			return nil, err
		}
		left = p.binary(op, left, right)
	}
}

func (p *parser) parseAdd() (Expr, error) {
	left, err := p.parseMul()
	if err != nil {
		return nil, err
	}
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for {
		var op BinaryOp
		t := p.peek()
		switch t.Type {
		case lexer.TOKEN_PLUS:
			op = OpAdd
		case lexer.TOKEN_MINUS:
			op = OpSub
		default:
			return left, nil
		}
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		p.advance()
		right, err := p.parseMul()
		if err != nil {
			return nil, err
		}
		left = p.binary(op, left, right)
	}
}

func (p *parser) parseMul() (Expr, error) {
	left, err := p.parseUnaryMinus()
	if err != nil {
		return nil, err
	}
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for {
		var op BinaryOp
		t := p.peek()
		switch t.Type {
		case lexer.TOKEN_STAR:
			op = OpMul
		case lexer.TOKEN_SLASH:
			op = OpDiv
		case lexer.TOKEN_DIV:
			op = OpFloorDiv
		case lexer.TOKEN_PERCENT:
			op = OpMod
		default:
			return left, nil
		}
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		p.advance()
		right, err := p.parseUnaryMinus()
		if err != nil {
			return nil, err
		}
		left = p.binary(op, left, right)
	}
}

// parseCallTail parses the `(args...)` portion of a call expression. The
// callee token (already consumed) is passed in so we can attach the right
// position and callee lexeme.
func (p *parser) parseCallTail(callee lexer.Token, targs []Type) (Expr, error) {
	// Type-keyword callers (int(...), float(...), etc.) come through here too
	// with TOKEN_INT_TYPE / TOKEN_FLOAT_TYPE / .. tokens - their lexemes are
	// always `int`/`float`/`string`/`bool` and never contain `_`. The check
	// is therefore only meaningful for actual IDENT callees.
	if callee.Type == lexer.TOKEN_IDENT && containsUnderscore(callee.Lexeme) {
		return nil, &ParseError{Msg: fmt.Sprintf("function name %q may not contain `_` (use camelCase)", callee.Lexeme), File: callee.File, Line: callee.Line, Col: callee.Col}
	}
	args, spread, err := p.parseParenArgs()
	if err != nil {
		return nil, err
	}
	return &CallExpr{pos: pos{File: callee.File, Line: callee.Line, Col: callee.Col}, Callee: callee.Lexeme, TypeArgs: targs, Args: args, Spread: spread}, nil
}

// parseParenArgs parses a `(arg, arg, ...)` argument list, with the opening `(`
// as the current token. Shared by parseCallTail (a named call) and the postfix
// `(` on a function value (parsePrimary's CallValueExpr case). spread reports a
// last argument written `...list` (M33.2).
func (p *parser) parseParenArgs() (args []Expr, spread bool, err error) {
	p.advance()                // consume LPAREN
	defer p.allowStructLit()() // inside args, a `{` is a struct literal, not a block
	if !p.check(lexer.TOKEN_RPAREN) {
		for {
			var dots lexer.Token
			dots, spread = p.match(lexer.TOKEN_ELLIPSIS)
			arg, err := p.parseExpr()
			if err != nil {
				return nil, false, err
			}
			args = append(args, arg)
			if _, ok := p.match(lexer.TOKEN_COMMA); !ok {
				break
			}
			if spread {
				return nil, false, &ParseError{Msg: "a spread argument `...list` must be the last one", File: dots.File, Line: dots.Line, Col: dots.Col}
			}
		}
	}
	if _, err := p.expect(lexer.TOKEN_RPAREN, "to close call argument list"); err != nil {
		return nil, false, err
	}
	return args, spread, nil
}

// parseStructLitTail parses the `{ field: expr, ... }` portion of a
// struct literal expression, having already consumed the struct name
// IDENT (passed as `name`). The interpreter resolves the name against
// the program's struct table and enforces "every declared field must
// appear exactly once" plus the per-field type check. Trailing comma
// before `}` is allowed; empty `Name{}` is allowed and means
// "zero-initialised", which the interpreter accepts only when the
// struct has no fields - otherwise every field is required.
func (p *parser) parseStructLitTail(name lexer.Token) (Expr, error) {
	p.advance()                // consume LBRACE
	defer p.allowStructLit()() // field values are a normal expression context
	var fields []StructLitField
	seen := map[string]bool{}
	if !p.check(lexer.TOKEN_RBRACE) {
		for {
			fname, err := p.expectFieldName("for struct field name in literal")
			if err != nil {
				return nil, err
			}
			if seen[fname.Lexeme] {
				return nil, &ParseError{Msg: fmt.Sprintf("field %q assigned twice in struct literal", fname.Lexeme), File: fname.File, Line: fname.Line, Col: fname.Col}
			}
			seen[fname.Lexeme] = true
			if _, err := p.expect(lexer.TOKEN_COLON, "after struct field name"); err != nil {
				return nil, err
			}
			val, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			fields = append(fields, StructLitField{Name: fname.Lexeme, Expr: val, File: fname.File, Line: fname.Line, Col: fname.Col})
			if _, ok := p.match(lexer.TOKEN_COMMA); !ok {
				break
			}
			if p.check(lexer.TOKEN_RBRACE) {
				break
			}
		}
	}
	if _, err := p.expect(lexer.TOKEN_RBRACE, "to close struct literal"); err != nil {
		return nil, err
	}
	return &StructLit{pos: pos{File: name.File, Line: name.Line, Col: name.Col}, Name: name.Lexeme, Fields: fields}, nil
}

// parseQualifiedTail parses the `. IDENT (args)?` portion of a qualified
// reference, having already consumed the prefix IDENT (passed as
// `prefix`). When followed by `(`, returns a QualifiedCallExpr;
// otherwise a QualifiedConstRefExpr. The post-DOT name follows the
// regular method-name rule (letters only, no `_`); qualified constants
// follow the constant-name rule (`[A-Z]+(_[A-Z]+)*`). The interpreter
// resolves (prefix, name) against the namespaced-builtin / constant
// registry, gated by `use prefix;` (or the alias-aware equivalent).
func (p *parser) parseQualifiedTail(prefix lexer.Token) (Expr, error) {
	p.advance() // consume DOT
	// After a `.` the name slot is unambiguously a callee or constant -
	// no statement keyword can start there - so a token that lexes as a
	// reserved word (`repeat`, `until`, `for`, ...) reads as a name in
	// this position. Accept any identifier-shaped keyword in addition
	// to a plain IDENT. This keeps library names like `lists.map` and
	// `fs.list` working although `map` and `list` are type keywords, and
	// covers any keyword added later.
	var name lexer.Token
	if isPostDotName(p.peek()) {
		name = p.peek()
		p.advance()
	} else {
		var err error
		name, err = p.expect(lexer.TOKEN_IDENT, "after `.` in qualified call")
		if err != nil {
			return nil, err
		}
	}
	// Cross-module enum construction: `alias.Enum.Variant{...}` or the
	// payload-less `alias.Enum.Variant`. A third `.` segment is an enum variant
	// only when neither the module alias nor the enum-type middle is a constant
	// name - `CONST.sub.field` and `mod.CONST.field` are ordinary field-access /
	// module-const chains and must fall through to the postfix loop. A `{` after
	// the third segment settles it for an enum named in capitals: no expression
	// goes on that way, so `mod.RGB.Mix{...}` can only be a construction.
	if p.check(lexer.TOKEN_DOT) &&
		(!isValidConstName(prefix.Lexeme) && !isValidConstName(name.Lexeme) || p.variantLitAfterDot()) {
		p.advance() // consume the second `.`
		var variant lexer.Token
		if isPostDotName(p.peek()) {
			variant = p.peek()
			p.advance()
		} else {
			var err error
			variant, err = p.expect(lexer.TOKEN_IDENT, "for enum variant after `.`")
			if err != nil {
				return nil, err
			}
		}
		base := pos{File: prefix.File, Line: prefix.Line, Col: prefix.Col}
		if !p.noStructLit && p.check(lexer.TOKEN_LBRACE) {
			lit, err := p.parseStructLitTail(variant)
			if err != nil {
				return nil, err
			}
			sl := lit.(*StructLit)
			sl.NS = prefix.Lexeme
			sl.Enum = name.Lexeme
			sl.pos = base
			return sl, nil
		}
		return &StructLit{pos: base, NS: prefix.Lexeme, Enum: name.Lexeme, Name: variant.Lexeme, Bare: true}, nil
	}
	targs := p.parseTypeArgs(name, isValidConstName(prefix.Lexeme) && !p.isAlias(prefix.Lexeme))
	if p.check(lexer.TOKEN_LPAREN) {
		if containsUnderscore(name.Lexeme) {
			return nil, &ParseError{Msg: fmt.Sprintf("function name %q may not contain `_` (use camelCase)", name.Lexeme), File: name.File, Line: name.Line, Col: name.Col}
		}
		args, spread, err := p.parseParenArgs()
		if err != nil {
			return nil, err
		}
		return &QualifiedCallExpr{
			pos:      pos{File: prefix.File, Line: prefix.Line, Col: prefix.Col},
			Prefix:   prefix.Lexeme,
			Callee:   name.Lexeme,
			TypeArgs: targs,
			Args:     args,
			Spread:   spread,
		}, nil
	}
	// Namespaced struct literal: prefix.Name { field: expr, ... }.
	// Checked before the qualified-const path so a struct's
	// PascalCase / camelCase name doesn't trip the constant-name rule.
	// Suppressed in a `match`/`when` header, where the `{` opens the block and
	// `prefix.NAME` reads as a qualified constant reference.
	if !p.noStructLit && p.check(lexer.TOKEN_LBRACE) {
		lit, err := p.parseStructLitTail(name)
		if err != nil {
			return nil, err
		}
		sl := lit.(*StructLit)
		sl.NS = prefix.Lexeme
		sl.pos = pos{File: prefix.File, Line: prefix.Line, Col: prefix.Col}
		return sl, nil
	}
	// Qualified constant reference: prefix.NAME. Same constant-name rule
	// as bare constants - uppercase chunks separated by single `_`.
	if !isValidConstName(name.Lexeme) {
		// A constant-named prefix with a non-const post-dot name is field
		// access on a (deep const) struct: `ORIGIN.x`. Fall back to a
		// FieldAccessExpr so the field is reachable directly, not only via the
		// `(ORIGIN).x` parenthesis workaround. The postfix loop in parsePrimary
		// continues any further `.field` / `[i]` chain.
		if isValidConstName(prefix.Lexeme) {
			base := pos{File: prefix.File, Line: prefix.Line, Col: prefix.Col}
			ref := &ConstRefExpr{pos: base, Name: prefix.Lexeme, Depth: -1, Slot: -1}
			ref.setEnd(tokenEnd(prefix))
			return &FieldAccessExpr{
				pos:    base,
				Target: ref,
				Field:  name.Lexeme,
			}, nil
		}
		// `Prefix.name` where neither is a valid constant name and there is no
		// trailing `{` / `(`: a qualified reference the interpreter resolves from
		// its tables - a payload-less enum variant (`Shape.Empty`) when Prefix is
		// an enum, otherwise a namespace / module member. Deferring to eval keeps
		// the grammar free of any capitalisation convention: whether a name is a
		// type, a variant, or a namespace is decided by what it *refers to*, not
		// by how it is spelled. (The one pre-existing convention - constants are
		// ALL_CAPS - still routes an ALL_CAPS `name` to the const path above.)
		return &QualifiedConstRefExpr{pos: pos{File: prefix.File, Line: prefix.Line, Col: prefix.Col}, Prefix: prefix.Lexeme, Name: name.Lexeme}, nil
	}
	return &QualifiedConstRefExpr{
		pos:    pos{File: prefix.File, Line: prefix.Line, Col: prefix.Col},
		Prefix: prefix.Lexeme,
		Name:   name.Lexeme,
	}, nil
}

// variantLitAfterDot reports whether the tokens at the current DOT read
// `.Variant {` where a struct literal is allowed.
func (p *parser) variantLitAfterDot() bool {
	if p.noStructLit || p.pos+2 >= len(p.tokens) {
		return false
	}
	return isPostDotName(p.tokens[p.pos+1]) && p.tokens[p.pos+2].Type == lexer.TOKEN_LBRACE
}

// parseUnaryMinus handles the `-EXPR` and `~EXPR` prefix forms. Sits
// between multiplicative and primary so `-x * 2` parses as `(-x) * 2`.
// Right-associative: `--x` is `-(-x)`, `~~x` is `~(~x)`. Mixing is
// allowed: `-~x` is `-(~x)`.
func (p *parser) parseUnaryMinus() (Expr, error) {
	// With a seed pending the leading operand already exists; `-` / `~` here
	// would be a binary operator (or an error), never a prefix. See parseNot.
	if p.seed != nil {
		return p.parsePrimary()
	}
	if t, ok := p.match(lexer.TOKEN_MINUS); ok {
		// The most-negative int literal, e.g. -9223372036854775808 (=
		// math.MinInt64) and its 0x/0o/0b forms, has magnitude 2^63 - one past
		// MaxInt64 - so it exists only as a *negated* literal; parsePrimaryAtom's
		// ParseInt would reject the bare magnitude. Fold the sign here for that
		// one case; every other magnitude takes the normal path (fits, or a
		// truly out-of-range magnitude still errors in parsePrimaryAtom).
		if p.peek().Type == lexer.TOKEN_INT {
			if lit := p.foldMostNegativeInt(); lit != nil {
				// The literal's range takes in its `-`; Pos stays on the digits.
				lit.setStart(t.Line, t.Col)
				return p.closeExpr(lit), nil
			}
		}
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		operand, err := p.parseUnaryMinus()
		p.exprDepth--
		if err != nil {
			return nil, err
		}
		return p.closeExpr(&UnaryExpr{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Op: OpNeg, Operand: operand}), nil
	}
	if t, ok := p.match(lexer.TOKEN_BIT_NOT); ok {
		if err := p.deepenExpr(); err != nil {
			return nil, err
		}
		operand, err := p.parseUnaryMinus()
		p.exprDepth--
		if err != nil {
			return nil, err
		}
		return p.closeExpr(&UnaryExpr{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Op: OpBitNot, Operand: operand}), nil
	}
	return p.parsePrimary()
}

// foldMostNegativeInt consumes the pending TOKEN_INT and returns an
// IntLit(math.MinInt64) when its magnitude is exactly 2^63 (the only value that
// is out of range as a positive literal but in range once negated). Returns nil
// without consuming for any other magnitude, so the caller's normal path runs.
func (p *parser) foldMostNegativeInt() *IntLit {
	t := p.peek()
	lex := t.Lexeme
	base := 10
	if strings.HasPrefix(lex, "0x") || strings.HasPrefix(lex, "0o") || strings.HasPrefix(lex, "0b") {
		base = 0
	}
	u, err := strconv.ParseUint(lex, base, 64)
	if err != nil || u != 1<<63 {
		return nil
	}
	p.advance()
	return &IntLit{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Value: math.MinInt64}
}

// parsePrimary parses an atom (literal, var ref, call, grouped expr,
// list/map/struct literal) and then chains any number of `[index]` /
// `.field` suffixes onto it. Returning the chained form from `primary`
// lets every level above (unary, mul, add, ...) treat `$xs[0]` and
// `$p.field` exactly like any other expression without special-casing.
// parseExprFrom continues parsing an expression whose leading primary has
// already been built (by tryParseIndexAssign). It seeds the ladder so the
// operator-precedence climb runs once over the pre-parsed lvalue chain instead
// of the caller restoring the position and re-parsing it.
func (p *parser) parseExprFrom(primary Expr) (Expr, error) {
	p.seed = primary
	return p.parseExpr()
}

func (p *parser) parsePrimary() (Expr, error) {
	e, err := p.parsePrimaryAtom()
	if err != nil {
		return nil, err
	}
	// Every suffix wraps the chain in one more AST level, and an index operand
	// recurses into the ladder from inside that level, so each suffix is charged
	// against exprDepth like an operator step: `$x.a.a...`, `f()()...` and
	// `$xs[$xs[...]]` stop at the cap instead of building a tree the evaluator
	// or a later walk overflows the Go stack on.
	saved := p.exprDepth
	defer func() { p.exprDepth = saved }()
	for {
		// The atom, or the suffix just built, is complete: set its range.
		p.close(e)
		switch p.peek().Type {
		case lexer.TOKEN_LBRACKET, lexer.TOKEN_DOT, lexer.TOKEN_LPAREN:
			if err := p.deepenExpr(); err != nil {
				return nil, err
			}
		}
		switch p.peek().Type {
		case lexer.TOKEN_LBRACKET:
			bra := p.peek()
			// Reject `e[]` reads early with a helpful message - the
			// append form `$xs[] = item;` is statement-level only (see
			// tryParseIndexAssign); any other `[]` is meaningless.
			if p.peekN(1).Type == lexer.TOKEN_RBRACKET {
				return nil, &ParseError{
					Msg:  "`[]` is the append form, only valid as a write target: `$xs[] = item;` or `$s.items[] = item;`",
					File: bra.File, Line: bra.Line, Col: bra.Col,
				}
			}
			sfx, err := p.parseBracketSuffix(e)
			if err != nil {
				return nil, err
			}
			e = sfx
		case lexer.TOKEN_DOT:
			// Struct field access `e.field`. The qualified-call
			// path that takes IDENT.IDENT is handled in parsePrimaryAtom
			// before we get here; this branch only fires after a
			// non-IDENT atom or further down a chain like `$p.q.r`.
			dot := p.peek()
			p.advance() // consume .
			name, err := p.expectFieldName("after `.` for field name")
			if err != nil {
				return nil, err
			}
			fa := &FieldAccessExpr{
				pos:    pos{File: dot.File, Line: dot.Line, Col: dot.Col},
				Target: e,
				Field:  name.Lexeme,
			}
			e = p.closeFrom(fa, e)
		case lexer.TOKEN_LPAREN:
			// A postfix `(...)` on a value expression is a call through a function
			// value: `$f(x)`, `$fns[0](x)`, `makeAdder(1)(2)`. A named-method call
			// `name(...)` never reaches here - parsePrimaryAtom consumes it via
			// parseCallTail - so this fires only when the callee is a runtime
			// function value.
			lp := p.peek()
			args, spread, err := p.parseParenArgs()
			if err != nil {
				return nil, err
			}
			e = p.closeFrom(&CallValueExpr{pos: pos{File: lp.File, Line: lp.Line, Col: lp.Col}, Callee: e, Args: args, Spread: spread}, e)
		default:
			return e, nil
		}
	}
}

// buildInterpString turns a TOKEN_STRING_INTERP token into an InterpStringExpr,
// sub-lexing and sub-parsing each `{expr}` slot into a real Expr subtree at its
// absolute source position. A slot must be a single expression (not a statement or
// block): parseExpr followed by a non-EOF token is a positioned error, so a `;` or
// statement keyword in a slot is rejected. An empty slot `{}` is likewise an
// error.
func (p *parser) buildInterpString(t lexer.Token) (Expr, error) {
	file := p.shared()
	node := &InterpStringExpr{pos: pos{File: t.File, Line: t.Line, Col: t.Col}}
	for _, sp := range t.Parts {
		if !sp.IsExpr {
			node.Parts = append(node.Parts, InterpPart{Lit: sp.Text})
			continue
		}
		if strings.TrimSpace(sp.Text) == "" {
			return nil, &ParseError{Msg: "empty interpolation slot `{}`; a slot must hold one expression", File: t.File, Line: sp.Line, Col: sp.Col}
		}
		file.slotBytes -= len(sp.Text)
		if file.slotBytes < 0 {
			return nil, &ParseError{
				Msg:  fmt.Sprintf("nested string interpolation re-lexes more than %d bytes; flatten the interpolation", file.slotLimit),
				File: t.File, Line: sp.Line, Col: sp.Col,
			}
		}
		toks, err := lexer.TokenizeAt(sp.Text, t.File, sp.Line, sp.Col)
		if err != nil {
			return nil, err
		}
		file.slotTokens += len(toks)
		if file.slotTokens > limits.MaxTokens {
			return nil, &ParseError{
				Msg:  fmt.Sprintf("interpolation slots hold more than %d tokens in total; the source is too large", limits.MaxTokens),
				File: t.File, Line: sp.Line, Col: sp.Col,
			}
		}
		// Every nesting count carries on into the slot: a slot can hold blocks
		// and types (a func literal, a spawn), so a depth restarting at 0 in each
		// would multiply the cap by the slot depth.
		sub := &parser{typeParams: p.typeParams, tokens: stripTrivia(toks), exprDepth: p.exprDepth, stmtDepth: p.stmtDepth, typeDepth: p.typeDepth, file: file}
		expr, err := sub.parseExpr()
		if err != nil {
			return nil, err
		}
		if next := sub.peek(); next.Type != lexer.TOKEN_EOF {
			return nil, &ParseError{
				Msg:  fmt.Sprintf("interpolation slot must be a single expression, got extra %s (%q)", next.Type, describeLexeme(next.Lexeme)),
				File: next.File, Line: next.Line, Col: next.Col,
			}
		}
		node.Parts = append(node.Parts, InterpPart{Expr: expr})
	}
	return node, nil
}

func (p *parser) parsePrimaryAtom() (Expr, error) {
	// A seeded primary (from parseExprFrom) is returned once, consuming no
	// tokens; parsePrimary's postfix loop then continues any further chain.
	if p.seed != nil {
		s := p.seed
		p.seed = nil
		return s, nil
	}
	t := p.peek()
	switch t.Type {
	case lexer.TOKEN_INT:
		p.advance()
		// Literal may be prefixed `0x`/`0o`/`0b` for non-decimal
		// bases. Pass base=0 to ParseInt so it picks the base from the
		// prefix (or 10 if none). 64-bit signed range applies in every
		// base.
		lex := t.Lexeme
		base := 0
		if !strings.HasPrefix(lex, "0x") && !strings.HasPrefix(lex, "0o") && !strings.HasPrefix(lex, "0b") {
			base = 10
		}
		n, err := strconv.ParseInt(lex, base, 64)
		if err != nil {
			return nil, &ParseError{Msg: fmt.Sprintf("invalid int literal %q: %s", describeLexeme(t.Lexeme), numErrReason(err)), File: t.File, Line: t.Line, Col: t.Col}
		}
		return &IntLit{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Value: n}, nil
	case lexer.TOKEN_FLOAT:
		p.advance()
		f, err := strconv.ParseFloat(t.Lexeme, 64)
		if err != nil {
			return nil, &ParseError{Msg: fmt.Sprintf("invalid float literal %q: %s", describeLexeme(t.Lexeme), numErrReason(err)), File: t.File, Line: t.Line, Col: t.Col}
		}
		return &FloatLit{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Value: f}, nil
	case lexer.TOKEN_STRING:
		p.advance()
		return &StringLit{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Value: t.Lexeme}, nil
	case lexer.TOKEN_STRING_INTERP:
		p.advance()
		return p.buildInterpString(t)
	case lexer.TOKEN_TRUE:
		p.advance()
		return &BoolLit{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Value: true}, nil
	case lexer.TOKEN_FALSE:
		p.advance()
		return &BoolLit{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Value: false}, nil
	case lexer.TOKEN_NULL:
		p.advance()
		return &NullLit{pos: pos{File: t.File, Line: t.Line, Col: t.Col}}, nil
	case lexer.TOKEN_LEN:
		// `len(EXPR)` is a language built-in primary, not a
		// library function. Parses as a fixed shape with exactly one
		// argument; any other arity is a parse-time error rather than
		// the historical runtime arity check.
		p.advance()
		if _, err := p.expect(lexer.TOKEN_LPAREN, "after `len`"); err != nil {
			return nil, err
		}
		restore := p.allowStructLit() // bracketed: a normal expression context
		operand, err := p.parseExpr()
		restore()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TOKEN_RPAREN, "to close `len` argument"); err != nil {
			return nil, err
		}
		return &LenExpr{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Operand: operand}, nil
	case lexer.TOKEN_FUNC:
		// A func literal, `func(n as int) as int { return $n * $k; }` (M32.4):
		// an anonymous function whose value captures the enclosing locals its
		// body reads, copied when the literal is evaluated.
		// `func NAME` here is a declaration out of place (often after an
		// unfinished line): reported as the unexpected token it is.
		if p.pos+1 >= len(p.tokens) || p.tokens[p.pos+1].Type != lexer.TOKEN_LPAREN {
			return nil, &ParseError{Msg: fmt.Sprintf("unexpected token %s (%q) in expression", t.Type, t.Lexeme), File: t.File, Line: t.Line, Col: t.Col}
		}
		p.advance()
		p.advance()
		restore := p.allowStructLit()
		m, err := p.parseFuncRest(t, FuncLitName)
		restore()
		if err != nil {
			return nil, err
		}
		m.Literal = true
		return &FuncLit{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Method: m}, nil
	case lexer.TOKEN_SPAWN:
		// `spawn { body }` is a block primary expression that
		// returns a `task of T`. The body is a statement list - same
		// shape as a method body or a `try` block. The interpreter runs
		// it as a new task, on its own goroutine.
		p.advance()
		body, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		return &SpawnExpr{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Body: body.Stmts}, nil
	case lexer.TOKEN_TASK:
		// `task` is primarily a type keyword (`task of T`),
		// but the `task.wait` / `task.poll` / ... library exposes
		// builtins behind the `task.` namespace prefix at call sites.
		// In expression position, `task.IDENT` parses as a qualified
		// call or constant reference with prefix `"task"`. Anything
		// else after `task` in expression position is a syntax error
		// pointing the user at the two valid uses.
		p.advance()
		if !p.check(lexer.TOKEN_DOT) {
			return nil, &ParseError{
				Msg:  "`task` in expression position must be followed by `.function(...)` (the `task` library); for the type, write `task of T` in a declaration",
				File: t.File, Line: t.Line, Col: t.Col,
			}
		}
		// Manufacture a synthetic IDENT token for the qualified-tail
		// parser; its Lexeme is what becomes the QualifiedCall's
		// Prefix string.
		ident := lexer.Token{Type: lexer.TOKEN_IDENT, Lexeme: "task", File: t.File, Line: t.Line, Col: t.Col, EndLine: t.EndLine, EndCol: t.EndCol}
		return p.parseQualifiedTail(ident)
	case lexer.TOKEN_VARREF:
		p.advance()
		return &VarExpr{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Name: t.Lexeme, Depth: -1, Slot: -1}, nil
	case lexer.TOKEN_IDENT:
		// A bare IDENT in expression context is either:
		//   - a qualified call/constant `prefix.name(...)` / `prefix.NAME`,
		//   - a function call `name(...)`,
		//   - a struct literal `Name{ field: expr, ... }`,
		//   - or a constant reference `MAX`.
		// The token immediately after the IDENT decides.
		p.advance()
		if p.check(lexer.TOKEN_DOT) {
			return p.parseQualifiedTail(t)
		}
		// A trailing `{` is a struct-literal body - except in a `match`/`when`
		// header, where it opens the block; there the IDENT is a bare constant
		// reference (`when MAX {`). Parenthesize a struct-literal value.
		if !p.noStructLit && p.check(lexer.TOKEN_LBRACE) {
			return p.parseStructLitTail(t)
		}
		targs := p.parseTypeArgs(t, false)
		if !p.check(lexer.TOKEN_LPAREN) {
			return &ConstRefExpr{pos: pos{File: t.File, Line: t.Line, Col: t.Col}, Name: t.Lexeme, Depth: -1, Slot: -1}, nil
		}
		return p.parseCallTail(t, targs)
	case lexer.TOKEN_INT_TYPE, lexer.TOKEN_FLOAT_TYPE, lexer.TOKEN_STRING_TYPE, lexer.TOKEN_BOOL_TYPE, lexer.TOKEN_BYTES_TYPE:
		// Type keywords have no expression-position meaning. The
		// `int(v)` / `float(v)` / `string(v)` / `bool(v)` conversion-call
		// shortcut lives in the convert library under names that avoid
		// the keyword collision: `convert.toInt(v)`, `convert.toFloat(v)`,
		// `convert.toString(v)`, `convert.toBool(v)`. The `bytes`
		// type doesn't take a single-arg conversion (text becomes bytes
		// through `encoding.encode(codec, s)` instead); rejecting it
		// here keeps the type-keyword treatment uniform.
		hint := ""
		if p.peekN(1).Type == lexer.TOKEN_LPAREN && t.Type != lexer.TOKEN_BYTES_TYPE {
			toName := "to" + strings.ToUpper(t.Lexeme[:1]) + t.Lexeme[1:]
			hint = fmt.Sprintf(" (use `convert.%s(...)` to convert a value)", toName)
		} else if t.Type == lexer.TOKEN_BYTES_TYPE {
			hint = " (use `encoding.encode(\"utf-8\", s)` to build bytes from a string)"
		} else {
			hint = " (type names belong after `as` in a declaration)"
		}
		return nil, &ParseError{
			Msg:  fmt.Sprintf("type name %q cannot appear in expression position%s", t.Lexeme, hint),
			File: t.File, Line: t.Line, Col: t.Col,
		}
	case lexer.TOKEN_LPAREN:
		p.advance()
		restore := p.allowStructLit() // a parenthesized value re-enables struct literals
		e, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		restore()
		rp, err := p.expect(lexer.TOKEN_RPAREN, "to close grouped expression")
		if err != nil {
			return nil, err
		}
		// Parentheses are not a node: the grouped expression's range takes
		// them in, so a range is always balanced text (Pos is unchanged).
		if r, ok := e.(ranged); ok {
			r.setStart(t.Line, t.Col)
			r.setEnd(tokenEnd(rp))
		}
		return e, nil
	case lexer.TOKEN_LBRACKET:
		return p.parseListLit()
	case lexer.TOKEN_LBRACE:
		return p.parseMapLit()
	}
	return nil, &ParseError{Msg: fmt.Sprintf("unexpected token %s (%q) in expression", t.Type, t.Lexeme), File: t.File, Line: t.Line, Col: t.Col}
}

// parseListLit reads `[ expr, expr, ..., ]`. The trailing comma is
// allowed (consistent with multi-line struct/map literal habits in other
// languages, and makes diffs cleaner). Empty `[]` is legal and produces
// an empty list whose element type is decided by the enclosing context.
func (p *parser) parseListLit() (Expr, error) {
	bra, _ := p.match(lexer.TOKEN_LBRACKET)
	defer p.allowStructLit()() // list elements are a normal expression context
	var elems []Expr
	for !p.check(lexer.TOKEN_RBRACKET) {
		e, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		elems = append(elems, e)
		if _, ok := p.match(lexer.TOKEN_COMMA); !ok {
			break
		}
	}
	if _, err := p.expect(lexer.TOKEN_RBRACKET, "to close list literal"); err != nil {
		return nil, err
	}
	return &ListLit{pos: pos{File: bra.File, Line: bra.Line, Col: bra.Col}, Elements: elems}, nil
}

// parseMapLit reads `{ key: value, key: value, ..., }`. Trailing comma
// allowed. Empty `{}` produces an empty map whose key/value types come
// from the enclosing context.
//
// Care: `{` also starts blocks in statement position. parseMapLit is
// only reached through parsePrimary, which is called from expression
// context, so the ambiguity is already resolved by the caller.
func (p *parser) parseMapLit() (Expr, error) {
	brace, _ := p.match(lexer.TOKEN_LBRACE)
	defer p.allowStructLit()() // keys/values are a normal expression context
	var keys, vals []Expr
	for !p.check(lexer.TOKEN_RBRACE) {
		key, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TOKEN_COLON, "between map key and value"); err != nil {
			return nil, err
		}
		val, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
		vals = append(vals, val)
		if _, ok := p.match(lexer.TOKEN_COMMA); !ok {
			break
		}
	}
	if _, err := p.expect(lexer.TOKEN_RBRACE, "to close map literal"); err != nil {
		return nil, err
	}
	return &MapLit{pos: pos{File: brace.File, Line: brace.Line, Col: brace.Col}, Keys: keys, Values: vals}, nil
}

// tokenText spells a run of tokens as source, the way `jennifer fmt` would for
// the constant forms a field default takes: literals in their source spelling,
// a space after `,` and `:`, none elsewhere.
func tokenText(toks []lexer.Token) string {
	var sb strings.Builder
	for _, t := range toks {
		if t.Raw != "" {
			sb.WriteString(t.Raw)
		} else {
			sb.WriteString(t.Lexeme)
		}
		if t.Type == lexer.TOKEN_COMMA || t.Type == lexer.TOKEN_COLON {
			sb.WriteByte(' ')
		}
	}
	return sb.String()
}
