// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package kv is an in-process key/value store with per-key TTL: the local,
// no-server backend that parallels the `memcache` / `redis` clients. A store is
// an integer handle into a run-scoped registry (the pattern `net.Conn` /
// `hash.Stream` use), so a `kv.Store` value shares its backing map across
// value-copies and across `spawn`ed tasks - the shared mutable state a pure `.j`
// module cannot hold itself. The registry lives on the host/root interpreter
// (via Interpreter.HostSharedState) rather than a per-Install closure, so a
// handle resolves across a module boundary: a store opened in the entry program
// is usable from an imported module, and vice versa, throughout one run. Pure Go
// stdlib (`sync`, `time`), so TinyGo-clean and available on both binaries.
//
// The verb set deliberately mirrors `memcache` (set / add / get / delete / touch
// / incr) so the `session` / `ratelimit` backend selector can dispatch to any of
// the three uniformly. Beside strings, an in-memory store holds opaque library
// values (setValue / getValue): a parsed json.Value and its kin are immutable, so
// the store keeps the one tree and every reader shares it - the way concurrent
// handlers share a parsed document that a writer replaces atomically.
package kv

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix and `use` name.
const LibraryName = "kv"

// entry is one stored value with an optional absolute expiry (zero = no expiry).
// obj is non-nil for an opaque library value stored by setValue (then value is
// unused); such an entry is read with getValue, never with get / incr.
type entry struct {
	value   string
	obj     *runtime.Value
	expires time.Time
}

// store is one key/value map guarded by its own lock (spawned tasks sharing a
// handle can touch it concurrently). `path` is "" for a memory-only store, or a
// file the store is flushed to after every mutation (openFile), so its contents
// survive across `jennifer run` invocations.
type store struct {
	mu     sync.Mutex
	data   map[string]entry
	path   string
	writes int // mutations since the last active-expiry sweep
	// key is the canonical path an openFile store is registered under in
	// registry.paths, and refs counts the open handles sharing it (each
	// openFile of one path gets its own handle id, so a second close of one
	// handle cannot drop another's reference); both are guarded by registry.mu.
	key  string
	refs int
	// onDisk is what this store last read from or wrote to path: whether the
	// file existed and the SHA-256 of its content. A flush refuses to replace a
	// file that no longer matches it (another writer got there first).
	onDisk fileVersion
	// onDiskInfo is the stat of that file, nil when there is none (sameFile).
	onDiskInfo os.FileInfo
	// owner is the call chain (BuiltinCtx.Depth) of the kv.update holding mu,
	// nil otherwise, guarded by ownMu: a call from that chain is refused
	// rather than waiting for itself (M32.22).
	ownMu sync.Mutex
	owner any
}

// sweepInterval is the minimum number of mutations between full expired-entry
// sweeps; a larger store waits len/2 mutations (see maybeSweepLocked).
// TTL eviction is otherwise lazy (on access), so without this a flood of
// distinct short-lived keys - a rate limiter keyed by an attacker-controlled IP -
// would accumulate expired entries that are never accessed again and so never
// evicted. The sweep bounds memory to the *unexpired* working set (plus at most
// about half the live size in recently-expired entries). There is no cap on unexpired live data:
// that is the program's own responsibility (like an unbounded list), and a
// distributed backend with a server-side maxmemory policy is the answer for an
// adversarial, unbounded working set.
const sweepInterval = 512

// maybeSweepLocked drops every expired entry once max(sweepInterval, len/2)
// mutations have accumulated. The interval scales with the store, so the O(n)
// sweep costs amortised O(1) per mutation; a fixed interval made n writes cost
// O(n^2). The caller holds s.mu.
func (s *store) maybeSweepLocked(now time.Time) {
	s.writes++
	if s.writes < max(sweepInterval, len(s.data)/2) {
		return
	}
	s.writes = 0
	for k, e := range s.data {
		if !e.expires.IsZero() && !now.Before(e.expires) {
			delete(s.data, k)
		}
	}
}

// putLocked stores e at key and persists the store. When the write fails the
// previous entry is restored, so memory never holds a change the file lacks: a
// failed write cannot leave, say, a destroyed session alive on disk while gone
// in memory, to come back on the next openFile. The caller holds s.mu.
func (s *store) putLocked(key string, e entry) error {
	prev, had := s.data[key]
	s.data[key] = e
	if err := s.flushLocked(); err != nil {
		if had {
			s.data[key] = prev
		} else {
			delete(s.data, key)
		}
		return err
	}
	return nil
}

// deleteLocked removes key and persists the store, restoring the entry when the
// write fails (see putLocked). The caller holds s.mu.
func (s *store) deleteLocked(key string) error {
	prev, had := s.data[key]
	delete(s.data, key)
	if err := s.flushLocked(); err != nil {
		if had {
			s.data[key] = prev
		}
		return err
	}
	return nil
}

// flushLocked writes the (unexpired) store to its file, atomically (temp +
// rename). A no-op for a memory-only store. The caller holds s.mu. Values and
// keys are base64-encoded so an arbitrary string cannot break the line format;
// the expiry is stored as a unix-nano deadline (0 = no expiry).
func (s *store) flushLocked() error {
	if s.path == "" {
		return nil
	}
	now := time.Now()
	var b strings.Builder
	for k, e := range s.data {
		if !e.expires.IsZero() && !now.Before(e.expires) {
			continue // drop expired entries from the persisted set
		}
		exp := int64(0)
		if !e.expires.IsZero() {
			exp = e.expires.UnixNano()
		}
		b.WriteString(base64.StdEncoding.EncodeToString([]byte(k)))
		b.WriteByte(' ')
		b.WriteString(base64.StdEncoding.EncodeToString([]byte(e.value)))
		b.WriteByte(' ')
		b.WriteString(strconv.FormatInt(exp, 10))
		b.WriteByte('\n')
	}
	// Write to a uniquely-named temp in the same directory, then rename over the
	// target under the store's write lock, after checking the file is still the
	// version this store last read or wrote (see commitLocked). The unique temp
	// name lets separate processes stage their writes at once without sharing a
	// path; the check under the lock turns a concurrent writer's update into a
	// refused flush rather than a silently lost write.
	content := b.String()
	if int64(len(content)) > maxFileBytes {
		return limits.Capf("%s: the store exceeds the %d-byte limit of a store file; not written", s.path, maxFileBytes)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".tmp.*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	// Preserve the existing store file's permissions: os.CreateTemp makes the temp
	// 0600, so a store deliberately created 0664 for a shared group would lose
	// group access after the first write. A brand-new store is 0600: callers keep
	// session data and directory entries in it.
	perm := os.FileMode(0o600)
	if fi, serr := os.Stat(s.path); serr == nil {
		perm = fi.Mode().Perm()
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	// fsync the data to disk before the rename so a crash just after the rename
	// cannot leave a zero-length store (metadata persisted, data not) - the
	// "crash-atomic" contract the docs promise.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := s.commitLocked(tmpName); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	s.onDisk = versionOf([]byte(content))
	// fsync the directory so the rename entry itself survives a crash. Best-effort:
	// some filesystems do not support directory sync, which is not a flush failure.
	if dir, derr := os.Open(filepath.Dir(s.path)); derr == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

// maxFileBytes caps a store file, on read (a wrong path such as /dev/zero must
// not exhaust memory) and on write (a store never writes what it cannot read
// back). A variable so a test can lower it.
var maxFileBytes int64 = limits.MaxAllocBytes

// maxWrappedExpiry: older versions wrote a deadline past the year 2262 as its
// int64 nanoseconds wrapped around, a number below this one for every write
// before 2116. It is read as no expiry, what such a ttl means now.
const maxWrappedExpiry = math.MinInt64 / 2

// loadFile reads a store file written by flushLocked, dropping entries that have
// already expired, and returns the version it read and its stat. A missing file is an empty
// store; a damaged one is a data error of kind "kv", an unreadable one a plain
// error.
func loadFile(path string) (map[string]entry, fileVersion, os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]entry{}, fileVersion{}, nil, nil
		}
		return nil, fileVersion{}, nil, err
	}
	defer f.Close()
	// Taken before the read: a change during it shows as a newer time.
	info, err := f.Stat()
	if err != nil {
		return nil, fileVersion{}, nil, err
	}
	data, err := limits.ReadAll(f, maxFileBytes)
	if errors.Is(err, limits.ErrTooLarge) {
		return nil, fileVersion{}, nil, limits.Capf("%s exceeds the %d-byte limit of a store file", path, maxFileBytes)
	}
	if err != nil {
		return nil, fileVersion{}, nil, err
	}
	m, err := parseFile(path, data)
	if err != nil {
		return nil, fileVersion{}, nil, err
	}
	return m, versionOf(data), info, nil
}

// parseFile decodes the content of a store file.
func parseFile(path string, data []byte) (map[string]entry, error) {
	m := map[string]entry{}
	seen := map[string]bool{}
	now := time.Now()
	// A malformed line is an error, not a skipped entry: a file that is not a
	// kv store (or a damaged one) must not open as an empty or partial store,
	// which the next mutation would then write back over it.
	if len(data) > 0 && data[len(data)-1] != '\n' {
		return nil, dataerr.New("kv", "%s: the last line is not terminated (a truncated write?)", path)
	}
	for i := 0; len(data) > 0; i++ {
		line, rest, _ := bytes.Cut(data, []byte("\n"))
		data = rest
		parts := strings.SplitN(string(line), " ", 4)
		if len(parts) != 3 {
			return nil, dataerr.New("kv", "%s:%d: malformed entry (want \"key value expiry\")", path, i+1)
		}
		// The parser reads exactly what the writer writes: canonical base64
		// (DecodeString also takes CR / LF inside, and non-zero padding bits),
		// an expiry without sign or leading zeros, and each key once.
		kb, e1 := base64.StdEncoding.DecodeString(parts[0])
		vb, e2 := base64.StdEncoding.DecodeString(parts[1])
		exp, e3 := strconv.ParseInt(parts[2], 10, 64)
		canonical := e3 == nil && strconv.FormatInt(exp, 10) == parts[2]
		if canonical && exp < maxWrappedExpiry {
			exp = 0
		}
		if e1 != nil || e2 != nil || !canonical || exp < 0 ||
			base64.StdEncoding.EncodeToString(kb) != parts[0] ||
			base64.StdEncoding.EncodeToString(vb) != parts[1] {
			return nil, dataerr.New("kv", "%s:%d: malformed entry (want \"key value expiry\")", path, i+1)
		}
		if seen[string(kb)] {
			return nil, dataerr.New("kv", "%s:%d: key appears twice", path, i+1)
		}
		seen[string(kb)] = true
		var expires time.Time
		if exp != 0 {
			expires = time.Unix(0, exp)
			if !now.Before(expires) {
				continue // already expired
			}
		}
		m[string(kb)] = entry{value: string(vb), expires: expires}
	}
	return m, nil
}

// registry holds the live stores keyed by integer handle. One registry is shared
// across every interpreter in a run (it lives on the host via HostSharedState),
// so a handle resolves across a module boundary; a fresh one is minted per run,
// so nothing leaks between runs.
type registry struct {
	mu     sync.Mutex
	stores map[int64]*store
	paths  map[string]*store // canonical openFile path -> its store; made on first openFile
	nextID int64
	// updating holds the call chains inside a kv.update's function, guarded
	// by mu: a nested kv.update on one of them is refused.
	updating map[any]bool
}

// canonicalPath resolves path to an absolute, symlink-free form, so two
// spellings of one file share a store. A file that does not exist yet resolves
// through its directory, and through links to the name it will be created
// under.
func canonicalPath(path string) string {
	at, err := module.OSAbs(path)
	if err != nil {
		return path
	}
	for hops := 0; hops < 40; hops++ { // the kernel's own bound on a link chain
		if real, err := filepath.EvalSymlinks(at); err == nil {
			return real
		}
		// Split, unlike Dir, does not clean: `link/..` is the parent of the
		// link's target.
		dir, _ := filepath.Split(at)
		dir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return module.RealPath(path)
		}
		at = filepath.Join(dir, filepath.Base(at))
		target, err := os.Readlink(at)
		if err != nil {
			return at
		}
		if !filepath.IsAbs(target) {
			target = dir + string(filepath.Separator) + target
		}
		at = target
	}
	return module.RealPath(path)
}

// stateKey names the kv registry inside the host interpreter's shared state.
const stateKey = "kv.registry"

// hostRegistry returns the run's single kv registry, creating it on first use.
// It is resolved through the host interpreter at call time (not closed over in
// Install), so the entry program and every module sub-interpreter share one
// registry and a kv.Store handle is valid wherever it is passed within the run.
func hostRegistry(ctx runtime.BuiltinCtx) *registry {
	return ctx.HostSharedState(stateKey, func() any {
		return &registry{stores: map[int64]*store{}}
	}).(*registry)
}

// bind adapts a registry method into a Builtin that resolves the shared registry
// from the call context, so the handle-registry crosses module boundaries.
func bind(fn func(*registry, runtime.BuiltinCtx, []runtime.Value) (runtime.Value, error)) runtime.Builtin {
	return func(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return fn(hostRegistry(ctx), ctx, args)
	}
}

// Install registers the kv surface. Every call resolves the run-shared registry
// via the host interpreter, so a kv.Store handle is valid across module
// boundaries for the whole run (see hostRegistry).
func Install(in runtime.Registry) {
	in.RegisterNamespacedStruct(LibraryName, "Store", []types.Field{
		{Name: "id", Type: types.PrimitiveType(types.TypeInt)},
	})
	in.RegisterNamespaced(LibraryName, "open", bind((*registry).openFn))
	in.RegisterNamespaced(LibraryName, "openFile", bind((*registry).openFileFn))
	in.RegisterNamespaced(LibraryName, "set", bind((*registry).setFn))
	in.RegisterNamespaced(LibraryName, "add", bind((*registry).addFn))
	in.RegisterNamespaced(LibraryName, "get", bind((*registry).getFn))
	in.RegisterNamespaced(LibraryName, "has", bind((*registry).hasFn))
	in.RegisterNamespaced(LibraryName, "keys", bind((*registry).keysFn))
	in.RegisterNamespaced(LibraryName, "delete", bind((*registry).deleteFn))
	in.RegisterNamespaced(LibraryName, "touch", bind((*registry).touchFn))
	in.RegisterNamespaced(LibraryName, "incr", bind((*registry).incrFn))
	in.RegisterNamespaced(LibraryName, "setValue", bind((*registry).setValueFn))
	in.RegisterNamespaced(LibraryName, "getValue", bind((*registry).getValueFn))
	in.RegisterNamespaced(LibraryName, "close", bind((*registry).closeFn))
	in.RegisterNamespacedStruct(LibraryName, "Update", updateFields())
	in.RegisterNamespaced(LibraryName, "update", bind((*registry).updateFn))
}

// makeStore builds the Jennifer-side `kv.Store{id}` value.
func makeStore(id int64) runtime.Value {
	return runtime.NamespacedStructVal(LibraryName, "Store", []runtime.StructField{
		{Name: "id", Value: runtime.IntVal(id)},
	})
}

// resolve pulls the store out of a `kv.Store` argument.
func (r *registry) resolve(fnName string, v runtime.Value) (*store, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Store" {
		return nil, fmt.Errorf("%s: argument must be a kv.Store, got %s", fnName, v.Kind)
	}
	var id int64
	found := false
	for _, f := range v.Fields() {
		if f.Name == "id" {
			if f.Value.Kind != runtime.KindInt {
				return nil, fmt.Errorf("%s: kv.Store.id is not int", fnName)
			}
			id = f.Value.Int()
			found = true
		}
	}
	if !found {
		return nil, fmt.Errorf("%s: kv.Store has no id field", fnName)
	}
	r.mu.Lock()
	s, ok := r.stores[id]
	r.mu.Unlock()
	if !ok {
		return nil, runtime.KindedError("closed", fmt.Sprintf("%s: kv.Store is closed or invalid", fnName))
	}
	return s, nil
}

// live reports the entry at key if present and not expired, evicting it lazily
// on expiry. The caller holds s.mu.
func live(s *store, key string, now time.Time) (entry, bool) {
	e, ok := s.data[key]
	if !ok {
		return entry{}, false
	}
	if !e.expires.IsZero() && !now.Before(e.expires) {
		delete(s.data, key)
		return entry{}, false
	}
	return e, true
}

// ttlArg reads a ttl argument in seconds: 0 means no expiry, and a negative ttl
// is an error rather than a silent "never expires".
func ttlArg(fnName string, v runtime.Value) (int64, error) {
	ttl, err := intArg(fnName, "ttl", v)
	if err != nil {
		return 0, err
	}
	if ttl < 0 {
		return 0, fmt.Errorf("%s: ttl must be >= 0 (0 = no expiry), got %d", fnName, ttl)
	}
	return ttl, nil
}

// expiryFor turns a ttl in seconds (0 = no expiry) into an absolute deadline.
func expiryFor(ttl int64, now time.Time) time.Time {
	if ttl <= 0 {
		return time.Time{}
	}
	// A TTL so large that ttl-seconds overflows a time.Duration would wrap to a
	// past deadline and evict the key immediately. Such a value means
	// "effectively never expires", so treat it as no expiry (the ttl <= 0 case)
	// rather than wrapping.
	if !limits.DurationFitsUnits(ttl, time.Second) {
		return time.Time{}
	}
	// The same for a deadline past the year 2262, which a store file (unix
	// nanoseconds in an int64) cannot hold.
	at := now.Add(time.Duration(ttl) * time.Second)
	if at.After(time.Unix(0, math.MaxInt64)) {
		return time.Time{}
	}
	return at
}

func stringArg(fnName, what string, v runtime.Value) (string, error) {
	if v.Kind != runtime.KindString {
		return "", fmt.Errorf("%s: %s must be string, got %s", fnName, what, v.Kind)
	}
	return v.Str(), nil
}

func intArg(fnName, what string, v runtime.Value) (int64, error) {
	if v.Kind != runtime.KindInt {
		return 0, fmt.Errorf("%s: %s must be int, got %s", fnName, what, v.Kind)
	}
	return v.Int(), nil
}

// openFn implements `kv.open() -> kv.Store`: a fresh, empty store.
func (r *registry) openFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 0 {
		return runtime.Null(), fmt.Errorf("kv.open expects 0 arguments, got %d", len(args))
	}
	r.mu.Lock()
	r.nextID++
	id := r.nextID
	r.stores[id] = &store{data: map[string]entry{}}
	r.mu.Unlock()
	return makeStore(id), nil
}

// openFileFn implements `kv.openFile(path) -> kv.Store`: a store persisted to
// `path`. Its contents are loaded on open and rewritten after every mutation
// (crash-atomically - a uniquely-named temp file renamed over the target - so a
// reader never sees a torn or half-written file, even across processes). State
// survives across `jennifer run` invocations (unlike `open`, which is reset each
// run). Within a process, `spawn`ed tasks share it safely under the per-store
// mutex; a flush from a *separate* process that finds the file changed since this
// store last read or wrote it is refused with kind "kv" (never a silently lost
// write). Note `add`'s test-and-set is
// per-process - it checks the in-memory snapshot loaded at open - so `openFile` +
// `add` is not a cross-process lock; use `redis` / `memcache` for cross-process
// coordination. Opening a path that is already open in this run returns a handle
// to the same store (each openFile needs its own close), so two openers in one
// process - the entry program and an imported module - never overwrite each
// other's writes from separate snapshots.
func (r *registry) openFileFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("kv.openFile expects 1 argument (path), got %d", len(args))
	}
	path, err := stringArg("kv.openFile", "path", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	key := canonicalPath(path)
	// Hold r.mu across the load so two concurrent first opens of one path
	// cannot both load and register separate stores.
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.paths[key]; ok {
		s.refs++
		r.nextID++
		r.stores[r.nextID] = s
		return makeStore(r.nextID), nil
	}
	// Everything below uses the canonical path: a write renames a new file over
	// it, which on a symlink would replace the link and leave its target stale,
	// and the lock beside it must be the same one under every spelling.
	data, version, info, lerr := loadFile(key)
	if lerr != nil {
		return runtime.Null(), fmt.Errorf("kv.openFile: %w", lerr)
	}
	if r.paths == nil {
		r.paths = map[string]*store{}
	}
	r.nextID++
	id := r.nextID
	s := &store{data: data, path: key, key: key, refs: 1, onDisk: version, onDiskInfo: info}
	r.stores[id] = s
	r.paths[key] = s
	return makeStore(id), nil
}

// setFn implements `kv.set(store, key, value, ttl)`: store value with a ttl-second
// expiry (0 = never expires), replacing any existing value.
func (r *registry) setFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 4 {
		return runtime.Null(), fmt.Errorf("kv.set expects 4 arguments (store, key, value, ttl), got %d", len(args))
	}
	s, err := r.resolve("kv.set", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	key, err := stringArg("kv.set", "key", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	value, err := stringArg("kv.set", "value", args[2])
	if err != nil {
		return runtime.Null(), err
	}
	ttl, err := ttlArg("kv.set", args[3])
	if err != nil {
		return runtime.Null(), err
	}
	now := time.Now()
	if err := s.lockFrom(ctx, "kv.set"); err != nil {
		return runtime.Null(), err
	}
	s.maybeSweepLocked(now)
	ferr := s.putLocked(key, entry{value: value, expires: expiryFor(ttl, now)})
	s.mu.Unlock()
	if ferr != nil {
		return runtime.Null(), fmt.Errorf("kv.set: %w", ferr)
	}
	return runtime.Null(), nil
}

// addFn implements `kv.add(store, key, value, ttl) -> bool`: store only if the
// key is absent (or expired); returns whether it stored.
func (r *registry) addFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 4 {
		return runtime.Null(), fmt.Errorf("kv.add expects 4 arguments (store, key, value, ttl), got %d", len(args))
	}
	s, err := r.resolve("kv.add", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	key, err := stringArg("kv.add", "key", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	value, err := stringArg("kv.add", "value", args[2])
	if err != nil {
		return runtime.Null(), err
	}
	ttl, err := ttlArg("kv.add", args[3])
	if err != nil {
		return runtime.Null(), err
	}
	now := time.Now()
	if err := s.lockFrom(ctx, "kv.add"); err != nil {
		return runtime.Null(), err
	}
	defer s.mu.Unlock()
	if _, ok := live(s, key, now); ok {
		return runtime.BoolVal(false), nil
	}
	s.maybeSweepLocked(now)
	if err := s.putLocked(key, entry{value: value, expires: expiryFor(ttl, now)}); err != nil {
		return runtime.Null(), fmt.Errorf("kv.add: %w", err)
	}
	return runtime.BoolVal(true), nil
}

// getFn implements `kv.get(store, key) -> string`: the value, or "" when absent
// or expired.
func (r *registry) getFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("kv.get expects 2 arguments (store, key), got %d", len(args))
	}
	s, err := r.resolve("kv.get", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	key, err := stringArg("kv.get", "key", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	if err := s.lockFrom(ctx, "kv.get"); err != nil {
		return runtime.Null(), err
	}
	defer s.mu.Unlock()
	if e, ok := live(s, key, time.Now()); ok {
		if e.obj != nil {
			return runtime.Null(), fmt.Errorf("kv.get: %q holds a %s value, not a string; read it with kv.getValue", key, objectType(*e.obj))
		}
		return runtime.StringVal(e.value), nil
	}
	return runtime.StringVal(""), nil
}

// objectType names an opaque value's type for messages ("json.Value").
func objectType(v runtime.Value) string {
	return v.StructNS() + "." + v.StructName()
}

// setValueFn implements `kv.setValue(store, key, value, ttl)`: store an opaque
// library value (a json.Value, toml.Value, yaml.Value, xml.Value, ...) with a
// ttl-second expiry (0 = never), replacing whatever the key held. Such values are
// immutable, so the store keeps the value itself - no copy is made here or by
// getValue, and a large parsed document is shared by every reader. Opaque values
// only: a list / map / struct would need a deep copy at both ends (and a module
// struct a cross-boundary identity), which is exactly the cost this avoids; text
// goes through kv.set. In-memory stores only: an openFile store persists strings,
// and an opaque value has no faithful text form in general.
func (r *registry) setValueFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 4 {
		return runtime.Null(), fmt.Errorf("kv.setValue expects 4 arguments (store, key, value, ttl), got %d", len(args))
	}
	s, err := r.resolve("kv.setValue", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	key, err := stringArg("kv.setValue", "key", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	if args[2].Kind != runtime.KindObject {
		return runtime.Null(), fmt.Errorf("kv.setValue: value must be an opaque library value (json.Value, toml.Value, yaml.Value, xml.Value, ...), got %s; store text with kv.set", args[2].Kind)
	}
	ttl, err := ttlArg("kv.setValue", args[3])
	if err != nil {
		return runtime.Null(), err
	}
	if s.path != "" {
		return runtime.Null(), fmt.Errorf("kv.setValue: values live in memory only, and this store is file-backed (kv.openFile); use a kv.open store")
	}
	v := args[2]
	now := time.Now()
	if err := s.lockFrom(ctx, "kv.setValue"); err != nil {
		return runtime.Null(), err
	}
	s.data[key] = entry{obj: &v, expires: expiryFor(ttl, now)}
	s.maybeSweepLocked(now)
	s.mu.Unlock()
	return runtime.Null(), nil
}

// getValueFn implements `kv.getValue(store, key) -> value`: the opaque value
// stored by setValue, shared rather than copied. An absent or expired key is an
// error (there is no empty value of an unknown type to return); check kv.has
// first when absence is expected.
func (r *registry) getValueFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("kv.getValue expects 2 arguments (store, key), got %d", len(args))
	}
	s, err := r.resolve("kv.getValue", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	key, err := stringArg("kv.getValue", "key", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	if err := s.lockFrom(ctx, "kv.getValue"); err != nil {
		return runtime.Null(), err
	}
	e, ok := live(s, key, time.Now())
	s.mu.Unlock()
	switch {
	case !ok:
		return runtime.Null(), fmt.Errorf("kv.getValue: no value at %q (absent or expired); check with kv.has", key)
	case e.obj == nil:
		return runtime.Null(), fmt.Errorf("kv.getValue: %q holds a string; read it with kv.get", key)
	}
	return *e.obj, nil
}

// hasFn implements `kv.has(store, key) -> bool`: whether the key is present and
// unexpired (so "" stored is distinguishable from absent).
func (r *registry) hasFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("kv.has expects 2 arguments (store, key), got %d", len(args))
	}
	s, err := r.resolve("kv.has", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	key, err := stringArg("kv.has", "key", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	if err := s.lockFrom(ctx, "kv.has"); err != nil {
		return runtime.Null(), err
	}
	defer s.mu.Unlock()
	_, ok := live(s, key, time.Now())
	return runtime.BoolVal(ok), nil
}

// keysFn implements `kv.keys(store[, prefix]) -> list of string`: the unexpired
// keys (those starting with prefix, when given), sorted, so a program can sweep
// keys whose owner it no longer knows. A snapshot taken under the store's lock.
func (r *registry) keysFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 && len(args) != 2 {
		return runtime.Null(), fmt.Errorf("kv.keys expects 1 or 2 arguments (store[, prefix]), got %d", len(args))
	}
	s, err := r.resolve("kv.keys", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	prefix := ""
	if len(args) == 2 {
		if prefix, err = stringArg("kv.keys", "prefix", args[1]); err != nil {
			return runtime.Null(), err
		}
	}
	now := time.Now()
	if err := s.lockFrom(ctx, "kv.keys"); err != nil {
		return runtime.Null(), err
	}
	keys := make([]string, 0, len(s.data))
	for k, e := range s.data {
		if strings.HasPrefix(k, prefix) && (e.expires.IsZero() || now.Before(e.expires)) {
			keys = append(keys, k)
		}
	}
	s.mu.Unlock()
	sort.Strings(keys)
	out := make([]runtime.Value, len(keys))
	for i, k := range keys {
		out[i] = runtime.StringVal(k)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeString), out), nil
}

// deleteFn implements `kv.delete(store, key) -> bool`: remove the key; returns
// whether it existed (and was unexpired).
func (r *registry) deleteFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("kv.delete expects 2 arguments (store, key), got %d", len(args))
	}
	s, err := r.resolve("kv.delete", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	key, err := stringArg("kv.delete", "key", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	if err := s.lockFrom(ctx, "kv.delete"); err != nil {
		return runtime.Null(), err
	}
	defer s.mu.Unlock()
	_, ok := live(s, key, time.Now())
	if ok {
		if err := s.deleteLocked(key); err != nil {
			return runtime.Null(), fmt.Errorf("kv.delete: %w", err)
		}
	}
	return runtime.BoolVal(ok), nil
}

// touchFn implements `kv.touch(store, key, ttl) -> bool`: re-arm the key's expiry
// without changing its value; returns whether it existed.
func (r *registry) touchFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("kv.touch expects 3 arguments (store, key, ttl), got %d", len(args))
	}
	s, err := r.resolve("kv.touch", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	key, err := stringArg("kv.touch", "key", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	ttl, err := ttlArg("kv.touch", args[2])
	if err != nil {
		return runtime.Null(), err
	}
	now := time.Now()
	if err := s.lockFrom(ctx, "kv.touch"); err != nil {
		return runtime.Null(), err
	}
	defer s.mu.Unlock()
	e, ok := live(s, key, now)
	if !ok {
		return runtime.BoolVal(false), nil
	}
	e.expires = expiryFor(ttl, now)
	s.maybeSweepLocked(now)
	if err := s.putLocked(key, e); err != nil {
		return runtime.Null(), fmt.Errorf("kv.touch: %w", err)
	}
	return runtime.BoolVal(true), nil
}

// incrFn implements `kv.incr(store, key, delta) -> int`: atomically add delta to
// the numeric value at key and return the new value. An absent (or expired) key
// starts at 0 and is created without expiry, as Redis's INCR, so a counter needs
// no `has` check and two tasks cannot race between check and increment (M29.38).
// `delta` is signed, so a negative
// delta decrements (there is no separate `decr` - one signed verb). Unlike
// memcached's DECR it does NOT floor at 0; a counter may go negative. A
// non-numeric stored value errors.
func (r *registry) incrFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("kv.incr expects 3 arguments (store, key, delta), got %d", len(args))
	}
	s, err := r.resolve("kv.incr", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	key, err := stringArg("kv.incr", "key", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	delta, err := intArg("kv.incr", "delta", args[2])
	if err != nil {
		return runtime.Null(), err
	}
	now := time.Now()
	if err := s.lockFrom(ctx, "kv.incr"); err != nil {
		return runtime.Null(), err
	}
	defer s.mu.Unlock()
	e, ok := live(s, key, now)
	if !ok {
		e = entry{value: "0"}
	}
	if e.obj != nil {
		return runtime.Null(), fmt.Errorf("kv.incr: value at %q is a %s, not a number", key, objectType(*e.obj))
	}
	cur, perr := strconv.ParseInt(e.value, 10, 64)
	if perr != nil {
		return runtime.Null(), fmt.Errorf("kv.incr: value at %q is not a number", key)
	}
	// Reject int64 overflow rather than wrapping silently - Jennifer's integer
	// arithmetic errors on overflow, and kv.incr must match that stance.
	if (delta > 0 && cur > math.MaxInt64-delta) || (delta < 0 && cur < math.MinInt64-delta) {
		return runtime.Null(), fmt.Errorf("kv.incr: %q overflows int64", key)
	}
	cur += delta
	e.value = strconv.FormatInt(cur, 10)
	s.maybeSweepLocked(now)
	if err := s.putLocked(key, e); err != nil {
		return runtime.Null(), fmt.Errorf("kv.incr: %w", err)
	}
	return runtime.IntVal(cur), nil
}

// closeFn implements `kv.close(store)`: drop the store and free its handle.
// Idempotent (closing an already-closed handle is a no-op, M29.46).
func (r *registry) closeFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("kv.close expects 1 argument (store), got %d", len(args))
	}
	if args[0].Kind != runtime.KindStruct || args[0].StructNS() != LibraryName || args[0].StructName() != "Store" {
		return runtime.Null(), fmt.Errorf("kv.close: argument must be a kv.Store, got %s", args[0].Kind)
	}
	for _, f := range args[0].Fields() {
		if f.Name == "id" && f.Value.Kind == runtime.KindInt {
			r.mu.Lock()
			if s, ok := r.stores[f.Value.Int()]; ok {
				if s.heldBy(ctx) {
					r.mu.Unlock()
					return runtime.Null(), reentry("kv.close")
				}
				delete(r.stores, f.Value.Int())
				s.refs--
				if s.refs <= 0 && s.key != "" {
					delete(r.paths, s.key)
				}
			}
			r.mu.Unlock()
		}
	}
	return runtime.Null(), nil
}
