// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// Func literals (M32.4): `func(params) [as T] { body }`, capturing a copy of
// the enclosing locals the body reads when the literal is evaluated.

func TestFuncLitCapturesASnapshot(t *testing.T) {
	out, err := run(t, `
use io;
use lists;
func makeAdder(k as int) as func(int) as int {
    return func(n as int) as int { return $n + $k; };
}
func scale(xs as list of int, factor as int) as list of int {
    return lists.map($xs, func(n as int) as int { return $n * $factor; });
}
func snapshot() {
    def xs as list of int init [1, 2];
    def f as func init func() as int { return len($xs); };
    $xs[] = 3;
    io.printf("%d %d\n", $f(), len($xs));
}
def add5 as func(int) as int init makeAdder(5);
io.printf("%d %d %v\n", $add5(1), makeAdder(10)(1), scale([1, 2, 3], 3));
snapshot();
`)
	if err != nil || out != "6 11 [3, 6, 9]\n2 3\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// Globals are read live, as a named function reads them; each loop iteration
// captures its own value of the loop variable.
func TestFuncLitGlobalsLiveLoopVarPerIteration(t *testing.T) {
	out, err := run(t, `
use io;
def g as int init 1;
def readG as func init func() as int { return $g; };
$g = 7;
def fs as list of func init [];
for (def i in 0..3) {
    $fs[] = func() as int { return $i; };
}
io.printf("%d", $readG());
for (def f in $fs) {
    io.printf(" %d", $f());
}
io.printf("\n");
`)
	if err != nil || out != "7 0 1 2\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// A literal inside a literal captures through it; a local const is captured
// too; a value built from captures does not change the snapshot.
func TestFuncLitNestedAndConst(t *testing.T) {
	out, err := run(t, `
use io;
func nested(a as int) as int {
    def const K as int init 1000;
    def outer as func init func(b as int) as int {
        def inner as func init func(c as int) as int { return $a + $b + $c + K; };
        return $inner(100);
    };
    return $outer(10);
}
func grow() {
    def xs as list of int init [1];
    def f as func init func() as list of int {
        def ys as list of int init $xs;
        $ys[] = 2;
        return $ys;
    };
    io.printf("%v %v ", $f(), $f());
}
grow();
io.printf("%d\n", nested(1));
`)
	if err != nil || out != "[1, 2] [1, 2] 1111\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// A spawn inside a literal and a literal inside a spawn both see the
// enclosing function's locals.
func TestFuncLitAndSpawn(t *testing.T) {
	out, err := runAllLibs(t, `
use io;
use task;
func a(x as int) as int {
    def g as func init func() as int {
        def t as task of int init spawn { return $x * 2; };
        return task.wait($t);
    };
    return $g();
}
func b(x as int) as int {
    def t as task of int init spawn {
        def g as func init func() as int { return $x + 1; };
        return $g();
    };
    return task.wait($t);
}
io.printf("%d %d\n", a(21), b(41));
`)
	if err != nil || out != "42 42\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// `return` leaves the literal, `defer` runs when it returns, and the declared
// result type is checked; `break` does not cross it.
func TestFuncLitBody(t *testing.T) {
	out, err := run(t, `
use io;
func f() {
    def g as func init func() {
        defer io.printf("deferred ");
        io.printf("body ");
        return;
    };
    $g();
    io.printf("after\n");
}
f();
`)
	if err != nil || out != "body deferred after\n" {
		t.Fatalf("got %q, %v", out, err)
	}
	if _, err := run(t, `def g as func init func() as int { return "s"; };
def x as int init $g();`); err == nil || !strings.Contains(err.Error(), `function "func literal" must return int, got string`) {
		t.Errorf("result type: got %v", err)
	}
	if _, err := run(t, `for (def i in 0..3) { def g as func init func() { break; }; $g(); }`); err == nil ||
		!strings.Contains(err.Error(), "`break` is only valid inside a loop") {
		t.Errorf("break: got %v", err)
	}
}

// A captured local is read-only in the literal, and a parameter or local of
// the literal may not shadow an enclosing name; both at load.
func TestFuncLitRefusals(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"assign", `func f(a as int) { def g as func init func() { $a = 2; }; }`, "`a` is captured by a func literal and read-only in it"},
		{"append", `func f(xs as list of int) { def g as func init func() { $xs[] = 2; }; }`, "`xs` is captured by a func literal and read-only in it"},
		{"spawn", `func f(a as int) { def g as func init func() { def t as task of int init spawn { $a = 2; return 1; }; }; }`, "`a` is captured by a func literal and read-only in it"},
		{"param", `func f(a as int) { def g as func init func(a as int) { return; }; }`, `name "a" is already defined in an enclosing scope`},
		{"local", `func f(a as int) { def g as func init func() { def a as int init 1; }; }`, `name "a" is already defined in an enclosing scope`},
		{"named", `def x as int init 1 + func g() { return; };`, `unexpected token FUNC ("func") in expression`},
	}
	for _, tc := range cases {
		if _, err := run(t, tc.src); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
}

// The value: displayed as a literal, equal to itself and its copies, checked
// against a `func(...)` signature like a named function.
func TestFuncLitValue(t *testing.T) {
	out, err := run(t, `
use io;
def g as func init func(n as int) { return; };
def h as func init $g;
def k as func init func(n as int) { return; };
io.printf("%v %t %t\n", $g, $g == $h, $g == $k);
`)
	if err != nil || out != "<func literal> true false\n" {
		t.Fatalf("got %q, %v", out, err)
	}
	if _, err := run(t, `def g as func init func(n as int) { return; };
def h as func(string) init $g;`); err == nil || !strings.Contains(err.Error(), "func literal(int)") {
		t.Errorf("signature: got %v", err)
	}
}

// Across a module boundary a literal runs in the module that wrote it: a
// module's literal reads the module's constants, and the importer's literal
// handed to a module function reads its own captures.
func TestFuncLitAcrossAModule(t *testing.T) {
	out, err := runModuleMain(t, map[string]string{
		"m.j": `
def const PREFIX as string init "m:";
export func tagger(tag as string) as func(string) as string {
    return func(s as string) as string { return PREFIX + $tag + "/" + $s; };
}
export func applyTwice(f as func(int) as int, x as int) as int {
    return $f($f($x));
}
`,
		"main.j": `
use io;
import "./m.j" as m;
def const PREFIX as string init "host:";
func run(k as int) as int {
    return m.applyTwice(func(n as int) as int { return $n * $k + 1; }, 2);
}
def t as func(string) as string init m.tagger("x");
io.printf("%s %d\n", $t("y"), run(3));
`,
	})
	if err != nil || out != "m:x/y 22\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// A func literal at top level may read a constant defined further down, once
// that definition has run; a call before it says so.
func TestFuncLiteralReadsLaterConstant(t *testing.T) {
	const lit = "use io;\ndef f as func init func() as int { def g as func init func() as int { return LATER; }; return $g(); };\n"
	out, err := run(t, lit+"def const LATER as int init 5;\nio.printf(\"%d\", $f());")
	if err != nil || out != "5" {
		t.Errorf("got %q, %v", out, err)
	}
	if _, err = run(t, lit+"$f();\ndef const LATER as int init 5;"); err == nil || !strings.Contains(err.Error(), "constant LATER is read before its definition has run") {
		t.Errorf("early call: got %v", err)
	}
}
