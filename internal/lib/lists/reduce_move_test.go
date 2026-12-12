// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package listslib

import (
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// TestReduceAccumulatorAliasing: reduce moves its own copy of init into the
// callback, so the callback never aliases the caller's init, a global it
// stores the accumulator in, or a global it returns.
func TestReduceAccumulatorAliasing(t *testing.T) {
	src := `
use io;
use lists;
def g as list of int init [100];
func add(acc as list of int, x as int) as list of int {
    $acc[] = $x;
    return $acc;
}
func keepFirst(acc as list of int, x as int) as list of int {
    if (len($acc) == 1) {
        $g = $acc;
    }
    $acc[0] = $x;
    $acc[] = $x;
    return $acc;
}
func mix(acc as list of int, x as int) as list of int {
    $acc[0] = $x;
    $g[] = $x;
    return $g;
}
def start as list of int init [0];
def r as list of int init lists.reduce([1, 2, 3], add, $start);
io.printf("%v %v\n", $start, $r);
$r = lists.reduce([1, 2, 3], keepFirst, $start);
io.printf("%v %v %v\n", $start, $r, $g);
$g = [100];
$r = lists.reduce([1, 2, 3], mix, $start);
io.printf("%v %v %v\n", $start, $r, $g);
`
	want := "[0] [0, 1, 2, 3]\n" +
		"[0] [3, 1, 2, 3] [0]\n" +
		"[0] [100, 1, 2, 3] [100, 1, 2, 3]\n"
	if got := runLists(t, src); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestReduceBuildsListLinearly: a reduce that grows a list does not copy the
// accumulator per element. 20,000 appends took about 20 s when it did.
func TestReduceBuildsListLinearly(t *testing.T) {
	src := `
use io;
use lists;
func add(acc as list of int, x as int) as list of int {
    $acc[] = $x;
    return $acc;
}
def xs as list of int init [];
for (def i in 0..20000) {
    $xs[] = $i;
}
def r as list of int init lists.reduce($xs, add, []);
io.printf("%d %d\n", len($r), $r[19999]);
`
	start := time.Now()
	got := runLists(t, src)
	if got != "20000 19999\n" {
		t.Errorf("got %q", got)
	}
	if d := time.Since(start); d > testslow.Scale(3*time.Second*raceScale) {
		t.Errorf("20,000-element reduce took %v, want well under 3 s", d)
	}
}
