// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// io.capture takes what a function of another module prints, and what a
// callback into this program prints from there.
func TestCaptureAcrossModules(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"m.j": `use io;
export func hello(f as func) {
    io.printf("m ");
    $f();
}
`,
		"main.j": `use io;
use testing;
import "./m.j" as m;

func back() {
    io.printf("back");
}

func both() {
    m.hello(back);
}
testing.assertEqual(io.capture(both), "m back");
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code := runFile(filepath.Join(dir, "main.j"), nil, ""); code != 0 {
		t.Fatalf("program exited %d", code)
	}
}
