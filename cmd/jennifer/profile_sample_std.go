// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

// profileSampleSupported reports whether `jennifer profile --sample` works in
// this build: the sampling clock is a goroutine, which Go's preemptive
// scheduler runs while the program computes.
const profileSampleSupported = true
