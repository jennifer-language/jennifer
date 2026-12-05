// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && !linux

package netlib

import (
	"fmt"
	"runtime"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// peerCredFn: SO_PEERCRED is Linux's; elsewhere net.peerCred is a catchable
// error.
func peerCredFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return interpreter.Null(), fmt.Errorf("net.peerCred: peer credentials are not supported on %s", runtime.GOOS)
}
