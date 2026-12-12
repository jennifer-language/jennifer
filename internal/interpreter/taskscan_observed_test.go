// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"errors"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// A task the waiting scan is blocked on, and that its owner then discards
// (or waits for) before it ends, is observed: its error is not reported.
func TestTaskScanRechecksObservedAfterWaiting(t *testing.T) {
	in := interpreter.New()
	st := &runtime.TaskState{Done: make(chan struct{})}
	in.RegisterTaskForTest(st)
	go func() {
		// Change the task only once the scan is blocked on Done.
		if err := testslow.AwaitParked("(*Interpreter).takeTaskErrors", 1); err != nil {
			t.Error(err)
		}
		st.Err = errors.New("task cancelled")
		st.Observed.Store(true) // task.discard by its owner
		close(st.Done)
	}()
	if errs := in.TakeTaskErrors(true); len(errs) != 0 {
		t.Errorf("reported %v for a task its owner discarded", errs)
	}
}
