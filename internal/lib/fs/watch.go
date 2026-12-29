// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fslib

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// Polling filesystem watch. Deliberately mtime-polling (pure stdlib,
// TinyGo-clean, no dependency), matching what `jennifer serve --watch` does,
// rather than inotify / fsnotify (a dependency that does not build under
// TinyGo). One background goroutine per watcher re-scans the tree every
// `interval`, diffs a path->mtime snapshot, and pushes change events onto a
// channel a `fs.next` pull loop drains - the same handle-into-a-registry +
// pull-loop shape as fs.File and httpd, so a `spawn`ed loop can react to changes
// while the program does other work. Bursts within one interval (an editor's
// write / rename / chmod on save) coalesce into the snapshot diff, so a save is
// one event, not three.

const (
	defaultWatchIntervalMs = 300
	minWatchIntervalMs     = 20
	// watchBuffer bounds queued events; a slow consumer applies backpressure to
	// the poll goroutine, which then coalesces further changes into the next
	// snapshot diff (never losing the net change).
	watchBuffer = 256
	// maxWatchers bounds live watchers so a leak (watch without a matching
	// fs.close) surfaces a catchable error rather than growing without bound.
	maxWatchers = 1024
)

type watchEvent struct {
	path  string
	kind  string // "created" | "modified" | "deleted"
	isDir bool
}

// snapEntry is one path's polled state.
type snapEntry struct {
	mtime int64
	isDir bool
}

type watcher struct {
	root      string
	events    chan watchEvent
	done      chan struct{}
	closeOnce sync.Once
	err       error // why the watcher stopped by itself; set before done closes
}

func (w *watcher) stop() { w.fail(nil) }

// fail stops the watcher; err is what fs.next then throws.
func (w *watcher) fail(err error) {
	w.closeOnce.Do(func() {
		w.err = err
		close(w.done)
	})
}

// The registry: integer id -> live watcher. Guarded by watchMu so spawn tasks
// share it safely. Package-global (survives across interpreters), mirroring the
// fs.File handle registry.
var (
	watchMu     sync.Mutex
	watchers    = map[int64]*watcher{}
	nextWatchID int64
)

func installWatch(in runtime.Registry) {
	// Options of watch: intervalMs defaults to 300 and is at least 20.
	in.RegisterNamespacedStruct(LibraryName, "WatchOptions", []types.Field{
		{Name: "intervalMs", Type: types.PrimitiveType(types.TypeInt), Default: strconv.Itoa(defaultWatchIntervalMs)},
	})
	in.RegisterNamespaced(LibraryName, "watch", watchFn)
	in.RegisterNamespaced(LibraryName, "next", watchNextFn)
	in.RegisterNamespaced(LibraryName, "hasEvent", watchHasEventFn)
	// fs.close (handles.go) stops a watcher too - it dispatches on the struct.
}

// ResetWatchersForTest stops all watchers and clears the registry between tests.
// Exported for the `_test` package; not part of the user-facing surface.
func ResetWatchersForTest() {
	watchMu.Lock()
	defer watchMu.Unlock()
	for _, w := range watchers {
		w.stop()
	}
	watchers = map[int64]*watcher{}
	nextWatchID = 0
}

// makeWatcher builds the Jennifer-side `fs.Watcher{id}` value.
func makeWatcher(id int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "Watcher", []runtime.StructField{
		{Name: "id", Value: runtime.IntVal(id)},
	})
}

// isWatcher reports whether v is an fs.Watcher value (for polymorphic fs.close).
func isWatcher(v Value) bool {
	return v.Kind == runtime.KindStruct && v.StructNS() == LibraryName && v.StructName() == "Watcher"
}

// extractWatcherID pulls the integer id out of an `fs.Watcher{...}` value.
func extractWatcherID(fnName string, v Value) (int64, error) {
	if !isWatcher(v) {
		return 0, fmt.Errorf("%s: argument must be an fs.Watcher, got %s", fnName, v.Kind)
	}
	for _, f := range v.Fields() {
		if f.Name == "id" {
			if f.Value.Kind != runtime.KindInt {
				return 0, fmt.Errorf("%s: fs.Watcher.id is not int (got %s)", fnName, f.Value.Kind)
			}
			return f.Value.Int(), nil
		}
	}
	return 0, fmt.Errorf("%s: fs.Watcher has no id field", fnName)
}

// makeEvent builds the Jennifer-side `fs.Event{path, kind, isDir}` value.
func makeEvent(e watchEvent) Value {
	return runtime.NamespacedStructVal(LibraryName, "Event", []runtime.StructField{
		{Name: "path", Value: runtime.StringVal(e.path)},
		{Name: "kind", Value: runtime.StringVal(e.kind)},
		{Name: "isDir", Value: runtime.BoolVal(e.isDir)},
	})
}

// watchFn implements `fs.watch(path[, fs.WatchOptions]) -> fs.Watcher`,
// polling at the options' intervalMs (no options: the default).
func watchFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 && len(args) != 2 {
		return runtime.Null(), fmt.Errorf("fs.watch expects 1 or 2 arguments (path, fs.WatchOptions), got %d", len(args))
	}
	return watchAs("fs.watch", args)
}

// watchAs is watch named fn: args holds the path and, optionally, an
// fs.WatchOptions.
func watchAs(fn string, args []Value) (Value, error) {
	path, err := takeStringArg(fn, args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if len(args) == 1 {
		return startWatcher(path, defaultWatchIntervalMs)
	}
	o := args[1]
	if o.Kind != runtime.KindStruct || o.StructNS() != LibraryName || o.StructName() != "WatchOptions" {
		return runtime.Null(), fmt.Errorf("%s: options must be an fs.WatchOptions, got %s", fn, o.Kind)
	}
	intervalMs := int64(defaultWatchIntervalMs)
	for _, f := range o.Fields() {
		if f.Name != "intervalMs" {
			continue
		}
		if f.Value.Kind != runtime.KindInt {
			return runtime.Null(), fmt.Errorf("%s: fs.WatchOptions.intervalMs must be int, got %s", fn, f.Value.Kind)
		}
		intervalMs, err = checkWatchInterval(fn, f.Value.Int())
		if err != nil {
			return runtime.Null(), err
		}
	}
	return startWatcher(path, intervalMs)
}

// checkWatchInterval accepts a poll interval of at least minWatchIntervalMs
// that fits a time.Duration.
func checkWatchInterval(fn string, ms int64) (int64, error) {
	if ms < minWatchIntervalMs {
		return 0, fmt.Errorf("%s: intervalMs must be >= %d, got %d", fn, minWatchIntervalMs, ms)
	}
	// An interval so large that intervalMs-ms overflows a time.Duration would
	// wrap negative and panic time.NewTicker inside the watcher goroutine - an
	// asynchronous, uncatchable crash. Reject it here, before the goroutine
	// starts, as a catchable error.
	if !limits.DurationFitsUnits(ms, time.Millisecond) {
		return 0, fmt.Errorf("%s: intervalMs %d is too large", fn, ms)
	}
	return ms, nil
}

// startWatcher registers a watcher on path and starts its poll loop.
func startWatcher(path string, intervalMs int64) (Value, error) {
	// The baseline is taken before fs.watch returns, so a change the program
	// makes right after the call is a change against it, not part of it.
	snap, err := scanTree(path, nil)
	if err != nil {
		return runtime.Null(), limits.Capf("fs.watch: %v", err)
	}
	watchMu.Lock()
	if len(watchers) >= maxWatchers {
		watchMu.Unlock()
		return runtime.Null(), limits.Capf("fs.watch: too many open watchers (limit %d) - close some with fs.close", maxWatchers)
	}
	nextWatchID++
	id := nextWatchID
	w := &watcher{
		root:   path,
		events: make(chan watchEvent, watchBuffer),
		done:   make(chan struct{}),
	}
	watchers[id] = w
	watchMu.Unlock()

	go w.run(time.Duration(intervalMs)*time.Millisecond, snap)
	return makeWatcher(id), nil
}

// resolveWatcher returns the live watcher for an id, or a positioned error if
// the id is unknown (typical cause: use after close).
func resolveWatcher(fnName string, id int64) (*watcher, error) {
	watchMu.Lock()
	defer watchMu.Unlock()
	w, ok := watchers[id]
	if !ok {
		return nil, runtime.KindedError("closed", fmt.Sprintf("%s: fs.Watcher id %d is not open (already closed, or never opened)", fnName, id))
	}
	return w, nil
}

func watchNextFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.next expects 1 argument (fs.Watcher), got %d", len(args))
	}
	id, err := extractWatcherID("fs.next", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	w, err := resolveWatcher("fs.next", id)
	if err != nil {
		return runtime.Null(), err
	}
	event := func(e watchEvent) (Value, error) {
		// A path that is not valid UTF-8 is refused as fs.list refuses the
		// name (M29.50); the event is consumed.
		if err := checkName("fs.next", w.root, "path", e.path, ""); err != nil {
			return runtime.Null(), err
		}
		return makeEvent(e), nil
	}
	// Block until the next change, or until the watcher is closed (so a `spawn`
	// pull loop can be released by fs.close from another task).
	select {
	case e := <-w.events:
		return event(e)
	case <-ctx.Cancel.CancelSignal():
		return runtime.Null(), runtime.ErrTaskCancelled()
	case <-w.done:
		if w.err != nil {
			select {
			case e := <-w.events: // what was seen before the watcher gave up
				return event(e)
			default:
			}
			return runtime.Null(), limits.Capf("fs.next: %v", w.err)
		}
		return runtime.Null(), runtime.KindedError("closed", fmt.Sprintf("fs.next: fs.Watcher id %d was closed", id))
	}
}

func watchHasEventFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.hasEvent expects 1 argument (fs.Watcher), got %d", len(args))
	}
	id, err := extractWatcherID("fs.hasEvent", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	w, err := resolveWatcher("fs.hasEvent", id)
	if err != nil {
		return runtime.Null(), err
	}
	// A non-consuming check: len() of a buffered channel is the queued count.
	// A watcher that gave up has its error waiting.
	select {
	case <-w.done:
		return runtime.BoolVal(len(w.events) > 0 || w.err != nil), nil
	default:
	}
	return runtime.BoolVal(len(w.events) > 0), nil
}

// closeWatcher stops a watcher and removes it from the registry. Called by the
// polymorphic fs.close (handles.go).
func closeWatcher(id int64) error {
	watchMu.Lock()
	w, ok := watchers[id]
	if !ok {
		watchMu.Unlock()
		return nil // a second close does nothing (M29.46)
	}
	delete(watchers, id)
	watchMu.Unlock()
	w.stop()
	return nil
}

// run is the poll loop: every `interval`, re-scan the tree, diff against the
// last snapshot (the first one taken by startWatcher), and deliver the change
// events.
func (w *watcher) run(interval time.Duration, snap map[string]snapEntry) {
	// Defence in depth: the interpreter has no top-level recover, so any panic on
	// this goroutine would crash the whole process. Convert one into a clean stop
	// (fs.next / hasEvent then report the watcher closed) rather than a crash. The
	// known trigger - a NewTicker panic from an overflowing interval - is already
	// rejected in fs.watch before this goroutine starts.
	defer func() {
		if recover() != nil {
			w.stop()
		}
	}()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-w.done:
			return
		case <-ticker.C:
			cur, err := scanTree(w.root, snap)
			if err != nil {
				w.fail(err)
				return
			}
			for _, e := range diffSnap(snap, cur) {
				select {
				case w.events <- e:
				case <-w.done:
					return
				}
			}
			snap = cur
		}
	}
}

// scanTree returns a path->state snapshot of `root`: a single file, or every
// entry under a directory (recursive; of the symlinks only the root is
// followed, as in fs.walk, and anew in each scan, so a re-pointed one shows
// up). A missing path yields an empty map, so its later appearance reads as
// "created" and its removal as "deleted". What cannot be read for another
// reason keeps its entries of prev, the snapshot before, so a passing failure
// (permissions, no free descriptor) does not read as a deletion. A tree over
// maxDirEntries entries is an error.
func scanTree(root string, prev map[string]snapEntry) (map[string]snapEntry, error) {
	out := map[string]snapEntry{}
	walkRoot, err := resolveRoot(root)
	var info os.FileInfo
	if err == nil {
		info, err = os.Lstat(walkRoot)
	}
	if err != nil {
		if !missing(err) && prev != nil {
			return prev, nil
		}
		return out, nil
	}
	if !info.IsDir() {
		out[root] = snapEntry{mtime: info.ModTime().UnixNano(), isDir: false}
		return out, nil
	}
	unread := map[string]bool{} // as reported; the root under its own name
	walkErr := filepath.Walk(walkRoot, func(p string, fi os.FileInfo, werr error) error {
		if missing(werr) {
			return nil
		}
		name := walkReported(root, walkRoot, p)
		if werr != nil {
			unread[name] = true
		}
		if fi == nil {
			return nil
		}
		if len(out) >= maxDirEntries {
			return errWalkCap
		}
		out[name] = snapEntry{mtime: fi.ModTime().UnixNano(), isDir: fi.IsDir()}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("%s holds more than %d entries", root, maxDirEntries)
	}
	if len(unread) > 0 {
		for p, e := range prev {
			if _, ok := out[p]; !ok && (unread[root] || underAny(unread, p)) {
				out[p] = e
			}
		}
	}
	return out, nil
}

// underAny reports whether p or a directory above it is in set.
func underAny(set map[string]bool, p string) bool {
	for !set[p] {
		up := filepath.Dir(p)
		if up == p {
			return false
		}
		p = up
	}
	return true
}

// diffSnap compares two snapshots and returns the change events, sorted by path
// for deterministic delivery order within a tick.
func diffSnap(prev, cur map[string]snapEntry) []watchEvent {
	var events []watchEvent
	for p, ce := range cur {
		if pe, ok := prev[p]; !ok {
			events = append(events, watchEvent{path: p, kind: "created", isDir: ce.isDir})
		} else if pe.mtime != ce.mtime {
			events = append(events, watchEvent{path: p, kind: "modified", isDir: ce.isDir})
		}
	}
	for p, pe := range prev {
		if _, ok := cur[p]; !ok {
			events = append(events, watchEvent{path: p, kind: "deleted", isDir: pe.isDir})
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].path < events[j].path })
	return events
}
