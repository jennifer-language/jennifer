# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Time a piece of work with the `time` library: `time.now()` before and
 * after, `time.sub(end, start)` for the `time.Duration` between them, and
 * `time.milliseconds(d)` to read it. The output depends only on facts that
 * always hold (a 50 ms sleep takes at least 50 ms), so it can be compared
 * with a golden file; `bench/benchmark.j` is where timings are measured.
 * @module stopwatch
 */
use io;
use time;

func countTo(n as int) as int {
    def sum as int init 0;
    for (def i in 0..$n) {
        $sum = $sum + $i;
    }
    return $sum;
}

def start as time.Time init time.now();
time.sleep(time.fromMilliseconds(50));
def slept as time.Duration init time.sub(time.now(), $start);
io.printf("the sleep took at least 50 ms: %t\n", time.milliseconds($slept) >= 50);

def t0 as time.Time init time.now();
def total as int init countTo(100000);
def took as int init time.milliseconds(time.sub(time.now(), $t0));
io.printf("sum %d, measured in a non-negative number of ms: %t\n", $total, $took >= 0);
