// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// checkNoEffect reports (L120) an expression statement that is only a name or
// a literal: `math.sqrt;` (a function value where a call was meant), `g;`,
// `$x;`, `42;`. Evaluating it can neither change anything nor throw. The
// parser accepts it, since the REPL and the debugger print a bare
// expression's value. An index or an operator is not reported: `$xs[5];`
// inside a `try` provokes a throw on purpose.
func checkNoEffect(c *checkCtx) {
	w := walker{stmt: func(st parser.Stmt) {
		es, ok := st.(*parser.ExprStmt)
		if !ok {
			return
		}
		switch x := es.Expr.(type) {
		case *parser.ConstRefExpr:
			c.report("L120", es, noEffectName(x.Name))
		case *parser.QualifiedConstRefExpr:
			c.report("L120", es, noEffectName(x.Prefix+"."+x.Name))
		case *parser.VarExpr, *parser.IntLit, *parser.FloatLit, *parser.StringLit,
			*parser.BoolLit, *parser.NullLit:
			c.report("L120", es, "statement has no effect")
		}
	}}
	w.program(c.prog)
}

func noEffectName(name string) string {
	return fmt.Sprintf("statement has no effect: `%s` only reads the name; a call needs `%s(...)`", name, name)
}
