// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"sync"
	"testing"
)

// A hook runs once at the cancel, at once when the task is cancelled already,
// and not after its removal.
func TestOnCancel(t *testing.T) {
	s := &TaskState{}
	var got []string
	add := func(name string) func() { return s.OnCancel(func() { got = append(got, name) }) }
	add("a")
	removeB := add("b")
	add("c")
	removeB()
	removeB()
	s.RequestCancel()
	s.RequestCancel()
	add("late")()
	if len(got) != 3 || got[0] != "a" || got[1] != "c" || got[2] != "late" {
		t.Fatalf("got %v", got)
	}
	if len(s.cancelHooks) != 0 {
		t.Fatalf("%d hooks left", len(s.cancelHooks))
	}
}

func TestOnCancelConcurrently(t *testing.T) {
	for range 200 {
		s := &TaskState{}
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.OnCancel(func() {})()
			}()
		}
		s.RequestCancel()
		wg.Wait()
	}
}
