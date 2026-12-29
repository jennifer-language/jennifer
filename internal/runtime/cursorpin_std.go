// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package runtime

import (
	"runtime"
	"sync/atomic"
)

// The entries for long strings are dropped at each garbage collection, so the
// table keeps such a string alive for one more collection at most, as sync.Pool
// does its items. A scan that loses its cursor walks from the start once, which
// costs no more than the collection did. A weak pointer per entry would be the
// direct way, but weak.Make aborts the process on a string constant (its bytes
// are not on the heap) and slows down with each piece of one string it is
// given.

// maxPinnedBytes is the longest string an entry holds across collections.
const maxPinnedBytes = 256 << 10

// cursorSweepArmed says that the next collection drops the long entries.
var cursorSweepArmed atomic.Bool

// gcTick is an object whose only purpose is to be collected. It holds a pointer
// so that it is not packed into a block with others, whose life it would share.
type gcTick struct{ _ *byte }

// noted runs after an entry for s was stored. Storing first and arming second
// leaves no entry behind: a sweep clears the flag before it reads the sets.
func noted(s string) {
	if len(s) > maxPinnedBytes && cursorSweepArmed.CompareAndSwap(false, true) {
		runtime.SetFinalizer(new(gcTick), func(*gcTick) { sweepCursors() })
	}
}

// sweepCursors drops the entries for long strings.
func sweepCursors() {
	cursorSweepArmed.Store(false)
	for k := range runeCursors {
		set := &runeCursors[k]
		set.mu.Lock()
		for i := range set.way {
			if len(set.way[i].s) > maxPinnedBytes {
				set.way[i] = runeCursor{}
			}
		}
		set.mu.Unlock()
	}
}

// runeCursorSetFor returns the set s's cursor lives in.
func runeCursorSetFor(s string) *runeCursorSet { return &runeCursors[runeCursorHash(s)] }
