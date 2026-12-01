// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"bytes"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// runTasks runs src with io and task installed.
func runTasks(t *testing.T, src string) (string, error) {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		return "", err
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	tasklib.Install(in)
	err = in.Run(prog)
	return buf.String(), err
}

// A spawn body is resolved: its own bindings and the enclosing locals it reads
// take slots in its frame, a captured global stays name-based.
func TestSpawnBodyResolution(t *testing.T) {
	prog, err := parser.Parse(`def g as int init 1;
func f(n as int) {
    def t as task of int init spawn {
        def i as int init 0;
        while ($i < $n) { $i = $i + $g; }
        return $i;
    };
    return 0;
}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := parser.Resolve(prog); err != nil {
		t.Fatal(err)
	}
	def := prog.Methods[0].Body.Stmts[0].(*parser.DefineStmt)
	sp := def.InitExpr.(*parser.SpawnExpr)
	if len(sp.Captured) != 1 || sp.Captured[0].Name != "n" {
		t.Fatalf("captured slots = %+v, want just n", sp.Captured)
	}
	if sp.NumSlots != 2 {
		t.Errorf("NumSlots = %d, want 2 (i and the captured n)", sp.NumSlots)
	}
	loop := sp.Body[1].(*parser.WhileStmt)
	cond := loop.Cond.(*parser.BinaryExpr)
	for _, v := range []*parser.VarExpr{cond.Left.(*parser.VarExpr), cond.Right.(*parser.VarExpr)} {
		if v.Slot < 0 {
			t.Errorf("$%s in the body has no slot", v.Name)
		}
	}
	step := loop.Body.Stmts[0].(*parser.AssignStmt).Value.(*parser.BinaryExpr)
	if g := step.Right.(*parser.VarExpr); g.Slot != -1 {
		t.Errorf("captured global $g has slot %d, want name-based (-1)", g.Slot)
	}
}

// Captured locals and globals keep value semantics in a resolved body: the
// task changes its own copies, a function it calls sees its write to a
// global, a nested spawn reads the outer task's copy.
func TestResolvedSpawnBodySemantics(t *testing.T) {
	out, err := runTasks(t, `use io;
use task;
def g as int init 1;
func readG() { return $g; }
func main() {
    def n as int init 10;
    def xs as list of int init [1, 2];
    def t as task of string init spawn {
        $g = 5;
        $n = $n + 1;
        $xs[0] = 99;
        def u as task of int init spawn { return $n + $xs[0]; };
        return "{readG()} {$n} {task.wait($u)}";
    };
    io.printf("%s | %d %d %d\n", task.wait($t), $g, $n, $xs[0]);
}
main();`)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out); got != "5 11 110 | 1 10 1" {
		t.Errorf("got %q, want %q", got, "5 11 110 | 1 10 1")
	}
}

// Name errors in a spawn body are found at parse time, like anywhere else.
func TestSpawnBodyNameErrors(t *testing.T) {
	for src, want := range map[string]string{
		`func f() { def x as int init 1; def t as task of int init spawn { def x as int init 2; return $x; }; }`: "already defined",
		`func f() { def t as task of int init spawn { return $missing; }; }`:                                     `undefined variable "missing"`,
		`def const K as int init 1; func f() { def t as task of int init spawn { $K = 2; return 0; }; }`:         "",
	} {
		prog, err := parser.Parse(src)
		if err == nil {
			err = parser.Resolve(prog)
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\n  error %v, want %q", src, err, want)
		}
	}
}
