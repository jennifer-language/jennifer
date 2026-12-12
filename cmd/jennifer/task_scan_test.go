// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// writeFiles writes name -> source into a temp dir and returns the dir.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A task spawned inside a module function is waited for at exit and its error
// fails the run, as one spawned in the entry program is. It registered on the
// module's interpreter before, so the run ended at once with exit code 0. The
// task throws only after the program's last statement releases it.
func TestModuleSpawnWaitedAtExit(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"worker.j": `use task;
use channel;
export func start() as channel of bool {
    def release as channel of bool init channel.make(1);
    def t as task of int init spawn {
        channel.recv($release);
        throw Error{kind: "boom", message: "module task failed"};
        return 1;
    };
    return $release;
}
`,
		"app.j": `use channel;
import "./worker.j" as w;
channel.send(w.start(), true);
`,
	})
	var code int
	stderr := captureStderr(t, func() { code = runFile(filepath.Join(dir, "app.j"), nil, "") })
	if code != 1 || !strings.Contains(stderr, "module task failed") {
		t.Fatalf("exit code %d, want 1 for the module task's error; stderr:\n%s", code, stderr)
	}
}

// A task spawned by a task after the exit-time scan began is waited for too.
// The sleeps only make the late spawn likely: a spawn before the scan is
// waited for as well, so load can hide the case but not fail the test.
func TestLateSpawnWaitedAtExit(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"app.j": `use time;
def t as task of int init spawn {
    time.sleep(time.fromMilliseconds(100));
    def g as task of int init spawn {
        time.sleep(time.fromMilliseconds(200));
        throw Error{kind: "boom", message: "grandchild failed"};
        return 1;
    };
    return 0;
};
`,
	})
	if code := runFile(filepath.Join(dir, "app.j"), nil, ""); code != 1 {
		t.Fatalf("exit code %d, want 1 for the late task's error", code)
	}
}

// profile runs the exit-time scan as run does: it waits for the tasks left
// running and fails on an unwaited task's error. The task throws only after
// the program's last statement releases it.
func TestProfileWaitsForTasks(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"app.j": `use channel;
def release as channel of bool init channel.make(1);
def t as task of int init spawn {
    channel.recv($release);
    throw Error{kind: "bg", message: "background boom"};
    return 1;
};
channel.send($release, true);
`,
	})
	out := filepath.Join(dir, "profile.txt")
	if code := runProfile([]string{"--out", out, filepath.Join(dir, "app.j")}); code != 1 {
		t.Fatalf("profile exit code %d, want 1 for the unwaited task's error", code)
	}
}

// A task a test leaves unobserved is waited for after the test, and its error
// fails that test (and only that one). The task throws only after the test's
// last statement releases it.
func TestTestRunnerFailsOnTaskError(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"tasks_test.j": `use channel;
func testLeavesFailingTask() {
    def release as channel of bool init channel.make(1);
    def t as task of int init spawn {
        channel.recv($release);
        throw Error{kind: "bg", message: "background boom"};
        return 1;
    };
    channel.send($release, true);
}
func testClean() {
}
`,
	})
	var code int
	out := captureStdout(t, func() { code = runTest([]string{filepath.Join(dir, "tasks_test.j")}) })
	if code != testExitFail {
		t.Fatalf("exit code %d, want %d; output:\n%s", code, testExitFail, out)
	}
	for _, want := range []string{"FAIL testLeavesFailingTask", "unwaited spawn error", "PASS testClean"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
}

// A test that fails while a task it started is blocked for good (a server
// nobody calls) is reported at once: the runner gives the task up instead of
// waiting, and the next test does not wait for it either.
func TestTestRunnerGivesUpTasksOfAFailedTest(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"stuck_test.j": `use channel; use testing;
func testFailsWithABlockedTask() {
    def ch as channel of int init channel.make(0);
    def t as task of int init spawn {
        return channel.recv($ch);
    };
    testing.assertEqual(1, 2);
}
func testClean() {
}
`,
	})
	done := make(chan struct{})
	var code int
	var out string
	go func() {
		out = captureStdout(t, func() { code = runTest([]string{filepath.Join(dir, "stuck_test.j")}) })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(testslow.Scale(20 * time.Second)):
		t.Fatal("the runner waited for a task of a failed test")
	}
	if code != testExitFail {
		t.Fatalf("exit code %d, want %d; output:\n%s", code, testExitFail, out)
	}
	for _, want := range []string{"FAIL testFailsWithABlockedTask", "PASS testClean"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
}

// captureStderr returns what f writes to os.Stderr.
func captureStderr(t *testing.T, f func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	f()
	w.Close()
	os.Stderr = old
	return <-done
}

// A struct of a module the program reaches only through another module
// (outer.Wrap holding an inner.Thing) takes field writes like any struct; the
// definition lookup searched only the program's own imports and failed with
// an internal error.
func TestTransitiveModuleStructFieldWrite(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"inner.j": `export def struct Thing { n as int, tags as list of string };
export func mk() { return Thing{n: 1, tags: ["a"]}; }
`,
		"outer.j": `import "./inner.j" as inner;
export def struct Wrap { t as inner.Thing, label as string };
export func make() { return Wrap{t: inner.mk(), label: "w"}; }
`,
		"app.j": `use testing;
import "./outer.j" as outer;
def w as outer.Wrap init outer.make();
$w.t.n = 5;
$w.t.tags[] = "b";
testing.assertEqual($w.t.n, 5);
testing.assertEqual(len($w.t.tags), 2);
`,
	})
	var code int
	stderr := captureStderr(t, func() { code = runFile(filepath.Join(dir, "app.j"), nil, "") })
	if code != 0 {
		t.Fatalf("exit code %d; stderr:\n%s", code, stderr)
	}
}

// Runaway recursion that bounces between the program and a module stops with
// a "limit" error that carries a position, also when it trips at the module
// boundary (a module call, or a func value called back from the module).
func TestBoundaryDepthErrorHasPosition(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"bounce.j": `export func bounce(fn as func, n as int) { return $fn($n); }
`,
		"app.j": `use testing;
import "./bounce.j" as b;
func f(n as int) { return b.bounce(f, $n + 1); }
def line as int init 0;
def kind as string init "";
try { f(0); } catch (e) { $line = $e.line; $kind = $e.kind; }
testing.assertEqual($kind, "limit");
testing.assertTrue($line > 0);
`,
	})
	var code int
	stderr := captureStderr(t, func() { code = runFile(filepath.Join(dir, "app.j"), nil, "") })
	if code != 0 {
		t.Fatalf("exit code %d; stderr:\n%s", code, stderr)
	}
}
