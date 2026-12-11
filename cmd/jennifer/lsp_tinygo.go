// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo

package main

import (
	"fmt"
	"os"
)

// The language server (lsp.go) is in the default binary only, the
// `tinygo_devtools` build included: an editor runs it on a development
// machine, beside the default interpreter.
func runLSP(args []string) int {
	fmt.Fprintln(os.Stderr, "jennifer lsp is a development feature, not available in the constrained (TinyGo) build; use the default `jennifer` binary")
	return 2
}
