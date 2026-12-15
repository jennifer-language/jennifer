// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"bytes"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	binarylib "jennifer-lang.dev/jennifer/internal/lib/binary"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/profile"
	"jennifer-lang.dev/jennifer/internal/types"
)

// ownedTable runs src with a test library `t` registered: t.fresh() builds a
// new list and is registered owned, t.plain() builds the same list and is not.
// It returns the --allocs table.
func ownedTable(t *testing.T, src string) string {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	in := interpreter.New()
	in.Out = &bytes.Buffer{}
	iolib.Install(in)
	binarylib.Install(in)
	build := func(runtime.BuiltinCtx, []runtime.Value) (runtime.Value, error) {
		vs := make([]runtime.Value, 100)
		for k := range vs {
			vs[k] = runtime.IntVal(int64(k))
		}
		return runtime.ListVal(types.PrimitiveType(types.TypeInt), vs), nil
	}
	in.RegisterNamespacedOwned("t", "fresh", build)
	in.RegisterNamespaced("t", "plain", build)
	col := profile.NewCollector(profile.ModeAllocs, 0)
	in.SetProfiler(col, false, false, true)
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v", err)
	}
	var out bytes.Buffer
	col.Table(&out)
	return out.String()
}

// A binding site stores an owned builtin's result without the eager copy
// (M30.6), at `def` and at `$x =`; an unmarked builtin's result is still copied.
func TestOwnedBuiltinResultIsNotCopied(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		line   int
		copied bool
	}{
		{"def owned", `
use t;
def xs as list of int init t.fresh();
`, 3, false},
		{"assign owned", `
use t;
def xs as list of int;
$xs = t.fresh();
`, 4, false},
		{"def plain", `
use t;
def xs as list of int init t.plain();
`, 3, true},
		{"assign plain", `
use t;
def xs as list of int;
$xs = t.plain();
`, 4, true},
		{"binary.readFloats", `
use binary;
def b as bytes init binary.make(8000);
def xs as list of float init binary.readFloats("le", $b, 0, 1000, 8);
`, 4, false},
		{"binary.split", `
use binary;
def b as bytes init binary.make(64, 44);
def parts as list of bytes init binary.split($b, binary.make(1, 44));
`, 4, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := ownedTable(t, tc.src)
			row := eagerRowAt(out, tc.line)
			if tc.copied && row == "" {
				t.Fatalf("want an eager-copy row on line %d:\n%s", tc.line, out)
			}
			if !tc.copied && row != "" {
				t.Fatalf("want no copy on line %d, got %q:\n%s", tc.line, strings.TrimSpace(row), out)
			}
		})
	}
}

// Mutating a bound owned result leaves a second call's result alone, and a
// value bound from one is independent of the variable it was assigned from.
func TestOwnedBuiltinValueSemantics(t *testing.T) {
	prog, err := parser.Parse(`
use t; use io;
def a as list of int init t.fresh();
def b as list of int init t.fresh();
$a[0] = 99;
def c as list of int init $a;
$c[1] = 98;
io.printf("%d %d %d %d", $a[0], $a[1], $b[0], $c[1]);
`)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	var out bytes.Buffer
	in.Out = &out
	iolib.Install(in)
	in.RegisterNamespacedOwned("t", "fresh", func(runtime.BuiltinCtx, []runtime.Value) (runtime.Value, error) {
		return runtime.ListVal(types.PrimitiveType(types.TypeInt), []runtime.Value{runtime.IntVal(0), runtime.IntVal(1)}), nil
	})
	if err := in.Run(prog); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "99 1 0 98" {
		t.Fatalf("got %q, want \"99 1 0 98\"", got)
	}
}

// M30.2: `return P{xs: $xs}` takes a parameter bound from a temporary without
// a copy, though the parameter is borrowed; a caller's variable is copied.
func TestReturnParamMoveFromTemporary(t *testing.T) {
	out := ownedTable(t, `use t;
def struct P { xs as list of int };
func wrap(xs as list of int) { return P{xs: $xs}; }
def a as P init wrap([1, 2, 3]);
def b as P init wrap(t.fresh());
def mine as list of int init [4, 5];
def c as P init wrap($mine);
`)
	row := eagerRowAt(out, 3)
	if !strings.Contains(row, " 1 ") {
		t.Fatalf("want exactly one copy at the return (for the borrowed variable), got %q\n%s", row, out)
	}
}
