// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package spilib implements Jennifer's `spi` library: SPI devices
// (`/dev/spidev0.0`, ...). Open a device with its mode / speed / word size, then `transfer`
// bytes full-duplex (write and read happen together over one exchange), the
// `SPI_IOC_MESSAGE` ioctl that plain `fs` cannot issue.
//
// Build-tag split like `net`: the real Linux implementation (spilib_linux.go,
// `linux && !tinygo`) over golang.org/x/sys/unix; a friendly-error stub
// (spilib_other.go) everywhere else. Blocking; compose with `spawn`.
package spilib

import (
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix and `use` name.
const LibraryName = "spi"

// Value keeps builtin signatures short.
type Value = runtime.Value

// Install registers the spi surface. The device verbs are build-tag-selected.
func Install(in runtime.Registry) {
	in.RegisterNamespacedStruct(LibraryName, "Device", []types.Field{
		{Name: "id", Type: types.PrimitiveType(types.TypeInt)},
	})
	// The options of open; spi.Options{} is open without options (mode 0,
	// 500 kHz, 8 bits per word). An explicit speedHz or bitsPerWord 0 is out
	// of range.
	in.RegisterNamespacedStruct(LibraryName, "Options", []types.Field{
		{Name: "mode", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "speedHz", Type: types.PrimitiveType(types.TypeInt), Default: "500000"},
		{Name: "bitsPerWord", Type: types.PrimitiveType(types.TypeInt), Default: "8"},
	})
	in.RegisterNamespaced(LibraryName, "open", openFn)
	in.RegisterNamespaced(LibraryName, "openWith", openWithFn)
	in.RegisterNamespaced(LibraryName, "transfer", transferFn)
	in.RegisterNamespaced(LibraryName, "close", closeFn)
}
