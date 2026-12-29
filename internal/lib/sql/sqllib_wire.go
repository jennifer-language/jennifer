// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// The MySQL driver allocates what the server's packets ask for: it joins split
// packets without a bound and makes a slice of whatever column count a result
// announces. Running out of memory is fatal, not an error, so wireConn checks
// both on the socket, before the driver reads them.
//
// It sees what travels in plaintext: the greeting, always (that part needs no
// login and no certificate, so anyone on the path could forge it), and the
// whole session where TLS is off. Once the driver starts TLS or compression
// the bytes pass through unchecked; the server has proven its certificate by
// then, unless the DSN waived that.

package sqllib

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"syscall"

	"github.com/go-sql-driver/mysql"

	"jennifer-lang.dev/jennifer/internal/limits"
)

const (
	mysqlSplit      = 1<<24 - 1 // a payload this long continues in the next packet
	mysqlMaxColumns = 1<<16 - 1 // the server's own limit is 4096
	mysqlPeek       = 13        // header, then a length-encoded integer or an error head

	capCompress = 0x20
	capSSL      = 0x800
)

// maxPacketBytes caps one packet, its split parts joined. A variable so a test
// can lower it.
var maxPacketBytes = limits.MaxAllocBytes

// wireKey is the context key under which guardConnector passes the place the
// dialled wireConn is stored.
type wireKey struct{}

// wireDial makes cfg dial through a wireConn.
func wireDial(cfg *mysql.Config) {
	dial := cfg.DialFunc
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	cfg.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		w := &wireConn{Conn: c, r: bufio.NewReader(c)}
		if slot, ok := ctx.Value(wireKey{}).(**wireConn); ok {
			*slot = w
		}
		return w, nil
	}
}

type wireConn struct {
	net.Conn
	r *bufio.Reader

	err      error // why a packet was refused
	pass     bool  // TLS or compression: no packets to see
	compress bool  // the login asked for compression, which starts after it
	command  bool  // past the login
	result   bool  // the next packet answers a query
	left     int   // unread bytes of the current packet
	joined   int   // length so far of a packet sent in parts, 0 outside one
}

func (w *wireConn) Write(p []byte) (int, error) {
	if !w.pass && len(p) >= 8 {
		switch {
		case p[3] == 0: // a command starts a new sequence
			w.command = true
			w.pass = w.compress
			w.result = p[4] == 0x03 || p[4] == 0x17 // COM_QUERY, COM_STMT_EXECUTE
		case !w.command && p[3] == 1: // the login, or the request for TLS before it
			caps := binary.LittleEndian.Uint32(p[4:])
			w.compress = caps&capCompress != 0
			w.pass = caps&capSSL != 0 && len(p) == 4+32
		}
	} else if !w.pass && len(p) >= 5 && p[3] == 0 {
		w.command, w.result, w.pass = true, false, w.compress
	}
	return w.Conn.Write(p)
}

func (w *wireConn) Read(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if w.pass {
		return w.r.Read(p)
	}
	if w.left == 0 {
		if err := w.nextPacket(); err != nil {
			return 0, err
		}
	}
	n, err := w.r.Read(p[:min(len(p), w.left)])
	w.left -= n
	return n, err
}

// nextPacket checks the packet at the front of the stream.
func (w *wireConn) nextPacket() error {
	head, err := w.r.Peek(4)
	if err != nil {
		return err
	}
	size := int(head[0]) | int(head[1])<<8 | int(head[2])<<16
	w.left = 4 + size
	first := w.joined == 0
	if w.joined += size; w.joined > maxPacketBytes {
		w.err = limits.Capf("the server sent a packet over the %d-byte limit", maxPacketBytes)
		return w.err
	}
	if size < mysqlSplit {
		w.joined = 0
	}
	if !first || size == 0 {
		return nil
	}
	head, err = w.r.Peek(min(4+size, mysqlPeek))
	if err != nil {
		return err
	}
	if what := w.refuse(head[4:], size); what != "" {
		w.err = &malformedReply{what}
	}
	return w.err
}

// refuse names what is wrong with a packet of size bytes starting with b.
func (w *wireConn) refuse(b []byte, size int) string {
	if b[0] == 0xff { // error: number, then an optional '#' and 5-byte state
		if size < 4 || b[3] == '#' && size < 9 {
			return "short error packet"
		}
		return ""
	}
	result := w.result
	w.result = false
	var n uint64
	switch {
	case !w.command:
		return ""
	case b[0] == 0xfd && size >= 4:
		n = uint64(b[1]) | uint64(b[2])<<8 | uint64(b[3])<<16
	case b[0] == 0xfe && size >= 9: // shorter is an end-of-rows packet
		n = binary.LittleEndian.Uint64(b[1:])
	default:
		return ""
	}
	// In a row or a column description this is the length of its first text;
	// longer than the packet (all its split parts, whose sum nextPacket caps),
	// it is a column count or nonsense.
	most := uint64(size)
	if size == mysqlSplit {
		most = uint64(maxPacketBytes)
	}
	if result && n > mysqlMaxColumns || n > most {
		return "impossible column count or text length"
	}
	return ""
}

// SyscallConn lets the driver probe an idle connection for a hang-up.
func (w *wireConn) SyscallConn() (syscall.RawConn, error) {
	if w.r.Buffered() > 0 {
		return nil, errors.New("unread data on an idle connection")
	}
	if c, ok := w.Conn.(syscall.Conn); ok {
		return c.SyscallConn()
	}
	return nil, errors.New("not a socket")
}
