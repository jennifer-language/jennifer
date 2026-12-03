// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	"errors"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// TestSpawnHandleCapIsKindLimit: os.spawn past the live-child cap is kind
// "limit" (M28.54), not "runtime". The registry is filled with placeholders,
// so no process starts.
func TestSpawnHandleCapIsKindLimit(t *testing.T) {
	if !execSupported() {
		t.Skip("no exec on this build")
	}
	handlesMu.Lock()
	saved := handles
	handles = map[int64]*processState{}
	for i := int64(0); i < maxProcHandles; i++ {
		handles[-1-i] = nil
	}
	handlesMu.Unlock()
	defer func() {
		handlesMu.Lock()
		handles = saved
		handlesMu.Unlock()
	}()
	argv := interpreter.ListVal(parser.PrimitiveType(parser.TypeString), []interpreter.Value{interpreter.StringVal("true")})
	_, err := spawnFn(interpreter.BuiltinCtx{}, []interpreter.Value{argv})
	var ce *limits.CapError
	if !errors.As(err, &ce) {
		t.Fatalf("got %T %v, want a limits.CapError", err, err)
	}
	// os.wait keeps the handle (a repeated wait returns the result), so the
	// message names os.release alone as the way to free one.
	if msg := err.Error(); !strings.Contains(msg, "os.release") || strings.Contains(msg, "os.wait or") {
		t.Errorf("cap message should name os.release as what frees a handle, got %q", msg)
	}
}

// TestWaitKeepsHandle: a finished, waited process still holds its registry
// slot until os.release, which is why the cap message does not offer os.wait.
func TestWaitKeepsHandle(t *testing.T) {
	if !execSupported() {
		t.Skip("no exec on this build")
	}
	argv := interpreter.ListVal(parser.PrimitiveType(parser.TypeString), []interpreter.Value{interpreter.StringVal("true")})
	p, err := spawnFn(interpreter.BuiltinCtx{}, []interpreter.Value{argv})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := waitFn(interpreter.BuiltinCtx{}, []interpreter.Value{p}); err != nil {
			t.Fatalf("wait %d: %v", i+1, err)
		}
	}
	r, err := releaseFn(interpreter.BuiltinCtx{}, []interpreter.Value{p})
	if err != nil || !r.Bool() {
		t.Fatalf("release after wait: %v %v, want true (the handle was still registered)", r, err)
	}
}
