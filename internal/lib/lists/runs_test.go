// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package listslib

import (
	"math"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// TestRuns: maximal runs of equal neighbours, in order, for the empty list,
// one element, all equal, alternating, string and struct elements; the runs
// bind as list of list of T and concatenate back to the input, which is not
// changed.
func TestRuns(t *testing.T) {
	got := runLists(t, `
use io;
use lists;
def struct P {
    x as int,
    y as int
};
func show(groups as list of list of int) as string {
    def out as string init "";
    for (def r in $groups) {
        if (not ($out == "")) {
            $out = $out + " ";
        }
        def items as string init "";
        for (def x in $r) {
            if (not ($items == "")) {
                $items = $items + ",";
            }
            $items = $items + "{$x}";
        }
        $out = $out + "[" + $items + "]";
    }
    return $out;
}
def empty as list of int init [];
io.printf("%d\n", len(lists.runs($empty)));
io.printf("%s\n", show(lists.runs([7])));
io.printf("%s\n", show(lists.runs([4, 4, 4, 4])));
io.printf("%s\n", show(lists.runs([1, 2, 1, 2])));
def xs as list of int init [1, 1, 2, 3, 3, 3, 1];
def rs as list of list of int init lists.runs($xs);
io.printf("%s | %d\n", show($rs), len($xs));
def back as list of int init [];
for (def r in $rs) {
    $back = lists.concat($back, $r);
}
io.printf("%t\n", $back == $xs);
def words as list of list of string init lists.runs(["a", "a", "a", "b", "c", "c", "d", "a", "a"]);
def enc as string init "";
for (def r in $words) {
    $enc = $enc + "{len($r)}" + $r[0];
}
io.printf("%s\n", $enc);
def ps as list of list of P init lists.runs([P{x: 1, y: 2}, P{x: 1, y: 2}, P{x: 2, y: 1}]);
io.printf("%d %d %d %d\n", len($ps), len($ps[0]), len($ps[1]), $ps[1][0].x);
def nested as list of list of list of int init lists.runs([[1], [1], [], [1]]);
io.printf("%d %d\n", len($nested), len($nested[0]));
`)
	want := "0\n" +
		"[7]\n" +
		"[4,4,4,4]\n" +
		"[1] [2] [1] [2]\n" +
		"[1,1] [2] [3,3,3] [1] | 7\n" +
		"true\n" +
		"3a1b2c1d2a\n" +
		"2 2 1 2\n" +
		"3 2\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestRunsMixedNumbers: == is the equality, so 1 and 1.0 share a run and
// every NaN is a run of its own; a non-list and a wrong arity are errors.
func TestRunsMixedNumbers(t *testing.T) {
	xs := genericList([]runtime.Value{
		runtime.IntVal(1), runtime.FloatVal(1.0), runtime.IntVal(2),
		runtime.FloatVal(math.NaN()), runtime.FloatVal(math.NaN()),
	})
	r := okCall(t, runsFn, xs)
	if n := len(r.List()); n != 4 {
		t.Fatalf("len = %d, want 4 ([1, 1.0] [2] [NaN] [NaN]): %s", n, r.Display())
	}
	if n := len(r.List()[0].List()); n != 2 {
		t.Errorf("first run has %d elements, want 2", n)
	}
	errCall(t, "runs(non-list)", runsFn, runtime.IntVal(1))
	errCall(t, "runs() arity", runsFn)
}

// TestRunsAppendStaysInRun: the runs share one backing slice; an append to
// one run must not write into the next.
func TestRunsAppendStaysInRun(t *testing.T) {
	got := runLists(t, `
use io;
use lists;
def rs as list of list of int init lists.runs([1, 1, 2, 2]);
def a as list of int init $rs[0];
$a[] = 9;
$rs[0][] = 8;
io.printf("%d %d %d %d %d\n", len($rs[0]), $rs[0][2], $rs[1][0], len($rs[1]), len($a));
`)
	if want := "3 8 2 2 3\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestRunsLinear: a million elements, total length preserved, in linear time
// (one Equal per neighbour pair).
func TestRunsLinear(t *testing.T) {
	vs := make([]int64, 1_000_000)
	for i := range vs {
		vs[i] = int64(i / 3)
	}
	start := time.Now()
	r := okCall(t, runsFn, intList(vs...))
	if d := time.Since(start); d > testslow.Scale(3*time.Second*raceScale) {
		t.Fatalf("lists.runs on 1,000,000 elements took %v, want well under 3 s", d)
	}
	runs := r.List()
	if len(runs) != 333_334 {
		t.Fatalf("%d runs, want 333334", len(runs))
	}
	total := 0
	for _, run := range runs {
		total += len(run.List())
	}
	if total != len(vs) {
		t.Errorf("total length %d, want %d", total, len(vs))
	}
}
