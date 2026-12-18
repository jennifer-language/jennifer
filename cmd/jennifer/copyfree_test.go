// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// The value-semantics rows of the benchmark's frozen suites v3 and v4 timed a
// pattern whose cost is one full copy of a large value per call when the
// interpreter copies, and nearly nothing when it borrows or writes in place.
// Their rows now round to 0 ms, so a timing cannot show a regression; the
// bytes allocated per call can (M32.24). Each case runs its pattern at two
// call counts in one program shape; the difference, divided by the extra
// calls, is what one call allocates. A copy of the 10,000-cell value is
// well over copyBytes; a call that does not copy stays far below it.

// copyBytes: a 10,000-element list of int is about 160 KB to copy; anything
// a non-copying call allocates (a frame, a small result) is under 1 KB.
const copyBytes = 8 << 10

// copyFreePrelude is the shared setup: the Grid / Unit / Matrix values the
// benchmark rows move around, and a mutable global, as benchmark.j has (the
// borrow analysis treats a program with mutable globals more carefully).
const copyFreePrelude = `
import "./tree.j" as btree;
use lists;
def struct Grid { width as int, cells as list of int };
def struct Pos { x as int, y as int };
def struct Unit { id as int, pos as Pos, hp as int };
def struct Matrix { rows as list of list of int };
def ticks as int init 0;
func newGrid(n as int) as Grid {
    def cells as list of int init [];
    for (def i in 0..$n) { $cells[] = 0; }
    return Grid{width: 100, cells: $cells};
}
func newRows(r as int, c as int) as list of list of int {
    def rows as list of list of int init [];
    for (def i in 0..$r) {
        def row as list of int init [];
        for (def j in 0..$c) { $row[] = 0; }
        $rows[] = $row;
    }
    return $rows;
}
func gridSet(g as Grid, i as int, v as int) as Grid { $g.cells[$i] = $v; return $g; }
func gridCell(g as Grid, i as int) as int { return $g.cells[$i]; }
func appendTo(xs as list of int, v as int) as list of int { $xs[] = $v; return $xs; }
func rowsCell(rows as list of list of int, r as int, c as int) as int { return $rows[$r][$c]; }
func matrixCell(m as Matrix, r as int, c as int) as int { return $m.rows[$r][$c]; }
func negKey(x as int) as int { return 0 - $x; }
func gridCellRanked(g as Grid, i as int) as int {
    def ranked as list of int init lists.sortBy([3, 1, 2], negKey);
    return $g.cells[$i] + $ranked[0] - 3;
}
`

// copyFreeCases are the v3 / v4 rows, as a loop body run CALLS times inside
// run(); wantCopy marks the control, which must copy.
var copyFreeCases = []struct {
	name     string
	setup    string
	body     string
	wantCopy bool
}{
	{"v3 owned update", "def g as Grid init newGrid(10000);", "$g = gridSet($g, $k % 10000, 1);", false},
	{"v3 borrowed read", "def g as Grid init newGrid(10000); def s as int init 0;", "$s = $s + gridCell($g, 7);", false},
	{"v3 list append helper", "def xs as list of int init newGrid(10000).cells;", "$xs = appendTo($xs, $k);", false},
	{"v3 nested field write",
		"def units as list of Unit init []; for (def i in 0..10000) { $units[] = Unit{id: $i, pos: Pos{x: 0, y: $i}, hp: 100}; }",
		"$units[$k % 10000].pos.x = $units[$k % 10000].pos.x + 1;", false},
	{"v4 nested read param", "def rows as list of list of int init newRows(100, 100); def s as int init 0;",
		"$s = $s + rowsCell($rows, 3, 4);", false},
	{"v4 wrapped read", "def m as Matrix init Matrix{rows: newRows(100, 100)}; def s as int init 0;",
		"$s = $s + matrixCell($m, 3, 4);", false},
	{"v4 sortBy callee", "def g as Grid init newGrid(10000); def s as int init 0;",
		"$s = $s + gridCellRanked($g, 7); $ticks = $ticks + 1;", false},
	{"v4 module handle call", "def t as btree.Tree init btree.chain(2000); def s as int init 0;",
		`if (btree.has($t, "n{$k}")) { $s = $s + 1; }`, false},
	// The control: a snapshot kept alive across a write must copy, so the
	// measurement is shown to see a copy when there is one.
	{"control: snapshot across a write", "def g as Grid init newGrid(10000); def kept as int init 0;",
		"def snap as Grid init $g; $g.cells[$k % 10000] = $k; $kept = $kept + $snap.cells[0];", true},
}

// allocatedBy runs src (a program) and returns the bytes the run allocated.
func allocatedBy(t *testing.T, dir, src string) uint64 {
	t.Helper()
	path := filepath.Join(dir, "copyfree.j")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	if code := runFile(path, nil, ""); code != 0 {
		t.Fatalf("program exited %d:\n%s", code, src)
	}
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestValueRowsDoNotCopy(t *testing.T) {
	tree, err := os.ReadFile("../../bench/tree.j")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tree.j"), tree, 0o644); err != nil {
		t.Fatal(err)
	}
	const few, many = 20, 420
	for _, c := range copyFreeCases {
		t.Run(c.name, func(t *testing.T) {
			prog := func(calls int) string {
				return copyFreePrelude + "func run() {\n" + c.setup + "\nfor (def k in 0.." +
					strconv.Itoa(calls) + ") {\n" + c.body + "\n}\n}\nrun();\n"
			}
			// Twice each, the smaller result kept, so a stray allocation of
			// the test framework does not count.
			measure := func(calls int) uint64 {
				a, b := allocatedBy(t, dir, prog(calls)), allocatedBy(t, dir, prog(calls))
				return min(a, b)
			}
			lo, hi := measure(few), measure(many)
			per := int64(0)
			if hi > lo {
				per = int64(hi-lo) / (many - few)
			}
			if c.wantCopy && per < copyBytes {
				t.Fatalf("%d bytes per call; the control must copy (over %d): the measurement sees no copy", per, copyBytes)
			}
			if !c.wantCopy && per >= copyBytes {
				t.Fatalf("%d bytes per call, a copy of the large value: the row this guards regressed\n%s",
					per, strings.TrimSpace(c.body))
			}
			t.Logf("%d bytes per call", per)
		})
	}
}
