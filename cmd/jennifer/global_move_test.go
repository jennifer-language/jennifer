// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"path/filepath"
	"testing"
	"time"
)

// A top-level `$v = f($v)` moves $v, a live global. A module loaded by
// plugin.load after that was decided can start a task that calls back into the
// program: from then on the call must copy, or the task reads a half-written
// value (a map: a fatal "concurrent map read and map write").
func TestTopMoveStopsAfterPluginLoad(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"later.j": `use task;
export func later(f as func, n as int) {
    return spawn {
        def bad as int init 0;
        for (def i in 0..$n) {
            def r as list of int init $f($i);
            def a as int init 0;
            for (def x in $r) { $a = $a + $x; }
            if ($a % 1000 != 0) { $bad = $bad + 1; }
        }
        return $bad;
    };
}
`,
		"main.j": `use plugin; use task; use lists;
def v as list of int init lists.replicate([1], 1000);
func readV(i as int) { return $v; }
func bump(a as list of int) {
    for (def i in 0..len($a)) { $a[$i] = $a[$i] + 1; }
    return $a;
}
$v = bump($v);
def later as func init plugin.function(plugin.load("./later.j"), "later");
def t as task of int init $later(readV, 200);
for (def k in 0..200) { $v = bump($v); }
def torn as int init task.wait($t);
if ($torn != 0) { throw Error{kind: "torn", message: "{$torn} torn reads"}; }
if ($v[999] != 202) { throw Error{kind: "lost", message: "{$v[999]}"}; }
`,
	})
	if code, stderr := runFileWithin(t, filepath.Join(dir, "main.j"), 60*time.Second); code != 0 {
		t.Errorf("exit %d: %s", code, stderr)
	}
}

// `$g = Node{kids: [$g, f()]}` moves the global $g into the literal. An f that
// writes $g in place must not change the element already evaluated, whatever
// the literal, the nesting and the way f is reached.
func TestGlobalLiteralMoveKeepsEvaluatedValue(t *testing.T) {
	dir := writeFiles(t, map[string]string{"main.j": `use lists;
def struct Node { v as int, kids as list of Node };
def g as Node;
def xs as list of list of int;
def m as map of string to list of int;
func reset() { $g = Node{v: 1, kids: []}; return; }
func touch() { $g.v = 99; return Node{v: 5, kids: []}; }
func deep() { return touch(); }
func each(n as int) { return touch(); }
func want(name as string, got as int) {
    if ($got != 1) { throw Error{kind: "changed", message: "{$name}: {$got}, want 1"}; }
    return;
}
reset(); $g = Node{v: 2, kids: [$g, touch()]};              want("direct", $g.kids[0].v);
reset(); $g = Node{v: 2, kids: [$g, deep()]};               want("through a call", $g.kids[0].v);
reset(); $g = Node{v: 2, kids: [Node{v: 3, kids: [$g]}, touch()]}; want("nested", $g.kids[0].kids[0].v);
reset(); $g = Node{v: 2, kids: [$g, lists.map([1], each)[0]]}; want("callback", $g.kids[0].v);
def f as func init touch;
reset(); $g = Node{v: 2, kids: [$g, $f()]};                 want("func value", $g.kids[0].v);
func inMethod() { $g = Node{v: 2, kids: [$g, touch()]}; return; }
reset(); inMethod();                                        want("in a function", $g.kids[0].v);
func grow() { $xs[0][0] = 99; return [7]; }
$xs = [[1]]; def ys as list of list of list of int init [$xs, [grow()]]; want("other target", $ys[0][0][0]);
# No write to $g in the literal: still a value of its own.
func other() { return Node{v: 5, kids: []}; }
reset(); $g = Node{v: 2, kids: [$g, other()]}; $g.v = 50;   want("no write", $g.kids[0].v);
`})
	if code, stderr := runFileWithin(t, filepath.Join(dir, "main.j"), 20*time.Second); code != 0 {
		t.Errorf("exit %d: %s", code, stderr)
	}
}

// A module function that cannot re-enter the program does not stop the move of
// a global into a literal, one that calls back does; once a loaded module may
// re-enter, the literal copies and the allocation budget charges the copy.
func TestGlobalLiteralMoveCharge(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"later.j": `export func later(f as func) { return spawn { return $f(); }; }
`,
		"h.j": `export func pure(n as int) { return $n + 1; }
export func call(f as func) { return $f(); }
`,
		"main.j": `use plugin; use task; use lists;
import "./h.j";
def struct N { n as int, xs as list of int, kids as list of N };
def g as N init N{n: 0, xs: lists.replicate([1], 50000), kids: []};
func charged(since as int) { return task.allocatedBytes() - $since; }
task.setAllocBudget(1000000000);
def a as int init task.allocatedBytes();
for (def i in 0..20) { $g = N{n: h.pure($i), xs: [], kids: [$g]}; }
def moved as int init charged($a);
if ($moved > 100000) { throw Error{kind: "copied", message: "{$moved} bytes"}; }

def struct Q { kids as list of Q, n as int };
def q as Q init Q{kids: [], n: 1};
func touchQ() { $q.n = 99; return 5; }
$q = Q{kids: [$q], n: h.call(touchQ)};
if ($q.kids[0].n != 1) { throw Error{kind: "changed", message: "{$q.kids[0].n}, want 1"}; }

def later as func init plugin.function(plugin.load("./later.j"), "later");
$a = task.allocatedBytes();
for (def i in 0..20) { $g = N{n: 1, xs: [], kids: [$g]}; }
def copied as int init charged($a);
if ($copied < 5000000) { throw Error{kind: "uncharged", message: "{$copied} bytes"}; }
`,
	})
	if code, stderr := runFileWithin(t, filepath.Join(dir, "main.j"), 60*time.Second); code != 0 {
		t.Errorf("exit %d: %s", code, stderr)
	}
}
