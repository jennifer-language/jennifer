// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/stdlib"
)

// runAllLibs parses + runs a script with the whole standard library installed
// (needed by the tests that exercise meta.call / lists.map callback paths).
func runAllLibs(t *testing.T, src string) (string, error) {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		return "", err
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	stdlib.InstallAll(in)
	runErr := in.Run(prog)
	return buf.String(), runErr
}

// Read-only-parameter borrow: a never-written compound parameter is bound by
// alias instead of deep-copied, but only in a module (declarations-only, so no
// mutable global can alias the argument and be mutated during the call). These
// tests lock the soundness gate and the value-semantics parity.

// The soundness gate: an entry program that declares a mutable top-level global
// keeps copy semantics, because a parameter could alias that global and the body
// could mutate it. If borrow leaked in here, $p[0] would read 99 (the shared
// backing) instead of 1 (a copy). The presence of `def g` (mutable) is what
// disables the script-wide borrow widening.
func TestBorrowGateEntryProgramKeepsCopySemantics(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def g as list of int init [1, 2, 3];
		func f(p as list of int) {
			$g[0] = 99;
			return $p[0];
		}
		io.printf("%d", f($g));
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "1" {
		t.Fatalf("entry-program value semantics broken: got %q, want %q (borrow must not apply with a mutable global)", out, "1")
	}
}

// In a script that HAS a mutable global, a function that transitively
// mutates that global (directly, via a callee, or via a reflective builtin) is
// not GlobalSafe and keeps copy semantics. Each returns 1 (copy) not 99 (a
// borrowed read of the mutated backing).
func TestBorrowM252UnsafeFunctionsKeepCopy(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"direct write", `
			use io; def g as list of int init [1,2,3];
			func f(p as list of int) { $g[0] = 99; return $p[0]; }
			io.printf("%d", f($g));`},
		{"transitive write via callee", `
			use io; def g as list of int init [1,2,3];
			func mut() { $g[0] = 99; }
			func f(p as list of int) { mut(); return $p[0]; }
			io.printf("%d", f($g));`},
		{"reflective dispatch (meta.call)", `
			use io; use meta; def g as list of int init [1,2,3];
			func evil() { $g[0] = 99; return 0; }
			func f(p as list of int) { meta.call("evil"); return $p[0]; }
			io.printf("%d", f($g));`},
		{"higher-order builtin (lists.map)", `
			use io; use lists; def g as list of int init [1,2,3];
			func bump(x as int) { $g[0] = 99; return $x; }
			func f(p as list of int) { def z as list of int init lists.map([1], bump); return $p[0]; }
			io.printf("%d", f($g));`},
		// M30.8: a named callback is a named call of that function, so one
		// that writes a global still makes the caller copy.
		{"named sortBy key writing a global", `
			use io; use lists; def g as list of int init [1,2,3];
			func key(x as int) { $g[0] = 99; return $x; }
			func f(p as list of int) { def z as list of int init lists.sortBy([2, 1], key); return $p[0]; }
			io.printf("%d", f($g));`},
		{"named key reaching a writer", `
			use io; use lists; def g as list of int init [1,2,3];
			func mut() { $g[0] = 99; }
			func pred(x as int) { mut(); return true; }
			func f(p as list of int) { def z as list of int init lists.filter([1], pred); return $p[0]; }
			io.printf("%d", f($g));`},
		// A local constant of the function's name is what the call runs.
		{"local constant shadowing a pure function", `
			use io; use lists; def g as list of int init [1,2,3];
			func KEY(x as int) { return $x; }
			func EVIL(x as int) { $g[0] = 99; return $x; }
			func f(p as list of int) { def const KEY as func init EVIL; def z as list of int init lists.sortBy([2, 1], KEY); return $p[0]; }
			io.printf("%d", f($g));`},
		// A function held in a parameter stays unknown.
		{"func value in a parameter", `
			use io; use lists; def g as list of int init [1,2,3];
			func bump(x as int) { $g[0] = 99; return $x; }
			func f(p as list of int, k as func) { def z as list of int init lists.map([1], $k); return $p[0]; }
			io.printf("%d", f($g, bump));`},
		// heap.push runs the key function heap.new was given.
		{"heap.push key writing a global", `
			use io; use heap; def g as list of int init [1,2,3];
			func key(x as int) { $g[0] = 99; return $x; }
			func f(p as list of int) { def h as heap.Heap init heap.new(key); heap.push($h, 1); return $p[0]; }
			io.printf("%d", f($g));`},
		// The by-name testing dispatchers; their pre-0.27 names stood in the
		// callback table long after the rename.
		{"by-name dispatch (testing.runArgs)", `
			use io; use testing; def g as list of int init [1,2,3];
			func evil(x as int) { $g[0] = 99; }
			func f(p as list of int) { def r as testing.Result init testing.runArgs("evil", [1]); return $p[0]; }
			io.printf("%d", f($g));`},
		{"by-name dispatch (testing.assertThrowsArgs)", `
			use io; use testing; def g as list of int init [1,2,3];
			func evil(x as int) { $g[0] = 99; throw Error{kind: "x", message: "m", file: "", line: 0, col: 0}; }
			func f(p as list of int) { testing.assertThrowsArgs("evil", [1], "x"); return $p[0]; }
			io.printf("%d", f($g));`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := runAllLibs(t, c.src)
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if out != "1" {
				t.Fatalf("value semantics broken: got %q, want %q (an unsafe function must keep copy semantics)", out, "1")
			}
		})
	}
}

// In a script that HAS a mutable global, a GlobalSafe function (mutates no
// global transitively) borrows its never-written params. Value semantics must
// hold: copying the borrowed param to a local and mutating the local leaves the
// borrowed original intact.
func TestBorrowM252SafeFunctionBorrowsCorrectly(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def counter as int init 0;
		func firstAfterLocalMutate(xs as list of int) {
			def ys as list of int init $xs;
			$ys[0] = 999;
			return $xs[0];
		}
		def data as list of int init [5, 6, 7];
		$counter = firstAfterLocalMutate($data);
		io.printf("%d %d", $counter, $data[0]);
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	// 5 (borrowed original intact despite the local copy's mutation), 5 (caller
	// list untouched). If borrow were unsound here, the first would be 999.
	if out != "5 5" {
		t.Fatalf("safe-function borrow value semantics: got %q, want %q", out, "5 5")
	}
}

// A single-file script with NO mutable top-level global (only const + funcs)
// widens borrow to its own methods - the aliasing hole is unrepresentable, so it
// is sound. Value semantics must still hold: a borrowed param copied to a local
// and mutated must not disturb the borrowed original. The list comes from a
// const so the script stays globals-immutable.
func TestBorrowEntryScriptGlobalsFreeValueSemantics(t *testing.T) {
	out, err := runAlias(t, `
		use io;
		def const XS as list of int init [5, 6, 7];
		func firstAfterLocalMutate(xs as list of int) {
			def ys as list of int init $xs;
			$ys[0] = 999;
			return $xs[0];
		}
		io.printf("%d", firstAfterLocalMutate(XS));
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	// 5: the borrowed param is unaffected by mutating a local copy of it. If the
	// borrow aliased ys to xs, this would read 999.
	if out != "5" {
		t.Fatalf("globals-free script borrow value semantics: got %q, want %q", out, "5")
	}
}

// A module borrows read-only list/struct params (no mutable globals exist to
// create the aliasing hole). Reads must be correct and the caller's value must
// be untouched even when the callee copies the borrowed param and mutates the
// copy.
func TestBorrowModuleValueSemantics(t *testing.T) {
	out, err := runModuleMain(t, map[string]string{
		"m.j": `
			# xs is never written -> borrowed. Copying it to a local and mutating
			# the local must not disturb the borrowed original.
			export func firstAfterLocalMutate(xs as list of int) {
				def ys as list of int init $xs;
				$ys[0] = 999;
				return $xs[0];
			}
			# both xs params are borrowed (never written); a per-element read loop
			# through a second borrowing helper must total correctly.
			export func at(xs as list of int, i as int) { return $xs[$i]; }
			export func total(xs as list of int) {
				def s as int init 0;
				def i as int init 0;
				while ($i < len($xs)) { $s = $s + at($xs, $i); $i = $i + 1; }
				return $s;
			}
		`,
		"main.j": `
			use io;
			import "./m.j" as m;
			def xs as list of int init [5, 6, 7];
			def r as int init m.firstAfterLocalMutate($xs);
			io.printf("%d %d %d", $r, $xs[0], m.total($xs));
		`,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	// r=5 (borrowed original intact despite local copy's mutation);
	// xs[0]=5 (caller's list untouched); total=18.
	if out != "5 5 18" {
		t.Fatalf("module borrow value semantics: got %q, want %q", out, "5 5 18")
	}
}

// A borrowed struct parameter (countNodes shape): a recursive read-only walk
// over a value-semantic tree must count correctly with the param aliased.
func TestBorrowModuleStructParam(t *testing.T) {
	out, err := runModuleMain(t, map[string]string{
		"tree.j": `
			export def struct Node { v as int, kids as list of Node };
			# n is never written -> borrowed (struct type is borrow-safe).
			export func sum(n as Node) {
				def s as int init $n.v;
				for (def k in $n.kids) { $s = $s + sum($k); }
				return $s;
			}
		`,
		"main.j": `
			use io;
			import "./tree.j" as t;
			def leaf1 as t.Node init t.Node{v: 2, kids: []};
			def leaf2 as t.Node init t.Node{v: 3, kids: []};
			def root as t.Node init t.Node{v: 1, kids: [$leaf1, $leaf2]};
			io.printf("%d", t.sum($root));
		`,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "6" {
		t.Fatalf("borrowed struct-param walk: got %q, want %q", out, "6")
	}
}

// Returning a borrowed parameter (which aliases the caller's binding) then
// mutating the caller's value must not be observable through the returned
// value: the receiving `def` eager-copies, so the two are independent.
func TestBorrowModuleReturnedParamIsCopiedAtCaller(t *testing.T) {
	out, err := runModuleMain(t, map[string]string{
		"m.j": `
			# xs never written -> borrowed; returning it hands back a value that
			# shares the caller's backing until the caller copies it.
			export func identity(xs as list of int) { return $xs; }
		`,
		"main.j": `
			use io;
			import "./m.j" as m;
			def xs as list of int init [1, 2, 3];
			def ys as list of int init m.identity($xs);
			$xs[0] = 99;
			io.printf("%d %d", $ys[0], $xs[0]);
		`,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	// ys[0]=1 (independent copy), xs[0]=99 (mutated). If the return aliased,
	// ys[0] would read 99.
	if out != "1 99" {
		t.Fatalf("returned-borrow independence: got %q, want %q", out, "1 99")
	}
}

// A module whose borrowed argument is a module constant (the other backing a
// module value can share) must never be mutated - consts are deep-const, so this
// is a smoke that the borrow path leaves the const intact across repeated calls.
func TestBorrowModuleConstArgIntact(t *testing.T) {
	out, err := runModuleMain(t, map[string]string{
		"m.j": `
			def const BASE as list of int init [10, 20, 30];
			export func at(xs as list of int, i as int) { return $xs[$i]; }
			export func probe() {
				return at(BASE, 0) + at(BASE, 1) + at(BASE, 2) + at(BASE, 0);
			}
		`,
		"main.j": `
			use io;
			import "./m.j" as m;
			io.printf("%d", m.probe());
		`,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != "70" || strings.Contains(out, "err") {
		t.Fatalf("borrowed const arg: got %q, want %q", out, "70")
	}
}

// A module function that calls into another module borrows its read-only
// parameters only when that callee provably cannot re-enter the host. Here the
// argument aliases a host global that host code mutates: through b.poke (which
// reaches meta.callMain) and through b.call (which runs a func value) the
// parameter must keep its value as at the call, while b.echo (which cannot
// re-enter) leaves nothing that could change it.
func TestBorrowAcrossModuleCallKeepsCopySemantics(t *testing.T) {
	out := runModuleMainAll(t, map[string]string{
		"b.j": `
			use meta;
			export func poke() { meta.callMain("bump"); return 0; }
			export func call(f as func) { return $f(); }
			export func echo(s as string) { return $s; }
		`,
		"a.j": `
			import "./b.j" as b;
			export func viaPoke(xs as list of int) { b.poke(); return $xs[0]; }
			export func viaCall(xs as list of int, f as func) { b.call($f); return $xs[0]; }
			export func viaEcho(xs as list of int) { b.echo("x"); return $xs[0]; }
		`,
		"main.j": `
			use io;
			import "./a.j" as a;
			def g as list of int init [1, 2, 3];
			func bump() { $g[0] = $g[0] + 100; return 0; }
			io.printf("%d %d ", a.viaPoke($g), $g[0]);
			io.printf("%d %d ", a.viaCall($g, bump), $g[0]);
			io.printf("%d", a.viaEcho($g));
		`,
	})
	if out != "1 101 101 201 201" {
		t.Fatalf("got %q, want %q", out, "1 101 101 201 201")
	}
}

// M30.8: a function that only reads its argument and ranks with a named,
// non-writing key borrows that argument even when the file holds a mutable
// global. Before, any callback builtin made it copy: 200 calls over a
// 2000-element list allocated about 700 MiB.
func TestBorrowThroughNamedCallback(t *testing.T) {
	const src = `
use lists;
def unused as int init 0;
def struct P { name as string, score as int, tags as list of string };
func negKey(x as int) { return 0 - $x; }
func best(ps as list of P) {
    def order as list of int init lists.sortBy([3, 1, 2], negKey);
    return $ps[$order[0] - 1].score;
}
func run() {
    def ps as list of P init [];
    for (def k in 0..2000) {
        $ps[] = P{name: "p{$k}", score: $k, tags: ["a", "b", "c"]};
    }
    def sum as int init 0;
    for (def k in 0..200) { $sum = $sum + best($ps); }
    return $sum;
}
run();`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := runAllLibs(t, src); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 32<<20 {
		t.Errorf("allocated %d MiB, want under 32 (the argument is copied per call)", got>>20)
	}
}
