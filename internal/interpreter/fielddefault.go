// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// Struct field defaults (M32.12): `name as T init EXPR` on a struct or enum
// variant field. A value made without the field - a literal that leaves it out,
// `def x as T;`, an omitted options argument - takes the default, else the
// type's zero value.

// checkFieldDefaults refuses, at load, a field default that is not a constant:
// a literal, a `def const` or a field of one, an enum variant, or a list, map or
// struct literal of those. No calls and no variables, so a default is fixed before the program
// runs and is the same wherever the value is built.
func (i *Interpreter) checkFieldDefaults(prog *parser.Program) error {
	check := func(owner string, fields []parser.StructField) error {
		for _, f := range fields {
			if f.Default == nil || constantDefault(f.Default) {
				continue
			}
			return &runtime.RuntimeError{
				Msg: fmt.Sprintf("default of field %q in %s must be a constant: a literal, a `def const` or a field of one, "+
					"an enum variant, or a list, map or struct literal of those", f.Name, owner),
				File: f.File, Line: f.Line, Col: f.Col,
			}
		}
		return nil
	}
	for _, s := range prog.Structs {
		if err := check(fmt.Sprintf("struct %q", s.Name), s.Fields); err != nil {
			return err
		}
	}
	for _, e := range prog.Enums {
		for _, v := range e.Variants {
			if err := check(fmt.Sprintf("variant %s.%s", e.Name, v.Name), v.Fields); err != nil {
				return err
			}
		}
	}
	return i.checkDefaultCycles(prog)
}

// checkDefaultCycles refuses, at load, the first field default that builds
// itself without end (parser.DefaultCycles, which lint reports as L122): a
// default holding a literal that leaves out a field whose own default leads
// back, as in `next as list of A init [A{n: 1}]` on struct A.
func (i *Interpreter) checkDefaultCycles(prog *parser.Program) error {
	cycles := parser.DefaultCycles(prog, i.structs, i.enums, i.localTypeRef)
	if len(cycles) == 0 {
		return nil
	}
	c := cycles[0]
	return &runtime.RuntimeError{Msg: c.Message(), File: c.Field.File, Line: c.Field.Line, Col: c.Field.Col}
}

// constantDefault reports whether a default expression is one of the constant
// forms: a literal (or one the parser folded to a literal), a `def const` or a
// module constant or a field of one (also the shape of a variant of an enum
// named in capitals, `RGB.Red`), the negation of a number, or a list, map, struct or enum
// variant literal whose parts are constant.
func constantDefault(e parser.Expr) bool {
	switch ex := e.(type) {
	case *parser.IntLit, *parser.FloatLit, *parser.StringLit, *parser.BoolLit, *parser.NullLit,
		*parser.PreEval, *parser.ConstRefExpr, *parser.QualifiedConstRefExpr:
		return true
	case *parser.UnaryExpr:
		return ex.Op == parser.OpNeg && constantDefault(ex.Operand)
	case *parser.FieldAccessExpr:
		return constantDefault(ex.Target)
	case *parser.ListLit:
		for _, el := range ex.Elements {
			if !constantDefault(el) {
				return false
			}
		}
		return true
	case *parser.MapLit:
		for k := range ex.Keys {
			if !constantDefault(ex.Keys[k]) || !constantDefault(ex.Values[k]) {
				return false
			}
		}
		return true
	case *parser.StructLit:
		for _, f := range ex.Fields {
			if !constantDefault(f.Expr) {
				return false
			}
		}
		return true
	}
	return false
}

// fieldDefault returns the declared default of field decl, ok=false when it has
// none. It is evaluated once, in a frame below this interpreter's global scope
// (the one of the module that declares the struct, so a `def const` it names is
// that module's), checked against the field's type and memoised on the field;
// each call hands out a copy, so a value built from it never shares storage
// with another. The frame has a call chain of its own: a task that builds the
// value first must not count on the global frame's chain, which the main
// goroutine is using.
func (i *Interpreter) fieldDefault(decl parser.StructField) (runtime.Value, bool, error) {
	if decl.Default == nil {
		return runtime.Value{}, false, nil
	}
	if v, ok := decl.DefaultMemo.Load().(runtime.Value); ok {
		return v.Copy(), true, nil
	}
	env := NewEnvironment(i.global)
	env.depth = newDepthCounter()
	env.chainBytes = new(int64)
	v, err := i.evalExpr(decl.Default, env)
	if err != nil {
		return runtime.Value{}, true, err
	}
	v = nullToFunc(v, decl.Type)
	if !v.MatchesDeclared(decl.Type) {
		return runtime.Value{}, true, &runtime.RuntimeError{
			Msg:  fmt.Sprintf("default of field %q expects %s, got %s", decl.Name, decl.Type, runtime.TypeLabel(v)),
			File: decl.File, Line: decl.Line, Col: decl.Col,
		}
	}
	v = stampDeclaredType(v, decl.Type)
	decl.DefaultMemo.Store(v)
	return v.Copy(), true, nil
}

// typeOwner is the interpreter that declares a type of module identity modPath:
// this one for its own types, the entry program's (modPath "") and a library's,
// else the loaded module's, so a field default is evaluated where its names mean
// what its author wrote.
func (i *Interpreter) typeOwner(modPath string) *Interpreter {
	if modPath == "" || i.ownModPath(modPath) {
		return i
	}
	if mod := i.moduleByPath(modPath); mod != nil {
		return mod.interp
	}
	return i
}

// libraryDefault parses the default a Go library declares for a field of its
// struct. The source is the library's own, so a default that does not parse or
// is not a constant is a programming error in the library and panics at
// registration, where every test that installs the library sees it.
func libraryDefault(lib, name string, f types.Field) parser.Expr {
	prog, err := parser.Parse("def const D as " + f.Type.String() + " init " + f.Default + ";")
	if err == nil && len(prog.TopLevel) == 1 {
		if d, ok := prog.TopLevel[0].(*parser.DefineStmt); ok && constantDefault(d.InitExpr) {
			return d.InitExpr
		}
	}
	panic(fmt.Sprintf("%s.%s: default %q of field %q is not a constant (%v)", lib, name, f.Default, f.Name, err))
}
