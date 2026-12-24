// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package unixsock holds the Unix domain socket rules that the `net` and
// `httpd` libraries share, so `unix:` addresses mean the same in both: the
// address prefixes, the checks on a socket path, and the listen procedure
// (mode 0660 whatever the umask, a stale socket file cleared only once a
// probe is refused, the file removed on close).
//
// A path starting with `@` names a socket in the Linux abstract namespace:
// no file, so no mode, no stale check and nothing to remove.
package unixsock

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Prefix selects a stream socket, GramPrefix a datagram socket.
const (
	Prefix     = "unix:"
	GramPrefix = "unixgram:"
)

// MaxPathLen is the longest socket path the platform's sockaddr_un holds:
// sun_path less its terminating NUL (108 bytes on Linux and Windows, 104 on
// the BSDs and macOS). An abstract name counts its leading `@`.
func MaxPathLen() int {
	switch runtime.GOOS {
	case "linux", "android", "windows":
		return 107
	}
	return 103
}

// Abstract reports whether path names a socket in the abstract namespace.
func Abstract(path string) bool { return strings.HasPrefix(path, "@") }

// Check validates the path of a `unix:` or `unixgram:` address. A relative
// path is allowed and resolves against the working directory, like every
// other path.
func Check(path string) error {
	switch {
	case path == "":
		return errors.New("the socket path is empty")
	case strings.IndexByte(path, 0) >= 0:
		return errors.New("the socket path contains a NUL byte")
	case path == "@":
		return errors.New("the abstract socket name after @ is empty")
	case Abstract(path) && runtime.GOOS != "linux" && runtime.GOOS != "android":
		return fmt.Errorf("abstract socket names (@name) are Linux only, not %s", runtime.GOOS)
	case len(path) > MaxPathLen():
		return fmt.Errorf("the socket path is %d bytes, at most %d fit in a socket address", len(path), MaxPathLen())
	}
	return nil
}

// inUse is the error of a listen on a path a live socket holds, worded as the
// kernel's EADDRINUSE.
func inUse(network, path string) error {
	return &net.OpError{Op: "listen", Net: network, Addr: &net.UnixAddr{Name: path, Net: network},
		Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}
}

// IsStale reports whether path is a leftover socket file with nothing behind
// it: the path is a socket and a probe connect is refused (ECONNREFUSED). A
// path that is not a socket, one that accepts, or one whose probe fails for
// any other reason (no permission, a full backlog) is not provably stale and
// is left alone, so a second instance never deletes a live server's socket.
func IsStale(network, path string) bool {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return false
	}
	c, err := net.DialTimeout(network, path, 100*time.Millisecond)
	if err == nil {
		_ = c.Close()
		return false
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

// published removes a socket file on close, once, and only while the path
// still names the socket this process bound (a file put there since stays).
type published struct {
	path string
	fi   os.FileInfo
	once sync.Once
}

func publish(path string) *published {
	p := &published{path: path}
	p.fi, _ = os.Lstat(path)
	return p
}

func (p *published) remove() {
	p.once.Do(func() {
		if p.fi == nil {
			return
		}
		if fi, err := os.Lstat(p.path); err == nil && os.SameFile(fi, p.fi) {
			_ = os.Remove(p.path)
		}
	})
}

// listener is a stream socket published at path: Addr reports path and
// Close removes the file.
type listener struct {
	*net.UnixListener
	pub *published
}

func (l *listener) Addr() net.Addr { return &net.UnixAddr{Name: l.pub.path, Net: "unix"} }

func (l *listener) Close() error {
	err := l.UnixListener.Close()
	l.pub.remove()
	return err
}

// packetConn is a datagram socket published at path: LocalAddr reports path
// and Close removes the file.
type packetConn struct {
	*net.UnixConn
	pub *published
}

func (c *packetConn) LocalAddr() net.Addr { return &net.UnixAddr{Name: c.pub.path, Net: "unixgram"} }

func (c *packetConn) Close() error {
	err := c.UnixConn.Close()
	c.pub.remove()
	return err
}

// Listen opens a stream socket listening at path (checked with Check first).
func Listen(path string) (net.Listener, error) {
	if Abstract(path) {
		return net.Listen("unix", path)
	}
	c, err := bindFile("unix", path)
	if err != nil {
		return nil, err
	}
	ul := c.(*net.UnixListener)
	ul.SetUnlinkOnClose(false) // listener.Close removes the published path
	return &listener{UnixListener: ul, pub: publish(path)}, nil
}

// ListenPacket opens a datagram socket bound at path (checked with Check
// first).
func ListenPacket(path string) (net.PacketConn, error) {
	addr := &net.UnixAddr{Name: path, Net: "unixgram"}
	if Abstract(path) {
		return net.ListenUnixgram("unixgram", addr)
	}
	c, err := bindFile("unixgram", path)
	if err != nil {
		return nil, err
	}
	return &packetConn{UnixConn: c.(*net.UnixConn), pub: publish(path)}, nil
}

// bindFile binds a socket file at path with mode 0660 and returns the
// *net.UnixListener ("unix") or *net.UnixConn ("unixgram"). A socket file
// already at path is cleared only when IsStale; anything else there is
// EADDRINUSE.
//
// The socket file is never connectable under the looser 0777 &^ umask the
// kernel creates it with. On Linux the socket's mode is set before bind
// (bindModed). Elsewhere a stream socket is bound inside a fresh 0700
// directory beside path (unreachable to anyone else), tightened to 0660 there,
// then hard-linked into place; a link never replaces an existing file. When
// neither route is available (a datagram socket off Linux, a private path too
// long for a socket address, a filesystem that cannot link a socket) it binds
// at path directly and tightens after, leaving a short window.
func bindFile(network, path string) (any, error) {
	// Two instances starting on one stale socket would both find it stale: the
	// second would remove the file the first has just bound (or the first's
	// file while it is bound but not listening yet, which also refuses a
	// probe), and the first would listen on a name nobody can reach.
	defer lockDir(filepath.Dir(path))()
	if _, err := os.Lstat(path); err == nil {
		if !IsStale(network, path) {
			return nil, inUse(network, path)
		}
		_ = os.Remove(path)
	}
	if c, err := bindModed(network, path); c != nil || err != nil {
		if err == nil {
			_ = os.Chmod(path, 0o660) // the umask may have taken bits off
		}
		return c, err
	}
	if network == "unix" {
		// Not for a datagram socket: the kernel keeps the private name as
		// the socket's address, which a receiver would answer to.
		if c, err := bindPrivate(network, path); c != nil || err != nil {
			return c, err
		}
	}
	c, err := bind(network, path)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o660)
	return c, nil
}

// bind binds a socket at path without any of bindFile's steps.
func bind(network, path string) (any, error) {
	if network == "unix" {
		return net.ListenUnix(network, &net.UnixAddr{Name: path, Net: network})
	}
	return net.ListenUnixgram(network, &net.UnixAddr{Name: path, Net: network})
}

// closeBound closes what bind returned.
func closeBound(c any) {
	if l, ok := c.(*net.UnixListener); ok {
		_ = l.Close()
		return
	}
	_ = c.(*net.UnixConn).Close()
}

// bindPrivate is bindFile's private-directory route; (nil, nil) when it is
// not available.
func bindPrivate(network, path string) (any, error) {
	dir, err := os.MkdirTemp(filepath.Dir(path), ".sock")
	if err != nil {
		return nil, nil
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "s")
	if len(tmp) > MaxPathLen() {
		return nil, nil
	}
	c, err := bind(network, tmp)
	if err != nil {
		return nil, nil
	}
	if l, ok := c.(*net.UnixListener); ok {
		l.SetUnlinkOnClose(false) // the private name goes with its directory
	}
	if err := os.Chmod(tmp, 0o660); err != nil {
		closeBound(c)
		return nil, nil
	}
	if err := os.Link(tmp, path); err != nil {
		closeBound(c)
		if errors.Is(err, os.ErrExist) {
			return nil, inUse(network, path)
		}
		return nil, nil
	}
	return c, nil
}
