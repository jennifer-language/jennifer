// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// Standard-Go implementation of the `sql` library over database/sql. The blank
// imports register the two pure-Go drivers (MySQL as "mysql", Postgres via pgx's
// stdlib shim as "pgx"). Under TinyGo the sqllib_tiny.go stub is selected instead
// and the driver trees are never compiled.

package sqllib

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/stdlib"

	"jennifer-lang.dev/jennifer/internal/lib/devio"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// A driver's connect / ping error can echo back the DSN, which for
// postgres://user:secret@host or user:pass@tcp(...) or a pgx `password=secret`
// keyword string carries the credential. Redact it before the text reaches a
// Jennifer Error.message, a log line, or an HTTP 500 body. Three forms, each an
// RE2 (linear-time, no ReDoS) pattern:
var (
	// URL DSN userinfo: scheme://user:PASSWORD@host. A URL password is
	// percent-encoded, so it carries no raw '@'; keep the scheme+user, mask up
	// to the '@'.
	dsnURLPwRe = regexp.MustCompile(`(://[A-Za-z0-9._~%+-]+:)[^@\s]*@`)
	// go-sql-driver DSN userinfo: user:PASSWORD@net(addr) or user:PASSWORD@/db.
	// A MySQL password may contain raw '/' and '@' (both legal, unencoded), so
	// match greedily to the '@' that introduces the network - a `tcp(` / `unix(`
	// / custom-dialer `word(`, or a bare `/` when the net is omitted. Anchoring on
	// that net token both captures a '/'- or '@'-bearing password and avoids
	// touching a host `@host:port` (which is not followed by `word(` or `/`).
	dsnMyPwRe = regexp.MustCompile(`([A-Za-z0-9._~%+-]+:)\S*@([A-Za-z][A-Za-z0-9]*\(|/)`)
	// libpq / pgx keyword form: password=VALUE, value single/double-quoted (may
	// contain spaces) or a bare run.
	dsnKwPwRe = regexp.MustCompile(`(?i)(password\s*=\s*)('[^']*'|"[^"]*"|\S+)`)
)

func redactDSN(s string) string {
	s = dsnURLPwRe.ReplaceAllString(s, "${1}xxxxx@")
	s = dsnMyPwRe.ReplaceAllString(s, "${1}xxxxx@${2}")
	s = dsnKwPwRe.ReplaceAllString(s, "${1}xxxxx")
	return s
}

// -------- registries --------

type rowState struct {
	// rmu guards a single cursor against concurrent use: database/sql's *sql.Rows
	// is not safe for concurrent Next/Scan, and cur is read by the accessors. A
	// cursor is inherently sequential, so sharing one across spawns is misuse;
	// this makes that misuse a serialized no-op rather than a Go data race.
	rmu     sync.Mutex
	id      int64
	rows    *sql.Rows
	cols    []string
	cur     []interface{} // the current row's scanned values; nil before next() / after exhaustion
	scanned bool
	done    bool // the cursor has been fully consumed (Next returned false)
	// cancel releases the query's context; it governs the cursor's lifetime, so
	// it is called (never before) at every rows-close site. nil for hand-built
	// states.
	cancel context.CancelFunc
	// owner is the connection the cursor reads from (its timeout).
	owner *connState
}

// maxHandles bounds each sql registry so a leaked handle (one dropped without
// its close verb) surfaces as a catchable error instead of growing the process
// - and, for rows, before it can pin more pool connections. Generous: a real
// program holds a handful of live handles.
const maxHandles = 4096

// defaultQueryTimeoutMs is what queryTimeoutMs 0 stands for. A connection's
// deadline bounds a query / exec, the pool-connection acquisition it can block
// on, and the returned cursor's Next / Scan, so a leaked *sql.Rows that pins a
// connection cannot make a later call block forever.
const defaultQueryTimeoutMs = 30000

// noTimeoutMs is the queryTimeoutMs that asks for no deadline: the largest int.
const noTimeoutMs = math.MaxInt64

// connState is an open connection pool and its query timeout.
type connState struct {
	db *sql.DB
	// timeoutNs is the connection's deadline (0 = none).
	timeoutNs int64
	// closed is set (under mu) by sql.close: a call still in progress then
	// registers no new handle.
	closed bool
}

// limit returns the deadline in force for the next operation (0 = none).
func (c *connState) limit() time.Duration {
	if c == nil {
		return defaultQueryTimeoutMs * time.Millisecond
	}
	return time.Duration(c.timeoutNs)
}

// queryContext builds the per-operation context of a connection. A positive
// timeout bounds it; none returns a cancel-only context so a leaked cursor's
// cancel at close still releases its pool connection, without a deadline
// killing a long read.
func (c *connState) queryContext() (context.Context, context.CancelFunc) {
	if d := c.limit(); d > 0 {
		return context.WithTimeout(context.Background(), d)
	}
	return context.WithCancel(context.Background())
}

// maxTimeoutMs is the largest millisecond value whose nanosecond form fits in an
// int64 (floor of MaxInt64 / 1e6).
const maxTimeoutMs = int64(9_223_372_036_854)

// resolveQueryTimeout applies the queryTimeoutMs rules: 0 is the default
// (30 s), the largest int is none (0 ns), a negative value and one past what a
// duration holds throw.
func resolveQueryTimeout(fn string, ms int64) (ns int64, err error) {
	switch {
	case ms < 0:
		return 0, fmt.Errorf("%s: queryTimeoutMs must be >= 0 (0 = the default %d, %d = none), got %d", fn, defaultQueryTimeoutMs, int64(noTimeoutMs), ms)
	case ms == 0:
		return defaultQueryTimeoutMs * int64(time.Millisecond), nil
	case ms == noTimeoutMs:
		return 0, nil
	case ms > maxTimeoutMs:
		return 0, tooLarge(fn, "queryTimeoutMs", maxTimeoutMs, ms)
	}
	return ms * int64(time.Millisecond), nil
}

// tooLarge refuses an option value above max that is not the "none" of
// noTimeoutMs.
func tooLarge(fn, name string, max, got int64) error {
	return fmt.Errorf("%s: %s must be at most %d (or %d = none), got %d", fn, name, max, int64(noTimeoutMs), got)
}

// txState is an open transaction and the pool connection it was begun on.
// sql.begin acquires the connection itself (bounded by the query timeout) and
// returns it to the pool after commit / rollback.
type txState struct {
	tx    *sql.Tx
	conn  *sql.Conn
	owner *connState
	// abort breaks the driver connection under a call in progress.
	abort func()
}

// bounded runs a transaction statement, which database/sql gives no context to
// end by, within limit (0 = none): when it passes, abort breaks the connection,
// which ends the call and keeps the connection out of the pool.
func bounded(limit time.Duration, abort func(), run func() error) error {
	if limit <= 0 || abort == nil {
		return run()
	}
	// Either the statement or the timer decides, never both: a statement that
	// ends with the deadline is not reported done on a connection the timer
	// then breaks.
	var decided atomic.Bool
	timer := time.AfterFunc(limit, func() {
		if decided.CompareAndSwap(false, true) {
			abort()
		}
	})
	defer timer.Stop()
	err := run()
	if !decided.CompareAndSwap(false, true) {
		return context.DeadlineExceeded
	}
	return err
}

// stmtState is a prepared statement and the connection it was prepared on.
type stmtState struct {
	st    *sql.Stmt
	owner *connState
}

// end commits or rolls back, then releases the connection.
func (t *txState) end(commit bool) error {
	run := t.tx.Rollback
	if commit {
		run = t.tx.Commit
	}
	err := bounded(t.owner.limit(), t.abort, run)
	if t.conn != nil {
		_ = t.conn.Close()
	}
	return err
}

var (
	mu    sync.Mutex
	conns = map[int64]*connState{}
	rows  = map[int64]*rowState{}
	txs   = map[int64]*txState{}
	stmts = map[int64]*stmtState{}
	nid   int64
)

// registerRows caps the rows registry and stores the cursor plus its
// context-cancel. On overflow it closes rs, cancels the context, and returns an
// error. Call without mu held.
func registerRows(rs *sql.Rows, cols []string, cancel context.CancelFunc, owner *connState) (int64, error) {
	discard := func() {
		mu.Unlock()
		_ = rs.Close()
		if cancel != nil {
			cancel()
		}
	}
	mu.Lock()
	if owner != nil && owner.closed {
		discard()
		return 0, errClosedMeanwhile("")
	}
	if len(rows) >= maxHandles {
		discard()
		return 0, limits.Capf("too many open sql.Rows (limit %d); each sql.query needs a matching sql.closeRows or a full sql.next", maxHandles)
	}
	nid++
	id := nid
	rows[id] = &rowState{id: id, rows: rs, cols: cols, cancel: cancel, owner: owner}
	mu.Unlock()
	return id, nil
}

// errClosedMeanwhile is the error of a call that another task's sql.close
// overtook: what the call opened is not registered.
func errClosedMeanwhile(prefix string) error {
	return closedError("%sthe sql.Connection was closed during the call", prefix)
}

// exitWait bounds CloseAll: a server that no longer answers a rollback must not
// keep a finished program from exiting. A variable so a test can lower it.
var exitWait = 3 * time.Second

// CloseAll closes every live sql handle and clears the registries, waiting at
// most exitWait for the servers. The CLI runs it at exit (next to
// termlib.RestoreAll) so a program that leaks a connection / cursor / statement /
// transaction does not leave the driver's pool connection or the server-side
// transaction dangling past process teardown.
func CloseAll() {
	mu.Lock()
	closeHandles := takeHandles(nil)
	mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = closeHandles()
	}()
	timer := time.NewTimer(exitWait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// ResetForTest closes everything and clears the registries between tests.
func ResetForTest() {
	mu.Lock()
	defer mu.Unlock()
	takeHandles(nil)()
	nid = 0
}

// take removes the handles of owner (all for a nil owner) from m and returns
// them.
func take[T any](m map[int64]*T, owner *connState, ownerOf func(*T) *connState) []*T {
	var out []*T
	for id, h := range m {
		if owner != nil && (h == nil || ownerOf(h) != owner) {
			continue
		}
		delete(m, id)
		if h != nil {
			out = append(out, h)
		}
	}
	return out
}

// takeHandles removes a connection and its cursors, statements and
// transactions from the registries (every one for a nil owner) and returns the
// function that closes them. Called with mu held; the function needs no lock.
func takeHandles(owner *connState) func() error {
	oldConns := take(conns, owner, func(c *connState) *connState { return c })
	oldRows := take(rows, owner, func(r *rowState) *connState { return r.owner })
	oldTxs := take(txs, owner, func(t *txState) *connState { return t.owner })
	oldStmts := take(stmts, owner, func(s *stmtState) *connState { return s.owner })
	return func() (err error) {
		for _, r := range oldRows {
			if r.cancel != nil {
				r.cancel() // first: a close reads the rest of the result
			}
			if r.rows != nil {
				_ = r.rows.Close()
			}
		}
		for _, s := range oldStmts {
			_ = s.st.Close()
		}
		for _, t := range oldTxs {
			_ = t.end(false)
		}
		for _, d := range oldConns {
			err = errors.Join(err, d.db.Close())
		}
		return err
	}
}

// Handle plumbing (build a `sql.Name{id}` value, pull the id back out, extract
// typed positional args) is the shared integer-registry boilerplate from
// `devio` - the same helpers the device libraries use.

func handle(name string, id int64) Value {
	return devio.Handle(LibraryName, name, id)
}

func handleID(fn string, v Value, name string) (int64, error) {
	return devio.HandleID(fn, v, LibraryName, name)
}

// -------- param binding (placeholders only, never string interpolation) --------

func toDriverArgs(fn string, params []Value) ([]interface{}, error) {
	// A single list argument is spread into the parameter sequence: since a
	// list cannot itself bind to a placeholder, `sql.exec(conn, sql, $list)` is
	// unambiguous and lets a caller pass a dynamic-length parameter list (which
	// the orm module needs) where the variadic call site has a fixed arity. The
	// plain variadic form `sql.exec(conn, sql, a, b, c)` is unaffected.
	if len(params) == 1 && params[0].Kind == runtime.KindList {
		params = params[0].List()
	}
	out := make([]interface{}, len(params))
	for i, p := range params {
		switch p.Kind {
		case runtime.KindNull:
			out[i] = nil
		case runtime.KindInt:
			out[i] = p.Int()
		case runtime.KindFloat:
			out[i] = p.Float()
		case runtime.KindString:
			out[i] = p.Str()
		case runtime.KindBool:
			out[i] = p.Bool()
		case runtime.KindBytes:
			out[i] = p.Bytes()
		default:
			return nil, fmt.Errorf("%s: parameter %d has type %s, which cannot bind to a placeholder (use int/float/string/bool/bytes/null)", fn, i+1, p.Kind)
		}
	}
	return out, nil
}

// querier is satisfied by *sql.DB and *sql.Tx, so sql.query / sql.exec accept a
// Connection or a Tx uniformly.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
}

// closedError is the kind "closed" error for a use of a closed or consumed
// handle (M29.46); kept apart from the driver's kinds ("sql", "net",
// "timeout").
func closedError(format string, a ...any) error {
	return runtime.KindedError("closed", fmt.Sprintf(format, a...))
}

// resolveQuerier returns the Connection's pool or the Tx, and the connection
// whose query timeout applies.
func resolveQuerier(fn string, v Value) (querier, *connState, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName {
		return nil, nil, fmt.Errorf("%s: first argument must be a sql.Connection or sql.Tx, got %s", fn, v.Kind)
	}
	mu.Lock()
	defer mu.Unlock()
	switch v.StructName() {
	case "Connection":
		id, err := handleID(fn, v, "Connection")
		if err != nil {
			return nil, nil, err
		}
		if c, ok := conns[id]; ok {
			return c.db, c, nil
		}
		return nil, nil, closedError("%s: sql.Connection id %d is closed", fn, id)
	case "Tx":
		id, err := handleID(fn, v, "Tx")
		if err != nil {
			return nil, nil, err
		}
		if t, ok := txs[id]; ok {
			return t.tx, t.owner, nil
		}
		return nil, nil, closedError("%s: sql.Tx id %d has been committed or rolled back", fn, id)
	}
	return nil, nil, fmt.Errorf("%s: first argument must be a sql.Connection or sql.Tx, got sql.%s", fn, v.StructName())
}

// resolveConn returns an open Connection's state.
func resolveConn(fn string, v Value) (*connState, error) {
	id, err := handleID(fn, v, "Connection")
	if err != nil {
		return nil, err
	}
	mu.Lock()
	c, ok := conns[id]
	mu.Unlock()
	if !ok {
		return nil, closedError("%s: sql.Connection id %d is closed", fn, id)
	}
	return c, nil
}

// -------- connection --------

// openOptions is a sql.Options read into Go.
type openOptions struct {
	allowInsecure  bool
	queryTimeoutMs int64
	pool           poolLimits
	tls            tlsMaterial
}

// readOptions reads a sql.Options argument.
func readOptions(fn string, v Value) (openOptions, error) {
	var o openOptions
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Options" {
		return o, fmt.Errorf("%s: options must be a sql.Options, got %s", fn, v.Kind)
	}
	for _, f := range v.Fields() {
		switch f.Name {
		case "allowInsecure":
			if f.Value.Kind != runtime.KindBool {
				return o, fmt.Errorf("%s: sql.Options.allowInsecure must be bool, got %s", fn, f.Value.Kind)
			}
			o.allowInsecure = f.Value.Bool()
		case "queryTimeoutMs", "maxOpen", "maxIdle", "maxLifetimeMs", "maxIdleTimeMs":
			if f.Value.Kind != runtime.KindInt {
				return o, fmt.Errorf("%s: sql.Options.%s must be int, got %s", fn, f.Name, f.Value.Kind)
			}
			*map[string]*int64{
				"queryTimeoutMs": &o.queryTimeoutMs,
				"maxOpen":        &o.pool.maxOpen,
				"maxIdle":        &o.pool.maxIdle,
				"maxLifetimeMs":  &o.pool.maxLifetimeMs,
				"maxIdleTimeMs":  &o.pool.maxIdleTimeMs,
			}[f.Name] = f.Value.Int()
		case "caCert", "certPem", "keyPem":
			if f.Value.Kind != runtime.KindBytes {
				return o, fmt.Errorf("%s: sql.Options.%s must be bytes, got %s", fn, f.Name, f.Value.Kind)
			}
			*map[string]*[]byte{
				"caCert":  &o.tls.caCert,
				"certPem": &o.tls.certPem,
				"keyPem":  &o.tls.keyPem,
			}[f.Name] = f.Value.Bytes()
		}
	}
	return o, nil
}

// sql.open(driver, dsn[, sql.Options]) -> sql.Connection; without options
// the zero sql.Options.
func openFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 && len(args) != 3 {
		return runtime.Null(), fmt.Errorf("sql.open expects 2 or 3 arguments (driver, dsn, sql.Options), got %d", len(args))
	}
	return openAs(ctx, "sql.open", args)
}

// openAs is open named fn: args holds the driver, the DSN and, optionally, a
// sql.Options.
func openAs(ctx runtime.BuiltinCtx, fn string, args []Value) (Value, error) {
	var o openOptions
	if len(args) == 3 {
		var err error
		if o, err = readOptions(fn, args[2]); err != nil {
			return runtime.Null(), err
		}
	}
	return openConn(ctx, fn, args, o)
}

// openDB applies the TLS policy and builds the pool (no connection yet).
// driver is "mysql" or "postgres"; the former aliases "mariadb" and
// "postgresql" are refused, naming the driver to use.
func openDB(fn, driver, dsn string, allowInsecure bool, m tlsMaterial) (*sql.DB, error) {
	switch driver {
	case "mariadb":
		return nil, fmt.Errorf(`%s: unknown driver "mariadb"; use "mysql" (it serves MariaDB too)`, fn)
	case "postgresql":
		return nil, fmt.Errorf(`%s: unknown driver "postgresql"; use "postgres"`, fn)
	case "mysql":
		cfg, err := secureMySQLConfig(fn, dsn, allowInsecure)
		if err != nil {
			return nil, err
		}
		if err := m.mysql(fn, cfg); err != nil {
			return nil, err
		}
		wireDial(cfg)
		connector, err := mysql.NewConnector(cfg)
		if err != nil {
			return nil, fmt.Errorf("%s: %s", fn, redactDSN(err.Error()))
		}
		return sql.OpenDB(guardConnector{connector}), nil
	case "postgres":
		dsn, err := m.postgresDSN(fn, dsn)
		if err != nil {
			return nil, err
		}
		final, err := securePostgresDSN(fn, dsn, allowInsecure)
		if err != nil {
			return nil, err
		}
		cfg, err := postgresConnConfig(final)
		if err != nil {
			return nil, fmt.Errorf("%s: %s", fn, redactDSN(err.Error()))
		}
		if err := m.postgres(fn, cfg); err != nil {
			return nil, err
		}
		return sql.OpenDB(guardConnector{stdlib.GetConnector(*cfg)}), nil
	}
	return nil, fmt.Errorf(`%s: unknown driver %q; use "mysql" or "postgres"`, fn, driver)
}

// postgresConnConfig parses a Postgres DSN the TLS policy has passed;
// `localhost` dials the loopback addresses, never what the resolver says.
func postgresConnConfig(dsn string) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.LookupFunc = loopbackLookup(cfg.LookupFunc)
	// pgx allocates a message at its declared length, up to 1 GiB.
	cfg.BuildFrontend = func(r io.Reader, w io.Writer) *pgproto3.Frontend {
		f := pgproto3.NewFrontend(r, w)
		f.SetMaxBodyLen(limits.MaxAllocBytes)
		return f
	}
	return cfg, nil
}

// openConn opens a pool and pings it, so a bad DSN / unreachable server
// fails here; the ping is bounded by the connection's query timeout.
func openConn(ctx runtime.BuiltinCtx, fn string, args []Value, o openOptions) (Value, error) {
	driver, err := devio.StringArg(fn, args, 0, "driver")
	if err != nil {
		return runtime.Null(), err
	}
	dsn, err := devio.StringArg(fn, args, 1, "dsn")
	if err != nil {
		return runtime.Null(), err
	}
	ns, err := resolveQueryTimeout(fn, o.queryTimeoutMs)
	if err != nil {
		return runtime.Null(), err
	}
	pool, err := o.pool.resolve(fn)
	if err != nil {
		return runtime.Null(), err
	}
	db, err := openDB(fn, driver, dsn, o.allowInsecure, o.tls)
	if err != nil {
		return runtime.Null(), err
	}
	pool.apply(db)
	c := &connState{db: db, timeoutNs: ns}
	pctx, pcancel := c.queryContext()
	perr := db.PingContext(pctx)
	pcancel()
	if perr != nil {
		_ = db.Close()
		return runtime.Null(), dbFailure(ctx, fn, "connect", perr, c.limit())
	}
	mu.Lock()
	if len(conns) >= maxHandles {
		mu.Unlock()
		_ = db.Close()
		return runtime.Null(), limits.Capf("%s: too many open sql.Connection (limit %d); each needs a matching sql.close", fn, maxHandles)
	}
	nid++
	id := nid
	conns[id] = c
	mu.Unlock()
	return handle("Connection", id), nil
}

// sql.close(conn) -> null. Closes the connection's cursors and statements too
// and rolls its transactions back. A second close does nothing (M29.46), so
// `defer sql.close($db);` is safe next to an explicit close.
func closeFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("sql.close expects 1 argument (sql.Connection), got %d", len(args))
	}
	id, err := handleID("sql.close", args[0], "Connection")
	if err != nil {
		return runtime.Null(), err
	}
	mu.Lock()
	c, ok := conns[id]
	if !ok {
		mu.Unlock()
		return runtime.Null(), nil
	}
	c.closed = true
	closeHandles := takeHandles(c)
	mu.Unlock()
	if cerr := closeHandles(); cerr != nil {
		return runtime.Null(), dbFailure(ctx, "sql.close", "write", cerr, 0)
	}
	return runtime.Null(), nil
}

// -------- query / exec --------

func runQuery(ctx runtime.BuiltinCtx, fn string, q querier, owner *connState, args []Value) (Value, error) {
	sqlText, err := devio.StringArg(fn, args, 1, "sql")
	if err != nil {
		return runtime.Null(), err
	}
	params, err := toDriverArgs(fn, args[2:])
	if err != nil {
		return runtime.Null(), err
	}
	// The context governs the whole cursor lifetime; cancel is stored in the
	// rowState and fired at close, not here (a defer would kill the cursor before
	// the first sql.next).
	qctx, cancel := owner.queryContext()
	rs, qerr := q.QueryContext(qctx, sqlText, params...)
	if qerr != nil {
		cancel()
		return runtime.Null(), queryFailure(ctx, fn, q, qerr, owner)
	}
	return registerCursor(ctx, fn, rs, cancel, owner)
}

// registerCursor reads a fresh cursor's columns and registers it.
func registerCursor(ctx runtime.BuiltinCtx, fn string, rs *sql.Rows, cancel context.CancelFunc, owner *connState) (Value, error) {
	cols, cerr := rs.Columns()
	if cerr != nil {
		_ = rs.Close()
		cancel()
		return runtime.Null(), dbFailure(ctx, fn, "read", cerr, owner.limit())
	}
	id, rerr := registerRows(rs, cols, cancel, owner)
	if rerr != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fn, rerr)
	}
	return handle("Rows", id), nil
}

func runExec(ctx runtime.BuiltinCtx, fn string, q querier, owner *connState, args []Value) (Value, error) {
	sqlText, err := devio.StringArg(fn, args, 1, "sql")
	if err != nil {
		return runtime.Null(), err
	}
	params, err := toDriverArgs(fn, args[2:])
	if err != nil {
		return runtime.Null(), err
	}
	qctx, cancel := owner.queryContext()
	defer cancel()
	res, eerr := q.ExecContext(qctx, sqlText, params...)
	if eerr != nil {
		return runtime.Null(), queryFailure(ctx, fn, q, eerr, owner)
	}
	return resultValue(res), nil
}

// resultValue builds a sql.Result{affected, lastId}. lastInsertId is not
// supported by every driver (Postgres); a driver error there yields -1 rather
// than failing the whole exec.
func resultValue(res sql.Result) Value {
	affected := int64(-1)
	if a, err := res.RowsAffected(); err == nil {
		affected = a
	}
	lastID := int64(-1)
	if l, err := res.LastInsertId(); err == nil {
		lastID = l
	}
	return runtime.NamespacedStructVal(LibraryName, "Result", []runtime.StructField{
		{Name: "affected", Value: runtime.IntVal(affected)},
		{Name: "lastId", Value: runtime.IntVal(lastID)},
	})
}

// sql.query(target, sql, params...) -> sql.Rows. target is a Connection or Tx.
func queryFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) < 2 {
		return runtime.Null(), fmt.Errorf("sql.query expects at least (target, sql), got %d args", len(args))
	}
	q, owner, err := resolveQuerier("sql.query", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return runQuery(ctx, "sql.query", q, owner, args)
}

// sql.exec(target, sql, params...) -> sql.Result. target is a Connection or Tx.
func execFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) < 2 {
		return runtime.Null(), fmt.Errorf("sql.exec expects at least (target, sql), got %d args", len(args))
	}
	q, owner, err := resolveQuerier("sql.exec", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return runExec(ctx, "sql.exec", q, owner, args)
}

// -------- row cursor --------

func resolveRows(fn string, v Value) (*rowState, error) {
	id, err := handleID(fn, v, "Rows")
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	r, ok := rows[id]
	if !ok {
		return nil, closedError("%s: sql.Rows id %d is exhausted or closed", fn, id)
	}
	return r, nil
}

// releaseRow drops a spent cursor from the registry. Deleting a missing key is
// a no-op, so a concurrent closeRows racing an exhaustion is harmless.
func releaseRow(id int64) {
	mu.Lock()
	delete(rows, id)
	mu.Unlock()
}

// sql.next(rows) -> bool. Advances to the next row and scans it; returns false at
// the end (closing the cursor and releasing the handle - a spent cursor does not
// linger in the registry).
func nextFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("sql.next expects 1 argument (sql.Rows), got %d", len(args))
	}
	r, err := resolveRows("sql.next", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	r.rmu.Lock()
	defer r.rmu.Unlock()
	if r.done {
		return runtime.BoolVal(false), nil
	}
	if !r.rows.Next() {
		rerr := r.rows.Err()
		// Exhausted: close the cursor, clear the current row so a stray accessor
		// errors instead of returning the last row's stale data, and release the
		// registry entry so query loops do not accumulate spent cursors.
		r.done = true
		r.cur = nil
		r.scanned = false
		_ = r.rows.Close()
		if r.cancel != nil {
			r.cancel()
		}
		releaseRow(r.id)
		if rerr != nil {
			// A deadline here is the client's own query timeout expiring
			// mid-read, not a database failure: kind "timeout", naming the knob.
			return runtime.Null(), dbFailure(ctx, "sql.next", "read", rerr, r.owner.limit())
		}
		return runtime.BoolVal(false), nil
	}
	dest := make([]interface{}, len(r.cols))
	holders := make([]interface{}, len(r.cols))
	for i := range dest {
		holders[i] = &dest[i]
	}
	if serr := r.rows.Scan(holders...); serr != nil {
		// A failed scan must not leave the previous row readable.
		r.cur = nil
		r.scanned = false
		return runtime.Null(), dbFailure(ctx, "sql.next", "read", serr, r.owner.limit())
	}
	r.cur = dest
	r.scanned = true
	return runtime.BoolVal(true), nil
}

// sql.columns(rows) -> list of string.
// A name that is not valid UTF-8 throws as sql.asString does for such text; the
// column is still read by its index.
func columnsFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("sql.columns expects 1 argument (sql.Rows), got %d", len(args))
	}
	r, err := resolveRows("sql.columns", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	out := make([]Value, len(r.cols))
	for i, c := range r.cols {
		if at := invalidUTF8At(c); at >= 0 {
			return runtime.Null(), dataError(ctx, "sql.columns: the name of column %d (%q) is not valid UTF-8 (byte offset %d); read the column by its index", i, c, at)
		}
		out[i] = runtime.StringVal(c)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeString), out), nil
}

// column returns the current row's raw value for a column named or indexed by
// col, and the column's name. The caller holds r.rmu.
func (r *rowState) column(fn string, col Value) (interface{}, string, error) {
	if r.done {
		return nil, "", fmt.Errorf("%s: the cursor is exhausted (sql.next returned false)", fn)
	}
	if !r.scanned || r.cur == nil {
		return nil, "", fmt.Errorf("%s: no current row - call sql.next first", fn)
	}
	switch col.Kind {
	case runtime.KindInt:
		// int64 compare before narrowing: on a 32-bit int, 1<<32 would
		// truncate to column 0.
		if i := col.Int(); i < 0 || i >= int64(len(r.cur)) {
			return nil, "", fmt.Errorf("%s: column index %d out of range (0..%d)", fn, i, len(r.cur)-1)
		}
		i := int(col.Int())
		return r.cur[i], r.cols[i], nil
	case runtime.KindString:
		for i, c := range r.cols {
			if c == col.Str() {
				return r.cur[i], c, nil
			}
		}
		return nil, "", fmt.Errorf("%s: no column named %q", fn, col.Str())
	}
	return nil, "", fmt.Errorf("%s: column must be a name (string) or a 0-based index (int)", fn)
}

func accessor(fn string, args []Value) (interface{}, string, error) {
	if len(args) != 2 {
		return nil, "", fmt.Errorf("%s expects 2 arguments (sql.Rows, column), got %d", fn, len(args))
	}
	r, err := resolveRows(fn, args[0])
	if err != nil {
		return nil, "", err
	}
	r.rmu.Lock()
	defer r.rmu.Unlock()
	return r.column(fn, args[1])
}

// dataError throws the sql.SqlError for a column value that cannot be read
// as the accessor's type: kind "sql", code 0, no SQLSTATE.
func dataError(ctx runtime.BuiltinCtx, format string, a ...any) error {
	return newSqlError(ctx, fmt.Sprintf(format, a...), 0, "")
}

func asIntFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	v, _, err := accessor("sql.asInt", args)
	if err != nil {
		return runtime.Null(), err
	}
	switch x := v.(type) {
	case int64:
		return runtime.IntVal(x), nil
	case uint64: // MySQL BIGINT UNSIGNED over the text protocol
		if x > math.MaxInt64 {
			return runtime.Null(), fmt.Errorf("sql.asInt: %d is out of int range", x)
		}
		return runtime.IntVal(int64(x)), nil
	case float64:
		return floatToInt(x)
	case float32: // MySQL FLOAT
		return floatToInt(float64(x))
	case bool:
		if x {
			return runtime.IntVal(1), nil
		}
		return runtime.IntVal(0), nil
	case []byte:
		return parseInt("sql.asInt", string(x))
	case string:
		return parseInt("sql.asInt", x)
	case nil:
		return runtime.Null(), fmt.Errorf("sql.asInt: column is NULL (check sql.isNull first)")
	}
	return runtime.Null(), fmt.Errorf("sql.asInt: column is not an integer (%T)", v)
}

// floatToInt converts a whole float in int64 range; a fraction, NaN or an
// out-of-range value is an error, as the string path rejects "3.7".
func floatToInt(x float64) (Value, error) {
	if x != math.Trunc(x) || x < -(1<<63) || x >= 1<<63 {
		return runtime.Null(), fmt.Errorf("sql.asInt: %v is not an integer", x)
	}
	return runtime.IntVal(int64(x)), nil
}

func parseInt(fn, s string) (Value, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %q is not an integer", fn, s)
	}
	return runtime.IntVal(n), nil
}

// asFloatFn reads a column as a float. NaN and an infinity (Postgres
// `double precision` holds both) are refused: a Jennifer float is finite.
func asFloatFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	v, name, err := accessor("sql.asFloat", args)
	if err != nil {
		return runtime.Null(), err
	}
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case float32:
		f = float64(x)
	case int64:
		f = float64(x)
	case uint64:
		f = float64(x)
	case bool:
		if x {
			f = 1
		}
	case []byte:
		if f, err = parseFloat(string(x)); err != nil {
			return runtime.Null(), err
		}
	case string:
		if f, err = parseFloat(x); err != nil {
			return runtime.Null(), err
		}
	case nil:
		return runtime.Null(), fmt.Errorf("sql.asFloat: column is NULL (check sql.isNull first)")
	default:
		return runtime.Null(), fmt.Errorf("sql.asFloat: column is not a number (%T)", v)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return runtime.Null(), dataError(ctx, "sql.asFloat: column %q holds %v, which is not a finite number", name, f)
	}
	return runtime.FloatVal(f), nil
}

func parseFloat(s string) (float64, error) {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("sql.asFloat: %q is not a number", s)
	}
	return f, nil
}

// invalidUTF8At returns the byte offset of the first byte that is not valid
// UTF-8, or -1.
func invalidUTF8At(s string) int {
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			return i
		}
		i += n
	}
	return -1
}

// sql.asString succeeds for a non-NULL column (like convert.toString) whose
// text is valid UTF-8; other bytes are read with sql.asBytes.
func asStringFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	v, name, err := accessor("sql.asString", args)
	if err != nil {
		return runtime.Null(), err
	}
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case []byte:
		s = string(x)
	case int64:
		return runtime.StringVal(strconv.FormatInt(x, 10)), nil
	case uint64:
		return runtime.StringVal(strconv.FormatUint(x, 10)), nil
	case float64:
		return runtime.StringVal(strconv.FormatFloat(x, 'g', -1, 64)), nil
	case float32:
		return runtime.StringVal(strconv.FormatFloat(float64(x), 'g', -1, 32)), nil
	case bool:
		return runtime.StringVal(strconv.FormatBool(x)), nil
	case time.Time:
		return runtime.StringVal(x.Format(time.RFC3339Nano)), nil
	case nil:
		return runtime.Null(), fmt.Errorf("sql.asString: column is NULL (check sql.isNull first)")
	default:
		s = fmt.Sprintf("%v", v)
	}
	if at := invalidUTF8At(s); at >= 0 {
		return runtime.Null(), dataError(ctx, "sql.asString: column %q is not valid UTF-8 (byte offset %d); read it with sql.asBytes", name, at)
	}
	return runtime.StringVal(s), nil
}

// asBoolFn reads a bool column, or an integer one holding 0 or 1 (MySQL's
// BOOL is TINYINT(1); over the text protocol it arrives as the digits).
func asBoolFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	v, name, err := accessor("sql.asBool", args)
	if err != nil {
		return runtime.Null(), err
	}
	var n int64
	switch x := v.(type) {
	case bool:
		return runtime.BoolVal(x), nil
	case int64:
		n = x
	case uint64:
		if x > 1 {
			return runtime.Null(), dataError(ctx, "sql.asBool: column %q holds %d; a bool is 0 or 1", name, x)
		}
		n = int64(x)
	case []byte, string:
		var text string
		if b, ok := x.([]byte); ok {
			text = string(b)
		} else {
			text = x.(string)
		}
		i, perr := strconv.ParseInt(text, 10, 64)
		if perr != nil {
			return runtime.Null(), fmt.Errorf("sql.asBool: column %q is not a bool (text)", name)
		}
		n = i
	case nil:
		return runtime.Null(), fmt.Errorf("sql.asBool: column is NULL (check sql.isNull first)")
	default:
		return runtime.Null(), fmt.Errorf("sql.asBool: column is not a bool (%T)", v)
	}
	if n != 0 && n != 1 {
		return runtime.Null(), dataError(ctx, "sql.asBool: column %q holds %d; a bool is 0 or 1", name, n)
	}
	return runtime.BoolVal(n == 1), nil
}

func asBytesFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	v, _, err := accessor("sql.asBytes", args)
	if err != nil {
		return runtime.Null(), err
	}
	switch x := v.(type) {
	case []byte:
		b := make([]byte, len(x))
		copy(b, x)
		return runtime.BytesVal(b), nil
	case string:
		return runtime.BytesVal([]byte(x)), nil
	case nil:
		return runtime.Null(), fmt.Errorf("sql.asBytes: column is NULL (check sql.isNull first)")
	}
	return runtime.Null(), fmt.Errorf("sql.asBytes: column is not bytes (%T)", v)
}

// sql.isNull(rows, column) -> bool.
func isNullFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	v, _, err := accessor("sql.isNull", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BoolVal(v == nil), nil
}

// sql.closeRows(rows) -> null. Closes a cursor early (before exhaustion).
// Always a no-op on a cursor that is already gone - exhaustion auto-releases
// the handle, so `defer sql.closeRows($rows)` must stay safe either way.
func closeRowsFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("sql.closeRows expects 1 argument (sql.Rows), got %d", len(args))
	}
	id, err := handleID("sql.closeRows", args[0], "Rows")
	if err != nil {
		return runtime.Null(), err
	}
	mu.Lock()
	r, ok := rows[id]
	if !ok {
		mu.Unlock()
		return runtime.Null(), nil // exhausted or already closed
	}
	delete(rows, id)
	mu.Unlock()
	// Take the cursor lock so we do not close *sql.Rows out from under an
	// in-flight sql.next on another goroutine.
	r.rmu.Lock()
	defer r.rmu.Unlock()
	if r.done {
		return runtime.Null(), nil // already closed on exhaustion
	}
	cerr := r.rows.Close()
	if r.cancel != nil {
		r.cancel()
	}
	if cerr != nil {
		return runtime.Null(), dbFailure(ctx, "sql.closeRows", "read", cerr, r.owner.limit())
	}
	return runtime.Null(), nil
}

// -------- transactions --------

// sql.begin(conn) -> sql.Tx.
func beginFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("sql.begin expects 1 argument (sql.Connection), got %d", len(args))
	}
	c, err := resolveConn("sql.begin", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	// Acquire the pool connection under the query timeout, so a cursor that pins
	// the last connection cannot hang begin. The transaction itself runs on a
	// background context: a deadline on BeginTx's context would roll it back,
	// so its BEGIN is bounded like its COMMIT.
	actx, acancel := c.queryContext()
	conn, cerr := c.db.Conn(actx)
	acancel()
	if cerr != nil {
		return runtime.Null(), c.poolFailure(ctx, "sql.begin", "connect", cerr)
	}
	var abort func()
	_ = conn.Raw(func(dc any) error {
		if g, ok := dc.(*guardConn); ok {
			abort = g.abort
		}
		return nil
	})
	var tx *sql.Tx
	berr := bounded(c.limit(), abort, func() (err error) {
		tx, err = conn.BeginTx(context.Background(), nil)
		return err
	})
	if berr != nil {
		if tx != nil { // begun as the deadline passed
			_ = tx.Rollback()
		}
		_ = conn.Close()
		return runtime.Null(), dbFailure(ctx, "sql.begin", "read", berr, c.limit())
	}
	ts := &txState{tx: tx, conn: conn, owner: c, abort: abort}
	mu.Lock()
	if c.closed {
		mu.Unlock()
		_ = ts.end(false)
		return runtime.Null(), errClosedMeanwhile("sql.begin: ")
	}
	if len(txs) >= maxHandles {
		mu.Unlock()
		_ = ts.end(false)
		return runtime.Null(), limits.Capf("sql.begin: too many open sql.Tx (limit %d); each needs a matching sql.commit or sql.rollback", maxHandles)
	}
	nid++
	tid := nid
	txs[tid] = ts
	mu.Unlock()
	return handle("Tx", tid), nil
}

func endTx(ctx runtime.BuiltinCtx, fn string, args []Value, commit bool) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (sql.Tx), got %d", fn, len(args))
	}
	id, err := handleID(fn, args[0], "Tx")
	if err != nil {
		return runtime.Null(), err
	}
	mu.Lock()
	tx, ok := txs[id]
	if !ok {
		mu.Unlock()
		// rollback is the Tx's close: on an ended transaction it does nothing,
		// so `defer sql.rollback($tx);` is safe after a commit. A commit of an
		// ended transaction is an error: its changes were not committed.
		if !commit {
			return runtime.Null(), nil
		}
		return runtime.Null(), closedError("%s: sql.Tx id %d has already been committed or rolled back", fn, id)
	}
	delete(txs, id)
	mu.Unlock()
	if terr := tx.end(commit); terr != nil {
		if commit && errors.Is(terr, context.DeadlineExceeded) {
			// Not dbFailure's text: running it again is not safe here.
			return runtime.Null(), runtime.RaiseError("timeout", fmt.Sprintf("%s: the server did not confirm the commit within the client query timeout (%s); whether the transaction was committed is unknown", fn, tx.owner.limit()), ctx.File, ctx.Line, ctx.Col)
		}
		return runtime.Null(), dbFailure(ctx, fn, "read", terr, tx.owner.limit())
	}
	return runtime.Null(), nil
}

func commitFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	return endTx(ctx, "sql.commit", args, true)
}
func rollbackFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	return endTx(ctx, "sql.rollback", args, false)
}

// -------- prepared statements --------

// sql.prepare(conn, sql) -> sql.Statement.
func prepareFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("sql.prepare expects 2 arguments (sql.Connection, sql), got %d", len(args))
	}
	c, err := resolveConn("sql.prepare", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	sqlText, err := devio.StringArg("sql.prepare", args, 1, "sql")
	if err != nil {
		return runtime.Null(), err
	}
	// The context bounds the pool-connection acquisition and the prepare round
	// trip only; the statement outlives it.
	pctx, pcancel := c.queryContext()
	st, perr := c.db.PrepareContext(pctx, sqlText)
	pcancel()
	if perr != nil {
		return runtime.Null(), c.poolFailure(ctx, "sql.prepare", "read", perr)
	}
	mu.Lock()
	if c.closed {
		mu.Unlock()
		_ = st.Close()
		return runtime.Null(), errClosedMeanwhile("sql.prepare: ")
	}
	if len(stmts) >= maxHandles {
		mu.Unlock()
		_ = st.Close()
		return runtime.Null(), limits.Capf("sql.prepare: too many open sql.Statement (limit %d); each needs a matching sql.closeStmt", maxHandles)
	}
	nid++
	sid := nid
	stmts[sid] = &stmtState{st: st, owner: c}
	mu.Unlock()
	return handle("Statement", sid), nil
}

func resolveStmt(fn string, v Value) (*stmtState, error) {
	id, err := handleID(fn, v, "Statement")
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	st, ok := stmts[id]
	if !ok {
		return nil, closedError("%s: sql.Statement id %d is closed", fn, id)
	}
	return st, nil
}

// sql.queryStmt(stmt, params...) -> sql.Rows.
func queryStmtFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) < 1 {
		return runtime.Null(), fmt.Errorf("sql.queryStmt expects at least (sql.Statement), got %d args", len(args))
	}
	st, err := resolveStmt("sql.queryStmt", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	params, err := toDriverArgs("sql.queryStmt", args[1:])
	if err != nil {
		return runtime.Null(), err
	}
	qctx, cancel := st.owner.queryContext()
	rs, qerr := st.st.QueryContext(qctx, params...)
	if qerr != nil {
		cancel()
		return runtime.Null(), st.owner.poolFailure(ctx, "sql.queryStmt", "read", qerr)
	}
	return registerCursor(ctx, "sql.queryStmt", rs, cancel, st.owner)
}

// sql.execStmt(stmt, params...) -> sql.Result.
func execStmtFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) < 1 {
		return runtime.Null(), fmt.Errorf("sql.execStmt expects at least (sql.Statement), got %d args", len(args))
	}
	st, err := resolveStmt("sql.execStmt", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	params, err := toDriverArgs("sql.execStmt", args[1:])
	if err != nil {
		return runtime.Null(), err
	}
	qctx, cancel := st.owner.queryContext()
	defer cancel()
	res, eerr := st.st.ExecContext(qctx, params...)
	if eerr != nil {
		return runtime.Null(), st.owner.poolFailure(ctx, "sql.execStmt", "read", eerr)
	}
	return resultValue(res), nil
}

// sql.closeStmt(stmt) -> null. A second closeStmt does nothing (M29.46).
func closeStmtFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("sql.closeStmt expects 1 argument (sql.Statement), got %d", len(args))
	}
	id, err := handleID("sql.closeStmt", args[0], "Statement")
	if err != nil {
		return runtime.Null(), err
	}
	mu.Lock()
	st, ok := stmts[id]
	if !ok {
		mu.Unlock()
		return runtime.Null(), nil
	}
	delete(stmts, id)
	mu.Unlock()
	if cerr := st.st.Close(); cerr != nil {
		return runtime.Null(), dbFailure(ctx, "sql.closeStmt", "write", cerr, 0)
	}
	return runtime.Null(), nil
}
