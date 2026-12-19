// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("encoding", "encoding")
	add("encoding", "-- note: Text and bytes convert only via `encode` / `decode` (exact codec names); the decoders accept canonical input only.")
	add("encoding", `
isAscii(bytes) bool -- Reports whether every byte is below 0x80; empty data is ASCII.
lenBytes(string) int -- Returns the byte length of the string's UTF-8 encoding.
lenRunes(bytes) int -- Returns the rune count of valid UTF-8 data; throws kind "encoding" on invalid UTF-8.
toText(string, bytes) string -- Renders the data as text in the format ("hex", "base64", "base64-url", "base32", "ascii85", "z85", "uri-percent", ...).
owned fromText(string, string) bytes -- Decodes text in the named format back to bytes; non-canonical or malformed input throws kind "encoding".
owned encode(string, string) bytes -- Encodes the string to bytes in the codec ("utf-8", "utf-16", "iso-8859-1", "windows-1252", ...); unmappable runes throw.
decode(string, bytes) string -- Decodes bytes in the codec to a string; undefined bytes or malformed Unicode throw kind "encoding".
owned codecs() list of string -- Returns every registered codec name in registration order.
owned parseForm(string) map of string to string -- Parses an application/x-www-form-urlencoded body or query string; a repeated key keeps its last value.
owned parseCookies(string) map of string to string -- Parses a Cookie header into name to raw value; the first of a repeated name wins.
owned parseMultipart(string, bytes) list of encoding.FormPart -- Parses a multipart/form-data body using the boundary from the content type into its parts.
`)
}
