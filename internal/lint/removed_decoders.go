// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// checkRemovedDecoders reports (L302) the decoder and cap call shapes 0.29.0
// removed (M30.25) on a call to the built-in library lib: the two-argument
// `xml.decode`, the positional caps of `compress.unpack` and `images.decode`,
// and `archive`'s "tgz" format written as a literal.
func checkRemovedDecoders(c *checkCtx, t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) {
	if msg := removedDecoderShape(t, lib, qc, resolve); msg != "" {
		c.report("L302", qc, msg)
	}
}

// removedDecoderShape names the fix for a removed call shape, or "". The
// count of a removed trailing argument is also that of the options form
// (M32.13), so the shape is the removed one only when that argument certainly
// is not the options struct.
func removedDecoderShape(t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) string {
	p, n := qc.Prefix, len(qc.Args)
	const removed = "was removed in 0.29.0"
	switch {
	case lib == "xml" && qc.Callee == "decode" && n == 2 && lastArgNotOptions(t, lib, qc, resolve):
		return fmt.Sprintf("`%s.decode(s, ns)` %s; use `%s.decode(s, %s.DecodeOptions{namespaces: ...})`", p, removed, p, p)
	case lib == "compress" && qc.Callee == "unpack" && n == 3 && lastArgNotOptions(t, lib, qc, resolve):
		return fmt.Sprintf("`%s.unpack(format, data, maxBytes)` %s; use `%s.unpack(format, data, %s.UnpackOptions{maxBytes: ...})`", p, removed, p, p)
	case lib == "images" && qc.Callee == "decode" && n == 2 && lastArgNotOptions(t, lib, qc, resolve):
		return fmt.Sprintf("`%s.decode(data, maxPixels)` %s; use `%s.decode(data, %s.DecodeOptions{maxPixels: ...})`", p, removed, p, p)
	case lib == "archive" && (qc.Callee == "pack" || qc.Callee == "unpack" || qc.Callee == "unpackWith") && n > 0:
		if lit, ok := qc.Args[0].(*parser.StringLit); ok && lit.Value == "tgz" {
			return fmt.Sprintf("the `%s.%s` format \"tgz\" %s; use \"tar.gz\"", p, qc.Callee, removed)
		}
	}
	return ""
}
