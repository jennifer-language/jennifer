// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"crypto/tls"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// M30.43: an httpd TLS server negotiates the hybrid post-quantum key exchange
// X25519MLKEM768 with a default Go client (Go's default, kept because the
// server's tls.Config sets no CurvePreferences). A change that drops it fails
// here.
func TestTLSServerNegotiatesX25519MLKEM768(t *testing.T) {
	ResetForTest()
	certPEM, keyPEM := selfSignedPEM(t)
	srv, err := listenWithFn(noCtx, []Value{interpreter.StringVal("127.0.0.1:0"), interpreter.NamespacedStructVal(LibraryName, "Options", []interpreter.StructField{
		{Name: "certPem", Value: interpreter.BytesVal(certPEM)},
		{Name: "keyPem", Value: interpreter.BytesVal(keyPEM)},
	})})
	if err != nil {
		t.Fatalf("listenWith TLS: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srv})
	addr, err := addressFn(noCtx, []Value{srv})
	if err != nil {
		t.Fatal(err)
	}
	c, err := tls.Dial("tcp", addr.Str(), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("TLS handshake: %v", err)
	}
	defer c.Close()
	if got := c.ConnectionState().CurveID; got != tls.X25519MLKEM768 {
		t.Errorf("negotiated key exchange %v, want X25519MLKEM768", got)
	}
}
