// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"bytes"
	"sort"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// computeSpawnCaptures stamps each SpawnExpr with the global names its body
// needs (directly and transitively through named callees) so snapshotForSpawn
// copies only those. A missed global is a silent wrong result, so every
// uncertain shape (dynamic dispatch, module call, callback builtin, unknown
// node) must fall back to AllGlobals = copy everything. These cases pin the
// analysis; the value-semantics isolation it must preserve is covered end-to-end
// in spawn_test.go.
func TestComputeSpawnCaptures(t *testing.T) {
	// capturesOf runs src, then collects every stamped spawn (top-level and in
	// method bodies). Each case declares exactly one spawn.
	capturesOf := func(t *testing.T, src string) *parser.SpawnCaptures {
		t.Helper()
		prog, err := parser.Parse(src)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		in := New()
		var buf bytes.Buffer
		in.Out = &buf
		if err := in.Run(prog); err != nil {
			t.Fatalf("run: %v", err)
		}
		var spawns []*parser.SpawnExpr
		spawns = append(spawns, in.scanGlobalRefs(prog.TopLevel, nil).spawns...)
		for _, m := range in.methods {
			spawns = append(spawns, in.scanGlobalRefs(m.Body.Stmts, m.Params).spawns...)
		}
		if len(spawns) != 1 {
			t.Fatalf("want exactly one spawn, found %d", len(spawns))
		}
		if spawns[0].Captures == nil {
			t.Fatalf("spawn left unstamped (Captures nil)")
		}
		return spawns[0].Captures
	}
	names := func(c *parser.SpawnCaptures) []string {
		var ns []string
		for n := range c.Globals {
			ns = append(ns, n)
		}
		sort.Strings(ns)
		return ns
	}
	eq := func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}

	cases := []struct {
		name string
		src  string
		all  bool     // expect AllGlobals (copy everything)
		want []string // expected Globals set when !all
	}{
		{
			"needs nothing",
			`def g as int init 1; def t as task of int init spawn { return 1; };`,
			false, nil,
		},
		{
			"one direct global",
			`def g1 as int init 1; def g2 as int init 2; def t as task of int init spawn { return $g1; };`,
			false, []string{"g1"},
		},
		{
			"transitive through a method",
			`def g as int init 2; func r() { return $g; } def t as task of int init spawn { return r(); };`,
			false, []string{"g"},
		},
		{
			"const reference is captured",
			`def const K as int init 5; def t as task of int init spawn { return K; };`,
			false, []string{"K"},
		},
		{
			"transitive union of several methods",
			`def a as int init 1; def b as int init 2; def c as int init 3;
			 func ra() { return $a; } func rb() { return $b; }
			 def t as task of int init spawn { return ra() + rb(); };`,
			false, []string{"a", "b"},
		},
		{
			"func-value call falls back to all",
			`def g as int init 1; func r() { return $g; } def f as func init r;
			 def t as task of int init spawn { return $f(); };`,
			true, nil,
		},
		{
			// The arm head `Formula(x)` is a pattern, not a call to an unknown name.
			"binding match arm is not a call",
			`def enum V { Num { n as int }, Formula { src as string } };
			 def g as int init 1; def h as int init 2;
			 func pick(v as V) { match ($v) { when Formula(x) { return $g; } else { return 0; } } }
			 def t as task of int init spawn { return pick(V.Formula{src: "a"}); };`,
			false, []string{"g"},
		},
		{
			"recursion stays bounded",
			`def g as int init 0;
			 func countdown(n as int) { if ($n <= 0) { return $g; } return countdown($n - 1); }
			 def t as task of int init spawn { return countdown(3); };`,
			false, []string{"g"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			caps := capturesOf(t, c.src)
			if caps.AllGlobals != c.all {
				t.Fatalf("AllGlobals = %v, want %v", caps.AllGlobals, c.all)
			}
			if c.all {
				return
			}
			got := names(caps)
			if !eq(got, c.want) {
				t.Errorf("Globals = %v, want %v", got, c.want)
			}
		})
	}
}

// A spawn snapshot copies only the enclosing locals its body reads (M30.7):
// the stamped Locals name them, nested spawns and the arguments of a
// func-value call included, and the snapshot holds nothing else.
func TestSpawnCapturesOnlyReadLocals(t *testing.T) {
	src := `func keep(x as int) { return $x > 0; }
func run() {
    def big as list of int init 0..1000;
    def used as int init 7;
    def viaValue as int init 1;
    def inner as int init 5;
    def f as func init keep;
    def t as task of int init spawn {
        def n as int init $used;
        if ($f($viaValue)) { $n = $n + 1; }
        def u as task of int init spawn { return $inner; };
        return $n;
    };
}
run();`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	in := New()
	var buf bytes.Buffer
	in.Out = &buf
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v", err)
	}
	run := in.methods["run"]
	outer := in.scanGlobalRefs(run.Body.Stmts, run.Params).spawns[0].Captures
	if outer == nil || outer.AllLocals {
		t.Fatalf("outer spawn captures = %+v, want a bounded locals set", outer)
	}
	for _, n := range []string{"used", "f", "viaValue", "inner"} {
		if !outer.Locals[n] {
			t.Errorf("local %q the body reads is not captured", n)
		}
	}
	if outer.Locals["big"] {
		t.Error("local big, never read by the body, is captured")
	}
	// The snapshot built from a frame holding both holds only the read one.
	env := NewEnvironment(in.global)
	_ = env.Define("big", runtime.IntVal(1), types.Type{}, false)
	_ = env.Define("used", runtime.IntVal(2), types.Type{}, false)
	snap := in.snapshotForSpawn(env, &parser.SpawnCaptures{AllGlobals: true, Locals: map[string]bool{"used": true}})
	if _, ok := snap.vars["big"]; ok {
		t.Error("snapshot copied an unread local")
	}
	if b, ok := snap.vars["used"]; !ok || b.Value.Int() != 2 {
		t.Errorf("snapshot local used = %+v, %v", b, ok)
	}
}
