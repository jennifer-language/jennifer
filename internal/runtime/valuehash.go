// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"encoding/binary"
	"math/bits"
	"math/rand/v2"
	"unsafe"
)

// Hasher builds the structural hash of a Value (HashInto): two values that are
// Equal hash alike under one seed. It is seeded per use, so input cannot be
// chosen to collide. (hash/maphash does not build with TinyGo.)
type Hasher struct {
	state, mul, add uint64
}

// NewHasher returns a hasher with a random seed. Copy it to hash several
// values under the same seed.
func NewHasher() Hasher {
	return Hasher{state: rand.Uint64(), mul: rand.Uint64() | 1, add: rand.Uint64()}
}

// Sum returns the hash of what was written so far.
func (h *Hasher) Sum() uint64 { return h.state }

// Word adds one 64-bit word.
func (h *Hasher) Word(w uint64) {
	hi, lo := bits.Mul64(h.state^w, h.mul)
	h.state = bits.RotateLeft64(hi^lo, 23) + h.add
}

// Str adds a string and its length.
func (h *Hasher) Str(s string) {
	h.Word(uint64(len(s)))
	for len(s) >= 8 {
		h.Word(uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
			uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56)
		s = s[8:]
	}
	if s != "" {
		var tail [8]byte
		copy(tail[:], s)
		h.Word(binary.LittleEndian.Uint64(tail[:]))
	}
}

// NativeHasher is implemented by a native payload whose EqualNative has a
// matching hash. Without it every object of the type hashes alike.
type NativeHasher interface {
	// HashNative adds the payload to h; equal payloads must add the same.
	HashNative(h *Hasher)
}

// HashInto adds v to h, in step with Value.Equal: an int and the equal float
// add the same, a map's entries count in any order, a null func is null.
func HashInto(h *Hasher, v Value) {
	if k, ok := MapKeyEncode(v); ok {
		h.Word(uint64(k.kind))
		if k.kind == mapKeyString {
			h.Str(k.s)
		} else {
			h.Word(k.n)
		}
		return
	}
	if v.IsNullFunc() {
		HashInto(h, Null())
		return
	}
	// The tags of the compound kinds follow those of MapKey.
	h.Word(uint64(mapKeyNull) + 1 + uint64(v.Kind))
	switch v.Kind {
	case KindBytes:
		b := v.Bytes()
		h.Str(unsafe.String(unsafe.SliceData(b), len(b)))
	case KindList:
		h.Word(uint64(len(v.List())))
		for i := range v.List() {
			HashInto(h, v.List()[i])
		}
	case KindMap:
		h.Word(uint64(len(v.Map())))
		// A degenerate map (duplicate keys) compares by containment, not entry
		// by entry, so only the count goes in.
		if !v.MapIndexUsable() && computeMapIndex(v.Map()) == nil {
			return
		}
		var sum uint64
		for _, e := range v.Map() {
			sub := *h
			HashInto(&sub, e.Key)
			HashInto(&sub, e.Value)
			sum += sub.state
		}
		h.Word(sum)
	case KindStruct, KindEnum:
		h.Str(v.StructName())
		h.Str(v.Variant())
		for i := range v.Fields() {
			HashInto(h, v.Fields()[i].Value)
		}
	case KindTask:
		h.Word(uint64(uintptr(unsafe.Pointer(v.Task()))))
	case KindChannel:
		h.Word(uint64(uintptr(unsafe.Pointer(v.Chan()))))
	case KindObject:
		h.Str(v.StructNS())
		box := v.Obj()
		if box == nil {
			return
		}
		if n, ok := box.native.(NativeHasher); ok {
			n.HashNative(h)
		} else if box.native == nil {
			HashInto(h, box.inner)
		}
	}
}
