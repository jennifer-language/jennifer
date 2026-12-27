// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package testca mints certificates for TLS tests: a private CA, optionally an
// intermediate, and server and client certificates they issue. Import it from
// _test.go files only, so no binary carries it.
package testca

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"testing"
	"time"
)

// CA is an issuer. PEM is its certificate; Chain is what a certificate it
// issues is followed by, so that a verifier with the root alone accepts it.
type CA struct {
	PEM, Chain []byte
	cert       *x509.Certificate
	key        *ecdsa.PrivateKey
}

// New mints a root.
func New(t *testing.T, name string) *CA {
	t.Helper()
	return issueCA(t, name, nil)
}

// Intermediate mints a CA that ca issued.
func (ca *CA) Intermediate(t *testing.T, name string) *CA {
	t.Helper()
	sub := issueCA(t, name, ca)
	sub.Chain = append(append([]byte{}, sub.PEM...), ca.Chain...)
	return sub
}

// Pool holds the CA's certificate.
func (ca *CA) Pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(ca.cert)
	return p
}

// Issue mints a certificate for name, valid as a client's and as the server's
// at localhost, 127.0.0.1 and ::1; certPEM ends with ca.Chain.
func (ca *CA) Issue(t *testing.T, name string) (certPEM, keyPEM []byte) {
	t.Helper()
	key := newKey(t)
	tmpl := template(name)
	tmpl.KeyUsage = x509.KeyUsageDigitalSignature
	tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
	tmpl.DNSNames = []string{"localhost"}
	tmpl.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return append(encode("CERTIFICATE", der), ca.Chain...), encode("PRIVATE KEY", keyDER)
}

func issueCA(t *testing.T, name string, parent *CA) *CA {
	t.Helper()
	ca := &CA{key: newKey(t)}
	tmpl := template(name)
	tmpl.KeyUsage = x509.KeyUsageCertSign
	tmpl.IsCA, tmpl.BasicConstraintsValid = true, true
	issuer, signer := tmpl, ca.key
	if parent != nil {
		issuer, signer = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, &ca.key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	if ca.cert, err = x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	}
	ca.PEM = encode("CERTIFICATE", der)
	return ca
}

func template(name string) *x509.Certificate {
	return &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func encode(kind string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}
