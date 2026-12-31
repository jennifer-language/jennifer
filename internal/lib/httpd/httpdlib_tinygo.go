// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo

// TinyGo stub for the `httpd` library. `jennifer-tiny` ships no network stack
// (no netdev driver in TinyGo's runtime), so every entry point returns a
// friendly Jennifer-level error pointing the user at the default `jennifer`
// binary - the same shape as the `net` and `os.run` stubs.

package httpdlib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// unavailable is the shared error every stub returns.
func unavailable(fnName string) (Value, error) {
	return runtime.Null(), fmt.Errorf("%s: `jennifer-tiny` (TinyGo build) does not include a network stack; use the default `jennifer` binary to run an HTTP server", fnName)
}

// ResetForTest is a no-op under TinyGo since no state exists.
func ResetForTest() {}

func listenFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) { return unavailable("httpd.listen") }
func setMaxBufferBudgetFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.setMaxBufferBudget")
}
func setMaxBufferBudgetFromRAMFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.setMaxBufferBudgetFromRAM")
}
func addressFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.address")
}
func maxInFlightFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.maxInFlight")
}
func maxStreamsFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.maxStreams")
}
func shutdownFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.shutdown")
}
func acceptFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) { return unavailable("httpd.accept") }
func methodFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) { return unavailable("httpd.method") }
func pathFn(_ runtime.BuiltinCtx, _ []Value) (Value, error)   { return unavailable("httpd.path") }
func queryFn(_ runtime.BuiltinCtx, _ []Value) (Value, error)  { return unavailable("httpd.query") }
func rawQueryFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.rawQuery")
}
func headerFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) { return unavailable("httpd.header") }
func hostFn(_ runtime.BuiltinCtx, _ []Value) (Value, error)   { return unavailable("httpd.host") }
func bodyFn(_ runtime.BuiltinCtx, _ []Value) (Value, error)   { return unavailable("httpd.body") }
func formPartsFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.formParts")
}
func formFieldsFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.formFields")
}
func remoteAddrFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.remoteAddr")
}
func timedOutFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.timedOut")
}
func isOpenFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) { return unavailable("httpd.isOpen") }
func requestValueFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.requestValue")
}
func setRequestValueFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.setRequestValue")
}
func setHeaderFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.setHeader")
}
func removeHeaderFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.removeHeader")
}
func etagFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) { return unavailable("httpd.etag") }
func respondFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.respond")
}
func serveFileFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.serveFile")
}
func serveDirFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.serveDir")
}
func respondStreamFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.respondStream")
}
func writeFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.write")
}
func flushFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.flush")
}
func closeFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.close")
}
func setWriteDeadlineFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.setWriteDeadline")
}
func setIdleTimeoutFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.setIdleTimeout")
}
func streamEndedFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.streamEnded")
}
func upgradeFn(_ runtime.BuiltinCtx, _ []Value) (Value, error) {
	return unavailable("httpd.upgrade")
}
