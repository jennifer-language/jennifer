// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !linux && (!tinygo || tinygo_devtools)

package main

// copyXattrs does nothing: extended attributes are carried over on Linux only.
func copyXattrs(string, string) error { return nil }
