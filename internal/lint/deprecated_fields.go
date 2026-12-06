// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// deprecatedField is a field of a bundled module's struct kept for one release
// under its old name.
type deprecatedField struct {
	stem, structName, field string
	instead, removed        string
}

// deprecatedFields lists the renamed fields L301 reports.
var deprecatedFields = []deprecatedField{
	{"http", "Options", "allowCrossOriginRedirect", "`allowInsecureCrossOriginRedirect`", "0.30.0"},
	{"websocket", "Options", "caCert", "`tlsOptions.caCert`", "0.30.0"},
	{"websocket", "Options", "skipVerify", "`tlsOptions.skipVerify`", "0.30.0"},
}

// reportDeprecatedField reports (L301) a deprecated field of a bundled
// module's struct, named in a literal (`http.Options{allowCrossOriginRedirect:
// true}`) or read / set through a value the typer knows has that struct type
// (`$o.allowCrossOriginRedirect = true`). stems maps an import prefix of a
// bundled module to its file stem, so a module of the user's own with the same
// name is left alone.
func reportDeprecatedField(c *checkCtx, t *typer, e parser.Expr, resolve func(string) *binding, stems map[string]string) {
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
			if d, ok := lookupDeprecatedField(stem, n.Name, f.Name); ok {
				c.reportAt("L301", f.File, f.Line, f.Col, deprecatedFieldMsg(n.NS, d))
			}
		}
	case *parser.FieldAccessExpr:
		st, ok := t.typeOf(n.Target, resolve)
		if !ok || st.Kind != parser.TypeStruct || st.StructNS == "" {
			return
		}
		stem, ok := stems[st.StructNS]
		if !ok {
			return
		}
		if d, ok := lookupDeprecatedField(stem, st.StructName, n.Field); ok {
			c.report("L301", n, deprecatedFieldMsg(st.StructNS, d))
		}
	}
}

func lookupDeprecatedField(stem, structName, field string) (deprecatedField, bool) {
	for _, d := range deprecatedFields {
		if d.stem == stem && d.structName == structName && d.field == field {
			return d, true
		}
	}
	return deprecatedField{}, false
}

func deprecatedFieldMsg(prefix string, d deprecatedField) string {
	return fmt.Sprintf("`%s.%s.%s` is deprecated and removed in %s; use %s", prefix, d.structName, d.field, d.removed, d.instead)
}
