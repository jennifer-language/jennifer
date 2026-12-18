# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * The Jennifer benchmark suite: the same workloads timed under the default
 * `jennifer` (standard Go) and the constrained `jennifer-tiny` (TinyGo).
 * `--format text` (default) prints the human table; `--format json` emits
 * one JSON object. `bench/run.sh` runs it under both binaries.
 *
 * VERSIONING DISCIPLINE. The suite is versioned so reference numbers stay
 * comparable over time and across machines. `--suite v5` (the default, and
 * what `--suite all` runs) is the calibrated suite (M32.24, `v5.inc.j`):
 * each workload scaled to a target time, reported as nanoseconds per
 * operation, the median of several runs after a warm-up. `--suite v1` runs
 * the original interpreter-throughput workload; `--suite v2` runs the
 * numeric-library workload (stats / linalg / math / ml); `--suite v3` runs the
 * value-semantics workload (copy-on-write, owned updates, borrowed reads,
 * spawn snapshots); `--suite v4` runs the borrow-gap workload (the three
 * read-only arguments the borrow still copies or rebuilds). v1 to v4 have
 * drained (most rows round to a few milliseconds) and stay for their
 * historical series; what v3 and v4 guard is also checked by allocation
 * tests in Go (cmd/jennifer/copyfree_test.go). A suite's workloads and
 * tunables are FROZEN once it has published reference numbers - never change
 * a v1, v2 (or v3) workload's operations or sizing, or its historical series
 * breaks. New workloads go in a NEW suite
 * version (v3, v4, ...), never into a frozen one. The harness / output around
 * the workloads may evolve, but the timed code inside each `benchX` must not.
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
use maps;
use regex;
import "./tree.j" as btree;
import "../modules/args.j" as args;
import "../modules/doctree.j" as doctree;
import "../modules/markdown.j" as markdown;

# Command line: --format text (default) / json, --suite v5 (default) / v1 /
# v2 / v3 / v4 / all (= v5); --target-ms and --runs tune v5 only.
def cliParser as args.Parser init args.flag(
    args.flag(
        args.flag(
            args.flag(
                args.parser("benchmark", "Jennifer benchmark suite"),
                "format",
                "",
                "text",
                "text or json"),
            "suite",
            "",
            "v5",
            "v5 (calibrated), v1, v2, v3, v4, or all (= v5)"),
        "target-ms",
        "",
        "200",
        "v5: the time one measured run aims at"),
    "runs",
    "",
    "5",
    "v5: measured runs per workload (the median is reported)");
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
def const TARGET_MS as int init args.asInt($cli, "target-ms");
def const RUNS as int init args.asInt($cli, "runs");
if (TARGET_MS < 1 or RUNS < 1) {
    io.eprintf("--target-ms and --runs must be at least 1\n");
    exit 2;
}
# PARALLEL_WORKERS is the spawn fan-out of v1's parallel section; the
# v1, v2 and v4 reports print it.
def const PARALLEL_WORKERS as int init 4;

# The suites, one file each; v1 runs at the end of this file (its driver
# is top-level code, run only when the dispatch below reaches it).
include "./v2.inc.j";
include "./v3.inc.j";
include "./v4.inc.j";
include "./v5.inc.j";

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

# cpuModel returns the CPU brand string. The OS-specific probing lives here
# in Jennifer, not the interpreter: `os` stays portable (it only exposes the
# stdlib `os.NCPU`), and this reads Linux's /proc/cpuinfo via `fs` when it is
# present. Off Linux (or if the field is absent) it returns "unknown".
func cpuModel() {
    def path as string init "/proc/cpuinfo";
    if (not fs.exists($path)) {
        return "unknown";
    }
    def lines as list of string init strings.split(fs.readString($path), "\n");
    for (def line in $lines) {
        if (strings.startsWith($line, "model name")) {
            def colon as int init strings.indexOf($line, ":");
            if ($colon >= 0) {
                return strings.trim($line[$colon + 1..]);
            }
        }
    }
    return "unknown";
}

# readFileOr returns a file's contents, or "" if it is missing or unreadable -
# a benchmark must not crash probing optional system files.
func readFileOr(path as string) {
    if (not fs.exists($path)) {
        return "";
    }
    def out as string init "";
    try {
        $out = fs.readString($path);
    } catch (e) {
        $out = "";
    }
    return $out;
}

# dmiHint returns the DMI product / vendor name when it looks virtual (QEMU,
# VMware, VirtualBox, Microsoft = Hyper-V, Xen, Amazon / Google cloud, ...),
# else "". Best-effort: some DMI fields need privilege.
func dmiHint() {
    def s as string init strings.trim(readFileOr("/sys/class/dmi/id/product_name"));
    if ($s == "") {
        $s = strings.trim(readFileOr("/sys/class/dmi/id/sys_vendor"));
    }
    def low as string init strings.lower($s);
    for (def mark in [
        "virtual",
        "vmware",
        "qemu",
        "kvm",
        "virtualbox",
        "microsoft",
        "xen",
        "amazon",
        "google",
        "bochs"
    ]) {
        if (strings.contains($low, $mark)) {
            return $s;
        }
    }
    return "";
}

# detectVirt reports whether the run is virtualized or containerized - which the
# CPU brand and os.NCPU do NOT reveal. A VM exposes the host CPU model and core
# count but schedules on virtual CPUs over a hypervisor; a container often runs
# on real cores but under a cgroup CPU cap. Either way the PARALLEL speedups
# below can be far from what the same silicon does bare-metal, so the numbers
# must be read with that in mind. Best-effort, Linux: the CPUID `hypervisor`
# flag (any hypervisor), the DMI platform name, and container hints.
func detectVirt() {
    def notes as list of string init [];
    def ci as string init readFileOr("/proc/cpuinfo");
    if (strings.contains($ci, " hypervisor ") or strings.contains($ci, " hypervisor\n")) {
        $notes[] = "hypervisor flag";
    }
    def dmi as string init dmiHint();
    if (not ($dmi == "")) {
        $notes[] = $dmi;
    }
    if (fs.exists("/.dockerenv")) {
        $notes[] = "docker";
    }
    def cg as string init readFileOr("/proc/1/cgroup");
    if (strings.contains($cg, "/docker") or strings.contains($cg, "lxc")) {
        $notes[] = "container cgroup";
    }
    if (len($notes) == 0) {
        return "bare metal (no VM / container hints)";
    }
    return "VIRTUALIZED - " + strings.join($notes, ", ");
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
# --suite v5 (default) / v1 / v2 / v3 / v4 / all (= v5). A suite's workloads are
# frozen; new coverage goes in a new suite version, never into an old one.
def suite as string init SUITE;
if ($suite != "v1" and $suite != "v2" and $suite != "v3" and $suite != "v4" and $suite != "v5" and
    $suite != "all") {
    io.printf("unknown --suite %s (use v5, v1, v2, v3, v4, or all)\n", $suite);
    exit 1;
}
if ($suite == "v5" or $suite == "all") {
    runV5();
    exit 0;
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
