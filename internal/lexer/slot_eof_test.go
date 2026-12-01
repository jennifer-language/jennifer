// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lexer

import (
	"errors"
	"strings"
	"testing"
)

// Input ending inside a slot, a string or comment in a slot, or an escape is
// incomplete (AtEOF, the REPL reads on); a `#` comment that swallows the
// slot's `}` says so.
func TestSlotEndOfInputIsIncomplete(t *testing.T) {
	for _, src := range []string{
		`def s as string init "a {`,
		`def s as string init "a { "b`,
		`def s as string init "a { /* c`,
		`def s as string init "a \`,
		`def s as string init "a { "b\`,
	} {
		_, err := TokenizeWithFile(src, "x.j")
		var le *LexError
		if !errors.As(err, &le) || !le.AtEOF {
			t.Errorf("%q: %v, want an error at the end of input", src, err)
		}
	}
	_, err := TokenizeWithFile("def s as string init \"{$x # c}\";\n", "x.j")
	if err == nil || !strings.Contains(err.Error(), "`#` comment") {
		t.Errorf("slot with a # comment: %v", err)
	}
}
