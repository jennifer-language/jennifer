// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import "testing"

// A directive takes exactly one `#`: `## lint-disable: ...` is an ordinary
// comment, as the docs say, and suppresses nothing.
func TestDoubledMarkerIsAComment(t *testing.T) {
	if _, kind, _ := parseDirective("# lint-disable: L101"); kind != dirLine {
		t.Errorf("single marker: kind %d, want a line directive", kind)
	}
	for _, c := range []string{"## lint-disable: L101", "## lint-disable-file: L101"} {
		if _, kind, err := parseDirective(c); kind != dirNone || err != nil {
			t.Errorf("%q: kind %d, err %v, want an ordinary comment", c, kind, err)
		}
	}
}
