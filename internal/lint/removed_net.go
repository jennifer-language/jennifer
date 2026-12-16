// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// removedNetShape names the fix for a `net` call shape removed in 0.29.0
// (M30.25): the trailing timeoutMs of connect / connectTLS / startTLS, and the
// trailing idle timeout of readAll / readN. A two-argument connectTLS /
// startTLS is the old shape only when its second argument is certainly an int
// (a net.TLSOptions is the current form), a two-argument connect when its
// second argument certainly is not a net.ConnectOptions (M32.13).
func removedNetShape(t *typer, qc *parser.QualifiedCallExpr, resolve func(string) *binding) string {
	p, n := qc.Prefix, len(qc.Args)
	const removed = "was removed in 0.29.0"
	intArg := func(i int) bool {
		ty, ok := t.typeOf(qc.Args[i], resolve)
		return ok && ty.Kind == types.TypeInt
	}
	switch {
	case qc.Callee == "connect" && n == 2 && lastArgNotOptions(t, "net", qc, resolve):
		return fmt.Sprintf("`%s.connect(addr, timeoutMs)` %s; use `%s.connect(addr, %s.ConnectOptions{timeoutMs: ...})`", p, removed, p, p)
	case qc.Callee == "connectTLS" && (n == 3 || (n == 2 && intArg(1))):
		return fmt.Sprintf("`%s.connectTLS(..., timeoutMs)` %s; use `%s.connect(addr, %s.ConnectOptions{timeoutMs: ..., tls: true, tlsOptions: ...})`", p, removed, p, p)
	case qc.Callee == "startTLS" && (n == 3 || (n == 2 && intArg(1))):
		return fmt.Sprintf("`%s.startTLS(..., timeoutMs)` %s; use `%s.startTLSWith(conn, %s.ConnectOptions{timeoutMs: ..., tlsOptions: ...})`", p, removed, p, p)
	case qc.Callee == "readAll" && n == 3:
		return fmt.Sprintf("`%s.readAll(conn, maxBytes, idleTimeoutMs)` %s; use `%s.setIdleTimeout(conn, ms)` before `%s.readAll(conn, %s.ReadOptions{maxBytes: ...})`", p, removed, p, p, p)
	case qc.Callee == "readN" && n == 3:
		return fmt.Sprintf("`%s.readN(conn, n, idleTimeoutMs)` %s; use `%s.setIdleTimeout(conn, ms)` before `%s.readN(conn, n)`", p, removed, p, p)
	}
	return ""
}

// removedArityShape reports the removed shapes the argument count alone tells
// apart, for L109, which has no scope to type an argument in: the three-argument
// net forms and the ml fit functions' chained hyper-parameters. L109 asks only
// for a count no signature accepts, so the counts the options forms share
// (M32.13) never reach here.
func removedArityShape(lib string, qc *parser.QualifiedCallExpr) bool {
	n := len(qc.Args)
	switch lib {
	case "net":
		switch qc.Callee {
		case "connect":
			return n == 2
		case "connectTLS", "startTLS", "readAll", "readN":
			return n == 3
		}
	case "ml":
		switch qc.Callee {
		case "logisticRegression", "randomForest", "randomForestRegressor":
			return n >= 3
		case "kMeans", "decisionTree", "decisionTreeRegressor":
			return n == 3
		}
	}
	return false
}
