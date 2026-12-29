// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// moduleReg is the module registry shared across one program run: the
// run-once cache (canonical path -> loaded module), the in-progress load
// stack for cycle detection, the module search path, and the callbacks the
// loader needs to turn a resolved path into a runnable module. Every module
// loads into a fresh sub-interpreter that shares this registry, so
// run-once, depth-first post-order init, and cycle detection all fall out
// of the recursion.
type moduleReg struct {
	cache      map[string]*loadedModule
	resolved   map[string]resolveResult                            // (baseDir, importPath) -> resolution, so a repeated import skips the filesystem walk
	stack      []string                                            // canonical paths currently loading
	search     []string                                            // module search dirs (sysmoddir, then -I dirs)
	sysmodDir  string                                              // search[0], the system module dir ("" = none)
	vendorRoot string                                              // root for `@scope/package` deck imports ("" = none)
	load       func(canonicalPath string) (*parser.Program, error) // lex/preproc/parse a module file
	setup      func(*Interpreter)                                  // install the standard library into a module interpreter
	// loadMu serialises loads: an outermost loadModule (the entry program's
	// imports, a REPL import, plugin.load from any task) holds it across the
	// whole recursion, so stack and resolved need no lock of their own. A
	// module's own imports run inside its holder's load (Interpreter.loading).
	loadMu sync.Mutex
	// active is the load holding loadMu (nil when none), written under it.
	// The chains running that load's constant initialisers, and every task
	// they spawn, carry it (CallChain.initOf): a plugin.load on one of them
	// while the load runs would wait for loadMu, which its own load holds
	// until the initialiser returns, so it is refused instead.
	active *loadToken
	// cacheMu guards cache against moduleByPath and the plugin library, which
	// read it from any task while a plugin.load may be adding to it.
	cacheMu sync.RWMutex
}

// resolveResult caches one module.Resolve outcome (a canonical path or the raw
// error). The error is re-positioned at each call site, so caching the raw error
// keeps a repeated failing import from re-walking the search path while still
// reporting at the right `import` statement.
type resolveResult struct {
	canonical string
	err       error
}

// loadedModule is one initialised module - its own interpreter (holding the
// module's scope and methods) plus the set of top-level names it `export`s.
// Only exported names are reachable through the importer's alias.
type loadedModule struct {
	interp  *Interpreter
	path    string
	ns      string          // module namespace (file stem); struct-identity prefix seen by importers
	exports map[string]bool // top-level names marked `export` (funcs, consts, structs)
	// bundled: the file lives in the system module directory, so it ships with
	// the interpreter and may grow a struct field in any release. A literal of
	// one of its structs may then leave fields out, as a library struct's may.
	bundled bool
}

// isOwnStruct reports whether name is one of the module's own declared named
// types (a struct or an enum), as opposed to a library struct, the reserved
// Error, or a value from another module.
func (m *loadedModule) isOwnStruct(name string) bool {
	// Error is auto-injected into every interpreter's struct table with a
	// single bare (empty-NS, empty-path) identity shared program-wide, so it is
	// never a module's *declared* struct and never takes the module's identity:
	// a module's Error binds to an entry-program `as Error` parameter.
	if name == runtime.ErrorStructName {
		return false
	}
	if _, ok := m.interp.structs[name]; ok {
		return true
	}
	_, ok := m.interp.enums[name]
	return ok
}

// collectExports gathers the names a module publishes: every `export`-marked
// top-level `func`, `def struct`, and `def const`.
func collectExports(prog *parser.Program) map[string]bool {
	exports := map[string]bool{}
	for _, m := range prog.Methods {
		if m.Exported {
			exports[m.Name] = true
		}
	}
	for _, s := range prog.Structs {
		if s.Exported {
			exports[s.Name] = true
		}
	}
	for _, e := range prog.Enums {
		if e.Exported {
			exports[e.Name] = true
		}
	}
	for _, st := range prog.TopLevel {
		if d, ok := st.(*parser.DefineStmt); ok && d.IsConst && d.Exported {
			exports[d.VarName] = true
		}
	}
	return exports
}

// EnableModules wires the module system onto the root interpreter: the base
// directory of the entry file (for local import resolution), the module
// search path (system module dir, then any -I dirs), a loader that turns a
// resolved file into a parsed program, and a setup callback that installs
// the standard library into each module's fresh sub-interpreter.
func (i *Interpreter) EnableModules(baseDir string, searchDirs []string, load func(string) (*parser.Program, error), setup func(*Interpreter)) {
	i.baseDir = baseDir
	i.modReg = &moduleReg{
		cache:    map[string]*loadedModule{},
		resolved: map[string]resolveResult{},
		search:   searchDirs,
		load:     load,
		setup:    setup,
	}
	if len(searchDirs) > 0 {
		i.modReg.sysmodDir = searchDirs[0]
	}
}

// SetVendorRoot sets the root directory for `@scope/package` deck imports (see
// module.FindVendorRoot). Empty leaves `@` imports erroring with guidance. Must
// be called after EnableModules; a no-op if the module system is not enabled.
func (i *Interpreter) SetVendorRoot(dir string) {
	if i.modReg != nil {
		i.modReg.vendorRoot = dir
	}
}

// loadModuleImports processes a program's `import "..."` statements before
// its body runs, so a module is fully initialised before the code that
// imports it (depth-first post-order). Errors here are load-time errors:
// they fail the program before the importer's body and are not catchable
// (an `import` is a declaration, not an expression). Re-importing the same
// module under the same alias is a no-op (see bindModuleAlias), so the REPL can
// re-run an `import` snippet.
func (i *Interpreter) loadModuleImports(prog *parser.Program) error {
	if len(prog.ModuleImports) == 0 {
		return nil
	}
	if i.modReg == nil {
		mi := prog.ModuleImports[0]
		file, line, col := posFor(mi)
		return &runtime.RuntimeError{Msg: "module imports are not enabled in this context (run a program file)", File: file, Line: line, Col: col}
	}
	for _, mi := range prog.ModuleImports {
		m, err := i.loadModule(mi.Path, mi)
		if err != nil {
			return err
		}
		// Bind the alias (the `as NAME` clause, or the file stem) so
		// `NAME.member` resolves into the loaded module at this importer.
		alias := mi.AsName
		if alias == "" {
			alias = moduleStem(mi.Path)
		}
		if err := i.bindModuleAlias(alias, m, mi); err != nil {
			return err
		}
	}
	return nil
}

// moduleStem is the alias a module import binds to with no `as NAME` clause:
// the file stem of the import path (basename without the `.j` suffix).
func moduleStem(importPath string) string {
	return strings.TrimSuffix(filepath.Base(importPath), ".j")
}

// bindModuleAlias makes `alias.member` at this importer resolve into the
// loaded module. The alias must not collide with an active library prefix
// (`use io;` reserves `io`) or a module alias already bound in this program.
func (i *Interpreter) bindModuleAlias(alias string, m *loadedModule, at parser.Node) error {
	if _, taken := i.nsPrefixes[alias]; taken {
		file, line, col := posFor(at)
		return &runtime.RuntimeError{Msg: fmt.Sprintf("module alias %q collides with an imported library namespace; import the module `as` a different name", alias), File: file, Line: line, Col: col}
	}
	if i.moduleAliases == nil {
		i.moduleAliases = map[string]*loadedModule{}
	}
	if existing, dup := i.moduleAliases[alias]; dup {
		// Re-importing the *same* module under the same alias is a harmless
		// no-op (a module is run-once / cached), like a duplicate `use`: a re-run
		// REPL snippet works, and so do two spliced parts that each import what
		// they need (an `include`d file, or a module and its `_test.j` overlay).
		// Binding the alias to a *different* module is still a real collision.
		if existing == m {
			return nil
		}
		file, line, col := posFor(at)
		return &runtime.RuntimeError{Msg: fmt.Sprintf("module alias %q is already bound; import the module `as` a different name", alias), File: file, Line: line, Col: col}
	}
	i.moduleAliases[alias] = m
	return nil
}

// findImpostorStruct walks v (struct fields, list elements, map keys and
// values) for a bare struct or enum (an entry program's own, with no module
// identity) whose name is one of the module's own types. Depth-first; returns
// the first offender. Such a value never passes a parameter check, because a
// module's types carry the module's (stem, path) identity on both sides of
// the boundary; this only names the offender once a module call's argument
// check has failed (moduleArgError).
func findImpostorStruct(v runtime.Value, m *loadedModule) (runtime.Value, bool) {
	switch v.Kind {
	case runtime.KindStruct:
		// A struct carrying a foreign identity - e.g. a `net.Conn` field named
		// "Conn" nested in a genuine module struct - is not an impostor.
		if m.isOwnStruct(v.StructName()) && v.StructNS() == "" && v.ModPath() == "" {
			return v, true
		}
		for _, f := range v.Fields() {
			if imp, found := findImpostorStruct(f.Value, m); found {
				return imp, true
			}
		}
	case runtime.KindEnum:
		// An enum impostor is a bare enum whose type name is module-owned - the
		// enum analogue of the struct case above.
		if m.isOwnStruct(v.StructName()) && v.StructNS() == "" && v.ModPath() == "" {
			return v, true
		}
		for _, f := range v.Fields() {
			if imp, found := findImpostorStruct(f.Value, m); found {
				return imp, true
			}
		}
	case runtime.KindList:
		if types.IsPrimitive(v.ElemTyp()) {
			return runtime.Value{}, false // typed elements of a primitive kind hold no struct
		}
		for _, e := range v.List() {
			if imp, found := findImpostorStruct(e, m); found {
				return imp, true
			}
		}
	case runtime.KindMap:
		if types.IsPrimitive(v.KeyTyp()) && types.IsPrimitive(v.ValTyp()) {
			return runtime.Value{}, false
		}
		for _, e := range v.Map() {
			if imp, found := findImpostorStruct(e.Key, m); found {
				return imp, true
			}
			if imp, found := findImpostorStruct(e.Value, m); found {
				return imp, true
			}
		}
	}
	return runtime.Value{}, false
}

// callModuleMethod dispatches `alias.method(args)` into the loaded module's
// own interpreter: arguments are evaluated in the consumer's environment, and
// the method body runs against the module's globals and methods (via
// CallByNameWith). Arity / type mismatches are repositioned at the consumer's
// call site; a runtime error, `throw`, or `exit` from the module body
// propagates unchanged so `try`/`catch` and exit codes keep working.
func (i *Interpreter) callModuleMethod(m *loadedModule, c *parser.QualifiedCallExpr, env *Environment) (runtime.Value, error) {
	file, line, col := posFor(c)
	md, ok := m.interp.methods[c.Callee]
	if !ok {
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("module %q has no function %q", c.Prefix, c.Callee), File: file, Line: line, Col: col}
	}
	if !m.exports[c.Callee] {
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("%s.%s: %q is not exported from module %q", c.Prefix, c.Callee, c.Callee, c.Prefix), File: file, Line: line, Col: col}
	}
	return i.dispatchModuleMethod(m, md, c, env)
}

// moduleMethodTarget is the pre-resolved descriptor resolveQualifiedRefs stamps
// onto a `QualifiedCallExpr.Fn` for an exported module-alias method call, so
// evalQualifiedCall dispatches straight through dispatchModuleMethod - skipping
// the moduleAliases prefix lookup, the method-existence check, and the export
// check that callModuleMethod performs on the unstamped (REPL / missing /
// private) fallback path. The pointers are stable for the interpreter's life;
// stamping is single-threaded (before any spawn), so concurrent reads are safe.
type moduleMethodTarget struct {
	mod    *loadedModule
	method *parser.MethodDef
}

// dispatchModuleMethod is the shared dispatch core for `alias.method(args)`,
// reached from both the checked callModuleMethod path and the stamped fast path.
// A module's own structs and enums carry the module's (stem, path) identity on
// both sides of the boundary (resolveDeclaredStructNS stamps the module's own
// declared types with it, and its literals and zero values are built with it),
// so a value crosses as it is: nothing is walked, checked for impostors or
// rebuilt. Each argument is evaluated in the consumer's env and bound straight
// into the callee's frame, as evalCall binds a local call, and the body runs
// against the module's own interpreter. The binding mirrors
// callMethodWithDepthRoot, which serves the paths that arrive with an argument
// slice (a func value from another module, meta.call, meta.callMain).
func (i *Interpreter) dispatchModuleMethod(m *loadedModule, md *parser.MethodDef, c *parser.QualifiedCallExpr, env *Environment) (runtime.Value, error) {
	callee := m.interp
	if !md.TakesArgs(len(c.Args), c.Spread) {
		mf, ml, mc := posFor(md)
		return runtime.Value{}, &runtime.RuntimeError{
			Msg:  md.Arity().Fault(fmt.Sprintf("function %q", md.Name), "parameter(s)", len(c.Args), c.Spread),
			File: mf, Line: ml, Col: mc,
		}
	}
	argSnap := c.ArgSnap
	var vals []runtime.Value // a generic call's arguments, evaluated to find the instance
	if len(md.TypeParams) > 0 {
		var err error
		if md, vals, err = i.bindModuleCall(callee, md, c, env); err != nil {
			return runtime.Value{}, err
		}
		argSnap = nil
	}
	callFrame := borrowBlockEnv(effectiveGlobal(callee.global), len(md.Params))
	// Thread the consumer's call-depth counter across the boundary so a chain
	// that recurses through a module call keeps accumulating on one
	// goroutine-local counter and trips the catchable guard (rather than
	// resetting per crossing and overflowing the Go stack).
	//
	// Under module-aware statement profiling the module's own statements add
	// their time to the shared CallChain accumulator, so the enclosing
	// statement's self time already excludes them.
	dc := env.depth
	if dc == nil {
		dc = newDepthCounter()
	}
	callFrame.depth = dc
	// From a module the arguments are module values, which alias no host
	// global (methodBorrowCtx); from the host they may (boundaryBorrowCtx).
	borrowCtx := callee.boundaryBorrowCtx(md)
	if i.isModule {
		borrowCtx = callee.methodBorrowCtx(md)
	}
	callFrame.borrowDefs = borrowCtx
	for idx, p := range md.Params {
		if idx == len(c.Args) || (p.Variadic && !c.Spread) {
			if err := i.bindRest(callee, md, c.Args, vals, env, callFrame, func(k int, want types.Type, v runtime.Value) error {
				elem := p
				elem.Type = want
				return moduleArgError(m, md, c, k, v, elem)
			}); err != nil {
				releaseBlockEnv(callFrame)
				return runtime.Value{}, err
			}
			continue
		}
		var v runtime.Value
		if vals != nil {
			v = vals[idx]
		} else {
			var err error
			env.depth.n++
			v, err = i.evalExpr(c.Args[idx], env)
			env.depth.n--
			if err != nil {
				releaseBlockEnv(callFrame)
				return runtime.Value{}, err
			}
		}
		v = nullToFunc(v, p.Type)
		if !v.MatchesDeclared(p.Type) {
			releaseBlockEnv(callFrame)
			return runtime.Value{}, moduleArgError(m, md, c, idx, v, p)
		}
		var bound runtime.Value
		if c.MoveArg == idx+1 && (!c.MoveGlobal || i.movesGlobal()) {
			bound = stampDeclaredType(v, p.Type) // taken by move: no copy
		} else {
			// An argument a later one may mutate (ArgSnap) is never borrowed.
			argBorrow := borrowCtx && (argSnap == nil || !argSnap[idx]) && (vals != nil || !i.mayCarryHostValue(c.Args[idx]))
			var borrowed bool
			var n int64
			bound, n, borrowed = callee.bindArg(v, p, argBorrow)
			if !borrowed {
				callee.accountCopy(callFrame, bound, n)
				callee.recordParamCopy(v, p)
				if b := env.allocBudget(); b != nil {
					b.Add(n)
				}
			}
		}
		if err := callFrame.DefineAt(idx, p.Name, bound, p.Type, false); err != nil {
			releaseBlockEnv(callFrame)
			return runtime.Value{}, &runtime.RuntimeError{Msg: err.Error(), Line: p.Line, Col: p.Col}
		}
	}
	dc.n++
	if dc.n > limits.MaxCallDepth || stackTooDeep(dc) {
		dc.n--
		releaseBlockEnv(callFrame)
		file, line, col := posFor(c)
		return runtime.Value{}, &runtime.RuntimeError{
			Kind: "limit",
			Msg:  fmt.Sprintf("call stack too deep: exceeded the depth limit of %d nested calls, blocks, and expressions (possible infinite recursion)", limits.MaxCallDepth),
			File: file, Line: line, Col: col,
		}
	}
	if err := chainBytesLimitErr(callFrame); err != nil {
		dc.n--
		releaseBlockEnv(callFrame)
		err.File, err.Line, err.Col = posFor(c)
		return runtime.Value{}, err
	}
	res, err := callee.execBlock(md.Body, callFrame)
	dc.n--
	releaseBlockEnv(callFrame)
	if err != nil {
		switch err.(type) {
		case *runtime.ErrorSignal, *runtime.RuntimeError, *runtime.ExitSignal:
			// A thrown value (whose module structs already carry the identity
			// the consumer's catch names) or a positioned / control-flow error.
			return runtime.Value{}, err
		default:
			file, line, col := posFor(c)
			return runtime.Value{}, &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
	}
	if res.hasBreak || res.hasContinue {
		return runtime.Value{}, unhandledLoopFlowError(res)
	}
	if res.hasReturn {
		return takeReturn(dc), nil
	}
	return callee.fallOff(md)
}

// moduleArgError is the error for argument idx of a module call that does not
// match its parameter p. When the argument holds a bare struct or enum named
// like one of the module's own types (the consumer's own `Point` passed where
// the module wants its `Point`), the message says so at the call site; any
// other mismatch names the parameter's type at its declaration, as the other
// call paths do.
func moduleArgError(m *loadedModule, md *parser.MethodDef, c *parser.QualifiedCallExpr, idx int, v runtime.Value, p parser.Param) error {
	if imp, found := findImpostorStruct(v, m); found {
		what := "struct"
		if imp.Kind == runtime.KindEnum {
			what = "enum"
		}
		file, line, col := posFor(c)
		return &runtime.RuntimeError{Msg: fmt.Sprintf("argument %d to %s.%s: %s %q is not %s.%s (a consumer-defined %s cannot impersonate a module %s)", idx+1, m.ns, c.Callee, what, imp.StructName(), m.ns, imp.StructName(), what, what), File: file, Line: line, Col: col}
	}
	return &runtime.RuntimeError{
		Msg:  fmt.Sprintf("argument %d to %q must be %s, got %s", idx+1, md.Name, p.Type, mismatchLabel(v)),
		File: p.File, Line: p.Line, Col: p.Col,
	}
}

// stampModuleStructType verifies `alias.Struct` names an exported struct of the
// module and rewrites the declared type from the importer's alias to the
// module's identity: StructNS to the stem (display) and ModPath to the module's
// canonical path (identity), so it matches the identity a module value carries
// once it crosses the boundary - and stays distinct from a same-stem struct in
// another module.
func (i *Interpreter) stampModuleStructType(t *types.Type, mod *loadedModule, at parser.Node) error {
	file, line, col := posFor(at)
	if !mod.isOwnStruct(t.StructName) {
		return &runtime.RuntimeError{Msg: fmt.Sprintf("module %q has no struct %q", t.StructNS, t.StructName), File: file, Line: line, Col: col}
	}
	if !mod.exports[t.StructName] {
		return &runtime.RuntimeError{Msg: fmt.Sprintf("%s.%s: struct %q is not exported from module %q", t.StructNS, t.StructName, t.StructName, t.StructNS), File: file, Line: line, Col: col}
	}
	t.StructNS = mod.ns
	t.ModPath = mod.path
	return nil
}

// libraryOwnsType reports whether a type written `ns.Name`, not yet stamped
// with a module (ModPath empty), names a type of a library this program uses
// (`use json;` and `json.Value`). Such a name is the library's even when a
// loaded module's file stem is also ns and declares Name: the module's type
// is still reachable by its alias (`jm.Value`), the library's by no other
// spelling.
func (i *Interpreter) libraryOwnsType(t *types.Type) bool {
	if t.ModPath != "" {
		return false
	}
	canonical, lib := i.nsPrefixes[t.StructNS]
	if !lib {
		return false
	}
	_, ok := i.NSStructs[nsKey{NS: canonical, Name: t.StructName}]
	return ok
}

// ownTypeIdentity is the (StructNS, ModPath) identity this interpreter's own
// declared structs and enums carry: the module's (stem, canonical path) in a
// module, so a module's values and types match what its importers name as
// `alias.Struct`, and ("", "") in the entry program or REPL. The reserved
// Error struct is the exception: it is bare everywhere.
func (i *Interpreter) ownTypeIdentity() (ns, modPath string) {
	return i.moduleNS, i.modulePath
}

// ownModPath reports whether modPath is this module's own identity (never true
// in the entry program, whose own types carry no ModPath).
func (i *Interpreter) ownModPath(modPath string) bool {
	return modPath != "" && modPath == i.modulePath
}

// localTypeRef reports whether t names a struct or enum declared in this
// interpreter: a bare name (not yet stamped, or the entry program's own) or one
// stamped with this module's own identity.
func (i *Interpreter) localTypeRef(t types.Type) bool {
	if t.Kind != types.TypeStruct {
		return false
	}
	if t.ModPath != "" {
		return t.ModPath == i.modulePath
	}
	return t.StructNS == ""
}

// resolveDeclaredStructNS resolves every struct type reachable through a
// declared type - the type itself plus any list / map / task element types -
// rewriting an importer's module alias to the module's stem and a library
// alias to its canonical namespace, a module's own bare type name to the
// module's identity (ownTypeIdentity), and verifying each named struct exists. It
// is the recursive form of the per-struct resolution, so a `list of
// alias.Struct` (or `map of K to alias.Struct`) element type is stamped just
// like a bare `alias.Struct` and matches the identity a value carries once it
// crosses the boundary. Non-struct types (scalars, list-of-int, ...) simply
// recurse into their nil sub-types and are left untouched.
func (i *Interpreter) resolveDeclaredStructNS(t *types.Type, at parser.Node) error {
	if t == nil {
		return nil
	}
	// Already stamped (idempotent no-op). A shared node re-reached from a loop
	// body or a concurrent goroutine reads this flag and returns without
	// touching StructNS, so there is no re-stamp - and no write-write race.
	if t.Resolved {
		return nil
	}
	if t.Kind == types.TypeStruct && i.ownModPath(t.ModPath) {
		// This module's own type, stamped by an earlier pass whose element /
		// key / value sub-type failed to resolve: nothing to redo at this level.
	} else if t.Kind == types.TypeStruct {
		// A module struct is named either by the importer's alias (first pass)
		// or, once stamped, by the module's own stem. Recognising the stem
		// keeps re-resolution idempotent: this same DefineStmt type is
		// re-resolved every time the `def` runs (e.g. once per loop
		// iteration), and after the first pass its namespace is the stem, not
		// the alias. moduleByNS also lets a value's canonical stem name the
		// type directly.
		mod, ok := i.moduleAliases[t.StructNS]
		if !ok {
			if byStem := i.moduleByNS(t.StructNS); byStem != nil && byStem.isOwnStruct(t.StructName) && !i.libraryOwnsType(t) {
				mod, ok = byStem, true
			}
		}
		if ok {
			// `alias.Struct` (or already-stamped `stem.Struct`) naming a module
			// struct: verify it is exported and stamp the module's namespace.
			if err := i.stampModuleStructType(t, mod, at); err != nil {
				return err
			}
		} else if t.StructNS != "" {
			canonical, err := i.resolveNamespacePrefix(t.StructNS)
			if err != nil {
				file, line, col := posFor(at)
				return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
			}
			if _, ok := i.NSStructs[nsKey{NS: canonical, Name: t.StructName}]; !ok {
				file, line, col := posFor(at)
				return &runtime.RuntimeError{Msg: fmt.Sprintf("unknown struct type %s.%s", t.StructNS, t.StructName), File: file, Line: line, Col: col}
			}
			t.StructNS = canonical
		} else {
			_, isStruct := i.structs[t.StructName]
			_, isEnum := i.enums[t.StructName]
			if !isStruct && !isEnum {
				file, line, col := posFor(at)
				return &runtime.RuntimeError{Msg: fmt.Sprintf("unknown struct type %q", t.StructName), File: file, Line: line, Col: col}
			}
			// A bare name inside a module names one of the module's own types:
			// stamp the module's (stem, path) identity, the one its importers
			// use, so a value of it is the same type on both sides of the
			// boundary. Error keeps its single program-wide bare identity. In
			// the entry program both are empty and the type stays bare.
			if t.StructName != runtime.ErrorStructName {
				t.StructNS, t.ModPath = i.ownTypeIdentity()
			}
		}
	}
	if err := i.resolveDeclaredStructNS(t.Element, at); err != nil {
		return err
	}
	if err := i.resolveDeclaredStructNS(t.KeyType, at); err != nil {
		return err
	}
	if err := i.resolveDeclaredStructNS(t.ValType, at); err != nil {
		return err
	}
	if t.Sig != nil {
		for k := range t.Sig.Params {
			if err := i.resolveDeclaredStructNS(&t.Sig.Params[k], at); err != nil {
				return err
			}
		}
		if err := i.resolveDeclaredStructNS(t.Sig.Result, at); err != nil {
			return err
		}
		if err := i.checkOptionalSlot(t.Sig, at); err != nil {
			return err
		}
	}
	// Mark resolved only after the whole type (and its element / key / value
	// sub-types) resolved cleanly, so a type a best-effort pass left unstamped
	// (an unknown or aliased-canonical name) is retried - and errors - at
	// execution, at its original position.
	t.Resolved = true
	return nil
}

// resolveDeclaredTypesOnce stamps every declared struct type in the program a
// single time, before execution begins, so the per-execution re-resolve in
// execDefine is a guarded no-op write. Method bodies and spawn bodies are
// shared AST that concurrent goroutines re-execute, so stamping the node here -
// once, single-threaded, from Run before any goroutine launches - is what keeps
// a `def x as mod.Struct` reached from two goroutines off a write-write race on
// the shared type node. A type naming no struct or enum is a load error
// (M31.15): the first in source order is returned, so a program fails before
// its first statement even when the bad type sits in code that never runs.
// Runs after loadModuleImports because it needs i.moduleAliases populated.
func (i *Interpreter) resolveDeclaredTypesOnce(prog *parser.Program) error {
	if prog == nil {
		return nil
	}
	i.declTypeErr = nil
	// Stamp struct field types so a `def struct Line { from as mod.Point };`
	// field carries the module's (stem, path) identity and matches the module
	// struct value stored into it. Field checks (at literal construction and
	// field assignment) are the only place a module-struct field type is
	// compared, and without this the field keeps its bare / alias namespace and
	// fails MatchesDeclared ("expects mod.Point, got struct") - even though the
	// same module struct works fine as a variable / parameter type. The StructDef
	// pointers are shared with i.structs, so this stamps the hoisted defs too;
	// resolveDeclaredStructNS recurses into `list` / `map` element types, so a
	// `list of mod.Point` field resolves as well. Best-effort like the rest: an
	// unresolvable field type is left unstamped for the field check to error on.
	for _, sd := range prog.Structs {
		if sd == nil {
			continue
		}
		for fi := range sd.Fields {
			f := &sd.Fields[fi]
			i.noteDeclType(i.resolveDeclaredStructNS(&f.Type, sd), f.File, f.Line, f.Col)
		}
	}
	// Enum variant field types get the same treatment as struct fields: a
	// `Circle { c as mod.Point }` payload field must carry the module identity
	// so its construction / field check matches the module struct value.
	for _, ed := range prog.Enums {
		if ed == nil {
			continue
		}
		for vi := range ed.Variants {
			for fi := range ed.Variants[vi].Fields {
				f := &ed.Variants[vi].Fields[fi]
				i.noteDeclType(i.resolveDeclaredStructNS(&f.Type, ed), f.File, f.Line, f.Col)
			}
		}
	}
	for _, s := range prog.TopLevel {
		i.declTypesStmt(s)
	}
	for _, m := range prog.Methods {
		if m != nil {
			i.declTypesMethod(m)
		}
	}
	return i.declTypeErr
}

// declTypesMethod stamps a function's parameter and result types and the
// declarations in its body: a named function's or a func literal's.
func (i *Interpreter) declTypesMethod(m *parser.MethodDef) {
	// Stamp parameter types so a `func f(s as mod.Struct)` param carries the
	// module's (stem, path) identity and matches the value passed in - the
	// arg check at the call site is the only place a module-struct param is
	// compared, and it happens in the module's own interpreter.
	for pi := range m.Params {
		p := &m.Params[pi]
		i.noteDeclType(i.resolveDeclaredStructNS(&p.Type, m), p.File, p.Line, p.Col)
	}
	// The declared return type, checked at every `return` (M30.21).
	i.noteDeclType(i.resolveDeclaredStructNS(m.ReturnType, m), "", 0, 0)
	if m.Body == nil {
		return
	}
	for _, s := range m.Body.Stmts {
		i.declTypesStmt(s)
	}
}

// declTypeArgs stamps the type arguments of a call (M33.1).
func (i *Interpreter) declTypeArgs(ts []types.Type, at parser.Node) {
	for k := range ts {
		i.noteDeclType(i.resolveDeclaredStructNS(&ts[k], at), "", 0, 0)
	}
}

// noteDeclType keeps the first declared-type error in source order. file, line
// and col, when set, replace the error's position with the declaring field's
// or parameter's, which is where the type is written; otherwise the error keeps
// the position of its statement or function.
func (i *Interpreter) noteDeclType(err error, file string, line, col int) {
	if err == nil {
		return
	}
	if re, ok := err.(*runtime.RuntimeError); ok && line > 0 {
		cp := *re
		cp.File, cp.Line, cp.Col = file, line, col
		err = &cp
	}
	if i.declTypeErr == nil || declErrBefore(err, i.declTypeErr) {
		i.declTypeErr = err
	}
}

// declErrBefore reports whether a comes before b in the same file.
func declErrBefore(a, b error) bool {
	ra, okA := a.(*runtime.RuntimeError)
	rb, okB := b.(*runtime.RuntimeError)
	if !okA || !okB || ra.File != rb.File {
		return false
	}
	return ra.Line < rb.Line || (ra.Line == rb.Line && ra.Col < rb.Col)
}

func (i *Interpreter) declTypesBlock(b *parser.Block) {
	if b == nil {
		return
	}
	for _, s := range b.Stmts {
		i.declTypesStmt(s)
	}
}

func (i *Interpreter) declTypesStmt(s parser.Stmt) {
	switch st := s.(type) {
	case *parser.DefineStmt:
		i.noteDeclType(i.resolveDeclaredStructNS(&st.VarType, st), "", 0, 0)
		i.declTypesExpr(st.InitExpr)
	case *parser.AssignStmt:
		i.declTypesExpr(st.Value)
	case *parser.IndexAssignStmt:
		i.declTypesExpr(st.Target)
		i.declTypesExpr(st.Value)
	case *parser.AppendStmt:
		i.declTypesExpr(st.Target)
		i.declTypesExpr(st.Value)
	case *parser.FieldAssignStmt:
		i.declTypesExpr(st.Target)
		i.declTypesExpr(st.Value)
	case *parser.IfStmt:
		i.declTypesExpr(st.Cond)
		i.declTypesBlock(st.Then)
		for idx := range st.ElseIfs {
			i.declTypesExpr(st.ElseIfs[idx])
			i.declTypesBlock(st.ElseIfBodies[idx])
		}
		i.declTypesBlock(st.Else)
	case *parser.WhileStmt:
		i.declTypesExpr(st.Cond)
		i.declTypesBlock(st.Body)
	case *parser.ForStmt:
		i.declTypesStmt(st.Init)
		i.declTypesExpr(st.Cond)
		i.declTypesStmt(st.Step)
		i.declTypesBlock(st.Body)
	case *parser.ForEachStmt:
		i.declTypesExpr(st.Coll)
		i.declTypesBlock(st.Body)
	case *parser.RepeatStmt:
		i.declTypesBlock(st.Body)
		i.declTypesExpr(st.Cond)
	case *parser.ReturnStmt:
		i.declTypesExpr(st.Value)
	case *parser.ExitStmt:
		i.declTypesExpr(st.Code)
	case *parser.ThrowStmt:
		i.declTypesExpr(st.Value)
	case *parser.DeferStmt:
		// A spawn (whose body a goroutine re-executes) can hide in the
		// deferred call's arguments: `defer f(spawn { ... });`.
		i.declTypesExpr(st.Call)
	case *parser.TryStmt:
		i.declTypesBlock(st.Body)
		i.declTypesBlock(st.CatchBody)
	case *parser.MatchStmt:
		// A `def x as T` inside a `when` / `else` arm must be stamped here, not
		// lazily at execution: lazy stamping writes the shared AST node and races
		// when the arm runs in concurrent spawn bodies.
		i.declTypesExpr(st.Subject)
		for idx := range st.Arms {
			for _, v := range st.Arms[idx].Values {
				i.declTypesExpr(v)
			}
			i.declTypesBlock(st.Arms[idx].Body)
		}
		i.declTypesBlock(st.Else)
	case *parser.ExprStmt:
		i.declTypesExpr(st.Expr)
	case *parser.Block:
		i.declTypesBlock(st)
	}
}

// declTypesExpr descends only where a DefineStmt can hide - inside a spawn
// body (whose statements a goroutine re-executes) and inside sub-expressions
// that may nest a spawn.
func (i *Interpreter) declTypesExpr(e parser.Expr) {
	switch ex := e.(type) {
	case nil:
		return
	case *parser.SpawnExpr:
		for _, s := range ex.Body {
			i.declTypesStmt(s)
		}
	case *parser.FuncLit:
		i.declTypesMethod(ex.Method)
	case *parser.CallExpr:
		i.declTypeArgs(ex.TypeArgs, ex)
		for _, a := range ex.Args {
			i.declTypesExpr(a)
		}
	case *parser.QualifiedCallExpr:
		i.declTypeArgs(ex.TypeArgs, ex)
		for _, a := range ex.Args {
			i.declTypesExpr(a)
		}
	case *parser.BinaryExpr:
		i.declTypesExpr(ex.Left)
		i.declTypesExpr(ex.Right)
	case *parser.UnaryExpr:
		i.declTypesExpr(ex.Operand)
	case *parser.LenExpr:
		i.declTypesExpr(ex.Operand)
	case *parser.IndexExpr:
		i.declTypesExpr(ex.Target)
		i.declTypesExpr(ex.Index)
	case *parser.FieldAccessExpr:
		i.declTypesExpr(ex.Target)
	case *parser.ListLit:
		for _, el := range ex.Elements {
			i.declTypesExpr(el)
		}
	case *parser.MapLit:
		for k := range ex.Keys {
			i.declTypesExpr(ex.Keys[k])
			i.declTypesExpr(ex.Values[k])
		}
	case *parser.StructLit:
		for _, f := range ex.Fields {
			i.declTypesExpr(f.Expr)
		}
	case *parser.CallValueExpr:
		i.declTypesExpr(ex.Callee)
		for _, a := range ex.Args {
			i.declTypesExpr(a)
		}
	case *parser.RangeExpr:
		i.declTypesExpr(ex.Lo)
		i.declTypesExpr(ex.Hi)
	case *parser.SliceExpr:
		i.declTypesExpr(ex.Target)
		i.declTypesExpr(ex.Lo)
		i.declTypesExpr(ex.Hi)
	case *parser.InterpStringExpr:
		// Uniform with the other walkers: descend into each `{expr}` slot. A slot
		// holds no type declaration today, so this stamps nothing, but it keeps the
		// walker family complete for the next node kind that does.
		for p := range ex.Parts {
			i.declTypesExpr(ex.Parts[p].Expr)
		}
	}
}

// moduleByNS returns a loaded module whose namespace (file stem) is ns, or
// nil. It recognises an already-stamped module struct type, whose StructNS is
// the stem rather than an importer alias, so resolveDeclaredStructNS is
// idempotent across repeated executions of the same declaration.
func (i *Interpreter) moduleByNS(ns string) *loadedModule {
	if ns == "" {
		return nil
	}
	// Return a match only when the stem identifies exactly one module. Two
	// modules can now share a stem (they are distinguished by canonical path),
	// so a bare-stem lookup is ambiguous - fall through to nil (forcing the
	// alias) rather than pick one arbitrarily.
	var found *loadedModule
	for _, m := range i.moduleAliases {
		if m.ns == ns {
			if found != nil && found.path != m.path {
				return nil
			}
			found = m
		}
	}
	return found
}

// moduleByPath returns the loaded module with the given canonical path, or
// nil. Unlike moduleByNS this is never ambiguous: the canonical path IS the
// module identity, so it resolves correctly even when two loaded modules
// share a file stem. Prefer it whenever a Value / Type carries a ModPath.
func (i *Interpreter) moduleByPath(path string) *loadedModule {
	if path == "" {
		return nil
	}
	for _, m := range i.moduleAliases {
		if m.path == path {
			return m
		}
	}
	// A module imported only by another module: its structs reach this
	// program inside the other module's values (`outer.Wrap` holding an
	// `inner.Thing`). The run's registry holds every loaded module.
	if i.modReg != nil {
		i.modReg.cacheMu.RLock()
		m, ok := i.modReg.cache[path]
		i.modReg.cacheMu.RUnlock()
		if ok {
			return m
		}
	}
	return nil
}

// moduleConst reads `alias.NAME`, a constant declared at the module's top
// level, from the loaded module's global scope.
func (i *Interpreter) moduleConst(m *loadedModule, c *parser.QualifiedConstRefExpr) (runtime.Value, error) {
	b, err := m.interp.global.GetBinding(c.Name)
	if md, isFn := m.interp.methods[c.Name]; isFn && (err != nil || !b.IsConst) {
		// An exported module function without `(` is the function as a value,
		// running in its module (M30.20).
		if !m.exports[c.Name] {
			file, line, col := posFor(c)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("%s.%s: %q is not exported from module %q", c.Prefix, c.Name, c.Name, c.Prefix), File: file, Line: line, Col: col}
		}
		return runtime.FuncValIn(md, m.interp), nil
	}
	if err != nil || !b.IsConst {
		file, line, col := posFor(c)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("module %q has no constant %q", c.Prefix, c.Name), File: file, Line: line, Col: col}
	}
	if !m.exports[c.Name] {
		file, line, col := posFor(c)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("%s.%s: %q is not exported from module %q", c.Prefix, c.Name, c.Name, c.Prefix), File: file, Line: line, Col: col}
	}
	return b.Value, nil
}

// checkModuleDeclarationsOnly enforces the module top-level grammar: a module
// may contain only declarations - `def const`, `def struct`, `func`, `use`,
// and `import`. Structs, methods, and imports are collected into their own
// Program slices, so `TopLevel` must contain nothing but `def const`
// statements. A mutable `def` or a free-standing statement (assignment, bare
// expression, `if` / `while` / `for` / `repeat`) is a positioned load-time
// error: modules hold no mutable state and have no init body beyond their
// constant initializers. Scripts run through the CLI never reach here, so they
// keep top-level mutable `def` and free-standing statements.
func checkModuleDeclarationsOnly(prog *parser.Program) error {
	for _, s := range prog.TopLevel {
		if d, ok := s.(*parser.DefineStmt); ok && d.IsConst {
			continue // `def const NAME ...;` is the one allowed top-level statement
		}
		file, line, col := posFor(s)
		msg := "a module's top level allows only declarations (`def const`, `def struct`, `func`, `use`, `import`); free-standing statements are not allowed"
		if d, ok := s.(*parser.DefineStmt); ok && !d.IsConst {
			msg = "mutable `def` is not allowed at a module's top level (a module holds no mutable state); use `def const` for a module constant"
		}
		return &runtime.RuntimeError{Msg: msg, File: file, Line: line, Col: col}
	}
	return nil
}

// checkReferentialClosure enforces that a module's public surface is
// self-contained: an exported struct field, enum payload field or function
// parameter whose type names one of the module's *private* structs is a
// positioned error at the annotation - a caller could receive or be asked for
// a value of a type it can never name. Library / namespaced struct types
// (StructNS != "") always cross the boundary freely, so only the module's own
// bare struct types are checked. A function's result carries no declared type,
// so a private struct it returns is not seen here.
func checkReferentialClosure(prog *parser.Program, exports map[string]bool) error {
	moduleStructs := map[string]bool{}
	for _, s := range prog.Structs {
		moduleStructs[s.Name] = true
	}
	// privateStructIn returns the name of a private module struct reachable
	// through t (directly, as a list / map / task element, or in a func
	// signature), or "". A channel's element may be private: an exported handle
	// struct keeps the module's own state in one (`pending as channel of T`).
	var privateStructIn func(t types.Type) string
	privateStructIn = func(t types.Type) string {
		switch t.Kind {
		case types.TypeStruct:
			if t.StructNS == "" && moduleStructs[t.StructName] && !exports[t.StructName] {
				return t.StructName
			}
		case types.TypeList, types.TypeTask:
			if t.Element != nil {
				return privateStructIn(*t.Element)
			}
		case types.TypeFunc:
			if t.Sig == nil {
				return ""
			}
			for _, p := range t.Sig.Params {
				if n := privateStructIn(p); n != "" {
					return n
				}
			}
			if t.Sig.Result != nil {
				return privateStructIn(*t.Sig.Result)
			}
		case types.TypeMap:
			if t.KeyType != nil {
				if n := privateStructIn(*t.KeyType); n != "" {
					return n
				}
			}
			if t.ValType != nil {
				return privateStructIn(*t.ValType)
			}
		}
		return ""
	}
	for _, s := range prog.Structs {
		if !s.Exported {
			continue
		}
		for _, f := range s.Fields {
			if bad := privateStructIn(f.Type); bad != "" {
				return &runtime.RuntimeError{Msg: fmt.Sprintf("exported struct %q exposes private struct %q through field %q; `export` %q too, or drop the field", s.Name, bad, f.Name, bad), File: f.File, Line: f.Line, Col: f.Col}
			}
		}
	}
	for _, e := range prog.Enums {
		if !e.Exported {
			continue
		}
		for _, v := range e.Variants {
			for _, f := range v.Fields {
				if bad := privateStructIn(f.Type); bad != "" {
					return &runtime.RuntimeError{Msg: fmt.Sprintf("exported enum %q exposes private struct %q through field %q of variant %q; `export` %q too, or drop the field", e.Name, bad, f.Name, v.Name, bad), File: f.File, Line: f.Line, Col: f.Col}
				}
			}
		}
	}
	for _, m := range prog.Methods {
		if !m.Exported {
			continue
		}
		for _, p := range m.Params {
			if bad := privateStructIn(p.Type); bad != "" {
				return &runtime.RuntimeError{Msg: fmt.Sprintf("exported func %q takes private struct %q as parameter %q; `export` %q too", m.Name, bad, p.Name, bad), File: p.File, Line: p.Line, Col: p.Col}
			}
		}
	}
	return nil
}

// rejectExportInScript fails a program that carries an `export` marker but is
// run as a script (not loaded as a module): exports only mean something to an
// importer, and a script has none. Positioned at the marked declaration.
func rejectExportInScript(prog *parser.Program) error {
	const msg = "`export` is only allowed in a module; this file is run as a script, which has no importers"
	for _, m := range prog.Methods {
		if m.Exported {
			file, line, col := posFor(m)
			return &runtime.RuntimeError{Msg: msg, File: file, Line: line, Col: col}
		}
	}
	for _, s := range prog.Structs {
		if s.Exported {
			file, line, col := posFor(s)
			return &runtime.RuntimeError{Msg: msg, File: file, Line: line, Col: col}
		}
	}
	for _, e := range prog.Enums {
		if e.Exported {
			file, line, col := posFor(e)
			return &runtime.RuntimeError{Msg: msg, File: file, Line: line, Col: col}
		}
	}
	for _, st := range prog.TopLevel {
		if d, ok := st.(*parser.DefineStmt); ok && d.Exported {
			file, line, col := posFor(d)
			return &runtime.RuntimeError{Msg: msg, File: file, Line: line, Col: col}
		}
	}
	return nil
}

// loadToken is one outermost load; done is set when it releases loadMu.
type loadToken struct {
	done atomic.Bool
}

// running reports whether the load t is still in progress.
func (t *loadToken) running() bool { return t != nil && !t.done.Load() }

// beginLoad takes loadMu for an outermost load and returns the function that
// ends it.
func (reg *moduleReg) beginLoad() (end func()) {
	reg.loadMu.Lock()
	t := &loadToken{}
	reg.active = t
	return func() {
		t.done.Store(true)
		reg.active = nil
		reg.loadMu.Unlock()
	}
}

// loadModule resolves importPath (relative to this interpreter's base dir,
// or the search path for a bare module name), then loads and runs the
// module exactly once, returning the cached instance. `at` positions any
// resolution / cycle error at the import statement.
func (i *Interpreter) loadModule(importPath string, at parser.Node) (*loadedModule, error) {
	reg := i.modReg
	// A module's own imports load inside the load of that module, whose
	// outermost caller holds loadMu already.
	if !i.loading {
		defer reg.beginLoad()()
	}
	return i.loadModuleLocked(importPath, at)
}

// loadModuleLocked is loadModule for a caller holding reg.loadMu.
func (i *Interpreter) loadModuleLocked(importPath string, at parser.Node) (*loadedModule, error) {
	reg := i.modReg
	// Resolution depends on the import string and the importing file's dir (for a
	// local `./` import); the search path and vendor root are fixed per registry.
	// Cache by (baseDir, importPath) so the same import - the common diamond where
	// two files import one module - skips a repeat filesystem walk.
	rkey := i.baseDir + "\x00" + importPath
	rr, ok := reg.resolved[rkey]
	if !ok {
		c, e := module.Resolve(importPath, i.baseDir, reg.search, reg.vendorRoot)
		rr = resolveResult{canonical: c, err: e}
		reg.resolved[rkey] = rr
	}
	if rr.err != nil {
		file, line, col := posFor(at)
		return nil, &runtime.RuntimeError{Msg: rr.err.Error(), File: file, Line: line, Col: col}
	}
	canonical := rr.canonical

	// Cycle: the module is already on the load stack.
	for _, p := range reg.stack {
		if p == canonical {
			file, line, col := posFor(at)
			chain := strings.Join(append(append([]string{}, reg.stack...), canonical), " -> ")
			return nil, &runtime.RuntimeError{Msg: "module cycle: " + chain, File: file, Line: line, Col: col}
		}
	}

	// Run-once: already loaded and initialised.
	if m, ok := reg.cache[canonical]; ok {
		return m, nil
	}

	// Parse the module file (errors are positioned in that file).
	modProg, err := reg.load(canonical)
	if err != nil {
		return nil, err
	}
	if err := checkModuleDeclarationsOnly(modProg); err != nil {
		return nil, err
	}
	exports := collectExports(modProg)
	if err := checkReferentialClosure(modProg, exports); err != nil {
		return nil, err
	}

	// A fresh sub-interpreter is the module's own scope; it shares the
	// registry so its own imports use the same cache / stack.
	sub := New()
	reg.setup(sub)
	sub.modReg = reg
	sub.baseDir = filepath.Dir(canonical)
	sub.isModule = true                  // enables `export`; a script (CLI Run) rejects it
	sub.host = i.Host()                  // entry program, so meta.callMain reaches its handlers
	sub.moduleNS = moduleStem(canonical) // stem, the display half of its own types' identity
	sub.modulePath = canonical           // canonical path, the identity half
	// The module writes and reads where the entry program does: `profile`
	// moves program output to stderr, a test captures it in a buffer.
	sub.Out, sub.Err, sub.In = i.Out, i.Err, i.In
	// Under `jennifer profile` (profModules on), instrument the module too: share
	// the entry program's collector so the module's statements record against
	// their own file positions, and carry the flag onward so a module the module
	// imports is instrumented as well. The collector is concurrency-safe, and the
	// caller's self/cum accounting is corrected at the dispatch seam
	// (dispatchModuleMethod), so a module call's time is not double-counted.
	if i.prof != nil && i.profModules {
		sub.SetProfiler(i.prof, i.profStmts, i.profCalls, i.profAllocs)
		sub.sampler, sub.sampleTick = i.sampler, i.sampleTick
		sub.profModules = true
	}
	// Under `jennifer debug`, the module's statements stop at breakpoints and
	// steps like the entry program's.
	sub.dbg = i.dbg

	reg.stack = append(reg.stack, canonical)
	sub.loading = true
	runErr := sub.Run(modProg) // loads sub's imports (post-order), then runs its body
	sub.loading = false
	reg.stack = reg.stack[:len(reg.stack)-1]
	if runErr != nil {
		return nil, runErr
	}

	m := &loadedModule{interp: sub, path: canonical, ns: moduleStem(canonical), exports: exports,
		bundled: module.InDir(canonical, reg.sysmodDir)}
	reg.cacheMu.Lock()
	reg.cache[canonical] = m
	reg.cacheMu.Unlock()
	return m, nil
}
