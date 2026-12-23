// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"fmt"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
)

// maps.get's fallback must be the map's value type (L110), and the call has
// that type, so a binding of another type is L111.
func TestMapsGetTypes(t *testing.T) {
	cfg := lint.DefaultConfig()
	src := `use maps;
func f(c as map of string to int, l as map of string to list of int, g as map of any to any) {
    def a as int init maps.get($c, "k", 0) + 1;
    def b as int init maps.get($c, "k", "zero");
    def d as list of int init maps.get($l, "k", ["s"]);
    def e as list of int init maps.get($l, "k", []);
    def s as string init maps.get($c, "k", 0);
    def h as int init maps.get($g, "k", 0);
    return $a + $b + len($d) + len($e) + len($s) + $h;
}`
	diags := lintSrc(t, src, only("L110", "L111"), cfg)
	var got []string
	for _, d := range diags {
		got = append(got, fmt.Sprintf("%d:%s", d.Line, d.ID))
	}
	if fmt.Sprint(got) != "[4:L110 5:L110 7:L111]" {
		t.Fatalf("diagnostics = %v, want [4:L110 5:L110 7:L111]: %v", got, diags)
	}
}
