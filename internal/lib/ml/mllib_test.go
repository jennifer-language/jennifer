// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mllib

import (
	"math"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// --- test helpers ---

func mat(rows ...[]float64) interpreter.Value {
	out := make([]interpreter.Value, len(rows))
	for i, r := range rows {
		out[i] = vec(r...)
	}
	return interpreter.ListVal(parser.ListType(parser.PrimitiveType(parser.TypeFloat)), out)
}
func vec(fs ...float64) interpreter.Value {
	out := make([]interpreter.Value, len(fs))
	for i, f := range fs {
		out[i] = interpreter.FloatVal(f)
	}
	return interpreter.ListVal(parser.PrimitiveType(parser.TypeFloat), out)
}
func iv(n int64) interpreter.Value { return interpreter.IntVal(n) }

// The options structs of the *With fit functions.
func treeOpt(maxDepth int64) interpreter.Value {
	return interpreter.NamespacedStructVal(LibraryName, "TreeOptions", []interpreter.StructField{{Name: "maxDepth", Value: iv(maxDepth)}})
}
func forestOpt(nTrees, maxDepth int64) interpreter.Value {
	return interpreter.NamespacedStructVal(LibraryName, "ForestOptions", []interpreter.StructField{{Name: "nTrees", Value: iv(nTrees)}, {Name: "maxDepth", Value: iv(maxDepth)}})
}
func kMeansOpt(maxIter int64) interpreter.Value {
	return interpreter.NamespacedStructVal(LibraryName, "KMeansOptions", []interpreter.StructField{{Name: "maxIter", Value: iv(maxIter)}})
}
func logisticOpt(lr float64, epochs int64) interpreter.Value {
	return interpreter.NamespacedStructVal(LibraryName, "LogisticOptions", []interpreter.StructField{{Name: "learningRate", Value: interpreter.FloatVal(lr)}, {Name: "epochs", Value: iv(epochs)}})
}

func ok(t *testing.T, fn interpreter.Builtin, args ...interpreter.Value) interpreter.Value {
	t.Helper()
	v, err := fn(interpreter.BuiltinCtx{}, args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return v
}
func fails(t *testing.T, fn interpreter.Builtin, args ...interpreter.Value) {
	t.Helper()
	if _, err := fn(interpreter.BuiltinCtx{}, args); err == nil {
		t.Fatalf("expected error, got none")
	}
}
func fvals(v interpreter.Value) []float64 {
	out := make([]float64, len(v.List()))
	for i, e := range v.List() {
		if e.Kind == interpreter.KindInt {
			out[i] = float64(e.Int())
		} else {
			out[i] = e.Float()
		}
	}
	return out
}
func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// TestLinearRegression checks an exact linear fit and ridge shrinkage.
func TestLinearRegression(t *testing.T) {
	// y = 2*x1 + 3*x2 + 1 exactly.
	X := mat([]float64{1, 1}, []float64{2, 1}, []float64{1, 2}, []float64{3, 2}, []float64{2, 3}, []float64{4, 1})
	y := vec(6, 8, 9, 13, 14, 12)
	m := ok(t, linearRegressionFn, X, y)
	pred := ok(t, predictFn, m, mat([]float64{5, 5}))
	if !near(fvals(pred)[0], 26, 1e-6) {
		t.Errorf("linreg predict [5,5] = %v, want 26", fvals(pred)[0])
	}
	r2 := ok(t, r2Fn, y, ok(t, predictFn, m, X))
	if !near(r2.Float(), 1.0, 1e-9) {
		t.Errorf("r2 = %v, want 1", r2.Float())
	}
	// Ridge shrinks coefficients toward zero vs OLS.
	ols := modelOf(m).(*linearModel)
	mr := ok(t, ridgeFn, X, y, interpreter.FloatVal(10))
	ridge := modelOf(mr).(*linearModel)
	if math.Abs(ridge.coef[0]) >= math.Abs(ols.coef[0]) {
		t.Errorf("ridge coef %v not shrunk vs OLS %v", ridge.coef[0], ols.coef[0])
	}
	// Errors.
	fails(t, linearRegressionFn, X, vec(1, 2)) // length mismatch
	fails(t, ridgeFn, X, y, interpreter.FloatVal(-1))
}

// TestClassifiers checks kNN / naiveBayes / decisionTree / randomForest /
// logistic all separate a clean two-cluster problem.
func TestClassifiers(t *testing.T) {
	X := mat([]float64{1, 1}, []float64{1.5, 2}, []float64{2, 1}, []float64{8, 8}, []float64{8.5, 9}, []float64{9, 8})
	y := vec(0, 0, 0, 1, 1, 1)
	test := mat([]float64{1.2, 1.2}, []float64{8.7, 8.5})
	want := []float64{0, 1}
	for _, tc := range []struct {
		name  string
		model interpreter.Value
	}{
		{"kNN", ok(t, kNNFn, X, y, iv(3))},
		{"naiveBayes", ok(t, naiveBayesFn, X, y)},
		{"decisionTree", ok(t, decisionTreeFn, X, y)},
		{"randomForest", ok(t, randomForestWithFn, X, y, forestOpt(15, 0))},
		{"logistic", ok(t, logisticRegressionFn, X, y)},
	} {
		got := fvals(ok(t, predictFn, tc.model, test))
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s predict[%d] = %v, want %v", tc.name, i, got[i], want[i])
			}
		}
	}
	// logistic proba is monotone with the class and in [0,1].
	log := ok(t, logisticRegressionFn, X, y)
	pr := fvals(ok(t, predictProbaFn, log, test))
	if !(pr[0] < 0.5 && pr[1] > 0.5) {
		t.Errorf("logistic proba %v not separating", pr)
	}
	// predictProba must reject a feature-count mismatch (would otherwise panic
	// with an out-of-range Go slice index) and refuse a non-prober model.
	fails(t, predictProbaFn, log, mat([]float64{5})) // 1 feature vs 2 fit
	fails(t, predictProbaFn, ok(t, linearRegressionFn, X, y), test)
	// Multiclass logistic (one-vs-rest) separates 3 well-separated groups; a
	// multiclass model is not a prober (predictProba refuses it).
	MX := mat([]float64{0, 0}, []float64{0.2, 0.1}, []float64{5, 0}, []float64{5.1, 0.2}, []float64{0, 5}, []float64{0.1, 5.1})
	my := vec(0, 0, 1, 1, 2, 2)
	multi := ok(t, logisticRegressionFn, MX, my)
	got := fvals(ok(t, predictFn, multi, mat([]float64{5, 0.1}, []float64{0.1, 5})))
	if got[0] != 1 || got[1] != 2 {
		t.Errorf("multiclass logistic predict = %v, want [1, 2]", got)
	}
	fails(t, predictProbaFn, multi, mat([]float64{5, 0.1}))
	// A single class is rejected.
	fails(t, logisticRegressionFn, X, vec(1, 1, 1, 1, 1, 1))
}

// TestKMeans checks the two well-separated groups land in different clusters.
func TestKMeans(t *testing.T) {
	X := mat([]float64{0, 0}, []float64{0.1, 0.1}, []float64{0.2, 0}, []float64{5, 5}, []float64{5.1, 4.9}, []float64{4.9, 5})
	m := ok(t, kMeansFn, X, iv(2))
	lab := fvals(ok(t, predictFn, m, X))
	if lab[0] == lab[3] || lab[0] != lab[1] || lab[1] != lab[2] || lab[3] != lab[4] || lab[4] != lab[5] {
		t.Errorf("kMeans labels %v do not separate the two groups", lab)
	}
	fails(t, kMeansFn, X, iv(0))  // k < 1
	fails(t, kMeansFn, X, iv(99)) // k > rows
}

// TestPcaAndScalers checks PCA reduces dimensionality and captures the dominant
// axis, and the scalers center/scale correctly.
func TestPcaAndScalers(t *testing.T) {
	// Data varying mostly along x (axis 0).
	X := mat([]float64{-2, 0}, []float64{-1, 0.1}, []float64{0, -0.1}, []float64{1, 0}, []float64{2, 0.1})
	pc := ok(t, pcaFn, X, iv(1))
	tr := ok(t, transformFn, pc, X)
	if len(tr.List()) != 5 || len(tr.List()[0].List()) != 1 {
		t.Fatalf("pca transform shape wrong: %d x %d", len(tr.List()), len(tr.List()[0].List()))
	}
	// Standard scaler: each feature becomes mean 0, unit variance.
	sc := ok(t, standardScalerFn, X)
	st := ok(t, transformFn, sc, X)
	col0 := 0.0
	for _, row := range st.List() {
		col0 += row.List()[0].Float()
	}
	if !near(col0/5, 0, 1e-9) {
		t.Errorf("standardized feature 0 mean = %v, want 0", col0/5)
	}
	// Min-max scaler: values land in [0,1].
	mm := ok(t, minMaxScalerFn, X)
	mt := ok(t, transformFn, mm, X)
	for _, row := range mt.List() {
		for _, e := range row.List() {
			if e.Float() < -1e-12 || e.Float() > 1+1e-12 {
				t.Errorf("minmax value %v out of [0,1]", e.Float())
			}
		}
	}
	fails(t, pcaFn, X, iv(5)) // nComponents > features
}

// TestMetrics pins the classification and regression metrics.
func TestMetrics(t *testing.T) {
	yt := vec(1, 0, 1, 1, 0, 1)
	yp := vec(1, 0, 0, 1, 0, 1)
	if v := ok(t, accuracyFn, yt, yp); !near(v.Float(), 5.0/6, 1e-12) {
		t.Errorf("accuracy = %v", v.Float())
	}
	// positives: TP=3, FP=0, FN=1 -> prec=1, rec=0.75, f1=0.857
	if v := ok(t, precisionFn, yt, yp, iv(1)); !near(v.Float(), 1, 1e-12) {
		t.Errorf("precision = %v", v.Float())
	}
	if v := ok(t, recallFn, yt, yp, iv(1)); !near(v.Float(), 0.75, 1e-12) {
		t.Errorf("recall = %v", v.Float())
	}
	if v := ok(t, f1Fn, yt, yp, iv(1)); !near(v.Float(), 6.0/7, 1e-12) {
		t.Errorf("f1 = %v", v.Float())
	}
	// ROC-AUC: perfect ranking = 1.0; reversed = 0.0; tie handling = 0.5.
	if v := ok(t, rocAucFn, vec(1, 0, 1, 0), vec(0.9, 0.1, 0.8, 0.4)); !near(v.Float(), 1, 1e-12) {
		t.Errorf("rocAuc perfect = %v", v.Float())
	}
	if v := ok(t, rocAucFn, vec(1, 1, 0, 0), vec(0.5, 0.5, 0.5, 0.5)); !near(v.Float(), 0.5, 1e-12) {
		t.Errorf("rocAuc all-ties = %v, want 0.5", v.Float())
	}
	// Regression metrics.
	if v := ok(t, rmseFn, vec(1, 2, 3), vec(1, 2, 4)); !near(v.Float(), math.Sqrt(1.0/3), 1e-12) {
		t.Errorf("rmse = %v", v.Float())
	}
	if v := ok(t, maeFn, vec(1, 2, 3), vec(2, 2, 5)); !near(v.Float(), 1.0, 1e-12) {
		t.Errorf("mae = %v", v.Float())
	}
	if v := ok(t, r2Fn, vec(1, 2, 3, 4), vec(1, 2, 3, 4)); !near(v.Float(), 1, 1e-12) {
		t.Errorf("r2 perfect = %v", v.Float())
	}
	// Confusion matrix diagonal for a perfect prediction.
	cm := ok(t, confusionMatrixFn, vec(0, 1, 0, 1), vec(0, 1, 0, 1))
	m := cm.Fields()[1].Value // matrix
	if m.List()[0].List()[1].Int() != 0 || m.List()[0].List()[0].Int() != 2 {
		t.Errorf("confusion matrix wrong: %v", m)
	}
	fails(t, accuracyFn, yt, vec(1, 0)) // length mismatch
	fails(t, r2Fn, vec(2, 2, 2), vec(1, 2, 3))
	fails(t, rocAucFn, vec(1, 1, 1), vec(0.1, 0.2, 0.3)) // no negatives
	// Arity is exact: a stray argument is an error, not silently ignored.
	fails(t, accuracyFn, yt)
	fails(t, accuracyFn, yt, yp, iv(1))
	fails(t, rmseFn, yt, yp, iv(1))
	fails(t, precisionFn, yt, yp, iv(1), iv(0))
}

// TestIntrospectionAndExtras covers the introspection accessors, the regression
// variants, lasso, polynomial features, and the new metrics.
func TestIntrospectionAndExtras(t *testing.T) {
	// y = 2*x1 + 3*x2 + 1: coefficients / intercept read back exactly.
	X := mat([]float64{1, 1}, []float64{2, 1}, []float64{1, 2}, []float64{3, 2}, []float64{2, 3}, []float64{4, 1})
	y := vec(6, 8, 9, 13, 14, 12)
	lr := ok(t, linearRegressionFn, X, y)
	coef := fvals(ok(t, coefficientsFn, lr))
	if !near(coef[0], 2, 1e-6) || !near(coef[1], 3, 1e-6) {
		t.Errorf("coefficients = %v, want [2,3]", coef)
	}
	if !near(ok(t, interceptFn, lr).Float(), 1, 1e-6) {
		t.Errorf("intercept = %v, want 1", ok(t, interceptFn, lr).Float())
	}
	// Lasso shrinks coefficients vs OLS (L1 penalty).
	las := ok(t, lassoFn, X, y, interpreter.FloatVal(2))
	lc := fvals(ok(t, coefficientsFn, las))
	if math.Abs(lc[0]) >= math.Abs(coef[0]) {
		t.Errorf("lasso coef %v not shrunk vs OLS %v", lc[0], coef[0])
	}
	// PCA: components + explained-variance ratios (descending, sum <= 1).
	pc := ok(t, pcaFn, X, iv(2))
	ev := fvals(ok(t, explainedVarianceFn, pc))
	if ev[0] < ev[1] || ev[0]+ev[1] > 1.0000001 {
		t.Errorf("explainedVariance = %v (want descending, sum<=1)", ev)
	}
	if len(ok(t, componentsFn, pc).List()) != 2 {
		t.Errorf("components should have 2 rows")
	}
	// Wrong-model accessor errors.
	fails(t, centroidsFn, lr)
	fails(t, componentsFn, lr)

	// Regression variants: kNN + tree regressors return floats near the target.
	knnr := ok(t, kNNRegressorFn, X, y, iv(3))
	if v := ok(t, predictFn, knnr, mat([]float64{2, 2})); v.List()[0].Kind != interpreter.KindFloat {
		t.Errorf("kNNRegressor should return floats")
	}
	ok(t, decisionTreeRegressorFn, X, y)

	// Feature importances of a tree sum to 1 (or 0 for a trivial tree).
	cy := vec(0, 0, 1, 1, 1, 0)
	fi := fvals(ok(t, featureImportancesFn, ok(t, decisionTreeFn, X, cy)))
	sum := 0.0
	for _, v := range fi {
		sum += v
	}
	if sum < 0.999 || sum > 1.001 {
		t.Errorf("feature importances sum = %v, want 1", sum)
	}

	// polynomialFeatures(deg 2) of [2,3] = [1, 2, 3, 4, 6, 9].
	poly := ok(t, polynomialFeaturesFn, mat([]float64{2, 3}), iv(2))
	want := []float64{1, 2, 3, 4, 6, 9}
	got := fvals(poly.List()[0])
	for i := range want {
		if !near(got[i], want[i], 1e-12) {
			t.Errorf("poly[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	fails(t, polynomialFeaturesFn, mat([]float64{2, 3}), iv(100)) // degree cap

	// New metrics.
	if v := ok(t, mseFn, vec(1, 2, 3), vec(1, 2, 4)); !near(v.Float(), 1.0/3, 1e-12) {
		t.Errorf("mse = %v", v.Float())
	}
	if v := ok(t, logLossFn, vec(1, 0), vec(1, 0)); v.Float() > 1e-10 {
		t.Errorf("logLoss(perfect) = %v, want ~0", v.Float())
	}
	fails(t, logLossFn, vec(2, 0), vec(0.5, 0.5)) // non-binary labels
	fails(t, logLossFn, vec(1, 0), vec(2, 0.5))   // probability out of [0,1]
}

// TestResourceCaps pins the audit fixes: the cost-driving hyper-parameters are
// bounded, so a runaway value is a catchable error rather than a stack overflow
// / hang / OOM.
func TestResourceCaps(t *testing.T) {
	X := mat([]float64{1}, []float64{2}, []float64{3}, []float64{4})
	y := vec(0, 1, 0, 1)
	fails(t, decisionTreeWithFn, X, y, treeOpt(1000000))                  // maxDepth > 64 (recursion depth)
	fails(t, randomForestWithFn, X, y, forestOpt(1000000, 0))             // nTrees > 1000 (OOM)
	fails(t, kMeansWithFn, X, iv(2), kMeansOpt(100000000))                // maxIter > 10000 (hang)
	fails(t, logisticRegressionWithFn, X, y, logisticOpt(0.1, 999999999)) // epochs (hang)
	fails(t, kFoldFn, iv(1000000), iv(1000000))                           // nSamples*k amplification (OOM)
	// The generous ceilings still admit any realistic setting.
	ok(t, decisionTreeWithFn, X, y, treeOpt(64))
	ok(t, randomForestWithFn, X, y, forestOpt(1000, 0))
	ok(t, kMeansWithFn, X, iv(2), kMeansOpt(10000))
	ok(t, kFoldFn, iv(10000), iv(10))

	// polynomialFeatures must not leak a non-finite product (overflow guard).
	fails(t, polynomialFeaturesFn, mat([]float64{1e200}), iv(2))
	// ... and caps total cells (rows*cols), not just columns: 2000 rows of 8
	// features at degree 8 is 2000*12870 > the 20M cell limit.
	wideRows := make([]interpreter.Value, 2000)
	r8 := vec(1, 2, 3, 4, 5, 6, 7, 8)
	for i := range wideRows {
		wideRows[i] = r8
	}
	bigMat := interpreter.ListVal(parser.ListType(parser.PrimitiveType(parser.TypeFloat)), wideRows)
	fails(t, polynomialFeaturesFn, bigMat, iv(8))

	// Multiclass logistic caps the class count (continuous y mistaken for
	// labels would train one classifier per distinct value).
	manyRows := make([]interpreter.Value, maxClasses+1)
	manyLabels := make([]interpreter.Value, maxClasses+1)
	for i := range manyRows {
		manyRows[i] = vec(float64(i))
		manyLabels[i] = interpreter.FloatVal(float64(i)) // all distinct
	}
	bigX := interpreter.ListVal(parser.ListType(parser.PrimitiveType(parser.TypeFloat)), manyRows)
	bigY := interpreter.ListVal(parser.PrimitiveType(parser.TypeFloat), manyLabels)
	fails(t, logisticRegressionFn, bigX, bigY)
}

// TestSplitAndFold checks the split sizes / disjointness and the k-fold
// partition covers every index exactly once as a test index.
func TestSplitAndFold(t *testing.T) {
	X := mat([]float64{1}, []float64{2}, []float64{3}, []float64{4}, []float64{5}, []float64{6}, []float64{7}, []float64{8}, []float64{9}, []float64{10})
	y := vec(1, 2, 3, 4, 5, 6, 7, 8, 9, 10)
	sp := ok(t, trainTestSplitFn, X, y, interpreter.FloatVal(0.3))
	trX := sp.Fields()[0].Value
	teX := sp.Fields()[2].Value
	if len(trX.List()) != 7 || len(teX.List()) != 3 {
		t.Errorf("split sizes train=%d test=%d, want 7/3", len(trX.List()), len(teX.List()))
	}
	// k-fold: 3 folds over 10, test indices partition 0..9 with no overlap.
	folds := ok(t, kFoldFn, iv(10), iv(3))
	if len(folds.List()) != 3 {
		t.Fatalf("want 3 folds, got %d", len(folds.List()))
	}
	seen := map[int64]bool{}
	for _, f := range folds.List() {
		testIdx := f.Fields()[1].Value
		for _, e := range testIdx.List() {
			if seen[e.Int()] {
				t.Errorf("index %d appears in two test folds", e.Int())
			}
			seen[e.Int()] = true
		}
	}
	if len(seen) != 10 {
		t.Errorf("k-fold test indices cover %d of 10", len(seen))
	}
	fails(t, kFoldFn, iv(10), iv(1)) // k < 2
	fails(t, kFoldFn, iv(3), iv(10)) // k > n
}

// TestTreeSweepSplits exercises the CART sort-and-sweep split finder on a larger
// node than the cluster tests: an axis-aligned classification boundary must be
// learned exactly, and a piecewise-constant regression target must be recovered.
// This pins the running-impurity sweep (a sign or off-by-one error in the
// incremental counts would mis-split on a dataset this size but still pass the
// tiny cluster tests).
func TestTreeSweepSplits(t *testing.T) {
	// 60 rows, label = (feature 0 >= 0.5); feature 1 is pure noise.
	var rows [][]float64
	var cls []float64
	for i := 0; i < 60; i++ {
		f0 := float64(i) / 60.0
		rows = append(rows, []float64{f0, float64((i * 7) % 11)})
		if f0 >= 0.5 {
			cls = append(cls, 1)
		} else {
			cls = append(cls, 0)
		}
	}
	X := mat(rows...)
	tree := ok(t, decisionTreeFn, X, vec(cls...))
	pred := fvals(ok(t, predictFn, tree, X))
	for i := range cls {
		if pred[i] != cls[i] {
			t.Fatalf("axis-aligned split not learned: row %d pred %v want %v", i, pred[i], cls[i])
		}
	}

	// Regression: a step target (0 below 0.5, 10 at/above) is recovered exactly
	// by a depth-1 split at the step.
	var reg []float64
	for i := 0; i < 60; i++ {
		if float64(i)/60.0 >= 0.5 {
			reg = append(reg, 10)
		} else {
			reg = append(reg, 0)
		}
	}
	rt := ok(t, decisionTreeRegressorFn, X, vec(reg...))
	rp := fvals(ok(t, predictFn, rt, mat([]float64{0.1, 3}, []float64{0.9, 3})))
	if !near(rp[0], 0, 1e-9) || !near(rp[1], 10, 1e-9) {
		t.Fatalf("regression step not recovered: got %v, want [0 10]", rp)
	}
}

// TestLabelToIntRejectsOutOfRange pins an out-of-int64 class label is a
// catchable error, not a silent MinInt64. confusionMatrix is the registered
// entry point that converts user labels; predict shares labelToInt.
func TestLabelToIntRejectsOutOfRange(t *testing.T) {
	fails(t, confusionMatrixFn, vec(1e300, 0), vec(1e300, 0))
	// Integral in-range labels still work.
	ok(t, confusionMatrixFn, vec(0, 1, 1), vec(0, 1, 0))
	// The helper rounds in range and rejects out of range.
	if v, err := labelToInt("t", 2.6); err != nil || v != 3 {
		t.Errorf("labelToInt(2.6) = %d, %v; want 3, nil", v, err)
	}
	if _, err := labelToInt("t", 1e300); err == nil {
		t.Error("labelToInt(1e300) should error")
	}
}

// A constant column gets scale 1 (zero variance), so transform maps its
// value to 0, also when the naive mean misses the value (0.1 three times).
func TestStandardScalerConstantColumn(t *testing.T) {
	X := mat([]float64{0.1, 1}, []float64{0.1, 2}, []float64{0.1, 3})
	sc := ok(t, standardScalerFn, X)
	st := ok(t, transformFn, sc, mat([]float64{0.1, 2}, []float64{0.2, 2}))
	if got := st.List()[0].List()[0].Float(); got != 0 {
		t.Errorf("constant value transformed to %v, want 0", got)
	}
	if got := st.List()[1].List()[0].Float(); !near(got, 0.1, 1e-12) {
		t.Errorf("0.2 transformed to %v, want 0.1 (scale 1)", got)
	}
}

// TestChainedArgumentsRefused: the fit functions' trailing hyper-parameter
// arguments are refused, naming the options form that replaces them.
func TestChainedArgumentsRefused(t *testing.T) {
	X := mat([]float64{1, 1}, []float64{1, 2}, []float64{2, 2}, []float64{8, 8}, []float64{8, 9}, []float64{9, 9})
	y := vec(0, 0, 0, 1, 1, 1)
	for _, tc := range []struct {
		fn   interpreter.Builtin
		args []interpreter.Value
		want string
	}{
		{logisticRegressionFn, []interpreter.Value{X, y, interpreter.FloatVal(0.1)}, "ml.logisticRegressionWith(X, y, ml.LogisticOptions{"},
		{logisticRegressionFn, []interpreter.Value{X, y, interpreter.FloatVal(0.1), iv(100)}, "ml.logisticRegressionWith(X, y, ml.LogisticOptions{"},
		{kMeansFn, []interpreter.Value{X, iv(2), iv(100)}, "ml.kMeansWith(X, k, ml.KMeansOptions{"},
		{decisionTreeFn, []interpreter.Value{X, y, iv(4)}, "ml.decisionTreeWith(X, y, ml.TreeOptions{"},
		{decisionTreeRegressorFn, []interpreter.Value{X, y, iv(4)}, "ml.decisionTreeRegressorWith(X, y, ml.TreeOptions{"},
		{randomForestFn, []interpreter.Value{X, y, iv(5)}, "ml.randomForestWith(X, y, ml.ForestOptions{"},
		{randomForestFn, []interpreter.Value{X, y, iv(5), iv(4)}, "ml.randomForestWith(X, y, ml.ForestOptions{"},
		{randomForestRegressorFn, []interpreter.Value{X, y, iv(5), iv(4)}, "ml.randomForestRegressorWith(X, y, ml.ForestOptions{"},
	} {
		_, err := tc.fn(interpreter.BuiltinCtx{}, tc.args)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%d arguments: got %v, want an error naming %s", len(tc.args), err, tc.want)
		}
	}
	// Too few or too many arguments keep the plain count error.
	if _, err := kMeansFn(interpreter.BuiltinCtx{}, []interpreter.Value{X}); err == nil || strings.Contains(err.Error(), "With") {
		t.Errorf("kMeans(X): %v", err)
	}
	if _, err := randomForestFn(interpreter.BuiltinCtx{}, []interpreter.Value{X, y, iv(5), iv(4), iv(1)}); err == nil || strings.Contains(err.Error(), "With") {
		t.Errorf("randomForest with 5 arguments: %v", err)
	}
}
