// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo

package main

import (
	"fmt"
	"io"
	"os"
)

// printLSPUsage is the lsp line of the development usage text in
// jennifer-tiny-dev.
func printLSPUsage(w io.Writer) {
	fmt.Fprintln(w, "  (lsp: use the default `jennifer` binary)")
}

// The language server (lsp.go) is in the default binary only, the
// `tinygo_devtools` build included: an editor runs it on a development
// machine, beside the default interpreter.
func runLSP(args []string) int {
	fmt.Fprintln(os.Stderr, "jennifer lsp is not available in the TinyGo build; use the default `jennifer` binary")
	return 2
}
