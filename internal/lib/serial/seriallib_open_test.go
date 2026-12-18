// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package seriallib

import (
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// speedOf opens path through fn with args after the path and returns the
// baud bits the port was left at (a pty keeps them; it forces CS8 itself).
func speedOf(t *testing.T, fn func(runtime.BuiltinCtx, []Value) (Value, error), path string, args ...Value) uint32 {
	t.Helper()
	fd := openSlave(t, path)
	p, err := fn(runtime.BuiltinCtx{}, append([]Value{runtime.StringVal(path)}, args...))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = closeFn(runtime.BuiltinCtx{}, []Value{p}) }()
	tio, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	return tio.Cflag & unix.CBAUD
}

// TestOpenOptions (M32.26): open(path) is 9600 8N1 and exclusive;
// open(path, Options) is openWith with the same options; the deprecated
// open(path, baud) shape still opens at that rate.
func TestOpenOptions(t *testing.T) {
	ResetForTest()
	_, slave := ptyPair(t)
	if got := speedOf(t, openFn, slave); got != unix.B9600 {
		t.Errorf("open(path): speed %#o, want B9600", got)
	}
	opts := options(field("baud", runtime.IntVal(115200)), field("shared", runtime.BoolVal(true)))
	if got, want := speedOf(t, openFn, slave, opts), speedOf(t, openWithFn, slave, opts); got != unix.B115200 || got != want {
		t.Errorf("open(path, Options{baud: 115200}): speed %#o, openWith %#o, want B115200", got, want)
	}
	if got := speedOf(t, openFn, slave, runtime.IntVal(19200)); got != unix.B19200 {
		t.Errorf("open(path, 19200): speed %#o, want B19200", got)
	}

	// Exclusive by default: a second open of the claimed port is refused.
	p, err := openFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(slave)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = closeFn(runtime.BuiltinCtx{}, []Value{p}) }()
	if _, err := openFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(slave)}); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("second open(path): err %v, want busy", err)
	}

	for _, c := range []struct {
		args []Value
		want string
	}{
		{nil, "serial.open expects 1 or 2 arguments"},
		{[]Value{runtime.StringVal(slave), runtime.StringVal("9600")}, "serial.open: second argument must be a serial.Options, got string"},
		{[]Value{runtime.StringVal(slave), runtime.IntVal(0)}, "serial.open: unsupported baud rate 0"},
	} {
		if _, err := openFn(runtime.BuiltinCtx{}, c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("open(%v): err %v, want %q", c.args, err, c.want)
		}
	}
}
