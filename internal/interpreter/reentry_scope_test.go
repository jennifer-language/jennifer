// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

// M31.31: a spawn that can re-enter the host (here a module spawn calling a
// func value) no longer turns parameter borrow off inside modules. A module
// holds no mutable global, so only a value that crosses into it from the host
// can alias one: the boundary copies it while the hazard holds, and so does a
// module call whose argument comes straight from a re-entering call
// (TestReentryHazardScope pins those decisions).

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/stdlib"
)

func runReentryProgram(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	in := interpreter.New()
	in.Out = &buf
	stdlib.InstallAll(in)
	in.EnableModules(dir, nil, moduleProgram, func(s *interpreter.Interpreter) {
		stdlib.InstallAll(s)
		s.Out = &buf
	})
	prog, err := moduleProgram(filepath.Join(dir, "main.j"))
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Run(prog); err != nil {
		t.Fatal(err)
	}
	if errs := in.UnwaitedTaskErrors(); len(errs) != 0 {
		t.Fatalf("spawn errors: %v", errs)
	}
	return buf.String()
}

// A module whose spawn can re-enter the host: it calls a func value.
const reentryWorker = `export func unused(f as func) as task of int {
    return spawn { return $f(); };
}
`

// A host with a mutable global importing a module with a re-entering spawn it
// never runs: the other module's internal read-only calls still borrow. 400
// calls over a 20,000-element list allocate hundreds of MiB when each copies.
func TestUnusedReentrySpawnKeepsModuleBorrow(t *testing.T) {
	const lib = `export func total(xs as list of int) as int {
    def s as int init 0;
    for (def k in 0..400) {
        $s = $s + at($xs, $k);
    }
    return $s;
}
func at(xs as list of int, k as int) as int {
    return $xs[$k];
}
`
	const main = `use io;
import "./p.j" as p;
%s
def g as list of int init [];
for (def k in 0..20000) { $g[] = 1; }
func bump() { $g[0] = 2; return 0; }
io.printf("%%d\n", p.total($g));
`
	alloc := func(imp string) uint64 {
		var before, after goruntime.MemStats
		goruntime.ReadMemStats(&before)
		out := runReentryProgram(t, map[string]string{
			"p.j":    lib,
			"w.j":    reentryWorker,
			"main.j": fmt.Sprintf(main, imp),
		})
		goruntime.ReadMemStats(&after)
		if out != "400\n" {
			t.Fatalf("output %q, want 400", out)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	without := alloc("")
	with := alloc(`import "./w.j" as w;`)
	if with > without+16<<20 {
		t.Errorf("with the re-entering module imported: %d MiB, without: %d MiB", with>>20, without>>20)
	}
}
