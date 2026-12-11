// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("intl", `
load(string, map of string to string) null -- Merges the map of translations into the catalog of the language; the first language loaded becomes the default.
setLocale(string) null -- Sets the current locale, which must have a catalog loaded for itself or its base language.
locale() string -- Returns the current normalized locale, "" until one is set.
tr(string, map of string to any?) string -- Translates the key via the locale, base language, default language then the key itself, filling %name% placeholders from the map.
formatNumber(string, int|float|decimal.Decimal, int) string -- Formats the number with exactly the given fraction digits (0 to 20), rounded half to even, as the locale writes numbers.
`)
}
