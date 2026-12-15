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
		// A name a borrowed binding aliases is never written (the borrow needs
		// that), so `$v = f($v)` never moves it; `return f($v)` would hand the
		// shared backing to f while the binding still reads it.
		for n := range borrowAliased(m) {
			delete(owned[m], n)
		}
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

// borrowAliased names the parameters and locals of m whose value a borrowed
// `def` or for-each source may alias (markBorrowableDefs). Such a name is not
// moved by `return f($v)` (M31.28): f could change the backing the borrowed
// binding still reads, as an argument next to `$v` or after it.
func borrowAliased(m *MethodDef) map[string]bool {
	out := map[string]bool{}
	all := false
	add := func(e Expr) {
		roots, bounded := aliasRoots(e)
		if !bounded {
			all = true
			return
		}
		for r := range roots {
			out[r] = true
		}
	}
	walkStmtTree(m.Body.Stmts, func(s Stmt) {
		switch st := s.(type) {
		case *DefineStmt:
			if st.Borrow {
				add(st.InitExpr)
			}
		case *ForEachStmt:
			if st.Borrow {
				add(st.Coll)
			}
		}
	})
	if all {
		for n := range ownedLocals(m) {
			out[n] = true
		}
	}
	return out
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

// markMoveArgs sets MoveArg on each `$v = f(..., $v, ...)` and each
// `return f(..., $v, ...)` in stmts whose `$v` is an owned local, named exactly
// once in the right-hand side (the returned value), as a direct argument. inTry
// is true inside a `try` body, where the elision is not made: a catch could read
// `$v` after the callee mutated the moved value.
func markMoveArgs(stmts []Stmt, owned map[string]bool, inTry bool) {
	for _, s := range stmts {
		switch st := s.(type) {
		case *AssignStmt:
			markMoveAssign(st, owned, inTry)
		case *ReturnStmt:
			markMoveReturn(st, owned, inTry)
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

// markMoveReturn is markMoveAssign for `return f(..., $v, ...)` (M31.28): once
// the call starts, `$v` is dead - the frame exits with the call's result, or
// with its error unless a `try` around the return catches it. A deferred call
// took its arguments' values when it was scheduled, so it never sees the moved
// value either. The first direct argument that qualifies is moved.
func markMoveReturn(st *ReturnStmt, owned map[string]bool, inTry bool) {
	var args []Expr
	switch c := st.Value.(type) {
	case *CallExpr:
		c.MoveArg = 0
		args = c.Args
	case *QualifiedCallExpr:
		c.MoveArg, c.InPlaceArg, c.InPlaceGlobal = 0, 0, false
		args = c.Args
	default:
		return
	}
	idx := 0
	for k, a := range args {
		v, ok := a.(*VarExpr)
		if !ok || !owned[v.Name] {
			continue
		}
		if n, ok := countVarRefs(st.Value, v.Name); ok && n == 1 {
			idx = k + 1
			break
		}
	}
	switch c := st.Value.(type) {
	case *CallExpr:
		if !inTry {
			c.MoveArg = idx
		}
	case *QualifiedCallExpr:
		// As in markMoveAssign: a builtin changes the argument in place only
		// once it can no longer fail, so InPlaceArg holds inside a `try`.
		c.InPlaceArg = idx
		if !inTry {
			c.MoveArg = idx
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
		case *FuncLit:
			// The literal reads exactly what it captures, when it is evaluated.
			for _, c := range x.Method.Captured {
				if c.Name == name {
					n++
				}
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

// markLastUseMoves sets VarExpr.Move (and DefineStmt.Move) on the last use of a
// parameter or local when the store it feeds can take the binding's backing
// instead of copying it (M30.2): an element of a list, map or struct literal
// (`$segs[] = Segment{points: $xs}`), the whole value of an assignment or of
// an index, append or field write (`$out[] = $x`), or the initializer of a
// written `def`. The names it moves are recorded in m.moved, which the borrow
// passes count as written: the value is then never borrowed, so the frame owns
// it (a parameter is copied in or moved in by its caller).
//
// A use is the last one when:
//   - the name is bound once in the method, by one mutable `def` that does not
//     borrow its value anyway: one written in the method, or one starting from
//     nothing, a literal or a call. A borrowed `def` would be copied once it
//     counts as written, even on a path that never reaches the move. A
//     parameter is not moved for the same reason; a loop variable, a catch or
//     match binding never is;
//   - the statement holding it names the variable once, and nothing after it
//     in its block or in an enclosing block names it;
//   - no loop and no `try` lies between the binding and the use: in a loop a
//     later iteration would read the moved value again, and a catch could
//     read it after the store that took it.
//
// A `spawn` body is not walked, and any node the scan does not know counts as
// a mention, so the pass fails closed.
func markLastUseMoves(m *MethodDef) {
	m.moved = nil
	w := writeScan{written: map[string]bool{}}
	w.stmts(m.Body.Stmts)
	if w.conservative {
		return
	}
	binds := map[string]int{}
	movable := map[string]bool{}
	for _, p := range m.Params {
		binds[p.Name]++
	}
	walkStmtTree(m.Body.Stmts, func(s Stmt) {
		switch st := s.(type) {
		case *DefineStmt:
			binds[st.VarName]++
			if !st.IsConst && (w.written[st.VarName] || privateInit(st.InitExpr)) {
				movable[st.VarName] = true
			}
		case *ForEachStmt:
			binds[st.VarName] += 2
		case *TryStmt:
			binds[st.CatchName] += 2
		case *MatchStmt:
			for _, arm := range st.Arms {
				if arm.Bind != "" {
					binds[arm.Bind] += 2
				}
			}
		}
	})
	// Where each name was bound: its loop and try depth. A parameter is bound
	// at depth 0, outside every loop and try.
	type at struct{ loops, tries int }
	bound := map[string]at{}
	for _, p := range m.Params {
		bound[p.Name] = at{}
	}
	move := func(v *VarExpr, s Stmt, rest [][]Stmt, here at) bool {
		name := v.Name
		if !movable[name] || binds[name] != 1 {
			return false
		}
		if b, ok := bound[name]; !ok || b != here {
			return false
		}
		if n, ok := stmtVarRefs(s, name); !ok || n != 1 {
			return false
		}
		for _, r := range rest {
			if stmtsMention(r, name) {
				return false
			}
		}
		if m.moved == nil {
			m.moved = map[string]bool{}
		}
		m.moved[name] = true
		return true
	}
	// candidates returns the variable references in e that a literal stores
	// as its elements: a list element, a map value or a struct / enum field,
	// at any depth of nested literals and anywhere in the expression.
	var candidates func(e Expr, out []*VarExpr) []*VarExpr
	elem := func(el Expr, out []*VarExpr) []*VarExpr {
		if v, ok := el.(*VarExpr); ok {
			return append(out, v)
		}
		return candidates(el, out)
	}
	candidates = func(e Expr, out []*VarExpr) []*VarExpr {
		switch x := e.(type) {
		case *ListLit:
			for _, el := range x.Elements {
				out = elem(el, out)
			}
		case *MapLit:
			for _, k := range x.Keys {
				out = candidates(k, out)
			}
			for _, val := range x.Values {
				out = elem(val, out)
			}
		case *StructLit:
			for _, f := range x.Fields {
				out = elem(f.Expr, out)
			}
		case *BinaryExpr:
			out = candidates(x.Right, candidates(x.Left, out))
		case *UnaryExpr:
			out = candidates(x.Operand, out)
		case *IndexExpr:
			out = candidates(x.Index, candidates(x.Target, out))
		case *FieldAccessExpr:
			out = candidates(x.Target, out)
		case *CallExpr:
			for _, a := range x.Args {
				out = candidates(a, out)
			}
		case *QualifiedCallExpr:
			for _, a := range x.Args {
				out = candidates(a, out)
			}
		case *InterpStringExpr:
			for _, p := range x.Parts {
				out = candidates(p.Expr, out)
			}
		}
		return out
	}
	// whole returns the value a write stores whole, or nil.
	whole := func(s Stmt) Expr {
		switch st := s.(type) {
		case *AssignStmt:
			return st.Value
		case *IndexAssignStmt:
			return st.Value
		case *AppendStmt:
			return st.Value
		case *FieldAssignStmt:
			return st.Value
		}
		return nil
	}
	var visit func(stmts []Stmt, after [][]Stmt, here at)
	visit = func(stmts []Stmt, after [][]Stmt, here at) {
		for k, s := range stmts {
			rest := append(append([][]Stmt(nil), after...), stmts[k+1:])
			var exprs []Expr
			switch st := s.(type) {
			case *DefineStmt:
				exprs = []Expr{st.InitExpr}
				if v, ok := st.InitExpr.(*VarExpr); ok && !st.IsConst && !st.Move &&
					w.written[st.VarName] && move(v, s, rest, here) {
					st.Move = true
				}
			case *AssignStmt, *IndexAssignStmt, *AppendStmt, *FieldAssignStmt:
				val := whole(s)
				exprs = []Expr{val}
				if v, ok := val.(*VarExpr); ok && !v.Move && move(v, s, rest, here) {
					v.Move = true
				}
			case *ReturnStmt:
				exprs = []Expr{st.Value}
			case *ExprStmt:
				exprs = []Expr{st.Expr}
				// `lib.send($ch, $v);` on $v's last use: a builtin that keeps
				// the value (channel.send, RegisterNamespacedConsuming) takes
				// it without a copy (M31.11).
				if c, ok := st.Expr.(*QualifiedCallExpr); ok && c.Callee == "send" && len(c.Args) == 2 && c.LastUseArg == 0 {
					if v, ok := c.Args[1].(*VarExpr); ok && move(v, s, rest, here) {
						c.LastUseArg = 2
					}
				}
			case *IfStmt:
				visit(st.Then.Stmts, rest, here)
				for _, b := range st.ElseIfBodies {
					visit(b.Stmts, rest, here)
				}
				if st.Else != nil {
					visit(st.Else.Stmts, rest, here)
				}
			case *MatchStmt:
				for _, arm := range st.Arms {
					visit(arm.Body.Stmts, rest, here)
				}
				if st.Else != nil {
					visit(st.Else.Stmts, rest, here)
				}
			case *Block:
				visit(st.Stmts, rest, here)
			case *WhileStmt:
				visit(st.Body.Stmts, rest, at{here.loops + 1, here.tries})
			case *ForStmt:
				if d, ok := st.Init.(*DefineStmt); ok {
					bound[d.VarName] = here // lives across the iterations
				}
				visit(st.Body.Stmts, rest, at{here.loops + 1, here.tries})
			case *ForEachStmt:
				visit(st.Body.Stmts, rest, at{here.loops + 1, here.tries})
			case *RepeatStmt:
				visit(st.Body.Stmts, rest, at{here.loops + 1, here.tries})
			case *TryStmt:
				visit(st.Body.Stmts, rest, at{here.loops, here.tries + 1})
				visit(st.CatchBody.Stmts, rest, at{here.loops, here.tries + 1})
			}
			for _, e := range exprs {
				for _, v := range candidates(e, nil) {
					if !v.Move && move(v, s, rest, here) {
						v.Move = true
					}
				}
			}
			if d, ok := s.(*DefineStmt); ok {
				bound[d.VarName] = here
			}
		}
	}
	visit(m.Body.Stmts, nil, at{})
}

// stmtVarRefs counts the `$name` references in one simple statement: its
// expressions, and its target when it writes one. ok is false for a statement
// the count does not know.
func stmtVarRefs(s Stmt, name string) (int, bool) {
	sum := func(es ...Expr) (int, bool) {
		total := 0
		for _, e := range es {
			n, ok := countVarRefs(e, name)
			if !ok {
				return 0, false
			}
			total += n
		}
		return total, true
	}
	switch st := s.(type) {
	case *DefineStmt:
		return sum(st.InitExpr)
	case *AssignStmt:
		n, ok := sum(st.Value)
		if st.VarName == name {
			n++
		}
		return n, ok
	case *IndexAssignStmt:
		return sum(st.Target, st.Value)
	case *AppendStmt:
		return sum(st.Target, st.Value)
	case *FieldAssignStmt:
		return sum(st.Target, st.Value)
	case *ReturnStmt:
		return sum(st.Value)
	case *ExprStmt:
		return sum(st.Expr)
	}
	return 0, false
}

// privateInit reports whether a `def` with initializer e stores a value it
// owns whether or not its name is written: none (the zero value), a fresh
// literal, or a call result (copied, or stored as it is when owned). The other
// shapes, a variable, field or index read, are what a read-only `def` borrows.
func privateInit(e Expr) bool {
	switch e.(type) {
	case nil, *ListLit, *MapLit, *StructLit, *RangeExpr, *SliceExpr, *CallExpr,
		*QualifiedCallExpr:
		return true
	}
	return false
}

// markReturnFieldMoves sets FieldAccessExpr.Move on a chain of field reads off a
// parameter (`$c.names`, `$c.a.b`, no index), and VarExpr.MoveIfOwned on a
// bare parameter (`$inlines`), that is an element of a literal in a `return`
// value: `return Cur{names: $c.names, at: $c.at + 1};` (M30.2). After the
// return the frame is gone, so the result is the only holder of the value,
// provided the frame owned it: the interpreter checks that at run time
// (Binding.Owned) and copies a borrowed parameter's value as before. One
// reference per parameter per `return` is marked, so the result never holds
// one backing twice; the other reads of it copy. A `return` inside a spawn
// body is not walked.
func markReturnFieldMoves(m *MethodDef) {
	params := map[string]bool{}
	for _, p := range m.Params {
		params[p.Name] = true
	}
	type ref struct {
		root  string
		field *FieldAccessExpr
		v     *VarExpr
	}
	var refs func(e Expr, out []ref) []ref
	elem := func(el Expr, out []ref) []ref {
		switch x := el.(type) {
		case *FieldAccessExpr:
			x.Move = false
			if root := fieldChainRoot(x); params[root] {
				return append(out, ref{root: root, field: x})
			}
		case *VarExpr:
			x.MoveIfOwned = false
			if params[x.Name] {
				return append(out, ref{root: x.Name, v: x})
			}
		}
		return refs(el, out)
	}
	refs = func(e Expr, out []ref) []ref {
		switch x := e.(type) {
		case *ListLit:
			for _, el := range x.Elements {
				out = elem(el, out)
			}
		case *MapLit:
			for _, val := range x.Values {
				out = elem(val, out)
			}
		case *StructLit:
			for _, f := range x.Fields {
				out = elem(f.Expr, out)
			}
		}
		return out
	}
	walkStmtTree(m.Body.Stmts, func(s Stmt) {
		r, ok := s.(*ReturnStmt)
		if !ok {
			return
		}
		taken := map[string]bool{}
		for _, rf := range refs(r.Value, nil) {
			if taken[rf.root] {
				continue
			}
			taken[rf.root] = true
			if rf.field != nil {
				rf.field.Move = true
			} else {
				rf.v.MoveIfOwned = true
			}
		}
	})
}
