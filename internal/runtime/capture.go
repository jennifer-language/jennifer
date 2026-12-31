// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"io"

	"jennifer-lang.dev/jennifer/internal/limits"
)

// Capture is the stdout of a call run by BuiltinCtx.CaptureOut. A write past
// limits.MaxCaptureBytes, or past the task's allocation budget, fails and is
// not kept. Only the capturing task writes to it.
type Capture struct {
	buf     limits.Chunks
	budget  *AllocBudget
	charged int64
	err     error
}

// Write collects p; the first error stays, so a program that catches it and
// prints on still gets it from io.capture.
func (w *Capture) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if w.buf.Len()+int64(len(p)) > limits.MaxCaptureBytes {
		w.err = limits.Capf("io.capture: the output exceeds %d bytes", int64(limits.MaxCaptureBytes))
		return 0, w.err
	}
	if w.budget != nil {
		n := int64(len(p))
		w.budget.Add(n)
		w.charged += n
		if e := w.budget.Check(); e != nil {
			w.err = e
			return 0, w.err
		}
	}
	w.buf.Append(p)
	return len(p), nil
}

// CaptureOut calls fn, a func value without parameters, and returns what the
// calling task wrote to stdout meanwhile. Captures nest. A task fn spawns has a
// call chain of its own and keeps the program's stdout. An error of fn, `exit`
// included, is returned as it is and the text dropped.
func (c BuiltinCtx) CaptureOut(fn Value) (string, error) {
	if c.Host == nil || c.Depth == nil {
		return "", errNoHost()
	}
	w := &Capture{budget: c.AllocBudget()}
	// The result is charged at the call site, so the buffer's share goes back.
	defer func() { w.budget.release(w.charged) }()
	prev := c.Host.SwapOut(c, w)
	defer c.Host.SwapOut(c, prev)
	c.Out = w
	if _, err := c.Invoke(fn); err != nil {
		return "", err
	}
	if w.err != nil {
		return "", w.err
	}
	return w.buf.String(), nil
}

// Capturing reports whether the calling task's stdout is being captured.
func (c BuiltinCtx) Capturing() bool {
	_, ok := c.Out.(*Capture)
	return ok
}

var _ io.Writer = (*Capture)(nil)
