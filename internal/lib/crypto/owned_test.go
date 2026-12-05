// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package cryptolib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOwnedResults covers every crypto builtin registered with
// RegisterNamespacedOwned, for each algorithm family it takes. A Keypair or
// Encapsulation must not hold one buffer in both fields (a raw ed25519
// private key ends with the public key, so a sub-slice is an easy mistake).
func TestOwnedResults(t *testing.T) {
	must := func(v runtime.Value, err error) runtime.Value {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return v
	}
	s, b := opStr, opBytes
	fld := func(v runtime.Value, name string) runtime.Value {
		return b(append([]byte(nil), opField(v, name)...))
	}
	msg := b([]byte("attack at dawn, sixteen bytes!!!"))
	empty := b([]byte{})
	key16, key32 := b(make([]byte, 16)), b(make([]byte, 32))
	iv := b(make([]byte, 16))
	salt := b([]byte("0123456789abcdef"))

	ownedtest.Check(t, "randBytes", ownedtest.Func(t, randBytesFn, runtime.IntVal(16)))
	ownedtest.Check(t, "randBytes 0", ownedtest.Func(t, randBytesFn, runtime.IntVal(0)))
	for algo, p := range map[string]runtime.Value{
		"hkdf-sha256":   kdfParams([]byte("ctx"), nil),
		"pbkdf2-sha256": kdfParams(nil, map[string]int64{"iterations": 10}),
		"argon2id":      kdfParams(nil, map[string]int64{"time": 1, "memoryKiB": 64, "threads": 1}),
		"scrypt":        kdfParams(nil, map[string]int64{"n": 16, "r": 1, "p": 1}),
	} {
		args := []runtime.Value{s(algo), msg, salt, runtime.IntVal(32), p}
		ownedtest.Check(t, "deriveKey "+algo, ownedtest.Func(t, deriveKeyFn, args...), args...)
	}
	for algo, nonceLen := range map[string]int{"aes-gcm": 12, "chacha20-poly1305": 12, "xchacha20-poly1305": 24} {
		nonce := b(make([]byte, nonceLen))
		for _, pt := range []runtime.Value{msg, empty} {
			box := must(encryptFn(noCtx, []runtime.Value{s(algo), pt, key32, nonce, empty}))
			ownedtest.Check(t, "encrypt "+algo, ownedtest.Func(t, encryptFn, s(algo), pt, key32, nonce, empty), pt, key32, nonce)
			ownedtest.Check(t, "decrypt "+algo, ownedtest.Func(t, decryptFn, s(algo), box, key32, nonce, empty), box, key32, nonce)
		}
	}
	for _, algo := range blockAlgos {
		k, v := key16, iv
		switch algo {
		case "aes-ecb-nopad", "aes-ecb-pkcs7", "rc4":
			v = runtime.Null()
		}
		ct := must(blockEncryptFn(noCtx, []runtime.Value{s(algo), msg, k, v}))
		ownedtest.Check(t, "blockEncrypt "+algo, ownedtest.Func(t, blockEncryptFn, s(algo), msg, k, v), msg, k, v)
		ownedtest.Check(t, "blockDecrypt "+algo, ownedtest.Func(t, blockDecryptFn, s(algo), ct, k, v), ct, k, v)
	}
	keys := map[string]runtime.Value{}
	for _, algo := range []string{"ed25519", "x25519", "mlkem768", "mlkem1024", "mlkem768x25519", "mldsa65", "rsa2048", "p256"} {
		ownedtest.Check(t, "keypair "+algo, ownedtest.Func(t, keypairFn, s(algo)))
		kp := must(keypairFn(noCtx, []runtime.Value{s(algo)}))
		keys[algo] = kp
		priv := fld(kp, "private")
		ownedtest.Check(t, "publicKey "+algo, ownedtest.Func(t, publicKeyFn, s(algo), priv), priv)
	}
	for _, algo := range []string{"ed25519", "mldsa65", "ecdsa-sha256", "rsa-pss-sha256"} {
		kp := keys[map[string]string{"ed25519": "ed25519", "mldsa65": "mldsa65", "ecdsa-sha256": "p256", "rsa-pss-sha256": "rsa2048"}[algo]]
		priv := fld(kp, "private")
		ownedtest.Check(t, "sign "+algo, ownedtest.Func(t, signFn, s(algo), msg, priv), msg, priv)
	}
	xa, xb := keys["x25519"], must(keypairFn(noCtx, []runtime.Value{s("x25519")}))
	xPriv, xPub := fld(xa, "private"), fld(xb, "public")
	ownedtest.Check(t, "agree", ownedtest.Func(t, agreeFn, s("x25519"), xPriv, xPub), xPriv, xPub)
	mlPub, mlPriv := fld(keys["mlkem768"], "public"), fld(keys["mlkem768"], "private")
	ownedtest.Check(t, "encapsulate", ownedtest.Func(t, encapsulateFn, s("mlkem768"), mlPub), mlPub)
	ct := b(opField(must(encapsulateFn(noCtx, []runtime.Value{s("mlkem768"), mlPub})), "ciphertext"))
	ownedtest.Check(t, "decapsulate", ownedtest.Func(t, decapsulateFn, s("mlkem768"), ct, mlPriv), ct, mlPriv)
	rsaPub, rsaPriv := fld(keys["rsa2048"], "public"), fld(keys["rsa2048"], "private")
	for algo, kp := range map[string][2]runtime.Value{
		"rsa-oaep-sha256":     {rsaPub, rsaPriv},
		"nacl-sealedbox":      {fld(xa, "public"), xPriv},
		"hpke-mlkem768x25519": {fld(keys["mlkem768x25519"], "public"), fld(keys["mlkem768x25519"], "private")},
	} {
		for _, pt := range []runtime.Value{msg, empty} {
			wrapped := must(wrapFn(noCtx, []runtime.Value{s(algo), pt, kp[0]}))
			ownedtest.Check(t, "wrap "+algo, ownedtest.Func(t, wrapFn, s(algo), pt, kp[0]), pt, kp[0])
			ownedtest.Check(t, "unwrap "+algo, ownedtest.Func(t, unwrapFn, s(algo), wrapped, kp[1]), wrapped, kp[1])
		}
	}
	ownedtest.Check(t, "mtweiKeygen", ownedtest.Func(t, mtweiKeygenFn))
	validator := must(mtweiIdFn(noCtx, []runtime.Value{s("admin"), s("pw"), salt}))
	ownedtest.Check(t, "mtweiId", ownedtest.Func(t, mtweiIdFn, s("admin"), s("pw"), salt), salt)
	cPriv, cPub := mustKeygen(t, nil)
	_, sPub := mustKeygen(t, validator.Bytes())
	mArgs := []runtime.Value{b(cPriv), b(sPub), b(cPub), validator}
	ownedtest.Check(t, "mtweiClientKey", ownedtest.Func(t, mtweiClientKeyFn, mArgs...), mArgs...)
	ecPriv := fld(keys["p256"], "private")
	jwk := must(jwkPublicFn(noCtx, []runtime.Value{ecPriv}))
	ownedtest.Check(t, "jwkToPem", ownedtest.Func(t, jwkToPemFn, jwk))
	domains := runtime.ListVal(parser.PrimitiveType(parser.TypeString), []runtime.Value{s("example.org")})
	ownedtest.Check(t, "csr", ownedtest.Func(t, csrFn, ecPriv, domains), ecPriv, domains)
}
