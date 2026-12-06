// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package cryptolib

// PEM forms of the raw keys (M30.51): privateKeyPem / publicKeyPem and back,
// and crypto.csr signed with an Ed25519 or ML-DSA key.

import (
	"bytes"
	"crypto/mldsa"
	"crypto/x509"
	"encoding/pem"
	"testing"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func TestKeyPemRoundTrip(t *testing.T) {
	for _, algo := range []string{"ed25519", "x25519", "mldsa44", "mldsa65", "mldsa87"} {
		kp := opCall(t, keypairFn, opStr(algo))
		pub, priv := opField(kp, "public"), opField(kp, "private")
		privPem := opCall(t, privateKeyPemFn, opStr(algo), opBytes(priv)).Bytes()
		pubPem := opCall(t, publicKeyPemFn, opStr(algo), opBytes(pub)).Bytes()

		// Go's crypto/x509 reads both, the private key as the same key.
		b, _ := pem.Decode(privPem)
		if b == nil || b.Type != "PRIVATE KEY" {
			t.Fatalf("%s: private PEM block %v", algo, b)
		}
		if _, err := x509.ParsePKCS8PrivateKey(b.Bytes); err != nil {
			t.Errorf("%s: crypto/x509 cannot parse the private key: %v", algo, err)
		}
		b, _ = pem.Decode(pubPem)
		if b == nil || b.Type != "PUBLIC KEY" {
			t.Fatalf("%s: public PEM block %v", algo, b)
		}
		if _, err := x509.ParsePKIXPublicKey(b.Bytes); err != nil {
			t.Errorf("%s: crypto/x509 cannot parse the public key: %v", algo, err)
		}

		if got := opCall(t, privateKeyFromPemFn, opStr(algo), opBytes(privPem)).Bytes(); !bytes.Equal(got, priv) {
			t.Errorf("%s: privateKeyFromPem(privateKeyPem(k)) != k", algo)
		}
		if got := opCall(t, publicKeyFromPemFn, opStr(algo), opBytes(pubPem)).Bytes(); !bytes.Equal(got, pub) {
			t.Errorf("%s: publicKeyFromPem(publicKeyPem(k)) != k", algo)
		}
	}
}

// An ML-DSA private key is written seed-only: the form Go's TLS reads (a key
// with the expanded form too is refused there).
func TestMLDSAPemSeedOnly(t *testing.T) {
	kp := opCall(t, keypairFn, opStr("mldsa65"))
	b, _ := pem.Decode(opCall(t, privateKeyPemFn, opStr("mldsa65"), opBytes(opField(kp, "private"))).Bytes())
	if len(b.Bytes) > 64 {
		t.Errorf("PKCS#8 is %d bytes, want the seed-only form (about 54)", len(b.Bytes))
	}
}

func TestKeyPemErrors(t *testing.T) {
	ed := opCall(t, keypairFn, opStr("ed25519"))
	edPriv := opCall(t, privateKeyPemFn, opStr("ed25519"), opBytes(opField(ed, "private"))).Bytes()
	edPub := opCall(t, publicKeyPemFn, opStr("ed25519"), opBytes(opField(ed, "public"))).Bytes()
	d44 := opCall(t, keypairFn, opStr("mldsa44"))
	d44Priv := opCall(t, privateKeyPemFn, opStr("mldsa44"), opBytes(opField(d44, "private"))).Bytes()
	rsa := opCall(t, keypairFn, opStr("rsa2048"))

	opErr(t, "PEM already", privateKeyPemFn, opStr("rsa2048"), opBytes([]byte("x")))
	opErr(t, "unknown algorithm", publicKeyPemFn, opStr("mlkem768"), opBytes([]byte("x")))
	for name, c := range map[string]struct {
		fn   opFn
		args []runtime.Value
		kind string
	}{
		"short ed25519 private": {privateKeyPemFn, []runtime.Value{opStr("ed25519"), opBytes(make([]byte, 32))}, ""},
		"short mldsa public":    {publicKeyPemFn, []runtime.Value{opStr("mldsa65"), opBytes(make([]byte, 100))}, ""},
		"not PEM":               {privateKeyFromPemFn, []runtime.Value{opStr("ed25519"), opBytes([]byte("nope"))}, "crypto"},
		"public block":          {privateKeyFromPemFn, []runtime.Value{opStr("ed25519"), opBytes(edPub)}, "crypto"},
		"private block":         {publicKeyFromPemFn, []runtime.Value{opStr("ed25519"), opBytes(edPriv)}, "crypto"},
		"ed25519 as x25519":     {privateKeyFromPemFn, []runtime.Value{opStr("x25519"), opBytes(edPriv)}, "crypto"},
		"mldsa44 as mldsa65":    {privateKeyFromPemFn, []runtime.Value{opStr("mldsa65"), opBytes(d44Priv)}, "crypto"},
		"rsa as ed25519":        {privateKeyFromPemFn, []runtime.Value{opStr("ed25519"), opBytes(opField(rsa, "private"))}, "crypto"},
	} {
		if k := kindOf(t, name, c.fn, c.args...); k != c.kind {
			t.Errorf("%s: kind %q, want %q", name, k, c.kind)
		}
	}
	opErr(t, "not an mldsa65 key", privateKeyFromPemFn, opStr("mldsa65"), opBytes(d44Priv))
}

// crypto.csr takes the PEM of an Ed25519 or ML-DSA key; the request carries the
// key and verifies.
func TestCSRWithRawKeyAlgorithms(t *testing.T) {
	for _, algo := range []string{"ed25519", "mldsa65"} {
		kp := opCall(t, keypairFn, opStr(algo))
		keyPem := opCall(t, privateKeyPemFn, opStr(algo), opBytes(opField(kp, "private"))).Bytes()
		der := opCall(t, csrFn, opBytes(keyPem), runtime.ListVal(parser.PrimitiveType(parser.TypeString), []runtime.Value{runtime.StringVal("pq.example.internal")})).Bytes()
		req, err := x509.ParseCertificateRequest(der)
		if err != nil {
			t.Fatalf("%s: %v", algo, err)
		}
		if err := req.CheckSignature(); err != nil {
			t.Errorf("%s: CSR signature: %v", algo, err)
		}
		if req.Subject.CommonName != "pq.example.internal" {
			t.Errorf("%s: CN %q", algo, req.Subject.CommonName)
		}
		if algo == "mldsa65" {
			pk, ok := req.PublicKey.(*mldsa.PublicKey)
			if !ok || !bytes.Equal(pk.Bytes(), opField(kp, "public")) {
				t.Errorf("mldsa65: CSR public key %T is not the keypair's", req.PublicKey)
			}
		}
	}
}
