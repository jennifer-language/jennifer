// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package sqllib

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgproto3"

	"jennifer-lang.dev/jennifer/internal/limits"
)

func myPacket(seq byte, body string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(body)))
	b[3] = seq
	return append(b, body...)
}

const (
	myGreeting = "\x0a5.7.0\x00\x01\x00\x00\x00AAAAAAAA\x00\x09\x82\x21\x02\x00\x08\x00\x15" +
		"\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00BBBBBBBBBBBB\x00mysql_native_password\x00"
	myOK = "\x00\x00\x00\x02\x00\x00\x00"
)

// fakeMySQL serves the greeting, accepts any login, and answers every query
// with reply.
func fakeMySQL(t *testing.T, greeting string, reply []byte) string {
	return serve(t, func(c net.Conn) {
		read := func() []byte {
			var h [4]byte
			if _, err := io.ReadFull(c, h[:]); err != nil {
				return nil
			}
			b := make([]byte, int(h[0])|int(h[1])<<8|int(h[2])<<16)
			_, _ = io.ReadFull(c, b)
			return b
		}
		_, _ = c.Write(myPacket(0, greeting))
		if read() == nil {
			return
		}
		_, _ = c.Write(myPacket(2, myOK))
		for {
			q := read()
			switch {
			case q == nil:
				return
			case q[0] == 0x03 && strings.HasPrefix(string(q[1:]), "SELECT"):
				_, _ = c.Write(reply)
			default:
				_, _ = c.Write(myPacket(1, myOK))
			}
		}
	})
}

func serve(t *testing.T, handle func(net.Conn)) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				handle(c)
			}()
		}
	}()
	return ln.Addr().String()
}

// selectErr opens dsn and reads every row of a query.
func selectErr(t *testing.T, driver, dsn string) error {
	t.Helper()
	db, err := openDB("sql.open", driver, dsn, false, tlsMaterial{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	return selectOn(db)
}

func selectOn(db *sql.DB) error {
	rows, err := db.QueryContext(context.Background(), "SELECT 1")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
	}
	return rows.Err()
}

func wantMalformed(t *testing.T, what string, err error) {
	t.Helper()
	var bad *malformedReply
	if !errors.As(err, &bad) {
		t.Errorf("%s: err %v, want a malformedReply", what, err)
	}
}

func TestMySQLHostilePackets(t *testing.T) {
	saved := maxPacketBytes
	maxPacketBytes = 20 << 20
	defer func() { maxPacketBytes = saved }()
	dsn := func(addr string) string { return "u:p@tcp(" + addr + ")/d?maxAllowedPacket=1000000" }

	wantMalformed(t, "short error as greeting", selectErr(t, "mysql", dsn(fakeMySQL(t, "\xff", nil))))
	huge := "\xfe" + string(binary.LittleEndian.AppendUint64(nil, 1<<40))
	wantMalformed(t, "column count", selectErr(t, "mysql", dsn(fakeMySQL(t, myGreeting, myPacket(1, huge)))))
	// 100000 columns, in a packet padded to be longer than that number.
	padded := "\xfd\xa0\x86\x01" + strings.Repeat("x", 200_000)
	wantMalformed(t, "padded column count", selectErr(t, "mysql", dsn(fakeMySQL(t, myGreeting, myPacket(1, padded)))))

	part := strings.Repeat("\x01", mysqlSplit)
	err := selectErr(t, "mysql", dsn(fakeMySQL(t, myGreeting, append(myPacket(1, part), myPacket(2, part)...))))
	var ce *limits.CapError
	if !errors.As(err, &ce) {
		t.Errorf("split packets: err %v, want a limits.CapError", err)
	}
}

// A driver panic is an error, frees the connection, and leaves the pool usable.
func TestDriverPanicIsAnError(t *testing.T) {
	// One column announced, then a column description that stops short.
	reply := append(myPacket(1, "\x01"), myPacket(2, "\x03def\x00\x00\x00\x01a")...)
	addr := fakeMySQL(t, myGreeting, reply)
	db, err := openDB("sql.open", "mysql", "u:p@tcp("+addr+")/d?maxAllowedPacket=1000000", false, tlsMaterial{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for range 3 {
		wantMalformed(t, "column description", selectOn(db))
	}
	if err := db.Ping(); err != nil {
		t.Errorf("ping after the panics: %v", err)
	}
}

// fakePostgres accepts any login and answers every message with reply.
func fakePostgres(t *testing.T, reply func(*pgproto3.Backend)) string {
	return serve(t, func(c net.Conn) {
		b := pgproto3.NewBackend(c, c)
		if _, err := b.ReceiveStartupMessage(); err != nil {
			return
		}
		b.Send(&pgproto3.AuthenticationOk{})
		b.Send(&pgproto3.ParameterStatus{Name: "standard_conforming_strings", Value: "on"})
		b.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
		b.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		if b.Flush() != nil {
			return
		}
		for {
			if _, err := b.Receive(); err != nil {
				return
			}
			reply(b)
			if b.Flush() != nil {
				return
			}
		}
	})
}

func TestPostgresHostileReplies(t *testing.T) {
	dsn := func(addr string) string {
		return "postgres://u:p@" + addr + "/d?sslmode=disable&default_query_exec_mode=simple_protocol"
	}
	addr := fakePostgres(t, func(b *pgproto3.Backend) {
		b.Send(&pgproto3.RowDescription{})
		b.Send(&pgproto3.DataRow{Values: [][]byte{[]byte("1")}})
		b.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
		b.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	})
	wantMalformed(t, "more values than columns", selectErr(t, "postgres", dsn(addr)))

	cfg, err := postgresConnConfig("postgres://u:p@127.0.0.1/d?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	f := cfg.BuildFrontend(strings.NewReader("D\x3f\x00\x00\x00"), io.Discard)
	var big *pgproto3.ExceededMaxBodyLenErr
	if _, err := f.Receive(); !errors.As(err, &big) {
		t.Errorf("1 GiB message: err %v, want ExceededMaxBodyLenErr", err)
	}
	var ce *limits.CapError
	if err := dbFailure(ctx(), "sql.query", "read", big, 0); !errors.As(err, &ce) {
		t.Errorf("dbFailure: %v, want a limits.CapError", err)
	}
}
