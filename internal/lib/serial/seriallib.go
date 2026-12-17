// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package seriallib implements Jennifer's `serial` library: blocking access to a
// serial port (`/dev/ttyUSB0`, `/dev/ttyAMA0`, ...) with termios configuration
// (baud rate, data bits, parity, stop bits) that plain `fs` cannot reach.
//
// Build-tag split like `net`: the real Linux implementation
// (seriallib_linux.go, `linux && !tinygo`) drives the port through
// `golang.org/x/sys/unix` termios ioctls; every other build (Windows, macOS, or
// the TinyGo `jennifer-tiny`) selects seriallib_other.go, whose entry points
// return a friendly error pointing at the default `jennifer` binary on Linux.
//
// Blocking on purpose - concurrency is composed with `spawn`, not a duplicated
// async surface (same stance as `fs` / `net`). Handles use the integer-registry
// pattern: `serial.Port{id as int}` on the Jennifer side, live `*os.File` state
// in a package registry.
package seriallib

import (
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix and `use` name.
const LibraryName = "serial"

// Value keeps builtin signatures short.
type Value = runtime.Value

// Install registers the serial surface. The port-driving verbs (open / openWith
// / read / write / flush / close / setReadDeadline / setWriteDeadline) are
// provided by the build-tag-selected file.
func Install(in runtime.Registry) {
	in.RegisterNamespacedStruct(LibraryName, "Port", []types.Field{
		{Name: "id", Type: types.PrimitiveType(types.TypeInt)},
	})
	// Full line configuration for openWith; open() is the 8N1 shorthand. The
	// defaults are 9600 8N1, no flow control, exclusive; an explicit 0 or ""
	// is an invalid setting.
	in.RegisterNamespacedStruct(LibraryName, "Options", []types.Field{
		{Name: "baud", Type: types.PrimitiveType(types.TypeInt), Default: "9600"},
		{Name: "dataBits", Type: types.PrimitiveType(types.TypeInt), Default: "8"},
		{Name: "parity", Type: types.PrimitiveType(types.TypeString), Default: `"none"`},
		{Name: "stopBits", Type: types.PrimitiveType(types.TypeInt), Default: "1"},
		{Name: "flowControl", Type: types.PrimitiveType(types.TypeString), Default: `"none"`},
		{Name: "shared", Type: types.PrimitiveType(types.TypeBool)},
	})
	in.RegisterNamespaced(LibraryName, "open", openFn)
	in.RegisterNamespaced(LibraryName, "openWith", openWithFn)
	in.RegisterNamespaced(LibraryName, "read", readFn)
	in.RegisterNamespaced(LibraryName, "write", writeFn)
	in.RegisterNamespaced(LibraryName, "flush", flushFn)
	in.RegisterNamespaced(LibraryName, "close", closeFn)
	in.RegisterNamespaced(LibraryName, "setReadDeadline", setReadDeadlineFn)
	in.RegisterNamespaced(LibraryName, "setWriteDeadline", setWriteDeadlineFn)
}
