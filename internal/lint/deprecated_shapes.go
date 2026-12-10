// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"jennifer-lang.dev/jennifer/internal/fix"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// fixCallRule returns the rule of the `jennifer fix` table (internal/fix)
// that matches a qualified call: a bundled module's function when the prefix
// names one (stems), else a library builtin or call shape. nil for any other
// call.
func fixCallRule(c *checkCtx, t *typer, stems map[string]string, qc *parser.QualifiedCallExpr) *fix.Rule {
	if c.cfg.Modules[qc.Prefix] != nil {
		if stem, ok := stems[qc.Prefix]; ok {
			return fix.CallRule("", stem, qc.Callee, len(qc.Args))
		}
		return nil
	}
	if lib, ok := t.libCall(qc.Prefix); ok {
		return fix.CallRule(lib, "", qc.Callee, len(qc.Args))
	}
	return nil
}

// deprecatedShape is L301's message for a library call shape the fix table
// marks deprecated and not yet removed (a positional cap or a trailing
// tuning argument, replaced by an options struct of an `xWith` form), told
// apart by the argument count alone; "" for any other call.
func deprecatedShape(lib string, qc *parser.QualifiedCallExpr) string {
	r := fix.CallRule(lib, "", qc.Callee, len(qc.Args))
	if r == nil || !r.Shape || r.Gone() {
		return ""
	}
	return r.Message(qc.Prefix)
}

// goneShape reports whether a library call has a call shape the fix table
// marks removed, which L109 (arity) and L110 (argument types) leave to L302.
func goneShape(lib string, qc *parser.QualifiedCallExpr) bool {
	r := fix.CallRule(lib, "", qc.Callee, len(qc.Args))
	return r != nil && r.Shape && r.Gone()
}
