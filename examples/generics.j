#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Generic functions: a type parameter stands for one concrete type per call,
 * taken from the arguments.
 * @module generics
 */
use io;

# `ordered` allows `<` and its kin: int, float, string.
func quicksort[T ordered](xs as list of T) as list of T {
    if (len($xs) < 2) {
        return $xs;
    }
    def pivot as T init $xs[0];
    def low as list of T;
    def high as list of T;
    for (def k in 1..len($xs)) {
        if ($xs[$k] < $pivot) {
            $low[] = $xs[$k];
        } else {
            $high[] = $xs[$k];
        }
    }
    def out as list of T init quicksort($low);
    $out[] = $pivot;
    for (def x in quicksort($high)) {
        $out[] = $x;
    }
    return $out;
}

# `number` allows arithmetic: int, float.
func total[T number](xs as list of T, start as T) as T {
    def sum as T init $start;
    for (def x in $xs) {
        $sum = $sum + $x;
    }
    return $sum;
}

# Without a constraint: any type, here a struct. U comes from the function's
# declared result.
func mapped[T, U](xs as list of T, f as func(T) as U) as list of U {
    def out as list of U;
    for (def x in $xs) {
        $out[] = $f($x);
    }
    return $out;
}

def struct Fruit {
    name as string,
    grams as int
};

func nameOf(f as Fruit) as string {
    return $f.name;
}

def fruits as list of Fruit init [Fruit{name: "pear", grams: 180}, Fruit{name: "fig", grams: 50}];
def names as list of string init mapped($fruits, nameOf);

io.printf("%a\n", quicksort([3, 1, 2]));
io.printf("%a\n", quicksort($names));
io.printf("%d %f\n", total([1, 2, 3], 0), total([0.5, 0.25], 0.0));

# Nothing in an empty literal says what T is, so the call names it.
io.printf("%d\n", len(quicksort[int]([])));

# T is int from the first argument; there is no conversion for the second.
try {
    def half as float init 0.5;
    total([1, 2], $half); # lint-disable: L110
} catch (e) {
    io.printf("%s\n", $e.message);
}
