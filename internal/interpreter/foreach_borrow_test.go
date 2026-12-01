// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// A for-each whose body writes neither its source nor its variable iterates
// the source in place (ForEachStmt.Borrow); every other loop keeps the deep
// snapshot. Either way the loop behaves as if it iterated a copy taken at
// entry.
func TestForEachInPlaceKeepsValueSemantics(t *testing.T) {
	cases := map[string]struct{ src, want string }{
		// A callee writes the global source between iterations: the method is
		// not globals-safe, so the loop keeps its snapshot.
		"global changed by a callee": {`use io;
def g as list of list of int init [[1], [2], [3]];
func bump() { $g[2][0] = 99; }
func sum() {
    def s as int init 0;
    for (def r in $g) { bump(); $s = $s + $r[0]; }
    return $s;
}
io.printf("%d\n", sum());`, "6"},
		// The element returned from the loop is the caller's to change.
		"returned element": {`use io;
func firstBig(rows as list of list of int) {
    for (def r in $rows) { if ($r[0] > 1) { return $r; } }
    return [];
}
func main() {
    def rows as list of list of int init [[1], [2], [3]];
    def got as list of int init firstBig($rows);
    $got[0] = 7;
    io.printf("%d %d\n", $got[0], $rows[1][0]);
}
main();`, "7 2"},
		// A copy of the element written in the body leaves the source alone.
		"element copied and written": {`use io;
func main() {
    def rows as list of list of int init [[1], [2]];
    def seen as int init 0;
    for (def r in $rows) {
        def x as list of int init $r;
        $x[0] = 50;
        $seen = $seen + $r[0];
    }
    io.printf("%d %d\n", $seen, $rows[0][0]);
}
main();`, "3 1"},
		// The source is a user-method result that aliases a global the body
		// (or a callee) changes: the loop keeps its snapshot.
		"global returned by a call, changed by a callee": {`use io;
def g as list of list of int init [[1], [2], [3]];
func rows() { return $g; }
func bump() { $g[2][0] = 99; }
func main() {
    def s as int init 0;
    for (def r in rows()) { bump(); $s = $s + $r[0]; }
    io.printf("%d\n", $s);
}
main();`, "6"},
		"global returned by a call, changed in the body": {`use io;
def g as list of list of int init [[1], [2], [3]];
func rows() { return $g; }
func main() {
    def s as int init 0;
    for (def r in rows()) { $g[2][0] = 99; $s = $s + $r[0]; }
    io.printf("%d\n", $s);
}
main();`, "6"},
		// The body writes the source: snapshot, later iterations see the
		// values at entry.
		"source written in the body": {`use io;
func main() {
    def rows as list of list of int init [[1], [2], [3]];
    def s as int init 0;
    for (def r in $rows) { $rows[2][0] = 40; $s = $s + $r[0]; }
    io.printf("%d %d\n", $s, $rows[2][0]);
}
main();`, "6 40"},
	}
	for name, c := range cases {
		out, err := run(t, c.src)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.TrimSpace(out) != c.want {
			t.Errorf("%s: got %q, want %q", name, strings.TrimSpace(out), c.want)
		}
	}
}

// The resolver flags only the loops that may iterate in place.
func TestForEachBorrowFlags(t *testing.T) {
	prog, err := parser.Parse(`def g as list of int init [1];
func f(xs as list of int) {
    def ys as list of int init [1, 2];
    $ys[] = 3;
    for (def a in $xs) { $ys[] = $a; }
    for (def b in $ys) { $ys[] = $b; break; }
    for (def c in $xs) { $c = 1; }
    for (def d in $g) { }
    for (def e in [1, 2]) { }
    for (def h in f($xs)) { }
    return $ys;
}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := parser.Resolve(prog); err != nil {
		t.Fatal(err)
	}
	want := map[string][2]bool{ // Borrow, BorrowGate
		"a": {true, false},  // the body writes ys, not the source xs
		"b": {false, false}, // the body writes the source
		"c": {false, false}, // the body writes the loop variable
		"d": {true, true},   // a global source: gated at run time
		"e": {true, false},  // a fresh literal
		"h": {true, true},   // a call result may alias a global: gated
	}
	for _, s := range prog.Methods[0].Body.Stmts {
		fe, ok := s.(*parser.ForEachStmt)
		if !ok {
			continue
		}
		if got := [2]bool{fe.Borrow, fe.BorrowGate}; got != want[fe.VarName] {
			t.Errorf("loop over %s: Borrow, BorrowGate = %v, want %v", fe.VarName, got, want[fe.VarName])
		}
	}
}
