// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package termtext

import "testing"

func TestEscape(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		"plain\ttext ä 😀":        "plain\ttext ä 😀",
		"# \x1b[2J":              `# \u001b[2J`,
		"a\u202eb\u2066c\u200fd": `a\u202eb\u2066c\u200fd`,
		"\x07\x7f\u0085\u2028":   `\u0007\u007f\u0085\u2028`,
	} {
		if got := Escape(in); got != want {
			t.Errorf("Escape(%q) = %q, want %q", in, got, want)
		}
	}
}
