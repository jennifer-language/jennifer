// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !unix

package main

// installTermSignalRestore is a no-op where the terminating Unix signals it
// traps (SIGINT / SIGTERM / SIGHUP handled via re-raise) do not apply the same
// way (Windows). The `defer termlib.RestoreAll()` teardown still runs on every
// normal exit path there; only the signal-interception refinement is Unix-only,
// mirroring diag_unix.go / diag_other.go. Returns a no-op stop function.
func installTermSignalRestore() func() { return func() {} }

// installTestSignals is a no-op here for the same reason: a signal that ends
// `jennifer test` leaves the subprocess of an `--isolated` test to itself.
func installTestSignals(func()) func() { return func() {} }
