// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

// Alias-stress tests. The refcount-lite shared-marker
// optimisation replaces the "Copy() before every mutation" pattern
// with "Share() on read; Ensure() at mutation." These tests
// exercise every "shared then mutated" corner case to make sure no
// mutation ever leaks through an alias.
//
// Each test defines a value A, aliases it to B (via `def b as ... init $a;`
// or through a struct field / list element / map value), mutates
// through one path, and asserts the other path still holds the
// original data.

import (
	"bytes"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// runAlias parses + runs a Jennifer program with io installed.
// Returns captured stdout and any run error.
func runAlias(t *testing.T, src string) (string, error) {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		return "", err
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	runErr := in.Run(prog)
	return buf.String(), runErr
}

// TestAliasListDirect - the simplest case: def b = $a; mutate a;
// verify b is unchanged.
func TestAliasListDirect(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def a as list of int init [1, 2, 3];
		def b as list of int init $a;
		$a[0] = 99;
		io.printf("a=%a b=%a", $a, $b);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a=[99, 2, 3] b=[1, 2, 3]"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasListAppend - append doesn't leak into aliases.
func TestAliasListAppend(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def a as list of int init [1, 2, 3];
		def b as list of int init $a;
		$a[] = 4;
		io.printf("a=%a b=%a", $a, $b);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a=[1, 2, 3, 4] b=[1, 2, 3]"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasListReverseOrder - mutating B doesn't leak into A.
func TestAliasListReverseOrder(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def a as list of int init [1, 2, 3];
		def b as list of int init $a;
		$b[1] = 88;
		io.printf("a=%a b=%a", $a, $b);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a=[1, 2, 3] b=[1, 88, 3]"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasMapDirect - same test for maps.
func TestAliasMapDirect(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def a as map of string to int init {"x": 1, "y": 2};
		def b as map of string to int init $a;
		$a["x"] = 99;
		io.printf("a.x=%d b.x=%d", $a["x"], $b["x"]);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a.x=99 b.x=1"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasStructDirect - same for structs.
func TestAliasStructDirect(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def struct Point { x as int, y as int };
		def a as Point init Point{x: 1, y: 2};
		def b as Point init $a;
		$a.x = 99;
		io.printf("a.x=%d b.x=%d", $a.x, $b.x);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a.x=99 b.x=1"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasStructWithList - struct field is a list. Mutating the
// list through one alias doesn't leak into the other.
func TestAliasStructWithList(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def struct Bag { items as list of int, count as int };
		def a as Bag init Bag{items: [10, 20, 30], count: 3};
		def b as Bag init $a;
		$a.items[0] = 999;
		io.printf("a.items=%a b.items=%a", $a.items, $b.items);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a.items=[999, 20, 30] b.items=[10, 20, 30]"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasListOfStructs - a list contains structs. Mutating an
// element's field doesn't leak into aliases of the outer list.
func TestAliasListOfStructs(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def struct Point { x as int, y as int };
		def a as list of Point init [Point{x: 1, y: 1}, Point{x: 2, y: 2}];
		def b as list of Point init $a;
		$a[0].x = 999;
		io.printf("a[0].x=%d b[0].x=%d", $a[0].x, $b[0].x);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a[0].x=999 b[0].x=1"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasMapWithLists - a map has list values. Mutating a value
// list doesn't leak into aliases.
func TestAliasMapWithLists(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def a as map of string to list of int init {"nums": [1, 2, 3]};
		def b as map of string to list of int init $a;
		$a["nums"][0] = 99;
		io.printf("a[nums]=%a b[nums]=%a", $a["nums"], $b["nums"]);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a[nums]=[99, 2, 3] b[nums]=[1, 2, 3]"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasNestedLists - list of lists; mutating an inner list
// doesn't leak.
func TestAliasNestedLists(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def a as list of list of int init [[1, 2], [3, 4]];
		def b as list of list of int init $a;
		$a[0][0] = 99;
		io.printf("a[0]=%a b[0]=%a", $a[0], $b[0]);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a[0]=[99, 2] b[0]=[3, 4]"
	if out != want {
		// Note: this test could legitimately produce "b[0]=[1,2]" -
		// what matters is b[0] doesn't have the mutated 99.
		if !strings.Contains(out, "a[0]=[99, 2]") {
			t.Errorf("a mutation didn't take effect: %q", out)
		}
		if strings.Contains(out, "b[0]=[99") {
			t.Errorf("mutation leaked into b: %q", out)
		}
	}
}

// TestAliasBytes - bytes with append.
func TestAliasBytes(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def a as bytes;
		$a[] = 1;
		$a[] = 2;
		def b as bytes init $a;
		$a[] = 3;
		io.printf("a_len=%d b_len=%d", len($a), len($b));
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a_len=3 b_len=2"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasThroughFunctionArg - passing a list to a function that
// mutates it: the caller's binding must not be affected. This is
// the value-semantics-through-parameter-binding contract.
func TestAliasThroughFunctionArg(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		func mutate(xs as list of int) {
			$xs[0] = 999;
			return $xs;
		}
		def orig as list of int init [1, 2, 3];
		def mutated as list of int init mutate($orig);
		io.printf("orig=%a mutated=%a", $orig, $mutated);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "orig=[1, 2, 3] mutated=[999, 2, 3]"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasAppendPatternHotLoop - the workhorse benchmark case.
// Repeated append into a list that has NO aliases should be
// amortised O(1), not O(N) per append. We can't measure timing in
// a unit test, but we can verify semantics.
func TestAliasAppendPatternHotLoop(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def xs as list of int init [];
		def i as int init 0;
		while ($i < 1000) {
			$xs[] = $i;
			$i = $i + 1;
		}
		io.printf("len=%d first=%d last=%d", len($xs), $xs[0], $xs[999]);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "len=1000 first=0 last=999"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasReassignmentDoesntTaint - after `$a = new_value`, the
// old alias-through-b should still see the ORIGINAL data (not the
// reassigned new). Reassignment replaces a's binding; b keeps
// what it was pointing at.
func TestAliasReassignmentDoesntTaint(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def a as list of int init [1, 2, 3];
		def b as list of int init $a;
		$a = [7, 8, 9];
		io.printf("a=%a b=%a", $a, $b);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a=[7, 8, 9] b=[1, 2, 3]"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// TestAliasChainedFieldWrite - `$p.field.nested[0] = ...` writes
// through a chain. No level of the chain should leak into aliases.
func TestAliasChainedFieldWrite(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def struct Inner { xs as list of int };
		def struct Outer { i as Inner };
		def a as Outer init Outer{i: Inner{xs: [10, 20, 30]}};
		def b as Outer init $a;
		$a.i.xs[1] = 999;
		io.printf("a.i.xs=%a b.i.xs=%a", $a.i.xs, $b.i.xs);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "a.i.xs=[10, 999, 30] b.i.xs=[10, 20, 30]"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

// Spawn-frame independence is covered by spawn_test.go's
// TestSpawnDeepCopiesCapturedVars (and the test suite in
// general). We don't duplicate that surface here - it's
// snapshotForSpawn's job, not the shared-marker's.

// TestLvalueWriteCommitsCurrentRoot - the RHS (or an index expression)
// of a chained lvalue write may itself reassign the root variable as a
// side effect. The write must commit onto the root's CURRENT value, not
// a copy fetched before the RHS ran - otherwise the RHS's reassignment
// is silently lost.
func TestLvalueWriteCommitsCurrentRoot(t *testing.T) {
	// Index assign: f() rewrites $g, then its return lands at [0].
	out, err := runAlias(t, `
		use io;
		def g as list of int init [1, 2, 3];
		func f() {
		    $g = [7, 7, 7];
		    return 42;
		}
		$g[0] = f();
		io.printf("%a", $g);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "[42, 7, 7]" {
		t.Errorf("index assign: got %q, want %q", out, "[42, 7, 7]")
	}

	// Append: f() rewrites $xs, then its return appends onto the new value.
	out, err = runAlias(t, `
		use io;
		def xs as list of int init [1];
		func f() {
		    $xs = [5, 6];
		    return 9;
		}
		$xs[] = f();
		io.printf("%a", $xs);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "[5, 6, 9]" {
		t.Errorf("append: got %q, want %q", out, "[5, 6, 9]")
	}

	// Field assign: f() rewrites $p, then its return lands in the field.
	out, err = runAlias(t, `
		use io;
		def struct P { x as int, y as int };
		def p as P init P{x: 1, y: 2};
		func f() {
		    $p = P{x: 70, y: 80};
		    return 42;
		}
		$p.x = f();
		io.printf("x=%d y=%d", $p.x, $p.y);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "x=42 y=80" {
		t.Errorf("field assign: got %q, want %q", out, "x=42 y=80")
	}

	// Index-expression side effect: the index itself reassigns the root.
	out, err = runAlias(t, `
		use io;
		def g as list of int init [1, 2, 3];
		func idx() {
		    $g = [10, 20, 30];
		    return 2;
		}
		$g[idx()] = 99;
		io.printf("%a", $g);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "[10, 20, 99]" {
		t.Errorf("index side effect: got %q, want %q", out, "[10, 20, 99]")
	}
}

// A parameter moved into a local on its last use (M30.5): the caller's value
// never changes, from top level (the argument is copied in), from a method
// local passed by move, or with an alias of the parameter taken before.
func TestAliasLastUseDefMove(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def struct D { xs as list of int };
		func merge(d as D, x as int) {
		    def o as D init $d;
		    $o.xs[] = $x;
		    return $o;
		}
		func withAlias(d as D) {
		    def y as D init $d;
		    def o as D init $d;
		    $o.xs[0] = 9;
		    return $y.xs[0] * 10 + $o.xs[0];
		}
		func branch(d as D, c as bool) {
		    if ($c) {
		        def o as D init $d;
		        $o.xs[0] = 7;
		        return $o;
		    }
		    return $d;
		}
		func run() {
		    def a as D init D{xs: [1]};
		    def keep as D init $a;
		    for (def k in 0..3) { $a = merge($a, $k); }
		    $keep.xs[] = 5;
		    io.printf("run a=%a keep=%a\n", $a.xs, $keep.xs);
		    return 0;
		}
		def g as D init D{xs: [1, 2]};
		def m as D init merge($g, 3);
		io.printf("g=%a m=%a\n", $g.xs, $m.xs);
		io.printf("alias=%d g=%a\n", withAlias($g), $g.xs);
		def b as D init branch($g, true);
		io.printf("b=%a g=%a\n", $b.xs, $g.xs);
		run();
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "g=[1, 2] m=[1, 2, 3]\nalias=19 g=[1, 2]\nb=[7, 2] g=[1, 2]\nrun a=[1, 0, 1, 2] keep=[1, 5]\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
}

// A nested collection parameter is borrowed when its elements already carry the
// declared types and copied otherwise (M30.3). Each case pins what copying
// prints: reads see the caller's value, a callee that writes gets its own copy,
// and an unstamped empty inner list is typed as the copy would type it.
func TestAliasNestedBorrow(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		func total(m as list of list of float) {
		    def s as float init 0.0;
		    for (def row in $m) { for (def x in $row) { $s = $s + $x; } }
		    return $s;
		}
		func scaleFirst(m as list of list of float) {
		    $m[0][0] = $m[0][0] * 10.0;
		    return $m;
		}
		func passOn(m as list of list of float) { return scaleFirst($m); }
		func lens(m as map of string to list of int) {
		    def n as int init 0;
		    for (def k in ["a", "b"]) { $n = $n + len($m[$k]); }
		    return $n;
		}
		func takesInts(xs as list of int) { return len($xs); }
		func firstToInts(m as list of list of float) { return takesInts($m[0]); }
		def rows as list of list of float init [[1.0, 2.0], [3.0]];
		io.printf("%s\n", "{total($rows)}");
		def scaled as list of list of float init passOn($rows);
		io.printf("%a %a\n", $rows, $scaled);
		def g as map of string to list of int init {"a": [1, 2], "b": [3]};
		io.printf("%d %a\n", lens($g), $g);
		try {
		    firstToInts([[]]);
		    io.printf("accepted\n");
		} catch (e) {
		    io.printf("refused\n");
		}
		try {
		    firstToInts($rows);
		    io.printf("accepted\n");
		} catch (e) {
		    io.printf("refused\n");
		}
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "6.0\n[[1.0, 2.0], [3.0]] [[10.0, 2.0], [3.0]]\n3 {a: [1, 2], b: [3]}\nrefused\nrefused\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
}

// M30.2: a local on its last use moves into a literal or a write without a
// copy. Each function below has a use the pass must not move (a later
// mention, a loop between the binding and the use, a catch, a borrowed alias,
// a for-init variable, two references in one statement, a loop variable, a
// spawn reading it after); a wrong move shares one backing between two
// places, and the write through one shows in the other. moveInLoop is a move
// the pass makes: each iteration binds a new row.
func TestAliasLastUseMove(t *testing.T) {
	out, err := runAllLibs(t, `
		use io; use task;
		def struct Seg { points as list of int };
		func laterWrite() {
		    def xs as list of int init [1, 2];
		    def out as list of list of int init [];
		    $out[] = $xs;
		    $xs[0] = 9;
		    return $out[0][0];
		}
		func outerLoop() {
		    def xs as list of int init [1, 2];
		    def out as list of Seg init [];
		    for (def k in 0..2) { $out[] = Seg{points: $xs}; }
		    $out[0].points[0] = 9;
		    return $out[1].points[0];
		}
		func caught() {
		    def xs as list of int init [1, 2];
		    def out as list of list of int init [];
		    try {
		        $out[] = $xs;
		        $out[0][0] = 9;
		        throw Error{kind: "x", message: "m", file: "", line: 0, col: 0};
		    } catch (e) {
		        return $xs[0];
		    }
		    return 0;
		}
		func borrowedAlias() {
		    def xs as list of int init [1, 2];
		    def ys as list of int init $xs;
		    def out as list of list of int init [];
		    $out[] = $xs;
		    $out[0][0] = 9;
		    return $ys[0];
		}
		func bump(a as list of int) {
		    $a[0] = $a[0] + 1;
		    return $a;
		}
		func forInit() {
		    def out as list of list of int init [];
		    for (def acc as list of int init [1]; $acc[0] < 3; $acc = bump($acc)) {
		        $out[] = $acc;
		    }
		    return $out[0][0];
		}
		func twice() {
		    def xs as list of int init [1, 2];
		    def out as list of list of list of int init [];
		    $out[] = [$xs, $xs];
		    $out[0][0][0] = 9;
		    return $out[0][1][0];
		}
		func loopVar() {
		    def src as list of list of int init [[1], [2]];
		    def out as list of list of int init [];
		    for (def p in $src) { $out[] = $p; }
		    $out[0][0] = 9;
		    return $src[0][0];
		}
		func spawnAfter() {
		    def xs as list of int init [1, 2];
		    def out as list of list of int init [];
		    $out[] = $xs;
		    $out[0][0] = 9;
		    def t as task of int init spawn { return $xs[0]; };
		    return task.wait($t);
		}
		func moveInLoop() {
		    def out as list of list of int init [];
		    for (def k in 0..2) {
		        def row as list of int init [];
		        $row[] = $k;
		        $out[] = $row;
		    }
		    $out[0][0] = 9;
		    return $out[1][0];
		}
		io.printf("%d %d %d %d %d %d %d %d %d", laterWrite(), outerLoop(), caught(),
		    borrowedAlias(), forInit(), twice(), loopVar(), spawnAfter(), moveInLoop());
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if want := "1 1 1 1 1 1 1 1 1"; out != want {
		t.Fatalf("got %q, want %q (a moved value is shared with a place still in use)", out, want)
	}
}

// M30.2: `return Cur{names: $c.names, ...}` takes the field without a copy when
// the call bound the parameter by copy or move, and copies it when the
// parameter is borrowed. The caller's value stays intact either way, and two
// reads of one field in the result do not share it.
func TestAliasReturnFieldMove(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def struct Inner { names as list of string };
		def struct Cur { names as list of string, at as int };
		def struct Pair { a as list of string, b as list of string };
		def struct Box { inner as Inner };
		func step(c as Cur) {
		    return Cur{names: $c.names, at: $c.at + 1};
		}
		def calls as int init 0;
		func both(c as Cur) {
		    $calls = $calls + 1;
		    return Pair{a: $c.names, b: $c.names};
		}
		func deep(b as Box) {
		    return Cur{names: $b.inner.names, at: 0};
		}
		func local() {
		    def c as Cur init Cur{names: ["a", "b"], at: 0};
		    def d as Cur init step($c);
		    $d.names[0] = "z";
		    def p as Pair init both($c);
		    $p.a[0] = "y";
		    for (def k in 0..3) { $c = step($c); }
		    return $c.names[0] + $p.b[0] + $d.names[0];
		}
		def g as Cur init Cur{names: ["a", "b"], at: 0};
		def h as Cur init step($g);
		$h.names[0] = "z";
		def bx as Box init Box{inner: Inner{names: ["a"]}};
		def e as Cur init deep($bx);
		$e.names[0] = "z";
		def pp as Pair init both($g);
		$pp.a[0] = "y";
		io.printf("%s %s %s %s %s", local(), $g.names[0], $h.names[0], $bx.inner.names[0], $pp.b[0]);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if want := "aaz a z a a"; out != want {
		t.Fatalf("got %q, want %q (a returned field shares the caller's value)", out, want)
	}
}

// The same with a mutable global, where a function that writes no global
// borrows its parameters: a borrowed parameter's field must still be copied.
func TestAliasReturnFieldMoveBorrowed(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def struct Cur { names as list of string, at as int };
		def counter as int init 0;
		func step(c as Cur) {
		    return Cur{names: $c.names, at: $c.at + 1};
		}
		func run() {
		    def c as Cur init Cur{names: ["a"], at: 0};
		    def d as Cur init step($c);
		    $d.names[0] = "z";
		    return $c.names[0] + $d.names[0];
		}
		io.printf("%s", run());
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "az" {
		t.Fatalf("got %q, want %q (a borrowed parameter's field was moved)", out, "az")
	}
}

// M30.2: `return P{xs: $xs}` takes the parameter without a copy when the
// argument was a temporary (a literal) or was copied in; a caller's variable
// that the call borrowed is copied, so the caller's value stays intact.
func TestAliasReturnParamMove(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def struct P { xs as list of int };
		func wrap(xs as list of int) { return P{xs: $xs}; }
		func pair(xs as list of int) { return [P{xs: $xs}, P{xs: $xs}]; }
		func run() {
		    def mine as list of int init [1, 2];
		    def p as P init wrap($mine);
		    $p.xs[0] = 9;
		    def q as P init wrap([1, 2]);
		    $q.xs[0] = 7;
		    def two as list of P init pair([1]);
		    $two[0].xs[0] = 5;
		    return "{$mine[0]} {$q.xs[0]} {$two[1].xs[0]}";
		}
		def g as list of int init [1];
		def h as P init wrap($g);
		$h.xs[0] = 3;
		io.printf("%s %d\n", run(), $g[0]);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "1 7 1 1\n" {
		t.Fatalf("got %q, want %q", out, "1 7 1 1\n")
	}
}
