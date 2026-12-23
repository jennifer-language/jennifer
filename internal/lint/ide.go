// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// ide.go exposes lint's scope walk and static typer to the language server
// (`jennifer lsp`, M31.22): which binding each `$name` / bare name refers to,
// what is in scope at a position, and the type of an expression there.

// BindingKind tells how a name was bound.
type BindingKind int

const (
	BindGlobal BindingKind = iota // a top-level `def` (variable or constant)
	BindLocal                     // a `def` inside a function or block
	BindParam                     // a function parameter
	BindIter                      // a for-each variable
	BindCatch                     // a catch variable
	BindMatch                     // a `when Variant(bind)` binder
)

// Binding is one name the walk bound.
type Binding struct {
	Name string
	Kind BindingKind
	// Type is the declared type as written (TypeInvalid when there is none);
	// a for-each variable carries its collection's element type when known.
	Type types.Type
	// Decl is the declaring node: the *parser.DefineStmt of a `def`, the
	// *parser.MethodDef of a parameter (Param is its index), the
	// *parser.ForEachStmt, the *parser.TryStmt of a catch variable, the
	// *parser.MatchStmt of a binder (Param is the arm's index).
	Decl  parser.Node
	Param int
	// Const marks a `def const`.
	Const bool
	b     *binding
}

// Use is one reference to a binding: a *parser.VarExpr, a *parser.ConstRefExpr,
// or the *parser.AssignStmt that rebinds it (Write).
type Use struct {
	Node    parser.Node
	Binding *Binding
	Write   bool
}

// Index is the result of one walk over a program.
type Index struct {
	Uses   []Use
	t      *typer
	frames []*frameRec
	byB    map[*binding]*Binding
}

// frameRec is one scope frame as the walk saw it.
type frameRec struct {
	owner  parser.Node
	parent *frameRec
	vars   []*Binding
	global bool
	depth  int
}

// BuildIndex walks prog with cfg (the Config lint would check it with) and
// records every binding, every reference, and the frames for ScopeAt.
func BuildIndex(prog *parser.Program, cfg Config) *Index {
	c := &checkCtx{prog: prog, cfg: cfg}
	ix := &Index{t: newTyper(c), byB: map[*binding]*Binding{}}
	recs := map[*sframe]*frameRec{}
	var stack []*frameRec
	wrap := func(b *binding, global bool) *Binding {
		if w := ix.byB[b]; w != nil {
			return w
		}
		w := &Binding{Name: b.name, Type: b.typ, b: b, Param: b.param}
		switch d := b.decl.(type) {
		case *parser.MethodDef:
			w.Kind, w.Decl = BindParam, d
		case *parser.ForEachStmt:
			w.Kind, w.Decl = BindIter, d
		case *parser.TryStmt:
			w.Kind, w.Decl = BindCatch, d
		case *parser.MatchStmt:
			w.Kind, w.Decl = BindMatch, d
		default:
			w.Kind = BindLocal
			if global {
				w.Kind = BindGlobal
			}
			if ds, ok := b.def.(*parser.DefineStmt); ok {
				w.Decl, w.Const = ds, ds.IsConst
			}
		}
		ix.byB[b] = w
		return w
	}
	s := &scoped{
		iterType: func(coll parser.Expr, resolve func(string) *binding) types.Type {
			ct, ok := ix.t.typeOf(coll, resolve)
			if !ok {
				return types.Type{}
			}
			switch ct.Kind {
			case types.TypeList:
				if ct.Element != nil {
					return *ct.Element
				}
			case types.TypeMap:
				if ct.KeyType != nil {
					return *ct.KeyType
				}
			case types.TypeBytes:
				return types.PrimitiveType(types.TypeInt)
			case types.TypeChannel:
				if ct.Element != nil {
					return *ct.Element
				}
			}
			return types.Type{}
		},
	}
	s.onPush = func(f *sframe) {
		r := &frameRec{owner: f.owner, global: f.isGlobal}
		if n := len(stack); n > 0 {
			r.parent, r.depth = stack[n-1], stack[n-1].depth+1
		}
		recs[f] = r
		stack = append(stack, r)
		ix.frames = append(ix.frames, r)
	}
	s.onPop = func(f *sframe) {
		r := recs[f]
		for _, b := range f.order {
			r.vars = append(r.vars, wrap(b, f.isGlobal))
		}
		stack = stack[:len(stack)-1]
	}
	// A binding is declared after its initializer is walked, so a use can
	// meet it before onPop wraps it: wrap on first sight, with its frame's
	// kind taken from where it lives.
	isGlobal := func(b *binding) bool {
		return len(s.stack) > 0 && s.stack[0].vars[b.name] == b
	}
	s.onExpr = func(e parser.Expr, resolve func(string) *binding) {
		var name string
		switch n := e.(type) {
		case *parser.VarExpr:
			name = n.Name
		case *parser.ConstRefExpr:
			name = n.Name
		default:
			return
		}
		if b := resolve(name); b != nil {
			ix.Uses = append(ix.Uses, Use{Node: e, Binding: wrap(b, isGlobal(b))})
		}
	}
	s.onStmt = func(st parser.Stmt, resolve func(string) *binding) {
		if a, ok := st.(*parser.AssignStmt); ok {
			if b := resolve(a.VarName); b != nil {
				ix.Uses = append(ix.Uses, Use{Node: a, Binding: wrap(b, isGlobal(b)), Write: true})
			}
		}
	}
	s.program(prog)
	return ix
}

// Bindings returns every binding the walk declared.
func (ix *Index) Bindings() []*Binding {
	var out []*Binding
	for _, f := range ix.frames {
		out = append(out, f.vars...)
	}
	return out
}

// ScopeAt returns the bindings visible at (line, col) of file, innermost
// first: those of every frame whose node contains the position, a local only
// when its `def` starts before the position. Globals are always visible.
func (ix *Index) ScopeAt(file string, line, col int) []*Binding {
	var best *frameRec
	for _, f := range ix.frames {
		if f.global || !contains(f.owner, file, line, col) {
			continue
		}
		if best == nil || f.depth > best.depth {
			best = f
		}
	}
	var out []*Binding
	seen := map[string]bool{}
	add := func(f *frameRec) {
		for _, b := range f.vars {
			if seen[b.Name] {
				continue
			}
			if !f.global && b.Kind == BindLocal && b.Decl != nil && !startsBefore(b.Decl, file, line, col) {
				continue
			}
			seen[b.Name] = true
			out = append(out, b)
		}
	}
	for f := best; f != nil; f = f.parent {
		add(f)
	}
	for _, f := range ix.frames {
		if f.global {
			add(f)
		}
	}
	return out
}

// TypeAt returns the type e certainly has when written at (line, col) of
// file, resolving its names in the scope there.
func (ix *Index) TypeAt(e parser.Expr, file string, line, col int) (types.Type, bool) {
	scope := ix.ScopeAt(file, line, col)
	resolve := func(name string) *binding {
		for _, b := range scope {
			if b.Name == name {
				return b.b
			}
		}
		return nil
	}
	return ix.t.typeOf(e, resolve)
}

// Norm normalises a type written in the program: a library struct takes its
// canonical library name, an imported module's struct the import prefix.
func (ix *Index) Norm(t types.Type) (types.Type, bool) {
	return ix.t.norm(t)
}

// Fields returns the fields of a normalised struct type with their types in
// the program's terms, or nil when its shape is not known.
func (ix *Index) Fields(t types.Type) []parser.StructField {
	fields, conv := ix.t.fieldsOf(t)
	if fields == nil {
		return nil
	}
	out := make([]parser.StructField, len(fields))
	for i, f := range fields {
		out[i] = f
		if ty, ok := conv(f.Type); ok {
			out[i].Type = ty
		}
	}
	return out
}

// contains reports whether (line, col) of file lies strictly inside n's range:
// after its first character and before its end.
func contains(n parser.Node, file string, line, col int) bool {
	if n == nil || n.Filename() != file {
		return false
	}
	sl, sc := n.Start()
	el, ec := n.End()
	after := line > sl || (line == sl && col > sc)
	before := line < el || (line == el && col < ec)
	return after && before
}

// startsBefore reports whether n starts before (line, col) of file.
func startsBefore(n parser.Node, file string, line, col int) bool {
	if n.Filename() != file {
		return true
	}
	sl, sc := n.Start()
	return sl < line || (sl == line && sc < col)
}
