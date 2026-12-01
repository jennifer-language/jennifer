// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"bytes"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	listslib "jennifer-lang.dev/jennifer/internal/lib/lists"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// A task sees the enclosing locals it reads as they were at launch, whether it
// reads them directly, as arguments of a func-value call or a callback
// builtin, or through a nested spawn; locals changed after launch never show.
func TestSpawnSeesReadLocalsAtLaunch(t *testing.T) {
	src := `use io;
use task;
use lists;
func keep(x as int) { return $x > 0; }
func run() {
    def big as list of int init 0..1000;
    def used as int init 7;
    def viaValue as int init 1;
    def viaCallback as list of int init [1, -2, 3];
    def inner as int init 5;
    def f as func init keep;
    def t as task of int init spawn {
        def n as int init $used;
        if ($f($viaValue)) { $n = $n + len(lists.filter($viaCallback, keep)); }
        def u as task of int init spawn { return $inner; };
        return $n + task.wait($u);
    };
    $used = 100;
    $inner = 100;
    $viaCallback[] = 9;
    $big[] = 1;
    io.printf("%d\n", task.wait($t));
}
run();`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	tasklib.Install(in)
	listslib.Install(in)
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := buf.String(); got != "14\n" {
		t.Errorf("task printed %q, want 14 (7 + 2 kept + 5, the launch-time locals)", got)
	}
}
