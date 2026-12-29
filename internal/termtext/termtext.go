// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package termtext makes text the tools did not write themselves (a line of
// source, say) safe to print on a terminal.
package termtext

import (
	"fmt"
	"strings"
	"unicode"
)

// Escape returns s with each control character except a tab written as
// `\uXXXX`, the form a test report uses, so a line of source cannot send the
// terminal an escape sequence. The Unicode line separators count as controls,
// and so do the bidirectional controls (IsBidiControl).
func Escape(s string) string {
	if strings.IndexFunc(s, isControl) < 0 {
		return s
	}
	var sb strings.Builder
	for _, r := range s {
		if isControl(r) {
			fmt.Fprintf(&sb, `\u%04x`, r)
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func isControl(r rune) bool {
	return r != '\t' && (unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || IsBidiControl(r))
}

// IsBidiControl reports whether r is one of the characters that change the
// direction text is shown in (the marks, embeddings, overrides and isolates),
// which can make a line read differently from what it says.
func IsBidiControl(r rune) bool { return unicode.Is(unicode.Bidi_Control, r) }
