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
	"os"
	goruntime "runtime"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

const msgTrunc = 0

func closeDesc(int) error { return errors.New("no descriptors on " + goruntime.GOOS) }

func dupCloexec(int) (int, error) {
	return -1, errors.New("no descriptor passing on " + goruntime.GOOS)
}

func socketPair() (own, child *os.File, err error) {
	return nil, nil, fmt.Errorf("socket pairs are not supported on %s", goruntime.GOOS)
}

func unboundGram() (stdnet.PacketConn, error) {
	return nil, fmt.Errorf("unixgram: sockets are not supported on %s", goruntime.GOOS)
}

func noFds(fnName string) (Value, error) {
	return runtime.Null(), fmt.Errorf("%s: descriptor passing is not supported on %s", fnName, goruntime.GOOS)
}

func fdOfFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) { return noFds("net.fdOf") }
func writeWithFdsFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return noFds("net.writeWithFds")
}
func readWithFdsFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return noFds("net.readWithFds")
}
func fdToFileFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) { return noFds("net.fdToFile") }
func fdToConnFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) { return noFds("net.fdToConn") }
func fdToListenerFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return noFds("net.fdToListener")
}
func inheritedFdFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return noFds("net.inheritedFd")
}
