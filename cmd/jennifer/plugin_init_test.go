// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// runFileWithin runs a program file and returns its exit code and stderr,
// failing the test if it has not finished after d, scaled (a deadlocked load).
func runFileWithin(t *testing.T, path string, d time.Duration) (int, string) {
	t.Helper()
	code, timedOut := 0, false
	stderr := captureStderr(t, func() {
		done := make(chan int, 1)
		go func() { done <- runFile(path, nil, "") }()
		select {
		case code = <-done:
		case <-time.After(testslow.Scale(d)):
			timedOut = true
		}
	})
	if timedOut {
		t.Fatalf("%s did not finish within %v (deadlocked load)", filepath.Base(path), d)
	}
	return code, stderr
}

// A task started by a module constant's initialiser that calls plugin.load
// while the module loads is refused with kind "plugin" (it would wait for the
// load lock its own load holds while the initialiser waits for the task),
// whether the module came from plugin.load or a static import. A task that
// loads after the load finished, a task of an initialiser that does not load,
// and independent tasks loading at once all still work.
func TestPluginLoadFromInitialiserTask(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"p.j": `use task; use plugin;
func loadQ() as int {
    def t as task of int init spawn {
        def m as plugin.Module init plugin.load("./q.j");
        return 1;
    };
    return task.wait($t);
}
export def const X as int init loadQ();
`,
		"deep.j": `use task; use plugin;
func loadQ() as int {
    def t as task of int init spawn {
        def u as task of int init spawn {
            def m as plugin.Module init plugin.load("./q.j");
            return 1;
        };
        return task.wait($u);
    };
    return task.wait($t);
}
export def const X as int init loadQ();
`,
		"q.j": `export def const Y as int init 2;`,
		"worker.j": `use task;
func work() as int {
    def t as task of int init spawn { return 1; };
    return task.wait($t);
}
export def const X as int init work();
`,
		"later.j": `use channel; use plugin; use task;
def const CH as channel of int init channel.make(1);
def const T as task of int init starter();
func starter() as task of int {
    return spawn {
        channel.recv(CH);
        def m as plugin.Module init plugin.load("./q.j");
        return plugin.constant($m, "Y");
    };
}
export func release() as int {
    channel.send(CH, 1);
    return task.wait(T);
}
`,
		"dyn.j": `use plugin; use task; use testing;
func viaPlugin() { plugin.load("./p.j"); }
func viaNested() { plugin.load("./deep.j"); }
testing.assertThrows("viaPlugin", "plugin");
testing.assertThrows("viaNested", "plugin");
def w as plugin.Module init plugin.load("./worker.j");
testing.assertEqual(plugin.constant($w, "X"), 1);
def l as plugin.Module init plugin.load("./later.j");
testing.assertEqual(plugin.function($l, "release")(), 2);
def names as list of string init ["./q.j", "./worker.j"];
def ts as list of task of int init [];
for (def k in 0..8) {
    $ts[] = spawn {
        def m as plugin.Module init plugin.load($names[$k % 2]);
        return 1;
    };
}
def n as int init 0;
for (def t in $ts) { $n = $n + task.wait($t); }
testing.assertEqual($n, 8);
`,
		"static.j": `use io;
import "./p.j";
io.printf("%d\n", p.X);
`,
	})
	if code, stderr := runFileWithin(t, filepath.Join(dir, "dyn.j"), 20*time.Second); code != 0 {
		t.Fatalf("dyn.j: exit %d\n%s", code, stderr)
	}
	code, stderr := runFileWithin(t, filepath.Join(dir, "static.j"), 20*time.Second)
	if code == 0 || !strings.Contains(stderr, "cannot load a module while a module initialises") {
		t.Fatalf("static.j: exit %d, want the refusal\n%s", code, stderr)
	}
}
