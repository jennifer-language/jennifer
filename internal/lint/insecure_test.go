// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
)

// L124 (M32.23): a security opt-out set to a literal true, in a struct
// literal or by assignment, is named; false and a computed value are not.
func TestInsecureOptOut(t *testing.T) {
	src := "use net;\nuse os;\n" +
		"def o as net.TLSOptions init net.TLSOptions{skipVerify: true};\n" +
		"def p as net.TLSOptions;\n" +
		"$p.skipVerify = true;\n" +
		"def q as net.TLSOptions init net.TLSOptions{skipVerify: false};\n" +
		"def r as net.TLSOptions init net.TLSOptions{skipVerify: os.hasEnv(\"DEV\")};\n"
	diags := lintSrc(t, src, only("L124"), lint.DefaultConfig())
	if len(diags) != 2 || diags[0].Line != 3 || diags[1].Line != 5 {
		t.Fatalf("got %v, want L124 on lines 3 and 5", diags)
	}
}
