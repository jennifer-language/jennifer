// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package unixsock

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// bindModed binds a socket at path that is never looser than 0660: Linux
// creates the socket file with the socket inode's mode less the umask, so a
// fchmod before bind sets it. The kernel then knows the socket by path itself,
// which a datagram's receiver sees and answers to.
func bindModed(network, path string) (any, error) {
	typ := unix.SOCK_STREAM
	if network == "unixgram" {
		typ = unix.SOCK_DGRAM
	}
	fd, err := unix.Socket(unix.AF_UNIX, typ|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, opErr(network, path, "socket", err)
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close() // FileListener / FilePacketConn hold a duplicate
	if err := unix.Fchmod(fd, 0o660); err != nil {
		return nil, nil
	}
	if err := unix.Bind(fd, &unix.SockaddrUnix{Name: path}); err != nil {
		return nil, opErr(network, path, "bind", err)
	}
	if network == "unix" {
		if err := unix.Listen(fd, unix.SOMAXCONN); err != nil {
			_ = os.Remove(path)
			return nil, opErr(network, path, "listen", err)
		}
		l, err := net.FileListener(f)
		if err != nil {
			_ = os.Remove(path)
			return nil, err
		}
		return l, nil
	}
	c, err := net.FilePacketConn(f)
	if err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	return c, nil
}

func opErr(network, path, call string, err error) error {
	return &net.OpError{Op: "listen", Net: network, Addr: &net.UnixAddr{Name: path, Net: network},
		Err: os.NewSyscallError(call, err)}
}
