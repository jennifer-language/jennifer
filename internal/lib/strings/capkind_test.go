// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package stringslib

import (
	"errors"
	"math"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestCapsAreKindLimit: replicate / replace past the byte cap are kind "limit"
// (M28.54), not "runtime".
func TestCapsAreKindLimit(t *testing.T) {
	var ce *limits.CapError
	if _, err := replicate("replicate", []runtime.Value{runtime.StringVal("ab"), runtime.IntVal(1 << 40)}); !errors.As(err, &ce) {
		t.Errorf("replicate: %T %v", err, err)
	}
	// A product past int64 is not printed as the size of the result.
	if _, err := replicate("replicate", []runtime.Value{runtime.StringVal("ab"), runtime.IntVal(math.MaxInt64)}); !errors.As(err, &ce) || strings.Contains(err.Error(), " -") {
		t.Errorf("replicate: %T %v", err, err)
	}
	big := runtime.StringVal(string(make([]byte, 1<<20)))
	if _, err := replaceFn(runtime.BuiltinCtx{}, []runtime.Value{big, runtime.StringVal("\x00"), runtime.StringVal(string(make([]byte, 4096)))}); !errors.As(err, &ce) {
		t.Errorf("replace: %T %v", err, err)
	}
}
