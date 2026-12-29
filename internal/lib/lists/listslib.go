// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package listslib implements Jennifer's `lists` library: the
// non-mutating manipulation helpers for `list of T` values. Every
// function returns a *new* list (or a primitive value); the input is
// never modified. Callers commit results with `$xs = lists.push($xs,
// x);` - matching Jennifer's value-semantics rule and the explicit
// "one way per thing" stance.
//
// All names are namespaced under the `lists.` prefix per the hybrid
// model. Verbs like `contains` / `concat` collide with `strings.contains`
// / `strings.concat` etc., and namespacing keeps the call-site
// unambiguous.
package listslib

import (
	"fmt"
	"math"
	"sort"

	mathlib "jennifer-lang.dev/jennifer/internal/lib/math"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the Jennifer name programs `use` to enable these
// functions, and doubles as the namespace prefix.
const LibraryName = "lists"

// Install registers every lists builtin with the interpreter.
func Install(in runtime.Registry) {
	in.RegisterNamespacedInPlace(LibraryName, "push", 0, pushFn)
	in.RegisterNamespacedOwned(LibraryName, "first", firstFn)
	in.RegisterNamespacedOwned(LibraryName, "last", lastFn)
	in.RegisterNamespacedOwned(LibraryName, "reverse", reverseFn)
	in.RegisterNamespacedOwned(LibraryName, "sort", sortFn)
	in.RegisterNamespaced(LibraryName, "contains", containsFn)
	in.RegisterNamespaced(LibraryName, "indexOf", indexOfFn)
	in.RegisterNamespaced(LibraryName, "mismatch", mismatchFn)
	in.RegisterNamespacedOwned(LibraryName, "concat", concatFn)
	in.RegisterNamespacedOwned(LibraryName, "replicate", replicateFn)
	in.RegisterNamespacedOwned(LibraryName, "shuffle", shuffleFn)
	in.RegisterNamespacedOwned(LibraryName, "unique", uniqueFn)
	in.RegisterNamespacedOwned(LibraryName, "runs", runsFn)
	in.RegisterNamespacedOwned(LibraryName, "range", rangeFn)
	// Higher-order functions - each takes a first-class `func` value and calls
	// it back through ctx.Invoke.
	in.RegisterNamespacedOwned(LibraryName, "map", mapFn)
	in.RegisterNamespacedOwned(LibraryName, "filter", filterFn)
	in.RegisterNamespacedOwned(LibraryName, "reduce", reduceFn)
	in.RegisterNamespacedOwned(LibraryName, "find", findFn)
	in.RegisterNamespaced(LibraryName, "any", anyFn)
	in.RegisterNamespaced(LibraryName, "all", allFn)
	in.RegisterNamespacedOwned(LibraryName, "sortBy", sortByFn)
	in.RegisterNamespacedOwned(LibraryName, "sortWith", sortWithFn)
}

// requireFunc checks that v is a callable `func` value.
func requireFunc(name string, v runtime.Value, argpos string) error {
	if v.Kind != runtime.KindFunc {
		return fmt.Errorf("lists.%s: %s must be a func, got %s", name, argpos, v.Kind)
	}
	return nil
}

// requireBool checks that a callback returned a bool (for filter / any / all).
func requireBool(name string, v runtime.Value) (bool, error) {
	if v.Kind != runtime.KindBool {
		return false, fmt.Errorf("lists.%s: the callback must return bool, got %s", name, v.Kind)
	}
	return v.Bool(), nil
}

// genericList builds a list value with no recorded element type, so it is
// validated element-by-element at the binding site (like a fresh list literal or
// a json.decode result). Used for `map`, whose result element type is whatever
// the callback returns.
func genericList(elems []runtime.Value) runtime.Value {
	return runtime.GenericListVal(elems)
}

// mapFn: lists.map(xs, fn) -> a new list of fn(x) for each x. The result is a
// generic list (element type checked at the binding site).
func mapFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.map expects 2 arguments (list, func), got %d", len(args))
	}
	if err := requireList("map", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireFunc("map", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	src := ctx.CallbackList(args[0])
	out := make([]runtime.Value, len(src))
	for idx, x := range src {
		r, err := ctx.Invoke(args[1], x.Copy())
		if err != nil {
			return runtime.Null(), err
		}
		out[idx] = r.Copy()
	}
	return genericList(out), nil
}

// filterFn: lists.filter(xs, fn) -> the elements where fn(x) is true. The result
// keeps the input's element type (it is a subset of the same elements).
func filterFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.filter expects 2 arguments (list, func), got %d", len(args))
	}
	if err := requireList("filter", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireFunc("filter", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	src := ctx.CallbackList(args[0])
	out := args[0]
	out.SetList(make([]runtime.Value, 0, len(src)))
	for _, x := range src {
		r, err := ctx.Invoke(args[1], x.Copy())
		if err != nil {
			return runtime.Null(), err
		}
		keep, err := requireBool("filter", r)
		if err != nil {
			return runtime.Null(), err
		}
		if keep {
			out.SetList(append(out.List(), x.Copy()))
		}
	}
	return out, nil
}

// reduceFn: lists.reduce(xs, fn, init) -> fold left, acc = fn(acc, x).
func reduceFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("lists.reduce expects 3 arguments (list, func, init), got %d", len(args))
	}
	if err := requireList("reduce", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireFunc("reduce", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	// acc is reduce's own copy of init, so the callback never aliases the
	// caller's value. It is moved into the callback's parameter, and a result
	// the callback owns (ReturnsOwned) is kept as it is: a reduce that grows
	// a list costs O(n), not a copy of the accumulator per element.
	acc := args[2].Copy()
	owned := runtime.FuncReturnsOwned(args[1])
	for _, x := range ctx.CallbackList(args[0]) {
		r, err := ctx.InvokeMove(args[1], 1, acc, x.Copy())
		if err != nil {
			return runtime.Null(), err
		}
		if owned {
			acc = r
		} else {
			acc = r.Copy()
		}
	}
	return acc, nil
}

// findFn: lists.find(xs, fn) -> the first element where fn(x) is true; throws a
// catchable error if none matches (guard with lists.any, or catch it).
func findFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.find expects 2 arguments (list, func), got %d", len(args))
	}
	if err := requireList("find", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireFunc("find", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	for _, x := range ctx.CallbackList(args[0]) {
		r, err := ctx.Invoke(args[1], x.Copy())
		if err != nil {
			return runtime.Null(), err
		}
		match, err := requireBool("find", r)
		if err != nil {
			return runtime.Null(), err
		}
		if match {
			return x.Copy(), nil
		}
	}
	return runtime.Null(), fmt.Errorf("lists.find: no element matched (use lists.any to test first, or catch this)")
}

// anyFn: lists.any(xs, fn) -> true if any element satisfies fn (short-circuits).
func anyFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.any expects 2 arguments (list, func), got %d", len(args))
	}
	if err := requireList("any", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireFunc("any", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	for _, x := range ctx.CallbackList(args[0]) {
		r, err := ctx.Invoke(args[1], x.Copy())
		if err != nil {
			return runtime.Null(), err
		}
		ok, err := requireBool("any", r)
		if err != nil {
			return runtime.Null(), err
		}
		if ok {
			return runtime.BoolVal(true), nil
		}
	}
	return runtime.BoolVal(false), nil
}

// allFn: lists.all(xs, fn) -> true if every element satisfies fn (short-circuits
// on the first false; true for an empty list).
func allFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.all expects 2 arguments (list, func), got %d", len(args))
	}
	if err := requireList("all", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireFunc("all", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	for _, x := range ctx.CallbackList(args[0]) {
		r, err := ctx.Invoke(args[1], x.Copy())
		if err != nil {
			return runtime.Null(), err
		}
		ok, err := requireBool("all", r)
		if err != nil {
			return runtime.Null(), err
		}
		if !ok {
			return runtime.BoolVal(false), nil
		}
	}
	return runtime.BoolVal(true), nil
}

// sortByFn: lists.sortBy(xs, keyFn) -> a new list sorted ascending by the key
// keyFn(x) returns (a comparable scalar: int / float / string / bool). The key
// is extracted once per element (decorate-sort-undecorate), so keyFn runs O(n)
// times, not O(n log n), and a keyFn error propagates cleanly.
func sortByFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.sortBy expects 2 arguments (list, func), got %d", len(args))
	}
	if err := requireList("sortBy", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireFunc("sortBy", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	src := ctx.CallbackList(args[0])
	// An empty or single-element list is already sorted - return it without
	// invoking the key function or validateSortable (which dereferences keys[0]).
	// A copy, not args[0] itself: the result is owned (RegisterNamespacedOwned).
	if len(src) < 2 {
		return args[0].Copy(), nil
	}
	// Decorate: extract the sort key for each element once.
	keys := make([]runtime.Value, len(src))
	idxs := make([]int, len(src))
	for i, x := range src {
		k, err := ctx.Invoke(args[1], x.Copy())
		if err != nil {
			return runtime.Null(), err
		}
		keys[i] = k
		idxs[i] = i
	}
	if err := validateSortable(keys); err != nil {
		return runtime.Null(), fmt.Errorf("lists.sortBy: %v (the sort key)", err)
	}
	// Sort indices by their key, stably, then materialize the reordered list.
	sort.SliceStable(idxs, func(a, b int) bool {
		return less(&keys[idxs[a]], &keys[idxs[b]])
	})
	out := args[0]
	out.SetList(make([]runtime.Value, len(src)))
	for pos, srcIdx := range idxs {
		out.List()[pos] = src[srcIdx].Copy()
	}
	return out, nil
}

// sortWithFn: lists.sortWith(xs, cmp) -> a new list sorted by the comparator
// cmp(a, b), which returns an int: negative when a goes first, positive when b
// does, 0 when they are equal. The sort is stable. cmp runs O(n log n) times,
// so sortBy (one key per element) is the faster choice for a single key.
//
// The sort permutes an index slice and builds the result from it at the end,
// so a comparator that is not a consistent order only yields some permutation
// of the input: sort.SliceStable never indexes out of range or drops an
// element, whatever less returns. The first error (a throw inside cmp, a
// non-int result) stops the comparisons: every later less call returns false
// at once, and the error is returned instead of the list.
func sortWithFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.sortWith expects 2 arguments (list, func), got %d", len(args))
	}
	if err := requireList("sortWith", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireFunc("sortWith", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	src := ctx.CallbackList(args[0])
	if len(src) < 2 {
		return args[0].Copy(), nil // owned result: never args[0] itself
	}
	idxs := make([]int, len(src))
	for i := range idxs {
		idxs[i] = i
	}
	var cmpErr error
	sort.SliceStable(idxs, func(a, b int) bool {
		if cmpErr != nil {
			return false
		}
		r, err := ctx.Invoke(args[1], src[idxs[a]].Copy(), src[idxs[b]].Copy())
		if err != nil {
			cmpErr = err
			return false
		}
		if r.Kind != runtime.KindInt {
			cmpErr = fmt.Errorf("lists.sortWith: the comparator must return int, got %s", r.Kind)
			return false
		}
		return r.Int() < 0
	})
	if cmpErr != nil {
		return runtime.Null(), cmpErr
	}
	out := args[0]
	out.SetList(make([]runtime.Value, len(src)))
	for pos, srcIdx := range idxs {
		out.List()[pos] = src[srcIdx].Copy()
	}
	return out, nil
}

func requireList(name string, v runtime.Value, argpos string) error {
	if v.Kind != runtime.KindList {
		return fmt.Errorf("lists.%s: %s must be a list, got %s", name, argpos, v.Kind)
	}
	return nil
}

func requireInt(name string, v runtime.Value, argpos string) (int, error) {
	if v.Kind != runtime.KindInt {
		return 0, fmt.Errorf("lists.%s: %s must be int, got %s", name, argpos, v.Kind)
	}
	// Range-check before narrowing to int: on a 32-bit build (TinyGo) a value
	// beyond the platform int range would silently truncate to a bogus index.
	if v.Int() > int64(math.MaxInt) || v.Int() < int64(math.MinInt) {
		return 0, fmt.Errorf("lists.%s: %s value %d is out of range", name, argpos, v.Int())
	}
	return int(v.Int()), nil
}

// checkElems requires each element of add to match the element type xs
// records, as `$xs[] = v` does: the result keeps that type, and a binding
// trusts a recorded type.
func checkElems(name string, xs runtime.Value, add []runtime.Value) error {
	et := xs.ElemTyp()
	if et == nil {
		return nil
	}
	for i := range add {
		if !add[i].MatchesDeclared(*et) {
			return fmt.Errorf("lists.%s: cannot append %s to list of declared element type %s", name, runtime.TypeLabel(add[i]), et)
		}
	}
	return nil
}

// sameElemType reports whether two lists record the same element type.
func sameElemType(a, b runtime.Value) bool {
	x, y := a.ElemTyp(), b.ElemTyp()
	return x == y || (x != nil && y != nil && x.Equal(*y))
}

// pushFn returns a new list with `item` appended.
func pushFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.push expects 2 arguments (list, item), got %d", len(args))
	}
	if err := requireList("push", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if len(args[0].List()) >= maxListElements {
		return runtime.Null(), limits.Capf("lists.push: result exceeds the limit of %d elements", maxListElements)
	}
	if err := checkElems("push", args[0], args[1:]); err != nil {
		return runtime.Null(), err
	}
	out := args[0]
	if !ctx.Moved(0) {
		out = out.Copy()
	} // else `$xs = lists.push($xs, x)`: append in place like `$xs[] = x` (M30.29)
	out.SetList(append(out.List(), args[1].Copy()))
	return out, nil
}

// firstFn returns the element at index 0. Empty input errors.
func firstFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("lists.first expects 1 argument, got %d", len(args))
	}
	if err := requireList("first", args[0], "argument"); err != nil {
		return runtime.Null(), err
	}
	if len(args[0].List()) == 0 {
		return runtime.Null(), fmt.Errorf("lists.first: list is empty")
	}
	return args[0].List()[0].Copy(), nil
}

// lastFn returns the element at index len-1. Empty input errors.
func lastFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("lists.last expects 1 argument, got %d", len(args))
	}
	if err := requireList("last", args[0], "argument"); err != nil {
		return runtime.Null(), err
	}
	if len(args[0].List()) == 0 {
		return runtime.Null(), fmt.Errorf("lists.last: list is empty")
	}
	return args[0].List()[len(args[0].List())-1].Copy(), nil
}

// reverseFn returns a new list with elements in reverse order.
func reverseFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("lists.reverse expects 1 argument, got %d", len(args))
	}
	if err := requireList("reverse", args[0], "argument"); err != nil {
		return runtime.Null(), err
	}
	src := args[0].List()
	// Shallow struct copy: List is fully rebuilt (with per-element copies)
	// just below, so deep-copying args[0] first is wasted work. ElemTyp is a
	// shared immutable type pointer - exactly what Copy() would leave.
	out := args[0]
	out.SetList(make([]runtime.Value, len(src)))
	for i, v := range src {
		out.List()[len(src)-1-i] = v.Copy()
	}
	return out, nil
}

// sortFn returns a new list sorted in ascending order. The element
// kind decides comparison: int and float compare numerically (with
// mixed int/float allowed and promoted), string compares
// lexicographically, bool sorts false < true. Other element kinds,
// or a list mixing incompatible kinds, error.
func sortFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("lists.sort expects 1 argument, got %d", len(args))
	}
	if err := requireList("sort", args[0], "argument"); err != nil {
		return runtime.Null(), err
	}
	out := args[0].Copy()
	if len(out.List()) < 2 {
		return out, nil
	}
	if err := validateSortable(out.List()); err != nil {
		return runtime.Null(), fmt.Errorf("lists.sort: %v", err)
	}
	sort.SliceStable(out.List(), func(i, j int) bool {
		return less(&out.List()[i], &out.List()[j])
	})
	return out, nil
}

// validateSortable enforces that every element has a comparable kind
// and that mixed-kind lists are either all-numeric or all-same-kind.
// Catches the error up front rather than per-comparison.
func validateSortable(xs []runtime.Value) error {
	allNumeric := true
	firstKind := xs[0].Kind
	for _, v := range xs {
		switch v.Kind {
		case runtime.KindInt, runtime.KindFloat:
			// numeric
		case runtime.KindString, runtime.KindBool:
			allNumeric = false
		default:
			return fmt.Errorf("cannot sort element of kind %s", v.Kind)
		}
		if v.Kind != firstKind {
			if !(allNumeric && (v.Kind == runtime.KindInt || v.Kind == runtime.KindFloat)) {
				return fmt.Errorf("cannot sort mixed-kind list (saw %s and %s)", firstKind, v.Kind)
			}
		}
	}
	return nil
}

// less orders two elements of a validated sortable list. It takes pointers and
// settles the common same-kind cases inline: a sort makes O(n log n) calls,
// and copying two Values into a non-inlined comparison on each one cost a
// 10k-element sort about a sixth of its time.
func less(a, b *runtime.Value) bool {
	switch {
	case a.Kind == runtime.KindInt && b.Kind == runtime.KindInt:
		return a.Int() < b.Int()
	case a.Kind == runtime.KindFloat && b.Kind == runtime.KindFloat:
		return a.Float() < b.Float()
	case a.Kind == runtime.KindString:
		return a.Str() < b.Str()
	case a.Kind == runtime.KindBool:
		return !a.Bool() && b.Bool()
	}
	// A mixed int / float pair compares exactly (not through a lossy float64),
	// so large ints - IDs, hashes, nanosecond timestamps above 2^53 - sort
	// correctly next to floats.
	return runtime.CompareNumeric(*a, *b) < 0
}

// containsFn reports whether `item` appears in `xs` under structural
// equality. Argument order is (haystack, needle), matching
// `strings.contains` - PHP's `in_array(needle, haystack)` order is
// deliberately not adopted.
func containsFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.contains expects 2 arguments (list, item), got %d", len(args))
	}
	if err := requireList("contains", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	for _, v := range args[0].List() {
		if v.Equal(args[1]) {
			return runtime.BoolVal(true), nil
		}
	}
	return runtime.BoolVal(false), nil
}

// indexOfFn returns the index of the first element equal to `item` (by the same
// deep structural equality as `contains` / `==`), or -1 if absent - the
// position-returning sibling of contains, mirroring strings.indexOf.
func indexOfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.indexOf expects 2 arguments (list, item), got %d", len(args))
	}
	if err := requireList("indexOf", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	for i, v := range args[0].List() {
		if v.Equal(args[1]) {
			return runtime.IntVal(int64(i)), nil
		}
	}
	return runtime.IntVal(-1), nil
}

// mismatchFn returns the first index at or after `from` (default 0) where the
// two lists differ - their elements there are not == (the same deep equality as
// contains / indexOf), or only one list has an element there - or -1 when they
// agree from `from` to the end. It is the whole-list comparison done in one Go
// loop, so a caller looking for what changed between two large lists (a frame
// buffer, a snapshot) skips the equal stretches without a per-element .j loop.
func mismatchFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 && len(args) != 3 {
		return runtime.Null(), fmt.Errorf("lists.mismatch expects 2 or 3 arguments (a, b [, from]), got %d", len(args))
	}
	if err := requireList("mismatch", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireList("mismatch", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	a, b := args[0].List(), args[1].List()
	longest := max(len(a), len(b))
	from := 0
	if len(args) == 3 {
		n, err := requireInt("mismatch", args[2], "from")
		if err != nil {
			return runtime.Null(), err
		}
		if n < 0 || n > longest {
			return runtime.Null(), fmt.Errorf("lists.mismatch: from %d out of range [0, %d]", n, longest)
		}
		from = n
	}
	shortest := min(len(a), len(b))
	for i := from; i < shortest; i++ {
		if !a[i].Equal(b[i]) {
			return runtime.IntVal(int64(i)), nil
		}
	}
	if len(a) != len(b) && from < longest {
		return runtime.IntVal(int64(max(from, shortest))), nil
	}
	return runtime.IntVal(-1), nil
}

// maxListElements caps the results of concat and push, like lists.range, so
// repeated doubling ends in a catchable error instead of an out-of-memory
// crash. A variable so tests can lower it.
var maxListElements = limits.MaxRangeElements

// concatFn returns a new list with `a`'s elements followed by `b`'s.
// The resulting element type comes from `a`, so `b`'s elements must match it.
func concatFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.concat expects 2 arguments, got %d", len(args))
	}
	if err := requireList("concat", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if err := requireList("concat", args[1], "second argument"); err != nil {
		return runtime.Null(), err
	}
	if n := len(args[0].List()) + len(args[1].List()); n > maxListElements {
		return runtime.Null(), limits.Capf("lists.concat: %d elements exceed the limit of %d", n, maxListElements)
	}
	if !sameElemType(args[0], args[1]) {
		if err := checkElems("concat", args[0], args[1].List()); err != nil {
			return runtime.Null(), err
		}
	}
	out := args[0] // shallow; List rebuilt below (skip the wasted deep copy)
	out.SetList(make([]runtime.Value, 0, len(args[0].List())+len(args[1].List())))
	for _, v := range args[0].List() {
		out.SetList(append(out.List(), v.Copy()))
	}
	for _, v := range args[1].List() {
		out.SetList(append(out.List(), v.Copy()))
	}
	return out, nil
}

// replicateFn: lists.replicate(xs, n) -> n copies of xs concatenated, as
// strings.replicate does for strings. n must be non-negative; a result over the
// concat cap is kind "limit", checked before anything is allocated. Every
// element is a deep copy, so lists.replicate([[0, 0]], 3) is three independent
// rows.
func replicateFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("lists.replicate expects 2 arguments (list, n), got %d", len(args))
	}
	if err := requireList("replicate", args[0], "first argument"); err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("lists.replicate: count must be int, got %s", args[1].Kind)
	}
	n := args[1].Int()
	if n < 0 {
		return runtime.Null(), fmt.Errorf("lists.replicate: negative count %d", n)
	}
	src := args[0].List()
	// Overflow-safe: compare n against the cap divided by the length instead
	// of multiplying, so a huge n cannot wrap (or truncate on 32-bit TinyGo).
	if len(src) > 0 && n > int64(maxListElements/len(src)) {
		return runtime.Null(), limits.Capf("lists.replicate: %d copies of %d elements exceed the limit of %d", n, len(src), maxListElements)
	}
	out := args[0] // shallow; List rebuilt below (skip the wasted deep copy)
	out.SetList(make([]runtime.Value, 0, len(src)*int(n)))
	for k := int64(0); k < n && len(src) > 0; k++ {
		for _, v := range src {
			out.SetList(append(out.List(), v.Copy()))
		}
	}
	return out, nil
}

// shuffleFn returns a uniformly-random permutation of the input via
// Durstenfeld's variant of the Fisher-Yates shuffle. Non-mutating
// (matches every other helper in this library); the random source is
// the shared one in `math`, so `math.randSeed(n)` makes shuffles
// deterministic across runs.
func shuffleFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("lists.shuffle expects 1 argument, got %d", len(args))
	}
	if err := requireList("shuffle", args[0], "argument"); err != nil {
		return runtime.Null(), err
	}
	out := args[0].Copy()
	n := len(out.List())
	// Durstenfeld in-place on the copy: walk from n-1 down to 1, swap
	// element i with a random j in [0, i].
	for i := n - 1; i > 0; i-- {
		j := int(mathlib.SharedIntN(int64(i) + 1))
		out.List()[i], out.List()[j] = out.List()[j], out.List()[i]
	}
	return out, nil
}

// rangeFn returns a half-open list of consecutive integers: end is
// exclusive. Two arities: range(start, end) defaults step to 1 or -1
// depending on direction; range(start, end, step) requires step to
// match the direction (positive step requires start <= end and vice
// versa). range(5, 5) returns [] - half-open with coincident bounds
// is empty. The half-open form matches lists.slice / strings.substring
// and composes cleanly: concat(range(a, b), range(b, c)) == range(a, c).
// See docs/technical/design-decisions.md "Half-open ranges" for the
// rationale on why we deviated from Jennifer's English-reading
// default here.
func rangeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) == 2 {
		// The two-bound form was removed in 0.28.0 (M29.35): it is `a..b`.
		return runtime.Null(), fmt.Errorf("lists.range expects 3 arguments (start, end, step), got 2; for a step of 1 write `a..b`, counting down write lists.range(a, b, -1)")
	}
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("lists.range expects 3 arguments (start, end, step), got %d", len(args))
	}
	if args[0].Kind != runtime.KindInt || args[1].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("lists.range: start and end must be int, got %s and %s", args[0].Kind, args[1].Kind)
	}
	start, end := args[0].Int(), args[1].Int()
	if args[2].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("lists.range: step must be int, got %s", args[2].Kind)
	}
	step := args[2].Int()
	if step == 0 {
		return runtime.Null(), fmt.Errorf("lists.range: step must be non-zero")
	}
	if start <= end && step < 0 {
		return runtime.Null(), fmt.Errorf("lists.range: ascending range (start=%d, end=%d) requires positive step, got %d", start, end, step)
	}
	if start > end && step > 0 {
		return runtime.Null(), fmt.Errorf("lists.range: descending range (start=%d, end=%d) requires negative step, got %d", start, end, step)
	}
	// Cap the element count up front, like the `..` operator: each element is a
	// 48-byte Value, so an input-derived count would otherwise allocate until
	// the process dies (an uncatchable OOM, not a Jennifer error). Computed
	// overflow-safe in uint64 so a huge span cannot wrap.
	var span uint64
	if step > 0 {
		if end > start {
			span = (uint64(end)-uint64(start)-1)/uint64(step) + 1
		}
	} else {
		if start > end {
			span = (uint64(start)-uint64(end)-1)/uint64(-step) + 1
		}
	}
	if span > uint64(limits.MaxRangeElements) {
		return runtime.Null(), limits.Capf("lists.range: %d elements exceeds the limit of %d; iterate lazily with `for (def i in lo..hi)` instead", span, limits.MaxRangeElements)
	}
	// Advance with overflow detection: near MaxInt64 / MinInt64, `v += step`
	// can wrap around and stay on the correct side of `end`, looping forever.
	data := make([]runtime.Value, 0, span)
	if step > 0 {
		for v := start; v < end; {
			data = append(data, runtime.IntVal(v))
			next := v + step
			if next < v { // wrapped past MaxInt64
				break
			}
			v = next
		}
	} else {
		for v := start; v > end; {
			data = append(data, runtime.IntVal(v))
			next := v + step
			if next > v { // wrapped past MinInt64
				break
			}
			v = next
		}
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeInt), data), nil
}

// uniqueFn: lists.unique(xs) -> a new list without repeated elements: the
// first occurrence of each value stays, in its place. Equality is `==`
// (an int and an equal float are one value). Scalars go through a hash set
// keyed by runtime.MapKeyEncode, which mirrors Value.Equal, so a list of
// them is O(n); a compound element (list, map, struct, ...) is compared with
// the kept ones of the same structural hash (runtime.HashInto).
func uniqueFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("lists.unique expects 1 argument, got %d", len(args))
	}
	if err := requireList("unique", args[0], "argument"); err != nil {
		return runtime.Null(), err
	}
	src := args[0].List()
	seen := runtime.NewMapIndex(len(src))
	// The elements MapKeyEncode refuses: hash -> indexes into kept.
	compounds := map[uint64][]int{}
	hasher := runtime.NewHasher()
	kept := make([]runtime.Value, 0, len(src))
	for i := range src {
		if enc, ok := runtime.MapKeyEncode(src[i]); ok {
			if _, dup := seen.Get(enc); dup {
				continue
			}
			seen.Set(enc, 0)
		} else {
			h := hasher
			runtime.HashInto(&h, src[i])
			dup := false
			for _, k := range compounds[h.Sum()] {
				if kept[k].Equal(src[i]) {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			compounds[h.Sum()] = append(compounds[h.Sum()], len(kept))
		}
		kept = append(kept, src[i].Copy())
	}
	out := args[0]
	out.SetList(kept)
	return out, nil
}

// runsFn: lists.runs(xs) -> the list cut into maximal runs of equal adjacent
// elements, in order: a list of non-empty lists whose concatenation is xs.
// Equality is `==`, as in unique (an int and an equal float join one run, a
// NaN is a run of its own). One pass, one Equal per neighbour pair. The runs
// share one backing slice of copied elements, each capped at its own length
// (a full slice expression), so an append to one run reallocates instead of
// writing into the next.
func runsFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("lists.runs expects 1 argument, got %d", len(args))
	}
	if err := requireList("runs", args[0], "argument"); err != nil {
		return runtime.Null(), err
	}
	src := args[0].List()
	elemT := args[0].ElemTyp()
	list := func(data []runtime.Value) runtime.Value {
		if elemT == nil {
			return runtime.GenericListVal(data)
		}
		return runtime.ListVal(*elemT, data)
	}
	data := make([]runtime.Value, len(src))
	for i := range src {
		data[i] = src[i].Copy()
	}
	var runs []runtime.Value
	for i := 0; i < len(src); {
		j := i + 1
		for j < len(src) && src[j-1].Equal(src[j]) {
			j++
		}
		runs = append(runs, list(data[i:j:j]))
		i = j
	}
	if runs == nil {
		runs = []runtime.Value{}
	}
	if elemT == nil {
		return runtime.GenericListVal(runs), nil
	}
	return runtime.ListVal(types.ListType(*elemT), runs), nil
}
