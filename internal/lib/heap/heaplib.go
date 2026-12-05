// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package heaplib is the `heap` library: a priority queue over any element
// type. `heap.new(keyFn)` returns a `heap.Heap`; `push` adds an element, `pop`
// removes the one with the smallest key, both O(log n).
// `heap.newWith(keyFn, heap.Options{order: "max"})` makes the largest key
// leave first. Elements with equal keys leave in the order they were pushed,
// in either order.
//
// A heap.Heap is a handle, as a channel is: every copy of the value, and every
// task it is passed to, shares one heap behind a mutex. The key function runs
// once per push, before the lock is taken, so a key function that touches the
// same heap cannot deadlock, and no callback ever runs under the lock. Pure Go
// standard library: both binaries.
package heaplib

import (
	"fmt"
	"sync"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// LibraryName is the namespace prefix (`heap.`) and the `use` name.
const LibraryName = "heap"

// typeName is the opaque handle type, `heap.Heap`.
const typeName = "Heap"

// maxElements caps one heap, as lists.push caps a list.
var maxElements = limits.MaxRangeElements

// Install registers the heap surface and the opaque heap.Heap type. The type
// has no registered zero: an uninitialised `def q as heap.Heap;` holds no heap
// and every call refuses it, since a shared zero payload would be one heap
// for every such variable.
func Install(in runtime.Registry) {
	in.RegisterNamespacedObject(LibraryName, typeName, nil)
	// order: "" or "min" (the smallest key first, as heap.new), "max".
	in.RegisterNamespacedStruct(LibraryName, "Options", []parser.StructField{
		{Name: "order", Type: parser.PrimitiveType(parser.TypeString)},
	})
	in.RegisterNamespaced(LibraryName, "new", newFn)
	in.RegisterNamespaced(LibraryName, "newWith", newWithFn)
	in.RegisterNamespaced(LibraryName, "push", pushFn)
	in.RegisterNamespacedOwned(LibraryName, "pop", popFn)
	in.RegisterNamespacedOwned(LibraryName, "peek", peekFn)
	in.RegisterNamespaced(LibraryName, "size", sizeFn)
}

// keyClass groups the key kinds that compare with each other: int and float
// compare numerically, a string with a string, a bool with a bool.
type keyClass uint8

const (
	classNone keyClass = iota
	classNumber
	classString
	classBool
)

func (c keyClass) String() string {
	switch c {
	case classNumber:
		return "number"
	case classString:
		return "string"
	case classBool:
		return "bool"
	}
	return "none"
}

func classOf(v runtime.Value) keyClass {
	switch v.Kind {
	case runtime.KindInt, runtime.KindFloat:
		return classNumber
	case runtime.KindString:
		return classString
	case runtime.KindBool:
		return classBool
	}
	return classNone
}

// entry is one element with its key and push sequence number (the tie-break).
type entry struct {
	key  runtime.Value
	seq  uint64
	elem runtime.Value
}

// heapBox is the shared payload behind every copy of a heap.Heap value.
type heapBox struct {
	keyFn runtime.Value // immutable after new
	max   bool          // the largest key leaves first; immutable after new

	mu    sync.Mutex
	class keyClass // set by the first push; every later key must match it
	seq   uint64
	items []entry
}

// EqualNative: two heap.Heap values are equal when they are the same heap.
func (h *heapBox) EqualNative(other runtime.NativeObject) bool {
	o, ok := other.(*heapBox)
	return ok && o == h
}

// DisplayNative renders the handle with its current size.
func (h *heapBox) DisplayNative() string {
	h.mu.Lock()
	n := len(h.items)
	h.mu.Unlock()
	return fmt.Sprintf("<heap.Heap size=%d>", n)
}

// before orders two entries: the smaller key first (the larger in a max
// heap), then the earlier push in either order.
func (h *heapBox) before(a, b *entry) bool {
	if c := compareKeys(a.key, b.key); c != 0 {
		if h.max {
			return c > 0
		}
		return c < 0
	}
	return a.seq < b.seq
}

// compareKeys compares two keys of one class.
func compareKeys(a, b runtime.Value) int {
	switch {
	case a.Kind == runtime.KindInt && b.Kind == runtime.KindInt:
		return cmp3(a.Int() < b.Int(), a.Int() > b.Int())
	case a.Kind == runtime.KindString:
		return cmp3(a.Str() < b.Str(), a.Str() > b.Str())
	case a.Kind == runtime.KindBool:
		return cmp3(!a.Bool() && b.Bool(), a.Bool() && !b.Bool())
	}
	// int / float in any mix: exact, as lists.sortBy compares them.
	return runtime.CompareNumeric(a, b)
}

func cmp3(lt, gt bool) int {
	switch {
	case lt:
		return -1
	case gt:
		return 1
	}
	return 0
}

func (h *heapBox) up(i int) {
	for i > 0 {
		p := (i - 1) / 2
		if !h.before(&h.items[i], &h.items[p]) {
			return
		}
		h.items[i], h.items[p] = h.items[p], h.items[i]
		i = p
	}
}

func (h *heapBox) down(i int) {
	n := len(h.items)
	for {
		least := i
		for _, c := range [2]int{2*i + 1, 2*i + 2} {
			if c < n && h.before(&h.items[c], &h.items[least]) {
				least = c
			}
		}
		if least == i {
			return
		}
		h.items[i], h.items[least] = h.items[least], h.items[i]
		i = least
	}
}

// resolve returns the heap behind a heap.Heap argument.
func resolve(fn string, v runtime.Value) (*heapBox, error) {
	nat, ok := v.AsNativeObject(LibraryName, typeName)
	if !ok {
		if v.Kind == runtime.KindObject && v.StructNS() == LibraryName && v.StructName() == typeName {
			return nil, fmt.Errorf("heap.%s: the heap.Heap was not made by heap.new", fn)
		}
		return nil, fmt.Errorf("heap.%s: argument 1 must be a heap.Heap, got %s", fn, v.Kind)
	}
	return nat.(*heapBox), nil
}

func arity(fn string, args []runtime.Value, want int) error {
	if len(args) != want {
		return fmt.Errorf("heap.%s expects %d argument(s), got %d", fn, want, len(args))
	}
	return nil
}

// newFn: heap.new(keyFn) -> heap.Heap. keyFn(x) returns the element's key: an
// int, float, string or bool; the smallest key leaves first.
func newFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity("new", args, 1); err != nil {
		return runtime.Null(), err
	}
	if args[0].Kind != runtime.KindFunc {
		return runtime.Null(), fmt.Errorf("heap.new: argument 1 must be a func, got %s", args[0].Kind)
	}
	return runtime.NativeObjectVal(LibraryName, typeName, &heapBox{keyFn: args[0]}), nil
}

// newWithFn: heap.newWith(keyFn, heap.Options) -> heap.Heap. Options.order is
// "" or "min" (as heap.new) or "max"; anything else is an error.
func newWithFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity("newWith", args, 2); err != nil {
		return runtime.Null(), err
	}
	if args[0].Kind != runtime.KindFunc {
		return runtime.Null(), fmt.Errorf("heap.newWith: argument 1 must be a func, got %s", args[0].Kind)
	}
	o := args[1]
	if o.Kind != runtime.KindStruct || o.StructNS() != LibraryName || o.StructName() != "Options" {
		return runtime.Null(), fmt.Errorf("heap.newWith: argument 2 must be a heap.Options, got %s", o.Kind)
	}
	h := &heapBox{keyFn: args[0]}
	for _, f := range o.Fields() {
		if f.Name != "order" {
			continue
		}
		switch f.Value.Str() {
		case "", "min":
		case "max":
			h.max = true
		default:
			return runtime.Null(), fmt.Errorf("heap.newWith: order %q is not \"min\" or \"max\"", f.Value.Str())
		}
	}
	return runtime.NativeObjectVal(LibraryName, typeName, h), nil
}

// pushFn: heap.push(h, x). The key is computed before the lock is taken.
func pushFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity("push", args, 2); err != nil {
		return runtime.Null(), err
	}
	h, err := resolve("push", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	elem := args[1].Copy()
	key, err := ctx.Invoke(h.keyFn, elem.Copy())
	if err != nil {
		return runtime.Null(), err
	}
	class := classOf(key)
	if class == classNone {
		return runtime.Null(), fmt.Errorf("heap.push: the key function must return int, float, string or bool, got %s", key.Kind)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.class != classNone && class != h.class {
		return runtime.Null(), fmt.Errorf("heap.push: a %s key in a heap of %s keys", class, h.class)
	}
	if len(h.items) >= maxElements {
		return runtime.Null(), limits.Capf("heap.push: the heap holds the limit of %d elements", maxElements)
	}
	h.class = class
	h.seq++
	h.items = append(h.items, entry{key: key, seq: h.seq, elem: elem})
	h.up(len(h.items) - 1)
	return runtime.Null(), nil
}

// popFn: heap.pop(h) -> the element with the smallest key, removed.
func popFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity("pop", args, 1); err != nil {
		return runtime.Null(), err
	}
	h, err := resolve("pop", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	n := len(h.items)
	if n == 0 {
		return runtime.Null(), fmt.Errorf("heap.pop: the heap is empty")
	}
	top := h.items[0].elem
	h.items[0] = h.items[n-1]
	h.items[n-1] = entry{} // drop the references the slice tail would keep
	h.items = h.items[:n-1]
	if len(h.items) > 0 {
		h.down(0)
	} else {
		h.class = classNone
	}
	// The heap held the only reference: the caller owns it.
	return top, nil
}

// peekFn: heap.peek(h) -> a copy of the element pop would return.
func peekFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity("peek", args, 1); err != nil {
		return runtime.Null(), err
	}
	h, err := resolve("peek", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.items) == 0 {
		return runtime.Null(), fmt.Errorf("heap.peek: the heap is empty")
	}
	return h.items[0].elem.Copy(), nil
}

// sizeFn: heap.size(h) -> the number of elements.
func sizeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity("size", args, 1); err != nil {
		return runtime.Null(), err
	}
	h, err := resolve("size", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	h.mu.Lock()
	n := len(h.items)
	h.mu.Unlock()
	return runtime.IntVal(int64(n)), nil
}
