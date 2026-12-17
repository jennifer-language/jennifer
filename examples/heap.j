# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * A priority queue with `heap`: jobs leave by priority, equal priorities in
 * the order they arrived, and order "max" turns it into a largest-first
 * queue. A heap.Heap is a value: push and pop return a new heap, and a
 * function that adds to a heap returns it.
 * @module heap
 */

use io;
use heap;

def struct Job {
    priority as int,
    name as string
};

func priorityOf(j as Job) as int {
    return $j.priority;
}

func identity(n as int) as int {
    return $n;
}

# addAll returns the heap with the jobs added; the caller's heap is unchanged.
func addAll(q as heap.Heap, jobsArg as list of Job) as heap.Heap {
    for (def j in $jobsArg) {
        $q = heap.push($q, $j);
    }
    return $q;
}

def jobs as heap.Heap init addAll(
    heap.new(priorityOf),
    [
        Job{priority: 3, name: "Clear drains"},
        Job{priority: 4, name: "Feed cat"},
        Job{priority: 5, name: "Make tea"},
        Job{priority: 1, name: "Solve RC tasks"},
        Job{priority: 2, name: "Tax return"},
        Job{priority: 1, name: "Reply to mail"}
    ]);

def next as Job init heap.peek($jobs);
io.printf("%d jobs, next: %s\n", heap.size($jobs), $next.name);
def todo as heap.Heap init $jobs;
while (heap.size($todo) > 0) {
    def j as Job init heap.peek($todo);
    io.printf("  %d %s\n", $j.priority, $j.name);
    $todo = heap.pop($todo);
}
io.printf("still queued: %d\n", heap.size($jobs));

# Largest first: order "max".
def scores as heap.Heap init heap.new(identity, heap.Options{order: "max"});
for (def s in [42, 7, 99, 13]) {
    $scores = heap.push($scores, $s);
}
def best as int init heap.peek($scores);
io.printf("best score: %d\n", $best);
