// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !unix || tinygo

package oslib

import "os"

// exitCode is a finished child's exit code (no signals on this platform).
func exitCode(ps *os.ProcessState) int { return ps.ExitCode() }
