// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"math"
	"sync"
	"sync/atomic"
	"unsafe"

	"jennifer-lang.dev/jennifer/internal/types"
)

// The packed layout of Value and its accessors. Value holds Kind and two small
// caches, one scalar word, one slice header and one pointer; a tag byte says
// what the slice header and the pointer hold. Everything that is not read on
// every evaluation step lives behind the pointer:
//
//	struct / enum   *Identity      interned (ns, modPath, name, variant)
//	list            *types.Type   the element type (nil = generic)
//	map             *mapDesc       key / value types and the key index
//	task            *TaskState     shared handle
//	channel         *ChannelState  shared handle
//	object          *ObjectBox     identity plus the immutable payload
//	func            *funcRef       the method and its home interpreter
//	string          *strTail       the buffer it can grow in (strtail.go)
//
// Every read goes through a method here that checks the tag before it
// reinterprets the untyped words, and returns the zero value of the field
// otherwise, for a field the value's kind does not use.

// Slice payload tags (low nibble of Value.tag).
const (
	sliceNone uint8 = iota
	sliceStr
	sliceList
	sliceMap
	sliceBytes
	sliceFields
)

// Out-of-line payload tags (high nibble of Value.tag).
const (
	refNone uint8 = iota
	refIdent
	refElem
	refMap
	refTask
	refChan
	refObj
	refFunc
	refTail
)

func (v *Value) setSliceTag(t uint8) { v.tag = v.tag&0xf0 | t }
func (v *Value) setRefTag(t uint8)   { v.tag = v.tag&0x0f | t<<4 }
func (v Value) sliceTag() uint8      { return v.tag & 0x0f }
func (v Value) refTag() uint8        { return v.tag >> 4 }

// ---- scalar word -----------------------------------------------------------

// Int returns the payload of a KindInt value, 0 for any other kind.
func (v Value) Int() int64 {
	if v.Kind != KindInt {
		return 0
	}
	return int64(v.word)
}

// SetInt stores n as the scalar payload. The value reads it back through Int
// only while its Kind is KindInt.
func (v *Value) SetInt(n int64) { v.word = uint64(n) }

// Float returns the payload of a KindFloat value, 0 for any other kind.
func (v Value) Float() float64 {
	if v.Kind != KindFloat {
		return 0
	}
	return math.Float64frombits(v.word)
}

// SetFloat stores f as the scalar payload (read back while Kind is KindFloat).
func (v *Value) SetFloat(f float64) { v.word = math.Float64bits(f) }

// Bool returns the payload of a KindBool value, false for any other kind.
func (v Value) Bool() bool { return v.Kind == KindBool && v.word != 0 }

// SetBool stores b as the scalar payload (read back while Kind is KindBool).
func (v *Value) SetBool(b bool) {
	v.word = 0
	if b {
		v.word = 1
	}
}

// ---- slice header ----------------------------------------------------------

// Str returns the string payload ("" when the value holds none).
func (v Value) Str() string {
	if v.sliceTag() != sliceStr {
		return ""
	}
	return unsafe.String((*byte)(v.sp), v.sn)
}

// SetStr stores s as the slice payload. It drops the rune-count cache; build a
// string value with StringVal to have it.
func (v *Value) SetStr(s string) {
	v.sp, v.sn, v.sc = unsafe.Pointer(unsafe.StringData(s)), len(s), len(s)
	v.strRunes = 0
	v.setSliceTag(sliceStr)
	v.ref = nil // a buffer to grow in belongs to the string it was made for
	v.setRefTag(refNone)
}

// List returns the element slice of a list value (nil when it holds none). The
// slice shares the value's backing: element writes through it are writes into
// the value, an append is not (store it back with SetList).
func (v Value) List() []Value {
	if v.sliceTag() != sliceList {
		return nil
	}
	return unsafe.Slice((*Value)(v.sp), v.sc)[:v.sn]
}

// SetList stores s as the list backing.
func (v *Value) SetList(s []Value) {
	v.sp, v.sn, v.sc = unsafe.Pointer(unsafe.SliceData(s)), len(s), cap(s)
	v.setSliceTag(sliceList)
}

// Map returns the entries of a map value (nil when it holds none), sharing the
// backing like List.
func (v Value) Map() []MapEntry {
	if v.sliceTag() != sliceMap {
		return nil
	}
	return unsafe.Slice((*MapEntry)(v.sp), v.sc)[:v.sn]
}

// SetMap stores s as the map entries. It does not touch the key index, whose
// length check rejects it once it no longer matches.
func (v *Value) SetMap(s []MapEntry) {
	v.sp, v.sn, v.sc = unsafe.Pointer(unsafe.SliceData(s)), len(s), cap(s)
	v.setSliceTag(sliceMap)
}

// Bytes returns the data of a bytes value (nil when it holds none), sharing the
// backing like List.
func (v Value) Bytes() []byte {
	if v.sliceTag() != sliceBytes {
		return nil
	}
	return unsafe.Slice((*byte)(v.sp), v.sc)[:v.sn]
}

// SetBytes stores s as the bytes backing.
func (v *Value) SetBytes(s []byte) {
	v.sp, v.sn, v.sc = unsafe.Pointer(unsafe.SliceData(s)), len(s), cap(s)
	v.setSliceTag(sliceBytes)
}

// Fields returns the fields of a struct value or an enum variant's payload
// (nil when it holds none), sharing the backing like List.
func (v Value) Fields() []StructField {
	if v.sliceTag() != sliceFields {
		return nil
	}
	return unsafe.Slice((*StructField)(v.sp), v.sc)[:v.sn]
}

// SetFields stores s as the field backing.
func (v *Value) SetFields(s []StructField) {
	v.sp, v.sn, v.sc = unsafe.Pointer(unsafe.SliceData(s)), len(s), cap(s)
	v.setSliceTag(sliceFields)
}

// ---- type identity ---------------------------------------------------------

// Identity is the type identity of a struct, enum or opaque object value: the
// display namespace (a library name or a module's file stem), the module's
// canonical path (empty for a library or user type), the type name and, for
// an enum value, the active variant. Identities are interned and immutable, so
// every value of one type (and variant) shares one *Identity, comparing two of
// them is a pointer comparison, and a copy of a value copies one pointer.
type Identity struct {
	ns, modPath, name, variant string
}

// NS returns the display namespace ("" for a user type).
func (t *Identity) NS() string {
	if t == nil {
		return ""
	}
	return t.ns
}

// ModPath returns the canonical path of the defining module ("" for a library
// or user type).
func (t *Identity) ModPath() string {
	if t == nil {
		return ""
	}
	return t.modPath
}

// Name returns the struct, enum or object type name.
func (t *Identity) Name() string {
	if t == nil {
		return ""
	}
	return t.name
}

// Variant returns an enum value's active variant ("" for any other type).
func (t *Identity) Variant() string {
	if t == nil {
		return ""
	}
	return t.variant
}

// identities is the intern table, Identity -> *Identity. A sync.Map: every
// struct / enum / object value a builtin builds interns its identity, from any
// number of tasks at once, and its read path shares no written word between
// readers (an RWMutex's reader count did, so more goroutines interned fewer
// identities per second).
var identities sync.Map

// InternIdentity returns the shared identity for (ns, modPath, name, variant),
// creating it on first use; nil for the all-empty identity. Safe from any
// goroutine. The table grows with the number of distinct types a program
// uses, which is bounded by its declarations. A literal in the program keeps
// the identity it built on its node (LiteralIdentity) and skips the lookup.
func InternIdentity(ns, modPath, name, variant string) *Identity {
	key := Identity{ns: ns, modPath: modPath, name: name, variant: variant}
	if key == (Identity{}) {
		return nil
	}
	if t, ok := identities.Load(key); ok {
		return t.(*Identity)
	}
	t, _ := identities.LoadOrStore(key, &key)
	return t.(*Identity)
}

// LiteralIdentity returns the identity a struct or enum literal builds: the
// one memoised on the node when it was interned for the same strings (a node
// is resolved the same way on every evaluation, so after the first this is a
// load and four string compares that hit on pointer equality), else
// InternIdentity, memoised for the next evaluation. memo is the literal node's
// slot (the runtime does not see the node itself). Tasks may evaluate one node
// at once; the memo is an atomic value holding an immutable *Identity.
func LiteralIdentity(memo *atomic.Value, ns, modPath, name, variant string) *Identity {
	if t, _ := memo.Load().(*Identity); t != nil &&
		t.name == name && t.variant == variant && t.ns == ns && t.modPath == modPath {
		return t
	}
	t := InternIdentity(ns, modPath, name, variant)
	if t != nil {
		memo.Store(t)
	}
	return t
}

// Identity returns the type identity of a struct, enum or object value (nil
// for any other value).
func (v Value) Identity() *Identity {
	switch v.refTag() {
	case refIdent:
		return (*Identity)(v.ref)
	case refObj:
		if v.ref != nil {
			return (*ObjectBox)(v.ref).id
		}
	}
	return nil
}

// SetIdentity gives a struct or enum value the identity t. On an object value
// it rewraps the payload under the new identity (the box is shared, so it is
// never written).
func (v *Value) SetIdentity(t *Identity) {
	if v.refTag() == refObj && v.ref != nil {
		b := *(*ObjectBox)(v.ref)
		b.id = t
		v.ref = unsafe.Pointer(&b)
		return
	}
	v.ref = unsafe.Pointer(t)
	v.setRefTag(refIdent)
}

// StructName returns the struct, enum or object type name ("" otherwise).
func (v Value) StructName() string { return v.Identity().Name() }

// StructNS returns the type's display namespace ("" for a user type).
func (v Value) StructNS() string { return v.Identity().NS() }

// ModPath returns the canonical path of the module that defines the type (""
// for a library or user type). Two module files that share a stem stay
// distinct types because their ModPath differs.
func (v Value) ModPath() string { return v.Identity().ModPath() }

// Variant returns an enum value's active variant ("" otherwise).
func (v Value) Variant() string { return v.Identity().Variant() }

// sameType reports whether two values carry the same struct / enum / object
// identity (variant included). Interning makes it a pointer comparison.
func sameType(a, b Value) bool { return a.Identity() == b.Identity() }

// ---- collection element types ----------------------------------------------

// ElemTyp returns a list's recorded element type, nil for a generic list (a
// fresh literal or a decoder result) and for any other value.
func (v Value) ElemTyp() *types.Type {
	if v.refTag() != refElem {
		return nil
	}
	return (*types.Type)(v.ref)
}

// SetElemTyp records a list's element type. The type is shared, never written.
func (v *Value) SetElemTyp(t *types.Type) {
	v.ref = unsafe.Pointer(t)
	v.setRefTag(refElem)
}

// mapDesc is the out-of-line part of a map value: the recorded key and value
// types (both nil for a generic map) and idx, an acceleration cache of scalar
// key -> position in the entries (MapIndex). idx turns the O(n) linear scan in
// indexInto / writeIndexedSlot into an O(1) lookup, so building a map with
// `$m[$k] = $v` in a loop is O(n) instead of O(n^2). It is *advisory*: used
// only when mapIndexUsable() confirms it is a complete 1:1 index (non-nil and
// as long as the entries); otherwise every op falls back to the linear scan,
// which is always correct. That length stamp is what makes it safe under value
// semantics - a stale copy, a duplicate-key literal, or a map holding a
// non-hashable key all fail the check and scan. Built by DeepCopy /
// evalMapLit / lazily in writeIndexedSlot; never relied on.
//
// A by-value copy of a map shares its mapDesc, as it shared the index before:
// the fields are never reassigned in place (a new index or new types take a
// new mapDesc), only the index's entries are added to, which the length check
// covers.
type mapDesc struct {
	key, val *types.Type
	idx      *MapIndex
}

func (v Value) mapDesc() *mapDesc {
	if v.refTag() != refMap {
		return nil
	}
	return (*mapDesc)(v.ref)
}

// KeyTyp returns a map's recorded key type (nil for a generic map).
func (v Value) KeyTyp() *types.Type {
	if d := v.mapDesc(); d != nil {
		return d.key
	}
	return nil
}

// ValTyp returns a map's recorded value type (nil for a generic map).
func (v Value) ValTyp() *types.Type {
	if d := v.mapDesc(); d != nil {
		return d.val
	}
	return nil
}

// SetMapTypes records a map's key and value types, keeping its key index.
func (v *Value) SetMapTypes(key, val *types.Type) {
	d := v.mapDesc()
	if d != nil && d.key == key && d.val == val {
		return
	}
	nd := &mapDesc{key: key, val: val}
	if d != nil {
		nd.idx = d.idx
	}
	v.ref = unsafe.Pointer(nd)
	v.setRefTag(refMap)
}

// MapIndex returns the map's key index (nil when it has none).
func (v Value) MapIndex() *MapIndex {
	if d := v.mapDesc(); d != nil {
		return d.idx
	}
	return nil
}

// SetMapIndex replaces the map's key index, keeping its types.
func (v *Value) SetMapIndex(idx *MapIndex) {
	d := v.mapDesc()
	if d == nil {
		if idx == nil {
			return
		}
		d = &mapDesc{}
	}
	if d.idx == nil && idx == nil {
		return
	}
	nd := &mapDesc{key: d.key, val: d.val, idx: idx}
	v.ref = unsafe.Pointer(nd)
	v.setRefTag(refMap)
}

// ---- handles ---------------------------------------------------------------

// handleVal builds a value whose payload is the out-of-line pointer p.
func handleVal(k ValueKind, refT uint8, p unsafe.Pointer) Value {
	return Value{Kind: k, tag: refT << 4, ref: p}
}

// Task returns a task value's shared state (nil otherwise).
func (v Value) Task() *TaskState {
	if v.refTag() != refTask {
		return nil
	}
	return (*TaskState)(v.ref)
}

// Chan returns a channel value's shared state (nil otherwise).
func (v Value) Chan() *ChannelState {
	if v.refTag() != refChan {
		return nil
	}
	return (*ChannelState)(v.ref)
}

// Obj returns an object value's payload box (nil otherwise).
func (v Value) Obj() *ObjectBox {
	if v.refTag() != refObj {
		return nil
	}
	return (*ObjectBox)(v.ref)
}

// Func is a user function as the runtime sees it: enough to name it, check it
// against a signature and know whether its result is owned, without the syntax
// tree that defines it. The engine's own function type implements it (the
// tree-walker's *parser.MethodDef); the runtime never looks further.
type Func interface {
	FuncName() string
	FuncParamCount() int
	FuncParamType(k int) types.Type
	// FuncResult is the declared result type, nil when none is declared.
	FuncResult() *types.Type
	// FuncReturnsOwned reports that every value the function returns is one
	// nothing else references, so a caller may keep it without a copy.
	FuncReturnsOwned() bool
	// FuncOptional reports an optional last parameter (M32.13).
	FuncOptional() bool
	// FuncVariadic reports a variadic last parameter (M33.2).
	FuncVariadic() bool
	// FuncTypeParams is a generic function's type parameters (M33.1), nil for
	// any other: its parameter and result types may then mention them.
	FuncTypeParams() []types.TypeParam
}

// funcRef is the out-of-line part of a func value: the referenced top-level
// function and the interpreter that defined it (its home context; a func value
// called from another interpreter dispatches back there so the body resolves
// its own namespace imports, nil = the caller's). Immutable, shared on copy.
type funcRef struct {
	fn   Func
	home Host
	// bi is a library builtin held as a value (`math.sin`, M30.20), named by
	// its namespace-qualified name; fn and home are nil then.
	bi     Builtin
	biName string
	// sig is the signature of the binding the value was last stored in
	// (M30.21), checked on each call through it; nil after a plain `func`
	// binding, which clears it. Equality ignores it.
	sig *types.FuncSig
}

// WithSig returns v carrying signature sig (a fresh handle: the one v holds
// may be shared by other values).
func (v Value) WithSig(sig *types.FuncSig) Value {
	if v.Kind != KindFunc || v.refTag() != refFunc || v.ref == nil {
		return v
	}
	r := (*funcRef)(v.ref)
	if r.sig == sig {
		return v
	}
	c := *r
	c.sig = sig
	v.ref = unsafe.Pointer(&c)
	return v
}

// FuncSig returns the signature a func value carries, nil when none.
func (v Value) FuncSig() *types.FuncSig {
	if v.Kind != KindFunc || v.refTag() != refFunc || v.ref == nil {
		return nil
	}
	return (*funcRef)(v.ref).sig
}

// BuiltinFuncVal is a library builtin as a `func` value, named by its
// namespace and function (`math.sin`). It is called with the builtin's own
// argument checks; two values of one builtin are equal.
func BuiltinFuncVal(name string, b Builtin) Value {
	return Value{Kind: KindFunc, tag: refFunc << 4, ref: unsafe.Pointer(&funcRef{bi: b, biName: name})}
}

// BuiltinFn returns the builtin a func value holds and its qualified name
// (nil, "" for a user function, the null func or any other value).
func (v Value) BuiltinFn() (Builtin, string) {
	if v.refTag() != refFunc || v.ref == nil {
		return nil, ""
	}
	r := (*funcRef)(v.ref)
	return r.bi, r.biName
}

// IsNullFunc reports whether v is the uninitialized func (`def f as func;`),
// which holds neither a method nor a builtin.
func (v Value) IsNullFunc() bool {
	if v.Kind != KindFunc {
		return false
	}
	if v.ref == nil {
		return true
	}
	r := (*funcRef)(v.ref)
	return r.fn == nil && r.bi == nil
}

// Fn returns the function a func value references (nil for the uninitialized
// zero, a builtin and any other value).
func (v Value) Fn() Func {
	if v.refTag() != refFunc || v.ref == nil {
		return nil
	}
	return (*funcRef)(v.ref).fn
}

// FnHome returns the engine that defined a func value's method (nil when
// unknown or for any other value).
func (v Value) FnHome() Host {
	if v.refTag() != refFunc || v.ref == nil {
		return nil
	}
	return (*funcRef)(v.ref).home
}

// TaskHandleVal wraps a task state without touching its element type.
func TaskHandleVal(state *TaskState) Value {
	return handleVal(KindTask, refTask, unsafe.Pointer(state))
}
