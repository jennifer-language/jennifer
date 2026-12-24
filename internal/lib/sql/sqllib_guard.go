// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// Both drivers index the server's packets without checking every length, so a
// broken or hostile server can make them panic. guardConnector sits between
// database/sql and a driver and turns such a panic into an error: below
// database/sql, so its locks are released and calls it makes on goroutines of
// its own (a timed-out query closing its rows) are covered too. A connection
// that panicked is never used again.

package sqllib

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
)

// malformedReply is a server reply the driver could not read.
type malformedReply struct{ what string }

func (e *malformedReply) Error() string { return "malformed reply from the server: " + e.what }

type guardConnector struct{ driver.Connector }

func (g guardConnector) Connect(ctx context.Context) (_ driver.Conn, err error) {
	gc := &guardConn{}
	defer func() {
		if err != nil && gc.wire != nil {
			_ = gc.wire.Close() // a panic skipped the driver's own cleanup
		}
	}()
	defer gc.check(&err)
	c, err := g.Connector.Connect(context.WithValue(ctx, wireKey{}, &gc.wire))
	if err != nil {
		return nil, err
	}
	gc.c = c
	return gc, nil
}

type guardConn struct {
	c      driver.Conn
	wire   *wireConn // MySQL's packet checks, nil for Postgres
	broken atomic.Bool
}

// check, deferred by every call into the driver, recovers a panic and names
// the reason when wireConn refused a packet (the driver reports only an
// invalid connection).
func (g *guardConn) check(err *error) {
	if p := recover(); p != nil {
		g.broken.Store(true)
		*err = &malformedReply{fmt.Sprint(p)}
	}
	if *err != nil && g.wire != nil && g.wire.err != nil {
		g.broken.Store(true)
		*err = g.wire.err
	}
}

// abort ends a driver call in progress from another goroutine, by breaking the
// network connection under it; the driver connection is not used again.
func (g *guardConn) abort() {
	g.broken.Store(true)
	if g.wire != nil {
		_ = g.wire.Close()
		return
	}
	if c, ok := g.c.(*stdlib.Conn); ok {
		// A deadline, not a close: over TLS a close first tries to say so.
		_ = c.Conn().PgConn().Conn().SetDeadline(time.Unix(1, 0))
	}
}

func (g *guardConn) Close() (err error) {
	defer g.check(&err)
	return g.c.Close()
}

func (g *guardConn) IsValid() bool {
	if g.broken.Load() {
		return false
	}
	v, ok := g.c.(driver.Validator)
	return !ok || v.IsValid()
}

func (g *guardConn) ResetSession(ctx context.Context) (err error) {
	if g.broken.Load() {
		return driver.ErrBadConn
	}
	defer g.check(&err)
	if r, ok := g.c.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (g *guardConn) Ping(ctx context.Context) (err error) {
	defer g.check(&err)
	if p, ok := g.c.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (g *guardConn) Prepare(query string) (driver.Stmt, error) {
	return g.PrepareContext(context.Background(), query)
}

func (g *guardConn) PrepareContext(ctx context.Context, query string) (_ driver.Stmt, err error) {
	defer g.check(&err)
	s, err := g.c.(driver.ConnPrepareContext).PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &guardStmt{g, s}, nil
}

func (g *guardConn) Begin() (driver.Tx, error) {
	return g.BeginTx(context.Background(), driver.TxOptions{})
}

func (g *guardConn) BeginTx(ctx context.Context, opts driver.TxOptions) (_ driver.Tx, err error) {
	defer g.check(&err)
	t, err := g.c.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &guardTx{g, t}, nil
}

func (g *guardConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (_ driver.Result, err error) {
	defer g.check(&err)
	return g.c.(driver.ExecerContext).ExecContext(ctx, query, args)
}

func (g *guardConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (_ driver.Rows, err error) {
	defer g.check(&err)
	return g.rows(g.c.(driver.QueryerContext).QueryContext(ctx, query, args))
}

func (g *guardConn) CheckNamedValue(nv *driver.NamedValue) error {
	if c, ok := g.c.(driver.NamedValueChecker); ok {
		return c.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

func (g *guardConn) rows(r driver.Rows, err error) (driver.Rows, error) {
	if err != nil {
		return nil, err
	}
	return &guardRows{g, r}, nil
}

type guardTx struct {
	g *guardConn
	t driver.Tx
}

func (t *guardTx) Commit() (err error) {
	defer t.g.check(&err)
	return t.t.Commit()
}

func (t *guardTx) Rollback() (err error) {
	defer t.g.check(&err)
	return t.t.Rollback()
}

type guardStmt struct {
	g *guardConn
	s driver.Stmt
}

func (s *guardStmt) Close() (err error) {
	defer s.g.check(&err)
	return s.s.Close()
}

func (s *guardStmt) NumInput() int { return s.s.NumInput() }

// Exec and Query complete driver.Stmt; database/sql calls the Context forms.
func (s *guardStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, errors.New("sql: Stmt.Exec without a context")
}

func (s *guardStmt) Query([]driver.Value) (driver.Rows, error) {
	return nil, errors.New("sql: Stmt.Query without a context")
}

func (s *guardStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (_ driver.Result, err error) {
	defer s.g.check(&err)
	return s.s.(driver.StmtExecContext).ExecContext(ctx, args)
}

func (s *guardStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (_ driver.Rows, err error) {
	defer s.g.check(&err)
	return s.g.rows(s.s.(driver.StmtQueryContext).QueryContext(ctx, args))
}

func (s *guardStmt) CheckNamedValue(nv *driver.NamedValue) error {
	if c, ok := s.s.(driver.NamedValueChecker); ok {
		return c.CheckNamedValue(nv)
	}
	return s.g.CheckNamedValue(nv)
}

type guardRows struct {
	g *guardConn
	r driver.Rows
}

func (r *guardRows) Columns() []string { return r.r.Columns() }

func (r *guardRows) Close() (err error) {
	defer r.g.check(&err)
	return r.r.Close()
}

func (r *guardRows) Next(dest []driver.Value) (err error) {
	defer r.g.check(&err)
	return r.r.Next(dest)
}

func (r *guardRows) HasNextResultSet() bool {
	n, ok := r.r.(driver.RowsNextResultSet)
	return ok && n.HasNextResultSet()
}

func (r *guardRows) NextResultSet() (err error) {
	defer r.g.check(&err)
	if n, ok := r.r.(driver.RowsNextResultSet); ok {
		return n.NextResultSet()
	}
	return io.EOF
}

func (r *guardRows) ColumnTypeDatabaseTypeName(i int) string {
	if c, ok := r.r.(driver.RowsColumnTypeDatabaseTypeName); ok {
		return c.ColumnTypeDatabaseTypeName(i)
	}
	return ""
}

func (r *guardRows) ColumnTypeLength(i int) (int64, bool) {
	if c, ok := r.r.(driver.RowsColumnTypeLength); ok {
		return c.ColumnTypeLength(i)
	}
	return 0, false
}

func (r *guardRows) ColumnTypeNullable(i int) (nullable, ok bool) {
	if c, ok := r.r.(driver.RowsColumnTypeNullable); ok {
		return c.ColumnTypeNullable(i)
	}
	return false, false
}

func (r *guardRows) ColumnTypePrecisionScale(i int) (int64, int64, bool) {
	if c, ok := r.r.(driver.RowsColumnTypePrecisionScale); ok {
		return c.ColumnTypePrecisionScale(i)
	}
	return 0, 0, false
}

func (r *guardRows) ColumnTypeScanType(i int) reflect.Type {
	if c, ok := r.r.(driver.RowsColumnTypeScanType); ok {
		return c.ColumnTypeScanType(i)
	}
	return reflect.TypeFor[any]()
}
