// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// Argument snapshots. The same holds for the left operand of a binary
// operator, the value of an index / field / append write (evaluated before the
// target's indexes), a match subject (before the arms' values), and the target
// of an index or slice (before the index or bounds): each is stamped with its
// own Snap flag.
//
// Value semantics say an argument is the value its
// expression had when it was evaluated. Evaluating a variable does not copy its
// backing, though: the copy happens when the argument is bound (a copying
// parameter bind), or never (a borrowed parameter, a builtin, which only reads).
// Arguments are evaluated left to right, so in `f($g, mutatesG())` the call in
// the second argument runs after `$g` was evaluated but before the call uses it,
// and an in-place write to the global would show through. stampArgSnapshots
// finds those calls once, at load, and marks the earlier arguments
// (CallExpr.ArgSnap and friends); the call paths copy a marked argument right
// after evaluating it (and never borrow it).
//
// Only the entry program of a script with mutable globals needs this: an
// argument can only alias a global there (a method local is private; a borrowed
// local or parameter lives in a GlobalSafe method, whose body holds no
// global-mutating call), and a script without mutable globals has nothing to
// mutate.

// stampArgSnapshots marks the arguments of every call in prog that alias a
// global while a later argument of the same call may mutate globals. Runs after
// computeEntryGlobalSafe (it reads MethodDef.GlobalSafe).
func (i *Interpreter) stampArgSnapshots(prog *parser.Program) {
	if i.isModule || prog == nil {
		return
	}
	w := &argSnapWalker{in: i, globals: map[string]bool{}}
	for _, s := range prog.TopLevel {
		if d, ok := s.(*parser.DefineStmt); ok && !d.IsConst {
			w.globals[d.VarName] = true
		}
	}
	w.stmts(prog.TopLevel)
	for _, m := range prog.Methods {
		if m != nil && m.Body != nil {
			w.stmts(m.Body.Stmts)
		}
	}
}

// snapArg returns the argument value a call should use: a private copy when the
// call's ArgSnap marks it, else v itself.
func snapArg(v runtime.Value, snap []bool, idx int) runtime.Value {
	if snap != nil && snap[idx] {
		return v.Copy()
	}
	return v
}

type argSnapWalker struct {
	in      *Interpreter
	globals map[string]bool // the mutable top-level variables
}

// snaps computes a call's ArgSnap: each argument that aliases a global and is
// followed by an argument that may mutate globals. nil when there is none.
func (w *argSnapWalker) snaps(args []parser.Expr) []bool {
	var out []bool
	hazardAfter := false
	for k := len(args) - 1; k >= 0; k-- {
		if hazardAfter && w.aliasesGlobal(args[k]) {
			if out == nil {
				out = make([]bool, len(args))
			}
			out[k] = true
		}
		if !hazardAfter && w.mayMutateGlobals(args[k]) {
			hazardAfter = true
		}
	}
	return out
}

// aliasesGlobal reports whether e evaluates to (part of) a global's backing
// without copying it: the global itself, or an element / field reached from it,
// or the result of a call, which may return a global (`return $g;` hands back
// the binding's value; the copy happens where the result is stored).
func (w *argSnapWalker) aliasesGlobal(e parser.Expr) bool {
	switch n := e.(type) {
	case *parser.VarExpr:
		return w.globals[n.Name]
	case *parser.IndexExpr:
		return w.aliasesGlobal(n.Target)
	case *parser.FieldAccessExpr:
		return w.aliasesGlobal(n.Target)
	case *parser.CallExpr, *parser.QualifiedCallExpr, *parser.CallValueExpr:
		return true
	}
	return false
}

// mayMutateGlobals reports whether evaluating e may run code that writes a
// global: a call to a method not proven GlobalSafe, a dynamic or unresolved
// call, a module call that may re-enter (meta.callMain), a callback builtin, or a spawn.
// Unknown nodes count as mutating.
func (w *argSnapWalker) mayMutateGlobals(e parser.Expr) bool { return w.mayWrite(e, nil) }

// mayWrite is mayMutateGlobals narrowed to the globals in roots (nil: any): a
// method that writes only other globals does not count. A value read from
// $xs needs no copy before `idx()` runs when idx writes only a counter.
func (w *argSnapWalker) mayWrite(e parser.Expr, roots map[string]bool) bool {
	if e == nil {
		return false
	}
	switch n := e.(type) {
	case *parser.IntLit, *parser.FloatLit, *parser.StringLit, *parser.BoolLit,
		*parser.NullLit, *parser.VarExpr, *parser.ConstRefExpr,
		*parser.QualifiedConstRefExpr, *parser.PreEval, *parser.FuncLit:
		// A func literal only copies its captured locals; its body runs later.
		return false
	case *parser.BinaryExpr:
		return w.mayWrite(n.Left, roots) || w.mayWrite(n.Right, roots)
	case *parser.UnaryExpr:
		return w.mayWrite(n.Operand, roots)
	case *parser.LenExpr:
		return w.mayWrite(n.Operand, roots)
	case *parser.IndexExpr:
		return w.mayWrite(n.Target, roots) || w.mayWrite(n.Index, roots)
	case *parser.FieldAccessExpr:
		return w.mayWrite(n.Target, roots)
	case *parser.RangeExpr:
		return w.mayWrite(n.Lo, roots) || w.mayWrite(n.Hi, roots)
	case *parser.SliceExpr:
		return w.mayWrite(n.Target, roots) || w.mayWrite(n.Lo, roots) || w.mayWrite(n.Hi, roots)
	case *parser.ListLit:
		return w.anyWrites(n.Elements, roots)
	case *parser.MapLit:
		return w.anyWrites(n.Keys, roots) || w.anyWrites(n.Values, roots)
	case *parser.StructLit:
		for _, f := range n.Fields {
			if w.mayWrite(f.Expr, roots) {
				return true
			}
		}
		return false
	case *parser.InterpStringExpr:
		for _, p := range n.Parts {
			if w.mayWrite(p.Expr, roots) {
				return true
			}
		}
		return false
	case *parser.CallExpr:
		// Method is nil inside a spawn body (not resolved); look it up by name.
		m := n.Method
		if m == nil {
			m = w.in.methods[n.Callee]
		}
		if m == nil {
			return true
		}
		if !m.GlobalSafe && w.methodMayWrite(m, roots) {
			return true
		}
		return w.anyWrites(n.Args, roots)
	case *parser.QualifiedCallExpr:
		if _, isModule := w.in.moduleAliases[n.Prefix]; isModule {
			// A module reaches this program's globals only by re-entering it.
			if mt, ok := n.Fn.(moduleMethodTarget); !ok || !mt.method.ReentryFree {
				return true
			}
			return w.anyWrites(n.Args, roots)
		}
		ns := n.Prefix
		if canon, err := w.in.resolveNamespacePrefix(n.Prefix); err == nil {
			ns = canon
		}
		if jCallbackBuiltins[[2]string{ns, n.Callee}] {
			return true
		}
		return w.anyWrites(n.Args, roots)
	case *parser.CallValueExpr, *parser.SpawnExpr:
		return true
	}
	return true
}

func (w *argSnapWalker) anyMutates(es []parser.Expr) bool { return w.anyWrites(es, nil) }

func (w *argSnapWalker) anyWrites(es []parser.Expr, roots map[string]bool) bool {
	for _, e := range es {
		if w.mayWrite(e, roots) {
			return true
		}
	}
	return false
}

// methodMayWrite reports whether m (not GlobalSafe) may write one of roots
// (nil: any global), by its write set when the analysis recorded one.
func (w *argSnapWalker) methodMayWrite(m *parser.MethodDef, roots map[string]bool) bool {
	gw := w.in.methodWrites[m]
	if roots == nil || gw == nil || gw.any {
		return true
	}
	for r := range roots {
		if gw.names.Has(w.in.writeNames, r) {
			return true
		}
	}
	return false
}

// globalRoots returns the globals a value of e aliases, or nil when it may
// alias any (a call result): the roots mayWrite narrows to.
func (w *argSnapWalker) globalRoots(e parser.Expr) map[string]bool {
	switch n := e.(type) {
	case *parser.VarExpr:
		return map[string]bool{n.Name: true}
	case *parser.IndexExpr:
		return w.globalRoots(n.Target)
	case *parser.FieldAccessExpr:
		return w.globalRoots(n.Target)
	}
	return nil
}

// literalMove looks at the move of `$g = Node{kids: [$g, ...]}` (the resolver's
// markMoveableAssign) when $g is a global. The literal takes $g's backing, so
// nothing evaluated in it may write $g in place: `[$g, f()]` with an f that
// does would change the element already stored. Such a literal copies; any
// other is marked MoveGlobal for the check at run time.
func (w *argSnapWalker) literalMove(st *parser.AssignStmt) {
	if !w.globals[st.VarName] {
		return
	}
	switch st.Value.(type) {
	case *parser.ListLit, *parser.MapLit, *parser.StructLit:
	default:
		return
	}
	writes := w.mayWrite(st.Value, map[string]bool{st.VarName: true})
	parser.Inspect(st.Value, func(n parser.Node) bool {
		switch x := n.(type) {
		case *parser.FuncLit, *parser.SpawnExpr:
			return false
		case *parser.VarExpr:
			if x.Move && x.Name == st.VarName {
				x.Move, x.MoveGlobal = !writes, !writes
			}
		}
		return true
	})
}

func (w *argSnapWalker) stmts(stmts []parser.Stmt) {
	for _, s := range stmts {
		w.stmt(s)
	}
}

func (w *argSnapWalker) block(b *parser.Block) {
	if b != nil {
		w.stmts(b.Stmts)
	}
}

func (w *argSnapWalker) stmt(s parser.Stmt) {
	switch st := s.(type) {
	case *parser.DefineStmt:
		w.expr(st.InitExpr)
	case *parser.AssignStmt:
		w.literalMove(st)
		w.expr(st.Value)
	case *parser.IndexAssignStmt:
		// The value is evaluated before the target's indexes.
		st.SnapValue = w.aliasesGlobal(st.Value) && w.mayWrite(st.Target, w.globalRoots(st.Value))
		w.expr(st.Target)
		w.expr(st.Value)
	case *parser.AppendStmt:
		st.SnapValue = w.aliasesGlobal(st.Value) && w.mayWrite(st.Target, w.globalRoots(st.Value))
		w.expr(st.Target)
		w.expr(st.Value)
	case *parser.FieldAssignStmt:
		st.SnapValue = w.aliasesGlobal(st.Value) && w.mayWrite(st.Target, w.globalRoots(st.Value))
		w.expr(st.Target)
		w.expr(st.Value)
	case *parser.IfStmt:
		w.expr(st.Cond)
		w.block(st.Then)
		for idx := range st.ElseIfs {
			w.expr(st.ElseIfs[idx])
			w.block(st.ElseIfBodies[idx])
		}
		w.block(st.Else)
	case *parser.WhileStmt:
		w.expr(st.Cond)
		w.block(st.Body)
	case *parser.ForStmt:
		if st.Init != nil {
			w.stmt(st.Init)
		}
		w.expr(st.Cond)
		if st.Step != nil {
			w.stmt(st.Step)
		}
		w.block(st.Body)
	case *parser.ForEachStmt:
		w.expr(st.Coll)
		w.block(st.Body)
	case *parser.RepeatStmt:
		w.block(st.Body)
		w.expr(st.Cond)
	case *parser.ReturnStmt:
		w.expr(st.Value)
	case *parser.ExitStmt:
		w.expr(st.Code)
	case *parser.ThrowStmt:
		w.expr(st.Value)
	case *parser.TryStmt:
		w.block(st.Body)
		w.block(st.CatchBody)
	case *parser.MatchStmt:
		w.expr(st.Subject)
		if w.aliasesGlobal(st.Subject) {
			for idx := range st.Arms {
				if st.Arms[idx].Variant == "" && w.anyWrites(st.Arms[idx].Values, w.globalRoots(st.Subject)) {
					st.SnapSubject = true
				}
			}
		}
		for idx := range st.Arms {
			// A pattern arm's head stays in Values but is never evaluated.
			if st.Arms[idx].Variant == "" {
				for _, v := range st.Arms[idx].Values {
					w.expr(v)
				}
			}
			w.block(st.Arms[idx].Body)
		}
		w.block(st.Else)
	case *parser.DeferStmt:
		w.expr(st.Call)
	case *parser.ExprStmt:
		w.expr(st.Expr)
	case *parser.Block:
		w.block(st)
	case *parser.BreakStmt, *parser.ContinueStmt, *parser.ImportStmt,
		*parser.ModuleImportStmt, *parser.StructDef, *parser.EnumDef,
		*parser.MethodDef:
		// No expressions to visit.
	}
}

func (w *argSnapWalker) exprs(es []parser.Expr) {
	for _, e := range es {
		w.expr(e)
	}
}

func (w *argSnapWalker) expr(e parser.Expr) {
	switch n := e.(type) {
	case *parser.CallExpr:
		n.ArgSnap = w.snaps(n.Args)
		w.exprs(n.Args)
	case *parser.CallValueExpr:
		n.ArgSnap = w.snaps(n.Args)
		w.expr(n.Callee)
		w.exprs(n.Args)
	case *parser.QualifiedCallExpr:
		n.ArgSnap = w.snaps(n.Args)
		w.exprs(n.Args)
	case *parser.BinaryExpr:
		n.SnapLeft = w.aliasesGlobal(n.Left) && w.mayWrite(n.Right, w.globalRoots(n.Left))
		w.expr(n.Left)
		w.expr(n.Right)
	case *parser.UnaryExpr:
		w.expr(n.Operand)
	case *parser.LenExpr:
		w.expr(n.Operand)
	case *parser.IndexExpr:
		n.SnapTarget = w.aliasesGlobal(n.Target) && w.mayWrite(n.Index, w.globalRoots(n.Target))
		w.expr(n.Target)
		w.expr(n.Index)
	case *parser.FieldAccessExpr:
		w.expr(n.Target)
	case *parser.RangeExpr:
		w.expr(n.Lo)
		w.expr(n.Hi)
	case *parser.SliceExpr:
		n.SnapTarget = w.aliasesGlobal(n.Target) && (w.mayWrite(n.Lo, w.globalRoots(n.Target)) || w.mayWrite(n.Hi, w.globalRoots(n.Target)))
		w.expr(n.Target)
		w.expr(n.Lo)
		w.expr(n.Hi)
	case *parser.ListLit:
		w.exprs(n.Elements)
	case *parser.MapLit:
		w.exprs(n.Keys)
		w.exprs(n.Values)
	case *parser.StructLit:
		for _, f := range n.Fields {
			w.expr(f.Expr)
		}
	case *parser.InterpStringExpr:
		for _, p := range n.Parts {
			w.expr(p.Expr)
		}
	case *parser.SpawnExpr:
		w.stmts(n.Body)
	case *parser.FuncLit:
		w.stmts(n.Method.Body.Stmts)
	}
}

// stampStableLists marks the calls of the `lists` callback functions
// (namedCallbackBuiltins) that may walk their list as it is. The builtin
// reads the list while the callback runs, so a callback that writes the global
// the list comes from would change the elements still to come; an unmarked
// call walks a copy (BuiltinCtx.CallbackList). Unmarked is the safe default for
// every path that is not seen here: the REPL, a builtin held in a func value.
//
// A call is marked when the list aliases no global, or when the callback is a
// function whose write set leaves that global out. A module has no mutable
// global of its own; there the list must not come from a call that re-enters
// the host, which hands back a host global without a copy.
func (i *Interpreter) stampStableLists(prog *parser.Program) {
	if prog == nil || i.InREPL {
		return
	}
	w := &argSnapWalker{in: i, globals: map[string]bool{}}
	// Every name bound anywhere: a constant of a function's name hides it.
	bound := map[string]bool{}
	var calls []*parser.QualifiedCallExpr
	for _, s := range prog.TopLevel {
		if d, ok := s.(*parser.DefineStmt); ok && !d.IsConst {
			w.globals[d.VarName] = true
		}
	}
	parser.Inspect(prog, func(n parser.Node) bool {
		switch x := n.(type) {
		case *parser.DefineStmt:
			bound[x.VarName] = true
		case *parser.QualifiedCallExpr:
			ns, err := i.resolveNamespacePrefix(x.Prefix)
			if err == nil && namedCallbackBuiltins[[2]string{ns, x.Callee}] && len(x.Args) >= 2 {
				calls = append(calls, x)
			}
		}
		return true
	})
	for _, c := range calls {
		switch {
		case i.isModule:
			c.StableList = i.hostFreeExpr(c.Args[0])
		case i.entryGlobalsImmutable, !w.aliasesGlobal(c.Args[0]):
			c.StableList = true
		default:
			c.StableList = !w.callbackMayWrite(c.Args[1], bound, w.globalRoots(c.Args[0]))
		}
	}
}

// callbackMayWrite reports whether calling the function value fn may write one
// of roots (nil: any global). Only a func literal, a function named directly
// and a library function are known; bound holds the names that could hide a
// function.
func (w *argSnapWalker) callbackMayWrite(fn parser.Expr, bound, roots map[string]bool) bool {
	var m *parser.MethodDef
	switch f := fn.(type) {
	case *parser.FuncLit:
		m = f.Method
	case *parser.ConstRefExpr:
		if _, isLibConst := w.in.LibConstants[f.Name]; !isLibConst && !bound[f.Name] {
			m = w.in.methods[f.Name]
		}
	case *parser.QualifiedConstRefExpr:
		ns, err := w.in.resolveNamespacePrefix(f.Prefix)
		return err != nil || jCallbackBuiltins[[2]string{ns, f.Name}]
	}
	return m == nil || !m.GlobalSafe && w.methodMayWrite(m, roots)
}
