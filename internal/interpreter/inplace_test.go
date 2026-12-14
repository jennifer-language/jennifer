// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

// Value-semantics tests for in-place updates (M30.29): in
// `$v = lib.f(..., $v, ...)` a builtin registered with
// RegisterNamespacedInPlace changes `$v`'s value instead of copying it. Each
// case pins what a copy-everywhere implementation prints, so a handed-over
// value that something else could still see shows up as a wrong output.

import (
	"bytes"
	"runtime"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	binarylib "jennifer-lang.dev/jennifer/internal/lib/binary"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	listslib "jennifer-lang.dev/jennifer/internal/lib/lists"
	mapslib "jennifer-lang.dev/jennifer/internal/lib/maps"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	"jennifer-lang.dev/jennifer/internal/parser"
)

func runInPlace(t *testing.T, src string) (string, error) {
	t.Helper()
	prog, err := parser.Parse("use io; use binary; use lists; use maps; use task;\n" + src)
	if err != nil {
		return "", err
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	binarylib.Install(in)
	listslib.Install(in)
	mapslib.Install(in)
	tasklib.Install(in)
	runErr := in.Run(prog)
	return buf.String(), runErr
}

func TestInPlaceValueSemantics(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"top level: set, concat, push, delete", `
def b as bytes init binary.make(4);
$b = binary.setUint("le", $b, 0, 258, 2);
$b = binary.concat($b, binary.make(2, 7));
def xs as list of int init [1];
$xs = lists.push($xs, 2);
def m as map of string to int init {"a": 1, "b": 2, "c": 3};
$m = maps.delete($m, "b");
io.printf("%d %a %a %d\n", binary.readUint("le", $b, 0, 2), $xs, $m, len($b));`,
			"258 [1, 2] {a: 1, c: 3} 6\n"},

		{"an alias taken before the call keeps the old value", `
def b as bytes init binary.make(4);
def keep as bytes init $b;
$b = binary.setUint("le", $b, 0, 9, 1);
def xs as list of int init [1];
def ys as list of int init $xs;
$xs = lists.push($xs, 2);
def m as map of string to int init {"a": 1, "b": 2};
def n as map of string to int init $m;
$m = maps.delete($m, "a");
io.printf("%d %d %a %a %a %a\n", $b[0], $keep[0], $xs, $ys, $m, $n);`,
			"9 0 [1, 2] [1] {b: 2} {a: 1, b: 2}\n"},

		{"a spawn launched before the call sees the old value", `
def b as bytes init binary.make(4);
def t as task of int init spawn { return $b[0]; };
$b = binary.setUint("le", $b, 0, 5, 1);
io.printf("%d %d\n", task.wait($t), $b[0]);`,
			"0 5\n"},

		{"a failing call in a try leaves the value unchanged", `
def b as bytes init binary.make(4, 1);
try {
    $b = binary.setUint("le", $b, 0, 300, 1);
} catch (e) {
    io.printf("caught %d\n", $b[0]);
}
def m as map of string to int init {"a": 1};
try {
    $m = maps.delete($m, "zz");
} catch (e) {
    io.printf("caught %a\n", $m);
}`,
			"caught 1\ncaught {a: 1}\n"},

		{"a caller's borrowed parameter aliasing the global", `
def g as bytes init binary.make(2);
func bump() { $g = binary.setUint("le", $g, 0, 7, 1); return 0; }
func peek(p as bytes) { bump(); return $p[0]; }
io.printf("%d %d\n", peek($g), $g[0]);`,
			"0 7\n"},

		{"a loop over the variable iterates the old value", `
def xs as list of int init [1, 2, 3];
for (def x in $xs) {
    $xs = lists.push($xs, $x * 10);
}
io.printf("%a\n", $xs);`,
			"[1, 2, 3, 10, 20, 30]\n"},

		{"a method local, a written parameter, in a try", `
func fill(p as bytes) {
    def x as bytes init binary.make(2);
    $x = binary.setUint("le", $x, 0, 513, 2);
    $p = binary.setUint("le", $p, 0, 1, 1);
    try {
        $x = binary.concat($x, $p);
    } catch (e) {
    }
    return binary.concat($x, $p);
}
def a as bytes init binary.make(2);
def r as bytes init fill($a);
io.printf("%d %d %d %d\n", len($r), binary.readUint("le", $r, 0, 2), $r[2], $a[0]);`,
			"6 513 1 0\n"},

		{"a field: an alias of the struct keeps the old value", `
def struct Box { buf as bytes, items as list of int, inner as Box2 };
def struct Box2 { buf as bytes };
def b as Box init Box{buf: binary.make(2), items: [1], inner: Box2{buf: binary.make(2)}};
def keep as Box init $b;
$b.buf = binary.setUint("le", $b.buf, 0, 7, 1);
$b.items = lists.push($b.items, 2);
$b.inner.buf = binary.concat($b.inner.buf, binary.make(1, 9));
io.printf("%d %a %d %d | %d %a %d\n", $b.buf[0], $b.items, len($b.inner.buf), $b.inner.buf[2],
    $keep.buf[0], $keep.items, len($keep.inner.buf));`,
			"7 [1, 2] 3 9 | 0 [1] 2\n"},

		{"a field in a method, through a written parameter", `
def struct Box { buf as bytes };
func fill(b as Box) {
    for (def k in 0..3) { $b.buf = binary.concat($b.buf, binary.make(1, $k)); }
    return $b;
}
def a as Box init Box{buf: binary.make(1, 5)};
def r as Box init fill($a);
io.printf("%d %d %d\n", len($r.buf), $r.buf[3], len($a.buf));`,
			"4 2 1\n"},

		{"repeated deletes keep lookups right", `
def m as map of string to int;
for (def k in 0..50) { $m["k{$k}"] = $k; }
for (def k in 0..50) {
    if ($k % 3 == 0) { $m = maps.delete($m, "k{$k}"); }
}
def sum as int init 0;
for (def k in 0..50) {
    if (maps.has($m, "k{$k}")) { $sum = $sum + $m["k{$k}"]; }
}
io.printf("%d %d\n", len($m), $sum);`,
			"33 817\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runInPlace(t, tc.src)
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if out != tc.want {
				t.Errorf("got %q\nwant %q", out, tc.want)
			}
		})
	}
}

// The cost of `$b = binary.setUint(...)` is O(change), not O(len($b)): 200
// writes into 4 MiB allocate far less than the 800 MiB the copies would.
func TestInPlaceUpdateDoesNotCopy(t *testing.T) {
	for _, src := range []string{`
def b as bytes init binary.make(4194304);
for (def k in 0..200) { $b = binary.setUint("le", $b, 8, $k, 4); }`, `
func run() {
    def b as bytes init binary.make(4194304);
    for (def k in 0..200) { $b = binary.setUint("le", $b, 8, $k, 4); }
    return 0;
}
run();`, `
def b as bytes;
for (def k in 0..200) { $b = binary.concat($b, binary.make(20000)); }`, `
def struct Box { buf as bytes };
def s as Box init Box{buf: binary.make(4194304)};
for (def k in 0..200) { $s.buf = binary.setUint("le", $s.buf, 8, $k, 4); }`} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, err := runInPlace(t, src); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		if got := after.TotalAlloc - before.TotalAlloc; got > 64<<20 {
			t.Errorf("allocated %d MiB, want under 64:%s", got>>20, src)
		}
	}
}

// The accumulator `$d = merge($d, x)` with `def out init $d` inside merge is
// O(1) per call in a function (M30.5): 2,000 calls on a growing list allocate
// far less than the ~100 MiB the per-call copies would.
func TestLastUseDefMoveDoesNotCopy(t *testing.T) {
	const src = `
def struct D { xs as list of int };
func merge(d as D, x as int) {
    def out as D init $d;
    $out.xs[] = $x;
    return $out;
}
func run() {
    def d as D init D{xs: []};
    for (def k in 0..2000) { $d = merge($d, $k); }
    return len($d.xs);
}
run();`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := runInPlace(t, src); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 16<<20 {
		t.Errorf("allocated %d MiB, want under 16", got>>20)
	}
}

// M30.2: a built list stored into a literal and appended on its last use, and
// a fresh struct literal appended, are stored without a copy. Copying, each
// round would copy the 2,000-point list twice (literal element, then append)
// and every appended point once: 293 MiB in all.
func TestLastUseMoveDoesNotCopy(t *testing.T) {
	const src = `
def struct Pt { x as float, y as float };
def struct Seg { points as list of Pt };
func build(n as int) {
    def pts as list of Pt init [];
    for (def k in 0..$n) { $pts[] = Pt{x: 1.0 * $k, y: 2.0}; }
    return $pts;
}
func run() {
    def segs as list of Seg init [];
    for (def k in 0..200) {
        def xs as list of Pt init build(2000);
        $segs[] = Seg{points: $xs};
    }
    return len($segs);
}
run();`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := runInPlace(t, src); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 160<<20 {
		t.Errorf("allocated %d MiB, want under 160 (building alone takes about 110)", got>>20)
	}
}

// M30.2: a cursor stepped as `$c = step($c)`, where step returns a new struct
// carrying the old one's table, hands the table on without a copy (the call
// takes $c by move, so the frame owns it). Copying, each step would copy the
// 5,000-string table, 2,000 times.
func TestReturnFieldMoveDoesNotCopy(t *testing.T) {
	const src = `
def struct Cur { names as list of string, at as int };
func step(c as Cur) {
    return Cur{names: $c.names, at: $c.at + 1};
}
func run() {
    def names as list of string init [];
    for (def k in 0..5000) { $names[] = "n{$k}"; }
    def c as Cur init Cur{names: $names, at: 0};
    for (def k in 0..2000) { $c = step($c); }
    return $c.at;
}
run();`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := runInPlace(t, src); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 32<<20 {
		t.Errorf("allocated %d MiB, want under 32", got>>20)
	}
}
