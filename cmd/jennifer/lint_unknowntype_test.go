// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo || tinygo_devtools

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLintUnknownTypeTopics: a deck's topic file names the unit's types bare.
// Linted alone it resolves them through the entry module that includes it;
// linted through the entry, a bad name is reported in the topic; an include
// fragment drops L121 like the other borrowed-name checks (M31.15).
func TestLintUnknownTypeTopics(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	topics := filepath.Join(src, "topics")
	if err := os.MkdirAll(topics, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(src, "deck.j"): "def struct Client { url as string };\ninclude \"topics/calls.j\";\n",
		filepath.Join(topics, "calls.j"): "func get(c as Client) as Reply { return Reply{}; }\n" +
			"def struct Reply { body as string };\nfunc bad(c as Clinet) as null { }\n",
		filepath.Join(dir, "part.inc.j"): "func f(c as Client) as null { }\n",
	}
	for p, content := range files {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	findings := func(path string) string {
		t.Helper()
		opts, ok := parseLintArgs([]string{"--checks=L121", path})
		if !ok {
			t.Fatal("parseLintArgs failed")
		}
		diags, _, _, failed := lintComputeDiags(opts.paths[0], opts)
		if failed {
			t.Fatal("lint invocation failed")
		}
		var got []string
		for _, d := range diags {
			got = append(got, fmt.Sprintf("%s:%d:%s", filepath.Base(d.File), d.Line, d.ID))
		}
		return strings.Join(got, " ")
	}
	if got, want := findings(filepath.Join(topics, "calls.j")), "calls.j:3:L121"; got != want {
		t.Errorf("topic alone: %q, want %q", got, want)
	}
	if got, want := findings(filepath.Join(src, "deck.j")), "calls.j:3:L121"; got != want {
		t.Errorf("through the entry: %q, want %q", got, want)
	}
	if got := findings(filepath.Join(dir, "part.inc.j")); got != "" {
		t.Errorf("fragment: %q, want nothing", got)
	}
}
