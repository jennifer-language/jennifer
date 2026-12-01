// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package graphemes splits text into extended grapheme clusters, the
// user-perceived characters of Unicode UAX #29 (M30.19): "é" written as e +
// U+0301, a flag, a skin-toned or ZWJ emoji sequence and a Hangul syllable
// built from jamo are each one cluster. The break properties are a table
// generated from the Unicode data files of one version (gen.go, table.go).
package graphemes

//go:generate go run gen.go

import "unicode/utf8"

// The break property of a rune: the low four bits.
const (
	other = iota
	cr
	lf
	control
	extend
	zwj
	regionalIndicator
	prepend
	spacingMark
	hangulL
	hangulV
	hangulT
	hangulLV
	hangulLVT
)

// The other bits of a property byte.
const (
	extPict       = 0x10 // Extended_Pictographic
	incbMask      = 0x60 // Indic_Conjunct_Break
	incbConsonant = 0x20
	incbLinker    = 0x40
	incbExtend    = 0x60
)

// prop is the property byte of r (0 for a rune the table does not list).
func prop(r rune) uint8 {
	lo, hi := 0, len(rangeLo)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if uint32(r) > rangeHi[m] {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo < len(rangeLo) && uint32(r) >= rangeLo[lo] {
		return rangeVal[lo]
	}
	return 0
}

// Split returns the extended grapheme clusters of s, in order. A byte that is
// not valid UTF-8 counts as U+FFFD for the rules (Jennifer strings are valid
// UTF-8, so only a Go caller can hand one in).
func Split(s string) []string {
	var out []string
	Each(s, func(cluster string) bool {
		out = append(out, cluster)
		return true
	})
	return out
}

// Count returns the number of extended grapheme clusters in s.
func Count(s string) int {
	n := 0
	Each(s, func(string) bool {
		n++
		return true
	})
	return n
}

// Each calls fn with each cluster of s until fn returns false.
func Each(s string, fn func(cluster string) bool) {
	if s == "" {
		return
	}
	var st state
	r, size := utf8.DecodeRuneInString(s)
	prev := prop(r)
	st.advance(prev)
	start := 0
	for i := size; i < len(s); {
		r, size = utf8.DecodeRuneInString(s[i:])
		cur := prop(r)
		if st.breaks(prev, cur) {
			if !fn(s[start:i]) {
				return
			}
			start = i
			st = state{}
		}
		st.advance(cur)
		prev = cur
		i += size
	}
	fn(s[start:])
}

// state is what the rules that look past the previous rune need, kept for
// the cluster being built.
type state struct {
	// pict: the runes since an Extended_Pictographic are Extend*; pictZWJ:
	// and then one ZWJ, just read (GB11).
	pict, pictZWJ bool
	// ri is the number of Regional_Indicators just read in a row (GB12, GB13).
	ri int
	// conjunct is 1 after an InCB Consonant followed by InCB Extend or Linker
	// runes only, 2 once a Linker was among them (GB9c).
	conjunct int
}

// advance takes in the property of the rune just read.
func (st *state) advance(p uint8) {
	gb := p & 0x0F
	switch {
	case p&extPict != 0:
		st.pict, st.pictZWJ = true, false
	case gb == extend && st.pict:
		st.pictZWJ = false
	case gb == zwj && st.pict:
		st.pict, st.pictZWJ = false, true
	default:
		st.pict, st.pictZWJ = false, false
	}
	if gb == regionalIndicator {
		st.ri++
	} else {
		st.ri = 0
	}
	switch p & incbMask {
	case incbConsonant:
		st.conjunct = 1
	case incbLinker:
		if st.conjunct > 0 {
			st.conjunct = 2
		}
	case incbExtend:
		// stays
	default:
		st.conjunct = 0
	}
}

// breaks applies the rules GB3 to GB999 between a rune of property p and the
// next one of property c.
func (st *state) breaks(p, c uint8) bool {
	pb, cb := p&0x0F, c&0x0F
	switch {
	case pb == cr && cb == lf: // GB3
		return false
	case pb == cr || pb == lf || pb == control: // GB4
		return true
	case cb == cr || cb == lf || cb == control: // GB5
		return true
	case pb == hangulL && (cb == hangulL || cb == hangulV || cb == hangulLV || cb == hangulLVT): // GB6
		return false
	case (pb == hangulLV || pb == hangulV) && (cb == hangulV || cb == hangulT): // GB7
		return false
	case (pb == hangulLVT || pb == hangulT) && cb == hangulT: // GB8
		return false
	case cb == extend || cb == zwj: // GB9
		return false
	case cb == spacingMark: // GB9a
		return false
	case pb == prepend: // GB9b
		return false
	case c&incbMask == incbConsonant && st.conjunct == 2: // GB9c
		return false
	case pb == zwj && c&extPict != 0 && st.pictZWJ: // GB11
		return false
	case pb == regionalIndicator && cb == regionalIndicator && st.ri%2 == 1: // GB12, GB13
		return false
	}
	return true // GB999
}
