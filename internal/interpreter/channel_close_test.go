// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"sync"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// A send racing a close either fails with ErrChannelClosed or delivers its
// value: a receiver draining the closed channel gets every value a send
// reported delivered. Before, a buffered send could land after a receiver had
// already found the closed channel drained, and the value was lost.
func TestSendRacingCloseNeverLosesAValue(t *testing.T) {
	for round := 0; round < 6000; round++ {
		c := interpreter.NewChannelState(4)
		var wg sync.WaitGroup
		results := make([]error, 3)
		for k := range results {
			wg.Add(1)
			go func(k int) {
				defer wg.Done()
				results[k] = c.Send(interpreter.IntVal(int64(k)), nil)
			}(k)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.CloseOnce()
		}()
		got := 0
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				_, ok, err := c.Recv(nil)
				if err != nil || !ok {
					return
				}
				got++
			}
		}()
		wg.Wait()
		<-done
		sent := 0
		for _, err := range results {
			if err == nil {
				sent++
			} else if err != interpreter.ErrChannelClosed {
				t.Fatalf("round %d: send error %v", round, err)
			}
		}
		if got != sent {
			t.Fatalf("round %d: %d sends delivered, %d values received", round, sent, got)
		}
	}
}
