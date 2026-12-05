// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"crypto/tls"
	"strconv"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// M30.43: net.connectTLS offers the hybrid post-quantum key exchange
// X25519MLKEM768 and a default Go server picks it (Go's default, kept because
// clientTLSConfig sets no CurvePreferences). A change that drops it fails here.
func TestConnectTLSNegotiatesX25519MLKEM768(t *testing.T) {
	ResetForTest()
	cert, pool, _ := genCert(t)
	trust(t, pool)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	curve := make(chan tls.CurveID, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			curve <- 0
			return
		}
		defer c.Close()
		tc := c.(*tls.Conn)
		if err := tc.Handshake(); err != nil {
			curve <- 0
			return
		}
		curve <- tc.ConnectionState().CurveID
	}()
	conn, err := connectTLSFn(ctx(), []Value{interpreter.StringVal("localhost:" + strconv.Itoa(portOf(ln.Addr())))})
	if err != nil {
		t.Fatalf("connectTLS: %v", err)
	}
	defer closeFn(ctx(), []Value{conn})
	if got := <-curve; got != tls.X25519MLKEM768 {
		t.Errorf("negotiated key exchange %v, want X25519MLKEM768", got)
	}
}
