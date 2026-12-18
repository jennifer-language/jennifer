# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

# Suite v3 (value semantics), included by benchmark.j. FROZEN: its workloads and
# tunables never change once published (see the header of benchmark.j).
# Its report and data-row lines are wide, as in benchmark.j.
# lint-disable-file: L203

# --- Suite v3 tunables (value semantics) ---------------------------
# FROZEN together with the v3 workloads once v3 has reference numbers.
# Each v3 workload isolates one path of the value model: an owned update
# that may run in place, a copy that must happen, a borrowed read, a nested
# field write, and a spawn snapshot. VS_CELLS is a mid-sized buffer (a
# 100x100 grid, between an 80x24 and a 244x110 terminal) so a full copy is
# expensive enough to dominate a row whenever the interpreter makes one.
def const VS_CELLS as int init 10000; # cells in the Grid every row uses
def const VS_OWNED_CALLS as int init 20000; # $g = gridSet($g, ...) calls
def const VS_COPY_CALLS as int init 2000; # copy-then-write helper calls
def const VS_SNAPSHOT_REPS as int init 2000; # snapshot + write (forced detach)
def const VS_READ_CALLS as int init 20000; # read-only Grid parameter calls
def const VS_APPEND_CALLS as int init 10000; # $xs = appendTo($xs, v) calls
def const VS_UNITS as int init 1000; # structs in the nested-write list
def const VS_NESTED_PASSES as int init 50; # passes over every unit
def const VS_SPAWNS as int init 200; # tasks spawned over a captured Grid

# --- Suite v3 workloads (value semantics) -------------------------
# FROZEN with the v3 tunables once v3 has reference numbers. v1 and v2 are
# dominated by dispatch and Go-side compute, so they cannot show what the
# value model costs. These rows can: each one repeats a pattern real programs
# lean on (a draw call that returns the updated buffer, a game-state record
# rebuilt every tick) at a size where an unnecessary deep copy is the whole
# cost. Every row also checks its result, so a build that got faster by
# breaking copy semantics fails loudly instead of posting a better number.
# The workloads use only long-standing language features (no Error literal
# without a location, no struct literal with omitted fields), so an older
# interpreter can run this file and extend the series backwards.

# Grid is the large value every v3 row moves around: a struct whose list
# field is the expensive part to copy.
def struct Grid {
    width as int,
    cells as list of int
};

# Pos and Unit are a small record nested inside a list, for the
# nested-field-write row.
def struct Pos {
    x as int,
    y as int
};
def struct Unit {
    id as int,
    pos as Pos,
    hp as int
};

func newGrid(n as int) {
    def cells as list of int init [];
    def i as int init 0;
    while ($i < $n) {
        $cells[] = 0;
        $i = $i + 1;
    }
    return Grid{width: 100, cells: $cells};
}

# vsCheck stops the run when a v3 row computed the wrong answer, so the row's
# timing is never published for a build whose value semantics are broken.
func vsCheck(row as string, got as int, want as int) {
    if ($got != $want) {
        throw Error{
            kind: "benchmark",
            message: io.sprintf("v3 %s: checksum %d, want %d", $row, $got, $want)
        };
    }
}

func gridSum(g as Grid) {
    def sum as int init 0;
    for (def c in $g.cells) {
        $sum = $sum + $c;
    }
    return $sum;
}

# gridSet is the owned-update shape: take the value, write it, return it.
# Called as `$g = gridSet($g, ...)` the argument is dead after the call, so an
# interpreter may hand it over and write in place instead of copying.
func gridSet(g as Grid, i as int, v as int) {
    $g.cells[$i] = $v;
    return $g;
}

# gridSetCopy is the older defensive idiom: copy into a local, write the copy,
# return it. Its cost is whatever the interpreter makes of that local copy.
func gridSetCopy(g as Grid, i as int, v as int) {
    def out as Grid init $g;
    $out.cells[$i] = $v;
    return $out;
}

# gridCell only reads its Grid parameter, so the argument can be borrowed.
func gridCell(g as Grid, i as int) {
    return $g.cells[$i];
}

# appendTo is the accumulator helper lint L205 warns about: a list passed in,
# appended to, and returned.
func appendTo(xs as list of int, v as int) { # lint-disable: L205
    $xs[] = $v;
    return $xs;
}

func benchOwnedUpdate() {
    def g as Grid init newGrid(VS_CELLS);
    def start as time.Time init time.now();
    def k as int init 0;
    while ($k < VS_OWNED_CALLS) {
        $g = gridSet($g, $k % VS_CELLS, 1);
        $k = $k + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    vsCheck("owned update", gridSum($g), VS_CELLS);
    return time.milliseconds($gap);
}

func benchCopyUpdate() {
    def g as Grid init newGrid(VS_CELLS);
    def start as time.Time init time.now();
    def k as int init 0;
    while ($k < VS_COPY_CALLS) {
        $g = gridSetCopy($g, $k, 1);
        $k = $k + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    vsCheck("copy-then-write update", gridSum($g), VS_COPY_CALLS);
    return time.milliseconds($gap);
}

# benchSnapshot keeps the old value alive across a write, so a copy is
# required every iteration: this row is the price of one full detach, the
# baseline the owned-update row is measured against.
func benchSnapshot() {
    def g as Grid init newGrid(VS_CELLS);
    def kept as int init 0;
    def start as time.Time init time.now();
    def k as int init 0;
    while ($k < VS_SNAPSHOT_REPS) {
        def snap as Grid init $g;
        $g.cells[$k % VS_CELLS] = $g.cells[$k % VS_CELLS] + 1;
        $kept = $kept + $snap.cells[$k % VS_CELLS];
        $k = $k + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    # Each snapshot must still hold the value from before its write.
    vsCheck("snapshot + write", $kept, 0);
    vsCheck("snapshot + write", gridSum($g), VS_SNAPSHOT_REPS);
    return time.milliseconds($gap);
}

func benchBorrowedRead() {
    def g as Grid init newGrid(VS_CELLS);
    $g.cells[7] = 3;
    def sum as int init 0;
    def start as time.Time init time.now();
    def k as int init 0;
    while ($k < VS_READ_CALLS) {
        $sum = $sum + gridCell($g, 7);
        $k = $k + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    vsCheck("borrowed read", $sum, VS_READ_CALLS * 3);
    return time.milliseconds($gap);
}

func benchListAppendHelper() {
    def xs as list of int init [];
    def start as time.Time init time.now();
    def k as int init 0;
    while ($k < VS_APPEND_CALLS) {
        $xs = appendTo($xs, $k);
        $k = $k + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    vsCheck("list append helper", len($xs), VS_APPEND_CALLS);
    return time.milliseconds($gap);
}

func benchNestedWrite() {
    def units as list of Unit init [];
    def i as int init 0;
    while ($i < VS_UNITS) {
        $units[] = Unit{id: $i, pos: Pos{x: 0, y: $i}, hp: 100};
        $i = $i + 1;
    }
    def start as time.Time init time.now();
    def pass as int init 0;
    while ($pass < VS_NESTED_PASSES) {
        def j as int init 0;
        while ($j < VS_UNITS) {
            $units[$j].pos.x = $units[$j].pos.x + 1;
            $units[$j].hp = $units[$j].hp - 1;
            $j = $j + 1;
        }
        $pass = $pass + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    def xs as int init 0;
    for (def u in $units) {
        $xs = $xs + $u.pos.x + $u.hp;
    }
    vsCheck("nested field write", $xs, VS_UNITS * 100);
    return time.milliseconds($gap);
}

# benchSpawnCapture spawns tasks that each read one cell of a Grid in the
# enclosing scope. `spawn` snapshots the scope it captures, so this row is the
# cost of handing a large value to a task. Each task is waited on before the
# next is spawned: with hundreds alive at once, jennifer-tiny's cooperative
# scheduler (a full reserved stack per task) dominates the row and it stops
# measuring the snapshot.
func benchSpawnCapture() {
    def g as Grid init newGrid(VS_CELLS);
    $g.cells[42] = 2;
    def sum as int init 0;
    def start as time.Time init time.now();
    def k as int init 0;
    while ($k < VS_SPAWNS) {
        def t as task of int init spawn {
            return $g.cells[42];
        };
        $sum = $sum + task.wait($t);
        $k = $k + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    vsCheck("spawn capture", $sum, VS_SPAWNS * 2);
    return time.milliseconds($gap);
}
