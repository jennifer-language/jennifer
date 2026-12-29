// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"sync/atomic"
	"unicode/utf8"
	"unsafe"

	"jennifer-lang.dev/jennifer/internal/limits"
)

// Appending to a string in place. `$s = $s + x` in a loop would copy the whole
// string at each step; AppendStr keeps spare room behind a string it built, so
// the next append writes only x.
//
// A string never changes: every value holds the bytes [0, len) of its buffer,
// and those are written once. What can be claimed is the room after them. The
// values of one buffer (a copy of `$s`, an older and shorter `$s`) share a
// strTail, whose used counter says how far the buffer is written. An append may
// go into the buffer only if the value ends exactly there, and it claims the
// room by moving the counter with a compare-and-swap before it writes. So of
// any number of holders, in any number of tasks, one appends in place, and the
// others see a counter that is not their length and copy. No analysis of who
// owns the variable is needed.

// strTail is the shared state of a string buffer with room to grow.
type strTail struct {
	used atomic.Int64 // bytes written, from the start of the buffer
	size int          // bytes the buffer holds
}

// minStrTail is the length from which an append keeps spare room; below it a
// copy is cheaper than the bookkeeping.
const minStrTail = 256

// tail returns the string's growable buffer, nil when it has none.
func (v Value) tail() *strTail {
	if v.refTag() != refTail {
		return nil
	}
	return (*strTail)(v.ref)
}

// ConcatStr returns the string a + b in a buffer of its own. Both are string
// values.
func ConcatStr(a, b Value) Value {
	r := b.Str()
	if JoinsRune(r) {
		return StringVal(a.Str() + r)
	}
	return StringValRunes(a.Str()+r, a.RuneLen()+b.RuneLen())
}

// JoinsRune reports whether r starts with a continuation byte, which can
// complete a sequence the string before it ends with: the rune counts of the
// two do not add up then.
func JoinsRune(r string) bool { return r != "" && r[0] >= 0x80 && r[0] < 0xC0 }

// AppendStr is ConcatStr for a result that replaces a (`$s = $s + x`): it
// writes b behind a when a's buffer has room and nothing was written there yet,
// and gives the result room to grow otherwise - from the second append on, so
// a single one costs no more than ConcatStr.
func AppendStr(a, b Value) Value {
	l, r := a.Str(), b.Str()
	if r == "" {
		return a
	}
	n := len(l) + len(r)
	if n < minStrTail {
		return ConcatStr(a, b)
	}
	if a.refTag() != refTail {
		v := ConcatStr(a, b)
		v.setRefTag(refTail) // no buffer yet: the next append makes one
		return v
	}
	t := a.tail()
	if t != nil && n <= t.size && t.used.CompareAndSwap(int64(len(l)), int64(n)) {
		copy(unsafe.Slice((*byte)(a.sp), t.size)[len(l):], r)
	} else {
		t = &strTail{size: strTailSize(n)}
		t.used.Store(int64(n))
		buf := make([]byte, t.size)
		copy(buf[copy(buf, l):], r)
		a.sp = unsafe.Pointer(unsafe.SliceData(buf))
		a.ref = unsafe.Pointer(t)
	}
	runes := a.strRunes
	a.sn, a.sc, a.strRunes = n, n, 0
	if JoinsRune(r) || runes == 0 {
		a.setStrRunes(utf8.RuneCountInString(a.Str()))
	} else {
		a.setStrRunes(int(runes) + b.RuneLen())
	}
	return a
}

// AppendStrBytes returns the bytes AppendStr(a, b) will allocate for a b of n
// bytes: n when they fit behind a (its share of room paid for before), else the
// new buffer.
func AppendStrBytes(a Value, n int) int64 {
	total := len(a.Str()) + n
	if total < minStrTail || a.refTag() != refTail {
		return int64(total)
	}
	if t := a.tail(); t != nil && total <= t.size && t.used.Load() == int64(len(a.Str())) {
		return int64(n)
	}
	return int64(strTailSize(total))
}

// strTailSize is the buffer for a string of n bytes that will grow: half as
// much again, within the string cap.
func strTailSize(n int) int { return max(n, min(n+n/2, limits.MaxStringBytes)) }
