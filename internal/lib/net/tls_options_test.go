// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"crypto/tls"
	"strconv"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// tlsOptsWith builds a net.TLSOptions with minVersion / keyExchange.
func tlsOptsWith(minVersion, keyExchange string) Value {
	return runtime.NamespacedStructVal(LibraryName, "TLSOptions", []runtime.StructField{
		{Name: "skipVerify", Value: runtime.BoolVal(false)},
		{Name: "caCert", Value: runtime.BytesVal(nil)},
		{Name: "minVersion", Value: runtime.StringVal(minVersion)},
		{Name: "keyExchange", Value: runtime.StringVal(keyExchange)},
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
	return runtime.StringVal("localhost:" + strconv.Itoa(portOf(ln.Addr()))), out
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
	if err := clientDial(addr, tlsOptsWith("1.3", "default")); err == nil {
		t.Error(`minVersion "1.3" connected to a TLS 1.2 server`)
	}
	<-st
	addr, st = goTLSServer(t, &tls.Config{MaxVersion: tls.VersionTLS12})
	if err := clientDial(addr, tlsOptsWith("1.2", "default")); err != nil {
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
	if err := clientDial(addr, tlsOptsWith("auto", "hybrid")); err == nil {
		t.Error(`keyExchange "hybrid" connected to an X25519-only server`)
	}
	<-st

	addr, st = goTLSServer(t, &tls.Config{})
	if err := clientDial(addr, tlsOptsWith("auto", "hybrid")); err != nil {
		t.Errorf(`keyExchange "hybrid": %v`, err)
	}
	if s := <-st; s.CurveID != tls.X25519MLKEM768 {
		t.Errorf(`keyExchange "hybrid": curve %v`, s.CurveID)
	}

	addr, st = goTLSServer(t, &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519MLKEM768, tls.X25519}})
	if err := clientDial(addr, tlsOptsWith("auto", "classical")); err != nil {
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
	addr := runtime.StringVal("localhost:1")
	cases := []struct {
		opts Value
		want string
	}{
		{tlsOptsWith("1.1", "default"), `net.connectTLS: net.TLSOptions.minVersion must be "auto", "1.2" or "1.3", got "1.1"`},
		{tlsOptsWith("", "default"), `net.connectTLS: net.TLSOptions.minVersion must be "auto", "1.2" or "1.3", got ""`},
		{tlsOptsWith("auto", ""), `net.connectTLS: net.TLSOptions.keyExchange must be "default", "hybrid" or "classical", got ""`},
		{tlsOptsWith("auto", "pq"), `net.connectTLS: net.TLSOptions.keyExchange must be "default", "hybrid" or "classical", got "pq"`},
		{tlsOptsWith("1.2", "hybrid"), `keyExchange "hybrid" needs TLS 1.3`},
		{runtime.NamespacedStructVal(LibraryName, "TLSOptions", []runtime.StructField{
			{Name: "keyExchange", Value: runtime.IntVal(1)},
		}), `net.TLSOptions.keyExchange must be string`},
	}
	for _, c := range cases {
		err := clientDial(addr, c.opts)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("connectTLS: error %v, want %q", err, c.want)
		}
	}
	_, err := connectWithFn(ctx(), []Value{addr, connectOpts(1000, true, tlsOptsWith("1.4", "default"))})
	if err == nil || !strings.Contains(err.Error(), `net.connectWith: net.TLSOptions.minVersion must be`) {
		t.Errorf("connectWith: %v", err)
	}
}

// M32.12: minVersion "auto" is a TLS 1.2 floor, 1.3 with keyExchange
// "hybrid"; a TLSOptions without the fields, and no options at all, read as
// "auto" / "default".
func TestClientTLSAutoMinVersion(t *testing.T) {
	cases := []struct {
		name string
		args []Value
		want uint16
	}{
		{"auto default", []Value{tlsOptsWith("auto", "default")}, tls.VersionTLS12},
		{"auto hybrid", []Value{tlsOptsWith("auto", "hybrid")}, tls.VersionTLS13},
		{"auto classical", []Value{tlsOptsWith("auto", "classical")}, tls.VersionTLS12},
		{"fields left out", []Value{runtime.NamespacedStructVal(LibraryName, "TLSOptions", nil)}, tls.VersionTLS12},
		{"no options", nil, tls.VersionTLS12},
	}
	for _, c := range cases {
		set, err := tlsOptions("net.connectTLS", c.args, 0)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		cfg, err := clientTLSConfig("net.connectTLS", "localhost", set)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.MinVersion != c.want {
			t.Errorf("%s: MinVersion %x, want %x", c.name, cfg.MinVersion, c.want)
		}
	}
}
