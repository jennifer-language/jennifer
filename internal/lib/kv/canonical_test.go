// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package kv

import (
	"os"
	"path/filepath"
	"testing"
)

// The expiry has one spelling, as key and value do.
func TestExpirySpelling(t *testing.T) {
	for exp, ok := range map[string]bool{
		"0": true, "9000000000000000000": true, "-6795364578871345152": true,
		"007": false, "0000": false, "-0": false, "+1": false, "": false, "-06795364578871345152": false,
	} {
		_, err := parseFile("x.kv", []byte("YQ== MQ== "+exp+"\n"))
		if (err == nil) != ok {
			t.Errorf("expiry %q: %v, want accepted %v", exp, err, ok)
		}
	}
}

// `link/..` is the parent of the link's target, for a store that exists and
// for one still to be created.
func TestCanonicalPathDotDot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"real/sub", "work"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "real/old.kv"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../real/sub", filepath.Join(base, "work/link")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	if err := os.Symlink("link/../late.kv", filepath.Join(base, "work/to.kv")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/work/link/../old.kv": "real/old.kv", "/work/link/../new.kv": "real/new.kv", "/work/to.kv": "real/late.kv", "/work/./x.kv": "work/x.kv",
	} {
		if got := canonicalPath(base + path); got != filepath.Join(base, want) {
			t.Errorf("canonicalPath(%s) = %s, want %s", path, got, want)
		}
	}
}
