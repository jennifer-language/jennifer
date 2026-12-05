// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// Standard-Go implementation of the crypto library's post-quantum surface:
//
//	"mlkem768", "mlkem1024"       ML-KEM (FIPS 203), crypto/mlkem: keypair,
//	                              publicKey, encapsulate, decapsulate
//	"mlkem768x25519"              the MLKEM768-X25519 hybrid KEM of
//	                              draft-ietf-hpke-pq (crypto/hpke): keypair,
//	                              publicKey; wrap / unwrap "hpke-mlkem768x25519"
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
	"jennifer-lang.dev/jennifer/internal/interpreter"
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

// ----- HPKE over MLKEM768-X25519 ------------------------------------------------

// The "hpke-mlkem768x25519" suite: KEM MLKEM768-X25519 (0x647a), KDF
// HKDF-SHA256 (0x0001), AEAD ChaCha20-Poly1305 (0x0003), base mode, empty info
// and aad. This is the suite draft-ietf-hpke-pq's test vectors pair with the
// KEM; ChaCha20-Poly1305 is also constant-time without AES hardware.
const (
	hybridPrivSize = 32                                 // the draft's seed
	hybridPubSize  = mlkem.EncapsulationKeySize768 + 32 // ML-KEM ek || X25519
	hybridEncSize  = mlkem.CiphertextSize768 + 32       // ML-KEM ct || X25519
	hpkeTagSize    = 16
)

func hybridKeypair(fn string) (pub, priv []byte, err error) {
	k, err := hpke.MLKEM768X25519().GenerateKey()
	if err == nil {
		priv, err = k.Bytes()
	}
	if err != nil {
		return nil, nil, fmt.Errorf("crypto.%s: %v", fn, err)
	}
	return k.PublicKey().Bytes(), priv, nil
}

// hybridPrivate parses the 32-byte seed; any 32 bytes are a valid seed.
func hybridPrivate(fn string, priv []byte) (hpke.PrivateKey, error) {
	if len(priv) != hybridPrivSize {
		return nil, fmt.Errorf("crypto.%s: an mlkem768x25519 private key is %d raw bytes (the seed), got %d", fn, hybridPrivSize, len(priv))
	}
	k, err := hpke.MLKEM768X25519().NewPrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("crypto.%s: invalid mlkem768x25519 private key: %v", fn, err)
	}
	return k, nil
}

func hybridPublic(fn string, priv []byte) ([]byte, error) {
	k, err := hybridPrivate(fn, priv)
	if err != nil {
		return nil, err
	}
	return k.PublicKey().Bytes(), nil
}

// hpkeSeal implements wrap("hpke-mlkem768x25519", plaintext, publicKey): the
// box is enc (1120 bytes) || AEAD ciphertext (plaintext + 16-byte tag).
func hpkeSeal(plaintext, pub []byte) (interpreter.Value, error) {
	if len(pub) != hybridPubSize {
		return interpreter.Null(), fmt.Errorf("crypto.wrap: an hpke-mlkem768x25519 public key is %d raw bytes (from crypto.keypair(\"mlkem768x25519\")), got %d", hybridPubSize, len(pub))
	}
	pk, err := hpke.MLKEM768X25519().NewPublicKey(pub)
	if err != nil {
		return interpreter.Null(), dataerr.New("crypto", "crypto.wrap: invalid mlkem768x25519 public key: %v", err)
	}
	if err := checkX25519Public(pub[mlkem.EncapsulationKeySize768:]); err != nil {
		return interpreter.Null(), fmt.Errorf("crypto.wrap: mlkem768x25519 X25519 half: %w", err)
	}
	out, err := hpke.Seal(pk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), nil, plaintext)
	if err != nil {
		return interpreter.Null(), fmt.Errorf("crypto.wrap: %v", err)
	}
	return interpreter.BytesVal(out), nil
}

// hpkeOpen implements unwrap("hpke-mlkem768x25519", box, privateKey). Every
// failure past the length check is the one authentication error.
func hpkeOpen(sealed, priv []byte) (interpreter.Value, error) {
	k, err := hybridPrivate("unwrap", priv)
	if err != nil {
		return interpreter.Null(), err
	}
	if len(sealed) < hybridEncSize+hpkeTagSize {
		return interpreter.Null(), dataerr.New("crypto", "crypto.unwrap: an hpke-mlkem768x25519 box is at least %d bytes, got %d", hybridEncSize+hpkeTagSize, len(sealed))
	}
	pt, err := hpke.Open(k, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), nil, sealed)
	if err != nil {
		return interpreter.Null(), dataerr.New("crypto", "crypto.unwrap: authentication failed (wrong key or tampered data)")
	}
	if pt == nil {
		pt = []byte{}
	}
	return interpreter.BytesVal(pt), nil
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
