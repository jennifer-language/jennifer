// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo

package runtime

// maxPinnedBytes is the longest string the hashed sets hold.
const maxPinnedBytes = 64 << 10

// longCursors is the one set for longer strings, so the table keeps at most
// runeCursorWays of them alive. (TinyGo runs no finalizers, which the default
// build uses to drop such entries at each collection.)
var longCursors runeCursorSet

// runeCursorSetFor returns the set s's cursor lives in.
func runeCursorSetFor(s string) *runeCursorSet {
	if len(s) > maxPinnedBytes {
		return &longCursors
	}
	return &runeCursors[runeCursorHash(s)]
}

func noted(string) {}
