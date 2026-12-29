// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && (linux || darwin || freebsd || netbsd || openbsd || dragonfly)

// Descriptor passing over a unix: stream connection (SCM_RIGHTS), the
// adoption of a descriptor into the usual handles, socket activation, and an
// unbound unixgram socket: the Unix systems whose socket API Go's packages
// cover alike.

package netlib

import (
	"errors"
	"fmt"
	"io"
	stdnet "net"
	"os"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	fslib "jennifer-lang.dev/jennifer/internal/lib/fs"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// msgTrunc is the recvmsg flag of a datagram cut to the buffer.
const msgTrunc = unix.MSG_TRUNC

func closeDesc(fd int) error { return unix.Close(fd) }

// dupCloexec duplicates fd with close-on-exec set.
func dupCloexec(fd int) (int, error) {
	return unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
}

// socketPair returns the two ends of a connected stream socket pair. The fork
// lock keeps a child started meanwhile from inheriting either end before it is
// close-on-exec: a stray copy of the program's end would keep the child from
// ever seeing the end of its input.
func socketPair() (own, child *os.File, err error) {
	syscall.ForkLock.RLock()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(fds[0])
		unix.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, nil, os.NewSyscallError("socketpair", err)
	}
	return os.NewFile(uintptr(fds[0]), "conn"), os.NewFile(uintptr(fds[1]), "stdio"), nil
}

// unboundGram opens a unixgram socket bound to no path: it sends with
// net.sendTo and cannot be answered.
func unboundGram() (stdnet.PacketConn, error) {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	unix.CloseOnExec(fd)
	f := os.NewFile(uintptr(fd), "unixgram")
	defer f.Close()
	return stdnet.FilePacketConn(f) // a duplicate; f's descriptor closes here
}

// fdOfFn implements `net.fdOf(handle) -> net.Fd`: a close-on-exec duplicate
// of the descriptor behind an fs.File, net.Conn, net.Listener or
// net.UDPSocket; the handle stays open. Bytes a read has buffered in the
// handle stay with the handle.
func fdOfFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fnName = "net.fdOf"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (fs.File, net.Conn, net.Listener or net.UDPSocket), got %d", fnName, len(args))
	}
	v := args[0]
	var d int
	var err error
	switch {
	case v.Kind == runtime.KindStruct && v.StructNS() == fslib.LibraryName && v.StructName() == "File":
		err = fslib.WithFile(fnName, v, func(f *os.File) error {
			rc, rerr := f.SyscallConn()
			if rerr != nil {
				return fmt.Errorf("%s: %v", fnName, rerr)
			}
			d, rerr = dupRaw(fnName, rc)
			return rerr
		})
	case v.Kind == runtime.KindStruct && v.StructNS() == LibraryName && v.StructName() == "Conn":
		d, err = dupHandle(fnName, v, "Conn", func(id int64) (any, error) {
			s, rerr := resolveConn(fnName, id)
			if rerr != nil {
				return nil, rerr
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.c, nil
		})
	case v.Kind == runtime.KindStruct && v.StructNS() == LibraryName && v.StructName() == "Listener":
		d, err = dupHandle(fnName, v, "Listener", func(id int64) (any, error) {
			s, rerr := resolveListener(fnName, id)
			if rerr != nil {
				return nil, rerr
			}
			return s.l, nil
		})
	case v.Kind == runtime.KindStruct && v.StructNS() == LibraryName && v.StructName() == "UDPSocket":
		d, err = dupHandle(fnName, v, "UDPSocket", func(id int64) (any, error) {
			s, rerr := resolveUDP(fnName, id)
			if rerr != nil {
				return nil, rerr
			}
			return s.c, nil
		})
	default:
		return runtime.Null(), fmt.Errorf("%s: argument must be an fs.File, net.Conn, net.Listener or net.UDPSocket, got %s", fnName, typeName(v))
	}
	if err != nil {
		return runtime.Null(), err
	}
	out, err := registerFds(fnName, []int{d})
	if err != nil {
		return runtime.Null(), err
	}
	return out[0], nil
}

// dupHandle duplicates the descriptor of the net handle v (struct name kind),
// which get resolves.
func dupHandle(fnName string, v Value, kind string, get func(int64) (any, error)) (int, error) {
	id, err := extractID(fnName, kind, v)
	if err != nil {
		return -1, err
	}
	h, err := get(id)
	if err != nil {
		return -1, err
	}
	rc, err := rawConnOf(fnName, "net."+kind, h)
	if err != nil {
		return -1, err
	}
	return dupRaw(fnName, rc)
}

// unixConnArg resolves a net.Conn argument that must be a unix: stream
// connection.
func unixConnArg(fnName string, v Value) (*connState, *stdnet.UnixConn, error) {
	id, err := extractID(fnName, "Conn", v)
	if err != nil {
		return nil, nil, err
	}
	s, err := resolveConn(fnName, id)
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	c := s.c
	s.mu.Unlock()
	uc, ok := c.(*stdnet.UnixConn)
	if !ok {
		return nil, nil, fmt.Errorf("%s: descriptors pass over a unix: stream connection only", fnName)
	}
	return s, uc, nil
}

// writeWithFdsFn implements `net.writeWithFds(conn, b, fds)`: send b with the
// descriptors fds in one message (SCM_RIGHTS); the receiver gets duplicates,
// and fds stay open here. At most 253 descriptors (SCM_MAX_FD), and at least
// one byte with them (a stream socket delivers no descriptors without data):
// both checked before anything is sent.
func writeWithFdsFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fnName = "net.writeWithFds"
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("%s expects 3 arguments (net.Conn, bytes, list of net.Fd), got %d", fnName, len(args))
	}
	data, err := takeBytesArg(fnName, args, 1, "data")
	if err != nil {
		return runtime.Null(), err
	}
	if args[2].Kind != runtime.KindList {
		return runtime.Null(), fmt.Errorf("%s: fds must be list of net.Fd, got %s", fnName, args[2].Kind)
	}
	list := args[2].List()
	if len(list) > maxFdsPerMsg {
		return runtime.Null(), limits.Capf("%s: %d descriptors, at most %d fit in one message", fnName, len(list), maxFdsPerMsg)
	}
	if len(list) > 0 && len(data) == 0 {
		return runtime.Null(), fmt.Errorf("%s: descriptors need at least one byte of data to travel with", fnName)
	}
	ids := make([]int64, len(list))
	for i, e := range list {
		if ids[i], err = fdArg(fnName, e); err != nil {
			return runtime.Null(), err
		}
	}
	_, uc, err := unixConnArg(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	dups := make([]int, 0, len(ids))
	defer func() { closeRaw(dups) }()
	for _, id := range ids {
		d, derr := dupRegistered(fnName, id)
		if derr != nil {
			return runtime.Null(), derr
		}
		dups = append(dups, d)
	}
	var oob []byte
	if len(dups) > 0 {
		oob = unix.UnixRights(dups...)
	}
	n, _, werr := uc.WriteMsgUnix(data, oob, nil)
	if werr == nil && n < len(data) {
		// A stream socket may take part of the data; the descriptors went
		// with that part, the rest follows plainly.
		_, werr = uc.Write(data[n:])
	}
	if werr != nil {
		return runtime.Null(), failure(ctx, fnName, "write", werr)
	}
	return runtime.Null(), nil
}

// readWithFdsFn implements `net.readWithFds(conn, n) -> net.FdRead`: read up
// to n bytes (as readBytes) with the descriptors that arrive with them, each
// close-on-exec and registered as a net.Fd. Bytes an earlier read buffered
// come first, without descriptors (the kernel closed any that came with
// them). A truncated or malformed control message closes every descriptor it
// brought and throws.
func readWithFdsFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fnName = "net.readWithFds"
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (net.Conn, n), got %d", fnName, len(args))
	}
	n, err := takeIntArg(fnName, args, 1, "n")
	if err != nil {
		return runtime.Null(), err
	}
	if n < 1 {
		return runtime.Null(), fmt.Errorf("%s: n must be >= 1, got %d", fnName, n)
	}
	if n > maxReadBytes {
		return runtime.Null(), limits.Capf("%s: %d exceeds the %d-byte per-call limit", fnName, n, maxReadBytes)
	}
	s, uc, err := unixConnArg(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	s.readMu.Lock()
	defer s.readMu.Unlock()
	s.unreadPartial()
	s.mu.Lock()
	r, sticky := s.r, s.sticky
	idle, userDeadline := s.idle, s.deadline
	s.mu.Unlock()
	if sticky {
		return makeFdRead([]byte{}, nil), nil
	}
	if b := r.Buffered(); b > 0 || (s.pending != nil && s.pending.Len() > 0) {
		// Read ahead by an earlier read, or put back by a timed-out one: r
		// serves these without reading the socket.
		buf := make([]byte, min(int(n), max(b, readChunk)))
		read, _ := r.Read(buf)
		return makeFdRead(buf[:read], nil), nil
	}
	buf := make([]byte, min(int(n), readChunk))
	oob := make([]byte, unix.CmsgSpace(maxFdsPerMsg*4))
	w := watchCancel(ctx, uc)
	if idle > 0 || w != nil {
		defer s.restoreReadDeadline(uc) // runs after the watch has stopped
	}
	defer w.stop()
	if arm := idleArmer(uc, w, idle, userDeadline); arm != nil {
		arm()
	}
	read, oobn, flags, _, rerr := uc.ReadMsgUnix(buf, oob)
	raw, perr := parseRights(oob[:oobn])
	if errors.Is(rerr, io.EOF) && read == 0 && len(raw) == 0 && !w.stop() {
		rerr = nil // end of stream: the read == 0 branch below, as readBytes
	}
	if rerr != nil {
		closeRaw(raw)
		if w.stop() {
			return runtime.Null(), runtime.ErrTaskCancelled()
		}
		return runtime.Null(), failure(ctx, fnName, "read", rerr)
	}
	if flags&unix.MSG_CTRUNC != 0 {
		closeRaw(raw)
		return runtime.Null(), fmt.Errorf("%s: the control message was truncated; the descriptors it carried are closed", fnName)
	}
	if perr != nil {
		closeRaw(raw)
		return runtime.Null(), fmt.Errorf("%s: %v; the descriptors it carried are closed", fnName, perr)
	}
	if read == 0 && len(raw) == 0 {
		s.mu.Lock()
		s.sticky = true
		s.mu.Unlock()
		return makeFdRead([]byte{}, nil), nil
	}
	vals, err := registerFds(fnName, raw)
	if err != nil {
		return runtime.Null(), err
	}
	return makeFdRead(buf[:read], vals), nil
}

// parseRights collects the descriptors of the SCM_RIGHTS messages in a
// received control buffer. It returns every descriptor it found even with an
// error (a malformed header, another kind of message), so the caller closes
// them all.
func parseRights(b []byte) ([]int, error) {
	var out []int
	var bad error
	hdrLen := unix.CmsgLen(0)
	for len(b) > 0 {
		if len(b) < unix.SizeofCmsghdr {
			return out, errors.New("malformed control message (a short header)")
		}
		var h unix.Cmsghdr
		copy(unsafe.Slice((*byte)(unsafe.Pointer(&h)), unix.SizeofCmsghdr), b)
		mlen := int(h.Len)
		if mlen < hdrLen || mlen > len(b) {
			return out, errors.New("malformed control message (a bad length)")
		}
		data := b[hdrLen:mlen]
		if h.Level == unix.SOL_SOCKET && h.Type == unix.SCM_RIGHTS {
			for len(data) >= 4 {
				var fd int32
				copy(unsafe.Slice((*byte)(unsafe.Pointer(&fd)), 4), data)
				out = append(out, int(fd))
				data = data[4:]
			}
			if len(data) != 0 && bad == nil {
				bad = errors.New("malformed control message (a partial descriptor)")
			}
		} else if bad == nil {
			bad = fmt.Errorf("unexpected control message (level %d, type %d)", h.Level, h.Type)
		}
		next := unix.CmsgSpace(mlen - hdrLen)
		if next >= len(b) {
			break
		}
		b = b[next:]
	}
	return out, bad
}

// adopt runs make on a duplicate of net.Fd id's descriptor and, when it
// succeeds, retires the net.Fd (its descriptor is closed; the new handle has
// its own). On an error the duplicate is closed and the net.Fd stays as it
// was.
func adopt(fnName string, v Value, mk func(dup int) (Value, error)) (Value, error) {
	id, err := fdArg(fnName, v)
	if err != nil {
		return runtime.Null(), err
	}
	d, err := dupRegistered(fnName, id)
	if err != nil {
		return runtime.Null(), err
	}
	out, err := mk(d)
	if err != nil {
		return runtime.Null(), err
	}
	_ = releaseFd(id)
	return out, nil
}

// sockKind reports whether fd is a socket, its type, and whether it listens.
func sockKind(fd int) (isSock bool, typ int, listening bool) {
	typ, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil {
		return false, 0, false
	}
	acc, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ACCEPTCONN)
	return true, typ, err == nil && acc != 0
}

// fdToFileFn implements `net.fdToFile(fd, mode) -> fs.File`. mode is "read",
// "write" or "append", and the descriptor must be open for it ("append" also
// needs O_APPEND).
func fdToFileFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fnName = "net.fdToFile"
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (net.Fd, mode), got %d", fnName, len(args))
	}
	mode, err := takeStringArg(fnName, args, 1, "mode")
	if err != nil {
		return runtime.Null(), err
	}
	if mode != "read" && mode != "write" && mode != "append" {
		return runtime.Null(), fmt.Errorf(`%s: unknown mode %q; known: "read", "write", "append"`, fnName, mode)
	}
	return adopt(fnName, args[0], func(d int) (Value, error) {
		fl, ferr := unix.FcntlInt(uintptr(d), unix.F_GETFL, 0)
		if ferr != nil {
			_ = unix.Close(d)
			return runtime.Null(), fmt.Errorf("%s: %v", fnName, ferr)
		}
		acc := fl & unix.O_ACCMODE
		var ok bool
		switch mode {
		case "read":
			ok = acc == unix.O_RDONLY || acc == unix.O_RDWR
		case "write":
			ok = acc == unix.O_WRONLY || acc == unix.O_RDWR
		case "append":
			ok = (acc == unix.O_WRONLY || acc == unix.O_RDWR) && fl&unix.O_APPEND != 0
		}
		if !ok {
			_ = unix.Close(d)
			return runtime.Null(), fmt.Errorf("%s: the descriptor is not open for %q", fnName, mode)
		}
		f := os.NewFile(uintptr(d), "net.Fd")
		v, aerr := fslib.AdoptFile(fnName, f, mode, "net.Fd")
		if aerr != nil {
			_ = f.Close()
			return runtime.Null(), aerr
		}
		return v, nil
	})
}

// fdToConnFn implements `net.fdToConn(fd) -> net.Conn`: a connected stream
// socket (TCP or unix).
func fdToConnFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fnName = "net.fdToConn"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (net.Fd), got %d", fnName, len(args))
	}
	return adopt(fnName, args[0], func(d int) (Value, error) {
		if err := wantSocket(fnName, d, false); err != nil {
			_ = unix.Close(d)
			return runtime.Null(), err
		}
		f := os.NewFile(uintptr(d), "net.Fd")
		c, err := stdnet.FileConn(f)
		_ = f.Close() // FileConn holds a duplicate
		if err != nil {
			return runtime.Null(), fmt.Errorf("%s: %v", fnName, err)
		}
		return registerConn(fnName, c, "")
	})
}

// fdToListenerFn implements `net.fdToListener(fd) -> net.Listener`: a
// listening stream socket (TCP or unix). net.close on it does not remove a
// socket file: the process that bound it owns the file.
func fdToListenerFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fnName = "net.fdToListener"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (net.Fd), got %d", fnName, len(args))
	}
	return adopt(fnName, args[0], func(d int) (Value, error) {
		if err := wantSocket(fnName, d, true); err != nil {
			_ = unix.Close(d)
			return runtime.Null(), err
		}
		f := os.NewFile(uintptr(d), "net.Fd")
		l, err := stdnet.FileListener(f)
		_ = f.Close() // FileListener holds a duplicate
		if err != nil {
			return runtime.Null(), fmt.Errorf("%s: %v", fnName, err)
		}
		return registerListener(fnName, l)
	})
}

// wantSocket checks that fd is a stream socket that listens (listening) or
// does not.
func wantSocket(fnName string, fd int, listening bool) error {
	isSock, typ, lis := sockKind(fd)
	switch {
	case !isSock:
		return fmt.Errorf("%s: the descriptor is not a socket", fnName)
	case typ != unix.SOCK_STREAM:
		return fmt.Errorf("%s: the descriptor is not a stream socket", fnName)
	case listening && !lis:
		return fmt.Errorf("%s: the socket does not listen; adopt it with net.fdToConn", fnName)
	case !listening && lis:
		return fmt.Errorf("%s: the socket listens; adopt it with net.fdToListener", fnName)
	}
	return nil
}

// inheritedFdFn implements `net.inheritedFd(n) -> net.Fd` for socket
// activation: descriptor 3 + n, passed by a service manager that set
// LISTEN_PID to this process and LISTEN_FDS to more than n. The descriptor
// becomes close-on-exec and is adopted itself (no duplicate), so each n is
// adopted at most once.
func inheritedFdFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fnName = "net.inheritedFd"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (n), got %d", fnName, len(args))
	}
	n, err := takeIntArg(fnName, args, 0, "n")
	if err != nil {
		return runtime.Null(), err
	}
	pidS, fdsS := os.Getenv("LISTEN_PID"), os.Getenv("LISTEN_FDS")
	if pidS == "" || fdsS == "" {
		return runtime.Null(), fmt.Errorf("%s: LISTEN_PID and LISTEN_FDS are not set; the process was not started by socket activation", fnName)
	}
	pid, perr := strconv.Atoi(pidS)
	count, cerr := strconv.Atoi(fdsS)
	if perr != nil || cerr != nil || count < 0 {
		return runtime.Null(), fmt.Errorf("%s: LISTEN_PID %q / LISTEN_FDS %q are not numbers", fnName, pidS, fdsS)
	}
	if pid != os.Getpid() {
		return runtime.Null(), fmt.Errorf("%s: LISTEN_PID %d is not this process (%d); the descriptors were meant for another", fnName, pid, os.Getpid())
	}
	if n >= int64(count) {
		return runtime.Null(), fmt.Errorf("%s: n %d is out of range: LISTEN_FDS passes %d", fnName, n, count)
	}
	fd := 3 + int(n)
	fdsMu.Lock()
	defer fdsMu.Unlock()
	if inherited[fd] {
		return runtime.Null(), fmt.Errorf("%s: descriptor %d (n %d) was adopted already", fnName, fd, n)
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil {
		return runtime.Null(), fmt.Errorf("%s: descriptor %d (n %d) is not open: %v", fnName, fd, n, err)
	}
	if len(fds) >= maxNetHandles {
		return runtime.Null(), limits.Capf("%s: too many open descriptors (limit %d); each net.Fd needs a matching net.close", fnName, maxNetHandles)
	}
	unix.CloseOnExec(fd)
	inherited[fd] = true
	nextFdID++
	fds[nextFdID] = fd
	return makeFd(nextFdID), nil
}
