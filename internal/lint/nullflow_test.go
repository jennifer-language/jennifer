// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// L125 after a loop: its exit condition holds, or what held at each `break`,
// and nothing its body did that may not have run.
func TestNullCallAfterLoop(t *testing.T) {
	const s = "def struct S { cb as func() init null, n as int init 0 };\n" +
		"func pick() as S { return S{}; }\n"
	good := []string{
		"while ($f == null) { $f = pick().cb; }",
		"for (; $f == null;) { $f = pick().cb; }",
		"for (def i as int init 0; $f == null; $i = $i + 1) { $f = pick().cb; }",
		"repeat { $f = pick().cb; } until ($f != null);",
		"while (true) { $f = pick().cb; if ($f != null) { break; } }",
		"while ($f == null) { $f = pick().cb; if ($f != null) { break; } }",
		"repeat { $f = pick().cb; if ($n > 2) { continue; } $n = $n + 1; } until ($f != null);",
		// The break leaves the inner loop only.
		"while ($f == null) { while ($n < 3) { $n = $n + 1; break; } $f = pick().cb; }",
		"while ($f == null) { for (def i in 0..3) { break; } $f = pick().cb; }",
	}
	bad := []string{
		"while ($f == null) { $f = pick().cb; if ($n > 2) { break; } $n = $n + 1; }",
		"while (true) { $f = pick().cb; if ($n > 2) { break; } $n = $n + 1; }",
		"while (true) { $f = pick().cb; match ($n) { when 2 { break; } } $n = $n + 1; }",
		"repeat { $f = pick().cb; if ($n > 2) { break; } $n = $n + 1; } until ($f != null);",
		"while ($f != null) { $f = pick().cb; }",
		"repeat { $f = pick().cb; } until ($f == null);",
		// The body may not run at all.
		"for (; $n > 0;) { $f = func() {}; $n = $n - 1; }",
		"for (def i in 0..$n) { $f = func() {}; }",
		// A continue skips the guard at the end of the body.
		"repeat { $f = pick().cb; if ($n > 2) { continue; } if ($f == null) { return; } } until ($n > 1);",
	}
	for i, body := range append(good, bad...) {
		src := s + "func t(n as int) { def f as func; " + body + " $f(); }"
		want := 0
		if i >= len(good) {
			want = 1
		}
		if diags := lintSrcResolved(t, src, only("L125"), lint.DefaultConfig()); len(diags) != want {
			t.Errorf("%s: got %v, want %d findings", body, diags, want)
		}
	}
}

// L125 follows many variables and a long condition in time that does not grow
// with their square or cube: each of these takes many seconds when it does,
// and a fraction of one when it does not.
func TestNullCallCost(t *testing.T) {
	var vars, nullable, chain strings.Builder
	vars.WriteString("func a() {\n")
	for i := range 12_000 {
		fmt.Fprintf(&vars, "def v%d as int init %d;\n$v%d = $v%d + 1;\n", i, i, i, i)
	}
	vars.WriteString("}")
	nullable.WriteString("func a(g as func()) {\n")
	for i := range 12_000 {
		fmt.Fprintf(&nullable, "def v%d as func() init null;\n$v%d = $g;\n$v%d();\n", i, i, i)
	}
	nullable.WriteString("}")
	for i := range 700 {
		fmt.Fprintf(&chain, "def f%d as func;\n", i)
	}
	chain.WriteString("if ($f0 != null")
	for i := range 699 {
		fmt.Fprintf(&chain, " and $f%d != null", i+1)
	}
	chain.WriteString(") { $f0(); $f699(); }")
	for name, src := range map[string]string{"variables": vars.String(), "func variables": nullable.String(), "and chain": chain.String()} {
		start := time.Now()
		if diags := lintSrcResolved(t, src, only("L125"), lint.DefaultConfig()); len(diags) != 0 {
			t.Errorf("%s: got %v", name, diags[0])
		}
		if d := time.Since(start); d > testslow.Scale(4*time.Second) {
			t.Errorf("%s took %v", name, d)
		}
	}
}
