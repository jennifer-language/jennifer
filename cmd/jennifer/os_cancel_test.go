// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestCancelledTaskCleansUpChildren: in a cancelled task, os.wait and os.run
// throw "cancelled" in the body, but run to their end in a deferred call and in
// a function it calls.
func TestCancelledTaskCleansUpChildren(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	prog := `use os;
use task;
use channel;
use testing;
def ready as channel of bool init channel.make(1);
def seen as channel of string init channel.make(4);
func note() {
    channel.send($seen, os.run(["echo", "ran"]).stdout);
}
func cleanup(p as os.Process) {
    channel.send($seen, os.wait($p).stdout);
    note();
}
def t as task of null init spawn {
    def p as os.Process init os.spawn(["sh", "-c", "sleep 0.3; echo waited"]);
    defer cleanup($p);
    channel.send($ready, true);
    try {
        os.wait(os.spawn(["sleep", "2"]));
    } catch (e) {
        channel.send($seen, $e.kind);
    }
    os.run(["sleep", "2"]);
};
channel.recv($ready);
task.cancel($t);
def kind as string init "";
try {
    task.wait($t);
} catch (e) {
    $kind = $e.kind;
}
testing.assertEqual($kind, "cancelled");
for (def want in ["cancelled", "waited\n", "ran\n"]) {
    testing.assertEqual(channel.recv($seen), $want);
}
`
	path := filepath.Join(t.TempDir(), "main.j")
	if err := os.WriteFile(path, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(path); code != testExitPass {
		t.Fatalf("main.j failed with code %d", code)
	}
}
