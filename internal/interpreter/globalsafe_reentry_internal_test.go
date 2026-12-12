// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"os"
	"path/filepath"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/preproc"
)

// M31.31: where a re-entering spawn turns borrow off. A host with a mutable
// global and a module spawn calling a func value hold the hazard; then a module
// method called from its own module borrows, one called from the host copies,
// and a module call's argument that a re-entering call produced (a func value
// the host handed over, which may return a global without a copy) is copied. A
// host with no mutable global holds no hazard at all.
func TestReentryHazardScope(t *testing.T) {
	files := map[string]string{
		"w.j": `export func unused(f as func) as task of int {
    return spawn { return $f(); };
}`,
		"p.j": `export func look(xs as list of int) as int { return $xs[0]; }
export func inner(xs as list of int) as int { return look($xs); }
export func viaHost(f as func) as int { return look($f()); }`,
	}
	run := func(main string) (*Interpreter, *Interpreter) {
		dir := t.TempDir()
		files["main.j"] = main
		for name, src := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		load := func(path string) (*parser.Program, error) {
			src, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			toks, err := lexer.TokenizeWithFile(string(src), path)
			if err != nil {
				return nil, err
			}
			if toks, err = preproc.Process(toks, filepath.Dir(path), path); err != nil {
				return nil, err
			}
			return parser.ParseTokens(toks)
		}
		in := New()
		in.EnableModules(dir, nil, load, func(*Interpreter) {})
		prog, err := load(filepath.Join(dir, "main.j"))
		if err != nil {
			t.Fatal(err)
		}
		if err := in.Run(prog); err != nil {
			t.Fatalf("run: %v", err)
		}
		return in, in.moduleAliases["p"].interp
	}

	in, p := run(`import "./p.j" as p;
import "./w.j" as w;
def g as list of int init [1];
func getG() as list of int { return $g; }`)
	if !in.reentryHazard() {
		t.Fatal("a mutable host global and a re-entering module spawn: want the hazard")
	}
	look := p.methods["look"]
	if !look.GlobalSafe {
		t.Fatal("look: want GlobalSafe")
	}
	if !p.methodBorrowCtx(look) {
		t.Error("look called inside its module: want borrow")
	}
	if p.boundaryBorrowCtx(look) {
		t.Error("look called from the host: want a copy")
	}
	arg := func(m string) parser.Expr {
		r := p.methods[m].Body.Stmts[0].(*parser.ReturnStmt)
		return r.Value.(*parser.CallExpr).Args[0]
	}
	if p.mayCarryHostValue(arg("inner")) {
		t.Error("look($xs): a variable carries no host value")
	}
	if !p.mayCarryHostValue(arg("viaHost")) {
		t.Error("look($f()): a host function's result may be a global itself: want a copy")
	}

	in, p = run(`import "./p.j" as p;
import "./w.j" as w;
def const G as list of int init [1];
func getG() as list of int { return G; }`)
	if in.reentryHazard() {
		t.Error("no mutable host global: want no hazard")
	}
	if !p.boundaryBorrowCtx(p.methods["look"]) {
		t.Error("no hazard: look called from the host borrows")
	}
}
