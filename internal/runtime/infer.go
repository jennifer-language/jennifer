// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"unsafe"

	"jennifer-lang.dev/jennifer/internal/types"
)

// InferTypes binds the type parameters the declared type param mentions to the
// types v has in their place (M33.1). A collection says what it holds by its
// recorded types, a literal by its elements; an empty literal binds nothing.
// It reports no mismatch: the caller checks v against the bound type.
func InferTypes(b *types.Binding, param types.Type, v Value) {
	if param.Kind == types.TypeVar {
		if _, bound := b.Get(param.StructName); !bound {
			if t, ok := typeOf(v); ok {
				b.Bind(param.StructName, t)
			}
		}
		return
	}
	if !openIn(b, param) {
		return
	}
	switch param.Kind {
	case types.TypeList:
		if v.Kind != KindList {
			return
		}
		if t := v.ElemTyp(); t != nil {
			b.Infer(*param.Element, *t)
			return
		}
		for _, e := range v.List() {
			if InferTypes(b, *param.Element, e); !openIn(b, *param.Element) {
				return
			}
		}
	case types.TypeMap:
		if v.Kind != KindMap {
			return
		}
		if k, t := v.KeyTyp(), v.ValTyp(); k != nil && t != nil {
			b.Infer(*param.KeyType, *k)
			b.Infer(*param.ValType, *t)
			return
		}
		for _, e := range v.Map() {
			InferTypes(b, *param.KeyType, e.Key)
			if InferTypes(b, *param.ValType, e.Value); !openIn(b, param) {
				return
			}
		}
	case types.TypeTask, types.TypeChannel:
		if t, ok := typeOf(v); ok {
			b.Infer(param, t)
		}
	case types.TypeFunc:
		if v.Kind == KindFunc && param.Sig != nil {
			inferFunc(b, param.Sig, v)
		}
	}
}

// TypeKey identifies the type of a value that records it, without the type: two
// values with equal keys have the same type and fit the same declared types.
type TypeKey struct {
	kind ValueKind
	a, b unsafe.Pointer // the recorded types or identity; shared, never written
}

// TypeKey returns v's key. ok is false for a value whose type takes a look at
// its elements (a fresh literal) or at shared state (a task, a channel, a func).
func (v *Value) TypeKey() (k TypeKey, ok bool) {
	k.kind = v.Kind
	switch v.Kind {
	case KindInt, KindFloat, KindString, KindBool, KindBytes:
		return k, true
	case KindList:
		k.a = unsafe.Pointer(v.ElemTyp())
		return k, k.a != nil
	case KindMap:
		k.a, k.b = unsafe.Pointer(v.KeyTyp()), unsafe.Pointer(v.ValTyp())
		return k, k.a != nil && k.b != nil
	case KindStruct, KindEnum, KindObject:
		k.a = unsafe.Pointer(v.Identity())
		return k, k.a != nil
	}
	return k, false
}

// openIn reports whether t mentions a type parameter b has not bound.
func openIn(b *types.Binding, t types.Type) bool {
	return t.Any(func(x types.Type) bool {
		if x.Kind != types.TypeVar {
			return false
		}
		_, bound := b.Get(x.StructName)
		return !bound
	})
}

// inferFunc binds from the declared types of the function v holds, or from the
// signature it was bound with. A generic function's own type parameters are
// bound from what sig says already.
func inferFunc(b *types.Binding, sig *types.FuncSig, v Value) {
	m := v.Fn()
	if m == nil {
		if have := v.FuncSig(); have != nil {
			b.Infer(types.Type{Kind: types.TypeFunc, Sig: sig}, types.Type{Kind: types.TypeFunc, Sig: have})
		}
		return
	}
	own := types.NewBinding(m.FuncTypeParams())
	a := funcArity(m)
	types.SigFits(a, m.FuncParamType, sig, func(param, slot types.Type) bool {
		if !openIn(b, slot) {
			own.Infer(param, b.Subst(slot))
		}
		return true
	})
	types.SigFits(a, m.FuncParamType, sig, func(param, slot types.Type) bool {
		if !openIn(own, param) {
			b.Infer(slot, own.Subst(param))
		}
		return true
	})
	if res := m.FuncResult(); res != nil && sig.Result != nil && !openIn(own, *res) {
		b.Infer(*sig.Result, own.Subst(*res))
	}
}

// typeOf is the full type of v, ok=false when v does not say what a collection,
// task or channel holds.
func typeOf(v Value) (types.Type, bool) {
	t := ShallowType(v)
	switch v.Kind {
	case KindList:
		if t.Element == nil {
			for _, e := range v.List() {
				if et, ok := typeOf(e); ok {
					t.Element = &et
					break
				}
			}
		}
		return t, t.Element != nil
	case KindMap:
		if t.KeyType == nil || t.ValType == nil {
			t.KeyType, t.ValType = nil, nil
			for _, e := range v.Map() {
				if kt, ok := typeOf(e.Key); ok && t.KeyType == nil {
					t.KeyType = &kt
				}
				if vt, ok := typeOf(e.Value); ok && t.ValType == nil {
					t.ValType = &vt
				}
				if t.KeyType != nil && t.ValType != nil {
					break
				}
			}
		}
		return t, t.KeyType != nil && t.ValType != nil
	case KindTask:
		if v.Task() != nil {
			t.Element = v.Task().ElemTyp.Load()
		}
		return t, t.Element != nil
	case KindChannel:
		if v.Chan() != nil {
			t.Element = v.Chan().ElemTyp.Load()
		}
		return t, t.Element != nil
	}
	return t, t.Kind != types.TypeInvalid
}
