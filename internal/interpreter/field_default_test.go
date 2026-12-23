// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// Struct field defaults (M32.12): `name as T init EXPR`.

// A literal may leave out a field that has a default, and gets it; one without
// a default must still be named.
func TestFieldDefaultFillsALeftOutField(t *testing.T) {
	out, err := run(t, `
use io;
def struct Opts { level as int init 6, sep as string init ",", quiet as bool };
def o as Opts init Opts{quiet: true};
io.printf("%d %s %t\n", $o.level, $o.sep, $o.quiet);
`)
	if err != nil || out != "6 , true\n" {
		t.Fatalf("got %q, %v", out, err)
	}
	_, err = run(t, `
def struct Opts { level as int init 6, quiet as bool };
def o as Opts init Opts{level: 1};
`)
	if err == nil || !strings.Contains(err.Error(), `missing field "quiet" in struct "Opts" literal (it has no default)`) {
		t.Fatalf("a field without a default left out: got %v", err)
	}
}

// `def x as T;` and a literal leaving every defaulted field out give the same
// value; an explicit zero stays zero.
func TestFieldDefaultInZeroValueAndExplicitZero(t *testing.T) {
	out, err := run(t, `
use io;
def struct Opts { level as int init 6, sep as string init "," };
def a as Opts;
def b as Opts init Opts{};
def c as Opts init Opts{level: 0, sep: ""};
io.printf("%t %d %s/%d %s/\n", $a == $b, $a.level, $a.sep, $c.level, $c.sep);
`)
	if err != nil || out != "true 6 ,/0 /\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// Defaults may name a def const, an enum variant, a nested struct literal and
// a list; a list default is not shared between values.
func TestFieldDefaultConstantForms(t *testing.T) {
	out, err := run(t, `
use io;
def const DEPTH as int init 32;
def enum Mode { Fast, Slow };
def struct Inner { name as string init "in" };
def struct Opts {
    depth as int init DEPTH,
    mode as Mode init Mode.Slow,
    inner as Inner init Inner{name: "nested"},
    tags as list of string init ["a"],
    neg as int init -5
};
def a as Opts;
$a.tags[] = "b";
def b as Opts;
io.printf("%d %s %d %d %d\n", $a.depth, $a.inner.name, len($a.tags), len($b.tags), $a.neg);
match ($b.mode) {
    when Fast { io.printf("fast\n"); }
    when Slow { io.printf("slow\n"); }
}
def i as Inner init Inner{};
io.printf("%s\n", $i.name);
`)
	if err != nil || out != "32 nested 2 1 -5\nslow\nin\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// An enum variant's payload fields take defaults the same way, and the enum's
// zero value (its first variant) fills them.
func TestFieldDefaultInEnumVariant(t *testing.T) {
	out, err := run(t, `
use io;
def enum Shape { Circle { r as float init 1.5 }, Empty };
def s as Shape init Shape.Circle{};
def z as Shape;
match ($s) {
    when Circle(x) { io.printf("%v ", $x.r); }
    when Empty { io.printf("empty "); }
}
match ($z) {
    when Circle(y) { io.printf("%v\n", $y.r); }
    when Empty { io.printf("empty\n"); }
}
`)
	if err != nil || out != "1.5 1.5\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// A default that is not a constant is refused at load, before any statement
// runs; one of the wrong type when it is first used.
func TestFieldDefaultRefusals(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"call", "use io;\nio.printf(\"ran\");\nfunc f() as int { return 1; }\ndef struct A { x as int init f() };",
			`default of field "x" in struct "A" must be a constant`},
		{"variable", "use io;\nio.printf(\"ran\");\ndef v as int init 1;\ndef struct A { x as int init $v };",
			`default of field "x" in struct "A" must be a constant`},
		{"operator", "def const N as int init 1;\ndef struct A { x as int init N + 1 };",
			`must be a constant`},
		{"variant", "def enum E { V { x as int init len(\"a\") } };",
			`default of field "x" in variant E.V must be a constant`},
		{"type", "def struct A { x as int init \"s\" };\ndef a as A;",
			`default of field "x" expects int, got string`},
		// A literal inside a default is checked at load like any other, though
		// no value of A is ever built.
		{"unknownfield", "use io;\nio.printf(\"ran\");\ndef struct B { y as int };\ndef struct A { c as B init B{zz: 1} };",
			`unknown field "zz" in struct "B"`},
		{"missingfield", "use io;\nio.printf(\"ran\");\ndef struct A { c as B init B{} };\ndef struct B { y as int };",
			`missing field "y" in struct "B" literal (it has no default)`},
		{"variantlit", "use io;\nio.printf(\"ran\");\ndef struct B { y as int };\ndef enum E { V { c as B init B{zz: 2} } };",
			`unknown field "zz" in struct "B"`},
	}
	for _, tc := range cases {
		out, err := run(t, tc.src)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", tc.name, err)
		}
		if strings.Contains(out, "ran") {
			t.Errorf("%s: a statement ran before the load-time refusal", tc.name)
		}
	}
}

// A module adds a defaulted field to an exported struct: an importer's literal
// written before it still loads, and the default (naming the module's own
// constant) is evaluated in the module.
func TestFieldDefaultAcrossAModule(t *testing.T) {
	out, err := runModuleMain(t, map[string]string{
		"m.j": `
def const DEPTH as int init 32;
export def struct Opts { name as string, depth as int init DEPTH };
export def enum Mode { Fast { level as int init DEPTH }, Slow };
`,
		"main.j": `
use io;
import "./m.j" as m;
def const DEPTH as int init 1;
def o as m.Opts init m.Opts{name: "old"};
def z as m.Opts;
def f as m.Mode init m.Mode.Fast{};
io.printf("%s %d %d ", $o.name, $o.depth, $z.depth);
match ($f) {
    when Fast(x) { io.printf("%d\n", $x.level); }
    when Slow { io.printf("slow\n"); }
}
`,
	})
	if err != nil || out != "old 32 32 32\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// Defaults that build each other without end are refused at load: a literal in
// a default leaving out a field whose default leads back, directly, through
// another struct, through an enum payload or through a zero value. A literal
// that gives the field is fine.
func TestFieldDefaultCycles(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"self", `def struct A { n as int, next as list of A init [A{n: 1}] };`,
			`default of field "next" in A builds itself without end`},
		{"mutual", "def struct A { b as list of B init [B{}] };\ndef struct B { a as list of A init [A{}] };",
			`default of field "b" in A builds itself without end`},
		{"enum payload", `def enum E { A { v as list of E init [E.A{}] }, B };`,
			`default of field "v" in E.A builds itself without end`},
		{"through a zero value", "def struct A { c as C, l as list of A init [A{}] };\ndef struct C { x as int };",
			`default of field "l" in A builds itself without end`},
		{"through a nested zero value", "def struct C { a as list of A init [A{}] };\ndef struct A { c as C };",
			`default of field "a" in C builds itself without end`},
	}
	for _, tc := range cases {
		if _, err := run(t, tc.src); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
	out, err := run(t, `
use io;
def struct A { n as int, next as list of A init [A{n: 1, next: []}] };
def a as A;
io.printf("%d %d\n", len($a.next), $a.next[0].n);
`)
	if err != nil || out != "1 1\n" {
		t.Fatalf("given field: got %q, %v", out, err)
	}
}

// Tasks building values with defaults do not touch the main goroutine's call
// chain (run under -race).
func TestFieldDefaultInTasks(t *testing.T) {
	out, err := runAllLibs(t, `
use io;
use task;
def struct O { tags as list of list of string init [["a", "b"], ["c"]], m as map of string to list of int init {"k": [1, 2]} };
def ts as list of task of O init [];
for (def i in 0..16) {
    $ts[] = spawn { def o as O; return $o; };
}
def n as int init 0;
for (def t in $ts) {
    def o as O init task.wait($t);
    $n = $n + len($o.tags) + len($o.m["k"]);
}
io.printf("%d\n", $n);
`)
	if err != nil || out != "64\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}
