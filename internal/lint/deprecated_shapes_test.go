// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
)

// L302 reports the call shapes 0.29.0 deprecated (M30.53) and 0.30.0 removed
// (M31.27) with their replacement and `jennifer fix`, L301 / L109 / L110
// leave them to it, and the base forms and the options forms pass.
func TestRemovedShapes(t *testing.T) {
	cfg := lint.DefaultConfig()
	cases := []struct {
		name, src, want string
	}{
		{"readAll cap", "use net;\nfunc f(c as net.Conn) as bytes { return net.readAll($c, 100); }", "net.readAllWith(conn, net.ReadOptions{maxBytes: ...})"},
		{"pack level", "use compress;\nuse binary;\ndef b as bytes init compress.pack(\"gzip\", binary.make(1, 0), \"best\");", "compress.packWith"},
		{"stream level", "use compress;\ndef s as compress.Stream init compress.stream(\"gzip\", \"fast\");", "compress.streamWith"},
		{"encode quality", "use images;\ndef b as bytes init images.encode(\"jpeg\", images.create(1, 1), 80);", "images.encodeWith"},
		{"resize filter", "use images;\ndef i as images.Image init images.resize(images.create(4, 4), 2, 2, \"nearest\");", "images.resizeWith"},
		{"fit filter", "use images;\ndef i as images.Image init images.fit(images.create(4, 4), 2, 2, \"nearest\");", "images.fitWith"},
		{"div scale", "use decimal;\ndef d as decimal.Decimal init decimal.div(1, 3, 2);", "decimal.divRound(a, b, scale)"},
		{"div mode", "use decimal;\ndef d as decimal.Decimal init decimal.div(1, 3, 2, \"up\");", "decimal.divRoundWith"},
		{"round mode", "use decimal;\ndef d as decimal.Decimal init decimal.round(\"1.5\", 0, \"up\");", "decimal.roundWith"},
		{"aliased", "use decimal as dec;\ndef d as dec.Decimal init dec.round(\"1.5\", 0, \"up\");", "dec.roundWith(d, scale, dec.RoundOptions"},
		{"channel.len", "use channel;\ndef c as channel of int init channel.make(1);\ndef n as int init channel.len($c);", "`channel.len` was removed in 0.30.0; use `channel.size`"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diags := lintSrcResolved(t, c.src, only("L301", "L302", "L109", "L110", "L114"), cfg)
			if len(diags) != 1 || diags[0].ID != "L302" || !strings.Contains(diags[0].Message, c.want) ||
				!strings.Contains(diags[0].Message, "was removed in 0.30.0") {
				t.Fatalf("got %v, want one L302 naming %q", diags, c.want)
			}
		})
	}
	for _, src := range []string{
		"use net;\nfunc f(c as net.Conn) as bytes { return net.readAll($c); }",
		"use compress;\nuse binary;\ndef b as bytes init compress.pack(\"gzip\", binary.make(1, 0));",
		"use images;\ndef b as bytes init images.encode(\"png\", images.create(1, 1));",
		"use decimal;\ndef d as decimal.Decimal init decimal.div(1, 4);",
		"use decimal;\ndef d as decimal.Decimal init decimal.round(\"1.5\", 0);",
		"use decimal;\ndef d as decimal.Decimal init decimal.divRoundWith(1, 3, 2, decimal.RoundOptions{mode: \"up\"});",
	} {
		if diags := lintSrcResolved(t, src, only("L301", "L302", "L109", "L110"), cfg); len(diags) != 0 {
			t.Errorf("%q: %v, want none", src, diags)
		}
	}
}
