// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package kv

import (
	"fmt"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// kv.update (M32.22): several keys read and written in one step under the
// store's lock, and on an openFile store in one flush. fn gets the present
// values of the named keys and returns a kv.Update; nothing is written when it
// throws. A call on the locked store from inside fn (its func literal can
// capture the handle), or a nested kv.update on any store, throws instead of
// deadlocking.

// stringMapType is `map of string to string`.
var stringMapType = types.MapType(types.PrimitiveType(types.TypeString), types.PrimitiveType(types.TypeString))

// updateFields is kv.Update: set and delete name keys of the update's list;
// ttl (seconds, 0 = no expiry) applies to every key set, as kv.set's does.
func updateFields() []types.Field {
	return []types.Field{
		{Name: "set", Type: stringMapType},
		{Name: "delete", Type: types.ListType(types.PrimitiveType(types.TypeString))},
		{Name: "ttl", Type: types.PrimitiveType(types.TypeInt)},
	}
}

// reentry is the error of a call on a store from inside the kv.update that
// holds it.
func reentry(fnName string) error {
	return fmt.Errorf("%s: called from inside kv.update on the store it holds; return the change from the update's function instead", fnName)
}

// lockFrom takes the store's lock for a call from ctx, refusing a call made
// from inside the function of the kv.update holding it: the same task's call
// chain (ctx.Depth), which would otherwise wait for itself forever. A call
// from another task waits as usual.
func (s *store) lockFrom(ctx runtime.BuiltinCtx, fnName string) error {
	if s.heldBy(ctx) {
		return reentry(fnName)
	}
	s.mu.Lock()
	return nil
}

// heldBy reports whether the kv.update holding s runs on ctx's call chain.
func (s *store) heldBy(ctx runtime.BuiltinCtx) bool {
	if ctx.Depth == nil {
		return false
	}
	s.ownMu.Lock()
	defer s.ownMu.Unlock()
	return s.owner != nil && s.owner == ctx.Depth
}

func (s *store) setOwner(o any) {
	s.ownMu.Lock()
	s.owner = o
	s.ownMu.Unlock()
}

// updateFn implements `kv.update(store, keys, fn) -> map of string to string`:
// the values of the named keys after the update, the absent ones left out.
func (r *registry) updateFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const name = "kv.update"
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("kv.update expects 3 arguments (store, keys, fn), got %d", len(args))
	}
	s, err := r.resolve(name, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	keys, err := updateKeys(args[1])
	if err != nil {
		return runtime.Null(), err
	}
	if args[2].Kind != runtime.KindFunc || args[2].IsNullFunc() {
		return runtime.Null(), fmt.Errorf("kv.update: fn must be a func, got %s", args[2].Kind)
	}
	// One update per call chain at a time: a nested update could take two
	// stores' locks in the opposite order of another task's and deadlock.
	if ctx.Depth != nil {
		r.mu.Lock()
		nested := r.updating[ctx.Depth]
		if !nested {
			if r.updating == nil {
				r.updating = map[any]bool{}
			}
			r.updating[ctx.Depth] = true
		}
		r.mu.Unlock()
		if nested {
			return runtime.Null(), fmt.Errorf("kv.update: called from inside another kv.update's function; one update at a time")
		}
		defer func() {
			r.mu.Lock()
			delete(r.updating, ctx.Depth)
			r.mu.Unlock()
		}()
	}
	if err := s.lockFrom(ctx, name); err != nil {
		return runtime.Null(), err
	}
	defer s.mu.Unlock()
	s.setOwner(ctx.Depth)
	defer s.setOwner(nil)

	now := time.Now()
	cur, err := presentValues(s, keys, now)
	if err != nil {
		return runtime.Null(), err
	}
	res, err := ctx.Invoke(args[2], cur)
	if err != nil {
		return runtime.Null(), err // fn threw: nothing written, its error passes on
	}
	set, del, ttl, err := parseUpdate(res, keys)
	if err != nil {
		return runtime.Null(), err
	}
	if err := s.applyLocked(set, del, expiryFor(ttl, now), now); err != nil {
		return runtime.Null(), fmt.Errorf("kv.update: %w", err)
	}
	return presentValues(s, keys, now)
}

// updateKeys reads the keys argument: a non-empty list of distinct strings.
func updateKeys(v runtime.Value) ([]string, error) {
	if v.Kind != runtime.KindList {
		return nil, fmt.Errorf("kv.update: keys must be a list of string, got %s", v.Kind)
	}
	elems := v.List()
	if len(elems) == 0 {
		return nil, fmt.Errorf("kv.update: keys is empty; name the keys the update reads and writes")
	}
	seen := make(map[string]bool, len(elems))
	keys := make([]string, 0, len(elems))
	for _, e := range elems {
		if e.Kind != runtime.KindString {
			return nil, fmt.Errorf("kv.update: keys must be a list of string, got an element of %s", e.Kind)
		}
		k := e.Str()
		if seen[k] {
			return nil, fmt.Errorf("kv.update: key %q is named twice", k)
		}
		seen[k] = true
		keys = append(keys, k)
	}
	return keys, nil
}

// presentValues is the map of the named keys that are present and unexpired,
// in the keys' order. A key holding a setValue value is an error, as for get.
// The caller holds s.mu.
func presentValues(s *store, keys []string, now time.Time) (runtime.Value, error) {
	entries := make([]runtime.MapEntry, 0, len(keys))
	for _, k := range keys {
		e, ok := live(s, k, now)
		if !ok {
			continue
		}
		if e.obj != nil {
			return runtime.Null(), fmt.Errorf("kv.update: %q holds a %s value, not a string; read it with kv.getValue", k, objectType(*e.obj))
		}
		entries = append(entries, runtime.MapEntry{Key: runtime.StringVal(k), Value: runtime.StringVal(e.value)})
	}
	return runtime.MapVal(types.PrimitiveType(types.TypeString), types.PrimitiveType(types.TypeString), entries), nil
}

// parseUpdate reads fn's kv.Update: every key it sets or deletes must be one
// the update named, and none both.
func parseUpdate(v runtime.Value, keys []string) (map[string]string, []string, int64, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Update" {
		return nil, nil, 0, fmt.Errorf("kv.update: fn must return a kv.Update, got %s", v.Kind)
	}
	named := make(map[string]bool, len(keys))
	for _, k := range keys {
		named[k] = true
	}
	set := map[string]string{}
	var del []string
	var ttl int64
	for _, f := range v.Fields() {
		switch f.Name {
		case "set":
			for _, me := range f.Value.Map() {
				set[me.Key.Str()] = me.Value.Str()
			}
		case "delete":
			for _, e := range f.Value.List() {
				del = append(del, e.Str())
			}
		case "ttl":
			ttl = f.Value.Int()
		}
	}
	if ttl < 0 {
		return nil, nil, 0, fmt.Errorf("kv.update: ttl must be >= 0 (0 = no expiry), got %d", ttl)
	}
	for k := range set {
		if !named[k] {
			return nil, nil, 0, fmt.Errorf("kv.update: sets %q, which is not one of the keys it names", k)
		}
	}
	for _, k := range del {
		if !named[k] {
			return nil, nil, 0, fmt.Errorf("kv.update: deletes %q, which is not one of the keys it names", k)
		}
		if _, ok := set[k]; ok {
			return nil, nil, 0, fmt.Errorf("kv.update: %q is both set and deleted", k)
		}
	}
	return set, del, ttl, nil
}

// applyLocked writes set (with expiry exp) and removes del, then persists
// the store once; when the write fails every touched entry is restored, so
// memory never holds a change the file lacks (as putLocked). The caller holds
// s.mu.
func (s *store) applyLocked(set map[string]string, del []string, exp, now time.Time) error {
	if len(set) == 0 && len(del) == 0 {
		return nil
	}
	type prev struct {
		e   entry
		had bool
	}
	saved := make(map[string]prev, len(set)+len(del))
	keep := func(k string) {
		if _, ok := saved[k]; !ok {
			e, had := s.data[k]
			saved[k] = prev{e, had}
		}
	}
	for k, val := range set {
		keep(k)
		s.data[k] = entry{value: val, expires: exp}
	}
	for _, k := range del {
		keep(k)
		delete(s.data, k)
	}
	s.maybeSweepLocked(now)
	if err := s.flushLocked(); err != nil {
		for k, p := range saved {
			if p.had {
				s.data[k] = p.e
			} else {
				delete(s.data, k)
			}
		}
		return err
	}
	return nil
}
