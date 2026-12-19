// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("strings", `
-- note: Rune-indexed; an empty substring, separator or old string throws.
upper(string) string -- Returns the string converted to upper case (Unicode-aware).
lower(string) string -- Returns the string converted to lower case (Unicode-aware).
fold(string) string -- Returns the string with common Latin diacritics removed for a sort or search key, keeping case.
contains(string, string) bool -- Reports whether the substring occurs in the string.
startsWith(string, string) bool -- Reports whether the string begins with the prefix.
endsWith(string, string) bool -- Reports whether the string ends with the suffix.
indexOf(string, string, int?) int -- Returns the rune index of the first occurrence of the substring, searching from an optional rune offset, or -1 if not found.
lastIndexOf(string, string) int -- Returns the rune index of the last occurrence of the substring, or -1 if not found.
count(string, string) int -- Returns the number of non-overlapping occurrences of the non-empty substring.
trim(string) string -- Returns the string with leading and trailing Unicode white space removed.
trimLeft(string) string -- Returns the string with leading Unicode white space removed.
trimRight(string) string -- Returns the string with trailing Unicode white space removed.
trimPrefix(string, string) string -- Returns the string without the prefix, removed once, or the string unchanged if it does not start with it.
trimSuffix(string, string) string -- Returns the string without the suffix, removed once, or the string unchanged if it does not end with it.
trimSet(string, string) string -- Returns the string with leading and trailing runes that occur in the cutset removed.
trimLeftSet(string, string) string -- Returns the string with leading runes that occur in the cutset removed.
trimRightSet(string, string) string -- Returns the string with trailing runes that occur in the cutset removed.
replace(string, string, string) string -- Returns the string with every occurrence of the non-empty old substring replaced by the new one.
replicate(string, int) string -- Returns the string repeated a non-negative number of times.
owned split(string, string) list of string -- Splits the string at every occurrence of the non-empty separator, keeping empty segments.
owned chars(string) list of string -- Returns one single-rune string per Unicode code point of the string.
owned graphemes(string) list of string -- Returns the extended grapheme clusters (UAX #29) of the string, the user-perceived characters.
owned normalize(string, string) string -- Returns the string in the Unicode normalization form ("nfc", "nfd", "nfkc" or "nfkd"); a result over the string cap throws "limit".
isNormalized(string, string) bool -- Reports whether the string is already in the Unicode normalization form, without building a copy.
join(list of string, string?) string -- Concatenates the list of strings with the optional separator (default empty) between entries.
`)
}
