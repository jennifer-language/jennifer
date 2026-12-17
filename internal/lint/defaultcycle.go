// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import "jennifer-lang.dev/jennifer/internal/parser"

// checkDefaultCycle reports (L122) each struct or enum variant field whose
// default builds itself without end, at the field. It is the interpreter's
// load check (parser.DefaultCycles, the same walk and message), which refuses
// the program; a qualified type is another module's, and not followed.
func checkDefaultCycle(c *checkCtx) {
	local := func(t parser.Type) bool { return t.StructNS == "" && t.ModPath == "" }
	for _, cy := range parser.DefaultCycles(c.prog, nil, nil, local) {
		c.reportAt("L122", cy.Field.File, cy.Field.Line, cy.Field.Col, cy.Message())
	}
}
