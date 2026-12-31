# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * The calibrated benchmark suite, v5: each workload scaled to a target time,
 * reported as nanoseconds per operation, the median of several runs after a
 * warm-up. `--format text` (default) prints a table; `--format json` one JSON
 * object. `bench/run.sh` runs it under both binaries.
 *
 * A program of its own, so the modules it loads are not in the frozen suites
 * of `benchmark.j`, nor their code in this one.
 * @module v5
 */

use io;
use time;
use lists;
use strings;
use convert;
use meta;
use os;
use fs;
use json;
use maps;
use regex;
import "../modules/args.j" as args;
import "../modules/doctree.j" as doctree;
import "../modules/markdown.j" as markdown;

def cliParser as args.Parser init args.flag(
    args.flag(
        args.flag(
            args.parser("v5", "Jennifer benchmark suite v5"),
            "format",
            "",
            "text",
            "text or json"),
        "target-ms",
        "",
        "200",
        "the time one measured run aims at"),
    "runs",
    "",
    "5",
    "measured runs per workload (the median is reported)");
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
def const TARGET_MS as int init args.asInt($cli, "target-ms");
def const RUNS as int init args.asInt($cli, "runs");
if (TARGET_MS < 1 or RUNS < 1) {
    io.eprintf("--target-ms and --runs must be at least 1\n");
    exit 2;
}

include "./host.inc.j";
include "./v5.inc.j";

runV5();
