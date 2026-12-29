// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
	"unsafe"

	"jennifer-lang.dev/jennifer/internal/types"
)

// ValueCellBytes is the in-memory size of one Value cell. A compound's backing
// is a slice of these (a list's elements, a map's entries, a struct's fields),
// so the cell size dominates the heap cost of a copied collection - a `list of
// int` is len*ValueCellBytes of slice, not len*8.
const ValueCellBytes = int64(unsafe.Sizeof(Value{}))

// ShallowValueBytes estimates the heap v holds in its own immediate backing,
// without recursing into nested containers. Deliberately crude and O(1), for a
// value taken by move, whose holder must not pay a walk: it captures the
// dominant cost (a big flat list / map / struct, or a long string / bytes) and
// undercounts nested backing, so the recursion memory guard never stops a legal
// program over it. A copy is counted exactly (DeepCopyBytes). Scalars hold no separate backing and report
// zero.
func ShallowValueBytes(v Value) int64 {
	switch v.Kind {
	case KindList:
		return ValueCellBytes * int64(len(v.List()))
	case KindMap:
		return ValueCellBytes * 2 * int64(len(v.Map()))
	case KindStruct, KindEnum:
		return ValueCellBytes * int64(len(v.Fields()))
	case KindString:
		return int64(len(v.Str()))
	case KindBytes:
		return int64(len(v.Bytes()))
	default:
		return 0
	}
}

// DisplayFloat formats a float64 for human output. Unlike `strconv.FormatFloat`
// with verb 'g', it guarantees the result is recognisable as a float: if the
// shortest round-trip representation has no `.`, `e`, or `E`, we append `.0`.
// So `5.0` prints as "5.0", not "5" - the value's *type* stays visible even
// when its value happens to be a whole number.
func DisplayFloat(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	// +Inf / -Inf / NaN have no `.eE`, but a `.0` suffix on them is wrong.
	if s == "+Inf" || s == "-Inf" || s == "NaN" {
		return s
	}
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

// ValueKind tags a runtime value's type.
type ValueKind uint8

const (
	KindNull ValueKind = iota
	KindInt
	KindFloat
	KindString
	KindBool
	KindBytes   // mutable byte sequence; elements are int in [0, 255]
	KindList    // ordered, mutable sequence (Go slice underneath)
	KindMap     // ordered key-value map; iteration is insertion order
	KindStruct  // user-defined record; fields are an ordered list of (name, value)
	KindTask    // a pending or completed `spawn { ... }` computation
	KindObject  // opaque, library-owned value (e.g. json.Value); wraps an inner tree in Obj
	KindEnum    // sum-type value: one variant of a `def enum`; StructName is the enum type, Variant the active variant, Fields its payload
	KindFunc    // first-class function value: an immutable handle to a top-level method (Fn); copies share the pointer
	KindChannel // a `channel of T`: a shared CSP channel handle (Chan); copies share the pointer, values sent through it are copied
)

func (k ValueKind) String() string {
	switch k {
	case KindNull:
		return "null"
	case KindInt:
		return "int"
	case KindFloat:
		return "float"
	case KindString:
		return "string"
	case KindBool:
		return "bool"
	case KindBytes:
		return "bytes"
	case KindList:
		return "list"
	case KindMap:
		return "map"
	case KindStruct:
		return "struct"
	case KindTask:
		return "task"
	case KindObject:
		return "object"
	case KindEnum:
		return "enum"
	case KindFunc:
		return "func"
	case KindChannel:
		return "channel"
	}
	return "?"
}

// MapEntry is one entry in a Value of kind KindMap. Maps preserve
// insertion order (so iteration is deterministic), so they're stored as a
// parallel slice rather than a Go map[string]Value or similar.
type MapEntry struct {
	Key, Value Value
}

// StructField is one field in a Value of kind KindStruct.
// Fields are kept in declaration order (matching the StructDef's field
// ordering) so display output and assertions are deterministic.
type StructField struct {
	Name  string
	Value Value
}

// TaskState is the payload of a Value of kind KindTask. It holds
// the eventual result of a `spawn { ... }` block plus bookkeeping for the
// exit-time unwaited-error scan. The pointer is shared by every Value
// that points at the same logical task - copying a `task of T` Value
// copies the pointer, not the underlying state. This is the one
// exception to Jennifer's value-semantics rule: a task by definition
// represents a single underlying operation, and `task.wait` /
// `task.discard` need to see the same handle the spawn produced.
//
// Concurrency contract (Phase 2):
//   - The spawning goroutine writes Result, Err, and Done exactly once,
//     in that order, before closing the Done channel. No further writes
//     to those fields occur after Done is closed.
//   - Other goroutines read Result / Err / Done only after observing
//     Done is closed (via channel receive or close-check). The channel
//     close establishes the happens-before edge that makes those reads
//     safe without an explicit mutex.
//   - Observed is read/written under the assumption Phase 2 has no
//     `task.wait` yet, so only the main goroutine flips it at exit.
//     Phase 3 ships task.wait/discard; if those run from background
//     goroutines, we promote Observed to an atomic.
type TaskState struct {
	Result   Value         // the body's return value when Err is nil; null otherwise
	Err      error         // any error thrown / surfaced by the body
	Done     chan struct{} // closed by the spawned goroutine after Result / Err are written
	Observed atomic.Bool   // flipped by task.wait (success or rethrow) and task.discard from whatever goroutine runs them (incl. spawn bodies); the exit-time registry scan reads it, so it must be atomic. Set: Done && Err != nil && !Observed.Load() reports.
	// Cancelled is set by task.cancel from any goroutine; the spawned body observes
	// it at its next loop checkpoint (via env.root.cancel), where the runtime
	// raises a catchable "task cancelled" so the loop - and the spawn - stops at a
	// safe point. A body catches that error to exit cleanly with a partial result;
	// task.cancelled() also exposes the flag as a non-raising poll. Atomic: written
	// by the canceller, read by the spawn body.
	Cancelled atomic.Bool
	// cancelCh is closed by RequestCancel so a builtin blocked on the task's
	// behalf (time.sleep, channel ops, task waits) wakes; created lazily under
	// cancelMu, see CancelSignal.
	cancelMu     sync.Mutex
	cancelCh     chan struct{}
	cancelClosed bool
	// cancelHooks are the calls a cancel makes, see OnCancel.
	cancelHooks []*func()
	// ElemTyp is the task's declared element type T (in `task of T`), used by
	// Value.MatchesDeclared. It is stamped set-once (CAS) at the first typed
	// binding and read from any goroutine, so it is an atomic pointer: a generic
	// task shared into two spawns that bind it concurrently would otherwise race
	// on a plain field.
	ElemTyp atomic.Pointer[types.Type]
	// waiters are the task.waitAny / waitAnyTimeout callers to wake when the
	// task finishes (see waitset.go).
	waiters waitSet
}

// MarkObserved flips the Observed flag, so the exit-time loud-fail scan skips
// the task (task.wait, task.discard). A nil state is a no-op.
func (s *TaskState) MarkObserved() {
	if s != nil {
		s.Observed.Store(true)
	}
}

// RequestCancel sets Cancelled and wakes every builtin waiting on CancelSignal.
// Idempotent; safe from any goroutine.
func (s *TaskState) RequestCancel() {
	s.cancelMu.Lock()
	s.Cancelled.Store(true)
	if s.cancelCh == nil {
		s.cancelCh = make(chan struct{})
	}
	if !s.cancelClosed {
		close(s.cancelCh)
		s.cancelClosed = true
	}
	hooks := s.cancelHooks
	s.cancelHooks = nil
	s.cancelMu.Unlock()
	for _, f := range hooks {
		(*f)()
	}
}

// OnCancel registers f to run once when the task is cancelled, on the
// cancelling goroutine, or at once when it already is; f must not block. It is
// CancelSignal for a wait that cannot select on a channel (a socket read, woken
// by its deadline), without a goroutine per call. remove takes f off again; f
// may still be running when it returns.
func (s *TaskState) OnCancel(f func()) (remove func()) {
	s.cancelMu.Lock()
	if s.Cancelled.Load() {
		s.cancelMu.Unlock()
		f()
		return func() {}
	}
	s.cancelHooks = append(s.cancelHooks, &f)
	s.cancelMu.Unlock()
	return func() {
		s.cancelMu.Lock()
		defer s.cancelMu.Unlock()
		for k, h := range s.cancelHooks {
			if h == &f {
				last := len(s.cancelHooks) - 1
				s.cancelHooks[k] = s.cancelHooks[last]
				s.cancelHooks[last] = nil
				s.cancelHooks = s.cancelHooks[:last]
				return
			}
		}
	}
}

// CancelSignal returns a channel that is closed once the task is cancelled. A
// nil state (the main goroutine's BuiltinCtx.Cancel) returns nil, which never
// fires in a select. A blocking builtin selects on it next to its own wait and
// returns ErrTaskCancelled when it fires.
func (s *TaskState) CancelSignal() <-chan struct{} {
	if s == nil {
		return nil
	}
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	if s.cancelCh == nil {
		s.cancelCh = make(chan struct{})
	}
	if s.Cancelled.Load() && !s.cancelClosed {
		close(s.cancelCh)
		s.cancelClosed = true
	}
	return s.cancelCh
}

// ErrTaskCancelled returns the catchable "task cancelled" error a blocking
// builtin raises when its task is cancelled - the same message the loop
// checkpoint raises.
func ErrTaskCancelled() error { return &RuntimeError{Kind: "cancelled", Msg: "task cancelled"} }

// ChannelState is the payload of a Value of kind KindChannel: a CSP channel
// carrying copies of values between goroutines. The pointer is shared by every
// Value referring to the same channel - copying a `channel of T` Value copies the
// pointer, not the underlying channel - so a spawn body and its parent operate on
// the one channel. The VALUES sent through it are deep-copied at the send site, so
// the no-shared-mutable-state guarantee holds: sharing the conduit never aliases
// the data. This is the same handle-sharing carve-out to value semantics that
// `task` (and fs / net) use.
//
// Ch itself is never closed: closing a Go channel while another goroutine is
// parked sending on it is a data race (and relies on recover, which TinyGo may
// lack). channel.close closes done instead; Send, Recv and TryRecv select on it.
// Build one with NewChannelState.
type ChannelState struct {
	Ch       chan Value    // the underlying Go channel of copied values; never closed
	Capacity int           // the buffer capacity (0 = unbuffered / synchronous)
	closed   atomic.Bool   // set once by channel.close via CompareAndSwap; guards against double-close and send-on-closed
	done     chan struct{} // closed by CloseOnce, after closed is set
	// ElemTyp is the channel's declared element type T (in `channel of T`), used
	// by Value.MatchesDeclared and channel.send's type check. Stamped set-once
	// (CAS) at the first typed binding and read from any goroutine, so it is an
	// atomic pointer: a generic channel (e.g. one held in a list) bound by two
	// spawns concurrently would otherwise race on a plain field.
	ElemTyp atomic.Pointer[types.Type]
	// waiters are the channel.select callers to wake on a send or close, and
	// pending counts Sends in flight (see waitset.go).
	waiters waitSet
	pending atomic.Int32
	// quiet is closed once the channel is closed and no Send is in flight any
	// more: a receiver reports "closed and drained" only after it, so a send
	// that completed while the close happened is never left unreceived.
	quiet     chan struct{}
	quietOnce sync.Once
}

// NewChannelState returns an open channel with the given buffer capacity.
func NewChannelState(capacity int) *ChannelState {
	return &ChannelState{
		Ch:       make(chan Value, capacity),
		Capacity: capacity,
		done:     make(chan struct{}),
		quiet:    make(chan struct{}),
	}
}

// IsClosed reports whether the channel has been closed.
func (c *ChannelState) IsClosed() bool { return c != nil && c.closed.Load() }

// Drained reports whether nothing can be received from the channel any more: it
// is closed, no send is in flight and no value is left. Final once true.
func (c *ChannelState) Drained() bool {
	if !c.closed.Load() {
		return false
	}
	select {
	case <-c.quiet:
		return len(c.Ch) == 0
	default:
		return false
	}
}

// CloseOnce closes the channel exactly once, reporting whether this call did the
// close (false = it was already closed). Used by channel.close to make a
// double-close a catchable error instead of a Go panic. A sender parked on the
// channel wakes with ErrChannelClosed; buffered values stay receivable.
func (c *ChannelState) CloseOnce() bool {
	if c == nil || !c.closed.CompareAndSwap(false, true) {
		return false
	}
	close(c.done)
	if c.pending.Load() == 0 {
		c.MarkQuiet()
	}
	c.waiters.notify()
	return true
}

// MarkQuiet closes quiet, once, and wakes the channel.select callers: a
// closed channel reads as ready only once it is quiet, so a select that polled
// it before (closed, a send still in flight) must poll again.
func (c *ChannelState) MarkQuiet() {
	c.quietOnce.Do(func() {
		close(c.quiet)
		c.waiters.notify()
	})
}

// IsDone reports whether the spawned body has finished (Result / Err
// are safe to read). Non-blocking; used by the registry scan at exit
// to skip tasks that are still running.
func (s *TaskState) IsDone() bool {
	if s == nil || s.Done == nil {
		return false
	}
	select {
	case <-s.Done:
		return true
	default:
		return false
	}
}

// Value is a tagged union for all Jennifer runtime values.
// One concrete struct rather than a Go interface hierarchy keeps GC pressure
// low and avoids reflect - important when the binary is built with TinyGo.
//
// Compound kinds (List, Map) carry their declared element / key+value
// types alongside the data so runtime checks (assignment, parameter
// binding, index-write type matching) have the same information the
// declaration site recorded. Reading just the data isn't enough: an
// empty `list of int` and an empty `list of string` are both empty
// slices, but they aren't assignment-compatible.
//
// Sub-values are stored by value (List elements, Map keys/values are
// Value, not *Value). That matches the value-semantics decision:
// `$ys = $xs;` and parameter binding both copy the whole structure;
// aliasing is impossible.
//
// Every evaluation step copies Values by value, and a list element is a Value,
// so the struct's size is on the hot path and sets the per-element cost of
// every collection. The payload is therefore packed (value_layout.go): Kind and
// the small caches share the first word, then one scalar word (int, float bits
// or bool), one slice header (a string, list, map, bytes or fields backing,
// told apart by a tag) and one pointer to whatever lives out of line (the
// interned type identity of a struct / enum, a collection's element types, or
// a task / channel / object / function handle). 48 bytes on a 64-bit target.
// Every payload is read and written through the accessor methods
// (Int, SetInt, List, SetList, StructName, ...) there.
type Value struct {
	Kind ValueKind

	// tag records which slice payload sp/sn/sc hold (low nibble, slice*) and
	// what ref points at (high nibble, ref*). The accessors check it, not
	// Kind, before they reinterpret the untyped words, so a Value whose Kind is
	// rewritten never exposes one payload as another.
	tag uint8

	// Nest is the evaluator's cache for a list, map, struct or enum: its exact
	// nesting height (interpreter/nesting.go), stored by the literal that built it so the
	// next literal or write that embeds it checks the nesting cap in O(1)
	// instead of walking it. 0 means "not known": a write into the value
	// clears it on every container along the path, and so does a builtin's
	// result (a library may derive it from an argument), so the cache is never
	// stale. Exported only because the evaluator sits in another package; a
	// library leaves it alone.
	Nest uint16

	// strRunes is an unexported acceleration cache for KindString: the number
	// of runes (code points) in the string. A string is immutable, so the count
	// is computed once in StringVal and is valid for the value and every copy
	// of it (a plain field travels with the by-value struct copy). It turns
	// `len($s)` and each `$s[a..b]` slice from O(len) into O(1), so a loop that
	// walks a string by index is O(n) instead of O(n^2). The value 0 means
	// "empty string or not computed" (also a string past 2^31 runes);
	// runeLen() falls back to a direct count in that case, which is correct
	// and cheap (0 for the empty string). A string Value built without
	// StringVal simply misses the cache and counts on use.
	strRunes int32

	// word is the scalar payload: an int64, a float64's bits, or a bool (0/1).
	word uint64

	// sp, sn and sc are one slice header (data, length, capacity) shared by
	// the string, list, map, bytes and struct-field payloads; tag says which.
	sp     unsafe.Pointer
	sn, sc int

	// ref points at the out-of-line part; tag says what it is: *Identity
	// (struct / enum), *types.Type (a list's element type), *mapDesc (a map's
	// key / value types and its key index), *TaskState, *ChannelState,
	// *ObjectBox or *funcRef.
	ref unsafe.Pointer
}

// CompareNumeric orders two numeric Values (int or float), returning -1, 0, or
// 1. Two ints compare by int64 and a mixed int/float compares exactly (the int
// is never promoted to a lossy float64), matching the language's == / < at the
// 2^53 boundary; two floats compare by float64. A non-numeric operand falls back
// to the lossy float view (callers pass only numerics). Shared so library sorts
// and selections (lists.sort, stats.min/max/...) order large ints correctly
// rather than through float64.
func CompareNumeric(a, b Value) int {
	switch {
	case a.Kind == KindInt && b.Kind == KindInt:
		switch {
		case a.Int() < b.Int():
			return -1
		case a.Int() > b.Int():
			return 1
		}
		return 0
	case a.Kind == KindFloat && b.Kind == KindFloat:
		switch {
		case a.Float() < b.Float():
			return -1
		case a.Float() > b.Float():
			return 1
		}
		return 0
	case a.Kind == KindInt && b.Kind == KindFloat:
		return CompareIntFloat(a.Int(), b.Float())
	case a.Kind == KindFloat && b.Kind == KindInt:
		return -CompareIntFloat(b.Int(), a.Float())
	}
	af, _ := a.AsFloat()
	bf, _ := b.AsFloat()
	switch {
	case af < bf:
		return -1
	case af > bf:
		return 1
	}
	return 0
}

// MapKey is the hash-index form of a scalar map key: a comparable struct, so
// building one and looking it up allocate nothing. kind is one of the mapKey*
// tags; n holds an int (as its two's-complement bits), a float's bits or a
// bool; s holds a string key, sharing the string's bytes (Jennifer strings are
// never written in place).
type MapKey struct {
	kind uint8
	n    uint64
	s    string
}

const (
	mapKeyString uint8 = iota + 1
	mapKeyInt
	mapKeyFloat
	mapKeyBool
	mapKeyNull
)

// MapKeyEncode returns the index key of a hashable map key, plus ok. It mirrors
// Value.Equal exactly, so distinct keys never collide and two keys that compare
// == encode alike (including an int and an integer-valued float). Encodes
// string / int / bool / null / float; every compound kind, and a func / task /
// channel handle, returns ok=false and falls back to the linear scan
// Value.Equal drives.
func MapKeyEncode(v Value) (MapKey, bool) {
	switch v.Kind {
	case KindString:
		return MapKey{kind: mapKeyString, s: v.Str()}, true
	case KindInt:
		return MapKey{kind: mapKeyInt, n: uint64(v.Int())}, true
	case KindFloat:
		f := v.Float()
		if f != f { // NaN is unreachable in Jennifer (non-finite results raise); stay off the index if one appears, so this never disagrees with Equal
			return MapKey{}, false
		}
		// Encode an integer-valued, in-int64-range float like the equal int, so a
		// float key hashes the same as an int key it compares == to (1.0 and 1) -
		// keeping the index consistent with Value.Equal's exact cross-kind numeric
		// equality (CompareIntFloat). This also normalises -0.0 to 0. Any other
		// float encodes its bit pattern.
		if f >= -9223372036854775808.0 && f < 9223372036854775808.0 {
			if tf := int64(f); float64(tf) == f {
				return MapKey{kind: mapKeyInt, n: uint64(tf)}, true
			}
		}
		return MapKey{kind: mapKeyFloat, n: math.Float64bits(f)}, true
	case KindBool:
		if v.Bool() {
			return MapKey{kind: mapKeyBool, n: 1}, true
		}
		return MapKey{kind: mapKeyBool}, true
	case KindNull:
		return MapKey{kind: mapKeyNull}, true
	}
	return MapKey{}, false
}

// MapIndexUsable reports whether the key index is a complete, position-accurate index
// of Map. A length mismatch (stale after a slice-only mutation, a duplicate-key
// literal, or a non-hashable key that was never indexed) means "do not trust
// it" - the caller linear-scans instead, which is always correct.
func (v Value) MapIndexUsable() bool {
	idx := v.MapIndex()
	return idx != nil && idx.Len() == v.sn && v.sliceTag() == sliceMap
}

// buildMapIndex (re)builds the key index from the entries, or leaves it nil
// when any key is non-hashable or two keys collide (a duplicate-key literal) -
// either way the map keeps linear-scanning. O(n).
func (v *Value) buildMapIndex() {
	v.SetMapIndex(computeMapIndex(v.Map()))
}

// computeMapIndex returns the key index of entries, or nil when a key is
// non-hashable or two keys collide.
func computeMapIndex(entries []MapEntry) *MapIndex {
	idx := NewMapIndex(len(entries))
	for i := range entries {
		enc, ok := MapKeyEncode(entries[i].Key)
		if !ok {
			return nil
		}
		idx.Set(enc, i)
	}
	if idx.Len() != len(entries) {
		return nil
	}
	return idx
}

// LookupKey returns the position of key in a KindMap Value, or -1 if absent.
// It uses the O(1) hash index when it is trustworthy and falls back to a linear
// Equal scan otherwise. Exported so libraries (maps.has / delete / merge) avoid
// an O(n) scan per lookup. key.Copy() is the caller's responsibility if stored.
func (v Value) LookupKey(key Value) int {
	if v.Kind != KindMap {
		return -1
	}
	if enc, hashable := MapKeyEncode(key); hashable && v.MapIndexUsable() {
		if pos, ok := v.MapIndex().Get(enc); ok {
			return pos
		}
		return -1
	}
	for i := range v.Map() {
		if v.Map()[i].Key.Equal(key) {
			return i
		}
	}
	return -1
}

// UpsertKey sets key -> val in a KindMap Value in place, appending a new entry
// when the key is absent, and keeps the hash index in lock-step so a sequence
// of upserts (e.g. maps.merge) stays O(n) rather than O(n^2). The receiver must
// be addressable; the maps library calls it on its own working copy. key / val
// are stored as given (the caller copies for value semantics).
func (v *Value) UpsertKey(key, val Value) {
	if v.Kind != KindMap {
		return
	}
	v.Nest = 0
	if enc, hashable := MapKeyEncode(key); hashable {
		if !v.MapIndexUsable() {
			v.buildMapIndex()
		}
		if v.MapIndexUsable() {
			idx := v.MapIndex()
			if pos, ok := idx.Get(enc); ok {
				v.Map()[pos].Value = val
				return
			}
			v.SetMap(append(v.Map(), MapEntry{Key: key, Value: val}))
			idx.Set(enc, len(v.Map())-1)
			return
		}
		// buildMapIndex declined (a non-hashable key elsewhere): fall to scan.
	}
	for i := range v.Map() {
		if v.Map()[i].Key.Equal(key) {
			v.Map()[i].Value = val
			return
		}
	}
	v.SetMap(append(v.Map(), MapEntry{Key: key, Value: val}))
	v.SetMapIndex(nil)
}

// DropMapIndex clears the hash index of a KindMap Value: positions became
// stale (e.g. after an entry was removed), so the next indexed op rebuilds it
// or falls back to the linear scan.
func (v *Value) DropMapIndex() { v.SetMapIndex(nil) }

// BuildMapIndex builds the hash index of a KindMap Value so later LookupKey
// calls are O(1). Exported for a library that constructs a map once and then
// reads it by key many times (the json / toml / yaml decoders, so iterating keys
// plus per-key get is not O(n^2)). A no-op on a non-map; declines (leaves the map
// linear-scanned) on a duplicate or non-hashable key, like the internal builder.
func (v *Value) BuildMapIndex() {
	if v.Kind == KindMap {
		v.buildMapIndex()
	}
}

// Value semantics rest entirely on eager deep copies at every binding site:
// execDefine / execAssign (via eagerCopy), parameter binding (bindParamValue),
// and the spawn snapshot (DeepCopy) all take a private copy, and library
// builtins Copy() before they mutate. No two live bindings ever share a
// compound backing, so the mutation sites (execAppend / execIndexAssign /
// execFieldAssign) can mutate a binding's own backing in place - which is what
// keeps append-in-a-loop amortised O(N). A copy-on-write marker here is inert:
// a value receiver plus by-value Environment reads mean the flag never reaches
// the stored binding, so it never detaches. The
// write-through alternative is recorded in docs/technical/rejected.md.

func Null() Value { return Value{Kind: KindNull} }

func IntVal(n int64) Value { return Value{Kind: KindInt, word: uint64(n)} }

func FloatVal(f float64) Value { return Value{Kind: KindFloat, word: math.Float64bits(f)} }

func StringVal(s string) Value {
	return StringValRunes(s, utf8.RuneCountInString(s))
}

// StringValRunes is StringVal for a string whose rune count n the caller
// already knows (a slice of a counted string, a concatenation of two), so
// building it costs no O(len) recount.
func StringValRunes(s string, n int) Value {
	if n > math.MaxInt32 {
		n = 0 // beyond the cache's range: runeLen counts on use
	}
	return Value{Kind: KindString, tag: sliceStr, strRunes: int32(n), sp: unsafe.Pointer(unsafe.StringData(s)), sn: len(s), sc: len(s)}
}

// setStrRunes stores the rune count n, as StringValRunes does.
func (v *Value) setStrRunes(n int) {
	if n > math.MaxInt32 {
		n = 0
	}
	v.strRunes = int32(n)
}

// runeLen returns the rune (code-point) count of a KindString value, using the
// strRunes cache when present and otherwise counting directly. Safe on any
// Value: it only consults the string payload. The strRunes==0 sentinel means
// "empty or uncomputed", so the empty string and any string not built via
// StringVal fall back to a direct count (O(len), but correct).
func (v Value) runeLen() int {
	if v.strRunes != 0 {
		return int(v.strRunes)
	}
	return utf8.RuneCountInString(v.Str())
}

// RuneLen returns the rune count of a KindString value (len($s)), O(1) for a
// value built by StringVal. RuneLen() == len(v.Str) means every rune is one
// byte (ASCII, or an invalid byte counted as one rune), so rune offsets equal
// byte offsets.
func (v Value) RuneLen() int { return v.runeLen() }

// RuneCountCached reports whether a string value carries its rune count (set
// by StringVal), so len and slicing are O(1). For tests.
func (v Value) RuneCountCached() bool { return v.strRunes != 0 }

func BoolVal(b bool) Value {
	v := Value{Kind: KindBool}
	if b {
		v.word = 1
	}
	return v
}

// BytesVal constructs a bytes value with the given data. The slice is
// taken by reference; callers needing value-semantics guarantees
// (assignment, parameter binding) must call Value.Copy.
func BytesVal(data []byte) Value {
	v := Value{Kind: KindBytes}
	v.SetBytes(data)
	return v
}

// StructVal constructs a user-defined struct value.
func StructVal(name string, fields []StructField) Value {
	return StructValOf(InternIdentity("", "", name, ""), fields)
}

// StructValOf constructs a struct value of the identity t (see InternIdentity).
// A caller that builds many values of one type interns t once and reuses it.
func StructValOf(t *Identity, fields []StructField) Value {
	v := Value{Kind: KindStruct, tag: refIdent << 4, ref: unsafe.Pointer(t)}
	v.SetFields(fields)
	return v
}

// FuncVal constructs a first-class function value referencing a top-level
// method. The *MethodDef is immutable, so a copy of the value shares the pointer
// (no deep copy) - the value-semantics stance holds because a function value
// aliases nothing mutable. A nil m is the uninitialized zero (`def f as func;`),
// which errors if called.
func FuncVal(m Func) Value {
	return FuncValIn(m, nil)
}

// FuncValIn is FuncVal with the interpreter that defined m (its home context:
// a func value called from another interpreter dispatches back there).
func FuncValIn(m Func, home Host) Value {
	v := Value{Kind: KindFunc, tag: refFunc << 4}
	if m != nil || home != nil {
		v.ref = unsafe.Pointer(&funcRef{fn: m, home: home})
	}
	return v
}

// NamespacedStructVal constructs a library-provided struct value
// behind the `<ns>.` prefix. The runtime distinguishes
// `os.Result` from a user-defined `Result` via the namespace tag, so
// type matching at variable bindings keeps the two apart.
func NamespacedStructVal(ns, name string, fields []StructField) Value {
	return StructValOf(InternIdentity(ns, "", name, ""), fields)
}

// ModuleStructVal constructs a struct value of a module type: ns is the
// module's file stem, modPath its canonical path.
func ModuleStructVal(ns, modPath, name string, fields []StructField) Value {
	return StructValOf(InternIdentity(ns, modPath, name, ""), fields)
}

// EnumVal constructs a sum-type value: one variant of an enum. enum is the
// enum type name, variant the active variant, ns/modPath the enum type's
// module identity (empty for a user-program enum), and fields the variant's
// payload (nil for a payload-less variant).
func EnumVal(ns, modPath, enum, variant string, fields []StructField) Value {
	return EnumValOf(InternIdentity(ns, modPath, enum, variant), fields)
}

// EnumValOf constructs an enum value of the identity t (enum type and active
// variant, see InternIdentity).
func EnumValOf(t *Identity, fields []StructField) Value {
	v := Value{Kind: KindEnum, tag: refIdent << 4, ref: unsafe.Pointer(t)}
	if fields != nil {
		v.SetFields(fields)
	}
	return v
}

// ObjectBox is the payload of a KindObject value. It holds either a wrapped
// Value tree (ObjectVal - the asn1 library) or a library-native Go structure
// (NativeObjectVal - json / toml / yaml over their shared compact document
// tree, and xml's element tree, each many times smaller than the same document
// as Values). Either way the
// payload is immutable: library write surfaces return fresh handles, so copies
// of the Value share the box.
type ObjectBox struct {
	id     *Identity
	inner  Value
	native NativeObject
}

// NativeObject is a library-owned payload for an opaque object. It must be
// immutable (it is shared by every copy of the handle, across goroutines) and
// supplies the two operations the language performs on an opaque value
// without going through the library: equality (`==`) and display (`%v`, the
// REPL echo, convert.toString).
type NativeObject interface {
	// EqualNative reports whether other (a payload of the same object type)
	// holds an equal document.
	EqualNative(other NativeObject) bool
	// DisplayNative renders the payload for Display().
	DisplayNative() string
}

// ObjectVal wraps an inner value tree as an opaque, library-owned
// KindObject. ns/name identify the owning type; the language rejects
// operators / [index] / .field on it, so only that library's accessors reach
// into the wrapped tree.
func ObjectVal(ns, name string, inner Value) Value {
	return Value{Kind: KindObject, tag: refObj << 4, ref: unsafe.Pointer(&ObjectBox{id: InternIdentity(ns, "", name, ""), inner: inner})}
}

// NativeObjectVal wraps a library-native payload as an opaque KindObject.
func NativeObjectVal(ns, name string, native NativeObject) Value {
	return NativeObjectValOf(InternIdentity(ns, "", name, ""), native)
}

// AllocSizer is implemented by a native payload that knows how many bytes the
// builtin that made it allocated: the task allocation budget charges that for
// an opaque object (task.setAllocBudget), which it cannot measure otherwise.
// A persistent payload reports only what its operation built, not the parts
// it shares with the value it came from.
type AllocSizer interface {
	AllocBytes() int64
}

// NativeAllocBytes is the AllocBytes of v's native payload, 0 when v is not an
// opaque object or its payload does not report one.
func (v Value) NativeAllocBytes() int64 {
	if v.Kind != KindObject || v.Obj() == nil {
		return 0
	}
	if s, ok := v.Obj().native.(AllocSizer); ok {
		return s.AllocBytes()
	}
	return 0
}

// ObjectIdentity is the interned identity of the opaque object type ns.name,
// for NativeObjectValOf. A library that builds many values of one type looks
// it up once (InternIdentity's lookup boxes its key, an allocation per call).
func ObjectIdentity(ns, name string) *Identity {
	return InternIdentity(ns, "", name, "")
}

// NativeObjectValOf is NativeObjectVal with the type's identity already
// interned (ObjectIdentity).
func NativeObjectValOf(id *Identity, native NativeObject) Value {
	return Value{Kind: KindObject, tag: refObj << 4, ref: unsafe.Pointer(&ObjectBox{id: id, native: native})}
}

// AsObject unwraps a KindObject of the given ns/name, returning its inner
// tree. Reports false for any other value - including an object of that type
// whose payload is native (read that with AsNativeObject) - so a builtin can
// reject a wrong-typed argument cleanly.
func (v Value) AsObject(ns, name string) (Value, bool) {
	if v.Kind == KindObject && v.StructNS() == ns && v.StructName() == name {
		if v.Obj() == nil {
			return Null(), true
		}
		if v.Obj().native != nil {
			return Value{}, false
		}
		return v.Obj().inner, true
	}
	return Value{}, false
}

// AsNativeObject returns the native payload of a KindObject of the given
// ns/name, or false for any other value (including an uninitialised zero
// handle, which has no payload).
func (v Value) AsNativeObject(ns, name string) (NativeObject, bool) {
	if v.Kind == KindObject && v.StructNS() == ns && v.StructName() == name && v.Obj() != nil && v.Obj().native != nil {
		return v.Obj().native, true
	}
	return nil, false
}

// ObjectDisplayer renders an opaque object's inner tree for Display() (the
// REPL echo, `%v`, error messages). A library supplies one when it registers
// its object type; without one, Display falls back to the bare `<ns.name>`
// form.
type ObjectDisplayer func(inner Value) string

// objectDisplayers is keyed by "ns.name". It is package-level because
// Value.Display() has no Interpreter reference, and safe as shared state: the
// registered function is a stateless renderer that a library re-registers
// identically per interpreter. A sync.Map keeps registration (setup time) and
// lookup (possibly from spawn goroutines) race-free.
var objectDisplayers sync.Map

// RegisterObjectDisplayer records the renderer for an opaque object type.
func RegisterObjectDisplayer(ns, name string, d ObjectDisplayer) {
	if d != nil {
		objectDisplayers.Store(ns+"."+name, d)
	}
}

// objectDisplayer looks up the renderer for an opaque object type, or nil.
func objectDisplayer(ns, name string) ObjectDisplayer {
	if d, ok := objectDisplayers.Load(ns + "." + name); ok {
		return d.(ObjectDisplayer)
	}
	return nil
}

// ListVal constructs a list value with the given element type and data.
// The data slice is taken by reference; callers that need value-semantics
// guarantees (assignment, parameter binding) must call Value.Copy.
func ListVal(elemT types.Type, data []Value) Value {
	t := elemT
	v := Value{Kind: KindList}
	v.SetList(data)
	v.SetElemTyp(&t)
	return v
}

// GenericListVal constructs a list with no recorded element type: a typed
// binding validates it element by element (MatchesDeclared) and records the
// declared type then. The data slice is taken by reference.
func GenericListVal(data []Value) Value {
	v := Value{Kind: KindList}
	v.SetList(data)
	return v
}

// GenericMapVal constructs a map with no recorded key / value types (see
// GenericListVal). The entries slice is taken by reference.
func GenericMapVal(entries []MapEntry) Value {
	v := Value{Kind: KindMap}
	v.SetMap(entries)
	return v
}

// TaskVal wraps an existing TaskState in a Value of kind KindTask. The
// state pointer is shared - subsequent copies of this Value reference
// the same underlying task (see TaskState).
func TaskVal(elemT types.Type, state *TaskState) Value {
	t := elemT
	state.ElemTyp.Store(&t)
	return TaskHandleVal(state)
}

// ChannelVal wraps a ChannelState in a Value of kind KindChannel. The state
// pointer is shared, so copies of this Value refer to the same channel (values
// sent through it are copied). The element type is recorded onto the shared state
// by stampDeclaredType at the first typed binding, like a task.
func ChannelVal(state *ChannelState) Value {
	return Value{Kind: KindChannel, tag: refChan << 4, ref: unsafe.Pointer(state)}
}

// MapVal constructs a map value with the given key + value types and
// entries. Insertion order is whatever the entries slice expresses.
func MapVal(keyT, valT types.Type, entries []MapEntry) Value {
	// One allocation holds the descriptor and both types.
	d := &struct {
		mapDesc
		k, v types.Type
	}{k: keyT, v: valT}
	d.key, d.val = &d.k, &d.v
	v := Value{Kind: KindMap, tag: refMap << 4, ref: unsafe.Pointer(&d.mapDesc)}
	v.SetMap(entries)
	return v
}

// Copy returns a deep clone of v (kept as the public
// deep-copy alias). Libraries and other callers whose pattern is
// "Copy then mutate freely" (e.g. lists.shuffle, lists.reverse)
// keep working unchanged. Interpreter sites that can safely alias
// use Share; mutation sites use Ensure.
func (v Value) Copy() Value {
	return v.DeepCopy()
}

// DeepCopy recursively clones list elements, map entries, struct fields, and
// bytes so no backing slices / maps are shared with the source. It is the
// engine behind Copy() (every eager copy at a binding site) and behind
// snapshotForSpawn's value-semantics capture across goroutine boundaries.
func (v Value) DeepCopy() Value {
	out, _ := v.DeepCopyBytes()
	return out
}

// DeepCopyBytes is DeepCopy that also returns the bytes the copy allocated: one
// Value cell per list element and struct / enum field, two per map entry, and
// each bytes buffer, at every level. Strings are shared, so they count nothing.
func (v Value) DeepCopyBytes() (Value, int64) {
	var out Value
	n := int64(0)
	deepCopyInto(&out, &v, &n)
	return out, n
}

// deepCopyInto writes DeepCopy(*src) into *dst, which is the zero Value, and
// adds the bytes it allocates to *n (DeepCopyBytes). It
// recurses once per nesting level of the value, and it works through pointers,
// setting dst's fields one by one, so its frame holds no Value temporary: under
// TinyGo each Value literal or by-value result took its own stack slot (272
// bytes before the packed layout), and the by-value recursion (Copy with
// DeepCopy inlined, about 2.5 KB a call, two calls per struct-in-list level)
// let copying a few hundred levels of nested value, on top of a deep call
// chain, overrun jennifer-tiny's fixed stack and corrupt memory.
//
//go:noinline
func deepCopyInto(dst, src *Value, n *int64) {
	switch src.Kind {
	case KindList:
		in := src.List()
		out := make([]Value, len(in))
		*n += ValueCellBytes * int64(len(in))
		for i := range in {
			deepCopyInto(&out[i], &in[i], n)
		}
		dst.Kind = KindList
		dst.SetList(out)
		dst.ref = src.ref // the element type is shared
		dst.setRefTag(src.refTag())
		dst.Nest = src.Nest
	case KindMap:
		in := src.Map()
		out := make([]MapEntry, len(in))
		*n += ValueCellBytes * 2 * int64(len(in))
		for i := range in {
			deepCopyInto(&out[i].Key, &in[i].Key, n)
			deepCopyInto(&out[i].Value, &in[i].Value, n)
		}
		dst.Kind = KindMap
		dst.SetMap(out)
		dst.Nest = src.Nest
		// A deep copy owns a fresh backing, so give it a fresh index rather
		// than sharing the source's (which the length stamp would reject
		// anyway once the copies diverge). The copied keys equal the source's
		// at the same positions, so a usable source index is cloned instead of
		// re-encoding every key. One descriptor carries it and the shared key
		// / value types.
		var idx *MapIndex
		if src.MapIndexUsable() {
			idx = src.MapIndex().Clone()
		} else {
			idx = computeMapIndex(out)
		}
		if idx != nil || src.refTag() == refMap {
			dst.ref = unsafe.Pointer(&mapDesc{key: src.KeyTyp(), val: src.ValTyp(), idx: idx})
			dst.setRefTag(refMap)
		}
	case KindBytes:
		// same value-semantics as lists / maps - deep copy so the
		// callee can't surprise the caller by mutating a shared
		// underlying slice.
		out := make([]byte, len(src.Bytes()))
		copy(out, src.Bytes())
		*n += int64(len(out))
		dst.Kind = KindBytes
		dst.SetBytes(out)
	case KindTask:
		// tasks are the one exception to value-semantics. A task
		// represents a single underlying operation; copies of a `task
		// of T` Value share the same TaskState pointer so multiple
		// waiters see the same result and the observed bit is global to
		// the handle.
		*dst = *src
	case KindChannel:
		// channels are a shared-handle carve-out to value semantics, like tasks:
		// a copy (including the spawn snapshot's deep copy) shares the same
		// ChannelState pointer, so a spawn body and its parent operate on the one
		// channel. The no-shared-mutable-state guarantee is preserved by copying
		// the VALUES that pass through the channel (at the send site), not the
		// channel itself.
		*dst = *src
	case KindStruct, KindEnum:
		// deep copy fields so a struct passed into a method or returned from
		// it can't surprise its caller; an enum's variant payload likewise.
		out := make([]StructField, len(src.Fields()))
		for i := range src.Fields() {
			out[i].Name = src.Fields()[i].Name
			deepCopyInto(&out[i].Value, &src.Fields()[i].Value, n)
		}
		*n += ValueCellBytes * int64(len(out))
		dst.Kind = src.Kind
		dst.Nest = src.Nest
		dst.ref = src.ref // the interned identity is shared
		dst.setRefTag(src.refTag())
		dst.SetFields(out)
	case KindObject:
		// The wrapped payload is immutable - the library write surface returns
		// fresh handles, nothing mutates the tree in place - so share the Obj
		// pointer instead of deep-copying the whole document at every bind.
		// Aliasing is unobservable, and a large decoded document is not
		// multiplied into every call / assignment.
		*dst = *src
	default:
		*dst = *src
	}
}

// ZeroFor returns the zero value for a declared types.Type. Used when a
// variable is defined without an `init` clause. For lists and maps the
// zero value is an *empty* container of the declared element / key+value
// type, not null - that matches the spec's "zero value of the declared
// type" rule and keeps `len($xs)` immediately well-defined.
func ZeroFor(t types.Type) Value {
	switch t.Kind {
	case types.TypeInt:
		return IntVal(0)
	case types.TypeFloat:
		return FloatVal(0)
	case types.TypeString:
		return StringVal("")
	case types.TypeBool:
		return BoolVal(false)
	case types.TypeNull:
		return Null()
	case types.TypeBytes:
		return BytesVal([]byte{})
	case types.TypeStruct:
		// a zero struct is constructed by the interpreter when it
		// has access to the StructDef registry. ZeroFor only sees the
		// type name (Type.StructName), not the field list, so it returns
		// a struct with empty Fields here; execDefine routes uninitialised
		// struct declarations through a dedicated path that consults the
		// interpreter's struct table.
		return StructVal(t.StructName, nil)
	case types.TypeList:
		var et types.Type
		if t.Element != nil {
			et = *t.Element
		}
		return ListVal(et, []Value{})
	case types.TypeMap:
		var kt, vt types.Type
		if t.KeyType != nil {
			kt = *t.KeyType
		}
		if t.ValType != nil {
			vt = *t.ValType
		}
		return MapVal(kt, vt, []MapEntry{})
	case types.TypeFunc:
		// The zero function value is a null handle - calling it is a positioned
		// runtime error until it is assigned a real method.
		return FuncVal(nil)
	}
	return Null()
}

// Display formats the value the way `printf` should render it.
func (v Value) Display() string {
	var b strings.Builder
	v.DisplayTo(&b, false)
	return b.String()
}

// DisplayTo writes v's representation into b. One shared builder is threaded
// through the whole tree, so a leaf is written once - not re-materialised and
// re-copied at every enclosing level (a string returned per child would be
// O(depth x size)). `quoted` quotes a string value (the element form,
// so `[1, "2", 3]` is unambiguous); container children always recurse quoted.
func (v Value) DisplayTo(b *strings.Builder, quoted bool) {
	switch v.Kind {
	case KindNull:
		b.WriteString("null")
	case KindInt:
		b.WriteString(strconv.FormatInt(v.Int(), 10))
	case KindFloat:
		b.WriteString(DisplayFloat(v.Float()))
	case KindString:
		if quoted {
			b.WriteString(strconv.Quote(v.Str()))
		} else {
			b.WriteString(v.Str())
		}
	case KindBool:
		if v.Bool() {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case KindList:
		b.WriteByte('[')
		for i := range v.List() {
			if i > 0 {
				b.WriteString(", ")
			}
			v.List()[i].DisplayTo(b, true)
		}
		b.WriteByte(']')
	case KindMap:
		b.WriteByte('{')
		for i := range v.Map() {
			if i > 0 {
				b.WriteString(", ")
			}
			v.Map()[i].Key.DisplayTo(b, true)
			b.WriteString(": ")
			v.Map()[i].Value.DisplayTo(b, true)
		}
		b.WriteByte('}')
	case KindBytes:
		// bytes display as hex pairs separated by spaces, wrapped
		// in `bytes[...]`. Picked over a string-decoded form because
		// bytes are explicitly not assumed to be valid UTF-8 - the
		// hex form is unambiguous and round-trippable in `%v` output.
		b.WriteString("bytes[")
		for i, by := range v.Bytes() {
			if i > 0 {
				b.WriteByte(' ')
			}
			const hex = "0123456789abcdef"
			b.WriteByte(hex[by>>4])
			b.WriteByte(hex[by&0x0f])
		}
		b.WriteByte(']')
	case KindStruct:
		// struct display reuses the literal-shaped form so a
		// printed value reads as the source code the user would write
		// to reproduce it. `Name{field: value, ...}` for non-empty
		// fields; `Name{}` for empty.
		// MatchPayloadNS is an internal tag on a match-bound variant payload; it
		// is not a user-visible namespace, so render just `Variant{...}`.
		if v.StructNS() != "" && v.StructNS() != MatchPayloadNS {
			b.WriteString(v.StructNS())
			b.WriteByte('.')
		}
		b.WriteString(v.StructName())
		b.WriteByte('{')
		for i := range v.Fields() {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(v.Fields()[i].Name)
			b.WriteString(": ")
			v.Fields()[i].Value.DisplayTo(b, true)
		}
		b.WriteByte('}')
	case KindEnum:
		// enum display reproduces the construction syntax:
		// `[NS.]Enum.Variant` for a payload-less variant, and
		// `[NS.]Enum.Variant{field: value, ...}` for a payloaded one.
		if v.StructNS() != "" {
			b.WriteString(v.StructNS())
			b.WriteByte('.')
		}
		b.WriteString(v.StructName())
		b.WriteByte('.')
		b.WriteString(v.Variant())
		if len(v.Fields()) > 0 {
			b.WriteByte('{')
			for i := range v.Fields() {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(v.Fields()[i].Name)
				b.WriteString(": ")
				v.Fields()[i].Value.DisplayTo(b, true)
			}
			b.WriteByte('}')
		}
	case KindTask:
		// tasks are opaque handles - the display form just
		// labels the task as pending or done, without exposing the
		// captured frame or the result (which printf already covers
		// via task.wait + a primitive print).
		switch {
		case v.Task() == nil:
			b.WriteString("task<?>")
		case !v.Task().IsDone():
			b.WriteString("task<pending>")
		case v.Task().Err != nil:
			b.WriteString("task<error>")
		default:
			b.WriteString("task<done>")
		}
	case KindObject:
		// opaque - the payload is reachable only through the owning
		// library's accessors, but a library may register a displayer so
		// `$v` at the REPL and `%v` show its content instead of the bare
		// type name.
		if v.Obj() != nil && v.Obj().native != nil {
			b.WriteString(v.Obj().native.DisplayNative())
			return
		}
		if d := objectDisplayer(v.StructNS(), v.StructName()); d != nil {
			inner := Null()
			if v.Obj() != nil {
				inner = v.Obj().inner
			}
			b.WriteString(d(inner))
			return
		}
		b.WriteString("<" + v.StructNS() + "." + v.StructName() + ">")
	case KindFunc:
		// A function value is opaque; display the referenced method name so a
		// printed value is recognizable (`<func greet>`), or `<func null>` for the
		// uninitialized zero.
		if _, name := v.BuiltinFn(); name != "" {
			b.WriteString("<func " + name + ">")
		} else if v.Fn() == nil {
			b.WriteString("<func null>")
		} else {
			b.WriteString("<func " + v.Fn().FuncName() + ">")
		}
	case KindChannel:
		// A channel is an opaque handle; label it open / closed rather than
		// exposing the buffered contents.
		switch {
		case v.Chan() == nil:
			b.WriteString("channel<?>")
		case v.Chan().IsClosed():
			b.WriteString("channel<closed>")
		default:
			b.WriteString("channel<open>")
		}
	default:
		b.WriteString("<unknown>")
	}
}

// MatchesDeclared reports whether v's runtime kind matches a declared
// types.Type. For lists and maps the inner types are compared too -
// `list of int` does not accept a value built as `list of string`. Empty
// containers with the right shape pass.
// ShallowType is the type of v as far as v itself records it: the kind, a
// struct's or enum's identity, and the element / key / value types a
// collection carries (nil, which matches any, when it carries none). It types a
// binding that has no declared type of its own: the variable of a for-each over
// an untyped collection, the catch variable of a value that is not an Error.
func ShallowType(v Value) types.Type {
	switch v.Kind {
	case KindInt:
		return types.PrimitiveType(types.TypeInt)
	case KindFloat:
		return types.PrimitiveType(types.TypeFloat)
	case KindString:
		return types.PrimitiveType(types.TypeString)
	case KindBool:
		return types.PrimitiveType(types.TypeBool)
	case KindNull:
		return types.PrimitiveType(types.TypeNull)
	case KindBytes:
		return types.PrimitiveType(types.TypeBytes)
	case KindList:
		return types.Type{Kind: types.TypeList, Element: v.ElemTyp()}
	case KindMap:
		return types.Type{Kind: types.TypeMap, KeyType: v.KeyTyp(), ValType: v.ValTyp()}
	case KindStruct, KindObject, KindEnum:
		return types.Type{Kind: types.TypeStruct, StructName: v.StructName(), StructNS: v.StructNS(), ModPath: v.ModPath()}
	case KindTask:
		return types.Type{Kind: types.TypeTask}
	case KindChannel:
		return types.Type{Kind: types.TypeChannel}
	case KindFunc:
		return types.Type{Kind: types.TypeFunc}
	}
	return types.Type{}
}

func (v Value) MatchesDeclared(t types.Type) bool {
	switch t.Kind {
	case types.TypeInt:
		return v.Kind == KindInt
	case types.TypeFloat:
		return v.Kind == KindFloat
	case types.TypeString:
		return v.Kind == KindString
	case types.TypeBool:
		return v.Kind == KindBool
	case types.TypeNull:
		return v.Kind == KindNull
	case types.TypeBytes:
		return v.Kind == KindBytes
	case types.TypeStruct:
		// struct types match by (namespace, name). This also covers the
		// opaque KindObject types (json.Value): they register like a
		// namespaced struct for parsing / declaration and carry the same
		// ns+name, but their runtime kind is KindObject. An enum type name is
		// parsed as a TypeStruct too (the parser cannot tell a struct name from
		// an enum name after `as`); a KindEnum value carries its enum type in
		// StructName, so the same (name, ns, modPath) identity check binds it.
		return (v.Kind == KindStruct || v.Kind == KindObject || v.Kind == KindEnum) && v.StructName() == t.StructName && v.StructNS() == t.StructNS && v.ModPath() == t.ModPath
	case types.TypeList:
		if v.Kind != KindList {
			return false
		}
		// A value with a recorded element type compares by that type. A generic
		// value - one with no recorded element type, i.e. a fresh literal or a
		// json.decode result - is validated element by element against the
		// declared type, so a heterogeneous or mismatched collection can't slip
		// past a typed binding. An empty list matches any list type either way.
		if v.ElemTyp() != nil {
			return t.Element == nil || t.Element.Equal(*v.ElemTyp())
		}
		for _, e := range v.List() {
			if t.Element != nil && !e.MatchesDeclared(*t.Element) {
				return false
			}
		}
		return true
	case types.TypeMap:
		if v.Kind != KindMap {
			return false
		}
		// Recorded key+value types compare directly; a generic map - no recorded
		// value type, i.e. a literal or a json.decode result - is validated entry
		// by entry against the declared key/value types. An empty map matches any
		// map type either way.
		if v.KeyTyp() != nil && v.ValTyp() != nil {
			return (t.KeyType == nil || t.KeyType.Equal(*v.KeyTyp())) &&
				(t.ValType == nil || t.ValType.Equal(*v.ValTyp()))
		}
		for _, e := range v.Map() {
			if t.KeyType != nil && !e.Key.MatchesDeclared(*t.KeyType) {
				return false
			}
			if t.ValType != nil && !e.Value.MatchesDeclared(*t.ValType) {
				return false
			}
		}
		return true
	case types.TypeTask:
		// `task of T` matches a Value of KindTask whose recorded
		// element type equals T. A task value without a recorded element
		// type (shouldn't happen post-construction, but defensive) is
		// considered compatible with any task type.
		if v.Kind != KindTask {
			return false
		}
		var et *types.Type
		if v.Task() != nil {
			et = v.Task().ElemTyp.Load()
		}
		if t.Element == nil || et == nil {
			return true
		}
		return t.Element.Equal(*et)
	case types.TypeChannel:
		// `channel of T` matches a KindChannel whose recorded element type equals
		// T. A channel without a recorded element type (a fresh channel.make result
		// before its first typed binding) is compatible with any channel type, so
		// the binding stamps T via stampDeclaredType.
		if v.Kind != KindChannel {
			return false
		}
		var et *types.Type
		if v.Chan() != nil {
			et = v.Chan().ElemTyp.Load()
		}
		if t.Element == nil || et == nil {
			return true
		}
		return t.Element.Equal(*et)
	case types.TypeFunc:
		// Any function value matches the untyped `func` slot. A signature slot
		// (`func(string) as bool`) also refuses a user function whose declared
		// parameters or result cannot fit it, so a mismatch fails at the binding,
		// not at the first call. A builtin, a function without a declared result
		// and the null zero are checked at each call through the binding.
		if v.Kind != KindFunc {
			return false
		}
		return t.Sig == nil || FuncFitsSig(v, t.Sig)
	}
	return false
}

// FuncFitsSig reports whether the user function a func value holds can be
// called through signature sig: the same number of parameters, each declared
// parameter accepting every value of the signature's type, and, when both
// declare one, a result the signature's result accepts. A signature with an
// optional last parameter needs a function that declares it optional too (a
// call through it may leave the argument out); a function with an optional
// last parameter also fits the signature without it. A variadic one works the
// same way: a signature with it needs it in the function, a function with it
// fits every fixed signature it can take the arguments of. True for a builtin and
// the null func, whose signature is not known here.
func FuncFitsSig(v Value, sig *types.FuncSig) bool {
	m := v.Fn()
	if m == nil {
		return true
	}
	a := funcArity(m)
	param, res := m.FuncParamType, m.FuncResult()
	if tps := m.FuncTypeParams(); tps != nil {
		// A generic function fits when the signature's parameter types bind its
		// type parameters and it accepts them so bound.
		b := types.NewBinding(tps)
		if !types.SigFits(a, param, sig, func(p, slot types.Type) bool { b.Infer(p, slot); return true }) {
			return false
		}
		if b.Unbound() >= 0 {
			return false
		}
		for k, tp := range tps {
			if !tp.Constraint.Allows(b.Types[k]) {
				return false
			}
		}
		param = func(k int) types.Type { return b.Subst(m.FuncParamType(k)) }
		if res != nil {
			rt := b.Subst(*res)
			res = &rt
		}
	}
	if !types.SigFits(a, param, sig, typeAccepts) {
		return false
	}
	if sig.Result != nil && res != nil {
		return typeAccepts(*sig.Result, *res)
	}
	return true
}

func funcArity(m Func) types.Arity {
	return types.Arity{N: m.FuncParamCount(), Optional: m.FuncOptional(), Variadic: m.FuncVariadic()}
}

// typeAccepts reports whether every value of type narrow fits type wide: the
// same type, or a plain `func` slot taking any function type.
func typeAccepts(wide, narrow types.Type) bool {
	if wide.Kind == types.TypeFunc && narrow.Kind == types.TypeFunc {
		if wide.Sig == nil {
			return true
		}
		if narrow.Sig == nil || !types.SigFits(narrow.Sig.Arity(), func(k int) types.Type { return narrow.Sig.Params[k] }, wide.Sig, typeAccepts) {
			return false
		}
		if wide.Sig.Result == nil {
			return true
		}
		return narrow.Sig.Result != nil && typeAccepts(*wide.Sig.Result, *narrow.Sig.Result)
	}
	return wide.Equal(narrow)
}

// AsFloat returns the value as float64 if it's int or float; ok=false otherwise.
// Used by arithmetic and comparison to implement int->float promotion.
func (v Value) AsFloat() (float64, bool) {
	switch v.Kind {
	case KindInt:
		return float64(v.Int()), true
	case KindFloat:
		return v.Float(), true
	}
	return 0, false
}

// IsNumeric reports whether v is an int or float.
func (v Value) IsNumeric() bool {
	return v.Kind == KindInt || v.Kind == KindFloat
}

// Equal implements Jennifer's `==` semantics. Same-kind: deep equal. Mixed
// int/float: compared exactly (not via a lossy float promotion). A func value
// equals null when it is the uninitialized zero. Any other cross-kind pairing
// is not equal. Lists and maps recurse.
func (v Value) Equal(o Value) bool {
	// The uninitialized func (`def f as func;`) holds no method, so it is
	// null: `$f == null` tests whether a callback was set.
	if v.Kind == KindNull && o.Kind == KindFunc {
		return o.IsNullFunc()
	}
	if v.Kind == KindFunc && o.Kind == KindNull {
		return v.IsNullFunc()
	}
	if v.Kind == o.Kind {
		switch v.Kind {
		case KindNull:
			return true
		case KindInt:
			return v.Int() == o.Int()
		case KindFloat:
			return v.Float() == o.Float()
		case KindString:
			return v.Str() == o.Str()
		case KindBool:
			return v.Bool() == o.Bool()
		case KindBytes:
			if len(v.Bytes()) != len(o.Bytes()) {
				return false
			}
			for i := range v.Bytes() {
				if v.Bytes()[i] != o.Bytes()[i] {
					return false
				}
			}
			return true
		case KindStruct:
			// structs compare equal if they have the
			// same (namespace, name) and every field's value matches in
			// declaration order. The namespace tag keeps a library
			// `os.Result` distinct from a user-defined `Result`.
			if !sameType(v, o) { // interned: one pointer comparison
				return false
			}
			if len(v.Fields()) != len(o.Fields()) {
				return false
			}
			for i := range v.Fields() {
				if v.Fields()[i].Name != o.Fields()[i].Name {
					return false
				}
				if !v.Fields()[i].Value.Equal(o.Fields()[i].Value) {
					return false
				}
			}
			return true
		case KindEnum:
			// enums compare equal when they are the same type (ns, name,
			// modPath), the same variant, and every payload field matches.
			if !sameType(v, o) { // the identity includes the variant
				return false
			}
			if len(v.Fields()) != len(o.Fields()) {
				return false
			}
			for i := range v.Fields() {
				if v.Fields()[i].Name != o.Fields()[i].Name {
					return false
				}
				if !v.Fields()[i].Value.Equal(o.Fields()[i].Value) {
					return false
				}
			}
			return true
		case KindFunc:
			// A func value is an immutable handle to a top-level method; two are
			// equal when they reference the same method (copies share the pointer).
			// FnHome follows Fn (a method has one defining interpreter), so Fn
			// identity is sufficient. A builtin value compares by its name.
			_, vb := v.BuiltinFn()
			_, ob := o.BuiltinFn()
			return v.Fn() == o.Fn() && vb == ob
		case KindTask:
			// task / channel handles are shared by pointer across copies, so
			// identity is the natural equality - a copy equals its original.
			return v.Task() == o.Task()
		case KindChannel:
			return v.Chan() == o.Chan()
		case KindObject:
			// Opaque library handle (json.Value, ...): equal when the same type
			// and the wrapped tree compares equal, so copies and independently
			// decoded-but-identical documents are equal (not the old
			// silently-false-even-with-itself). The inner Obj is plain Values.
			if !sameType(v, o) {
				return false
			}
			if v.Obj() == nil || o.Obj() == nil {
				return v.Obj() == o.Obj()
			}
			if v.Obj() == o.Obj() {
				return true
			}
			if v.Obj().native != nil || o.Obj().native != nil {
				return v.Obj().native != nil && o.Obj().native != nil && v.Obj().native.EqualNative(o.Obj().native)
			}
			return v.Obj().inner.Equal(o.Obj().inner)
		case KindList:
			if len(v.List()) != len(o.List()) {
				return false
			}
			for i := range v.List() {
				if !v.List()[i].Equal(o.List()[i]) {
					return false
				}
			}
			return true
		case KindMap:
			// Maps compare equal if they hold the same key->value mapping;
			// insertion order is *not* considered semantically significant
			// for equality (it only matters for iteration order).
			if len(v.Map()) != len(o.Map()) {
				return false
			}
			// Fast path: index o's keys. Requires o's keys hashable and
			// unique (the normal case - duplicate map literals are
			// rejected); each v entry must then hit a distinct o entry with
			// an equal value. O(n) instead of O(n*m).
			oIdx := NewMapIndex(len(o.Map()))
			indexable := true
			for i := range o.Map() {
				enc, ok := MapKeyEncode(o.Map()[i].Key)
				if !ok {
					indexable = false
					break
				}
				if _, dup := oIdx.Get(enc); dup {
					indexable = false
					break
				}
				oIdx.Set(enc, i)
			}
			if indexable {
				seen := make([]bool, len(o.Map()))
				for _, a := range v.Map() {
					enc, ok := MapKeyEncode(a.Key)
					if !ok {
						// A non-hashable (compound) key cannot equal any of
						// o's hashable scalar keys.
						return false
					}
					pos, ok := oIdx.Get(enc)
					if !ok || seen[pos] || !a.Value.Equal(o.Map()[pos].Value) {
						return false
					}
					seen[pos] = true
				}
				return true
			}
			// Degenerate maps (duplicate or non-hashable keys): a one-way
			// containment check plus the length test is fooled by duplicates
			// ({a,a} vs {a,b}), so check containment in BOTH directions.
			for _, a := range v.Map() {
				if !mapContainsEntry(o, a) {
					return false
				}
			}
			for _, b := range o.Map() {
				if !mapContainsEntry(v, b) {
					return false
				}
			}
			return true
		}
	}
	// Cross-kind int/float: compare exactly. Promoting the int to float64
	// loses precision above 2^53, so e.g.
	// 9007199254740993 == 9007199254740992.0 would report true.
	if v.Kind == KindInt && o.Kind == KindFloat {
		return CompareIntFloat(v.Int(), o.Float()) == 0
	}
	if v.Kind == KindFloat && o.Kind == KindInt {
		return CompareIntFloat(o.Int(), v.Float()) == 0
	}
	return false
}

// isNaN reports whether f is a NaN, without importing "math" (kept out of this
// file for TinyGo binary size, like the overflow helpers). NaN is the only value
// that is not equal to itself.
func IsNaN(f float64) bool { return f != f }

// mapContainsEntry reports whether m holds an entry with an equal key AND an
// equal value. Linear; only used by Equal's degenerate-map fallback.
func mapContainsEntry(m Value, e MapEntry) bool {
	for i := range m.Map() {
		if m.Map()[i].Key.Equal(e.Key) && m.Map()[i].Value.Equal(e.Value) {
			return true
		}
	}
	return false
}

// CompareIntFloat returns the sign of (n - f) exactly: -1 if n < f, 0 if equal,
// +1 if n > f. It avoids converting n to float64 (lossy above 2^53).
//
// NaN is unordered: it is never equal to, less than, or greater than any integer.
// A 3-way sign cannot express "unordered", so callers handle it: Value.Equal reads
// only `== 0` (so any non-zero return means "not equal", which is correct for
// NaN), and evalComparison pre-checks NaN before the ordering path. The guard here
// is what makes that safe - without it, `int64(NaN)` truncates (to MinInt64 on
// amd64) and a NaN would compare as an ordinary integer.
func CompareIntFloat(n int64, f float64) int {
	if IsNaN(f) {
		return 1 // "not equal / unordered"; ordering callers pre-check NaN
	}
	// f beyond the int64 range decides by magnitude alone.
	if f >= 9223372036854775808.0 { // >= 2^63, above MaxInt64
		return -1
	}
	if f < -9223372036854775808.0 { // < -2^63
		return 1
	}
	// f is now within (-2^63, 2^63), so int64(f) truncates it exactly.
	tf := int64(f)
	if n < tf {
		return -1
	}
	if n > tf {
		return 1
	}
	// Integer parts match; the fractional part of f (if any) breaks the tie.
	// float64(tf) is exact here: |tf| <= 2^53 makes it representable, and a
	// larger f has no fractional part (it is already integral).
	frac := f - float64(tf)
	if frac > 0 {
		return -1
	}
	if frac < 0 {
		return 1
	}
	return 0
}

// TypeLabel names v's type the way a declaration would spell it: the
// struct, enum or opaque-object name (namespaced when it comes from a library or
// module), `list of T` / `map of K to V` when the element types are recorded,
// else the bare kind. Used by the allocation report and by type-mismatch
// messages, where the kind alone (`got enum`) does not say which enum.
func TypeLabel(v Value) string {
	switch v.Kind {
	case KindStruct, KindEnum, KindObject:
		if v.StructNS() != "" {
			return v.StructNS() + "." + v.StructName()
		}
		if v.StructName() != "" {
			return v.StructName()
		}
	case KindList:
		if v.ElemTyp() != nil {
			return "list of " + v.ElemTyp().String()
		}
	case KindMap:
		if v.KeyTyp() != nil && v.ValTyp() != nil {
			return "map of " + v.KeyTyp().String() + " to " + v.ValTyp().String()
		}
	case KindFunc:
		// A user function names its declared signature (`func g(int) as
		// bool`), so a binding that refuses it says why.
		if m := v.Fn(); m != nil {
			sig := types.FuncSig{Params: make([]types.Type, m.FuncParamCount()), Result: m.FuncResult(), Optional: m.FuncOptional(), Variadic: m.FuncVariadic()}
			for k := range sig.Params {
				sig.Params[k] = m.FuncParamType(k)
			}
			return "func " + m.FuncName() + strings.TrimPrefix(types.Type{Kind: types.TypeFunc, Sig: &sig}.String(), "func")
		}
	}
	return v.Kind.String()
}
