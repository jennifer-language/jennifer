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

// M29.45: fs.watch takes the poll interval in an optional fs.WatchOptions
// (M32.13); fs.watchWith is its deprecated alias.

func watchOpts(ms int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "WatchOptions", []runtime.StructField{
		{Name: "intervalMs", Value: runtime.IntVal(ms)},
	})
}

// TestWatchWithDeliversEvents: a 20 ms interval reports a change, and the
// options made without the field (the 300 ms default) and the alias start a
// watcher too.
func TestWatchWithDeliversEvents(t *testing.T) {
	ResetWatchersForTest()
	defer ResetWatchersForTest()
	dir := t.TempDir()
	target := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	backdate(t, target)
	v, err := watchFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(dir), watchOpts(20)})
	if err != nil {
		t.Fatalf("fs.watch: %v", err)
	}
	if err := os.WriteFile(target, []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := make(chan Value, 1)
	go func() {
		ev, _ := watchNextFn(runtime.BuiltinCtx{}, []Value{v})
		got <- ev
	}()
	select {
	case ev := <-got:
		if ev.Kind != runtime.KindStruct || ev.StructName() != "Event" {
			t.Fatalf("fs.next: %+v", ev)
		}
	case <-time.After(testslow.Scale(5 * time.Second)):
		t.Fatal("no event")
	}
	if _, err := closeFn(runtime.BuiltinCtx{}, []Value{v}); err != nil {
		t.Fatal(err)
	}
	zero := runtime.NamespacedStructVal(LibraryName, "WatchOptions", nil)
	w, err := watchFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(dir), zero})
	if err != nil || !isWatcher(w) {
		t.Fatalf("options without the field: %v, %v", w, err)
	}
	if w, err := watchWithFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(dir), watchOpts(300)}); err != nil || !isWatcher(w) {
		t.Fatalf("fs.watchWith: %v, %v", w, err)
	}
}

// TestWatchWithRejects: an interval below 20 ms (negative too) or too large for
// a duration, a wrong options value and a wrong argument count are errors that
// register no watcher.
func TestWatchWithRejects(t *testing.T) {
	ResetWatchersForTest()
	defer ResetWatchersForTest()
	dir := runtime.StringVal(t.TempDir())
	for _, c := range []struct {
		args []Value
		frag string
	}{
		{[]Value{dir, watchOpts(19)}, "fs.watch: intervalMs must be >= 20, got 19"},
		// intervalMs declares the default 300 (M32.12): an explicit 0 is
		// below the minimum.
		{[]Value{dir, watchOpts(0)}, "fs.watch: intervalMs must be >= 20, got 0"},
		{[]Value{dir, watchOpts(-1)}, "fs.watch: intervalMs must be >= 20, got -1"},
		{[]Value{dir, watchOpts(18014398509481984)}, "fs.watch: intervalMs 18014398509481984 is too large"},
		{[]Value{dir, runtime.IntVal(100)}, "fs.watch: options must be an fs.WatchOptions, got int"},
		{[]Value{dir, watchOpts(0), watchOpts(0)}, "fs.watch expects 1 or 2 arguments (path, fs.WatchOptions), got 3"},
	} {
		_, err := watchFn(runtime.BuiltinCtx{}, c.args)
		if err == nil || !strings.Contains(err.Error(), c.frag) {
			t.Errorf("err = %v, want %q", err, c.frag)
		}
	}
	if _, err := watchWithFn(runtime.BuiltinCtx{}, []Value{dir}); err == nil || !strings.Contains(err.Error(), "fs.watchWith expects 2 arguments") {
		t.Errorf("fs.watchWith with 1 argument: %v", err)
	}
	watchMu.Lock()
	n := len(watchers)
	watchMu.Unlock()
	if n != 0 {
		t.Errorf("%d watchers registered by rejected calls", n)
	}
}
