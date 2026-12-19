// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("archive", "archive")
	add("archive", "-- note: `unpack` refuses absolute names, `..` and special files (`skipSpecial` drops them).")
	add("archive", `
owned pack(string, list of archive.Entry) bytes -- Bundles the entries into a "tar", "zip" or "tar.gz" container in list order; refuses unsafe names and modes.
owned unpack(string, bytes, archive.UnpackOptions?) list of archive.Entry -- Reads the regular files of a "tar", "zip" or "tar.gz" container under size and count caps (default or the options'), refusing unsafe names and links.
owned unpackWith(string, bytes, archive.UnpackOptions) list of archive.Entry -- Deprecated alias of archive.unpack with options (removed in 0.32.0).
`)
}
