// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package channellib

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	timelib "jennifer-lang.dev/jennifer/internal/lib/time"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// TestRecvTimeoutReturnsAWaitingValue: a value already in the channel comes
// back at once, even with ms 0 (a poll).
func TestRecvTimeoutReturnsAWaitingValue(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 2)
	mustInvoke(t, in, "send", ch, runtime.IntVal(5))
	mustInvoke(t, in, "send", ch, runtime.IntVal(6))
	if v := mustInvoke(t, in, "recvTimeout", ch, runtime.IntVal(0)); v.Int() != 5 {
		t.Errorf("recvTimeout(ch, 0) = %d, want 5", v.Int())
	}
	if v := mustInvoke(t, in, "recvTimeout", ch, runtime.IntVal(1000)); v.Int() != 6 {
		t.Errorf("recvTimeout(ch, 1000) = %d, want 6", v.Int())
	}
}

// TestRecvTimeoutTimesOut: an empty channel throws after about ms (its kind,
// "timeout", is checked in TestRecvTimeoutInAProgram), and takes nothing: a value sent afterwards is still there.
func TestRecvTimeoutTimesOut(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 1)
	start := time.Now()
	_, err := invoke(t, in, "recvTimeout", ch, runtime.IntVal(80))
	took := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "channel.recvTimeout: timed out after 80 ms") {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if took < 80*time.Millisecond || took > testslow.Scale(2*time.Second) {
		t.Errorf("took %v, want about 80 ms", took)
	}
	_, err = invoke(t, in, "recvTimeout", ch, runtime.IntVal(0))
	if err == nil || !strings.Contains(err.Error(), "timed out after 0 ms") {
		t.Errorf("poll of an empty channel: err = %v, want a timeout", err)
	}
	mustInvoke(t, in, "send", ch, runtime.IntVal(9))
	if v := mustInvoke(t, in, "recv", ch); v.Int() != 9 {
		t.Errorf("recv after the timeout = %d, want 9", v.Int())
	}
}

// TestRecvTimeoutWakesOnLaterSend: a waiting recvTimeout gets a value sent
// before its deadline, on an unbuffered channel too.
func TestRecvTimeoutWakesOnLaterSend(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 0)
	type res struct {
		v   runtime.Value
		err error
	}
	got := make(chan res, 1)
	ms := testslow.Scale(5 * time.Second).Milliseconds()
	go func() {
		v, err := recvTimeoutFn(runtime.BuiltinCtx{}, []runtime.Value{ch, runtime.IntVal(ms)})
		got <- res{v, err}
	}()
	waitParked(t, "lib/channel.recvTimeoutFn")
	mustInvoke(t, in, "send", ch, runtime.IntVal(7))
	if r := <-got; r.err != nil || r.v.Int() != 7 {
		t.Errorf("recvTimeout = %v, %v, want 7", r.v, r.err)
	}
}

// TestRecvTimeoutClosedAndArguments: a closed channel drains, then throws as
// recv does; a bad ms or argument count is refused.
func TestRecvTimeoutClosedAndArguments(t *testing.T) {
	in := newLib(t)
	ch := makeChan(t, in, 1)
	mustInvoke(t, in, "send", ch, runtime.IntVal(1))
	mustInvoke(t, in, "close", ch)
	if v := mustInvoke(t, in, "recvTimeout", ch, runtime.IntVal(10)); v.Int() != 1 {
		t.Errorf("recvTimeout on a closed channel with a value = %d, want 1", v.Int())
	}
	wantErr(t, in, "recvTimeout", "receive on a closed channel", ch, runtime.IntVal(10))
	open := makeChan(t, in, 1)
	wantErr(t, in, "recvTimeout", "ms must be 0 to", open, runtime.IntVal(-1))
	wantErr(t, in, "recvTimeout", "ms must be int", open, runtime.StringVal("1"))
	wantErr(t, in, "recvTimeout", "2 arguments", open)
	wantErr(t, in, "recvTimeout", "must be a channel", runtime.IntVal(1), runtime.IntVal(1))
}

// TestRecvTimeoutInAProgram: the error is catchable with kind "timeout", and
// task.cancel wakes a task waiting in recvTimeout at once.
func TestRecvTimeoutInAProgram(t *testing.T) {
	prog, err := parser.Parse(`use channel; use io; use task; use time;
def ch as channel of int init channel.make(1);
try { channel.recvTimeout($ch, 20); } catch (e) { io.printf("%s;", $e.kind); }
def ready as channel of int init channel.make(1);
def waiter as task of string init spawn {
    channel.send($ready, 1);
    try { channel.recvTimeout($ch, 60000); } catch (e) { return $e.message; }
    return "returned";
};
channel.recv($ready);
def t0 as time.Time init time.now();
task.cancel($waiter);
io.printf("%s;", task.wait($waiter));
io.printf("%v", time.milliseconds(time.sub(time.now(), $t0)) < ` + fmt.Sprint(testslow.Scale(time.Second).Milliseconds()) + `);`)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	tasklib.Install(in)
	timelib.Install(in)
	Install(in)
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v (out=%q)", err, buf.String())
	}
	if want := "timeout;task cancelled;true"; buf.String() != want {
		t.Errorf("got %q, want %q", buf.String(), want)
	}
}

// TestClosedChannelKind: a send on a closed channel and a receive from a
// closed, drained one (recv, recvTimeout, select) throw kind "closed".
func TestClosedChannelKind(t *testing.T) {
	prog, err := parser.Parse(`use channel; use io;
def ch as channel of int init channel.make(1);
channel.close($ch);
try { channel.send($ch, 1); } catch (e) { io.printf("%s;", $e.kind); }
try { channel.recv($ch); } catch (e) { io.printf("%s;", $e.kind); }
try { channel.recvTimeout($ch, 10); } catch (e) { io.printf("%s;", $e.kind); }
try { channel.select([$ch]); } catch (e) { io.printf("%s", $e.kind); }`)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	Install(in)
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v (out=%q)", err, buf.String())
	}
	if want := "closed;closed;closed;closed"; buf.String() != want {
		t.Errorf("got %q, want %q", buf.String(), want)
	}
}
