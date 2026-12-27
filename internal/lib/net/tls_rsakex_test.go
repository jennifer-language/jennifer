// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	stdnet "net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// rsaKexOpts is a net.TLSOptions with allowInsecureRsaKeyExchange and fields.
func rsaKexOpts(fields ...runtime.StructField) Value {
	return runtime.NamespacedStructVal(LibraryName, "TLSOptions",
		append(fields, runtime.StructField{Name: "allowInsecureRsaKeyExchange", Value: runtime.BoolVal(true)}))
}

// rsaServer serves TLS 1.2 with an RSA certificate, trusted when trusted is
// set, and the given suites. Each handshake's state and the suites its client
// offered are sent on the channels; a failed one gives the zero state.
func rsaServer(t *testing.T, trusted bool, suites ...uint16) (Value, <-chan tls.ConnectionState, <-chan []uint16) {
	t.Helper()
	ResetForTest()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"localhost"},
		IsCA:         true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if trusted {
		leaf, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		pool.AddCert(leaf)
	}
	trust(t, pool)
	states, offers := make(chan tls.ConnectionState, 4), make(chan []uint16, 4)
	ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	cfg := &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MaxVersion:   tls.VersionTLS12,
		CipherSuites: suites,
		GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			offers <- slices.Clone(h.CipherSuites)
			return nil, nil
		},
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			tc := tls.Server(c, cfg)
			if tc.Handshake() != nil {
				states <- tls.ConnectionState{}
			} else {
				states <- tc.ConnectionState()
			}
			tc.Close()
		}
	}()
	return runtime.StringVal("localhost:" + strconv.Itoa(portOf(ln.Addr()))), states, offers
}

// M33.29: a server with RSA key exchange only is refused by default and
// reached with allowInsecureRsaKeyExchange, in connect and startTLS.
func TestRSAKeyExchange(t *testing.T) {
	addr, states, offers := rsaServer(t, true, tls.TLS_RSA_WITH_AES_256_GCM_SHA384)
	err := clientDial(addr, tlsOptsWith("auto", "default"))
	if err == nil || !strings.Contains(err.Error(), "handshake failure") {
		t.Errorf("default options: %v, want a handshake failure", err)
	}
	<-states
	plain := <-offers

	for _, opts := range []Value{rsaKexOpts(),
		rsaKexOpts(runtime.StructField{Name: "keyExchange", Value: runtime.StringVal("classical")}),
		rsaKexOpts(runtime.StructField{Name: "minVersion", Value: runtime.StringVal("1.2")})} {
		if err := clientDial(addr, opts); err != nil {
			t.Fatalf("with the option: %v", err)
		}
		if s := <-states; s.CipherSuite != tls.TLS_RSA_WITH_AES_256_GCM_SHA384 {
			t.Errorf("suite %s", tls.CipherSuiteName(s.CipherSuite))
		}
		// Go's own offer, unchanged, with the two suites after its TLS 1.2 ones.
		added := slices.DeleteFunc(<-offers, func(id uint16) bool { return slices.Contains(plain, id) })
		if !slices.Equal(added, []uint16{tls.TLS_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_RSA_WITH_AES_256_GCM_SHA384}) {
			t.Errorf("the option added %x", added)
		}
	}

	conn, err := connectFn(ctx(), []Value{addr})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := startTLSFn(ctx(), []Value{conn, connectOpts(5000, false, rsaKexOpts())}); err != nil {
		t.Errorf("startTLS: %v", err)
	}
	closeFn(ctx(), []Value{conn})
}

// A server that also has ECDHE gets it, and the option does not touch
// certificate checks.
func TestRSAKeyExchangeIsLastAndVerified(t *testing.T) {
	addr, states, _ := rsaServer(t, true, tls.TLS_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256)
	if err := clientDial(addr, rsaKexOpts()); err != nil {
		t.Fatal(err)
	}
	if s := <-states; s.CipherSuite != tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256 {
		t.Errorf("suite %s, want ECDHE", tls.CipherSuiteName(s.CipherSuite))
	}

	addr, _, _ = rsaServer(t, false, tls.TLS_RSA_WITH_AES_256_GCM_SHA384)
	if err := clientDial(addr, rsaKexOpts()); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("an untrusted certificate: %v, want a certificate error", err)
	}

	// CBC stays out.
	addr, _, _ = rsaServer(t, true, tls.TLS_RSA_WITH_AES_128_CBC_SHA, tls.TLS_RSA_WITH_AES_128_CBC_SHA256)
	if err := clientDial(addr, rsaKexOpts()); err == nil {
		t.Error("connected with a CBC suite")
	}
}

// The option needs TLS 1.2: with a floor of 1.3 it throws before the dial.
func TestRSAKeyExchangeNeedsTLS12(t *testing.T) {
	ResetForTest()
	addr := runtime.StringVal("localhost:1")
	for _, f := range []runtime.StructField{
		{Name: "minVersion", Value: runtime.StringVal("1.3")},
		{Name: "keyExchange", Value: runtime.StringVal("hybrid")},
	} {
		err := clientDial(addr, rsaKexOpts(f))
		if err == nil || !strings.Contains(err.Error(), "net.connect: net.TLSOptions.allowInsecureRsaKeyExchange needs TLS 1.2") {
			t.Errorf("%s: %v", f.Name, err)
		}
	}
	bad := runtime.NamespacedStructVal(LibraryName, "TLSOptions", []runtime.StructField{
		{Name: "allowInsecureRsaKeyExchange", Value: runtime.IntVal(1)}})
	if err := clientDial(addr, bad); err == nil || !strings.Contains(err.Error(), "allowInsecureRsaKeyExchange must be bool") {
		t.Errorf("an int: %v", err)
	}
}
