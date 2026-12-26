// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mllib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// Each fit function takes its options struct as an optional third argument
// (M32.13): without it the defaults, with the options T{} gives the same, with a
// cap past the limit "limit" naming the call; a non-struct third argument and a fourth are
// refused naming the plain function.
func TestFitOptionalOptions(t *testing.T) {
	in := interpreter.New()
	Install(in)
	X := mat([]float64{1, 1}, []float64{1, 2}, []float64{2, 2}, []float64{8, 8}, []float64{8, 9}, []float64{9, 9})
	y := vec(0, 0, 0, 1, 1, 1)
	for _, c := range []struct {
		name      string
		second    runtime.Value
		zero, big runtime.Value
	}{
		{"logisticRegression", y, logisticOpt(0.1, 1000), logisticOpt(0.1, maxLogisticEpochs+1)},
		{"kMeans", iv(2), kMeansOpt(0), kMeansOpt(maxKMeansIter + 1)},
		{"decisionTree", y, treeOpt(0), treeOpt(maxTreeDepth + 1)},
		{"decisionTreeRegressor", y, treeOpt(0), treeOpt(maxTreeDepth + 1)},
		{"randomForest", y, forestOpt(10, 0), forestOpt(maxForestTrees+1, 0)},
		{"randomForestRegressor", y, forestOpt(10, 0), forestOpt(maxForestTrees+1, 0)},
	} {
		x := in.LookupNamespacedBuiltin(LibraryName, c.name)
		fn := "ml." + c.name
		ok(t, x, X, c.second)
		ok(t, x, X, c.second, c.zero)
		if _, err := x(runtime.BuiltinCtx{}, []runtime.Value{X, c.second, c.big}); dataerr.KindOf(err) != "limit" || !strings.HasPrefix(err.Error(), fn+": ") {
			t.Errorf("%s past the cap: %v, want a limit error naming it", fn, err)
		}
		if _, err := x(runtime.BuiltinCtx{}, []runtime.Value{X, c.second, iv(3)}); err == nil || !strings.HasPrefix(err.Error(), fn+": argument 3 must be an ml.") {
			t.Errorf("%s with an int third argument: %v", fn, err)
		}
		if _, err := x(runtime.BuiltinCtx{}, []runtime.Value{X, c.second, c.zero, c.zero}); err == nil || !strings.HasPrefix(err.Error(), fn+" expects 2 or 3 arguments") {
			t.Errorf("%s with 4 arguments: %v", fn, err)
		}
	}
}
