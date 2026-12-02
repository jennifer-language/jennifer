// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("archive", "archive")
	add("archive", `
owned pack(string, list of archive.Entry) bytes
owned unpack(string, bytes) list of archive.Entry
owned unpackWith(string, bytes, archive.UnpackOptions) list of archive.Entry
`)
}
