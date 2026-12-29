// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// Calls of generic functions (M33.1). Each call path that meets a function with
// type parameters evaluates the arguments, binds the parameters to concrete
// types and goes on with the function's instance for them
// (parser.MethodDef.Instance), an ordinary function. Nothing after that point
// knows about generics.

// genericCall is a call on its way to an instance.
type genericCall struct {
	name string // the callee as the call wrote it
	// named are the type arguments of the call, nil for none.
	named []types.Type
	// byName reports a call that can name type arguments, one through a func
	// value cannot.
	byName bool
	spread bool        // the last argument is a list spread into the variadic parameter
	at     parser.Node // the call, or the function when no call node exists
	argAt  func(idx int) parser.Node
}

// checkGenerics refuses, at load, what parser.CheckGenerics finds.
func (i *Interpreter) checkGenerics(prog *parser.Program) error {
	faults := parser.CheckGenerics(prog, func(name string) bool {
		_, isStruct := i.structs[name]
		_, isEnum := i.enums[name]
		return isStruct || isEnum
	}, i.genericCallee)
	if len(faults) == 0 {
		return nil
	}
	f := faults[0]
	return &runtime.RuntimeError{Msg: f.Msg, File: f.File, Line: f.Line, Col: f.Col}
}

// genericCallee finds the user function `name(...)` or `prefix.name(...)`
// calls; library reports a prefix that is a library's.
func (i *Interpreter) genericCallee(prefix, name string) (m *parser.MethodDef, library bool) {
	if prefix == "" {
		return i.methods[name], false
	}
	if mod, ok := i.moduleAliases[prefix]; ok {
		if mod.exports[name] {
			return mod.interp.methods[name], false
		}
		return nil, false
	}
	_, library = i.nsPrefixes[prefix]
	return nil, library
}

// evalGenericArgs evaluates a generic call's arguments; the call binds these
// values instead of evaluating its arguments. i is the caller.
func (i *Interpreter) evalGenericArgs(args []parser.Expr, snap []bool, env *Environment) ([]runtime.Value, error) {
	vals := make([]runtime.Value, len(args))
	for idx, a := range args {
		env.depth.n++
		v, err := i.evalExpr(a, env)
		env.depth.n--
		if err != nil {
			return nil, err
		}
		v = snapArg(v, snap, idx)
		if i.mayCarryHostValue(a) {
			// The value may alias a host global.
			v = v.Copy()
		}
		vals[idx] = v
	}
	return vals, nil
}

// genericHit remembers the instance a call took for arguments of these types.
type genericHit struct {
	keys   []runtime.TypeKey
	spread bool
	inst   *parser.MethodDef
}

// maxGenericHits bounds the hits kept per function; the calls past it look
// their instance up.
const maxGenericHits = 16

// rememberedInstance returns the instance an earlier call of m with arguments
// of the same types took, nil when there is none. Only values that record
// their type can be remembered (runtime.TypeKey).
func rememberedInstance(m *parser.MethodDef, args []runtime.Value, spread bool) *parser.MethodDef {
	hits, _ := m.InstanceMemo().Load().([]genericHit)
next:
	for h := range hits {
		if len(hits[h].keys) != len(args) || hits[h].spread != spread {
			continue
		}
		for idx := range args {
			if k, ok := args[idx].TypeKey(); !ok || k != hits[h].keys[idx] {
				continue next
			}
		}
		return hits[h].inst
	}
	return nil
}

// rememberInstance records that m's instance inst takes args. Tasks may race
// here; a hit lost to another's is recorded by a later call.
func rememberInstance(m *parser.MethodDef, args []runtime.Value, spread bool, inst *parser.MethodDef) {
	hits, _ := m.InstanceMemo().Load().([]genericHit)
	if len(hits) >= maxGenericHits {
		return
	}
	keys := make([]runtime.TypeKey, len(args))
	for idx := range args {
		k, ok := args[idx].TypeKey()
		if !ok {
			return
		}
		keys[idx] = k
	}
	m.InstanceMemo().Store(append(hits[:len(hits):len(hits)], genericHit{keys: keys, spread: spread, inst: inst}))
}

// bindNamedCall prepares a named call of the generic function m: the instance
// to run, and the evaluated arguments.
func (i *Interpreter) bindNamedCall(m *parser.MethodDef, c *parser.CallExpr, env *Environment) (*parser.MethodDef, []runtime.Value, error) {
	vals, err := i.evalGenericArgs(c.Args, c.ArgSnap, env)
	if err != nil {
		return nil, nil, err
	}
	if len(c.TypeArgs) == 0 {
		if inst := rememberedInstance(m, vals, c.Spread); inst != nil {
			return inst, vals, nil
		}
	}
	inst, err := i.instanceFor(m, vals, genericCall{
		name: c.Callee, named: c.TypeArgs, byName: true, spread: c.Spread, at: c,
		argAt: func(idx int) parser.Node { return c.Args[idx] },
	})
	if err != nil {
		return nil, nil, err
	}
	return inst, vals, nil
}

// bindModuleCall is bindNamedCall for `alias.name(...)`; m belongs to callee.
func (i *Interpreter) bindModuleCall(callee *Interpreter, m *parser.MethodDef, c *parser.QualifiedCallExpr, env *Environment) (*parser.MethodDef, []runtime.Value, error) {
	vals, err := i.evalGenericArgs(c.Args, c.ArgSnap, env)
	if err != nil {
		return nil, nil, err
	}
	if len(c.TypeArgs) == 0 {
		if inst := rememberedInstance(m, vals, c.Spread); inst != nil {
			return inst, vals, nil
		}
	}
	// The type arguments are the caller's types; stamped at load, except in
	// the REPL.
	if err := i.resolveTypeArgs(c.TypeArgs, c); err != nil {
		return nil, nil, err
	}
	inst, err := callee.instanceFor(m, vals, genericCall{
		name: c.Prefix + "." + c.Callee, named: c.TypeArgs, byName: true, spread: c.Spread, at: c,
		argAt: func(idx int) parser.Node { return c.Args[idx] },
	})
	if err != nil {
		return nil, nil, err
	}
	return inst, vals, nil
}

func (i *Interpreter) resolveTypeArgs(ts []types.Type, at parser.Node) error {
	for k := range ts {
		if err := i.resolveDeclaredStructNS(&ts[k], at); err != nil {
			return err
		}
	}
	return nil
}

// instanceFor returns the instance of i's generic function m that takes args.
// The first argument that has a type parameter in it binds it; every argument
// is then checked against the parameter's type with the bound types in place.
func (i *Interpreter) instanceFor(m *parser.MethodDef, args []runtime.Value, c genericCall) (*parser.MethodDef, error) {
	fail := func(at parser.Node, format string, a ...any) error {
		file, line, col := posFor(at)
		return &runtime.RuntimeError{Msg: fmt.Sprintf(format, a...), File: file, Line: line, Col: col}
	}
	b := types.NewBinding(m.TypeParams)
	boundBy := make([]int, len(m.TypeParams)) // 1 + the binding argument, 0 for a named type
	if len(c.named) > 0 {
		if len(c.named) != len(m.TypeParams) {
			return nil, fail(c.at, "function %q has %d type parameter(s), but the call names %d", c.name, len(m.TypeParams), len(c.named))
		}
		if err := i.resolveTypeArgs(c.named, c.at); err != nil {
			return nil, err
		}
		for k, tp := range m.TypeParams {
			b.Bind(tp.Name, c.named[k])
		}
	}
	for idx := range args {
		if b.Unbound() < 0 {
			break
		}
		runtime.InferTypes(b, m.ArgType(idx, c.spread), args[idx])
		for k := range b.Types {
			if boundBy[k] == 0 && b.Types[k].Kind != types.TypeInvalid && len(c.named) == 0 {
				boundBy[k] = idx + 1
			}
		}
	}
	if k := b.Unbound(); k >= 0 {
		if !c.byName {
			return nil, fail(c.at, "the arguments do not give type parameter %q of %q a type", m.TypeParams[k].Name, c.name)
		}
		return nil, fail(c.at, "the arguments do not give type parameter %q of %q a type: name it, as in %s", m.TypeParams[k].Name, c.name, m.TypeArgsHint(c.name))
	}
	inst := m.FindInstance(b)
	if inst == nil {
		for k, tp := range m.TypeParams {
			if !tp.Constraint.Allows(b.Types[k]) {
				at := c.at
				if boundBy[k] > 0 {
					at = c.argAt(boundBy[k] - 1)
				}
				return nil, fail(at, "%s", parser.ConstraintText(c.name, tp, b.Types[k]))
			}
			b.Types[k] = resolvedType(b.Types[k])
		}
		inst = m.Instance(b, i.onInstanceStmt())
	}
	for idx, v := range args {
		want := inst.ArgType(idx, c.spread)
		if v = nullToFunc(v, want); v.MatchesDeclared(want) {
			continue
		}
		p := m.ArgType(idx, c.spread)
		if !types.HasVar(p) {
			continue // the call reports it, as for any function
		}
		from := ""
		for k, tp := range m.TypeParams {
			if boundBy[k] > 0 && boundBy[k] != idx+1 && p.Any(func(t types.Type) bool { return t.Kind == types.TypeVar && t.StructName == tp.Name }) {
				from += fmt.Sprintf(" (%s is %s from argument %d)", tp.Name, b.Types[k], boundBy[k])
			}
		}
		return nil, fail(c.argAt(idx), "argument %d to %q must be %s%s, got %s", idx+1, c.name, want, from, runtime.TypeLabel(v))
	}
	if len(c.named) == 0 {
		rememberInstance(m, args, c.spread, inst)
	}
	return inst, nil
}

// onInstanceStmt makes the debugger know an instance's statements by the ones
// they were copied from; nil without a debugger.
func (i *Interpreter) onInstanceStmt() func(copies map[parser.Stmt]parser.Stmt) {
	if i.dbg == nil {
		return nil
	}
	return i.dbg.registerCopies
}

// resolvedType marks t and every type in it as resolved: it was read off a
// value or a stamped declaration, so its struct names are identities already.
func resolvedType(t types.Type) types.Type {
	t = types.MapParts(t, resolvedType)
	t.Resolved = true
	return t
}
