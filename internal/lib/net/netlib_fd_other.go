// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

// Descriptor passing, socket activation and unbound unixgram sockets need the
// Unix socket API; on other systems (Windows: AF_UNIX stream sockets only)
// each call is a catchable error.

package netlib

import (
	"errors"
	"fmt"
	stdnet "net"
	"runtime"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

const msgTrunc = 0

func closeDesc(int) error { return errors.New("no descriptors on " + runtime.GOOS) }

func dupCloexec(int) (int, error) { return -1, errors.New("no descriptor passing on " + runtime.GOOS) }

func unboundGram() (stdnet.PacketConn, error) {
	return nil, fmt.Errorf("unixgram: sockets are not supported on %s", runtime.GOOS)
}

func noFds(fnName string) (Value, error) {
	return interpreter.Null(), fmt.Errorf("%s: descriptor passing is not supported on %s", fnName, runtime.GOOS)
}

func fdOfFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) { return noFds("net.fdOf") }
func writeWithFdsFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return noFds("net.writeWithFds")
}
func readWithFdsFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return noFds("net.readWithFds")
}
func fdToFileFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) { return noFds("net.fdToFile") }
func fdToConnFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) { return noFds("net.fdToConn") }
func fdToListenerFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return noFds("net.fdToListener")
}
func inheritedFdFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return noFds("net.inheritedFd")
}
