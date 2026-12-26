// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("compress", "compress")
	add("compress", `
owned pack(string, bytes, compress.PackOptions?) bytes -- Compresses the data with "gzip", "zlib", "deflate" (raw) or "lzw" (PDF / TIFF), at the options' level ("fast", "default", "best"; lzw only "default").
owned unpack(string, bytes, compress.UnpackOptions?) bytes -- Decompresses the data with the named algorithm; throws kind "limit" past the output cap (256 MiB, 32 MiB on jennifer-tiny, or the options' maxBytes).
stream(string, compress.PackOptions?) compress.Stream -- Opens a streaming compressor for "gzip", "zlib" or "deflate" at the options' level, the default without.
update(compress.Stream, bytes) null -- Feeds one chunk of input into the compressor; throws kind "closed" on a finalized or discarded stream.
owned finalize(compress.Stream) bytes -- Closes the compressor and returns the full compressed output, consuming the handle.
discard(compress.Stream) null -- Drops the compressor without returning output; does nothing on a finalized or discarded stream.
`)
}
