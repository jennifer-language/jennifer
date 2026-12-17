// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// L123 reports a field access a struct whose fields lint knows does not have,
// read or written; a value of unknown type and a field the fix table renames
// or removes (L301 / L302) are left alone.
func TestUnknownFieldAccess(t *testing.T) {
	cfg := lint.DefaultConfig()
	// The CLI registers the libraries' structs; here one stands in.
	cfg.LibStructs = map[string]*parser.StructDef{"net.ConnectOptions": {Name: "ConnectOptions",
		Fields: []parser.StructField{{Name: "timeoutMs", Type: types.PrimitiveType(types.TypeInt)}}}}
	bad := []struct{ src, want string }{
		{"def struct P { x as int };\ndef p as P init P{x: 1};\ndef y as int init $p.y;", "P has no field `y`"},
		{"def struct P { x as int };\nfunc f(p as P) as int { return $p.z; }", "P has no field `z`"},
		{"def struct P { x as int };\ndef p as P init P{x: 1};\n$p.w = 2;", "P has no field `w`"},
		{"func f(e as Error) as string { return $e.code; }", "Error has no field `code`"},
		{"use net;\nfunc f(o as net.ConnectOptions) as int { return $o.timeout; }", "net.ConnectOptions has no field `timeout`"},
	}
	for _, c := range bad {
		diags := lintSrcResolved(t, c.src, only("L123"), cfg)
		if len(diags) != 1 || !strings.Contains(diags[0].Message, c.want) {
			t.Errorf("%q: got %v, want one L123 %q", c.src, diags, c.want)
		}
	}
	good := []string{
		"def struct P { x as int };\ndef p as P init P{x: 1};\ndef y as int init $p.x;",
		"func f(e as Error) as string { return $e.kind + $e.message; }",
		"use net;\nfunc f(o as net.ConnectOptions) as int { return $o.timeoutMs; }",
		"use json;\nfunc f(m as map of string to json.Value) as json.Value { return $m[\"k\"]; }",
	}
	for _, src := range good {
		if diags := lintSrcResolved(t, src, only("L123"), cfg); len(diags) != 0 {
			t.Errorf("%q: got %v, want none", src, diags)
		}
	}
}
