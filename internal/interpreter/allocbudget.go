// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// allocSample is how many elements of a compound the estimate looks at to
// extrapolate the size of the next level (allocEstimate).
const allocSample = 8

// allocBudget returns the budget the frame's task counts against, or nil.
func (e *Environment) allocBudget() *runtime.AllocBudget {
	if e.depth == nil {
		return nil
	}
	return e.depth.budget
}

// smallHandleBytes is the size up to which a struct is counted without raising
// when a builtin returns it, and when a variable takes it from a call. It is
// typically a handle to something the call opened (a socket, a stream, a
// process), which an error at that point would leak: the program could not close
// what it never got. The next counted operation raises.
const smallHandleBytes = 1 << 10

func smallHandle(v runtime.Value, n int64) bool {
	return v.Kind == runtime.KindStruct && n <= smallHandleBytes
}

// chargeBound counts the n bytes of the copy v that a variable gets from src.
func chargeBound(b *runtime.AllocBudget, n int64, v runtime.Value, src parser.Expr, at runtime.Positioned) error {
	switch src.(type) {
	case *parser.CallExpr, *parser.QualifiedCallExpr:
		if smallHandle(v, n) {
			b.Add(n)
			return nil
		}
	}
	return b.ChargeAt(n, at)
}

// allocEstimate estimates the bytes a builtin allocated to build its result v:
// its own backing (one Value cell per list element and struct / enum field, two
// per map entry, the bytes of a bytes value and of strings) plus the next
// level, extrapolated from the first allocSample elements. Bounded per call (at
// most allocSample elements read), so charging a huge result costs the same as
// a small one. Deeper levels are not counted: a builtin may return a value it
// did not build (a stored element), which a full walk would charge again at
// O(size) per call. An eager copy is charged in full instead (copyBytes).
func allocEstimate(v runtime.Value) int64 {
	switch v.Kind {
	case runtime.KindString:
		return int64(len(v.Str()))
	case runtime.KindBytes:
		return int64(len(v.Bytes()))
	case runtime.KindList:
		l := v.List()
		n := len(l)
		if n == 0 {
			return 0
		}
		k := min(n, allocSample)
		var s int64
		for _, e := range l[:k] {
			s += elemBytes(e, true)
		}
		return runtime.ValueCellBytes*int64(n) + s/int64(k)*int64(n)
	case runtime.KindMap:
		m := v.Map()
		n := len(m)
		if n == 0 {
			return 0
		}
		k := min(n, allocSample)
		var s int64
		for _, e := range m[:k] {
			s += elemBytes(e.Key, true) + elemBytes(e.Value, true)
		}
		return 2*runtime.ValueCellBytes*int64(n) + s/int64(k)*int64(n)
	case runtime.KindObject:
		// Opaque library values: what the payload reports (runtime.AllocSizer).
		return v.NativeAllocBytes()
	case runtime.KindStruct, runtime.KindEnum:
		f := v.Fields()
		n := len(f)
		if n == 0 {
			return 0
		}
		k := min(n, allocSample)
		var s int64
		for _, e := range f[:k] {
			s += elemBytes(e.Value, true)
		}
		return runtime.ValueCellBytes*int64(n) + s/int64(k)*int64(n)
	}
	return 0
}

// movedGrowth is the bytes a builtin allocated that was handed args[moved] to
// change in place and returned v: what v holds more than the argument did,
// and for a list or map the copies it took of the other arguments. (args still
// holds the argument with its old length.)
func movedGrowth(v runtime.Value, args []runtime.Value, moved int) int64 {
	n := runtime.ShallowValueBytes(v) - runtime.ShallowValueBytes(args[moved])
	if n <= 0 {
		return 0
	}
	if v.Kind == runtime.KindList || v.Kind == runtime.KindMap {
		for k := range args {
			if k != moved {
				n += copyBytes(args[k])
			}
		}
	}
	return n
}

// elemBytes is the one-level size of an element for allocEstimate: its own
// backing, without looking inside it.
func elemBytes(v runtime.Value, withStrings bool) int64 {
	switch v.Kind {
	case runtime.KindString:
		if withStrings {
			return int64(len(v.Str()))
		}
		return 0
	case runtime.KindBytes:
		return int64(len(v.Bytes()))
	case runtime.KindList:
		return runtime.ValueCellBytes * int64(len(v.List()))
	case runtime.KindMap:
		return 2 * runtime.ValueCellBytes * int64(len(v.Map()))
	case runtime.KindStruct, runtime.KindEnum:
		return runtime.ValueCellBytes * int64(len(v.Fields()))
	}
	return 0
}
