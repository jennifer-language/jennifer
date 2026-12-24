// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import "jennifer-lang.dev/jennifer/internal/types"

// NativeNester is implemented by a native payload that holds values of the
// program (heap.Heap). Comparing two such payloads recurses through their
// values, so the levels inside count toward the value nesting cap like a
// list's. A payload whose tree the library bounds itself does not need it.
type NativeNester interface {
	// NestHeight is the payload's nesting height: one more than its deepest
	// element's.
	NestHeight() int
}

// NestHeight returns *v's nesting height, or budget+1 once it is more than
// budget. A scalar (including bytes, a task, a channel and an opaque library
// object, whose own trees the library bounds) is 0, unless the object reports a
// height of its own (NativeNester); a list, map or struct is
// one more than its deepest element, key or field (an empty one is 1); an enum
// is a container only when its variant carries a payload. A value's cached
// height (Value.nest) answers at once; otherwise the walk skips a list or map
// whose declared element types are primitive and stops as soon as the budget
// is spent, so it never recurses more than budget+1 levels whatever the
// value's real depth. It takes a pointer and builds no Value, so its TinyGo
// frame stays small.
//
//go:noinline
func NestHeight(v *Value, budget int) int {
	switch v.Kind {
	case KindList, KindMap, KindStruct:
	case KindEnum:
		if len(v.Fields()) == 0 {
			return 0
		}
	case KindObject:
		if v.Obj() != nil {
			if o, ok := v.Obj().native.(NativeNester); ok {
				return min(o.NestHeight(), budget+1)
			}
		}
		return 0
	default:
		return 0
	}
	if v.Nest != 0 {
		return min(int(v.Nest), budget+1)
	}
	if budget < 1 {
		return budget + 1
	}
	h := 0
	switch v.Kind {
	case KindList:
		if types.IsPrimitive(v.ElemTyp()) {
			return 1
		}
		for k := range v.List() {
			if h = max(h, NestHeight(&v.List()[k], budget-1)); h >= budget {
				return budget + 1
			}
		}
	case KindMap:
		if types.IsPrimitive(v.KeyTyp()) && types.IsPrimitive(v.ValTyp()) {
			return 1
		}
		for k := range v.Map() {
			h = max(h, NestHeight(&v.Map()[k].Key, budget-1), NestHeight(&v.Map()[k].Value, budget-1))
			if h >= budget {
				return budget + 1
			}
		}
	default:
		for k := range v.Fields() {
			if h = max(h, NestHeight(&v.Fields()[k].Value, budget-1)); h >= budget {
				return budget + 1
			}
		}
	}
	return h + 1
}
