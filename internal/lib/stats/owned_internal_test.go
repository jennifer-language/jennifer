// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package statslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned.
func TestOwnedResults(t *testing.T) {
	xs := intList(1, 2, 2, 3, 5, 8, 13)
	ys := floatList(2.5, 3.1, 4.4, 6.0, 9.2, 15.5, 24.0)
	edges := intList(0, 4, 8, 16)
	groups := runtime.GenericListVal([]runtime.Value{intList(1, 2, 3, 4), intList(3, 5, 7, 8)})
	cases := []struct {
		name string
		fn   runtime.Builtin
		args []runtime.Value
	}{
		{"quartiles", quartilesFn, []runtime.Value{xs}},
		{"zscore", zscoreFn, []runtime.Value{xs}},
		{"modes int", modesFn, []runtime.Value{xs}},
		{"modes float", modesFn, []runtime.Value{floatList(1.5, 1.5, 2.5, 2.5)}},
		{"describe", describeFn, []runtime.Value{xs}},
		{"linearRegression", linearRegressionFn, []runtime.Value{xs, ys}},
		{"confidenceInterval", confidenceIntervalFn, []runtime.Value{xs, runtime.FloatVal(0.95)}},
		{"proportionCi", proportionCiFn, []runtime.Value{runtime.StringVal("wilson"), runtime.IntVal(4), runtime.IntVal(10), runtime.FloatVal(0.95)}},
		{"tTest", tTestFn, []runtime.Value{xs, runtime.IntVal(3)}},
		{"tTest2", tTest2Fn, []runtime.Value{xs, ys}},
		{"chiSquareTest", chiSquareTestFn, []runtime.Value{intList(10, 20, 30), intList(15, 20, 25)}},
		{"fTest", fTestFn, []runtime.Value{xs, ys}},
		{"anova", anovaFn, []runtime.Value{groups}},
		{"histogram", histogramFn, []runtime.Value{xs, edges}},
	}
	for _, c := range cases {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), c.args...)
	}
}
