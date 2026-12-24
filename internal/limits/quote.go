// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package limits

import "strconv"

// maxQuotedRunes is how much of a caller's text an error message quotes.
const maxQuotedRunes = 64

// Quote renders text from outside (an input that failed to parse, a pattern)
// for an error message: Go-quoted, so control characters cannot forge log
// lines, and cut after maxQuotedRunes characters, so a long input does not
// make a message, and a log line, of its own size.
func Quote(s string) string {
	n := 0
	for i := range s {
		if n == maxQuotedRunes {
			return strconv.Quote(s[:i]) + "..."
		}
		n++
	}
	return strconv.Quote(s)
}
