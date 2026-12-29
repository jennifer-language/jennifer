// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"jennifer-lang.dev/jennifer/internal/libsig"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// types.go is the static typer behind L110 (argument type) and L111 (binding
// type). It answers "what type does this expression certainly have?" only where
// the answer needs no inference: a literal, a reference to a binding with a
// declared type, a field / index / slice of one, an operator over such operands,
// a struct or enum literal, and a library call whose signature table
// (internal/libsig) names one return type. Everything else - a user method call
// (methods declare no return type), a func-value call, a module call - is
// unknown, and an unknown type never produces a finding. Types are compared the
// way the runtime's MatchesDeclared compares them (kinds are strict: an int is
// not a float), so a reported mismatch is one the runtime would raise.
//
// Struct identity is kept in the linted file's own terms, normalised so two
// spellings of one type compare equal: a same-file struct or enum has no
// namespace, a library struct carries its canonical library name (whatever
// alias the file `use`s it under), and an imported module's struct carries the
// prefix the file imports the module under. A module imported under more than
// one prefix (a `_test.j` overlay importing it under another name than the
// module it tests) carries one of them, the first in sort order, so both
// spellings compare equal. A struct name the typer cannot place (an unresolved
// include, an alias it does not know) makes the type unknown.

// typer holds the per-file tables the static typer resolves names against.
type typer struct {
	c       *checkCtx
	structs map[string]*parser.StructDef
	enums   map[string]*parser.EnumDef
	methods map[string]*parser.MethodDef
	libs    map[string]string // `use` prefix (alias or name) -> canonical library
	mods    map[string]string // module import prefix -> canonical prefix
	// memo keeps the type of each expression typed since the last forget; nil
	// (the language server's index) keeps none. The checks ask for every node
	// of an expression, and a node's type needs those of its operands.
	memo map[parser.Expr]typed
}

// typed is what exprType found for an expression.
type typed struct {
	ty types.Type
	ok bool
}

// forget drops the memo: a statement may bind a name the next one reads.
func (t *typer) forget() {
	if len(t.memo) > 1024 || t.memo == nil {
		t.memo = map[parser.Expr]typed{} // clearing a grown map costs its size each time
	} else if len(t.memo) > 0 {
		clear(t.memo)
	}
}

func newTyper(c *checkCtx) *typer {
	t := &typer{
		c:       c,
		structs: map[string]*parser.StructDef{},
		enums:   map[string]*parser.EnumDef{},
		methods: map[string]*parser.MethodDef{},
		libs:    map[string]string{},
		mods:    map[string]string{},
	}
	// One file imported under several prefixes is one parsed program (see
	// Config.Modules); its canonical prefix is the first in sort order.
	for prefix, mod := range c.cfg.Modules {
		canon := prefix
		for other, m := range c.cfg.Modules {
			if m == mod && other < canon {
				canon = other
			}
		}
		t.mods[prefix] = canon
	}
	for _, sd := range c.prog.Structs {
		t.structs[sd.Name] = sd
	}
	for _, ed := range c.prog.Enums {
		t.enums[ed.Name] = ed
	}
	for _, m := range c.prog.Methods {
		t.methods[m.Name] = m
	}
	for _, im := range c.prog.Imports {
		if im.AsName != "" {
			t.libs[im.AsName] = im.Name
		} else {
			t.libs[im.Name] = im.Name
		}
	}
	return t
}

// errorFields is the reserved Error struct's shape.
var errorFields = []parser.StructField{
	{Name: "kind", Type: types.Type{Kind: types.TypeString}},
	{Name: "message", Type: types.Type{Kind: types.TypeString}},
	{Name: "file", Type: types.Type{Kind: types.TypeString}},
	{Name: "line", Type: types.Type{Kind: types.TypeInt}},
	{Name: "col", Type: types.Type{Kind: types.TypeInt}},
}

// known reports whether t carries a type (TypeInvalid is "unknown"). Inside a
// generic function
// a type parameter says nothing about a value, so it counts as unknown.
func known(t types.Type) bool {
	return t.Kind != types.TypeInvalid && t.Kind != types.TypeVar
}

// modNS returns the canonical prefix of a module import prefix.
func (t *typer) modNS(prefix string) string {
	if canon, ok := t.mods[prefix]; ok {
		return canon
	}
	return prefix
}

// libStruct returns a library struct's declaration, when the CLI supplied the
// library surface.
func (t *typer) libStruct(lib, name string) *parser.StructDef {
	return t.c.cfg.LibStructs[lib+"."+name]
}

// isLibType reports whether lib.name is a library struct / opaque type lint
// can stand behind: one the CLI registered, or (with no registered surface) any
// type of a library the signature table covers.
func (t *typer) isLibType(lib, name string) bool {
	if t.c.cfg.LibStructs != nil {
		return t.libStruct(lib, name) != nil
	}
	return libsig.HasLibrary(lib)
}

// norm normalises a type written in the linted file. ok=false when a struct in
// it cannot be placed; a collection whose element cannot be placed stays known
// with an open element.
func (t *typer) norm(ty types.Type) (types.Type, bool) {
	switch ty.Kind {
	case types.TypeInvalid:
		return ty, false
	case types.TypeStruct:
		switch ns := ty.StructNS; {
		case ns == "":
			if ty.StructName == "Error" || t.structs[ty.StructName] != nil || t.enums[ty.StructName] != nil {
				return types.Type{Kind: types.TypeStruct, StructName: ty.StructName}, true
			}
		case t.c.cfg.Modules[ns] != nil:
			mod := t.c.cfg.Modules[ns]
			if exportedStruct(mod, ty.StructName) != nil || exportedEnum(mod, ty.StructName) != nil {
				return types.Type{Kind: types.TypeStruct, StructNS: t.modNS(ns), StructName: ty.StructName}, true
			}
		case t.libs[ns] != "":
			lib := t.libs[ns]
			if t.isLibType(lib, ty.StructName) {
				return types.Type{Kind: types.TypeStruct, StructNS: lib, StructName: ty.StructName}, true
			}
		}
		return types.Type{}, false
	}
	return mapElems(ty, t.norm), true
}

// mapElems rebuilds a collection type with f applied to its element / key /
// value types; an element f cannot place becomes open (nil).
func mapElems(ty types.Type, f func(types.Type) (types.Type, bool)) types.Type {
	sub := func(p *types.Type) *types.Type {
		if p == nil {
			return nil
		}
		if n, ok := f(*p); ok {
			return &n
		}
		return nil
	}
	switch ty.Kind {
	case types.TypeList, types.TypeTask, types.TypeChannel:
		return types.Type{Kind: ty.Kind, Element: sub(ty.Element)}
	case types.TypeMap:
		k, v := sub(ty.KeyType), sub(ty.ValType)
		if k == nil || v == nil {
			return types.Type{Kind: types.TypeMap}
		}
		return types.Type{Kind: types.TypeMap, KeyType: k, ValType: v}
	}
	return ty
}

// fromModule translates a type written inside the module imported under
// prefix into the linted file's terms: the module's own struct / enum gains the
// prefix, a library type its canonical name (through the module's own `use`).
// ok=false for a struct the translation cannot place (a nested module's type).
func (t *typer) fromModule(mod *parser.Program, prefix string, ty types.Type) (types.Type, bool) {
	if ty.Kind != types.TypeStruct {
		if ty.Kind == types.TypeInvalid {
			return ty, false
		}
		return mapElems(ty, func(e types.Type) (types.Type, bool) { return t.fromModule(mod, prefix, e) }), true
	}
	if ty.StructNS == "" {
		if ty.StructName == "Error" {
			return ty, true
		}
		if exportedStruct(mod, ty.StructName) != nil || exportedEnum(mod, ty.StructName) != nil {
			return types.Type{Kind: types.TypeStruct, StructNS: t.modNS(prefix), StructName: ty.StructName}, true
		}
		return types.Type{}, false
	}
	for _, im := range mod.Imports {
		if im.AsName == ty.StructNS || (im.AsName == "" && im.Name == ty.StructNS) {
			if t.isLibType(im.Name, ty.StructName) {
				return types.Type{Kind: types.TypeStruct, StructNS: im.Name, StructName: ty.StructName}, true
			}
		}
	}
	return types.Type{}, false
}

// fromLib translates a library struct's field type: the library's own structs
// are written bare in its registration.
func (t *typer) fromLib(lib string, ty types.Type) (types.Type, bool) {
	if ty.Kind != types.TypeStruct {
		if ty.Kind == types.TypeInvalid {
			return ty, false
		}
		return mapElems(ty, func(e types.Type) (types.Type, bool) { return t.fromLib(lib, e) }), true
	}
	ns := ty.StructNS
	if ns == "" {
		if ty.StructName == "Error" {
			return ty, true
		}
		ns = lib
	}
	if t.libStruct(ns, ty.StructName) != nil {
		return types.Type{Kind: types.TypeStruct, StructNS: ns, StructName: ty.StructName}, true
	}
	return types.Type{}, false
}

// fieldsOf returns the declared fields of a (normalised) struct type, already
// in the linted file's terms via conv, or nil when the shape is not known (an
// enum, an opaque library type, an unplaced struct).
func (t *typer) fieldsOf(st types.Type) ([]parser.StructField, func(types.Type) (types.Type, bool)) {
	if st.Kind != types.TypeStruct {
		return nil, nil
	}
	switch ns := st.StructNS; {
	case ns == "":
		if st.StructName == "Error" {
			return errorFields, t.norm
		}
		if sd := t.structs[st.StructName]; sd != nil {
			return sd.Fields, t.norm
		}
	case t.c.cfg.Modules[ns] != nil:
		mod := t.c.cfg.Modules[ns]
		if sd := exportedStruct(mod, st.StructName); sd != nil {
			return sd.Fields, func(ty types.Type) (types.Type, bool) { return t.fromModule(mod, ns, ty) }
		}
	default:
		if sd := t.libStruct(ns, st.StructName); sd != nil {
			return sd.Fields, func(ty types.Type) (types.Type, bool) { return t.fromLib(ns, ty) }
		}
	}
	return nil, nil
}

// fieldType returns the declared type of field name of struct type st.
func (t *typer) fieldType(st types.Type, name string) (types.Type, bool) {
	fields, conv := t.fieldsOf(st)
	for _, f := range fields {
		if f.Name == name {
			return conv(f.Type)
		}
	}
	return types.Type{}, false
}

// litType returns the type a struct / enum literal builds, normalised.
func (t *typer) litType(lit *parser.StructLit) (types.Type, bool) {
	if lit.Enum != "" {
		if mod := t.c.cfg.Modules[lit.NS]; mod != nil && exportedEnum(mod, lit.Enum) != nil {
			return types.Type{Kind: types.TypeStruct, StructNS: t.modNS(lit.NS), StructName: lit.Enum}, true
		}
		return types.Type{}, false
	}
	if lit.NS == "" {
		return t.norm(types.Type{Kind: types.TypeStruct, StructName: lit.Name})
	}
	if t.c.cfg.Modules[lit.NS] != nil || t.libs[lit.NS] != "" {
		return t.norm(types.Type{Kind: types.TypeStruct, StructNS: lit.NS, StructName: lit.Name})
	}
	if ed := t.enums[lit.NS]; ed != nil && hasVariant(ed, lit.Name) {
		return types.Type{Kind: types.TypeStruct, StructName: ed.Name}, true
	}
	return types.Type{}, false
}

func hasVariant(ed *parser.EnumDef, name string) bool {
	for _, v := range ed.Variants {
		if v.Name == name {
			return true
		}
	}
	return false
}

// libCall returns the library a qualified call's prefix names, if it is one
// (and not an imported module).
func (t *typer) libCall(prefix string) (string, bool) {
	if t.c.cfg.Modules[prefix] != nil {
		return "", false
	}
	lib, ok := t.libs[prefix]
	return lib, ok
}

// matchingSigs returns the call shapes of lib.name that accept n arguments.
func matchingSigs(sigs []libsig.Sig, n int) []libsig.Sig {
	var out []libsig.Sig
	for _, s := range sigs {
		if s.Accepts(n) {
			out = append(out, s)
		}
	}
	return out
}

// typeOf returns the type e certainly has, or ok=false. resolve finds the
// binding a `$name` / bare name refers to in the current scope.
func (t *typer) typeOf(e parser.Expr, resolve func(string) *binding) (types.Type, bool) {
	ty, ok := t.exprType(e, resolve)
	return ty, ok && known(ty)
}

// exprType is typeOf with a type parameter or an unknown element left in.
func (t *typer) exprType(e parser.Expr, resolve func(string) *binding) (types.Type, bool) {
	switch e.(type) {
	case *parser.FieldAccessExpr, *parser.IndexExpr, *parser.SliceExpr, *parser.CallExpr,
		*parser.QualifiedCallExpr, *parser.UnaryExpr, *parser.BinaryExpr:
		if t.memo == nil {
			break
		}
		if m, ok := t.memo[e]; ok {
			return m.ty, m.ok
		}
		ty, ok := t.exprTypeOf(e, resolve)
		t.memo[e] = typed{ty, ok}
		return ty, ok
	}
	return t.exprTypeOf(e, resolve)
}

func (t *typer) exprTypeOf(e parser.Expr, resolve func(string) *binding) (types.Type, bool) {
	prim := func(k types.TypeKind) (types.Type, bool) { return types.Type{Kind: k}, true }
	switch n := e.(type) {
	case *parser.IntLit:
		return prim(types.TypeInt)
	case *parser.FloatLit:
		return prim(types.TypeFloat)
	case *parser.StringLit, *parser.InterpStringExpr:
		return prim(types.TypeString)
	case *parser.BoolLit:
		return prim(types.TypeBool)
	case *parser.NullLit:
		return prim(types.TypeNull)
	case *parser.LenExpr:
		return prim(types.TypeInt)
	case *parser.ListLit:
		return prim(types.TypeList) // a literal is generic: no recorded element type
	case *parser.MapLit:
		return prim(types.TypeMap)
	case *parser.RangeExpr:
		el := types.Type{Kind: types.TypeInt}
		return types.Type{Kind: types.TypeList, Element: &el}, true
	case *parser.SpawnExpr:
		return prim(types.TypeTask)
	case *parser.FuncLit:
		return prim(types.TypeFunc)
	case *parser.VarExpr:
		if b := resolve(n.Name); b != nil {
			return t.norm(b.typ)
		}
	case *parser.ConstRefExpr:
		if b := resolve(n.Name); b != nil {
			return t.norm(b.typ)
		}
		if t.methods[n.Name] != nil {
			return prim(types.TypeFunc)
		}
	case *parser.QualifiedConstRefExpr:
		if mod := t.c.cfg.Modules[n.Prefix]; mod != nil {
			for _, st := range mod.TopLevel {
				if d, ok := st.(*parser.DefineStmt); ok && d.IsConst && d.Exported && d.VarName == n.Name {
					return t.fromModule(mod, n.Prefix, d.VarType)
				}
			}
			return types.Type{}, false
		}
		if lib := t.libs[n.Prefix]; lib != "" {
			ty, ok := t.c.cfg.LibConsts[lib+"."+n.Name]
			return ty, ok && known(ty)
		}
		if ed := t.enums[n.Prefix]; ed != nil && hasVariant(ed, n.Name) {
			return types.Type{Kind: types.TypeStruct, StructName: ed.Name}, true
		}
	case *parser.StructLit:
		return t.litType(n)
	case *parser.FieldAccessExpr:
		if st, ok := t.typeOf(n.Target, resolve); ok {
			return t.fieldType(st, n.Field)
		}
	case *parser.IndexExpr:
		if ct, ok := t.typeOf(n.Target, resolve); ok {
			switch ct.Kind {
			case types.TypeList:
				if ct.Element != nil {
					return *ct.Element, true
				}
			case types.TypeMap:
				if ct.ValType != nil {
					return *ct.ValType, true
				}
			case types.TypeBytes:
				return prim(types.TypeInt)
			}
		}
	case *parser.SliceExpr:
		if ct, ok := t.typeOf(n.Target, resolve); ok {
			switch ct.Kind {
			case types.TypeList, types.TypeBytes, types.TypeString:
				return ct, true
			}
		}
	case *parser.CallExpr:
		// A same-file function with a declared return type (M30.21).
		if m := t.methods[n.Callee]; m != nil && m.ReturnType != nil {
			b := t.bindCall(m, t.norm, n.TypeArgs, n.Args, n.Spread, resolve)
			return substituted(b, t.norm, *m.ReturnType)
		}
	case *parser.QualifiedCallExpr:
		if mod := t.c.cfg.Modules[n.Prefix]; mod != nil {
			for _, m := range mod.Methods {
				if m != nil && m.Exported && m.Name == n.Callee && m.ReturnType != nil {
					conv := func(ty types.Type) (types.Type, bool) { return t.fromModule(mod, n.Prefix, ty) }
					return substituted(t.bindCall(m, conv, n.TypeArgs, n.Args, n.Spread, resolve), conv, *m.ReturnType)
				}
			}
			return types.Type{}, false
		}
		lib, ok := t.libCall(n.Prefix)
		if !ok {
			return types.Type{}, false
		}
		if vt, ok := t.mapsGetValType(n, resolve); ok {
			return vt, true
		}
		var ret *types.Type
		for _, s := range matchingSigs(libsig.Lookup(lib, n.Callee), len(n.Args)) {
			if len(s.Ret) != 1 || (ret != nil && !ret.Equal(s.Ret[0])) {
				return types.Type{}, false
			}
			r := s.Ret[0]
			ret = &r
		}
		if ret != nil {
			return *ret, true
		}
	case *parser.UnaryExpr:
		switch n.Op {
		case parser.OpNot:
			return prim(types.TypeBool)
		case parser.OpBitNot:
			return prim(types.TypeInt)
		case parser.OpNeg:
			if ot, ok := t.typeOf(n.Operand, resolve); ok && (ot.Kind == types.TypeInt || ot.Kind == types.TypeFloat) {
				return ot, true
			}
		}
	case *parser.BinaryExpr:
		return t.binaryType(n, resolve)
	}
	return types.Type{}, false
}

// bindCall binds the type parameters of a call's function from the static types
// of its arguments, or the type arguments the call names (M33.1); conv puts the
// function's declared types in the linted file's terms. nil for a function that
// is not generic.
func (t *typer) bindCall(m *parser.MethodDef, conv func(types.Type) (types.Type, bool), targs []types.Type, args []parser.Expr, spread bool, resolve func(string) *binding) *types.Binding {
	if len(m.TypeParams) == 0 {
		return nil
	}
	b := types.NewBinding(m.TypeParams)
	if len(targs) == len(m.TypeParams) {
		for k, ta := range targs {
			if n, ok := t.norm(ta); ok {
				b.Bind(m.TypeParams[k].Name, n)
			}
		}
	}
	if !m.TakesArgs(len(args), spread) {
		return b
	}
	for k, a := range args {
		want := m.ArgType(k, spread)
		if !types.HasVar(want) {
			continue
		}
		if p, ok := conv(want); ok {
			b.Infer(p, t.fullType(a, resolve))
		}
	}
	return b
}

// substituted is conv of a declared type with b's types in place of the type
// parameters (b nil: none).
func substituted(b *types.Binding, conv func(types.Type) (types.Type, bool), ty types.Type) (types.Type, bool) {
	n, ok := conv(ty)
	if ok && b != nil {
		n = b.Subst(n)
	}
	return n, ok
}

// fullType is typeOf for inference: with the element type of a list literal and
// the declared signature of a function.
func (t *typer) fullType(e parser.Expr, resolve func(string) *binding) types.Type {
	var m *parser.MethodDef
	switch x := e.(type) {
	case *parser.ListLit:
		if el, ok := literalElemType(t, e, resolve); ok {
			return types.ListType(el)
		}
	case *parser.FuncLit:
		m = x.Method
	case *parser.ConstRefExpr:
		if resolve(x.Name) == nil {
			m = t.methods[x.Name]
		}
	}
	if m != nil && len(m.TypeParams) == 0 {
		sig := &types.FuncSig{Optional: m.FuncOptional(), Variadic: m.FuncVariadic()}
		for _, p := range m.Params {
			pt, _ := t.norm(p.Type)
			sig.Params = append(sig.Params, pt)
		}
		if m.ReturnType != nil {
			if rt, ok := t.norm(*m.ReturnType); ok {
				sig.Result = &rt
			}
		}
		return types.Type{Kind: types.TypeFunc, Sig: sig}
	}
	ty, _ := t.exprType(e, resolve)
	return ty
}

// binaryType types an operator expression: comparisons and logic give bool,
// bitwise ops int, `/` float; `+ - * // %` follow their operands (int with int
// stays int, a float operand makes float, `+` of two strings is a string).
func (t *typer) binaryType(n *parser.BinaryExpr, resolve func(string) *binding) (types.Type, bool) {
	switch {
	case n.Op.IsComparison(), n.Op.IsLogical():
		return types.Type{Kind: types.TypeBool}, true
	}
	switch n.Op {
	case parser.OpBitOr, parser.OpBitXor, parser.OpBitAnd, parser.OpShl, parser.OpShr:
		return types.Type{Kind: types.TypeInt}, true
	case parser.OpDiv:
		return types.Type{Kind: types.TypeFloat}, true
	}
	l, lok := t.typeOf(n.Left, resolve)
	r, rok := t.typeOf(n.Right, resolve)
	if !lok || !rok {
		return types.Type{}, false
	}
	num := func(k types.TypeKind) bool { return k == types.TypeInt || k == types.TypeFloat }
	switch {
	case l.Kind == types.TypeInt && r.Kind == types.TypeInt:
		return types.Type{Kind: types.TypeInt}, true
	case num(l.Kind) && num(r.Kind):
		return types.Type{Kind: types.TypeFloat}, true
	case n.Op == parser.OpAdd && l.Kind == types.TypeString && r.Kind == types.TypeString:
		return types.Type{Kind: types.TypeString}, true
	}
	return types.Type{}, false
}

// typeClash reports whether a value of type a certainly fails a slot of type d.
// Kinds must match; struct identities must match; element types are compared
// only when both sides record one, and not at all when shallow (a library
// builtin checks a collection's elements one by one, so an empty collection of
// another element type still passes it).
func typeClash(d, a types.Type, shallow bool) bool {
	if !known(d) || !known(a) {
		return false
	}
	if d.Kind != a.Kind {
		return true
	}
	elem := func(x, y *types.Type) bool {
		return !shallow && x != nil && y != nil && typeClash(*x, *y, false)
	}
	switch d.Kind {
	case types.TypeList, types.TypeChannel:
		return elem(d.Element, a.Element)
	case types.TypeMap:
		return elem(d.KeyType, a.KeyType) || elem(d.ValType, a.ValType)
	case types.TypeStruct:
		return d.StructNS != a.StructNS || d.StructName != a.StructName
	}
	return false
}

// mismatch checks e against slot type d. It returns the offending expression
// (e itself, or an element of a list / map literal) and that expression's type,
// or nil when e may fit. A literal collection is checked element by element,
// the way the runtime validates a generic collection against a declared type.
func (t *typer) mismatch(d types.Type, e parser.Expr, shallow bool, resolve func(string) *binding) (parser.Expr, types.Type, types.Type) {
	if !known(d) || e == nil {
		return nil, types.Type{}, types.Type{}
	}
	switch lit := e.(type) {
	case *parser.ListLit:
		if d.Kind == types.TypeList && d.Element != nil {
			for _, el := range lit.Elements {
				if bad, want, got := t.mismatch(*d.Element, el, shallow, resolve); bad != nil {
					return bad, want, got
				}
			}
		}
	case *parser.MapLit:
		if d.Kind == types.TypeMap && d.KeyType != nil {
			for i := range lit.Keys {
				if bad, want, got := t.mismatch(*d.KeyType, lit.Keys[i], shallow, resolve); bad != nil {
					return bad, want, got
				}
				if bad, want, got := t.mismatch(*d.ValType, lit.Values[i], shallow, resolve); bad != nil {
					return bad, want, got
				}
			}
		}
	}
	a, ok := t.typeOf(e, resolve)
	if ok && typeClash(d, a, shallow) {
		return e, d, a
	}
	return nil, types.Type{}, types.Type{}
}

// fitsAny reports whether e may fit at least one of alts (nil alts: any value).
func (t *typer) fitsAny(alts []types.Type, e parser.Expr, resolve func(string) *binding) bool {
	if alts == nil {
		return true
	}
	for _, d := range alts {
		if bad, _, _ := t.mismatch(d, e, true, resolve); bad == nil {
			return true
		}
	}
	return false
}
