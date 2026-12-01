// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix && !tinygo

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/profile"
)

func parseForTool(t *testing.T, src string) *parser.Program {
	t.Helper()
	toks, err := lexer.TokenizeWithFile(src, "x.j")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := parser.ParseTokens(toks)
	if err != nil {
		t.Fatal(err)
	}
	return prog
}

// The coverage denominator holds the statements of match arms (and `else`)
// and of spawn bodies, which run like any others.
func TestCoverageCountsMatchArmsAndSpawnBodies(t *testing.T) {
	prog := parseForTool(t, `func pick(n as int) {
    match ($n) {
        when 1 { return "one"; }
        else { return "many"; }
    }
}
func work() {
    def t as task of int init spawn {
        def x as int init 1;
        return $x;
    };
    return 0;
}`)
	got, _ := statementPositions(prog)
	for _, line := range []int{3, 4, 9, 10} {
		found := false
		for p := range got {
			if p.Line == line {
				found = true
			}
		}
		if !found {
			t.Errorf("no statement on line %d in the coverage set", line)
		}
	}
	if _, ok := got[profile.Position{File: "x.j", Line: 4, Col: 16}]; !ok {
		t.Errorf("the else arm's return is missing: %v", got)
	}
}

// `jennifer ast` has an emitter for every node the parser produces; the
// fallback (a bare Go type name, no position, no children) never shows.
func TestAstEmitsEveryParsedNode(t *testing.T) {
	prog := parseForTool(t, `def struct P { x as int };
func f(p as P) {
    try {
        def q as P init P{x: len([1, 2])};
        $q.x = $p.x;
        throw Error{kind: "k", message: "m"};
    } catch (e) {
        return $e.kind;
    }
}`)
	var b bytes.Buffer
	emitNode(&b, prog, 0)
	out := b.String()
	if strings.Contains(out, "*parser.") {
		t.Errorf("a node fell back to its Go type name:\n%s", out)
	}
	for _, kind := range []string{"TryStmt", "ThrowStmt", "FieldAssignStmt", "StructLit", "FieldAccessExpr", "LenExpr"} {
		if !strings.Contains(out, `"type": "`+kind+`"`) {
			t.Errorf("no %s in the output", kind)
		}
	}
}

// `test --isolated` runs setUp and tearDown around each test, and refuses
// stdin, which its per-test processes cannot read again.
func TestIsolatedTestsRunHooks(t *testing.T) {
	if _, ok := parseTestArgs([]string{"--isolated", "-"}); ok {
		t.Error("--isolated with - should be refused")
	}
	bin := profileBinary(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "hooks_test.j")
	src := `use testing;
def state as int init 0;
func setUp() { $state = 10; }
func tearDown() { $state = 0; }
func testA() { testing.assertEqual($state, 10); }
func testB() { testing.assertEqual($state, 10); }
`
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bin, "test", "--isolated", file).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "2 passed") {
		t.Errorf("isolated run: %v\n%s", err, out)
	}
}

// lint and test refuse a system module dir that is not there, as run does:
// lint would otherwise check nothing in imported modules, quietly.
func TestLintAndTestRefuseAMissingModuleDir(t *testing.T) {
	bin := profileBinary(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "a_test.j")
	if err := os.WriteFile(file, []byte("use testing;\nfunc testA() { testing.assertEqual(1, 1); }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"lint", "--sysmoddir", "/nonexistent", file},
		{"test", file},
	} {
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "JENNIFER_SYSMODDIR=/nonexistent")
		out, err := cmd.CombinedOutput()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 2 || !strings.Contains(string(out), "does not exist") {
			t.Errorf("%v: exit %v\n%s", args, err, out)
		}
	}
}
