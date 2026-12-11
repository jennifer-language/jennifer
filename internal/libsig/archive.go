// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("archive", "archive")
	add("archive", `
owned pack(string, list of archive.Entry) bytes -- Bundles the entries into a "tar", "zip" or "tar.gz" container in list order; refuses unsafe names and modes.
owned unpack(string, bytes) list of archive.Entry -- Reads the regular files of a "tar", "zip" or "tar.gz" container under default size caps, refusing unsafe names and links.
owned unpackWith(string, bytes, archive.UnpackOptions) list of archive.Entry -- Reads a container like unpack with caller-set size and count caps, optionally skipping symlink and special members.
`)
}
