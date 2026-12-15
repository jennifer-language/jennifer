// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// removedRSANames are the `crypto.sign` / `verify` names removed in 0.29.0
// (M30.25), with the names that replace them.
var removedRSANames = map[string]string{
	"rsa-sha256": "rsa-pkcs1-sha256",
	"rsa-sha384": "rsa-pkcs1-sha384",
	"rsa-sha512": "rsa-pkcs1-sha512",
}

// checkRemovedCrypto (L302, from checkRemoved) reports the removed
// `crypto` call shapes that only their arguments tell apart: a literal
// `"rsa-sha*"` algorithm in `sign` / `verify`, and a password whose static
// type is `string` in `hashPassword` / `verifyPassword` (both take `bytes`).
// An algorithm or password of unknown static type is not reported.
func checkRemovedCrypto(c *checkCtx, t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) {
	if lib != "crypto" {
		return
	}
	const removed = "was removed in 0.29.0"
	p := qc.Prefix
	switch qc.Callee {
	case "sign", "verify":
		if len(qc.Args) == 0 {
			return
		}
		if lit, ok := qc.Args[0].(*parser.StringLit); ok {
			if now, old := removedRSANames[lit.Value]; old {
				c.report("L302", lit, fmt.Sprintf("`%s.%s(%q, ...)` %s; use %q (the same PKCS#1 v1.5 signature)", p, qc.Callee, lit.Value, removed, now))
			}
		}
	case "hashPassword", "verifyPassword":
		i := 1
		if qc.Callee == "verifyPassword" {
			i = 0
		}
		if len(qc.Args) <= i {
			return
		}
		if ty, ok := t.typeOf(qc.Args[i], resolve); ok && ty.Kind == types.TypeString {
			c.report("L302", qc.Args[i], fmt.Sprintf("a `string` password to `%s.%s` %s; pass `bytes`: `encoding.encode(\"utf-8\", password)`", p, qc.Callee, removed))
		}
	}
}

// removedCryptoPassword reports a `string` password to `hashPassword` /
// `verifyPassword`, so L110 leaves it to L302.
func removedCryptoPassword(t *typer, lib string, qc *parser.QualifiedCallExpr, resolve func(string) *binding) bool {
	if lib != "crypto" || (qc.Callee != "hashPassword" && qc.Callee != "verifyPassword") {
		return false
	}
	i := 1
	if qc.Callee == "verifyPassword" {
		i = 0
	}
	if len(qc.Args) <= i {
		return false
	}
	ty, ok := t.typeOf(qc.Args[i], resolve)
	return ok && ty.Kind == types.TypeString
}
