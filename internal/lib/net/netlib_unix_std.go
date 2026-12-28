// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// Unix domain sockets (M30.15): the `unix:` (stream) and `unixgram:`
// (datagram) addresses on the existing handles, and the net.Fd registry that
// descriptor passing uses. The address rules and the listen procedure are
// internal/unixsock's, shared with httpd. The calls that need the platform's
// socket API (descriptor passing, peer credentials, an unbound datagram
// socket) are in the netlib_fd_*.go and netlib_peercred_*.go files.

package netlib

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	stdnet "net"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/unixsock"
)

// ChildConn makes the connection of a child process whose stdin and stdout are
// a socket (os.SpawnOptions.stdio "conn"): conn is the program's end, an open
// net.Conn, and child the end to start the process with. The caller closes child
// once the process has its copy, and calls drop when it did not start.
func ChildConn(fnName string) (conn Value, child *os.File, drop func(), err error) {
	own, child, err := socketPair()
	if err != nil {
		return runtime.Null(), nil, nil, fmt.Errorf("%s: %v", fnName, err)
	}
	c, err := stdnet.FileConn(own) // a duplicate
	_ = own.Close()
	if err != nil {
		_ = child.Close()
		return runtime.Null(), nil, nil, fmt.Errorf("%s: %v", fnName, err)
	}
	conn, err = registerConn(fnName, c, "")
	if err != nil {
		_ = child.Close()
		return runtime.Null(), nil, nil, err
	}
	id, err := extractID(fnName, "Conn", conn)
	if err != nil {
		_ = child.Close()
		return runtime.Null(), nil, nil, err
	}
	connsMu.Lock()
	conns[id].r = bufio.NewReader(childOutput{c})
	connsMu.Unlock()
	drop = func() {
		_ = child.Close()
		_ = closeConn(runtime.BuiltinCtx{}, id)
	}
	return conn, child, drop, nil
}

// childOutput reads what a child writes. Linux reports a reset, after the last
// byte, when the child ended with input it had not read; its output is complete
// all the same, so that is the end of the stream here, as on other systems and
// as for os.run. A write to such a child still fails.
type childOutput struct{ c stdnet.Conn }

func (o childOutput) Read(p []byte) (int, error) {
	n, err := o.c.Read(p)
	if n == 0 && errors.Is(err, syscall.ECONNRESET) {
		err = io.EOF
	}
	return n, err
}

// maxFdsPerMsg is the kernel's SCM_MAX_FD: the most descriptors one message
// carries.
const maxFdsPerMsg = 253

// splitUnix splits a unix: or unixgram: address into its network and path;
// network is "" for any other address.
func splitUnix(addr string) (network, path string) {
	if p, ok := strings.CutPrefix(addr, unixsock.Prefix); ok {
		return "unix", p
	}
	if p, ok := strings.CutPrefix(addr, unixsock.GramPrefix); ok {
		return "unixgram", p
	}
	return "", ""
}

// checkUnixPath is the boundary check of a socket path: a runtime error naming
// the address as written.
func checkUnixPath(fnName, addr, path string) error {
	if err := unixsock.Check(path); err != nil {
		return fmt.Errorf("%s: %s: %v", fnName, addr, err)
	}
	return nil
}

// addrString is a socket address as net.address and Datagram.peer show it:
// a unix socket's path (an unnamed one, which Go shows as "@", is ""), any
// other address as Go formats it. A peer may be bound to a path of any bytes; one
// that is not valid UTF-8 has them escaped (\xNN), so it stays readable in a log
// and names no other socket, and the peer cannot make the receiver's call fail.
func addrString(a stdnet.Addr) string {
	if a == nil {
		return ""
	}
	if ua, ok := a.(*stdnet.UnixAddr); ok {
		if ua == nil || ua.Name == "@" {
			return ""
		}
		return escapeInvalid(ua.Name)
	}
	return a.String()
}

// escapeInvalid replaces each byte of s that is not part of valid UTF-8 by \xNN.
func escapeInvalid(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			fmt.Fprintf(&b, "\\x%02x", s[i])
		} else {
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// dialUnix is dial for a unix: address: a stream connection within
// o.timeout. TLS needs a host name and is refused.
func dialUnix(ctx runtime.BuiltinCtx, fnName, addr, network, path string, o dialOptions) (Value, error) {
	if network != "unix" {
		return runtime.Null(), fmt.Errorf("%s: %s: a unixgram: address is a datagram socket; open one with net.listenUDP", fnName, addr)
	}
	if o.tls && o.serverName == "" {
		return runtime.Null(), fmt.Errorf("%s: %s: a unix: socket has no host name to verify; name the server in net.ConnectOptions.serverName", fnName, addr)
	}
	if err := checkUnixPath(fnName, addr, path); err != nil {
		return runtime.Null(), err
	}
	start := time.Now()
	dialer := &stdnet.Dialer{Timeout: o.timeout}
	c, err := dialer.Dial("unix", path)
	if err != nil {
		return runtime.Null(), failure(ctx, fnName+": "+addr, "connect", err)
	}
	conn, err := registerConn(fnName, c, path)
	if err != nil || !o.tls {
		return conn, err
	}
	id, err := extractID(fnName, "Conn", conn)
	if err != nil {
		return runtime.Null(), err
	}
	if o.timeout > 0 { // one deadline for the connect and the handshake
		o.timeout = max(o.timeout-time.Since(start), time.Millisecond)
	}
	if _, err := upgradeTLS(ctx, fnName, id, o); err != nil {
		_ = closeConn(ctx, id)
		return runtime.Null(), err
	}
	return conn, nil
}

// listenUnix is net.listen for a unix: address (unixsock.Listen: mode 0660,
// a stale socket file cleared, the file removed by net.close).
func listenUnix(ctx runtime.BuiltinCtx, addr, network, path string) (Value, error) {
	if network != "unix" {
		return runtime.Null(), fmt.Errorf("net.listen: %s: a unixgram: address is a datagram socket; open one with net.listenUDP", addr)
	}
	if err := checkUnixPath("net.listen", addr, path); err != nil {
		return runtime.Null(), err
	}
	l, err := unixsock.Listen(path)
	if err != nil {
		return runtime.Null(), listenFailure(ctx, fmt.Sprintf("net.listen: %s: %v", addr, err), err)
	}
	return registerListener("net.listen", l)
}

// listenUnixgram is net.listenUDP for a unixgram: address: bound at the path
// (as listenUnix binds), or unbound for "unixgram:" alone, a socket that only
// sends.
func listenUnixgram(ctx runtime.BuiltinCtx, addr, network, path string) (Value, error) {
	if network != "unixgram" {
		return runtime.Null(), fmt.Errorf("net.listenUDP: %s: a unix: address is a stream socket; open one with net.listen, or use unixgram: for datagrams", addr)
	}
	var c stdnet.PacketConn
	var err error
	if path == "" {
		c, err = unboundGram()
	} else {
		if cerr := checkUnixPath("net.listenUDP", addr, path); cerr != nil {
			return runtime.Null(), cerr
		}
		c, err = unixsock.ListenPacket(path)
	}
	if err != nil {
		return runtime.Null(), listenFailure(ctx, fmt.Sprintf("net.listenUDP: %s: %v", addr, err), err)
	}
	udpsMu.Lock()
	if len(udps) >= maxNetHandles {
		udpsMu.Unlock()
		_ = c.Close()
		return runtime.Null(), limits.Capf("net.listenUDP: too many open UDP sockets (limit %d); each needs a matching net.close", maxNetHandles)
	}
	nextUDPID++
	id := nextUDPID
	udps[id] = &udpState{c: c, unix: true}
	udpsMu.Unlock()
	return makeUDPSocket(id), nil
}

// sendToUnix is net.sendTo on a unixgram: socket, or with a unix peer: the
// socket and the peer must both be unixgram.
func sendToUnix(ctx runtime.BuiltinCtx, s *udpState, peer, network, path string, data []byte) (Value, error) {
	switch {
	case !s.unix:
		return runtime.Null(), fmt.Errorf("net.sendTo: %s: a UDP socket sends to host:port; open a unixgram: socket with net.listenUDP(\"unixgram:\")", peer)
	case network != "unixgram":
		return runtime.Null(), fmt.Errorf("net.sendTo: %s: a unixgram: socket sends to a unixgram: address", peer)
	}
	if err := checkUnixPath("net.sendTo", peer, path); err != nil {
		return runtime.Null(), err
	}
	if _, err := s.c.WriteTo(data, &stdnet.UnixAddr{Name: path, Net: "unixgram"}); err != nil {
		return runtime.Null(), failure(ctx, "net.sendTo: "+peer, "write", err)
	}
	return runtime.Null(), nil
}

// unixMsgReader is the receive call of a unixgram socket (a *net.UnixConn, or
// unixsock's wrapper of one), which reports the kernel's MSG_TRUNC.
type unixMsgReader interface {
	ReadMsgUnix(b, oob []byte) (n, oobn, flags int, addr *stdnet.UnixAddr, err error)
}

// recvFromUnix is net.recvFrom on a unixgram: socket. A unix datagram may be
// longer than a UDP one; the kernel's MSG_TRUNC says whether it was cut. The
// peer is "unixgram:<path>", which sendTo takes back, or "" for an unbound
// sender.
func recvFromUnix(ctx runtime.BuiltinCtx, s *udpState, w *cancelWatch, buf []byte, n int64) (Value, error) {
	mr, ok := s.c.(unixMsgReader)
	if !ok {
		w.stop()
		return runtime.Null(), errors.New("net.recvFrom: not a unixgram socket")
	}
	read, _, flags, from, rerr := mr.ReadMsgUnix(buf, nil)
	if w.stop() {
		s.mu.Lock()
		_ = s.c.SetReadDeadline(s.deadline)
		s.mu.Unlock()
		if rerr != nil { // a datagram that arrived is handed on, not dropped
			return runtime.Null(), runtime.ErrTaskCancelled()
		}
	}
	if rerr != nil {
		return runtime.Null(), failure(ctx, "net.recvFrom", "read", rerr)
	}
	truncated := flags&msgTrunc != 0 || int64(read) > n
	if int64(read) > n {
		read = int(n)
	}
	peer := ""
	if from != nil {
		if name := addrString(from); name != "" {
			peer = unixsock.GramPrefix + name
		}
	}
	return makeDatagram(append([]byte(nil), buf[:read]...), peer, truncated), nil
}

// -------- net.Fd registry --------

// A net.Fd holds one open descriptor, owned by the registry: closed by
// net.close, by an adoption (fdToFile / fdToConn / fdToListener, which work
// on a duplicate and close the original only on success) and by ResetForTest.
// Every use duplicates the descriptor while fdsMu is held, and a close removes
// it from the map under fdsMu before closing it, so no use sees a descriptor
// number after its close (when the kernel may have reused it).
var (
	fdsMu    sync.Mutex
	fds      = map[int64]int{}
	nextFdID int64

	// inherited records the socket-activation descriptors net.inheritedFd
	// adopted, so the same number is never registered twice.
	inherited = map[int]bool{}
)

func resetFds() {
	fdsMu.Lock()
	for _, fd := range fds {
		_ = closeDesc(fd)
	}
	fds = map[int64]int{}
	nextFdID = 0
	inherited = map[int]bool{}
	fdsMu.Unlock()
}

// registerFds hands the descriptors raw to the registry as net.Fd values. When
// they do not all fit under the handle cap, every one is closed and the error
// is kind "limit": a received descriptor is never left open unregistered.
func registerFds(fnName string, raw []int) ([]Value, error) {
	fdsMu.Lock()
	defer fdsMu.Unlock()
	if len(fds)+len(raw) > maxNetHandles {
		for _, fd := range raw {
			_ = closeDesc(fd)
		}
		return nil, limits.Capf("%s: too many open descriptors (limit %d); each net.Fd needs a matching net.close", fnName, maxNetHandles)
	}
	out := make([]Value, len(raw))
	for i, fd := range raw {
		nextFdID++
		fds[nextFdID] = fd
		out[i] = makeFd(nextFdID)
	}
	return out, nil
}

// closeRaw closes descriptors a call received or duplicated and does not hand
// on.
func closeRaw(raw []int) {
	for _, fd := range raw {
		_ = closeDesc(fd)
	}
}

// dupRegistered returns a close-on-exec duplicate of the descriptor net.Fd id
// holds, which the caller owns.
func dupRegistered(fnName string, id int64) (int, error) {
	fdsMu.Lock()
	defer fdsMu.Unlock()
	fd, ok := fds[id]
	if !ok {
		return -1, notOpen(fmt.Sprintf("%s: net.Fd id %d is not open (already closed or adopted, or never opened)", fnName, id))
	}
	d, err := dupCloexec(fd)
	if err != nil {
		return -1, fmt.Errorf("%s: %v", fnName, err)
	}
	return d, nil
}

// releaseFd closes the descriptor net.Fd id holds and retires the handle; a
// second release does nothing.
func releaseFd(id int64) error {
	fdsMu.Lock()
	fd, ok := fds[id]
	delete(fds, id)
	fdsMu.Unlock()
	if !ok {
		return nil
	}
	return closeDesc(fd)
}

// fdArg reads a net.Fd argument and returns its id.
func fdArg(fnName string, v Value) (int64, error) {
	return extractID(fnName, "Fd", v)
}

// closeFd is net.close on a net.Fd: close the descriptor and retire the
// handle. A second close does nothing, as for the other handles.
func closeFd(v Value) error {
	id, err := fdArg("net.close", v)
	if err != nil {
		return err
	}
	if err := releaseFd(id); err != nil {
		return fmt.Errorf("net.close: %v", err)
	}
	return nil
}

// rawConnOf is the descriptor access of a socket handle: Go's sockets and
// os.File implement syscall.Conn. A TLS connection does not (its descriptor
// carries no TLS state), so it is refused.
func rawConnOf(fnName, what string, v any) (syscall.RawConn, error) {
	sc, ok := v.(syscall.Conn)
	if !ok {
		return nil, fmt.Errorf("%s: this %s has no descriptor of its own to pass (a TLS connection cannot be passed)", fnName, what)
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return nil, fmt.Errorf("%s: %v", fnName, err)
	}
	return rc, nil
}

// dupRaw duplicates the descriptor behind rc (close-on-exec).
func dupRaw(fnName string, rc syscall.RawConn) (int, error) {
	d, derr := -1, error(nil)
	if err := rc.Control(func(fd uintptr) { d, derr = dupCloexec(int(fd)) }); err != nil {
		if errors.Is(err, stdnet.ErrClosed) || errors.Is(err, os.ErrClosed) {
			return -1, notOpen(fmt.Sprintf("%s: the handle was closed", fnName))
		}
		return -1, fmt.Errorf("%s: %v", fnName, err)
	}
	if derr != nil {
		return -1, fmt.Errorf("%s: %v", fnName, derr)
	}
	return d, nil
}
