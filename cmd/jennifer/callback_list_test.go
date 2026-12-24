// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"path/filepath"
	"testing"
	"time"
)

// A `lists` callback function works on the list its argument had when the call
// started. A callback that writes that global in place must not change the
// elements still to come, whatever the function, the way the callback is given
// and the path the list takes from the global.
func TestListsCallbackWritesItsList(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"m.j": `use lists; use meta;
export func apply(xs as list of int, f as func(int) as int) { return lists.map($xs, $f); }
export func host(f as func(int) as int) { return lists.map(meta.callMain("getG"), $f); }
export func poke(x as int) { meta.callMain("write"); return $x; }
`,
		"main.j": `use lists; use task; use convert;
import "./m.j" as m;
def struct S { xs as list of int };
def g as list of int;
def s as S;
def nn as list of list of int;
func reset() { $g = [1, 2, 3]; $s = S{xs: [1, 2, 3]}; $nn = [[1], [2], [3]]; return null; }
func write() { $g[2] = 99; $s.xs[2] = 99; $nn[2][0] = 99; return null; }
func getG() { return $g; }
func same(x as int) { write(); return $x; }
func yes(x as int) { write(); return true; }
func is99(x as int) { write(); return $x == 99; }
func not99(x as int) { write(); return $x != 99; }
func add(a as int, x as int) { write(); return $a + $x; }
func down(a as int, b as int) { write(); return $b - $a; }
func head(x as list of int) { write(); return $x[0]; }
func viaParam(xs as list of int) { return lists.map($xs, same); }
func check(name as string, got as string, want as string) {
    if ($got != $want) { throw Error{kind: "wrong", message: "{$name}: {$got}, want {$want}"}; }
    reset();
    return null;
}
def held as func(int) as int init same;
def mapper as func init lists.map;
reset();
check("map", convert.toString(lists.map($g, same)), "[1, 2, 3]");
check("filter", convert.toString(lists.filter($g, yes)), "[1, 2, 3]");
check("reduce", convert.toString(lists.reduce($g, add, 0)), "6");
check("find", convert.toString(lists.find($g, func(x as int) { write(); return $x > 2; })), "3");
check("any", convert.toString(lists.any($g, is99)), "false");
check("all", convert.toString(lists.all($g, not99)), "true");
check("sortBy", convert.toString(lists.sortBy($g, same)), "[1, 2, 3]");
check("sortWith", convert.toString(lists.sortWith($g, down)), "[3, 2, 1]");
check("field", convert.toString(lists.map($s.xs, same)), "[1, 2, 3]");
check("nested", convert.toString(lists.map($nn, head)), "[1, 2, 3]");
check("call result", convert.toString(lists.map(getG(), same)), "[1, 2, 3]");
check("literal", convert.toString(lists.map($g, func(x as int) { $g[2] = 99; return $x; })), "[1, 2, 3]");
check("variable", convert.toString(lists.map($g, $held)), "[1, 2, 3]");
check("parameter", convert.toString(viaParam($g)), "[1, 2, 3]");
check("func value", convert.toString($mapper($g, same)), "[1, 2, 3]");
check("spawn", convert.toString(task.wait(spawn { return lists.map($g, same); })), "[1, 2, 3]");
check("module", convert.toString(m.apply($g, same)), "[1, 2, 3]");
check("module, host list", convert.toString(m.host(same)), "[1, 2, 3]");
check("module callback", convert.toString(lists.map($g, m.poke)), "[1, 2, 3]");
`,
	})
	if code, stderr := runFileWithin(t, filepath.Join(dir, "main.j"), 60*time.Second); code != 0 {
		t.Errorf("exit %d: %s", code, stderr)
	}
}
