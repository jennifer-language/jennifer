// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// scope.go carries a scope-aware traversal mirroring the resolver's frame
// model (internal/parser/resolver.go): a frame per method-params, block,
// for-header, for-each, catch, and spawn body; the try body runs in the
// enclosing frame. L101 (unused-local) and L104 (throw-non-error) both need
// binding visibility, so they share this walk with different hooks.

// binding is one name in scope. typ is its declared type (for L104);
// reportable marks a binding whose disuse L101 should flag (a local `def`,
// not a param / for-each iterator / catch var / spawn-local / global).
type binding struct {
	name       string
	typ        types.Type
	def        parser.Node // node to anchor a diagnostic at
	used       bool
	reportable bool
	caught     bool // a catch binding: holds whatever was thrown
	// decl is the node that declares a binding other than a `def` (the
	// method of a parameter, with param its index; the for-each, catch or
	// match statement), for the language server's index (ide.go).
	decl  parser.Node
	param int
}

// sframe is one scope frame. isGlobal marks the single top-level frame, whose
// bindings are program-global rather than local.
type sframe struct {
	vars     map[string]*binding
	order    []*binding // declaration order, for stable reporting
	isGlobal bool
	owner    parser.Node // the node whose source range the frame covers; nil for the global frame
}

// scoped drives the scope-aware traversal. Callers set the hooks they need;
// all are optional.
type scoped struct {
	stack      []*sframe
	spawnDepth int
	// shadowed counts, per name, the local bindings in scope that shadow a
	// global of that name. Only a parameter can (`func f(x as int)` next to a
	// top-level `def x`); the interpreter binds the parameter, so resolve must
	// too.
	shadowed map[string]int

	// onRef marks a read of a binding (used by L101). Fires only when the
	// name resolves to a binding in scope.
	onRef func(b *binding)
	// onThrow inspects a throw with a resolver for the current scope (L104).
	onThrow func(t *parser.ThrowStmt, resolve func(string) *binding)
	// onPush fires as a frame enters scope (ide.go's index).
	onPush func(f *sframe)
	// onPop fires as a frame leaves scope, after its subtree is walked, so a
	// check can inspect never-used bindings (L101).
	onPop func(f *sframe)
	// onStmt / onExpr fire on every statement / expression before it is walked,
	// with a resolver for the current scope (L110 / L111). onStmt sees a `def`
	// before its name is declared.
	onStmt func(st parser.Stmt, resolve func(string) *binding)
	onExpr func(e parser.Expr, resolve func(string) *binding)
	// iterType, when set, gives a for-each iterator the element type of its
	// collection, so a typed check can see through the loop variable.
	iterType func(coll parser.Expr, resolve func(string) *binding) types.Type
}

func (s *scoped) push(isGlobal bool) *sframe {
	return s.pushFor(isGlobal, nil)
}

// pushFor pushes a frame covering owner's source range.
func (s *scoped) pushFor(isGlobal bool, owner parser.Node) *sframe {
	f := &sframe{vars: map[string]*binding{}, isGlobal: isGlobal, owner: owner}
	s.stack = append(s.stack, f)
	if s.onPush != nil {
		s.onPush(f)
	}
	return f
}

func (s *scoped) pop() {
	f := s.stack[len(s.stack)-1]
	if s.onPop != nil {
		s.onPop(f)
	}
	if !f.isGlobal && len(s.shadowed) > 0 {
		for name := range f.vars {
			if s.stack[0].vars[name] != nil {
				s.shadowed[name]--
			}
		}
	}
	s.stack = s.stack[:len(s.stack)-1]
}

func (s *scoped) top() *sframe { return s.stack[len(s.stack)-1] }

// declare adds a binding to the current frame. A duplicate name in the same
// frame (shouldn't happen in valid, non-shadowing programs) is overwritten so
// the traversal stays total.
func (s *scoped) declare(b *binding) {
	f := s.top()
	if !f.isGlobal && f.vars[b.name] == nil && len(s.stack) > 1 && s.stack[0].vars[b.name] != nil {
		if s.shadowed == nil {
			s.shadowed = map[string]int{}
		}
		s.shadowed[b.name]++
	}
	f.vars[b.name] = b
	f.order = append(f.order, b)
}

// resolve finds the innermost visible binding for name, or nil.
//
// Fast path for a global reference: Jennifer forbids shadowing a global with a
// local `def` (a resolve-time invariant), so a name is a global XOR a local
// unless a parameter shadows it (counted in s.shadowed). A hit in the global
// frame (stack[0]) for a name no parameter shadows is therefore definitive
// without walking the local frames - O(1) for the common "reference resolves to
// a global" case instead of O(depth) down the whole stack, which on a deep
// method is what made L101 quadratic. Otherwise the frames are scanned
// innermost-first, so a parameter wins over the global it shadows.
func (s *scoped) resolve(name string) *binding {
	if len(s.stack) > 0 {
		if b, ok := s.stack[0].vars[name]; ok && s.shadowed[name] == 0 {
			return b
		}
	}
	for i := len(s.stack) - 1; i >= 0; i-- {
		if b, ok := s.stack[i].vars[name]; ok {
			return b
		}
	}
	return nil
}

// ref records a read of name.
func (s *scoped) ref(name string) {
	if b := s.resolve(name); b != nil {
		b.used = true
		if s.onRef != nil {
			s.onRef(b)
		}
	}
}

// program walks the whole program: a global frame holding top-level defs,
// kept on the stack while method bodies (which inherit globals) are walked.
func (s *scoped) program(p *parser.Program) {
	s.push(true)
	s.stmts(p.TopLevel)
	for _, m := range p.Methods {
		s.method(m)
	}
	s.pop()
}

// method walks one method: a params frame, then the body block (its own
// frame). Params are declared non-reportable (L101 targets `def`, not params).
func (s *scoped) method(m *parser.MethodDef) {
	s.pushFor(false, m)
	for i := range m.Params {
		p := &m.Params[i]
		s.declare(&binding{name: p.Name, typ: p.Type, decl: m, param: i})
	}
	s.block(m.Body)
	s.pop()
}

// block walks a *Block as a fresh frame.
func (s *scoped) block(b *parser.Block) {
	if b == nil {
		return
	}
	s.pushFor(false, b)
	s.stmts(b.Stmts)
	s.pop()
}

// stmtsInEnclosing walks a statement list in the current frame (no push).
// Used for the try body, which the resolver keeps in the enclosing scope.
func (s *scoped) stmtsInEnclosing(ss []parser.Stmt) {
	s.stmts(ss)
}

func (s *scoped) stmts(ss []parser.Stmt) {
	for _, st := range ss {
		s.doStmt(st)
	}
}

func (s *scoped) doStmt(st parser.Stmt) {
	if s.onStmt != nil && st != nil {
		s.onStmt(st, s.resolve)
	}
	switch n := st.(type) {
	case *parser.DefineStmt:
		// Walk the initializer BEFORE declaring, so `def x init $x` can't
		// mark itself used (and matches left-to-right evaluation).
		s.doExpr(n.InitExpr)
		reportable := !s.top().isGlobal && s.spawnDepth == 0
		s.declare(&binding{name: n.VarName, typ: n.VarType, def: n, reportable: reportable})
	case *parser.AssignStmt:
		// A plain rebind is a write, not a read: it does not count as a use.
		s.doExpr(n.Value)
	case *parser.IndexAssignStmt:
		// $xs[i] = v reads the container to mutate it - a use of the base.
		s.doExpr(n.Target)
		s.doExpr(n.Value)
	case *parser.AppendStmt:
		s.doExpr(n.Target)
		s.doExpr(n.Value)
	case *parser.FieldAssignStmt:
		s.doExpr(n.Target)
		s.doExpr(n.Value)
	case *parser.IfStmt:
		s.doExpr(n.Cond)
		s.block(n.Then)
		for i := range n.ElseIfs {
			s.doExpr(n.ElseIfs[i])
			s.block(n.ElseIfBodies[i])
		}
		s.block(n.Else)
	case *parser.MatchStmt:
		// The subject is evaluated once (a real read of any $var in it),
		// then each arm: its values, and its body in a fresh frame. Without
		// this case a variable used only as a match subject looks unused
		// (L101), and a throw inside an arm would be missed (L104).
		s.doExpr(n.Subject)
		for i := range n.Arms {
			arm := &n.Arms[i]
			for _, v := range arm.Values {
				s.doExpr(v)
			}
			var owner parser.Node
			if arm.Body != nil {
				owner = arm.Body
			}
			s.pushFor(false, owner)
			if arm.Bind != "" {
				// A variant-pattern binder (`when V(bind)`), non-reportable
				// like a catch / for-each variable.
				s.declare(&binding{name: arm.Bind, decl: n, param: i})
			}
			if arm.Body != nil {
				s.stmts(arm.Body.Stmts)
			}
			s.pop()
		}
		s.block(n.Else)
	case *parser.WhileStmt:
		s.doExpr(n.Cond)
		s.block(n.Body)
	case *parser.ForStmt:
		// The C-style for header gets its own frame (Init binds there),
		// then the body is a nested frame.
		s.pushFor(false, n)
		s.doStmt(n.Init)
		s.doExpr(n.Cond)
		s.doStmt(n.Step)
		s.block(n.Body)
		s.pop()
	case *parser.ForEachStmt:
		// Iterator and body share one frame; the iterator is non-reportable.
		s.pushFor(false, n)
		s.doExpr(n.Coll)
		it := &binding{name: n.VarName, decl: n}
		if s.iterType != nil {
			it.typ = s.iterType(n.Coll, s.resolve)
		}
		s.declare(it)
		if n.Body != nil {
			s.stmts(n.Body.Stmts)
		}
		s.pop()
	case *parser.RepeatStmt:
		s.block(n.Body)
		s.doExpr(n.Cond)
	case *parser.ReturnStmt:
		s.doExpr(n.Value)
	case *parser.ExitStmt:
		s.doExpr(n.Code)
	case *parser.ThrowStmt:
		if s.onThrow != nil {
			s.onThrow(n, s.resolve)
		}
		s.doExpr(n.Value)
	case *parser.DeferStmt:
		// The deferred call's arguments are evaluated at the defer site, so a
		// `$var` in them is a real read in this scope - without this case the
		// canonical `defer fs.close($f);` would leave `f` looking unused (L101).
		s.doExpr(n.Call)
	case *parser.TryStmt:
		// Try body runs in the enclosing frame (resolver carve-out); catch
		// gets a fresh frame with the caught value bound non-reportable.
		// `throw` takes any value - an Error, a module's error struct such
		// as rest.HttpError, a string - and the interpreter binds a
		// non-Error one without a declared type, so the binding is untyped
		// here too: passing it to a parameter typed `rest.HttpError` is not
		// a type error.
		if n.Body != nil {
			s.stmtsInEnclosing(n.Body.Stmts)
		}
		var owner parser.Node
		if n.CatchBody != nil {
			owner = n.CatchBody
		}
		s.pushFor(false, owner)
		s.declare(&binding{name: n.CatchName, typ: types.Type{}, caught: true, decl: n})
		if n.CatchBody != nil {
			s.stmts(n.CatchBody.Stmts)
		}
		s.pop()
	case *parser.ExprStmt:
		s.doExpr(n.Expr)
	case *parser.BreakStmt, *parser.ContinueStmt:
		// leaves
	}
}

func (s *scoped) doExpr(e parser.Expr) {
	if e == nil {
		return
	}
	if s.onExpr != nil {
		s.onExpr(e, s.resolve)
	}
	switch n := e.(type) {
	case *parser.VarExpr:
		s.ref(n.Name)
	case *parser.ConstRefExpr:
		s.ref(n.Name)
	case *parser.ListLit:
		for _, el := range n.Elements {
			s.doExpr(el)
		}
	case *parser.InterpStringExpr:
		for i := range n.Parts {
			s.doExpr(n.Parts[i].Expr)
		}
	case *parser.MapLit:
		for i := range n.Keys {
			s.doExpr(n.Keys[i])
			s.doExpr(n.Values[i])
		}
	case *parser.StructLit:
		for _, f := range n.Fields {
			s.doExpr(f.Expr)
		}
	case *parser.IndexExpr:
		s.doExpr(n.Target)
		s.doExpr(n.Index)
	case *parser.SliceExpr:
		s.doExpr(n.Target)
		s.doExpr(n.Lo)
		s.doExpr(n.Hi)
	case *parser.RangeExpr:
		s.doExpr(n.Lo)
		s.doExpr(n.Hi)
	case *parser.FieldAccessExpr:
		s.doExpr(n.Target)
	case *parser.CallExpr:
		for _, a := range n.Args {
			s.doExpr(a)
		}
	case *parser.CallValueExpr:
		s.doExpr(n.Callee)
		for _, a := range n.Args {
			s.doExpr(a)
		}
	case *parser.QualifiedCallExpr:
		for _, a := range n.Args {
			s.doExpr(a)
		}
	case *parser.LenExpr:
		s.doExpr(n.Operand)
	case *parser.FuncLit:
		// A func literal is a function in place: its parameters frame and body,
		// with the enclosing frames still visible, so a captured local is used.
		s.method(n.Method)
	case *parser.SpawnExpr:
		// Spawn bodies get their own frame. References inside still mark
		// outer bindings used (the spawn captures the enclosing scope), but
		// bindings declared inside are non-reportable (spawnDepth > 0).
		s.spawnDepth++
		s.pushFor(false, n)
		s.stmts(n.Body)
		s.pop()
		s.spawnDepth--
	case *parser.BinaryExpr:
		s.doExpr(n.Left)
		s.doExpr(n.Right)
	case *parser.UnaryExpr:
		s.doExpr(n.Operand)
		// literals and qualified const refs are leaves
	}
}
