// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"errors"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// evalLineErr feeds one REPL input to EvalInteractive and returns its error.
func evalLineErr(t *testing.T, src string, setup ...string) error {
	t.Helper()
	in, _ := newReplInterp()
	for _, s := range setup {
		evalLine(t, in, s)
	}
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	_, err = in.EvalInteractive(prog)
	return err
}

// REPL input is not resolved, so a func literal captures nothing: one nested
// in a function or block is refused at load (it would read `$p` by name when
// called, the global 42, not the 1 it was made with).
func TestReplNestedFuncLitRefused(t *testing.T) {
	const want = "must be written at the top level of an input"
	for _, src := range []string{
		"func h(q as int) as func() as int { return func() as int { return $p; }; }",
		"def fs as list of func() as int init []; for (def i in 0..3) { $fs[] = func() as int { return $i; }; }",
		"if (true) { def f as func() as int init func() as int { return 1; }; }",
		"spawn { def f as func() as int init func() as int { return 1; }; };",
		"def f as func() as func() as int init func() as func() as int { return func() as int { return 1; }; };",
	} {
		err := evalLineErr(t, src, "def p as int init 42;")
		var re *runtime.RuntimeError
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s:\n got %v, want a refusal", src, err)
		} else if !errors.As(err, &re) || re.Line != 1 || re.Col < 2 {
			t.Errorf("%s: error %v is not positioned at the literal", src, err)
		}
	}
}

// A top-level literal's parameter or local may not reuse a global's name, a
// session global or one of the same input, with a file's wording (L002).
func TestReplFuncLitShadowRefused(t *testing.T) {
	cases := []struct{ setup, src, want string }{
		{"def p as int init 42;", "def f as func(int) as int init func(p as int) as int { return $p; };", `name "p" is already defined in an enclosing scope`},
		{"", "def p as int init 42; def f as func(int) as int init func(p as int) as int { return $p; };", `name "p" is already defined in an enclosing scope`},
		{"def k as int init 1;", "def f as func() as int init func() as int { def k as int init 3; return $k; };", `name "k" is already defined in an enclosing scope`},
		{"def k as int init 1;", "def f as func() as int init func() as int { for (def k in 0..2) { } return 1; };", `for-each iterator "k" shadows an enclosing binding`},
		{"def e as int init 1;", "def f as func() as int init func() as int { try { return 1; } catch (e) { return 2; } };", `catch binding "e" shadows an enclosing binding`},
	}
	for _, c := range cases {
		var setup []string
		if c.setup != "" {
			setup = append(setup, c.setup)
		}
		if err := evalLineErr(t, c.src, setup...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s:\n got %v, want %q", c.src, err, c.want)
		}
	}
}

// A function's parameter may not share its name with a global of the session or
// of the same input (M33.21).
func TestReplParamSharingAGlobalsName(t *testing.T) {
	const want = `parameter "p" of function "f" shares its name with a top-level variable or constant`
	if err := evalLineErr(t, "func f(p as int) { return $p; }", "def p as int init 42;"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("session global: got %v, want %q", err, want)
	}
	if err := evalLineErr(t, "def p as int init 42; func f(p as int) { return $p; }"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("same input: got %v, want %q", err, want)
	}
	if err := evalLineErr(t, "func f(q as int) { return $q; }", "def p as int init 42;"); err != nil {
		t.Errorf("a name of its own: %v", err)
	}
}

// A literal at the top level of an input still works: it reads its own
// parameters and locals, and globals live.
func TestReplTopLevelFuncLitWorks(t *testing.T) {
	in, _ := newReplInterp()
	evalLine(t, in, "def k as int init 1;")
	evalLine(t, in, "def g as func(int) as int init func(n as int) as int { def m as int init 2; if ($n > 0) { return $n * $m + $k; } return 0; };")
	evalLine(t, in, "$k = 5;")
	if got := evalLine(t, in, "$g(3);"); got.Kind != runtime.KindInt || got.Int() != 11 {
		t.Errorf("$g(3) = %v, want 11", got)
	}
}
