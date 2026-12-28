// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && linux

package netlib

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// Neither end of a child's connection may reach another child by inheritance:
// a stray copy of the program's end would keep the child waiting for input.
func TestSocketPairCloseOnExec(t *testing.T) {
	own, child, err := socketPair()
	if err != nil {
		t.Fatal(err)
	}
	defer own.Close()
	defer child.Close()
	for _, f := range []*os.File{own, child} {
		flags, err := unix.FcntlInt(f.Fd(), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC == 0 {
			t.Errorf("%s: flags %#x, %v: not close-on-exec", f.Name(), flags, err)
		}
	}
}
