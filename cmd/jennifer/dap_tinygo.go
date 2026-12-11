// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo && tinygo_devtools

package main

import (
	"fmt"
	"os"
)

// runDAPStdio: the Debug Adapter Protocol server is part of the default
// binary only; jennifer-tiny-dev has the terminal debugger.
func runDAPStdio() int {
	fmt.Fprintln(os.Stderr, "jennifer debug --dap is not available in the TinyGo build; use the default `jennifer` binary")
	return 2
}
