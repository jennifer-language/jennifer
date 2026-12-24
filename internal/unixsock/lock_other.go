// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package unixsock

// lockDir needs flock.
func lockDir(string) (unlock func()) { return func() {} }
