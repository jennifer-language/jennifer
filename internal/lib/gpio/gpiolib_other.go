// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !linux || tinygo

// Stub of the `gpio` library for non-Linux hosts and the TinyGo `jennifer-tiny`
// build: the GPIO character device is a Linux `/dev` + ioctl feature those
// builds do not carry.

package gpiolib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

func unavailable(fn string) (Value, error) {
	return runtime.Null(), fmt.Errorf("%s: the gpiochip character device is Linux-only; use the default `jennifer` binary on Linux", fn)
}

// ResetForTest is a no-op where no state exists.
func ResetForTest() {}

// verb is a line verb's stub: the argument count is checked as on Linux, so
// a removed pin-only call reads the same everywhere.
func verb(fn, arity string) runtime.Builtin {
	return func(_ runtime.BuiltinCtx, args []Value) (Value, error) {
		if err := checkArity(fn, args, arity); err != nil {
			return runtime.Null(), err
		}
		return unavailable(fn)
	}
}

var (
	setupFn   = verb("gpio.setup", setupArity)
	readFn    = verb("gpio.read", readArity)
	writeFn   = verb("gpio.write", writeArity)
	releaseFn = verb("gpio.release", releaseArity)
)

func openFn(_ runtime.BuiltinCtx, _ []Value) (Value, error)  { return unavailable("gpio.open") }
func closeFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) { return unavailable("gpio.close") }
