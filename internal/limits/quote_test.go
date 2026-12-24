// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package limits

import (
	"strings"
	"testing"
)

func TestQuote(t *testing.T) {
	long := strings.Repeat("é", maxQuotedRunes)
	for in, want := range map[string]string{
		"":               `""`,
		"a\nb":           `"a\nb"`,
		"\xff":           `"\xff"`,
		long:             `"` + long + `"`,
		long + "x":       `"` + long + `"...`,
		long + long + "": `"` + long + `"...`,
	} {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%.20q...) = %s, want %s", in, got, want)
		}
	}
}
