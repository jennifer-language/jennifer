// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package gpiolib implements Jennifer's `gpio` library over the modern
// `/dev/gpiochipN` character-device interface (the GPIO v2 line ioctls), the
// mainline-supported GPIO API since sysfs `/sys/class/gpio` was deprecated.
//
// A chip is a handle (`gpio.open(path) -> gpio.Chip`); setup / read / write /
// release take the chip and the pin, with IN / OUT direction constants. The
// library holds an internal (chip, pin) -> requested-line-fd registry.
//
// Build-tag split like `net`: the real Linux implementation (gpiolib_linux.go,
// `linux && !tinygo`); a friendly-error stub (gpiolib_other.go) everywhere else.
package gpiolib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// LibraryName is the namespace prefix and `use` name.
const LibraryName = "gpio"

// Value keeps builtin signatures short.
type Value = interpreter.Value

// Install registers the gpio surface. The line verbs are build-tag-selected.
func Install(in *interpreter.Interpreter) {
	in.RegisterNamespacedConst(LibraryName, "IN", interpreter.StringVal("in"))
	in.RegisterNamespacedConst(LibraryName, "OUT", interpreter.StringVal("out"))
	in.RegisterNamespacedStruct(LibraryName, "Chip", []parser.StructField{
		{Name: "id", Type: parser.PrimitiveType(parser.TypeInt)},
	})
	in.RegisterNamespaced(LibraryName, "open", openFn)
	in.RegisterNamespaced(LibraryName, "close", closeFn)
	in.RegisterNamespaced(LibraryName, "setup", setupFn)
	in.RegisterNamespaced(LibraryName, "read", readFn)
	in.RegisterNamespaced(LibraryName, "write", writeFn)
	in.RegisterNamespaced(LibraryName, "release", releaseFn)
}

// The parameters of the line verbs, for their argument-count messages.
const (
	setupArity   = "gpio.Chip, pin, direction"
	readArity    = "gpio.Chip, pin"
	writeArity   = "gpio.Chip, pin, value"
	releaseArity = "gpio.Chip, pin"
)

// checkArity checks a line verb's argument count against its parameters. A
// call one argument short whose first argument is an int is the removed
// pin-only form (on a process-wide chip), refused with its replacement.
func checkArity(fn string, args []Value, arity string) error {
	want := 1
	for _, r := range arity {
		if r == ',' {
			want++
		}
	}
	if len(args) == want {
		return nil
	}
	if len(args) == want-1 && len(args) > 0 && args[0].Kind == interpreter.KindInt {
		return fmt.Errorf("%s expects %d arguments (%s), got %d; there is no process-wide chip: "+
			"open one with gpio.open(path) and pass the gpio.Chip first", fn, want, arity, len(args))
	}
	return fmt.Errorf("%s expects %d arguments (%s), got %d", fn, want, arity, len(args))
}
