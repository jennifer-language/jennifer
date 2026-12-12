// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"bufio"
	stdnet "net"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// pipeConn registers one end of a net.Pipe as connection 1.
func pipeConn(t *testing.T) (peer stdnet.Conn) {
	t.Helper()
	ResetForTest()
	t.Cleanup(ResetForTest)
	a, b := stdnet.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	s := &connState{c: a, r: bufio.NewReader(a)}
	connsMu.Lock()
	conns[1] = s
	connsMu.Unlock()
	return b
}

// waitParkedIn waits until a goroutine the test started is parked in fn; the
// scaled deadline is only a failure bound.
func waitParkedIn(t *testing.T, fn string) {
	t.Helper()
	deadline := time.Now().Add(testslow.Scale(10 * time.Second))
	for {
		buf := make([]byte, 1<<20)
		buf = buf[:goruntime.Stack(buf, true)]
		for _, g := range strings.Split(string(buf), "\n\n") {
			header, frames, _ := strings.Cut(g, "\n")
			if !strings.Contains(header, "[running") && !strings.Contains(header, "[runnable") && strings.Contains(frames, "."+fn+"(") &&
				strings.Contains(frames, "."+t.Name()+" in goroutine") {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no goroutine parked in %s", fn)
		}
		time.Sleep(time.Millisecond)
	}
}

// A readN that times out part-way through a frame leaves the stream where it
// was: the next read starts with the bytes the timed-out one had taken.
func TestReadNTimeoutKeepsPartialFrame(t *testing.T) {
	peer := pipeConn(t)
	timedOut := make(chan struct{})
	go func() {
		_, _ = peer.Write([]byte("AB"))
		<-timedOut
		_, _ = peer.Write([]byte("CDEFGH"))
	}()
	conn := makeConn(1)
	if _, err := setReadDeadlineFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(100)}); err != nil {
		t.Fatal(err)
	}
	_, err := readNFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(4)})
	close(timedOut)
	if err == nil {
		t.Fatal("first readN should time out")
	}
	if _, err := setReadDeadlineFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(0)}); err != nil {
		t.Fatal(err)
	}
	v, err := readNFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(4)})
	if err != nil || string(v.Bytes()) != "ABCD" {
		t.Fatalf("second readN = %q, %v; want ABCD", v.Bytes(), err)
	}
}

// A read deadline set while another read is in flight survives that read's
// own deadline restore: the restore reads the deadline when it runs.
func TestDeadlineSetDuringReadSurvives(t *testing.T) {
	peer := pipeConn(t)
	conn := makeConn(1)
	result := make(chan error, 1)
	// An idle timeout makes readN arm (and then restore) its own deadline.
	if _, err := setIdleTimeoutFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(5000)}); err != nil {
		t.Fatal(err)
	}
	go func() {
		if _, err := readNFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(4)}); err != nil {
			result <- err
			return
		}
		_, err := readBytesFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(10)})
		result <- err
	}()
	waitParkedIn(t, "readNFn")
	if _, err := setReadDeadlineFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(300)}); err != nil {
		t.Fatal(err)
	}
	_, _ = peer.Write([]byte("WXYZ"))
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("the second read should time out at the deadline set meanwhile")
		}
	case <-time.After(testslow.Scale(3 * time.Second)):
		t.Fatal("the deadline set during the first read was wiped")
	}
}
