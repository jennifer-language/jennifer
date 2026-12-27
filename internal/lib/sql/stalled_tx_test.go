// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package sqllib

import (
	"io"
	"net"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgproto3"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// stallingMySQL answers every statement but one starting with stall, to which
// it says nothing while it keeps the connection open.
func stallingMySQL(t *testing.T, stall string) string {
	return serve(t, func(c net.Conn) {
		read := func() string {
			var h [4]byte
			if _, err := io.ReadFull(c, h[:]); err != nil {
				return ""
			}
			b := make([]byte, int(h[0])|int(h[1])<<8|int(h[2])<<16)
			_, _ = io.ReadFull(c, b)
			return string(b)
		}
		_, _ = c.Write(myPacket(0, myGreeting))
		if read() == "" {
			return
		}
		_, _ = c.Write(myPacket(2, myOK))
		for q := read(); q != ""; q = read() {
			if !strings.HasPrefix(q[1:], stall) {
				_, _ = c.Write(myPacket(1, myOK))
			}
		}
	})
}

// stallingPostgres is stallingMySQL for Postgres.
func stallingPostgres(t *testing.T, stall string) string {
	return serve(t, func(c net.Conn) {
		b := pgproto3.NewBackend(c, c)
		if _, err := b.ReceiveStartupMessage(); err != nil {
			return
		}
		b.Send(&pgproto3.AuthenticationOk{})
		b.Send(&pgproto3.ParameterStatus{Name: "standard_conforming_strings", Value: "on"})
		b.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
		b.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		status := byte('I')
		for b.Flush() == nil {
			m, err := b.Receive()
			if err != nil {
				return
			}
			q, ok := m.(*pgproto3.Query)
			if !ok || strings.HasPrefix(q.String, stall) {
				continue
			}
			switch strings.Fields(q.String + " ?")[0] {
			case "begin":
				status = 'T'
			case "commit", "rollback":
				status = 'I'
			}
			b.Send(&pgproto3.CommandComplete{CommandTag: []byte(strings.ToUpper(q.String))})
			b.Send(&pgproto3.ReadyForQuery{TxStatus: status})
		}
	})
}

// stalledConn registers a connection whose server stalls on a statement. Its
// query timeout is short once the connection stands.
func stalledConn(t *testing.T, driver, stall string) (Value, *connState) {
	t.Helper()
	var dsn string
	if driver == "mysql" {
		dsn = "u:p@tcp(" + stallingMySQL(t, stall) + ")/d?maxAllowedPacket=1000000"
	} else {
		dsn = "postgres://u:p@" + stallingPostgres(t, strings.ToLower(stall)) + "/d?sslmode=disable&default_query_exec_mode=simple_protocol"
	}
	db, err := openDB("sql.open", driver, dsn, false, tlsMaterial{})
	if err != nil {
		t.Fatal(err)
	}
	c := &connState{db: db}
	mu.Lock()
	nid++
	id := nid
	conns[id] = c
	mu.Unlock()
	return handle("Connection", id), c
}

func kindOf(err error) string {
	kind, _, _, _, _ := runtime.ClassifyError(err)
	return kind
}

// within fails the test when run takes longer than the (scaled) bound.
func within(t *testing.T, what string, run func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); run() }()
	select {
	case <-done:
	case <-time.After(testslow.Scale(10 * time.Second)):
		t.Fatalf("%s hangs on a server that does not answer", what)
	}
}

// BEGIN, COMMIT and ROLLBACK end with the query timeout, and the connection
// they were stuck on is not used again.
func TestTransactionStatementsTimeOut(t *testing.T) {
	const short = 50 * time.Millisecond
	for _, driver := range []string{"mysql", "postgres"} {
		ResetForTest()
		conn, c := stalledConn(t, driver, map[string]string{"mysql": "START", "postgres": "BEGIN"}[driver])
		warm(t, c)
		c.timeoutNs = int64(testslow.Scale(short))
		within(t, driver+" begin", func() {
			if _, err := beginFn(ctx(), []Value{conn}); kindOf(err) != "timeout" {
				t.Errorf("%s: sql.begin: %v, want kind timeout", driver, err)
			}
		})
		if n := c.db.Stats().OpenConnections; n != 0 {
			t.Errorf("%s: %d connections kept after the timeout", driver, n)
		}
		for _, end := range []struct {
			name, stall string
			fn          runtime.Builtin
		}{{"commit", "COMMIT", commitFn}, {"rollback", "ROLLBACK", rollbackFn}} {
			ResetForTest()
			conn, c := stalledConn(t, driver, end.stall)
			tx, err := beginFn(ctx(), []Value{conn})
			if err != nil {
				t.Fatal(err)
			}
			c.timeoutNs = int64(testslow.Scale(short))
			within(t, driver+" "+end.name, func() {
				_, err = end.fn(ctx(), []Value{tx})
			})
			if kindOf(err) != "timeout" {
				t.Errorf("%s: sql.%s: %v, want kind timeout", driver, end.name, err)
			}
			if unknown := strings.Contains(err.Error(), "whether the transaction was committed is unknown"); unknown != (end.name == "commit") {
				t.Errorf("%s: sql.%s: message %q", driver, end.name, err)
			}
			if n := c.db.Stats().OpenConnections; n != 0 {
				t.Errorf("%s: %d connections kept after the timeout", driver, n)
			}
		}
	}
	ResetForTest()
}

func warm(t *testing.T, c *connState) {
	t.Helper()
	conn, err := c.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
}

// The timeout is for the statements only: a transaction open for longer commits.
func TestLongTransactionCommits(t *testing.T) {
	for _, driver := range []string{"mysql", "postgres"} {
		ResetForTest()
		conn, c := stalledConn(t, driver, "nothing")
		warm(t, c)
		limit := testslow.Scale(100 * time.Millisecond)
		c.timeoutNs = int64(limit)
		tx, err := beginFn(ctx(), []Value{conn})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(limit + 20*time.Millisecond)
		if _, err := commitFn(ctx(), []Value{tx}); err != nil {
			t.Errorf("%s: commit: %v", driver, err)
		}
	}
	ResetForTest()
}

// The exit sweep gives up on a server that does not answer.
func TestCloseAllIsBounded(t *testing.T) {
	saved := exitWait
	exitWait = 50 * time.Millisecond
	defer func() { exitWait = saved }()
	ResetForTest()
	conn, _ := stalledConn(t, "mysql", "ROLLBACK") // no query timeout at all
	if _, err := beginFn(ctx(), []Value{conn}); err != nil {
		t.Fatal(err)
	}
	within(t, "CloseAll", CloseAll)
	if len(conns)+len(txs) != 0 {
		t.Error("CloseAll left handles registered")
	}
}

// Server text that is not valid UTF-8 does not become a string.
func TestServerTextInvalidUTF8(t *testing.T) {
	ResetForTest()
	mu.Lock()
	rows[1] = &rowState{id: 1, cols: []string{"ok", "a\xff"}}
	mu.Unlock()
	defer func() { mu.Lock(); delete(rows, 1); mu.Unlock() }()
	if v, err := columnsFn(ctx(), []Value{handle("Rows", 1)}); kindOf(err) != "sql" {
		t.Errorf("sql.columns = %v, %v; want kind sql", v, err)
	}
	err := dbFailure(ctx(), "sql.exec", "read", &mysql.MySQLError{Number: 1, SQLState: [5]byte{0xff, 'a', 'b', 'c', 'd'}, Message: "caf\xe9"}, 0)
	sig, ok := err.(*runtime.ErrorSignal)
	if !ok {
		t.Fatalf("%T", err)
	}
	for _, f := range sig.Value.Fields() {
		if f.Value.Kind == runtime.KindString && !utf8.ValidString(f.Value.Str()) {
			t.Errorf("SqlError.%s = %q", f.Name, f.Value.Str())
		}
	}
}
