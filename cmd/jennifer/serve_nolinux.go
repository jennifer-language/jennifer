// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !linux && !tinygo

package main

import "os/exec"

// setParentDeathSignal: only Linux has a parent-death signal.
func setParentDeathSignal(*exec.Cmd) {}
