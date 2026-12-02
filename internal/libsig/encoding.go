// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("encoding", "encoding")
	add("encoding", `
isAscii(bytes) bool
lenBytes(string) int
lenRunes(bytes) int
toText(string, bytes) string
owned fromText(string, string) bytes
owned encode(string, string) bytes
decode(string, bytes) string
owned codecs() list of string
owned parseForm(string) map of string to string
owned parseCookies(string) map of string to string
owned parseMultipart(string, bytes) list of encoding.FormPart
`)
}
