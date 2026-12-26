// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package statslib implements Jennifer's `stats` library: descriptive statistics
// over a `list of int` or `list of float`. Pure-value and dependency-free (Go
// stdlib only), so both binaries build it.
//
// Real-valued reductions (mean / median / variance / stddev / skewness /
// kurtosis / percentile / correlation / ...) return `float`. Selections that pick
// an element (min / max / mode / range) return that element's kind; `sum` returns
// `int` for an all-int list (overflow-checked) or `float`; `quartiles` / `zscore`
// return `list of float`, `modes` a list of the element kind, and `describe` a
// `stats.Summary` struct. `variance` / `stddev` / `covariance` and the moments are
// POPULATION (divide by n, NumPy's default); the `sample*` forms use n-1.
// `kurtosis` is EXCESS (normal distribution -> 0). An undefined result (empty
// list, out-of-range percentile, zero-variance shape/bivariate input, int-sum
// overflow, non-positive geometric/harmonic input) is a catchable error, not a
// NaN.
package statslib

import (
	"fmt"
	"math"
	"sort"

	mathlib "jennifer-lang.dev/jennifer/internal/lib/math"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// isFinite reports whether r is neither NaN nor infinite.
func isFinite(r float64) bool { return !math.IsNaN(r) && !math.IsInf(r, 0) }

// finiteResult wraps a computed float as a value, or - mirroring `math`'s strict
// stance - rejects a non-finite result (NaN or +/-Inf) as a catchable error. A
// finite input list whose magnitudes overflow the intermediate sums / powers
// (e.g. near 1.8e308) is the reachable trigger; without this a `stats` reduction
// could leak a NaN, which would then corrupt comparisons.
func finiteResult(name string, r float64) (runtime.Value, error) {
	if !isFinite(r) {
		return runtime.Null(), fmt.Errorf("stats.%s: result is undefined or infinite (input magnitudes overflow the computation)", name)
	}
	return runtime.FloatVal(r), nil
}

// floatListVal wraps a slice of float64 as a `list of float` value, rejecting a
// non-finite element (see finiteResult).
func floatListVal(name string, fs []float64) (runtime.Value, error) {
	for _, f := range fs {
		if !isFinite(f) {
			return runtime.Null(), fmt.Errorf("stats.%s: result is undefined or infinite (input magnitudes overflow the computation)", name)
		}
	}
	return rawFloatListVal(fs), nil
}

// rawFloatListVal wraps a slice of float64 as a `list of float` value.
func rawFloatListVal(fs []float64) runtime.Value {
	out := make([]runtime.Value, len(fs))
	for i, f := range fs {
		out[i] = runtime.FloatVal(f)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeFloat), out)
}

// percentileOf returns the p-th percentile (p in [0, 100]) of an
// ALREADY-SORTED slice by linear interpolation between the two nearest ranks.
func percentileOf(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 1 {
		return sorted[0]
	}
	rank := p / 100 * float64(n-1)
	lo := int(math.Floor(rank))
	hi := int(math.Ceil(rank))
	if lo == hi {
		return sorted[lo]
	}
	frac := rank - float64(lo)
	if d := sorted[hi] - sorted[lo]; !math.IsInf(d, 0) {
		return sorted[lo] + frac*d
	}
	return (1-frac)*sorted[lo] + frac*sorted[hi]
}

// sortedCopy returns a sorted copy of fs (leaving the input untouched).
func sortedCopy(fs []float64) []float64 {
	s := append([]float64(nil), fs...)
	sort.Float64s(s)
	return s
}

// medianOf returns the median of a non-empty slice (a copy is sorted internally).
func medianOf(fs []float64) float64 {
	return percentileOf(sortedCopy(fs), 50)
}

// centralMoment returns the k-th central moment (1/n) * sum((x - mean)^k).
func centralMoment(fs []float64, mean float64, k int) float64 {
	s := 0.0
	for _, f := range fs {
		d := f - mean
		p := 1.0
		for j := 0; j < k; j++ {
			p *= d
		}
		s += p
	}
	return s / float64(len(fs))
}

// LibraryName is the Jennifer name programs `use` to enable these functions and
// the namespace prefix at call sites.
const LibraryName = "stats"

// Install registers the stats builtins.
func Install(in runtime.Registry) {
	in.RegisterNamespaced(LibraryName, "mean", meanFn)
	in.RegisterNamespaced(LibraryName, "median", medianFn)
	in.RegisterNamespaced(LibraryName, "mode", modeFn)
	in.RegisterNamespaced(LibraryName, "variance", varianceFn)
	in.RegisterNamespaced(LibraryName, "stddev", stddevFn)
	in.RegisterNamespaced(LibraryName, "percentile", percentileFn)
	in.RegisterNamespaced(LibraryName, "min", minFn)
	in.RegisterNamespaced(LibraryName, "max", maxFn)
	in.RegisterNamespaced(LibraryName, "sum", sumFn)
	in.RegisterNamespaced(LibraryName, "correlation", correlationFn)
	// Sample (Bessel-corrected) spread, additional summaries, and shape helpers.
	in.RegisterNamespaced(LibraryName, "sampleVariance", sampleVarianceFn)
	in.RegisterNamespaced(LibraryName, "sampleStddev", sampleStddevFn)
	in.RegisterNamespaced(LibraryName, "range", rangeFn)
	in.RegisterNamespaced(LibraryName, "covariance", covarianceFn)
	in.RegisterNamespaced(LibraryName, "iqr", iqrFn)
	in.RegisterNamespacedOwned(LibraryName, "quartiles", quartilesFn)
	in.RegisterNamespacedOwned(LibraryName, "zscore", zscoreFn)
	in.RegisterNamespaced(LibraryName, "geometricMean", geometricMeanFn)
	in.RegisterNamespaced(LibraryName, "harmonicMean", harmonicMeanFn)
	// Shape, robust spread, weighting, multimodality, and a one-call summary.
	in.RegisterNamespaced(LibraryName, "skewness", skewnessFn)
	in.RegisterNamespaced(LibraryName, "kurtosis", kurtosisFn)
	in.RegisterNamespaced(LibraryName, "sampleCovariance", sampleCovarianceFn)
	in.RegisterNamespaced(LibraryName, "mad", madFn)
	in.RegisterNamespaced(LibraryName, "weightedMean", weightedMeanFn)
	in.RegisterNamespacedOwned(LibraryName, "modes", modesFn)
	in.RegisterNamespacedOwned(LibraryName, "describe", describeFn)

	// Distributions (pdf / pmf, cdf, quantile, sample) - the probability layer,
	// built on `math`'s regularized incomplete gamma / beta. Flat R-style names.
	in.RegisterNamespaced(LibraryName, "normalPdf", normalPdfFn)
	in.RegisterNamespaced(LibraryName, "normalCdf", normalCdfFn)
	in.RegisterNamespaced(LibraryName, "normalQuantile", normalQuantileFn)
	in.RegisterNamespaced(LibraryName, "normalSample", normalSampleFn)
	in.RegisterNamespaced(LibraryName, "tPdf", tPdfFn)
	in.RegisterNamespaced(LibraryName, "tCdf", tCdfFn)
	in.RegisterNamespaced(LibraryName, "tQuantile", tQuantileFn)
	in.RegisterNamespaced(LibraryName, "chiSquareCdf", chiSquareCdfFn)
	in.RegisterNamespaced(LibraryName, "chiSquareQuantile", chiSquareQuantileFn)
	in.RegisterNamespaced(LibraryName, "fCdf", fCdfFn)
	in.RegisterNamespaced(LibraryName, "fQuantile", fQuantileFn)
	in.RegisterNamespaced(LibraryName, "binomialPmf", binomialPmfFn)
	in.RegisterNamespaced(LibraryName, "binomialCdf", binomialCdfFn)
	in.RegisterNamespaced(LibraryName, "poissonPmf", poissonPmfFn)
	in.RegisterNamespaced(LibraryName, "poissonCdf", poissonCdfFn)

	// Inference: regression, confidence intervals, hypothesis tests, histogram.
	in.RegisterNamespacedOwned(LibraryName, "linearRegression", linearRegressionFn)
	in.RegisterNamespacedOwned(LibraryName, "confidenceInterval", confidenceIntervalFn)
	in.RegisterNamespacedOwned(LibraryName, "proportionCi", proportionCiFn)
	in.RegisterNamespacedOwned(LibraryName, "tTest", tTestFn)
	in.RegisterNamespacedOwned(LibraryName, "tTest2", tTest2Fn)
	in.RegisterNamespacedOwned(LibraryName, "chiSquareTest", chiSquareTestFn)
	in.RegisterNamespacedOwned(LibraryName, "fTest", fTestFn)
	in.RegisterNamespacedOwned(LibraryName, "anova", anovaFn)
	in.RegisterNamespacedOwned(LibraryName, "histogram", histogramFn)
	registerInferenceStructs(in)

	// stats.Summary is the struct describe() returns: the count plus the
	// five-number summary, the mean, and the population standard deviation.
	fl := types.PrimitiveType(types.TypeFloat)
	in.RegisterNamespacedStruct(LibraryName, "Summary", []types.Field{
		{Name: "count", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "min", Type: fl},
		{Name: "q1", Type: fl},
		{Name: "median", Type: fl},
		{Name: "mean", Type: fl},
		{Name: "q3", Type: fl},
		{Name: "max", Type: fl},
		{Name: "stddev", Type: fl},
	})
}

// numbers validates that args[i] is a list whose every element is int or float,
// returning the original values (so a selection can preserve int/float kind) and
// their float64 view (for arithmetic).
func numbers(name string, args []runtime.Value, i int) ([]runtime.Value, []float64, error) {
	v := args[i]
	if v.Kind != runtime.KindList {
		return nil, nil, fmt.Errorf("stats.%s: argument must be a list of int or float, got %s", name, v.Kind)
	}
	raw := v.List()
	fs := make([]float64, len(raw))
	for j, e := range raw {
		f, ok := e.AsFloat()
		if !ok {
			return nil, nil, fmt.Errorf("stats.%s: element %d must be int or float, got %s", name, j, e.Kind)
		}
		fs[j] = f
	}
	return raw, fs, nil
}

// arity1 checks that a single-list function received exactly one argument. The
// two-argument functions (correlation / covariance / weightedMean / ...) check
// their own count inline.
func arity1(name string, args []runtime.Value) error {
	if len(args) != 1 {
		return fmt.Errorf("stats.%s expects 1 argument (list), got %d", name, len(args))
	}
	return nil
}

// meanOf is the arithmetic mean, corrected by one pass over the residuals: the
// naive sum's rounding error left the mean of a constant list off its value
// (0.1 three times gave 0.10000000000000002), so the variance was not 0 and
// every "constant list" check missed. A constant list's mean is its value.
func meanOf(fs []float64) float64 {
	if len(fs) == 0 {
		return math.NaN()
	}
	constant := true
	for _, f := range fs {
		constant = constant && f == fs[0]
	}
	if constant {
		return fs[0]
	}
	m := correctedMean(fs, 1)
	if math.IsInf(m, 0) || math.IsNaN(m) {
		// The sum or a residual left the float range, though the mean of
		// finite values is representable: scale by the largest magnitude, as
		// linalg's l2 does. k = 1 above keeps ordinary results unchanged.
		if k := maxAbs(fs); k > 0 && !math.IsInf(k, 0) && !math.IsNaN(k) {
			return correctedMean(fs, k) * k
		}
	}
	return m
}

// correctedMean is the mean of fs/k, corrected by one pass over the residuals.
func correctedMean(fs []float64, k float64) float64 {
	n := float64(len(fs))
	s := 0.0
	for _, f := range fs {
		s += f / k
	}
	m := s / n
	r := 0.0
	for _, f := range fs {
		r += f/k - m
	}
	return m + r/n
}

// maxAbs is the largest magnitude in fs (NaN if one is NaN).
func maxAbs(fs []float64) float64 {
	k := 0.0
	for _, f := range fs {
		k = math.Max(k, math.Abs(f))
	}
	return k
}

// sqDev is the sum of squared deviations from m divided by div, as v*k*k: k is
// 1 unless a deviation or the squares leave the float range, at either end,
// when they are summed scaled by the largest magnitude k, so a variance or
// deviation that is representable still comes back (variance v*k*k, deviation
// sqrt(v)*k).
func sqDev(fs []float64, m, div float64) (v, k float64) {
	s := 0.0
	for _, f := range fs {
		d := f - m
		s += d * d
	}
	if math.IsInf(s, 0) || s < minSquares {
		if k := maxAbs(fs); k > 0 && !math.IsInf(k, 0) && !math.IsNaN(k) {
			t := 0.0
			for _, f := range fs {
				d := f/k - m/k
				t += d * d
			}
			return t / div, k
		}
	}
	return s / div, 1
}

// minSquares is the sum of squares below which a square may have been
// subnormal and lost digits.
const minSquares = 0x1p-960

// unitScaled returns fs * 2^-e, the largest magnitude in [0.5, 1), and e: a
// power of two changes no digit, and powers and products of the scaled values
// stay in the float range.
func unitScaled(fs []float64) ([]float64, int) {
	_, e := math.Frexp(maxAbs(fs))
	out := make([]float64, len(fs))
	for i, f := range fs {
		out[i] = math.Ldexp(f, -e)
	}
	return out, e
}

// popVariance is the population variance (sum of squared deviations / n).
func popVariance(fs []float64) float64 {
	v, k := sqDev(fs, meanOf(fs), float64(len(fs)))
	return v * k * k
}

// popStddev is the population standard deviation, representable also where
// the variance is not.
func popStddev(fs []float64) float64 {
	v, k := sqDev(fs, meanOf(fs), float64(len(fs)))
	return math.Sqrt(v) * k
}

func meanFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("mean", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("mean", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.mean: list is empty")
	}
	return finiteResult("mean", meanOf(fs))
}

func medianFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("median", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("median", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.median: list is empty")
	}
	sorted := append([]float64(nil), fs...)
	sort.Float64s(sorted)
	n := len(sorted)
	if n%2 == 1 {
		return finiteResult("median", sorted[n/2])
	}
	return finiteResult("median", (sorted[n/2-1]+sorted[n/2])/2)
}

// modeFn returns the most frequent element (by exact equality), preserving its
// int/float kind. On a tie the first element to reach the winning count wins.
// modeKey returns a comparable key that distinguishes values exactly for the
// mode counts: an int keys on its int64 (so two distinct ints above 2^53 are not
// merged into one bucket by a shared float64), a float on its float64.
func modeKey(e runtime.Value) any {
	if e.Kind == runtime.KindInt {
		return e.Int()
	}
	return e.Float()
}

func modeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("mode", args); err != nil {
		return runtime.Null(), err
	}
	raw, _, err := numbers("mode", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(raw) == 0 {
		return runtime.Null(), fmt.Errorf("stats.mode: list is empty")
	}
	counts := make(map[any]int, len(raw))
	bestIdx, bestCount := 0, 0
	for i, e := range raw {
		k := modeKey(e)
		counts[k]++
		if counts[k] > bestCount {
			bestCount = counts[k]
			bestIdx = i
		}
	}
	return raw[bestIdx].Copy(), nil
}

func varianceFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("variance", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("variance", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.variance: list is empty")
	}
	return finiteResult("variance", popVariance(fs))
}

func stddevFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("stddev", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("stddev", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.stddev: list is empty")
	}
	return finiteResult("stddev", popStddev(fs))
}

// percentileFn returns the p-th percentile (p in [0, 100]) by linear
// interpolation between the two nearest ranks (NumPy's default method).
func percentileFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("stats.percentile expects 2 arguments (list, p), got %d", len(args))
	}
	_, fs, err := numbers("percentile", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	p, ok := args[1].AsFloat()
	if !ok {
		return runtime.Null(), fmt.Errorf("stats.percentile: p must be int or float, got %s", args[1].Kind)
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.percentile: list is empty")
	}
	if p < 0 || p > 100 {
		return runtime.Null(), fmt.Errorf("stats.percentile: p must be in [0, 100], got %s", runtime.DisplayFloat(p))
	}
	return finiteResult("percentile", percentileOf(sortedCopy(fs), p))
}

// minFn / maxFn return the smallest / largest element, preserving its kind.
func minFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return extremum("min", args, false)
}

func maxFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return extremum("max", args, true)
}

func extremum(name string, args []runtime.Value, wantMax bool) (runtime.Value, error) {
	if err := arity1(name, args); err != nil {
		return runtime.Null(), err
	}
	raw, fs, err := numbers(name, args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.%s: list is empty", name)
	}
	bestIdx := 0
	for i := 1; i < len(fs); i++ {
		// Compare the original values exactly (not the lossy float64 view), so two
		// distinct ints above 2^53 are ordered correctly.
		cmp := runtime.CompareNumeric(raw[i], raw[bestIdx])
		if (wantMax && cmp > 0) || (!wantMax && cmp < 0) {
			bestIdx = i
		}
	}
	return raw[bestIdx].Copy(), nil
}

// sumFn returns the sum: int (overflow-checked) for an all-int list, else float.
// The sum of an empty list is int 0.
func sumFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("sum", args); err != nil {
		return runtime.Null(), err
	}
	raw, fs, err := numbers("sum", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	allInt := true
	for _, e := range raw {
		if e.Kind != runtime.KindInt {
			allInt = false
			break
		}
	}
	if allInt {
		var s int64
		for _, e := range raw {
			t := s + e.Int()
			// Same-sign operands whose sum flips sign overflowed int64.
			if (s > 0 && e.Int() > 0 && t < 0) || (s < 0 && e.Int() < 0 && t >= 0) {
				return runtime.Null(), fmt.Errorf("stats.sum: integer overflow")
			}
			s = t
		}
		return runtime.IntVal(s), nil
	}
	s := 0.0
	for _, f := range fs {
		s += f
	}
	return finiteResult("sum", s)
}

// correlationFn returns the Pearson correlation coefficient of two equal-length
// lists (>= 2 elements, each with non-zero spread), in [-1, 1].
func correlationFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("stats.correlation expects 2 arguments (list, list), got %d", len(args))
	}
	_, xs, err := numbers("correlation", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	_, ys, err := numbers("correlation", args, 1)
	if err != nil {
		return runtime.Null(), err
	}
	if len(xs) != len(ys) {
		return runtime.Null(), fmt.Errorf("stats.correlation: lists must be the same length (%d vs %d)", len(xs), len(ys))
	}
	if len(xs) < 2 {
		return runtime.Null(), fmt.Errorf("stats.correlation: need at least 2 elements, got %d", len(xs))
	}
	mx, my := meanOf(xs), meanOf(ys)
	// r is scale-invariant: divide the deviations by their largest magnitude so
	// neither the squares nor their product overflow or underflow.
	var ax, ay float64
	for i := range xs {
		ax = math.Max(ax, math.Abs(xs[i]-mx))
		ay = math.Max(ay, math.Abs(ys[i]-my))
	}
	if ax == 0 || ay == 0 {
		return runtime.Null(), fmt.Errorf("stats.correlation: undefined when a list has zero variance")
	}
	var cov, sx, sy float64
	for i := range xs {
		dx, dy := (xs[i]-mx)/ax, (ys[i]-my)/ay
		cov += dx * dy
		sx += dx * dx
		sy += dy * dy
	}
	r := cov / (math.Sqrt(sx) * math.Sqrt(sy))
	// Clamp tiny floating-point excursions past the mathematical [-1, 1] range.
	if r > 1 {
		r = 1
	} else if r < -1 {
		r = -1
	}
	return finiteResult("correlation", r)
}

// sampleVarianceOf is the sample (Bessel-corrected) variance: sum of squared
// deviations / (n-1). The caller guarantees len(fs) >= 2.
func sampleVarianceOf(fs []float64) float64 {
	v, k := sqDev(fs, meanOf(fs), float64(len(fs)-1))
	return v * k * k
}

// sampleStddevOf is the sample standard deviation, representable also where
// the sample variance is not.
func sampleStddevOf(fs []float64) float64 {
	v, k := sqDev(fs, meanOf(fs), float64(len(fs)-1))
	return math.Sqrt(v) * k
}

// sampleVarianceFn / sampleStddevFn are the n-1 (unbiased, inferential) companions
// to the population `variance` / `stddev`; they need at least 2 elements.
func sampleVarianceFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("sampleVariance", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("sampleVariance", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) < 2 {
		return runtime.Null(), fmt.Errorf("stats.sampleVariance: need at least 2 elements, got %d", len(fs))
	}
	return finiteResult("sampleVariance", sampleVarianceOf(fs))
}

func sampleStddevFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("sampleStddev", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("sampleStddev", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) < 2 {
		return runtime.Null(), fmt.Errorf("stats.sampleStddev: need at least 2 elements, got %d", len(fs))
	}
	return finiteResult("sampleStddev", sampleStddevOf(fs))
}

// rangeFn returns max - min (the spread), preserving the input kind: int for an
// all-int list (overflow-checked), float otherwise. Empty list errors.
func rangeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("range", args); err != nil {
		return runtime.Null(), err
	}
	raw, fs, err := numbers("range", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.range: list is empty")
	}
	loIdx, hiIdx := 0, 0
	for i := 1; i < len(fs); i++ {
		// Select the extremes by exact comparison of the original values, so a
		// large-int min/max is not mis-picked through the lossy float64 view.
		if runtime.CompareNumeric(raw[i], raw[loIdx]) < 0 {
			loIdx = i
		}
		if runtime.CompareNumeric(raw[i], raw[hiIdx]) > 0 {
			hiIdx = i
		}
	}
	allInt := true
	for _, e := range raw {
		if e.Kind != runtime.KindInt {
			allInt = false
			break
		}
	}
	if allInt {
		hi, lo := raw[hiIdx].Int(), raw[loIdx].Int()
		d := hi - lo
		// hi >= lo, so overflow only when a large-positive minus a large-negative
		// wraps to a negative difference.
		if hi >= 0 && lo < 0 && d < 0 {
			return runtime.Null(), fmt.Errorf("stats.range: integer overflow")
		}
		return runtime.IntVal(d), nil
	}
	return finiteResult("range", fs[hiIdx]-fs[loIdx])
}

// covarianceFn returns the POPULATION covariance (sum of paired deviations / n) of
// two equal-length, non-empty lists - the raw, units-aware companion to the
// normalized `correlation` (which divides by the standard deviations). It matches
// `variance`'s population convention; `sampleVariance` has no covariance analogue.
func covarianceFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("stats.covariance expects 2 arguments (list, list), got %d", len(args))
	}
	_, xs, err := numbers("covariance", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	_, ys, err := numbers("covariance", args, 1)
	if err != nil {
		return runtime.Null(), err
	}
	if len(xs) != len(ys) {
		return runtime.Null(), fmt.Errorf("stats.covariance: lists must be the same length (%d vs %d)", len(xs), len(ys))
	}
	if len(xs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.covariance: lists are empty")
	}
	mx, my := meanOf(xs), meanOf(ys)
	var cov float64
	for i := range xs {
		cov += (xs[i] - mx) * (ys[i] - my)
	}
	return finiteResult("covariance", cov/float64(len(xs)))
}

// iqrFn returns the interquartile range: the 75th percentile minus the 25th.
func iqrFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("iqr", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("iqr", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.iqr: list is empty")
	}
	sorted := sortedCopy(fs)
	return finiteResult("iqr", percentileOf(sorted, 75)-percentileOf(sorted, 25))
}

// quartilesFn returns the three quartiles [Q1, Q2, Q3] = [p25, p50, p75] as a
// `list of float`.
func quartilesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("quartiles", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("quartiles", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.quartiles: list is empty")
	}
	sorted := sortedCopy(fs)
	return floatListVal("quartiles", []float64{
		percentileOf(sorted, 25),
		percentileOf(sorted, 50),
		percentileOf(sorted, 75),
	})
}

// zscoreFn standardizes each element to (x - mean) / stddev (population), returning
// a `list of float`. A constant list (zero stddev) has no defined z-score.
func zscoreFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("zscore", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("zscore", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.zscore: list is empty")
	}
	m := meanOf(fs)
	sd := popStddev(fs)
	if sd == 0 {
		return runtime.Null(), fmt.Errorf("stats.zscore: undefined for a constant list (zero standard deviation)")
	}
	out := make([]float64, len(fs))
	for i, f := range fs {
		out[i] = (f - m) / sd
	}
	return floatListVal("zscore", out)
}

// geometricMeanFn returns the geometric mean (the n-th root of the product),
// computed via log-sum-exp so a long list does not overflow the product. Every
// element must be strictly positive.
func geometricMeanFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("geometricMean", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("geometricMean", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.geometricMean: list is empty")
	}
	sumLog := 0.0
	for i, f := range fs {
		if f <= 0 {
			return runtime.Null(), fmt.Errorf("stats.geometricMean: every element must be > 0 (element %d is %s)", i, runtime.DisplayFloat(f))
		}
		sumLog += mathlib.Ln(f)
	}
	return finiteResult("geometricMean", math.Exp(sumLog/float64(len(fs))))
}

// harmonicMeanFn returns the harmonic mean (n / sum of reciprocals). Every element
// must be strictly positive.
func harmonicMeanFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("harmonicMean", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("harmonicMean", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.harmonicMean: list is empty")
	}
	sumRecip := 0.0
	for i, f := range fs {
		if f <= 0 {
			return runtime.Null(), fmt.Errorf("stats.harmonicMean: every element must be > 0 (element %d is %s)", i, runtime.DisplayFloat(f))
		}
		sumRecip += 1 / f
	}
	if math.IsInf(sumRecip, 0) {
		// Subnormal elements: their reciprocals overflow, not the mean.
		// Taken relative to the smallest element, none does.
		// Not slices.Min: TinyGo's compiler cannot build that for 32-bit ARM.
		low := fs[0]
		for _, f := range fs {
			if f < low {
				low = f
			}
		}
		sumRecip = 0
		for _, f := range fs {
			sumRecip += low / f
		}
		return finiteResult("harmonicMean", low*(float64(len(fs))/sumRecip))
	}
	return finiteResult("harmonicMean", float64(len(fs))/sumRecip)
}

// skewnessFn returns the population skewness (the standardized 3rd central moment,
// Fisher-Pearson g1): 0 for a symmetric distribution, positive for a right tail.
func skewnessFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("skewness", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("skewness", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) < 2 {
		return runtime.Null(), fmt.Errorf("stats.skewness: need at least 2 elements, got %d", len(fs))
	}
	fs, _ = unitScaled(fs) // skewness has no unit
	m := meanOf(fs)
	m2 := centralMoment(fs, m, 2)
	if m2 == 0 {
		return runtime.Null(), fmt.Errorf("stats.skewness: undefined for a constant list (zero variance)")
	}
	m3 := centralMoment(fs, m, 3)
	return finiteResult("skewness", m3/(m2*math.Sqrt(m2)))
}

// kurtosisFn returns the **excess** kurtosis (standardized 4th central moment minus
// 3), so a normal distribution is 0; positive means heavier tails than normal.
func kurtosisFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("kurtosis", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("kurtosis", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) < 2 {
		return runtime.Null(), fmt.Errorf("stats.kurtosis: need at least 2 elements, got %d", len(fs))
	}
	fs, _ = unitScaled(fs) // kurtosis has no unit
	m := meanOf(fs)
	m2 := centralMoment(fs, m, 2)
	if m2 == 0 {
		return runtime.Null(), fmt.Errorf("stats.kurtosis: undefined for a constant list (zero variance)")
	}
	m4 := centralMoment(fs, m, 4)
	return finiteResult("kurtosis", m4/(m2*m2)-3)
}

// sampleCovarianceFn is the sample (Bessel-corrected, ÷ n-1) covariance, the
// companion to sampleVariance. Equal-length lists, >= 2 elements.
func sampleCovarianceFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("stats.sampleCovariance expects 2 arguments (list, list), got %d", len(args))
	}
	_, xs, err := numbers("sampleCovariance", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	_, ys, err := numbers("sampleCovariance", args, 1)
	if err != nil {
		return runtime.Null(), err
	}
	if len(xs) != len(ys) {
		return runtime.Null(), fmt.Errorf("stats.sampleCovariance: lists must be the same length (%d vs %d)", len(xs), len(ys))
	}
	if len(xs) < 2 {
		return runtime.Null(), fmt.Errorf("stats.sampleCovariance: need at least 2 elements, got %d", len(xs))
	}
	mx, my := meanOf(xs), meanOf(ys)
	var cov float64
	for i := range xs {
		cov += (xs[i] - mx) * (ys[i] - my)
	}
	return finiteResult("sampleCovariance", cov/float64(len(xs)-1))
}

// madFn returns the median absolute deviation: median(|x - median(xs)|), a robust
// (outlier-resistant) measure of spread.
func madFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("mad", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("mad", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.mad: list is empty")
	}
	med := medianOf(fs)
	dev := make([]float64, len(fs))
	for i, f := range fs {
		dev[i] = math.Abs(f - med)
	}
	return finiteResult("mad", medianOf(dev))
}

// weightedMeanFn returns the weighted mean sum(x_i * w_i) / sum(w_i). The value and
// weight lists must be the same non-empty length, and the weights must not sum to
// zero.
func weightedMeanFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("stats.weightedMean expects 2 arguments (values, weights), got %d", len(args))
	}
	_, xs, err := numbers("weightedMean", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	_, ws, err := numbers("weightedMean", args, 1)
	if err != nil {
		return runtime.Null(), err
	}
	if len(xs) != len(ws) {
		return runtime.Null(), fmt.Errorf("stats.weightedMean: values and weights must be the same length (%d vs %d)", len(xs), len(ws))
	}
	if len(xs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.weightedMean: lists are empty")
	}
	xs, ex := unitScaled(xs)
	ws, _ = unitScaled(ws)
	var num, den float64
	for i := range xs {
		num += xs[i] * ws[i]
		den += ws[i]
	}
	if den == 0 {
		return runtime.Null(), fmt.Errorf("stats.weightedMean: weights sum to zero")
	}
	return finiteResult("weightedMean", math.Ldexp(num/den, ex))
}

// modesFn returns every modal value (all elements tied for the highest frequency),
// in first-encountered order, preserving the input kind. `mode` returns just the
// first of these.
func modesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("modes", args); err != nil {
		return runtime.Null(), err
	}
	raw, _, err := numbers("modes", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(raw) == 0 {
		return runtime.Null(), fmt.Errorf("stats.modes: list is empty")
	}
	counts := make(map[any]int, len(raw))
	maxCount := 0
	for _, e := range raw {
		k := modeKey(e)
		counts[k]++
		if counts[k] > maxCount {
			maxCount = counts[k]
		}
	}
	seen := make(map[any]bool, len(counts))
	out := make([]runtime.Value, 0)
	for i, e := range raw {
		k := modeKey(e)
		if counts[k] == maxCount && !seen[k] {
			seen[k] = true
			out = append(out, raw[i].Copy())
		}
	}
	// A generic list (no recorded element type) is validated element-by-element at
	// the binding site, so a `list of int` result binds to `list of int`.
	return runtime.GenericListVal(out), nil
}

// describeFn returns a stats.Summary struct: the count, the five-number summary
// (min / Q1 / median / Q3 / max), the mean, and the population standard deviation.
func describeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arity1("describe", args); err != nil {
		return runtime.Null(), err
	}
	_, fs, err := numbers("describe", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if len(fs) == 0 {
		return runtime.Null(), fmt.Errorf("stats.describe: list is empty")
	}
	sorted := sortedCopy(fs)
	// The mean / stddev / percentile fields can overflow to +/-Inf (or NaN) on
	// magnitudes near 1.8e308; reject a non-finite summary rather than embedding it.
	stats := map[string]float64{
		"min":    sorted[0],
		"q1":     percentileOf(sorted, 25),
		"median": percentileOf(sorted, 50),
		"mean":   meanOf(fs),
		"q3":     percentileOf(sorted, 75),
		"max":    sorted[len(sorted)-1],
		"stddev": popStddev(fs),
	}
	for _, v := range stats {
		if !isFinite(v) {
			return runtime.Null(), fmt.Errorf("stats.describe: result is undefined or infinite (input magnitudes overflow the computation)")
		}
	}
	return runtime.NamespacedStructVal("stats", "Summary", []runtime.StructField{
		{Name: "count", Value: runtime.IntVal(int64(len(fs)))},
		{Name: "min", Value: runtime.FloatVal(stats["min"])},
		{Name: "q1", Value: runtime.FloatVal(stats["q1"])},
		{Name: "median", Value: runtime.FloatVal(stats["median"])},
		{Name: "mean", Value: runtime.FloatVal(stats["mean"])},
		{Name: "q3", Value: runtime.FloatVal(stats["q3"])},
		{Name: "max", Value: runtime.FloatVal(stats["max"])},
		{Name: "stddev", Value: runtime.FloatVal(stats["stddev"])},
	}), nil
}
