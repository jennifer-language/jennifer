// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
// module's interpreter before, so the run ended at once with exit code 0.
func TestModuleSpawnWaitedAtExit(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"worker.j": `use task;
use time;
export func start() {
    def t as task of int init spawn {
        time.sleep(time.fromMilliseconds(100));
        throw Error{kind: "boom", message: "module task failed"};
        return 1;
    };
    return 0;
}
`,
		"app.j": `import "./worker.j" as w;
w.start();
`,
	})
	var code int
	stderr := captureStderr(t, func() { code = runFile(filepath.Join(dir, "app.j"), nil, "") })
	if code != 1 || !strings.Contains(stderr, "module task failed") {
		t.Fatalf("exit code %d, want 1 for the module task's error; stderr:\n%s", code, stderr)
	}
}

// A task spawned by a task after the exit-time scan began is waited for too.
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
// running and fails on an unwaited task's error.
func TestProfileWaitsForTasks(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"app.j": `use time;
def t as task of int init spawn {
    time.sleep(time.fromMilliseconds(100));
    throw Error{kind: "bg", message: "background boom"};
    return 1;
};
`,
	})
	out := filepath.Join(dir, "profile.txt")
	if code := runProfile([]string{"--out", out, filepath.Join(dir, "app.j")}); code != 1 {
		t.Fatalf("profile exit code %d, want 1 for the unwaited task's error", code)
	}
}

// A task a test leaves unobserved is waited for after the test, and its error
// fails that test (and only that one).
func TestTestRunnerFailsOnTaskError(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"tasks_test.j": `use time;
func testLeavesFailingTask() {
    def t as task of int init spawn {
        time.sleep(time.fromMilliseconds(50));
        throw Error{kind: "bg", message: "background boom"};
        return 1;
    };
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
