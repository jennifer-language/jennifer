// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// An optional last parameter (M32.13): `opts? as T`, T a struct.

// Left out, the parameter is the struct made without fields, its defaults
// else zero values: the same value as an explicit `T{}`.
func TestOptionalParamLeftOutAndGiven(t *testing.T) {
	out, err := run(t, `
use io;
def struct O { level as int init 6, quiet as bool init false };
func f(x as int, o? as O) as string {
    return "{$x}:{$o.level}:{$o.quiet}";
}
func same(o? as O) as bool {
    return $o == O{};
}
io.printf("%s %s %t\n", f(1), f(2, O{level: 1, quiet: true}), same());
`)
	if err != nil || out != "1:6:false 2:1:true true\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// Arity is n or n + 1, and the extra argument must be the struct.
func TestOptionalParamCallChecks(t *testing.T) {
	head := "def struct O { a as int init 1 };\nfunc f(x as int, o? as O) { return; }\n"
	cases := []struct{ name, call, want string }{
		{"too few", "f();", `function "f" takes 1 or 2 argument(s), got 0`},
		{"too many", "f(1, O{}, 2);", `function "f" takes 1 or 2 argument(s), got 3`},
		{"not the struct", "f(1, 2);", `argument 2 to "f" must be O, got int`},
	}
	for _, tc := range cases {
		if _, err := run(t, head+tc.call); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
}

// Only the last parameter, and only a struct: refused at load.
func TestOptionalParamRefusals(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"scalar", `func f(x? as int) { return; }`, `optional parameter "x" must be a struct type, got int`},
		{"list", `func f(x? as list of int) { return; }`, `optional parameter "x" must be a struct type`},
		{"enum", `def enum E { A, B };
func f(x? as E) { return; }`, `optional parameter "x" must be a struct type, got E`},
		{"opaque", "use json;\nfunc f(x? as json.Value) { return; }", `must be a struct type, got json.Value`},
		{"literal", `def g as func init func(x? as int) { return; };`, `optional parameter "x" must be a struct type`},
		{"literal in a function", `func mk() as func { return func(a as int, o? as int) as int { return $a; }; }`, `optional parameter "o" must be a struct type`},
		{"nested literal", `func mk() as func { return func() as func { return func(o? as int) { return; }; }; }`, `optional parameter "o" must be a struct type`},
		{"not last", `def struct O { a as int };
func f(x? as O, y as int) { return; }`, `parameter "x" is optional but not the last`},
		{"signature not last", `def struct O { a as int };
def g as func(O?, int);`, "only the last parameter of a `func(...)` signature may be optional"},
		// A library handle names a resource; made without fields it names none.
		{"handle", "use fs;\nfunc f(x? as fs.File) { return; }", `optional parameter "x" must be a struct type, got fs.File`},
		{"server handle", "use httpd;\nfunc f(x? as httpd.Server) { return; }", `must be a struct type, got httpd.Server`},
		// The optional slot of a func type follows the same rule, wherever the
		// type is written, even in code that never runs.
		{"signature scalar", `def g as func(int?) init null;`, "the optional slot of a `func(...)` type must be a struct type, got int"},
		{"signature list", `def g as func(list of int?) init null;`, "must be a struct type, got list of int"},
		{"signature enum", `def enum E { A, B };
def g as func(E?) init null;`, "must be a struct type, got E"},
		{"signature handle", "use fs;\ndef g as func(fs.File?) init null;", "must be a struct type, got fs.File"},
		{"signature param", `func f(g as func(string, int?)) { return; }`, "the optional slot of a `func(...)` type"},
		{"signature field", `def struct S { cb as func(int?) init null };`, "the optional slot of a `func(...)` type"},
		{"signature unrun", `if (false) { def g as func(int?) init null; }`, "the optional slot of a `func(...)` type"},
		{"signature result", `def g as func init func() as func(int?) { return null; };`, "the optional slot of a `func(...)` type"},
	}
	for _, tc := range cases {
		if _, err := runAllLibs(t, tc.src); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
}

// A function with the slot fits a signature with it and one without; a
// function without it does not fit a signature with it, since a call through
// the binding may leave the argument out.
func TestOptionalParamFunctionValues(t *testing.T) {
	out, err := run(t, `
use io;
use lists;
def struct O { a as int init 4 };
func f(x as int, o? as O) as int { return $x + $o.a; }
def g as func(int, O?) as int init f;
def h as func(int) as int init f;
def k as func(int, O) as int init f;
io.printf("%d %d %d %d %v\n", $g(1), $g(1, O{a: 0}), $h(1), $k(1, O{a: 1}), lists.map([1, 2], f));
`)
	if err != nil || out != "5 1 5 2 [5, 6]\n" {
		t.Fatalf("got %q, %v", out, err)
	}
	_, err = run(t, `def struct O { a as int };
func f(x as int) { return; }
def g as func(int, O?) init f;`)
	if err == nil || !strings.Contains(err.Error(), `cannot initialize func(int, O?) variable "g"`) {
		t.Errorf("a function without the slot bound to one with it: got %v", err)
	}
	_, err = run(t, `def struct O { a as int init 4 };
func f(x as int, o? as O) as int { return $x; }
def h as func(int) as int init f;
def y as int init $h(1, O{});`)
	if err == nil || !strings.Contains(err.Error(), "a func(int) as int value takes 1 argument(s), got 2") {
		t.Errorf("the plain shape passing the options: got %v", err)
	}
}

// meta.call passes either arity; a func literal takes the slot too.
func TestOptionalParamMetaCallAndLiteral(t *testing.T) {
	out, err := runAllLibs(t, `
use io;
use meta;
def struct O { a as int init 4 };
func f(x as int, o? as O) as int { return $x + $o.a; }
def lit as func init func(o? as O) as int { return $o.a; };
io.printf("%d %d %d\n", meta.call("f", 1), meta.call("f", 1, O{a: 0}), $lit());
`)
	if err != nil || out != "5 1 4\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// Across a module: the omitted options struct is the module's own, with the
// defaults its constants give, whether the function is called by name or as a
// value.
func TestOptionalParamAcrossAModule(t *testing.T) {
	out, err := runModuleMain(t, map[string]string{
		"m.j": `
def const DEPTH as int init 32;
export def struct Opts { depth as int init DEPTH };
export func run(x as int, o? as Opts) as int { return $x + $o.depth; }
`,
		"main.j": `
use io;
import "./m.j" as m;
def const DEPTH as int init 1;
def f as func init m.run;
io.printf("%d %d %d\n", m.run(1), m.run(1, m.Opts{depth: 0}), $f(2));
`,
	})
	if err != nil || out != "33 1 34\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// A library struct can be the slot's type.
func TestOptionalParamLibraryStruct(t *testing.T) {
	out, err := runAllLibs(t, `
use io;
use net;
func f(opts? as net.TLSOptions) as bool { return $opts.skipVerify; }
def o as net.TLSOptions;
$o.skipVerify = true;
def g as func(net.TLSOptions?) as bool init f;
io.printf("%t %t %t\n", f(), f($o), $g());
`)
	if err != nil || out != "false true false\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// testing.assertThrowsArgs dispatches with the optional argument left out.
func TestOptionalParamAssertThrowsArgs(t *testing.T) {
	out, err := runAllLibs(t, `
use io;
use testing;
def struct O { a as int init 1 };
func f(x as int, o? as O) { throw Error{kind: "x", message: "m"}; }
testing.assertThrowsArgs("f", [0], "x");
testing.assertThrowsArgs("f", [0, O{}], "x");
io.printf("ok\n");
`)
	if err != nil || out != "ok\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// A refused binding names the optional slot.
func TestOptionalParamTypeLabel(t *testing.T) {
	_, err := run(t, `
def struct O { a as int };
func f(o? as O) { return; }
def g as func(int, O?) init f;
`)
	if err == nil || !strings.Contains(err.Error(), "func f(O?)") {
		t.Fatalf("got %v", err)
	}
}
