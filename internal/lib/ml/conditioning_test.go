// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mllib

import (
	"errors"
	"math"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

func rel(got, want float64) float64 { return math.Abs(got-want) / math.Abs(want) }

// linear returns the coefficients and the intercept of a fitted linear model.
func linear(t *testing.T, m runtime.Value) ([]float64, float64) {
	t.Helper()
	return fvals(ok(t, coefficientsFn, m)), ok(t, interceptFn, m).Float()
}

// TestRegressionOffsetFeature: a feature with a large mean and a small spread
// (Unix timestamps some seconds apart) keeps its digits. References: exact
// rational arithmetic. The uncentred normal equations gave five digits at a
// minute's spacing and refused the design as singular below.
func TestRegressionOffsetFeature(t *testing.T) {
	for _, c := range []struct {
		step, slope, intercept float64
		y                      func(i int) float64
	}{
		{60, 1.00555709919422075109e-3, -1.70942687846624085062e+6, func(i int) float64 { return 20 + 0.001*(float64(i)*60) + float64(i*7%5)*0.1 }},
		{15, 1.00222283967768831583e-2, -1.70377680843567669430e+7, func(i int) float64 { return 20 + 0.01*(float64(i)*15) + float64(i*7%5)*0.1 }},
		{5, 3.00666851903306494750e-2, -5.11133446333981696814e+7, func(i int) float64 { return 20 + 0.01*(float64(i)*15) + float64(i*7%5)*0.1 }},
	} {
		rows, ys := make([][]float64, 60), make([]float64, 60)
		for i := range rows {
			rows[i], ys[i] = []float64{1.7e9 + float64(i)*c.step}, c.y(i)
		}
		for name, m := range map[string]runtime.Value{
			"linearRegression": ok(t, linearRegressionFn, mat(rows...), vec(ys...)),
			"ridge(0)":         ok(t, ridgeFn, mat(rows...), vec(ys...), iv(0)),
			"lasso(0)":         ok(t, lassoFn, mat(rows...), vec(ys...), iv(0)),
		} {
			coef, icpt := linear(t, m)
			if rel(coef[0], c.slope) > 1e-12 || rel(icpt, c.intercept) > 1e-12 {
				t.Errorf("%s at step %v: %v, %v; want %v, %v", name, c.step, coef[0], icpt, c.slope, c.intercept)
			}
		}
	}
	// A column that is constant but for rounding still has no slope.
	fails(t, linearRegressionFn, mat([]float64{0.3}, []float64{0.1 + 0.2}, []float64{0.3}, []float64{0.3}), vec(1, 2, 3, 4))
}

// TestLassoFeatureScale: the end of the descent does not depend on the units
// of a feature; coefficients near 1e-10 stopped after one sweep.
func TestLassoFeatureScale(t *testing.T) {
	for _, k := range []float64{1, 1e10, 1e-10} {
		rows, ys := make([][]float64, 20), make([]float64, 20)
		for i := range rows {
			a, b := float64(i), float64(i+i*7%3)
			rows[i], ys[i] = []float64{a * k, b * k}, a-2*b
		}
		coef, _ := linear(t, ok(t, lassoFn, mat(rows...), vec(ys...), iv(0)))
		if rel(coef[0], 1/k) > 1e-9 || rel(coef[1], -2/k) > 1e-9 {
			t.Errorf("scale %g: %v, want [1 -2] / scale", k, coef)
		}
	}
}

// TestLassoConstantColumn: a constant column has coefficient 0, whatever its
// mean rounds to.
func TestLassoConstantColumn(t *testing.T) {
	coef, _ := linear(t, ok(t, lassoFn, mat([]float64{0.1, 1}, []float64{0.1, 2}, []float64{0.1, 4}), vec(1, 2.5, 4), iv(0)))
	if coef[0] != 0 || !near(coef[1], 27.0/28, 1e-12) {
		t.Errorf("coefficients %v, want [0 %v]", coef, 27.0/28)
	}
}

// TestLassoCorrelatedFeatures: the powers of one feature, which need millions
// of sweeps, are solved; the result meets the lasso's optimality conditions.
func TestLassoCorrelatedFeatures(t *testing.T) {
	rows, ys := make([][]float64, 60), make([]float64, 60)
	for i := range rows {
		x := float64(i) / 6
		rows[i] = []float64{x, x * x, x * x * x, x * x * x * x}
		ys[i] = 1 + 2*x - x*x + 0.2*x*x*x - 0.01*x*x*x*x + 0.1*math.Sin(float64(i*i))
	}
	ols, _ := linear(t, ok(t, linearRegressionFn, mat(rows...), vec(ys...)))
	for _, alpha := range []float64{0, 0.01, 1, 100} {
		coef, icpt := linear(t, ok(t, lassoFn, mat(rows...), vec(ys...), runtime.FloatVal(alpha)))
		if alpha == 0 {
			for j := range coef {
				if rel(coef[j], ols[j]) > 1e-6 {
					t.Errorf("alpha 0: %v, want the least-squares %v", coef, ols)
				}
			}
		}
		// x_j . residual = alpha * sign(b_j) for b_j != 0, at most alpha else.
		for j := range coef {
			g, size := 0.0, 0.0
			for i, row := range rows {
				r := ys[i] - icpt
				for l := range row {
					r -= coef[l] * row[l]
				}
				g += r * row[j]
				size += math.Abs(ys[i] * row[j])
			}
			if coef[j] != 0 && math.Abs(g-math.Copysign(alpha, coef[j])) > 1e-9*size || math.Abs(g) > alpha+1e-9*size {
				t.Errorf("alpha %v: feature %d has gradient %v at coefficient %v", alpha, j, g, coef[j])
			}
		}
	}
}

// TestLassoNoConvergence: a descent that does not end is an error, not the
// coefficients it happened to reach.
func TestLassoNoConvergence(t *testing.T) {
	a, b := []float64{0, 1, 5}, []float64{1, 0, 0.5}
	rows := make([][]float64, 3)
	for i := range rows {
		rows[i] = []float64{a[i], a[i] + 1e-4*b[i], a[i] - 2e-4*b[i]}
	}
	_, err := lassoFn(runtime.BuiltinCtx{}, []runtime.Value{mat(rows...), vec(b...), runtime.FloatVal(1e-9)})
	if err == nil || !strings.Contains(err.Error(), "no convergence") {
		t.Fatalf("got %v", err)
	}
}

// TestTreeZeroGainSplit: no first split of XOR data lowers the impurity, but
// the splits below it separate the classes.
func TestTreeZeroGainSplit(t *testing.T) {
	X := mat([]float64{0, 0}, []float64{0, 1}, []float64{1, 0}, []float64{1, 1})
	for _, fit := range []runtime.Builtin{decisionTreeFn, decisionTreeRegressorFn} {
		m := ok(t, fit, X, vec(0, 1, 1, 0))
		got := fvals(ok(t, predictFn, m, X))
		if got[0] != 0 || got[1] != 1 || got[2] != 1 || got[3] != 0 {
			t.Errorf("XOR: predict = %v", got)
		}
		for _, v := range fvals(ok(t, featureImportancesFn, m)) {
			if v < 0 || v > 1 {
				t.Errorf("importance %v outside [0, 1]", v)
			}
		}
	}
	// Equal rows with different labels cannot be split: the leaf votes.
	m := ok(t, decisionTreeFn, mat([]float64{1}, []float64{1}, []float64{1}), vec(0, 1, 1))
	if got := fvals(ok(t, predictFn, m, mat([]float64{1}))); got[0] != 1 {
		t.Errorf("equal rows: predict = %v, want 1", got)
	}
}

// TestFittedMagnitudes: a fit whose variance or range leaves the float range
// is an error; it became a scale of 1 or an infinite variance, and the
// predictions were wrong without a word.
func TestFittedMagnitudes(t *testing.T) {
	fails(t, naiveBayesFn, mat([]float64{0}, []float64{1}, []float64{1e160}, []float64{1.1e160}), vec(0, 0, 1, 1))
	fails(t, minMaxScalerFn, mat([]float64{-1.7e308}, []float64{1.7e308}))
	// A tiny spread is a spread: 1, 2, 3 at any scale.
	for _, k := range []float64{1, 1e-170, 1e-300, 1e200} {
		X := mat([]float64{k}, []float64{2 * k}, []float64{3 * k})
		m := ok(t, standardScalerFn, X)
		if got := rowsOf(ok(t, transformFn, m, X))[0][0]; !near(got, -math.Sqrt(1.5), 1e-12) {
			t.Errorf("standardScaler at %g: %v, want %v", k, got, -math.Sqrt(1.5))
		}
		if got := ok(t, rmseFn, vec(k, 2*k), vec(2*k, 4*k)).Float(); rel(got, math.Sqrt(2.5)*k) > 1e-12 {
			t.Errorf("rmse at %g: %v", k, got)
		}
	}
}

func rowsOf(v runtime.Value) [][]float64 {
	var out [][]float64
	for _, r := range v.List() {
		out = append(out, fvals(r))
	}
	return out
}

// TestLargeIntLabels: an int label that a float cannot hold is refused; it was
// merged with its neighbour.
func TestLargeIntLabels(t *testing.T) {
	ints := func(ns ...int64) runtime.Value {
		vs := make([]runtime.Value, len(ns))
		for i, n := range ns {
			vs[i] = iv(n)
		}
		return runtime.GenericListVal(vs)
	}
	X := mat([]float64{0}, []float64{1})
	for _, y := range []runtime.Value{ints(1<<53+1, 1<<53), ints(0, math.MaxInt64)} {
		for _, fit := range []runtime.Builtin{naiveBayesFn, logisticRegressionFn, decisionTreeFn, randomForestFn} {
			fails(t, fit, X, y)
		}
		fails(t, kNNFn, X, y, iv(1))
		for _, metric := range []runtime.Builtin{accuracyFn, precisionFn, recallFn, f1Fn, confusionMatrixFn} {
			fails(t, metric, y, ints(1, 0))
			fails(t, metric, ints(1, 0), y)
		}
	}
	fails(t, f1Fn, ints(1<<53, 0), ints(1<<53, 0), iv(1<<53+1))
	// The labels a float holds stay exact, also past 2^53.
	m := ok(t, kNNFn, X, ints(1<<53+2, math.MinInt64), iv(1))
	if got := ok(t, predictFn, m, X).List(); got[0].Int() != 1<<53+2 || got[1].Int() != math.MinInt64 {
		t.Errorf("predict = %v", got)
	}
	// A regression target may be any number.
	ok(t, kNNRegressorFn, X, ints(1<<53+1, 0), iv(1))
}

// TestFitsAreCancellable: the long calls end with their task, kind
// "cancelled".
func TestFitsAreCancellable(t *testing.T) {
	ts := &runtime.TaskState{}
	ts.RequestCancel()
	X := mat([]float64{0, 1}, []float64{1, 5}, []float64{2, 3}, []float64{3, 9})
	y := vec(0, 1, 1, 0)
	knn := ok(t, kNNFn, X, y, iv(1))
	knnR := ok(t, kNNRegressorFn, X, y, iv(1))
	for name, call := range map[string]func(ctx runtime.BuiltinCtx) (runtime.Value, error){
		"predict (labels)": func(ctx runtime.BuiltinCtx) (runtime.Value, error) { return predictFn(ctx, []runtime.Value{knn, X}) },
		"predict (values)": func(ctx runtime.BuiltinCtx) (runtime.Value, error) { return predictFn(ctx, []runtime.Value{knnR, X}) },
		"decisionTree":     func(ctx runtime.BuiltinCtx) (runtime.Value, error) { return decisionTreeFn(ctx, []runtime.Value{X, y}) },
		"decisionTreeRegressor": func(ctx runtime.BuiltinCtx) (runtime.Value, error) {
			return decisionTreeRegressorFn(ctx, []runtime.Value{X, y, treeOpt(3)})
		},
		"randomForest": func(ctx runtime.BuiltinCtx) (runtime.Value, error) { return randomForestFn(ctx, []runtime.Value{X, y}) },
		"naiveBayes":   func(ctx runtime.BuiltinCtx) (runtime.Value, error) { return naiveBayesFn(ctx, []runtime.Value{X, y}) },
		"kMeans":       func(ctx runtime.BuiltinCtx) (runtime.Value, error) { return kMeansFn(ctx, []runtime.Value{X, iv(2)}) },
		"pca":          func(ctx runtime.BuiltinCtx) (runtime.Value, error) { return pcaFn(ctx, []runtime.Value{X, iv(1)}) },
		"linearRegression": func(ctx runtime.BuiltinCtx) (runtime.Value, error) {
			return linearRegressionFn(ctx, []runtime.Value{X, y})
		},
		"ridge": func(ctx runtime.BuiltinCtx) (runtime.Value, error) { return ridgeFn(ctx, []runtime.Value{X, y, iv(1)}) },
		"lasso": func(ctx runtime.BuiltinCtx) (runtime.Value, error) { return lassoFn(ctx, []runtime.Value{X, y, iv(0)}) },
	} {
		_, err := call(runtime.BuiltinCtx{Cancel: ts})
		var re *runtime.RuntimeError
		if !errors.As(err, &re) || re.Kind != "cancelled" {
			t.Errorf("%s in a cancelled task: %v, want kind cancelled", name, err)
		}
	}
}
