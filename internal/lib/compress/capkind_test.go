// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"errors"
	"testing"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestStreamCapIsKindLimit: opening a stream past the open-stream cap is kind
// "limit", not "runtime".
func TestStreamCapIsKindLimit(t *testing.T) {
	var opened []runtime.Value
	defer func() {
		for _, s := range opened {
			_, _ = discardFn(runtime.BuiltinCtx{}, []runtime.Value{s})
		}
	}()
	var err error
	for i := 0; i <= maxStreams; i++ {
		var s runtime.Value
		if s, err = streamWithFn(runtime.BuiltinCtx{}, []runtime.Value{str("deflate"), packOpts("fast")}); err != nil {
			break
		}
		opened = append(opened, s)
	}
	var ce *limits.CapError
	if !errors.As(err, &ce) {
		t.Fatalf("after %d streams: %T %v, want a limits.CapError", len(opened), err, err)
	}
}
