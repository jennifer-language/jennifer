// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("term", `
-- full
makeRaw(string) term.State -- Puts the terminal of the stream (must be "stdin") into raw mode and returns the state to restore.
restore(term.State) null -- Restores the terminal to the state saved by term.makeRaw; the state is single-use.
size(string) term.Size -- Returns the rows and columns of the terminal on the stream; throws when it has no size.
readByte() int -- Blocks for the next raw byte from stdin (0 to 255); throws kind "closed" at end of input.
readByteTimeout(int) int -- Reads the next raw byte from stdin, throwing kind "timeout" if none arrives within the milliseconds; 0 polls.
`)
}
