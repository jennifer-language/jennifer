// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"fmt"
	"testing"
)

// moveArgs lists the MoveArg of every `$v = call(...)` in a method body, in
// source order, through nested blocks.
func moveArgs(m *MethodDef) []int {
	var out []int
	walkStmtTree(m.Body.Stmts, func(s Stmt) {
		if a, ok := s.(*AssignStmt); ok {
			switch c := a.Value.(type) {
			case *CallExpr:
				out = append(out, c.MoveArg)
			case *QualifiedCallExpr:
				out = append(out, c.MoveArg)
			}
		}
	})
	return out
}

func TestMoveArgAnalysis(t *testing.T) {
	src := `
def g as list of int init [];
func f(a as list of int, b as int) { $a[0] = $b; return $a; }
func run(p as list of int) {
    def x as list of int init [1];
    $x = f($x, 1);
    $x = f($x, len($x));
    $p = f($p, 2);
    $g = f($g, 3);
    def y as list of int init [];
    $y = f($x, 4);
    try {
        $x = f($x, 5);
    } catch (e) {
        $x = f($x, 6);
    }
    for (def it in [[1]]) {
        $it = f($it, 7);
    }
    $x = m.put($x, 8);
    return $y;
}`
	prog, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := Resolve(prog); err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(moveArgs(methodNamed(prog, "run")))
	// moved; named twice; parameter; global; another target; in try; in catch;
	// for-each iterator; module call.
	if want := "[1 0 1 0 0 0 1 0 1]"; got != want {
		t.Errorf("MoveArg = %s, want %s", got, want)
	}
}

func TestReturnsOwnedAnalysis(t *testing.T) {
	src := `
def g as list of int init [];
def struct S { items as list of int };
func local() { def x as list of int init [1]; return $x; }
func literal(n as int) { if ($n > 0) { return [$n]; } return; }
func copiedParam(p as list of int) { $p[0] = 1; return $p; }
func borrowedParam(p as list of int) { return $p; }
func global() { return $g; }
func field(s as S) { return $s.items; }
func ownedField() { def s as S init S{items: []}; return $s.items; }
func iterator(xs as list of list of int) { for (def x in $xs) { return $x; } return []; }
func viaOwned() { return local(); }
func viaBuiltin() { return lists.reverse([1]); }
func recurse(n as int) { if ($n == 0) { return []; } return recurse($n - 1); }
func mixed(n as int) { if ($n == 0) { return $g; } return local(); }`
	prog, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := Resolve(prog); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"local": true, "literal": true, "copiedParam": true, "borrowedParam": false,
		"global": false, "field": false, "ownedField": true, "iterator": false,
		"viaOwned": true, "viaBuiltin": false, "recurse": true, "mixed": false,
	}
	for name, w := range want {
		if got := methodNamed(prog, name).ReturnsOwned; got != w {
			t.Errorf("%s: ReturnsOwned = %v, want %v", name, got, w)
		}
	}
	// Idempotent: resolving again recomputes the same flags.
	if err := Resolve(prog); err != nil {
		t.Fatal(err)
	}
	if !methodNamed(prog, "recurse").ReturnsOwned || methodNamed(prog, "mixed").ReturnsOwned {
		t.Error("a second Resolve changed the flags")
	}
}

// inPlaceArgs lists InPlaceArg (and "g" for InPlaceGlobal) of every
// `$v = prefix.fn(...)` in stmts, in source order, through nested blocks.
func inPlaceArgs(stmts []Stmt) []string {
	var out []string
	walkStmtTree(stmts, func(s Stmt) {
		var v Expr
		switch a := s.(type) {
		case *AssignStmt:
			v = a.Value
		case *FieldAssignStmt:
			v = a.Value
		}
		if c, ok := v.(*QualifiedCallExpr); ok {
			g := ""
			if c.InPlaceGlobal {
				g = "g"
			}
			out = append(out, fmt.Sprintf("%d%s", c.InPlaceArg, g))
		}
	})
	return out
}

// The place form `$s.a.b = lib.f(..., $s.a.b, ...)` (M30.29): a chain of
// fields, the same chain as the argument, the root named once.
func TestInPlaceFieldAnalysis(t *testing.T) {
	src := `
def struct In { buf as bytes };
def struct Out { in as In, buf as bytes, bufs as list of bytes };
def o as Out init Out{in: In{buf: binary.make(4)}, buf: binary.make(4), bufs: [binary.make(4)]};
$o.buf = binary.setUint("le", $o.buf, 0, 1, 4);
$o.in.buf = binary.setUint("le", $o.in.buf, 0, 1, 4);
$o.buf = binary.setUint("le", $o.in.buf, 0, 1, 4);
$o.buf = binary.concat($o.buf, $o.in.buf);
$o.bufs = lists.push($o.bufs, binary.make(1));
func run(p as Out) {
    $p.buf = binary.setUint("le", $p.buf, 0, 1, 4);
    return $p;
}`
	prog, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := Resolve(prog); err != nil {
		t.Fatal(err)
	}
	// field; nested chain; another chain; root named twice; a list field.
	if got, want := fmt.Sprint(inPlaceArgs(prog.TopLevel)), "[2g 2g 0 0 1g]"; got != want {
		t.Errorf("top level: %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(inPlaceArgs(methodNamed(prog, "run").Body.Stmts)), "[2]"; got != want {
		t.Errorf("method: %s, want %s", got, want)
	}
}

// InPlaceArg (M30.29) marks `$v = lib.f(..., $v, ...)` for an owned local and,
// unlike MoveArg, for an owned top-level variable and inside a `try`.
func TestInPlaceArgAnalysis(t *testing.T) {
	src := `
def b as bytes init binary.make(8);
def c as bytes init binary.make(8);
$b = binary.setUint("le", $b, 0, 1, 4);
$b = binary.concat($b, $b);
$c = binary.setUint("le", $b, 0, 1, 4);
try {
    $b = binary.setUint("le", $b, 0, 2, 4);
} catch (e) {
}
for (def it in [binary.make(4)]) {
    $it = binary.setUint("le", $it, 0, 3, 4);
}
for (def k in 0..3) {
    $b = binary.concat($b, $c);
}
func run(p as bytes, q as bytes) {
    def x as bytes init binary.make(8);
    $x = binary.setUint("le", $x, 0, 1, 4);
    $p = binary.setUint("le", $p, 0, 1, 4);
    $b = binary.setUint("le", $b, 0, 1, 4);
    try {
        $x = binary.concat($x, $q);
    } catch (e) {
    }
    return $q[0];
}`
	prog, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := Resolve(prog); err != nil {
		t.Fatal(err)
	}
	// top level: owned global; named twice; another target; in try; for-each
	// iterator; in a loop body.
	if got, want := fmt.Sprint(inPlaceArgs(prog.TopLevel)), "[2g 0 0 2g 0 1g]"; got != want {
		t.Errorf("top level: InPlaceArg %s, want %s", got, want)
	}
	// method: owned local; written parameter (copied in, so owned); a global
	// from a method; in try (MoveArg stays 0 there).
	run := methodNamed(prog, "run")
	if got, want := fmt.Sprint(inPlaceArgs(run.Body.Stmts)), "[2 2 0 1]"; got != want {
		t.Errorf("method: InPlaceArg %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(moveArgs(run)), "[2 2 0 0]"; got != want {
		t.Errorf("method: MoveArg %s, want %s", got, want)
	}
}
