# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

# Suite v2 (numeric libraries), included by benchmark.j. FROZEN: its workloads and
# tunables never change once published (see the header of benchmark.j).
# Its report and data-row lines are wide, as in benchmark.j.
# lint-disable-file: L203

# --- Suite v2 tunables (numeric libraries) -------------------------
# FROZEN together with the v2 workloads once v2 has reference numbers.
# These exercise the stats / linalg / math / ml surface: the Go-side
# compute plus the Jennifer<->Go marshaling of lists / matrices.
def const DIST_ITERS as int init 50000; # stats distribution calls
def const SPECIAL_ITERS as int init 50000; # math special-function calls
def const MATRIX_N as int init 30; # square-matrix dimension
def const MATMUL_REPS as int init 300; # linalg.matmul repetitions
def const SOLVE_REPS as int init 300; # linalg.solve repetitions
def const ML_ROWS as int init 500; # ml training rows
def const ML_FEATS as int init 5; # ml feature columns
def const ML_REPS as int init 200; # fit+predict repetitions
def const KMEANS_REPS as int init 40; # ml.kMeans repetitions

# --- Suite v2 workloads (numeric libraries) ------------------------
# FROZEN with the v2 tunables once v2 has reference numbers. Data
# (matrices / datasets) is built OUTSIDE the timed region so a
# measurement isolates the library call + marshaling, not the setup.

# buildSquare returns an N x N matrix of pseudo-random floats, made
# diagonally dominant so linalg.solve stays non-singular. Seeded.
func buildSquare(n as int, seed as int) {
    math.randSeed($seed);
    def m as list of list of float init [];
    def i as int init 0;
    while ($i < $n) {
        def row as list of float init [];
        def j as int init 0;
        while ($j < $n) {
            $row[] = math.rand();
            $j = $j + 1;
        }
        $row[$i] = $row[$i] + convert.toFloat($n);
        $m[] = $row;
        $i = $i + 1;
    }
    return $m;
}

# buildDataset returns a rows x cols matrix of pseudo-random floats.
func buildDataset(rows as int, cols as int, seed as int) {
    math.randSeed($seed);
    def m as list of list of float init [];
    def i as int init 0;
    while ($i < $rows) {
        def row as list of float init [];
        def j as int init 0;
        while ($j < $cols) {
            $row[] = math.rand();
            $j = $j + 1;
        }
        $m[] = $row;
        $i = $i + 1;
    }
    return $m;
}

func buildVector(n as int, seed as int) {
    math.randSeed($seed);
    def v as list of float init [];
    def i as int init 0;
    while ($i < $n) {
        $v[] = math.rand();
        $i = $i + 1;
    }
    return $v;
}

# stats distributions: the normal CDF over many scalars (erfc + marshal).
func benchNormalDist() {
    def start as time.Time init time.now();
    def i as int init 0;
    def acc as float init 0.0;
    while ($i < DIST_ITERS) {
        def x as float init convert.toFloat($i % 400) / 100.0 - 2.0;
        $acc = $acc + stats.normalCdf($x, 0.0, 1.0);
        $i = $i + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    return time.milliseconds($gap);
}

# math special functions: the hand-rolled regularized incomplete gamma.
func benchSpecialFn() {
    def start as time.Time init time.now();
    def i as int init 0;
    def acc as float init 0.0;
    while ($i < SPECIAL_ITERS) {
        def x as float init convert.toFloat($i % 100) / 10.0 + 0.1;
        $acc = $acc + math.regGammaP(2.5, $x);
        $i = $i + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    return time.milliseconds($gap);
}

# linalg matmul: repeated N x N products (Go compute + list marshaling).
func benchMatmul() {
    def a as list of list of float init buildSquare(MATRIX_N, 1);
    def b as list of list of float init buildSquare(MATRIX_N, 2);
    def start as time.Time init time.now();
    def r as int init 0;
    while ($r < MATMUL_REPS) {
        linalg.matmul($a, $b);
        $r = $r + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    return time.milliseconds($gap);
}

# linalg solve: repeated dense Gaussian elimination on an N x N system.
func benchSolve() {
    def a as list of list of float init buildSquare(MATRIX_N, 3);
    def b as list of float init buildVector(MATRIX_N, 4);
    def start as time.Time init time.now();
    def r as int init 0;
    while ($r < SOLVE_REPS) {
        linalg.solve($a, $b);
        $r = $r + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    return time.milliseconds($gap);
}

# ml fit/predict: repeated linear regression (normal equations) + predict,
# freeing each model so the registry does not grow.
func benchMLFit() {
    def x as list of list of float init buildDataset(ML_ROWS, ML_FEATS, 5);
    def y as list of float init [];
    def i as int init 0;
    while ($i < ML_ROWS) {
        def t as float init 1.0;
        def j as int init 0;
        while ($j < ML_FEATS) {
            $t = $t + convert.toFloat($j + 1) * $x[$i][$j];
            $j = $j + 1;
        }
        $y[] = $t;
        $i = $i + 1;
    }
    def start as time.Time init time.now();
    def r as int init 0;
    while ($r < ML_REPS) {
        def m as ml.Model init ml.linearRegression($x, $y);
        ml.predict($m, $x);
        $r = $r + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    return time.milliseconds($gap);
}

# ml clustering: repeated k-means (seeded for stable work).
func benchKMeans() {
    def x as list of list of float init buildDataset(ML_ROWS, ML_FEATS, 7);
    def start as time.Time init time.now();
    def r as int init 0;
    while ($r < KMEANS_REPS) {
        math.randSeed(8);
        ml.kMeans($x, 4);
        $r = $r + 1;
    }
    def gap as time.Duration init time.sub(time.now(), $start);
    return time.milliseconds($gap);
}

# runV2 runs the numeric-library suite, emitting the same report shape as v1.
func runV2() {
    def msDist as int init benchNormalDist();
    def msSpecial as int init benchSpecialFn();
    def msMatmul as int init benchMatmul();
    def msSolve as int init benchSolve();
    def msML as int init benchMLFit();
    def msKMeans as int init benchKMeans();

    def benches as list of Bench init [];
    $benches[] = Bench{
        name: "stats normal cdf",
        base: DIST_ITERS,
        iters: DIST_ITERS,
        timeMs: $msDist
    };
    $benches[] = Bench{
        name: "math regGammaP",
        base: SPECIAL_ITERS,
        iters: SPECIAL_ITERS,
        timeMs: $msSpecial
    };
    $benches[] = Bench{
        name: "linalg matmul NxN",
        base: MATRIX_N,
        iters: MATMUL_REPS,
        timeMs: $msMatmul
    };
    $benches[] = Bench{
        name: "linalg solve NxN",
        base: MATRIX_N,
        iters: SOLVE_REPS,
        timeMs: $msSolve
    };
    $benches[] = Bench{name: "ml linreg fit+predict", base: ML_ROWS, iters: ML_REPS, timeMs: $msML};
    $benches[] = Bench{
        name: "ml kMeans cluster",
        base: ML_ROWS,
        iters: KMEANS_REPS,
        timeMs: $msKMeans
    };

    def sumMs as int init 0;
    for (def w in $benches) {
        $sumMs = $sumMs + $w.timeMs;
    }
    def noPar as list of Par init [];
    def rep as Report init Report{
        schema: "jennifer-benchmark/2",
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
