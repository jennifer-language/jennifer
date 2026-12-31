# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * The frozen benchmark suites v1 to v4, kept for their series over the
 * releases: the same workloads timed under `jennifer` (standard Go) and
 * `jennifer-tiny` (TinyGo). The current suite, v5, is a program of its own,
 * `v5.j`. `bench/run.sh` runs either under both binaries.
 *
 * | Suite | Measures |
 * | --- | --- |
 * | v1 | interpreter throughput, serial and parallel |
 * | v2 | the numeric libraries: stats, linalg, math, ml |
 * | v3 | value semantics: copies, owned updates, borrowed reads, spawn |
 * | v4 | the read-only arguments the borrow once copied or rebuilt |
 *
 * FROZEN: a workload's operations and sizes never change, and this program
 * imports nothing its suites do not use. What is loaded counts towards the peak
 * memory and is work for the garbage collector, so an import made for another
 * suite changes these rows. New workloads go in a new suite, in its own program.
 * What v3 and v4 guard is also checked by allocation tests in Go
 * (cmd/jennifer/copyfree_test.go).
 * @module benchmark
 */

# The report and data-row lines are intentionally wide (aligned output
# and struct literals), so line-length is silenced file-wide.
# lint-disable-file: L203

use encoding;
use io;
use time;
use math;
use lists;
use strings;
use convert;
use meta;
use task;
use os;
use fs;
use json;
use binary;
use stats;
use linalg;
use ml;
import "./tree.j" as btree;
import "../modules/args.j" as args;

# Command line: --format text (default) / json, --suite v1 (default) / v2 /
# v3 / v4.
def cliParser as args.Parser init args.flag(
    args.flag(
        args.parser("benchmark", "The frozen Jennifer benchmark suites v1 to v4"),
        "format",
        "",
        "text",
        "text or json"),
    "suite",
    "",
    "v1",
    "v1, v2, v3 or v4 (v5 is bench/v5.j)");
def cli as args.Result;
try {
    $cli = args.parse($cliParser, os.ARGS);
} catch (e) {
    io.eprintf("%s\n\n%s\n", $e.message, args.usage($cliParser));
    exit 2;
}
if ($cli.done) {
    io.printf("%s\n", $cli.helpText);
    exit 0;
}
def const FORMAT as string init args.asString($cli, "format");
def const SUITE as string init args.asString($cli, "suite");
# PARALLEL_WORKERS is the spawn fan-out of v1's parallel section; the
# v1, v2 and v4 reports print it.
def const PARALLEL_WORKERS as int init 4;

# The suites, one file each; v1 runs at the end of this file (its driver
# is top-level code, run only when the dispatch below reaches it).
include "./v2.inc.j";
include "./v3.inc.j";
include "./v4.inc.j";
include "./host.inc.j";

# --- Helpers -------------------------------------------------------

# fib is intentionally the textbook exponential recursive form so the
# interpreter dispatch loop dominates the cost.
func fib(n as int) {
    if ($n < 2) {
        return $n;
    }
    return fib($n - 1) + fib($n - 2);
}

# printRow renders one column-aligned timing row. The pad/align
# modifiers come from io's format-verb mini-language. `base` is
# the per-workload size constant (FIB_N, PRIME_LIMIT, ...); `iters`
# is the outer-loop iteration count (often 1 for "single sweep"
# workloads).
func printRow(name as string, base as int, iters as int, ms as int) {
    io.printf(
        "%s|pad=30|align=left %d|pad=12|align=right %d|pad=12|align=right %d|pad=12|align=right\n", # lint-disable: L203
        $name,
        $base,
        $iters,
        $ms);
}

func printDivider() {
    io.printf("%s\n", strings.replicate("-", 70));
}

# --- Report model + output formats --------------------------------
# The run is captured in structs so it can be emitted either as the
# human table (--format text, the default) or as one JSON object
# (--format json) - the latter is what a future `flatdb` performance
# database would ingest, keyed on cpu / platform / arch / build.

def struct Bench {
    name as string,
    base as int,
    iters as int,
    timeMs as int
};
def struct Par {
    name as string,
    serialMs as int,
    parMs as int,
    speedup as float
};
def struct Report {
    schema as string,
    build as string,
    version as string,
    toolchain as string,
    cpu as string,
    ncpu as int,
    platform as string,
    arch as string,
    virt as string,
    workers as int,
    totalMs as int,
    workloads as list of Bench,
    parallel as list of Par
};

# speedup is serial/parallel wall-clock, 0.0 when the parallel run was
# unmeasurably fast (avoids a divide-by-zero).
func speedup(serialMs as int, parMs as int) {
    if ($parMs > 0) {
        return convert.toFloat($serialMs) / convert.toFloat($parMs);
    }
    return 0.0;
}

func emitText(r as Report) {
    io.printf("=== Jennifer benchmark suite ===\n");
    io.printf("build:    %s\n", $r.build);
    io.printf("version:  %s\n", $r.version);
    io.printf("compiler: %s\n", $r.toolchain);
    io.printf("cpu:      %s (%d cores)\n", $r.cpu, $r.ncpu);
    io.printf("platform: %s/%s\n", $r.platform, $r.arch);
    io.printf("host:     %s\n", $r.virt);
    io.printf("\n");

    printDivider();
    io.printf(
        "%s|pad=30|align=left %s|pad=12|align=right %s|pad=12|align=right %s|pad=12|align=right\n", # lint-disable: L203
        "Workload",
        "base",
        "iters",
        "time_ms");
    printDivider();
    for (def w in $r.workloads) {
        printRow($w.name, $w.base, $w.iters, $w.timeMs);
    }
    printDivider();
    io.printf(
        "%s|pad=30|align=left %s|pad=12|align=right %s|pad=12|align=right %d|pad=12|align=right\n", # lint-disable: L203
        "total",
        "",
        "",
        $r.totalMs);

    if (len($r.parallel) > 0) {
        io.printf("\n");
        printDivider();
        io.printf("Parallel comparison (workers = %d, scheduler = %s)\n", $r.workers, $r.build);
        if (strings.startsWith($r.virt, "VIRTUALIZED")) {
            io.printf("NOTE: virtualized / containerized host - these parallel numbers may not reflect bare-metal scaling.\n");
        }
        printDivider();
        io.printf(
            "%s|pad=30|align=left %s|pad=12|align=right %s|pad=12|align=right %s|pad=12|align=right\n", # lint-disable: L203
            "Workload",
            "serial_ms",
            "par_ms",
            "speedup");
        printDivider();
        for (def p in $r.parallel) {
            io.printf(
                "%s|pad=30|align=left %d|pad=12|align=right %d|pad=12|align=right %f|prec=2|pad=12|align=right\n", # lint-disable: L203
                $p.name,
                $p.serialMs,
                $p.parMs,
                $p.speedup);
        }
        printDivider();
    }
    return;
}

func emitJson(r as Report) {
    io.printf("%s\n", json.encode($r));
    return;
}

# --- Suite dispatch ------------------------------------------------
# A suite's workloads are frozen; new coverage goes in a new suite.
def suite as string init SUITE;
if ($suite != "v1" and $suite != "v2" and $suite != "v3" and $suite != "v4") {
    io.eprintf("unknown --suite %s (use v1, v2, v3 or v4; v5 is bench/v5.j)\n", $suite);
    exit 2;
}

if ($suite == "v2") {
    runV2();
    exit 0;
}
if ($suite == "v3") {
    runV3();
    exit 0;
}
if ($suite == "v4") {
    runV4();
    exit 0;
}

include "./v1.inc.j";
