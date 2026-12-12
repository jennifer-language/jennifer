// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	channellib "jennifer-lang.dev/jennifer/internal/lib/channel"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	mathlib "jennifer-lang.dev/jennifer/internal/lib/math"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	timelib "jennifer-lang.dev/jennifer/internal/lib/time"
)

// Spawned tasks resolve method calls, struct lookups, and namespace
// prefixes by name from their own goroutines. The REPL's next input may
// define new methods / structs or add imports, which writes those shared
// tables - a data race that can kill the process ("concurrent map read and
// map write"). EvalInteractive must reject table-mutating input while any
// task is still running, and accept it again once the tasks are observed.
func TestReplRejectsTableWritesWhileTasksRun(t *testing.T) {
	in := interpreter.New()
	iolib.Install(in)
	mathlib.Install(in)
	timelib.Install(in)
	tasklib.Install(in)
	channellib.Install(in)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	// Input 1: activate libs and park a task on a channel; it runs until the
	// test sends.
	if _, err := evalRepl(t, in, cwd,
		`use task; use channel; def gate as channel of int init channel.make(1); def tk as task of int init spawn { return channel.recv($gate); };`); err != nil {
		t.Fatalf("input 1: %v", err)
	}
	// Method definitions are rejected while the task runs.
	if _, err := evalRepl(t, in, cwd, `func foo() { return 2; }`); err == nil || !strings.Contains(err.Error(), "task") {
		t.Fatalf("method def: want live-task rejection, got %v", err)
	}
	// Struct definitions and `use` imports mutate shared tables too.
	if _, err := evalRepl(t, in, cwd, `def struct P { x as int };`); err == nil {
		t.Fatal("struct def: want live-task rejection, got nil")
	}
	if _, err := evalRepl(t, in, cwd, `use math;`); err == nil {
		t.Fatal("use import: want live-task rejection, got nil")
	}
	// Plain statements still evaluate (spawn snapshots are isolated from
	// the live global frame, so those writes race nothing).
	if _, err := evalRepl(t, in, cwd, `def x as int init 41;`); err != nil {
		t.Fatalf("plain statement: %v", err)
	}
	// Observe the task; afterwards definitions work again.
	if _, err := evalRepl(t, in, cwd, `channel.send($gate, 1); def r as int init task.wait($tk);`); err != nil {
		t.Fatalf("task.wait: %v", err)
	}
	if _, err := evalRepl(t, in, cwd, `func foo() { return 2; }`); err != nil {
		t.Fatalf("redefine after wait: %v", err)
	}
	if _, err := evalRepl(t, in, cwd, `use math;`); err != nil {
		t.Fatalf("use after wait: %v", err)
	}
}

// task.discard marks a still-RUNNING task observed. The registry prune in
// registerTask must not drop it while it runs: if it did, hasLiveTasks would
// report false and a `func` definition would be accepted while the discarded
// task's goroutine still reads the shared method table - the exact data race
// the guard exists to prevent.
func TestReplGuardSurvivesDiscardedRunningTask(t *testing.T) {
	in := interpreter.New()
	iolib.Install(in)
	mathlib.Install(in)
	timelib.Install(in)
	tasklib.Install(in)
	channellib.Install(in)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	// Park a task on a channel, then discard it while it is still running.
	// It runs until the test sends, however slow the machine (M31.29).
	if _, err := evalRepl(t, in, cwd,
		`use task; use channel; def gate as channel of int init channel.make(1); def tk as task of int init spawn { return channel.recv($gate); };`); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, err := evalRepl(t, in, cwd, `task.discard($tk);`); err != nil {
		t.Fatalf("discard: %v", err)
	}
	// A burst of short-lived spawns pushes the registry past its compaction
	// threshold, triggering the prune of observed tasks.
	for i := 0; i < 40; i++ {
		name := fmt.Sprintf("q%c%c", 'a'+i/26, 'a'+i%26) // identifiers may not contain digits
		if _, err := evalRepl(t, in, cwd, fmt.Sprintf(`def %s as task of int init spawn { return %d; };`, name, i)); err != nil {
			t.Fatalf("burst spawn %d: %v", i, err)
		}
	}
	// The discarded task is still running: table-mutating input stays rejected.
	if _, err := evalRepl(t, in, cwd, `func foo() { return 2; }`); err == nil || !strings.Contains(err.Error(), "task") {
		t.Fatalf("method def: want live-task rejection, got %v", err)
	}
	// Once every task has finished, definitions are accepted again: the
	// send releases the parked task, and the burst tasks are waited for
	// too, since a loaded runner may not have run them yet.
	if _, err := evalRepl(t, in, cwd, `channel.send($gate, 1); def r as int init task.wait($tk);`); err != nil {
		t.Fatalf("wait: %v", err)
	}
	for i := 0; i < 40; i++ {
		name := fmt.Sprintf("q%c%c", 'a'+i/26, 'a'+i%26)
		if _, err := evalRepl(t, in, cwd, fmt.Sprintf(`task.wait($%s);`, name)); err != nil {
			t.Fatalf("burst wait %d: %v", i, err)
		}
	}
	if _, err := evalRepl(t, in, cwd, `func foo() { return 2; }`); err != nil {
		t.Fatalf("redefine after wait: %v", err)
	}
}
