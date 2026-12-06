// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("compress", "compress")
	add("compress", `
owned pack(string, bytes, string?) bytes
owned packWith(string, bytes, compress.PackOptions) bytes
owned unpack(string, bytes) bytes
owned unpackWith(string, bytes, compress.UnpackOptions) bytes
stream(string, string?) compress.Stream
streamWith(string, compress.PackOptions) compress.Stream
update(compress.Stream, bytes) null
owned finalize(compress.Stream) bytes
discard(compress.Stream) null
`)
}
