// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package statslib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned.
func TestOwnedResults(t *testing.T) {
	xs := intList(1, 2, 2, 3, 5, 8, 13)
	ys := floatList(2.5, 3.1, 4.4, 6.0, 9.2, 15.5, 24.0)
	edges := intList(0, 4, 8, 16)
	groups := interpreter.GenericListVal([]interpreter.Value{intList(1, 2, 3, 4), intList(3, 5, 7, 8)})
	cases := []struct {
		name string
		fn   interpreter.Builtin
		args []interpreter.Value
	}{
		{"quartiles", quartilesFn, []interpreter.Value{xs}},
		{"zscore", zscoreFn, []interpreter.Value{xs}},
		{"modes int", modesFn, []interpreter.Value{xs}},
		{"modes float", modesFn, []interpreter.Value{floatList(1.5, 1.5, 2.5, 2.5)}},
		{"describe", describeFn, []interpreter.Value{xs}},
		{"linearRegression", linearRegressionFn, []interpreter.Value{xs, ys}},
		{"confidenceInterval", confidenceIntervalFn, []interpreter.Value{xs, interpreter.FloatVal(0.95)}},
		{"proportionCi", proportionCiFn, []interpreter.Value{interpreter.StringVal("wilson"), interpreter.IntVal(4), interpreter.IntVal(10), interpreter.FloatVal(0.95)}},
		{"tTest", tTestFn, []interpreter.Value{xs, interpreter.IntVal(3)}},
		{"tTest2", tTest2Fn, []interpreter.Value{xs, ys}},
		{"chiSquareTest", chiSquareTestFn, []interpreter.Value{intList(10, 20, 30), intList(15, 20, 25)}},
		{"fTest", fTestFn, []interpreter.Value{xs, ys}},
		{"anova", anovaFn, []interpreter.Value{groups}},
		{"histogram", histogramFn, []interpreter.Value{xs, edges}},
	}
	for _, c := range cases {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), c.args...)
	}
}
