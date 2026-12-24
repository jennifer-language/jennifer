// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package kv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func newRegistry() *registry { return &registry{stores: map[int64]*store{}} }

// A ttl whose deadline a store file cannot hold means no expiry, and the file
// stays readable.
func TestLongTTLSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "st.kv")
	r := newRegistry()
	s := call(t, r.openFileFn, str(path))
	call(t, r.setFn, s, str("a"), str("1"), iv(0))
	call(t, r.setFn, s, str("k"), str("v"), iv(9_000_000_000))
	r2 := newRegistry()
	s2 := call(t, r2.openFileFn, str(path))
	for k, want := range map[string]string{"a": "1", "k": "v"} {
		if got := call(t, r2.getFn, s2, str(k)); got.Str() != want {
			t.Errorf("reopened get %s = %q, want %q", k, got.Str(), want)
		}
	}
	now := time.Now()
	if e := expiryFor(7_000_000_000, now); e.IsZero() {
		t.Error("a deadline before 2262 was dropped")
	}
}

// A file an older version wrote with such a deadline wrapped around opens, and
// the key does not expire.
func TestWrappedDeadlineReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "st.kv")
	if err := os.WriteFile(path, []byte("YQ== MQ== 0\naw== dg== -7648682549730083156\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRegistry()
	s := call(t, r.openFileFn, str(path))
	if got := call(t, r.getFn, s, str("k")); got.Str() != "v" {
		t.Errorf("get k = %q, want v", got.Str())
	}
	call(t, r.setFn, s, str("b"), str("2"), iv(0))
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "-") {
		t.Errorf("the wrapped deadline was written back: %q", b)
	}
}

// A store opened through a symlink writes the file the link points to, with
// the target there or not yet, and shares its lock and its handle.
func TestOpenFileThroughSymlink(t *testing.T) {
	for _, exists := range []bool{true, false} {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
			t.Fatal(err)
		}
		file, link := filepath.Join(dir, "real", "st.kv"), filepath.Join(dir, "link.kv")
		if exists {
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(filepath.Join("real", "st.kv"), link); err != nil {
			t.Skipf("no symlinks: %v", err)
		}
		r := newRegistry()
		s := call(t, r.openFileFn, str(link))
		locked := ""
		testHookLocked = func(lp string) { locked = lp }
		_, err := r.setFn(ctx, []runtime.Value{s, str("a"), str("1"), iv(0)})
		testHookLocked = nil
		if err != nil {
			t.Fatal(err)
		}
		if real, _ := filepath.EvalSymlinks(file); locked != real+".lock" {
			t.Errorf("target exists=%v: lock %q, want the one beside the target", exists, locked)
		}
		if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("target exists=%v: the link was replaced", exists)
		}
		if b, _ := os.ReadFile(file); string(b) != "YQ== MQ== 0\n" {
			t.Errorf("target exists=%v: target holds %q", exists, b)
		}
		same := call(t, r.openFileFn, str(file))
		if got := call(t, r.getFn, same, str("a")); got.Str() != "1" {
			t.Errorf("target exists=%v: opened by its name, a = %q", exists, got.Str())
		}
	}
}

func TestCanonicalPathLinkLoop(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if os.Symlink(a, b) != nil || os.Symlink(b, a) != nil {
		t.Skip("no symlinks")
	}
	if _, err := newRegistry().openFileFn(ctx, []runtime.Value{str(a)}); err == nil {
		t.Error("a link loop opened")
	}
}

// The file size is capped on read and on write; a refused write leaves the
// store as it was.
func TestStoreFileSizeCap(t *testing.T) {
	old := maxFileBytes
	defer func() { maxFileBytes = old }()
	maxFileBytes = 64
	dir := t.TempDir()
	big := filepath.Join(dir, "big.kv")
	if err := os.WriteFile(big, []byte(strings.Repeat("YQ== MQ== 0\n", 6)), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRegistry()
	if _, err := r.openFileFn(ctx, []runtime.Value{str(big)}); dataerr.KindOf(err) != "limit" {
		t.Errorf("open over the cap: %v, want kind limit", err)
	}
	path := filepath.Join(dir, "st.kv")
	s := call(t, r.openFileFn, str(path))
	call(t, r.setFn, s, str("a"), str("1"), iv(0))
	if _, err := r.setFn(ctx, []runtime.Value{s, str("b"), str(strings.Repeat("x", 100)), iv(0)}); dataerr.KindOf(err) != "limit" {
		t.Errorf("write over the cap: %v, want kind limit", err)
	}
	if call(t, r.hasFn, s, str("b")).Bool() {
		t.Error("the refused write stayed in memory")
	}
	call(t, r.openFileFn, str(path))
}

// Parsing stops at the first malformed line, before the rest is split.
func TestParseStopsAtFirstBadLine(t *testing.T) {
	data := []byte(strings.Repeat("\n", 1<<20))
	if n := testing.AllocsPerRun(3, func() {
		if _, err := parseFile("x.kv", data); err == nil {
			t.Fatal("blank lines parsed")
		}
	}); n > 50 {
		t.Errorf("%v allocations for a file whose first line is malformed", n)
	}
	if got := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = parseFile("x.kv", data)
		}
	}).AllocedBytesPerOp(); got > 1<<16 {
		t.Errorf("%d bytes allocated for a file whose first line is malformed", got)
	}
}

// A lock stamped ahead of the clock is a crashed writer's from before the
// clock was set back.
func TestFutureLockIsStale(t *testing.T) {
	now := time.Now().Unix()
	for stamp, want := range map[int64]bool{99999999999: true, now + 3600: true, now + 2: false, now: false, now - 3600: true} {
		if got := lockIsStale("unused", "1.2.3 "+itoa(stamp)); got != want {
			t.Errorf("stamp %d seconds from now: stale = %v, want %v", stamp-now, got, want)
		}
	}
}
