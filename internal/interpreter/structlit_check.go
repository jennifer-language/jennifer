// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// checkStructLits validates the field set of every struct and enum-variant
// literal collected by resolveQualifiedRefs, before any statement runs. A
// literal names its type statically and must name each declared field exactly
// once, so an unknown or missing field is knowable from the source alone; this
// reports it at load, with the same positioned message evalStructLit /
// evalEnumLit would raise when the literal ran. A literal whose type does not
// resolve here (an unknown struct, a bad alias, a private module struct) is left
// to the runtime path, which owns those messages.
func (i *Interpreter) checkStructLits() error {
	lits := i.structLits
	i.structLits = nil
	for _, ex := range lits {
		if err := i.checkStructLit(ex); err != nil {
			return err
		}
	}
	return nil
}

func (i *Interpreter) checkStructLit(ex *parser.StructLit) error {
	if ex.Enum != "" || (ex.NS != "" && i.enums[ex.NS] != nil && !i.isNamespaceOrAlias(ex.NS)) {
		return i.checkEnumLit(ex)
	}
	var def *parser.StructDef
	library := false // a library or bundled-module struct: any field may be left out, taking its zero
	if mod, ok := i.moduleAliases[ex.NS]; ok {
		d, exists := mod.interp.structs[ex.Name]
		if !exists || !mod.exports[ex.Name] {
			return nil
		}
		def = d
		library = mod.bundled
	} else if ex.NS != "" {
		canonical, err := i.resolveNamespacePrefix(ex.NS)
		if err != nil {
			return nil
		}
		def = i.NSStructs[nsKey{NS: canonical, Name: ex.Name}]
		library = true
	} else {
		def = i.structs[ex.Name]
	}
	if def == nil {
		return nil
	}
	return litFieldsError(ex, def.Fields,
		func(name string) string { return fmt.Sprintf("unknown field %q in struct %q", name, ex.Name) },
		func(f parser.StructField) string {
			if _, optional := errorLocationZero(ex, f.Name); optional || library || f.Default != nil {
				return ""
			}
			return fmt.Sprintf("missing field %q in struct %q literal (it has no default)", f.Name, ex.Name)
		})
}

func (i *Interpreter) checkEnumLit(ex *parser.StructLit) error {
	var def *parser.EnumDef
	if ex.Enum != "" {
		mod, ok := i.moduleAliases[ex.NS]
		if !ok || !mod.exports[ex.Enum] {
			return nil
		}
		def = mod.interp.enums[ex.Enum]
	} else {
		def = i.enums[ex.NS]
	}
	if def == nil {
		return nil
	}
	var vdef *parser.EnumVariant
	for k := range def.Variants {
		if def.Variants[k].Name == ex.Name {
			vdef = &def.Variants[k]
			break
		}
	}
	file, line, col := posFor(ex)
	switch {
	case vdef == nil:
		return &runtime.RuntimeError{Msg: fmt.Sprintf("enum %s has no variant %q", def.Name, ex.Name), File: file, Line: line, Col: col}
	case ex.Bare && len(vdef.Fields) > 0:
		return &runtime.RuntimeError{Msg: fmt.Sprintf("variant %s.%s carries a payload; construct it as %s.%s{ ... }", def.Name, ex.Name, def.Name, ex.Name), File: file, Line: line, Col: col}
	case ex.Bare:
		return nil
	case len(vdef.Fields) == 0:
		return &runtime.RuntimeError{Msg: fmt.Sprintf("variant %s.%s has no payload; write it as %s.%s, without braces", def.Name, ex.Name, def.Name, ex.Name), File: file, Line: line, Col: col}
	}
	return litFieldsError(ex, vdef.Fields,
		func(name string) string {
			return fmt.Sprintf("unknown field %q in variant %s.%s", name, def.Name, ex.Name)
		},
		func(f parser.StructField) string {
			if f.Default != nil {
				return ""
			}
			return fmt.Sprintf("missing field %q in variant %s.%s literal (it has no default)", f.Name, def.Name, ex.Name)
		})
}

// litFieldsError compares a literal's named fields with the declared ones: an
// unknown field is reported at that field, a missing one at the literal (unless
// missing returns "", marking a field the literal may leave out).
// Unknown fields are reported first, as the evaluators do.
func litFieldsError(ex *parser.StructLit, declared []parser.StructField, unknown func(string) string, missing func(parser.StructField) string) error {
	known := make(map[string]bool, len(declared))
	for _, f := range declared {
		known[f.Name] = true
	}
	provided := make(map[string]bool, len(ex.Fields))
	for _, f := range ex.Fields {
		if !known[f.Name] {
			return &runtime.RuntimeError{Msg: unknown(f.Name), File: f.File, Line: f.Line, Col: f.Col}
		}
		provided[f.Name] = true
	}
	for _, f := range declared {
		if !provided[f.Name] {
			msg := missing(f)
			if msg == "" {
				continue // a field the literal may leave out
			}
			file, line, col := posFor(ex)
			return &runtime.RuntimeError{Msg: msg, File: file, Line: line, Col: col}
		}
	}
	return nil
}
