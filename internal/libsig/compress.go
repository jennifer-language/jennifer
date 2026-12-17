// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("compress", "compress")
	add("compress", `
owned pack(string, bytes, compress.PackOptions?) bytes -- Compresses the data with "gzip", "zlib", "deflate" (raw) or "lzw" (PDF / TIFF), at the options' level ("fast", "default", "best"; lzw only "default").
owned packWith(string, bytes, compress.PackOptions) bytes -- Deprecated alias of compress.pack with options (removed in 0.32.0).
owned unpack(string, bytes, compress.UnpackOptions?) bytes -- Decompresses the data with the named algorithm; throws kind "limit" past the output cap (256 MiB, 32 MiB on jennifer-tiny, or the options' maxBytes).
owned unpackWith(string, bytes, compress.UnpackOptions) bytes -- Deprecated alias of compress.unpack with options (removed in 0.32.0).
stream(string, compress.PackOptions?) compress.Stream -- Opens a streaming compressor for "gzip", "zlib" or "deflate" at the options' level, the default without.
streamWith(string, compress.PackOptions) compress.Stream -- Deprecated alias of compress.stream with options (removed in 0.32.0).
update(compress.Stream, bytes) null -- Feeds one chunk of input into the compressor; throws kind "closed" on a finalized or discarded stream.
owned finalize(compress.Stream) bytes -- Closes the compressor and returns the full compressed output, consuming the handle.
discard(compress.Stream) null -- Drops the compressor without returning output; does nothing on a finalized or discarded stream.
`)
}
