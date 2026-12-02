// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("uuid", "uuid")
	add("uuid", `
v4() string
v7() string
owned parse(string) bytes
isValid(string) bool
version(string) int
`)
}
