// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"
	"strings"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// insecureOptOut reports whether a field is one of the options that turn a
// security check off: `allowInsecure...` (sql's allowInsecure, smtp's
// allowInsecureAuth, dotenv's allowInsecureFiles, ...) or TLS's skipVerify
// (conventions.md: an option that weakens security says so by its name).
func insecureOptOut(field string) bool {
	return strings.HasPrefix(field, "allowInsecure") || field == "skipVerify"
}

// checkInsecureOptOut (L124) names each place a program sets such an option
// to a literal `true`, in a struct literal or by assignment, so a review sees
// every security check the program turns off. A computed value (a flag from
// the command line) is not reported: the program decides at run time.
func checkInsecureOptOut(c *checkCtx) {
	msg := func(field string) string {
		return fmt.Sprintf("`%s: true` turns a security check off; keep it to development or tests, or record why with `# lint-disable: L124`", field)
	}
	parser.Inspect(c.prog, func(n parser.Node) bool {
		switch n := n.(type) {
		case *parser.StructLit:
			for _, f := range n.Fields {
				if insecureOptOut(f.Name) && isTrueLit(f.Expr) {
					c.reportAt("L124", f.File, f.Line, f.Col, msg(f.Name))
				}
			}
		case *parser.FieldAssignStmt:
			if n.Target != nil && insecureOptOut(n.Target.Field) && isTrueLit(n.Value) {
				c.report("L124", n, msg(n.Target.Field))
			}
		}
		return true
	})
}

func isTrueLit(e parser.Expr) bool {
	b, ok := e.(*parser.BoolLit)
	return ok && b.Value
}
