// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The trace puts the main task's calls on track 1 and each spawned task's on a
// track of its own.
func TestProfileTraceTracks(t *testing.T) {
	dir := t.TempDir()
	src, out := filepath.Join(dir, "a.j"), filepath.Join(dir, "out.json")
	prog := `use task;
func f(n as int) as int { return $n; }
f(1);
def a as task of int init spawn { f(2); return f(3); };
task.wait($a);
def b as task of int init spawn { return f(4); };
task.wait($b);
f(5);
`
	if err := os.WriteFile(src, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runProfile([]string{"--format=trace", "--out", out, src}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var trace struct {
		TraceEvents []struct {
			Name string `json:"name"`
			Ts   float64
			Tid  int
		} `json:"traceEvents"`
	}
	if err := json.Unmarshal(raw, &trace); err != nil {
		t.Fatal(err)
	}
	var tids []int
	for _, e := range trace.TraceEvents {
		if e.Name == "f" {
			tids = append(tids, e.Tid)
		}
	}
	slices.Sort(tids)
	if !slices.Equal(tids, []int{1, 1, 2, 2, 3}) {
		t.Errorf("tracks %v", tids)
	}
}

// --out never names a source file, and a run that ends before its first
// statement leaves no empty report behind.
func TestProfileOutGuards(t *testing.T) {
	dir := t.TempDir()
	mod, src := filepath.Join(dir, "m.j"), filepath.Join(dir, "a.j")
	const modText = "export func f() as int { return 1; }\n"
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(mod, modText)
	write(src, "import \"./m.j\" as m;\ndef x as int init m.f();\n")
	if code := runProfile([]string{"--out", mod, src}); code != 2 {
		t.Errorf("--out on a module: exit %d, want 2", code)
	}
	if raw, _ := os.ReadFile(mod); string(raw) != modText {
		t.Errorf("the module now holds %q", raw)
	}
	out := filepath.Join(dir, "p.txt")
	for _, bad := range []string{"def x as int init ;\n", "import \"./none.j\" as n;\n"} {
		write(src, bad)
		if code := runProfile([]string{"--out", out, src}); code != 1 {
			t.Errorf("%q: exit %d, want 1", bad, code)
		}
		if _, err := os.Stat(out); !os.IsNotExist(err) {
			t.Errorf("%q left %s behind (%v)", bad, out, err)
		}
	}
	write(out, "")
	runProfile([]string{"--out", out, src})
	if _, err := os.Stat(out); err != nil {
		t.Errorf("a file that was there is gone: %v", err)
	}
}
