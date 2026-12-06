// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("crypto", "crypto")
	add("crypto", `
owned randBytes(int) bytes
randInt(int, int) int
owned deriveKey(string, bytes, bytes, int, crypto.KdfParams) bytes
owned encrypt(string, bytes, bytes, bytes, bytes) bytes
owned decrypt(string, bytes, bytes, bytes, bytes) bytes
owned blockEncrypt(string, bytes, bytes, bytes|null) bytes
owned blockDecrypt(string, bytes, bytes, bytes|null) bytes
owned sign(string, bytes, bytes) bytes
verify(string, bytes, bytes, bytes) bool
owned keypair(string) crypto.Keypair
owned publicKey(string, bytes) bytes
owned agree(string, bytes, bytes) bytes
owned encapsulate(string, bytes) crypto.Encapsulation
owned decapsulate(string, bytes, bytes) bytes
owned wrap(string, bytes, bytes) bytes
owned unwrap(string, bytes, bytes) bytes
hashPassword(string, bytes) string
verifyPassword(bytes, string) bool
owned mtweiKeygen() crypto.Keypair
owned mtweiId(string, string, bytes) bytes
owned mtweiClientKey(bytes, bytes, bytes, bytes) bytes
jwkPublic(bytes) string
owned jwkToPem(string) bytes
owned csr(bytes, list of string) bytes
owned privateKeyPem(string, bytes) bytes
owned publicKeyPem(string, bytes) bytes
owned privateKeyFromPem(string, bytes) bytes
owned publicKeyFromPem(string, bytes) bytes
`)
}
