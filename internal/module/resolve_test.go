// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package module

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		path string
		want Kind
	}{
		{"./f.j", Local},
		{"../f.j", Local},
		{"../../a/b.j", Local},
		{"/abs/f.j", Absolute},
		{"f.j", Module},
		{"sub/f.j", Module},
		{"a/b/c.j", Module},
	}
	for _, c := range cases {
		got, err := Classify(c.path)
		if err != nil {
			t.Errorf("Classify(%q): unexpected error %v", c.path, err)
			continue
		}
		if got != c.want {
			t.Errorf("Classify(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

func TestClassifyRejects(t *testing.T) {
	cases := []struct {
		path, want string
	}{
		{"", "empty"},
		{`sub\f.j`, "must use '/'"},
		{`.\f.j`, "must use '/'"},
		{"f.txt", "must end in '.j'"},
		{"nodotj", "must end in '.j'"},
	}
	for _, c := range cases {
		_, err := Classify(c.path)
		if err == nil {
			t.Errorf("Classify(%q): expected an error", c.path)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("Classify(%q): error %q missing %q", c.path, err.Error(), c.want)
		}
	}
}

func TestResolveLocalAndAbsolute(t *testing.T) {
	dir := t.TempDir()
	importing := filepath.Join(dir, "pkg")

	// Local: relative to the importing file's directory, canonicalized.
	got, err := Resolve("./util.j", importing, nil, "")
	if err != nil {
		t.Fatalf("local: %v", err)
	}
	if want := filepath.Join(importing, "util.j"); got != want {
		t.Errorf("local = %q, want %q", got, want)
	}
	// Local with ..: navigation within the tree is allowed.
	got, _ = Resolve("../shared/x.j", importing, nil, "")
	if want := filepath.Join(dir, "shared", "x.j"); got != want {
		t.Errorf("local .. = %q, want %q", got, want)
	}
	// Absolute: exactly that file, ignoring importingDir and searchDirs.
	abs := filepath.Join(dir, "opt", "m.j")
	got, err = Resolve(abs, importing, []string{"/should/be/ignored"}, "")
	if err != nil {
		t.Fatalf("absolute: %v", err)
	}
	if got != abs {
		t.Errorf("absolute = %q, want %q", got, abs)
	}
}

func TestResolveModuleSearchPath(t *testing.T) {
	root := t.TempDir()
	sysdir := filepath.Join(root, "sys")
	idir := filepath.Join(root, "extra")
	mustMkdir(t, sysdir)
	mustMkdir(t, idir)
	mustWrite(t, filepath.Join(sysdir, "core.j"), "")
	mustWrite(t, filepath.Join(idir, "helper.j"), "")

	// Found in the system dir.
	got, err := Resolve("core.j", "/irrelevant", []string{sysdir, idir}, "")
	if err != nil {
		t.Fatalf("core.j: %v", err)
	}
	if want := filepath.Join(sysdir, "core.j"); got != want {
		t.Errorf("core.j = %q, want %q", got, want)
	}
	// Found only in the -I dir (a -I dir adds names).
	got, err = Resolve("helper.j", "/irrelevant", []string{sysdir, idir}, "")
	if err != nil {
		t.Fatalf("helper.j: %v", err)
	}
	if want := filepath.Join(idir, "helper.j"); got != want {
		t.Errorf("helper.j = %q, want %q", got, want)
	}
}

// A plain file on the search path where the import names a directory is a miss
// like any other: the later dirs are still searched.
func TestResolveModulePastFileNamedAsDir(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	mustMkdir(t, a)
	mustMkdir(t, filepath.Join(b, "sub"))
	mustWrite(t, filepath.Join(a, "sub"), "")
	mustWrite(t, filepath.Join(b, "sub", "f.j"), "")
	got, err := Resolve("sub/f.j", "/irrelevant", []string{a, b}, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(b, "sub", "f.j"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if _, err := Resolve("sub/f.j", "/irrelevant", []string{a}, ""); err == nil || !strings.Contains(err.Error(), "not found on the search path") {
		t.Errorf("only a file: got %v", err)
	}
}

// A bare (Module-kind) import is jailed to the search path: a `.`/`..` segment
// must be rejected so it cannot climb above a search dir and load a file the
// search path was meant to bound. Local `./` / `../` navigation stays legal.
func TestResolveModuleRejectsDotSegments(t *testing.T) {
	root := t.TempDir()
	sysdir := filepath.Join(root, "sys")
	mustMkdir(t, sysdir)
	mustMkdir(t, filepath.Join(sysdir, "sub"))
	mustWrite(t, filepath.Join(sysdir, "sub", "x.j"), "")
	mustWrite(t, filepath.Join(root, "outside.j"), "")

	// These are bare Module-kind paths (no leading ./ or ../): a dot segment in
	// them must be rejected. (A leading ../ is a Local import, handled elsewhere.)
	for _, bad := range []string{"sub/../../outside.j", "sub/./x.j"} {
		if _, err := Resolve(bad, "/irrelevant", []string{sysdir}, ""); err == nil {
			t.Errorf("Resolve(%q) should reject dot/dotdot segments", bad)
		}
	}
	// A local import keeps its `./` / `../` navigation.
	importing := filepath.Join(root, "app")
	mustMkdir(t, importing)
	mustWrite(t, filepath.Join(root, "shared.j"), "")
	if _, err := Resolve("../shared.j", importing, nil, ""); err != nil {
		t.Errorf("local ../shared.j should still resolve, got %v", err)
	}
}

// An import path is a source string literal and can be arbitrarily long, so a
// resolution error must not echo it whole (nor the derived candidate path, nor
// the os error that re-embeds it) - the message must stay bounded.
func TestResolveErrorPathBounded(t *testing.T) {
	if d := truncPath(strings.Repeat("a", 5000)); len(d) > 300 || !strings.HasSuffix(d, "...") {
		t.Errorf("truncPath not bounded: len=%d", len(d))
	}
	if truncPath("short/path.j") != "short/path.j" {
		t.Error("a short path must pass through unchanged")
	}
	// A huge bare-module path that resolves nowhere: bounded error, no full echo.
	big := strings.Repeat("a", 5000) + "/x.j"
	_, err := Resolve(big, "/irrelevant", []string{t.TempDir()}, "")
	if err == nil {
		t.Fatal("expected a resolution error")
	}
	if n := len(err.Error()); n > 800 {
		t.Errorf("error not bounded: %d bytes", n)
	}
	if c := strings.Count(err.Error(), "a"); c > 600 {
		t.Errorf("error re-echoes the full path (%d a's)", c)
	}
}

func TestResolveModuleDuplicateIsError(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	b := filepath.Join(root, "b")
	mustMkdir(t, a)
	mustMkdir(t, b)
	mustWrite(t, filepath.Join(a, "dup.j"), "")
	mustWrite(t, filepath.Join(b, "dup.j"), "")

	_, err := Resolve("dup.j", "/x", []string{a, b}, "")
	if err == nil {
		t.Fatal("expected an ambiguity error for a duplicate module name")
	}
	if !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("error %q should mention ambiguity", err.Error())
	}
}

// A search path that lists the same directory more than once (a duplicate, or
// an alias like `-I "$SYSMODDIR"`) must not make every import ambiguous: the
// same file found twice is one file.
func TestResolveDuplicateSearchDirNotAmbiguous(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "d")
	mustMkdir(t, d)
	mustWrite(t, filepath.Join(d, "m.j"), "")

	got, err := Resolve("m.j", "/x", []string{d, d}, "")
	if err != nil {
		t.Fatalf("duplicate search dir should resolve, got %v", err)
	}
	if want := filepath.Join(d, "m.j"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A file reached via a symlinked directory and via its real path is one module
// identity (canonical() resolves symlinks), so it is not ambiguous.
func TestResolveSymlinkedDirSameIdentity(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	mustMkdir(t, real)
	mustWrite(t, filepath.Join(real, "m.j"), "")
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	got, err := Resolve("m.j", "/x", []string{real, link}, "")
	if err != nil {
		t.Fatalf("symlinked + real dir should resolve to one identity, got %v", err)
	}
	// Both resolve to the real file (symlinks resolved).
	realResolved, _ := filepath.EvalSymlinks(filepath.Join(real, "m.j"))
	if got != realResolved {
		t.Errorf("got %q, want %q", got, realResolved)
	}
}

func TestResolveModuleNotFound(t *testing.T) {
	if _, err := Resolve("missing.j", "/x", []string{t.TempDir()}, ""); err == nil {
		t.Fatal("expected a not-found error")
	} else if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error %q should mention not found", err.Error())
	}
}

func TestResolveRejectsBadPath(t *testing.T) {
	if _, err := Resolve(`sub\x.j`, "/x", nil, ""); err == nil {
		t.Error("expected backslash rejection to propagate through Resolve")
	}
}

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A leading `@` expands under the vendor root: the trailing-slash / bare form
// gets the package-named entry appended; an explicit file resolves as written.
func TestResolveVendorExpansion(t *testing.T) {
	vr := filepath.FromSlash("/proj/vendor")
	cases := []struct{ imp, want string }{
		{"@acme/widgets/", "/proj/vendor/acme/widgets/widgets.j"},
		{"@acme/widgets", "/proj/vendor/acme/widgets/widgets.j"},
		{"@acme/widgets/util.j", "/proj/vendor/acme/widgets/util.j"},
		{"@acme/widgets/sub/util.j", "/proj/vendor/acme/widgets/sub/util.j"},
	}
	for _, c := range cases {
		got, err := Resolve(c.imp, "/irrelevant", nil, vr)
		if err != nil {
			t.Errorf("%q: %v", c.imp, err)
			continue
		}
		if want := filepath.Clean(filepath.FromSlash(c.want)); got != want {
			t.Errorf("%q: got %q, want %q", c.imp, got, want)
		}
	}
}

// Vendor references reject a missing root, a stray `@`, `.`/`..` escapes, a
// subdirectory entry form, and a too-short path.
func TestResolveVendorErrors(t *testing.T) {
	if _, err := Resolve("@acme/widgets/", "/x", nil, ""); err == nil {
		t.Error("an @ import with no vendor root must error")
	}
	vr := filepath.FromSlash("/proj/vendor")
	for _, imp := range []string{
		"@acme", "@", "@/widgets/", "@acme//",
		"@acme/../../etc.j", "@acme/widgets/../x.j", "@acme/wid@gets/", "@acme/widgets/sub/",
	} {
		if _, err := Resolve(imp, "/x", nil, vr); err == nil {
			t.Errorf("%q should be a resolution error", imp)
		}
	}
}

// FindVendorRoot: explicit wins, then the upward walk to the nearest vendor/,
// then "" when none exists.
func TestFindVendorRoot(t *testing.T) {
	if got := FindVendorRoot("/explicit/dir", "/start"); got != filepath.Clean("/explicit/dir") {
		t.Errorf("explicit: got %q", got)
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := FindVendorRoot("", filepath.Join(root, "a", "b")), filepath.Join(root, "vendor"); got != want {
		t.Errorf("upward walk: got %q, want %q", got, want)
	}
	if got := FindVendorRoot("", t.TempDir()); got != "" {
		t.Errorf("no vendor dir should give \"\", got %q", got)
	}
}

// `link/..` in a path is the parent of the link's target, as for the OS; the
// path that dropping it as text would give is never loaded instead.
func TestResolveDotDotAfterSymlink(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(p string) string { return filepath.Join(base, filepath.FromSlash(p)) }
	for _, f := range []string{
		"real/sub/x.j", "real/m.j", "real/vendor/s/p/p.j", "work/m.j", "work/only.j", "work/vendor/s/p/p.j",
	} {
		if err := os.MkdirAll(filepath.Dir(at(f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at(f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../real/sub", at("work/link")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	resolve := func(path, dir string, search []string, vendor string) string {
		t.Helper()
		got, err := Resolve(path, dir, search, vendor)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return got
	}
	for _, c := range []struct{ what, got, want string }{
		{"local", resolve("./link/../m.j", at("work"), nil, ""), "real/m.j"},
		{"local through a file", resolve("./link/x.j", at("work"), nil, ""), "real/sub/x.j"},
		{"absolute", resolve(at("work")+"/link/../m.j", "", nil, ""), "real/m.j"},
		{"search dir", resolve("m.j", "", []string{at("work") + "/link/.."}, ""), "real/m.j"},
		{"vendor root", resolve("@s/p/", "", nil, FindVendorRoot(at("work")+"/link/../vendor", "")), "real/vendor/s/p/p.j"},
		{"entry", RealPath(at("work") + "/link/../m.j"), "real/m.j"},
	} {
		if c.got != at(c.want) {
			t.Errorf("%s: %s, want %s", c.what, c.got, at(c.want))
		}
	}
	for _, p := range []string{"./link/../only.j", "./m.j/../only.j"} {
		if got := resolve(p, at("work"), nil, ""); got == at("work/only.j") {
			t.Errorf("%s resolves to %s, which the OS does not open for it", p, got)
		}
	}
	// A missing file keeps the cleaned form for the not-found message.
	if got := resolve("./a/../none.j", at("work"), nil, ""); got != at("work/none.j") {
		t.Errorf("missing file: %s", got)
	}
}

// A project reached through a symlink, with its decks in vendor/ linked in
// from elsewhere, resolves to the real files.
func TestResolveSymlinkedProject(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(p string) string { return filepath.Join(base, filepath.FromSlash(p)) }
	for _, f := range []string{"proj/src/main.j", "proj/lib/a.j", "decks/p/p.j", "decks/p/util.j"} {
		if err := os.MkdirAll(filepath.Dir(at(f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at(f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(at("proj/vendor/s"), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"alias": "proj", "main.j": "proj/src/main.j", "proj/vendor/s/p": at("decks/p")} {
		if err := os.Symlink(target, at(link)); err != nil {
			t.Skipf("no symlinks: %v", err)
		}
	}
	for _, entry := range []string{"alias/src/main.j", "main.j", "alias/src/../src/main.j"} {
		dir := filepath.Dir(RealPath(base + "/" + entry))
		if dir != at("proj/src") {
			t.Fatalf("%s: base directory %s", entry, dir)
		}
		vendor := FindVendorRoot("", dir)
		for path, want := range map[string]string{"../lib/a.j": "proj/lib/a.j", "@s/p/": "decks/p/p.j", "@s/p/util.j": "decks/p/util.j"} {
			if got, err := Resolve(path, dir, nil, vendor); err != nil || got != at(want) {
				t.Errorf("%s from %s: %s, %v, want %s", path, entry, got, err, at(want))
			}
		}
	}
}
