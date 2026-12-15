// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// Func literals (M32.4): `func(params) [as T] { body }` in expression position.
// The value is a func value holding the literal's function and a copy of each
// enclosing local its body reads (parser.MethodDef.Captured), taken when the
// literal is evaluated. A call binds the copies read-only into the call frame
// after the parameters; the resolver refuses a write to one, so every call
// starts from the same snapshot and the copies are shared, never mutated.

// closure is the function a func literal's value holds: the literal's function
// (its methods are the runtime.Func the value needs) and the captured values,
// parallel to MethodDef.Captured.
type closure struct {
	*parser.MethodDef
	captured []Binding
}

// FuncName names the value in displays and type labels: `<func literal>`.
func (c *closure) FuncName() string { return "literal" }

// evalFuncLit evaluates a func literal: a fresh func value of this interpreter
// (a literal in a module runs in that module, as its named functions do) with
// the captured locals copied from env.
func (i *Interpreter) evalFuncLit(ex *parser.FuncLit, env *Environment) (runtime.Value, error) {
	m := ex.Method
	c := &closure{MethodDef: m}
	if len(m.Captured) > 0 {
		c.captured = make([]Binding, len(m.Captured))
		var n int64
		for k, cp := range m.Captured {
			var b Binding
			var err error
			if cp.FromSlot >= 0 {
				b, err = env.GetBindingAt(cp.FromDepth, cp.FromSlot, cp.Name)
			} else {
				b, err = env.GetBinding(cp.Name)
			}
			if err != nil {
				file, line, col := posFor(ex)
				return runtime.Value{}, &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
			}
			v := b.Value.Copy()
			n += copyBytes(v)
			c.captured[k] = Binding{Value: v, DeclType: b.DeclType, IsConst: b.IsConst}
		}
		// The snapshot is charged like a spawn's: to the task's allocation budget.
		if bud := env.allocBudget(); bud != nil {
			if err := bud.ChargeAt(n, ex); err != nil {
				return runtime.Value{}, err
			}
		}
	}
	return runtime.FuncValIn(c, i), nil
}

// bindCaptured binds a closure's captured values into a call frame of its
// function, after the parameters. They are bound by alias and not owned: the
// body cannot write them, and a value leaving the frame is copied as any
// unowned binding's is.
func bindCaptured(frame *Environment, m *parser.MethodDef, captured []Binding) {
	for k, cp := range m.Captured {
		if k < len(captured) {
			b := captured[k]
			_ = frame.DefineAt(cp.Slot, cp.Name, b.Value, b.DeclType, b.IsConst)
		}
	}
}

// capturedOf returns the captured values of a closure func value, nil for any
// other function.
func capturedOf(fn runtime.Value) []Binding {
	if c, ok := fn.Fn().(*closure); ok {
		return c.captured
	}
	return nil
}
