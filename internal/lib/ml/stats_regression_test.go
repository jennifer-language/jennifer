// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mllib

import (
	"testing"
)

// TestMultipleRegression: ml.linearRegression with ml.intercept and
// ml.coefficients gives the ordinary least-squares fit with intercept on a
// noisy, non-exact design ([intercept, b1, b2] from the normal equations).
func TestMultipleRegression(t *testing.T) {
	X := mat([]float64{1, 1}, []float64{2, 1}, []float64{1, 2}, []float64{3, 2},
		[]float64{2, 3}, []float64{4, 1.5}, []float64{0.5, 4}, []float64{3.5, 3.5})
	y := vec(6.1, 7.8, 9.3, 12.9, 14.2, 11.1, 13.4, 18.0)

	m := ok(t, linearRegressionFn, X, y)
	icpt := ok(t, interceptFn, m).Float()
	coef := fvals(ok(t, coefficientsFn, m))
	got := append([]float64{icpt}, coef...)
	want := []float64{1.5058415536374965, 1.5817509247842152, 2.9924167694204651}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if !near(got[i], want[i], 1e-9) {
			t.Errorf("coefficient %d: got %v, want %v", i, got[i], want[i])
		}
	}
}
