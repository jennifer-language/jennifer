// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// Declared return types (M30.21): every `return` and falling off the end are
// checked like a `def`, at the `return`; `as null` refuses a value at load.
func TestReturnTypeChecked(t *testing.T) {
	cases := []struct {
		name, src, want string // want: "" for success, else a substring of the error
	}{
		{"matching", `func f() as int { return 1; } f();`, ""},
		{"second path wrong", `func f(b as bool) as int { if ($b) { return 1; } return "x"; } f(true); f(false);`,
			`1:50: function "f" must return int, got string`},
		{"bare return", `func f() as int { return; } f();`, `function "f" must return int, got null`},
		{"falls off", `func f(b as bool) as string { if ($b) { return "y"; } } f(true); f(false);`,
			"function \"f\" ends without a `return`, but must return string"},
		{"as null falls off", `func f() as null { } f();`, ""},
		{"as null bare return", `func f() as null { return; } f();`, ""},
		{"struct", `def struct P { x as int }; def struct Q { x as int }; func f() as P { return Q{x: 1}; } f();`,
			`function "f" must return P, got Q`},
		{"list element type", `func f() as list of int { def xs as list of string init ["a"]; return $xs; } f();`,
			`must return list of int`},
		{"recursion", `func f(n as int) as int { if ($n == 0) { return 0; } return f($n - 1) + 1; } f(3);`, ""},
		{"through a func value", `func f() as int { return "x"; } def g as func init f; $g();`, `function "f" must return int`},
		// A spawn body's `return` ends the task, not the function.
		{"spawn body", `use task; func f() as string { def t as task of int init spawn { return 1; }; def n as int init task.wait($t); return "s"; } f();`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := runAllLibs(t, c.src)
			if c.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want an error containing %q", err, c.want)
			}
		})
	}
}

func TestReturnAsNullRefusesValueAtLoad(t *testing.T) {
	_, err := runAllLibs(t, `func f() as null { return 1; }`)
	if err == nil || !strings.Contains(err.Error(), "declared `as null`: `return` takes no value") {
		t.Fatalf("got %v", err)
	}
}

// A module function's declared struct type names the module's own struct, so
// its value matches on both sides of the boundary; a wrong one is reported in
// the module, at its `return`.
func TestReturnTypeAcrossModule(t *testing.T) {
	out := runModuleMainAll(t, map[string]string{
		"geo.j": `
export def struct Point { x as int, y as int };
export func origin() as Point { return Point{x: 0, y: 0}; }
export func bad() as Point { return 1; }
`,
		"main.j": `
use io;
import "./geo.j" as geo;
def p as geo.Point init geo.origin();
io.printf("%d\n", $p.x);
try { geo.bad(); } catch (e) { io.printf("%s\n", $e.message); }
`,
	})
	if !strings.HasPrefix(out, "0\n") || !strings.Contains(out, `function "bad" must return geo.Point, got int`) {
		t.Fatalf("got %q", out)
	}
}

// A `func(...)` signature is checked on each call through a binding of that
// type: the arguments before the call, the result after it (kind "result").
func TestFuncSignatureChecked(t *testing.T) {
	out, err := runAllLibs(t, `use io;
def struct Rule { guard as func(string) as bool };
func isA(s as string) { return $s == "a"; }
func wrong(s as string) { return 1; }
func keep(xs as list of string, guard as func(string) as bool) {
    def out as list of string init [];
    for (def x in $xs) { if ($guard($x)) { $out[] = $x; } }
    return $out;
}
func show(e as Error) { io.printf("%s: %s\n", $e.kind, $e.message); }
io.printf("%a\n", keep(["a", "b"], isA));
try { keep(["a"], wrong); } catch (e) { show($e); }
def rules as list of func(string) as bool init [isA, wrong];
try { $rules[1]("a"); } catch (e) { show($e); }
def r as Rule init Rule{guard: wrong};
try { $r.guard("a"); } catch (e) { show($e); }
use math;
def g as func(int) init math.abs;
try { $g("a"); } catch (e) { show($e); }
try { $g(1, 2); } catch (e) { show($e); }
def f as func init isA;
io.printf("%v\n", $f == isA and $r.guard == wrong);
`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := `[a]
result: a func(string) as bool value returned int
result: a func(string) as bool value returned int
result: a func(string) as bool value returned int
runtime: argument 1 to a func(int) value must be int, got string
runtime: a func(int) value takes 1 argument(s), got 2
true
`
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

// A user function whose declared parameters or result cannot fit a
// `func(...)` signature is refused where it is bound (def, assignment,
// argument, list element, map value, struct field), not at its first call. A
// plain `func` parameter takes any function type; a function without a
// declared result is checked at each call.
func TestFuncSignatureCheckedAtBinding(t *testing.T) {
	out, err := runAllLibs(t, `use io;
def struct Rule { guard as func(string) as bool };
func one(n as int) as bool { return true; }
func two(a as string, b as string) as bool { return true; }
func isA(s as string) as bool { return $s == "a"; }
func text(s as string) as string { return $s; }
func untyped(s as string) { return true; }
func call(f as func) as bool { return true; }
func takes(g as func(string) as bool) as bool { return $g("a"); }
func show(e as Error) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { def a as func(string) as bool init one; } catch (e) { show($e); }
try { def b as func(string) as bool init two; } catch (e) { show($e); }
try { def c as func(string) as bool init text; } catch (e) { show($e); }
def d as func(string) as bool init isA;
try { $d = one; } catch (e) { show($e); }
try { takes(one); } catch (e) { show($e); }
def xs as list of func(string) as bool init [];
try { $xs[] = one; } catch (e) { show($e); }
def m as map of string to func(string) as bool init {};
try { $m["k"] = one; } catch (e) { show($e); }
try { def r as Rule init Rule{guard: one}; } catch (e) { show($e); }
def u as func(string) as bool init untyped;
def h as func(func(int) as bool) as bool init call;
io.printf("%v %v %v\n", takes(isA), $u("a"), $h(one));
`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := `runtime: cannot initialize func(string) as bool variable "a" with value of type func one(int) as bool
runtime: cannot initialize func(string) as bool variable "b" with value of type func two(string, string) as bool
runtime: cannot initialize func(string) as bool variable "c" with value of type func text(string) as string
runtime: cannot assign func one(int) as bool to func(string) as bool variable "d"
runtime: argument 1 to "takes" must be func(string) as bool, got func one(int) as bool
runtime: cannot append func one(int) as bool to list of declared element type func(string) as bool
runtime: cannot assign func one(int) as bool to map value of declared type func(string) as bool
runtime: field "guard" of struct "Rule" expects func(string) as bool, got func one(int) as bool
true true true
`
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

// A signature belongs to the binding, not to the value: a value stored into
// a plain `func` binding (variable, parameter, list) is no longer checked
// against the signature of the binding it came from.
func TestFuncSignatureBelongsToBinding(t *testing.T) {
	out, err := runAllLibs(t, `use io;
func loose() { return "x"; }
func run(f as func) { return $f(); }
def s as func() as int init loose;
def p as func init $s;
def fs as list of func init [$s];
io.printf("%s %s %s\n", $p(), run($s), $fs[0]());
def again as func() as int init $p;
try { $again(); } catch (e) { io.printf("%s\n", $e.kind); }
`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "x x x\nresult\n" {
		t.Fatalf("got %q", out)
	}
}

// A wrong result is kind "result" however the function was called: its own
// `as T`, falling off its end, or a signature binding.
func TestWrongResultKind(t *testing.T) {
	out, err := runAllLibs(t, `use io;
func own() as int { return "x"; }
func off(b as bool) as int { if ($b) { return 1; } }
func loose() { return "x"; }
def g as func() as int init loose;
try { own(); } catch (e) { io.printf("%s\n", $e.kind); }
try { off(false); } catch (e) { io.printf("%s\n", $e.kind); }
try { $g(); } catch (e) { io.printf("%s\n", $e.kind); }
`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "result\nresult\nresult\n" {
		t.Fatalf("got %q", out)
	}
}
