// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("hash", "-- note: `equal` is constant-time: compare MACs with it.")
	add("hash", `
owned compute(string, bytes) bytes -- Returns the raw digest of the data under the named algorithm ("md5", "sha1", "sha256", "sha512", SHA-3, BLAKE2, ...).
owned hmac(string, bytes, bytes) bytes -- Returns the RFC 2104 HMAC of the message (second argument) under the key (third) with the named digest algorithm.
equal(bytes, bytes) bool -- Reports in constant time whether two byte values are identical; different lengths compare unequal.
stream(string) hash.Stream -- Opens a streaming digest handle for the named algorithm; at most 4096 are open at once.
update(hash.Stream, bytes) null -- Feeds one chunk of data into the stream; throws kind "closed" on a finalized or discarded stream.
owned finalize(hash.Stream) bytes -- Returns the digest of everything fed to the stream and consumes the handle.
discard(hash.Stream) null -- Drops the stream without computing its digest; does nothing on a finalized or discarded stream.
`)
}
