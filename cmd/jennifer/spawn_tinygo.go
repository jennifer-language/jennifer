// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo

package main

import (
	"os"
	"os/exec"
)

// canSpawnSelf reports whether this build can start a copy of itself as a
// subprocess (`jennifer test --isolated`). TinyGo has no os/exec, so
// jennifer-tiny-dev refuses --isolated rather than fail every test.
const canSpawnSelf = false

// setParentDeathSignal is never reached: nothing starts a subprocess here.
func setParentDeathSignal(*exec.Cmd) {}

// signalIgnored reports whether the process ignores a signal. TinyGo's runtime
// cannot tell, so none counts as ignored.
func signalIgnored(os.Signal) bool { return false }
