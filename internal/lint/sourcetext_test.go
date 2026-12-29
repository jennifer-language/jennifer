// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/lint"
)

// L127: one finding per line that holds a bidirectional control, at its column.
func TestBidiControl(t *testing.T) {
	src := "\uFEFFdef a as int init 1; # a\u202E b\u2066\n" +
		"def s as string init \"x\n\u200Fy\";\n" +
		"/* \u061C */\n" +
		"def r as string init '\u2069'; # lint-disable: L127\n" +
		"def e as string init \"\\u202E, שלום, \u200D\";\n"
	var got []string
	for _, d := range lintSrc(t, src, only("L127"), lint.DefaultConfig()) {
		got = append(got, fmt.Sprintf("%d:%d %s", d.Line, d.Col, d.Message[:6]))
		if strings.ContainsAny(d.Message, "\u202E\u200F\u061C") {
			t.Errorf("the message holds the character: %q", d.Message)
		}
	}
	want := "1:25 U+202E, 3:1 U+200F, 4:4 U+061C"
	if s := strings.Join(got, ", "); s != want {
		t.Errorf("L127 at %s, want %s", s, want)
	}
	cfg := lint.DefaultConfig()
	cfg.Included = map[string]string{"part.inc.j": "\n# \u202A\n"}
	d := lintSrc(t, "def a as int init 1;\n", only("L127"), cfg)
	if len(d) != 1 || d[0].File != "part.inc.j" || d[0].Line != 2 || d[0].Col != 3 {
		t.Errorf("in an included file: %v", d)
	}
}

// L304: a pragma line below the first statement; L303 leaves it alone and still
// reads the header.
func TestMisplacedPragma(t *testing.T) {
	for _, c := range []struct {
		src   string
		lines string
	}{
		{"use io;\n# pragma-jennifer-version: >=0.30.0\n#pragma-jennifer-bogus\n", "[2 3]"},
		{"/* a */\n# pragma-jennifer-version: >=0.30.0\n\nuse io;\n", "[]"},
		{"# only comments\n\n# pragma-jennifer-capability: net\n", "[]"},
		{"def s as string init \"\n# pragma-jennifer-version: >=0.30.0\n\";\n", "[]"},
		{"use io;\n/*\n# pragma-jennifer-version: >=0.30.0\n*/\n", "[]"},
		{"use io; # pragma-jennifer-version is read from the header\n", "[]"},
	} {
		lines := []int{}
		for _, d := range lintSrc(t, c.src, only("L303", "L304"), lint.DefaultConfig()) {
			if d.ID != "L304" {
				t.Errorf("%q: %v", c.src, d)
			}
			lines = append(lines, d.Line)
		}
		if got := fmt.Sprint(lines); got != c.lines {
			t.Errorf("%q: L304 on lines %s, want %s", c.src, got, c.lines)
		}
	}
	both := "# pragma-jennifer-bogus: 1\nuse io;\n# pragma-jennifer-version: >=0.30.0\n"
	d := lintSrc(t, both, only("L303", "L304"), lint.DefaultConfig())
	if len(d) != 2 || d[0].ID != "L303" || d[1].ID != "L304" {
		t.Errorf("a bad header and a misplaced line: %v", d)
	}
}

// Typing an expression costs no more than its size, however deep it nests.
func TestTypingDeepExpressions(t *testing.T) {
	const depth, rows = 900, 60
	var sb strings.Builder
	sb.WriteString("func id[T](x as T) as T { return $x; }\ndef struct N { v as int init 0, n as list of N init [] };\ndef r as N init N{};\n")
	for i := 0; i < rows; i++ {
		fmt.Fprintf(&sb, "def c%d as int init %s1%s;\n", i, strings.Repeat("id(", depth), strings.Repeat(")", depth))
		fmt.Fprintf(&sb, "def f%d as int init $r%s.v;\n", i, strings.Repeat(".n[0]", depth/2))
	}
	start := time.Now()
	d := lintSrc(t, sb.String(), only("L110", "L111", "L123", "L125", "L301", "L302"), lint.DefaultConfig())
	if took := time.Since(start); len(d) != 0 || took > 8*time.Second {
		t.Errorf("%d findings in %v", len(d), took)
	}
}

// A variable typed after a use of the same name elsewhere is typed by its scope.
func TestTypingFollowsScope(t *testing.T) {
	src := "func f(x as string) as null { }\n" +
		"func g() as null { def a as int init 1; f($a); }\n" +
		"func h() as null { def a as string init \"\"; f($a); }\n" +
		"for (def a in [1, 2]) { f($a); }\n" +
		"for (def a in [\"b\"]) { f($a); }\n"
	var lines []int
	for _, d := range lintSrc(t, src, only("L110"), lint.DefaultConfig()) {
		lines = append(lines, d.Line)
	}
	if fmt.Sprint(lines) != "[2 4]" {
		t.Errorf("L110 on lines %v, want [2 4]", lines)
	}
}

// L119 reads one comment per function.
func TestReturnTagCost(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 8000; i++ {
		fmt.Fprintf(&sb, "/*\n * plain\n */\nfunc f%d() as int {\n    return %d;\n}\n", i, i)
	}
	start := time.Now()
	lintSrc(t, sb.String(), only("L119"), lint.DefaultConfig())
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("8,000 functions took %v", took)
	}
}
