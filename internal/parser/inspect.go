// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import "sort"

// Inspect visits n and every node below it in source order (pre-order): f is
// called on each node, and its children are visited when f returns true. A
// program's top-level statements and declarations are visited in the order
// they start. Nil children are skipped; a folded operator node is visited
// through its operands as written, not through its folded value.
func Inspect(n Node, f func(Node) bool) {
	if n == nil || isNilNode(n) || !f(n) {
		return
	}
	stmt := func(s Stmt) {
		if s != nil && !isNilNode(s) {
			Inspect(s, f)
		}
	}
	expr := func(e Expr) {
		if e != nil && !isNilNode(e) {
			Inspect(e, f)
		}
	}
	block := func(b *Block) {
		if b != nil {
			Inspect(b, f)
		}
	}
	switch n := n.(type) {
	case *Program:
		for _, d := range programDecls(n) {
			Inspect(d, f)
		}
	case *MethodDef:
		block(n.Body)
	case *Block:
		for _, s := range n.Stmts {
			stmt(s)
		}
	case *DefineStmt:
		expr(n.InitExpr)
	case *AssignStmt:
		expr(n.Value)
	case *IndexAssignStmt:
		if n.Target != nil {
			expr(n.Target)
		}
		expr(n.Value)
	case *AppendStmt:
		expr(n.Target)
		expr(n.Value)
	case *FieldAssignStmt:
		if n.Target != nil {
			expr(n.Target)
		}
		expr(n.Value)
	case *IfStmt:
		expr(n.Cond)
		block(n.Then)
		for i := range n.ElseIfs {
			expr(n.ElseIfs[i])
			if i < len(n.ElseIfBodies) {
				block(n.ElseIfBodies[i])
			}
		}
		block(n.Else)
	case *MatchStmt:
		expr(n.Subject)
		for i := range n.Arms {
			for _, v := range n.Arms[i].Values {
				expr(v)
			}
			block(n.Arms[i].Body)
		}
		block(n.Else)
	case *WhileStmt:
		expr(n.Cond)
		block(n.Body)
	case *ForStmt:
		stmt(n.Init)
		expr(n.Cond)
		stmt(n.Step)
		block(n.Body)
	case *ForEachStmt:
		expr(n.Coll)
		block(n.Body)
	case *ReturnStmt:
		expr(n.Value)
	case *RepeatStmt:
		block(n.Body)
		expr(n.Cond)
	case *ExitStmt:
		expr(n.Code)
	case *TryStmt:
		block(n.Body)
		block(n.CatchBody)
	case *ThrowStmt:
		expr(n.Value)
	case *DeferStmt:
		expr(n.Call)
	case *ExprStmt:
		expr(n.Expr)
	case *InterpStringExpr:
		for i := range n.Parts {
			expr(n.Parts[i].Expr)
		}
	case *ListLit:
		for _, e := range n.Elements {
			expr(e)
		}
	case *MapLit:
		for i := range n.Keys {
			expr(n.Keys[i])
			if i < len(n.Values) {
				expr(n.Values[i])
			}
		}
	case *IndexExpr:
		expr(n.Target)
		expr(n.Index)
	case *RangeExpr:
		expr(n.Lo)
		expr(n.Hi)
	case *SliceExpr:
		expr(n.Target)
		expr(n.Lo)
		expr(n.Hi)
	case *StructLit:
		for _, fl := range n.Fields {
			expr(fl.Expr)
		}
	case *FieldAccessExpr:
		expr(n.Target)
	case *CallExpr:
		for _, a := range n.Args {
			expr(a)
		}
	case *CallValueExpr:
		expr(n.Callee)
		for _, a := range n.Args {
			expr(a)
		}
	case *QualifiedCallExpr:
		for _, a := range n.Args {
			expr(a)
		}
	case *LenExpr:
		expr(n.Operand)
	case *SpawnExpr:
		for _, s := range n.Body {
			stmt(s)
		}
	case *FuncLit:
		Inspect(n.Method, f)
	case *UnaryExpr:
		expr(n.Operand)
	case *BinaryExpr:
		expr(n.Left)
		expr(n.Right)
	}
}

// isNilNode reports a typed nil behind a Node interface (an optional child
// such as a nil *IndexExpr target).
func isNilNode(n Node) bool {
	switch v := n.(type) {
	case *Block:
		return v == nil
	case *IndexExpr:
		return v == nil
	case *FieldAccessExpr:
		return v == nil
	case *DefineStmt:
		return v == nil
	case *AssignStmt:
		return v == nil
	case *MethodDef:
		return v == nil
	}
	return false
}

// programDecls returns a program's declarations and top-level statements
// sorted by where they start.
func programDecls(p *Program) []Node {
	var out []Node
	for _, s := range p.Imports {
		out = append(out, s)
	}
	for _, s := range p.ModuleImports {
		out = append(out, s)
	}
	for _, s := range p.Structs {
		out = append(out, s)
	}
	for _, s := range p.Enums {
		out = append(out, s)
	}
	for _, m := range p.Methods {
		out = append(out, m)
	}
	for _, s := range p.TopLevel {
		out = append(out, s)
	}
	files := map[string]int{}
	for _, n := range out {
		if _, ok := files[n.Filename()]; !ok {
			files[n.Filename()] = len(files)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if fa, fb := files[a.Filename()], files[b.Filename()]; fa != fb {
			return fa < fb
		}
		al, ac := a.Start()
		bl, bc := b.Start()
		return al < bl || (al == bl && ac < bc)
	})
	return out
}
