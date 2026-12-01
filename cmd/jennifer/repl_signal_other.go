// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !unix

package main

import (
	"sync/atomic"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// watchReplSignals is a no-op where the Unix signals it handles do not
// apply the same way (Windows).
func watchReplSignals(*interpreter.Interpreter, *atomic.Bool, *atomic.Bool, func()) func() {
	return func() {}
}
