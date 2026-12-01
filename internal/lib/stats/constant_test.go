// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package statslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// A constant list has mean equal to its value and variance exactly 0, so the
// documented "constant list" errors fire: 0.1 three times summed to a mean of
// 0.10000000000000002 and a variance of 1.9e-34.
func TestConstantListIsExact(t *testing.T) {
	c := floatList(0.1, 0.1, 0.1)
	if v := call(t, meanFn, c); v.Float() != 0.1 {
		t.Errorf("mean = %v, want 0.1", v.Float())
	}
	if v := call(t, varianceFn, c); v.Float() != 0 {
		t.Errorf("variance = %v, want 0", v.Float())
	}
	for name, fn := range map[string]interpreter.Builtin{"zscore": zscoreFn, "skewness": skewnessFn, "kurtosis": kurtosisFn} {
		if _, err := fn(interpreter.BuiltinCtx{}, []interpreter.Value{c}); err == nil {
			t.Errorf("%s of a constant list: want an error", name)
		}
	}
	if _, err := tTestFn(interpreter.BuiltinCtx{}, []interpreter.Value{c, interpreter.FloatVal(0)}); err == nil {
		t.Error("tTest of a constant list: want an error")
	}
	// The residual correction leaves a non-constant mean where it was.
	if v := call(t, meanFn, floatList(1, 2, 4)); v.Float() != 7.0/3 {
		t.Errorf("mean = %v, want 7/3", v.Float())
	}
}
