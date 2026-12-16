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
		{"readAll cap", "use net;\nfunc f(c as net.Conn) as bytes { return net.readAll($c, 100); }", "net.readAll(conn, net.ReadOptions{maxBytes: ...})"},
		{"pack level", "use compress;\nuse binary;\ndef b as bytes init compress.pack(\"gzip\", binary.make(1, 0), \"best\");", "compress.pack(algo, data, compress.PackOptions{level: ...})"},
		{"stream level", "use compress;\ndef s as compress.Stream init compress.stream(\"gzip\", \"fast\");", "compress.stream(algo, compress.PackOptions{level: ...})"},
		{"encode quality", "use images;\ndef b as bytes init images.encode(\"jpeg\", images.create(1, 1), 80);", "images.encode(format, img, images.EncodeOptions{quality: ...})"},
		{"resize filter", "use images;\ndef i as images.Image init images.resize(images.create(4, 4), 2, 2, \"nearest\");", "images.resize(img, w, h, images.ResizeOptions{filter: ...})"},
		{"fit filter", "use images;\ndef i as images.Image init images.fit(images.create(4, 4), 2, 2, \"nearest\");", "images.fit(img, w, h, images.ResizeOptions{filter: ...})"},
		{"div scale", "use decimal;\ndef d as decimal.Decimal init decimal.div(1, 3, 2);", "decimal.divRound(a, b, scale)"},
		{"div mode", "use decimal;\ndef d as decimal.Decimal init decimal.div(1, 3, 2, \"up\");", "decimal.divRound(a, b, scale, decimal.RoundOptions{mode: ...})"},
		{"round mode", "use decimal;\ndef d as decimal.Decimal init decimal.round(\"1.5\", 0, \"up\");", "decimal.round(d, scale, decimal.RoundOptions{mode: ...})"},
		{"aliased", "use decimal as dec;\ndef d as dec.Decimal init dec.round(\"1.5\", 0, \"up\");", "dec.round(d, scale, dec.RoundOptions"},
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
		// The options form shares the removed shape's argument count (M32.13).
		"use decimal;\ndef d as decimal.Decimal init decimal.divRound(1, 3, 2, decimal.RoundOptions{mode: \"up\"});",
		"use decimal;\ndef d as decimal.Decimal init decimal.round(\"1.5\", 0, decimal.RoundOptions{mode: \"up\"});",
		"use decimal as dec;\ndef d as dec.Decimal init dec.round(\"1.5\", 0, dec.RoundOptions{});",
		"use net;\nfunc f(c as net.Conn) as bytes { return net.readAll($c, net.ReadOptions{maxBytes: 100}); }",
		"use net;\nfunc f(c as net.Conn, o as net.ReadOptions) as bytes { return net.readAll($c, $o); }",
		"use compress;\nuse binary;\ndef b as bytes init compress.pack(\"gzip\", binary.make(1, 0), compress.PackOptions{level: \"best\"});",
		"use compress;\ndef s as compress.Stream init compress.stream(\"gzip\", compress.PackOptions{});",
		"use images;\ndef b as bytes init images.encode(\"jpeg\", images.create(1, 1), images.EncodeOptions{quality: 80});",
		"use images;\ndef i as images.Image init images.resize(images.create(4, 4), 2, 2, images.ResizeOptions{filter: \"nearest\"});",
		"use images as im;\ndef o as im.ResizeOptions init im.ResizeOptions{};\ndef i as im.Image init im.fit(im.create(4, 4), 2, 2, $o);",
		// An argument of unknown type is left alone.
		"use images;\nfunc f(m as map of string to any) as images.Image { return images.resize(images.create(4, 4), 2, 2, $m[\"o\"]); }",
	} {
		if diags := lintSrcResolved(t, src, only("L301", "L302", "L109", "L110"), cfg); len(diags) != 0 {
			t.Errorf("%q: %v, want none", src, diags)
		}
	}
	// A struct of the wrong type is an argument type error, not the removed
	// scalar or map argument.
	for _, src := range []string{
		"use compress;\nuse binary;\ndef b as bytes init compress.pack(\"gzip\", binary.make(1, 0), compress.UnpackOptions{});",
		"use decimal;\nuse images;\ndef d as decimal.Decimal init decimal.round(\"1.5\", 0, images.ResizeOptions{});",
		"use compress;\nuse binary;\ndef o as compress.UnpackOptions init compress.UnpackOptions{};\ndef b as bytes init compress.pack(\"gzip\", binary.make(1, 0), $o);",
	} {
		diags := lintSrcResolved(t, src, only("L301", "L302", "L110"), cfg)
		if len(diags) != 1 || diags[0].ID != "L110" {
			t.Errorf("%q: %v, want one L110", src, diags)
		}
	}
}

// L301 reports each builtin xWith 0.31.0 deprecates (M32.13), naming x and the
// removal, through an alias too; x with the options passes.
func TestDeprecatedLibWith(t *testing.T) {
	cfg := lint.DefaultConfig()
	cases := []struct{ src, want string }{
		{"use json;\ndef v as json.Value init json.decodeWith(\"1\", json.DecodeOptions{});", "`json.decodeWith` is deprecated and removed in 0.32.0; use `json.decode`"},
		{"use json as j;\ndef s as string init j.encodeWith(1, j.EncodeOptions{});", "`j.encodeWith` is deprecated and removed in 0.32.0; use `j.encode`"},
		{"use images;\ndef i as images.Image init images.resizeWith(images.create(4, 4), 2, 2, images.ResizeOptions{});", "use `images.resize`"},
		{"use decimal;\ndef d as decimal.Decimal init decimal.roundWith(\"1.5\", 0, decimal.RoundOptions{});", "use `decimal.round`"},
	}
	for _, c := range cases {
		diags := lintSrcResolved(t, c.src, only("L301", "L302", "L109", "L110"), cfg)
		if len(diags) != 1 || diags[0].ID != "L301" || !strings.Contains(diags[0].Message, c.want) {
			t.Errorf("%q: got %v, want one L301 with %q", c.src, diags, c.want)
		}
	}
	for _, src := range []string{
		"use json;\ndef v as json.Value init json.decode(\"1\", json.DecodeOptions{});",
		"use json;\ndef v as json.Value init json.decode(\"1\");",
		"use images;\ndef i as images.Image init images.resize(images.create(4, 4), 2, 2, images.ResizeOptions{});",
	} {
		if diags := lintSrcResolved(t, src, only("L301", "L302", "L109", "L110"), cfg); len(diags) != 0 {
			t.Errorf("%q: %v, want none", src, diags)
		}
	}
}
