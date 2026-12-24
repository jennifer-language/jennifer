// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import "testing"

// A pause requested while rearm is about to clear armed is not lost.
func TestRearmKeepsARequestMadeMeanwhile(t *testing.T) {
	for name, request := range map[string]func(*Debugger){
		"pause": (*Debugger).RequestPause, "step into entry": (*Debugger).StepIntoEntry, "kill": (*Debugger).Kill,
	} {
		d := NewDebugger()
		d.beforeDisarm = func() { request(d) }
		d.SetCatch(false, nil)
		if !d.armed.Load() {
			t.Errorf("%s: the request was lost", name)
		}
	}
}
