// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"
	"strconv"
	"strings"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// checkNullCall (L125) reports a call through a func that may be null and is
// not guarded on that path (M32.35). The callee is a path: a variable `$f`, a
// field chain `$x.cb` / `$x.o.cb`, or one through a literal index `$xs[0].cb`.
// A field may be null when it is func-typed and declared `init null`, or set
// to a literal `null` anywhere in the file (an assignment or a struct
// literal); a variable when it is a func-typed `def`
// without `init` or with a null one, or is assigned `null` or a field or
// variable that may be null. A parameter is never reported unless the
// function itself assigns it null.
//
// Guards are followed through one function, flow-sensitively: `if (P != null)`
// (also `not (P == null)`, and `and` / `or` of such tests), an `if (P == null)`
// branch that returns, throws, exits, breaks, continues or calls a same-file
// function that always throws, after which P is known, and a variable copied
// from a known P. An assignment to P or to a path P lies on forgets it; a loop
// body starts from what holds before the loop minus what the body assigns. A
// spawn body starts from what holds where it is written, a func literal from
// what holds there of the enclosing functions' variables (a global is read
// when the literal runs). A global set to null in any function or literal may
// be null everywhere. A guard in another function is not seen;
// `# lint-disable: L125` covers that.
func checkNullCall(c *checkCtx) {
	n := &nullCall{
		c:         c,
		fieldCand: map[*parser.FieldAccessExpr]bool{},
		noReturn:  map[string]bool{},
		globals:   map[string]bool{},
		globalMay: map[string]bool{},
	}
	n.fieldCandidates()
	n.findNoReturn()
	top := &nfFunc{params: map[string]bool{}, locals: n.globals, may: n.globalMay, global: true}
	n.scanDecls(top, c.prog.TopLevel)
	for changed := true; changed; {
		changed = n.scanMay(top, c.prog.TopLevel)
	}
	// A global set to null inside a function, or a func literal anywhere, may
	// be null in every other one.
	for _, st := range c.prog.TopLevel {
		n.globalNulls(st, nil)
	}
	for _, m := range c.prog.Methods {
		n.globalNulls(m.Body, paramSet(m))
	}
	n.stmts(top, c.prog.TopLevel, nfSet{})
	for _, m := range c.prog.Methods {
		n.function(nil, m, nfSet{})
	}
}

// globalNulls marks a global set to null under node, in a function body or a
// func literal in it, nested ones included; shadow names the parameters of the
// function node is in, which hide a global of the same name (a literal's
// parameter may not share a global's name).
func (n *nullCall) globalNulls(node parser.Node, shadow map[string]bool) {
	if node == nil {
		return
	}
	parser.Inspect(node, func(x parser.Node) bool {
		switch v := x.(type) {
		case *parser.FuncLit:
			if v.Method != nil {
				n.globalNulls(v.Method.Body, shadow)
			}
			return false
		case *parser.AssignStmt:
			if _, isNull := v.Value.(*parser.NullLit); isNull && n.globals[v.VarName] && !shadow[v.VarName] {
				n.globalMay[v.VarName] = true
			}
		}
		return true
	})
}

// paramSet is the set of m's parameter names.
func paramSet(m *parser.MethodDef) map[string]bool {
	o := make(map[string]bool, len(m.Params))
	for _, p := range m.Params {
		o[p.Name] = true
	}
	return o
}

// nfSet holds the paths known not to be null at a point.
type nfSet map[string]bool

func (s nfSet) clone() nfSet {
	o := make(nfSet, len(s))
	for k := range s {
		o[k] = true
	}
	return o
}

func (s nfSet) with(add nfSet) nfSet {
	if len(add) == 0 {
		return s
	}
	o := s.clone()
	for k := range add {
		o[k] = true
	}
	return o
}

func intersect(a, b nfSet) nfSet {
	o := nfSet{}
	for k := range a {
		if b[k] {
			o[k] = true
		}
	}
	return o
}

// kill forgets key and every path through it.
func (s nfSet) kill(key string) {
	if key == "" {
		return
	}
	for k := range s {
		if k == key || strings.HasPrefix(k, key+".") || strings.HasPrefix(k, key+"[") {
			delete(s, k)
		}
	}
}

// assign records that path dst now holds value e: it is known when e is
// not null, and what is known through e's path is known through dst.
func (n *nullCall) assign(f *nfFunc, st nfSet, dst string, e parser.Expr) {
	if dst == "" {
		return
	}
	src := pathKey(e)
	var through []string
	if src != "" {
		for k := range st {
			if strings.HasPrefix(k, src+".") || strings.HasPrefix(k, src+"[") {
				through = append(through, dst+k[len(src):])
			}
		}
	}
	st.kill(dst)
	if e != nil && !n.mayNull(f, e, st) {
		st[dst] = true
	}
	for _, k := range through {
		st[k] = true
	}
}

type nullCall struct {
	c *checkCtx
	// fieldCand marks each access of a func field that may be null.
	fieldCand map[*parser.FieldAccessExpr]bool
	// noReturn names the same-file functions that always throw or exit.
	noReturn  map[string]bool
	globals   map[string]bool
	globalMay map[string]bool
}

// nfFunc is one function body being followed: its parameters, its locals and
// which of them may hold null, and the function it is written in (a func
// literal or spawn body), nil for a top-level function.
type nfFunc struct {
	params map[string]bool
	locals map[string]bool
	may    map[string]bool
	outer  *nfFunc
	global bool // the top-level statements, whose locals are the globals
}

// varMay reports whether variable name may hold null where f reads it.
func (n *nullCall) varMay(f *nfFunc, name string) bool {
	for ; f != nil; f = f.outer {
		if f.params[name] || f.locals[name] {
			return f.may[name]
		}
	}
	return n.globalMay[name]
}

// mayNull reports whether e may be null in state st.
func (n *nullCall) mayNull(f *nfFunc, e parser.Expr, st nfSet) bool {
	switch x := e.(type) {
	case *parser.NullLit:
		return true
	case *parser.VarExpr:
		return !st["$"+x.Name] && n.varMay(f, x.Name)
	case *parser.FieldAccessExpr:
		if k := pathKey(x); k != "" && st[k] {
			return false
		}
		return n.fieldCand[x]
	}
	return false
}

// pathKey renders a guardable callee path, "" for any other expression.
func pathKey(e parser.Expr) string {
	switch x := e.(type) {
	case *parser.VarExpr:
		return "$" + x.Name
	case *parser.FieldAccessExpr:
		if t := pathKey(x.Target); t != "" {
			return t + "." + x.Field
		}
	case *parser.IndexExpr:
		t := pathKey(x.Target)
		if t == "" {
			return ""
		}
		switch i := x.Index.(type) {
		case *parser.IntLit:
			return t + "[" + strconv.FormatInt(i.Value, 10) + "]"
		case *parser.StringLit:
			return t + "[" + strconv.Quote(i.Value) + "]"
		}
	}
	return ""
}

// fieldCandidates marks every access of a func-typed field that may be null:
// declared `init null`, or set to a literal null somewhere in the file. A
// field without `init` is not: every literal of a user or deck struct names
// it, so only a zero value (`def x as T;`) leaves it null, and the modules
// that keep such a field guard it with a flag of their own (`hasLimiter`).
func (n *nullCall) fieldCandidates() {
	nulled := map[string]bool{}
	w := walker{
		stmt: func(s parser.Stmt) {
			if fa, ok := s.(*parser.FieldAssignStmt); ok {
				if _, isNull := fa.Value.(*parser.NullLit); isNull {
					nulled[fa.Target.Field] = true
				}
			}
		},
		expr: func(e parser.Expr) {
			if lit, ok := e.(*parser.StructLit); ok {
				for _, f := range lit.Fields {
					if _, isNull := f.Expr.(*parser.NullLit); isNull {
						nulled[f.Name] = true
					}
				}
			}
		},
	}
	w.program(n.c.prog)
	typedWalk(n.c, nil, func(t *typer, e parser.Expr, resolve func(string) *binding) {
		fa, ok := e.(*parser.FieldAccessExpr)
		if !ok {
			return
		}
		st, ok := t.typeOf(fa.Target, resolve)
		if !ok {
			return
		}
		fields, _ := t.fieldsOf(st)
		for _, f := range fields {
			if f.Name != fa.Field || f.Type.Kind != types.TypeFunc {
				continue
			}
			_, nullDefault := f.Default.(*parser.NullLit)
			if nullDefault || nulled[f.Name] {
				n.fieldCand[fa] = true
			}
		}
	})
}

// findNoReturn records the same-file functions every path of which ends in a
// throw or an exit (a `fail(message)` helper), so a guard calling one ends its
// branch.
func (n *nullCall) findNoReturn() {
	for changed := true; changed; {
		changed = false
		for _, m := range n.c.prog.Methods {
			if !n.noReturn[m.Name] && m.Body != nil && n.alwaysThrows(m.Body.Stmts) {
				n.noReturn[m.Name] = true
				changed = true
			}
		}
	}
}

func (n *nullCall) alwaysThrows(ss []parser.Stmt) bool {
	if len(ss) == 0 {
		return false
	}
	switch s := ss[len(ss)-1].(type) {
	case *parser.ThrowStmt, *parser.ExitStmt:
		return true
	case *parser.ExprStmt:
		call, ok := s.Expr.(*parser.CallExpr)
		return ok && n.noReturn[call.Callee]
	case *parser.IfStmt:
		if s.Else == nil || !n.alwaysThrows(stmtsOf(s.Then)) || !n.alwaysThrows(s.Else.Stmts) {
			return false
		}
		for _, b := range s.ElseIfBodies {
			if !n.alwaysThrows(stmtsOf(b)) {
				return false
			}
		}
		return true
	}
	return false
}

// scanDecls collects the names a function body declares (not those of the
// func literals and spawn bodies in it, which are functions of their own).
func (n *nullCall) scanDecls(f *nfFunc, ss []parser.Stmt) {
	flatStmts(ss, func(s parser.Stmt) {
		switch d := s.(type) {
		case *parser.DefineStmt:
			f.locals[d.VarName] = true
		case *parser.ForEachStmt:
			f.locals[d.VarName] = true
		}
	})
}

// scanMay marks the variables of f that may hold null: a func `def` with no
// or a null initializer, or a variable given null or a value that may be null.
// It reports whether it marked one, so the caller repeats it to a fixpoint.
func (n *nullCall) scanMay(f *nfFunc, ss []parser.Stmt) bool {
	changed := false
	mark := func(name string, e parser.Expr) {
		if f.may[name] || !(f.locals[name] || f.params[name]) {
			return
		}
		if e == nil || n.mayNull(f, e, nfSet{}) {
			f.may[name] = true
			changed = true
		}
	}
	flatStmts(ss, func(s parser.Stmt) {
		switch d := s.(type) {
		case *parser.DefineStmt:
			if d.VarType.Kind == types.TypeFunc {
				mark(d.VarName, d.InitExpr)
			}
		case *parser.AssignStmt:
			mark(d.VarName, d.Value)
		}
	})
	return changed
}

// flatStmts calls onStmt on every statement of ss and the blocks under it,
// not descending into func literals or spawn bodies.
func flatStmts(ss []parser.Stmt, onStmt func(parser.Stmt)) {
	for _, s := range ss {
		if s == nil {
			continue
		}
		onStmt(s)
		for _, b := range childBlocks(s) {
			flatStmts(stmtsOf(b), onStmt)
		}
	}
}

func stmtsOf(b *parser.Block) []parser.Stmt {
	if b == nil {
		return nil
	}
	return b.Stmts
}

// childBlocks lists the statement blocks directly under s.
func childBlocks(s parser.Stmt) []*parser.Block {
	switch x := s.(type) {
	case *parser.IfStmt:
		return append(append([]*parser.Block{x.Then}, x.ElseIfBodies...), x.Else)
	case *parser.WhileStmt:
		return []*parser.Block{x.Body}
	case *parser.ForStmt:
		out := []*parser.Block{x.Body}
		if x.Init != nil {
			out = append(out, &parser.Block{Stmts: []parser.Stmt{x.Init}})
		}
		if x.Step != nil {
			out = append(out, &parser.Block{Stmts: []parser.Stmt{x.Step}})
		}
		return out
	case *parser.ForEachStmt:
		return []*parser.Block{x.Body}
	case *parser.RepeatStmt:
		return []*parser.Block{x.Body}
	case *parser.TryStmt:
		return []*parser.Block{x.Body, x.CatchBody}
	case *parser.MatchStmt:
		out := []*parser.Block{x.Else}
		for i := range x.Arms {
			out = append(out, x.Arms[i].Body)
		}
		return out
	}
	return nil
}

// assignedKeys lists the paths a statement list writes, at any depth.
func (n *nullCall) assignedKeys(ss []parser.Stmt) []string {
	var keys []string
	flatStmts(ss, func(s parser.Stmt) {
		switch x := s.(type) {
		case *parser.DefineStmt:
			keys = append(keys, "$"+x.VarName)
		case *parser.AssignStmt:
			keys = append(keys, "$"+x.VarName)
		case *parser.ForEachStmt:
			keys = append(keys, "$"+x.VarName)
		case *parser.FieldAssignStmt:
			keys = append(keys, writtenRoot(x.Target))
		case *parser.IndexAssignStmt:
			keys = append(keys, writtenRoot(x.Target.Target))
		case *parser.AppendStmt:
			keys = append(keys, writtenRoot(x.Target))
		}
	})
	return keys
}

// writtenRoot is the longest guardable path under a write target: the path
// itself, else the variable it starts from.
func writtenRoot(e parser.Expr) string {
	for e != nil {
		if k := pathKey(e); k != "" {
			return k
		}
		switch x := e.(type) {
		case *parser.FieldAccessExpr:
			e = x.Target
		case *parser.IndexExpr:
			e = x.Target
		default:
			return ""
		}
	}
	return ""
}

func (n *nullCall) minus(st nfSet, keys []string) nfSet {
	o := st.clone()
	for _, k := range keys {
		o.kill(k)
	}
	return o
}

// function follows a method or func literal from entry.
func (n *nullCall) function(outer *nfFunc, m *parser.MethodDef, entry nfSet) {
	f := &nfFunc{params: map[string]bool{}, locals: map[string]bool{}, may: map[string]bool{}, outer: outer}
	st := entry.clone()
	for _, p := range m.Params {
		f.params[p.Name] = true
		st.kill("$" + p.Name)
	}
	if m.Body == nil {
		return
	}
	n.body(f, m.Body.Stmts, st)
}

func (n *nullCall) body(f *nfFunc, ss []parser.Stmt, st nfSet) {
	n.scanDecls(f, ss)
	for changed := true; changed; {
		changed = n.scanMay(f, ss)
	}
	n.stmts(f, ss, st)
}

func (n *nullCall) block(f *nfFunc, b *parser.Block, st nfSet) (nfSet, bool) {
	if b == nil {
		return st, false
	}
	return n.stmts(f, b.Stmts, st.clone())
}

// stmts follows a statement list from st; it reports the state after it and
// whether every path through it ends (return, throw, exit, break, continue).
func (n *nullCall) stmts(f *nfFunc, ss []parser.Stmt, st nfSet) (nfSet, bool) {
	for _, s := range ss {
		var ends bool
		st, ends = n.stmt(f, s, st)
		if ends {
			return st, true
		}
	}
	return st, false
}

func (n *nullCall) stmt(f *nfFunc, s parser.Stmt, st nfSet) (nfSet, bool) {
	switch x := s.(type) {
	case *parser.DefineStmt:
		n.expr(f, x.InitExpr, st)
		st.kill("$" + x.VarName)
		if x.InitExpr != nil {
			n.assign(f, st, "$"+x.VarName, x.InitExpr)
		}
	case *parser.AssignStmt:
		n.expr(f, x.Value, st)
		n.assign(f, st, "$"+x.VarName, x.Value)
	case *parser.FieldAssignStmt:
		n.expr(f, x.Target.Target, st)
		n.expr(f, x.Value, st)
		if k := pathKey(x.Target); k != "" {
			n.assign(f, st, k, x.Value)
		} else {
			st.kill(writtenRoot(x.Target))
		}
	case *parser.IndexAssignStmt:
		n.expr(f, x.Target, st)
		n.expr(f, x.Value, st)
		st.kill(writtenRoot(x.Target.Target))
	case *parser.AppendStmt:
		n.expr(f, x.Target, st)
		n.expr(f, x.Value, st)
		st.kill(writtenRoot(x.Target))
	case *parser.IfStmt:
		return n.ifStmt(f, x, st)
	case *parser.WhileStmt:
		base := n.minus(st, n.assignedKeys(stmtsOf(x.Body)))
		n.expr(f, x.Cond, base)
		yes, _ := n.cond(x.Cond)
		n.block(f, x.Body, base.with(yes))
		return base, false
	case *parser.ForStmt:
		if x.Init != nil {
			st, _ = n.stmt(f, x.Init, st)
		}
		loop := append([]parser.Stmt{}, stmtsOf(x.Body)...)
		if x.Step != nil {
			loop = append(loop, x.Step)
		}
		base := n.minus(st, n.assignedKeys(loop))
		n.expr(f, x.Cond, base)
		yes, _ := n.cond(x.Cond)
		n.stmts(f, loop, base.with(yes))
		return base, false
	case *parser.ForEachStmt:
		n.expr(f, x.Coll, st)
		base := n.minus(st, append(n.assignedKeys(stmtsOf(x.Body)), "$"+x.VarName))
		n.block(f, x.Body, base)
		return base, false
	case *parser.RepeatStmt:
		base := n.minus(st, n.assignedKeys(stmtsOf(x.Body)))
		out, _ := n.block(f, x.Body, base)
		n.expr(f, x.Cond, out)
		return base, false
	case *parser.ReturnStmt:
		n.expr(f, x.Value, st)
		return st, true
	case *parser.ThrowStmt:
		n.expr(f, x.Value, st)
		return st, true
	case *parser.ExitStmt:
		n.expr(f, x.Code, st)
		return st, true
	case *parser.BreakStmt, *parser.ContinueStmt:
		return st, true
	case *parser.DeferStmt:
		n.expr(f, x.Call, st)
	case *parser.TryStmt:
		body := stmtsOf(x.Body)
		out, ends := n.stmts(f, body, st.clone())
		cout, cends := n.block(f, x.CatchBody, n.minus(st, n.assignedKeys(body)))
		switch {
		case ends && cends:
			return st, true
		case ends:
			return cout, false
		case cends:
			return out, false
		}
		return intersect(out, cout), false
	case *parser.MatchStmt:
		n.expr(f, x.Subject, st)
		var outs []nfSet
		for i := range x.Arms {
			for _, v := range x.Arms[i].Values {
				n.expr(f, v, st)
			}
			if o, ends := n.block(f, x.Arms[i].Body, st); !ends {
				outs = append(outs, o)
			}
		}
		if x.Else != nil {
			if o, ends := n.block(f, x.Else, st); !ends {
				outs = append(outs, o)
			}
		} else {
			outs = append(outs, st)
		}
		if len(outs) == 0 {
			return st, true
		}
		return intersectAll(outs), false
	case *parser.ExprStmt:
		n.expr(f, x.Expr, st)
		if call, ok := x.Expr.(*parser.CallExpr); ok && n.noReturn[call.Callee] {
			return st, true
		}
	}
	return st, false
}

func intersectAll(sets []nfSet) nfSet {
	o := sets[0]
	for _, s := range sets[1:] {
		o = intersect(o, s)
	}
	return o
}

func (n *nullCall) ifStmt(f *nfFunc, x *parser.IfStmt, st nfSet) (nfSet, bool) {
	var outs []nfSet
	branch := func(b *parser.Block, entry nfSet) {
		if o, ends := n.block(f, b, entry); !ends {
			outs = append(outs, o)
		}
	}
	n.expr(f, x.Cond, st)
	yes, no := n.cond(x.Cond)
	branch(x.Then, st.with(yes))
	rest := st.with(no)
	for i, c := range x.ElseIfs {
		n.expr(f, c, rest)
		yes, no := n.cond(c)
		branch(x.ElseIfBodies[i], rest.with(yes))
		rest = rest.with(no)
	}
	if x.Else != nil {
		branch(x.Else, rest)
	} else {
		outs = append(outs, rest)
	}
	if len(outs) == 0 {
		return st, true
	}
	return intersectAll(outs), false
}

// cond returns the paths known not null when e is true and when it is false.
func (n *nullCall) cond(e parser.Expr) (nfSet, nfSet) {
	switch x := e.(type) {
	case *parser.BinaryExpr:
		switch x.Op {
		case parser.OpEq, parser.OpNeq:
			k := nullTested(x)
			if k == "" {
				return nil, nil
			}
			if x.Op == parser.OpNeq {
				return nfSet{k: true}, nil
			}
			return nil, nfSet{k: true}
		case parser.OpAnd:
			ly, ln := n.cond(x.Left)
			ry, rn := n.cond(x.Right)
			return nfSet{}.with(ly).with(ry), intersect(ln, rn)
		case parser.OpOr:
			ly, ln := n.cond(x.Left)
			ry, rn := n.cond(x.Right)
			return intersect(ly, ry), nfSet{}.with(ln).with(rn)
		}
	case *parser.UnaryExpr:
		if x.Op == parser.OpNot {
			y, no := n.cond(x.Operand)
			return no, y
		}
	}
	return nil, nil
}

// nullTested is the path a `P == null` / `P != null` test compares, else "".
func nullTested(x *parser.BinaryExpr) string {
	if _, ok := x.Right.(*parser.NullLit); ok {
		return pathKey(x.Left)
	}
	if _, ok := x.Left.(*parser.NullLit); ok {
		return pathKey(x.Right)
	}
	return ""
}

// expr checks the calls in e against st.
func (n *nullCall) expr(f *nfFunc, e parser.Expr, st nfSet) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *parser.CallValueExpr:
		n.checkCall(f, x, st)
		n.expr(f, x.Callee, st)
		for _, a := range x.Args {
			n.expr(f, a, st)
		}
	case *parser.BinaryExpr:
		n.expr(f, x.Left, st)
		switch x.Op {
		case parser.OpAnd:
			yes, _ := n.cond(x.Left)
			n.expr(f, x.Right, st.with(yes))
		case parser.OpOr:
			_, no := n.cond(x.Left)
			n.expr(f, x.Right, st.with(no))
		default:
			n.expr(f, x.Right, st)
		}
	case *parser.UnaryExpr:
		n.expr(f, x.Operand, st)
	case *parser.FuncLit:
		// The literal's body runs later and reads a global as it is then: only
		// what is known of the enclosing functions' variables carries in.
		n.function(f, x.Method, n.withoutGlobals(f, st))
	case *parser.SpawnExpr:
		n.body(&nfFunc{params: map[string]bool{}, locals: map[string]bool{}, may: map[string]bool{}, outer: f}, x.Body, st.clone())
	case *parser.ListLit:
		for _, el := range x.Elements {
			n.expr(f, el, st)
		}
	case *parser.InterpStringExpr:
		for i := range x.Parts {
			n.expr(f, x.Parts[i].Expr, st)
		}
	case *parser.MapLit:
		for i := range x.Keys {
			n.expr(f, x.Keys[i], st)
			n.expr(f, x.Values[i], st)
		}
	case *parser.StructLit:
		for _, fl := range x.Fields {
			n.expr(f, fl.Expr, st)
		}
	case *parser.IndexExpr:
		n.expr(f, x.Target, st)
		n.expr(f, x.Index, st)
	case *parser.SliceExpr:
		n.expr(f, x.Target, st)
		n.expr(f, x.Lo, st)
		n.expr(f, x.Hi, st)
	case *parser.RangeExpr:
		n.expr(f, x.Lo, st)
		n.expr(f, x.Hi, st)
	case *parser.FieldAccessExpr:
		n.expr(f, x.Target, st)
	case *parser.CallExpr:
		for _, a := range x.Args {
			n.expr(f, a, st)
		}
	case *parser.QualifiedCallExpr:
		for _, a := range x.Args {
			n.expr(f, a, st)
		}
	case *parser.LenExpr:
		n.expr(f, x.Operand, st)
	}
}

// withoutGlobals is st without the paths that start from a global, where f
// reads it (no parameter or local of f or the functions around it hides it).
func (n *nullCall) withoutGlobals(f *nfFunc, st nfSet) nfSet {
	o := nfSet{}
	for k := range st {
		name := strings.TrimPrefix(k, "$")
		if i := strings.IndexAny(name, ".["); i >= 0 {
			name = name[:i]
		}
		if n.isLocal(f, name) {
			o[k] = true
		}
	}
	return o
}

// isLocal reports whether name is a parameter or local of f or a function f
// is written in, rather than a global.
func (n *nullCall) isLocal(f *nfFunc, name string) bool {
	for ; f != nil; f = f.outer {
		if !f.global && (f.params[name] || f.locals[name]) {
			return true
		}
	}
	return false
}

// checkCall reports a call through a path that may be null and is not known
// not to be at this point.
func (n *nullCall) checkCall(f *nfFunc, call *parser.CallValueExpr, st nfSet) {
	k := pathKey(call.Callee)
	if k == "" || st[k] || !n.mayNull(f, call.Callee, st) {
		return
	}
	n.c.report("L125", call.Callee, fmt.Sprintf("`%s` may be null here: guard the call with `if (%s != null)`, or return or throw first when it is null", k, k))
}
