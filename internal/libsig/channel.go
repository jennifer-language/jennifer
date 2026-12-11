// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("channel", `
make(int) channel of any -- Returns a new channel buffering up to the capacity, unbuffered for 0; the element type comes from the binding.
send(channel of any, any) null -- Deep-copies the value into the channel, blocking while the buffer is full or no receiver waits; a closed channel throws "closed".
owned recv(channel of any) any -- Blocks for and returns the next value; a closed and drained channel throws "closed".
owned recvTimeout(channel of any, int) any -- Returns the next value, waiting at most the milliseconds given, or throws "timeout" taking nothing; 0 polls.
close(channel of any) null -- Closes the channel so a draining receiver sees the end; closing it again does nothing.
owned select(list of channel of any) any -- Blocks for and returns the next value from any of the channels; throws "closed" when all are closed and drained.
owned selectTimeout(list of channel of any, int) any -- Returns the next value from any of the channels, waiting at most the milliseconds given, or throws "timeout"; 0 polls.
size(channel of any) int -- Returns the number of values currently buffered in the channel.
capacity(channel of any) int -- Returns the buffer capacity of the channel, 0 for unbuffered.
`)
}
