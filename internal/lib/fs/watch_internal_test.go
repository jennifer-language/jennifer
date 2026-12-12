// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fslib

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

func TestDiffSnap(t *testing.T) {
	prev := map[string]snapEntry{
		"/x":   {mtime: 5, isDir: true},
		"/x/a": {mtime: 1, isDir: false},
		"/x/b": {mtime: 2, isDir: false},
	}
	cur := map[string]snapEntry{
		"/x":   {mtime: 5, isDir: true},  // unchanged
		"/x/a": {mtime: 9, isDir: false}, // modified
		"/x/c": {mtime: 3, isDir: false}, // created
	}
	got := diffSnap(prev, cur)
	want := []watchEvent{
		{path: "/x/a", kind: "modified", isDir: false},
		{path: "/x/b", kind: "deleted", isDir: false},
		{path: "/x/c", kind: "created", isDir: false},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	// No change -> no events.
	if e := diffSnap(cur, cur); len(e) != 0 {
		t.Errorf("identical snapshots should produce no events, got %+v", e)
	}
}

func TestScanTreeFileAndDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "b.txt"), []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}

	snap := scanTree(dir)
	// root dir + a.txt + sub + sub/b.txt
	if len(snap) != 4 {
		t.Fatalf("scanTree got %d entries, want 4", len(snap))
	}
	if e, ok := snap[dir]; !ok || !e.isDir {
		t.Errorf("root should be present and marked a dir")
	}
	if e, ok := snap[filepath.Join(dir, "a.txt")]; !ok || e.isDir {
		t.Errorf("a.txt should be present and not a dir")
	}
	if e, ok := snap[filepath.Join(sub, "b.txt")]; !ok || e.isDir {
		t.Errorf("sub/b.txt should be present")
	}

	// A single file scans to exactly one entry.
	if single := scanTree(filepath.Join(dir, "a.txt")); len(single) != 1 {
		t.Fatalf("single-file scan got %d entries, want 1", len(single))
	}
	// A missing path scans to an empty snapshot (later appearance = "created").
	if missing := scanTree(filepath.Join(dir, "nope")); len(missing) != 0 {
		t.Fatalf("missing-path scan got %d entries, want 0", len(missing))
	}
}

func TestWatcherDetectsChange(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(target, []byte("initial"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The change is seen by mtime alone (same size): date the baseline back
	// so the rewrite differs however coarse the clock.
	backdate(t, target)
	w := &watcher{root: dir, events: make(chan watchEvent, watchBuffer), done: make(chan struct{})}
	go w.run(20*time.Millisecond, scanTree(dir))
	defer w.stop()

	if err := os.WriteFile(target, []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(testslow.Scale(5 * time.Second))
	for {
		select {
		case e := <-w.events:
			if e.path == target && e.kind == "modified" {
				return // success
			}
		case <-deadline:
			t.Fatal("no modified event for f.txt within 3s")
		}
	}
}

func TestWatchBuiltinSurface(t *testing.T) {
	ResetWatchersForTest()
	defer ResetWatchersForTest()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	backdate(t, filepath.Join(dir, "a.txt"))

	v, err := watchWithFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(dir), watchOpts(20)})
	if err != nil {
		t.Fatalf("fs.watchWith: %v", err)
	}
	if !isWatcher(v) {
		t.Fatalf("fs.watchWith did not return an fs.Watcher: %+v", v)
	}

	// Make a change and wait for the poller to enqueue an event.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	has := false
	for deadline := time.Now().Add(testslow.Scale(5 * time.Second)); !has && time.Now().Before(deadline); {
		hv, herr := watchHasEventFn(runtime.BuiltinCtx{}, []Value{v})
		if herr != nil {
			t.Fatal(herr)
		}
		if has = hv.Bool(); !has {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !has {
		t.Fatal("fs.hasEvent never became true after a change")
	}

	ev, err := watchNextFn(runtime.BuiltinCtx{}, []Value{v})
	if err != nil {
		t.Fatalf("fs.next: %v", err)
	}
	if ev.Kind != runtime.KindStruct || ev.StructName() != "Event" {
		t.Fatalf("fs.next did not return an fs.Event: %+v", ev)
	}

	// fs.close stops it (polymorphic), and fs.next then errors rather than blocks.
	if _, err := closeFn(runtime.BuiltinCtx{}, []Value{v}); err != nil {
		t.Fatalf("fs.close(watcher): %v", err)
	}
	if _, err := watchNextFn(runtime.BuiltinCtx{}, []Value{v}); err == nil {
		t.Error("fs.next on a closed watcher should error, not block")
	}
}

// TestWatchRefusesInterval: the positional interval removed in 0.29.0 is
// refused, naming fs.watchWith, before any watcher starts.
func TestWatchRefusesInterval(t *testing.T) {
	dir := t.TempDir()
	watchMu.Lock()
	before := len(watchers)
	watchMu.Unlock()
	_, err := watchFn(runtime.BuiltinCtx{}, []runtime.Value{
		runtime.StringVal(dir), runtime.IntVal(50),
	})
	if err == nil || !strings.Contains(err.Error(), "fs.watchWith(path, fs.WatchOptions{intervalMs: ...})") {
		t.Fatalf("err = %v, want the fs.watchWith hint", err)
	}
	watchMu.Lock()
	after := len(watchers)
	watchMu.Unlock()
	if after != before {
		t.Errorf("a rejected watch must not register a watcher: before=%d after=%d", before, after)
	}
}

// backdate sets path's mtime an hour back, so a later write changes it
// whatever the file system's timestamp resolution.
func backdate(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}
