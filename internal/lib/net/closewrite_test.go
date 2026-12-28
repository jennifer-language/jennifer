// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"crypto/tls"
	"io"
	stdnet "net"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// halfCloseServer accepts one connection, reads it to its end and answers with
// what it read. It answers only once the client ended its sending direction.
func halfCloseServer(t *testing.T, l stdnet.Listener) {
	t.Helper()
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		b, _ := io.ReadAll(c)
		_, _ = c.Write(append([]byte("read "), b...))
	}()
}

// net.closeWrite ends the sending direction of a TCP and of a TLS connection
// (M33.16): the answer still arrives, a write after it fails.
func TestCloseWrite(t *testing.T) {
	cert, pool, _ := genCert(t)
	trust(t, pool)
	for _, useTLS := range []bool{false, true} {
		l, err := stdnet.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		_, port, _ := stdnet.SplitHostPort(l.Addr().String())
		addr := "localhost:" + port
		if useTLS {
			l = tls.NewListener(l, &tls.Config{Certificates: []tls.Certificate{cert}})
		}
		halfCloseServer(t, l)
		opts := runtime.NamespacedStructVal(LibraryName, "ConnectOptions", []runtime.StructField{
			{Name: "tls", Value: runtime.BoolVal(useTLS)}})
		c, err := connectFn(ctx(), []Value{runtime.StringVal(addr), opts})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writeBytesFn(ctx(), []Value{c, runtime.BytesVal([]byte("abc"))}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := closeWriteFn(ctx(), []Value{c}); err != nil {
				t.Fatalf("tls %t: %v", useTLS, err)
			}
		}
		if _, err := writeBytesFn(ctx(), []Value{c, runtime.BytesVal([]byte("d"))}); err == nil {
			t.Errorf("tls %t: a write after closeWrite succeeded", useTLS)
		}
		if _, err := setReadDeadlineFn(ctx(), []Value{c, runtime.IntVal(20000)}); err != nil {
			t.Fatal(err)
		}
		got, err := readAllFn(ctx(), []Value{c})
		if err != nil || string(got.Bytes()) != "read abc" {
			t.Errorf("tls %t: %q, %v", useTLS, got.Bytes(), err)
		}
		if _, err := closeWriteFn(ctx(), []Value{c}); err != nil {
			t.Errorf("tls %t: after the peer closed: %v", useTLS, err)
		}
		if _, err := closeFn(ctx(), []Value{c}); err != nil {
			t.Fatal(err)
		}
		_, err = closeWriteFn(ctx(), []Value{c})
		if err == nil || !strings.Contains(err.Error(), "is not open") {
			t.Errorf("tls %t: closeWrite on a closed handle: %v", useTLS, err)
		}
	}
	if _, err := closeWriteFn(ctx(), []Value{makeListener(1)}); err == nil || !strings.Contains(err.Error(), "must be a net.Conn") {
		t.Errorf("a listener: %v", err)
	}
}
