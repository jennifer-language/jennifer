// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("uuid", "uuid")
	add("uuid", "-- note: `v7` is time-ordered, not secret: `v4` for tokens.")
	add("uuid", `
v4() string -- Returns a new random version 4 UUID in 8-4-4-4-12 hex form, drawn from the secure random source.
v7() string -- Returns a new time-ordered version 7 UUID whose string order follows creation order within the process.
owned parse(string) bytes -- Returns the 16 bytes of a well-formed UUID string; throws kind "uuid" on malformed input.
isValid(string) bool -- Reports whether the string is a well-formed 8-4-4-4-12 UUID.
version(string) int -- Returns the UUID's version digit (0 for the nil UUID); throws kind "uuid" on malformed input.
`)
}
