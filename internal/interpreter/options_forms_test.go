// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// M30.53: the options forms that replace the positional tuning arguments
// apply their options, and their zero options are the base form.
func TestOptionsForms(t *testing.T) {
	out, err := runAllLibs(t, `use io;
use compress;
use images;
use decimal;
use encoding;
def raw as bytes init encoding.encode("utf-8", "abc abc abc abc abc abc abc abc");
io.printf("%t %t\n",
    compress.unpack("gzip", compress.pack("gzip", $raw, compress.PackOptions{level: "best"})) == $raw,
    compress.pack("zlib", $raw, compress.PackOptions{}) == compress.pack("zlib", $raw));
def s as compress.Stream init compress.stream("zlib", compress.PackOptions{level: "fast"});
compress.update($s, $raw);
io.printf("%t\n", compress.finalize($s) == compress.pack("zlib", $raw, compress.PackOptions{level: "fast"}));
def img as images.Image init images.create(40, 20, images.Color{r: 200, g: 10, b: 10, a: 255});
io.printf("%t %t\n",
    len(images.encode("jpeg", $img, images.EncodeOptions{quality: 10})) < len(images.encode("jpeg", $img, images.EncodeOptions{quality: 100})),
    images.encode("png", $img, images.EncodeOptions{}) == images.encode("png", $img));
io.printf("%t %t %t\n",
    images.width(images.resize($img, 10, 0, images.ResizeOptions{filter: "nearest"})) == 10,
    images.pixels(images.fit($img, 8, 8, images.ResizeOptions{})) == images.pixels(images.fit($img, 8, 8)),
    images.width(images.fit($img, 8, 8, images.ResizeOptions{filter: "bilinear"})) == 8);
io.printf("%v %v %v %v\n",
    decimal.divRound(10, 3, 4),
    decimal.divRound(2, 3, 2, decimal.RoundOptions{mode: "up"}),
    decimal.round("2.5", 0, decimal.RoundOptions{}),
    decimal.round("2.5", 0, decimal.RoundOptions{mode: "half-up"}));
`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "true true\ntrue\ntrue true\ntrue true true\n3.3333 0.67 2 3\n"
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

func TestOptionsFormsRefuse(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`use compress; use binary; compress.pack("lzw", binary.make(1, 0), compress.PackOptions{level: "best"});`, "lzw"},
		{`use compress; use binary; compress.pack("gzip", binary.make(1, 0), compress.PackOptions{level: "max"});`, `unknown level "max"`},
		{`use compress; compress.stream("lzw", compress.PackOptions{});`, "lzw"},
		{`use images; images.encode("png", images.create(2, 2), images.EncodeOptions{quality: 50});`, `quality applies only to "jpeg"`},
		{`use images; images.encode("jpeg", images.create(2, 2), images.EncodeOptions{quality: -1});`, "quality must be in 1..100"},
		{`use images; images.resize(images.create(2, 2), 4, 4, images.ResizeOptions{filter: "lanczos"});`, `unknown filter "lanczos"`},
		{`use decimal; decimal.round("1.5", 0, decimal.RoundOptions{mode: "sideways"});`, `unknown rounding mode "sideways"`},
		{`use decimal; decimal.divRound(1, 0, 2);`, "division by zero"},
		{`use decimal; decimal.divRound(1, 3, -1);`, "scale must be in"},
	} {
		_, err := runAllLibs(t, c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error containing %q", c.src, err, c.want)
		}
	}
}

// M31.27: the positional tuning arguments deprecated in 0.29.0 are gone. A
// shape whose count the options form shares (M32.13) is refused as options of
// the wrong type; the others are arity errors naming the replacement.
// channel.len is gone.
func TestRemovedPositionalShapes(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`use compress; use binary; compress.pack("gzip", binary.make(1, 0), "best");`,
			`compress.pack: options must be a compress.PackOptions, got string`},
		{`use compress; compress.stream("gzip", "fast");`,
			`compress.stream: options must be a compress.PackOptions, got string`},
		{`use images; images.encode("jpeg", images.create(2, 2), 80);`,
			`images.encode: options must be an images.EncodeOptions, got int`},
		{`use images; images.resize(images.create(2, 2), 4, 4, "nearest");`,
			`images.resize: options must be an images.ResizeOptions, got string`},
		{`use images; images.fit(images.create(2, 2), 4, 4, "nearest");`,
			`images.fit: options must be an images.ResizeOptions, got string`},
		{`use decimal; decimal.div(1, 3, 2);`,
			`decimal.div expects 2 arguments (a, b), got 3; for a scale, write decimal.divRound(a, b, scale)`},
		{`use decimal; decimal.div(1, 3, 2, "up");`,
			`decimal.div expects 2 arguments (a, b), got 4; for a scale and a rounding mode, write decimal.divRound(a, b, scale, decimal.RoundOptions{mode: "up"})`},
		{`use decimal; decimal.round("1.5", 0, "up");`,
			`decimal.round: options must be a decimal.RoundOptions, got string`},
		{`use decimal; decimal.div(1, 3);`,
			`decimal.div: the quotient has no finite decimal form; use decimal.divRound with a scale`},
		{`use channel; def ch as channel of int init channel.make(1); channel.len($ch);`, `unknown function "len" in namespace "channel"`},
	} {
		_, err := runAllLibs(t, c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error containing %q", c.src, err, c.want)
		}
	}
}
