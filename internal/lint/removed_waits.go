// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// checkRemovedWaits reports (L302) the optional-argument call shapes 0.29.0
// removed for options structs (M30.25) on a call to the built-in library lib:
// the positional interval of `fs.watch` and the options map of `os.spawn`.
func checkRemovedWaits(c *checkCtx, lib string, qc *parser.QualifiedCallExpr) {
	if msg := removedWaitShape(lib, qc); msg != "" {
		c.report("L302", qc, msg)
	}
}

// removedWaitShape names the fix for a removed call shape, or "".
func removedWaitShape(lib string, qc *parser.QualifiedCallExpr) string {
	p, n := qc.Prefix, len(qc.Args)
	const removed = "was removed in 0.29.0"
	switch {
	case lib == "fs" && qc.Callee == "watch" && n == 2:
		return fmt.Sprintf("`%s.watch(path, intervalMs)` %s; use `%s.watchWith(path, %s.WatchOptions{intervalMs: ...})`", p, removed, p, p)
	case lib == "os" && qc.Callee == "spawn" && n == 2:
		return fmt.Sprintf("`%s.spawn(argv, options)` %s; use `%s.spawnWith(argv, %s.SpawnOptions{stdout: ..., stderr: ...})`", p, removed, p, p)
	}
	return ""
}
