// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

// maxTrackedNames bounds the names a NameTable numbers, and so a NameSet's size
// (512 bytes). The call-graph analyses keep one set per function: without a
// bound, a generated program with as many globals as functions takes memory
// quadratic in its size.
const maxTrackedNames = 4096

// NameTable numbers the variable names an analysis over the call graph tracks,
// so its per-function sets are bitsets (NameSet) and not maps.
type NameTable struct{ ids map[string]int }

// NewNameTable returns an empty table.
func NewNameTable() *NameTable { return &NameTable{ids: map[string]int{}} }

// Track numbers name. False means the table is full: the caller must then
// assume the worst wherever name occurs.
func (t *NameTable) Track(name string) bool {
	if _, ok := t.ids[name]; ok {
		return true
	}
	if len(t.ids) >= maxTrackedNames {
		return false
	}
	t.ids[name] = len(t.ids)
	return true
}

// NameSet is a set of a NameTable's names. The zero value is empty.
type NameSet struct{ bits []uint64 }

// Add puts a tracked name into s; a name t does not track is ignored.
func (s *NameSet) Add(t *NameTable, name string) {
	id, ok := t.ids[name]
	if !ok {
		return
	}
	s.grow(id/64 + 1)
	s.bits[id/64] |= 1 << (id % 64)
}

// Has reports whether s holds name.
func (s *NameSet) Has(t *NameTable, name string) bool {
	id, ok := t.ids[name]
	return ok && id/64 < len(s.bits) && s.bits[id/64]&(1<<(id%64)) != 0
}

// Union adds o's names to s and reports whether s grew.
func (s *NameSet) Union(o *NameSet) bool {
	s.grow(len(o.bits))
	grew := false
	for k, w := range o.bits {
		if w&^s.bits[k] != 0 {
			s.bits[k] |= w
			grew = true
		}
	}
	return grew
}

func (s *NameSet) grow(words int) {
	if words > len(s.bits) {
		s.bits = append(s.bits, make([]uint64, words-len(s.bits))...)
	}
}
