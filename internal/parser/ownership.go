// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

// Ownership analysis: two copy elisions for the value-semantics idiom
// `$v = f($v, ...)`, where f mutates its parameter and returns it.
//
// Every store site deep-copies so that no two live bindings share a compound
// backing. That invariant makes most method locals the sole owners of their
// values, and two copies redundant:
//
//   - A method whose every return yields a solely owned value (ReturnsOwned)
//     hands its caller a value nothing else references once the frame exits,
//     so the caller stores the result without copying it again.
//   - In `$v = f(..., $v, ...)` the old value of an owned local `$v` is dead
//     after the call (MoveArg): replaced when the call returns, and gone with
//     the frame when it throws - unless a `try` in the same method could catch
//     the error and read `$v`, so the elision is not made inside one. The
//     parameter then binds the value by move, without the copy.
//
// Together they make a mutate-and-return helper O(1) per call instead of
// O(size of the value). Both analyses work on names: the no-shadowing rule
// makes a name inside a method body refer to one parameter or local throughout
// (sibling blocks may reuse a name, so a name counts as owned only if every
// binding of it is), and never to a global.

// markOwnership sets MethodDef.ReturnsOwned and the MoveArg of eligible calls in
// every method of p. Run after the methods are resolved, since it reads the
// Borrow flags. Idempotent: every flag is recomputed.
func markOwnership(p *Program) {
	for _, m := range p.Methods {
		m.ReturnsOwned = true
	}
	owned := make(map[*MethodDef]map[string]bool, len(p.Methods))
	// Greatest fixpoint: assume every method returns owned values, then clear
	// the flag on any method with a return that is not owned under the current
	// assumptions, until nothing changes. Sound for recursion: an actual
	// returned value comes from a finite chain of calls that ends in a return
	// that is owned on its own terms.
	//
	// A method's verdict reads the flags of the methods it returns the result
	// of or initialises a `def` from (ownedExpr, freshOrOwnedInit), so only
	// those callers are checked again when a flag clears: a worklist, linear in
	// the program instead of one full pass per link of a call chain.
	callers := map[*MethodDef][]*MethodDef{}
	for _, m := range p.Methods {
		for _, c := range ownershipCallees(m) {
			callers[c] = append(callers[c], m)
		}
	}
	work := append([]*MethodDef(nil), p.Methods...)
	queued := make(map[*MethodDef]bool, len(p.Methods))
	for _, m := range p.Methods {
		queued[m] = true
	}
	for len(work) > 0 {
		m := work[len(work)-1]
		work = work[:len(work)-1]
		queued[m] = false
		if !m.ReturnsOwned {
			continue
		}
		ol := ownedLocals(m)
		for _, e := range returnValues(m.Body.Stmts, nil) {
			if !ownedExpr(e, ol) {
				m.ReturnsOwned = false
				for _, c := range callers[m] {
					if c.ReturnsOwned && !queued[c] {
						queued[c] = true
						work = append(work, c)
					}
				}
				break
			}
		}
	}
	for _, m := range p.Methods {
		owned[m] = ownedLocals(m)
		markMoveArgs(m.Body.Stmts, owned[m], false)
	}
	// Top-level variables are globals: a user or module function may read one
	// while it runs, so a call there never takes its argument by move
	// (MoveArg). A builtin reads nothing but its arguments, so it may still
	// change an owned top-level variable in place (InPlaceArg).
	top := ownedLocals(&MethodDef{Body: &Block{Stmts: p.TopLevel}})
	markTopInPlace(p.TopLevel, top)
}

// markTopInPlace sets InPlaceArg (with InPlaceGlobal) on each top-level
// `$v = lib.f(..., $v, ...)` whose `$v` is an owned top-level variable.
func markTopInPlace(stmts []Stmt, owned map[string]bool) {
	walkStmtTree(stmts, func(s Stmt) {
		if fs, ok := s.(*FieldAssignStmt); ok {
			markFieldInPlace(fs, owned, true)
			return
		}
		st, ok := s.(*AssignStmt)
		if !ok {
			return
		}
		c, ok := st.Value.(*QualifiedCallExpr)
		if !ok {
			return
		}
		c.InPlaceArg, c.InPlaceGlobal = 0, false
		if idx := moveArgIndex(st, c.Args, owned); idx > 0 {
			c.InPlaceArg, c.InPlaceGlobal = idx, true
		}
	})
}

// ownershipCallees lists the methods whose ReturnsOwned flag m's own verdict
// reads: those called directly by a `return` value or a `def` initializer.
func ownershipCallees(m *MethodDef) []*MethodDef {
	var out []*MethodDef
	add := func(e Expr) {
		if c, ok := e.(*CallExpr); ok && c.Method != nil {
			out = append(out, c.Method)
		}
	}
	walkStmtTree(m.Body.Stmts, func(s Stmt) {
		switch st := s.(type) {
		case *ReturnStmt:
			add(st.Value)
		case *DefineStmt:
			add(st.InitExpr)
		}
	})
	return out
}

// ownedLocals returns the parameter and local names of m whose bindings solely
// own their values: a parameter that is copied in (not borrowed), and a mutable
// `def` stored by copy - one not borrowed, or one whose initializer is a fresh
// literal or an owning call, which the bind site stores ahead of a borrow. It
// reads ReturnsOwned, so markOwnership recomputes it as those flags settle.
// A for-each iterator, a catch name and a match binder may hold a value that
// shares its backing, a constant is left out to stay conservative, and a name
// bound more than one way is not owned.
func ownedLocals(m *MethodDef) map[string]bool {
	owned := map[string]bool{}
	not := map[string]bool{}
	for _, p := range m.Params {
		if p.Borrow {
			not[p.Name] = true
		} else {
			owned[p.Name] = true
		}
	}
	walkStmtTree(m.Body.Stmts, func(s Stmt) {
		switch st := s.(type) {
		case *DefineStmt:
			if st.IsConst || (st.Borrow && !freshOrOwnedInit(st.InitExpr)) {
				not[st.VarName] = true
			} else {
				owned[st.VarName] = true
			}
		case *ForEachStmt:
			not[st.VarName] = true
		case *TryStmt:
			not[st.CatchName] = true
		case *MatchStmt:
			for _, arm := range st.Arms {
				if arm.Bind != "" {
					not[arm.Bind] = true
				}
			}
		}
	})
	for n := range not {
		delete(owned, n)
	}
	return owned
}

// freshOrOwnedInit mirrors the bind site's first case: a fresh literal or a call
// to an owning method is stored without a copy and without a borrow.
func freshOrOwnedInit(e Expr) bool {
	if freshLiteralRHS(e) {
		return true
	}
	c, ok := e.(*CallExpr)
	return ok && c.Method != nil && c.Method.ReturnsOwned
}

// returnValues collects the value of every `return` in stmts (nil for a bare
// `return;`). It does not descend into expressions, so a `return` inside a
// spawn body - which returns from the task, not the method - is not seen.
func returnValues(stmts []Stmt, out []Expr) []Expr {
	walkStmtTree(stmts, func(s Stmt) {
		if r, ok := s.(*ReturnStmt); ok {
			out = append(out, r.Value)
		}
	})
	return out
}

// ownedExpr reports whether the value of e, returned from a method whose owned
// locals are owned, is referenced by nothing else once the frame exits.
func ownedExpr(e Expr, owned map[string]bool) bool {
	switch n := e.(type) {
	case nil:
		return true // bare return: null
	case *IntLit, *FloatLit, *StringLit, *BoolLit, *NullLit, *InterpStringExpr,
		*BinaryExpr, *UnaryExpr, *LenExpr:
		return true // a scalar or a new string
	case *ListLit, *MapLit, *StructLit, *RangeExpr, *SliceExpr:
		return true // a new container; its evaluator copies every element in
	case *VarExpr:
		return owned[n.Name]
	case *IndexExpr, *FieldAccessExpr:
		return isOwnedRoot(e, owned)
	case *CallExpr:
		return n.Method != nil && n.Method.ReturnsOwned
	}
	return false
}

// isOwnedRoot reports whether e is a chain of field / index reads rooted at an
// owned local: a part of a value the frame solely owns, so solely owned too
// once the frame exits.
func isOwnedRoot(e Expr, owned map[string]bool) bool {
	switch n := e.(type) {
	case *VarExpr:
		return owned[n.Name]
	case *IndexExpr:
		return isOwnedRoot(n.Target, owned)
	case *FieldAccessExpr:
		return isOwnedRoot(n.Target, owned)
	}
	return false
}

// markMoveArgs sets MoveArg on each `$v = f(..., $v, ...)` in stmts whose `$v`
// is an owned local, named exactly once in the right-hand side, as a direct
// argument. inTry is true inside a `try` body, where the elision is not made: a
// catch could read `$v` after the callee mutated the moved value.
func markMoveArgs(stmts []Stmt, owned map[string]bool, inTry bool) {
	for _, s := range stmts {
		switch st := s.(type) {
		case *AssignStmt:
			markMoveAssign(st, owned, inTry)
		case *FieldAssignStmt:
			markFieldInPlace(st, owned, false)
		case *IfStmt:
			markMoveArgs(st.Then.Stmts, owned, inTry)
			for _, b := range st.ElseIfBodies {
				markMoveArgs(b.Stmts, owned, inTry)
			}
			if st.Else != nil {
				markMoveArgs(st.Else.Stmts, owned, inTry)
			}
		case *MatchStmt:
			for _, arm := range st.Arms {
				markMoveArgs(arm.Body.Stmts, owned, inTry)
			}
			if st.Else != nil {
				markMoveArgs(st.Else.Stmts, owned, inTry)
			}
		case *WhileStmt:
			markMoveArgs(st.Body.Stmts, owned, inTry)
		case *ForStmt:
			if st.Init != nil {
				markMoveArgs([]Stmt{st.Init}, owned, inTry)
			}
			if st.Step != nil {
				markMoveArgs([]Stmt{st.Step}, owned, inTry)
			}
			markMoveArgs(st.Body.Stmts, owned, inTry)
		case *ForEachStmt:
			markMoveArgs(st.Body.Stmts, owned, inTry)
		case *RepeatStmt:
			markMoveArgs(st.Body.Stmts, owned, inTry)
		case *TryStmt:
			markMoveArgs(st.Body.Stmts, owned, true)
			markMoveArgs(st.CatchBody.Stmts, owned, inTry)
		case *Block:
			markMoveArgs(st.Stmts, owned, inTry)
		}
	}
}

func markMoveAssign(st *AssignStmt, owned map[string]bool, inTry bool) {
	switch c := st.Value.(type) {
	case *CallExpr:
		c.MoveArg = 0
		if !inTry {
			c.MoveArg = moveArgIndex(st, c.Args, owned)
		}
	case *QualifiedCallExpr:
		// A builtin changes an argument in place only once it can no longer
		// fail (RegisterNamespacedInPlace), so a catch never sees a changed
		// value and InPlaceArg holds inside a `try` too.
		c.MoveArg, c.InPlaceGlobal = 0, false
		c.InPlaceArg = moveArgIndex(st, c.Args, owned)
		if !inTry {
			c.MoveArg = c.InPlaceArg
		}
	}
}

// moveArgIndex returns 1 + the index of the direct argument `$v` of st's call
// when `$v` is the assigned variable, owned, and named exactly once in the
// right-hand side; 0 otherwise.
func moveArgIndex(st *AssignStmt, args []Expr, owned map[string]bool) int {
	if !owned[st.VarName] {
		return 0
	}
	if n, ok := countVarRefs(st.Value, st.VarName); !ok || n != 1 {
		return 0
	}
	for idx, a := range args {
		if v, ok := a.(*VarExpr); ok && v.Name == st.VarName {
			return idx + 1
		}
	}
	return 0
}

// markFieldInPlace sets InPlaceArg on `$s.a.b = lib.f(..., $s.a.b, ...)`: the
// target is a chain of fields (no index, whose expression could change between
// the read and the write) rooted at an owned variable, the root is named once
// in the right-hand side, and the argument is the same chain.
func markFieldInPlace(st *FieldAssignStmt, owned map[string]bool, global bool) {
	c, ok := st.Value.(*QualifiedCallExpr)
	if !ok {
		return
	}
	c.InPlaceArg, c.InPlaceGlobal = 0, false
	root := fieldChainRoot(st.Target)
	if root == "" || !owned[root] {
		return
	}
	if n, ok := countVarRefs(st.Value, root); !ok || n != 1 {
		return
	}
	for idx, a := range c.Args {
		if fa, ok := a.(*FieldAccessExpr); ok && sameFieldChain(fa, st.Target) {
			c.InPlaceArg, c.InPlaceGlobal = idx+1, global
			return
		}
	}
}

// fieldChainRoot returns the variable a chain of field reads starts at, ""
// when the chain holds anything else.
func fieldChainRoot(e Expr) string {
	for {
		switch n := e.(type) {
		case *FieldAccessExpr:
			e = n.Target
		case *VarExpr:
			return n.Name
		default:
			return ""
		}
	}
}

// sameFieldChain reports whether a and b read the same fields from the same
// variable.
func sameFieldChain(a, b Expr) bool {
	for {
		switch x := a.(type) {
		case *FieldAccessExpr:
			y, ok := b.(*FieldAccessExpr)
			if !ok || x.Field != y.Field {
				return false
			}
			a, b = x.Target, y.Target
		case *VarExpr:
			y, ok := b.(*VarExpr)
			return ok && x.Name == y.Name
		default:
			return false
		}
	}
}

// countVarRefs counts the `$name` references in e. ok is false when e holds a
// node the count does not know, so a caller fails closed.
func countVarRefs(e Expr, name string) (n int, ok bool) {
	ok = true
	var walk func(Expr)
	walk = func(e Expr) {
		switch x := e.(type) {
		case nil, *IntLit, *FloatLit, *StringLit, *BoolLit, *NullLit,
			*ConstRefExpr, *QualifiedConstRefExpr, *PreEval:
		case *VarExpr:
			if x.Name == name {
				n++
			}
		case *BinaryExpr:
			walk(x.Left)
			walk(x.Right)
		case *UnaryExpr:
			walk(x.Operand)
		case *LenExpr:
			walk(x.Operand)
		case *IndexExpr:
			walk(x.Target)
			walk(x.Index)
		case *SliceExpr:
			walk(x.Target)
			walk(x.Lo)
			walk(x.Hi)
		case *RangeExpr:
			walk(x.Lo)
			walk(x.Hi)
		case *FieldAccessExpr:
			walk(x.Target)
		case *ListLit:
			for _, el := range x.Elements {
				walk(el)
			}
		case *MapLit:
			for k := range x.Keys {
				walk(x.Keys[k])
				walk(x.Values[k])
			}
		case *StructLit:
			for _, f := range x.Fields {
				walk(f.Expr)
			}
		case *InterpStringExpr:
			for _, p := range x.Parts {
				walk(p.Expr)
			}
		case *CallExpr:
			for _, a := range x.Args {
				walk(a)
			}
		case *QualifiedCallExpr:
			for _, a := range x.Args {
				walk(a)
			}
		case *CallValueExpr:
			walk(x.Callee)
			for _, a := range x.Args {
				walk(a)
			}
		default:
			ok = false // a spawn body, or a node this count does not know
		}
	}
	walk(e)
	return n, ok
}

// walkStmtTree calls visit on every statement in stmts and in the blocks nested
// in them, without descending into expressions (so not into spawn bodies).
func walkStmtTree(stmts []Stmt, visit func(Stmt)) {
	for _, s := range stmts {
		visit(s)
		switch st := s.(type) {
		case *IfStmt:
			walkStmtTree(st.Then.Stmts, visit)
			for _, b := range st.ElseIfBodies {
				walkStmtTree(b.Stmts, visit)
			}
			if st.Else != nil {
				walkStmtTree(st.Else.Stmts, visit)
			}
		case *MatchStmt:
			for _, arm := range st.Arms {
				walkStmtTree(arm.Body.Stmts, visit)
			}
			if st.Else != nil {
				walkStmtTree(st.Else.Stmts, visit)
			}
		case *WhileStmt:
			walkStmtTree(st.Body.Stmts, visit)
		case *ForStmt:
			if st.Init != nil {
				walkStmtTree([]Stmt{st.Init}, visit)
			}
			if st.Step != nil {
				walkStmtTree([]Stmt{st.Step}, visit)
			}
			walkStmtTree(st.Body.Stmts, visit)
		case *ForEachStmt:
			walkStmtTree(st.Body.Stmts, visit)
		case *RepeatStmt:
			walkStmtTree(st.Body.Stmts, visit)
		case *TryStmt:
			walkStmtTree(st.Body.Stmts, visit)
			walkStmtTree(st.CatchBody.Stmts, visit)
		case *Block:
			walkStmtTree(st.Stmts, visit)
		}
	}
}

// markLastUseDefs sets DefineStmt.Move on each `def x as T init $p;` in m where
// `$p` is a parameter and the `def` is its last use (M30.5): the accumulator
// `func merge(doc as D, f as F) { def out as D init $doc; $out.items[] = $f;
// return $out; }` would otherwise deep-copy the whole value per call.
//
// Last use: nothing that can run after the `def` names `$p` (the rest of its
// block and of every enclosing block), and the `def` is not inside a loop (a
// later iteration reaches it again), a `try` (a catch could read `$p`) or a
// spawn body (not walked). It is only worth it when `x` is written; an unwritten
// `x` is a borrowed `def` already. Any statement or expression the scan does not
// know counts as a use, so the pass fails closed.
func markLastUseDefs(m *MethodDef) {
	params := map[string]bool{}
	for _, p := range m.Params {
		params[p.Name] = true
	}
	walkStmtTree(m.Body.Stmts, func(s Stmt) {
		if d, ok := s.(*DefineStmt); ok {
			d.Move = false
		}
	})
	if len(params) == 0 {
		return
	}
	w := writeScan{written: map[string]bool{}}
	w.stmts(m.Body.Stmts)
	if w.conservative {
		return
	}
	var visit func(stmts []Stmt, after [][]Stmt)
	visit = func(stmts []Stmt, after [][]Stmt) {
		for k, s := range stmts {
			rest := append(append([][]Stmt(nil), after...), stmts[k+1:])
			switch st := s.(type) {
			case *DefineStmt:
				v, ok := st.InitExpr.(*VarExpr)
				if !ok || st.IsConst || !params[v.Name] || !w.written[st.VarName] {
					continue
				}
				used := false
				for _, r := range rest {
					if stmtsMention(r, v.Name) {
						used = true
						break
					}
				}
				st.Move = !used
			case *IfStmt:
				visit(st.Then.Stmts, rest)
				for _, b := range st.ElseIfBodies {
					visit(b.Stmts, rest)
				}
				if st.Else != nil {
					visit(st.Else.Stmts, rest)
				}
			case *MatchStmt:
				for _, arm := range st.Arms {
					visit(arm.Body.Stmts, rest)
				}
				if st.Else != nil {
					visit(st.Else.Stmts, rest)
				}
			case *Block:
				visit(st.Stmts, rest)
			}
		}
	}
	visit(m.Body.Stmts, nil)
}

// stmtsMention reports whether stmts (and the blocks nested in them) name
// `$name` anywhere, read or written; true also for anything the scan does not
// know (a spawn body, a new node kind), so a caller fails closed.
func stmtsMention(stmts []Stmt, name string) bool {
	found := false
	expr := func(e Expr) {
		if n, ok := countVarRefs(e, name); !ok || n > 0 {
			found = true
		}
	}
	walkStmtTree(stmts, func(s Stmt) {
		switch st := s.(type) {
		case *AssignStmt:
			if st.VarName == name {
				found = true
			}
			expr(st.Value)
		case *IndexAssignStmt:
			expr(st.Target)
			expr(st.Value)
		case *AppendStmt:
			expr(st.Target)
			expr(st.Value)
		case *FieldAssignStmt:
			expr(st.Target)
			expr(st.Value)
		case *DefineStmt:
			expr(st.InitExpr)
		case *ReturnStmt:
			expr(st.Value)
		case *ExitStmt:
			expr(st.Code)
		case *ThrowStmt:
			expr(st.Value)
		case *DeferStmt:
			expr(st.Call)
		case *ExprStmt:
			expr(st.Expr)
		case *IfStmt:
			expr(st.Cond)
			for _, c := range st.ElseIfs {
				expr(c)
			}
		case *WhileStmt:
			expr(st.Cond)
		case *ForStmt:
			expr(st.Cond)
		case *ForEachStmt:
			expr(st.Coll)
		case *RepeatStmt:
			expr(st.Cond)
		case *MatchStmt:
			expr(st.Subject)
			for _, arm := range st.Arms {
				for _, v := range arm.Values {
					expr(v)
				}
			}
		case *TryStmt, *Block, *BreakStmt, *ContinueStmt:
		default:
			found = true
		}
	})
	return found
}
