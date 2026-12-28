// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/types"
)

// GenericFault is a generic function, or a call of one, the program may not
// contain. The interpreter refuses the first at load; lint reports each.
type GenericFault struct {
	Msg       string
	File      string
	Line, Col int
}

// GenericLookup finds the user function a call names: `name(...)` with an empty
// prefix, or `prefix.name(...)`. nil when there is none it knows; library
// reports a prefix that is a library's, whose functions are never generic.
type GenericLookup func(prefix, name string) (m *MethodDef, library bool)

// CheckGenerics checks prog's generic functions and the calls of them (M33.1):
//
//   - a type parameter does not take the name of a struct or enum;
//   - a body uses a value of a type parameter only as its constraint allows,
//     so a function that loads runs for every type it accepts;
//   - a call names its type arguments only when its arguments leave one open,
//     and names all of them.
//
// Types are read off declarations: a variable, an element of a collection, a
// call with a declared result. An expression whose type is not known that way
// is left to the check at run time. isType reports a struct or enum by name,
// and method finds the function a call names.
func CheckGenerics(prog *Program, isType func(string) bool, method GenericLookup) []GenericFault {
	g := &genericCheck{method: method}
	for _, m := range prog.Methods {
		for _, tp := range m.TypeParams {
			if isType(tp.Name) {
				g.faults = append(g.faults, GenericFault{
					Msg:  fmt.Sprintf("type parameter %q of function %q has the name of a type", tp.Name, m.Name),
					File: tp.File, Line: tp.Line, Col: tp.Col,
				})
			}
		}
	}
	// Without a generic function or a call that names types there is nothing
	// to find, and the walk is skipped.
	if !mentionsGenerics(prog, method) {
		return g.faults
	}
	g.push()
	for _, s := range prog.TopLevel {
		if d, ok := s.(*DefineStmt); ok {
			g.bind(d.VarName, d.VarType)
		}
	}
	for _, m := range prog.Methods {
		g.function(m)
	}
	g.stmts(prog.TopLevel)
	return g.faults
}

func mentionsGenerics(prog *Program, method GenericLookup) bool {
	found := false
	Inspect(prog, func(n Node) bool {
		switch x := n.(type) {
		case *MethodDef:
			found = found || len(x.TypeParams) > 0
		case *CallExpr:
			m, _ := method("", x.Callee)
			found = found || len(x.TypeArgs) > 0 || (m != nil && len(m.TypeParams) > 0)
		case *QualifiedCallExpr:
			m, _ := method(x.Prefix, x.Callee)
			found = found || len(x.TypeArgs) > 0 || (m != nil && len(m.TypeParams) > 0)
		}
		return !found
	})
	return found
}

type genericCheck struct {
	method GenericLookup
	scopes []map[string]Type
	params []types.TypeParam // of the function being checked
	faults []GenericFault
}

func (g *genericCheck) push() { g.scopes = append(g.scopes, map[string]Type{}) }
func (g *genericCheck) pop()  { g.scopes = g.scopes[:len(g.scopes)-1] }

func (g *genericCheck) bind(name string, t Type) { g.scopes[len(g.scopes)-1][name] = t }

func (g *genericCheck) lookup(name string) Type {
	for k := len(g.scopes) - 1; k >= 0; k-- {
		if t, ok := g.scopes[k][name]; ok {
			return t
		}
	}
	return Type{}
}

func (g *genericCheck) fault(at Node, format string, args ...any) {
	line, col := at.Pos()
	g.faults = append(g.faults, GenericFault{Msg: fmt.Sprintf(format, args...), File: at.Filename(), Line: line, Col: col})
}

// constraint returns the constraint of the type parameter called name.
func (g *genericCheck) constraint(name string) types.Constraint {
	for _, p := range g.params {
		if p.Name == name {
			return p.Constraint
		}
	}
	return types.NoConstraint
}

func (g *genericCheck) function(m *MethodDef) {
	if !m.Literal {
		g.params = m.TypeParams
	}
	g.push()
	for _, p := range m.Params {
		g.bind(p.Name, p.Type)
	}
	if m.Body != nil {
		g.stmts(m.Body.Stmts)
	}
	g.pop()
	if !m.Literal {
		g.params = nil
	}
}

func (g *genericCheck) block(b *Block) {
	if b != nil {
		g.push()
		g.stmts(b.Stmts)
		g.pop()
	}
}

func (g *genericCheck) stmts(list []Stmt) {
	for _, s := range list {
		g.stmt(s)
	}
}

func (g *genericCheck) stmt(s Stmt) {
	switch x := s.(type) {
	case *Block:
		g.block(x)
	case *DefineStmt:
		if x != nil {
			g.expr(x.InitExpr)
			g.bind(x.VarName, x.VarType)
		}
	case *AssignStmt:
		if x != nil {
			g.expr(x.Value)
		}
	case *IndexAssignStmt:
		g.expr(x.Target)
		g.expr(x.Value)
	case *AppendStmt:
		if t := g.expr(x.Target); t.Kind == TypeVar {
			g.fault(x, "cannot append to a value of type parameter %q; take a `list of %s`", t.StructName, t.StructName)
		}
		g.expr(x.Value)
	case *FieldAssignStmt:
		g.expr(x.Target)
		g.expr(x.Value)
	case *IfStmt:
		g.cond(x.Cond)
		g.block(x.Then)
		for k := range x.ElseIfs {
			g.cond(x.ElseIfs[k])
			g.block(x.ElseIfBodies[k])
		}
		g.block(x.Else)
	case *MatchStmt:
		g.expr(x.Subject)
		for k := range x.Arms {
			a := &x.Arms[k]
			for _, v := range a.Values {
				if a.Variant == "" {
					g.expr(v)
				}
			}
			g.push()
			if a.Bind != "" {
				g.bind(a.Bind, Type{})
			}
			g.block(a.Body)
			g.pop()
		}
		g.block(x.Else)
	case *WhileStmt:
		g.cond(x.Cond)
		g.block(x.Body)
	case *ForStmt:
		g.push()
		g.stmt(x.Init)
		g.cond(x.Cond)
		g.stmt(x.Step)
		g.block(x.Body)
		g.pop()
	case *ForEachStmt:
		t := g.expr(x.Coll)
		if t.Kind == TypeVar {
			g.fault(x.Coll, "cannot iterate over a value of type parameter %q; take a `list of %s`", t.StructName, t.StructName)
		}
		g.push()
		g.bind(x.VarName, iterated(t))
		g.block(x.Body)
		g.pop()
	case *ReturnStmt:
		g.expr(x.Value)
	case *RepeatStmt:
		g.block(x.Body)
		g.cond(x.Cond)
	case *ExitStmt:
		g.expr(x.Code)
	case *TryStmt:
		g.block(x.Body)
		g.push()
		g.bind(x.CatchName, Type{})
		g.block(x.CatchBody)
		g.pop()
	case *ThrowStmt:
		g.expr(x.Value)
	case *DeferStmt:
		g.expr(x.Call)
	case *ExprStmt:
		g.expr(x.Expr)
	}
}

// iterated is the type of a for-each variable over a collection of type t.
func iterated(t Type) Type {
	switch {
	case (t.Kind == TypeList || t.Kind == TypeChannel) && t.Element != nil:
		return *t.Element
	case t.Kind == TypeMap && t.KeyType != nil:
		return *t.KeyType
	case t.Kind == TypeBytes:
		return PrimitiveType(TypeInt)
	}
	return Type{}
}

func (g *genericCheck) cond(e Expr) {
	if t := g.expr(e); t.Kind == TypeVar {
		g.fault(e, "a condition must be bool, not a value of type parameter %q", t.StructName)
	}
}

func (g *genericCheck) exprs(list []Expr) []Type {
	out := make([]Type, len(list))
	for k, e := range list {
		out[k] = g.expr(e)
	}
	return out
}

// need reports an operator on a value of a type parameter whose constraint
// does not have it. A constraint of "" means no constraint has it.
func (g *genericCheck) need(at Node, op string, want types.Constraint, operands ...Type) {
	for _, t := range operands {
		if t.Kind != TypeVar {
			continue
		}
		have := g.constraint(t.StructName)
		if want == types.NoConstraint {
			g.fault(at, "`%s` does not apply to a value of type parameter %q", op, t.StructName)
			return
		}
		if !have.Implies(want) {
			g.fault(at, "`%s` on a value of type parameter %q needs the constraint `%s`: write [%s %s]", op, t.StructName, want, t.StructName, want)
			return
		}
	}
}

// expr checks e and returns its type, of kind TypeInvalid when it is not known.
func (g *genericCheck) expr(e Expr) Type {
	switch x := e.(type) {
	case *IntLit:
		return PrimitiveType(TypeInt)
	case *FloatLit:
		return PrimitiveType(TypeFloat)
	case *StringLit:
		return PrimitiveType(TypeString)
	case *BoolLit:
		return PrimitiveType(TypeBool)
	case *NullLit:
		return PrimitiveType(TypeNull)
	case *InterpStringExpr:
		for _, p := range x.Parts {
			if p.Expr != nil {
				g.expr(p.Expr)
			}
		}
		return PrimitiveType(TypeString)
	case *VarExpr:
		return g.lookup(x.Name)
	case *ConstRefExpr:
		if t := g.lookup(x.Name); t.Kind != TypeInvalid {
			return t
		}
		if m, _ := g.method("", x.Name); m != nil && len(m.TypeParams) == 0 {
			return funcType(m)
		}
	case *ListLit:
		return Type{Kind: TypeList, Element: common(g.exprs(x.Elements))}
	case *MapLit:
		k, v := common(g.exprs(x.Keys)), common(g.exprs(x.Values))
		return Type{Kind: TypeMap, KeyType: k, ValType: v}
	case *IndexExpr:
		t := g.expr(x.Target)
		g.expr(x.Index)
		if t.Kind == TypeVar {
			g.fault(x, "cannot index a value of type parameter %q; take a `list of %s`", t.StructName, t.StructName)
			return Type{}
		}
		return indexed(t)
	case *SliceExpr:
		t := g.expr(x.Target)
		g.need(x, "..", types.NoConstraint, g.expr(x.Lo), g.expr(x.Hi))
		if t.Kind == TypeVar {
			g.fault(x, "cannot slice a value of type parameter %q; take a `list of %s`", t.StructName, t.StructName)
			return Type{}
		}
		return t
	case *RangeExpr:
		g.need(x, "..", types.NoConstraint, g.expr(x.Lo), g.expr(x.Hi))
		return ListType(PrimitiveType(TypeInt))
	case *LenExpr:
		if t := g.expr(x.Operand); t.Kind == TypeVar {
			g.fault(x, "cannot take `len` of a value of type parameter %q; take a `list of %s`", t.StructName, t.StructName)
		}
		return PrimitiveType(TypeInt)
	case *StructLit:
		for _, f := range x.Fields {
			g.expr(f.Expr)
		}
		if x.NS == "" && x.Enum == "" {
			return StructType(x.Name)
		}
	case *FieldAccessExpr:
		if t := g.expr(x.Target); t.Kind == TypeVar {
			g.fault(x, "a value of type parameter %q has no field %q", t.StructName, x.Field)
		}
	case *CallExpr:
		m, _ := g.method("", x.Callee)
		return g.call(x, x.Callee, m, x.TypeArgs, g.exprs(x.Args), x.Spread)
	case *QualifiedCallExpr:
		args := g.exprs(x.Args)
		m, library := g.method(x.Prefix, x.Callee)
		if library && len(x.TypeArgs) > 0 {
			g.fault(x, "library function %q has no type parameters", x.Prefix+"."+x.Callee)
			return Type{}
		}
		if t := g.call(x, x.Prefix+"."+x.Callee, m, x.TypeArgs, args, x.Spread); !t.Any(isNamed) {
			return t // a named type in it is the module's, unknown here
		}
	case *CallValueExpr:
		f := g.expr(x.Callee)
		g.exprs(x.Args)
		if f.Kind == TypeVar {
			g.fault(x, "cannot call a value of type parameter %q; take a `func(...)`", f.StructName)
		}
		if f.Sig != nil && f.Sig.Result != nil {
			return *f.Sig.Result
		}
	case *SpawnExpr:
		g.push()
		g.stmts(x.Body)
		g.pop()
	case *FuncLit:
		g.function(x.Method)
		return funcType(x.Method)
	case *UnaryExpr:
		t := g.expr(x.Operand)
		switch x.Op {
		case OpNeg:
			g.need(x, "-", types.Number, t)
			return t
		case OpNot:
			g.need(x, "not", types.NoConstraint, t)
			return PrimitiveType(TypeBool)
		}
		g.need(x, "~", types.NoConstraint, t)
		return PrimitiveType(TypeInt)
	case *BinaryExpr:
		return g.binary(x)
	}
	return Type{}
}

func (g *genericCheck) binary(x *BinaryExpr) Type {
	l, r := g.expr(x.Left), g.expr(x.Right)
	switch x.Op {
	case OpEq, OpNeq:
		return PrimitiveType(TypeBool)
	case OpLt, OpGt, OpLe, OpGe:
		g.need(x, x.Op.String(), types.Ordered, l, r)
		return PrimitiveType(TypeBool)
	case OpAnd, OpOr:
		g.need(x, x.Op.String(), types.NoConstraint, l, r)
		return PrimitiveType(TypeBool)
	case OpBitOr, OpBitXor, OpBitAnd, OpShl, OpShr:
		g.need(x, x.Op.String(), types.NoConstraint, l, r)
		return PrimitiveType(TypeInt)
	}
	g.need(x, x.Op.String(), types.Number, l, r)
	switch {
	case x.Op == OpDiv:
		return PrimitiveType(TypeFloat)
	case l.Kind != TypeInvalid && l.Equal(r):
		return l
	}
	return Type{}
}

func isNamed(t Type) bool { return t.Kind == TypeStruct }

// call checks a call of the user function m (nil when unknown) and returns the
// type of its result.
func (g *genericCheck) call(at Node, name string, m *MethodDef, targs, args []Type, spread bool) Type {
	if m == nil {
		return Type{}
	}
	if len(m.TypeParams) == 0 {
		if len(targs) > 0 {
			g.fault(at, "function %q has no type parameters", name)
		}
		if m.ReturnType != nil {
			return *m.ReturnType
		}
		return Type{}
	}
	b := types.NewBinding(m.TypeParams)
	if m.TakesArgs(len(args), spread) {
		for k := range args {
			b.Infer(m.ArgType(k, spread), args[k])
		}
	}
	if len(targs) > 0 {
		if len(targs) != len(m.TypeParams) {
			g.fault(at, "function %q has %d type parameter(s), but the call names %d", name, len(m.TypeParams), len(targs))
			return Type{}
		}
		if b.Unbound() < 0 {
			g.fault(at, "the arguments already give the type(s) of %q: write %s(...) without %s", name, name, TypeArgsText(targs))
			return Type{}
		}
		b.Types = targs
	}
	for k, tp := range m.TypeParams {
		t := b.Types[k]
		ok := tp.Constraint.Allows(t)
		if t.Kind == TypeVar {
			ok = g.constraint(t.StructName).Implies(tp.Constraint)
		}
		if t.Kind != TypeInvalid && !ok {
			g.fault(at, "%s", ConstraintText(name, tp, t))
		}
	}
	if m.ReturnType == nil || b.Unbound() >= 0 {
		return Type{}
	}
	return b.Subst(*m.ReturnType)
}

// ConstraintText words a type argument its constraint refuses, for the load
// check and the call.
func ConstraintText(callee string, tp types.TypeParam, got Type) string {
	name := got.String()
	if got.Kind == TypeVar {
		name = fmt.Sprintf("type parameter %q, which lacks that constraint", got.StructName)
	}
	return fmt.Sprintf("type parameter %q of %q is `%s` (%s), got %s", tp.Name, callee, tp.Constraint, tp.Constraint.Kinds(), name)
}

// common returns the type every element has, nil when they differ or one is
// not known.
func common(ts []Type) *Type {
	if len(ts) == 0 || ts[0].Kind == TypeInvalid {
		return nil
	}
	for _, t := range ts[1:] {
		if !t.Equal(ts[0]) {
			return nil
		}
	}
	return &ts[0]
}

func indexed(t Type) Type {
	switch {
	case t.Kind == TypeList && t.Element != nil:
		return *t.Element
	case t.Kind == TypeMap && t.ValType != nil:
		return *t.ValType
	case t.Kind == TypeBytes:
		return PrimitiveType(TypeInt)
	}
	return Type{}
}

// funcType is a function's declared type.
func funcType(m *MethodDef) Type {
	sig := &FuncSig{Result: m.ReturnType, Optional: m.FuncOptional(), Variadic: m.FuncVariadic()}
	for _, p := range m.Params {
		sig.Params = append(sig.Params, p.Type)
	}
	return Type{Kind: TypeFunc, Sig: sig}
}
