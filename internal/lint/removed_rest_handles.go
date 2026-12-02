// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// gpioPinOnlyArity is the argument count of each pin-only `gpio` call removed
// in 0.29.0 (M30.25): the forms on the process-wide chip. The current forms
// take a `gpio.Chip` first, one argument more.
var gpioPinOnlyArity = map[string]int{"setup": 2, "read": 1, "write": 2, "release": 1}

// checkRemovedRestHandles reports (L302) the pin-only `gpio` calls, which only
// the argument count tells apart. Whole removed functions (`gpio.chip`,
// `spi.configure`, `httpd.listenTLS`, ...) are in libsig.
func checkRemovedRestHandles(c *checkCtx, lib string, qc *parser.QualifiedCallExpr) {
	if !removedPinOnly(lib, qc) {
		return
	}
	p := qc.Prefix
	c.report("L302", qc, fmt.Sprintf("the pin-only `%s.%s` (on the process-wide chip) was removed in 0.29.0; "+
		"open the chip with `%s.open(path)` and pass the `%s.Chip` first: `%s.%s(chip, pin, ...)`", p, qc.Callee, p, p, p, qc.Callee))
}

// removedPinOnly reports a pin-only `gpio` call: one argument short of the
// current form.
func removedPinOnly(lib string, qc *parser.QualifiedCallExpr) bool {
	if lib != "gpio" {
		return false
	}
	n, ok := gpioPinOnlyArity[qc.Callee]
	return ok && len(qc.Args) == n
}
