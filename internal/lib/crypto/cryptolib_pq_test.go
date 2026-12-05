// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package cryptolib

// ML-KEM-1024, HPKE over MLKEM768-X25519 and ML-DSA (M30.41, M30.42, M30.44).
// testdata/kat/hpke-pq.json holds three base-mode vectors of
// draft-ietf-hpke-pq (from Go's crypto/hpke testdata, first encryption only):
// ML-KEM-768, ML-KEM-1024 and MLKEM768-X25519.

import (
	"bytes"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/sha3"
	"encoding/hex"
	"encoding/json"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/interpreter"
)

type hpkeVector struct {
	KEM          uint16 `json:"kem_id"`
	KDF          uint16 `json:"kdf_id"`
	AEAD         uint16 `json:"aead_id"`
	Info         string `json:"info"`
	SkRm         string `json:"skRm"`
	PkRm         string `json:"pkRm"`
	Enc          string `json:"enc"`
	SharedSecret string `json:"shared_secret"`
	AAD          string `json:"aad"`
	CT           string `json:"ct"`
	PT           string `json:"pt"`
}

func hpkeVectors(t *testing.T) map[uint16]hpkeVector {
	t.Helper()
	var vs []hpkeVector
	if err := json.Unmarshal(opFile(t, "hpke-pq.json"), &vs); err != nil {
		t.Fatal(err)
	}
	m := map[uint16]hpkeVector{}
	for _, v := range vs {
		m[v.KEM] = v
	}
	return m
}

// kindOf calls fn and returns its error kind; it fails the test on no error.
func kindOf(t *testing.T, name string, fn opFn, args ...interpreter.Value) string {
	t.Helper()
	_, err := fn(interpreter.BuiltinCtx{}, args)
	if err == nil {
		t.Fatalf("%s: no error", name)
	}
	return dataerr.KindOf(err)
}

// ----- ML-KEM-1024 -------------------------------------------------------------

func TestMLKEM1024RoundTrip(t *testing.T) {
	kp := opCall(t, keypairFn, opStr("mlkem1024"))
	pub, priv := opField(kp, "public"), opField(kp, "private")
	if len(pub) != 1568 || len(priv) != 64 {
		t.Fatalf("key sizes: pub %d (want 1568), priv %d (want 64)", len(pub), len(priv))
	}
	if got := opCall(t, publicKeyFn, opStr("mlkem1024"), opBytes(priv)).Bytes(); !bytes.Equal(got, pub) {
		t.Error("publicKey(private) differs from keypair's public")
	}
	enc := opCall(t, encapsulateFn, opStr("mlkem1024"), opBytes(pub))
	ct, secret := opField(enc, "ciphertext"), opField(enc, "sharedSecret")
	if len(ct) != 1568 || len(secret) != 32 {
		t.Fatalf("ciphertext %d bytes (want 1568), secret %d (want 32)", len(ct), len(secret))
	}
	if got := opCall(t, decapsulateFn, opStr("mlkem1024"), opBytes(ct), opBytes(priv)).Bytes(); !bytes.Equal(got, secret) {
		t.Error("decapsulated secret differs")
	}

	// A 768 key is not a 1024 key: wrong lengths are misuse.
	kp768 := opCall(t, keypairFn, opStr("mlkem768"))
	opErr(t, "invalid mlkem1024 public key", encapsulateFn, opStr("mlkem1024"), opBytes(opField(kp768, "public")))
	if k := kindOf(t, "short private", decapsulateFn, opStr("mlkem1024"), opBytes(ct), opBytes(priv[:63])); k != "" {
		t.Errorf("short private: kind %q, want runtime", k)
	}
	if k := kindOf(t, "short public", publicKeyFn, opStr("mlkem1024"), opBytes(priv[:10])); k != "" {
		t.Errorf("publicKey short private: kind %q, want runtime", k)
	}
	// Bad data of the right length is kind "crypto".
	if k := kindOf(t, "undecodable public", encapsulateFn, opStr("mlkem1024"), opBytes(bytes.Repeat([]byte{0xff}, 1568))); k != "crypto" {
		t.Errorf("undecodable public: kind %q, want crypto", k)
	}
	if k := kindOf(t, "short ciphertext", decapsulateFn, opStr("mlkem1024"), opBytes(ct[:1088]), opBytes(priv)); k != "crypto" {
		t.Errorf("short ciphertext: kind %q, want crypto", k)
	}
}

// TestMLKEMVectors checks key expansion and decapsulation against the
// draft-ietf-hpke-pq ML-KEM vectors (FIPS 203 keys from a 64-byte seed; the
// HPKE KEM's shared secret is the ML-KEM one).
func TestMLKEMVectors(t *testing.T) {
	vs := hpkeVectors(t)
	for id, algo := range map[uint16]string{0x0041: "mlkem768", 0x0042: "mlkem1024"} {
		v := vs[id]
		sk := unhex(t, v.SkRm)
		if got := opCall(t, publicKeyFn, opStr(algo), opBytes(sk)).Bytes(); !bytes.Equal(got, unhex(t, v.PkRm)) {
			t.Errorf("%s: publicKey(skRm) != pkRm", algo)
		}
		got := opCall(t, decapsulateFn, opStr(algo), opBytes(unhex(t, v.Enc)), opBytes(sk)).Bytes()
		if !bytes.Equal(got, unhex(t, v.SharedSecret)) {
			t.Errorf("%s: decapsulate(enc) = %x, want %s", algo, got, v.SharedSecret)
		}
	}
}

// ----- HPKE: wrap / unwrap "hpke-mlkem768x25519" ------------------------------

const hpkeAlgo = "hpke-mlkem768x25519"

func hpkeKeys(t *testing.T) (pub, priv []byte) {
	t.Helper()
	kp := opCall(t, keypairFn, opStr("mlkem768x25519"))
	return opField(kp, "public"), opField(kp, "private")
}

func TestHPKERoundTrip(t *testing.T) {
	pub, priv := hpkeKeys(t)
	if len(pub) != 1216 || len(priv) != 32 {
		t.Fatalf("key sizes: pub %d (want 1216), priv %d (want 32)", len(pub), len(priv))
	}
	if got := opCall(t, publicKeyFn, opStr("mlkem768x25519"), opBytes(priv)).Bytes(); !bytes.Equal(got, pub) {
		t.Error("publicKey(private) differs from keypair's public")
	}
	for _, pt := range [][]byte{nil, []byte("attack at dawn"), bytes.Repeat([]byte{7}, 70000)} {
		box := opCall(t, wrapFn, opStr(hpkeAlgo), opBytes(pt), opBytes(pub)).Bytes()
		if len(box) != 1120+len(pt)+16 {
			t.Errorf("box of %d bytes is %d, want %d", len(pt), len(box), 1120+len(pt)+16)
		}
		got := opCall(t, unwrapFn, opStr(hpkeAlgo), opBytes(box), opBytes(priv))
		if got.Kind != interpreter.KindBytes || !bytes.Equal(got.Bytes(), pt) {
			t.Errorf("round trip of %d bytes failed", len(pt))
		}
	}
	// Fresh encapsulation each time.
	a := opCall(t, wrapFn, opStr(hpkeAlgo), opBytes([]byte("x")), opBytes(pub)).Bytes()
	b := opCall(t, wrapFn, opStr(hpkeAlgo), opBytes([]byte("x")), opBytes(pub)).Bytes()
	if bytes.Equal(a, b) {
		t.Error("two wraps of one plaintext are equal")
	}
}

func TestHPKEFailures(t *testing.T) {
	pub, priv := hpkeKeys(t)
	_, otherPriv := hpkeKeys(t)
	box := opCall(t, wrapFn, opStr(hpkeAlgo), opBytes([]byte("secret")), opBytes(pub)).Bytes()

	// Every byte region tampered, and a wrong key: one authentication error.
	for _, i := range []int{0, 1087, 1088, 1119, 1120, len(box) - 1} {
		bad := bytes.Clone(box)
		bad[i] ^= 1
		opErr(t, "authentication failed", unwrapFn, opStr(hpkeAlgo), opBytes(bad), opBytes(priv))
		if k := kindOf(t, "tampered", unwrapFn, opStr(hpkeAlgo), opBytes(bad), opBytes(priv)); k != "crypto" {
			t.Errorf("tampered byte %d: kind %q, want crypto", i, k)
		}
	}
	opErr(t, "authentication failed", unwrapFn, opStr(hpkeAlgo), opBytes(box), opBytes(otherPriv))
	opErr(t, "authentication failed", unwrapFn, opStr(hpkeAlgo), opBytes(append(bytes.Clone(box), 0)), opBytes(priv))
	if k := kindOf(t, "short box", unwrapFn, opStr(hpkeAlgo), opBytes(box[:1135]), opBytes(priv)); k != "crypto" {
		t.Errorf("short box: kind %q, want crypto", k)
	}

	// Wrong-length keys are misuse; an undecodable key of the right length is bad data.
	for name, c := range map[string]struct {
		fn   opFn
		args []interpreter.Value
		kind string
	}{
		"wrap short public":     {wrapFn, []interpreter.Value{opStr(hpkeAlgo), opBytes(nil), opBytes(pub[:1184])}, ""},
		"wrap x25519 key":       {wrapFn, []interpreter.Value{opStr(hpkeAlgo), opBytes(nil), opBytes(pub[1184:])}, ""},
		"unwrap long private":   {unwrapFn, []interpreter.Value{opStr(hpkeAlgo), opBytes(box), opBytes(make([]byte, 64))}, ""},
		"publicKey short":       {publicKeyFn, []interpreter.Value{opStr("mlkem768x25519"), opBytes(priv[:31])}, ""},
		"wrap undecodable":      {wrapFn, []interpreter.Value{opStr(hpkeAlgo), opBytes(nil), opBytes(bytes.Repeat([]byte{0xff}, 1216))}, "crypto"},
		"wrap low-order x25519": {wrapFn, []interpreter.Value{opStr(hpkeAlgo), opBytes(nil), opBytes(append(bytes.Clone(pub[:1184]), make([]byte, 32)...))}, "crypto"},
	} {
		if k := kindOf(t, name, c.fn, c.args...); k != c.kind {
			t.Errorf("%s: kind %q, want %q", name, k, c.kind)
		}
	}
}

// TestHPKEInterop pins the suite: crypto/hpke with MLKEM768-X25519,
// HKDF-SHA256, ChaCha20-Poly1305 and empty info opens wrap's box and seals one
// unwrap opens; a box sealed with another AEAD does not open.
func TestHPKEInterop(t *testing.T) {
	pub, priv := hpkeKeys(t)
	kem := hpke.MLKEM768X25519()
	pk, err := kem.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	sk, err := kem.NewPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("interop")

	box := opCall(t, wrapFn, opStr(hpkeAlgo), opBytes(msg), opBytes(pub)).Bytes()
	got, err := hpke.Open(sk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), nil, box)
	if err != nil || !bytes.Equal(got, msg) {
		t.Errorf("crypto/hpke cannot open wrap's box: %v", err)
	}

	sealed, err := hpke.Seal(pk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), nil, msg)
	if err != nil {
		t.Fatal(err)
	}
	if got := opCall(t, unwrapFn, opStr(hpkeAlgo), opBytes(sealed), opBytes(priv)).Bytes(); !bytes.Equal(got, msg) {
		t.Error("unwrap cannot open crypto/hpke's box")
	}

	other, err := hpke.Seal(pk, hpke.HKDFSHA256(), hpke.AES256GCM(), nil, msg)
	if err != nil {
		t.Fatal(err)
	}
	opErr(t, "authentication failed", unwrapFn, opStr(hpkeAlgo), opBytes(other), opBytes(priv))
}

// TestHPKEVector checks the MLKEM768-X25519 key expansion (32-byte seed) of
// draft-ietf-hpke-pq, and that a key parsed the way unwrap parses it opens the
// vector's first encryption (the vector has a non-empty info and aad, so it
// goes through crypto/hpke's Recipient).
func TestHPKEVector(t *testing.T) {
	v := hpkeVectors(t)[0x647a]
	if v.KDF != 0x0001 || v.AEAD != 0x0003 {
		t.Fatalf("vector suite KDF %#x AEAD %#x, want HKDF-SHA256 / ChaCha20-Poly1305", v.KDF, v.AEAD)
	}
	sk := unhex(t, v.SkRm)
	if got := opCall(t, publicKeyFn, opStr("mlkem768x25519"), opBytes(sk)).Bytes(); !bytes.Equal(got, unhex(t, v.PkRm)) {
		t.Error("publicKey(skRm) != pkRm")
	}
	k, err := hybridPrivate("unwrap", sk)
	if err != nil {
		t.Fatal(err)
	}
	r, err := hpke.NewRecipient(unhex(t, v.Enc), k, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), unhex(t, v.Info))
	if err != nil {
		t.Fatal(err)
	}
	pt, err := r.Open(unhex(t, v.AAD), unhex(t, v.CT))
	if err != nil || !bytes.Equal(pt, unhex(t, v.PT)) {
		t.Errorf("vector does not open: %v", err)
	}
}

// ----- ML-DSA ------------------------------------------------------------------

var mldsaSizes = map[string]struct{ pub, sig int }{
	"mldsa44": {1312, 2420},
	"mldsa65": {1952, 3309},
	"mldsa87": {2592, 4627},
}

func TestMLDSASignVerify(t *testing.T) {
	msg := []byte("ship it")
	for algo, size := range mldsaSizes {
		kp := opCall(t, keypairFn, opStr(algo))
		pub, priv := opField(kp, "public"), opField(kp, "private")
		if len(pub) != size.pub || len(priv) != 32 {
			t.Fatalf("%s: pub %d (want %d), priv %d (want 32)", algo, len(pub), size.pub, len(priv))
		}
		if got := opCall(t, publicKeyFn, opStr(algo), opBytes(priv)).Bytes(); !bytes.Equal(got, pub) {
			t.Errorf("%s: publicKey(private) differs", algo)
		}
		sig := opCall(t, signFn, opStr(algo), opBytes(msg), opBytes(priv)).Bytes()
		if len(sig) != size.sig {
			t.Errorf("%s: signature %d bytes, want %d", algo, len(sig), size.sig)
		}
		verify := func(m, s, p []byte) bool {
			return opCall(t, verifyFn, opStr(algo), opBytes(m), opBytes(s), opBytes(p)).Bool()
		}
		if !verify(msg, sig, pub) {
			t.Errorf("%s: valid signature does not verify", algo)
		}
		// Pure ML-DSA, empty context: crypto/mldsa with nil options agrees.
		pk, _ := mldsa.NewPublicKey(mldsaParams(algo), pub)
		if err := mldsa.Verify(pk, msg, sig, nil); err != nil {
			t.Errorf("%s: crypto/mldsa rejects the signature: %v", algo, err)
		}
		if err := mldsa.Verify(pk, msg, sig, &mldsa.Options{Context: "x"}); err == nil {
			t.Errorf("%s: signature verifies under a non-empty context", algo)
		}
		// Hedged: a second signature of the same message differs.
		if bytes.Equal(sig, opCall(t, signFn, opStr(algo), opBytes(msg), opBytes(priv)).Bytes()) {
			t.Errorf("%s: two signatures are equal (want hedged)", algo)
		}
		// Mismatches are false.
		bad := bytes.Clone(sig)
		bad[10] ^= 1
		other := opField(opCall(t, keypairFn, opStr(algo)), "public")
		for name, ok := range map[string]bool{
			"other message":   verify([]byte("ship it!"), sig, pub),
			"flipped byte":    verify(msg, bad, pub),
			"short signature": verify(msg, sig[:len(sig)-1], pub),
			"long signature":  verify(msg, append(bytes.Clone(sig), 0), pub),
			"empty signature": verify(msg, nil, pub),
			"other key":       verify(msg, sig, other),
		} {
			if ok {
				t.Errorf("%s: %s verifies", algo, name)
			}
		}
		// A key of the wrong length is misuse.
		for name, c := range map[string]struct {
			fn   opFn
			args []interpreter.Value
		}{
			"sign short private":   {signFn, []interpreter.Value{opStr(algo), opBytes(msg), opBytes(priv[:31])}},
			"sign expanded key":    {signFn, []interpreter.Value{opStr(algo), opBytes(msg), opBytes(make([]byte, 2560))}},
			"verify short public":  {verifyFn, []interpreter.Value{opStr(algo), opBytes(msg), opBytes(sig), opBytes(pub[:100])}},
			"publicKey short seed": {publicKeyFn, []interpreter.Value{opStr(algo), opBytes(priv[:16])}},
		} {
			if k := kindOf(t, algo+" "+name, c.fn, c.args...); k != "" {
				t.Errorf("%s %s: kind %q, want runtime", algo, name, k)
			}
		}
	}
	// One parameter set's public key under another's name is the wrong length.
	kp := opCall(t, keypairFn, opStr("mldsa44"))
	sig := opCall(t, signFn, opStr("mldsa44"), opBytes(msg), opBytes(opField(kp, "private"))).Bytes()
	opErr(t, "an mldsa65 public key is 1952 raw bytes", verifyFn, opStr("mldsa65"), opBytes(msg), opBytes(sig), opBytes(opField(kp, "public")))
}

// TestMLDSAAccumulated is crypto/mldsa's own known-answer check (its
// TestAccumulated, 100 keys per set) run through publicKey and verify: seeds
// from a SHAKE128 stream, each public key and deterministic signature of the
// empty message absorbed into a second SHAKE128 whose output Go pins. It ties
// each name to its FIPS 204 parameter set and the private key to the seed.
func TestMLDSAAccumulated(t *testing.T) {
	for algo, want := range map[string]string{
		"mldsa44": "d51148e1f9f4fa1a723a6cf42e25f2a99eb5c1b378b3d2dbbd561b1203beeae4",
		"mldsa65": "8358a1843220194417cadbc2651295cd8fc65125b5a5c1a239a16dc8b57ca199",
		"mldsa87": "8c3ad714777622b8f21ce31bb35f71394f23bc0fcf3c78ace5d608990f3b061b",
	} {
		s, o := sha3.NewSHAKE128(), sha3.NewSHAKE128()
		seed := make([]byte, 32)
		for range 100 {
			s.Read(seed)
			pub := opCall(t, publicKeyFn, opStr(algo), opBytes(seed)).Bytes()
			o.Write(pub)
			sk, err := mldsaPrivate("sign", algo, seed)
			if err != nil {
				t.Fatal(err)
			}
			sig, err := sk.SignDeterministic(nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			o.Write(sig)
			if !opCall(t, verifyFn, opStr(algo), opBytes(nil), opBytes(sig), opBytes(pub)).Bool() {
				t.Fatalf("%s: deterministic signature does not verify", algo)
			}
		}
		sum := make([]byte, 32)
		o.Read(sum)
		if got := hex.EncodeToString(sum); got != want {
			t.Errorf("%s: accumulated %s, want %s", algo, got, want)
		}
	}
}
