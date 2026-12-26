// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// replNestedFuncLitMsg refuses a func literal the REPL cannot run as a file
// would: its captures come from the resolver, which REPL input does not go
// through (docs/technical/cli_repl.md, "Func literals").
const replNestedFuncLitMsg = "a func literal at the prompt must be written at the top level of an input " +
	"(outside any function or block), or in a file: REPL input is not resolved, so a literal here " +
	"would capture nothing and read enclosing names when called"

// checkReplFuncLits refuses, at load, a function whose parameter shares its
// name with a global (the session's or one this input defines), as a file
// does, and the func literals of a REPL input that would not behave as in a
// file, since EvalInteractive never runs
// parser.Resolve and a literal captures nothing:
//   - one nested in a function body, a block (if / while / for-each / try /
//     match body), a `for` statement, a spawn or another literal, whose
//     enclosing locals it would look up by name when called;
//   - one at the top level of the input whose parameter or local reuses the
//     name of a global (the session's or one this input defines), which a
//     file refuses as shadowing.
//
// A top-level literal reading globals reads them live, as in a file.
func (i *Interpreter) checkReplFuncLits(prog *parser.Program) error {
	inputGlobals := map[string]bool{}
	for _, st := range prog.TopLevel {
		if d, ok := st.(*parser.DefineStmt); ok {
			inputGlobals[d.VarName] = true
		}
	}
	isGlobal := func(name string) bool {
		if inputGlobals[name] {
			return true
		}
		if i.global == nil {
			return false
		}
		_, err := i.global.GetBinding(name)
		return err == nil
	}
	var err error
	var scan func(root parser.Node, nested bool)
	scan = func(root parser.Node, nested bool) {
		parser.Inspect(root, func(n parser.Node) bool {
			if err != nil {
				return false
			}
			if n == root {
				return true
			}
			switch x := n.(type) {
			case *parser.FuncLit:
				if nested {
					line, col := x.Pos()
					err = &runtime.RuntimeError{Msg: replNestedFuncLitMsg, File: x.Filename(), Line: line, Col: col}
					return false
				}
				if err = replLiteralShadow(x.Method, isGlobal); err == nil {
					scan(x.Method.Body, true)
				}
				return false
			case *parser.Block, *parser.SpawnExpr, *parser.ForStmt:
				if !nested {
					scan(n, true)
					return false
				}
			}
			return true
		})
	}
	for _, m := range prog.Methods {
		for _, p := range m.Params {
			if isGlobal(p.Name) {
				return &runtime.RuntimeError{
					Msg:  fmt.Sprintf("parameter %q of function %q shares its name with a top-level variable or constant", p.Name, m.Name),
					File: p.File, Line: p.Line, Col: p.Col,
				}
			}
		}
		if scan(m.Body, true); err != nil {
			return err
		}
	}
	for _, st := range prog.TopLevel {
		if scan(st, false); err != nil {
			return err
		}
	}
	return nil
}

// replLiteralShadow refuses a top-level literal's parameter or local named
// like a global, with the message the resolver gives a file.
func replLiteralShadow(m *parser.MethodDef, isGlobal func(string) bool) error {
	for _, p := range m.Params {
		if isGlobal(p.Name) {
			return &runtime.RuntimeError{
				Msg:  fmt.Sprintf("name %q is already defined in an enclosing scope", p.Name),
				File: p.File, Line: p.Line, Col: p.Col,
			}
		}
	}
	var err error
	parser.Inspect(m.Body, func(n parser.Node) bool {
		if err != nil {
			return false
		}
		var msg string
		switch x := n.(type) {
		case *parser.DefineStmt:
			if isGlobal(x.VarName) {
				msg = fmt.Sprintf("name %q is already defined in an enclosing scope", x.VarName)
			}
		case *parser.ForEachStmt:
			if isGlobal(x.VarName) {
				msg = fmt.Sprintf("for-each iterator %q shadows an enclosing binding", x.VarName)
			}
		case *parser.TryStmt:
			if x.CatchName != "" && isGlobal(x.CatchName) {
				err = &runtime.RuntimeError{
					Msg:  fmt.Sprintf("catch binding %q shadows an enclosing binding", x.CatchName),
					File: x.CatchFile, Line: x.CatchLine, Col: x.CatchCol,
				}
				return false
			}
		}
		if msg != "" {
			line, col := n.Pos()
			err = &runtime.RuntimeError{Msg: msg, File: n.Filename(), Line: line, Col: col}
			return false
		}
		return true
	})
	return err
}
