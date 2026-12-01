// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix && !tinygo

package oslib

import (
	"os"
	"syscall"
)

// exitCode is a finished child's exit code. A child killed by a signal has
// none (ProcessState.ExitCode reports -1); it is 128 + the signal number, as
// shells report it, so the signal is not lost.
func exitCode(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
