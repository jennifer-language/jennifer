// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// TestUnknownType: L121 reports a bare declared type naming no struct or enum
// of the unit, in every position a type is written, and names the qualified
// form when exactly one imported module exports the name (M31.15).
func TestUnknownType(t *testing.T) {
	mod, err := parser.Parse("export def struct Read { name as string };\nexport def struct Pair { a as int };\n")
	if err != nil {
		t.Fatal(err)
	}
	other, err := parser.Parse("export def struct Pair { b as int };\n")
	if err != nil {
		t.Fatal(err)
	}
	const head = "import \"./fastq.j\" as fastq;\nimport \"./o.j\" as o;\n"
	cases := []struct {
		name string
		src  string
		want int
		frag string
	}{
		{"return type", "func f() as Read { return fastq.Read{name: \"x\"}; }", 1, "did you mean `fastq.Read`?"},
		{"parameter", "func f(x as Read) as null { }", 1, "unknown type `Read`"},
		{"struct field", "def struct Box { inner as Read };", 1, "`fastq.Read`"},
		{"enum variant field", "def enum E { A { r as Read } };", 1, "`fastq.Read`"},
		{"def", "def x as Read init fastq.Read{name: \"x\"};", 1, "`fastq.Read`"},
		{"local def", "func f() as null { def x as list of Read init []; }", 1, "`fastq.Read`"},
		{"list element", "func f(xs as list of Read) as null { }", 1, "`fastq.Read`"},
		{"map value", "def m as map of string to Read init {};", 1, "`fastq.Read`"},
		{"func signature", "func f(g as func(Read) as bool) as null { }", 1, "`fastq.Read`"},
		{"exported by two modules: no guess", "def p as Pair init fastq.Pair{a: 1};", 1, "unknown type `Pair`: no struct or enum of that name in this file or what it includes [no hint]"},
		{"a typo of a primitive", "def s as strng init \"\";", 1, "did you mean `string`?"},
		{"a capitalised name is not a primitive", "def struct Point { x as int };\ndef f as Fnt init 0;", 1, "unknown type `Fnt`: no struct or enum of that name in this file or what it includes [no hint]"},
		{"own struct", "def struct Read { n as int };\nfunc f(r as Read) as Read { return $r; }", 0, ""},
		{"own enum", "def enum Mode { On, Off };\nfunc f(m as Mode) as Mode { return $m; }", 0, ""},
		{"Error", "func f(e as Error) as Error { return $e; }", 0, ""},
		{"qualified", "func f(r as fastq.Read) as fastq.Read { return $r; }", 0, ""},
		{"primitives and compounds", "func f(a as int, b as map of string to list of bytes, t as task of int) as func { return f; }", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := lint.DefaultConfig()
			cfg.Modules = map[string]*parser.Program{"fastq": mod, "o": other}
			diags := lintSrc(t, head+tc.src, only("L121"), cfg)
			if got := countID(diags, "L121"); got != tc.want {
				t.Fatalf("got %d L121, want %d: %v", got, tc.want, diags)
			}
			if tc.frag == "" {
				return
			}
			msg := diags[0].Message
			if frag, ok := strings.CutSuffix(tc.frag, " [no hint]"); ok {
				if msg != frag {
					t.Fatalf("message %q, want exactly %q", msg, frag)
				}
				return
			}
			if !strings.Contains(msg, tc.frag) {
				t.Fatalf("message %q lacks %q", msg, tc.frag)
			}
		})
	}
}

// TestUnknownTypeUnitTypes: a file that is only included (a deck's topic file
// linted alone) resolves bare names through the types of the file including
// it, which the CLI supplies as Config.UnitTypes.
func TestUnknownTypeUnitTypes(t *testing.T) {
	src := "func f(c as Client) as Usage { return Usage{n: 1}; }"
	cfg := lint.DefaultConfig()
	if got := countID(lintSrc(t, src, only("L121"), cfg), "L121"); got != 2 {
		t.Fatalf("alone: got %d L121, want 2", got)
	}
	cfg.UnitTypes = []string{"Client", "Usage"}
	if got := countID(lintSrc(t, src, only("L121"), cfg), "L121"); got != 0 {
		t.Fatalf("with the unit's types: got %d L121, want 0", got)
	}
}
