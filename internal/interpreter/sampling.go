// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"sync/atomic"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// SampleFrame is one statement on a sampled stack. It is an alias of an
// unnamed struct type, so a Sampler outside this package (internal/profile)
// can implement RecordSamples without importing the interpreter.
type SampleFrame = struct {
	File      string
	Line, Col int
}

// Sampler receives the samples of `jennifer profile --sample`. A clock outside
// the interpreter advances a tick counter every sampling interval; each task
// (call chain) notices the ticks it has not yet accounted for at its next
// statement boundary or around a builtin call, and reports them in one call:
// n samples of stack (outermost statement first, the one that ran last at the
// end), taken while blocked in a builtin that waits (blockingBuiltins) when
// wait is true.
// Called from every task's goroutine, so it must be safe for concurrent use.
// stack is the chain's own buffer, reused for its next samples: the sampler
// must not keep it.
type Sampler interface {
	RecordSamples(stack []SampleFrame, n int64, wait bool)
}

// SetSampler turns on sampling: s receives the samples and tick is the
// counter its clock advances. It needs a Profiler installed with SetProfiler
// (for DeclareFunc and Start); the timing streams of SetProfiler should be
// off, since sampling replaces the statement timer. nil s turns it off.
func (i *Interpreter) SetSampler(s Sampler, tick *atomic.Int64) {
	if s == nil || tick == nil {
		i.sampler, i.sampleTick = nil, nil
		return
	}
	i.sampler, i.sampleTick = s, tick
}

// sampleState is one call chain's view of the sampler. It is written and
// read only by the chain's own goroutine, so it needs no lock; the shared tick
// counter is the only value crossing goroutines.
//
// stack[:n] are the statements in progress, outermost first. A statement
// that ends only lowers n, and its entry stays in stack until the next
// statement starts, so stack[:hw] is the path to the statement that ran last.
// stack is used to its full length (grow), so a push stores one element and
// leaves the slice header alone.
//
// Ticks are charged at the next statement start or builtin call to that path:
// a sample names the statement running when the tick came, or the one that
// had just finished when the gap after a statement (a loop's condition, the
// rest of an expression after a call returned) runs no statement of its own.
// Only the start of a statement reads the tick, so its end costs one decrement.
type sampleState struct {
	tick   *atomic.Int64
	last   int64 // the tick accounted up to
	n, hw  int
	stack  []parser.Stmt
	frames []SampleFrame // recordSamples' buffer, reused per sample
}

// grow pushes s on a full stack, doubling it.
func (ss *sampleState) grow(s parser.Stmt) {
	bigger := make([]parser.Stmt, 2*len(ss.stack)+16)
	copy(bigger, ss.stack)
	ss.stack = bigger
	ss.stack[ss.n] = s
}

// chainSamples returns the sampling state of env's call chain, setting it up
// at the chain's first sampled statement; nil for a frame without a chain.
func (i *Interpreter) chainSamples(env *Environment) *sampleState {
	chain := env.depth
	if chain == nil {
		return nil
	}
	ss := &chain.samp
	if ss.tick == nil {
		ss.tick, ss.last = i.sampleTick, i.sampleTick.Load()
	}
	return ss
}

// sampledCall runs a builtin under sampling. Ticks pending before it are
// charged as running, to the path that ran last; ticks that pass during it
// go to the statement calling it, as waits when it is one of
// blockingBuiltins. The namespace is resolved only when a tick passed, so a
// fast builtin pays two loads and compares.
func (i *Interpreter) sampledCall(c *parser.QualifiedCallExpr, fn runtime.Builtin, ctx runtime.BuiltinCtx, args []runtime.Value, env *Environment) (runtime.Value, error) {
	chain := env.depth
	if chain == nil || chain.samp.tick == nil {
		return fn(ctx, args)
	}
	ss := &chain.samp
	if ss.tick.Load() != ss.last {
		i.recordSamples(ss, false)
	}
	ss.hw = ss.n
	v, err := fn(ctx, args)
	if ss.tick.Load() != ss.last {
		ss.hw = ss.n // a callback's statements ran inside it
		i.recordSamples(ss, i.blockingCall(c))
	}
	return v, err
}

// recordSamples reports the ticks ss has not accounted for as samples of the
// path that ran last. A chain with no statement started yet drops them.
func (i *Interpreter) recordSamples(ss *sampleState, wait bool) {
	now := ss.tick.Load()
	n := now - ss.last
	ss.last = now
	if n <= 0 || ss.hw == 0 {
		return
	}
	if cap(ss.frames) < ss.hw {
		ss.frames = make([]SampleFrame, 2*ss.hw)
	}
	frames := ss.frames[:ss.hw]
	for k, st := range ss.stack[:ss.hw] {
		file, line, col := posFor(st)
		frames[k] = SampleFrame{File: file, Line: line, Col: col}
	}
	i.sampler.RecordSamples(frames, n, wait)
}
