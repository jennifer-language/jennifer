// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// An optional last parameter (M32.13): `func decode(text as string, opts? as
// DecodeOptions)`. A call may leave it out; the parameter is then the struct
// made without fields, its declared defaults else zero values, as
// `def o as DecodeOptions;` makes it.

// checkOptionalParams refuses, at load, an optional parameter whose type is not
// a struct: no scalars, lists, maps, enums or opaque library values, so an
// omitted argument always has one meaning, the struct made without fields. It
// runs after the declared types are stamped, so a module or library struct
// resolves.
func (i *Interpreter) checkOptionalParams(prog *parser.Program) error {
	named := make(map[string]*parser.MethodDef, len(prog.Methods))
	for _, m := range prog.Methods {
		named[m.Name] = m
	}
	for _, m := range append(append([]*parser.MethodDef(nil), prog.Methods...), funcLiterals(prog, named)...) {
		if !m.FuncOptional() {
			continue
		}
		p := m.Params[len(m.Params)-1]
		if !i.isStructType(p.Type) {
			return &runtime.RuntimeError{
				Msg:  fmt.Sprintf("optional parameter %q must be a struct type, got %s", p.Name, p.Type),
				File: p.File, Line: p.Line, Col: p.Col,
			}
		}
	}
	return nil
}

// isStructType reports whether t names a struct this interpreter can build: a
// user, module or library struct, not an enum or an opaque library type.
func (i *Interpreter) isStructType(t types.Type) bool {
	if t.Kind != types.TypeStruct {
		return false
	}
	if t.StructNS != "" && t.ModPath == "" && i.isObjectType(t.StructNS, t.StructName) {
		return false
	}
	if t.StructNS == "" && t.ModPath == "" {
		_, ok := i.structs[t.StructName]
		return ok || t.StructName == runtime.ErrorStructName
	}
	_, ok := i.lookupStructDef(t.StructNS, t.StructName, t.ModPath)
	return ok
}

// omittedArg is the value m's optional last parameter takes when the call
// leaves it out: its struct made without fields.
func (i *Interpreter) omittedArg(m *parser.MethodDef) (runtime.Value, error) {
	p := m.Params[len(m.Params)-1]
	v, err := i.zeroStructFor(p.Type.StructNS, p.Type.StructName, p.Type.ModPath, m)
	if err != nil {
		return runtime.Value{}, err
	}
	return stampDeclaredType(v, p.Type), nil
}

// withOmitted appends the omitted optional argument to args when the call
// left it out, for the paths that bind an argument slice.
func (i *Interpreter) withOmitted(m *parser.MethodDef, args []runtime.Value) ([]runtime.Value, error) {
	if len(args) != len(m.Params)-1 || !m.FuncOptional() {
		return args, nil
	}
	v, err := i.omittedArg(m)
	if err != nil {
		return nil, err
	}
	return append(args[:len(args):len(args)], v), nil
}
