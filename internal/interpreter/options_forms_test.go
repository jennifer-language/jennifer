// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// M30.53: the options forms that replace the positional tuning arguments
// deprecated in 0.29.0 give the same results as the old shapes, and their
// zero options are the base form.
func TestOptionsFormsMatchDeprecatedShapes(t *testing.T) {
	out, err := runAllLibs(t, `use io;
use compress;
use images;
use decimal;
use encoding;
def raw as bytes init encoding.encode("utf-8", "abc abc abc abc abc abc abc abc");
io.printf("%t %t\n",
    compress.packWith("gzip", $raw, compress.PackOptions{level: "best"}) == compress.pack("gzip", $raw, "best"),
    compress.packWith("zlib", $raw, compress.PackOptions{}) == compress.pack("zlib", $raw));
def s as compress.Stream init compress.streamWith("zlib", compress.PackOptions{level: "fast"});
compress.update($s, $raw);
io.printf("%t\n", compress.finalize($s) == compress.pack("zlib", $raw, "fast"));
def img as images.Image init images.create(40, 20, images.Color{r: 200, g: 10, b: 10, a: 255});
io.printf("%t %t\n",
    images.encodeWith("jpeg", $img, images.EncodeOptions{quality: 50}) == images.encode("jpeg", $img, 50),
    images.encodeWith("png", $img, images.EncodeOptions{}) == images.encode("png", $img));
io.printf("%t %t %t\n",
    images.pixels(images.resizeWith($img, 10, 0, images.ResizeOptions{filter: "nearest"})) == images.pixels(images.resize($img, 10, 0, "nearest")),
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
