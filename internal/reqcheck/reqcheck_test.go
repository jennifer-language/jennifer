// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package reqcheck

import (
	"fmt"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/version"
)

// withVersion runs fn with version.Version pinned to v (restored after), so the
// tests can exercise a real release build rather than the "dev" bypass.
func withVersion(v string, fn func()) {
	saved := version.Version
	version.Version = v
	defer func() { version.Version = saved }()
	fn()
}

func TestNoHeader(t *testing.T) {
	src := "# SPDX-License-Identifier: LGPL-3.0-only\nuse io;\nio.printf(\"hi\\n\");\n"
	if err := CheckRequirements(src, "prog.j"); err != nil {
		t.Errorf("no pragma should pass, got %v", err)
	}
}

func TestVersionFloor(t *testing.T) {
	src := "# pragma-jennifer-version: >=0.25.0\nuse io;\n"
	// A dev build satisfies every floor.
	withVersion("dev", func() {
		if err := CheckRequirements(src, "m.j"); err != nil {
			t.Errorf("dev build should bypass, got %v", err)
		}
	})
	withVersion("0.24.0-dev+7.abc", func() {
		if err := CheckRequirements(src, "m.j"); err != nil {
			t.Errorf("-dev build should bypass, got %v", err)
		}
	})
	// A clean release below the floor fails.
	withVersion("0.24.1", func() {
		err := CheckRequirements(src, "m.j")
		if err == nil || !strings.Contains(err.Error(), "requires jennifer >=0.25.0") {
			t.Errorf("expected floor error, got %v", err)
		}
	})
	// A clean release at or above the floor passes.
	withVersion("0.25.0", func() {
		if err := CheckRequirements(src, "m.j"); err != nil {
			t.Errorf("0.25.0 should satisfy >=0.25.0, got %v", err)
		}
	})
	withVersion("1.0.0", func() {
		if err := CheckRequirements(src, "m.j"); err != nil {
			t.Errorf("1.0.0 should satisfy >=0.25.0, got %v", err)
		}
	})
}

// An exclusive upper bound: a release inside [floor, bound) passes, one at or
// above the bound fails, and a development build fails every bound (it counts as
// newer than any release) while still passing every floor.
func TestVersionUpperBound(t *testing.T) {
	src := "# pragma-jennifer-version: >=0.25.0 <0.26.0\nuse io;\n"
	for _, v := range []string{"0.25.0", "0.25.9"} {
		withVersion(v, func() {
			if err := CheckRequirements(src, "m.j"); err != nil {
				t.Errorf("%s should satisfy >=0.25.0 <0.26.0, got %v", v, err)
			}
		})
	}
	for _, v := range []string{"0.24.9", "0.26.0", "1.0.0", "dev", "0.25.0-dev+131.afd9207"} {
		withVersion(v, func() {
			err := CheckRequirements(src, "m.j")
			if err == nil || !strings.Contains(err.Error(), "requires jennifer >=0.25.0 <0.26.0, but this build is "+v) {
				t.Errorf("%s: expected range error, got %v", v, err)
			}
		})
	}
}

func TestParseVersionRange(t *testing.T) {
	good := map[string][2]string{
		">=0.25.0":           {"0.25.0", ""},
		">=0.25.0 <0.26.0":   {"0.25.0", "0.26.0"},
		">=1.2.3 <2.0.0":     {"1.2.3", "2.0.0"},
		">= 0.25.0":          {"0.25.0", ""},
		">=0.25.0   <0.26.0": {"0.25.0", "0.26.0"},
	}
	for in, want := range good {
		min, max, err := ParseVersionRange(in)
		if err != nil || min != want[0] || max != want[1] {
			t.Errorf("ParseVersionRange(%q) = (%q, %q, %v), want (%q, %q)", in, min, max, err, want[0], want[1])
		}
	}
	for _, in := range []string{
		"0.25.0", "^0.25.0", "~0.25.0", ">=0.25.0 <=0.26.0", ">=0.25.0 <0.25.0",
		">=0.26.0 <0.25.0", ">=0.25.0 || >=1.0.0", ">=0.25 <0.26.0", ">=0.25.0 <0.26",
		"<0.26.0", ">=0.25.0 >0.24.0", ">=0.25.0 <0.26.0 <0.27.0",
	} {
		if _, _, err := ParseVersionRange(in); err == nil {
			t.Errorf("ParseVersionRange(%q): expected an error", in)
		}
	}
}

func TestDuplicateVersion(t *testing.T) {
	src := "# pragma-jennifer-version: >=0.24.0\n# pragma-jennifer-version: >=0.25.0\nuse io;\n"
	if err := CheckRequirements(src, "m.j"); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("expected duplicate-version error, got %v", err)
	}
}

func TestCapability(t *testing.T) {
	// net / exec are present on the standard (non-tinygo) test build.
	if err := CheckRequirements("# pragma-jennifer-capability: net\n", "m.j"); err != nil {
		t.Errorf("net capability should be available on the standard build, got %v", err)
	}
	// A comma / space list on one line, and multiple lines, both accumulate.
	if err := CheckRequirements("# pragma-jennifer-capability: net, exec\n", "m.j"); err != nil {
		t.Errorf("net+exec list should pass, got %v", err)
	}
	// An unknown capability name is a malformed directive (a typo).
	err := CheckRequirements("# pragma-jennifer-capability: nett\n", "m.j")
	if err == nil || !strings.Contains(err.Error(), "unknown capability") {
		t.Errorf("expected unknown-capability error, got %v", err)
	}
}

func TestMalformed(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"no-colon", "# pragma-jennifer-version >=0.25.0\n", "malformed"},
		{"bad-version", "# pragma-jennifer-version: >=1.x\n", "malformed version"},
		{"no-ge", "# pragma-jennifer-version: 0.25.0\n", "must be `>=major.minor.patch`"},
		// The unknown-key error must name the KEY, not echo the value.
		{"unknown-key", "# pragma-jennifer-platform: linux\n", `unknown pragma key "platform"`},
		// An absurdly long value / key is a malformed directive, not something echoed
		// whole into a diagnostic.
		{"long-value", "# pragma-jennifer-version: >=" + strings.Repeat("9", 500) + "\n", "too long"},
		{"long-key", "# pragma-jennifer-" + strings.Repeat("x", 100) + ": y\n", "malformed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckRequirements(c.src, "m.j")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}

// A malformed pragma on a pathologically long line yields a bounded diagnostic, not
// one the size of the source.
func TestLongLineDiagnosticBounded(t *testing.T) {
	src := "# pragma-jennifer-" + strings.Repeat("z", 100000) + "\n" // marker, but no valid parse
	err := CheckRequirements(src, "m.j")
	if err == nil {
		t.Fatal("expected a malformed error")
	}
	if len(err.Error()) > 500 {
		t.Errorf("diagnostic is %d bytes; should be bounded", len(err.Error()))
	}
}

func TestCanonicalLine(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"#pragma-jennifer-version:   >=            0. 5 .0", "# pragma-jennifer-version: >=0.5.0", true},
		{"# pragma-jennifer-version: >=0.24.0", "# pragma-jennifer-version: >=0.24.0", true},
		{"#pragma-jennifer-version: >=0.25.0    <0.26.0", "# pragma-jennifer-version: >=0.25.0 <0.26.0", true},
		{"# pragma-jennifer-version: >= 0.25.0<0.26.0", "# pragma-jennifer-version: >=0.25.0 <0.26.0", true},
		{"#  pragma-jennifer-capability:   net   exec,sql", "# pragma-jennifer-capability: net, exec, sql", true},
		{"# see the pragma-jennifer-version: note", "# see the pragma-jennifer-version: note", false}, // prose
		{"# pragma-jennifer-version >=0.1.0", "# pragma-jennifer-version >=0.1.0", false},             // no colon
		{"# an ordinary comment", "# an ordinary comment", false},
	}
	for _, c := range cases {
		got, ok := CanonicalLine(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("CanonicalLine(%q) = (%q, %v), want (%q, %v)", c.in, got, ok, c.want, c.ok)
		}
		// Idempotent: canonicalizing a canonical line is a no-op.
		if ok {
			if again, _ := CanonicalLine(got); again != got {
				t.Errorf("not idempotent: %q -> %q", got, again)
			}
		}
	}
}

// Version is evaluated before an unknown key, so an old interpreter reading a
// module that uses a newer key (and bumped its floor) reports the floor, not the
// key it does not recognise.
func TestVersionEvaluatedFirst(t *testing.T) {
	src := "# pragma-jennifer-version: >=0.99.0\n# pragma-jennifer-futurekey: x\n"
	withVersion("0.25.0", func() {
		err := CheckRequirements(src, "m.j")
		if err == nil || !strings.Contains(err.Error(), "requires jennifer") {
			t.Errorf("expected version error first, got %v", err)
		}
	})
}

// The directive is honored only in the leading header block (tolerant of shebang,
// SPDX, and the docblock); one after code is refused.
func TestHeaderScanTolerance(t *testing.T) {
	src := "#!/usr/bin/env -S jennifer run\n" +
		"# SPDX-License-Identifier: LGPL-3.0-only\n" +
		"/**\n * A module.\n * @module m\n */\n" +
		"# pragma-jennifer-version: >=0.25.0\n" +
		"use io;\n"
	withVersion("0.24.0", func() {
		if err := CheckRequirements(src, "m.j"); err == nil {
			t.Error("pragma after shebang/SPDX/docblock should still be honored")
		}
	})
}

// A leading UTF-8 BOM (which BOM-writing editors add and the lexer strips) must
// not end the header: the pragmas after it are still enforced.
func TestHeaderAfterBOM(t *testing.T) {
	src := "\uFEFF# pragma-jennifer-capability: nosuchcap\nuse io;\n"
	if err := CheckRequirements(src, "bom.j"); err == nil {
		t.Error("a BOM-prefixed header must still be checked")
	}
	dirs, mErr := Parse("\uFEFF#!/usr/bin/env -S jennifer run\n# pragma-jennifer-version: >=0.1.0\n")
	if mErr != nil || len(dirs) != 1 || dirs[0].Line != 2 {
		t.Errorf("Parse after BOM = %+v, %v; want the version directive on line 2", dirs, mErr)
	}
}

// Block comments nest in the header scan exactly as in the lexer: a pragma line
// inside a still-open nested comment is commentary, and the header resumes once
// every level has closed.
func TestHeaderNestedBlockComments(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want int // directives found, -1 for one outside the header
	}{
		{"inside a nested comment", "/* a /* b */\n# pragma-jennifer-version: >=0.1.0\n*/\nuse io;\n", 0},
		{"inside a plain comment", "/*\n# pragma-jennifer-version: >=0.1.0\n*/\nuse io;\n", 0},
		{"after a nested comment closes", "/* a /* b */ c */\n# pragma-jennifer-version: >=0.1.0\nuse io;\n", 1},
		{"after a multi-line nest", "/* a\n/* b\n*/\n*/\n# pragma-jennifer-version: >=0.1.0\nuse io;\n", 1},
		{"after a comment on the same line", "/* note */ # pragma-jennifer-version: >=0.1.0\nuse io;\n", 1},
		{"code after a comment ends the header", "/* note */ use io;\n# pragma-jennifer-version: >=0.1.0\n", -1},
	}
	for _, c := range cases {
		dirs, mErr := Parse(c.src)
		if c.want < 0 {
			if mErr == nil || mErr.Line != 2 {
				t.Errorf("%s: error %v, want one on line 2", c.name, mErr)
			}
			continue
		}
		if mErr != nil || len(dirs) != c.want {
			t.Errorf("%s: got %d directives (%v), want %d", c.name, len(dirs), mErr, c.want)
		}
	}
}

// `<` with nothing after it is refused, not read as "no upper bound".
func TestDanglingUpperBoundRefused(t *testing.T) {
	if _, _, err := ParseVersionRange(">=0.1.0 <"); err == nil {
		t.Fatal("want an error for a dangling `<`")
	}
}

// A directive below the first code line is an error, but the marker inside a
// string, a block comment or a trailing comment is not one.
func TestDirectiveOutsideHeader(t *testing.T) {
	for src, line := range map[string]int{
		"use io;\n# pragma-jennifer-version: >=99.0.0\n":                    2,
		"\uFEFF# x\nuse io;\n\n   #pragma-jennifer-bogus\n":                 4,
		"use io;\ndef s as string init 'a\nb';\n# pragma-jennifer-x: 1":     4,
		"def s as string init '\n# pragma-jennifer-version: >=99.0.0\n';\n": 0,
		"use io;\n/*\n# pragma-jennifer-version: >=99.0.0\n*/\n":            0,
		"use io; # pragma-jennifer-version: >=99.0.0\n":                     0,
		"use io;\n# see pragma-jennifer-version\n":                          0,
	} {
		err := CheckRequirements(src, "prog.j")
		if line == 0 {
			if err != nil {
				t.Errorf("%q: %v", src, err)
			}
			continue
		}
		if want := fmt.Sprintf("prog.j:%d: `# pragma-jennifer-*` directive outside the header block", line); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: %v, want %q", src, err, want)
		}
	}
}
