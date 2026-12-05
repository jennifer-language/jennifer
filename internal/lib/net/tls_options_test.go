// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"crypto/tls"
	"strconv"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// tlsOptsWith builds a net.TLSOptions with minVersion / keyExchange.
func tlsOptsWith(minVersion, keyExchange string) Value {
	return interpreter.NamespacedStructVal(LibraryName, "TLSOptions", []interpreter.StructField{
		{Name: "skipVerify", Value: interpreter.BoolVal(false)},
		{Name: "caCert", Value: interpreter.BytesVal(nil)},
		{Name: "minVersion", Value: interpreter.StringVal(minVersion)},
		{Name: "keyExchange", Value: interpreter.StringVal(keyExchange)},
	})
}

// goTLSServer starts a one-shot Go TLS server with cfg's limits (the test
// certificate added) and returns its "localhost:port" address and a channel
// with the negotiated state (Version 0 = handshake failed).
func goTLSServer(t *testing.T, cfg *tls.Config) (Value, <-chan tls.ConnectionState) {
	t.Helper()
	ResetForTest()
	cert, pool, _ := genCert(t)
	trust(t, pool)
	cfg.Certificates = []tls.Certificate{cert}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	out := make(chan tls.ConnectionState, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			out <- tls.ConnectionState{}
			return
		}
		defer c.Close()
		tc := c.(*tls.Conn)
		if err := tc.Handshake(); err != nil {
			out <- tls.ConnectionState{}
			return
		}
		out <- tc.ConnectionState()
	}()
	return interpreter.StringVal("localhost:" + strconv.Itoa(portOf(ln.Addr()))), out
}

// clientDial runs connectTLS with opts against addr and closes the result.
func clientDial(addr, opts Value) error {
	conn, err := connectTLSFn(ctx(), []Value{addr, opts})
	if err == nil {
		closeFn(ctx(), []Value{conn})
	}
	return err
}

// M30.45: minVersion "1.3" refuses a server capped at TLS 1.2.
func TestClientTLSMinVersion(t *testing.T) {
	addr, st := goTLSServer(t, &tls.Config{MaxVersion: tls.VersionTLS12})
	if err := clientDial(addr, tlsOptsWith("1.3", "")); err == nil {
		t.Error(`minVersion "1.3" connected to a TLS 1.2 server`)
	}
	<-st
	addr, st = goTLSServer(t, &tls.Config{MaxVersion: tls.VersionTLS12})
	if err := clientDial(addr, tlsOptsWith("1.2", "")); err != nil {
		t.Errorf(`minVersion "1.2" refused a TLS 1.2 server: %v`, err)
	}
	if s := <-st; s.Version != tls.VersionTLS12 {
		t.Errorf("version %x, want TLS 1.2", s.Version)
	}
}

// M30.45: keyExchange "hybrid" refuses a classical-only server and takes
// X25519MLKEM768; "classical" negotiates X25519 with a server offering both.
func TestClientTLSKeyExchange(t *testing.T) {
	addr, st := goTLSServer(t, &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519}})
	if err := clientDial(addr, tlsOptsWith("", "hybrid")); err == nil {
		t.Error(`keyExchange "hybrid" connected to an X25519-only server`)
	}
	<-st

	addr, st = goTLSServer(t, &tls.Config{})
	if err := clientDial(addr, tlsOptsWith("", "hybrid")); err != nil {
		t.Errorf(`keyExchange "hybrid": %v`, err)
	}
	if s := <-st; s.CurveID != tls.X25519MLKEM768 {
		t.Errorf(`keyExchange "hybrid": curve %v`, s.CurveID)
	}

	addr, st = goTLSServer(t, &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519MLKEM768, tls.X25519}})
	if err := clientDial(addr, tlsOptsWith("", "classical")); err != nil {
		t.Errorf(`keyExchange "classical": %v`, err)
	}
	if s := <-st; s.CurveID != tls.X25519 {
		t.Errorf(`keyExchange "classical": curve %v, want X25519`, s.CurveID)
	}
}

// M30.45: bad values throw before any dial, in every call taking a
// net.TLSOptions.
func TestClientTLSOptionErrors(t *testing.T) {
	ResetForTest()
	addr := interpreter.StringVal("localhost:1")
	cases := []struct {
		opts Value
		want string
	}{
		{tlsOptsWith("1.1", ""), `net.connectTLS: net.TLSOptions.minVersion must be "1.2" or "1.3", got "1.1"`},
		{tlsOptsWith("", "pq"), `net.connectTLS: net.TLSOptions.keyExchange must be "default", "hybrid" or "classical", got "pq"`},
		{tlsOptsWith("1.2", "hybrid"), `keyExchange "hybrid" needs TLS 1.3`},
		{interpreter.NamespacedStructVal(LibraryName, "TLSOptions", []interpreter.StructField{
			{Name: "keyExchange", Value: interpreter.IntVal(1)},
		}), `net.TLSOptions.keyExchange must be string`},
	}
	for _, c := range cases {
		err := clientDial(addr, c.opts)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("connectTLS: error %v, want %q", err, c.want)
		}
	}
	_, err := connectWithFn(ctx(), []Value{addr, connectOpts(1000, true, tlsOptsWith("1.4", ""))})
	if err == nil || !strings.Contains(err.Error(), `net.connectWith: net.TLSOptions.minVersion must be`) {
		t.Errorf("connectWith: %v", err)
	}
}
