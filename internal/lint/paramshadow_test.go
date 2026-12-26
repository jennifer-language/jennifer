// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
)

// A named function's parameter that shares a global's name is a load
// error since 0.32.0 (M33.21); lint lists each one: L302, naming the parameter, the function and the rename.
func TestShadowingParamRemoved(t *testing.T) {
	src := "def token as string init \"g\";\ndef const LIMIT as int init 3;\n" +
		"func f(token as string, n as int) as string { return $token; }\n" +
		"func g(other as int) as int { return $other; }\n" +
		"def s as string init f(\"x\", 1);\n"
	diags := lintSrc(t, src, only("L302"), lint.DefaultConfig())
	if len(diags) != 1 || diags[0].Line != 3 ||
		!strings.Contains(diags[0].Message, "parameter `token` of `f` shares its name with a global") ||
		!strings.Contains(diags[0].Message, "was removed in 0.32.0") ||
		!strings.Contains(diags[0].Message, "`tokenArg`") {
		t.Fatalf("got %v, want one L302 for token on line 3", diags)
	}
	// A local of the same name in another function, or a global defined
	// only inside a top-level block, is not a global the parameter shadows.
	clean := "func f(token as string) as string { return $token; }\n" +
		"if (true) { def token as string init \"b\"; }\n"
	if diags := lintSrc(t, clean, only("L302"), lint.DefaultConfig()); len(diags) != 0 {
		t.Fatalf("got %v, want none", diags)
	}
}
