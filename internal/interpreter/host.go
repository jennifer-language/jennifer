// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"
	"io"
	"sort"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// The evaluator's side of runtime.Host: the calls a builtin makes back into
// the engine through its BuiltinCtx. BuiltinCtx.Depth and BuiltinCtx.Frame are
// opaque in the runtime; here they are the caller's *CallChain and its
// effective global *Environment.

var _ runtime.Host = (*Interpreter)(nil)
var _ runtime.Registry = (*Interpreter)(nil)

// ctxChain returns the caller's call chain a BuiltinCtx carries (nil if none).
func ctxChain(c runtime.BuiltinCtx) *CallChain {
	ch, _ := c.Depth.(*CallChain)
	return ch
}

// ctxFrame returns the caller's effective global frame (nil if none).
func ctxFrame(c runtime.BuiltinCtx) *Environment {
	f, _ := c.Frame.(*Environment)
	return f
}

// fnHome returns the interpreter that defined a func value's method, nil when
// unknown.
func fnHome(v runtime.Value) *Interpreter {
	h, _ := v.FnHome().(*Interpreter)
	return h
}

// InvokeFunc runs a user function value for a builtin (BuiltinCtx.Invoke). A
// func value defined in another interpreter (a module function handed out as a
// value) runs in that home context, as a direct `$f(...)` call does
// (evalCallValue): its body resolves the module's own structs and imports.
// Struct identities are the same on both sides, so the arguments, result and a
// thrown value cross as they are.
func (i *Interpreter) InvokeFunc(c runtime.BuiltinCtx, fn runtime.Value, move int, args []runtime.Value) (runtime.Value, error) {
	chain := ctxChain(c)
	if home := fnHome(fn); home != nil && home != i {
		return home.callFromModule(methodOf(fn), capturedOf(fn), chain, move, args)
	}
	return i.callMethodWithDepthRoot(methodOf(fn), capturedOf(fn), chain, ctxFrame(c), move, args...)
}

// CallNamed invokes a top-level method by name for a builtin
// (BuiltinCtx.CallByName), threading the caller's depth counter and global
// frame. Called from another interpreter's code (meta.call installed here,
// handed to a module as a value), the method runs in this interpreter's
// context, as a func value of it would.
func (i *Interpreter) CallNamed(c runtime.BuiltinCtx, name string, args []runtime.Value) (runtime.Value, error) {
	if caller, _ := c.Host.(*Interpreter); caller != nil && caller != i {
		m, ok := i.methods[name]
		if !ok {
			return runtime.Value{}, fmt.Errorf("function %q is not defined", name)
		}
		return i.callFromModule(m, nil, ctxChain(c), 0, args)
	}
	return i.CallByNameWithRoot(name, ctxChain(c), ctxFrame(c), args...)
}

// CallInHost invokes an entry-program method by name for a builtin
// (BuiltinCtx.CallHost), threading the caller's depth counter.
func (i *Interpreter) CallInHost(c runtime.BuiltinCtx, name string, args []runtime.Value) (runtime.Value, error) {
	return i.CallHostWithDepth(name, ctxChain(c), args...)
}

// MethodSig returns the declared signature of the top-level method CallByName
// would dispatch to, nil when none is defined.
func (i *Interpreter) MethodSig(name string) *types.FuncSig {
	m, ok := i.methods[name]
	if !ok {
		return nil
	}
	sig := &types.FuncSig{Params: make([]types.Type, len(m.Params)), Result: m.ReturnType, Optional: m.FuncOptional(), Variadic: m.FuncVariadic()}
	for k := range m.Params {
		sig.Params[k] = m.Params[k].Type
	}
	return sig
}

// methodOf returns the method a func value holds: the tree-walker's own
// function type behind the runtime's opaque Func (nil for a builtin or the
// null func).
func methodOf(fn runtime.Value) *parser.MethodDef {
	switch f := fn.Fn().(type) {
	case *parser.MethodDef:
		return f
	case *closure:
		return f.MethodDef
	}
	return nil
}

// HostHasMethod reports whether the entry program defines a top-level method.
func (i *Interpreter) HostHasMethod(name string) bool { return i.Host().HasMethod(name) }

// HostMethodSig returns the declared signature of the entry program's top-level
// method, nil when none is defined.
func (i *Interpreter) HostMethodSig(name string) *types.FuncSig { return i.Host().MethodSig(name) }

// SetAllocBudget sets the calling task's allocation budget (see
// runtime.BuiltinCtx.SetAllocBudget).
func (i *Interpreter) SetAllocBudget(c runtime.BuiltinCtx, limit int64) error {
	chain := ctxChain(c)
	if chain == nil {
		return fmt.Errorf("no task context to set a budget on")
	}
	cur := chain.budget
	if cur != nil && cur.Owner() == any(chain) {
		cur.SetLimit(limit)
		return nil
	}
	b := runtime.NewAllocBudget(cur, chain)
	b.SetLimit(limit)
	chain.budget = b
	return nil
}

// AllocBudget returns the calling task's allocation budget, or nil if it has
// none.
func (i *Interpreter) AllocBudget(c runtime.BuiltinCtx) *runtime.AllocBudget {
	chain := ctxChain(c)
	if chain == nil {
		return nil
	}
	return chain.budget
}

// stdout is where a builtin called in env writes: the running io.capture's
// buffer, else the interpreter's Out.
func (i *Interpreter) stdout(env *Environment) io.Writer {
	if env.depth != nil && env.depth.out != nil {
		return env.depth.out
	}
	return i.Out
}

// SwapOut sets the calling task's stdout (see runtime.Host).
func (i *Interpreter) SwapOut(c runtime.BuiltinCtx, w io.Writer) io.Writer {
	chain := ctxChain(c)
	if chain == nil {
		return nil
	}
	prev := chain.out
	chain.out = w
	return prev
}

// ctxPos is the position of the builtin call c belongs to.
func ctxPos(c runtime.BuiltinCtx) posNode { return posNode{file: c.File, line: c.Line, col: c.Col} }

// ChargeCopy charges a copy a builtin keeps (see runtime.BuiltinCtx.ChargeCopy).
func (i *Interpreter) ChargeCopy(c runtime.BuiltinCtx, v runtime.Value) error {
	b := i.AllocBudget(c)
	if b == nil {
		return nil
	}
	return b.ChargeAt(copyBytes(v), ctxPos(c))
}

// LoadPlugin loads the module at path (resolved like an `import` written in
// the calling file) and runs its constant initialisers once, returning its
// canonical path and namespace (file stem). A second load of the same file
// returns the cached module, also when it was imported statically. Any failure
// to load is kind "plugin" (generic kinds and `exit` pass through).
func (i *Interpreter) LoadPlugin(c runtime.BuiltinCtx, path string) (canonical, ns string, err error) {
	if i.modReg == nil {
		return "", "", runtime.KindedError("plugin", "plugin.load: module loading is not enabled in this context (run a program file)")
	}
	// A module constant's initialiser, or a task it started, loading while
	// that load runs would wait for loadMu, which the load holds until the
	// initialiser returns: refused rather than deadlocked.
	if chain := ctxChain(c); chain != nil && chain.initOf.running() {
		return "", "", runtime.KindedError("plugin", "plugin.load: cannot load a module while a module initialises (called from a module constant or a task it started)")
	}
	reg := i.modReg
	defer reg.beginLoad()()
	m, err := i.loadModuleLocked(path, pluginNode{})
	if err != nil {
		return "", "", pluginLoadError(err)
	}
	return m.path, m.ns, nil
}

// pluginModule returns the loaded module with canonical path and namespace ns.
func (i *Interpreter) pluginModule(fn, canonical, ns string) (*loadedModule, error) {
	if i.modReg == nil {
		return nil, fmt.Errorf("%s: module loading is not enabled in this context", fn)
	}
	reg := i.modReg
	reg.cacheMu.RLock()
	m, ok := reg.cache[canonical]
	reg.cacheMu.RUnlock()
	if !ok || m.ns != ns {
		return nil, fmt.Errorf("%s: no module is loaded from %q (a plugin.Module comes from plugin.load)", fn, canonical)
	}
	return m, nil
}

// PluginExports lists the names the module exports (functions, constants,
// structs, enums), sorted.
func (i *Interpreter) PluginExports(_ runtime.BuiltinCtx, fn, canonical, ns string) ([]string, error) {
	m, err := i.pluginModule(fn, canonical, ns)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(m.exports))
	for name := range m.exports {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

// PluginFunction returns the module's exported function name as a func value
// that runs in the module, as `alias.name` without `(` does (M30.20).
func (i *Interpreter) PluginFunction(_ runtime.BuiltinCtx, fn, canonical, ns, name string) (runtime.Value, error) {
	m, err := i.pluginModule(fn, canonical, ns)
	if err != nil {
		return runtime.Value{}, err
	}
	md, ok := m.interp.methods[name]
	if !ok || !m.exports[name] {
		if m.exports[name] {
			return runtime.Value{}, fmt.Errorf("%s: %q in module %q is not a function", fn, name, m.ns)
		}
		return runtime.Value{}, fmt.Errorf("%s: module %q exports no function %q", fn, m.ns, name)
	}
	return runtime.FuncValIn(md, m.interp), nil
}

// PluginConstant reads the module's exported constant name.
func (i *Interpreter) PluginConstant(_ runtime.BuiltinCtx, fn, canonical, ns, name string) (runtime.Value, error) {
	m, err := i.pluginModule(fn, canonical, ns)
	if err != nil {
		return runtime.Value{}, err
	}
	if m.exports[name] {
		if b, gerr := m.interp.global.GetBinding(name); gerr == nil && b.IsConst {
			return b.Value, nil
		}
		return runtime.Value{}, fmt.Errorf("%s: %q in module %q is not a constant", fn, name, m.ns)
	}
	return runtime.Value{}, fmt.Errorf("%s: module %q exports no constant %q", fn, m.ns, name)
}
