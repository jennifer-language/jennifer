// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// PEM forms of the raw keys crypto.keypair returns (M30.51): Ed25519, X25519
// and ML-DSA keys as a PKCS#8 "PRIVATE KEY" (the ML-DSA key seed-only, the
// form Go's crypto/x509 and TLS read) or a PKIX "PUBLIC KEY", and back. A
// PEM key is what crypto.csr and httpd.Options.keyPem take, so an ML-DSA
// certificate request needs no outside tool. RSA and EC keys are PEM already.
package cryptolib

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// pemAlgos are the raw-key algorithms with a PEM form.
var pemAlgos = []string{"ed25519", "x25519", "mldsa44", "mldsa65", "mldsa87"}

// pemAlgo checks algo for the PEM functions; RSA and EC names get a pointer
// to the PEM they already are.
func pemAlgo(fn, algo string) error {
	switch algo {
	case "ed25519", "x25519", "mldsa44", "mldsa65", "mldsa87":
		return nil
	case "rsa2048", "rsa3072", "rsa4096", "p256", "p384", "p521":
		return fmt.Errorf("crypto.%s: %q keys are PEM already (crypto.keypair returns them as PEM)", fn, algo)
	}
	return unknownAlgo(fn, algo, pemAlgos)
}

// privateKeyPemFn implements crypto.privateKeyPem(algo, privateKey) -> bytes.
func privateKeyPemFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "privateKeyPem"
	algo, err := opArgs(fn, "(algo, privateKey)", args, 2, -1)
	if err != nil {
		return runtime.Null(), err
	}
	if err := pemAlgo(fn, algo); err != nil {
		return runtime.Null(), err
	}
	key := args[1].Bytes()
	var k any
	switch algo {
	case "ed25519":
		k, err = ed25519Private(fn, key)
	case "x25519":
		k, err = x25519Private(fn, key)
	default:
		k, err = mldsaPrivate(fn, algo, key)
	}
	if err != nil {
		return runtime.Null(), err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return runtime.Null(), fmt.Errorf("crypto.%s: %v", fn, err)
	}
	return runtime.BytesVal(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), nil
}

// publicKeyPemFn implements crypto.publicKeyPem(algo, publicKey) -> bytes.
func publicKeyPemFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "publicKeyPem"
	algo, err := opArgs(fn, "(algo, publicKey)", args, 2, -1)
	if err != nil {
		return runtime.Null(), err
	}
	if err := pemAlgo(fn, algo); err != nil {
		return runtime.Null(), err
	}
	key := args[1].Bytes()
	var k any
	switch algo {
	case "ed25519":
		if len(key) != ed25519.PublicKeySize {
			return runtime.Null(), fmt.Errorf("crypto.%s: an ed25519 public key is %d raw bytes, got %d", fn, ed25519.PublicKeySize, len(key))
		}
		k = ed25519.PublicKey(key)
	case "x25519":
		if len(key) != x25519KeyLen {
			return runtime.Null(), fmt.Errorf("crypto.%s: an x25519 public key is %d raw bytes, got %d", fn, x25519KeyLen, len(key))
		}
		pk, perr := ecdh.X25519().NewPublicKey(key)
		if perr != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.%s: invalid x25519 public key: %v", fn, perr)
		}
		k = pk
	default:
		params := mldsaParams(algo)
		if len(key) != params.PublicKeySize() {
			return runtime.Null(), fmt.Errorf("crypto.%s: an %s public key is %d raw bytes, got %d", fn, algo, params.PublicKeySize(), len(key))
		}
		pk, perr := mldsa.NewPublicKey(params, key)
		if perr != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.%s: invalid %s public key: %v", fn, algo, perr)
		}
		k = pk
	}
	der, err := x509.MarshalPKIXPublicKey(k)
	if err != nil {
		return runtime.Null(), fmt.Errorf("crypto.%s: %v", fn, err)
	}
	return runtime.BytesVal(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil
}

// privateKeyFromPemFn implements crypto.privateKeyFromPem(algo, pem) -> bytes:
// the raw private key, as crypto.keypair returns it. A PEM that does not parse,
// or holds a key of another algorithm or parameter set, is kind "crypto".
func privateKeyFromPemFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "privateKeyFromPem"
	algo, err := opArgs(fn, "(algo, pem)", args, 2, -1)
	if err != nil {
		return runtime.Null(), err
	}
	if err := pemAlgo(fn, algo); err != nil {
		return runtime.Null(), err
	}
	block, err := decodePEM(fn, args[1].Bytes())
	if err != nil {
		return runtime.Null(), err
	}
	if block.Type != "PRIVATE KEY" {
		return runtime.Null(), dataerr.New("crypto", "crypto.%s: want a PKCS#8 \"PRIVATE KEY\" PEM block, got %q", fn, block.Type)
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return runtime.Null(), dataerr.New("crypto", "crypto.%s: %v", fn, err)
	}
	var raw []byte
	switch key := k.(type) {
	case ed25519.PrivateKey:
		if algo == "ed25519" {
			raw = []byte(key)
		}
	case *ecdh.PrivateKey:
		if algo == "x25519" && key.Curve() == ecdh.X25519() {
			raw = key.Bytes()
		}
	case *mldsa.PrivateKey:
		if key.PublicKey().Parameters() == mldsaParams(algo) && isMLDSA(algo) {
			raw = key.Bytes()
		}
	}
	if raw == nil {
		return runtime.Null(), dataerr.New("crypto", "crypto.%s: the PEM holds %s, not an %s key", fn, keyLabel(k), algo)
	}
	return runtime.BytesVal(raw), nil
}

// publicKeyFromPemFn implements crypto.publicKeyFromPem(algo, pem) -> bytes.
func publicKeyFromPemFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "publicKeyFromPem"
	algo, err := opArgs(fn, "(algo, pem)", args, 2, -1)
	if err != nil {
		return runtime.Null(), err
	}
	if err := pemAlgo(fn, algo); err != nil {
		return runtime.Null(), err
	}
	block, err := decodePEM(fn, args[1].Bytes())
	if err != nil {
		return runtime.Null(), err
	}
	if block.Type != "PUBLIC KEY" {
		return runtime.Null(), dataerr.New("crypto", "crypto.%s: want a PKIX \"PUBLIC KEY\" PEM block, got %q", fn, block.Type)
	}
	k, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return runtime.Null(), dataerr.New("crypto", "crypto.%s: %v", fn, err)
	}
	var raw []byte
	switch key := k.(type) {
	case ed25519.PublicKey:
		if algo == "ed25519" {
			raw = []byte(key)
		}
	case *ecdh.PublicKey:
		if algo == "x25519" && key.Curve() == ecdh.X25519() {
			raw = key.Bytes()
		}
	case *mldsa.PublicKey:
		if key.Parameters() == mldsaParams(algo) && isMLDSA(algo) {
			raw = key.Bytes()
		}
	}
	if raw == nil {
		return runtime.Null(), dataerr.New("crypto", "crypto.%s: the PEM holds %s, not an %s key", fn, keyLabel(k), algo)
	}
	return runtime.BytesVal(raw), nil
}

func isMLDSA(algo string) bool {
	return algo == "mldsa44" || algo == "mldsa65" || algo == "mldsa87"
}

// keyLabel names a parsed key for an error message.
func keyLabel(k any) string {
	switch key := k.(type) {
	case ed25519.PrivateKey, ed25519.PublicKey:
		return "an ed25519 key"
	case *ecdh.PrivateKey:
		return "an ECDH key on " + fmt.Sprint(key.Curve())
	case *ecdh.PublicKey:
		return "an ECDH key on " + fmt.Sprint(key.Curve())
	case *mldsa.PrivateKey:
		return "an " + mldsaName(key.PublicKey().Parameters()) + " key"
	case *mldsa.PublicKey:
		return "an " + mldsaName(key.Parameters()) + " key"
	}
	return fmt.Sprintf("a %T key", k)
}

func mldsaName(p mldsa.Parameters) string {
	for _, a := range []string{"mldsa44", "mldsa65", "mldsa87"} {
		if mldsaParams(a) == p {
			return a
		}
	}
	return "ML-DSA"
}
