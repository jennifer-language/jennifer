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
// terminal an escape sequence. The Unicode line separators count as controls.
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
	return r != '\t' && (unicode.IsControl(r) || r == '\u2028' || r == '\u2029')
}
