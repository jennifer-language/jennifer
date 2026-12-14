// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import "maps"

// MapIndex is a map value's key index: the position in the entries of each
// scalar key (see MapKeyEncode). It is split by key kind so each part is a Go
// map with a fast hashing path: string keys in str, int keys (and the floats
// that equal an int) in num, and the rare rest (other floats, bool, null) in
// rest. A lookup or an insert allocates nothing beyond the Go map's own growth.
// The parts are made on first use; hint sizes the first one.
type MapIndex struct {
	str  map[string]int
	num  map[uint64]int
	rest map[MapKey]int
	hint int
}

// NewMapIndex returns an empty index sized for about hint keys.
func NewMapIndex(hint int) *MapIndex {
	return &MapIndex{hint: hint}
}

// Len returns the number of keys in the index.
func (x *MapIndex) Len() int {
	if x == nil {
		return 0
	}
	return len(x.str) + len(x.num) + len(x.rest)
}

// Get returns the position recorded for k.
func (x *MapIndex) Get(k MapKey) (int, bool) {
	if x == nil {
		return 0, false
	}
	var pos int
	var ok bool
	switch k.kind {
	case mapKeyString:
		pos, ok = x.str[k.s]
	case mapKeyInt:
		pos, ok = x.num[k.n]
	default:
		pos, ok = x.rest[k]
	}
	return pos, ok
}

// Set records pos as k's position.
func (x *MapIndex) Set(k MapKey, pos int) {
	switch k.kind {
	case mapKeyString:
		if x.str == nil {
			x.str = make(map[string]int, x.takeHint())
		}
		x.str[k.s] = pos
	case mapKeyInt:
		if x.num == nil {
			x.num = make(map[uint64]int, x.takeHint())
		}
		x.num[k.n] = pos
	default:
		if x.rest == nil {
			x.rest = make(map[MapKey]int, x.takeHint())
		}
		x.rest[k] = pos
	}
}

// takeHint returns the size hint once: the first part made gets it, a later
// one (a map mixing key kinds) starts small.
func (x *MapIndex) takeHint() int {
	h := x.hint
	x.hint = 0
	return h
}

// Clone returns an independent copy of the index (nil for nil).
func (x *MapIndex) Clone() *MapIndex {
	if x == nil {
		return nil
	}
	return &MapIndex{str: maps.Clone(x.str), num: maps.Clone(x.num), rest: maps.Clone(x.rest)}
}
