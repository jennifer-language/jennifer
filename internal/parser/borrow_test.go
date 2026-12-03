// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import "testing"

// Read-only-parameter borrow analysis. markBorrowableParams (run from Resolve)
// flags a parameter borrowable when the body never writes it and its type is
// borrow-safe. These tests pin the write-scan (any lvalue root anywhere in the
// body, through nested control flow, disqualifies) and the type gate, because a
// false positive here would let the interpreter alias a parameter the callee
// mutates - a value-semantics violation.

func methodNamed(p *Program, name string) *MethodDef {
	for _, m := range p.Methods {
		if m.Name == name {
			return m
		}
	}
	return nil
}

func TestBorrowableParamAnalysis(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []bool
	}{
		{"flat list, never written", `func f(xs as list of int) { def n as int init len($xs); }`, []bool{true}},
		{"list reassigned", `func f(xs as list of int) { $xs = [1]; }`, []bool{false}},
		{"list index-written", `func f(xs as list of int) { $xs[0] = 1; }`, []bool{false}},
		{"list appended", `func f(xs as list of int) { $xs[] = 9; }`, []bool{false}},
		{"written inside if/while", `func f(xs as list of int) { if (true) { while (false) { $xs[0] = 1; } } }`, []bool{false}},
		{"written in for-each body", `func f(xs as list of int) { for (def i in 0..3) { $xs[0] = 1; } }`, []bool{false}},
		{"reassigned in for step", `func f(xs as list of int) { for (def i as int init 0; false; $xs = [1]) { def z as int init 0; } }`, []bool{false}},
		{"written in match arm", `func f(xs as list of int, k as int) { match ($k) { when 1 { $xs[0] = 1; } else { def z as int init 0; } } }`, []bool{false, false}},
		{"written in try/catch", `func f(xs as list of int) { try { $xs[0] = 1; } catch (e) { def z as int init 0; } }`, []bool{false}},
		{"flat map, never written", `func f(m as map of string to int) { def n as int init len($m); }`, []bool{true}},
		{"map key-written", `func f(m as map of string to int) { $m["a"] = 1; }`, []bool{false}},
		{"struct, never written", `def struct P { a as int }; func f(p as P) { def n as int init $p.a; }`, []bool{true}},
		{"struct field written", `def struct P { a as int }; func f(p as P) { $p.a = 1; }`, []bool{false}},
		{"struct chained lvalue written", `def struct P { xs as list of int }; func f(p as P) { $p.xs[0] = 1; }`, []bool{false}},
		{"bytes, never written", `func f(b as bytes) { def n as int init len($b); }`, []bool{true}},
		// A nested type borrows when the runtime finds its elements stamped (M30.3).
		{"nested list is a borrow-safe type", `func f(xs as list of list of int) { def n as int init len($xs); }`, []bool{true}},
		{"map of list is a borrow-safe type", `func f(m as map of string to list of int) { def n as int init len($m); }`, []bool{true}},
		{"list of struct is borrow-safe", `def struct P { a as int }; func f(xs as list of P) { def n as int init len($xs); }`, []bool{true}},
		{"scalar not borrowed", `func f(x as int) { def n as int init $x; }`, []bool{false}},
		{"string not borrowed", `func f(s as string) { def n as int init len($s); }`, []bool{false}},
		{"two params, one written", `func f(xs as list of int, ys as list of int) { $ys[0] = 1; def n as int init len($xs); }`, []bool{true, false}},
		{"read-only helper reading both", `func f(xs as list of string, i as int) { def a as string init $xs[$i]; }`, []bool{true, false}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prog := mustResolve(t, c.src)
			m := methodNamed(prog, "f")
			if m == nil {
				t.Fatal("method f not found")
			}
			if len(m.Params) != len(c.want) {
				t.Fatalf("param count %d, want %d", len(m.Params), len(c.want))
			}
			for i, want := range c.want {
				if m.Params[i].Borrow != want {
					t.Errorf("param %q (%s): Borrow = %v, want %v", m.Params[i].Name, m.Params[i].Type, m.Params[i].Borrow, want)
				}
			}
		})
	}
}

// findDef returns the first DefineStmt named `name` anywhere in stmts (recursing
// through control-flow blocks, not expressions).
func findDef(stmts []Stmt, name string) *DefineStmt {
	for _, s := range stmts {
		switch st := s.(type) {
		case *DefineStmt:
			if st.VarName == name {
				return st
			}
		case *IfStmt:
			if d := findDef(st.Then.Stmts, name); d != nil {
				return d
			}
			for _, b := range st.ElseIfBodies {
				if d := findDef(b.Stmts, name); d != nil {
					return d
				}
			}
			if st.Else != nil {
				if d := findDef(st.Else.Stmts, name); d != nil {
					return d
				}
			}
		case *WhileStmt:
			if d := findDef(st.Body.Stmts, name); d != nil {
				return d
			}
		case *ForStmt:
			if d := findDef(st.Body.Stmts, name); d != nil {
				return d
			}
		case *ForEachStmt:
			if d := findDef(st.Body.Stmts, name); d != nil {
				return d
			}
		case *RepeatStmt:
			if d := findDef(st.Body.Stmts, name); d != nil {
				return d
			}
		case *TryStmt:
			if d := findDef(st.Body.Stmts, name); d != nil {
				return d
			}
			if d := findDef(st.CatchBody.Stmts, name); d != nil {
				return d
			}
		}
	}
	return nil
}

// Local-binding borrow analysis. markBorrowableDefs flags an in-method `def`
// borrowable when its type is borrow-safe, the binding is never written, and its
// initializer aliases only never-written roots. A false positive would alias a
// local whose source is later mutated (a value-semantics hole), so the write-
// scan over the init's roots and the fail-closed unbounded-initializer default
// are pinned here; the runtime borrow gate is covered in interpreter tests.
func TestBorrowableDefAnalysis(t *testing.T) {
	cases := []struct {
		name string
		src  string
		def  string
		want bool
	}{
		{"field of read-only param", `def struct P { xs as list of int }; func f(p as P) { def s as list of int init $p.xs; def n as int init len($s); }`, "s", true},
		{"index of read-only param", `func f(xs as list of list of int) { def s as list of int init $xs[0]; def n as int init len($s); }`, "s", true},
		{"user call, no args", `func g() { return [1]; } func f() { def s as list of int init g(); def n as int init len($s); }`, "s", true},
		{"user call, read-only arg", `func g(ys as list of int) { return $ys; } func f(xs as list of int) { def s as list of int init g($xs); def n as int init len($s); }`, "s", true},
		{"source var written later", `func f() { def a as list of int init [1]; def s as list of int init $a; $a[0] = 9; }`, "s", false},
		{"param root written later", `func f(p as list of int) { def s as list of int init $p; $p[0] = 9; }`, "s", false},
		{"binding itself written", `func f(p as list of int) { def s as list of int init $p; $s[0] = 9; }`, "s", false},
		{"nested-list type borrows", `func f(p as list of list of int) { def s as list of list of int init $p; def n as int init len($s); }`, "s", true},
		{"scalar type", `func f(p as list of int) { def s as int init $p[0]; }`, "s", false},
		{"const ref", `def const K as list of int init [1, 2]; func f() { def s as list of int init K; def n as int init len($s); }`, "s", true},
		{"unbounded builtin call", `func f(xs as list of int) { def s as list of int init lists.reverse($xs); def n as int init len($s); }`, "s", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prog := mustResolve(t, c.src)
			m := methodNamed(prog, "f")
			if m == nil {
				t.Fatal("method f not found")
			}
			d := findDef(m.Body.Stmts, c.def)
			if d == nil {
				t.Fatalf("def %q not found", c.def)
			}
			if d.Borrow != c.want {
				t.Errorf("def %q: Borrow = %v, want %v", c.def, d.Borrow, c.want)
			}
		})
	}
}

// Re-resolving is idempotent: the borrow flags come out the same, never
// accumulating (the flag is assigned, not OR-ed).
func TestBorrowAnalysisIdempotent(t *testing.T) {
	prog := mustResolve(t, `func f(xs as list of int, ys as list of int) { $ys[0] = 1; def n as int init len($xs); }`)
	if err := Resolve(prog); err != nil {
		t.Fatalf("second resolve: %v", err)
	}
	m := methodNamed(prog, "f")
	if !m.Params[0].Borrow || m.Params[1].Borrow {
		t.Errorf("after re-resolve: got [%v %v], want [true false]", m.Params[0].Borrow, m.Params[1].Borrow)
	}
}

// unknownStmt is a statement node the write-scan does not enumerate - used to
// exercise the conservative default directly (no real grammar node hits it,
// which TestBorrowWalkersCoverAllNodes enforces).
type unknownStmt struct{ pos }

func (*unknownStmt) stmtNode() {}

// F1: the write-scan fails closed. An unrecognised statement node, or an lvalue
// whose root is not a plain variable, must force every parameter non-borrowable
// rather than being treated as "no write" - otherwise a future write-capable
// grammar node could leave a mutated parameter borrowable (a value-semantics
// hole).
func TestBorrowWriteScanFailsClosed(t *testing.T) {
	listOfInt := Type{Kind: TypeList, Element: &Type{Kind: TypeInt}}

	// Control: a never-written borrow-safe param over an empty body borrows.
	ctrl := &MethodDef{Params: []Param{{Name: "xs", Type: listOfInt}}, Body: &Block{}}
	markBorrowableParams(ctrl)
	if !ctrl.Params[0].Borrow {
		t.Fatal("control: a never-written borrow-safe param should be borrowable")
	}

	// An unrecognised statement node disables borrow for the whole method.
	unknown := &MethodDef{Params: []Param{{Name: "xs", Type: listOfInt}}, Body: &Block{Stmts: []Stmt{&unknownStmt{}}}}
	markBorrowableParams(unknown)
	if unknown.Params[0].Borrow {
		t.Error("unknown statement node must force conservative: parameter left borrowable (fail-open)")
	}

	// An lvalue whose root is not a plain variable (`foo()[0] = ...`) likewise
	// fails closed - lvalueRootName returns "", which must mean "written,
	// unknown root", not "no write".
	badRoot := &MethodDef{Params: []Param{{Name: "xs", Type: listOfInt}}, Body: &Block{Stmts: []Stmt{
		&IndexAssignStmt{Target: &IndexExpr{Target: &CallExpr{Callee: "foo"}, Index: &IntLit{}}, Value: &IntLit{}},
	}}}
	markBorrowableParams(badRoot)
	if badRoot.Params[0].Borrow {
		t.Error("lvalue with a non-variable root must force conservative")
	}
}
