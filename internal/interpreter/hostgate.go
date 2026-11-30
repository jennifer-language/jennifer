// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"
	"sync"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// Re-entering the entry program (the host) from another module's code.
//
// A module reaches the host's functions through meta.callMain or by calling a
// func value the host handed it (a web handler). Where that call runs depends
// on the call chain that makes it:
//
//   - the main goroutine (or a root entry with no task): the live host globals,
//     as any host code it runs;
//   - a task spawned by the host's own code: that task's global snapshot
//     (CallChain.hostRoot), so the call sees and changes what the rest of the
//     task sees and changes, never the main goroutine's globals;
//   - a task spawned inside a module (a web server's per-request worker): the
//     live host globals, read-only. A write to one throws.
//
// The read-only tasks run beside the main goroutine, the only writer of the
// live host globals. From the run's first spawn on (every task descends from a
// spawn the main goroutine made, so the main goroutine sets it before any
// reader exists) the live global frame carries the host gate: each read by a
// read-only task and each write by the main goroutine holds its mutex for that
// one access. A read hands out the binding's value without a copy and marks the
// binding shared; a write that would change a shared value in place copies it
// first, so a value a task has read never changes under it. Nothing holds the
// gate across a call or a wait.

// hostGate orders single accesses to the live host globals. shared names the
// bindings a read-only task has read without a copy; only the gate's holder
// touches it, so the slots themselves stay written by the main goroutine alone.
type hostGate struct {
	mu     sync.Mutex
	shared map[string]bool
}

// share and unshare run under mu.
func (g *hostGate) share(name string) {
	if g.shared == nil {
		g.shared = map[string]bool{}
	}
	g.shared[name] = true
}

func (g *hostGate) unshare(name string) {
	if g.shared != nil {
		delete(g.shared, name)
	}
}

// takeShared reports whether a task has read the binding name since its value
// was last replaced, and forgets it: the caller, holding the gate for an
// in-place write, then changes a copy and stores it.
func (g *hostGate) takeShared(name string) bool {
	if !g.shared[name] {
		return false
	}
	delete(g.shared, name)
	return true
}

// enableHostGate turns the gate on for the host's live global frame. Called at
// every spawn; only the first one, always on the main goroutine, changes
// anything, and the `go` statement that starts the task orders it before any
// read on another goroutine.
func (i *Interpreter) enableHostGate() {
	h := i.Host()
	if h.global == nil || h.global.gate != nil {
		return
	}
	h.global.gate = &h.gate
}

// enterHost picks the global frame a call from another interpreter runs
// against in this (host) interpreter, for the chain making it: nil for the
// live globals, or the task's own snapshot. ro reports a read-only entry,
// which the caller ends with exitHost.
func (i *Interpreter) enterHost(chain *CallChain) (root *Environment, ro bool) {
	if chain == nil || chain.cancel == nil {
		return nil, false
	}
	if chain.hostRoot != nil {
		return chain.hostRoot, false
	}
	if i.global == nil || i.global.gate == nil {
		// No spawn has enabled the gate on this host: the chain is a task of
		// another run or interpreter (a test harness), with no concurrent
		// writer the gate would order.
		return nil, false
	}
	chain.roGlobal = i.global
	chain.roReads++
	return nil, true
}

func (i *Interpreter) exitHost(chain *CallChain) {
	chain.roReads--
	if chain.roReads == 0 {
		chain.roGlobal = nil
	}
}

// isHost reports whether i is an entry program rather than a module.
func (i *Interpreter) isHost() bool { return i.host == nil }

// roRead reports whether this frame's chain reads frame f as a read-only
// host entry, which must take the gate.
func (e *Environment) roRead(f *Environment) bool {
	return f.gate != nil && e.depth != nil && e.depth.roGlobal == f
}

// sharedSlot reads slot of the live host frame f for a read-only task, under
// the gate, and marks the binding shared (see the overview above).
func (f *Environment) sharedSlot(slot int) Binding {
	f.gate.mu.Lock()
	b := f.slots[slot]
	if b.Name != "" {
		f.gate.share(b.Name)
	}
	f.gate.mu.Unlock()
	return b
}

// sharedLookup is lookupLocal on the live host frame f for a read-only task.
func (f *Environment) sharedLookup(name string) (Binding, int, bool) {
	f.gate.mu.Lock()
	defer f.gate.mu.Unlock()
	b, si, ok := f.lookupLocal(name)
	if ok {
		f.gate.share(name)
	}
	return b, si, ok
}

// hostWriteGate guards a write by this frame's chain to a binding of frame f.
// It returns the gate to release with hostWriteDone (nil when there is none to
// take), or an error when the chain is a read-only host entry.
func (e *Environment) hostWriteGate(f *Environment, name string) (*hostGate, error) {
	if f.gate == nil {
		return nil, nil
	}
	chain := e.depth
	if chain != nil && chain.roGlobal == f {
		return nil, readOnlyErr(name)
	}
	if chain != nil && chain.gateHeld {
		return nil, nil
	}
	f.gate.mu.Lock()
	if chain != nil {
		chain.gateHeld = true
	}
	return f.gate, nil
}

func (e *Environment) hostWriteDone(g *hostGate) {
	if g == nil {
		return
	}
	if e.depth != nil {
		e.depth.gateHeld = false
	}
	g.mu.Unlock()
}

// hostReadOnly is hostWriteGate's refusal, checked before a write statement
// evaluates its value, so a refused write has no side effects either.
func (e *Environment) hostReadOnly(v *parser.VarExpr) error {
	if e.depth == nil || e.depth.roGlobal == nil {
		return nil
	}
	if f := e.bindingFrame(v); f != nil && f == e.depth.roGlobal {
		return readOnlyErr(v.Name)
	}
	return nil
}

func readOnlyErr(name string) error {
	return fmt.Errorf("a task started in a module cannot change the main program's global $%s; keep shared state in a kv store or send it over a channel", name)
}

// bindingFrame returns the frame holding the binding a resolved (or
// name-only) root variable names, or nil when it is not found.
func (e *Environment) bindingFrame(v *parser.VarExpr) *Environment {
	if v.Slot >= 0 {
		cur := e
		for d := 0; d < v.Depth; d++ {
			if cur.parent == nil {
				return nil
			}
			cur = cur.parent
		}
		return cur
	}
	for cur := e; cur != nil; cur = cur.parent {
		var ok bool
		if e.roRead(cur) {
			_, _, ok = cur.sharedLookup(v.Name)
		} else {
			_, _, ok = cur.lookupLocal(v.Name)
		}
		if ok {
			return cur
		}
	}
	return nil
}
