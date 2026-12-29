// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package statslib

import (
	"math"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestCorrelationExtremeMagnitudes: sx*sy overflowed to +Inf (r = 0) for data
// near 1e150, and underflowed to "zero variance" near 1e-170.
func TestCorrelationExtremeMagnitudes(t *testing.T) {
	want := math.Sqrt(300.0 / 301) // r of [0, 2, 1] and [0, 2, 1.1]
	for _, s := range []float64{1, 1e150, 1e-170, 1e300} {
		x, y := floatList(0, 2*s, s), floatList(0, 2*s, 1.1*s)
		v, err := correlationFn(runtime.BuiltinCtx{}, []runtime.Value{x, y})
		if err != nil || !near(v.Float(), want, 1e-12) {
			t.Errorf("scale %g: correlation = %v, %v; want %v", s, v.Float(), err, want)
		}
	}
	reg, err := linearRegressionFn(runtime.BuiltinCtx{}, []runtime.Value{floatList(0, 2e150, 1e150), floatList(0, 2e150, 1.1e150)})
	if err != nil {
		t.Fatal(err)
	}
	if r := field(t, reg, "r").Float(); !near(r, want, 1e-12) {
		t.Errorf("linearRegression r = %v, want %v", r, want)
	}
}

// TestMultipleRegressionRemoved: stats.multipleRegression is gone in 0.29.0
// (ml.linearRegression replaces it).
func TestMultipleRegressionRemoved(t *testing.T) {
	in := interpreter.New()
	Install(in)
	if in.LookupNamespacedBuiltin(LibraryName, "multipleRegression") != nil {
		t.Error("stats.multipleRegression is still registered")
	}
}

// relErr is |got - want| / |want|.
func relErr(got, want float64) float64 { return math.Abs(got-want) / math.Abs(want) }

// TestLargeParameterDensities pins tPdf, binomialPmf and poissonPmf against
// mpmath (50 digits). The lgamma-difference forms cancelled for a large
// parameter: tPdf(0, 1e15) was 8.66 (a density above 1), poissonPmf(1e15,
// 1e15) 8.9 times too large, binomialPmf(5e11, 1e12, 0.5) off by 1.7e-3.
func TestLargeParameterDensities(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	for _, c := range [][3]float64{ // t, df, density
		{0, 1e15, 0.3989422804014326},
		{1.5, 1e12, 0.12951759566587756},
		{30, 1e8, 1.4766266253398494e-196},
		{4, 1e5, 0.00013390484863400854},
		{1000, 10, 1.230401076418158e-28},
		{0.3, 0.5, 0.23819425165813704},
		{1.5, 1, 0.09794150344116637},
	} {
		v, err := tPdfFn(ctx, []runtime.Value{sf(c[0]), sf(c[1])})
		if err != nil || relErr(v.Float(), c[2]) > 1e-13 {
			t.Errorf("tPdf(%v, %v) = %v, %v; want %v", c[0], c[1], v.Float(), err, c[2])
		}
	}
	for _, c := range []struct {
		k, n    int64
		p, want float64
	}{
		{500_000_000_000, 1_000_000_000_000, 0.5, 7.978845608026659e-07},
		{300_000_000, 1_000_000_000, 0.3, 2.7529632778422573e-05},
		{10, 1_000_000_000, 1e-8, 0.1251100363466835},
		{0, 1_000_000_000_000, 1e-13, 0.9048374180359551},
		{3, 10, 0.3, 0.266827932},
		{2, 5, 0.999999, 9.999980000872668e-18},
	} {
		v, err := binomialPmfFn(ctx, []runtime.Value{si(c.k), si(c.n), sf(c.p)})
		if err != nil || relErr(v.Float(), c.want) > 1e-13 {
			t.Errorf("binomialPmf(%d, %d, %v) = %v, %v; want %v", c.k, c.n, c.p, v.Float(), err, c.want)
		}
	}
	for _, c := range []struct {
		k            int64
		lambda, want float64
	}{
		{1_000_000_000_000, 1e12, 3.9894228040139945e-07},
		{1_000_000_000_000_000, 1e15, 1.2615662610100799e-08},
		{1_000_000_000_000, 1.000001e12, 2.4197080517598433e-07},
		{1_000_000, 1e6, 0.00039894224715624404},
		{20, 2.5, 3.0685934366680707e-12},
		{5, 1e-3, 8.325004165278126e-18},
	} {
		v, err := poissonPmfFn(ctx, []runtime.Value{si(c.k), sf(c.lambda)})
		if err != nil || relErr(v.Float(), c.want) > 1e-13 {
			t.Errorf("poissonPmf(%d, %v) = %v, %v; want %v", c.k, c.lambda, v.Float(), err, c.want)
		}
	}
}

// TestTQuantileFarTail pins tQuantile against mpmath. The lower tail was
// inverted as 1 - cdf(-t) against 1 - p, so every p below ~1e-16 collapsed:
// tQuantile(1e-20, 10) was -108.24.
func TestTQuantileFarTail(t *testing.T) {
	for _, c := range [][3]float64{ // p, df, quantile
		{1e-300, 1, -3.1830988618379066e+299},
		{1e-10, 3, -2225.7692846830932},
		{1e-20, 10, -256.43469931852619},
		{1e-20, 1000, -9.4670448152559242},
		{1e-100, 1e6, -21.275865985490619},
		{0.975, 10, 2.2281388519862742},
		{0.999999, 3, 103.29946777942897},
	} {
		v, err := tQuantileFn(runtime.BuiltinCtx{}, []runtime.Value{sf(c[0]), sf(c[1])})
		if err != nil || relErr(v.Float(), c[2]) > 2e-13 {
			t.Errorf("tQuantile(%v, %v) = %v, %v; want %v", c[0], c[1], v.Float(), err, c[2])
		}
	}
}

// checkAt calls fn and compares its float result with a reference of 20
// digits (closed forms in 80-digit arithmetic).
func checkAt(t *testing.T, name string, fn runtime.Builtin, want, tol float64, args ...runtime.Value) {
	t.Helper()
	v, err := fn(runtime.BuiltinCtx{}, args)
	if err != nil {
		t.Errorf("%s: %v, want %v", name, err, want)
	} else if relErr(v.Float(), want) > tol {
		t.Errorf("%s = %v, want %v", name, v.Float(), want)
	}
}

// TestBinomialCdfSmallP: a small p keeps its digits; 1 - p had lost them, and
// binomialCdf(0, 1e17, 1e-17) was 1.
func TestBinomialCdfSmallP(t *testing.T) {
	for _, c := range []struct {
		k, n    int64
		p, want float64
	}{
		{0, 10_000_000_000, 1e-10, 0.36787944115304833613},
		{0, 1_000_000_000_000, 1e-12, 0.36787944117125838927},
		{0, 100_000_000_000_000_000, 1e-17, 0.36787944117144229344},
		{2, 1_000_000_000_000, 3e-12, 0.42319008112650742089},
		{5, 1_000_000, 2e-6, 0.98343649978758809375},
		{3, 10, 0.3, 0.64961071840000002962},
	} {
		checkAt(t, "binomialCdf", binomialCdfFn, c.want, 1e-13, si(c.k), si(c.n), sf(c.p))
	}
}

// TestFUpperTail: fCdf and fQuantile keep the upper tail; the argument of the
// incomplete beta rounds to 1 there, and fQuantile(1 - 1e-9, 1, 1) was 45
// times too small.
func TestFUpperTail(t *testing.T) {
	checkAt(t, "fCdf(1e17, 1, 1)", fCdfFn, 0.99999999798683151582, 1e-15, sf(1e17), sf(1), sf(1))
	checkAt(t, "fCdf(1e308, 2, 0.001)", fCdfFn, 0.30120548893268128886, 1e-13, sf(1e308), sf(2), sf(0.001))
	for _, c := range [][4]float64{ // p, d1, d2, quantile
		{0.999999999, 1, 1, 4.05284757493822230157e+17},
		{0.9999999, 1, 1, 4.05284734995992399572e+13},
		{0.5000001, 1, 1, 1.00000062831872777938},
		{0.25, 1, 1, 0.171572875253809902397},
		{1e-9, 1, 1, 2.46740110027233996611e-18},
		{0.999999, 2, 0.5, 2.49999999971244335486e+23},
		{0.9999999999, 2, 3, 6.96238136637241270040e+6},
		{0.3, 2, 7.5, 0.374188026565509775367},
		{0.999999999, 5, 2, 1.00000002758193226322e+9},
		{1e-10, 0.1, 2, 2.00000000000005247393e-199},
		{1e-300, 3, 2, 6.66666666666666677804e-201},
	} {
		checkAt(t, "fQuantile", fQuantileFn, c[3], 1e-12, sf(c[0]), sf(c[1]), sf(c[2]))
	}
}

// TestQuantileTinyResult: a quantile is found at any magnitude; 200 halvings
// of [0, 1] ended at 3.1e-61.
func TestQuantileTinyResult(t *testing.T) {
	for _, c := range [][3]float64{ // p, df, quantile
		{1e-10, 0.1, 1.16892641145733067276e-200},
		{1e-3, 0.05, 1.14596481045185624099e-120},
		{1e-30, 0.3, 1.25999252627701472695e-200},
		{1e-12, 2, 2.00000000000099995977e-12},
		{0.95, 2, 5.99146454710798021051},
	} {
		checkAt(t, "chiSquareQuantile", chiSquareQuantileFn, c[2], 1e-12, sf(c[0]), sf(c[1]))
	}
	for _, c := range []struct {
		x, n         int64
		field        string
		want, relTol float64
	}{
		{1, 1_000_000, "lower", 2.53178076637942003176e-8, 1e-12},
		{999_999, 1_000_000, "upper", 0.999999974682192336206, 1e-15},
		{1, 20, "lower", 1.26508949794980483154e-3, 1e-13},
	} {
		v, err := proportionCiFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal("clopper-pearson"), si(c.x), si(c.n), sf(0.95)})
		if err != nil {
			t.Fatal(err)
		}
		if got := field(t, v, c.field).Float(); relErr(got, c.want) > c.relTol {
			t.Errorf("clopper-pearson %d of %d: %s = %v, want %v", c.x, c.n, c.field, got, c.want)
		}
	}
}

// TestRegressionStdErrNearPerfect pins stdErr against exact rational
// arithmetic for y = 2x + 1 with +/-1e-8 of noise; the difference of the sums
// of squares made it 21 times too large.
func TestRegressionStdErrNearPerfect(t *testing.T) {
	xs, ys := make([]float64, 20), make([]float64, 20)
	for i := range xs {
		noise := 1e-8
		if i%2 == 0 {
			noise = -1e-8
		}
		xs[i], ys[i] = float64(i), 2*float64(i)+1+noise
	}
	for _, k := range []float64{1, 0x1p600, 0x1p-600} {
		sx, sy := make([]float64, 20), make([]float64, 20)
		for i := range xs {
			sx[i], sy[i] = xs[i]*k, ys[i]*k
		}
		v, err := linearRegressionFn(runtime.BuiltinCtx{}, []runtime.Value{floatList(sx...), floatList(sy...)})
		if err != nil {
			t.Fatalf("scale %g: %v", k, err)
		}
		if got := field(t, v, "slope").Float(); relErr(got, 2.0000000001503759512) > 1e-15 {
			t.Errorf("scale %g: slope %v", k, got)
		}
		if got := field(t, v, "intercept").Float() / k; relErr(got, 0.99999999857142845799) > 1e-14 {
			t.Errorf("scale %g: intercept %v", k, got)
		}
		if got := field(t, v, "stdErr").Float(); relErr(got, 4.07219996812270010461e-10) > 1e-6 {
			t.Errorf("scale %g: stdErr %v", k, got)
		}
	}
	// Timestamps: the residuals are free of the rounding of the mean.
	for i := range xs {
		xs[i], ys[i] = 1.7e9+float64(i)*60, 20+0.001*float64(i)*60
	}
	v, err := linearRegressionFn(runtime.BuiltinCtx{}, []runtime.Value{floatList(xs...), floatList(ys...)})
	if err != nil {
		t.Fatal(err)
	}
	if got := field(t, v, "stdErr").Float(); got > 1e-17 {
		t.Errorf("stdErr of an exact line = %v", got)
	}
}

// TestExtremeMagnitudes: a result that a float holds comes back although the
// powers, products or reciprocals on the way to it leave the float range.
func TestExtremeMagnitudes(t *testing.T) {
	const skew = 0.52800497921818777826 // of 1, 2, 5
	for _, k := range []float64{1, 1e-120, 1e-200, 1e100, 1e300} {
		checkAt(t, "skewness", skewnessFn, skew, 1e-13, floatList(k, 2*k, 5*k))
		checkAt(t, "kurtosis", kurtosisFn, -1.5, 1e-13, floatList(k, 2*k, 5*k))
		checkAt(t, "stddev", stddevFn, math.Sqrt(26.0/9)*k, 1e-13, floatList(k, 2*k, 5*k))
		checkAt(t, "sampleStddev", sampleStddevFn, math.Sqrt(13.0/3)*k, 1e-13, floatList(k, 2*k, 5*k))
		checkAt(t, "weightedMean", weightedMeanFn, 4.125*k, 1e-13, floatList(k, 2*k, 5*k), floatList(k, k, 6*k))
		checkAt(t, "harmonicMean", harmonicMeanFn, 30.0/17*k, 1e-13, floatList(k, 2*k, 5*k))
		// The interval is mean +/- t(0.975, 2) * sqrt(13/3) / sqrt(3).
		v, err := confidenceIntervalFn(runtime.BuiltinCtx{}, []runtime.Value{floatList(k, 2*k, 5*k), sf(0.95)})
		if want := (8.0/3 + 4.30265272974946*math.Sqrt(13)/3) * k; err != nil || relErr(field(t, v, "upper").Float(), want) > 1e-12 {
			t.Errorf("confidenceInterval at %g: %v, want upper %v", k, err, want)
		}
	}
	checkAt(t, "kurtosis", kurtosisFn, -1, 1e-13, floatList(0x1p1023, -0x1p1023, 0, 0))
	checkAt(t, "harmonicMean", harmonicMeanFn, 1e-310, 1e-13, floatList(1e-310, 1e-310))
	checkAt(t, "harmonicMean", harmonicMeanFn, 2e-310, 1e-13, floatList(1e-310, 1))
	checkAt(t, "percentile", percentileFn, 0.85e308, 1e-13, floatList(-1.7e308, 1.7e308), sf(75))
}

// TestSubnormalArguments: Go's amd64 math.Log is off for a subnormal argument
// (by up to 5%), and the refinement of the normal quantile overflowed there.
func TestSubnormalArguments(t *testing.T) {
	checkAt(t, "geometricMean", geometricMeanFn, 1e-310, 1e-12, floatList(1e-310, 1e-310))
	for _, c := range [][2]float64{ // p, quantile (Mills ratio, 50 digits)
		{1e-300, -37.047096299361199236547},
		{1e-307, -37.479332564321576599797},
		{1e-310, -37.663060331949523731891},
		{1e-320, -38.269125343032651018181},
		{5e-324, -38.467405617144346250784},
	} {
		tol := 1e-13
		if c[0] < 1e-315 {
			tol = 1e-8 // the CDF has few digits left
		}
		checkAt(t, "normalQuantile", normalQuantileFn, c[1], tol, sf(c[0]), sf(0), sf(1))
	}
}

// TestModeMixedNumbers: an int and the equal float count as one value; the
// first occurrence is returned.
func TestModeMixedNumbers(t *testing.T) {
	xs := runtime.GenericListVal([]runtime.Value{runtime.FloatVal(2.5), runtime.IntVal(1), runtime.FloatVal(1), runtime.FloatVal(2.5), runtime.FloatVal(1)})
	if got := call(t, modeFn, xs).Display(); got != "1" {
		t.Errorf("mode = %s, want 1", got)
	}
	if got := call(t, modesFn, xs).Display(); got != "[1]" {
		t.Errorf("modes = %s, want [1]", got)
	}
	big := intList(1<<53, 1<<53+1, 1<<53+1)
	if got := call(t, modeFn, big).Int(); got != 1<<53+1 {
		t.Errorf("mode of ints above 2^53 = %d", got)
	}
}

// TestMedianNoOverflow: the median of two huge values is representable.
func TestMedianNoOverflow(t *testing.T) {
	if got := call(t, medianFn, floatList(1.7e308, 1.7e308)).Float(); got != 1.7e308 {
		t.Errorf("median = %v", got)
	}
	wantFloat(t, call(t, medianFn, floatList(4, 1, 3, 2)), 2.5)
}
