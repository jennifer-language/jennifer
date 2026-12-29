// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package sqllib

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// bytesConn is a net.Conn that only reads.
type bytesConn struct {
	net.Conn
	r io.Reader
}

func (c bytesConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// A row whose first column takes several packets is not a forged one: the
// column's length is bounded by the joined message.
func TestWireLongFirstColumn(t *testing.T) {
	saved := maxPacketBytes
	maxPacketBytes = 40 << 20
	defer func() { maxPacketBytes = saved }()
	for _, c := range []struct {
		n   uint64
		bad bool
	}{{mysqlSplit - 9, false}, {mysqlSplit, false}, {mysqlSplit + 1, false}, {20_000_000, false}, {1 << 40, true}} {
		row := binary.LittleEndian.AppendUint64([]byte{0xfe}, c.n)
		if !c.bad {
			row = append(row, make([]byte, c.n)...)
		} else {
			row = append(row, make([]byte, mysqlSplit)...)
		}
		var stream []byte
		for seq := byte(1); ; seq++ {
			n := min(len(row), mysqlSplit)
			stream = append(stream, myPacket(seq, string(row[:n]))...)
			if row = row[n:]; n < mysqlSplit {
				break
			}
		}
		src := bytes.NewReader(stream)
		w := &wireConn{Conn: bytesConn{r: src}, r: bufio.NewReader(src), command: true}
		got, err := io.Copy(io.Discard, w)
		if c.bad {
			wantMalformed(t, "forged length", err)
		} else if err != nil || got != int64(len(stream)) {
			t.Errorf("first column of %d bytes: read %d of %d, %v", c.n, got, len(stream), err)
		}
	}
}

// sql.close takes the connection's cursors, statements and transactions with
// it, and leaves another connection's alone.
func TestCloseReleasesOwnedHandles(t *testing.T) {
	conn := mockConnValue(t)
	mu.Lock()
	first := conns[conn.Fields()[0].Value.Int()]
	nid++
	otherID := nid
	conns[otherID] = &connState{db: first.db}
	mu.Unlock()
	open := func(c Value) (hs [3]Value) {
		t.Helper()
		var errs [3]error
		hs[0], errs[0] = queryFn(ctx(), []Value{c, sv("SELECT 1")})
		hs[1], errs[1] = prepareFn(ctx(), []Value{c, sv("SELECT 1")})
		hs[2], errs[2] = beginFn(ctx(), []Value{c})
		if err := errors.Join(errs[:]...); err != nil {
			t.Fatal(err)
		}
		return hs
	}
	mine := open(conn)
	late, err := first.db.Query("SELECT 1")
	if err != nil {
		t.Fatal(err)
	}
	open(handle("Connection", otherID))
	if _, err := closeFn(ctx(), []Value{conn}); err != nil {
		t.Fatal(err)
	}
	if len(conns) != 1 || len(rows) != 1 || len(stmts) != 1 || len(txs) != 1 {
		t.Errorf("left: %d connections, %d cursors, %d statements, %d transactions, want 1 of each", len(conns), len(rows), len(stmts), len(txs))
	}
	for name, err := range map[string]error{
		"next":      errOnly(nextFn(ctx(), []Value{mine[0]})),
		"queryStmt": errOnly(queryStmtFn(ctx(), []Value{mine[1]})),
		"commit":    errOnly(commitFn(ctx(), []Value{mine[2]})),
	} {
		if closedKind(err) != "closed" {
			t.Errorf("%s after close: %v, want kind closed", name, err)
		}
	}
	if err := errOnly(rollbackFn(ctx(), []Value{mine[2]})); err != nil {
		t.Errorf("rollback after close: %v", err)
	}
	// A call that sql.close overtook registers nothing.
	if _, err := registerRows(late, nil, nil, first); closedKind(err) != "closed" || len(rows) != 1 {
		t.Errorf("late cursor: %v, %d cursors", err, len(rows))
	}
	ResetForTest()
}

func errOnly(_ Value, err error) error { return err }

// When the deadline passes first, the statement timed out, whatever it
// returned: the connection is broken by then.
func TestBoundedDeadlineWins(t *testing.T) {
	aborted := make(chan struct{})
	err := bounded(time.Millisecond, func() { close(aborted) }, func() error { <-aborted; return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want DeadlineExceeded", err)
	}
	if err := bounded(time.Hour, func() { t.Error("aborted") }, func() error { return nil }); err != nil {
		t.Error(err)
	}
}
