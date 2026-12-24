// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package yamllib

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/limits"
)

func wantCap(t *testing.T, what string, err error) {
	t.Helper()
	var ce *limits.CapError
	if !errors.As(err, &ce) {
		t.Errorf("%s: err %v, want a limits.CapError", what, err)
	}
}

// Aliases of a long string count its text at every use, also through nested
// aliases, a merge and a mapping key; the text itself counts once.
func TestAliasTextBudget(t *testing.T) {
	saved := maxExpandedText
	maxExpandedText = 10_000
	defer func() { maxExpandedText = saved }()
	long := strings.Repeat("z", 1000)
	for name, src := range map[string]string{
		"list":   "a: &x " + long + "\nb: [" + strings.Repeat("*x,", 10) + "]\n",
		"nested": "a: &x [" + long + ", " + long + ", " + long + "]\nb: &y [*x, *x]\nc: [*y]\n",
		"merge":  "a: &x {k: " + long + "}\nb: [" + strings.Repeat("{<<: *x},", 10) + "]\n",
		"keys":   "a: &x " + long + "\nb: [" + strings.Repeat("{*x : 1},", 10) + "]\n",
	} {
		_, err := decodeYaml(src)
		wantCap(t, name, err)
	}
	for name, src := range map[string]string{
		"few":   "a: &x " + long + "\nb: [*x, *x, *x]\n",
		"plain": "a: " + strings.Repeat("z", 9000) + "\n",
	} {
		if _, err := decodeYaml(src); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A document may have maxDirectives directives; the count restarts with the
// next document.
func TestDirectiveCap(t *testing.T) {
	doc := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "%%TAG !t%d! !x\n", i)
		}
		return b.String() + "---\na: 1\n"
	}
	if _, err := decodeAllYaml(doc(maxDirectives) + "...\n" + doc(maxDirectives)); err != nil {
		t.Errorf("at the cap: %v", err)
	}
	_, err := decodeYaml(doc(maxDirectives + 1))
	wantCap(t, "over the cap", err)
}

func TestEncodeCap(t *testing.T) {
	saved := maxEncodeBytes
	maxEncodeBytes = 1000
	defer func() { maxEncodeBytes = saved }()
	n, err := decodeYaml("a: [" + strings.Repeat("abcdefgh,", 200) + "]\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, flow := range []bool{true, false} {
		_, err := encodeNode(n, flow)
		wantCap(t, fmt.Sprintf("flow %v", flow), err)
	}
	small, _ := decodeYaml("a: [1, x]\n")
	if s, err := encodeNode(small, true); err != nil || s != "{a: [1, x]}\n" {
		t.Errorf("small: %q, %v", s, err)
	}
}
