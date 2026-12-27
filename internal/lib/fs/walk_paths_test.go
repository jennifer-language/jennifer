// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fslib

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	jrt "jennifer-lang.dev/jennifer/internal/runtime"
)

// However the root is spelled, every path fs.walk, fs.walkBytes and fs.watch
// report leads to the entry it names, and each entry is reported once.
func TestReportedPathsExist(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"src/sub", "x"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"src/a.j", "src/sub/b.j"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	links := os.Symlink("src", filepath.Join(dir, "link")) == nil
	t.Chdir(filepath.Join(dir, "src"))

	roots := []string{".", "./", "./.", "../src", "../src/", ".././src", "../x/../src", "./././../src",
		"..//src", dir + "/src", dir + "//src", dir + "/./src/", dir + "/x/../src"}
	if links {
		roots = append(roots, "../link", ".././link", "..//link", dir+"/link", dir+"//link")
	}
	want := []string{"a.j", "b.j", "src", "sub"}
	check := func(what, root string, paths []string) {
		var names []string
		for _, p := range paths {
			fi, err := os.Stat(p)
			if err != nil {
				t.Errorf("%s(%q) reports %q: %v", what, root, p, err)
				continue
			}
			for _, e := range []string{"src", "src/a.j", "src/sub", "src/sub/b.j"} {
				if ei, err := os.Stat(filepath.Join(dir, e)); err == nil && os.SameFile(fi, ei) {
					names = append(names, filepath.Base(e))
				}
			}
		}
		slices.Sort(names)
		if !slices.Equal(names, want) {
			t.Errorf("%s(%q) reports %q, naming %q, want %q", what, root, paths, names, want)
		}
	}
	for _, root := range roots {
		check("fs.walk", root, walkPaths(t, root))

		v, err := walkBytesFn(jrt.BuiltinCtx{}, []Value{jrt.StringVal(root)})
		if err != nil {
			t.Fatal(err)
		}
		var raw []string
		for _, st := range v.List() {
			for _, f := range st.Fields() {
				if f.Name == "path" {
					raw = append(raw, string(f.Value.Bytes()))
				}
			}
		}
		check("fs.walkBytes", root, raw)

		var watched []string
		for p := range scanTree(root) {
			watched = append(watched, p)
		}
		check("fs.watch", root, watched)
	}
}
