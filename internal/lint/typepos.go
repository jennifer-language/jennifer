// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// eachDeclType calls fn on every type written in prog and on every type
// inside one (a list's element, a map's key and value, a func type's
// parameters and result), with the position of the declaration that writes
// it: a `def`, a function's or func literal's parameter and result, a struct
// or enum-variant field, and a call's type argument.
func eachDeclType(prog *parser.Program, fn func(ty types.Type, file string, line, col int)) {
	var visit func(ty *types.Type, file string, line, col int)
	visit = func(ty *types.Type, file string, line, col int) {
		if ty == nil {
			return
		}
		fn(*ty, file, line, col)
		visit(ty.Element, file, line, col)
		visit(ty.KeyType, file, line, col)
		visit(ty.ValType, file, line, col)
		if ty.Sig != nil {
			for k := range ty.Sig.Params {
				visit(&ty.Sig.Params[k], file, line, col)
			}
			visit(ty.Sig.Result, file, line, col)
		}
	}
	method := func(m *parser.MethodDef) {
		if m == nil {
			return
		}
		for k := range m.Params {
			p := &m.Params[k]
			visit(&p.Type, p.File, p.Line, p.Col)
		}
		line, col := m.Pos()
		visit(m.ReturnType, m.Filename(), line, col)
	}
	fields := func(fs []parser.StructField) {
		for k := range fs {
			f := &fs[k]
			visit(&f.Type, f.File, f.Line, f.Col)
		}
	}
	walker{
		stmt: func(s parser.Stmt) {
			if d, ok := s.(*parser.DefineStmt); ok {
				line, col := d.Pos()
				visit(&d.VarType, d.Filename(), line, col)
			}
		},
		expr: func(e parser.Expr) {
			line, col := e.Pos()
			switch x := e.(type) {
			case *parser.FuncLit:
				method(x.Method)
			case *parser.CallExpr:
				for k := range x.TypeArgs {
					visit(&x.TypeArgs[k], x.Filename(), line, col)
				}
			case *parser.QualifiedCallExpr:
				for k := range x.TypeArgs {
					visit(&x.TypeArgs[k], x.Filename(), line, col)
				}
			}
		},
	}.program(prog)
	for _, m := range prog.Methods {
		method(m)
	}
	for _, sd := range prog.Structs {
		if sd != nil {
			fields(sd.Fields)
		}
	}
	for _, ed := range prog.Enums {
		if ed == nil {
			continue
		}
		for _, v := range ed.Variants {
			fields(v.Fields)
		}
	}
}
