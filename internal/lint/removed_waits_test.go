// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
)

// TestRemovedWaitShapes: L302 reports the optional-argument shapes 0.29.0
// removed for options structs (M30.25) and leaves their current forms alone.
func TestRemovedWaitShapes(t *testing.T) {
	cfg := lint.DefaultConfig()
	cases := []struct {
		name string
		src  string
		want int
		frag string
	}{
		{"fs.watch with an interval", "use fs;\ndef w as fs.Watcher init fs.watch(\".\", 100);", 1,
			"`fs.watch(path, intervalMs)` was removed in 0.29.0; use `fs.watch(path, fs.WatchOptions{intervalMs: ...})`"},
		{"aliased fs.watch with an interval", "use fs as f;\ndef w as f.Watcher init f.watch(\".\", 100);", 1, "use `f.watch(path, f.WatchOptions{"},
		{"fs.watch", "use fs;\ndef w as fs.Watcher init fs.watch(\".\");", 0, ""},
		{"fs.watch with options", "use fs;\ndef w as fs.Watcher init fs.watch(\".\", fs.WatchOptions{intervalMs: 100});", 0, ""},
		{"os.spawn with a map", "use os;\ndef p as os.Process init os.spawn([\"true\"], {\"stdout\": \"inherit\"});", 1,
			"`os.spawn(argv, options)` was removed in 0.29.0; use `os.spawn(argv, os.SpawnOptions{stdout: ..., stderr: ...})`"},
		{"os.spawn", "use os;\ndef p as os.Process init os.spawn([\"true\"]);", 0, ""},
		{"os.spawn with options", "use os;\ndef p as os.Process init os.spawn([\"true\"], os.SpawnOptions{stdout: \"inherit\"});", 0, ""},
		{"os.waitTimeout", "use os;\ndef p as os.Process init os.spawn([\"true\"]);\ndef r as os.Result init os.waitTimeout($p, 100);", 0, ""},
		{"os.run is untouched", "use os;\ndef r as os.Result init os.run([\"true\"], \"in\");", 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diags := lintSrcResolved(t, c.src, only("L302"), cfg)
			if got := countID(diags, "L302"); got != c.want {
				t.Fatalf("L302 count = %d, want %d: %v", got, c.want, diags)
			}
			for _, d := range diags {
				if d.ID == "L302" && !strings.Contains(d.Message, c.frag) {
					t.Errorf("L302 message %q lacks %q", d.Message, c.frag)
				}
			}
		})
	}
}
