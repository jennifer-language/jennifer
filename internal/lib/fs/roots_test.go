// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fslib

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	jrt "jennifer-lang.dev/jennifer/internal/runtime"
)

func kindOf(err error) string {
	kind, _, _, _, _ := jrt.ClassifyError(err)
	return kind
}

func walkPaths(t *testing.T, path string) []string {
	t.Helper()
	entries, err := walkTree("fs.walk", path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.path)
	}
	return out
}

// A symlinked root reports its entries under the link's name, whatever the
// link points to.
func TestWalkSymlinkedRootPaths(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("sub/.git", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("sub/a.txt", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir("sub")
	for link, target := range map[string]string{"cur": ".", "up": "..", "../abs": filepath.Join("..", "sub")} {
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("no symlinks: %v", err)
		}
	}
	if got, want := walkPaths(t, "cur"), []string{"cur", "cur/.git", "cur/a.txt"}; !slices.Equal(got, want) {
		t.Errorf("link to .: %q, want %q", got, want)
	}
	if got, want := walkPaths(t, "./cur"), []string{"./cur", "./cur/.git", "./cur/a.txt"}; !slices.Equal(got, want) {
		t.Errorf("./link to .: %q, want %q", got, want)
	}
	if got, want := walkPaths(t, "up"), []string{"up", "up/sub", "up/sub/.git", "up/sub/a.txt"}; !slices.Equal(got, want) {
		t.Errorf("link to ..: %q, want %q", got, want)
	}
	if got := walkReported("link", "/", "/etc/x"); got != "link/etc/x" {
		t.Errorf("link to /: %q", got)
	}
	if got := walkReported("link", "/", "/"); got != "link" {
		t.Errorf("link to /, the root itself: %q", got)
	}
}

// A symlinked root is watched like the directory it points to, and a
// re-pointed link shows up as a change.
func TestScanTreeFollowsRootLink(t *testing.T) {
	dir := t.TempDir()
	one, two, link := filepath.Join(dir, "one"), filepath.Join(dir, "two"), filepath.Join(dir, "link")
	for _, d := range []string{one, two} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(one, link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	base := scanTree(link)
	if err := os.WriteFile(filepath.Join(one, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	next := scanTree(link)
	created := func(ev []watchEvent, path string) bool {
		return slices.ContainsFunc(ev, func(e watchEvent) bool { return e.path == path && e.kind == "created" })
	}
	if ev := diffSnap(base, next); !created(ev, filepath.Join(link, "f")) {
		t.Errorf("events %v, want link/f created", ev)
	}
	if err := os.WriteFile(filepath.Join(two, "g"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(two, link); err != nil {
		t.Fatal(err)
	}
	if ev := diffSnap(next, scanTree(link)); !created(ev, filepath.Join(link, "g")) {
		t.Errorf("events %v after re-pointing, want link/g created", ev)
	}
}

// fs.eof reports a read that failed because fs.close closed the file while it
// waited; it is no answer to "at the end?".
func TestEofReportsReadError(t *testing.T) {
	t.Cleanup(ResetForTest)
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := openFn(jrt.BuiltinCtx{}, []Value{jrt.StringVal(path), jrt.StringVal("read")})
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range handles {
		_ = st.f.Close()
	}
	if v, err := eofFn(jrt.BuiltinCtx{}, []Value{h}); kindOf(err) != "closed" {
		t.Errorf("eof = %v, %v; want kind closed", v, err)
	}
}

// makeTempFile / makeTempDir refuse a path that is no string and leave nothing
// behind.
func TestTempPathNotUTF8(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs a filesystem that stores any byte in a name")
	}
	dir := filepath.Join(t.TempDir(), "t\xff")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Skipf("filesystem refuses a non-UTF-8 name: %v", err)
	}
	t.Setenv("TMPDIR", dir)
	for name, fn := range map[string]jrt.Builtin{"makeTempFile": makeTempFileFn, "makeTempDir": makeTempDirFn} {
		if v, err := fn(jrt.BuiltinCtx{}, nil); dataerr.KindOf(err) != "fs" {
			t.Errorf("%s = %v, %v; want kind fs", name, v, err)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("%d entries left behind", len(left))
	}
}
