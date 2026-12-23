// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"fmt"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// A field default (M32.12) is an expression the checks walk like any other:
// a namespace used only there is used (L106), and a literal, a namespace or a
// member inside one is checked (L113, L112, L114).
func TestFieldDefaultsAreWalked(t *testing.T) {
	mod, err := parser.Parse("export def const K as int init 1;\nexport def struct P { x as int };\n")
	if err != nil {
		t.Fatal(err)
	}
	cfg := lint.DefaultConfig()
	cfg.Modules = map[string]*parser.Program{"m": mod}
	cfg.LibConsts = map[string]types.Type{"math.PI": {Kind: types.TypeFloat}}
	cases := []struct {
		name, id, src string
		want          int
	}{
		{"library used only in a default", "L106", "use math;\ndef struct S { p as float init math.PI };", 0},
		{"module used only in a default", "L106", "import \"./m.j\" as m;\ndef struct S { k as int init m.K };", 0},
		{"used only in a variant default", "L106", "use math;\ndef enum E { V { p as float init math.PI } };", 0},
		{"unused still flagged", "L106", "use math;\ndef struct S { p as float init 1.0 };", 1},
		{"literal in a default", "L113", "def struct B { y as int };\ndef struct A { c as B init B{zz: 1} };", 2},
		{"literal in a variant default", "L113", "def struct B { y as int };\ndef enum E { V { c as B init B{y: 1, q: 2} } };", 1},
		{"module literal in a default", "L113", "import \"./m.j\" as m;\ndef struct A { c as m.P init m.P{z: 1} };", 2},
		{"undeclared namespace in a default", "L112", "def struct A { c as int init nope.K };", 1},
		{"unknown member in a default", "L114", "import \"./m.j\" as m;\ndef struct A { c as int init m.NOPE, d as float init math.PII };\nuse math;", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			diags := lintSrc(t, tc.src, only(tc.id), cfg)
			if got := countID(diags, tc.id); got != tc.want {
				t.Errorf("%s count = %d, want %d: %v", tc.id, got, tc.want, diags)
			}
		})
	}
}

// Every written type is checked, nested ones included: a func literal's
// parameters and result (L121), and a namespaced type inside a func type,
// a list or a map or as a function's result (L112, L114).
func TestTypePositionsAreChecked(t *testing.T) {
	mod, err := parser.Parse("export def struct P { x as int };\n")
	if err != nil {
		t.Fatal(err)
	}
	cfg := lint.DefaultConfig()
	cfg.Modules = map[string]*parser.Program{"m": mod}
	cfg.LibStructs = map[string]*parser.StructDef{"time.Time": {Name: "Time"}}
	cases := []struct {
		name, id, src, want string
	}{
		{"func literal params and result", "L121",
			"def f as func init func(x as Nope) as Nope2 { return $x; };", "1:L121 1:L121"},
		{"nested func literal", "L121",
			"func k() as null { def f as func init func(x as Nope) { }; $f(1); }", "1:L121"},
		{"func literal, known types", "L121",
			"def struct S { a as int };\ndef f as func init func(x as S) as S { return $x; };", ""},
		{"namespace only in a param type", "L112", "func k4(x as math.Nope) { }", "1:L112"},
		{"namespace only in a func type's result", "L112", "func k3(f as func() as math.Unknown) { }", "1:L112"},
		{"namespace only in a return type", "L112", "func k() as time.Time { throw Error{kind: \"x\", message: \"y\"}; }", "1:L112"},
		{"namespace only in a field type", "L112", "def struct S { m as map of string to list of time.Time };", "1:L112"},
		{"namespace reported once", "L112", "func a(x as time.Time) { }\nfunc b(x as time.Time) { }", "1:L112"},
		{"declared namespace", "L112", "use time;\nfunc a(x as func(time.Time) as time.Time) { }", ""},
		{"module named by its stem", "L112", "import \"./multipart.j\" as formdata;\nfunc a() as list of multipart.Part { return []; }", ""},
		{"library type in a func type", "L114", "use time;\nfunc k3(f as func() as time.Nope) { }", "2:L114"},
		{"module type in a func type's params", "L114", "import \"./m.j\" as m;\ndef g as func(m.Q) as m.P init null;", "2:L114"},
		{"module type as a return type", "L114", "import \"./m.j\" as m;\nfunc k() as m.Q { throw Error{kind: \"x\", message: \"y\"}; }", "2:L114"},
		{"func literal's param type", "L114", "import \"./m.j\" as m;\ndef f as func init func(x as m.Q) { };", "2:L114"},
		{"known module type", "L114", "import \"./m.j\" as m;\nfunc k(f as func(m.P) as list of m.P) { }", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			diags := lintSrc(t, tc.src, only(tc.id), cfg)
			var got []string
			for _, d := range diags {
				got = append(got, fmt.Sprintf("%d:%s", d.Line, d.ID))
			}
			if strings.Join(got, " ") != tc.want {
				t.Errorf("findings %v, want %q\n%v", got, tc.want, diags)
			}
		})
	}
}
