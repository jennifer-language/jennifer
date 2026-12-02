// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"strings"
	"testing"
)

// TestDecoderShapesRemoved: the decoder call shapes and names removed in
// 0.29.0 (M30.25) are refused at run time, naming what replaces them.
func TestDecoderShapesRemoved(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"xml.decode(s, ns)", `xml.decode("<p:a/>", {"p": "urn:p"});`, "xml.decodeWith(s, xml.DecodeOptions{namespaces: ns})"},
		{"compress.unpack maxBytes", `compress.unpack("gzip", compress.pack("gzip", encoding.encode("utf-8", "x")), 10);`, "compress.unpackWith(algo, bytes, compress.UnpackOptions{maxBytes: n})"},
		{"images.decode maxPixels", `images.decode(encoding.encode("utf-8", "x"), 10);`, "images.decodeWith(data, images.DecodeOptions{maxPixels: n})"},
		{"archive.pack tgz", `archive.pack("tgz", []);`, `unknown format "tgz"; write "tar.gz"`},
		{"archive.unpack tgz", `archive.unpack("tgz", encoding.encode("utf-8", "x"));`, `unknown format "tgz"; write "tar.gz"`},
		{"images.rgba", `images.rgba(1, 2, 3, 4);`, `unknown function "rgba" in namespace "images"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := `use io; use xml; use compress; use images; use archive; use encoding;
try { ` + c.body + ` io.printf("no error\n"); } catch (e) { io.printf("%s %s\n", $e.kind, $e.message); }`
			out, err := runProgramOutput("removed.j", src)
			if err != nil {
				out = err.Error()
			}
			if !strings.Contains(out, c.want) {
				t.Errorf("got %q, want it to contain %q", out, c.want)
			}
		})
	}
}
