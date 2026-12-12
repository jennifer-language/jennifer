// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

// M31.28: `return f(..., $v, ...)` hands `$v` to f by move, as
// `$v = f(..., $v, ...)` does. The value-semantics cases pin what a
// copy-everywhere implementation prints.

import (
	"runtime"
	"testing"
)

// A chain of 1,000 mutate-and-return tail calls over a 10,000-element list
// copies the list once, at the chain's entry. Before, every link copied it:
// about 1,000 copies.
func TestReturnMoveChainDoesNotCopy(t *testing.T) {
	const src = `
func step(v as list of int, n as int) as list of int {
    $v[$n] = $n;
    if ($n == 0) {
        return $v;
    }
    return step($v, $n - 1);
}
func run() {
    def xs as list of int init [];
    for (def k in 0..10000) { $xs[] = 0; }
    def ys as list of int init step($xs, 999);
    io.printf("%d %d %d\n", $ys[999], $ys[1], $xs[999]);
}
run();`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out, err := runInPlace(t, src)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if out != "999 1 0\n" {
		t.Errorf("output %q, want %q", out, "999 1 0\n")
	}
	// One copy of the list is under 1 MiB; 1,000 are hundreds of MiB.
	if got := after.TotalAlloc - before.TotalAlloc; got > 40<<20 {
		t.Errorf("allocated %d MiB, want under 40", got>>20)
	}
}

func TestReturnMoveValueSemantics(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"the caller keeps its own value", `
func set(v as list of int, k as int) as list of int { $v[0] = $k; return $v; }
func fwd(v as list of int) as list of int { $v[1] = 7; return set($v, 5); }
func run() {
    def a as list of int init [1, 2];
    def b as list of int init fwd($a);
    io.printf("%a %a\n", $a, $b);
}
run();`, "[1, 2] [5, 7]\n"},

		{"a throwing callee leaves a caller's try its own copy", `
func boom(v as list of int) as list of int {
    $v[0] = 99;
    throw Error{kind: "x", message: "m"};
}
func fwd(v as list of int) as list of int { $v[1] = 5; return boom($v); }
func run() {
    def a as list of int init [1, 2];
    try {
        $a = fwd($a);
    } catch (e) {
        io.printf("%a\n", $a);
    }
}
run();`, "[1, 2]\n"},

		{"a try around the return reads the local", `
func boom(v as list of int) as list of int {
    $v[0] = 99;
    throw Error{kind: "x", message: "m"};
}
func fwd(v as list of int) as list of int {
    $v[1] = 5;
    try {
        return boom($v);
    } catch (e) {
        return $v;
    }
}
func run() { io.printf("%a\n", fwd([1, 2])); }
run();`, "[1, 5]\n"},

		{"a deferred call keeps the value it was given", `
func show(v as list of int) { io.printf("deferred %a\n", $v); }
func set(v as list of int) as list of int { $v[0] = 9; return $v; }
func fwd(v as list of int) as list of int {
    $v[1] = 5;
    defer show($v);
    return set($v);
}
func run() { io.printf("%a\n", fwd([1, 2])); }
run();`, "deferred [1, 5]\n[9, 5]\n"},

		{"a builtin changes the returned local in place", `
func grow(v as list of int) as list of int {
    $v[0] = 3;
    return lists.push($v, 4);
}
func run() {
    def a as list of int init [1];
    def b as list of int init grow($a);
    io.printf("%a %a\n", $a, $b);
}
run();`, "[1] [3, 4]\n"},

		// A borrowed binding aliasing the local keeps the value it had: the
		// local is not moved into the callee, which could change the backing
		// the binding reads.
		{"a borrowed def of the local", `
func f(xs as list of int, ys as list of int) as list of int { $xs[0] = 99; return $ys; }
func h() as list of int {
    def v as list of int init [1, 2];
    def w as list of int init $v;
    return f($v, $w);
}
io.printf("%a\n", h());`, "[1, 2]\n"},

		{"a borrowed def in a branch", `
func f(xs as list of int, ys as list of int) as list of int { $xs[0] = 99; return $ys; }
func h(p as int) as list of int {
    def v as list of int init [1, 2];
    def w as list of int init $v;
    if ($p == 1) { return f($v, $w); }
    return $w;
}
io.printf("%a\n", h(1));`, "[1, 2]\n"},

		{"a borrowed def of an element", `
func f(xs as list of list of int, ys as list of int) as list of int { $xs[0][0] = 99; return $ys; }
func h() as list of int {
    def v as list of list of int init [[1, 2]];
    def e as list of int init $v[0];
    return f($v, $e);
}
io.printf("%a\n", h());`, "[1, 2]\n"},

		{"a for-each over the local", `
func f(xs as list of list of int, ys as list of int) as list of int { $xs[0][0] = 99; return $ys; }
func h() as list of int {
    def v as list of list of int init [[1, 2]];
    for (def e in $v) { return f($v, $e); }
    return [];
}
io.printf("%a\n", h());`, "[1, 2]\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runInPlace(t, tc.src)
			if err != nil {
				t.Fatal(err)
			}
			if out != tc.want {
				t.Errorf("got %q, want %q", out, tc.want)
			}
		})
	}
}
