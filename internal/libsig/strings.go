// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("strings", `
upper(string) string
lower(string) string
fold(string) string
contains(string, string) bool
startsWith(string, string) bool
endsWith(string, string) bool
indexOf(string, string, int?) int
lastIndexOf(string, string) int
count(string, string) int
trim(string) string
trimLeft(string) string
trimRight(string) string
trimPrefix(string, string) string
trimSuffix(string, string) string
trimSet(string, string) string
trimLeftSet(string, string) string
trimRightSet(string, string) string
replace(string, string, string) string
replicate(string, int) string
owned split(string, string) list of string
owned chars(string) list of string
owned graphemes(string) list of string
join(list of string, string?) string
`)
}
