// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package channellib

import (
	"errors"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// waitParked waits until a goroutine with fn on its stack is parked on a Go
// channel operation (state "chan ..." or "select"). The deadline only bounds
// a failure.
func waitParked(t *testing.T, fn string) {
	t.Helper()
	deadline := time.Now().Add(testslow.Scale(5 * time.Second))
	buf := make([]byte, 1<<20)
	for {
		n := goruntime.Stack(buf, true)
		for _, g := range strings.Split(string(buf[:n]), "\n\n") {
			hdr, _, _ := strings.Cut(g, "\n")
			if strings.Contains(g, fn) && (strings.Contains(hdr, "[chan ") || strings.Contains(hdr, "[select")) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no goroutine parked in %s", fn)
		}
		time.Sleep(time.Millisecond)
	}
}

func newLib(t *testing.T) *interpreter.Interpreter {
	t.Helper()
	in := interpreter.New()
	Install(in)
	return in
}

func invoke(t *testing.T, in *interpreter.Interpreter, name string, args ...runtime.Value) (runtime.Value, error) {
	t.Helper()
	fn := in.LookupNamespacedBuiltin("channel", name)
	if fn == nil {
		t.Fatalf("builtin channel.%s is not registered", name)
	}
	return fn(runtime.BuiltinCtx{}, args)
}

func mustInvoke(t *testing.T, in *interpreter.Interpreter, name string, args ...runtime.Value) runtime.Value {
	t.Helper()
	v, err := invoke(t, in, name, args...)
	if err != nil {
		t.Fatalf("channel.%s: unexpected error: %v", name, err)
	}
	return v
}

func wantErr(t *testing.T, in *interpreter.Interpreter, name string, substr string, args ...runtime.Value) {
	t.Helper()
	_, err := invoke(t, in, name, args...)
	if err == nil {
		t.Errorf("channel.%s: expected an error containing %q, got nil", name, substr)
		return
	}
	if substr != "" && !strings.Contains(err.Error(), substr) {
		t.Errorf("channel.%s: error %q does not contain %q", name, err.Error(), substr)
	}
}

func makeChan(t *testing.T, in *interpreter.Interpreter, capacity int64) runtime.Value {
	t.Helper()
	return mustInvoke(t, in, "make", runtime.IntVal(capacity))
}

func TestInstallRegistersEveryBuiltin(t *testing.T) {
	in := newLib(t)
	for _, name := range []string{"make", "send", "recv", "recvTimeout", "close", "select", "selectTimeout", "size", "capacity"} {
		if in.LookupNamespacedBuiltin("channel", name) == nil {
			t.Errorf("channel.%s is not registered by Install", name)
		}
	}
	if in.LookupNamespacedBuiltin("channel", "len") != nil {
		t.Error("channel.len is registered; it was removed in 0.30.0 for channel.size")
	}
}

func TestMakeReturnsChannel(t *testing.T) {
	in := newLib(t)
	for _, capacity := range []int64{0, 1, 5} {
		ch := makeChan(t, in, capacity)
		if ch.Kind != runtime.KindChannel {
			t.Fatalf("make(%d): kind = %s, want channel", capacity, ch.Kind)
		}
		if ch.Chan() == nil {
			t.Fatalf("make(%d): channel state is nil", capacity)
		}
		if got := mustInvoke(t, in, "capacity", ch); got.Int() != capacity {
			t.Errorf("make(%d): capacity() = %d, want %d", capacity, got.Int(), capacity)
		}
	}
}

func TestMakeErrors(t *testing.T) {
	in := newLib(t)
	wantErr(t, in, "make", "1 argument")                                       // no args
	wantErr(t, in, "make", "1 argument", runtime.IntVal(1), runtime.IntVal(2)) // too many
	wantErr(t, in, "make", "must be int", runtime.FloatVal(1.0))               // wrong kind
	wantErr(t, in, "make", ">= 0", runtime.IntVal(-1))                         // negative
	wantErr(t, in, "make", "exceeds the limit", runtime.IntVal(int64(limits.MaxChannelCapacity)+1))
}

// TestMakeCapacityCapIsKindLimit: a capacity past the cap is kind "limit"; a
// negative one stays an ordinary error.
func TestMakeCapacityCapIsKindLimit(t *testing.T) {
	var ce *limits.CapError
	if _, err := makeFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(int64(limits.MaxChannelCapacity) + 1)}); !errors.As(err, &ce) {
		t.Errorf("over the cap: %T %v, want a limits.CapError", err, err)
	}
	if _, err := makeFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(-1)}); err == nil || errors.As(err, &ce) {
		t.Errorf("negative: %T %v, want a plain error", err, err)
	}
}

func TestSendRecvRoundTrip(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 2)
	mustInvoke(t, in, "send", ch, runtime.IntVal(42))
	mustInvoke(t, in, "send", ch, runtime.StringVal("hi"))
	// Buffered FIFO: values come back in send order.
	if got := mustInvoke(t, in, "recv", ch); got.Kind != runtime.KindInt || got.Int() != 42 {
		t.Errorf("recv 1 = %+v, want int 42", got)
	}
	if got := mustInvoke(t, in, "recv", ch); got.Kind != runtime.KindString || got.Str() != "hi" {
		t.Errorf("recv 2 = %+v, want string \"hi\"", got)
	}
}

// TestSendDeepCopiesValue validates that sendFn takes a private copy: a mutation
// of the original compound value after the send must not reach the receiver.
func TestSendDeepCopiesValue(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 1)
	orig := runtime.ListVal(parser.PrimitiveType(parser.TypeInt),
		[]runtime.Value{runtime.IntVal(1), runtime.IntVal(2)})
	mustInvoke(t, in, "send", ch, orig)
	orig.List()[0] = runtime.IntVal(999) // mutate the original after the send
	got := mustInvoke(t, in, "recv", ch)
	if got.Kind != runtime.KindList || len(got.List()) != 2 || got.List()[0].Int() != 1 {
		t.Errorf("send must deep-copy: received first element = %+v, want 1 (unaffected by later mutation)", got.List()[0])
	}
}

func TestSendOnClosedChannelErrors(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 1)
	mustInvoke(t, in, "close", ch)
	wantErr(t, in, "send", "closed", ch, runtime.IntVal(1))
}

// TestRecvDrainsThenErrorsAfterClose: buffered values still receive after close;
// once drained, recv is a catchable error.
func TestRecvDrainsThenErrorsAfterClose(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 2)
	mustInvoke(t, in, "send", ch, runtime.IntVal(10))
	mustInvoke(t, in, "send", ch, runtime.IntVal(20))
	mustInvoke(t, in, "close", ch)
	if got := mustInvoke(t, in, "recv", ch); got.Int() != 10 {
		t.Errorf("recv after close 1 = %d, want 10", got.Int())
	}
	if got := mustInvoke(t, in, "recv", ch); got.Int() != 20 {
		t.Errorf("recv after close 2 = %d, want 20", got.Int())
	}
	wantErr(t, in, "recv", "closed", ch) // drained + closed
}

func TestCloseAndDoubleClose(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 0)
	mustInvoke(t, in, "close", ch)
	mustInvoke(t, in, "close", ch) // a second close does nothing (M29.46)
}

func TestSizeTracksBuffer(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 3)
	if got := mustInvoke(t, in, "size", ch); got.Int() != 0 {
		t.Errorf("size of fresh channel = %d, want 0", got.Int())
	}
	mustInvoke(t, in, "send", ch, runtime.IntVal(1))
	mustInvoke(t, in, "send", ch, runtime.IntVal(2))
	if got := mustInvoke(t, in, "size", ch); got.Int() != 2 {
		t.Errorf("size after 2 sends = %d, want 2", got.Int())
	}
	mustInvoke(t, in, "recv", ch)
	if got := mustInvoke(t, in, "size", ch); got.Int() != 1 {
		t.Errorf("size after 1 recv = %d, want 1", got.Int())
	}
}

func TestSelectReturnsReadyValue(t *testing.T) {
	in := newLib(t)
	a := makeChan(t, in, 1)
	b := makeChan(t, in, 1)
	mustInvoke(t, in, "send", b, runtime.IntVal(99))
	chans := runtime.ListVal(parser.ChannelType(parser.PrimitiveType(parser.TypeInt)), []runtime.Value{a, b})
	got := mustInvoke(t, in, "select", chans)
	if got.Kind != runtime.KindInt || got.Int() != 99 {
		t.Errorf("select returned %+v, want int 99 from the ready channel", got)
	}
}

// TestSelectSkipsClosedChannel: a closed, drained channel in the set is dropped,
// and select still delivers from a live one.
func TestSelectSkipsClosedChannel(t *testing.T) {
	in := newLib(t)
	a := makeChan(t, in, 1)
	b := makeChan(t, in, 1)
	mustInvoke(t, in, "send", a, runtime.IntVal(7))
	mustInvoke(t, in, "close", b) // b is closed and empty
	chans := runtime.ListVal(parser.ChannelType(parser.PrimitiveType(parser.TypeInt)), []runtime.Value{b, a})
	got := mustInvoke(t, in, "select", chans)
	if got.Int() != 7 {
		t.Errorf("select over [closed b, live a] = %+v, want 7 from a", got)
	}
}

func TestSelectAllClosedErrors(t *testing.T) {
	in := newLib(t)
	a := makeChan(t, in, 0)
	b := makeChan(t, in, 0)
	mustInvoke(t, in, "close", a)
	mustInvoke(t, in, "close", b)
	chans := runtime.ListVal(parser.ChannelType(parser.PrimitiveType(parser.TypeInt)), []runtime.Value{a, b})
	wantErr(t, in, "select", "all channels are closed", chans)
}

func TestSelectArgumentErrors(t *testing.T) {
	in := newLib(t)
	// not a list
	wantErr(t, in, "select", "list of channel", runtime.IntVal(1))
	// empty list
	wantErr(t, in, "select", "empty", runtime.ListVal(parser.ChannelType(parser.PrimitiveType(parser.TypeInt)), nil))
	// a non-channel element
	bad := runtime.ListVal(parser.ChannelType(parser.PrimitiveType(parser.TypeInt)), []runtime.Value{runtime.IntVal(1)})
	wantErr(t, in, "select", "must be a channel", bad)
}

func TestCapacityValues(t *testing.T) {
	in := newLib(t)
	if got := mustInvoke(t, in, "capacity", makeChan(t, in, 0)); got.Int() != 0 {
		t.Errorf("capacity(make 0) = %d, want 0", got.Int())
	}
	if got := mustInvoke(t, in, "capacity", makeChan(t, in, 7)); got.Int() != 7 {
		t.Errorf("capacity(make 7) = %d, want 7", got.Int())
	}
}

// TestNonChannelArgument: every op that takes a channel rejects a non-channel.
func TestNonChannelArgument(t *testing.T) {
	in := newLib(t)
	notCh := runtime.IntVal(5)
	wantErr(t, in, "send", "must be a channel", notCh, runtime.IntVal(1))
	wantErr(t, in, "recv", "must be a channel", notCh)
	wantErr(t, in, "close", "must be a channel", notCh)
	wantErr(t, in, "size", "must be a channel", notCh)
	wantErr(t, in, "capacity", "must be a channel", notCh)
}

// TestUninitializedChannel: a KindChannel value with no state (never made) is a
// catchable error, not a nil-deref crash.
func TestUninitializedChannel(t *testing.T) {
	in := newLib(t)
	uninit := runtime.Value{Kind: runtime.KindChannel} // Chan == nil
	wantErr(t, in, "recv", "no state", uninit)
	wantErr(t, in, "send", "no state", uninit, runtime.IntVal(1))
	wantErr(t, in, "size", "no state", uninit)
	wantErr(t, in, "capacity", "no state", uninit)
	wantErr(t, in, "close", "no state", uninit)
}

// TestArityErrors: the fixed-arity ops reject wrong argument counts.
func TestArityErrors(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 1)
	wantErr(t, in, "send", "2 arguments", ch)        // missing value
	wantErr(t, in, "recv", "1 argument")             // no args
	wantErr(t, in, "close", "1 argument", ch, ch)    // too many
	wantErr(t, in, "size", "1 argument")             // no args
	wantErr(t, in, "capacity", "1 argument", ch, ch) // too many
	wantErr(t, in, "select", "1 argument")           // no args
}

// TestSendElementTypeCheck: once a channel is bound to `channel of T` (ElemTyp
// set), a send of the wrong kind fails at the send site; the right kind passes.
func TestSendElementTypeCheck(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 1)
	intT := parser.PrimitiveType(parser.TypeInt)
	ch.Chan().ElemTyp.Store(&intT)
	wantErr(t, in, "send", "must be int", ch, runtime.StringVal("nope"))
	mustInvoke(t, in, "send", ch, runtime.IntVal(1)) // right type is accepted
}

// TestSelectFanInStress drives select as a fan-in over several channels fed by
// concurrent senders, unbuffered and buffered, until every channel is closed.
// Every sent value must arrive exactly once: a lost wake-up would hang the test,
// and a select that consumed a value it did not return would lose it.
func TestSelectFanInStress(t *testing.T) {
	for _, capacity := range []int64{0, 1, 8} {
		in := newLib(t)
		const senders, perSender = 6, 300
		chans := make([]runtime.Value, senders)
		for i := range chans {
			chans[i] = makeChan(t, in, capacity)
		}
		sendFn := in.LookupNamespacedBuiltin("channel", "send")
		closeFn := in.LookupNamespacedBuiltin("channel", "close")
		for s := 0; s < senders; s++ {
			go func(s int) {
				for k := 0; k < perSender; k++ {
					if _, err := sendFn(runtime.BuiltinCtx{}, []runtime.Value{chans[s], runtime.IntVal(int64(s*perSender + k))}); err != nil {
						panic(err)
					}
				}
				if _, err := closeFn(runtime.BuiltinCtx{}, []runtime.Value{chans[s]}); err != nil {
					panic(err)
				}
			}(s)
		}
		list := runtime.GenericListVal(chans)
		seen := make(map[int64]bool)
		for {
			v, err := invoke(t, in, "select", list)
			if err != nil {
				if !strings.Contains(err.Error(), "all channels are closed") {
					t.Fatalf("capacity %d: select: %v", capacity, err)
				}
				break
			}
			if seen[v.Int()] {
				t.Fatalf("capacity %d: value %d received twice", capacity, v.Int())
			}
			seen[v.Int()] = true
		}
		if len(seen) != senders*perSender {
			t.Errorf("capacity %d: received %d values, want %d", capacity, len(seen), senders*perSender)
		}
	}
}

// TestSelectWakesOnLaterSend: a select blocked on empty channels is woken by a
// send that happens after it started waiting.
func TestSelectWakesOnLaterSend(t *testing.T) {
	in := newLib(t)
	a, b := makeChan(t, in, 0), makeChan(t, in, 0)
	got := make(chan runtime.Value, 1)
	go func() {
		v, err := invoke(t, in, "select", runtime.GenericListVal([]runtime.Value{a, b}))
		if err != nil {
			panic(err)
		}
		got <- v
	}()
	waitParked(t, "lib/channel.selectRecv")
	mustInvoke(t, in, "send", b, runtime.IntVal(7))
	select {
	case v := <-got:
		if v.Int() != 7 {
			t.Errorf("select returned %d, want 7", v.Int())
		}
	case <-time.After(testslow.Scale(5 * time.Second)):
		t.Fatal("select was not woken by a later send")
	}
}

// TestCloseWakesBlockedSender: closing a channel a sender is parked on makes the
// send fail with the catchable closed error. The Go channel is never closed under
// the sender (a data race `go test -race` reported, and a recover TinyGo may
// lack), and a receive after the close reports the channel closed.
func TestCloseWakesBlockedSender(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 0)
	errc := make(chan error, 1)
	go func() {
		_, err := invoke(t, in, "send", ch, runtime.IntVal(1))
		errc <- err
	}()
	waitParked(t, "(*ChannelState).Send")
	mustInvoke(t, in, "close", ch)
	select {
	case err := <-errc:
		if err == nil || !strings.Contains(err.Error(), "send on a closed channel") {
			t.Errorf("send error = %v, want send on a closed channel", err)
		}
	case <-time.After(testslow.Scale(5 * time.Second)):
		t.Fatal("blocked send was not woken by close")
	}
	wantErr(t, in, "recv", "closed", ch)
}

// TestSelectSameChannelTwice: a channel listed twice is received from once per
// value and dropped once closed.
func TestSelectSameChannelTwice(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 1)
	both := runtime.GenericListVal([]runtime.Value{ch, ch})
	mustInvoke(t, in, "send", ch, runtime.IntVal(3))
	if got := mustInvoke(t, in, "select", both); got.Int() != 3 {
		t.Errorf("select = %d, want 3", got.Int())
	}
	mustInvoke(t, in, "close", ch)
	wantErr(t, in, "select", "all channels are closed", both)
}
