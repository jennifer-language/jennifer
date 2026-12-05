// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package linalglib

import (
	"errors"
	"testing"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestCapsAreKindLimit: a matrix past the element cap is kind "limit"
// (M28.54), not "runtime".
func TestCapsAreKindLimit(t *testing.T) {
	var ce *limits.CapError
	if _, err := zerosFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(1 << 20), runtime.IntVal(1 << 20)}); !errors.As(err, &ce) {
		t.Errorf("zeros: %T %v", err, err)
	}
	if _, err := identityFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(1 << 20)}); !errors.As(err, &ce) {
		t.Errorf("identity: %T %v", err, err)
	}
}
