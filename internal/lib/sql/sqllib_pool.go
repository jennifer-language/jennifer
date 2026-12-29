// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package sqllib

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// The pool's defaults, what 0 stands for in sql.Options. database/sql opens
// any number of connections and never retires one: one process could take
// every connection the server allows (MySQL 151, PostgreSQL 100), and one a
// proxy or failover dropped stayed until a query failed on it.
const (
	defaultMaxOpen       = 20
	defaultMaxLifetimeMs = 30 * 60 * 1000
	defaultMaxIdleTimeMs = 5 * 60 * 1000
)

// poolLimits are the pool fields of sql.Options as written.
type poolLimits struct {
	maxOpen, maxIdle, maxLifetimeMs, maxIdleTimeMs int64
}

// poolSettings are the limits database/sql gets; there 0 is none, for maxIdle
// no idle connection at all.
type poolSettings struct {
	maxOpen, maxIdle      int
	maxLifetime, idleTime time.Duration
}

// resolve applies the caps' rules: 0 is the default, the largest int none, a
// negative value and one past the field's range throw. maxIdle follows maxOpen when left out; above it,
// it throws, where database/sql would lower it without a word.
func (p poolLimits) resolve(fn string) (poolSettings, error) {
	var s poolSettings
	for _, f := range []struct {
		name   string
		v, max int64
	}{
		{"maxOpen", p.maxOpen, math.MaxInt32}, {"maxIdle", p.maxIdle, math.MaxInt32},
		{"maxLifetimeMs", p.maxLifetimeMs, maxTimeoutMs}, {"maxIdleTimeMs", p.maxIdleTimeMs, maxTimeoutMs},
	} {
		if f.v < 0 {
			return s, fmt.Errorf("%s: %s must be >= 0 (0 = the default, %d = none), got %d", fn, f.name, int64(math.MaxInt64), f.v)
		}
		if f.v > f.max && f.v != noTimeoutMs {
			return s, tooLarge(fn, f.name, f.max, f.v)
		}
	}
	open := p.maxOpen
	if open == 0 {
		open = defaultMaxOpen
	}
	idle := p.maxIdle
	switch {
	case idle == 0 || idle == math.MaxInt64:
		idle = open
	case idle > open:
		return s, fmt.Errorf("%s: maxIdle (%d) is above maxOpen (%d)", fn, idle, open)
	}
	if open != math.MaxInt64 {
		s.maxOpen = int(open)
	}
	s.maxIdle = int(min(idle, math.MaxInt32))
	s.maxLifetime = poolDuration(p.maxLifetimeMs, defaultMaxLifetimeMs)
	s.idleTime = poolDuration(p.maxIdleTimeMs, defaultMaxIdleTimeMs)
	return s, nil
}

// poolDuration reads a millisecond limit: 0 is def, the largest int none (0).
func poolDuration(ms, def int64) time.Duration {
	switch {
	case ms == 0:
		ms = def
	case ms == math.MaxInt64:
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

// apply sets the limits on a new pool.
func (s poolSettings) apply(db *sql.DB) {
	db.SetMaxOpenConns(s.maxOpen)
	db.SetMaxIdleConns(s.maxIdle)
	db.SetConnMaxLifetime(s.maxLifetime)
	db.SetConnMaxIdleTime(s.idleTime)
}

// poolFailure is dbFailure for a call on c that takes a connection from the
// pool. A deadline that passed with every one of them in use says so: the
// call may never have reached the server.
func (c *connState) poolFailure(ctx runtime.BuiltinCtx, fn, defaultOp string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		if st := c.db.Stats(); st.MaxOpenConnections > 0 && st.InUse >= st.MaxOpenConnections {
			return runtime.RaiseError("timeout", fmt.Sprintf(
				"%s: the client query timeout (%s) passed with all %d connections of the pool in use; close cursors and end transactions early, or raise sql.Options.maxOpen",
				fn, c.limit(), st.MaxOpenConnections), ctx.File, ctx.Line, ctx.Col)
		}
	}
	return dbFailure(ctx, fn, defaultOp, err, c.limit())
}

// queryFailure is the failure of a query or exec on q: a transaction already
// has its connection and waits for none.
func queryFailure(ctx runtime.BuiltinCtx, fn string, q querier, err error, owner *connState) error {
	if _, pool := q.(*sql.DB); pool {
		return owner.poolFailure(ctx, fn, "read", err)
	}
	return dbFailure(ctx, fn, "read", err, owner.limit())
}

// sql.stats(conn) -> sql.PoolStats: the pool's connections now, and how often
// and for how long in total a call has waited for one.
func statsFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("sql.stats expects 1 argument (sql.Connection), got %d", len(args))
	}
	c, err := resolveConn("sql.stats", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	st := c.db.Stats()
	return runtime.NamespacedStructVal(LibraryName, "PoolStats", []runtime.StructField{
		{Name: "open", Value: runtime.IntVal(int64(st.OpenConnections))},
		{Name: "inUse", Value: runtime.IntVal(int64(st.InUse))},
		{Name: "idle", Value: runtime.IntVal(int64(st.Idle))},
		{Name: "waitCount", Value: runtime.IntVal(st.WaitCount)},
		{Name: "waitMs", Value: runtime.IntVal(st.WaitDuration.Milliseconds())},
	}), nil
}
