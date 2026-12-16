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
// a literal, a `def const`, an enum variant, or a list, map or struct literal of
// those. No calls and no variables, so a default is fixed before the program
// runs and is the same wherever the value is built.
func (i *Interpreter) checkFieldDefaults(prog *parser.Program) error {
	check := func(owner string, fields []parser.StructField) error {
		for _, f := range fields {
			if f.Default == nil || constantDefault(f.Default) {
				continue
			}
			return &runtime.RuntimeError{
				Msg: fmt.Sprintf("default of field %q in %s must be a constant: a literal, a `def const`, "+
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

// checkDefaultCycles refuses, at load, field defaults that build each other
// without end: a default holding a literal that leaves out a field whose own
// default leads back, as in `next as list of A init [A{n: 1}]` on struct A.
// Evaluating one would recurse until the Go stack overflows. A field left out
// of a literal takes its default, or, with none, its type's zero value, which
// builds a local struct with every field left out and an enum's first variant.
// Types of other modules and libraries are not followed: their defaults cannot
// name this program's types.
func (i *Interpreter) checkDefaultCycles(prog *parser.Program) error {
	type node struct {
		owner string // struct "S" or enum variant "E.V"
		field string
	}
	const white, gray, black = 0, 1, 2
	color := map[node]int{}
	// omitted calls f for each field a value built with only the named fields
	// given leaves to its default or zero value.
	var visit func(n node, def parser.StructField, root node, rootDef parser.StructField) error
	var built func(fields []parser.StructField, owner string, given map[string]bool, root node, rootDef parser.StructField, seen map[string]bool) error
	builtType := func(t types.Type, root node, rootDef parser.StructField, seen map[string]bool) error {
		if t.Kind != types.TypeStruct || !i.localTypeRef(t) {
			return nil
		}
		if sd, ok := i.structs[t.StructName]; ok {
			return built(sd.Fields, sd.Name, nil, root, rootDef, seen)
		}
		if ed, ok := i.enums[t.StructName]; ok && len(ed.Variants) > 0 {
			return built(ed.Variants[0].Fields, ed.Name+"."+ed.Variants[0].Name, nil, root, rootDef, seen)
		}
		return nil
	}
	built = func(fields []parser.StructField, owner string, given map[string]bool, root node, rootDef parser.StructField, seen map[string]bool) error {
		if given == nil {
			// A zero value: guard against a by-value type cycle, which
			// checkStructCycles reports on its own.
			if seen[owner] {
				return nil
			}
			seen[owner] = true
		}
		for _, f := range fields {
			if given[f.Name] {
				continue
			}
			if f.Default != nil {
				if err := visit(node{owner, f.Name}, f, root, rootDef); err != nil {
					return err
				}
				continue
			}
			if err := builtType(f.Type, root, rootDef, seen); err != nil {
				return err
			}
		}
		return nil
	}
	// literals walks a default for the struct and enum variant literals it
	// holds and follows each one's left-out fields.
	var literals func(e parser.Expr, root node, rootDef parser.StructField) error
	literals = func(e parser.Expr, root node, rootDef parser.StructField) error {
		var err error
		parser.Inspect(e, func(n parser.Node) bool {
			if err != nil {
				return false
			}
			lit, ok := n.(*parser.StructLit)
			if !ok || lit.Enum != "" {
				return true
			}
			given := map[string]bool{}
			for _, f := range lit.Fields {
				given[f.Name] = true
			}
			if lit.NS == "" {
				if sd, ok := i.structs[lit.Name]; ok {
					err = built(sd.Fields, sd.Name, given, root, rootDef, map[string]bool{})
				}
			} else if ed, ok := i.enums[lit.NS]; ok {
				for _, v := range ed.Variants {
					if v.Name == lit.Name {
						err = built(v.Fields, ed.Name+"."+v.Name, given, root, rootDef, map[string]bool{})
					}
				}
			}
			return true
		})
		return err
	}
	visit = func(n node, def parser.StructField, root node, rootDef parser.StructField) error {
		switch color[n] {
		case gray:
			return &runtime.RuntimeError{
				Msg: fmt.Sprintf("default of field %q in %s builds itself without end: a literal in it leaves out "+
					"field %q of %s, whose default leads back; give that field in the literal", rootDef.Name, root.owner, n.field, n.owner),
				File: rootDef.File, Line: rootDef.Line, Col: rootDef.Col,
			}
		case black:
			return nil
		}
		color[n] = gray
		if err := literals(def.Default, root, rootDef); err != nil {
			return err
		}
		color[n] = black
		return nil
	}
	start := func(owner string, fields []parser.StructField) error {
		for _, f := range fields {
			if f.Default == nil {
				continue
			}
			n := node{owner, f.Name}
			if err := visit(n, f, n, f); err != nil {
				return err
			}
		}
		return nil
	}
	for _, s := range prog.Structs {
		if err := start(s.Name, s.Fields); err != nil {
			return err
		}
	}
	for _, e := range prog.Enums {
		for _, v := range e.Variants {
			if err := start(e.Name+"."+v.Name, v.Fields); err != nil {
				return err
			}
		}
	}
	return nil
}

// constantDefault reports whether a default expression is one of the constant
// forms: a literal (or one the parser folded to a literal), a `def const` or a
// module constant, the negation of a number, or a list, map, struct or enum
// variant literal whose parts are constant.
func constantDefault(e parser.Expr) bool {
	switch ex := e.(type) {
	case *parser.IntLit, *parser.FloatLit, *parser.StringLit, *parser.BoolLit, *parser.NullLit,
		*parser.PreEval, *parser.ConstRefExpr, *parser.QualifiedConstRefExpr:
		return true
	case *parser.UnaryExpr:
		return ex.Op == parser.OpNeg && constantDefault(ex.Operand)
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
