// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mllib

import (
	"math"
	"testing"
)

// TestMeanVarHugeMagnitudes: the shared mean / popVar helpers return a
// representable result although the plain sum or the squares overflow, as
// stats' do.
func TestMeanVarHugeMagnitudes(t *testing.T) {
	near := func(what string, got, want float64) {
		t.Helper()
		if !(math.Abs(got-want) <= 4*(math.Nextafter(want, math.Inf(1))-want)) {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	near("mean", mean([]float64{1.7e308, 1.6e308}), 1.65e308)
	near("popVar", popVar([]float64{1e154, -1e154}), 1e308)
	near("popVar, wide", popVar([]float64{-1e154, 1e154, 1e154}), 1e308*8/9)
	if got := mean([]float64{0.1, 0.1, 0.1}); got != 0.1 {
		t.Errorf("constant mean = %v", got)
	}
}
