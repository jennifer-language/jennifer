// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo && tinygo_devtools

package main

// profileSampleSupported is false on jennifer-tiny-dev: its cooperative
// scheduler (-scheduler=tasks) runs the sampling clock's goroutine only when
// the program blocks, so a program that computes would get no samples.
const profileSampleSupported = false
