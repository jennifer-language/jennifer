// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package types

// Generic functions (M33.1): `func quicksort[T ordered](xs as list of T) as
// list of T`. A type parameter is a TypeVar in the function's declared types.
// A call binds it to one concrete type, read off the first argument that has
// it, and Subst puts that type in its place.

// Constraint names what the body may do with a value of a type parameter,
// beyond storing, copying, passing, returning and comparing it for equality.
type Constraint string

const (
	NoConstraint Constraint = ""
	Ordered      Constraint = "ordered" // `<` `<=` `>` `>=`: int, float, string
	Number       Constraint = "number"  // arithmetic, and ordering: int, float
)

// Constraints lists the constraint names in the order messages name them.
var Constraints = []Constraint{Ordered, Number}

// Kinds names the types a constraint admits, for messages.
func (c Constraint) Kinds() string {
	switch c {
	case Ordered:
		return "int, float or string"
	case Number:
		return "int or float"
	}
	return "any type"
}

// Allows reports whether a type parameter with constraint c may be bound to
// the concrete type t.
func (c Constraint) Allows(t Type) bool {
	switch c {
	case Ordered:
		return t.Kind == TypeInt || t.Kind == TypeFloat || t.Kind == TypeString
	case Number:
		return t.Kind == TypeInt || t.Kind == TypeFloat
	}
	return true
}

// Implies reports whether every type c admits is admitted by d, so a value of
// a parameter constrained by c may be passed where d is asked for.
func (c Constraint) Implies(d Constraint) bool {
	return d == NoConstraint || c == d || (c == Number && d == Ordered)
}

// TypeParam is one type parameter of a generic function.
type TypeParam struct {
	Name       string
	Constraint Constraint
	File       string
	Line, Col  int
}

func (p TypeParam) String() string {
	if p.Constraint == NoConstraint {
		return p.Name
	}
	return p.Name + " " + string(p.Constraint)
}

// Binding is the concrete type of each type parameter, parallel to Params. An
// entry of kind TypeInvalid is not bound yet.
type Binding struct {
	Params []TypeParam
	Types  []Type
}

// NewBinding returns a binding of params with nothing bound.
func NewBinding(params []TypeParam) *Binding {
	return &Binding{Params: params, Types: make([]Type, len(params))}
}

// Get returns the type bound to the parameter called name.
func (b *Binding) Get(name string) (Type, bool) {
	for k := range b.Params {
		if b.Params[k].Name == name {
			return b.Types[k], b.Types[k].Kind != TypeInvalid
		}
	}
	return Type{}, false
}

// Bind binds the parameter called name to t; the first binding stays.
func (b *Binding) Bind(name string, t Type) {
	for k := range b.Params {
		if b.Params[k].Name == name && b.Types[k].Kind == TypeInvalid {
			b.Types[k] = plainFuncs(t)
		}
	}
}

// Unbound returns the index of the first parameter with no type, -1 for none.
func (b *Binding) Unbound() int {
	for k := range b.Types {
		if b.Types[k].Kind == TypeInvalid {
			return k
		}
	}
	return -1
}

// Infer binds the type parameters param mentions to the parts of arg in their
// place. It reports no mismatch: the caller compares arg with the substituted
// type afterwards.
func (b *Binding) Infer(param, arg Type) {
	if param.Kind == TypeVar {
		if arg.Kind != TypeInvalid && complete(arg) {
			b.Bind(param.StructName, arg)
		}
		return
	}
	if param.Kind != arg.Kind {
		return
	}
	sub := func(p, a *Type) {
		if p != nil && a != nil {
			b.Infer(*p, *a)
		}
	}
	sub(param.Element, arg.Element)
	sub(param.KeyType, arg.KeyType)
	sub(param.ValType, arg.ValType)
	if param.Sig != nil && arg.Sig != nil {
		SigFits(arg.Sig.Arity(), func(k int) Type { return arg.Sig.Params[k] }, param.Sig, func(have, slot Type) bool {
			b.Infer(slot, have)
			return true
		})
		sub(param.Sig.Result, arg.Sig.Result)
	}
}

// complete reports whether t says what every container in it holds.
func complete(t Type) bool {
	switch t.Kind {
	case TypeList, TypeTask, TypeChannel:
		return t.Element != nil && complete(*t.Element)
	case TypeMap:
		return t.KeyType != nil && t.ValType != nil && complete(*t.KeyType) && complete(*t.ValType)
	}
	return t.Kind != TypeInvalid
}

// HasVar reports whether t mentions a type parameter.
func HasVar(t Type) bool {
	return t.Any(func(x Type) bool { return x.Kind == TypeVar })
}

// Any reports whether f holds for t or a type inside it: an element, a key or
// value, a func type's parameter or result.
func (t Type) Any(f func(Type) bool) bool {
	if f(t) {
		return true
	}
	for _, p := range [...]*Type{t.Element, t.KeyType, t.ValType} {
		if p != nil && p.Any(f) {
			return true
		}
	}
	if t.Sig != nil {
		for _, p := range t.Sig.Params {
			if p.Any(f) {
				return true
			}
		}
		return t.Sig.Result != nil && t.Sig.Result.Any(f)
	}
	return false
}

// Subst returns t with each bound type parameter replaced by its type. A type
// without one is returned as it is, sharing its parts.
func (b *Binding) Subst(t Type) Type {
	if t.Kind == TypeVar {
		if c, ok := b.Get(t.StructName); ok {
			return c
		}
		return t
	}
	if !HasVar(t) {
		return t
	}
	return MapParts(t, b.Subst)
}

// plainFuncs returns t with every func type in it reduced to a plain `func`:
// a type parameter stands for a type, and a signature belongs to a binding.
func plainFuncs(t Type) Type {
	if t.Element == nil && t.KeyType == nil && t.ValType == nil {
		t.Sig = nil
		return t
	}
	if !t.Any(func(x Type) bool { return x.Sig != nil }) {
		return t
	}
	return MapParts(t, plainFuncs)
}

// MapParts returns t with f applied to each type directly inside it: element,
// key and value, a func type's parameters and result.
func MapParts(t Type, f func(Type) Type) Type {
	sub := func(p *Type) *Type {
		if p == nil {
			return nil
		}
		n := f(*p)
		return &n
	}
	t.Element, t.KeyType, t.ValType = sub(t.Element), sub(t.KeyType), sub(t.ValType)
	if t.Sig != nil {
		sig := &FuncSig{Params: make([]Type, len(t.Sig.Params)), Result: sub(t.Sig.Result), Optional: t.Sig.Optional, Variadic: t.Sig.Variadic}
		for k, p := range t.Sig.Params {
			sig.Params[k] = f(p)
		}
		t.Sig = sig
	}
	return t
}
