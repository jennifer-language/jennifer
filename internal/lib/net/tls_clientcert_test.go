// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"crypto/tls"
	"errors"
	stdnet "net"
	"strconv"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testca"
)

func clientCertOpts(caPEM, certPEM, keyPEM []byte) Value {
	return runtime.NamespacedStructVal(LibraryName, "TLSOptions", []runtime.StructField{
		{Name: "caCert", Value: runtime.BytesVal(caPEM)},
		{Name: "certPem", Value: runtime.BytesVal(certPEM)},
		{Name: "keyPem", Value: runtime.BytesVal(keyPEM)},
	})
}

// certServer answers "ok" to a client whose handshake passes cfg, and reports
// each accepted client's certificate name ("" for none).
func certServer(t *testing.T, cfg *tls.Config) (Value, <-chan string) {
	t.Helper()
	ResetForTest()
	ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	names := make(chan string, 8)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			tc := tls.Server(c, cfg)
			if tc.Handshake() == nil {
				name := ""
				if p := tc.ConnectionState().PeerCertificates; len(p) > 0 {
					name = p[0].Subject.CommonName
				}
				names <- name
				tc.Write([]byte("ok"))
			}
			tc.Close()
		}
	}()
	return runtime.StringVal("localhost:" + strconv.Itoa(portOf(ln.Addr()))), names
}

// readReply connects, over TLS at once or by startTLS, and reads the reply:
// in TLS 1.3 a refused certificate shows at the first read.
func readReply(addr, opts Value, start bool) (string, error) {
	var conn Value
	var err error
	if start {
		if conn, err = connectFn(ctx(), []Value{addr}); err == nil {
			_, err = startTLSFn(ctx(), []Value{conn, connectOpts(5000, false, opts)})
		}
	} else {
		conn, err = dialTLS(addr, opts)
	}
	if err != nil {
		return "", err
	}
	defer closeFn(ctx(), []Value{conn})
	b, err := readBytesFn(ctx(), []Value{conn, runtime.IntVal(2)})
	if err != nil {
		return "", err
	}
	return string(b.Bytes()), nil
}

// M33.31: a server that requires a client certificate is reached with one its
// CA issued, directly or through an intermediate, and with no other.
func TestClientCertificate(t *testing.T) {
	ca, stranger := testca.New(t, "root"), testca.New(t, "stranger")
	serverCert, serverKey := ca.Issue(t, "server")
	pair, err := tls.X509KeyPair(serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, key := ca.Issue(t, "client")
	subCert, subKey := ca.Intermediate(t, "sub").Issue(t, "deep client")
	badCert, badKey := stranger.Issue(t, "stranger's client")

	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		for _, start := range []bool{false, true} {
			name := tls.VersionName(version) + map[bool]string{false: " connect", true: " startTLS"}[start]
			addr, names := certServer(t, &tls.Config{
				Certificates: []tls.Certificate{pair}, MinVersion: version, MaxVersion: version,
				ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: ca.Pool(),
			})
			for want, opts := range map[string]Value{
				"client":      clientCertOpts(ca.PEM, cert, key),
				"deep client": clientCertOpts(ca.PEM, subCert, subKey),
			} {
				if got, err := readReply(addr, opts, start); err != nil || got != "ok" {
					t.Errorf("%s, %s: %q, %v", name, want, got, err)
				} else if n := <-names; n != want {
					t.Errorf("%s: the server saw %q, want %q", name, n, want)
				}
			}
			// The alert says what is wrong: none sent, or one it does not know.
			for want, opts := range map[string]Value{
				"certificate required": clientCertOpts(ca.PEM, nil, nil),
				"unknown certificate":  clientCertOpts(ca.PEM, badCert, badKey),
			} {
				if version == tls.VersionTLS12 && want == "certificate required" {
					want = "handshake failure" // 1.2 has no alert of its own for it
				}
				_, err := readReply(addr, opts, start)
				var sig *runtime.ErrorSignal
				if !errors.As(err, &sig) || !strings.Contains(err.Error(), "tls: ") {
					t.Errorf("%s: %v, want a net.NetError with %q", name, err, want)
					continue
				}
				fields := map[string]string{}
				for _, f := range sig.Value.Fields() {
					if f.Value.Kind == runtime.KindString {
						fields[f.Name] = f.Value.Str()
					}
				}
				if fields["kind"] != "net" || fields["reason"] != "tls" || !strings.Contains(fields["message"], want) {
					t.Errorf("%s: %v, want reason tls and %q", name, fields, want)
				}
			}
		}
	}
}

// A server that asks for none gets none, and the server is still verified.
func TestClientCertificateOnlyWhenAsked(t *testing.T) {
	ca := testca.New(t, "root")
	serverCert, serverKey := ca.Issue(t, "server")
	pair, err := tls.X509KeyPair(serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, key := ca.Issue(t, "client")
	addr, names := certServer(t, &tls.Config{Certificates: []tls.Certificate{pair}})
	if _, err := readReply(addr, clientCertOpts(ca.PEM, cert, key), false); err != nil {
		t.Fatal(err)
	}
	if n := <-names; n != "" {
		t.Errorf("the server saw %q, want no certificate", n)
	}
	if err := clientDial(addr, clientCertOpts(testca.New(t, "other").PEM, cert, key)); err == nil {
		t.Error("connected to a server its CA did not issue")
	}
}

// A pair that cannot work throws before the dial: nothing listens here.
func TestClientCertificateRefused(t *testing.T) {
	ResetForTest()
	ca := testca.New(t, "root")
	cert, key := ca.Issue(t, "client")
	_, otherKey := ca.Issue(t, "other")
	for want, opts := range map[string]Value{
		"set both certPem and keyPem":           clientCertOpts(nil, cert, nil),
		"both certPem and keyPem":               clientCertOpts(nil, nil, key),
		"private key does not match public key": clientCertOpts(nil, cert, otherKey),
		"TLSOptions.certPem must be bytes": runtime.NamespacedStructVal(LibraryName, "TLSOptions",
			[]runtime.StructField{{Name: "certPem", Value: runtime.StringVal("client.pem")}}),
	} {
		if err := clientDial(runtime.StringVal("localhost:1"), opts); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
}
