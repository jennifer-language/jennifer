// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// The recursion memory guard (MaxCopyChainBytes) converts an otherwise
// uncatchable OOM - a large value copied on each of many recursive frames,
// which exhausts the heap long before the frame-count depth cap fires - into the
// same catchable "limit" runtime error as plain deep recursion. These tests
// lower the byte budget so the guard fires without allocating a real gigabyte.

func runMem(t *testing.T, src string) error {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	in := New()
	var buf bytes.Buffer
	in.Out = &buf
	return in.Run(prog)
}

func withBudget(t *testing.T, n int64) {
	t.Helper()
	saved := copyChainBudget.Swap(n)
	t.Cleanup(func() { copyChainBudget.Store(saved) })
}

// A recursion that copies a large value on every frame tops the budget and
// raises a catchable "limit" (kind), rather than crashing the process. `mine` is
// written, so it is a real per-frame copy (not a borrowed alias); depth stays
// far under MaxCallDepth, so only the memory guard can stop it.
func TestRecursionMemoryGuardTripsCatchably(t *testing.T) {
	withBudget(t, 1<<20) // 1 MiB
	src := `
		func down(n as int, held as list of int) {
			if ($n <= 0) { return 0; }
			def mine as list of int init $held;
			$mine[0] = $n;
			return down($n - 1, $mine);
		}
		def big as list of int init 0..2000;
		def r as int init down(500, $big);
	`
	err := runMem(t, src)
	if err == nil {
		t.Fatal("expected a limit error, got nil (guard did not fire)")
	}
	re, ok := err.(*runtime.RuntimeError)
	if !ok {
		t.Fatalf("expected *runtime.RuntimeError, got %T: %v", err, err)
	}
	if re.Kind != "limit" {
		t.Fatalf("error kind = %q, want %q", re.Kind, "limit")
	}
	if !strings.Contains(re.Msg, "too much memory") {
		t.Fatalf("message = %q, want it to mention memory", re.Msg)
	}
}

// The same shape with a read-only `mine` (never written) borrows its
// initializer instead of copying, so it adds no per-frame heap and does NOT trip
// the memory guard even at a tiny budget - proving the accounting counts real
// copies, not aliases.
func TestRecursionMemoryGuardIgnoresBorrowedReads(t *testing.T) {
	withBudget(t, 1<<20) // 1 MiB
	src := `
		func down(n as int, held as list of int) {
			if ($n <= 0) { return 0; }
			def mine as list of int init $held;
			return len($mine) + down($n - 1, $held);
		}
		def big as list of int init 0..2000;
		def r as int init down(500, $big);
	`
	if err := runMem(t, src); err != nil {
		t.Fatalf("borrowed-read recursion must not trip the memory guard: %v", err)
	}
}

// The counter tracks live memory, not cumulative: after a copy-recursion that
// completes well under the budget, every frame has been released, so the
// goroutine-root counter is back to just the top-level globals' contribution (no
// drift that would falsely trip a later call).
func TestRecursionMemoryCounterBalances(t *testing.T) {
	withBudget(t, 1<<30) // generous: the recursion completes
	src := `
		func down(n as int, held as list of int) {
			if ($n <= 0) { return 0; }
			def mine as list of int init $held;
			$mine[0] = $n;
			return down($n - 1, $mine);
		}
		def big as list of int init 0..100;
		def r as int init down(200, $big);
	`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	in := New()
	var buf bytes.Buffer
	in.Out = &buf
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v", err)
	}
	// Only the two top-level globals (`big`, the 100-element list; `r`, a scalar)
	// remain live on the root; the 200 recursive frames each copied a 100-element
	// list and all have been released. The residual must be a single list's worth,
	// not 200 of them.
	live := in.global.depth.liveBytes
	oneList := int64(100) * runtime.ValueCellBytes
	if live > 3*oneList {
		t.Fatalf("counter did not balance: live=%d bytes, want <= %d (a drift of ~%d frames)",
			live, 3*oneList, live/oneList)
	}
}

// A copy counts everything it allocates, nested values included: 10 frames each
// hold a copy of 100 structs of 4 fields, about 240 KB counted, of which the
// list's own cells are 48 KB.
func TestRecursionMemoryGuardCountsNestedValues(t *testing.T) {
	for name, c := range map[string]struct{ typ, elem, write string }{
		"list of structs": {"list of Tok", "Tok{kind: \"k\", text: \"t\", line: 1, col: 1}", "$held[0].line = $n;"},
		"list of lists":   {"list of list of int", "[1, 2, 3, 4]", "$held[0][0] = $n;"},
	} {
		src := `
			def struct Tok { kind as string, text as string, line as int, col as int };
			func down(n as int, held as ` + c.typ + `) as int {
				` + c.write + `
				if ($n <= 0) { return 0; }
				return down($n - 1, $held) + 1;
			}
			def big as ` + c.typ + ` init [];
			for (def i in 0..100) { $big[] = ` + c.elem + `; }
			def r as int init down(9, $big);
		`
		withBudget(t, 300<<10)
		if err := runMem(t, src); err != nil {
			t.Errorf("%s: within the limit: %v", name, err)
		}
		withBudget(t, 150<<10)
		re, ok := runMem(t, src).(*runtime.RuntimeError)
		if !ok || re.Kind != "limit" {
			t.Errorf("%s: past the limit: %v", name, re)
		}
	}
}

// Each call chain has its own counter: calls that enter the program side by
// side, as a server's handlers do through meta.callMain, do not add up.
func TestRecursionMemoryPerChain(t *testing.T) {
	in := New()
	prog, err := parser.Parse(`
		func hold(xs as list of int, inner as func) as int { $xs[0] = 1; return $inner(); }
		def big as list of int init 0..1000;
	`)
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Run(prog); err != nil {
		t.Fatal(err)
	}
	withBudget(t, 100<<10) // two copies of 48 KB fit, three do not
	big, _ := in.global.Get("big")
	const calls = 8
	var running, done sync.WaitGroup
	running.Add(calls)
	done.Add(calls)
	errs := make([]error, calls)
	inner := runtime.BuiltinFuncVal("test.wait", func(runtime.BuiltinCtx, []runtime.Value) (runtime.Value, error) {
		running.Done()
		running.Wait() // every call holds its copy now
		return runtime.IntVal(0), nil
	})
	for k := range calls {
		go func() {
			defer done.Done()
			_, errs[k] = in.CallMethodWith(prog.Methods[0], big, inner)
			if errs[k] != nil {
				running.Done()
			}
		}()
	}
	done.Wait()
	for k, err := range errs {
		if err != nil {
			t.Errorf("call %d: %v", k, err)
		}
	}
}
