// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// A rule that needs no newer release applies whatever the pragma's upper bound.
func TestUpperBoundWithoutSince(t *testing.T) {
	f := Floor{Pragma: "0.25.0", PragmaMax: "0.40.0"}
	if ok, why := f.Gate(ShadowingParam); !ok || why != "" {
		t.Errorf("Gate = %v, %q", ok, why)
	}
}

// A rename that would pass the identifier limit is listed, not made.
func TestRenameParamTooLong(t *testing.T) {
	for n, ok := range map[int]bool{61: true, 62: false} {
		name := strings.Repeat("p", n)
		src := "func f(" + name + " as int) { return $" + name + "; }"
		prog, err := parser.Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Plan(NewSource(src), Site{Rule: ShadowingParam, Method: prog.Methods[0]}, nil)
		if (err == nil) != ok || (err != nil && !IsUnplaceable(err)) {
			t.Errorf("%d characters: %v", n, err)
		}
	}
}

// Every TOML spelling of the deck floor is read.
func TestTomlEngines(t *testing.T) {
	for text, want := range map[string]string{
		"[engines] # floor\njennifer = \">=0.32.0\"\n":             ">=0.32.0",
		"engines.jennifer = \">=0.32.0\"\n":                        ">=0.32.0",
		"engines = { jennifer = \">=0.32.0\" }\n":                  ">=0.32.0",
		"[engines]\njennifer = '>=0.32.0'\n":                       ">=0.32.0",
		"[engines]\n\"jennifer\" = \">=0.32.0\"\n":                 ">=0.32.0",
		"[[a]]\n[ engines ]\njennifer = \"\"\"\n>=0.32.0\"\"\"\n":  ">=0.32.0",
		"[x]\nd = \"\"\"\n[engines]\njennifer = \">=9\"\n\"\"\"\n": "",
		"name = \"a\"\n": "",
	} {
		p := filepath.Join(t.TempDir(), "deck.toml")
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := readEngines(p); err != nil || got != want {
			t.Errorf("%q: %q, %v, want %q", text, got, err, want)
		}
	}
	for _, bad := range []string{"[engines]\njennifer = 1\n", "engines = 1\n", "[engines\n"} {
		if v, err := tomlEngines("deck.toml", bad); err == nil {
			t.Errorf("%q: got %q, want an error", bad, v)
		}
	}
}

// applyOps rebuilds both texts from an edit script.
func applyOps(ops []diffOp) (a, b string) {
	var sa, sb strings.Builder
	for _, o := range ops {
		if o.kind != '+' {
			sa.WriteString(o.text)
		}
		if o.kind != '-' {
			sb.WriteString(o.text)
		}
	}
	return sa.String(), sb.String()
}

// Both ways to find an edit script describe the two texts.
func TestDiffLinesRebuild(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	text := func() []string {
		out := make([]string, rng.Intn(12))
		for i := range out {
			out[i] = fmt.Sprintf("%d\n", rng.Intn(4))
		}
		return out
	}
	for range 5000 {
		a, b := text(), text()
		for name, diff := range map[string]func(a, b []string) []diffOp{"diffLines": diffLines, "replaceLines": replaceLines} {
			ops := diff(a, b)
			x, y := 0, 0
			for _, o := range ops {
				if o.a != x || o.b != y {
					t.Fatalf("%s(%q, %q): op at %d,%d, want %d,%d", name, a, b, o.a, o.b, x, y)
				}
				if o.kind != '+' {
					x++
				}
				if o.kind != '-' {
					y++
				}
			}
			if ga, gb := applyOps(ops); ga != strings.Join(a, "") || gb != strings.Join(b, "") {
				t.Fatalf("%s(%q, %q) = %q, %q", name, a, b, ga, gb)
			}
		}
	}
}

// The memory of a diff does not grow with the square of the changed lines, nor
// with the size of the texts times the changes.
func TestDiffMemory(t *testing.T) {
	for _, changed := range []int{800, 20_000} {
		var a, b strings.Builder
		for i := range 100_000 {
			fmt.Fprintf(&a, "line %d\n", i)
			if i%(100_000/changed) == 0 {
				fmt.Fprintf(&b, "new %d\n", i)
			} else {
				fmt.Fprintf(&b, "line %d\n", i)
			}
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		out := UnifiedDiff("a", "b", a.String(), b.String(), 0)
		runtime.ReadMemStats(&after)
		if n := strings.Count(out, "\n+new "); n != changed {
			t.Errorf("%d of %d changed lines in the diff", n, changed)
		}
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 400 {
			t.Errorf("%d changed lines: %d MB allocated", changed, mb)
		}
	}
}
