// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"bufio"
	stdnet "net"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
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

// A readN that times out part-way through a frame leaves the stream where it
// was: the next read starts with the bytes the timed-out one had taken.
func TestReadNTimeoutKeepsPartialFrame(t *testing.T) {
	peer := pipeConn(t)
	go func() {
		_, _ = peer.Write([]byte("AB"))
		time.Sleep(300 * time.Millisecond)
		_, _ = peer.Write([]byte("CDEFGH"))
	}()
	conn := makeConn(1)
	if _, err := setReadDeadlineFn(interpreter.BuiltinCtx{}, []Value{conn, interpreter.IntVal(100)}); err != nil {
		t.Fatal(err)
	}
	if _, err := readNFn(interpreter.BuiltinCtx{}, []Value{conn, interpreter.IntVal(4)}); err == nil {
		t.Fatal("first readN should time out")
	}
	if _, err := setReadDeadlineFn(interpreter.BuiltinCtx{}, []Value{conn, interpreter.IntVal(0)}); err != nil {
		t.Fatal(err)
	}
	v, err := readNFn(interpreter.BuiltinCtx{}, []Value{conn, interpreter.IntVal(4)})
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
	if _, err := setIdleTimeoutFn(interpreter.BuiltinCtx{}, []Value{conn, interpreter.IntVal(5000)}); err != nil {
		t.Fatal(err)
	}
	go func() {
		if _, err := readNFn(interpreter.BuiltinCtx{}, []Value{conn, interpreter.IntVal(4)}); err != nil {
			result <- err
			return
		}
		_, err := readBytesFn(interpreter.BuiltinCtx{}, []Value{conn, interpreter.IntVal(10)})
		result <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if _, err := setReadDeadlineFn(interpreter.BuiltinCtx{}, []Value{conn, interpreter.IntVal(300)}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	_, _ = peer.Write([]byte("WXYZ"))
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("the second read should time out at the deadline set meanwhile")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the deadline set during the first read was wiped")
	}
}
