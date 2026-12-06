// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// M30.43: an httpd TLS server negotiates the hybrid post-quantum key exchange
// X25519MLKEM768 with a default Go client (Go's default, kept because the
// server's tls.Config sets no CurvePreferences). A change that drops it fails
// here.
func TestTLSServerNegotiatesX25519MLKEM768(t *testing.T) {
	ResetForTest()
	certPEM, keyPEM := selfSignedPEM(t)
	srv, err := listenWithFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), runtime.NamespacedStructVal(LibraryName, "Options", []runtime.StructField{
		{Name: "certPem", Value: runtime.BytesVal(certPEM)},
		{Name: "keyPem", Value: runtime.BytesVal(keyPEM)},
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

// An httpd TLS server takes an ML-DSA certificate and key (PKIX / PKCS#8 PEM,
// the key seed-only, as Go's crypto/x509 reads it) and signs the TLS 1.3
// handshake with ML-DSA: with the hybrid key exchange, a fully post-quantum
// connection. Documented in httpd.md.
func TestTLSServerMLDSACertificate(t *testing.T) {
	ResetForTest()
	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	pk8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk8})
	srv, err := listenWithFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), runtime.NamespacedStructVal(LibraryName, "Options", []runtime.StructField{
		{Name: "certPem", Value: runtime.BytesVal(certPEM)},
		{Name: "keyPem", Value: runtime.BytesVal(keyPEM)},
	})})
	if err != nil {
		t.Fatalf("listenWith an ML-DSA certificate: %v", err)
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
	st := c.ConnectionState()
	if st.CurveID != tls.X25519MLKEM768 {
		t.Errorf("negotiated key exchange %v, want X25519MLKEM768", st.CurveID)
	}
	if _, ok := st.PeerCertificates[0].PublicKey.(*mldsa.PublicKey); !ok {
		t.Errorf("peer certificate key %T, want *mldsa.PublicKey", st.PeerCertificates[0].PublicKey)
	}
}
