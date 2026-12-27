// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fslib_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The root is reported as given, every entry below it with a cleaned path,
// also for a root that is not clean itself: filepath.Walk cleans the path of
// each entry, so it need not start with the root.
func TestWalkUncleanRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "sub", "a.j"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, tc := range []struct{ root, want string }{
		{"src", "src src/sub src/sub/a.j"},
		{"src/", "src/ src/sub src/sub/a.j"},
		{"./src", "./src src/sub src/sub/a.j"},
		{"./././././src", "./././././src src/sub src/sub/a.j"},
		{"src/../src", "src/../src src/sub src/sub/a.j"},
		{".", ". src src/sub src/sub/a.j"},
		{"./", "./ src src/sub src/sub/a.j"},
		{dir + "//src", dir + "//src " + dir + "/src/sub " + dir + "/src/sub/a.j"},
	} {
		out, err := runProg(t, fmt.Sprintf(`
			use io; use fs;
			for (def s in fs.walk(%q)) { io.printf("%%s ", $s.path); }
		`, tc.root))
		if err != nil {
			t.Fatalf("%s: %v", tc.root, err)
		}
		if got := strings.TrimSpace(out); got != tc.want {
			t.Errorf("walk %q:\n got %s\nwant %s", tc.root, got, tc.want)
		}
	}
}
