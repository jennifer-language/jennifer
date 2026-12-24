// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package heaplib is the `heap` library: a priority queue over any element
// type, as a value. `heap.new(keyFn)` returns an empty `heap.Heap`;
// `$h = heap.push($h, x)` adds an element, `heap.peek($h)` reads the one with
// the smallest key and `$h = heap.pop($h)` removes it, push and pop
// O(log n). `heap.newWith(keyFn, heap.Options{order: "max"})` makes the
// largest key leave first. Elements with equal keys leave in the order they
// were pushed, in either order.
//
// A heap.Heap is a value like a list (stance 5): push and pop return a new
// heap and leave the one they were given unchanged. The payload is a
// persistent leftist heap, immutable once built, so a new heap shares every
// node it did not change with the old one: no copy on push, on assignment or
// on a call, and a payload shared between tasks is never written. Pure Go
// standard library: both binaries.
package heaplib

import (
	"fmt"
	"strings"
	"unsafe"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix (`heap.`) and the `use` name.
const LibraryName = "heap"

// typeName is the opaque value type, `heap.Heap`.
const typeName = "Heap"

// maxElements caps one heap, as lists.push caps a list.
var maxElements = limits.MaxRangeElements

// Install registers the heap surface and the opaque heap.Heap type. The type
// has no registered zero: an uninitialised `def q as heap.Heap;` has no key
// function, and every call refuses it.
func Install(in runtime.Registry) {
	in.RegisterNamespacedObject(LibraryName, typeName, nil)
	// order: "min" (the smallest key first, as heap.new; the default) or "max".
	in.RegisterNamespacedStruct(LibraryName, "Options", []types.Field{
		{Name: "order", Type: types.PrimitiveType(types.TypeString), Default: `"min"`},
	})
	in.RegisterNamespaced(LibraryName, "new", newFn)
	in.RegisterNamespaced(LibraryName, "newWith", newWithFn)
	in.RegisterNamespacedOwned(LibraryName, "push", pushFn)
	in.RegisterNamespacedOwned(LibraryName, "peek", peekFn)
	in.RegisterNamespacedOwned(LibraryName, "pop", popFn)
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
	nest int32 // elem's nesting height
}

// node is a leftist-heap node. Never written after it is built, so any number
// of heaps (and tasks) may share it. The entry is held by pointer: a merge
// rebuilds the nodes along a right spine, and copying a pointer instead of
// the key, sequence and element keeps those nodes small, which is most of the
// cost of a push or pop (allocation and garbage-collector scanning).
type node struct {
	e           *entry
	left, right *node
	rank        int32 // length of the right spine
	nest        int32 // nesting height of the deepest element below and here
}

func rank(n *node) int32 {
	if n == nil {
		return 0
	}
	return n.rank
}

func nest(n *node) int32 {
	if n == nil {
		return 0
	}
	return n.nest
}

// heapBox is the payload of one heap.Heap value. Immutable: push and pop
// build a new box.
type heapBox struct {
	keyFn runtime.Value
	max   bool     // the largest key leaves first
	class keyClass // the key kind of the elements; classNone when empty
	seq   uint64   // the sequence number of the last push
	n     int
	root  *node
	alloc int64 // bytes the operation that built this value allocated
}

// Sizes for AllocBytes: what a push or pop allocates, charged against the
// task's allocation budget.
var (
	nodeBytes  = int64(unsafe.Sizeof(node{}))
	entryBytes = int64(unsafe.Sizeof(entry{}))
	boxBytes   = int64(unsafe.Sizeof(heapBox{})) + 2*runtime.ValueCellBytes
)

// AllocBytes implements runtime.AllocSizer: the nodes, entry and element copy
// this value's operation built (a new heap shares the rest with the old one).
func (h *heapBox) AllocBytes() int64 { return h.alloc }

// NestHeight implements runtime.NativeNester. Exact, as every node carries its
// subtree's: a heap that gave up its deepest element is less deep again.
func (h *heapBox) NestHeight() int { return int(nest(h.root)) + 1 }

// EqualNative: two heaps are equal when they have the same order and key
// function and would hand out equal elements in the same order.
func (h *heapBox) EqualNative(other runtime.NativeObject) bool {
	o, ok := other.(*heapBox)
	if !ok {
		return false
	}
	if h == o {
		return true
	}
	if h.n != o.n || h.max != o.max || !h.keyFn.Equal(o.keyFn) {
		return false
	}
	a, b := h.root, o.root
	for a != nil && b != nil {
		if !a.e.elem.Equal(b.e.elem) {
			return false
		}
		a, b = h.merge(a.left, a.right), o.merge(b.left, b.right)
	}
	return a == nil && b == nil
}

// DisplayNative renders the value with its size and order.
func (h *heapBox) DisplayNative() string {
	order := "min"
	if h.max {
		order = "max"
	}
	return fmt.Sprintf("<heap.Heap size=%d order=%s>", h.n, order)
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
		return strings.Compare(a.Str(), b.Str())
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

// merge joins two leftist heaps into a new one, building new nodes only along
// the right spines (O(log n)) and sharing the rest.
func (h *heapBox) merge(a, b *node) *node {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	if h.before(b.e, a.e) {
		a, b = b, a
	}
	l, r := a.left, h.merge(a.right, b)
	if rank(l) < rank(r) {
		l, r = r, l
	}
	return &node{e: a.e, left: l, right: r, rank: rank(r) + 1, nest: max(a.e.nest, nest(l), nest(r))}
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

// heapIdentity is heap.Heap's interned type identity, looked up once: every
// push and pop builds a value.
var heapIdentity = runtime.ObjectIdentity(LibraryName, typeName)

func value(h *heapBox) runtime.Value {
	return runtime.NativeObjectValOf(heapIdentity, h)
}

// newFn: heap.new(keyFn[, heap.Options]) -> heap.Heap. keyFn(x) returns the
// element's key: an int, float, string or bool; without options the smallest
// key leaves first.
func newFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) == 2 {
		return newOpts("new", args)
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("heap.new expects 1 or 2 arguments (keyFn[, heap.Options]), got %d", len(args))
	}
	if args[0].Kind != runtime.KindFunc {
		return runtime.Null(), fmt.Errorf("heap.new: argument 1 must be a func, got %s", args[0].Kind)
	}
	return value(&heapBox{keyFn: args[0], alloc: boxBytes}), nil
}

// newWithFn: heap.newWith, the deprecated alias of heap.new with options
// (removed in 0.32.0).
func newWithFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return newOpts("newWith", args)
}

// newOpts is heap.new with a heap.Options, errors naming heap.<fn>.
// Options.order is "min" (the declared default) or "max"; anything else,
// "" included, is an error.
func newOpts(fn string, args []runtime.Value) (runtime.Value, error) {
	if err := arity(fn, args, 2); err != nil {
		return runtime.Null(), err
	}
	if args[0].Kind != runtime.KindFunc {
		return runtime.Null(), fmt.Errorf("heap.%s: argument 1 must be a func, got %s", fn, args[0].Kind)
	}
	o := args[1]
	if o.Kind != runtime.KindStruct || o.StructNS() != LibraryName || o.StructName() != "Options" {
		return runtime.Null(), fmt.Errorf("heap.%s: options must be a heap.Options, got %s", fn, o.Kind)
	}
	h := &heapBox{keyFn: args[0], alloc: boxBytes}
	for _, f := range o.Fields() {
		if f.Name != "order" {
			continue
		}
		switch f.Value.Str() {
		case "min":
		case "max":
			h.max = true
		default:
			return runtime.Null(), fmt.Errorf("heap.%s: order %q is not \"min\" or \"max\"", fn, f.Value.Str())
		}
	}
	return value(h), nil
}

// pushFn: heap.push(h, x) -> a new heap with x added; h is unchanged.
func pushFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity("push", args, 2); err != nil {
		return runtime.Null(), err
	}
	h, err := resolve("push", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if h.n >= maxElements {
		return runtime.Null(), limits.Capf("heap.push: the heap holds the limit of %d elements", maxElements)
	}
	height := runtime.NestHeight(&args[1], limits.MaxNestingDepth-1)
	if height >= limits.MaxNestingDepth {
		return runtime.Null(), limits.Capf("heap.push: the heap would nest deeper than the %d-level limit", limits.MaxNestingDepth)
	}
	elem := args[1].Copy()
	// The key function's parameter binds its own copy (or borrows a value its
	// body never writes), so elem is passed as it is: no second copy.
	key, err := ctx.Invoke(h.keyFn, elem)
	if err != nil {
		return runtime.Null(), err
	}
	class := classOf(key)
	if class == classNone {
		return runtime.Null(), fmt.Errorf("heap.push: the key function must return int, float, string or bool, got %s", key.Kind)
	}
	if h.class != classNone && class != h.class {
		return runtime.Null(), fmt.Errorf("heap.push: a %s key in a heap of %s keys", class, h.class)
	}
	out := *h
	out.class = class
	out.seq++
	out.n++
	out.root = h.merge(h.root, &node{e: &entry{key: key, seq: out.seq, elem: elem, nest: int32(height)}, rank: 1, nest: int32(height)})
	// A merge with one node rebuilds at most the root's right spine.
	out.alloc = boxBytes + entryBytes + nodeBytes*int64(rank(h.root)+1) +
		runtime.ValueCellBytes + runtime.ShallowValueBytes(elem)
	return value(&out), nil
}

// peekFn: heap.peek(h) -> a copy of the element with the smallest key (the
// largest in a max heap).
func peekFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity("peek", args, 1); err != nil {
		return runtime.Null(), err
	}
	h, err := resolve("peek", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if h.root == nil {
		return runtime.Null(), fmt.Errorf("heap.peek: the heap is empty")
	}
	return h.root.e.elem.Copy(), nil
}

// popFn: heap.pop(h) -> a new heap without the element peek returns; h is
// unchanged. As ringbuffer.pop, it returns the container, not the element:
// read that with peek first.
func popFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity("pop", args, 1); err != nil {
		return runtime.Null(), err
	}
	h, err := resolve("pop", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if h.root == nil {
		return runtime.Null(), fmt.Errorf("heap.pop: the heap is empty")
	}
	out := *h
	out.n--
	out.root = h.merge(h.root.left, h.root.right)
	out.alloc = boxBytes + nodeBytes*int64(rank(h.root.left)+rank(h.root.right))
	if out.n == 0 {
		out.class = classNone
	}
	return value(&out), nil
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
	return runtime.IntVal(int64(h.n)), nil
}
