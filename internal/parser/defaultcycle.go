// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import "fmt"

// DefaultCycle is a struct or enum variant field whose default builds itself
// without end: a literal in it leaves out field LeftOut of LeftOutOwner, whose
// default leads back. Evaluating it would recurse until the Go stack overflows.
// The interpreter refuses the first at load; lint reports each.
type DefaultCycle struct {
	Field        StructField // the field whose default never ends (its position)
	Owner        string      // struct "S" or enum variant "E.V"
	LeftOut      string
	LeftOutOwner string
}

// Message is the diagnostic text, the same for `run` and `lint`.
func (c DefaultCycle) Message() string {
	return fmt.Sprintf("default of field %q in %s builds itself without end: a literal in it leaves out "+
		"field %q of %s, whose default leads back; give that field in the literal",
		c.Field.Name, c.Owner, c.LeftOut, c.LeftOutOwner)
}

// DefaultCycles returns, in declaration order (structs, then enum variants),
// every field of prog whose default builds itself without end. A field left
// out of a literal takes its default, or, with none, its type's zero value,
// which builds a local struct with every field left out and an enum's first
// variant. local reports whether a struct type is one of prog's own; types of
// other modules and libraries are not followed, as their defaults cannot name
// this program's types. structs and enums look the types up by name (the
// interpreter's, which in the REPL hold earlier inputs' too); nil takes prog's.
func DefaultCycles(prog *Program, structs map[string]*StructDef, enums map[string]*EnumDef, local func(Type) bool) []DefaultCycle {
	if structs == nil {
		structs = map[string]*StructDef{}
		for _, s := range prog.Structs {
			structs[s.Name] = s
		}
	}
	if enums == nil {
		enums = map[string]*EnumDef{}
		for _, e := range prog.Enums {
			enums[e.Name] = e
		}
	}
	type node struct {
		owner string // struct "S" or enum variant "E.V"
		field string
	}
	const white, gray, black = 0, 1, 2
	var color map[node]int
	var visit func(n node, def StructField) *node
	var built func(fields []StructField, owner string, given map[string]bool, seen map[string]bool) *node
	builtType := func(t Type, seen map[string]bool) *node {
		if t.Kind != TypeStruct || !local(t) {
			return nil
		}
		if sd, ok := structs[t.StructName]; ok {
			return built(sd.Fields, sd.Name, nil, seen)
		}
		if ed, ok := enums[t.StructName]; ok && len(ed.Variants) > 0 {
			return built(ed.Variants[0].Fields, ed.Name+"."+ed.Variants[0].Name, nil, seen)
		}
		return nil
	}
	// built follows each field a value built with only the given fields
	// leaves to its default or zero value.
	built = func(fields []StructField, owner string, given map[string]bool, seen map[string]bool) *node {
		if given == nil {
			// A zero value: guard against a by-value type cycle, which the
			// struct cycle check reports on its own.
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
				if back := visit(node{owner, f.Name}, f); back != nil {
					return back
				}
				continue
			}
			if back := builtType(f.Type, seen); back != nil {
				return back
			}
		}
		return nil
	}
	// literals walks a default for the struct and enum variant literals it
	// holds and follows each one's left-out fields.
	literals := func(e Expr) *node {
		var back *node
		Inspect(e, func(n Node) bool {
			if back != nil {
				return false
			}
			lit, ok := n.(*StructLit)
			if !ok || lit.Enum != "" {
				return true
			}
			given := map[string]bool{}
			for _, f := range lit.Fields {
				given[f.Name] = true
			}
			if lit.NS == "" {
				if sd, ok := structs[lit.Name]; ok {
					back = built(sd.Fields, sd.Name, given, map[string]bool{})
				}
			} else if ed, ok := enums[lit.NS]; ok {
				for _, v := range ed.Variants {
					if v.Name == lit.Name {
						back = built(v.Fields, ed.Name+"."+v.Name, given, map[string]bool{})
					}
				}
			}
			return true
		})
		return back
	}
	visit = func(n node, def StructField) *node {
		switch color[n] {
		case gray:
			return &n
		case black:
			return nil
		}
		color[n] = gray
		if back := literals(def.Default); back != nil {
			return back
		}
		color[n] = black
		return nil
	}
	var out []DefaultCycle
	start := func(owner string, fields []StructField) {
		for _, f := range fields {
			if f.Default == nil {
				continue
			}
			color = map[node]int{}
			if back := visit(node{owner, f.Name}, f); back != nil {
				out = append(out, DefaultCycle{Field: f, Owner: owner, LeftOut: back.field, LeftOutOwner: back.owner})
			}
		}
	}
	for _, s := range prog.Structs {
		start(s.Name, s.Fields)
	}
	for _, e := range prog.Enums {
		for _, v := range e.Variants {
			start(e.Name+"."+v.Name, v.Fields)
		}
	}
	return out
}
