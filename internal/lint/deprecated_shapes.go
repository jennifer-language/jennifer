// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"jennifer-lang.dev/jennifer/internal/fix"
	"jennifer-lang.dev/jennifer/internal/libsig"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// fixCallRule returns the rule of the `jennifer fix` table (internal/fix)
// that matches a qualified call: a bundled module's function when the prefix
// names one (stems), else a library builtin or call shape (libCallRule). nil
// for any other call.
func fixCallRule(c *checkCtx, t *typer, stems map[string]string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) *fix.Rule {
	if c.cfg.Modules[qc.Prefix] != nil {
		if stem, ok := stems[qc.Prefix]; ok {
			return fix.CallRule("", stem, qc.Callee, len(qc.Args))
		}
		return nil
	}
	if lib, ok := t.libCall(qc.Prefix); ok {
		return libCallRule(t, lib, qc, resolve)
	}
	return nil
}

// libCallRule is fix.CallRule for a call into the built-in library lib. A
// shape rule whose arity the current form shares (Rule.Opts: the options
// struct as the optional last argument, M32.13) matches only when the last
// argument certainly is not that struct; an argument of unknown type is left
// alone. A nil resolve knows no bindings.
func libCallRule(t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) *fix.Rule {
	r := fix.CallRule(lib, "", qc.Callee, len(qc.Args))
	if r == nil || !r.Shape || r.Opts == "" {
		return r
	}
	if r.OldStruct != "" {
		// Both shapes end in a struct: the deprecated one only when the last
		// argument certainly is the old struct.
		if resolve == nil {
			resolve = func(string) *binding { return nil }
		}
		ty, ok := t.typeOf(qc.Args[len(qc.Args)-1], resolve)
		if !ok || ty.Kind != types.TypeStruct || ty.StructNS != lib || ty.StructName != r.OldStruct {
			return nil
		}
		return r
	}
	if !lastArgNotOptions(t, lib, qc, resolve) {
		return nil
	}
	return r
}

// lastArgNotOptions reports whether a call's last argument certainly does not
// fit the optional options slot of lib.callee at that arity: the shape of a
// removed trailing argument (a cap, a mode, a map) that a current form of the
// same arity takes as its options struct. With no such slot in libsig every
// argument counts as not fitting.
func lastArgNotOptions(t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) bool {
	n := len(qc.Args)
	if n == 0 {
		return false
	}
	if resolve == nil {
		resolve = func(string) *binding { return nil }
	}
	// Every removed trailing argument was a scalar or a map: a struct of the
	// wrong type is an argument type error (L110), not the removed shape.
	if ty, ok := t.typeOf(qc.Args[n-1], resolve); ok && ty.Kind == types.TypeStruct {
		return false
	}
	for _, s := range matchingSigs(libsig.Lookup(lib, qc.Callee), n) {
		if p, ok := s.ParamFor(n - 1); ok && p.Optional && t.fitsAny(p.Alts, qc.Args[n-1], resolve) {
			return false
		}
	}
	return true
}

// deprecatedLibCall is L301's message for a library call the fix table marks
// deprecated and not yet removed: a builtin renamed (`json.decodeWith`, now
// `json.decode` with an optional options struct) or a call shape; "" for any
// other call.
func deprecatedLibCall(t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) string {
	r := libCallRule(t, lib, qc, resolve)
	if r == nil || r.Gone() {
		return ""
	}
	return r.Message(qc.Prefix)
}

// goneShape reports whether a library call has a call shape the fix table
// marks removed, which L109 (arity) and L110 (argument types) leave to L302.
func goneShape(t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) bool {
	r := libCallRule(t, lib, qc, resolve)
	return r != nil && r.Shape && r.Gone()
}
