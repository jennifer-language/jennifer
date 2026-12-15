// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"
	"sort"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// checkUnknownType reports (L121) a bare type name in a declaration that
// names no struct or enum of the unit: the file, what it `include`s, and for a
// file that is only included, the types of the file including it
// (Config.UnitTypes). A qualified name (`fastq.Read`) is L114's. When exactly
// one imported module exports the name, the message names the qualified form,
// since that is the usual cause: a module's struct written without its alias.
func checkUnknownType(c *checkCtx) {
	known := map[string]bool{"Error": true} // the built-in struct, bare everywhere
	for _, sd := range c.prog.Structs {
		if sd != nil {
			known[sd.Name] = true
		}
	}
	for _, ed := range c.prog.Enums {
		if ed != nil {
			known[ed.Name] = true
		}
	}
	for _, n := range c.cfg.UnitTypes {
		known[n] = true
	}

	var declType func(ty *types.Type, file string, line, col int)
	declType = func(ty *types.Type, file string, line, col int) {
		if ty == nil {
			return
		}
		if ty.Kind == types.TypeStruct && ty.StructNS == "" && ty.StructName != "" && !known[ty.StructName] {
			c.reportAt("L121", file, line, col, unknownTypeMessage(c, ty.StructName, known))
		}
		declType(ty.Element, file, line, col)
		declType(ty.KeyType, file, line, col)
		declType(ty.ValType, file, line, col)
		if ty.Sig != nil {
			for k := range ty.Sig.Params {
				declType(&ty.Sig.Params[k], file, line, col)
			}
			declType(ty.Sig.Result, file, line, col)
		}
	}

	w := walker{
		stmt: func(s parser.Stmt) {
			if d, ok := s.(*parser.DefineStmt); ok {
				line, col := d.Pos()
				declType(&d.VarType, d.Filename(), line, col)
			}
		},
	}
	w.program(c.prog)
	for _, m := range c.prog.Methods {
		if m == nil {
			continue
		}
		for k := range m.Params {
			p := &m.Params[k]
			declType(&p.Type, p.File, p.Line, p.Col)
		}
		line, col := m.Pos()
		declType(m.ReturnType, m.Filename(), line, col)
	}
	for _, sd := range c.prog.Structs {
		if sd == nil {
			continue
		}
		for k := range sd.Fields {
			f := &sd.Fields[k]
			declType(&f.Type, f.File, f.Line, f.Col)
		}
	}
	for _, ed := range c.prog.Enums {
		if ed == nil {
			continue
		}
		for _, v := range ed.Variants {
			for k := range v.Fields {
				f := &v.Fields[k]
				declType(&f.Type, f.File, f.Line, f.Col)
			}
		}
	}
}

// unknownTypeMessage words an L121 finding: the qualified form when exactly one
// imported module exports the name, else the nearest type of the unit.
func unknownTypeMessage(c *checkCtx, name string, known map[string]bool) string {
	msg := fmt.Sprintf("unknown type `%s`: no struct or enum of that name in this file or what it includes", name)
	var hits []string
	seen := map[*parser.Program]bool{}
	prefixes := make([]string, 0, len(c.cfg.Modules))
	for p := range c.cfg.Modules {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	for _, p := range prefixes {
		mod := c.cfg.Modules[p]
		if mod == nil || seen[mod] {
			continue
		}
		seen[mod] = true
		if exportedStruct(mod, name) != nil || exportedEnum(mod, name) != nil {
			hits = append(hits, p)
		}
	}
	if len(hits) == 1 {
		return msg + fmt.Sprintf(" - did you mean `%s.%s`?", hits[0], name)
	}
	if len(hits) > 1 {
		return msg
	}
	// A capitalised name is meant as a struct or enum; a lower-case one is
	// more likely a misspelt primitive (`strng`).
	var candidates []string
	if name != "" && name[0] >= 'a' && name[0] <= 'z' {
		candidates = append(candidates, "int", "float", "string", "bool", "bytes", "null")
	}
	for n := range known {
		candidates = append(candidates, n)
	}
	sort.Strings(candidates)
	if s := closestName(name, candidates); s != "" {
		msg += fmt.Sprintf(" - did you mean `%s`?", s)
	}
	return msg
}
