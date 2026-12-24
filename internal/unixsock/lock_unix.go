// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package unixsock

import (
	"os"
	"syscall"
	"time"
)

// lockWait bounds the wait for another instance, which holds the lock for one
// probe and one bind. Whoever can read the directory can lock it, so a lock
// held longer is not allowed to keep a server from starting.
const lockWait = 2 * time.Second

// lockDir serialises binds in dir between processes and returns the release. The
// lock is a flock on the directory itself, which leaves no file behind and ends
// with the process. Best effort: a directory that cannot be opened or a
// filesystem without flock is not locked.
func lockDir(dir string) (unlock func()) {
	f, err := os.Open(dir)
	if err != nil {
		return func() {}
	}
	rc, err := f.SyscallConn()
	if err != nil {
		_ = f.Close()
		return func() {}
	}
	for deadline := time.Now().Add(lockWait); ; time.Sleep(2 * time.Millisecond) {
		var lerr error
		if err := rc.Control(func(fd uintptr) { lerr = syscall.Flock(int(fd), syscall.LOCK_EX|syscall.LOCK_NB) }); err != nil {
			break
		}
		if lerr == syscall.EINTR || (lerr == syscall.EWOULDBLOCK && time.Now().Before(deadline)) {
			continue
		}
		break
	}
	return func() { _ = f.Close() } // closing drops the lock
}
