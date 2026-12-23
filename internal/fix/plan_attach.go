// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import "jennifer-lang.dev/jennifer/internal/parser"

// planAttach rewrites `webapi.install(api, app, guard)` to
// `webapi.attach(app, api)` (M32.17) only where the two provably behave
// alike. install's guard is an entry-program function that reads the Api
// variable live on every request; attach copies the Api it is given. So the
// rewrite needs: the Api argument a variable at top level that nothing assigns
// once the call has run (no later top-level statement, no function, func
// literal or spawn body, no loop around the call); the guard a function whose
// whole body is `return webapi.guard($api, $ctx);` over that variable and used
// nowhere else (install's marking middleware goes with it); and the two
// arguments safe to swap. Any other call is listed for a person.
func planAttach(c *planCtx) ([]Edit, error) {
	args := c.site.Call.Args
	if len(args) != 3 {
		return nil, unplaceable("`%s.%s` takes 3 arguments, this call passes %d", c.p, c.site.Rule.Name, len(args))
	}
	if err := c.attachEquivalent(); err != nil {
		return nil, err
	}
	e, err := c.calleeEdit("attach")
	if err != nil {
		return nil, err
	}
	a0s, a0e, err := c.src.span(args[0])
	if err != nil {
		return nil, err
	}
	a1s, a1e, err := c.src.span(args[1])
	if err != nil {
		return nil, err
	}
	_, a2e, err := c.src.span(args[2])
	if err != nil {
		return nil, err
	}
	if err := c.noComment(a0e, a1s); err != nil {
		return nil, err
	}
	if err := c.noComment(a1e, a2e); err != nil {
		return nil, err
	}
	first, second := c.src.Text[a0s:a0e], c.src.Text[a1s:a1e]
	return []Edit{e, {a0s, a0e, second}, {a1s, a1e, first}, {a1e, a2e, ""}}, nil
}

// attachHint ends every reason planAttach lists a call for.
const attachHint = "; attach copies the Api when it is called, install's guard reads it on every request: check, then rewrite it by hand"

// attachEquivalent reports why the site's install call may behave unlike
// attach, nil when it cannot.
func (c *planCtx) attachEquivalent() error {
	call := c.site.Call
	prog := c.env.Prog
	if prog == nil {
		return unplaceable("the program around the call is not known" + attachHint)
	}
	api, ok := call.Args[0].(*parser.VarExpr)
	if !ok {
		return unplaceable("the Api argument is not a variable" + attachHint)
	}
	if !swapSafe(call.Args[0], call.Args[1]) {
		return unplaceable("swapping the Api and the app would change the order their calls run in; rewrite it by hand")
	}
	ref, ok := call.Args[2].(*parser.ConstRefExpr)
	if !ok {
		return unplaceable("the guard argument is not the name of a function, and attach drops it" + attachHint)
	}
	if !c.plainGuard(prog, ref.Name, api.Name) {
		return unplaceable("the guard function `%s` does more than `return %s.guard($%s, $ctx);`, and attach drops it%s",
			ref.Name, c.p, api.Name, attachHint)
	}
	w := &attachWalk{call: call, ref: ref, guard: ref.Name, name: api.Name, prefix: c.p,
		other: map[*parser.ConstRefExpr]bool{}}
	w.walkProgram(prog)
	switch {
	case !w.found:
		return unplaceable("the call is not a top-level statement outside any loop" + attachHint)
	case w.guardUses > 0:
		return unplaceable("the guard function `%s` is used elsewhere too, and attach drops the request marking install added for it; rewrite it by hand", ref.Name)
	case w.later:
		return unplaceable("`$%s` may be assigned after the call%s", api.Name, attachHint)
	}
	return nil
}

// plainGuard reports whether the top-level function name takes one parameter
// and its body is only `return P.guard($api, $param);`, P the site's prefix.
func (c *planCtx) plainGuard(prog *parser.Program, name, api string) bool {
	for _, m := range prog.Methods {
		if m.Name != name {
			continue
		}
		if len(m.Params) != 1 || m.Body == nil || len(m.Body.Stmts) != 1 {
			return false
		}
		ret, ok := m.Body.Stmts[0].(*parser.ReturnStmt)
		if !ok {
			return false
		}
		g, ok := ret.Value.(*parser.QualifiedCallExpr)
		if !ok || g.Prefix != c.p || g.Callee != "guard" || len(g.Args) != 2 {
			return false
		}
		a, ok := g.Args[0].(*parser.VarExpr)
		if !ok || a.Name != api {
			return false
		}
		x, ok := g.Args[1].(*parser.VarExpr)
		return ok && x.Name == m.Params[0].Name
	}
	return false
}

// attachWalk looks through a program for what may change the Api variable
// after the install call, and for other uses of its guard function.
type attachWalk struct {
	call   *parser.QualifiedCallExpr
	ref    *parser.ConstRefExpr          // the call's guard argument
	other  map[*parser.ConstRefExpr]bool // the guard argument of another install call
	guard  string
	name   string // the Api variable
	prefix string // webapi's namespace

	found     bool // the call is in the top-level statements
	later     bool // an assignment to the variable may run after the call
	guardUses int  // references to the guard other than the call's
}

// walkProgram walks the top-level statements in the order they run, then
// every function body: an assignment in a body may run after the call.
func (w *attachWalk) walkProgram(prog *parser.Program) {
	var bodies []parser.Node
	for _, st := range prog.TopLevel {
		w.walk(st, true, &bodies)
	}
	for _, m := range prog.Methods {
		bodies = append(bodies, m)
	}
	for len(bodies) > 0 {
		n := bodies[0]
		bodies = bodies[1:]
		w.walk(n, false, &bodies)
	}
}

// walk visits n; top marks the top-level statements, where an assignment
// before the call is safe unless a loop runs it again. Func literal and spawn
// bodies are queued as bodies, which run at a time the walk cannot know.
func (w *attachWalk) walk(n parser.Node, top bool, bodies *[]parser.Node) {
	loops := 0
	var visit func(parser.Node) bool
	visit = func(x parser.Node) bool {
		if root := assignedRoot(x); root != "" && root == w.name {
			if !top || w.found || loops > 0 {
				w.later = true
			}
		}
		switch v := x.(type) {
		case *parser.FuncLit:
			if v.Method != nil {
				*bodies = append(*bodies, v.Method)
			}
			return false
		case *parser.SpawnExpr:
			if x != n {
				*bodies = append(*bodies, v)
				return false
			}
		case *parser.WhileStmt, *parser.ForStmt, *parser.ForEachStmt, *parser.RepeatStmt:
			loops++
			// Visit the loop's children here so the count drops after them.
			parser.Inspect(x, func(y parser.Node) bool {
				if y == x {
					return true
				}
				return visit(y)
			})
			loops--
			return false
		case *parser.QualifiedCallExpr:
			if v == w.call {
				if top && loops == 0 {
					w.found = true
				}
			} else if v.Prefix == w.prefix && v.Callee == "install" && len(v.Args) == 3 {
				// Another install with the same guard keeps the marking.
				if r, ok := v.Args[2].(*parser.ConstRefExpr); ok {
					w.other[r] = true
				}
			}
		case *parser.ConstRefExpr:
			if v.Name == w.guard && v != w.ref && !w.other[v] {
				w.guardUses++
			}
		case *parser.CallExpr:
			if v.Callee == w.guard {
				w.guardUses++
			}
		}
		return true
	}
	parser.Inspect(n, visit)
}

// assignedRoot is the variable an assignment statement writes (the root of
// an index or field chain), "" for any other node. A `def` of the name in an
// inner scope counts as well: walking scopes apart is not worth the risk.
func assignedRoot(n parser.Node) string {
	switch s := n.(type) {
	case *parser.AssignStmt:
		return s.VarName
	case *parser.DefineStmt:
		return s.VarName
	case *parser.IndexAssignStmt:
		if s.Target != nil {
			return rootVar(s.Target)
		}
	case *parser.FieldAssignStmt:
		if s.Target != nil {
			return rootVar(s.Target)
		}
	case *parser.AppendStmt:
		return rootVar(s.Target)
	case *parser.ForEachStmt:
		return s.VarName
	}
	return ""
}

// rootVar is the variable at the bottom of an l-value chain.
func rootVar(e parser.Expr) string {
	for {
		switch v := e.(type) {
		case *parser.VarExpr:
			return v.Name
		case *parser.IndexExpr:
			e = v.Target
		case *parser.FieldAccessExpr:
			e = v.Target
		default:
			return ""
		}
	}
}
