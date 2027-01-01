// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("crypto", "crypto")
	add("crypto", "-- note: On `jennifer-tiny` RSA, ECDSA, ML-KEM, ML-DSA, HPKE, PEM, JWK and `csr` throw. New code signs with `mldsa65` and wraps with `hpke-mlkem768x25519`; where a protocol lacks them, `p384`, not `p256` or `ed25519`. `deriveKey` has no defaults; never reuse an AEAD nonce.")
	add("crypto", `
owned randBytes(int) bytes -- Returns the given number of cryptographically secure random bytes (0 to 64 MiB).
randInt(int, int) int -- Returns a cryptographically secure uniform random int in the inclusive range from the low to the high bound.
owned deriveKey(string, bytes, bytes, int, crypto.KdfParams) bytes -- Derives the given number of key bytes from the secret and salt with "hkdf-<hash>", "pbkdf2-<hash>", "argon2id" or "scrypt".
owned encrypt(string, bytes, bytes, bytes, bytes) bytes -- Encrypts the plaintext with "aes-gcm", "chacha20-poly1305" or "xchacha20-poly1305" under the key, nonce and aad, appending the 16-byte tag.
owned decrypt(string, bytes, bytes, bytes, bytes) bytes -- Decrypts and authenticates an AEAD ciphertext; a wrong key, nonce or aad or a tampered box throws kind "crypto".
owned blockEncrypt(string, bytes, bytes, bytes|null) bytes -- Encrypts the data with an unauthenticated AES mode (ECB, CBC, CTR, CFB) or legacy "rc4" under the key and IV (null for ECB and RC4).
owned blockDecrypt(string, bytes, bytes, bytes|null) bytes -- Decrypts data encrypted by blockEncrypt with the same mode, key and IV; bad padding or unaligned input throws kind "crypto".
owned sign(string, bytes, bytes) bytes -- Signs the message with the private key using Ed25519, ML-DSA, RSA PKCS#1 v1.5, RSA-PSS or ECDSA (fixed-width R || S).
verify(string, bytes, bytes, bytes) bool -- Reports whether the signature over the message is valid for the public key; a malformed or wrong-type key throws.
owned keypair(string) crypto.Keypair -- Generates a fresh keypair for the algorithm ("ed25519", "x25519", "mlkem768", "mldsa65", "rsa2048", "p256", ...) in its native form.
owned publicKey(string, bytes) bytes -- Returns the public key belonging to a stored private key of the algorithm, in the form keypair uses.
owned agree(string, bytes, bytes) bytes -- Computes the 32-byte "x25519" shared secret from the own private key and the peer's public key; a low-order peer key throws.
owned encapsulate(string, bytes) crypto.Encapsulation -- Generates a fresh 32-byte shared secret and its ML-KEM ciphertext under the public key.
owned decapsulate(string, bytes, bytes) bytes -- Recovers the 32-byte ML-KEM shared secret from the ciphertext; a ciphertext for another key yields a useless secret, not an error.
owned wrap(string, bytes, bytes) bytes -- Encrypts the plaintext to the holder of the public key with RSA-OAEP, "nacl-sealedbox" or a post-quantum HPKE suite.
owned unwrap(string, bytes, bytes) bytes -- Decrypts data produced by wrap with the private key; every failure throws one indistinguishable kind "crypto" error.
hashPassword(string, bytes) string -- Hashes the password with "argon2id", "bcrypt" or "scrypt" and a fresh salt into a self-describing string.
verifyPassword(bytes, string) bool -- Reports in constant time whether the password matches the self-describing hash, taking algorithm and parameters from the hash.
owned mtweiKeygen() crypto.Keypair -- Generates a MikroTik EC-SRP client keypair: a 32-byte private scalar and a 33-byte compressed public key.
owned mtweiId(string, string, bytes) bytes -- Returns the 32-byte MikroTik EC-SRP validator SHA256(salt + SHA256(user ":" password)) for the router's 16-byte salt.
owned mtweiClientKey(bytes, bytes, bytes, bytes) bytes -- Returns the 32-byte MikroTik EC-SRP login proof from the private key, server key, client key and validator.
jwkPublic(bytes) string -- Returns the RFC 7638 canonical public JWK JSON of an RSA, EC or ML-DSA private key PEM.
owned jwkToPem(string) bytes -- Converts a public RSA, EC (P-256, P-384, P-521) or ML-DSA (kty AKP) JWK to a PKIX PUBLIC KEY PEM; a malformed JWK or off-curve point throws.
owned csr(bytes, list of string) bytes -- Returns a DER PKCS#10 certificate signing request for the domains (first is the common name), signed with the private key PEM.
owned privateKeyPem(string, bytes) bytes -- Wraps a raw Ed25519, X25519 or ML-DSA private key of the algorithm in a PKCS#8 PRIVATE KEY PEM.
owned publicKeyPem(string, bytes) bytes -- Wraps a raw Ed25519, X25519 or ML-DSA public key of the algorithm in a PKIX PUBLIC KEY PEM.
owned privateKeyFromPem(string, bytes) bytes -- Returns the raw private key of the algorithm from a PKCS#8 PEM, in the form keypair returns.
owned publicKeyFromPem(string, bytes) bytes -- Returns the raw public key of the algorithm from a PKIX PEM, in the form keypair returns.
`)
}
