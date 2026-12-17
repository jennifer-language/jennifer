// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
)

// L122 reports a field default that builds itself without end, at the field,
// as an error: `run` refuses the program at load.
func TestDefaultCycle(t *testing.T) {
	cases := []struct {
		name, src string
		lines     []int // the lines of the fields reported
	}{
		{"self", "def struct A { xs as list of A init [A{}] };\n", []int{1}},
		{"mutual", "def struct A { bs as list of B init [B{}] };\ndef struct B { ys as list of A init [A{}] };\n", []int{1, 2}},
		{"enum payload", "def enum Tree { Node { kids as list of Tree init [Tree.Node{}] }, Leaf };\n", []int{1}},
		{"zero value", "def struct A { b as B };\ndef struct B { xs as list of A init [A{}] };\n", []int{2}},
		{"literal gives the field", "def struct A { xs as list of A init [A{xs: []}] };\n", nil},
		{"zero value ends", "def struct A { n as int };\ndef struct B { xs as list of A init [A{}] };\n", nil},
	}
	for _, c := range cases {
		diags := lintSrc(t, c.src, only("L122"), lint.DefaultConfig())
		if len(diags) != len(c.lines) {
			t.Errorf("%s: got %v, want findings on lines %v", c.name, diags, c.lines)
			continue
		}
		for k, d := range diags {
			if d.ID != "L122" || d.Line != c.lines[k] || d.Severity != lint.SeverityError ||
				!strings.Contains(d.Message, "builds itself without end") {
				t.Errorf("%s: finding %d = %+v, want an L122 error on line %d", c.name, k, d, c.lines[k])
			}
		}
	}
}
