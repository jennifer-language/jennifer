// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package testinglib_test

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The TAP YAML block of a multi-line message parses back to the message, also
// when its first line starts with spaces (which, without an indentation
// indicator, set the block's indentation and left later lines outside it).
func TestReportTAPMessageYAMLParses(t *testing.T) {
	msg := "  lead\nsecond\n    deeper"
	out, err := runProg(t, `
		use io;
		use testing;
		func failing() { throw Error{kind: "assertion", message: "  lead\nsecond\n    deeper", file: "", line: 0, col: 0}; }
		testing.run("failing");
		io.printf("%s", testing.report("tap", testing.results()));
	`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	start := strings.Index(out, "  ---\n")
	end := strings.Index(out, "  ...\n")
	if start < 0 || end < start {
		t.Fatalf("no YAML block in:\n%s", out)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(out[start+len("  ---\n"):end]), &doc); err != nil {
		t.Fatalf("YAML block does not parse: %v\n%s", err, out)
	}
	if got, _ := doc["message"].(string); strings.TrimRight(got, "\n") != msg {
		t.Fatalf("message = %q, want %q", got, msg)
	}
}
