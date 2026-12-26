// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	stdnet "net"
	"syscall"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// scriptConn yields data and then blocks until it is closed; a deadline has no
// effect on it, so a test decides what a cancelled read got.
type scriptConn struct {
	stdnet.Conn
	data io.Reader
}

func (c *scriptConn) Read(p []byte) (int, error)      { return c.data.Read(p) }
func (c *scriptConn) SetReadDeadline(time.Time) error { return nil }
func (c *scriptConn) Close() error                    { return nil }

func scripted(t *testing.T, data []byte) *connState {
	t.Helper()
	ResetForTest()
	t.Cleanup(ResetForTest)
	c := &scriptConn{data: bytes.NewReader(data)}
	s := &connState{c: c, r: bufio.NewReader(c)}
	connsMu.Lock()
	conns[1] = s
	connsMu.Unlock()
	return s
}

func cancelledCtx() runtime.BuiltinCtx {
	ts := &runtime.TaskState{}
	ts.RequestCancel()
	return runtime.BuiltinCtx{Cancel: ts}
}

// readRest reads the connection to its end, as another task would.
func readRest(t *testing.T) string {
	t.Helper()
	var out []byte
	for {
		v, err := readBytesFn(runtime.BuiltinCtx{}, []Value{makeConn(1), runtime.IntVal(1 << 20)})
		if err != nil {
			t.Fatal(err)
		}
		if len(v.Bytes()) == 0 {
			return string(out)
		}
		out = append(out, v.Bytes()...)
	}
}

// A cancelled readBytes leaves the bytes it had already taken in the stream.
func TestCancelledReadBytesKeepsBytes(t *testing.T) {
	cancelled := 0
	for i := 0; i < 50; i++ { // the watch may see the cancel only after the read
		scripted(t, []byte("0123456789"))
		v, err := readBytesFn(cancelledCtx(), []Value{makeConn(1), runtime.IntVal(4)})
		got := ""
		if err != nil {
			cancelled++
		} else {
			got = string(v.Bytes())
		}
		if got += readRest(t); got != "0123456789" {
			t.Fatalf("the stream reads %q after a cancelled read (%v)", got, err)
		}
	}
	if cancelled == 0 {
		t.Error("no read was cancelled")
	}
}

// Bytes put back twice stay complete and in order, also what the reader had not
// come to of the first lot.
func TestPushBackKeepsEarlierPending(t *testing.T) {
	s := scripted(t, []byte("tail"))
	want := make([]byte, 50000)
	for i := range want {
		want[i] = byte('a' + i%26)
	}
	s.pushBack(s.r, want)
	head := make([]byte, 10)
	if _, err := io.ReadFull(s.r, head); err != nil {
		t.Fatal(err)
	}
	s.pushBack(s.r, head)
	if got := readRest(t); got != string(want)+"tail" {
		t.Errorf("%d bytes left, want %d", len(got), len(want)+4)
	}
}

// A peer that reset a TLS connection does not make net.close throw.
func TestCloseTLSAfterReset(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	cert, _, _ := genCert(t)
	ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
		_, _ = tc.Write([]byte("hello"))
		_ = c.(*stdnet.TCPConn).SetLinger(0)
		_ = c.Close()
	}()
	raw, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	v, err := registerConn("test", raw, "")
	if err != nil {
		t.Fatal(err)
	}
	// Reads fail once the reset is in, and so does the close_notify.
	_ = raw.SetReadDeadline(time.Now().Add(testslow.Scale(5 * time.Second)))
	if _, err := io.Copy(io.Discard, raw); !errors.Is(err, syscall.ECONNRESET) {
		t.Skipf("no reset seen: %v", err)
	}
	if _, err := closeFn(runtime.BuiltinCtx{}, []Value{v}); err != nil {
		t.Errorf("net.close: %v", err)
	}
}

type failingClose struct{ stdnet.Conn }

func (failingClose) Close() error {
	return &stdnet.OpError{Op: "close", Net: "tcp", Err: syscall.EIO}
}

// What does fail in a close is a network error, not kind "runtime".
func TestCloseFailureKind(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	v, err := registerConn("test", failingClose{}, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = closeFn(runtime.BuiltinCtx{}, []Value{v})
	if kind, _, _, _, _ := runtime.ClassifyError(err); kind != "net" {
		t.Errorf("net.close: %v (kind %q), want kind net", err, kind)
	}
}

// net.close beside a startTLS in another task (a data race under -race).
func TestCloseDuringStartTLS(t *testing.T) {
	cert, _, _ := genCert(t)
	for i := 0; i < 5; i++ {
		ResetForTest()
		shaken := make(chan struct{})
		ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			_ = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}}).Handshake()
			close(shaken)
			_, _ = io.Copy(io.Discard, c)
		}()
		v, err := connectFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(ln.Addr().String())})
		if err != nil {
			t.Fatal(err)
		}
		upgraded := make(chan error, 1)
		go func() {
			_, err := startTLSFn(runtime.BuiltinCtx{}, []Value{v, connectOpts(0, false, tlsOpts(true, nil))})
			upgraded <- err
		}()
		// The client swaps its connection right after this. Nothing but the
		// conn's own lock may order that and the close, or the race detector
		// has nothing to see, so the test cannot wait for it.
		select {
		case <-shaken:
		case <-time.After(testslow.Scale(10 * time.Second)):
			t.Fatalf("no handshake; startTLS: %v", <-upgraded)
		}
		time.Sleep(time.Duration(i) * time.Millisecond)
		_, _ = closeFn(runtime.BuiltinCtx{}, []Value{v})
		<-upgraded // fails when the close came first
		_ = ln.Close()
	}
	ResetForTest()
}

func TestEscapeInvalid(t *testing.T) {
	for in, want := range map[string]string{
		"/run/ä.sock": "/run/ä.sock",
		"/pe\xff\xfe": `/pe\xff\xfe`,
		"a\xc3":       `a\xc3`,
		"\ufffd":      "\ufffd",
	} {
		if got := addrString(&stdnet.UnixAddr{Name: in, Net: "unixgram"}); got != want {
			t.Errorf("%q shows as %q, want %q", in, got, want)
		}
	}
}
