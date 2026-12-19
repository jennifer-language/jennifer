// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("regex", `
-- note: RE2: no backreferences or lookaround; indices count runes.
matches(string, string) bool -- Reports whether the RE2 pattern matches anywhere in the string.
owned find(string, string) regex.Match -- Returns the first match of the pattern in the string, or a Match with start -1 when there is none.
owned findAll(string, string) list of regex.Match -- Returns every non-overlapping match of the pattern in the string, left to right.
replace(string, string, string) string -- Replaces every match of the pattern in the string with the replacement, expanding $1 and ${name} to captured groups.
owned split(string, string) list of string -- Splits the string at every match of the pattern.
escape(string) string -- Returns the string with its regex metacharacters escaped so it matches literally.
`)
}
