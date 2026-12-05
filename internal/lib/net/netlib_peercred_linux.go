// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && linux

package netlib

import (
	"fmt"

	"golang.org/x/sys/unix"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// peerCredFn implements `net.peerCred(conn) -> net.Cred`: the process id, user
// id and group id of the peer of a unix: stream connection (SO_PEERCRED), as
// they were when it connected (or, for the connecting side, when the peer
// called listen).
func peerCredFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fnName = "net.peerCred"
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("%s expects 1 argument (net.Conn), got %d", fnName, len(args))
	}
	id, err := extractID(fnName, "Conn", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	s, err := resolveConn(fnName, id)
	if err != nil {
		return interpreter.Null(), err
	}
	if !s.unix {
		return interpreter.Null(), fmt.Errorf("%s: peer credentials exist for a unix: connection only", fnName)
	}
	s.mu.Lock()
	c := s.c
	s.mu.Unlock()
	rc, err := rawConnOf(fnName, "net.Conn", c)
	if err != nil {
		return interpreter.Null(), err
	}
	var cred *unix.Ucred
	var gerr error
	if cerr := rc.Control(func(fd uintptr) {
		cred, gerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); cerr != nil {
		return interpreter.Null(), notOpen(fmt.Sprintf("%s: %v", fnName, cerr))
	}
	if gerr != nil {
		return interpreter.Null(), fmt.Errorf("%s: %v", fnName, gerr)
	}
	return makeCred(int64(cred.Pid), int64(cred.Uid), int64(cred.Gid)), nil
}
