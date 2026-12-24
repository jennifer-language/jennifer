// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix && !tinygo

package stdinbuf

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// inputReady reports whether a read of src would return at once, with data or
// with the end of input; known is false when src cannot tell.
func inputReady(src io.Reader) (ready, known bool) {
	f, ok := src.(*os.File)
	if !ok {
		return false, false
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return false, false
	}
	err = rc.Control(func(fd uintptr) {
		p := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, perr := unix.Poll(p, 0)
		if perr != nil || p[0].Revents&unix.POLLNVAL != 0 {
			return
		}
		ready, known = n > 0, true
	})
	return ready, known && err == nil
}
