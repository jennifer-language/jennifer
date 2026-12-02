// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("regex", `
matches(string, string) bool
owned find(string, string) regex.Match
owned findAll(string, string) list of regex.Match
replace(string, string, string) string
owned split(string, string) list of string
escape(string) string
`)
}
