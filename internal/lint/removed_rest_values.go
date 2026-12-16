// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"
	"math"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// checkRemovedRestValues reports (L302) a call shape removed in 0.29.0
// (M30.25); removedRestValues names the fix.
func checkRemovedRestValues(c *checkCtx, t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) {
	if msg := removedRestValues(t, lib, qc, resolve); msg != "" {
		c.report("L302", qc, msg)
	}
}

// removedRestValues names the fix for a call shape removed in 0.29.0 (the
// `ml` fit functions' chained hyper-parameter arguments, `convert.toInt` on a
// fractional float), or "" for any other call. A whole removed name
// (`stats.multipleRegression`, ...) is in libsig.
func removedRestValues(t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) string {
	p, n := qc.Prefix, len(qc.Args)
	const removed = "was removed in 0.29.0"
	switch lib {
	case "convert":
		if qc.Callee != "toInt" || n != 1 {
			return ""
		}
		// An integral float literal converts.
		if lit, ok := qc.Args[0].(*parser.FloatLit); ok && lit.Value == math.Trunc(lit.Value) {
			return ""
		}
		if ty, ok := t.typeOf(qc.Args[0], resolve); ok && ty.Kind == types.TypeFloat {
			return fmt.Sprintf("`%s.toInt(float)` throws for a fractional float since 0.29.0 (it truncated); use `math.trunc` / `round` / `floor` / `ceil`, which return the int", p)
		}
	case "ml":
		// Three arguments are also the options form (M32.13): the removed
		// shape only when the third certainly is not the options struct.
		if n == 3 && !lastArgNotOptions(t, lib, qc, resolve) {
			return ""
		}
		switch {
		case qc.Callee == "logisticRegression" && n >= 3:
			return fmt.Sprintf("`%s.logisticRegression(X, y, lr[, epochs])` %s; use `%s.logisticRegression(X, y, %s.LogisticOptions{learningRate: ..., epochs: ...})`", p, removed, p, p)
		case qc.Callee == "kMeans" && n == 3:
			return fmt.Sprintf("`%s.kMeans(X, k, maxIter)` %s; use `%s.kMeans(X, k, %s.KMeansOptions{maxIter: ...})`", p, removed, p, p)
		case (qc.Callee == "decisionTree" || qc.Callee == "decisionTreeRegressor") && n == 3:
			return fmt.Sprintf("`%s.%s(X, y, maxDepth)` %s; use `%s.%s(X, y, %s.TreeOptions{maxDepth: ...})`", p, qc.Callee, removed, p, qc.Callee, p)
		case (qc.Callee == "randomForest" || qc.Callee == "randomForestRegressor") && n >= 3:
			return fmt.Sprintf("`%s.%s(X, y, nTrees[, maxDepth])` %s; use `%s.%s(X, y, %s.ForestOptions{nTrees: ..., maxDepth: ...})`", p, qc.Callee, removed, p, qc.Callee, p)
		}
	}
	return ""
}
