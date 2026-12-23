// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

// M32.38: a top-level `$v = f(..., $v, ...)` hands `$v` to f by move when
// nothing can read or write the global `$v` while f runs. The value-semantics
// cases pin what a copy-everywhere implementation prints.

import (
	"runtime"
	"testing"
)

// 20,000 appends through a mutate-and-return helper at top level copy the
// list once in total, not once per call (about 1.6 GB of copies).
func TestTopLevelMoveAppendIsLinear(t *testing.T) {
	const src = `
func add(xs as list of int, v as int) as list of int {
    $xs[] = $v;
    return $xs;
}
def xs as list of int init [];
for (def i in 0..20000) {
    $xs = add($xs, $i);
}
io.printf("%d %d\n", len($xs), $xs[19999]);`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out, err := runInPlace(t, src)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if out != "20000 19999\n" {
		t.Errorf("output %q", out)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 64<<20 {
		t.Errorf("allocated %d MiB, want under 64", got>>20)
	}
}

func TestTopLevelMoveValueSemantics(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"a callee that reads the global sees the old value", `
def xs as list of int init [1, 2];
func peek() as int { return $xs[0]; }
func bump(a as list of int) as list of int {
    $a[0] = 99;
    io.printf("%d ", peek());
    return $a;
}
$xs = bump($xs);
io.printf("%a\n", $xs);`, "1 [99, 2]\n"},
		{"a callee that writes the global writes its own copy", `
def xs as list of int init [1, 2];
func clobber() { $xs[1] = 7; }
func bump(a as list of int) as list of int {
    $a[0] = 99;
    clobber();
    io.printf("%a ", $a);
    return $a;
}
$xs = bump($xs);
io.printf("%a\n", $xs);`, "[99, 2] [99, 2]\n"},
		{"another argument that writes the global", `
def xs as list of int init [1, 2];
func clobber() as int { $xs[0] = 5; return 0; }
func keep(a as list of int, n as int) as list of int { return $a; }
$xs = keep($xs, clobber());
io.printf("%a\n", $xs);`, "[1, 2]\n"},
		{"inside a try the catch sees the old value", `
def xs as list of int init [1, 2];
func boom(a as list of int) as list of int {
    $a[0] = 99;
    throw Error{kind: "x", message: "boom"};
}
try {
    $xs = boom($xs);
} catch (e) {
    io.printf("%a\n", $xs);
}`, "[1, 2]\n"},
		{"a top-level defer sees the old value", `
def xs as list of int init [1, 2];
func report() { io.printf("%a\n", $xs); }
func boom(a as list of int) as list of int {
    $a[0] = 99;
    throw Error{kind: "x", message: "boom"};
}
defer report();
$xs = boom($xs);`, "[1, 2]\n"},
		{"a callee whose callback reads the global", `
def xs as list of int init [1, 2];
func first(n as int) as int { return $xs[0] + $n; }
func bump(a as list of int) as list of int {
    $a[0] = 99;
    io.printf("%a ", lists.map([0], first));
    return $a;
}
$xs = bump($xs);
io.printf("%a\n", $xs);`, "[1] [99, 2]\n"},
		{"a callee that spawns a task reading the global", `
def xs as list of int init [1, 2];
func bump(a as list of int) as list of int {
    $a[0] = 99;
    def t as task of int init spawn { return $xs[0]; };
    io.printf("%d ", task.wait($t));
    return $a;
}
$xs = bump($xs);
io.printf("%a\n", $xs);`, "1 [99, 2]\n"},
		{"a func-value call copies", `
def xs as list of int init [1, 2];
func peek() as int { return $xs[0]; }
func bump(a as list of int) as list of int {
    $a[0] = 99;
    io.printf("%d ", peek());
    return $a;
}
def g as func init bump;
$xs = $g($xs);
io.printf("%a\n", $xs);`, "1 [99, 2]\n"},
		{"a parameter named like the global is not the global", `
def xs as list of int init [1, 2];
func bump(xs as list of int) as list of int {
    $xs[0] = 99;
    return $xs;
}
$xs = bump($xs);
io.printf("%a\n", $xs);`, "[99, 2]\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := runInPlace(t, c.src)
			if err != nil && c.name != "a top-level defer sees the old value" {
				t.Fatal(err)
			}
			if out != c.want {
				t.Errorf("output %q, want %q", out, c.want)
			}
		})
	}
}
