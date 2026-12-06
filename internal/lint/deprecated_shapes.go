// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// deprecatedShape names the fix for a call shape deprecated in 0.29.0 and
// removed in 0.30.0 (M30.53): a positional cap or a trailing optional tuning
// argument, replaced by an options struct of an `xWith` form (decimal's
// rounding division by divRound). The shapes are told apart by the argument
// count alone; "" for any other call.
func deprecatedShape(lib string, qc *parser.QualifiedCallExpr) string {
	p, n := qc.Prefix, len(qc.Args)
	const dep = "is deprecated and removed in 0.30.0"
	switch {
	case lib == "net" && qc.Callee == "readAll" && n == 2:
		return fmt.Sprintf("`%s.readAll(conn, maxBytes)` %s; use `%s.readAllWith(conn, %s.ReadOptions{maxBytes: ...})` (`math.MAX_INT` for no cap, where a negative value meant none)", p, dep, p, p)
	case lib == "compress" && qc.Callee == "pack" && n == 3:
		return fmt.Sprintf("`%s.pack(algo, data, level)` %s; use `%s.packWith(algo, data, %s.PackOptions{level: ...})`", p, dep, p, p)
	case lib == "compress" && qc.Callee == "stream" && n == 2:
		return fmt.Sprintf("`%s.stream(algo, level)` %s; use `%s.streamWith(algo, %s.PackOptions{level: ...})`", p, dep, p, p)
	case lib == "images" && qc.Callee == "encode" && n == 3:
		return fmt.Sprintf("`%s.encode(format, img, quality)` %s; use `%s.encodeWith(format, img, %s.EncodeOptions{quality: ...})`", p, dep, p, p)
	case lib == "images" && (qc.Callee == "resize" || qc.Callee == "fit") && n == 4:
		return fmt.Sprintf("`%s.%s(img, w, h, filter)` %s; use `%s.%sWith(img, w, h, %s.ResizeOptions{filter: ...})`", p, qc.Callee, dep, p, qc.Callee, p)
	case lib == "decimal" && qc.Callee == "div" && n == 3:
		return fmt.Sprintf("`%s.div(a, b, scale)` %s; use `%s.divRound(a, b, scale)`", p, dep, p)
	case lib == "decimal" && qc.Callee == "div" && n == 4:
		return fmt.Sprintf("`%s.div(a, b, scale, mode)` %s; use `%s.divRoundWith(a, b, scale, %s.RoundOptions{mode: ...})`", p, dep, p, p)
	case lib == "decimal" && qc.Callee == "round" && n == 3:
		return fmt.Sprintf("`%s.round(d, scale, mode)` %s; use `%s.roundWith(d, scale, %s.RoundOptions{mode: ...})`", p, dep, p, p)
	}
	return ""
}
