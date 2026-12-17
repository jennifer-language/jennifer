// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// shadowingParam is a named function's parameter that shares its name with a
// global of the same program (M32.25): the one exception to no-shadowing,
// deprecated in 0.31.0 and removed in 0.32.0.
type shadowingParam struct {
	Method *parser.MethodDef
	Index  int
}

// shadowingParams lists them. The globals are the program's top-level `def`s
// (variables and constants), `include`d files' among them, since an include
// shares the program's scope; an imported module is a program of its own.
func shadowingParams(prog *parser.Program) []shadowingParam {
	globals := map[string]bool{}
	for _, s := range prog.TopLevel {
		if d, ok := s.(*parser.DefineStmt); ok {
			globals[d.VarName] = true
		}
	}
	var out []shadowingParam
	for _, m := range prog.Methods {
		for i, p := range m.Params {
			if globals[p.Name] {
				out = append(out, shadowingParam{Method: m, Index: i})
			}
		}
	}
	return out
}

// reportShadowingParams is L301 for each of them.
func reportShadowingParams(c *checkCtx) {
	for _, sp := range shadowingParams(c.prog) {
		p := sp.Method.Params[sp.Index]
		c.reportAt("L301", p.File, p.Line, p.Col, fmt.Sprintf(
			"parameter `%s` of `%s` shares its name with a global, which is deprecated and removed in 0.32.0 (no shadowing, M32.25); rename the parameter (`jennifer fix` renames it to `%sArg`)",
			p.Name, sp.Method.Name, p.Name))
	}
}
