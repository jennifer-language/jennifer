// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("path", `
-- note: No I/O; not a filename sanitizer.
base(string) string -- Returns the last element of the path, dropping a trailing slash; "" gives ".".
dir(string) string -- Returns the path without its last element, cleaned; a bare name gives ".".
ext(string) string -- Returns the extension of the path including the leading dot, or "" when there is none.
stem(string) string -- Returns the last element of the path without its extension.
join(string, string...) string -- Joins the elements with the separator, dropping empty ones, and cleans the result.
clean(string) string -- Returns the shortest equivalent path, collapsing ".", ".." and repeated separators; "" gives ".".
isAbs(string) bool -- Reports whether the path is absolute.
owned split(string) list of string -- Splits the path into [dir, file], dir keeping its trailing separator so the two concatenate to the path.
`)
}
