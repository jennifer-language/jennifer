// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"
	"sync"
	"sync/atomic"
	"unsafe"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// envPool recycles short-lived Environment frames (block bodies + method
// call frames). Jennifer has no closures - a `func` value is an immutable
// handle to a top-level method and captures no frame - so every frame's
// lifetime ends deterministically when the block /
// call returns - the interpreter's execBlock, evalCall, and CallByName
// borrow an env on entry and return it on the way out. sync.Pool is
// per-P internally, so contention across the goroutine boundaries
// `spawn` introduces stays local.
//
// The New() closure returns an env with an already-allocated vars map;
// borrowBlockEnv resets slots per request (either re-slicing the
// existing backing array or growing it when NumSlots demands more).
// releaseBlockEnv clears the vars map and truncates the slot slice so
// the next Get sees a clean frame. Frames escape the pool through
// snapshotForSpawn's deep-copy path, so post-spawn parent-goroutine
// resets don't reach the goroutine's captured state.
var envPool = sync.Pool{
	New: func() any {
		return &Environment{vars: make(map[string]Binding)}
	},
}

// borrowBlockEnv borrows an Environment from the pool for a fresh
// frame with the given parent and slot count. Callers MUST release via
// releaseBlockEnv when the frame's dynamic extent ends (deferred at
// the callsite covers the error / signal paths).
func borrowBlockEnv(parent *Environment, numSlots int) *Environment {
	e := envPool.Get().(*Environment)
	e.parent = parent
	e.root = rootFor(parent, e)
	e.depth = inheritDepth(parent)
	e.chainBytes = inheritChainBytes(parent)
	e.borrowDefs = parent != nil && parent.borrowDefs
	// releaseBlockEnv zeroes every used slot before returning the env
	// to the pool, so the backing array's [0, cap) range is Binding{}
	// on entry - we just re-slice to the requested length. When
	// numSlots exceeds the retained capacity we allocate a fresh
	// backing.
	if numSlots > 0 {
		if cap(e.slots) >= numSlots {
			e.slots = e.slots[:numSlots]
		} else {
			e.slots = make([]Binding, numSlots)
		}
	} else {
		e.slots = e.slots[:0]
	}
	return e
}

// releaseBlockEnv returns a previously-borrowed Environment to the
// pool. Only safe to call when no code retains a pointer to `e` - the
// interpreter's block frames satisfy this because Jennifer has no
// closure form that could capture the env. Slot entries are zeroed
// so the pool doesn't hold compound-value backings live between uses.
func releaseBlockEnv(e *Environment) {
	// Return this frame's recursion-memory contribution to the shared counter
	// before the frame is recycled, so *chainBytes tracks live memory. Tied to
	// the single release path, so it balances every add exactly as the pool's
	// own borrow/release does.
	if e.chainBytes != nil && e.frameBytes != 0 {
		atomic.AddInt64(e.chainBytes, -e.frameBytes)
	}
	// Slot-backed bindings never write vars, so it is almost always empty; the
	// length check skips the range, which walks every bucket on TinyGo.
	if len(e.vars) > 0 {
		for k := range e.vars {
			delete(e.vars, k)
		}
	}
	for i := range e.slots {
		e.slots[i] = Binding{}
	}
	e.parent = nil
	e.root = nil
	e.depth = nil
	e.cancel = nil
	e.chainBytes = nil
	e.frameBytes = 0
	e.borrowDefs = false
	e.gate = nil
	e.slots = e.slots[:0]
	// Drop any deferred calls so a pooled frame never carries a stale one into
	// its next use. finishFrame runs them before release, so this is normally
	// already empty; nil it out to release the backing for GC.
	e.deferred = nil
	envPool.Put(e)
}

// Binding is one entry in an Environment frame: the current value plus the
// declared static type and whether it's a constant. Slot lets
// name-based writes (Assign, execAppend / execIndexAssign /
// execFieldAssign via GetBinding + Assign) can mirror into the
// slot-indexed storage after finding the binding by name. -1 means
// "no slot mirror" (resolver-less path, REPL, tests).
type Binding struct {
	Value    runtime.Value
	DeclType types.Type
	IsConst  bool
	// Owned is set on a parameter the call bound by copy or by move, never on
	// one it borrowed: the frame then solely owns the value, and a `return`
	// may hand a field of it to the result without a copy
	// (FieldAccessExpr.Move, M30.2). False wherever that is not known.
	Owned bool
	Slot  int
	// Name is the binding's identifier. For a slot-backed binding (Slot >= 0)
	// it lives only in the slot - the name map is not written on the hot
	// DefineAt path - so the name-based lookups (Get / Assign / spawn snapshot)
	// scan the frame's small, pooled slot slice by Name instead of allocating a
	// map entry per binding. Empty on an unused slot (borrowBlockEnv zeroes
	// released slots to Binding{}), which never matches a real identifier.
	Name string
}

// Environment is a lexically-scoped symbol table.
// Parent chains form the scope stack; Define adds to the current frame only.
// Lookups walk outward. The spec forbids shadowing, so Define returns an error
// if any visible parent already binds the name.
//
// After Resolve() runs on the AST, every variable reference
// carries a (Depth, Slot) coordinate the runtime can use to skip the
// name-map walk. The slot-indexed storage lives in `slots` alongside
// the name map; DefineAt / GetAt / AssignAt operate on it. The name
// map remains as the fallback path for the REPL (which spans multiple
// resolver-less parses) and for any test that hand-builds AST
// fragments without slot annotations.
type Environment struct {
	parent *Environment
	vars   map[string]Binding
	slots  []Binding
	// cached pointer to the outermost ancestor of this
	// environment (the "root" - either the interpreter's global env
	// or a spawn snapshot's globals frame). Set once at construction
	// and inherited from the parent, so effectiveGlobal() becomes an
	// O(1) field read instead of an O(depth) parent-chain walk.
	root *Environment
	// depth points at the call-depth counter for this frame's logical call
	// chain: the number of Jennifer method calls currently nested on the Go
	// stack. evalCall bumps it on entry and drops it on exit, raising a
	// catchable error at limits.MaxCallDepth before the Go goroutine stack
	// overflows fatally.
	//
	// It is a *pointer* (not a plain int on the root env) so one counter can be
	// shared down a call chain while staying isolated *across* chains that run
	// concurrently. A fresh counter is minted at every goroutine root (i.global,
	// a spawn snapshot root) and at every cross-interpreter dispatch entry
	// (CallMethodWith gives a handler its own counter), and inherited from the
	// parent frame everywhere else. That isolation is what lets several spawned
	// workers dispatch handlers into the *shared* host interpreter concurrently
	// without racing on one host-global counter - evalCall threads env.depth
	// onto the callee frame, so a handler's nested calls accumulate on the
	// handler's own counter, not effectiveGlobal's shared one.
	depth *CallChain
	// deferred holds this frame's `defer`red calls, appended as each
	// DeferStmt runs and executed LIFO by finishFrame when the frame exits
	// (see execDefer / finishFrame). nil for the overwhelming majority of
	// frames (no defer), so the frame-exit check is a cheap len == 0 test.
	deferred []deferredCall
	// cancel points at the running spawn task's state (for its Cancelled flag), and
	// is set (non-nil) only on a spawn snapshot's root frame - every frame in that
	// goroutine reaches it via env.root, so a loop checkpoint reads env.root.cancel
	// to observe cooperative cancellation. nil on the main goroutine's root
	// (i.global) and on pooled block frames (they read through env.root, never
	// carry their own).
	cancel *runtime.TaskState
	// chainBytes points at the goroutine-local recursion memory counter: the sum
	// of runtime.ShallowValueBytes over every value copy currently live along this call
	// chain. Every frame in a goroutine shares one counter (a call frame parents
	// at the goroutine root via effectiveGlobal, so the pointer is inherited
	// transitively), and a fresh one is minted at each goroutine root (i.global, a
	// spawn snapshot root). Accessed atomically because concurrent meta.callMain
	// handlers re-root at the shared host global and so share its counter. The
	// call-site guard raises a catchable "limit" when it tops MaxCopyChainBytes.
	chainBytes *int64
	// frameBytes is how much this frame added to *chainBytes (copying stores into
	// its own bindings), subtracted back when the frame is released - so the
	// counter tracks live memory, not cumulative. Frame-local (one goroutine owns
	// its frame), so it needs no atomic.
	frameBytes int64
	// borrowDefs enables local-binding borrow (DefineStmt.Borrow) for defs run
	// in this frame. Set true on a method call frame whose borrow context holds
	// (methodBorrowCtx) and inherited by the body's nested block frames, so an
	// in-method `def` can alias its initializer instead of copying it under the
	// same soundness gate as a borrowed parameter. False on the global root, a
	// spawn snapshot root, and every top-level frame, so those defs always copy.
	borrowDefs bool
	// gate is set only on the entry program's live global frame, from the run's
	// first spawn on: writes to its bindings then go through the gate, so a task
	// reading them from another module's call (see hostgate.go) never sees a
	// write in progress.
	gate *hostGate
}

// rootCancel returns this frame's goroutine-local task state (the running spawn's
// Cancelled flag), or nil when the frame is not inside a cancellable spawn. Read
// at loop checkpoints and threaded into BuiltinCtx so task.cancelled() can poll
// it.
func (e *Environment) rootCancel() *runtime.TaskState {
	if e == nil {
		return nil
	}
	if e.root != nil && e.root.cancel != nil {
		return e.root.cancel
	}
	if e.depth != nil {
		return e.depth.cancel
	}
	return nil
}

// deferring reports whether this frame runs in or below a deferred call.
func (e *Environment) deferring() bool { return e.depth != nil && e.depth.deferring > 0 }

// rootFor computes the root marker for a fresh Environment. When
// parent is nil the env IS the root (globals frame or a spawn
// globals snapshot); otherwise inherit whatever the parent's root
// points at.
func rootFor(parent, self *Environment) *Environment {
	if parent == nil {
		return self
	}
	if parent.root != nil {
		return parent.root
	}
	return parent
}

// counterLine is the span a goroutine's counters are padded to: two cache
// lines, since some CPUs prefetch lines in adjacent pairs.
const counterLine = 128

// CallChain and chainCell hold one goroutine's counters alone on their cache
// lines. The depth counter is bumped on every operand evaluated, so two
// goroutines' counters allocated side by side (8 bytes each, the same size
// class) would share a line, and parallel spawn workers would contend for it on
// every expression (false sharing).
//
// A CallChain is one logical call chain's state, threaded across every dispatch
// boundary (module call, func value, callback, meta.call / callMain): n is the
// call-depth counter and prof the statement profiler's
// nested-statement time accumulator. prof lives here rather than on a root env
// because a chain can re-root (a meta.callMain handler runs from the host's
// global, the same root as the statement that reached it, and concurrent
// workers share that root), while the chain itself is goroutine-local.
type CallChain struct {
	callChainState
	// The padding is computed from the fields' size, which differs between
	// 64- and 32-bit targets (int, uintptr and pointers are 4 bytes on 386 /
	// arm) and between builds (jennifer-tiny's stack guard), so the struct
	// fills a whole number of counterLines on each.
	_ [(counterLine - unsafe.Sizeof(callChainState{})%counterLine) % counterLine]byte
}

// callChainState is CallChain's fields; see CallChain.
type callChainState struct {
	n    int
	prof int64
	// wait is the time the running statement has spent blocked in a builtin
	// (time.sleep, channel.recv, httpd.accept, ...), kept apart from its self
	// time; saved and reset per statement like prof.
	wait int64
	// active counts, per statement, the activations of it currently running on
	// this chain, so a recursive statement's cumulative time is recorded only by
	// its outermost activation (nested ones are already inside that time).
	// Allocated on first use, only while profiling statements.
	active map[parser.Stmt]int32
	// samp is this chain's statement stack under `jennifer profile --sample`
	// (sampling.go), set up by the first sampled statement. Held inline, not
	// behind a pointer, as the sampled path reads it per statement.
	samp sampleState
	// track is this chain's track in the call timeline of `jennifer profile
	// --format=trace`, 0 until it has one (traceTrack).
	track int
	// dbg is this chain's statement stack and step state under `jennifer
	// debug` (debug.go), set up by the chain's first statement there.
	dbg *dbgChain
	// cancel is the spawned task this chain runs in (nil on the main
	// goroutine). It travels with the chain into another module's functions,
	// whose frames root at that module's globals rather than the spawn
	// snapshot, so task.cancel reaches a loop or a blocking builtin there too.
	cancel *runtime.TaskState
	// stack is jennifer-tiny's stack-bytes guard (stackguard_tiny.go); an empty
	// struct in the default binary.
	stack stackGuard
	// budget is the allocation budget this chain's task counts against
	// (task.setAllocBudget), nil when it has none: the charged paths then cost
	// one nil check. A spawn copies its parent chain's pointer, so tasks spawned
	// under a budget share it.
	budget *runtime.AllocBudget
	// hostRoot is the global snapshot of a task spawned by the entry program's
	// own code. When the task reaches the entry program again through a module
	// (meta.callMain, a func value called there), it runs against this snapshot,
	// as the rest of its code does. nil on the main goroutine and on a task
	// spawned in a module.
	hostRoot *Environment
	// roGlobal is the entry program's live global frame while this chain, a
	// task spawned in a module, runs entry-program code (roReads deep): it may
	// read those globals, under the host gate, but not write them.
	roGlobal *Environment
	roReads  int
	// ret is the value of the `return` that ended the innermost function body
	// on this chain, until its call site takes it (setReturn / takeReturn).
	ret runtime.Value
	// deferring counts the deferred-call runs in progress on this chain: loops
	// under one ignore cancellation (loopCheckpoint).
	deferring int
	// gateHeld marks a write statement holding the host gate, so the binding
	// write it ends with does not take the gate again.
	gateHeld bool
	// initOf is the load whose constant initialisers this chain runs, or
	// which started this chain's task from one (directly or through further
	// spawns); plugin.load refuses while that load runs (see
	// Interpreter.LoadPlugin).
	initOf *loadToken
}

type chainCell struct {
	n int64
	_ [counterLine - 8]byte
}

// newDepthCounter mints a fresh call-depth counter on its own cache lines.
func newDepthCounter() *CallChain { return new(CallChain) }

// inheritDepth returns the call-depth counter a new frame should carry: the
// parent's (so a call chain shares one counter) or, at a goroutine root
// (parent == nil), a fresh one. A cross-interpreter dispatch overrides the
// result with a fresh counter of its own; see CallMethodWith.
func inheritDepth(parent *Environment) *CallChain {
	if parent != nil && parent.depth != nil {
		return parent.depth
	}
	return newDepthCounter()
}

// inheritChainBytes returns the recursion-memory counter a new frame carries:
// the parent's (so every frame in a goroutine shares one counter) or, at a
// goroutine root (parent == nil), a fresh one. Mirrors inheritDepth.
func inheritChainBytes(parent *Environment) *int64 {
	if parent != nil && parent.chainBytes != nil {
		return parent.chainBytes
	}
	return &new(chainCell).n
}

func NewEnvironment(parent *Environment) *Environment {
	env := &Environment{
		parent: parent,
		vars:   make(map[string]Binding),
	}
	env.root = rootFor(parent, env)
	env.depth = inheritDepth(parent)
	env.chainBytes = inheritChainBytes(parent)
	env.borrowDefs = parent != nil && parent.borrowDefs
	return env
}

// NewEnvironmentSized creates an environment pre-sized to hold
// numSlots slot-indexed bindings, plus the fallback name map. Called
// from execBlock when Block.NumSlots is nonzero (i.e., the resolver
// pre-computed the slot count).
func NewEnvironmentSized(parent *Environment, numSlots int) *Environment {
	env := &Environment{
		parent: parent,
		vars:   make(map[string]Binding),
	}
	env.root = rootFor(parent, env)
	env.depth = inheritDepth(parent)
	env.chainBytes = inheritChainBytes(parent)
	env.borrowDefs = parent != nil && parent.borrowDefs
	if numSlots > 0 {
		env.slots = make([]Binding, numSlots)
	}
	return env
}

// DefineAt records a binding at the given slot index in the current
// frame. Also mirrors into the name map so name-based lookups (REPL,
// GetBinding by name, tests) keep working. Returns the same no-shadow
// error as Define when the name collides with an enclosing binding,
// though for resolver-generated slot writes that check has already
// happened at parse time.
// markOwned records that the parameter in slot holds a value the call copied or
// moved in (Binding.Owned).
func (e *Environment) markOwned(slot int) {
	if slot >= 0 && slot < len(e.slots) {
		e.slots[slot].Owned = true
	}
}

func (e *Environment) DefineAt(slot int, name string, val runtime.Value, declType types.Type, isConst bool) error {
	b := Binding{Value: val, DeclType: declType, IsConst: isConst, Slot: slot, Name: name}
	if slot < 0 {
		// Name-based fallback (REPL, hand-built ASTs): the resolver did not
		// stamp a slot, so this path keeps the enclosing-scope shadow check and
		// records the binding in the name map.
		if e.existsInChain(name) {
			return fmt.Errorf("name %q is already defined in an enclosing scope", name)
		}
		e.vars[name] = b
		return nil
	}
	// Slot-backed (resolved) binding. The resolver already rejected shadowing at
	// parse time. Write only the slot - not the name map - so the hot call /
	// block path allocates nothing per binding; the name travels in the slot
	// (b.Name) for the rare name-based readers.
	if slot >= len(e.slots) {
		// Grow to fit. The NumSlots hint from the resolver should have made this
		// unnecessary, but the safety net keeps resolver-less paths working.
		grown := make([]Binding, slot+1)
		copy(grown, e.slots)
		e.slots = grown
	}
	e.slots[slot] = b
	return nil
}

// lookupLocal finds a binding by name in THIS frame only, returning the binding,
// its slot index (or -1 for a name-map binding), and whether it was found.
// Slot-backed bindings (scanned by Name) take precedence; the name map is the
// fallback for resolver-less defines. Real identifiers are non-empty, so the
// zeroed unused slots (Name == "") never match.
func (e *Environment) lookupLocal(name string) (Binding, int, bool) {
	for i := range e.slots {
		if e.slots[i].Name == name {
			return e.slots[i], i, true
		}
	}
	if b, ok := e.vars[name]; ok {
		return b, -1, true
	}
	return Binding{}, -1, false
}

// lookupIn is cur.lookupLocal for a read by this frame's chain, through the
// host gate when the chain reads the live host globals read-only.
func (e *Environment) lookupIn(cur *Environment, name string) (Binding, int, bool) {
	if cur.gate != nil && e.roRead(cur) {
		return cur.sharedLookup(name)
	}
	return cur.lookupLocal(name)
}

// GetAt reads a binding by (depth, slot). Walks depth parent pointers
// then indexes into slots. Returns the fallback name-based Get error
// on a bad address so the runtime error text stays uniform.
func (e *Environment) GetAt(depth, slot int, name string) (runtime.Value, error) {
	cur := e
	for d := 0; d < depth; d++ {
		if cur.parent == nil {
			return runtime.Value{}, fmt.Errorf("undefined variable %q", name)
		}
		cur = cur.parent
	}
	if slot < 0 || slot >= len(cur.slots) {
		// Slot outside range: fall back to name lookup at this depth
		// (covers method-body defs added at runtime by test paths).
		if b, ok := cur.vars[name]; ok {
			return b.Value, nil
		}
		return runtime.Value{}, fmt.Errorf("undefined variable %q", name)
	}
	if cur.gate != nil && e.roRead(cur) {
		b := cur.sharedSlot(slot)
		if b.Name == "" {
			return runtime.Value{}, beforeDefinition(name, "read")
		}
		return b.Value, nil
	}
	b := &cur.slots[slot]
	if b.Name == "" {
		return runtime.Value{}, beforeDefinition(name, "read")
	}
	return b.Value, nil
}

// beforeDefinition is the error for a resolved global slot whose `def` has
// not run yet: a hoisted function, called during top-level init, reaching a
// variable defined further down.
func beforeDefinition(name, what string) error {
	access := "read"
	if what != "read" {
		access = "write"
	}
	return fmt.Errorf("variable $%s is %s before its definition has run; top-level variables are defined in source order, so define it above the code that first reaches this %s", name, what, access)
}

// GetBindingAt is the metadata companion to GetAt.
func (e *Environment) GetBindingAt(depth, slot int, name string) (Binding, error) {
	cur := e
	for d := 0; d < depth; d++ {
		if cur.parent == nil {
			return Binding{}, fmt.Errorf("undefined %q", name)
		}
		cur = cur.parent
	}
	if slot < 0 || slot >= len(cur.slots) {
		if b, ok := cur.vars[name]; ok {
			return b, nil
		}
		return Binding{}, fmt.Errorf("undefined %q", name)
	}
	if cur.gate != nil && e.roRead(cur) {
		return cur.sharedSlot(slot), nil
	}
	return cur.slots[slot], nil
}

// getBindingRoot / assignRoot fetch and write the binding named by a resolved
// root VarExpr - the target of `$x[i] = ...`, `$x[] = ...`, `$x.f = ...`. They
// take the (Depth, Slot) fast path when the resolver stamped it (no name-map
// hash per mutation), and fall back to the chain-walking name path otherwise
// (REPL / hand-built ASTs, where Slot is -1). GetBindingAt / AssignAt only
// consult the frame at Depth on a slot miss, so the guard on Slot >= 0 is what
// keeps the unresolved path (where the binding may live in an enclosing frame)
// correct.
func (e *Environment) getBindingRoot(v *parser.VarExpr) (Binding, error) {
	if v.Slot >= 0 {
		b, err := e.GetBindingAt(v.Depth, v.Slot, v.Name)
		if err == nil && b.Name == "" {
			return b, errBeforeDef{beforeDefinition(v.Name, "changed")}
		}
		return b, err
	}
	return e.GetBinding(v.Name)
}

// errBeforeDef marks getBindingRoot's error for a global whose `def` has not
// run, so the mutation sites report it instead of "undefined variable".
type errBeforeDef struct{ error }

// rootErrMsg is the message for an lvalue root getBindingRoot could not fetch.
func rootErrMsg(name string, err error) string {
	if bd, ok := err.(errBeforeDef); ok {
		return bd.Error()
	}
	return fmt.Sprintf("undefined variable %q", name)
}

func (e *Environment) assignRoot(v *parser.VarExpr, val runtime.Value) error {
	if v.Slot >= 0 {
		return e.AssignAt(v.Depth, v.Slot, v.Name, val)
	}
	return e.Assign(v.Name, val)
}

// AssignAt writes a new value to the binding at (depth, slot). Const
// and type-mismatch checks match the name-based Assign path.
func (e *Environment) AssignAt(depth, slot int, name string, val runtime.Value) error {
	cur := e
	for d := 0; d < depth; d++ {
		if cur.parent == nil {
			return fmt.Errorf("undefined variable %q", name)
		}
		cur = cur.parent
	}
	if slot < 0 || slot >= len(cur.slots) {
		// Fall back to the name path.
		return e.Assign(name, val)
	}
	if cur.gate != nil {
		g, err := e.hostWriteGate(cur, name)
		if err != nil {
			return err
		}
		err = cur.assignSlot(slot, name, val)
		e.hostWriteDone(g)
		return err
	}
	return cur.assignSlot(slot, name, val)
}

// assignSlot is AssignAt's write to slot in this frame.
func (cur *Environment) assignSlot(slot int, name string, val runtime.Value) error {
	b := cur.slots[slot]
	if b.Name == "" {
		return beforeDefinition(name, "assigned")
	}
	if b.IsConst {
		return fmt.Errorf("cannot assign to constant %q", name)
	}
	val = nullToFunc(val, b.DeclType)
	if !val.MatchesDeclared(b.DeclType) {
		return fmt.Errorf("cannot assign %s to %s variable %q", mismatchLabel(val), b.DeclType, name)
	}
	b.Value = val
	cur.slots[slot] = b
	if cur.gate != nil {
		cur.gate.unshare(name)
	}
	// The slot is authoritative for a slot-backed binding; name-based readers
	// (Get / GetBinding / snapshotForSpawn) consult the slot when Slot >= 0, so
	// we do not mirror the whole Binding into cur.vars on this hot write
	// path (every `$i = $i + 1;` in a resolved loop). The vars entry from
	// DefineAt stays as the name -> (Slot, metadata) record.
	return nil
}

// Define introduces a new binding in the current frame.
// Returns an error if the name already exists in this frame or any enclosing
// scope (spec: lower scopes may not overwrite existing bindings).
func (e *Environment) Define(name string, val runtime.Value, declType types.Type, isConst bool) error {
	if e.existsInChain(name) {
		return fmt.Errorf("name %q is already defined in an enclosing scope", name)
	}
	e.vars[name] = Binding{Value: val, DeclType: declType, IsConst: isConst, Slot: -1}
	return nil
}

// Assign updates an existing binding, walking up the parent chain to find it.
// Errors if the name is undefined, refers to a constant, or the new value's
// kind doesn't match the declared type. When the binding was
// installed via DefineAt (Slot >= 0), mirror the write into
// cur.slots[Slot] so a subsequent GetAt sees the update.
func (e *Environment) Assign(name string, val runtime.Value) error {
	for cur := e; cur != nil; cur = cur.parent {
		if b, si, ok := e.lookupIn(cur, name); ok {
			if cur.gate != nil {
				g, err := e.hostWriteGate(cur, name)
				if err != nil {
					return err
				}
				defer e.hostWriteDone(g)
			}
			if b.IsConst {
				return fmt.Errorf("cannot assign to constant %q", name)
			}
			val = nullToFunc(val, b.DeclType)
			if !val.MatchesDeclared(b.DeclType) {
				return fmt.Errorf("cannot assign %s to %s variable %q", mismatchLabel(val), b.DeclType, name)
			}
			b.Value = val
			if cur.gate != nil {
				cur.gate.unshare(name)
			}
			if si >= 0 {
				cur.slots[si] = b
			} else {
				cur.vars[name] = b
			}
			return nil
		}
	}
	return fmt.Errorf("undefined variable %q", name)
}

// Get looks up a name, walking outward. For a slot-backed binding the value
// returned by lookupLocal comes straight from the (authoritative) slot.
func (e *Environment) Get(name string) (runtime.Value, error) {
	for cur := e; cur != nil; cur = cur.parent {
		if b, _, ok := e.lookupIn(cur, name); ok {
			return b.Value, nil
		}
	}
	return runtime.Value{}, fmt.Errorf("undefined variable %q", name)
}

// GetBinding looks up a binding (value + metadata) by name, walking outward.
// Used by callers that need to distinguish constants from variables.
func (e *Environment) GetBinding(name string) (Binding, error) {
	for cur := e; cur != nil; cur = cur.parent {
		if b, _, ok := e.lookupIn(cur, name); ok {
			return b, nil
		}
	}
	return Binding{}, fmt.Errorf("undefined %q", name)
}

// copyBindingsInto copies this frame's live bindings into dst as detached,
// name-based (Slot -1) deep copies - the slot-backed bindings (scanned by Name,
// the common case, as DefineAt does not mirror them into the name map)
// followed by the name-map fallback. A name already present in dst (an inner
// binding shadowing an outer one during snapshotForSpawn's local walk) is left
// untouched. This is the one place a spawn snapshot reconstructs a frame's
// name->value view from its slots.
func (e *Environment) copyBindingsInto(dst map[string]Binding) {
	e.copyBindingsFilteredInto(dst, nil)
}

// copyBindingsFilteredInto copies this frame's bindings into dst, skipping names
// already present. When want is non-nil, only bindings whose name is in want are
// copied - the spawn-capture optimization uses this to copy just the globals a
// spawn body needs, instead of the whole global frame. A nil want copies all.
func (e *Environment) copyBindingsFilteredInto(dst map[string]Binding, want map[string]bool) {
	for i := range e.slots {
		b := e.slots[i]
		if b.Name == "" {
			continue
		}
		if want != nil && !want[b.Name] {
			continue
		}
		if _, exists := dst[b.Name]; exists {
			continue
		}
		dst[b.Name] = Binding{Value: b.Value.Copy(), DeclType: b.DeclType, IsConst: b.IsConst, Slot: -1, Name: b.Name}
	}
	for name, b := range e.vars {
		if want != nil && !want[name] {
			continue
		}
		if _, exists := dst[name]; exists {
			continue
		}
		dst[name] = Binding{Value: b.Value.Copy(), DeclType: b.DeclType, IsConst: b.IsConst, Slot: -1, Name: name}
	}
}

func (e *Environment) existsInChain(name string) bool {
	for cur := e; cur != nil; cur = cur.parent {
		if _, _, ok := cur.lookupLocal(name); ok {
			return true
		}
	}
	return false
}
