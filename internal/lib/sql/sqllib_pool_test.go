// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package sqllib

import (
	"math"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// M33.14: 0 is the default, the largest int none, a negative value and a
// maxIdle above maxOpen throw; maxIdle left out follows maxOpen.
func TestPoolLimits(t *testing.T) {
	const none = math.MaxInt64
	cases := []struct {
		in   poolLimits
		want poolSettings
	}{
		{poolLimits{}, poolSettings{20, 20, 30 * time.Minute, 5 * time.Minute}},
		{poolLimits{maxOpen: 3}, poolSettings{3, 3, 30 * time.Minute, 5 * time.Minute}},
		{poolLimits{maxOpen: 50, maxIdle: 4}, poolSettings{50, 4, 30 * time.Minute, 5 * time.Minute}},
		{poolLimits{maxOpen: 5, maxIdle: none}, poolSettings{5, 5, 30 * time.Minute, 5 * time.Minute}},
		{poolLimits{none, 0, none, none}, poolSettings{0, math.MaxInt32, 0, 0}},
		{poolLimits{none, 7, 1, maxTimeoutMs}, poolSettings{0, 7, time.Millisecond, time.Duration(maxTimeoutMs) * time.Millisecond}},
	}
	for _, c := range cases {
		if got, err := c.in.resolve("sql.open"); err != nil || got != c.want {
			t.Errorf("%+v: %+v, %v, want %+v", c.in, got, err, c.want)
		}
	}
}

// The values are checked before the DSN is read, so before any dial.
func TestPoolLimitsRefused(t *testing.T) {
	field := func(name string, v int64) runtime.StructField {
		return runtime.StructField{Name: name, Value: runtime.IntVal(v)}
	}
	cases := []struct {
		fields []runtime.StructField
		want   string
	}{
		{[]runtime.StructField{field("maxOpen", -1)}, "sql.open: maxOpen must be >= 0"},
		{[]runtime.StructField{field("maxIdle", -1)}, "sql.open: maxIdle must be >= 0"},
		{[]runtime.StructField{field("maxLifetimeMs", -1)}, "sql.open: maxLifetimeMs must be >= 0"},
		{[]runtime.StructField{field("maxIdleTimeMs", -5)}, "sql.open: maxIdleTimeMs must be >= 0"},
		{[]runtime.StructField{field("maxOpen", math.MaxInt32+1)}, "sql.open: maxOpen must be at most 2147483647"},
		{[]runtime.StructField{field("maxIdle", math.MaxInt64-1)}, "sql.open: maxIdle must be at most 2147483647"},
		{[]runtime.StructField{field("maxLifetimeMs", maxTimeoutMs+1)}, "sql.open: maxLifetimeMs must be at most"},
		{[]runtime.StructField{field("maxIdleTimeMs", math.MaxInt64-1)}, "sql.open: maxIdleTimeMs must be at most"},
		{[]runtime.StructField{field("maxOpen", 2), field("maxIdle", 3)}, "maxIdle (3) is above maxOpen (2)"},
		{[]runtime.StructField{field("maxIdle", 21)}, "maxIdle (21) is above maxOpen (20)"},
		{[]runtime.StructField{{Name: "maxOpen", Value: runtime.StringVal("9")}}, "sql.Options.maxOpen must be int, got string"},
	}
	for _, c := range cases {
		_, err := openFn(ctx(), []Value{sv("mysql"), sv("not a dsn"),
			runtime.NamespacedStructVal(LibraryName, "Options", c.fields)})
		if err == nil || !strings.Contains(err.Error(), c.want) || errKind(err) != "" && errKind(err) != "runtime" {
			t.Errorf("%v, want %q", err, c.want)
		}
	}
}

// poolConn is a mock connection whose pool has the given limits.
func poolConn(t *testing.T, p poolLimits) Value {
	t.Helper()
	conn := mockConnValue(t)
	s, err := p.resolve("sql.open")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	s.apply(conns[conn.Fields()[0].Value.Int()].db)
	mu.Unlock()
	return conn
}

func statsOf(t *testing.T, conn Value) map[string]int64 {
	t.Helper()
	v, err := statsFn(ctx(), []Value{conn})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, f := range v.Fields() {
		out[f.Name] = f.Value.Int()
	}
	return out
}

// A call that finds every connection in use waits, and past the query timeout
// says that the pool was busy; a transaction's own query waits for none.
func TestPoolBusy(t *testing.T) {
	conn := poolConn(t, poolLimits{maxOpen: 2})
	setConnTimeout(conn, 0)
	var open []Value
	for range 2 {
		r, err := queryFn(ctx(), []Value{conn, sv("SELECT * FROM t")})
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, r)
	}
	if s := statsOf(t, conn); s["open"] != 2 || s["inUse"] != 2 || s["idle"] != 0 || s["waitCount"] != 0 {
		t.Errorf("stats %v, want 2 open and in use", s)
	}
	setConnTimeout(conn, 30*time.Millisecond)
	const want = "the client query timeout (30ms) passed with all 2 connections of the pool in use"
	for name, call := range map[string]func() (Value, error){
		"query":   func() (Value, error) { return queryFn(ctx(), []Value{conn, sv("SELECT")}) },
		"exec":    func() (Value, error) { return execFn(ctx(), []Value{conn, sv("DELETE")}) },
		"begin":   func() (Value, error) { return beginFn(ctx(), []Value{conn}) },
		"prepare": func() (Value, error) { return prepareFn(ctx(), []Value{conn, sv("SELECT")}) },
	} {
		if _, err := call(); errKind(err) != "timeout" || !strings.Contains(err.Error(), "sql."+name+": "+want) {
			t.Errorf("%s: %v, want kind timeout with %q", name, err, want)
		}
	}
	if s := statsOf(t, conn); s["waitCount"] != 4 || s["waitMs"] < 100 {
		t.Errorf("stats %v, want 4 waits of 30 ms", s)
	}

	// A connection given back is reused, and stays idle afterwards.
	if _, err := closeRowsFn(ctx(), []Value{open[0]}); err != nil {
		t.Fatal(err)
	}
	if _, err := execFn(ctx(), []Value{conn, sv("DELETE")}); err != nil {
		t.Errorf("exec with a free connection: %v", err)
	}
	if s := statsOf(t, conn); s["open"] != 2 || s["inUse"] != 1 || s["idle"] != 1 {
		t.Errorf("stats %v, want one idle", s)
	}
}

// Idle connections past maxIdle are closed when returned; maxLifetimeMs and
// maxIdleTimeMs retire the others.
func TestPoolRetires(t *testing.T) {
	// use opens three connections at once and gives them back.
	use := func(conn Value) {
		t.Helper()
		setConnTimeout(conn, 0)
		var open []Value
		for range 3 {
			r, err := queryFn(ctx(), []Value{conn, sv("SELECT * FROM t")})
			if err != nil {
				t.Fatal(err)
			}
			open = append(open, r)
		}
		for _, r := range open {
			if _, err := closeRowsFn(ctx(), []Value{r}); err != nil {
				t.Fatal(err)
			}
		}
	}
	conn := poolConn(t, poolLimits{maxOpen: 5, maxIdle: 1})
	use(conn)
	if s := statsOf(t, conn); s["open"] != 1 || s["idle"] != 1 {
		t.Errorf("maxIdle 1: %v", s)
	}
	conn = poolConn(t, poolLimits{})
	use(conn)
	if s := statsOf(t, conn); s["idle"] != 3 {
		t.Errorf("defaults: %v, want 3 idle", s)
	}
	for name, p := range map[string]poolLimits{
		"maxLifetimeMs": {maxLifetimeMs: 1},
		"maxIdleTimeMs": {maxIdleTimeMs: 1},
	} {
		conn := poolConn(t, p)
		use(conn)
		// database/sql looks for expired connections once a second at most.
		deadline := time.Now().Add(10 * time.Second)
		for statsOf(t, conn)["open"] != 0 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if s := statsOf(t, conn); s["open"] != 0 {
			t.Errorf("%s 1: %v, want none open", name, s)
		}
	}
}

func TestStatsOfClosed(t *testing.T) {
	conn := mockConnValue(t)
	if _, err := closeFn(ctx(), []Value{conn}); err != nil {
		t.Fatal(err)
	}
	if _, err := statsFn(ctx(), []Value{conn}); closedKind(err) != "closed" {
		t.Errorf("stats of a closed connection: %v, want kind closed", err)
	}
}
