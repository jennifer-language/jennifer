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
    compress.unpack("gzip", compress.packWith("gzip", $raw, compress.PackOptions{level: "best"})) == $raw,
    compress.packWith("zlib", $raw, compress.PackOptions{}) == compress.pack("zlib", $raw));
def s as compress.Stream init compress.streamWith("zlib", compress.PackOptions{level: "fast"});
compress.update($s, $raw);
io.printf("%t\n", compress.finalize($s) == compress.packWith("zlib", $raw, compress.PackOptions{level: "fast"}));
def img as images.Image init images.create(40, 20, images.Color{r: 200, g: 10, b: 10, a: 255});
io.printf("%t %t\n",
    len(images.encodeWith("jpeg", $img, images.EncodeOptions{quality: 10})) < len(images.encodeWith("jpeg", $img, images.EncodeOptions{quality: 100})),
    images.encodeWith("png", $img, images.EncodeOptions{}) == images.encode("png", $img));
io.printf("%t %t %t\n",
    images.width(images.resizeWith($img, 10, 0, images.ResizeOptions{filter: "nearest"})) == 10,
    images.pixels(images.fitWith($img, 8, 8, images.ResizeOptions{})) == images.pixels(images.fit($img, 8, 8)),
    images.width(images.fitWith($img, 8, 8, images.ResizeOptions{filter: "bilinear"})) == 8);
io.printf("%v %v %v %v\n",
    decimal.divRound(10, 3, 4),
    decimal.divRoundWith(2, 3, 2, decimal.RoundOptions{mode: "up"}),
    decimal.roundWith("2.5", 0, decimal.RoundOptions{}),
    decimal.roundWith("2.5", 0, decimal.RoundOptions{mode: "half-up"}));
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
		{`use compress; use binary; compress.packWith("lzw", binary.make(1, 0), compress.PackOptions{level: "best"});`, "lzw"},
		{`use compress; use binary; compress.packWith("gzip", binary.make(1, 0), compress.PackOptions{level: "max"});`, `unknown level "max"`},
		{`use compress; compress.streamWith("lzw", compress.PackOptions{});`, "lzw"},
		{`use images; images.encodeWith("png", images.create(2, 2), images.EncodeOptions{quality: 50});`, `quality applies only to "jpeg"`},
		{`use images; images.encodeWith("jpeg", images.create(2, 2), images.EncodeOptions{quality: -1});`, "quality must be in 1..100"},
		{`use images; images.resizeWith(images.create(2, 2), 4, 4, images.ResizeOptions{filter: "lanczos"});`, `unknown filter "lanczos"`},
		{`use decimal; decimal.roundWith("1.5", 0, decimal.RoundOptions{mode: "sideways"});`, `unknown rounding mode "sideways"`},
		{`use decimal; decimal.divRound(1, 0, 2);`, "division by zero"},
		{`use decimal; decimal.divRound(1, 3, -1);`, "scale must be in"},
	} {
		_, err := runAllLibs(t, c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error containing %q", c.src, err, c.want)
		}
	}
}

// M31.27: the positional tuning arguments deprecated in 0.29.0 are gone; each
// old shape is an arity error that names its replacement. channel.len is gone.
func TestRemovedPositionalShapes(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`use compress; use binary; compress.pack("gzip", binary.make(1, 0), "best");`,
			`compress.pack expects 2 arguments (algo, bytes), got 3; for a level, write compress.packWith(algo, bytes, compress.PackOptions{level: "best"})`},
		{`use compress; compress.stream("gzip", "fast");`,
			`compress.stream expects 1 argument (algo), got 2; for a level, write compress.streamWith(algo, compress.PackOptions{level: "fast"})`},
		{`use images; images.encode("jpeg", images.create(2, 2), 80);`,
			`images.encode expects 2 arguments (format, image), got 3; for a quality, write images.encodeWith(format, image, images.EncodeOptions{quality: n})`},
		{`use images; images.resize(images.create(2, 2), 4, 4, "nearest");`,
			`images.resize expects 3 arguments (image, width, height), got 4; for a filter, write images.resizeWith(image, width, height, images.ResizeOptions{filter: "nearest"})`},
		{`use images; images.fit(images.create(2, 2), 4, 4, "nearest");`,
			`images.fit expects 3 arguments (image, maxWidth, maxHeight), got 4; for a filter, write images.fitWith(image, maxWidth, maxHeight, images.ResizeOptions{filter: "nearest"})`},
		{`use decimal; decimal.div(1, 3, 2);`,
			`decimal.div expects 2 arguments (a, b), got 3; for a scale, write decimal.divRound(a, b, scale)`},
		{`use decimal; decimal.div(1, 3, 2, "up");`,
			`decimal.div expects 2 arguments (a, b), got 4; for a scale and a rounding mode, write decimal.divRoundWith(a, b, scale, decimal.RoundOptions{mode: "up"})`},
		{`use decimal; decimal.round("1.5", 0, "up");`,
			`decimal.round expects 2 arguments (d, scale), got 3; for a rounding mode, write decimal.roundWith(d, scale, decimal.RoundOptions{mode: "up"})`},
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
