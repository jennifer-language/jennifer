// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// nullFuncModule and nullFuncProg exercise an optional callback (M32.35)
// across a module boundary: a module struct's `init null` field, a module
// function's `func(...)` parameter given null, and a call through the null
// func, which throws "runtime" naming it before its argument runs.
const nullFuncModule = `export def struct Hooks {
    name as string,
    onDone as func(string) as string init null
};

export func fire(h as Hooks, cb as func(string) as string) as string {
    if ($cb == null) {
        return "no cb";
    }
    return $cb($h.name);
}

export func callIt(h as Hooks) as string {
    return $h.onDone($h.name); # the test calls it unset # lint-disable: L125
}
`

const nullFuncProg = `use io;
use testing;
import "./hooks.j" as hooks;

def h as hooks.Hooks init hooks.Hooks{name: "a"};
testing.assertTrue($h.onDone == null);
testing.assertEqual(hooks.fire($h, null), "no cb");
testing.assertEqual(hooks.fire($h, func(s as string) as string { return $s + "!"; }), "a!");
func callUnset(x as hooks.Hooks) {
    hooks.callIt($x);
}
def side as list of int init [];
func mark() as string { $side[] = 1; return "x"; }
def e as Error;
try {
    $h.onDone(mark()); # the test calls it unset # lint-disable: L125
} catch (err) {
    $e = $err;
}
testing.assertEqual($e.kind, "runtime");
testing.assertContains($e.message, "$h.onDone");
testing.assertContains($e.message, " is null: no function was assigned");
testing.assertEqual(len($side), 0);
testing.assertThrowsArgs("callUnset", [$h], "runtime");
$h.onDone = func(s as string) as string { return "done " + $s; };
testing.assertEqual(hooks.callIt($h), "done a");
io.printf("ok\n");
`

func writeNullFuncProg(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hooks.j"), []byte(nullFuncModule), 0o644); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "main.j")
	if err := os.WriteFile(prog, []byte(nullFuncProg), 0o644); err != nil {
		t.Fatal(err)
	}
	return prog
}

func TestNullFuncAcrossModule(t *testing.T) {
	if code := runFile(writeNullFuncProg(t), nil, ""); code != 0 {
		t.Fatalf("program exited %d", code)
	}
}

// The same program on jennifer-tiny (JENNIFER_TINY_BIN).
func TestNullFuncAcrossModuleTiny(t *testing.T) {
	bin := tinyBinFromEnv(t, "JENNIFER_TINY_BIN")
	out, err := exec.Command(bin, "run", writeNullFuncProg(t)).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("jennifer-tiny run: %v\n%s", err, out)
	}
}
