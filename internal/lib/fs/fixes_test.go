// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fslib_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// fs.exists / isFile / isDir answer false for a path through a regular file
// (`file.txt/x`, ENOTDIR): the path does not resolve.
func TestExistsThroughAFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runProg(t, fmt.Sprintf(`use io; use fs;
io.printf("%%v %%v %%v\n", fs.exists(%q), fs.isFile(%q), fs.isDir(%q));`, file+"/x", file+"/x", file+"/x"))
	if err != nil {
		t.Fatal(err)
	}
	if out != "false false false\n" {
		t.Fatalf("got %q", out)
	}
}

// fs.readLine keeps a CR that ends an unterminated last line: it is data, not
// half of a CRLF.
func TestReadLineKeepsLoneTrailingCR(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cr")
	if err := os.WriteFile(file, []byte("a\r\nb\r"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runProg(t, fmt.Sprintf(`use io; use fs;
def f as fs.File init fs.open(%q, "read");
io.printf("%%d %%d\n", len(fs.readLine($f)), len(fs.readLine($f)));
fs.close($f);`, file))
	if err != nil {
		t.Fatal(err)
	}
	if out != "1 2\n" {
		t.Fatalf("got %q, want the CRLF stripped and the lone CR kept", out)
	}
}

// The watcher's baseline is taken before fs.watch returns: a file created
// right after the call is reported.
func TestWatchReportsChangeRightAfterStart(t *testing.T) {
	dir := t.TempDir()
	out, err := runProg(t, fmt.Sprintf(`use io; use fs;
def w as fs.Watcher init fs.watchWith(%q, fs.WatchOptions{intervalMs: 50});
fs.writeString(%q, "x");
def seen as bool init false;
for (def k in 0..10) {
    def e as fs.Event init fs.next($w);
    if ($e.kind == "created") { $seen = true; break; }
}
fs.close($w);
io.printf("%%v\n", $seen);`, dir, filepath.Join(dir, "new.txt")))
	if err != nil {
		t.Fatal(err)
	}
	if out != "true\n" {
		t.Fatalf("got %q, want the creation reported", out)
	}
}
