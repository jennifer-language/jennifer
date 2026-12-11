// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("crc", `
compute(string, bytes) bytes -- Returns the "crc32" (IEEE, 4 bytes) or "crc64" (CRC-64/XZ, 8 bytes) checksum of the data, big-endian.
stream(string) crc.Stream -- Opens a streaming checksum handle for "crc32" or "crc64"; at most 4096 are open at once.
update(crc.Stream, bytes) null -- Feeds one chunk of data into the stream; throws kind "closed" on a finalized or discarded stream.
finalize(crc.Stream) bytes -- Returns the big-endian checksum of everything fed to the stream and consumes the handle.
discard(crc.Stream) null -- Drops the stream without computing its checksum; does nothing on a finalized or discarded stream.
`)
}
