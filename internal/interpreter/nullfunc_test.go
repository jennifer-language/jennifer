// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// An optional callback (M32.35): null binds to a func type.

// `init null` on a func field: a literal leaving it out, `def x as T;` and an
// explicit `cb: null` all hold the null func; a function set later is called.
func TestNullFuncFieldDefault(t *testing.T) {
	out, err := run(t, `
use io;
use convert;
def struct S { cb as func(int) as string init null, any as func init null, n as int init 0 };
def a as S init S{n: 1};
def b as S;
def c as S init S{cb: null, any: null};
io.printf("%t %t %t %t\n", $a.cb == null, $a.any == null, $b.cb == null, $c.cb == null);
$a.cb = func(x as int) as string { return "x" + convert.toString($x); };
io.printf("%s %t\n", $a.cb(2), $a.cb != null);
$a.cb = null;
io.printf("%t\n", $a.cb == null);
def enum E { A { cb as func(int) init null }, B };
def e as E init E.A{cb: null};
def e2 as E init E.A{};
io.printf("%t\n", $e == $e2);
`)
	if err != nil || out != "true true true true\nx2 true\ntrue\ntrue\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// A func variable and a `func(...)` parameter take null, also through a call
// of a func value bound to a signature.
func TestNullFuncVariableAndArgument(t *testing.T) {
	out, err := run(t, `
use io;
def f as func(int) init null;
io.printf("%t ", $f == null);
$f = func(x as int) {};
$f = null;
io.printf("%t ", $f == null);
func take(c as func(int), d as func) as bool { return $c == null and $d == null; }
io.printf("%t ", take(null, null));
def g as func(func(int)) as bool init func(c as func(int)) as bool { return $c == null; };
io.printf("%t\n", $g(null));
`)
	if err != nil || out != "true true true true\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// null stays refused for every other type, with the messages it had.
func TestNullFuncOtherTypesRefused(t *testing.T) {
	for _, ty := range []string{"int", "float", "string", "bool", "bytes", "list of int", "map of string to int", "P", "E", "task of int", "channel of int"} {
		_, err := run(t, "def struct P { a as int };\ndef enum E { A, B };\ndef struct T { x as "+ty+" init null };\ndef t as T init T{};\n")
		if want := `default of field "x" expects ` + ty + `, got null`; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s init null: got %v, want %q", ty, err, want)
		}
	}
	cases := []struct{ src, want string }{
		{"def struct T { x as int };\ndef t as T init T{x: null};", `field "x" of struct "T" expects int, got null`},
		{"def struct T { x as int };\ndef t as T init T{x: 1};\n$t.x = null;", `field "x" of struct "T" expects int, got null`},
		{"func f(x as int) {}\nf(null);", `argument 1 to "f" must be int, got null`},
		{"def x as string init null;", `cannot initialize string variable "x"`},
		{"def x as int init 1;\n$x = null;", `cannot assign null to int variable "x"`},
		{"def xs as list of func init [null];", `cannot initialize list of func variable "xs"`},
	}
	for _, c := range cases {
		if _, err := run(t, c.src); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %v, want %q", c.src, err, c.want)
		}
	}
}

// A call through the null func throws "runtime" naming the variable, field or
// element, before any argument is evaluated; an explicit `init null` reads the
// same as a func never set.
func TestNullFuncCallThrowsBeforeArguments(t *testing.T) {
	out, err := run(t, `
use io;
def struct In { cb as func(int) init null };
def struct S { in as In, cb as func(int) init null };
def s as S init S{in: In{}};
def f as func(int);
def hits as list of int init [];
func side() as int { $hits[] = 1; return 1; }
try { $s.cb(side()); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { $s.in.cb(side()); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { $f(side()); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
def ts as list of S init [$s];
def fs as list of func(int) init [$f];
def m as map of string to func(int) init {"a": $f};
def k as int init 0;
try { $ts[0].cb(side()); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { $ts[$k].in.cb(side()); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { $fs[0](side()); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { $m["a"](side()); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { $fs[$k + 0](side()); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
io.printf("%d\n", len($hits));
`)
	want := "runtime: `$s.cb` is null: no function was assigned\n" +
		"runtime: `$s.in.cb` is null: no function was assigned\n" +
		"runtime: `$f` is null: no function was assigned\n" +
		"runtime: `$ts[0].cb` is null: no function was assigned\n" +
		"runtime: `$ts[$k].in.cb` is null: no function was assigned\n" +
		"runtime: `$fs[0]` is null: no function was assigned\n" +
		"runtime: `$m[\"a\"]` is null: no function was assigned\n" +
		"runtime: `$fs[...]` is null: no function was assigned\n0\n"
	if err != nil || out != want {
		t.Fatalf("got %q, %v; want %q", out, err, want)
	}
}

// A named function stays a default.
func TestNullFuncNamedDefaultStays(t *testing.T) {
	out, err := run(t, `
use io;
func byName(a as string) as string { return "n:" + $a; }
def struct S { fmt as func(string) as string init byName };
def s as S init S{};
io.printf("%s\n", $s.fmt("x"));
`)
	if err != nil || out != "n:x\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}
