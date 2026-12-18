# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

# Suite v4 (borrow gaps), included by benchmark.j. FROZEN: its workloads and
# tunables never change once published (see the header of benchmark.j).
# Its report and data-row lines are wide, as in benchmark.j.
# lint-disable-file: L203

# --- Suite v4 tunables (borrow gaps) --------------------------------
# FROZEN together with the v4 workloads once v4 has reference numbers.
# Each v4 row passes a large value to a function that only reads it, in one of
# the three shapes the read-only borrow does not cover yet (M30.3, M30.8,
# M29.14), plus the struct-wrapped form of the first as its control. Sized so a
# row that copies costs about what the v3 snapshot row does.
def const BG_ROWS as int init 100; # rows of the nested matrix (x BG_COLS cells)
def const BG_COLS as int init 100; # columns of the nested matrix
def const BG_NESTED_CALLS as int init 2000; # nested-collection parameter calls
def const BG_SORTBY_CALLS as int init 2000; # calls of a function reaching lists.sortBy
def const BG_TREE_NODES as int init 10000; # nodes in the module handle struct
def const BG_MODULE_CALLS as int init 200; # module calls taking the handle

# --- Suite v4 (borrow gaps) ----------------------------------------
# FROZEN with the v4 tunables once v4 has reference numbers. Every row reads
# one cell of a large value through a function that never writes it, so a
# build that borrows the argument runs the row in microseconds and a build
# that copies it pays one full copy per call. Rows check their result like v3.

# Matrix wraps the nested list: a struct parameter is borrowed even when the
# bare `list of list` is not, which makes the wrapped row the control.
def struct Matrix {
    rows as list of list of int
};

func newRows(r as int, c as int) {
    def rows as list of list of int init [];
    def i as int init 0;
    while ($i < $r) {
        def row as list of int init [];
        def j as int init 0;
        while ($j < $c) {
            $row[] = 0;
            $j = $j + 1;
        }
        $rows[] = $row;
        $i = $i + 1;
    }
    return $rows;
}

# rowsCell only reads its nested-list parameter.
func rowsCell(rows as list of list of int, r as int, c as int) {
    return $rows[$r][$c];
}

# matrixCell only reads its struct parameter holding the same nested list.
func matrixCell(m as Matrix, r as int, c as int) {
    return $m.rows[$r][$c];
}

# negKey is a sort key that writes nothing.
func negKey(x as int) {
    return 0 - $x;
}

# gridCellRanked only reads its Grid, but reaches lists.sortBy with a named key;
# benchmark.j holds mutable globals, so that is the callback gap.
func gridCellRanked(g as Grid, i as int) {
    def ranked as list of int init lists.sortBy([3, 1, 2], negKey);
    def top as int init $ranked[0];
    return $g.cells[$i] + $top - 3;
}

func benchNestedRead() {
    def rows as list of list of int init newRows(BG_ROWS, BG_COLS);
    $rows[3][4] = 2;
    def sum as int init 0;
    def start as time.Time init time.now();
    def k as int init 0;
    while ($k < BG_NESTED_CALLS) {
        $sum = $sum + rowsCell($rows, 3, 4);
        $k = $k + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    vsCheck("nested read param", $sum, BG_NESTED_CALLS * 2);
    return time.milliseconds($gap);
}

func benchWrappedRead() {
    def m as Matrix init Matrix{rows: newRows(BG_ROWS, BG_COLS)};
    $m.rows[3][4] = 2;
    def sum as int init 0;
    def start as time.Time init time.now();
    def k as int init 0;
    while ($k < BG_NESTED_CALLS) {
        $sum = $sum + matrixCell($m, 3, 4);
        $k = $k + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    vsCheck("wrapped nested read", $sum, BG_NESTED_CALLS * 2);
    return time.milliseconds($gap);
}

func benchSortByCallee() {
    def g as Grid init newGrid(VS_CELLS);
    $g.cells[7] = 3;
    def sum as int init 0;
    def start as time.Time init time.now();
    def k as int init 0;
    while ($k < BG_SORTBY_CALLS) {
        $sum = $sum + gridCellRanked($g, 7);
        $k = $k + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    vsCheck("sortBy callee read", $sum, BG_SORTBY_CALLS * 3);
    return time.milliseconds($gap);
}

func benchModuleHandle() {
    def t as btree.Tree init btree.chain(BG_TREE_NODES);
    def found as int init 0;
    def start as time.Time init time.now();
    def k as int init 0;
    while ($k < BG_MODULE_CALLS) {
        if (btree.has($t, "n{$k}")) {
            $found = $found + 1;
        }
        $k = $k + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    vsCheck("module handle call", $found, BG_MODULE_CALLS);
    return time.milliseconds($gap);
}

# runV4 runs the borrow-gap suite, emitting the same report shape as v1.
func runV4() {
    def benches as list of Bench init [];
    $benches[] = Bench{
        name: "nested read param",
        base: BG_ROWS * BG_COLS,
        iters: BG_NESTED_CALLS,
        timeMs: benchNestedRead()
    };
    $benches[] = Bench{
        name: "wrapped nested read",
        base: BG_ROWS * BG_COLS,
        iters: BG_NESTED_CALLS,
        timeMs: benchWrappedRead()
    };
    $benches[] = Bench{
        name: "sortBy callee read",
        base: VS_CELLS,
        iters: BG_SORTBY_CALLS,
        timeMs: benchSortByCallee()
    };
    $benches[] = Bench{
        name: "module handle call",
        base: BG_TREE_NODES,
        iters: BG_MODULE_CALLS,
        timeMs: benchModuleHandle()
    };

    def sumMs as int init 0;
    for (def w in $benches) {
        $sumMs = $sumMs + $w.timeMs;
    }
    def noPar as list of Par init [];
    def rep as Report init Report{
        schema: "jennifer-benchmark/4",
        build: meta.BUILD,
        version: meta.VERSION,
        toolchain: meta.TOOLCHAIN,
        cpu: cpuModel(),
        ncpu: os.NCPU,
        platform: os.PLATFORM,
        arch: os.ARCH,
        virt: detectVirt(),
        workers: PARALLEL_WORKERS,
        totalMs: $sumMs,
        workloads: $benches,
        parallel: $noPar
    };
    if (FORMAT == "json") {
        emitJson($rep);
    } else {
        emitText($rep);
    }
}

# runV3 runs the value-semantics suite, emitting the same report shape as v1.
func runV3() {
    def benches as list of Bench init [];
    $benches[] = Bench{
        name: "owned update g = f(g)",
        base: VS_CELLS,
        iters: VS_OWNED_CALLS,
        timeMs: benchOwnedUpdate()
    };
    $benches[] = Bench{
        name: "copy-then-write update",
        base: VS_CELLS,
        iters: VS_COPY_CALLS,
        timeMs: benchCopyUpdate()
    };
    $benches[] = Bench{
        name: "snapshot + write (detach)",
        base: VS_CELLS,
        iters: VS_SNAPSHOT_REPS,
        timeMs: benchSnapshot()
    };
    $benches[] = Bench{
        name: "borrowed read param",
        base: VS_CELLS,
        iters: VS_READ_CALLS,
        timeMs: benchBorrowedRead()
    };
    $benches[] = Bench{
        name: "list append helper",
        base: VS_APPEND_CALLS,
        iters: VS_APPEND_CALLS,
        timeMs: benchListAppendHelper()
    };
    $benches[] = Bench{
        name: "nested field write",
        base: VS_UNITS,
        iters: VS_NESTED_PASSES,
        timeMs: benchNestedWrite()
    };
    $benches[] = Bench{
        name: "spawn capture",
        base: VS_CELLS,
        iters: VS_SPAWNS,
        timeMs: benchSpawnCapture()
    };

    def sumMs as int init 0;
    for (def w in $benches) {
        $sumMs = $sumMs + $w.timeMs;
    }
    def noPar as list of Par init [];
    def rep as Report init Report{
        schema: "jennifer-benchmark/3",
        build: meta.BUILD,
        version: meta.VERSION,
        toolchain: meta.TOOLCHAIN,
        cpu: cpuModel(),
        ncpu: os.NCPU,
        platform: os.PLATFORM,
        arch: os.ARCH,
        virt: detectVirt(),
        workers: PARALLEL_WORKERS,
        totalMs: $sumMs,
        workloads: $benches,
        parallel: $noPar
    };
    if (FORMAT == "json") {
        emitJson($rep);
    } else {
        emitText($rep);
    }
}
