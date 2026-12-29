// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// The server's connections, before net/http gets them: how many may be open,
// and the check of each request head for a body length stated in two ways.

package httpdlib

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
)

// defaultMaxConnections is the default of httpd.Options.maxConnections; a
// server whose slots, queue and streams need more gets their sum. An idle
// connection costs a descriptor and some 20 KB for up to idleTimeout.
const defaultMaxConnections = 10000

// connListener wraps a server's listener: Accept waits while max connections
// are open, and the connections it returns check their request heads. The
// server's ConnState hook gives a place back.
type connListener struct {
	net.Listener
	tls    *tls.Config   // set: the connections speak TLS
	places chan struct{} // nil: no limit
	closed chan struct{}
	once   sync.Once
}

func newConnListener(ln net.Listener, max int64, cfg *tls.Config) *connListener {
	l := &connListener{Listener: ln, tls: cfg, closed: make(chan struct{})}
	if max <= math.MaxInt32 { // more descriptors than any system has
		l.places = make(chan struct{}, max)
	}
	return l
}

func (l *connListener) Accept() (net.Conn, error) {
	if l.places != nil {
		select {
		case l.places <- struct{}{}:
		case <-l.closed:
			return nil, net.ErrClosed
		}
	}
	c, err := l.Listener.Accept()
	if err != nil {
		l.release()
		return nil, err
	}
	if l.tls != nil {
		return &tlsConn{Conn: tls.Server(c, l.tls)}, nil
	}
	switch c := c.(type) {
	case *net.TCPConn:
		return &tcpConn{TCPConn: c}, nil
	case *net.UnixConn:
		return &unixConn{UnixConn: c}, nil
	}
	return c, nil
}

func (l *connListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

func (l *connListener) release() {
	if l.places != nil {
		<-l.places
	}
}

// connState is the server's ConnState hook. An upgraded connection counts
// against maxStreams instead.
func (l *connListener) connState(_ net.Conn, s http.ConnState) {
	if s == http.StateClosed || s == http.StateHijacked {
		l.release()
	}
}

// One type per kind of connection, so that net/http still finds the methods it
// looks for: ReadFrom (sendfile), CloseWrite, ConnectionState (HTTP/2).
type (
	tcpConn struct {
		*net.TCPConn
		heads headScan
	}
	unixConn struct {
		*net.UnixConn
		heads headScan
	}
	tlsConn struct {
		*tls.Conn
		heads headScan
	}
)

func (c *tcpConn) Read(p []byte) (int, error)  { return c.heads.read(c.TCPConn, p) }
func (c *unixConn) Read(p []byte) (int, error) { return c.heads.read(c.UnixConn, p) }
func (c *tlsConn) Read(p []byte) (int, error)  { return c.heads.read(c.Conn, p) }

// plainConn is the connection under c, for the program to have (httpd.upgrade).
func plainConn(c net.Conn) net.Conn {
	switch c := c.(type) {
	case *tcpConn:
		return c.TCPConn
	case *unixConn:
		return c.UnixConn
	case *tlsConn:
		return c.Conn
	}
	return c
}

// errTwoLengths makes net/http answer 400 and close the connection.
var errTwoLengths = errors.New("the request states its body length in two ways")

// headScan follows the requests on one HTTP/1 connection and refuses a head
// whose body length depends on the reader: Transfer-Encoding with
// Content-Length, Transfer-Encoding in HTTP/1.0 (RFC 9112 6.1), or a
// Content-Length folded over two lines. A proxy in front that reads the other
// length would take part of the body for a request of its own. net/http accepts
// such a head and drops the evidence before the handler runs.
//
// It stops at the first chunked request, after which makeHandler closes the
// connection.
type headScan struct {
	off, bad bool
	body     int64  // bytes of the current request's body still to pass
	part     []byte // the start of a line that is not complete yet

	// The head being read.
	started      bool // it has its request line
	http10       bool
	chunked      bool  // Transfer-Encoding seen
	length       bool  // Content-Length seen
	lengthIsLast bool  // the last field line was Content-Length
	folded       bool  // a Content-Length goes on in the next line
	next         int64 // the Content-Length
}

// read reads from r, and ends with errTwoLengths before the blank line of a
// head it refuses.
func (s *headScan) read(r io.Reader, p []byte) (int, error) {
	if s.bad {
		return 0, errTwoLengths
	}
	n, err := r.Read(p)
	if s.off || n <= 0 {
		return n, err
	}
	if ok := s.feed(p[:n]); s.bad {
		return ok, errTwoLengths
	}
	return n, err
}

// feed scans b and returns how much of it may be passed on.
func (s *headScan) feed(b []byte) int {
	for at := 0; at < len(b) && !s.off; {
		if s.body > 0 {
			skip := min(s.body, int64(len(b)-at))
			s.body -= skip
			at += int(skip)
			continue
		}
		end := bytes.IndexByte(b[at:], '\n')
		if end < 0 {
			s.part = append(s.part, b[at:]...)
			break
		}
		line := b[at : at+end]
		if len(s.part) > 0 {
			s.part = append(s.part, line...)
			line = s.part
			s.part = s.part[:0]
		}
		at += end + 1
		if s.line(bytes.TrimSuffix(line, []byte("\r"))); s.bad {
			return at - 1
		}
	}
	return len(b)
}

// line takes one line of a head. Where net/http refuses the line itself, what
// it does here does not matter.
func (s *headScan) line(line []byte) {
	switch {
	case !s.started:
		if len(line) == 0 {
			return // tolerated before a request line
		}
		s.started = true
		s.http10 = bytes.HasSuffix(line, []byte(" HTTP/1.0"))
		s.off = bytes.HasSuffix(line, []byte(" HTTP/2.0"))
	case len(line) == 0:
		bad := s.folded || s.chunked && (s.length || s.http10)
		*s = headScan{off: s.chunked, bad: bad, body: s.next, part: s.part}
	case line[0] == ' ' || line[0] == '\t':
		s.folded = s.folded || s.lengthIsLast
	default:
		name, value, _ := bytes.Cut(line, []byte(":"))
		s.lengthIsLast = bytes.EqualFold(name, []byte("Content-Length"))
		if s.lengthIsLast {
			s.length = true
			n, _ := strconv.ParseUint(string(bytes.Trim(value, " \t")), 10, 63)
			s.next = int64(n)
		} else if bytes.EqualFold(name, []byte("Transfer-Encoding")) {
			s.chunked = true
		}
	}
}
