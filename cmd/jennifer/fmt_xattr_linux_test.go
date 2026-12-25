// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// fmt -w keeps the extended attributes of the file it replaces.
func TestFmtKeepsXattrs(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.j")
	if err := os.WriteFile(file, []byte("use   io;\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Setxattr(file, "user.note", []byte("kept"), 0); err != nil {
		t.Skipf("no extended attributes here: %v", err)
	}
	if code := runFmt([]string{"-w", file}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if v, err := getXattr(file, "user.note"); err != nil || string(v) != "kept" {
		t.Errorf("user.note = %q, %v", v, err)
	}
	if b, _ := os.ReadFile(file); string(b) != "use io;\n" {
		t.Errorf("text %q", b)
	}
}
