// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fslib

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/limits"
	jrt "jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// scan is a baseline scanTree that must succeed.
func scan(t *testing.T, root string) map[string]snapEntry {
	t.Helper()
	snap, err := scanTree(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// A directory that cannot be read for a while loses no entries: no event is
// reported until it is readable, then only what changed.
func TestWatchKeepsUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	for _, mode := range []os.FileMode{0, 0o400} { // no listing; a listing without lstat
		for _, below := range []string{"sub", "."} {
			dir := t.TempDir()
			sub := filepath.Join(dir, "sub")
			if err := os.MkdirAll(filepath.Join(sub, "deep"), 0o755); err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{"a.txt", "sub/b.txt", "sub/deep/c.txt"} {
				if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			locked := filepath.Join(dir, below)
			root := dir + "/./" // unclean: entries do not start with it
			base := scan(t, root)
			if err := os.Chmod(locked, mode); err != nil {
				t.Fatal(err)
			}
			hidden, err := scanTree(root, base)
			_ = os.Chmod(locked, 0o755)
			if err != nil {
				t.Fatal(err)
			}
			if ev := diffSnap(base, hidden); len(ev) != 0 {
				t.Errorf("mode %o on %s: events %v, want none", mode, below, ev)
			}
			if err := os.Remove(filepath.Join(sub, "b.txt")); err != nil {
				t.Fatal(err)
			}
			after, _ := scanTree(root, hidden)
			gone := false
			for _, e := range diffSnap(hidden, after) {
				if e.kind == "created" {
					t.Errorf("mode %o on %s: %v after it is readable again", mode, below, e)
				}
				gone = gone || e.kind == "deleted" && filepath.Base(e.path) == "b.txt"
			}
			if !gone {
				t.Errorf("mode %o on %s: the real deletion is not reported", mode, below)
			}
		}
	}
}

// fs.list, fs.walk and fs.watch refuse more entries than the cap; a watched
// tree that grows past it ends the watcher with that error.
func TestEntryCap(t *testing.T) {
	saved := maxDirEntries
	maxDirEntries = 5
	defer func() { ResetWatchersForTest(); maxDirEntries = saved }()
	dir := t.TempDir()
	add := func(n int) {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(n)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for n := range 4 {
		add(n)
	}
	arg := []Value{jrt.StringVal(dir)}
	capped := func(what string, err error) {
		t.Helper()
		var ce *limits.CapError
		if !errors.As(err, &ce) {
			t.Errorf("%s: %v, want a cap error", what, err)
		}
	}
	w, err := startWatcher(dir, minWatchIntervalMs)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := listFn(jrt.BuiltinCtx{}, arg); err != nil || len(v.List()) != 4 {
		t.Errorf("fs.list: %v, %v", v.Display(), err)
	}
	add(4)
	add(5)
	_, err = listFn(jrt.BuiltinCtx{}, arg)
	capped("fs.list", err)
	_, err = walkFn(jrt.BuiltinCtx{}, arg)
	capped("fs.walk", err)
	_, err = watchFn(jrt.BuiltinCtx{}, arg)
	capped("fs.watch", err)
	for start := time.Now(); ; {
		if _, err = watchNextFn(jrt.BuiltinCtx{}, []Value{w}); err != nil || time.Since(start) > testslow.Scale(5*time.Second) {
			break
		}
	}
	capped("fs.next", err)
	if v, err := watchHasEventFn(jrt.BuiltinCtx{}, []Value{w}); err != nil || !v.Bool() {
		t.Errorf("fs.hasEvent with an error waiting: %v, %v", v.Display(), err)
	}
}

// task.cancel wakes a task blocked in fs.next; the watcher stays open.
func TestNextWakesOnCancel(t *testing.T) {
	defer ResetWatchersForTest()
	w, err := startWatcher(t.TempDir(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	ts := &jrt.TaskState{}
	done := make(chan error, 1)
	go func() {
		_, err := watchNextFn(jrt.BuiltinCtx{Cancel: ts}, []Value{w})
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	ts.RequestCancel()
	select {
	case err := <-done:
		var re *jrt.RuntimeError
		if !errors.As(err, &re) || re.Kind != "cancelled" {
			t.Errorf("got %v, want kind cancelled", err)
		}
	case <-time.After(testslow.Scale(5 * time.Second)):
		t.Fatal("fs.next did not wake")
	}
	if _, err := watchHasEventFn(jrt.BuiltinCtx{}, []Value{w}); err != nil {
		t.Errorf("the watcher is gone: %v", err)
	}
}

// fs.realpath names the file the other functions open: `link/..` is the parent
// of the link's target.
func TestRealpathDotDotAfterSymlink(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"real/sub", "work"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for f, text := range map[string]string{"real/img": "A", "work/img": "B", "work/only": "C"} {
		if err := os.WriteFile(filepath.Join(base, f), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../real/sub", filepath.Join(base, "work/link")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	t.Chdir(filepath.Join(base, "work/link")) // $PWD names the link
	t.Setenv("PWD", filepath.Join(base, "work/link"))
	for path, want := range map[string]string{
		base + "/work/link/../img": "real/img", "../img": "real/img", "./../../work/link/../img": "real/img", "..": "real", ".": "real/sub",
	} {
		v, err := realpathFn(jrt.BuiltinCtx{}, []Value{jrt.StringVal(path)})
		if err != nil || v.Str() != filepath.Join(base, want) {
			t.Errorf("fs.realpath(%q) = %s, %v, want %s", path, v.Display(), err, want)
		}
	}
	for _, path := range []string{base + "/work/link/../only", base + "/work/img/../only", "../only"} {
		if v, err := realpathFn(jrt.BuiltinCtx{}, []Value{jrt.StringVal(path)}); err == nil {
			t.Errorf("fs.realpath(%q) = %s, but the path names no file", path, v.Display())
		}
	}
}
