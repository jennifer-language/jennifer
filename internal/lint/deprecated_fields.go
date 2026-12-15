// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"jennifer-lang.dev/jennifer/internal/fix"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// reportFixField reports a field of a bundled module's struct that the fix
// table names, in a literal (`http.Options{allowCrossOriginRedirect: true}`)
// or read / set through a value the typer knows has that struct type
// (`$o.allowCrossOriginRedirect = true`): with gone unset a deprecated field
// (L301), with it set a removed one (L302). stems maps an import prefix of a
// bundled module to its file stem, so a module of the user's own with the
// same name is left alone.
func reportFixField(c *checkCtx, t *typer, e parser.Expr, resolve func(string) *binding, stems map[string]string, gone bool) {
	id, note := "L301", ""
	if gone {
		// As for a removed call: the rule table's rewrite applies.
		id, note = "L302", " (`jennifer fix` rewrites it)"
	}
	switch n := e.(type) {
	case *parser.StructLit:
		if n.NS == "" || n.Enum != "" {
			return
		}
		stem, ok := stems[n.NS]
		if !ok {
			return
		}
		for _, f := range n.Fields {
			if r := fix.FieldRule(stem, n.Name, f.Name); r != nil && r.Gone() == gone {
				c.reportAt(id, f.File, f.Line, f.Col, r.Message(n.NS)+note)
			}
		}
	case *parser.FieldAccessExpr:
		st, ok := t.typeOf(n.Target, resolve)
		if !ok || st.Kind != types.TypeStruct || st.StructNS == "" {
			return
		}
		stem, ok := stems[st.StructNS]
		if !ok {
			return
		}
		if r := fix.FieldRule(stem, st.StructName, n.Field); r != nil && r.Gone() == gone {
			c.report(id, n, r.Message(st.StructNS)+note)
		}
	}
}

// goneFields are the fields of a bundled module's struct the fix table marks
// removed, which L113 leaves to L302.
func goneFields(stem, structName string) []parser.StructField {
	var out []parser.StructField
	for _, r := range fix.Rules {
		if r.Field != "" && r.Module == stem && r.Name == structName && r.Gone() {
			out = append(out, parser.StructField{Name: r.Field})
		}
	}
	return out
}
