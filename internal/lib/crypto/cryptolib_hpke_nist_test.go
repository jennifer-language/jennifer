// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package cryptolib

// The HPKE suites over the NIST-curve hybrids of draft-ietf-hpke-pq (M30.52):
// "hpke-mlkem1024p384" (MLKEM1024-P384, HKDF-SHA384, AES-256-GCM) and
// "hpke-mlkem768p256" (MLKEM768-P256, HKDF-SHA256, AES-256-GCM).

import (
	"bytes"
	"crypto/hpke"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

type nistSuite struct {
	wrap, keys       string
	kemID            uint16
	kem              func() hpke.KEM
	kdf              func() hpke.KDF
	pub, enc, mlkemN int // public key, enc, and the ML-KEM part of both
	encML            int
}

var nistSuites = []nistSuite{
	{"hpke-mlkem1024p384", "mlkem1024p384", 0x0051, hpke.MLKEM1024P384, hpke.HKDFSHA384, 1665, 1665, 1568, 1568},
	{"hpke-mlkem768p256", "mlkem768p256", 0x0050, hpke.MLKEM768P256, hpke.HKDFSHA256, 1249, 1153, 1184, 1088},
}

func TestHPKENistRoundTrip(t *testing.T) {
	for _, s := range nistSuites {
		kp := opCall(t, keypairFn, opStr(s.keys))
		pub, priv := opField(kp, "public"), opField(kp, "private")
		if len(pub) != s.pub || len(priv) != 32 {
			t.Fatalf("%s: pub %d (want %d), priv %d (want 32)", s.keys, len(pub), s.pub, len(priv))
		}
		if got := opCall(t, publicKeyFn, opStr(s.keys), opBytes(priv)).Bytes(); !bytes.Equal(got, pub) {
			t.Errorf("%s: publicKey(private) differs", s.keys)
		}
		for _, pt := range [][]byte{nil, []byte("attack at dawn"), bytes.Repeat([]byte{7}, 70000)} {
			box := opCall(t, wrapFn, opStr(s.wrap), opBytes(pt), opBytes(pub)).Bytes()
			if len(box) != s.enc+len(pt)+16 {
				t.Errorf("%s: box of %d bytes is %d, want %d", s.wrap, len(pt), len(box), s.enc+len(pt)+16)
			}
			got := opCall(t, unwrapFn, opStr(s.wrap), opBytes(box), opBytes(priv))
			if got.Kind != runtime.KindBytes || !bytes.Equal(got.Bytes(), pt) {
				t.Errorf("%s: round trip of %d bytes failed", s.wrap, len(pt))
			}
		}
	}
}

func TestHPKENistFailures(t *testing.T) {
	for _, s := range nistSuites {
		kp := opCall(t, keypairFn, opStr(s.keys))
		pub, priv := opField(kp, "public"), opField(kp, "private")
		other := opField(opCall(t, keypairFn, opStr(s.keys)), "private")
		box := opCall(t, wrapFn, opStr(s.wrap), opBytes([]byte("secret")), opBytes(pub)).Bytes()
		for _, i := range []int{0, s.encML - 1, s.encML, s.enc - 1, s.enc, len(box) - 1} {
			bad := bytes.Clone(box)
			bad[i] ^= 1
			if k := kindOf(t, "tampered", unwrapFn, opStr(s.wrap), opBytes(bad), opBytes(priv)); k != "crypto" {
				t.Errorf("%s: tampered byte %d: kind %q, want crypto", s.wrap, i, k)
			}
		}
		opErr(t, "authentication failed", unwrapFn, opStr(s.wrap), opBytes(box), opBytes(other))
		if k := kindOf(t, "short box", unwrapFn, opStr(s.wrap), opBytes(box[:s.enc+15]), opBytes(priv)); k != "crypto" {
			t.Errorf("%s: short box: kind %q, want crypto", s.wrap, k)
		}
		// The X25519 suite's key is another length: misuse. A point off the
		// curve, at the right length, is bad data.
		x := opField(opCall(t, keypairFn, opStr("mlkem768x25519")), "public")
		offCurve := append(bytes.Clone(pub[:s.mlkemN]), bytes.Repeat([]byte{0x04}, s.pub-s.mlkemN)...)
		for name, c := range map[string]struct {
			args []runtime.Value
			fn   opFn
			kind string
		}{
			"x25519 suite key": {[]runtime.Value{opStr(s.wrap), opBytes(nil), opBytes(x)}, wrapFn, ""},
			"long private":     {[]runtime.Value{opStr(s.wrap), opBytes(box), opBytes(make([]byte, 64))}, unwrapFn, ""},
			"off-curve point":  {[]runtime.Value{opStr(s.wrap), opBytes(nil), opBytes(offCurve)}, wrapFn, "crypto"},
		} {
			if k := kindOf(t, name, c.fn, c.args...); k != c.kind {
				t.Errorf("%s: %s: kind %q, want %q", s.wrap, name, k, c.kind)
			}
		}
	}
}

// TestHPKENistInterop pins each suite against crypto/hpke both ways; a box
// sealed with another AEAD does not open.
func TestHPKENistInterop(t *testing.T) {
	for _, s := range nistSuites {
		kp := opCall(t, keypairFn, opStr(s.keys))
		pub, priv := opField(kp, "public"), opField(kp, "private")
		pk, err := s.kem().NewPublicKey(pub)
		if err != nil {
			t.Fatal(err)
		}
		sk, err := s.kem().NewPrivateKey(priv)
		if err != nil {
			t.Fatal(err)
		}
		msg := []byte("interop")
		box := opCall(t, wrapFn, opStr(s.wrap), opBytes(msg), opBytes(pub)).Bytes()
		if got, err := hpke.Open(sk, s.kdf(), hpke.AES256GCM(), nil, box); err != nil || !bytes.Equal(got, msg) {
			t.Errorf("%s: crypto/hpke cannot open wrap's box: %v", s.wrap, err)
		}
		sealed, err := hpke.Seal(pk, s.kdf(), hpke.AES256GCM(), nil, msg)
		if err != nil {
			t.Fatal(err)
		}
		if got := opCall(t, unwrapFn, opStr(s.wrap), opBytes(sealed), opBytes(priv)).Bytes(); !bytes.Equal(got, msg) {
			t.Errorf("%s: unwrap cannot open crypto/hpke's box", s.wrap)
		}
		other, err := hpke.Seal(pk, s.kdf(), hpke.ChaCha20Poly1305(), nil, msg)
		if err != nil {
			t.Fatal(err)
		}
		opErr(t, "authentication failed", unwrapFn, opStr(s.wrap), opBytes(other), opBytes(priv))
	}
}

// TestHPKENistVectors checks each KEM's key expansion (32-byte seed) against
// draft-ietf-hpke-pq, and that a key parsed the way unwrap parses it opens the
// vector's first encryption under the vector's own suite.
func TestHPKENistVectors(t *testing.T) {
	vs := hpkeVectors(t)
	for _, s := range nistSuites {
		v, ok := vs[s.kemID]
		if !ok {
			t.Fatalf("no vector for KEM %#x", s.kemID)
		}
		sk := unhex(t, v.SkRm)
		if got := opCall(t, publicKeyFn, opStr(s.keys), opBytes(sk)).Bytes(); !bytes.Equal(got, unhex(t, v.PkRm)) {
			t.Errorf("%s: publicKey(skRm) != pkRm", s.keys)
		}
		k, err := hybridPrivate("unwrap", s.keys, sk)
		if err != nil {
			t.Fatal(err)
		}
		kdf, err := hpke.NewKDF(v.KDF)
		if err != nil {
			t.Fatal(err)
		}
		aead, err := hpke.NewAEAD(v.AEAD)
		if err != nil {
			t.Fatal(err)
		}
		r, err := hpke.NewRecipient(unhex(t, v.Enc), k, kdf, aead, unhex(t, v.Info))
		if err != nil {
			t.Fatal(err)
		}
		if pt, err := r.Open(unhex(t, v.AAD), unhex(t, v.CT)); err != nil || !bytes.Equal(pt, unhex(t, v.PT)) {
			t.Errorf("%s: vector does not open: %v", s.keys, err)
		}
	}
}
