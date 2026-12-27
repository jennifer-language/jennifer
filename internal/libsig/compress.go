// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("compress", "compress")
	add("compress", `
owned pack(string, bytes, compress.PackOptions?) bytes -- Compresses the data with "gzip", "zlib", "deflate" (raw) or "lzw" (PDF / TIFF), at the options' level ("fast", "default", "best"; lzw only "default").
owned unpack(string, bytes, compress.UnpackOptions?) bytes -- Decompresses pack's formats, "ccittg4" (needs options.columns), "packbits" or "runlength"; throws kind "limit" past the cap (256 MiB, tiny 32, or maxBytes).
stream(string, compress.PackOptions?) compress.Stream -- Opens a streaming compressor for "gzip", "zlib" or "deflate" at the options' level, the default without.
update(compress.Stream, bytes) null -- Feeds one chunk of input into the compressor; throws kind "closed" on a finalized or discarded stream.
owned finalize(compress.Stream) bytes -- Closes the compressor and returns the full compressed output, consuming the handle.
discard(compress.Stream) null -- Drops the compressor without returning output; does nothing on a finalized or discarded stream.
`)
}
