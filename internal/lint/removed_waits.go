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
func checkRemovedWaits(c *checkCtx, t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) {
	if msg := removedWaitShape(t, lib, qc, resolve); msg != "" {
		c.report("L302", qc, msg)
	}
}

// removedWaitShape names the fix for a removed call shape, or "": the
// two-argument form whose second argument certainly is not the options
// struct the current two-argument form takes (M32.13).
func removedWaitShape(t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) string {
	p, n := qc.Prefix, len(qc.Args)
	const removed = "was removed in 0.29.0"
	switch {
	case lib == "fs" && qc.Callee == "watch" && n == 2 && lastArgNotOptions(t, lib, qc, resolve):
		return fmt.Sprintf("`%s.watch(path, intervalMs)` %s; use `%s.watch(path, %s.WatchOptions{intervalMs: ...})`", p, removed, p, p)
	case lib == "os" && qc.Callee == "spawn" && n == 2 && lastArgNotOptions(t, lib, qc, resolve):
		return fmt.Sprintf("`%s.spawn(argv, options)` %s; use `%s.spawn(argv, %s.SpawnOptions{stdout: ..., stderr: ...})`", p, removed, p, p)
	}
	return ""
}
