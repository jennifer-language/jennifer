// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lexer

import (
	"strings"
	"testing"
)

// A source file must be UTF-8 with LF or CRLF line endings: invalid bytes were
// replaced with U+FFFD, and a lone CR ended no line (a `#` comment swallowed
// the rest of the file). A BOM is stripped at the start of a file only (the
// parser's test covers one in an interpolation slot).
func TestSourceTextChecked(t *testing.T) {
	bad := map[string]string{
		"latin-1":   "def s as string init \"caf\xe9\";\n",
		"comment":   "# caf\xe9\nuse io;\n",
		"lone CR":   "use io;\r# note\rexit 3;\r",
		"CR at end": "use io;\r",
	}
	for name, src := range bad {
		if _, err := TokenizeWithFile(src, "f.j"); err == nil {
			t.Errorf("%s: want a lex error", name)
		}
	}
	if _, err := TokenizeWithFile("use io;\r\nexit 0;\r\n", "f.j"); err != nil {
		t.Errorf("CRLF: %v", err)
	}
	if _, err := TokenizeWithFile("\ufeffuse io;\n", "f.j"); err != nil {
		t.Errorf("leading BOM: %v", err)
	}
	_, err := TokenizeWithFile("use io;\nio.printf(\"caf\xe9\");\n", "f.j")
	if le, ok := err.(*LexError); !ok || le.Line != 2 || le.Col != 15 || !strings.Contains(le.Msg, "0xE9") {
		t.Errorf("position: %v", err)
	}
}

// A slot's scanner copies comments and nested strings, slots included, whole:
// a brace inside them does not end the slot.
func TestSlotScannerSkipsCommentsAndNestedSlots(t *testing.T) {
	for _, src := range []string{
		"def s as string init \"{$x /* } */}\";\n",
		"def s as string init \"{$x # c }\n}\";\n",
		"def s as string init \"{ \"a{ \"b\" }\" }\";\n",
		"def s as string init \"{ \"a{ 'q\"' }\" }\";\n",
	} {
		if _, err := TokenizeWithFile(src, "f.j"); err != nil {
			t.Errorf("%q: %v", src, err)
		}
	}
}
