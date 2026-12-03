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
def g as func(int) init isA;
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
