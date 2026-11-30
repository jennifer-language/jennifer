// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestConcurrentHostDispatchRaceFree is the race gate for concurrent handler
// dispatch. Many spawned workers each reach back into the shared entry-program
// interpreter through a module's meta.callMain, and the reached host method
// recurses (bumping the call-depth counter) and reads shared global state.
//
// Before the depth counter was made per-chain, the recursion inside each
// concurrently-dispatched host handler mutated one shared host-global
// callDepth, which `go test -race` flags as a data race. Run this package with
// -race; a clean pass is the gate. It also stands as a plain correctness check
// (every worker computes the same recursion result) without the detector.
func TestConcurrentHostDispatchRaceFree(t *testing.T) {
	dir := t.TempDir()

	// A module whose only job is to bounce a call back into the entry program:
	// the meta.callMain boundary that re-roots the handler frame at the shared
	// host global.
	modSrc := `use meta;
export func bounce(n as int) { return meta.callMain("hostWork", $n); }
`
	modPath := filepath.Join(dir, "depthmod.j")
	if err := os.WriteFile(modPath, []byte(modSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	// The entry program spawns many workers; each dispatches into the module,
	// which dispatches back to hostWork, which recurses in the host (exercising
	// the call-depth counter) and reads a shared global constant + variable.
	prog := fmt.Sprintf(`use task;
use meta;
use testing;
import %q as dm;

def const BASE as int init 1000;
def seed as int init 7;
# A shared global map every concurrent handler reads by key: exercises the map
# hash-index read path (which must not lazily mutate the shared value) under
# concurrency.
def table as map of string to int init {"a": 5, "b": 6};

# Recurse in the HOST so each concurrent dispatch drives the call-depth counter.
# Also read shared globals (a const, a variable, and a map) on the way down - a
# concurrently-safe read pattern that must not race.
func hostWork(n as int) {
    if ($n <= 0) { return BASE + $seed + $table["b"] - $table["a"] - 1; }
    return hostWork($n - 1);
}

def tasks as list of task of int init [];
for (def i in 0..40) {
    $tasks[] = spawn { return dm.bounce(150); };
}
def results as list of int init task.waitAll($tasks);

# Every worker must compute the same answer, proving the shared host dispatch
# stayed correct under concurrency (not just race-clean).
for (def r in $results) {
    testing.assertEqual($r, 1007);
}
testing.assertEqual(len($results), 40);
`, modPath)

	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("concurrent host-dispatch program failed with code %d", code)
	}
}

// TestHostTaskReentryWritesItsSnapshot: a task the entry program spawned that
// reaches the entry program again through a module (meta.callMain, or a func
// value the module calls) runs against its own global snapshot, as the rest of
// its code does. Its writes stay in that snapshot; the main program's globals
// are untouched, and concurrent tasks never share a frame (this was a fatal
// "concurrent map writes"). Run under -race.
func TestHostTaskReentryWritesItsSnapshot(t *testing.T) {
	dir := t.TempDir()
	modPath := filepath.Join(dir, "hitmod.j")
	if err := os.WriteFile(modPath, []byte(`use meta;
export func hit() { return meta.callMain("bump"); }
export func call(fn as func) { return $fn(); }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	prog := fmt.Sprintf(`use task;
use testing;
import %q as m;
def hits as int init 0;
def cache as map of string to int init {};
func bump() { $hits = $hits + 1; $cache["k"] = $hits; return $hits; }
def tasks as list of task of int init [];
for (def w in 0..8) {
    $tasks[] = spawn {
        def last as int init 0;
        for (def k in 0..250) { $last = m.hit(); $last = m.call(bump); }
        return $last;
    };
}
for (def r in task.waitAll($tasks)) { testing.assertEqual($r, 500); }
testing.assertEqual($hits, 0);
testing.assertEqual(len($cache), 0);
`, modPath)
	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("host-task re-entry program failed with code %d", code)
	}
}

// TestModuleTaskReadsHostReadOnly: a task started inside a module (a web
// server's per-request worker) runs entry-program code against the live
// globals, which it may read while the main program keeps writing them, and
// may not write. Run under -race: the main program's writes and the tasks'
// reads overlap throughout.
func TestModuleTaskReadsHostReadOnly(t *testing.T) {
	dir := t.TempDir()
	modPath := filepath.Join(dir, "workers.j")
	if err := os.WriteFile(modPath, []byte(`use meta;
use task;
export func readers(fn as func, n as int) {
    def ts as list of task of int init [];
    for (def w in 0..$n) {
        $ts[] = spawn {
            def seen as int init 0;
            for (def k in 0..300) { $seen = $fn(); meta.callMain("peek"); }
            return $seen;
        };
    }
    return $ts;
}
export func writerTask(name as string) {
    return spawn { return meta.callMain($name); };
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	prog := fmt.Sprintf(`use task;
use testing;
import %q as w;
def table as map of string to int init {"a": 1};
def xs as list of int init [];
func peek() { return len($table) + len($xs); }
func change() { $table["b"] = 2; return 0; }
func grow() { $xs[] = 1; return 0; }
func tryChange() { task.wait(w.writerTask("change")); }
func tryGrow() { task.wait(w.writerTask("grow")); }
def ts as list of task of int init w.readers(peek, 6);
# The main program writes the globals the tasks are reading.
for (def i in 0..2000) {
    $table["k" + convert.toString($i %% 50)] = $i;
    $xs[] = $i;
}
for (def r in task.waitAll($ts)) { testing.assertTrue($r >= 1); }
testing.assertEqual(len($xs), 2000);
# A module task's write to a main-program global throws, and changes nothing.
testing.assertThrows("tryChange", "runtime");
testing.assertThrows("tryGrow", "runtime");
testing.assertEqual(len($table), 51);
testing.assertEqual(len($xs), 2000);
`, modPath)
	prog = "use convert;\n" + prog
	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("read-only module task program failed with code %d", code)
	}
}

// TestModuleBorrowValueSemantics proves a module method's never-written list
// parameter is a value copy, not an alias, even when the method re-enters the
// host via meta.callMain and the host mutates the original. The module borrow
// used to be unconditional, so the mutation leaked into the parameter.
func TestModuleBorrowValueSemantics(t *testing.T) {
	dir := t.TempDir()
	modPath := filepath.Join(dir, "peekmod.j")
	if err := os.WriteFile(modPath, []byte(`use meta;
export func peek(p as list of int) {
    def before as int init $p[0];
    meta.callMain("bump");
    return $before * 1000 + $p[0];
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	prog := fmt.Sprintf(`use testing;
import %q as m;
def xs as list of int init [1, 2, 3];
func bump() { $xs[0] = 99; return 0; }
testing.assertEqual(m.peek($xs), 1001);
`, modPath)
	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("module borrow value-semantics program failed with code %d", code)
	}
}

// TestSpawnCallbackUsesSnapshot proves a callback invoked inside a spawn body
// (here through lists.map) mutates the spawn's own globals snapshot, not the
// live globals: the main goroutine sees only its own writes, and the spawn sees
// only its own. Run under -race; it is also a plain value-semantics check.
func TestSpawnCallbackUsesSnapshot(t *testing.T) {
	dir := t.TempDir()
	prog := `use io;
use lists;
use task;
use testing;
def g as list of int init [0];
func touch(x as int) { $g[0] = $g[0] + 1; return $x; }
def f as func init touch;
def t as task of int init spawn {
    for (def k in 0..300) { def r as list of int init lists.map([1, 2, 3], $f); }
    return $g[0];
};
for (def k in 0..300) { $g[0] = $g[0] + 1; }
def spawnSaw as int init task.wait($t);
testing.assertEqual($g[0], 300);
testing.assertEqual($spawnSaw, 900);
`
	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("spawn-callback snapshot program failed with code %d", code)
	}
}
