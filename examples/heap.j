# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * A priority queue with `heap`: jobs leave by priority, equal priorities in
 * the order they arrived, and order "max" turns it into a largest-first
 * queue. Workers spawned as tasks push into the same heap.
 * @module heap
 */

use io;
use heap;
use task;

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

def jobs as heap.Heap init heap.new(priorityOf);
heap.push($jobs, Job{priority: 3, name: "Clear drains"});
heap.push($jobs, Job{priority: 4, name: "Feed cat"});
heap.push($jobs, Job{priority: 5, name: "Make tea"});
heap.push($jobs, Job{priority: 1, name: "Solve RC tasks"});
heap.push($jobs, Job{priority: 2, name: "Tax return"});
heap.push($jobs, Job{priority: 1, name: "Reply to mail"});

def next as Job init heap.peek($jobs);
io.printf("%d jobs, next: %s\n", heap.size($jobs), $next.name);
while (heap.size($jobs) > 0) {
    def j as Job init heap.pop($jobs);
    io.printf("  %d %s\n", $j.priority, $j.name);
}

# Largest first: order "max".
def scores as heap.Heap init heap.newWith(identity, heap.Options{order: "max"});
for (def s in [42, 7, 99, 13]) {
    heap.push($scores, $s);
}
def best as int init heap.pop($scores);
io.printf("best score: %d\n", $best);

# A heap.Heap is a handle: tasks push into the same heap.
def workers as list of task of null init [];
for (def w in 0..3) {
    $workers[] = spawn {
        for (def k in 0..10) {
            heap.push($jobs, Job{priority: $k, name: "worker"});
        }
    };
}
for (def t in $workers) {
    task.wait($t);
}
io.printf("after the workers: %d jobs\n", heap.size($jobs));
