// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package channellib

import (
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// M29.45: channel.selectTimeout is channel.select bounded by a deadline.

// errKind is the kind of a builtin's error: a KindedError's Kind field, ""
// (runtime) for a plain error.
func errKind(err error) string {
	if err == nil {
		return "<nil>"
	}
	v := reflect.ValueOf(err)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() == reflect.Struct {
		if f := v.FieldByName("Kind"); f.IsValid() && f.Kind() == reflect.String {
			return f.String()
		}
	}
	return ""
}

func chans(cs ...runtime.Value) runtime.Value {
	return runtime.GenericListVal(cs)
}

// TestSelectTimeoutReturnsAReadyValue: a waiting value comes back at once,
// with ms 0 (a poll) too.
func TestSelectTimeoutReturnsAReadyValue(t *testing.T) {
	in := newLib(t)
	a, b := makeChan(t, in, 1), makeChan(t, in, 1)
	mustInvoke(t, in, "send", b, runtime.IntVal(4))
	if v := mustInvoke(t, in, "selectTimeout", chans(a, b), runtime.IntVal(0)); v.Int() != 4 {
		t.Errorf("selectTimeout(.., 0) = %d, want 4", v.Int())
	}
	mustInvoke(t, in, "send", a, runtime.IntVal(5))
	if v := mustInvoke(t, in, "selectTimeout", chans(a, b), runtime.IntVal(1000)); v.Int() != 5 {
		t.Errorf("selectTimeout(.., 1000) = %d, want 5", v.Int())
	}
}

// TestSelectTimeoutTimesOut: empty channels throw "timeout" after about ms and
// take nothing: a value sent afterwards is still there.
func TestSelectTimeoutTimesOut(t *testing.T) {
	in := newLib(t)
	a, b := makeChan(t, in, 1), makeChan(t, in, 1)
	start := time.Now()
	_, err := invoke(t, in, "selectTimeout", chans(a, b), runtime.IntVal(80))
	took := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "channel.selectTimeout: timed out after 80 ms") {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if k := errKind(err); k != "timeout" {
		t.Errorf("kind = %q, want timeout", k)
	}
	if took < 80*time.Millisecond || took > testslow.Scale(2*time.Second) {
		t.Errorf("took %v, want about 80 ms", took)
	}
	if _, err := invoke(t, in, "selectTimeout", chans(a, b), runtime.IntVal(0)); err == nil || !strings.Contains(err.Error(), "timed out after 0 ms") {
		t.Errorf("poll of empty channels: err = %v, want a timeout", err)
	}
	mustInvoke(t, in, "send", b, runtime.IntVal(9))
	if v := mustInvoke(t, in, "recv", b); v.Int() != 9 {
		t.Errorf("recv after the timeout = %d, want 9", v.Int())
	}
}

// TestSelectTimeoutWakesOnLaterSend: a waiting selectTimeout gets a value sent
// on an unbuffered channel before its deadline.
func TestSelectTimeoutWakesOnLaterSend(t *testing.T) {
	in := newLib(t)
	a, b := makeChan(t, in, 0), makeChan(t, in, 0)
	type res struct {
		v   runtime.Value
		err error
	}
	got := make(chan res, 1)
	ms := testslow.Scale(5 * time.Second).Milliseconds()
	go func() {
		v, err := selectTimeoutFn(runtime.BuiltinCtx{}, []runtime.Value{chans(a, b), runtime.IntVal(ms)})
		got <- res{v, err}
	}()
	waitParked(t, "lib/channel.selectRecv")
	mustInvoke(t, in, "send", b, runtime.IntVal(7))
	if r := <-got; r.err != nil || r.v.Int() != 7 {
		t.Errorf("selectTimeout = %v, %v, want 7", r.v, r.err)
	}
}

// TestSelectTimeoutClosedAndArguments: every channel closed and drained throws
// "closed" as select does (not "timeout"); a closed channel among open ones is
// skipped; bad arguments are "runtime".
func TestSelectTimeoutClosedAndArguments(t *testing.T) {
	in := newLib(t)
	closed := makeChan(t, in, 1)
	mustInvoke(t, in, "close", closed)
	_, err := invoke(t, in, "selectTimeout", chans(closed), runtime.IntVal(5000))
	if err == nil || errKind(err) != "closed" || !strings.Contains(err.Error(), "all channels are closed") {
		t.Errorf("all closed: err = %v (kind %q)", err, errKind(err))
	}
	open := makeChan(t, in, 1)
	_, err = invoke(t, in, "selectTimeout", chans(closed, open), runtime.IntVal(20))
	if errKind(err) != "timeout" {
		t.Errorf("closed + open: err = %v, want a timeout", err)
	}
	for _, c := range []struct {
		args []runtime.Value
		frag string
	}{
		{[]runtime.Value{chans(open), runtime.IntVal(-1)}, "ms must be 0 to"},
		{[]runtime.Value{chans(open), runtime.IntVal(maxTimeoutMillis + 1)}, "ms must be 0 to"},
		{[]runtime.Value{chans(open), runtime.StringVal("1")}, "ms must be int"},
		{[]runtime.Value{chans(), runtime.IntVal(1)}, "the list is empty"},
		{[]runtime.Value{chans(open)}, "2 arguments"},
	} {
		_, err := invoke(t, in, "selectTimeout", c.args...)
		if err == nil || !strings.Contains(err.Error(), c.frag) || errKind(err) != "" {
			t.Errorf("args %v: err = %v, want runtime %q", c.args, err, c.frag)
		}
	}
	// recvTimeout's upper bound matches.
	wantErr(t, in, "recvTimeout", "ms must be 0 to", open, runtime.IntVal(maxTimeoutMillis+1))
}

// TestSelectTimeoutNoLeak: timed-out selects leave no goroutine or waker behind.
func TestSelectTimeoutNoLeak(t *testing.T) {
	in := newLib(t)
	a, b := makeChan(t, in, 0), makeChan(t, in, 1)
	goruntime.GC()
	before := goruntime.NumGoroutine()
	for i := 0; i < 50; i++ {
		if _, err := invoke(t, in, "selectTimeout", chans(a, b), runtime.IntVal(1)); errKind(err) != "timeout" {
			t.Fatalf("err = %v", err)
		}
	}
	deadline := time.Now().Add(testslow.Scale(2 * time.Second))
	for goruntime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := goruntime.NumGoroutine(); n > before {
		t.Errorf("goroutines: %d before, %d after", before, n)
	}
	// The wakers were unsubscribed: a send still lands in the buffer.
	mustInvoke(t, in, "send", b, runtime.IntVal(1))
	if v := mustInvoke(t, in, "recv", b); v.Int() != 1 {
		t.Errorf("recv = %d", v.Int())
	}
}
