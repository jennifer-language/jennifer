// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !unix && (!tinygo || tinygo_devtools)

package main

import "os"

// hardLinks returns 1: the link count is not read on this platform.
func hardLinks(os.FileInfo) uint64 { return 1 }
