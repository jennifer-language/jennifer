// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// Standard-Go implementation of the crypto library's post-quantum surface:
//
//	"mlkem768", "mlkem1024"       ML-KEM (FIPS 203), crypto/mlkem: keypair,
//	                              publicKey, encapsulate, decapsulate
//	"mlkem768x25519", "mlkem1024p384", "mlkem768p256"
//	                              the hybrid KEMs of draft-ietf-hpke-pq
//	                              (crypto/hpke): keypair, publicKey; wrap /
//	                              unwrap "hpke-mlkem768x25519",
//	                              "hpke-mlkem1024p384", "hpke-mlkem768p256"
//	"mldsa44", "mldsa65", "mldsa87"  ML-DSA (FIPS 204), crypto/mldsa: keypair,
//	                              publicKey, sign, verify
//
// All of it sits on the FIPS 140 module machinery (SHA-3 / Keccak), which is not
// part of the TinyGo build, so jennifer-tiny selects cryptolib_pqc_tiny.go (a
// stub naming the algorithm) - the same build-tag split as the RSA / ECDSA
// surface.
//
// A KEM shared secret is key-establishment material, NOT an encryption key: run
// it through crypto.deriveKey and then crypto.encrypt. The one-call path is
// wrap("hpke-mlkem768x25519", ...): RFC 9180 HPKE over the hybrid KEM, so a
// break of either ML-KEM or X25519 alone does not open the box.
package cryptolib

import (
	"crypto"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/mlkem"
	"fmt"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// ----- ML-KEM ----------------------------------------------------------------

// mlkemParams describes one ML-KEM parameter set by its algorithm name.
type mlkemParams struct {
	pubSize  int
	generate func() (crypto.Decapsulator, error)
	private  func(seed []byte) (crypto.Decapsulator, error)
	public   func(ek []byte) (crypto.Encapsulator, error)
}

var mlkemSets = map[string]mlkemParams{
	"mlkem768": {
		pubSize:  mlkem.EncapsulationKeySize768,
		generate: func() (crypto.Decapsulator, error) { return mlkem.GenerateKey768() },
		private:  func(s []byte) (crypto.Decapsulator, error) { return mlkem.NewDecapsulationKey768(s) },
		public:   func(b []byte) (crypto.Encapsulator, error) { return mlkem.NewEncapsulationKey768(b) },
	},
	"mlkem1024": {
		pubSize:  mlkem.EncapsulationKeySize1024,
		generate: func() (crypto.Decapsulator, error) { return mlkem.GenerateKey1024() },
		private:  func(s []byte) (crypto.Decapsulator, error) { return mlkem.NewDecapsulationKey1024(s) },
		public:   func(b []byte) (crypto.Encapsulator, error) { return mlkem.NewEncapsulationKey1024(b) },
	},
}

// seedBytes is the private seed of an ML-KEM decapsulation key (d || z).
func seedBytes(dk crypto.Decapsulator) []byte {
	switch k := dk.(type) {
	case *mlkem.DecapsulationKey768:
		return k.Bytes()
	case *mlkem.DecapsulationKey1024:
		return k.Bytes()
	}
	panic("cryptolib: unexpected ML-KEM key type")
}

// mlkemKeypair generates an ML-KEM key: the encapsulation key (public) and the
// 64-byte seed (private).
func mlkemKeypair(fn, algo string) (pub, priv []byte, err error) {
	dk, err := mlkemSets[algo].generate()
	if err != nil {
		return nil, nil, fmt.Errorf("crypto.%s: %v", fn, err)
	}
	return dk.Encapsulator().Bytes(), seedBytes(dk), nil
}

func mlkemPrivate(fn, algo string, priv []byte) (crypto.Decapsulator, error) {
	dk, err := mlkemSets[algo].private(priv)
	if err != nil {
		return nil, fmt.Errorf("crypto.%s: invalid %s private key: %v", fn, algo, err)
	}
	return dk, nil
}

// mlkemPublic derives the encapsulation key from a stored private seed.
func mlkemPublic(fn, algo string, priv []byte) ([]byte, error) {
	dk, err := mlkemPrivate(fn, algo, priv)
	if err != nil {
		return nil, err
	}
	return dk.Encapsulator().Bytes(), nil
}

// mlkemEncapsulate wraps a fresh shared secret under a public key.
func mlkemEncapsulate(fn, algo string, pub []byte) (ct, secret []byte, err error) {
	set := mlkemSets[algo]
	ek, err := set.public(pub)
	if err != nil {
		// A key of the wrong length is misuse; one of the right length that
		// does not decode is bad input.
		if len(pub) != set.pubSize {
			return nil, nil, fmt.Errorf("crypto.%s: invalid %s public key: %v", fn, algo, err)
		}
		return nil, nil, dataerr.New("crypto", "crypto.%s: invalid %s public key: %v", fn, algo, err)
	}
	secret, ct = ek.Encapsulate()
	return ct, secret, nil
}

// mlkemDecapsulate recovers the shared secret from a ciphertext.
func mlkemDecapsulate(fn, algo string, ct, priv []byte) ([]byte, error) {
	dk, err := mlkemPrivate(fn, algo, priv)
	if err != nil {
		return nil, err
	}
	secret, err := dk.Decapsulate(ct)
	if err != nil {
		return nil, dataerr.New("crypto", "crypto.%s: %v", fn, err)
	}
	return secret, nil
}

// ----- HPKE over the hybrid KEMs ---------------------------------------------

// hpkeSuite is one fixed HPKE suite of crypto.wrap: a hybrid KEM of
// draft-ietf-hpke-pq, a KDF and an AEAD, base mode, empty info and aad. Its
// keys come from crypto.keypair(keyAlgo): a 32-byte seed (the draft's) and the
// KEM's public key.
type hpkeSuite struct {
	keyAlgo string
	kem     func() hpke.KEM
	kdf     func() hpke.KDF
	aead    func() hpke.AEAD
	pubSize int // ML-KEM encapsulation key || the classical public key
	encSize int // ML-KEM ciphertext || the classical ephemeral key
	x25519  bool
}

const (
	hybridPrivSize = 32 // the draft's seed, for every hybrid KEM
	hpkeTagSize    = 16
	p256PointSize  = 65 // uncompressed SEC1
	p384PointSize  = 97
)

// hpkeSuites are the wrap names. "hpke-mlkem768x25519" pairs the KEM with the
// suite of the draft's test vectors (ChaCha20-Poly1305 is constant time
// without AES hardware); "hpke-mlkem1024p384" with HKDF-SHA384 and
// AES-256-GCM, the draft's vector suite and CNSA 2.0's sizes;
// "hpke-mlkem768p256", for NIST-curve deployments, with HKDF-SHA256 and
// AES-256-GCM (256-bit keys, as for every new symmetric key here).
var hpkeSuites = map[string]hpkeSuite{
	"hpke-mlkem768x25519": {
		keyAlgo: "mlkem768x25519", kem: hpke.MLKEM768X25519, kdf: hpke.HKDFSHA256, aead: hpke.ChaCha20Poly1305,
		pubSize: mlkem.EncapsulationKeySize768 + 32, encSize: mlkem.CiphertextSize768 + 32, x25519: true,
	},
	"hpke-mlkem1024p384": {
		keyAlgo: "mlkem1024p384", kem: hpke.MLKEM1024P384, kdf: hpke.HKDFSHA384, aead: hpke.AES256GCM,
		pubSize: mlkem.EncapsulationKeySize1024 + p384PointSize, encSize: mlkem.CiphertextSize1024 + p384PointSize,
	},
	"hpke-mlkem768p256": {
		keyAlgo: "mlkem768p256", kem: hpke.MLKEM768P256, kdf: hpke.HKDFSHA256, aead: hpke.AES256GCM,
		pubSize: mlkem.EncapsulationKeySize768 + p256PointSize, encSize: mlkem.CiphertextSize768 + p256PointSize,
	},
}

// hybridKEMs maps a keypair name to its KEM.
var hybridKEMs = map[string]func() hpke.KEM{
	"mlkem768x25519": hpke.MLKEM768X25519,
	"mlkem1024p384":  hpke.MLKEM1024P384,
	"mlkem768p256":   hpke.MLKEM768P256,
}

func hybridKeypair(fn, algo string) (pub, priv []byte, err error) {
	k, err := hybridKEMs[algo]().GenerateKey()
	if err == nil {
		priv, err = k.Bytes()
	}
	if err != nil {
		return nil, nil, fmt.Errorf("crypto.%s: %v", fn, err)
	}
	return k.PublicKey().Bytes(), priv, nil
}

// hybridPrivate parses the 32-byte seed; any 32 bytes are a valid seed.
func hybridPrivate(fn, algo string, priv []byte) (hpke.PrivateKey, error) {
	if len(priv) != hybridPrivSize {
		return nil, fmt.Errorf("crypto.%s: an %s private key is %d raw bytes (the seed), got %d", fn, algo, hybridPrivSize, len(priv))
	}
	k, err := hybridKEMs[algo]().NewPrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("crypto.%s: invalid %s private key: %v", fn, algo, err)
	}
	return k, nil
}

func hybridPublic(fn, algo string, priv []byte) ([]byte, error) {
	k, err := hybridPrivate(fn, algo, priv)
	if err != nil {
		return nil, err
	}
	return k.PublicKey().Bytes(), nil
}

// hpkeSeal implements wrap(suite, plaintext, publicKey): the box is enc ||
// AEAD ciphertext (plaintext + 16-byte tag).
func hpkeSeal(algo string, plaintext, pub []byte) (runtime.Value, error) {
	su := hpkeSuites[algo]
	if len(pub) != su.pubSize {
		return runtime.Null(), fmt.Errorf("crypto.wrap: an %s public key is %d raw bytes (from crypto.keypair(\"%s\")), got %d", algo, su.pubSize, su.keyAlgo, len(pub))
	}
	pk, err := su.kem().NewPublicKey(pub)
	if err != nil {
		return runtime.Null(), dataerr.New("crypto", "crypto.wrap: invalid %s public key: %v", su.keyAlgo, err)
	}
	if su.x25519 {
		if err := checkX25519Public(pub[mlkem.EncapsulationKeySize768:]); err != nil {
			return runtime.Null(), fmt.Errorf("crypto.wrap: %s X25519 half: %w", su.keyAlgo, err)
		}
	}
	out, err := hpke.Seal(pk, su.kdf(), su.aead(), nil, plaintext)
	if err != nil {
		return runtime.Null(), fmt.Errorf("crypto.wrap: %v", err)
	}
	return runtime.BytesVal(out), nil
}

// hpkeOpen implements unwrap(suite, box, privateKey). Every failure past the
// length check is the one authentication error.
func hpkeOpen(algo string, sealed, priv []byte) (runtime.Value, error) {
	su := hpkeSuites[algo]
	k, err := hybridPrivate("unwrap", su.keyAlgo, priv)
	if err != nil {
		return runtime.Null(), err
	}
	if len(sealed) < su.encSize+hpkeTagSize {
		return runtime.Null(), dataerr.New("crypto", "crypto.unwrap: an %s box is at least %d bytes, got %d", algo, su.encSize+hpkeTagSize, len(sealed))
	}
	pt, err := hpke.Open(k, su.kdf(), su.aead(), nil, sealed)
	if err != nil {
		return runtime.Null(), dataerr.New("crypto", "crypto.unwrap: authentication failed (wrong key or tampered data)")
	}
	if pt == nil {
		pt = []byte{}
	}
	return runtime.BytesVal(pt), nil
}

// ----- ML-DSA ------------------------------------------------------------------

func mldsaParams(algo string) mldsa.Parameters {
	switch algo {
	case "mldsa65":
		return mldsa.MLDSA65()
	case "mldsa87":
		return mldsa.MLDSA87()
	}
	return mldsa.MLDSA44()
}

func mldsaKeypair(fn, algo string) (pub, priv []byte, err error) {
	sk, err := mldsa.GenerateKey(mldsaParams(algo))
	if err != nil {
		return nil, nil, fmt.Errorf("crypto.%s: %v", fn, err)
	}
	return sk.PublicKey().Bytes(), sk.Bytes(), nil
}

// mldsaPrivate parses the 32-byte seed (FIPS 204's xi); any 32 bytes are a
// valid seed.
func mldsaPrivate(fn, algo string, priv []byte) (*mldsa.PrivateKey, error) {
	if len(priv) != mldsa.PrivateKeySize {
		return nil, fmt.Errorf("crypto.%s: an %s private key is %d raw bytes (the seed), got %d", fn, algo, mldsa.PrivateKeySize, len(priv))
	}
	sk, err := mldsa.NewPrivateKey(mldsaParams(algo), priv)
	if err != nil {
		return nil, fmt.Errorf("crypto.%s: invalid %s private key: %v", fn, algo, err)
	}
	return sk, nil
}

func mldsaPublic(fn, algo string, priv []byte) ([]byte, error) {
	sk, err := mldsaPrivate(fn, algo, priv)
	if err != nil {
		return nil, err
	}
	return sk.PublicKey().Bytes(), nil
}

// mldsaSign is pure ML-DSA with an empty context, hedged (fresh randomness
// mixed into each signature: Go's default).
func mldsaSign(fn, algo string, msg, priv []byte) ([]byte, error) {
	sk, err := mldsaPrivate(fn, algo, priv)
	if err != nil {
		return nil, err
	}
	sig, err := sk.Sign(nil, msg, nil)
	if err != nil {
		return nil, fmt.Errorf("crypto.%s: %v", fn, err)
	}
	return sig, nil
}

// mldsaVerify is false for a signature that does not verify, the wrong length
// included; a public key of the wrong length is misuse.
func mldsaVerify(fn, algo string, msg, sig, pub []byte) (bool, error) {
	params := mldsaParams(algo)
	if len(pub) != params.PublicKeySize() {
		return false, fmt.Errorf("crypto.%s: an %s public key is %d raw bytes, got %d", fn, algo, params.PublicKeySize(), len(pub))
	}
	pk, err := mldsa.NewPublicKey(params, pub)
	if err != nil {
		return false, dataerr.New("crypto", "crypto.%s: invalid %s public key: %v", fn, algo, err)
	}
	if len(sig) != params.SignatureSize() {
		return false, nil
	}
	return mldsa.Verify(pk, msg, sig, nil) == nil, nil
}
