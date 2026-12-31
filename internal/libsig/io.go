// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("io", "io")
	add("io", "-- note: No C flags: `%-20s` is `%s|pad=20|align=left`; quote other modifier values: `%a|sep=\" | \"`.")
	add("io", `
# the first argument is always the format (one non-string value: lint L302)
printf(string, any...) null -- Formats the arguments with the format string and writes the result to stdout.
eprintf(string, any...) null -- Formats the arguments with the format string and writes the result to stderr.
sprintf(string, any...) string -- Formats the arguments with the format string and returns the result.
capture(func) string -- Calls the function and returns what the calling task wrote to stdout meanwhile, at most 64 MiB; an error of the function passes through.
readLine(string?) string -- Reads one line from stdin without its line ending, after writing the optional prompt; throws at end of input.
eof() bool -- Reports whether the next stdin read would return less than requested.
readBytes(int) bytes -- Reads up to the count of bytes from stdin; returns fewer at end of input.
readChars(int) string -- Reads up to the count of runes from stdin as UTF-8; returns fewer at end of input.
readLines() list of string -- Reads all remaining stdin lines into a list, each without its line ending.
`)
}
