// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// A variadic last parameter (M33.2): `func sum(...xs as list of int)`. A call
// collects its remaining arguments, none included, into a new list, which the
// parameter owns. A call that spreads a list (`sum(...$xs)`) passes that list as
// an ordinary argument and never gets here.

// spreadLast as the moveArg of callMethodWithDepthRoot says that the last
// argument is a list spread into the variadic parameter.
const spreadLast = -1

// bindRest binds the last parameter of m, which belongs to callee, to what a
// call leaves to it: the struct made without fields for an optional one left out
// (M32.13), the list of the remaining arguments for a variadic one. args are all
// arguments of the call, evaluated in env, i's, unless vals holds their values; mismatch builds the error for
// argument k of another type than the list's elements.
func (i *Interpreter) bindRest(callee *Interpreter, m *parser.MethodDef, args []parser.Expr, vals []runtime.Value, env, frame *Environment, mismatch func(k int, want types.Type, v runtime.Value) error) error {
	last := len(m.Params) - 1
	p := &m.Params[last]
	var v runtime.Value
	var err error
	if p.Variadic {
		v, err = i.collectArgs(p, args, vals, last, env, mismatch)
	} else {
		v, err = callee.omittedArg(m)
	}
	if err != nil {
		return err
	}
	if p.Variadic {
		callee.accountCopy(frame, v, 0)
	}
	if err := frame.DefineAt(last, p.Name, v, p.Type, false); err != nil {
		return err
	}
	frame.markOwned(last)
	return nil
}

// collectArgs evaluates the arguments from index first on and returns the list
// of them for the variadic parameter p. vals, when not nil, holds the values of
// all arguments.
func (i *Interpreter) collectArgs(p *parser.Param, args []parser.Expr, vals []runtime.Value, first int, env *Environment, mismatch func(k int, want types.Type, v runtime.Value) error) (runtime.Value, error) {
	elem := *p.Type.Element
	args = args[first:]
	out := make([]runtime.Value, 0, len(args))
	h := 0
	for k, a := range args {
		var v runtime.Value
		if vals != nil {
			v = vals[first+k]
		} else {
			var err error
			env.depth.n++
			v, err = i.evalExpr(a, env)
			env.depth.n--
			if err != nil {
				return runtime.Value{}, err
			}
		}
		v = nullToFunc(v, elem)
		if !v.MatchesDeclared(elem) {
			return runtime.Value{}, mismatch(first+k, elem, v)
		}
		if err := literalChild(&v, a, &h); err != nil {
			return runtime.Value{}, err
		}
		out = append(out, i.literalElementValue(env, a, v))
	}
	if b := env.allocBudget(); b != nil {
		n := runtime.ValueCellBytes * int64(len(out))
		for k, a := range args {
			n += i.literalElemBytes(a, out[k])
		}
		if len(args) > 0 {
			if err := b.ChargeAt(n, args[0]); err != nil {
				return runtime.Value{}, err
			}
		}
	}
	lv := runtime.GenericListVal(out)
	lv.Nest = uint16(h + 1)
	return stampDeclaredType(lv, p.Type), nil
}

// collectValues is collectArgs for the paths that bind an argument slice: args
// with those from m's variadic parameter on replaced by their list. The
// elements still belong to the caller, so the parameter copies them.
func collectValues(m *parser.MethodDef, args []runtime.Value) ([]runtime.Value, error) {
	last := len(m.Params) - 1
	p := &m.Params[last]
	elem := *p.Type.Element
	rest := make([]runtime.Value, len(args)-last)
	h := 0
	for k, v := range args[last:] {
		v = nullToFunc(v, elem)
		if !v.MatchesDeclared(elem) {
			return nil, argMismatch(m, last+k, elem, v)
		}
		if err := literalChild(&v, m, &h); err != nil {
			return nil, err
		}
		rest[k] = v
	}
	lv := runtime.GenericListVal(rest)
	lv.Nest = uint16(h + 1)
	return append(args[:last:last], lv), nil
}

// argMismatch is the error for argument idx of a call without a call node: it
// points at the parameter.
func argMismatch(m *parser.MethodDef, idx int, want types.Type, v runtime.Value) error {
	p := m.Params[min(idx, len(m.Params)-1)]
	return &runtime.RuntimeError{
		Msg:  fmt.Sprintf("argument %d to %q must be %s, got %s", idx+1, m.Name, want, mismatchLabel(v)),
		File: p.File, Line: p.Line, Col: p.Col,
	}
}

// librarySpreadError refuses a spread argument of a library call: a builtin has
// no variadic parameter with a declared list type to spread into.
func librarySpreadError(c parser.Expr) error {
	file, line, col := posFor(c)
	name := "a library function value"
	switch x := c.(type) {
	case *parser.QualifiedCallExpr:
		name = fmt.Sprintf("library function %q", x.Prefix+"."+x.Callee)
	case *parser.CallExpr:
		name = fmt.Sprintf("library function %q", x.Callee)
	}
	return &runtime.RuntimeError{Msg: name + " takes no spread argument", File: file, Line: line, Col: col}
}
