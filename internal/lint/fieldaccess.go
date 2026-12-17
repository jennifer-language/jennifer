// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/fix"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// checkFieldAccess reports `$v.field` where the static type of `$v` is a
// struct whose fields lint knows (same-file, an imported module's exported
// one, a library struct, `Error`) and none is called `field`: `run` throws
// "has no field" there. A value of unknown type, an enum or an opaque library
// value is left alone, and so is a field the fix table renames or removes,
// which L301 / L302 report with its replacement.
func checkFieldAccess(c *checkCtx) {
	stems := bundledStems(c)
	typedWalk(c, nil, func(t *typer, e parser.Expr, resolve func(string) *binding) {
		fa, ok := e.(*parser.FieldAccessExpr)
		if !ok {
			return
		}
		st, ok := t.typeOf(fa.Target, resolve)
		if !ok {
			return
		}
		fields, _ := t.fieldsOf(st)
		if fields == nil {
			return
		}
		for _, f := range fields {
			if f.Name == fa.Field {
				return
			}
		}
		if stem, ok := stems[st.StructNS]; ok && st.StructNS != "" && fix.FieldRule(stem, st.StructName, fa.Field) != nil {
			return
		}
		t.c.report("L123", fa, fmt.Sprintf("%s has no field `%s`", typeText(st), fa.Field))
	})
}
