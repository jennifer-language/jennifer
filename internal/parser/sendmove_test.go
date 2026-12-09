// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"fmt"
	"testing"
)

// sendLastUse lists the LastUseArg of every `x.send(...)` statement in m.
func sendLastUse(m *MethodDef) []int {
	var out []int
	walkStmtTree(m.Body.Stmts, func(s Stmt) {
		if es, ok := s.(*ExprStmt); ok {
			if c, ok := es.Expr.(*QualifiedCallExpr); ok && c.Callee == "send" {
				out = append(out, c.LastUseArg)
			}
		}
	})
	return out
}

// TestSendLastUseAnalysis: `channel.send($ch, $v)` marks $v's last use as
// taken by the call (M31.11) under M30.2's conditions: bound once by a written
// or private `def`, named once, nothing after it, no loop or try between.
func TestSendLastUseAnalysis(t *testing.T) {
	src := `
use channel;
def struct S { xs as list of int };
func fresh(ch as channel of S) { def s as S init S{xs: [1]}; $s.xs[] = 2; channel.send($ch, $s); return 0; }
func received(ch as channel of S) { def s as S init channel.recv($ch); $s.xs[] = 2; channel.send($ch, $s); return 0; }
func readAfter(ch as channel of S) { def s as S init S{xs: [1]}; $s.xs[] = 2; channel.send($ch, $s); return len($s.xs); }
func inLoop(ch as channel of S) { def s as S init S{xs: [1]}; for (def k in 0..2) { channel.send($ch, $s); } return 0; }
func inTry(ch as channel of S) { def s as S init S{xs: [1]}; try { channel.send($ch, $s); } catch (e) { } return 0; }
func param(ch as channel of S, s as S) { channel.send($ch, $s); return 0; }
func twice(ch as channel of S) { def s as S init S{xs: [1]}; $s.xs[] = 2; channel.send($ch, $s); channel.send($ch, $s); return 0; }
func literal(ch as channel of S) { channel.send($ch, S{xs: [1]}); return 0; }`
	prog, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := Resolve(prog); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"fresh":     "[2]",
		"received":  "[2]",
		"readAfter": "[0]",
		"inLoop":    "[0]",
		"inTry":     "[0]",
		"param":     "[0]",
		"twice":     "[0 2]",
		"literal":   "[0]",
	} {
		if got := fmt.Sprint(sendLastUse(methodNamed(prog, name))); got != want {
			t.Errorf("%s: LastUseArg %s, want %s", name, got, want)
		}
	}
}
