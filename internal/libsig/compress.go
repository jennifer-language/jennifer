// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("compress", "compress")
	add("compress", `
owned pack(string, bytes) bytes -- Compresses the data with "gzip", "zlib", "deflate" (raw) or "lzw" (PDF / TIFF form).
owned packWith(string, bytes, compress.PackOptions) bytes -- Compresses the data like pack at the options' level ("fast", "default", "best"); not for "lzw".
owned unpack(string, bytes) bytes -- Decompresses the data with the named algorithm; throws kind "limit" past 256 MiB of output (32 MiB on jennifer-tiny).
owned unpackWith(string, bytes, compress.UnpackOptions) bytes -- Decompresses the data like unpack with a caller-set output cap and, for "lzw", the late-change variant.
stream(string) compress.Stream -- Opens a streaming compressor for "gzip", "zlib" or "deflate" at the default level.
streamWith(string, compress.PackOptions) compress.Stream -- Opens a streaming compressor like stream at the options' compression level.
update(compress.Stream, bytes) null -- Feeds one chunk of input into the compressor; throws kind "closed" on a finalized or discarded stream.
owned finalize(compress.Stream) bytes -- Closes the compressor and returns the full compressed output, consuming the handle.
discard(compress.Stream) null -- Drops the compressor without returning output; does nothing on a finalized or discarded stream.
`)
}
