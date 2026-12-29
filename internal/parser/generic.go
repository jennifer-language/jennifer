// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"fmt"
	"strings"
	"sync/atomic"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/types"
)

// Generic functions (M33.1): the type parameters of a declaration, the type
// arguments of a call, and the instance of a function for concrete types.

// parseTypeParams parses the optional `[T ordered, U]` after a function's name.
func (p *parser) parseTypeParams(fn lexer.Token) ([]types.TypeParam, error) {
	open, ok := p.match(lexer.TOKEN_LBRACKET)
	if !ok {
		return nil, nil
	}
	fail := func(t lexer.Token, format string, args ...any) error {
		return &ParseError{Msg: fmt.Sprintf(format, args...), File: t.File, Line: t.Line, Col: t.Col}
	}
	// `NAME[int](...)` in an expression indexes a constant, so the name of a
	// generic function must not look like one.
	if isValidConstName(fn.Lexeme) {
		return nil, fail(fn, "generic function %q needs a lower-case letter in its name: %s[...] indexes a constant", fn.Lexeme, fn.Lexeme)
	}
	if p.check(lexer.TOKEN_RBRACKET) {
		return nil, fail(open, "`[]` names no type parameter: write `func %s[T](...)`, or leave the brackets out", fn.Lexeme)
	}
	var out []types.TypeParam
	for {
		name, err := p.expect(lexer.TOKEN_IDENT, "for type parameter name")
		if err != nil {
			return nil, err
		}
		if containsUnderscore(name.Lexeme) {
			return nil, fail(name, "type parameter %q may not contain `_`", name.Lexeme)
		}
		if name.Lexeme == "channel" {
			return nil, fail(name, "type parameter may not be named `channel`, which is a type")
		}
		for _, o := range out {
			if o.Name == name.Lexeme {
				return nil, fail(name, "type parameter %q is declared twice", name.Lexeme)
			}
		}
		tp := types.TypeParam{Name: name.Lexeme, File: name.File, Line: name.Line, Col: name.Col}
		if !p.check(lexer.TOKEN_COMMA) && !p.check(lexer.TOKEN_RBRACKET) {
			c := p.advance()
			for _, k := range types.Constraints {
				if c.Lexeme == string(k) {
					tp.Constraint = k
				}
			}
			if tp.Constraint == types.NoConstraint {
				return nil, fail(c, "unknown constraint %q on type parameter %q: a constraint is `ordered` or `number`", describeLexeme(c.Lexeme), tp.Name)
			}
		}
		out = append(out, tp)
		if _, ok := p.match(lexer.TOKEN_COMMA); !ok {
			break
		}
	}
	if _, err := p.expect(lexer.TOKEN_RBRACKET, "to close the type parameters"); err != nil {
		return nil, err
	}
	return out, nil
}

// checkTypeParamsUsed refuses a type parameter that neither a parameter nor
// the result mentions: every call would have to name it, for nothing.
func checkTypeParamsUsed(m *MethodDef) error {
	for _, tp := range m.TypeParams {
		is := func(t Type) bool { return t.Kind == TypeVar && t.StructName == tp.Name }
		used := m.ReturnType != nil && m.ReturnType.Any(is)
		for _, p := range m.Params {
			used = used || p.Type.Any(is)
		}
		if !used {
			return &ParseError{
				Msg:  fmt.Sprintf("type parameter %q of function %q is in neither a parameter's type nor the result's", tp.Name, m.Name),
				File: tp.File, Line: tp.Line, Col: tp.Col,
			}
		}
	}
	return nil
}

// parseTypeArgs parses the type arguments of a call, `[int]` in
// `quicksort[int]([])`, after the callee's name. It returns nil, consuming
// nothing, unless the brackets hold types and a `(` follows: `MAX[0]` indexes a
// constant, and `xs[0]` is reported by the evaluator as before. A constant or
// an enum variant in the brackets reads as a type name: when callee is a
// constant's field (`CFG.table[KEY](1)`), a lone type name is an index.
func (p *parser) parseTypeArgs(callee lexer.Token, constField bool) []Type {
	if !p.check(lexer.TOKEN_LBRACKET) || isValidConstName(callee.Lexeme) {
		return nil
	}
	start := p.pos
	p.advance()
	var out []Type
	for {
		t, err := p.parseType()
		if err != nil {
			break
		}
		out = append(out, t)
		if _, ok := p.match(lexer.TOKEN_COMMA); ok {
			continue
		}
		if _, ok := p.match(lexer.TOKEN_RBRACKET); ok && p.check(lexer.TOKEN_LPAREN) {
			if constField && len(out) == 1 && (out[0].Kind == TypeStruct || out[0].Kind == TypeVar) {
				break
			}
			return out
		}
		break
	}
	p.pos = start
	return nil
}

// instanceTable holds the instances of one generic function.
type instanceTable struct {
	list atomic.Pointer[[]instance]
	memo atomic.Value
}

// InstanceMemo is a slot beside the instances of the generic function m where
// the evaluator remembers which one a call took. This package never reads it.
func (m *MethodDef) InstanceMemo() *atomic.Value { return &m.instances.memo }

type instance struct {
	types []Type
	m     *MethodDef
}

// maxInstances bounds the instances kept per function. A function that calls
// itself with an ever larger type (`f([$x])`) makes a new one at each level;
// past the bound they are built for the call and dropped.
const maxInstances = 256

// Instance returns the function that runs a call of the generic function m
// with its type parameters bound to b: m with each type parameter replaced.
// Instances are kept, so a repeated call builds none; nodes that mention no
// type parameter are shared with m. onNew, when not nil, receives the copied
// statements of a new instance before it runs, each with its original.
// Safe for concurrent use.
func (m *MethodDef) Instance(b *types.Binding, onNew func(copies map[Stmt]Stmt)) *MethodDef {
	if in := m.FindInstance(b); in != nil {
		return in
	}
	c := &instantiator{b: b}
	if onNew != nil {
		c.copies = map[Stmt]Stmt{}
	}
	n := c.method(m)
	if onNew != nil {
		onNew(c.copies)
	}
	n.TypeParams, n.instances = nil, nil
	for {
		p := m.instances.list.Load()
		var have []instance
		if p != nil {
			have = *p
		}
		if len(have) >= maxInstances {
			return n
		}
		for _, in := range have {
			if sameTypes(in.types, b.Types) {
				return in.m // built by another task meanwhile
			}
		}
		list := append(have[:len(have):len(have)], instance{types: b.Types, m: n})
		if m.instances.list.CompareAndSwap(p, &list) {
			return n
		}
	}
}

// FindInstance returns the kept instance of m for the binding b, nil when there
// is none yet.
func (m *MethodDef) FindInstance(b *types.Binding) *MethodDef {
	if p := m.instances.list.Load(); p != nil {
		for _, in := range *p {
			if sameTypes(in.types, b.Types) {
				return in.m
			}
		}
	}
	return nil
}

func sameTypes(a, b []Type) bool {
	for k := range a {
		if !a[k].Equal(b[k]) {
			return false
		}
	}
	return true
}

// instantiator copies a function with its type parameters replaced. Each
// method returns its argument itself when nothing below it changed.
type instantiator struct {
	b *types.Binding
	// fns maps a copied function to its copy, for the `return`s that are
	// checked against its result type.
	fns map[*MethodDef]*MethodDef
	// copies maps each copied statement to its original, nil when not asked for.
	copies map[Stmt]Stmt
}

func (c *instantiator) method(m *MethodDef) *MethodDef {
	n := *m
	n.Params = append([]Param(nil), m.Params...)
	changed := false
	for k := range n.Params {
		if types.HasVar(n.Params[k].Type) {
			p := &n.Params[k]
			p.Type = c.b.Subst(p.Type)
			p.Borrow = p.Borrow && borrowSafeType(&p.Type)
			changed = true
		}
	}
	if m.ReturnType != nil && types.HasVar(*m.ReturnType) {
		rt := c.b.Subst(*m.ReturnType)
		n.ReturnType = &rt
		if c.fns == nil {
			c.fns = map[*MethodDef]*MethodDef{}
		}
		c.fns[m] = &n
		changed = true
	}
	n.Body = c.block(m.Body)
	if !changed && n.Body == m.Body && m.Literal {
		return m
	}
	return &n
}

func (c *instantiator) block(b *Block) *Block {
	if b == nil {
		return nil
	}
	s := c.stmts(b.Stmts)
	if same(s, b.Stmts) {
		return b
	}
	n := *b
	n.Stmts = s
	return &n
}

// same reports whether two slices share their backing (nothing was replaced).
func same[T any](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// each maps f over list, copying it at the first element f changes.
func each[T comparable](list []T, f func(T) T) []T {
	out := list
	for k, x := range list {
		if n := f(x); n != x {
			if same(out, list) {
				out = append([]T(nil), list...)
			}
			out[k] = n
		}
	}
	return out
}

func (c *instantiator) stmts(list []Stmt) []Stmt   { return each(list, c.stmt) }
func (c *instantiator) exprs(list []Expr) []Expr   { return each(list, c.expr) }
func (c *instantiator) blocks(l []*Block) []*Block { return each(l, c.block) }

// typeArgs substitutes a call's type arguments.
func (c *instantiator) typeArgs(ts []Type) ([]Type, bool) {
	any := false
	for _, t := range ts {
		any = any || types.HasVar(t)
	}
	if !any {
		return ts, false
	}
	out := make([]Type, len(ts))
	for k, t := range ts {
		out[k] = c.b.Subst(t)
	}
	return out, true
}

func (c *instantiator) stmt(s Stmt) Stmt {
	n := c.stmtCopy(s)
	if c.copies != nil && n != s {
		c.copies[n] = s
	}
	return n
}

func (c *instantiator) stmtCopy(s Stmt) Stmt {
	switch x := s.(type) {
	case *Block:
		return c.block(x)
	case *DefineStmt:
		if x == nil {
			return s
		}
		e := c.expr(x.InitExpr)
		if e != x.InitExpr || types.HasVar(x.VarType) {
			n := *x
			n.InitExpr, n.VarType = e, c.b.Subst(x.VarType)
			n.Borrow = n.Borrow && borrowSafeType(&n.VarType)
			return &n
		}
	case *AssignStmt:
		if x == nil {
			return s
		}
		if e := c.expr(x.Value); e != x.Value {
			n := *x
			n.Value = e
			return &n
		}
	case *IndexAssignStmt:
		t, e := c.expr(x.Target), c.expr(x.Value)
		if t != Expr(x.Target) || e != x.Value {
			n := *x
			n.Target, n.Value = t.(*IndexExpr), e
			return &n
		}
	case *AppendStmt:
		t, e := c.expr(x.Target), c.expr(x.Value)
		if t != x.Target || e != x.Value {
			n := *x
			n.Target, n.Value = t, e
			return &n
		}
	case *FieldAssignStmt:
		t, e := c.expr(x.Target), c.expr(x.Value)
		if t != Expr(x.Target) || e != x.Value {
			n := *x
			n.Target, n.Value = t.(*FieldAccessExpr), e
			return &n
		}
	case *IfStmt:
		n := *x
		n.Cond, n.Then, n.Else = c.expr(x.Cond), c.block(x.Then), c.block(x.Else)
		n.ElseIfs, n.ElseIfBodies = c.exprs(x.ElseIfs), c.blocks(x.ElseIfBodies)
		if n.Cond != x.Cond || n.Then != x.Then || n.Else != x.Else || !same(n.ElseIfs, x.ElseIfs) || !same(n.ElseIfBodies, x.ElseIfBodies) {
			return &n
		}
	case *MatchStmt:
		n := *x
		n.Subject, n.Else = c.expr(x.Subject), c.block(x.Else)
		changed := n.Subject != x.Subject || n.Else != x.Else
		n.Arms = append([]MatchArm(nil), x.Arms...)
		for k := range n.Arms {
			a := &n.Arms[k]
			a.Values, a.Body = c.exprs(a.Values), c.block(a.Body)
			changed = changed || a.Body != x.Arms[k].Body || !same(a.Values, x.Arms[k].Values)
		}
		if changed {
			return &n
		}
	case *WhileStmt:
		n := *x
		n.Cond, n.Body = c.expr(x.Cond), c.block(x.Body)
		if n.Cond != x.Cond || n.Body != x.Body {
			return &n
		}
	case *ForStmt:
		n := *x
		n.Init, n.Cond, n.Step, n.Body = c.stmt(x.Init), c.expr(x.Cond), c.stmt(x.Step), c.block(x.Body)
		if n.Init != x.Init || n.Cond != x.Cond || n.Step != x.Step || n.Body != x.Body {
			return &n
		}
	case *ForEachStmt:
		n := *x
		n.Coll, n.Body = c.expr(x.Coll), c.block(x.Body)
		if n.Coll != x.Coll || n.Body != x.Body {
			return &n
		}
	case *ReturnStmt:
		e, fn := c.expr(x.Value), x.Func
		if to := c.fns[fn]; to != nil {
			fn = to
		}
		if e != x.Value || fn != x.Func {
			n := *x
			n.Value, n.Func = e, fn
			return &n
		}
	case *RepeatStmt:
		n := *x
		n.Body, n.Cond = c.block(x.Body), c.expr(x.Cond)
		if n.Cond != x.Cond || n.Body != x.Body {
			return &n
		}
	case *ExitStmt:
		if e := c.expr(x.Code); e != x.Code {
			n := *x
			n.Code = e
			return &n
		}
	case *TryStmt:
		n := *x
		n.Body, n.CatchBody = c.block(x.Body), c.block(x.CatchBody)
		if n.Body != x.Body || n.CatchBody != x.CatchBody {
			return &n
		}
	case *ThrowStmt:
		if e := c.expr(x.Value); e != x.Value {
			n := *x
			n.Value = e
			return &n
		}
	case *DeferStmt:
		if e := c.expr(x.Call); e != x.Call {
			n := *x
			n.Call = e
			return &n
		}
	case *ExprStmt:
		if e := c.expr(x.Expr); e != x.Expr {
			n := *x
			n.Expr = e
			return &n
		}
	}
	return s
}

func (c *instantiator) expr(e Expr) Expr {
	switch x := e.(type) {
	case *InterpStringExpr:
		n := *x
		n.Parts = each(x.Parts, func(p InterpPart) InterpPart {
			p.Expr = c.expr(p.Expr)
			return p
		})
		if !same(n.Parts, x.Parts) {
			return &n
		}
	case *ListLit:
		if l := c.exprs(x.Elements); !same(l, x.Elements) {
			n := *x
			n.Elements = l
			return &n
		}
	case *MapLit:
		k, v := c.exprs(x.Keys), c.exprs(x.Values)
		if !same(k, x.Keys) || !same(v, x.Values) {
			n := *x
			n.Keys, n.Values = k, v
			return &n
		}
	case *IndexExpr:
		t, i := c.expr(x.Target), c.expr(x.Index)
		if t != x.Target || i != x.Index {
			n := *x
			n.Target, n.Index = t, i
			return &n
		}
	case *RangeExpr:
		lo, hi := c.expr(x.Lo), c.expr(x.Hi)
		if lo != x.Lo || hi != x.Hi {
			n := *x
			n.Lo, n.Hi = lo, hi
			return &n
		}
	case *SliceExpr:
		t, lo, hi := c.expr(x.Target), c.expr(x.Lo), c.expr(x.Hi)
		if t != x.Target || lo != x.Lo || hi != x.Hi {
			n := *x
			n.Target, n.Lo, n.Hi = t, lo, hi
			return &n
		}
	case *StructLit:
		fields := each(x.Fields, func(f StructLitField) StructLitField {
			f.Expr = c.expr(f.Expr)
			return f
		})
		if !same(fields, x.Fields) {
			// Without Ident, which the first evaluation fills in.
			return &StructLit{pos: x.pos, NS: x.NS, Enum: x.Enum, Name: x.Name, Bare: x.Bare, Fields: fields}
		}
	case *FieldAccessExpr:
		if t := c.expr(x.Target); t != x.Target {
			n := *x
			n.Target = t
			return &n
		}
	case *CallExpr:
		a := c.exprs(x.Args)
		ta, changed := c.typeArgs(x.TypeArgs)
		if changed || !same(a, x.Args) {
			n := *x
			n.Args, n.TypeArgs = a, ta
			return &n
		}
	case *CallValueExpr:
		f, a := c.expr(x.Callee), c.exprs(x.Args)
		if f != x.Callee || !same(a, x.Args) {
			n := *x
			n.Callee, n.Args = f, a
			return &n
		}
	case *QualifiedCallExpr:
		a := c.exprs(x.Args)
		ta, changed := c.typeArgs(x.TypeArgs)
		if changed || !same(a, x.Args) {
			n := *x
			n.Args, n.TypeArgs = a, ta
			return &n
		}
	case *LenExpr:
		if o := c.expr(x.Operand); o != x.Operand {
			n := *x
			n.Operand = o
			return &n
		}
	case *SpawnExpr:
		if s := c.stmts(x.Body); !same(s, x.Body) {
			n := *x
			n.Body = s
			return &n
		}
	case *FuncLit:
		if m := c.method(x.Method); m != x.Method {
			n := *x
			n.Method = m
			return &n
		}
	case *UnaryExpr:
		if o := c.expr(x.Operand); o != x.Operand {
			n := *x
			n.Operand = o
			return &n
		}
	case *BinaryExpr:
		l, r := c.expr(x.Left), c.expr(x.Right)
		if l != x.Left || r != x.Right {
			n := *x
			n.Left, n.Right = l, r
			return &n
		}
	}
	return e
}

// TypeArgsHint renders a call of m, written name, that names its type
// arguments, for messages: `quicksort[int](...)`. int fits every constraint.
func (m *MethodDef) TypeArgsHint(name string) string {
	return name + "[int" + strings.Repeat(", int", len(m.TypeParams)-1) + "](...)"
}
