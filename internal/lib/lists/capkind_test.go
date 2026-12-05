// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package listslib

import (
	"errors"
	"testing"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestCapsAreKindLimit: push / concat / range past their caps are kind
// "limit" (M28.54), not "runtime".
func TestCapsAreKindLimit(t *testing.T) {
	defer func(n int) { maxListElements = n }(maxListElements)
	maxListElements = 10
	full := runtime.GenericListVal(make([]runtime.Value, 10))
	var ce *limits.CapError
	if _, err := pushFn(runtime.BuiltinCtx{}, []runtime.Value{full, runtime.IntVal(1)}); !errors.As(err, &ce) {
		t.Errorf("push: %T %v", err, err)
	}
	if _, err := concatFn(runtime.BuiltinCtx{}, []runtime.Value{full, full}); !errors.As(err, &ce) {
		t.Errorf("concat: %T %v", err, err)
	}
	if _, err := rangeFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(0), runtime.IntVal(1 << 40), runtime.IntVal(1)}); !errors.As(err, &ce) {
		t.Errorf("range: %T %v", err, err)
	}
}
