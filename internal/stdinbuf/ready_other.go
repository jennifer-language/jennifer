// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !unix || tinygo

package stdinbuf

import "io"

// inputReady cannot tell without poll(2).
func inputReady(io.Reader) (ready, known bool) { return false, false }
