// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	iolib "jennifer-lang.dev/jennifer/internal/lib/io"

	"jennifer-lang.dev/jennifer/internal/capabilities"
	"jennifer-lang.dev/jennifer/internal/fix"
	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/libsig"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/reqcheck"
	"jennifer-lang.dev/jennifer/internal/types"
)

// checkUnusedLocal (L101) flags a local `def` binding that is never read.
// It reuses the shared scope walk: a binding is reportable only when it is a
// local `def` (not a param, for-each iterator, catch var, or global) and is
// not declared inside a spawn body (spawn-local declarations are not
// reported). A read
// anywhere - including inside a spawn body that captured the enclosing scope
// - marks the binding used, so outer locals used only from a spawn are not
// falsely flagged.
func checkUnusedLocal(c *checkCtx) {
	s := &scoped{}
	s.onPop = func(f *sframe) {
		for _, b := range f.order {
			if !b.reportable || b.used {
				continue
			}
			noun := "local"
			if d, ok := b.def.(*parser.DefineStmt); ok && d.IsConst {
				noun = "constant"
			}
			c.report("L101", b.def, fmt.Sprintf("%s `%s` is declared but never used", noun, b.name))
		}
	}
	s.program(c.prog)
}

// checkUnusedImport (L106) flags a `use LIB [as ALIAS];` or `import "x.j" [as
// NAME];` whose namespace prefix is never referenced - in a call (`LIB.fn()`), a
// constant (`LIB.CONST`), a namespaced struct / enum value (`LIB.Type{...}`), or
// a type annotation (`def x as LIB.Type`, a param, or a struct field). Dead
// imports are the module analogue of L101's unused locals. Includes are spliced
// before this runs, so an import used only inside an `include`d part is seen. A
// vendored-deck import (`import "@scope/pkg/"`) is skipped: its namespace
// derivation (deck name vs file stem) is subtle enough that flagging it risks a
// false positive.
func checkUnusedImport(c *checkCtx) {
	if len(c.prog.Imports) == 0 && len(c.prog.ModuleImports) == 0 {
		return
	}
	used := map[string]bool{}
	usedType := map[string]bool{}
	var markType func(t types.Type)
	markType = func(t types.Type) {
		if t.StructNS != "" {
			used[t.StructNS] = true
			usedType[t.StructNS] = true
		}
		if t.Element != nil {
			markType(*t.Element)
		}
		if t.KeyType != nil {
			markType(*t.KeyType)
		}
		if t.ValType != nil {
			markType(*t.ValType)
		}
		if t.Sig != nil {
			for _, p := range t.Sig.Params {
				markType(p)
			}
			if t.Sig.Result != nil {
				markType(*t.Sig.Result)
			}
		}
	}
	markFunc := func(m *parser.MethodDef) {
		for _, p := range m.Params {
			markType(p.Type)
		}
		if m.ReturnType != nil {
			markType(*m.ReturnType)
		}
	}
	w := walker{
		stmt: func(s parser.Stmt) {
			if d, ok := s.(*parser.DefineStmt); ok {
				markType(d.VarType)
			}
		},
		expr: func(e parser.Expr) {
			switch n := e.(type) {
			case *parser.CallExpr:
				for _, ta := range n.TypeArgs {
					markType(ta)
				}
			case *parser.QualifiedCallExpr:
				used[n.Prefix] = true
				for _, ta := range n.TypeArgs {
					markType(ta)
				}
			case *parser.QualifiedConstRefExpr:
				used[n.Prefix] = true
			case *parser.StructLit:
				if n.NS != "" {
					used[n.NS] = true
				}
			case *parser.FuncLit:
				markFunc(n.Method)
			}
		},
	}
	w.program(c.prog)
	// Types that don't sit inside a statement body: method params and return
	// types, struct fields, and enum-variant payload fields.
	for _, m := range c.prog.Methods {
		markFunc(m)
	}
	for _, sd := range c.prog.Structs {
		for _, f := range sd.Fields {
			markType(f.Type)
		}
	}
	for _, ed := range c.prog.Enums {
		for _, v := range ed.Variants {
			for _, f := range v.Fields {
				markType(f.Type)
			}
		}
	}

	for _, im := range c.prog.Imports {
		prefix, form := im.Name, "use "+im.Name
		if im.AsName != "" {
			prefix, form = im.AsName, "use "+im.Name+" as "+im.AsName
		}
		if !used[prefix] {
			c.report("L106", im, fmt.Sprintf("unused import: `%s` - the `%s` namespace is never referenced", form, prefix))
		}
	}
	for _, mi := range c.prog.ModuleImports {
		prefix, ok := moduleImportPrefix(mi)
		if !ok {
			continue
		}
		// A type may name the module by its file stem under another alias.
		stem, _ := moduleImportPrefix(&parser.ModuleImportStmt{Path: mi.Path})
		if !used[prefix] && !usedType[stem] {
			c.report("L106", mi, fmt.Sprintf("unused import: `import %q` - the `%s` namespace is never referenced", mi.Path, prefix))
		}
	}
}

// bundledStems maps each prefix bound to a bundled module (an import by bare
// name that resolved to the system module directory) to the module's stem.
func bundledStems(c *checkCtx) map[string]string {
	out := map[string]string{}
	for _, mi := range c.prog.ModuleImports {
		stem, ok := bareModuleStem(mi.Path)
		if !ok {
			continue
		}
		if prefix, ok := moduleImportPrefix(mi); ok && c.cfg.Bundled[prefix] {
			out[prefix] = stem
		}
	}
	return out
}

// bareModuleStem returns the file stem of an import by bare name
// (`import "kvstore.j"`), the form that finds a bundled module; a path with
// a directory, a relative path or a deck import is no bundled module.
func bareModuleStem(path string) (string, bool) {
	if strings.ContainsAny(path, "/\\") || strings.HasPrefix(path, "@") || !strings.HasSuffix(path, ".j") {
		return "", false
	}
	stem := strings.TrimSuffix(path, ".j")
	return stem, stem != ""
}

// moduleImportPrefix returns the namespace an `import` binds and whether the
// linter can determine it safely. The aliased form is exact; the bare form's
// prefix is the file stem; the vendored-deck form (`@scope/pkg/`) is left
// undetermined (ok == false) so it is never flagged on a guess.
func moduleImportPrefix(mi *parser.ModuleImportStmt) (string, bool) {
	if mi.AsName != "" {
		return mi.AsName, true
	}
	if strings.HasPrefix(mi.Path, "@") {
		return "", false
	}
	base := mi.Path
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSuffix(base, ".j")
	if base == "" {
		return "", false
	}
	return base, true
}

// checkDeadCode (L102) flags the first statement made unreachable by a
// preceding terminator (return / throw / exit / break / continue) in the same
// statement list. Reported once per list; nested lists are visited on their
// own.
func checkDeadCode(c *checkCtx) {
	w := walker{list: func(ss []parser.Stmt) {
		for i := 0; i+1 < len(ss); i++ {
			if name, ok := terminatorName(ss[i]); ok {
				c.report("L102", ss[i+1], fmt.Sprintf("unreachable code after `%s`", name))
				return
			}
		}
	}}
	w.program(c.prog)
}

// terminatorName reports whether s unconditionally ends its statement list,
// and the keyword to name in the diagnostic.
func terminatorName(s parser.Stmt) (string, bool) {
	switch s.(type) {
	case *parser.ReturnStmt:
		return "return", true
	case *parser.ThrowStmt:
		return "throw", true
	case *parser.ExitStmt:
		return "exit", true
	case *parser.BreakStmt:
		return "break", true
	case *parser.ContinueStmt:
		return "continue", true
	}
	return "", false
}

// checkEmptyCatch (L103) flags a catch block with no body: the handler
// receives the error and discards it silently. Anchored at the catch
// introducer.
func checkEmptyCatch(c *checkCtx) {
	w := walker{stmt: func(st parser.Stmt) {
		t, ok := st.(*parser.TryStmt)
		if !ok {
			return
		}
		if t.CatchBody == nil || len(t.CatchBody.Stmts) == 0 {
			c.reportAt("L103", t.CatchFile, t.CatchLine, t.CatchCol,
				fmt.Sprintf("empty catch block silently discards the error `%s`", t.CatchName))
		}
	}}
	w.program(c.prog)
}

// checkThrowNonError (L104) flags a throw whose value is not statically an
// Error-shaped struct. A catch handler reads `$e.kind` / `$e.message`, so
// user code throws `Error` or a struct of its own that has both as `string`
// fields (an error carrying more, such as an HTTP status: `throw
// HttpError{kind: "api", message: "...", status: 404}`); a bare value (`throw
// "boom"`) breaks that contract. A literal or a `$var` of such a struct passes, a
// call to a function that always returns one passes (errorReturningFuncs), as
// does any expression the typer types as one; everything else is flagged.
func checkThrowNonError(c *checkCtx) {
	shaped := errorShapedIn(c)
	errFns := errorReturningFuncs(c.prog, shaped)
	typedWalk(c, func(t *typer, st parser.Stmt, resolve func(string) *binding) {
		th, ok := st.(*parser.ThrowStmt)
		if !ok || throwsError(th.Value, resolve, errFns, shaped) || callDeclaresError(c, th.Value, shaped) {
			return
		}
		anchor := parser.Node(th)
		if th.Value != nil {
			anchor = th.Value
			if ty, ok := t.typeOf(th.Value, resolve); ok && ty.Kind == types.TypeStruct && shaped(ty.StructNS, ty.StructName, nil) {
				return
			}
		}
		c.report("L104", anchor,
			"throw of a non-Error value; throw an `Error` (or a struct with `kind` and `message` string fields) so catch handlers can rely on them")
	}, nil)
}

// callDeclaresError reports whether e is a call to a function whose declared
// return type (`func f() as T`, checked by the interpreter on every return) is
// an Error-shaped struct: a function of this file, or an exported function of a
// loaded imported module (`throw s3.errorOf($r);`). A module's own struct type
// is judged as that module's export; a type the module names through its own
// imports cannot be resolved here and does not pass. A function this file does
// not define passes: L107 reports the call, or, in an include fragment, the
// file that includes it judges the throw.
func callDeclaresError(c *checkCtx, e parser.Expr, shaped errorShape) bool {
	switch n := e.(type) {
	case *parser.CallExpr:
		for _, m := range c.prog.Methods {
			if m.Name == n.Callee {
				rt := m.ReturnType
				if rt != nil && rt.Kind == types.TypeVar {
					return true // the type of an argument, not known here
				}
				return rt != nil && rt.Kind == types.TypeStruct && shaped(rt.StructNS, rt.StructName, nil)
			}
		}
		return true
	case *parser.QualifiedCallExpr:
		mod := c.cfg.Modules[n.Prefix]
		if mod == nil {
			return false
		}
		m := exportedMethod(mod, n.Callee)
		if m == nil || m.ReturnType == nil || m.ReturnType.Kind != types.TypeStruct {
			return false
		}
		if m.ReturnType.StructNS != "" {
			return false
		}
		if m.ReturnType.StructName == "Error" {
			return true // the built-in struct, which no module declares
		}
		return shaped(n.Prefix, m.ReturnType.StructName, nil)
	}
	return false
}

// errorShape decides whether a struct, named by its namespace ("" for this
// file) and name, is Error-shaped. lit is the literal being thrown, or nil.
type errorShape func(ns, name string, lit *parser.StructLit) bool

// errorShapedIn is the errorShape of a lint run: `Error` itself, a struct of
// this file or of a loaded imported module that has `kind` and `message`
// fields of type string, or a library's error struct (`net.NetError`). A module that did not load cannot be looked into, so
// a literal of one of its structs passes when it names `kind` and `message`
// (a literal of a module struct names every field), and a variable of one
// does not.
func errorShapedIn(c *checkCtx) errorShape {
	return func(ns, name string, lit *parser.StructLit) bool {
		if ns == "" && name == "Error" {
			return true
		}
		var sd *parser.StructDef
		if ns == "" {
			for _, d := range c.prog.Structs {
				if d.Name == name {
					sd = d
				}
			}
		} else if mod := c.cfg.Modules[ns]; mod != nil {
			sd = exportedStruct(mod, name)
		} else if libsig.IsErrorStruct(ns, name) {
			return true
		} else if lit != nil && importsModuleAs(c.prog, ns) {
			return litNames(lit, "kind") && litNames(lit, "message")
		}
		return sd != nil && hasStringField(sd, "kind") && hasStringField(sd, "message")
	}
}

// importsModuleAs reports whether prefix is the alias of a module import (not
// a library, and not an enum of this file, whose `Enum.Variant{...}` literal
// parses like a module struct literal).
func importsModuleAs(prog *parser.Program, prefix string) bool {
	for _, mi := range prog.ModuleImports {
		if p, ok := moduleImportPrefix(mi); ok && p == prefix {
			return true
		}
	}
	return false
}

// hasStringField reports whether a struct declares field name as a string.
func hasStringField(sd *parser.StructDef, name string) bool {
	for _, f := range sd.Fields {
		if f.Name == name {
			return f.Type.Kind == types.TypeString
		}
	}
	return false
}

// litNames reports whether a struct literal sets field name.
func litNames(lit *parser.StructLit, name string) bool {
	for _, f := range lit.Fields {
		if f.Name == name {
			return true
		}
	}
	return false
}

// throwsError reports whether e is statically known to be an Error-shaped
// value.
func throwsError(e parser.Expr, resolve func(string) *binding, errFns map[string]bool, shaped errorShape) bool {
	switch n := e.(type) {
	case *parser.StructLit:
		return n.Enum == "" && shaped(n.NS, n.Name, n)
	case *parser.VarExpr:
		b := resolve(n.Name)
		if b != nil && b.caught {
			// rethrowing what a catch received passes on whatever was thrown
			return true
		}
		return b != nil && b.typ.Kind == types.TypeStruct && shaped(b.typ.StructNS, b.typ.StructName, nil)
	case *parser.CallExpr:
		return errFns[n.Callee]
	}
	return false
}

// errorReturningFuncs finds the top-level functions that always return an
// Error-shaped value: every `return` (outside a spawn body) yields such a
// literal, a variable or parameter of such a type, or a call to another such function, and
// the body cannot fall off its end (which would return null). Calls are
// resolved as a greatest fixpoint, so mutually recursive helpers qualify.
func errorReturningFuncs(prog *parser.Program, shaped errorShape) map[string]bool {
	type summary struct {
		ok    bool
		calls []string
	}
	sums := map[string]*summary{}
	for _, m := range prog.Methods {
		sum := &summary{ok: endsWithoutFallthrough(m.Body)}
		s := &scoped{}
		s.onStmt = func(st parser.Stmt, resolve func(string) *binding) {
			r, isRet := st.(*parser.ReturnStmt)
			if !isRet || s.spawnDepth > 0 || !sum.ok {
				return
			}
			if call, isCall := r.Value.(*parser.CallExpr); isCall {
				sum.calls = append(sum.calls, call.Callee)
				return
			}
			sum.ok = r.Value != nil && throwsError(r.Value, resolve, nil, shaped)
		}
		s.push(true)
		s.method(m)
		s.pop()
		sums[m.Name] = sum
	}
	set := map[string]bool{}
	for name, sum := range sums {
		if sum.ok {
			set[name] = true
		}
	}
	// Greatest fixpoint over the `return f();` edges: drop a function that
	// returns a call to one outside the set, then recheck only its callers (a
	// worklist; rescanning the whole set per round was quadratic on a chain).
	callers := map[string][]string{}
	var work []string
	for name := range set {
		for _, callee := range sums[name].calls {
			callers[callee] = append(callers[callee], name)
		}
	}
	for name := range set {
		for _, callee := range sums[name].calls {
			if !set[callee] {
				work = append(work, name)
				break
			}
		}
	}
	for _, name := range work {
		delete(set, name)
	}
	for len(work) > 0 {
		gone := work[len(work)-1]
		work = work[:len(work)-1]
		for _, c := range callers[gone] {
			if set[c] {
				delete(set, c)
				work = append(work, c)
			}
		}
	}
	return set
}

// endsWithoutFallthrough reports whether a block always leaves through a
// `return` or `throw` rather than running off its end: its last statement is
// one, or an if/else (with an `else`) or a try/catch whose every branch is.
func endsWithoutFallthrough(b *parser.Block) bool {
	if b == nil || len(b.Stmts) == 0 {
		return false
	}
	switch n := b.Stmts[len(b.Stmts)-1].(type) {
	case *parser.ReturnStmt, *parser.ThrowStmt:
		return true
	case *parser.IfStmt:
		if n.Else == nil || !endsWithoutFallthrough(n.Then) || !endsWithoutFallthrough(n.Else) {
			return false
		}
		for _, body := range n.ElseIfBodies {
			if !endsWithoutFallthrough(body) {
				return false
			}
		}
		return true
	case *parser.TryStmt:
		return endsWithoutFallthrough(n.Body) && endsWithoutFallthrough(n.CatchBody)
	}
	return false
}

// checkMethodTooLong (L201) flags a method whose body exceeds the statement
// threshold - the "one concern per method" heuristic from the style guide.
func checkMethodTooLong(c *checkCtx) {
	for _, m := range c.prog.Methods {
		n := countStmts(m.Body)
		if n > c.cfg.MethodMaxStmts {
			c.report("L201", m, fmt.Sprintf(
				"function `%s` has %d statements, over the limit of %d; consider splitting it",
				m.Name, n, c.cfg.MethodMaxStmts))
		}
	}
}

// countStmts totals the statements in a block, recursively.
func countStmts(b *parser.Block) int {
	count := 0
	w := walker{stmt: func(parser.Stmt) { count++ }}
	w.block(b)
	return count
}

// checkNestingTooDeep (L202) flags a block whose nesting depth first exceeds
// the limit. Method bodies start at depth 1, top-level statements at depth 0;
// each control-flow block adds one. Reported once at the shallowest violating
// block so a deeply nested method yields a single finding per entry point.
func checkNestingTooDeep(c *checkCtx) {
	c.nestStmts(c.prog.TopLevel, 0)
	for _, m := range c.prog.Methods {
		if m.Body != nil {
			c.nestStmts(m.Body.Stmts, 1)
		}
	}
}

func (c *checkCtx) nestStmts(ss []parser.Stmt, depth int) {
	for _, st := range ss {
		c.nestStmt(st, depth)
	}
}

func (c *checkCtx) nestStmt(st parser.Stmt, depth int) {
	switch n := st.(type) {
	case *parser.IfStmt:
		d := depth + 1
		c.maybeReportNest(n, d)
		c.nestExpr(n.Cond, depth)
		c.nestStmts(n.Then.Stmts, d)
		for i := range n.ElseIfBodies {
			c.nestExpr(n.ElseIfs[i], depth)
			c.nestStmts(n.ElseIfBodies[i].Stmts, d)
		}
		if n.Else != nil {
			c.nestStmts(n.Else.Stmts, d)
		}
	case *parser.WhileStmt:
		d := depth + 1
		c.maybeReportNest(n, d)
		c.nestExpr(n.Cond, depth)
		c.nestStmts(n.Body.Stmts, d)
	case *parser.ForStmt:
		d := depth + 1
		c.maybeReportNest(n, d)
		c.nestStmt(n.Init, depth)
		c.nestExpr(n.Cond, depth)
		c.nestStmt(n.Step, depth)
		c.nestStmts(n.Body.Stmts, d)
	case *parser.ForEachStmt:
		d := depth + 1
		c.maybeReportNest(n, d)
		c.nestExpr(n.Coll, depth)
		if n.Body != nil {
			c.nestStmts(n.Body.Stmts, d)
		}
	case *parser.RepeatStmt:
		d := depth + 1
		c.maybeReportNest(n, d)
		c.nestStmts(n.Body.Stmts, d)
		c.nestExpr(n.Cond, depth)
	case *parser.TryStmt:
		d := depth + 1
		c.maybeReportNest(n, d)
		if n.Body != nil {
			c.nestStmts(n.Body.Stmts, d)
		}
		if n.CatchBody != nil {
			c.nestStmts(n.CatchBody.Stmts, d)
		}
	case *parser.MatchStmt:
		d := depth + 1
		c.maybeReportNest(n, d)
		c.nestExpr(n.Subject, depth)
		for i := range n.Arms {
			for _, v := range n.Arms[i].Values {
				c.nestExpr(v, depth)
			}
			if n.Arms[i].Body != nil {
				c.nestStmts(n.Arms[i].Body.Stmts, d)
			}
		}
		if n.Else != nil {
			c.nestStmts(n.Else.Stmts, d)
		}
	case *parser.DefineStmt:
		c.nestExpr(n.InitExpr, depth)
	case *parser.AssignStmt:
		c.nestExpr(n.Value, depth)
	case *parser.IndexAssignStmt:
		c.nestExpr(n.Target, depth)
		c.nestExpr(n.Value, depth)
	case *parser.AppendStmt:
		c.nestExpr(n.Target, depth)
		c.nestExpr(n.Value, depth)
	case *parser.FieldAssignStmt:
		c.nestExpr(n.Target, depth)
		c.nestExpr(n.Value, depth)
	case *parser.ReturnStmt:
		c.nestExpr(n.Value, depth)
	case *parser.ThrowStmt:
		c.nestExpr(n.Value, depth)
	case *parser.ExitStmt:
		c.nestExpr(n.Code, depth)
	case *parser.DeferStmt:
		// A spawn can hide in a deferred call's arguments
		// (`defer f(spawn { ... });`) - count its body like any other.
		c.nestExpr(n.Call, depth)
	case *parser.ExprStmt:
		c.nestExpr(n.Expr, depth)
	}
}

// nestExpr descends into any spawn bodies reachable from e, counting each
// spawn block as one nesting level - the same way a control-flow block counts.
// A spawn body is reached only through an expression, so without this a
// deeply-nested spawn body would go unflagged by L202.
func (c *checkCtx) nestExpr(e parser.Expr, depth int) {
	if e == nil {
		return
	}
	switch n := e.(type) {
	case *parser.SpawnExpr:
		d := depth + 1
		c.maybeReportNest(n, d)
		c.nestStmts(n.Body, d)
	case *parser.FuncLit:
		// A func literal's body nests like a spawn's, one level in.
		d := depth + 1
		c.maybeReportNest(n, d)
		c.nestStmts(n.Method.Body.Stmts, d)
	case *parser.ListLit:
		for _, el := range n.Elements {
			c.nestExpr(el, depth)
		}
	case *parser.InterpStringExpr:
		for i := range n.Parts {
			c.nestExpr(n.Parts[i].Expr, depth)
		}
	case *parser.MapLit:
		for i := range n.Keys {
			c.nestExpr(n.Keys[i], depth)
			c.nestExpr(n.Values[i], depth)
		}
	case *parser.StructLit:
		for _, f := range n.Fields {
			c.nestExpr(f.Expr, depth)
		}
	case *parser.IndexExpr:
		c.nestExpr(n.Target, depth)
		c.nestExpr(n.Index, depth)
	case *parser.SliceExpr:
		c.nestExpr(n.Target, depth)
		c.nestExpr(n.Lo, depth)
		c.nestExpr(n.Hi, depth)
	case *parser.RangeExpr:
		c.nestExpr(n.Lo, depth)
		c.nestExpr(n.Hi, depth)
	case *parser.FieldAccessExpr:
		c.nestExpr(n.Target, depth)
	case *parser.CallExpr:
		for _, a := range n.Args {
			c.nestExpr(a, depth)
		}
	case *parser.CallValueExpr:
		c.nestExpr(n.Callee, depth)
		for _, a := range n.Args {
			c.nestExpr(a, depth)
		}
	case *parser.QualifiedCallExpr:
		for _, a := range n.Args {
			c.nestExpr(a, depth)
		}
	case *parser.LenExpr:
		c.nestExpr(n.Operand, depth)
	case *parser.BinaryExpr:
		c.nestExpr(n.Left, depth)
		c.nestExpr(n.Right, depth)
	case *parser.UnaryExpr:
		c.nestExpr(n.Operand, depth)
	}
}

// maybeReportNest fires only at the shallowest depth that breaks the limit,
// so nesting deeper still yields just the one finding.
func (c *checkCtx) maybeReportNest(anchor parser.Node, depth int) {
	if depth == c.cfg.MaxNesting+1 {
		c.report("L202", anchor, fmt.Sprintf(
			"block nesting reaches depth %d, over the limit of %d; flatten with early returns or helper functions, keeping any accumulator in the caller (a helper that takes, mutates, and returns a list/map is quadratic - see L205)",
			depth, c.cfg.MaxNesting))
	}
}

// checkAccumulatorParam (L205) flags a method that takes a `list` / `map`
// parameter, mutates it (append, index-write, field-write, or reassign), and
// returns it. Value semantics make that a copy-in / copy-out accumulator: a call
// copies the argument in, so calling it in a loop over N elements is O(N^2) -
// except for a call written `$v = f($v, ...)` on a method local outside a `try`,
// where the argument moves in and the result comes back without a copy
// (parser/ownership.go). When every call in the file is of a kind that costs no
// copy of the accumulator (inPlaceAccumCalls), the finding is dropped. It is the shape L202 steers people toward when they
// "flatten with a helper" an inner block that appends to an accumulator - the
// callee cannot mutate the caller's value, so the accumulator has to be passed
// and returned. The non-quadratic fix keeps the accumulator in the caller and
// mutates it in place. The scan descends control-flow blocks but not `spawn`
// bodies (a write there hits the snapshot, and a `return` there exits the spawn,
// not the method), matching the borrow write-scan.
// accumState tracks, per candidate parameter, whether the method body writes it
// and whether it returns it bare - both true is the quadratic-accumulator shape.
// accumState tracks one candidate name: a compound parameter, or a local
// copied from one (`def x as T init $param`, recorded with fromParam set).
type accumState struct {
	written, returned bool
	appended          bool   // grown with `[] =` (the accumulator signature for a struct / bytes value)
	fromParam         string // a local copy of this parameter ("" for the parameter itself)
	local             string // the local's name, for the report
	order             int    // the local's place in declaration order
}

// localCopies lists the locals copied from parameter param, in declaration
// order.
func localCopies(cand map[string]*accumState, param string) []*accumState {
	var out []*accumState
	for _, ls := range cand {
		if ls.fromParam == param {
			out = append(out, ls)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].order < out[j].order })
	return out
}

// accumType reports whether a parameter type is a compound a call deep-copies,
// so threading it through as an accumulator costs a full copy per call.
func accumType(t types.Type) bool {
	switch t.Kind {
	case types.TypeList, types.TypeMap, types.TypeBytes, types.TypeStruct:
		return true
	}
	return false
}

func checkAccumulatorParam(c *checkCtx) {
	for mi := range c.prog.Methods {
		m := c.prog.Methods[mi]
		cand := map[string]*accumState{}
		for _, p := range m.Params {
			if p.Variadic {
				continue // each call builds its list, so none accumulates in it
			}
			if accumType(p.Type) {
				cand[p.Name] = &accumState{}
			}
		}
		if len(cand) == 0 {
			continue
		}
		scanAccumStmts(m.Body.Stmts, cand)
		for pi, p := range m.Params { // declaration order -> deterministic output
			ps := cand[p.Name]
			if ps == nil {
				continue
			}
			// A list / map parameter that is written at all and returned is the
			// accumulator. A struct or bytes parameter must also be grown with
			// `[] =`: setting a field and returning the value is the value-semantic
			// builder idiom (`withTimeout(c, ms)`), called a handful of times, not
			// an accumulator.
			grows := ps.written
			if p.Type.Kind == types.TypeStruct || p.Type.Kind == types.TypeBytes {
				grows = ps.appended
			}
			if grows && ps.returned {
				if inPlaceAccumCalls(c, m, pi) {
					continue
				}
				c.report("L205", m, fmt.Sprintf(
					"function `%s` takes %s parameter `%s`, mutates it, and returns it - a copy-in / copy-out accumulator, O(n^2) in a loop unless every call is `$v = %s($v, ...)` or `return %s($v, ...)` on a local, or `$v = %s($v, ...)` at top level on a variable no called function names (outside a `try`), which updates in place; otherwise keep the accumulator in the caller",
					m.Name, p.Type, p.Name, m.Name, m.Name, m.Name))
				continue
			}
			// The copy-to-local shape: `def x init $p`, grow x with `[] =`, return
			// x. The local copy happens on every call, whatever the call site looks
			// like, so this is O(n^2) when accumulating in a loop with no exemption.
			// Growth is required for the same builder reason as above.
			for _, ls := range localCopies(cand, p.Name) {
				if ls.appended && ls.returned {
					if defMoved(m, ls.local) {
						// The `def` takes the parameter's value by move (M30.5),
						// so the shape costs what mutating the parameter does.
						if inPlaceAccumCalls(c, m, pi) {
							continue // a later local may still copy it
						}
						c.report("L205", m, fmt.Sprintf(
							"function `%s` takes %s parameter `%s`, mutates it (as local `%s`), and returns it - a copy-in / copy-out accumulator, O(n^2) in a loop unless every call is `$v = %s($v, ...)` or `return %s($v, ...)` on a local, or `$v = %s($v, ...)` at top level on a variable no called function names (outside a `try`), which updates in place; otherwise keep the accumulator in the caller",
							m.Name, p.Type, p.Name, ls.local, m.Name, m.Name, m.Name))
						break
					}
					c.report("L205", m, fmt.Sprintf(
						"function `%s` copies %s parameter `%s` into local `%s`, mutates the copy, and returns it - the whole value is copied on every call, so accumulating with `$v = %s($v, ...)` in a loop is O(n^2); mutate `$%s` directly and return it (that updates in place when called as `$v = %s($v, ...)` on a local inside a function), or keep the accumulator in the caller",
						m.Name, p.Type, p.Name, ls.local, m.Name, p.Name, m.Name))
					break
				}
			}
		}
	}
}

// defMoved reports whether m's `def` of local takes its initializer by move
// (parser.DefineStmt.Move: a parameter's last use).
func defMoved(m *parser.MethodDef, local string) bool {
	moved := false
	walker{stmt: func(s parser.Stmt) {
		if d, ok := s.(*parser.DefineStmt); ok && d.VarName == local && d.Move {
			moved = true
		}
	}}.stmts(m.Body.Stmts)
	return moved
}

// accumUses indexes, once per lint run, every bare call by callee name and the
// names used as a func value (a bare method name in expression position).
type accumUses struct {
	calls   map[string][]*parser.CallExpr
	funcRef map[string]bool
	// topMoves are the top-level calls that take an argument by move
	// (parser.TopMoves, M32.38), under an oracle that knows only the
	// signature table: a module call never moves, and a call of an unknown
	// namespace or a callback builtin counts as running any code.
	topMoves map[parser.Node]int
}

func (c *checkCtx) accumUses() *accumUses {
	if c.accum != nil {
		return c.accum
	}
	u := &accumUses{calls: map[string][]*parser.CallExpr{}, funcRef: map[string]bool{}}
	walker{expr: func(e parser.Expr) {
		switch n := e.(type) {
		case *parser.CallExpr:
			u.calls[n.Callee] = append(u.calls[n.Callee], n)
		case *parser.ConstRefExpr:
			u.funcRef[n.Name] = true
		}
	}}.program(c.prog)
	t := newTyper(c)
	u.topMoves = parser.TopMoves(c.prog, parser.TopMoveOracle{
		Reenters: func(q *parser.QualifiedCallExpr) bool {
			lib, ok := t.libCall(q.Prefix)
			return !ok || parser.CallbackBuiltins[[2]string{lib, q.Callee}]
		},
	})
	c.accum = u
	return u
}

// inPlaceAccumCalls reports whether every call of m can be seen and none of
// them copies the accumulator parameter pi, so m is not quadratic however often
// it runs. It follows the interpreter's own elision (parser/ownership.go)
// rather than a second notion of it: m must return an owned value
// (ReturnsOwned, so the caller stores the result without a copy), and each call
// must either pass argument pi by move (MoveArg: `$v = m(..., $v, ...)` or
// `return m(..., $v, ...)` on an owned method local, outside a `try`; or a
// top-level `$v = m(..., $v, ...)` that parser.TopMoves lets move), or pass a
// literal built from constants only (`[]`, `{}`, `Acc{n: 0}`), whose copy is a
// fixed cost and whose result is not threaded back into it. A function that is
// exported, or used as a func value, has calls this file cannot see, so it
// keeps the finding; so does any call in a `try`, through a global, or in a
// `spawn` body, none of which moves. Without Resolve (no ReturnsOwned) it fails closed.
func inPlaceAccumCalls(c *checkCtx, m *parser.MethodDef, pi int) bool {
	if m.Exported || !m.ReturnsOwned {
		return false
	}
	u := c.accumUses()
	if u.funcRef[m.Name] {
		return false
	}
	calls := u.calls[m.Name]
	if len(calls) == 0 {
		return false
	}
	for _, call := range calls {
		// Method is nil only where Resolve does not link calls (a `spawn`
		// body); the name still dispatches to m there, and MoveArg stays 0.
		if (call.Method != m && call.Method != nil) || pi >= len(call.Args) {
			return false
		}
		if call.MoveArg != pi+1 && u.topMoves[call] != pi+1 && !constLiteral(call.Args[pi]) {
			return false
		}
	}
	return true
}

// constLiteral reports whether e is a list / map / struct literal (or a scalar
// literal) that reads no variable and calls nothing: a fresh value of a size
// fixed by the source.
func constLiteral(e parser.Expr) bool {
	switch n := e.(type) {
	case *parser.IntLit, *parser.FloatLit, *parser.StringLit, *parser.BoolLit, *parser.NullLit:
		return true
	case *parser.ListLit:
		for _, el := range n.Elements {
			if !constLiteral(el) {
				return false
			}
		}
		return true
	case *parser.MapLit:
		for i := range n.Keys {
			if !constLiteral(n.Keys[i]) || !constLiteral(n.Values[i]) {
				return false
			}
		}
		return true
	case *parser.StructLit:
		for _, f := range n.Fields {
			if !constLiteral(f.Expr) {
				return false
			}
		}
		return true
	}
	return false
}

// scanAccumStmts walks statements (through control-flow blocks, not into
// expressions, so not into a spawn body) recording, per candidate parameter
// name, whether it is written and whether it is returned bare.
func scanAccumStmts(ss []parser.Stmt, cand map[string]*accumState) {
	for _, s := range ss {
		scanAccumStmt(s, cand)
	}
}

func scanAccumStmt(s parser.Stmt, cand map[string]*accumState) {
	mark := func(name string, ret bool) {
		if ps := cand[name]; ps != nil {
			if ret {
				ps.returned = true
			} else {
				ps.written = true
			}
		}
	}
	switch st := s.(type) {
	case *parser.DefineStmt:
		// `def x as T init $p` on a candidate parameter: track x as its copy.
		if ve, ok := st.InitExpr.(*parser.VarExpr); ok && !st.IsConst {
			if ps := cand[ve.Name]; ps != nil && ps.fromParam == "" && cand[st.VarName] == nil {
				cand[st.VarName] = &accumState{fromParam: ve.Name, local: st.VarName, order: len(cand)}
			}
		}
	case *parser.AssignStmt:
		mark(st.VarName, false)
	case *parser.AppendStmt:
		root := accumLvalueRoot(st.Target)
		mark(root, false)
		if ps := cand[root]; ps != nil {
			ps.appended = true
		}
	case *parser.IndexAssignStmt:
		mark(accumLvalueRoot(st.Target), false)
	case *parser.FieldAssignStmt:
		mark(accumLvalueRoot(st.Target), false)
	case *parser.ReturnStmt:
		if ve, ok := st.Value.(*parser.VarExpr); ok {
			mark(ve.Name, true)
		}
	case *parser.IfStmt:
		scanAccumStmts(st.Then.Stmts, cand)
		for _, b := range st.ElseIfBodies {
			scanAccumStmts(b.Stmts, cand)
		}
		if st.Else != nil {
			scanAccumStmts(st.Else.Stmts, cand)
		}
	case *parser.MatchStmt:
		for _, a := range st.Arms {
			scanAccumStmts(a.Body.Stmts, cand)
		}
		if st.Else != nil {
			scanAccumStmts(st.Else.Stmts, cand)
		}
	case *parser.WhileStmt:
		scanAccumStmts(st.Body.Stmts, cand)
	case *parser.ForStmt:
		if st.Init != nil {
			scanAccumStmt(st.Init, cand)
		}
		if st.Step != nil {
			scanAccumStmt(st.Step, cand)
		}
		scanAccumStmts(st.Body.Stmts, cand)
	case *parser.ForEachStmt:
		scanAccumStmts(st.Body.Stmts, cand)
	case *parser.RepeatStmt:
		scanAccumStmts(st.Body.Stmts, cand)
	case *parser.TryStmt:
		scanAccumStmts(st.Body.Stmts, cand)
		scanAccumStmts(st.CatchBody.Stmts, cand)
	case *parser.Block:
		scanAccumStmts(st.Stmts, cand)
	}
}

// accumLvalueRoot returns the base variable name of an index / field lvalue
// chain (`$p[i].f` -> "p"), or "" if the root is not a plain variable.
func accumLvalueRoot(e parser.Expr) string {
	for {
		switch n := e.(type) {
		case *parser.VarExpr:
			return n.Name
		case *parser.IndexExpr:
			e = n.Target
		case *parser.FieldAccessExpr:
			e = n.Target
		default:
			return ""
		}
	}
}

// checkRequirementHeader (L303) validates a `# pragma-jennifer-*` requirement header
// that is present: a malformed directive, a duplicate `version` (a file states one
// range), a version value that is not `>=X.Y.Z` or `>=X.Y.Z <A.B.C`, an unknown pragma key,
// or an unknown capability name. It does not require a file to carry a header and
// does not gate on the running build's version / capabilities (those are read-time
// concerns, not code smells), so it has no false positives on a pragma-free file -
// the runtime enforcement is the hard gate; this is the pre-import heads-up.
func checkRequirementHeader(c *checkCtx) {
	if c.source == "" {
		return
	}
	dirs, mErr := reqcheck.Parse(c.source)
	if mErr != nil && !misplacedAt(c, mErr.Line) {
		c.reportAt("L303", c.sourceFile, mErr.Line, 1, mErr.Detail)
		return
	}
	firstVersionLine := 0
	for _, d := range dirs {
		switch d.Key {
		case "version":
			if firstVersionLine != 0 {
				c.reportAt("L303", c.sourceFile, d.Line, 1, "duplicate `version` pragma (a file states one version range)")
				continue
			}
			firstVersionLine = d.Line
			if _, _, err := reqcheck.ParseVersionRange(d.Val); err != nil {
				c.reportAt("L303", c.sourceFile, d.Line, 1, err.Error())
			}
		case "capability":
			if !capabilities.Known(d.Val) {
				c.reportAt("L303", c.sourceFile, d.Line, 1,
					fmt.Sprintf("unknown capability %q (known: %s)", d.Val, strings.Join(capabilities.KnownNames(), ", ")))
			}
		default:
			c.reportAt("L303", c.sourceFile, d.Line, 1, fmt.Sprintf("unknown pragma key %q", d.Key))
		}
	}
}

// misplacedAt reports whether L304 reports the directive on this line of the
// linted file.
func misplacedAt(c *checkCtx, line int) bool {
	return slices.ContainsFunc(c.misplacedPragmas(), func(t lexer.Token) bool {
		return t.File == c.sourceFile && t.Line == line
	})
}

// checkLineTooLong (L203) flags a source line longer than the column limit
// (the style guide's 100-column recommendation). Columns are counted in runes
// to match the lexer, and the finding is anchored at the first column past the
// limit. Line-oriented, so it runs on raw text: the primary file's, then each
// included file's (Config.Included), every finding under its own file.
func checkLineTooLong(c *checkCtx) {
	if c.cfg.MaxLineLength <= 0 {
		return
	}
	c.eachSource(func(file, text string) { linesTooLong(c, file, text) })
}

// linesTooLong reports L203 for each over-long line of one file's text.
func linesTooLong(c *checkCtx, file, text string) {
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		n := utf8.RuneCountInString(line)
		if n > c.cfg.MaxLineLength && !unbreakableCommentLine(line, c.cfg.MaxLineLength) {
			c.reportAt("L203", file, i+1, c.cfg.MaxLineLength+1,
				fmt.Sprintf("line is %d columns, over the limit of %d", n, c.cfg.MaxLineLength))
		}
	}
}

// unbreakableCommentLine reports whether a long line is a comment line that
// cannot be wrapped, which L203 does not flag: a Markdown table row (a row is
// one line by definition), or a line whose overflow is one unbreakable piece -
// a URL or a `code span` reaching past the limit to the end of the line - that
// would still overflow on a continuation line of its own. A piece that would
// fit there is the author's to wrap, so it stays flagged. The comment is
// recognised by its leading marker (`#`, or `*` / `/*` of a block comment), the
// same text-level view the check itself takes.
func unbreakableCommentLine(line string, limit int) bool {
	runes := []rune(line)
	i := 0
	for i < len(runes) && (runes[i] == ' ' || runes[i] == '\t') {
		i++
	}
	rest := string(runes[i:])
	switch {
	case strings.HasPrefix(rest, "/**"):
		i += 3
	case strings.HasPrefix(rest, "/*"), strings.HasPrefix(rest, "*/"):
		i += 2
	case strings.HasPrefix(rest, "#"), strings.HasPrefix(rest, "*"):
		i++
	default:
		return false
	}
	for i < len(runes) && (runes[i] == ' ' || runes[i] == '\t') {
		i++
	}
	prefix := i // the indent + marker a continuation line would repeat
	body := strings.TrimSpace(string(runes[i:]))
	if len(body) > 1 && strings.HasPrefix(body, "|") && strings.HasSuffix(body, "|") {
		return true
	}
	// The piece reaching past the limit to the end of the line: a code span
	// (its text may hold spaces) or a single word.
	start := -1
	if strings.HasSuffix(body, "`") {
		trimmed := runes[:len(runes)-1]
		for j := len(trimmed) - 1; j >= prefix; j-- {
			if trimmed[j] == '`' {
				start = j
				break
			}
		}
	}
	if start < 0 {
		start = limit
		for start > prefix && runes[start-1] != ' ' && runes[start-1] != '\t' {
			start--
		}
		word := string(runes[start:])
		if strings.ContainsAny(word, " \t") || !strings.Contains(word, "://") {
			return false
		}
	}
	if start >= limit {
		return false // the piece starts past the limit: break before it
	}
	return prefix+len(runes)-start > limit
}

// checkInterpSlotComplexity (L204) flags a `{expr}` string-interpolation slot
// that hides a call (or a spawn) inside a string literal. The style guide keeps
// slots to variables, field / index access, and arithmetic - so a costly or
// side-effecting call reads plainly at the call site, not buried in a string.
// Field / index / arithmetic slots are fine and never flagged.
func checkInterpSlotComplexity(c *checkCtx) {
	w := walker{expr: func(e parser.Expr) {
		interp, ok := e.(*parser.InterpStringExpr)
		if !ok {
			return
		}
		for i := range interp.Parts {
			if interp.Parts[i].Expr == nil {
				continue
			}
			if callInside(interp.Parts[i].Expr) {
				c.report("L204", interp,
					"an interpolation slot calls a function; compute it into a variable first so the cost / side effect is visible, then interpolate the variable")
				return // one finding per interpolated string is enough
			}
		}
	}}
	w.program(c.prog)
}

// checkLiteralInterpSlot (L116) flags a `{expr}` slot whose whole expression
// is a literal. Such a slot is never needed - the literal can be written in
// place - and nearly always it is a brace-quoting accident: in
// `["{", "}"]` the lexer reads ONE cooked string whose slot holds the string
// literal `", "`, so the list has one element. A string-literal slot gets a
// message naming that intent and the fixes (raw `'{'`, or the `\{` escape).
func checkLiteralInterpSlot(c *checkCtx) {
	w := walker{expr: func(e parser.Expr) {
		interp, ok := e.(*parser.InterpStringExpr)
		if !ok {
			return
		}
		for i := range interp.Parts {
			switch x := interp.Parts[i].Expr.(type) {
			case *parser.StringLit:
				c.report("L116", x, fmt.Sprintf(
					"interpolation slot holding only the string literal `%s`; a literal brace was probably meant (`[\"{\", \"}\"]` is one string, not two): "+
						"write it as a raw string `'{'` or escape it as `\\{`", x.Value))
			case *parser.IntLit, *parser.FloatLit, *parser.BoolLit, *parser.NullLit:
				c.report("L116", x, "interpolation slot holding only a constant literal; write the value in place, or for a literal brace use a raw string `'{'` or the escape `\\{`")
			}
		}
	}}
	w.program(c.prog)
}

// callInside reports whether e contains a call or spawn anywhere in its tree -
// the "non-trivial" slot content L204 flags. Variables, constants, literals,
// field / index / slice / range access, `len(...)` (a keyword built-in, O(1)
// and side-effect free, not a function call), and arithmetic / comparison /
// logical operators over those are all trivial. A call inside a `len`
// operand is still found: the walker descends into it.
func callInside(e parser.Expr) bool {
	found := false
	w := walker{expr: func(x parser.Expr) {
		switch x.(type) {
		case *parser.CallExpr, *parser.QualifiedCallExpr, *parser.CallValueExpr, *parser.SpawnExpr, *parser.FuncLit:
			found = true
		}
	}}
	w.doExpr(e)
	return found
}

// checkUndefinedCall (L107) flags an unqualified call `foo(...)` whose target is
// not a defined top-level method - the call analogue of L002's undefined
// variable. L002 catches a typo'd `$var`, but a typo'd method name is deferred to
// runtime (a bare name could be a method-value reference), so it otherwise
// reaches production. Only the bare-name call form is checked: its sole
// legitimate target is a user method (`len` is its own node, and every library
// call is namespaced). A namespaced call (`ns.fn(...)`) and a call through a
// function value (`$f(...)`) are dispatched at runtime and left alone, as is a
// name that is a top-level constant / global (calling a non-function is a
// different error, not an *undefined* one). Includes and the `MODULE_test.j`
// overlay are spliced before this runs, so a call into an included file or the
// module under test resolves.
func checkUndefinedCall(c *checkCtx) {
	defined := map[string]bool{}
	for _, m := range c.prog.Methods {
		defined[m.Name] = true
	}
	for _, s := range c.prog.TopLevel {
		if d, ok := s.(*parser.DefineStmt); ok {
			defined[d.VarName] = true
		}
	}
	// A `when Variant(bind)` enum-pattern arm parses as a CallExpr, and when the
	// resolver cannot statically type the match subject (a method result, a spawn
	// body, an imported enum) the arm is left as a CallExpr in its Values rather
	// than rewritten into a pattern - so a variant name would read as an
	// "undefined function". Skip every arm head of that shape: a missed L107 is
	// acceptable there, a false positive on every enum pattern is not.
	skip := matchArmHeads(c.prog)

	check := walker{expr: func(e parser.Expr) {
		call, ok := e.(*parser.CallExpr)
		if !ok || defined[call.Callee] || skip[e] {
			return
		}
		c.report("L107", call, fmt.Sprintf("call to undefined function `%s`", call.Callee))
	}}
	check.program(c.prog)
}

// checkUndefinedConstant (L108) flags an unqualified bare name that is defined
// nowhere - the bare-name analogue of L107 and of L002's undefined variable. A
// `$var` typo is a parse error and a `method()` typo is L107, but a bare read is
// resolved only at runtime, so it escapes a clean fmt + lint + ast and fails on
// the first line that reaches it. Two spellings reach this node:
//
//   - a constant-spelled name (`MISSING_CONSTANT`): a `def const` deleted while a
//     reader survives;
//   - any other bare name, which is a func value (`Table{ greet: greetingOf }`,
//     the provider pattern a module uses to hand out functions): a method that
//     was renamed or never written. If the name is a variable or parameter
//     instead, the finding says so - the reference is missing its `$`.
//
// The defined set is every constant declared ANYWHERE in the program (top level
// or local) plus every method name - a superset of what is actually in scope at
// the reference, so the check only ever MISSES an out-of-scope reference, never
// falsely flags one. That keeps it sound (no false positives) while still
// catching the real failure: a name that exists nowhere. Namespaced references
// (`ns.CONST`, `ns.fn`) are a different node and are not touched; includes and
// the `MODULE_test.j` overlay are already spliced, so cross-file names resolve.
// Match-arm heads are skipped, as in L107: a bare `when Variant` enum pattern
// over a subject the resolver could not type is a variant name, not a reference.
func checkUndefinedConstant(c *checkCtx) {
	defined := map[string]bool{}
	variables := map[string]bool{}
	collectDefs := walker{stmt: func(s parser.Stmt) {
		switch d := s.(type) {
		case *parser.DefineStmt:
			if d.IsConst {
				defined[d.VarName] = true
			} else {
				variables[d.VarName] = true
			}
		case *parser.ForEachStmt:
			variables[d.VarName] = true
		case *parser.TryStmt:
			variables[d.CatchName] = true
		}
	}}
	collectDefs.program(c.prog)
	for _, m := range c.prog.Methods {
		defined[m.Name] = true // a bare name may be a func-value ref to a method
		for _, p := range m.Params {
			variables[p.Name] = true
		}
	}

	// Lint sees the unresolved AST, so an enum pattern arm `when Circle(c)` is
	// still a CallExpr whose bare-name argument is the payload binder `c`: skip
	// the binder as well as the arm head, or every pattern arm would be flagged.
	skip := map[parser.Expr]bool{}
	collectArms := walker{stmt: func(s parser.Stmt) {
		if m, ok := s.(*parser.MatchStmt); ok {
			for i := range m.Arms {
				for _, v := range m.Arms[i].Values {
					skip[v] = true
					if call, ok := v.(*parser.CallExpr); ok {
						for _, a := range call.Args {
							if _, bare := a.(*parser.ConstRefExpr); bare {
								skip[a] = true
							}
						}
					}
				}
			}
		}
	}}
	collectArms.program(c.prog)
	for ref := range capsEnumRefs(c) {
		skip[ref] = true
	}

	check := walker{expr: func(e parser.Expr) {
		ref, ok := e.(*parser.ConstRefExpr)
		if !ok || skip[e] || defined[ref.Name] {
			return
		}
		switch {
		case variables[ref.Name]:
			// Checked first: a short variable name like `M` is also
			// constant-spelled, and the missing `$` is the likelier slip.
			c.report("L108", ref, fmt.Sprintf("bare `%s` names no function or constant; variables are read with `$` - did you mean `$%s`?", ref.Name, ref.Name))
		case parser.IsValidConstName(ref.Name):
			c.report("L108", ref, fmt.Sprintf("reference to undefined constant `%s`", ref.Name))
		default:
			c.report("L108", ref, fmt.Sprintf("reference to undefined name `%s` (no function or constant by that name)", ref.Name))
		}
	}}
	check.program(c.prog)
}

// capsEnumRefs returns the `RGB` and `m.RGB` of each `RGB.Red` and `m.RGB.Red`
// that names an enum: the parser reads an enum named in capitals as a constant
// whose field is taken.
func capsEnumRefs(c *checkCtx) map[parser.Expr]bool {
	refs := map[parser.Expr]bool{}
	w := walker{expr: func(e parser.Expr) {
		fa, ok := e.(*parser.FieldAccessExpr)
		if !ok {
			return
		}
		switch ref := fa.Target.(type) {
		case *parser.ConstRefExpr:
			for _, d := range c.prog.Enums {
				if d.Name == ref.Name {
					refs[ref] = true
				}
			}
		case *parser.QualifiedConstRefExpr:
			if mod := c.cfg.Modules[ref.Prefix]; mod != nil && exportedEnum(mod, ref.Name) != nil {
				refs[ref] = true
			}
		}
	}}
	w.program(c.prog)
	return refs
}

// checkUndeclaredNamespace (L112) flags a `ns.name` reference whose namespace is
// never declared with a `use` / `import` - the inverse of L106 (unused-import),
// and the one direction lint did not track. A library call in a file that forgot
// its `use` (`strings.upper(...)` with no `use strings;`) is a runtime error
// ("namespace strings requires use strings"), invisible to lint, fmt, and ast; and
// a module's own `_test.j` overlay cannot catch it, because the overlay's own
// `use` satisfies the lookup when the two are spliced. Linting the module file on
// its own does catch it - which is exactly what the CI module gate does.
//
// False-positive-free: the "declared" set is every `use` / `import` namespace plus
// every local enum and struct type name (an enum value `Shape.Circle` or a struct
// literal `Point{...}` carries the type name as its prefix, and those are declared
// by their definition, not a `use`). Expression-position references with a real
// source position are checked, and every declared type, nested ones included. A file with a vendored-deck import (`@scope/pkg/`)
// whose bound prefix lint cannot compute is skipped entirely rather than risk
// flagging a reference to that deck. Each undeclared namespace is reported once.
func checkUndeclaredNamespace(c *checkCtx) {
	// An undeterminable import prefix means the declared set is unknown; stay silent
	// for the whole file rather than risk a false positive.
	for _, mi := range c.prog.ModuleImports {
		if _, ok := moduleImportPrefix(mi); !ok {
			return
		}
	}
	declared := map[string]bool{}
	for _, im := range c.prog.Imports {
		if im.AsName != "" {
			declared[im.AsName] = true
		} else {
			declared[im.Name] = true
		}
	}
	for _, mi := range c.prog.ModuleImports {
		if p, ok := moduleImportPrefix(mi); ok {
			declared[p] = true
		}
	}
	for _, ed := range c.prog.Enums {
		declared[ed.Name] = true
	}
	for _, sd := range c.prog.Structs {
		declared[sd.Name] = true
	}

	reported := map[string]bool{}
	flag := func(prefix string, node parser.Node) {
		if prefix == "" || declared[prefix] || reported[prefix] {
			return
		}
		reported[prefix] = true
		c.report("L112", node, fmt.Sprintf("namespace `%s` is referenced but never declared (add `use %s;` or the matching `import`)", prefix, prefix))
	}
	w := walker{expr: func(e parser.Expr) {
		switch n := e.(type) {
		case *parser.QualifiedCallExpr:
			flag(n.Prefix, n)
		case *parser.QualifiedConstRefExpr:
			flag(n.Prefix, n)
		case *parser.StructLit:
			flag(n.NS, n)
		}
	}}
	w.program(c.prog)
	// A declared type's namespace (`x as time.Time`, `func() as m.T`): the
	// runtime refuses it at load just the same. A type may also name a
	// module by its file stem under another alias (`import "./multipart.j" as
	// formdata;` then `x as multipart.Part`), which the runtime accepts.
	stems := map[string]bool{}
	for _, mi := range c.prog.ModuleImports {
		if stem, ok := moduleImportPrefix(&parser.ModuleImportStmt{Path: mi.Path}); ok {
			stems[stem] = true
		}
	}
	eachDeclType(c.prog, func(ty types.Type, file string, line, col int) {
		prefix := ty.StructNS
		if ty.Kind != types.TypeStruct || prefix == "" || declared[prefix] || stems[prefix] || reported[prefix] || line == 0 {
			return
		}
		reported[prefix] = true
		c.reportAt("L112", file, line, col, fmt.Sprintf("namespace `%s` is referenced but never declared (add `use %s;` or the matching `import`)", prefix, prefix))
	})
}

// checkCallArity (L109) flags a call with the wrong number of arguments: a bare
// call to a same-file user method, a call into an imported module's exported
// method, or a library builtin call. Arity is fully decidable from the AST
// (a user method has no default or variadic parameters, so the count must equal
// the parameter count exactly; a builtin's accepted counts come from its
// signature table, internal/libsig), so this is false-positive-free - the arity
// drift (a parameter added, one of several call sites missed) that otherwise
// fails only when that call executes.
//
// A call to a func-valued binding (a `def ... as func`) has no statically known
// arity and is not in the method set; an undefined bare call is L107's job; a
// builtin with no signature entry is left alone. Match-arm heads are skipped, as
// in L107, so a `when Variant(bind)` enum pattern (which parses as a call) is
// never measured.
func checkCallArity(c *checkCtx) {
	t := newTyper(c)
	skip := matchArmHeads(c.prog)
	check := walker{expr: func(e parser.Expr) {
		if qc, ok := e.(*parser.QualifiedCallExpr); ok {
			if mod := c.cfg.Modules[qc.Prefix]; mod != nil {
				// A call into an imported module: check it against the module's
				// exported method. An unexported or unknown name is L114.
				if m := exportedMethod(mod, qc.Callee); m != nil && !m.TakesArgs(len(qc.Args), qc.Spread) {
					c.report("L109", qc, m.Arity().Fault(fmt.Sprintf("function `%s.%s`", qc.Prefix, qc.Callee), "argument(s)", len(qc.Args), qc.Spread))
				}
				return
			}
			if lib, ok := t.libCall(qc.Prefix); ok {
				sigs := libsig.Lookup(lib, qc.Callee)
				if qc.Spread && len(sigs) > 0 {
					c.report("L109", qc, fmt.Sprintf("library function `%s.%s` takes no spread argument", qc.Prefix, qc.Callee))
					return
				}
				if len(sigs) > 0 && len(matchingSigs(sigs, len(qc.Args))) == 0 && !removedShape(t, lib, qc, nil) {
					counts := make([]string, 0, len(sigs))
					seen := map[string]bool{}
					for _, s := range sigs {
						if a := s.ArityText(); !seen[a] {
							seen[a] = true
							counts = append(counts, a)
						}
					}
					c.report("L109", qc, fmt.Sprintf("`%s.%s` takes %s argument(s), got %d", qc.Prefix, qc.Callee, strings.Join(counts, " or "), len(qc.Args)))
				}
			}
			return
		}
		call, ok := e.(*parser.CallExpr)
		if !ok || skip[e] {
			return
		}
		m, ok := t.methods[call.Callee]
		if !ok {
			return // undefined (L107) or a func-value binding - not an arity question
		}
		if !m.TakesArgs(len(call.Args), call.Spread) {
			c.report("L109", call, m.Arity().Fault(fmt.Sprintf("function `%s`", call.Callee), "argument(s)", len(call.Args), call.Spread))
		}
	}}
	check.program(c.prog)
}

// exportedMethod returns the exported top-level method name of a module
// program, or nil.
func exportedMethod(mod *parser.Program, name string) *parser.MethodDef {
	for _, m := range mod.Methods {
		if m.Name == name && m.Exported {
			return m
		}
	}
	return nil
}

// exportedStruct returns the exported struct name of a module program, or nil.
func exportedStruct(mod *parser.Program, name string) *parser.StructDef {
	for _, sd := range mod.Structs {
		if sd.Name == name && sd.Exported {
			return sd
		}
	}
	return nil
}

// exportedEnum returns the exported enum name of a module program, or nil.
func exportedEnum(mod *parser.Program, name string) *parser.EnumDef {
	for _, ed := range mod.Enums {
		if ed.Name == name && ed.Exported {
			return ed
		}
	}
	return nil
}

// checkConstantCondition (L105) flags conditions a reader can see are
// statically constant: a bool literal, or a comparison of a value with
// itself. `while (true)` is left alone when the body can break or otherwise
// escape the loop - the deliberate spin-loop idiom.
func checkConstantCondition(c *checkCtx) {
	w := walker{stmt: func(st parser.Stmt) {
		switch n := st.(type) {
		case *parser.IfStmt:
			c.reportConstCond(n.Cond)
			for _, ec := range n.ElseIfs {
				c.reportConstCond(ec)
			}
		case *parser.WhileStmt:
			if b, ok := n.Cond.(*parser.BoolLit); ok && b.Value && loopCanEscape(n.Body) {
				// while (true) { ... break/return/... } - intentional.
				return
			}
			c.reportConstCond(n.Cond)
		case *parser.RepeatStmt:
			// repeat { ... } until (false) is the post-test spin-loop idiom -
			// leave it alone when the body can break / return out.
			if b, ok := n.Cond.(*parser.BoolLit); ok && !b.Value && loopCanEscape(n.Body) {
				return
			}
			c.reportConstCond(n.Cond)
		}
	}}
	w.program(c.prog)
}

func (c *checkCtx) reportConstCond(cond parser.Expr) {
	if msg, ok := constantCond(cond); ok {
		c.report("L105", cond, msg)
	}
}

// constantCond reports whether cond is statically constant and a message.
func constantCond(e parser.Expr) (string, bool) {
	switch n := e.(type) {
	case *parser.BoolLit:
		if n.Value {
			return "condition is always true", true
		}
		return "condition is always false", true
	case *parser.BinaryExpr:
		if n.Op.IsComparison() && sameSimpleExpr(n.Left, n.Right) {
			switch n.Op {
			case parser.OpEq, parser.OpLe, parser.OpGe:
				return "comparison of a value with itself is always true", true
			case parser.OpLt, parser.OpGt, parser.OpNeq:
				return "comparison of a value with itself is always false", true
			}
		}
	}
	return "", false
}

// sameSimpleExpr reports whether a and b are the identical simple expression
// (same variable, constant, or literal). Deliberately conservative: it never
// claims two calls or two compound expressions are equal, so `f() == f()` is
// not flagged.
func sameSimpleExpr(a, b parser.Expr) bool {
	switch x := a.(type) {
	case *parser.VarExpr:
		y, ok := b.(*parser.VarExpr)
		return ok && x.Name == y.Name
	case *parser.ConstRefExpr:
		y, ok := b.(*parser.ConstRefExpr)
		return ok && x.Name == y.Name
	case *parser.IntLit:
		y, ok := b.(*parser.IntLit)
		return ok && x.Value == y.Value
	case *parser.StringLit:
		y, ok := b.(*parser.StringLit)
		return ok && x.Value == y.Value
	case *parser.BoolLit:
		y, ok := b.(*parser.BoolLit)
		return ok && x.Value == y.Value
	}
	return false
}

// loopCanEscape reports whether a loop body contains a statement that can end
// the loop: a break not owned by a nested loop, or any return / throw / exit
// (which escape regardless of nesting). Used to spare the `while (true)`
// spin-loop idiom from L105.
func loopCanEscape(b *parser.Block) bool {
	if b == nil {
		return false
	}
	escaped := false
	var walk func(ss []parser.Stmt, inNestedLoop bool)
	walk = func(ss []parser.Stmt, inNestedLoop bool) {
		for _, st := range ss {
			switch n := st.(type) {
			case *parser.BreakStmt:
				if !inNestedLoop {
					escaped = true
				}
			case *parser.ReturnStmt, *parser.ThrowStmt, *parser.ExitStmt:
				escaped = true
			case *parser.IfStmt:
				walk(n.Then.Stmts, inNestedLoop)
				for i := range n.ElseIfBodies {
					walk(n.ElseIfBodies[i].Stmts, inNestedLoop)
				}
				if n.Else != nil {
					walk(n.Else.Stmts, inNestedLoop)
				}
			case *parser.TryStmt:
				if n.Body != nil {
					walk(n.Body.Stmts, inNestedLoop)
				}
				if n.CatchBody != nil {
					walk(n.CatchBody.Stmts, inNestedLoop)
				}
			case *parser.WhileStmt:
				walk(n.Body.Stmts, true)
			case *parser.ForStmt:
				walk(n.Body.Stmts, true)
			case *parser.ForEachStmt:
				if n.Body != nil {
					walk(n.Body.Stmts, true)
				}
			case *parser.RepeatStmt:
				walk(n.Body.Stmts, true)
			case *parser.MatchStmt:
				// break / continue / return in a match arm act on the enclosing
				// loop, so descend with the same nesting (match is not a loop).
				for i := range n.Arms {
					if n.Arms[i].Body != nil {
						walk(n.Arms[i].Body.Stmts, inNestedLoop)
					}
				}
				if n.Else != nil {
					walk(n.Else.Stmts, inNestedLoop)
				}
			}
		}
	}
	walk(b.Stmts, false)
	return escaped
}

// checkStructLitFields (L113) flags a literal of a same-file struct or enum
// variant that names a field the type does not declare, or leaves a declared
// field out. A literal must name every field exactly once, so either mistake
// is certain from the source; `jennifer run` refuses the program at load for
// the same reason, and this reports it without running anything. Literals of an
// imported module's exported struct (`m.Point{...}`) or enum variant
// (`m.Shape.Circle{...}`) are checked against the module (Config.Modules);
// library types are left to the load-time check, which can see their
// declarations.
func checkStructLitFields(c *checkCtx) {
	structs := map[string]*parser.StructDef{}
	for _, sd := range c.prog.Structs {
		structs[sd.Name] = sd
	}
	enums := map[string]*parser.EnumDef{}
	for _, ed := range c.prog.Enums {
		enums[ed.Name] = ed
	}
	// A two-segment literal whose first segment is an import prefix is a module
	// or library struct, not an enum variant, so it is skipped. A vendored import
	// whose prefix lint cannot determine makes every two-segment literal unsure.
	prefixes := map[string]bool{}
	unsure := false
	for _, im := range c.prog.Imports {
		prefixes[im.Name] = true
		if im.AsName != "" {
			prefixes[im.AsName] = true
		}
	}
	for _, mi := range c.prog.ModuleImports {
		if p, ok := moduleImportPrefix(mi); ok {
			prefixes[p] = true
		} else {
			unsure = true
		}
	}
	w := walker{expr: func(e parser.Expr) {
		lit, ok := e.(*parser.StructLit)
		if !ok {
			return
		}
		if mod := c.cfg.Modules[lit.NS]; mod != nil {
			c.checkModuleLit(lit, mod)
			return
		}
		if lit.Enum != "" {
			return
		}
		if lit.NS == "" {
			if sd := structs[lit.Name]; sd != nil {
				c.reportLitFields(lit, sd.Fields, fmt.Sprintf("struct `%s`", lit.Name))
			}
			return
		}
		ed := enums[lit.NS]
		if ed == nil || prefixes[lit.NS] || unsure {
			return
		}
		for _, v := range ed.Variants {
			if v.Name == lit.Name {
				if !lit.Bare && len(v.Fields) > 0 {
					c.reportLitFields(lit, v.Fields, fmt.Sprintf("variant `%s.%s`", ed.Name, v.Name))
				}
				return
			}
		}
		c.report("L113", lit, fmt.Sprintf("enum `%s` has no variant `%s`", ed.Name, lit.Name))
	}}
	w.program(c.prog)
}

// checkModuleLit checks a literal of an imported module's type: `m.Struct{...}`
// against the exported struct, `m.Enum.Variant{...}` against the exported
// enum's variant. A name the module does not export is L114.
func (c *checkCtx) checkModuleLit(lit *parser.StructLit, mod *parser.Program) {
	if lit.Enum == "" {
		if sd := exportedStruct(mod, lit.Name); sd != nil {
			declared := sd.Fields
			if stem, ok := bundledStems(c)[lit.NS]; ok {
				// A removed field is L302's.
				declared = append(append([]parser.StructField(nil), declared...), goneFields(stem, lit.Name)...)
			}
			c.reportLitFieldsAllowMissing(lit, declared, fmt.Sprintf("struct `%s.%s`", lit.NS, lit.Name), c.cfg.Bundled[lit.NS])
		}
		return
	}
	ed := exportedEnum(mod, lit.Enum)
	if ed == nil {
		return
	}
	for _, v := range ed.Variants {
		if v.Name == lit.Name {
			if !lit.Bare && len(v.Fields) > 0 {
				c.reportLitFields(lit, v.Fields, fmt.Sprintf("variant `%s.%s.%s`", lit.NS, ed.Name, v.Name))
			}
			return
		}
	}
	c.report("L113", lit, fmt.Sprintf("enum `%s.%s` has no variant `%s`", lit.NS, ed.Name, lit.Name))
}

// reportLitFields reports each unknown field (at the field) and each missing
// declared field (at the literal) of lit against declared.
func (c *checkCtx) reportLitFields(lit *parser.StructLit, declared []parser.StructField, what string) {
	c.reportLitFieldsAllowMissing(lit, declared, what, false)
}

// reportLitFieldsAllowMissing is reportLitFields that, with allowMissing set,
// reports only unknown fields: a bundled module's struct literal may leave
// fields out.
func (c *checkCtx) reportLitFieldsAllowMissing(lit *parser.StructLit, declared []parser.StructField, what string, allowMissing bool) {
	known := make(map[string]bool, len(declared))
	for _, f := range declared {
		known[f.Name] = true
	}
	provided := make(map[string]bool, len(lit.Fields))
	for _, f := range lit.Fields {
		provided[f.Name] = true
		if !known[f.Name] {
			c.reportAt("L113", f.File, f.Line, f.Col, fmt.Sprintf("%s has no field `%s`", what, f.Name))
		}
	}
	if allowMissing {
		return
	}
	for _, f := range declared {
		if !provided[f.Name] && f.Default == nil {
			c.report("L113", lit, fmt.Sprintf("%s literal is missing field `%s` (it has no default)", what, f.Name))
		}
	}
}

// checkDeprecated (L301) reports a call to a deprecated builtin (the table in
// internal/libsig) or to a module function whose docblock carries
// `@deprecated`, either named as a value, or a deprecated field of a bundled module's struct, with what
// to use instead.
func checkDeprecated(c *checkCtx) {
	stems := bundledStems(c)
	typedWalk(c, nil, func(t *typer, e parser.Expr, resolve func(string) *binding) {
		reportFixField(c, t, e, resolve, stems, false)
		if reportDeprecatedExport(c, e) {
			return
		}
		if ref, ok := e.(*parser.QualifiedConstRefExpr); ok {
			if lib, ok := t.libCall(ref.Prefix); ok {
				if d, ok := libsig.Deprecated(lib, ref.Name); ok {
					c.report("L301", ref, fmt.Sprintf("`%s.%s` is deprecated and removed in %s; use %s", ref.Prefix, ref.Name, d.Removed, d.Instead))
				}
				if r := fix.RefRule(lib, "", ref.Name); r != nil && !r.Gone() {
					c.report("L301", ref, r.Message(ref.Prefix))
				}
			}
			return
		}
		qc, ok := e.(*parser.QualifiedCallExpr)
		if !ok || c.cfg.Modules[qc.Prefix] != nil {
			return
		}
		lib, ok := t.libCall(qc.Prefix)
		if !ok {
			return
		}
		if d, ok := libsig.Deprecated(lib, qc.Callee); ok {
			c.report("L301", qc, fmt.Sprintf("`%s.%s` is deprecated and removed in %s; use %s", qc.Prefix, qc.Callee, d.Removed, d.Instead))
		}
		if msg := deprecatedLibCall(t, lib, qc, resolve); msg != "" {
			c.report("L301", qc, msg)
		}
	})
}

// removedShape reports whether a call is one of the removed call shapes
// checkRemoved reports by its arguments, so L109 (arity) and L110 (argument
// types) leave it to L302. With a nil resolve (L109) only the shapes the
// argument count tells apart are known.
func removedShape(t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) bool {
	if (lib == "lists" && qc.Callee == "range" && len(qc.Args) == 2) ||
		(lib == "convert" && qc.Callee == "toString" && len(qc.Args) == 2) ||
		(lib == "io" && len(qc.Args) == 1 && !isStringLit(qc.Args[0]) &&
			(qc.Callee == "printf" || qc.Callee == "sprintf" || qc.Callee == "eprintf")) {
		return true
	}
	if removedDecoderShape(t, lib, qc, resolve) != "" || removedWaitShape(t, lib, qc, resolve) != "" || removedPinOnly(lib, qc) || goneShape(t, lib, qc, resolve) {
		return true
	}
	if resolve == nil {
		return removedArityShape(lib, qc)
	}
	return (lib == "net" && removedNetShape(t, qc, resolve) != "") ||
		removedRestValues(t, lib, qc, resolve) != "" ||
		removedCryptoPassword(t, lib, qc, resolve)
}

// checkPrintfFormat (L117) parses a string-literal format of `io.printf` /
// `sprintf` / `eprintf` with the parser printf runs at call time, so a format
// that would fail on the line that runs is reported when the file is checked:
// a malformed verb or modifier, a verb count that differs from the value
// count, or a value whose static type the verb cannot take. A format that is
// not a literal is not checked.
func checkPrintfFormat(c *checkCtx) {
	typedWalk(c, nil, func(t *typer, e parser.Expr, resolve func(string) *binding) {
		qc, ok := e.(*parser.QualifiedCallExpr)
		if !ok || c.cfg.Modules[qc.Prefix] != nil || len(qc.Args) == 0 {
			return
		}
		if lib, ok := t.libCall(qc.Prefix); !ok || lib != "io" ||
			(qc.Callee != "printf" && qc.Callee != "sprintf" && qc.Callee != "eprintf") {
			return
		}
		lit, ok := qc.Args[0].(*parser.StringLit)
		if !ok {
			return
		}
		name := qc.Prefix + "." + qc.Callee
		verbs, err := iolib.ParseFormat(lit.Value)
		if err != nil {
			c.report("L117", qc, fmt.Sprintf("`%s` format: %v", name, err))
			return
		}
		values := qc.Args[1:]
		if len(verbs) != len(values) {
			c.report("L117", qc, fmt.Sprintf("`%s` format has %d verb(s) for %d value(s)", name, len(verbs), len(values)))
			return
		}
		for i, v := range verbs {
			want, ok := verbTypes[v.Verb]
			if !ok {
				continue
			}
			ty, known := t.typeOf(values[i], resolve)
			if !known || ty.Kind == types.TypeInvalid || (ty.Kind == types.TypeNull && v.NullOK) {
				continue
			}
			if !kindIn(want, ty.Kind) {
				c.report("L117", values[i], fmt.Sprintf("`%%%c` in the `%s` format takes %s, got %s", v.Verb, name, verbWants[v.Verb], ty.Kind))
			}
		}
	})
}

// verbTypes are the static types each printf verb takes (`%v` takes any).
var verbTypes = map[byte][]types.TypeKind{
	'd': {types.TypeInt},
	'f': {types.TypeFloat},
	's': {types.TypeString},
	't': {types.TypeBool},
	'a': {types.TypeList, types.TypeMap},
}

var verbWants = map[byte]string{'d': "int", 'f': "float", 's': "string", 't': "bool", 'a': "a list or map"}

func kindIn(ks []types.TypeKind, k types.TypeKind) bool {
	for _, x := range ks {
		if x == k {
			return true
		}
	}
	return false
}

// isStringLit reports whether an argument is a string literal, which is a
// format and so never the removed one-value shape.
func isStringLit(e parser.Expr) bool {
	switch e.(type) {
	case *parser.StringLit, *parser.InterpStringExpr:
		return true
	}
	return false
}

// checkRemoved (L302) reports a call to a removed builtin (the table in
// internal/libsig) with what to use instead, an import of a module removed
// from the bundle, a call to a removed function of a bundled module, and the
// call shapes removed in 0.28.0 that only their arguments tell apart:
// `io.printf($v)` / `sprintf` / `eprintf` with one value that is certainly
// not a string, the two-bound `lists.range(a, b)`, and the radix form
// `convert.toString(n, radix)`. Also the forms the fix table marks removed, and
// a parameter named like a global.
func checkRemoved(c *checkCtx) {
	reportShadowingParams(c)
	// A bundled module removed from the bundle, imported by its bare name:
	// reported only when the import resolves to nothing, so a file of the
	// user's own under that name is never flagged. A removed function of a
	// bundled module: reported only when the prefix is the bundled file.
	for _, mi := range c.prog.ModuleImports {
		stem, ok := bareModuleStem(mi.Path)
		if !ok {
			continue
		}
		prefix, ok := moduleImportPrefix(mi)
		if !ok {
			continue
		}
		if r, gone := libsig.RemovedModule(stem); gone && c.cfg.Modules[prefix] == nil {
			c.report("L302", mi, fmt.Sprintf("module `%s` was removed from the bundle in %s; use %s", stem, r.Release, r.Instead))
		}
	}
	bundledStem := bundledStems(c)
	typedWalk(c, nil, func(t *typer, e parser.Expr, resolve func(string) *binding) {
		reportFixField(c, t, e, resolve, bundledStem, true)
		if ref, ok := e.(*parser.QualifiedConstRefExpr); ok {
			reportRemovedRef(c, t, bundledStem, ref)
			return
		}
		qc, ok := e.(*parser.QualifiedCallExpr)
		if !ok {
			return
		}
		// A function, builtin or call shape of the fix table removed in this
		// release (M31.27): `jennifer fix` rewrites it.
		if r := fixCallRule(c, t, bundledStem, qc, resolve); r != nil && r.Gone() {
			c.report("L302", qc, r.Message(qc.Prefix)+" (`jennifer fix` rewrites it)")
			return
		}
		if stem, ok := bundledStem[qc.Prefix]; ok {
			if r, gone := libsig.RemovedModuleFunc(stem, qc.Callee); gone {
				c.report("L302", qc, fmt.Sprintf("`%s.%s` was removed in %s; use %s", qc.Prefix, qc.Callee, r.Release, r.Instead))
			}
			return
		}
		if c.cfg.Modules[qc.Prefix] != nil {
			return
		}
		lib, ok := t.libCall(qc.Prefix)
		if !ok {
			return
		}
		if r, ok := libsig.Removed(lib, qc.Callee); ok {
			c.report("L302", qc, fmt.Sprintf("`%s.%s` was removed in %s; use %s", qc.Prefix, qc.Callee, r.Release, r.Instead))
			return
		}
		if lib == "io" && len(qc.Args) == 1 &&
			(qc.Callee == "printf" || qc.Callee == "sprintf" || qc.Callee == "eprintf") {
			if ty, ok := t.typeOf(qc.Args[0], resolve); ok && ty.Kind != types.TypeString {
				c.report("L302", qc, fmt.Sprintf("`%s.%s` with one non-string value was removed in 0.28.0; use `%s.%s(\"%%v\", ...)`", qc.Prefix, qc.Callee, qc.Prefix, qc.Callee))
			}
		}
		// Two bounds are what `a..b` gives, or, counting down, the step -1
		// written out; range keeps the step, which `..` has no form for.
		if lib == "lists" && qc.Callee == "range" && len(qc.Args) == 2 {
			c.report("L302", qc, fmt.Sprintf("`%s.range(a, b)` was removed in 0.28.0; use `a..b`, or `lists.range(a, b, -1)` to count down", qc.Prefix))
		}
		// The radix form renders digits, a presentation printf owns.
		if lib == "convert" && qc.Callee == "toString" && len(qc.Args) == 2 {
			c.report("L302", qc, fmt.Sprintf("`%s.toString(n, radix)` was removed in 0.28.0; use `io.sprintf(\"%%d|base=16\", n)`", qc.Prefix))
		}
		// The call shapes removed in 0.29.0 (M30.25).
		if lib == "net" {
			if msg := removedNetShape(t, qc, resolve); msg != "" {
				c.report("L302", qc, msg)
			}
		}
		checkRemovedCrypto(c, t, lib, qc, resolve)
		checkRemovedDecoders(c, t, lib, qc, resolve)
		checkRemovedSQLDriver(c, lib, qc)
		checkRemovedRestValues(c, t, lib, qc, resolve)
		checkRemovedRestHandles(c, lib, qc)
		checkRemovedWaits(c, t, lib, qc, resolve)
	})
}
