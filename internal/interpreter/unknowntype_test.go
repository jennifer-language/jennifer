// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// TestUnknownDeclaredTypeFailsAtLoad: a declared type naming no struct or
// enum fails the program before its first statement, wherever the type is
// written and even in code that never runs, at the position it is written
// (M31.15).
func TestUnknownDeclaredTypeFailsAtLoad(t *testing.T) {
	cases := []struct {
		name string
		src  string
		pos  string
	}{
		{"return type of an uncalled function", "io.printf(\"start\\n\");\nfunc never() as Read { return null; }", "at 3:1:"},
		{"parameter of an uncalled function", "io.printf(\"start\\n\");\nfunc never(x as Read) { }", "at 3:12:"},
		{"struct field", "io.printf(\"start\\n\");\ndef struct Box {\n    inner as Read\n};", "at 4:5:"},
		{"enum variant field", "io.printf(\"start\\n\");\ndef enum E { A { r as Read } };", "at 3:18:"},
		{"def in an untaken branch", "io.printf(\"start\\n\");\nif (false) { def x as list of Read init []; }", "at 3:14:"},
		{"def in a spawn body never run", "io.printf(\"start\\n\");\nfunc never() { def t as task of int init spawn { def m as map of string to Read init {}; return 1; }; }", "at 3:50:"},
		{"func signature", "io.printf(\"start\\n\");\nfunc never(g as func(Read) as bool) { }", "at 3:12:"},
		{"the first in source order", "io.printf(\"start\\n\");\nfunc b(x as Second) { }\nfunc a(x as First) { }", "\"Second\""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := run(t, "use io;\n"+tc.src)
			if err == nil {
				t.Fatalf("ran without error, printed %q", out)
			}
			if out != "" {
				t.Errorf("printed %q before failing; want nothing", out)
			}
			if !strings.Contains(err.Error(), "unknown struct type") || !strings.Contains(err.Error(), tc.pos) {
				t.Errorf("error %q, want an unknown struct type at %s", err, tc.pos)
			}
		})
	}
}

// TestKnownDeclaredTypesStillLoad: the load-time check accepts the program's
// own structs and enums, in any order of declaration, and Error.
func TestKnownDeclaredTypesStillLoad(t *testing.T) {
	src := `use io;
func make() as Box { return Box{inner: Inner{n: 1}}; }
def struct Box { inner as Inner };
def struct Inner { n as int };
def enum Mode { On, Off };
func pick(m as Mode, e as Error) as list of Mode { return [$m]; }
io.printf("%d\n", make().inner.n);`
	out, err := run(t, src)
	if err != nil {
		t.Fatal(err)
	}
	if out != "1\n" {
		t.Fatalf("got %q", out)
	}
}
