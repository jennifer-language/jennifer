// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package seriallib

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// ptyPair opens a pseudo-terminal (no hardware) and returns its master and the
// slave path, which behaves like a serial port for termios purposes.
func ptyPair(t *testing.T) (*os.File, string) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	rc, _ := m.SyscallConn()
	var n int
	var cerr error
	_ = rc.Control(func(fd uintptr) {
		if cerr = unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); cerr == nil {
			n, cerr = unix.IoctlGetInt(int(fd), unix.TIOCGPTN)
		}
	})
	if cerr != nil {
		t.Skipf("pty: %v", cerr)
	}
	return m, fmt.Sprintf("/dev/pts/%d", n)
}

func options(fields ...runtime.StructField) Value {
	return runtime.NamespacedStructVal(LibraryName, "Options", fields)
}

// TestOpenWithDefaults: a serial.Options built without a field takes the
// 9600 8N1 default for it (a literal leaving one out gets the declared
// default, M32.12).
func TestOpenWithDefaults(t *testing.T) {
	ResetForTest()
	_, slave := ptyPair(t)
	opts := options(runtime.StructField{Name: "baud", Value: runtime.IntVal(19200)})
	p, err := openWithFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(slave), opts})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := closeFn(runtime.BuiltinCtx{}, []Value{p}); err != nil {
		t.Fatal(err)
	}
}

// TestCloseWakesRead: a read blocked in another task returns an error when the
// port is closed, rather than staying blocked in the kernel holding a freed fd
// number.
func TestCloseWakesRead(t *testing.T) {
	ResetForTest()
	_, slave := ptyPair(t)
	p, err := openFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(slave), runtime.IntVal(9600)})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := readFn(runtime.BuiltinCtx{}, []Value{p, runtime.IntVal(16)})
		done <- err
	}()
	if err := testslow.AwaitParked("lib/serial.readFn", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := closeFn(runtime.BuiltinCtx{}, []Value{p}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "serial.read") {
			t.Fatalf("read after close: %v", err)
		}
	case <-time.After(testslow.Scale(5 * time.Second)):
		t.Fatal("close did not wake the pending read")
	}
}

// TestPortStaysNonBlocking: the port fd is opened O_NONBLOCK (no wait for
// carrier on a CLOCAL-clear tty) and stays non-blocking through configure,
// read and write.
func TestPortStaysNonBlocking(t *testing.T) {
	ResetForTest()
	master, slave := ptyPair(t)
	p, err := openFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(slave), runtime.IntVal(9600)})
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn(runtime.BuiltinCtx{}, []Value{p})
	if _, err := master.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := readFn(runtime.BuiltinCtx{}, []Value{p, runtime.IntVal(1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := writeFn(runtime.BuiltinCtx{}, []Value{p, runtime.BytesVal([]byte("y"))}); err != nil {
		t.Fatal(err)
	}
	ps, err := resolvePort("t", []Value{p})
	if err != nil {
		t.Fatal(err)
	}
	rc, _ := ps.f.SyscallConn()
	var flags int
	_ = rc.Control(func(fd uintptr) { flags, _ = unix.FcntlInt(fd, unix.F_GETFL, 0) })
	if flags&unix.O_NONBLOCK == 0 {
		t.Error("port fd is in blocking mode")
	}
}
