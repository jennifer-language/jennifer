// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"jennifer-lang.dev/jennifer/internal/lexer"
)

// ---- Node ranges ----
//
// A node's end is the end of the last token consumed when it is complete, so
// the parser sets it where each node is finished rather than at every
// construction site: on return from parseStatement (every statement, through
// its `;` or `}`), parseBlock (its `}`), the top-level declarations, parseExpr,
// each step of parsePrimary's postfix loop (the atom, then each `[...]`,
// `.field` and `(...)`), each operator step (binary) and each prefix operator.
// close only fills an unset end, so the innermost completion point wins and a
// later, outer one cannot stretch a child. The exceptions set a range by hand:
// a parenthesized expression (its range takes in the parentheses), the start
// of a node whose Pos is not its first character (an operator or postfix node
// starts where its left operand does; an exported declaration at `export`;
// the most negative int literal at its `-`), a `match` arm, and the constant
// target of `CONST.field`. Folded literals (fold.go) copy the folded node's
// pos and so keep its range.

// ranged is a node whose range the parser sets; every *Node type embeds pos.
type ranged interface {
	Start() (int, int)
	hasEnd() bool
	setStart(line, col int)
	setEnd(line, col int)
}

// tokenEnd is the position just past t. A token built by hand without an end
// (a caller's ParseTokens stream) ends where it starts.
func tokenEnd(t lexer.Token) (int, int) {
	if t.EndLine == 0 {
		return t.Line, t.Col
	}
	return t.EndLine, t.EndCol
}

// prevEnd is the end of the last token consumed.
func (p *parser) prevEnd() (int, int) {
	if p.pos == 0 {
		return p.tokens[0].Line, p.tokens[0].Col
	}
	return tokenEnd(p.tokens[p.pos-1])
}

// close sets n's end to the end of the last token consumed, unless it is
// already set.
func (p *parser) close(n Node) {
	if r, ok := n.(ranged); ok && !r.hasEnd() {
		r.setEnd(p.prevEnd())
	}
}

// closeExpr is close returning its expression.
func (p *parser) closeExpr(e Expr) Expr {
	p.close(e)
	return e
}

// closeFrom closes e and starts its range where from's starts: the left operand
// of an operator, the target of a postfix suffix.
func (p *parser) closeFrom(e, from Expr) Expr {
	if r, ok := e.(ranged); ok {
		r.setStart(from.Start())
	}
	return p.closeExpr(e)
}

// closeExported closes an exported declaration and starts its range at its
// `export` keyword.
func (p *parser) closeExported(n ranged, exp lexer.Token) {
	if !n.hasEnd() {
		n.setEnd(p.prevEnd())
	}
	n.setStart(exp.Line, exp.Col)
}

// binary builds one operator step `left op right`. Pos is the left operand's
// Pos (diagnostics point there, as they always have); the range runs from the
// left operand's first character to the right operand's end.
func (p *parser) binary(op BinaryOp, left, right Expr) Expr {
	l, c := left.Pos()
	return p.closeFrom(&BinaryExpr{pos: pos{File: left.Filename(), Line: l, Col: c}, Op: op, Left: left, Right: right}, left)
}

// ---- Error recovery (ParseAll / ParseAllTokens) ----
//
// After an error in a statement, parseBlock drops the statement and calls
// sync, which skips to the statement's end; at the top level parseProgram does
// the same for a declaration. Both always advance, so the parse ends.

// parseAll runs a recovering parse and returns the program with every error.
func (p *parser) parseAll() (*Program, []*ParseError) {
	prog, err := p.parseProgram()
	if err != nil {
		// parseProgram does not return errors while recovering; keep any
		// that slips through rather than lose it.
		p.recordErr(err)
	}
	if prog == nil {
		prog = &Program{pos: pos{Line: 1, Col: 1}}
	}
	return prog, p.errs
}

// parserState is the per-statement state an error can leave changed: the
// nesting counters (a deferred reset restores most, not all), the struct
// literal switch a `when` value list sets, and a pending seed.
type parserState struct {
	exprDepth, stmtDepth, typeDepth int
	noStructLit                     bool
}

func (p *parser) snapshot() parserState {
	return parserState{p.exprDepth, p.stmtDepth, p.typeDepth, p.noStructLit}
}

func (p *parser) restore(s parserState) {
	p.exprDepth, p.stmtDepth, p.typeDepth, p.noStructLit = s.exprDepth, s.stmtDepth, s.typeDepth, s.noStructLit
	p.seed = nil
}

// recordErr adds err to the errors. A second error at the same position as the
// one before it is a cascade (each unclosed block meeting EOF) and is dropped.
// At MaxErrors it adds "too many errors" and halts the parse.
func (p *parser) recordErr(err error) {
	if p.muted || p.halted || err == nil {
		return
	}
	pe := asParseError(err)
	if n := len(p.errs); n > 0 {
		last := p.errs[n-1]
		if last.File == pe.File && last.Line == pe.Line && last.Col == pe.Col {
			return
		}
	}
	if len(p.errs) >= MaxErrors {
		p.errs = append(p.errs, &ParseError{Msg: "too many errors", File: pe.File, Line: pe.Line, Col: pe.Col})
		p.halted = true
		return
	}
	p.errs = append(p.errs, pe)
}

// asParseError converts a lexer error (the main stream's, or an interpolation
// slot's) into a ParseError with the same text.
func asParseError(err error) *ParseError {
	switch e := err.(type) {
	case *ParseError:
		return e
	case *lexer.LexError:
		return &ParseError{Msg: e.Msg, File: e.File, Line: e.Line, Col: e.Col, Lex: true}
	}
	pe := &ParseError{Msg: err.Error()}
	if pp, ok := err.(interface{ Position() (string, int, int) }); ok {
		pe.File, pe.Line, pe.Col = pp.Position()
	}
	return pe
}

// topLevelOnly reports whether a statement starting with t can only be a
// top-level declaration: met at a block's statement start, it means the block
// was left unclosed.
func topLevelOnly(t lexer.TokenType) bool {
	switch t {
	case lexer.TOKEN_FUNC, lexer.TOKEN_EXPORT, lexer.TOKEN_USE, lexer.TOKEN_IMPORT:
		return true
	}
	return false
}

// typeDeclNext reports a `def struct` or `def enum` next: a declaration a
// block cannot hold either, so a block reaching one was left unclosed.
func (p *parser) typeDeclNext() bool {
	if !p.check(lexer.TOKEN_DEFINE) || p.pos+1 >= len(p.tokens) {
		return false
	}
	t := p.tokens[p.pos+1].Type
	return t == lexer.TOKEN_STRUCT || t == lexer.TOKEN_ENUM
}

// declStart reports whether t starts a top-level declaration, where the
// top-level resync stops.
func declStart(t lexer.TokenType) bool {
	switch t {
	case lexer.TOKEN_FUNC, lexer.TOKEN_DEFINE, lexer.TOKEN_USE, lexer.TOKEN_IMPORT,
		lexer.TOKEN_INCLUDE, lexer.TOKEN_EXPORT:
		return true
	}
	return false
}

// stmtKeyword reports whether t is a keyword that can only start a statement or
// declaration (never continue an expression).
func stmtKeyword(t lexer.TokenType) bool {
	switch t {
	case lexer.TOKEN_DEFINE, lexer.TOKEN_FUNC, lexer.TOKEN_IF, lexer.TOKEN_WHILE,
		lexer.TOKEN_FOR, lexer.TOKEN_REPEAT, lexer.TOKEN_MATCH, lexer.TOKEN_BREAK,
		lexer.TOKEN_CONTINUE, lexer.TOKEN_RETURN, lexer.TOKEN_EXIT, lexer.TOKEN_TRY,
		lexer.TOKEN_THROW, lexer.TOKEN_DEFER, lexer.TOKEN_ERRDEFER, lexer.TOKEN_USE,
		lexer.TOKEN_IMPORT, lexer.TOKEN_INCLUDE, lexer.TOKEN_EXPORT:
		return true
	}
	return false
}

// stmtStart reports whether t can begin a statement: a statement keyword, a
// variable or a name (a call, an assignment).
func stmtStart(t lexer.TokenType) bool {
	return stmtKeyword(t) || t == lexer.TOKEN_VARREF || t == lexer.TOKEN_IDENT
}

// firstOnLine reports whether the token at i is the first on its line.
func (p *parser) firstOnLine(i int) bool {
	return i == 0 || p.tokens[i-1].Line < p.tokens[i].Line
}

// sync skips the rest of a statement (top=false) or top-level declaration
// (top=true) that failed; start is the index of its first token. Brace depth
// is tracked while skipping, seeded with the braces the failed statement opened
// and left open (a map literal or `match` body it was inside). Parentheses and
// brackets hold no statements, so they do not count: a `;` after an unclosed
// `(` still ends the statement, and a `)` never closes a `{`. At depth 0 it
// stops:
//
//   - after a `;` (consumed);
//   - before the `}` that closes the current block (in a block), or after a
//     stray `}` (top level), and after a `}` that closes back to depth 0 when a
//     `;` (consumed) or a statement start follows: the end of an `if`, `while`
//     or other block statement;
//   - before a statement keyword that starts a line, and, at the top level,
//     before any declaration keyword (`func`, `def`, `use`, `import`,
//     `include`, `export`);
//   - right away when the failed statement closed every bracket it opened and
//     the error is at a line's first token that can start a statement: the
//     usual missing `;`, which keeps the next statement.
//
// If neither the statement nor the skip consumed a token, one token is
// skipped (in a block, not its closing `}`), so the caller always advances.
func (p *parser) sync(start int, top bool) {
	if top && p.rewind(start) {
		return
	}
	p.skip(start, top)
	if p.pos == start && !p.check(lexer.TOKEN_EOF) && (top || !p.check(lexer.TOKEN_RBRACE)) {
		p.advance()
	}
}

// rewind moves back to the first declaration keyword that starts a line
// inside a failed top-level declaration, so the declaration there is kept: a
// declaration broken off before its end (`def const X as` with the type not
// yet typed) reads on into the next one (`as func ...` is a type), and
// skipping forward would drop it. It reports whether it moved.
func (p *parser) rewind(start int) bool {
	for i := start + 1; i < p.pos && i < len(p.tokens); i++ {
		if declStart(p.tokens[i].Type) && p.firstOnLine(i) {
			p.pos = i
			return true
		}
	}
	return false
}

// skip is sync without the progress guarantee.
func (p *parser) skip(start int, top bool) {
	// braces: `{` the failed statement left open; open: any bracket.
	braces, open := 0, 0
	for i := start; i < p.pos; i++ {
		switch p.tokens[i].Type {
		case lexer.TOKEN_LBRACE:
			braces++
			open++
		case lexer.TOKEN_LPAREN, lexer.TOKEN_LBRACKET:
			open++
		case lexer.TOKEN_RBRACE:
			if braces > 0 {
				braces--
			}
			if open > 0 {
				open--
			}
		case lexer.TOKEN_RPAREN, lexer.TOKEN_RBRACKET:
			if open > 0 {
				open--
			}
		}
	}
	if p.pos > start && open == 0 && p.firstOnLine(p.pos) && stmtStart(p.peek().Type) {
		return
	}
	depth := braces
	// afterClose: a `}` just brought the depth to 0; stop if the statement
	// ends here.
	afterClose := func() bool {
		t := p.peek().Type
		if t == lexer.TOKEN_SEMI {
			p.advance()
			return true
		}
		return t == lexer.TOKEN_EOF || t == lexer.TOKEN_RBRACE || stmtStart(t)
	}
	for !p.check(lexer.TOKEN_EOF) {
		t := p.peek()
		if depth == 0 && p.pos > start {
			if top && declStart(t.Type) {
				return
			}
			if stmtKeyword(t.Type) && p.firstOnLine(p.pos) {
				return
			}
		}
		switch t.Type {
		case lexer.TOKEN_LBRACE:
			depth++
			p.advance()
		case lexer.TOKEN_RBRACE:
			if depth == 0 {
				if !top {
					return // the current block's `}`
				}
				p.advance() // a stray `}` at the top level
				if afterClose() {
					return
				}
				continue
			}
			depth--
			p.advance()
			if depth == 0 && afterClose() {
				return
			}
		case lexer.TOKEN_SEMI:
			p.advance()
			if depth == 0 {
				return
			}
		default:
			p.advance()
		}
	}
}
