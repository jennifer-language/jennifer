// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

import (
	"go/build/constraint"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `-- note:` lines join with a space across a library's blocks, `-- full`
// marks the library, and neither is read as a signature (M32.14).
func TestParseBlockDirectives(t *testing.T) {
	b := &block{fns: map[string][]Sig{}}
	parseBlock("x", "-- note: First `code` part, # not a comment.\n-- full", b)
	parseBlock("x", `
f(int) int -- Returns the int.
-- note: Second part.
`, b)
	if len(b.errs) > 0 {
		t.Fatal(b.errs)
	}
	if got := strings.Join(b.note, " "); got != "First `code` part, # not a comment. Second part." {
		t.Errorf("note %q", got)
	}
	if !b.full {
		t.Error("`-- full` not recorded")
	}
	if len(b.fns["f"]) != 1 || len(b.fns) != 1 {
		t.Errorf("functions %v", b.fns)
	}
}

func TestParseBlockDirectiveErrors(t *testing.T) {
	for _, text := range []string{
		"-- note:",
		"-- note:   ",
		"-- nope: x",
		"--",
		"-- full\n-- full",
	} {
		b := &block{fns: map[string][]Sig{}}
		parseBlock("x", text, b)
		if len(b.errs) == 0 {
			t.Errorf("%q accepted", text)
		}
	}
}

// The seeded notes and markers load from the real table.
func TestNotesLoaded(t *testing.T) {
	if !strings.Contains(Note("httpd"), "`accept`") || !Full("httpd") {
		t.Errorf("httpd: note %q, full %v", Note("httpd"), Full("httpd"))
	}
	if Full("strings") || Note("strings") == "" {
		t.Errorf("strings: note %q, full %v", Note("strings"), Full("strings"))
	}
}

// A library marked `-- full` has a source file that only a TinyGo build
// compiles (its stubs): `-- full` cannot name a library jennifer-tiny has.
func TestFullLibrariesHaveTinyStubs(t *testing.T) {
	n := 0
	for _, lib := range Libraries() {
		if !Full(lib) {
			continue
		}
		n++
		files, err := filepath.Glob(filepath.Join("..", "lib", lib, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		stub := false
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			expr := buildConstraint(t, f)
			if expr == nil {
				continue
			}
			tiny := expr.Eval(func(tag string) bool { return tag == "tinygo" || tag == "linux" })
			std := expr.Eval(func(tag string) bool { return tag == "linux" })
			if tiny && !std {
				stub = true
			}
		}
		if !stub {
			t.Errorf("%s is marked `-- full` but internal/lib/%s has no TinyGo-only file", lib, lib)
		}
	}
	if n == 0 {
		t.Error("no library is marked `-- full`")
	}
}

func buildConstraint(t *testing.T, path string) constraint.Expr {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(src), "\n") {
		if strings.HasPrefix(line, "package ") {
			return nil
		}
		if constraint.IsGoBuild(line) {
			expr, err := constraint.Parse(line)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			return expr
		}
	}
	return nil
}
