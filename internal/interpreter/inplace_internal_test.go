// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// probeInPlace runs src with t.probe (in place on argument 0) and t.plain (an
// owned builtin without it) registered, and returns ctx.Moved(0) per call.
func probeInPlace(t *testing.T, src string, reentry bool) string {
	t.Helper()
	prog, err := parser.Parse("use t;\n" + src)
	if err != nil {
		t.Fatal(err)
	}
	in := New()
	var seen []bool
	fn := func(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		seen = append(seen, ctx.Moved(0))
		return args[0], nil
	}
	in.RegisterNamespacedInPlace("t", "probe", 0, fn)
	in.RegisterNamespacedOwned("t", "plain", fn)
	in.RegisterNamespacedInPlace("t", "second", 1, func(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		seen = append(seen, ctx.Moved(1))
		return args[1], nil
	})
	// t.gateOn turns the host gate on, as the first spawn does; t.share marks
	// `b` read by a read-only task (hostgate.go).
	in.RegisterNamespaced("t", "gateOn", func(ctx runtime.BuiltinCtx, _ []runtime.Value) (runtime.Value, error) {
		ctx.Host.(*Interpreter).enableHostGate()
		return runtime.Null(), nil
	})
	in.RegisterNamespaced("t", "share", func(ctx runtime.BuiltinCtx, _ []runtime.Value) (runtime.Value, error) {
		h := ctx.Host.(*Interpreter).Host()
		h.global.gate.mu.Lock()
		h.global.gate.share("b")
		h.global.gate.mu.Unlock()
		return runtime.Null(), nil
	})
	if reentry {
		in.spawnReentry.Store(true)
	}
	if err := in.Run(prog); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(seen)
}

// A builtin is handed its argument only when registered for that argument; a
// global only while no spawned task can re-enter the host (M30.29).
func TestInPlaceHandOver(t *testing.T) {
	const src = `
def b as list of int init [1];
$b = t.probe($b);
$b = t.plain($b);
$b = t.second(0, $b);
$b = t.second($b, [2]);
func run() {
    def x as list of int init [1];
    $x = t.probe($x);
    return 0;
}
run();`
	if got, want := probeInPlace(t, src, false), "[true false true false true]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	// With re-entry the global is no longer handed over; the method local is.
	if got, want := probeInPlace(t, src, true), "[false false false false true]"; got != want {
		t.Errorf("with re-entry: got %s, want %s", got, want)
	}
}

// Once the host gate is on, a top-level variable is handed over only if no
// read-only task has read it since it was last replaced (hostgate.go).
func TestInPlaceHandOverUnderHostGate(t *testing.T) {
	const src = `
def b as list of int init [1];
$b = t.probe($b);
t.gateOn();
$b = t.probe($b);
t.share();
$b = t.probe($b);
$b = t.probe($b);`
	if got, want := probeInPlace(t, src, false), "[true true false true]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
