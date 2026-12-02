// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("path", `
base(string) string
dir(string) string
ext(string) string
stem(string) string
join(string, string...) string
clean(string) string
isAbs(string) bool
owned split(string) list of string
`)
}
