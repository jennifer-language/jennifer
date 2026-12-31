// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

// Top-level moves (M32.38): `$v = f(..., $v, ...)` at top level hands `$v` to f
// without the value-semantics copy, as markMoveArgs does for a method local.
//
// A top-level variable is a global, so the old value is dead after the call
// only when nothing can read or write the global `$v` while the call runs: the
// moved parameter shares its backing until the assignment replaces it. That
// holds when
//
//   - f is a function of this file, or a module function that cannot reach this
//     program's globals (a module has no mutable global of its own and reaches
//     the importer's only by re-entering it), and
//   - neither f nor any function it calls, nor the call's other arguments, name
//     `$v`, call through a func value, make a func literal or a spawn, or call a
//     builtin that runs .j code (Oracle.Reenters), and
//   - the statement is outside every `try` (a catch could read `$v` after the
//     callee changed the moved value), the program has no top-level `defer` (a
//     deferred function could read `$v` after the call threw), and no spawn
//     body re-enters this program (a task that runs host code reads the live
//     globals at any time).
//
// A parameter may share a global's name and then means the parameter in the
// whole body; a `def`, loop variable, catch name or match binder never takes a
// name already bound, the globals included (a parse error). So a name the
// function binds is not the global, and any other `$v` it names is. Anything the scan does not know makes the function unsafe for every
// variable.

// CallbackBuiltins is the (canonical namespace, callee) of every builtin that
// can re-enter and run *arbitrary .j code* - the higher-order `lists` layer
// (each invokes its func-value argument via BuiltinCtx.Invoke), `io.capture`, `heap.push`
// (the heap's key function, held since heap.new), `kv.update` and the by-name
// dispatchers (meta.call / meta.callMain via CallByName* / CallHostWith*;
// testing.run / runArgs / assertThrows / assertThrowsArgs via CallByName*). A method calling one of
// these can reach code that mutates a global, so it is not GlobalSafe (interpreter) and
// moves nothing at top level (TopMoves).
//
// INVARIANT: any builtin that calls BuiltinCtx.Invoke or Interpreter.CallByName* /
// CallHostWith* MUST appear here (keyed by canonical namespace, not an alias).
// Missing one would let the per-function analysis mark a method GlobalSafe that
// can in fact reach a global write, making borrow in a mutable-globals script
// unsound. Verified against a grep for those entry points across internal/lib.
var CallbackBuiltins = map[[2]string]bool{
	{"meta", "call"}:                true,
	{"meta", "callMain"}:            true,
	{"plugin", "load"}:              true,
	{"testing", "run"}:              true,
	{"testing", "runArgs"}:          true,
	{"testing", "assertThrows"}:     true,
	{"testing", "assertThrowsArgs"}: true,
	{"lists", "map"}:                true,
	{"lists", "filter"}:             true,
	{"lists", "reduce"}:             true,
	{"lists", "find"}:               true,
	{"lists", "any"}:                true,
	{"lists", "all"}:                true,
	{"lists", "sortBy"}:             true,
	{"lists", "sortWith"}:           true,
	{"io", "capture"}:               true,
	{"heap", "push"}:                true, // runs the key function heap.new was given
	{"kv", "update"}:                true, // runs its function under the store's lock (M32.22)
}

// TopMoveOracle answers what the parser cannot know about a qualified call.
type TopMoveOracle struct {
	// Reenters reports whether c may run arbitrary .j code of this program: a
	// callback builtin, or a module call not proven free of re-entry.
	Reenters func(c *QualifiedCallExpr) bool
	// ModuleSafe reports whether c calls a module function that cannot reach
	// this program's globals, so a top-level call of it may move its argument.
	ModuleSafe func(c *QualifiedCallExpr) bool
}

// topTouch is what a function, with everything it calls, may touch among the
// globals: the names, or any of them.
type topTouch struct {
	names    map[string]bool
	any      bool
	reenters bool // runs code no scan can follow (a spawn re-entering is the hazard)
	callees  []*MethodDef
}

// TopMoves returns the top-level calls whose argument may be taken by move,
// with 1 + that argument's index. It does not change the program.
func TopMoves(p *Program, o TopMoveOracle) map[Node]int {
	if p == nil || len(p.TopLevel) == 0 {
		return nil
	}
	top := &MethodDef{Body: &Block{Stmts: p.TopLevel}}
	owned := ownedLocals(top)
	for n := range borrowAliased(top) {
		delete(owned, n)
	}
	if len(owned) == 0 {
		return nil
	}
	type cand struct {
		node   Node
		callee *MethodDef // nil for a module call
		args   []Expr
		idx    int
		name   string
	}
	var cands []cand
	hasDefer := false
	var walk func(stmts []Stmt, inTry bool)
	walk = func(stmts []Stmt, inTry bool) {
		for _, s := range stmts {
			switch st := s.(type) {
			case *DeferStmt:
				hasDefer = true
			case *AssignStmt:
				if inTry {
					continue
				}
				switch c := st.Value.(type) {
				case *CallExpr:
					if c.Method == nil {
						continue
					}
					if idx := moveArgIndex(st, c.Args, owned); idx > 0 {
						cands = append(cands, cand{c, c.Method, c.Args, idx, st.VarName})
					}
				case *QualifiedCallExpr:
					if o.ModuleSafe == nil || !o.ModuleSafe(c) {
						continue
					}
					if idx := moveArgIndex(st, c.Args, owned); idx > 0 {
						cands = append(cands, cand{c, nil, c.Args, idx, st.VarName})
					}
				}
			case *IfStmt:
				walk(st.Then.Stmts, inTry)
				for _, b := range st.ElseIfBodies {
					walk(b.Stmts, inTry)
				}
				if st.Else != nil {
					walk(st.Else.Stmts, inTry)
				}
			case *MatchStmt:
				for _, arm := range st.Arms {
					walk(arm.Body.Stmts, inTry)
				}
				if st.Else != nil {
					walk(st.Else.Stmts, inTry)
				}
			case *WhileStmt:
				walk(st.Body.Stmts, inTry)
			case *ForStmt:
				if st.Init != nil {
					walk([]Stmt{st.Init}, inTry)
				}
				if st.Step != nil {
					walk([]Stmt{st.Step}, inTry)
				}
				walk(st.Body.Stmts, inTry)
			case *ForEachStmt:
				walk(st.Body.Stmts, inTry)
			case *RepeatStmt:
				walk(st.Body.Stmts, inTry)
			case *TryStmt:
				walk(st.Body.Stmts, true)
				walk(st.CatchBody.Stmts, true)
			case *Block:
				walk(st.Stmts, inTry)
			}
		}
	}
	walk(p.TopLevel, false)
	if hasDefer || len(cands) == 0 {
		return nil
	}

	// Only the candidates' own variables matter.
	track := NewNameTable()
	kept := cands[:0]
	for _, c := range cands {
		if track.Track(c.name) {
			kept = append(kept, c)
		}
	}
	cands = kept
	touch := topTouches(p, o, track)
	// A spawn body anywhere that re-enters runs host code against the live
	// globals while any top-level call is in progress.
	spawnReenters := false
	for _, t := range touch {
		if t.spawnReenters {
			spawnReenters = true
		}
	}
	if t := scanTopTouch(&Block{Stmts: p.TopLevel}, o); t.spawnReenters || reachesReentry(t.spawnCallees, touch) {
		spawnReenters = true
	}
	for _, t := range touch {
		if reachesReentry(t.spawnCallees, touch) {
			spawnReenters = true
		}
	}
	if spawnReenters {
		return nil
	}

	out := map[Node]int{}
	for _, c := range cands {
		// The other arguments run while the moved value is shared, so they are
		// held to the callee's rule; the moved `$v` itself is the one name
		// (moveArgIndex counted it once).
		ok := true
		var callees []*MethodDef
		if c.callee != nil {
			callees = append(callees, c.callee)
		}
		for k, a := range c.args {
			if k == c.idx-1 {
				continue
			}
			t := scanTopTouch(a, o)
			if t.any || t.names[c.name] {
				ok = false
				break
			}
			callees = append(callees, t.callees...)
		}
		for _, m := range callees {
			t := touch[m]
			if t == nil || t.any || t.reach.Has(track, c.name) {
				ok = false
				break
			}
		}
		if ok {
			out[c.node] = c.idx
		}
	}
	return out
}

// methodTouch is a function's own scan plus, after propagation, its callees'.
type methodTouch struct {
	topTouch
	reach         NameSet // the tracked names it and its callees touch
	spawnReenters bool
	spawnCallees  []*MethodDef
}

// topTouches scans every function of p and closes each over its callees. Of the
// names, it keeps those in track (methodTouch.reach).
func topTouches(p *Program, o TopMoveOracle, track *NameTable) map[*MethodDef]*methodTouch {
	touch := make(map[*MethodDef]*methodTouch, len(p.Methods))
	for _, m := range p.Methods {
		t := scanTopTouch(m.Body, o)
		// A name the function binds (a parameter, a `def`, a loop variable, a
		// catch name, a match binder) means that binding throughout the body,
		// never the global of the same name.
		for n := range boundNames(m) {
			delete(t.names, n)
		}
		for n := range t.names {
			t.reach.Add(track, n)
		}
		t.names = nil
		touch[m] = t
	}
	callers := map[*MethodDef][]*MethodDef{}
	for m, t := range touch {
		for _, c := range t.callees {
			callers[c] = append(callers[c], m)
		}
	}
	work := make([]*MethodDef, 0, len(touch))
	for m := range touch {
		work = append(work, m)
	}
	for len(work) > 0 {
		m := work[len(work)-1]
		work = work[:len(work)-1]
		from := touch[m]
		for _, caller := range callers[m] {
			to := touch[caller]
			if to == nil {
				continue
			}
			grew := false
			if from.any && !to.any {
				to.any, grew = true, true
			}
			if from.reenters && !to.reenters {
				to.reenters, grew = true, true
			}
			if to.reach.Union(&from.reach) {
				grew = true
			}
			if grew {
				work = append(work, caller)
			}
		}
	}
	return touch
}

// reachesReentry reports whether any of ms (closed over their callees) re-enters.
func reachesReentry(ms []*MethodDef, touch map[*MethodDef]*methodTouch) bool {
	for _, m := range ms {
		if t := touch[m]; t == nil || t.reenters {
			return true
		}
	}
	return false
}

// scanTopTouch scans the code under n: the variables it names, the functions it
// calls by name, and whether it does anything the scan cannot follow. A spawn
// body's own re-entry and callees are kept apart (spawnReenters /
// spawnCallees) for the program-wide spawn check; the spawn itself counts as
// touching every global, since its snapshot reads them while the call runs.
func scanTopTouch(n Node, o TopMoveOracle) *methodTouch {
	t := &methodTouch{topTouch: topTouch{names: map[string]bool{}}}
	spawnDepth := 0
	var visit func(Node) bool
	visit = func(n Node) bool {
		reenter := func() {
			t.any = true
			if spawnDepth > 0 {
				t.spawnReenters = true
			} else {
				t.reenters = true
			}
		}
		switch x := n.(type) {
		case *VarExpr:
			t.names[x.Name] = true
		case *AssignStmt:
			t.names[x.VarName] = true
		case *CallExpr:
			if x.Method == nil {
				reenter()
			} else if spawnDepth > 0 {
				t.spawnCallees = append(t.spawnCallees, x.Method)
				t.callees = append(t.callees, x.Method)
			} else {
				t.callees = append(t.callees, x.Method)
			}
		case *QualifiedCallExpr:
			if o.Reenters == nil || o.Reenters(x) {
				reenter()
			}
		case *CallValueExpr:
			reenter()
		case *FuncLit:
			// Its body runs only through a func value (already re-entry), but it
			// captures values when made: count it as touching everything.
			t.any = true
			return false
		case *SpawnExpr:
			t.any = true
			spawnDepth++
			for _, s := range x.Body {
				Inspect(s, visit)
			}
			spawnDepth--
			return false
		case *IntLit, *FloatLit, *StringLit, *BoolLit, *NullLit, *ConstRefExpr,
			*QualifiedConstRefExpr, *PreEval, *BinaryExpr, *UnaryExpr, *LenExpr,
			*IndexExpr, *FieldAccessExpr, *RangeExpr, *SliceExpr, *ListLit,
			*MapLit, *StructLit, *InterpStringExpr,
			*Block, *DefineStmt, *ForEachStmt, *IndexAssignStmt, *AppendStmt, *FieldAssignStmt, *IfStmt,
			*MatchStmt, *WhileStmt, *ForStmt, *RepeatStmt, *ReturnStmt,
			*ExitStmt, *ThrowStmt, *DeferStmt, *TryStmt, *ExprStmt, *BreakStmt,
			*ContinueStmt:
		case *MethodDef, *StructDef, *EnumDef, *ImportStmt, *ModuleImportStmt:
			return false
		default:
			reenter()
			return false
		}
		return true
	}
	if n != nil {
		Inspect(n, visit)
	}
	return t
}

// boundNames is every name m binds: its parameters and, anywhere in its body
// outside spawn bodies and func literals, each `def`, for-each variable, catch
// name and match binder.
func boundNames(m *MethodDef) map[string]bool {
	out := map[string]bool{}
	for _, p := range m.Params {
		out[p.Name] = true
	}
	walkStmtTree(m.Body.Stmts, func(s Stmt) {
		switch st := s.(type) {
		case *DefineStmt:
			out[st.VarName] = true
		case *ForEachStmt:
			out[st.VarName] = true
		case *TryStmt:
			out[st.CatchName] = true
		case *MatchStmt:
			for _, arm := range st.Arms {
				if arm.Bind != "" {
					out[arm.Bind] = true
				}
			}
		}
	})
	return out
}
