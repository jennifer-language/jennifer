#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Variadic functions: the last parameter collects the remaining arguments.
 * @module variadic
 */
use io;

func sum(...xs as list of int) as int {
    def total as int init 0;
    for (def x in $xs) {
        $total = $total + $x;
    }
    return $total;
}

# One value is required, so there is always a largest one.
func maxOf[T ordered](first as T, ...rest as list of T) as T {
    def best as T init $first;
    for (def r in $rest) {
        if ($r > $best) {
            $best = $r;
        }
    }
    return $best;
}

io.printf("%d %d %d\n", sum(), sum(7), sum(1, 2, 3));
io.printf("%d %s\n", maxOf(3, 9, 4), maxOf("fig", "pear"));

# `...` passes a list as the variadic parameter.
def scores as list of int init [70, 95, 82];
io.printf("%d %d\n", sum(...$scores), maxOf(0, ...$scores));

# As a function value: a signature may be variadic, or fix the count.
def f as func(...list of int) as int init sum;
def add as func(int, int) as int init sum;
io.printf("%d %d\n", $f(...$scores), $add(2, 3));

# Every argument is checked against the element type.
try {
    sum(1, "two"); # lint-disable: L110
} catch (e) {
    io.printf("%s\n", $e.message);
}
