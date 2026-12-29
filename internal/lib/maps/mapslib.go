// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package mapslib implements Jennifer's `maps` library: the
// non-mutating manipulation helpers for `map of K to V` values.
// Every function returns a *new* map or list; the input is never
// modified. Callers commit results with `$m = maps.delete($m, k);`.
//
// All names are namespaced under the `maps.` prefix per the hybrid
// model. `maps.delete` would collide with future `set.delete`,
// `dict.delete`, etc., and namespacing keeps the call-site clear.
//
// The Go package is named mapslib to avoid colliding with Go 1.21's
// standard `maps` package.
package mapslib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// LibraryName is the Jennifer name programs `use` to enable these
// functions, and doubles as the namespace prefix.
const LibraryName = "maps"

// Install registers every maps builtin with the interpreter.
func Install(in runtime.Registry) {
	in.RegisterNamespacedOwned(LibraryName, "keys", keysFn)
	in.RegisterNamespacedOwned(LibraryName, "values", valuesFn)
	in.RegisterNamespaced(LibraryName, "has", hasFn)
	in.RegisterNamespacedOwned(LibraryName, "get", getFn)
	in.RegisterNamespacedInPlace(LibraryName, "delete", 0, deleteFn)
	in.RegisterNamespacedOwned(LibraryName, "without", withoutFn)
	in.RegisterNamespacedOwned(LibraryName, "merge", mergeFn)
	in.RegisterNamespacedOwned(LibraryName, "intersect", intersectFn)
}

// hasFn reports whether the map contains the given key. The companion
// to the decision that reads of missing keys are runtime errors:
// callers who need a non-erroring "does it exist?" check use
// `maps.has($m, key)`. This lived in core as bare `has(...)`;
// it moved here because map-only membership is domain-specific and
// didn't fit core's "universally needed structural primitives"
// charter.
func hasFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("maps.has expects 2 arguments (map, key), got %d", len(args))
	}
	if err := requireMap("has", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireKey("has", args[0], args[1]); err != nil {
		return runtime.Null(), err
	}
	// Index-aware: O(1) when the map's hash index is usable, O(n) fallback
	// otherwise (so a has() in a loop is O(n), not O(n^2)).
	return runtime.BoolVal(args[0].LookupKey(args[1]) >= 0), nil
}

// getFn: maps.get(m, key, fallback) -> the value under key, else fallback.
// The fallback is required and must fit the map's recorded value type (a
// generic map records none, so takes any fallback); it is checked whether or
// not the key is present. `$m[$k]` on a missing key still throws. The result
// is a copy, so a list or map value can be changed without reaching the map
// or the fallback argument.
func getFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("maps.get expects 3 arguments (map, key, fallback), got %d", len(args))
	}
	if err := requireMap("get", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireKey("get", args[0], args[1]); err != nil {
		return runtime.Null(), err
	}
	if vt := args[0].ValTyp(); vt != nil && !args[2].MatchesDeclared(*vt) {
		return runtime.Null(), fmt.Errorf("maps.get: fallback must be %s, the map's value type, got %s", vt, runtime.ShallowType(args[2]))
	}
	if i := args[0].LookupKey(args[1]); i >= 0 {
		return args[0].Map()[i].Value.Copy(), nil
	}
	return args[2].Copy(), nil
}

func requireMap(name string, v runtime.Value, argpos string) error {
	if v.Kind != runtime.KindMap {
		return fmt.Errorf("maps.%s: %s must be a map, got %s", name, argpos, v.Kind)
	}
	return nil
}

// requireKey refuses a key that is not of the map's recorded key type, as
// `$m[key]` does (a generic map records none, so takes any key).
func requireKey(name string, m, key runtime.Value) error {
	if kt := m.KeyTyp(); kt != nil && !key.MatchesDeclared(*kt) {
		return fmt.Errorf("maps.%s: key must be %s, the map's key type, got %s", name, kt, runtime.ShallowType(key))
	}
	return nil
}

// keysFn returns the map's keys as a list, in insertion order.
func keysFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("maps.keys expects 1 argument, got %d", len(args))
	}
	if err := requireMap("keys", args[0], "argument"); err != nil {
		return runtime.Null(), err
	}
	out := make([]runtime.Value, len(args[0].Map()))
	for i, e := range args[0].Map() {
		out[i] = e.Key.Copy()
	}
	return runtime.GenericListVal(out), nil
}

// valuesFn returns the map's values as a list, in insertion order.
func valuesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("maps.values expects 1 argument, got %d", len(args))
	}
	if err := requireMap("values", args[0], "argument"); err != nil {
		return runtime.Null(), err
	}
	out := make([]runtime.Value, len(args[0].Map()))
	for i, e := range args[0].Map() {
		out[i] = e.Value.Copy()
	}
	return runtime.GenericListVal(out), nil
}

// deleteFn returns a new map without the entry for `key`. Missing key
// is a positioned runtime error - "strict at boundaries" matches the
// read-side behaviour where `$m[missing]` also errors. Callers who
// want best-effort delete should guard with `has($m, key)` first.
func deleteFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("maps.delete expects 2 arguments (map, key), got %d", len(args))
	}
	if err := requireMap("delete", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireKey("delete", args[0], args[1]); err != nil {
		return runtime.Null(), err
	}
	// Index-aware lookup, then one pass that deep-copies every other entry
	// into a fresh backing. Positions shift after the removal, so the source's
	// index does not carry over; the result starts without one (built on next
	// indexed use, or the linear fallback). Copy() would deep-copy all entries
	// and build an index only to discard both.
	if i := args[0].LookupKey(args[1]); i >= 0 {
		if ctx.Moved(0) {
			// `$m = maps.delete($m, k)`: close the gap in the map's own
			// entries instead of copying the others (M30.29).
			out := args[0]
			m := out.Map()
			copy(m[i:], m[i+1:])
			m[len(m)-1] = runtime.MapEntry{}
			out.SetMap(m[:len(m)-1])
			out.DropMapIndex()
			return out, nil
		}
		src := args[0].Map()
		out := args[0]
		out.SetMap(make([]runtime.MapEntry, 0, len(src)-1))
		for j, e := range src {
			if j != i {
				out.SetMap(append(out.Map(), runtime.MapEntry{Key: e.Key.Copy(), Value: e.Value.Copy()}))
			}
		}
		out.DropMapIndex()
		return out, nil
	}
	return runtime.Null(), fmt.Errorf("maps.delete: map has no entry for key %s", args[1].Display())
}

// withoutFn returns a new map without the entries for every key in the list
// `keys`, built with one copy (O(n + k) with the map's index). Strict like
// delete: a key the map lacks is an error naming it. A key listed twice is
// removed once.
func withoutFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("maps.without expects 2 arguments (map, keys), got %d", len(args))
	}
	if err := requireMap("without", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindList {
		return runtime.Null(), fmt.Errorf("maps.without: second argument must be a list, got %s", args[1].Kind)
	}
	src := args[0].Map()
	drop := make([]bool, len(src))
	n := 0
	for _, k := range args[1].List() {
		if err := requireKey("without", args[0], k); err != nil {
			return runtime.Null(), err
		}
		i := args[0].LookupKey(k)
		if i < 0 {
			return runtime.Null(), fmt.Errorf("maps.without: map has no entry for key %s", k.Display())
		}
		if !drop[i] {
			drop[i] = true
			n++
		}
	}
	out := args[0]
	out.SetMap(make([]runtime.MapEntry, 0, len(src)-n))
	for j, e := range src {
		if !drop[j] {
			out.SetMap(append(out.Map(), runtime.MapEntry{Key: e.Key.Copy(), Value: e.Value.Copy()}))
		}
	}
	out.DropMapIndex()
	return out, nil
}

// mergeFn returns a new map with `b`'s entries layered on top of
// `a`'s. Existing `a` keys are overwritten by `b`; new `b` keys are
// appended in `b`'s insertion order. The result keeps the types `a` records,
// so `b`'s keys and values must match them.
func mergeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("maps.merge expects 2 arguments, got %d", len(args))
	}
	if err := requireMap("merge", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireMap("merge", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	if err := checkMergeTypes(args[0], args[1]); err != nil {
		return runtime.Null(), err
	}
	out := args[0].Copy()
	// Index-aware upsert keeps merge O(A+B) instead of O(A*B) (a linear scan
	// of `out` per entry of `b`).
	for _, be := range args[1].Map() {
		out.UpsertKey(be.Key.Copy(), be.Value.Copy())
	}
	return out, nil
}

// checkMergeTypes requires b's keys and values to match the key and value
// types a records, as `$a[k] = v` does. Equal recorded types need no walk.
func checkMergeTypes(a, b runtime.Value) error {
	kt, vt := a.KeyTyp(), a.ValTyp()
	checkKeys := kt != nil && (b.KeyTyp() == nil || !kt.Equal(*b.KeyTyp()))
	checkVals := vt != nil && (b.ValTyp() == nil || !vt.Equal(*b.ValTyp()))
	if !checkKeys && !checkVals {
		return nil
	}
	for _, e := range b.Map() {
		if checkKeys && !e.Key.MatchesDeclared(*kt) {
			return fmt.Errorf("maps.merge: map key must be %s, got %s", kt, runtime.TypeLabel(e.Key))
		}
		if checkVals && !e.Value.MatchesDeclared(*vt) {
			return fmt.Errorf("maps.merge: cannot assign %s to map value of declared type %s", runtime.TypeLabel(e.Value), vt)
		}
	}
	return nil
}

// intersectFn: maps.intersect(a, b) -> a new map of a's entries whose key is
// also in b, with a's values in a's order (b's values are not read). With
// `map of K to bool` as a set it is the set intersection. The key lookup in
// b is index-aware, so the call is O(A) for hashable keys.
func intersectFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("maps.intersect expects 2 arguments, got %d", len(args))
	}
	if err := requireMap("intersect", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireMap("intersect", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	if a, b := args[0].KeyTyp(), args[1].KeyTyp(); a != nil && b != nil && !a.Equal(*b) {
		return runtime.Null(), fmt.Errorf("maps.intersect: the maps must have the same key type, got %s and %s", a, b)
	}
	src := args[0].Map()
	entries := make([]runtime.MapEntry, 0, min(len(src), len(args[1].Map())))
	for _, e := range src {
		if args[1].LookupKey(e.Key) >= 0 {
			entries = append(entries, runtime.MapEntry{Key: e.Key.Copy(), Value: e.Value.Copy()})
		}
	}
	out := args[0]
	out.SetMap(entries)
	out.DropMapIndex()
	return out, nil
}
