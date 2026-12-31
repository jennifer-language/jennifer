// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"fmt"
	"math"
	"sync/atomic"
)

// AllocBudget is a task's allocation budget (task.setAllocBudget): a counter of
// the bytes the task has allocated as values grew, and the limit past which the
// next charged operation raises a catchable Error{kind: "limit"}. Go cannot
// measure one goroutine's live memory, so the count is cumulative: it grows with
// every eager copy, append, growing index write, field write, string
// concatenation, literal and builtin result, and never shrinks.
//
// A budget hangs off the goroutine's CallChain, so it follows the chain into
// another module's functions and func values, and costs a goroutine without one
// a single nil check per charged operation. A task spawned by a task with a
// budget shares the same *AllocBudget (a request's helper tasks count toward the
// request), so the fields are atomic. A task that sets a budget while it runs
// under an inherited one gets a budget of its own nested in it: its charges
// count toward both, and either limit raises (a per-request budget under a
// server that has one).
type AllocBudget struct {
	// parent is the budget this one is nested in (nil for an outermost one);
	// every charge also counts there.
	parent *AllocBudget
	// owner is the call chain (the task) that set the budget, opaque here. A
	// later task.setAllocBudget from the same task changes this budget's limit;
	// one from a task that inherited it nests a new budget.
	owner any
	used  atomic.Int64
	// limit is the configured limit (math.MaxInt64: unlimited), reported in the
	// error.
	limit atomic.Int64
	// trip is the count past which the next check raises: the limit, moved up by
	// allocRecoveryBytes past the count at each raise so the code that catches
	// the error (log it, answer a request) can run, and a task that keeps
	// allocating raises again.
	trip atomic.Int64
}

// allocRecoveryBytes is how far past the count a raise moves the next trip
// point: room for the handler that catches the error, small enough that a task
// catching and carrying on raises again soon.
const allocRecoveryBytes = 1 << 20

// NewAllocBudget returns a budget nested in parent (nil for an outermost one),
// set by the call chain owner. The caller sets its limit.
func NewAllocBudget(parent *AllocBudget, owner any) *AllocBudget {
	return &AllocBudget{parent: parent, owner: owner}
}

// Owner returns the call chain that set the budget.
func (b *AllocBudget) Owner() any { return b.owner }

// Positioned is anything with a source position: a parser node, or the
// evaluator's synthetic position.
type Positioned interface {
	Pos() (line, col int)
	Filename() string
}

// SetLimit sets the budget's limit; the count is kept. A limit of math.MaxInt64
// lifts it. A count already past the new limit raises at the next charge.
func (b *AllocBudget) SetLimit(limit int64) {
	b.limit.Store(limit)
	b.trip.Store(limit)
}

// Used returns the bytes counted so far.
func (b *AllocBudget) Used() int64 { return b.used.Load() }

// Limit returns the configured limit (math.MaxInt64 when lifted).
func (b *AllocBudget) Limit() int64 { return b.limit.Load() }

// Add counts n bytes, here and in every enclosing budget, without checking the
// limits; the next check raises.
func (b *AllocBudget) Add(n int64) {
	if n <= 0 {
		return
	}
	for ; b != nil; b = b.parent {
		b.used.Add(n)
	}
}

// release takes back n bytes counted for a buffer that is gone.
func (b *AllocBudget) release(n int64) {
	for ; b != nil; b = b.parent {
		b.used.Add(-n)
	}
}

// Check raises the error of the innermost budget (this one or an enclosing one)
// whose count has passed its trip point, else returns nil.
func (b *AllocBudget) Check() *RuntimeError {
	for ; b != nil; b = b.parent {
		if e := b.checkOne(); e != nil {
			return e
		}
	}
	return nil
}

// checkOne raises the budget error when the count has passed the trip point, and
// moves the trip point allocRecoveryBytes past the count. Of tasks sharing the
// budget that see the same crossing, only the one that moves the point raises.
func (b *AllocBudget) checkOne() *RuntimeError {
	u := b.used.Load()
	t := b.trip.Load()
	if u <= t {
		return nil
	}
	next := int64(math.MaxInt64)
	if u < math.MaxInt64-allocRecoveryBytes {
		next = u + allocRecoveryBytes
	}
	if !b.trip.CompareAndSwap(t, next) {
		return nil
	}
	return &RuntimeError{
		Kind: "limit",
		Msg:  fmt.Sprintf("task allocation budget exceeded: %d bytes allocated, over the %d-byte budget set by task.setAllocBudget", u, b.limit.Load()),
	}
}

// ChargeAt counts n bytes and returns the positioned budget error if the count
// has passed the limit, else nil. An operation that allocated nothing (a
// builtin returning a scalar) is not checked, so a task.setAllocBudget lowering
// the limit below the count does not raise at its own call.
func (b *AllocBudget) ChargeAt(n int64, at Positioned) error {
	if n <= 0 {
		return nil
	}
	b.Add(n)
	if e := b.Check(); e != nil {
		e.Line, e.Col = at.Pos()
		e.File = at.Filename()
		return e
	}
	return nil
}
