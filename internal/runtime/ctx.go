// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"fmt"
	"io"

	"jennifer-lang.dev/jennifer/internal/types"
)

// Host is what a builtin can ask of the engine that called it: the callbacks
// into the evaluator (run a function value, call a method by name), the
// run-scoped state, plugin loading and the task's allocation budget. The
// evaluator (*interpreter.Interpreter) implements it and sets BuiltinCtx.Host at
// every call site. Value operations never go through it; only these calls do.
type Host interface {
	// InvokeFunc runs a user-defined (non-builtin) func value for c; move
	// (1-based, 0 for none) names an argument the parameter takes by move.
	InvokeFunc(c BuiltinCtx, fn Value, move int, args []Value) (Value, error)
	// CallNamed runs a top-level method of the calling interpreter by name.
	CallNamed(c BuiltinCtx, name string, args []Value) (Value, error)
	// CallInHost runs a top-level method of the entry program by name.
	CallInHost(c BuiltinCtx, name string, args []Value) (Value, error)
	// MethodSig returns the declared signature of the calling interpreter's
	// method, nil when it defines none.
	MethodSig(name string) *types.FuncSig
	// HasMethod reports whether the calling interpreter defines the method.
	HasMethod(name string) bool
	// HostHasMethod reports whether the entry program defines the method.
	HostHasMethod(name string) bool
	// HostMethodSig is MethodSig for the entry program.
	HostMethodSig(name string) *types.FuncSig
	// HostSharedState returns the run-scoped state stored under key.
	HostSharedState(key string, mk func() any) any
	// LoadPlugin, PluginExports, PluginFunction and PluginConstant back the
	// plugin library (see BuiltinCtx.LoadPlugin).
	LoadPlugin(c BuiltinCtx, path string) (canonical, ns string, err error)
	PluginExports(c BuiltinCtx, fn, canonical, ns string) ([]string, error)
	PluginFunction(c BuiltinCtx, fn, canonical, ns, name string) (Value, error)
	PluginConstant(c BuiltinCtx, fn, canonical, ns, name string) (Value, error)
	// SetAllocBudget and AllocBudget back task.setAllocBudget and its readers.
	SetAllocBudget(c BuiltinCtx, limit int64) error
	AllocBudget(c BuiltinCtx) *AllocBudget
	// ChargeCopy backs BuiltinCtx.ChargeCopy.
	ChargeCopy(c BuiltinCtx, v Value) error
	// SwapOut makes w the calling task's stdout (nil: the program's) and
	// returns the one it replaces. Backs BuiltinCtx.CaptureOut.
	SwapOut(c BuiltinCtx, w io.Writer) io.Writer
}

// Registry is what a library's Install registers its builtins, constants,
// structs and object types on. The evaluator implements it.
type Registry interface {
	RegisterNamespaced(lib, name string, fn Builtin)
	RegisterNamespacedOwned(lib, name string, fn Builtin)
	RegisterNamespacedInPlace(lib, name string, arg int, fn Builtin)
	RegisterNamespacedConsuming(lib, name string, arg int, fn Builtin)
	RegisterNamespacedConst(lib, name string, value Value)
	RegisterNamespacedConstError(lib, name string, err error)
	RegisterNamespacedStruct(lib, name string, fields []types.Field)
	RegisterNamespacedObject(lib, name string, display ObjectDisplayer)
	SetNativeObjectZero(lib, name string, zero NativeObject)
	LookupNamespacedBuiltin(ns, name string) Builtin
}

// BuiltinCtx is the I/O context the interpreter passes to every builtin.
// `Out` is where stdout-like effects write (e.g. `printf`); `In` is the
// reader stdin-consuming builtins read from (e.g. `readLine`); `InREPL`
// is true when the call originates inside the interactive REPL, so
// stdin-consuming builtins can refuse rather than racing the line
// editor for input.
type BuiltinCtx struct {
	Out    io.Writer
	Err    io.Writer
	In     io.Reader
	InREPL bool
	// Call-site position, so a builtin that raises a Jennifer error (via
	// RaiseError) can anchor it at the call - e.g. testing assertions point
	// at the failing `testing.assertEqual(...)` line. Zero when unknown.
	File string
	Line int
	Col  int
	// Depth is the caller frame's call-depth counter (the engine's call chain
	// at the call site, opaque here). A builtin that re-enters the engine
	// (Invoke, CallByName, CallHost) threads it, so the re-entered chain keeps
	// accumulating on the caller's goroutine-local counter instead of
	// resetting: that is what keeps recursion that bounces through such a
	// builtin tripping the catchable call-depth guard rather than overflowing
	// the Go stack fatally. nil when unknown (the counter then starts fresh, as
	// at a true root entry).
	Depth any
	// Host is the calling engine, set at the call site. It backs Invoke so a
	// higher-order builtin (lists.map / filter / reduce / ...) can call back a
	// function-value argument without every library importing the evaluator.
	// Set by the engine; a library never sets it.
	Host Host
	// Frame is the caller's effective global frame (opaque here): the
	// goroutine-local spawn snapshot inside a spawn body, the live globals
	// otherwise. A builtin that re-enters the engine (Invoke of a func-value
	// argument, meta.call) threads it so the callee frame parents there rather
	// than at the live globals - without it a callback or meta.call inside a
	// spawn body reads and writes the main goroutine's globals, an
	// unsynchronised data race. nil when unknown. Set by the engine.
	Frame any
	// MovedArg is 1 + the index of an argument handed over for an in-place
	// change (RegisterNamespacedInPlace) or to keep (RegisterNamespacedConsuming),
	// 0 for none. Set by the engine; read it through Moved.
	MovedArg int
	// StableList says that no callback of this call can write the list in
	// argument 0. False means unknown: a builtin that walks the list while it
	// calls back must walk a copy (CallbackList). Set by the engine.
	StableList bool
	// Cancel is the caller goroutine's running task state (env.root.cancel):
	// non-nil inside a spawn body, nil on the main goroutine. task.cancelled()
	// reads its Cancelled flag as a non-raising poll, so a spawn body can check for
	// cooperative cancellation at an arbitrary point (the loop-checkpoint raise
	// stays the mechanism for stopping a loop).
	Cancel *TaskState
	// Deferring says that the call runs in or below a deferred call. Loops there
	// ignore cancellation, and so does a wait for a child process. Set by the
	// engine.
	Deferring bool
}

// Builtin is a Go-implemented library function callable from Jennifer source.
// The interpreter passes a populated BuiltinCtx; functions that don't need
// I/O can ignore it. Returning Null() for void-like calls is fine.
type Builtin func(ctx BuiltinCtx, args []Value) (Value, error)

// errNoHost is returned by a callback on a context no engine is bound to (a
// bare test BuiltinCtx).
func errNoHost() error { return fmt.Errorf("no interpreter bound to this call context") }

// Moved reports whether argument idx (0-based) was handed over by the call
// site: its old value is dead, so a builtin registered with
// RegisterNamespacedInPlace may change it in place and return it, and one
// registered with RegisterNamespacedConsuming may keep it without a copy.
// Never true for any other argument or builtin.
func (c BuiltinCtx) Moved(idx int) bool { return c.MovedArg == idx+1 }

// CallbackList returns the elements of the list v for a builtin that walks them
// while it calls back into the program: v's own elements when no callback can
// write them, else a copy's, so that the callback's in-place write to the same
// global does not change the elements still to come.
func (c BuiltinCtx) CallbackList(v Value) []Value {
	if !c.StableList {
		v = v.Copy()
	}
	return v.List()
}

// Invoke calls a first-class function value with args, threading the caller's
// call-depth counter so recursion through the callback still trips the catchable
// depth guard. It is the callback bridge for higher-order builtins (lists.map /
// filter / reduce / ...). Errors if fn is not a callable `func` value. A
// builtin func value is called directly; a user function goes through Host.
func (c BuiltinCtx) Invoke(fn Value, args ...Value) (Value, error) {
	return c.InvokeMove(fn, 0, args...)
}

// InvokeMove is Invoke with argument move (1-based; 0 moves nothing) handed
// over: the builtin holds no other reference to it and never reads it again,
// so a user function's parameter binds it without the copy it otherwise
// takes. lists.reduce moves its accumulator this way.
func (c BuiltinCtx) InvokeMove(fn Value, move int, args ...Value) (Value, error) {
	if fn.Kind != KindFunc {
		return Value{}, fmt.Errorf("expected a `func` value, got %s", fn.Kind)
	}
	if fn.IsNullFunc() {
		return Value{}, fmt.Errorf("call of an uninitialized `func` value")
	}
	if c.Host == nil {
		return Value{}, errNoHost()
	}
	if bi, _ := fn.BuiltinFn(); bi != nil {
		v, err := bi(c, args)
		v.Nest = 0
		return v, err
	}
	return c.Host.InvokeFunc(c, fn, move, args)
}

// FuncReturnsOwned reports whether calling fn hands back a value nothing else
// references: a user function the ownership analysis marked ReturnsOwned. A
// caller may then keep the result without a copy.
func FuncReturnsOwned(fn Value) bool {
	if fn.Kind != KindFunc || fn.IsNullFunc() {
		return false
	}
	if bi, _ := fn.BuiltinFn(); bi != nil {
		return false
	}
	m := fn.Fn()
	return m != nil && m.FuncReturnsOwned()
}

// CallByName invokes a top-level method of this call's interpreter by name,
// threading the caller's depth counter and global frame so re-entry from inside
// a spawn body resolves against that goroutine's snapshot rather than the live
// globals. Backs meta.call.
func (c BuiltinCtx) CallByName(name string, args ...Value) (Value, error) {
	if c.Host == nil {
		return Value{}, errNoHost()
	}
	return c.Host.CallNamed(c, name, args)
}

// CallHost invokes a top-level method of the entry program (the program that
// transitively imported the calling module; the caller itself on the entry
// program) by name, threading the caller's depth counter. Backs meta.callMain.
func (c BuiltinCtx) CallHost(name string, args ...Value) (Value, error) {
	if c.Host == nil {
		return Value{}, errNoHost()
	}
	return c.Host.CallInHost(c, name, args)
}

// MethodSig returns the declared signature of the top-level method CallByName
// would dispatch to, nil when none is defined. A dispatcher checks it first to tell a usage error (unknown name,
// wrong arity) from an error the body raises.
func (c BuiltinCtx) MethodSig(name string) *types.FuncSig {
	if c.Host == nil {
		return nil
	}
	return c.Host.MethodSig(name)
}

// HasMethod reports whether the calling interpreter defines a top-level method
// name (meta.defined). False with no engine bound.
func (c BuiltinCtx) HasMethod(name string) bool {
	return c.Host != nil && c.Host.HasMethod(name)
}

// HostHasMethod reports whether the entry program defines a top-level method
// name (meta.definedMain). False with no engine bound.
func (c BuiltinCtx) HostHasMethod(name string) bool {
	return c.Host != nil && c.Host.HostHasMethod(name)
}

// HostMethodSig returns the declared signature of the entry program's top-level
// method name (meta.signatureMain), nil when there is none or no engine bound.
func (c BuiltinCtx) HostMethodSig(name string) *types.FuncSig {
	if c.Host == nil {
		return nil
	}
	return c.Host.HostMethodSig(name)
}

// HostSharedState exposes the owning interpreter's run-scoped shared state to a
// builtin (see Interpreter.HostSharedState). A library resolves its
// cross-module handle-registry through this at call time, rather than closing
// over a per-Install registry that cannot cross a module boundary. mk is not
// called when a caller has no bound interpreter (a bare test BuiltinCtx); the
// returned value is then whatever mk produces, unshared.
func (c BuiltinCtx) HostSharedState(key string, mk func() any) any {
	if c.Host == nil {
		return mk()
	}
	return c.Host.HostSharedState(key, mk)
}

// LoadPlugin loads the module at path (resolved like an `import` written in
// the calling file) and runs its constant initialisers once, returning its
// canonical path and namespace (file stem). A second load of the same file
// returns the cached module, also when it was imported statically. Any failure
// to load is kind "plugin" (generic kinds and `exit` pass through).
func (c BuiltinCtx) LoadPlugin(path string) (canonical, ns string, err error) {
	if c.Host == nil {
		return "", "", KindedError("plugin", "plugin.load: module loading is not enabled in this context (run a program file)")
	}
	return c.Host.LoadPlugin(c, path)
}

// PluginExports lists the names the module exports (functions, constants,
// structs, enums), sorted.
func (c BuiltinCtx) PluginExports(fn, canonical, ns string) ([]string, error) {
	if c.Host == nil {
		return nil, fmt.Errorf("%s: module loading is not enabled in this context", fn)
	}
	return c.Host.PluginExports(c, fn, canonical, ns)
}

// PluginFunction returns the module's exported function name as a func value
// that runs in the module, as `alias.name` without `(` does (M30.20).
func (c BuiltinCtx) PluginFunction(fn, canonical, ns, name string) (Value, error) {
	if c.Host == nil {
		return Value{}, fmt.Errorf("%s: module loading is not enabled in this context", fn)
	}
	return c.Host.PluginFunction(c, fn, canonical, ns, name)
}

// PluginConstant reads the module's exported constant name.
func (c BuiltinCtx) PluginConstant(fn, canonical, ns, name string) (Value, error) {
	if c.Host == nil {
		return Value{}, fmt.Errorf("%s: module loading is not enabled in this context", fn)
	}
	return c.Host.PluginConstant(c, fn, canonical, ns, name)
}

// SetAllocBudget sets the calling task's allocation budget to limit bytes
// (math.MaxInt64: unlimited). The first call creates the budget, with a count of
// zero, nested in the budget the task inherited from its spawner if any; a later
// one changes its limit and keeps the count. A task spawned afterwards shares
// it. limit must be positive; the caller validates it.
func (c BuiltinCtx) SetAllocBudget(limit int64) error {
	if c.Host == nil || c.Depth == nil {
		return fmt.Errorf("no task context to set a budget on")
	}
	return c.Host.SetAllocBudget(c, limit)
}

// AllocBudget returns the calling task's allocation budget, or nil if it has
// none.
func (c BuiltinCtx) AllocBudget() *AllocBudget {
	if c.Host == nil || c.Depth == nil {
		return nil
	}
	return c.Host.AllocBudget(c)
}

// ChargeCopy counts v, a copy the builtin made and keeps, against the calling
// task's allocation budget and returns the budget's "limit" error once it is
// passed. Only for a copy the result does not show (channel.send): a builtin's
// result is charged at its call site.
func (c BuiltinCtx) ChargeCopy(v Value) error {
	if c.Host == nil || c.Depth == nil {
		return nil
	}
	return c.Host.ChargeCopy(c, v)
}
