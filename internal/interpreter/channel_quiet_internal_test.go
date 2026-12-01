// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import "testing"

// A send is in flight when the channel closes; a channel.select polls after
// the sender's pending count drops but before the channel goes quiet, and
// finds it not ready. Going quiet must wake it, or it sleeps forever.
func TestQuietWakesSelect(t *testing.T) {
	c := NewChannelState(0)
	w := NewWaker()
	c.Subscribe(w)
	c.pending.Add(1) // the sender is counted
	c.CloseOnce()    // a send is pending: not quiet yet; this pokes w
	<-w              // the select consumes that poke
	c.pending.Add(-1)
	if _, _, ready := c.TryRecv(); ready || c.HasPendingSend() {
		t.Fatalf("unexpected: ready=%v pending=%v", ready, c.HasPendingSend())
	}
	c.markQuiet() // the sender's deferred second half
	select {
	case <-w:
	default:
		t.Fatal("going quiet did not wake the select")
	}
}
