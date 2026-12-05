// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package statslib

import (
	"math"
	"testing"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func intList(ns ...int64) runtime.Value {
	xs := make([]runtime.Value, len(ns))
	for i, n := range ns {
		xs[i] = runtime.IntVal(n)
	}
	return runtime.GenericListVal(xs)
}

func floatList(fs ...float64) runtime.Value {
	xs := make([]runtime.Value, len(fs))
	for i, f := range fs {
		xs[i] = runtime.FloatVal(f)
	}
	return runtime.GenericListVal(xs)
}

func call(t *testing.T, fn runtime.Builtin, args ...runtime.Value) runtime.Value {
	t.Helper()
	v, err := fn(runtime.BuiltinCtx{}, args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return v
}

func wantFloat(t *testing.T, v runtime.Value, want float64) {
	t.Helper()
	if v.Kind != runtime.KindFloat {
		t.Fatalf("expected float, got %s", v.Kind)
	}
	if math.Abs(v.Float()-want) > 1e-9 {
		t.Errorf("got %v, want %v", v.Float(), want)
	}
}

// TestReductions covers mean / median / variance / stddev / percentile on a known
// data set (the classic [2,4,4,4,5,5,7,9]: mean 5, pop-variance 4, stddev 2).
func TestReductions(t *testing.T) {
	xs := intList(2, 4, 4, 4, 5, 5, 7, 9)
	wantFloat(t, call(t, meanFn, xs), 5.0)
	wantFloat(t, call(t, medianFn, xs), 4.5)
	wantFloat(t, call(t, varianceFn, xs), 4.0)
	wantFloat(t, call(t, stddevFn, xs), 2.0)
	wantFloat(t, call(t, percentileFn, xs, runtime.IntVal(50)), 4.5)
	wantFloat(t, call(t, percentileFn, xs, runtime.IntVal(90)), 7.6)
	wantFloat(t, call(t, percentileFn, xs, runtime.IntVal(0)), 2.0)
	wantFloat(t, call(t, percentileFn, xs, runtime.IntVal(100)), 9.0)
}

// TestSelectionsPreserveKind: min / max / mode / sum keep the element kind.
func TestSelectionsPreserveKind(t *testing.T) {
	xs := intList(2, 4, 4, 4, 5, 5, 7, 9)
	if v := call(t, minFn, xs); v.Kind != runtime.KindInt || v.Int() != 2 {
		t.Errorf("min = %v, want int 2", v)
	}
	if v := call(t, maxFn, xs); v.Kind != runtime.KindInt || v.Int() != 9 {
		t.Errorf("max = %v, want int 9", v)
	}
	if v := call(t, modeFn, xs); v.Kind != runtime.KindInt || v.Int() != 4 {
		t.Errorf("mode = %v, want int 4", v)
	}
	if v := call(t, sumFn, xs); v.Kind != runtime.KindInt || v.Int() != 40 {
		t.Errorf("sum = %v, want int 40", v)
	}
	// Float list: sum stays float, min preserves float.
	fs := floatList(1.5, 2.5, 3.0)
	if v := call(t, sumFn, fs); v.Kind != runtime.KindFloat || math.Abs(v.Float()-7.0) > 1e-9 {
		t.Errorf("float sum = %v, want float 7.0", v)
	}
	if v := call(t, minFn, fs); v.Kind != runtime.KindFloat {
		t.Errorf("float min kind = %s, want float", v.Kind)
	}
}

// TestCorrelation: perfect positive / negative / with promotion.
func TestCorrelation(t *testing.T) {
	wantFloat(t, call(t, correlationFn, floatList(1, 2, 3, 4), floatList(2, 4, 6, 8)), 1.0)
	wantFloat(t, call(t, correlationFn, floatList(1, 2, 3, 4), floatList(8, 6, 4, 2)), -1.0)
	// int lists promote to float
	wantFloat(t, call(t, correlationFn, intList(1, 2, 3), intList(1, 2, 3)), 1.0)
}

// TestSumOverflowCatchable: an int sum that overflows int64 is an error, not a
// silent wrap.
func TestSumOverflowCatchable(t *testing.T) {
	if _, err := sumFn(runtime.BuiltinCtx{}, []runtime.Value{intList(math.MaxInt64, 1)}); err == nil {
		t.Fatal("expected an integer-overflow error")
	}
}

// TestErrors: the boundary rejections are all errors, not panics or NaN.
func TestErrors(t *testing.T) {
	empty := intList()
	cases := []struct {
		name string
		fn   func() (runtime.Value, error)
	}{
		{"mean empty", func() (runtime.Value, error) { return meanFn(runtime.BuiltinCtx{}, []runtime.Value{empty}) }},
		{"median empty", func() (runtime.Value, error) {
			return medianFn(runtime.BuiltinCtx{}, []runtime.Value{empty})
		}},
		{"mode empty", func() (runtime.Value, error) { return modeFn(runtime.BuiltinCtx{}, []runtime.Value{empty}) }},
		{"min empty", func() (runtime.Value, error) { return minFn(runtime.BuiltinCtx{}, []runtime.Value{empty}) }},
		{"percentile out of range", func() (runtime.Value, error) {
			return percentileFn(runtime.BuiltinCtx{}, []runtime.Value{intList(1, 2, 3), runtime.IntVal(150)})
		}},
		{"correlation length mismatch", func() (runtime.Value, error) {
			return correlationFn(runtime.BuiltinCtx{}, []runtime.Value{intList(1, 2, 3), intList(1, 2)})
		}},
		{"correlation zero variance", func() (runtime.Value, error) {
			return correlationFn(runtime.BuiltinCtx{}, []runtime.Value{intList(1, 1, 1), intList(1, 2, 3)})
		}},
		{"non-numeric element", func() (runtime.Value, error) {
			return meanFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.GenericListVal([]runtime.Value{runtime.StringVal("x")})})
		}},
		{"not a list", func() (runtime.Value, error) {
			return meanFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(5)})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := c.fn(); err == nil {
				t.Errorf("expected an error")
			}
		})
	}
}

// TestNonFiniteResultsRejected: a finite input whose magnitudes overflow the
// intermediate computation must yield a catchable error, not a NaN / Inf that
// could escape into the type system and corrupt comparisons.
func TestNonFiniteResultsRejected(t *testing.T) {
	huge := math.Pow(2, 1023) // 8.988e307, finite but near the float64 ceiling
	// Not constant: a constant list's mean is its value, exactly.
	big3 := floatList(huge, huge, huge/2)
	two := floatList(huge, -huge)
	single := []struct {
		name string
		fn   runtime.Builtin
		arg  runtime.Value
	}{
		// Sum-based reductions overflow their intermediates on huge magnitudes.
		// (percentile / quartiles / median are convex combinations bounded by the
		// input range, so they stay finite here - their guard is defensive.)
		// (mean, stddev, zscore, describe and correlation scale instead:
		// TestHugeMagnitudesRepresentable.)
		{"variance", varianceFn, big3},
		{"skewness", skewnessFn, two}, {"kurtosis", kurtosisFn, two},
		{"sum", sumFn, big3},
	}
	for _, c := range single {
		if _, err := c.fn(runtime.BuiltinCtx{}, []runtime.Value{c.arg}); err == nil {
			t.Errorf("%s over huge magnitudes should error (non-finite result), got none", c.name)
		}
	}
	// Two-list forms.
	if _, err := weightedMeanFn(runtime.BuiltinCtx{}, []runtime.Value{floatList(8.9), floatList(huge)}); err == nil {
		t.Error("weightedMean with an overflowing numerator should error")
	}
	// A normal input still succeeds (no false positives).
	if _, err := meanFn(runtime.BuiltinCtx{}, []runtime.Value{intList(1, 2, 3)}); err != nil {
		t.Errorf("mean of a normal list should succeed, got %v", err)
	}
}

// TestSumEmptyIsZero: the sum of an empty list is int 0 (well-defined).
func TestSumEmptyIsZero(t *testing.T) {
	if v := call(t, sumFn, intList()); v.Kind != runtime.KindInt || v.Int() != 0 {
		t.Errorf("sum([]) = %v, want int 0", v)
	}
}

// TestSampleVsPopulation: sample variance/stddev use n-1, population use n.
func TestSampleVsPopulation(t *testing.T) {
	xs := intList(2, 4, 4, 4, 5, 5, 7, 9)                        // sum sq dev = 32, n = 8
	wantFloat(t, call(t, varianceFn, xs), 4.0)                   // 32/8
	wantFloat(t, call(t, sampleVarianceFn, xs), 32.0/7.0)        // 32/7
	wantFloat(t, call(t, sampleStddevFn, xs), math.Sqrt(32.0/7)) // sqrt(32/7)
	// Sample variants need >= 2 elements.
	if _, err := sampleVarianceFn(runtime.BuiltinCtx{}, []runtime.Value{intList(5)}); err == nil {
		t.Error("sampleVariance of one element should error")
	}
}

// TestRangePreservesKind: range = max - min, int for an int list.
func TestRangePreservesKind(t *testing.T) {
	if v := call(t, rangeFn, intList(2, 9, 5)); v.Kind != runtime.KindInt || v.Int() != 7 {
		t.Errorf("range = %v, want int 7", v)
	}
	if v := call(t, rangeFn, floatList(1.5, 4.0)); v.Kind != runtime.KindFloat || math.Abs(v.Float()-2.5) > 1e-9 {
		t.Errorf("float range = %v, want float 2.5", v)
	}
}

// TestCovariance: population covariance of a perfectly linear pair.
func TestCovariance(t *testing.T) {
	wantFloat(t, call(t, covarianceFn, floatList(1, 2, 3, 4), floatList(2, 4, 6, 8)), 2.5)
}

// TestQuartilesIqrZscore: shape helpers returning lists / an interquartile range.
func TestQuartilesIqrZscore(t *testing.T) {
	xs := intList(2, 4, 4, 4, 5, 5, 7, 9)
	wantFloat(t, call(t, iqrFn, xs), 1.5) // p75 5.5 - p25 4.0
	q := call(t, quartilesFn, xs)
	if q.Kind != runtime.KindList || len(q.List()) != 3 {
		t.Fatalf("quartiles = %v, want a 3-element list", q)
	}
	wantFloat(t, q.List()[0], 4.0)
	wantFloat(t, q.List()[1], 4.5)
	wantFloat(t, q.List()[2], 5.5)
	z := call(t, zscoreFn, xs)
	if z.Kind != runtime.KindList || len(z.List()) != 8 {
		t.Fatalf("zscore = %v, want an 8-element list", z)
	}
	wantFloat(t, z.List()[0], -1.5) // (2-5)/2
	// A constant list has no z-score.
	if _, err := zscoreFn(runtime.BuiltinCtx{}, []runtime.Value{intList(3, 3, 3)}); err == nil {
		t.Error("zscore of a constant list should error")
	}
}

// TestSkewnessKurtosis: sign of skew, excess kurtosis (normal -> 0), constant errors.
func TestSkewnessKurtosis(t *testing.T) {
	// A right-skewed set (one large outlier) has positive skewness.
	if v := call(t, skewnessFn, intList(1, 2, 2, 3, 100)); v.Float() <= 0 {
		t.Errorf("skewness = %v, want positive", v.Float())
	}
	// A symmetric set has ~zero skewness.
	wantFloat(t, call(t, skewnessFn, floatList(1, 2, 3, 4, 5)), 0.0)
	// Excess kurtosis of a uniform-ish symmetric small set is negative (platykurtic).
	if v := call(t, kurtosisFn, floatList(1, 2, 3, 4, 5)); v.Float() >= 0 {
		t.Errorf("excess kurtosis = %v, want negative for this set", v.Float())
	}
	for _, fn := range []runtime.Builtin{skewnessFn, kurtosisFn} {
		if _, err := fn(runtime.BuiltinCtx{}, []runtime.Value{intList(3, 3, 3)}); err == nil {
			t.Error("shape stat of a constant list should error")
		}
	}
}

// TestSampleCovarianceMadWeightedModes: the remaining additions.
func TestSampleCovarianceMadWeightedModes(t *testing.T) {
	// Sample covariance = population * n/(n-1); pop cov of the linear pair is 2.5.
	wantFloat(t, call(t, sampleCovarianceFn, floatList(1, 2, 3, 4), floatList(2, 4, 6, 8)), 2.5*4/3)
	// mad([1,2,2,3,3,3,100]): median 3, |dev| median = 1.
	wantFloat(t, call(t, madFn, intList(1, 2, 2, 3, 3, 3, 100)), 1.0)
	// weighted mean of [90,80,70] with weights [3,1,1] = 420/5 = 84.
	wantFloat(t, call(t, weightedMeanFn, floatList(90, 80, 70), floatList(3, 1, 1)), 84.0)
	if _, err := weightedMeanFn(runtime.BuiltinCtx{}, []runtime.Value{floatList(1, 2), floatList(1, -1)}); err == nil {
		t.Error("weightedMean with zero-sum weights should error")
	}
	// modes returns every tied value in first-encountered order, preserving kind.
	m := call(t, modesFn, intList(2, 2, 5, 5, 7))
	if m.Kind != runtime.KindList || len(m.List()) != 2 || m.List()[0].Int() != 2 || m.List()[1].Int() != 5 {
		t.Errorf("modes = %v, want int list [2, 5]", m)
	}
}

// TestDescribe: the one-call Summary struct.
func TestDescribe(t *testing.T) {
	d := call(t, describeFn, intList(2, 4, 4, 4, 5, 5, 7, 9))
	if d.Kind != runtime.KindStruct || d.StructName() != "Summary" || d.StructNS() != "stats" {
		t.Fatalf("describe = %v, want a stats.Summary struct", d)
	}
	fields := map[string]runtime.Value{}
	for _, f := range d.Fields() {
		fields[f.Name] = f.Value
	}
	if fields["count"].Kind != runtime.KindInt || fields["count"].Int() != 8 {
		t.Errorf("count = %v, want int 8", fields["count"])
	}
	wantFloat(t, fields["min"], 2.0)
	wantFloat(t, fields["median"], 4.5)
	wantFloat(t, fields["mean"], 5.0)
	wantFloat(t, fields["max"], 9.0)
	wantFloat(t, fields["stddev"], 2.0)
	if _, err := describeFn(runtime.BuiltinCtx{}, []runtime.Value{intList()}); err == nil {
		t.Error("describe of an empty list should error")
	}
}

// TestGeometricHarmonicMean: values and the positivity requirement.
func TestGeometricHarmonicMean(t *testing.T) {
	wantFloat(t, call(t, geometricMeanFn, floatList(1, 4, 16)), 4.0)    // (1*4*16)^(1/3) = 4
	wantFloat(t, call(t, harmonicMeanFn, floatList(1, 2, 4)), 12.0/7.0) // 3/(1+0.5+0.25)
	for _, fn := range []runtime.Builtin{geometricMeanFn, harmonicMeanFn} {
		if _, err := fn(runtime.BuiltinCtx{}, []runtime.Value{floatList(1, -2, 3)}); err == nil {
			t.Error("mean of a non-positive element should error")
		}
	}
}

func TestSelectionLargeInts(t *testing.T) {
	// min/max/range/mode on ints above 2^53 must use exact comparison, not a
	// lossy float64 view that merges or mis-orders them.
	xs := runtime.ListVal(parser.PrimitiveType(parser.TypeInt), []runtime.Value{
		runtime.IntVal(9007199254740993), runtime.IntVal(9007199254740992),
		runtime.IntVal(1), runtime.IntVal(1),
	})
	args := []runtime.Value{xs}
	if mx, err := maxFn(runtime.BuiltinCtx{}, args); err != nil || mx.Int() != 9007199254740993 {
		t.Errorf("max = %d (err %v), want 9007199254740993", mx.Int(), err)
	}
	if mn, err := minFn(runtime.BuiltinCtx{}, args); err != nil || mn.Int() != 1 {
		t.Errorf("min = %d (err %v), want 1", mn.Int(), err)
	}
	if md, err := modeFn(runtime.BuiltinCtx{}, args); err != nil || md.Int() != 1 {
		t.Errorf("mode = %d (err %v), want 1", md.Int(), err)
	}
}

// TestHugeMagnitudesRepresentable: a mean, variance or standard deviation
// that fits a float comes back although the plain sum or the squares of the
// inputs would overflow; one that does not fit still throws.
func TestHugeMagnitudesRepresentable(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	call := func(fn runtime.Builtin, args ...runtime.Value) runtime.Value {
		t.Helper()
		v, err := fn(ctx, args)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	near := func(what string, got, want float64) {
		t.Helper()
		if !(math.Abs(got-want) <= 4*(math.Nextafter(want, math.Inf(1))-want)) {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	near("mean", call(meanFn, floatList(1.7e308, 1.6e308)).Float(), 1.65e308)
	near("mean of negatives", call(meanFn, floatList(-1.7e308, -1.6e308)).Float(), -1.65e308)
	near("variance", call(varianceFn, floatList(1e154, -1e154)).Float(), 1e308)
	near("stddev", call(stddevFn, floatList(1e200, -1e200)).Float(), 1e200)
	near("sampleStddev", call(sampleStddevFn, floatList(1e200, -1e200)).Float(), math.Sqrt2*1e200)
	near("sampleVariance", call(sampleVarianceFn, floatList(1e153, -1e153)).Float(), 2e306)
	// A deviation itself past the float range (max - mean > MaxFloat64).
	near("stddev, wide", call(stddevFn, floatList(-1.7e308, 1.7e308, 1.7e308)).Float(), 1.7e308*math.Sqrt(8.0/9))
	huge := math.Pow(2, 1023)
	big3 := floatList(huge, huge, huge/2)
	near("mean big3", call(meanFn, big3).Float(), huge/6*5)
	near("correlation big3", call(correlationFn, big3, big3).Float(), 1)
	z := call(zscoreFn, big3).List()
	near("zscore big3[2]", z[2].Float(), -math.Sqrt2)
	if _, err := describeFn(ctx, []runtime.Value{big3}); err != nil {
		t.Errorf("describe big3: %v", err)
	}
	// Not representable: still an error.
	if _, err := varianceFn(ctx, []runtime.Value{floatList(1e200, -1e200)}); err == nil {
		t.Error("variance 1e400 did not throw")
	}
}
