// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo

// TinyGo stub for the `net` library. TinyGo 0.41 compiles
// most of the standard-Go `net` surface but requires a netdev
// driver at runtime (which the `jennifer-tiny` binary doesn't
// register), and lacks `net.ListenPacket` entirely for UDP. Rather
// than surface cryptic runtime errors from deep inside Go's
// runtime, every entry point returns a friendly Jennifer-level
// message pointing the user at the default `jennifer` binary
// (standard-Go build).
//
// This mirrors the `os.run` pattern.

package netlib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// unavailable is the shared error every stub returns. Named so the
// message stays uniform across the surface and future edits happen
// in one place.
func unavailable(fnName string) (Value, error) {
	return interpreter.Null(), fmt.Errorf("%s: `jennifer-tiny` (TinyGo build) does not include a network stack; use the default `jennifer` binary for network I/O", fnName)
}

// ResetForTest is a no-op under TinyGo since no state exists.
func ResetForTest() {}

// TCP.

func connectFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.connect")
}
func setIdleTimeoutFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.setIdleTimeout")
}
func connectWithFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.connectWith")
}
func startTLSWithFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.startTLSWith")
}
func lookupWithFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.lookupWith")
}
func reverseLookupWithFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.reverseLookupWith")
}
func connectTLSFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.connectTLS")
}
func startTLSFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.startTLS")
}
func listenFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.listen")
}
func acceptFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.accept")
}
func readBytesFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.readBytes")
}
func readAllFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.readAll")
}
func readNFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.readN")
}
func writeBytesFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.writeBytes")
}
func setReadDeadlineFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.setReadDeadline")
}
func setWriteDeadlineFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.setWriteDeadline")
}
func abortFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.abort")
}
func addressFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.address")
}

// UDP.

func listenUDPFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.listenUDP")
}
func sendToFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.sendTo")
}
func recvFromFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.recvFrom")
}
func setBroadcastFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.setBroadcast")
}
func bindToDeviceFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.bindToDevice")
}

// DNS.

func lookupFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.lookup")
}

// setupDNS does nothing: jennifer-tiny has no network stack, and keeps the
// system resolver behaviour.
func setupDNS() {}
func reverseLookupFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.reverseLookup")
}

// Close paths (called from the polymorphic net.close dispatcher).

func closeConn(_ int64) error {
	return fmt.Errorf("net.close: `jennifer-tiny` (TinyGo build) does not include a network stack; use the default `jennifer` binary for network I/O")
}
func closeListener(_ int64) error {
	return fmt.Errorf("net.close: `jennifer-tiny` (TinyGo build) does not include a network stack; use the default `jennifer` binary for network I/O")
}
func closeUDP(_ int64) error {
	return fmt.Errorf("net.close: `jennifer-tiny` (TinyGo build) does not include a network stack; use the default `jennifer` binary for network I/O")
}

// Unix domain sockets and descriptor passing.

func peerCredFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.peerCred")
}
func fdOfFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.fdOf")
}
func writeWithFdsFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.writeWithFds")
}
func readWithFdsFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.readWithFds")
}
func fdToFileFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.fdToFile")
}
func fdToConnFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.fdToConn")
}
func fdToListenerFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.fdToListener")
}
func closeFdFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.closeFd")
}
func inheritedFdFn(_ interpreter.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("net.inheritedFd")
}
