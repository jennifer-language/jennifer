// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Probability distributions for the `stats` library: the pdf / pmf, cdf, and
// quantile (inverse cdf) of the distributions statistical inference is built on
// - normal, Student's t, chi-square, F, binomial, Poisson. The continuous CDFs
// reduce to the regularized incomplete gamma / beta exposed from `math`;
// the quantiles invert them numerically (Acklam's rational
// approximation for the normal, bracketed bisection for the rest). Sampling
// draws on `math`'s shared random source. Strict, like the rest of `stats`: an
// out-of-domain parameter or a probability outside [0, 1] is a catchable error,
// never a NaN.
package statslib

import (
	"fmt"
	"math"

	mathlib "jennifer-lang.dev/jennifer/internal/lib/math"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// clamp01 pins a value to [0, 1] - a CDF is in [0, 1] by definition, so the
// last-ULP excursions the regularized incomplete functions can produce at the
// extreme edges are corrected here.
func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

// scalars reads exactly `want` numeric (int or float) scalar arguments, erroring
// on a wrong count or a non-numeric operand.
func scalars(name string, args []runtime.Value, want int) ([]float64, error) {
	if len(args) != want {
		return nil, fmt.Errorf("stats.%s expects %d arguments, got %d", name, want, len(args))
	}
	fs := make([]float64, want)
	for i, a := range args {
		f, ok := a.AsFloat()
		if !ok {
			return nil, fmt.Errorf("stats.%s: argument %d must be int or float, got %s", name, i+1, a.Kind)
		}
		fs[i] = f
	}
	return fs, nil
}

// cdfResult wraps a CDF value in the strict contract: a non-converged internal
// series / continued fraction, or a non-finite value, is a catchable error; a
// finite value is clamped into [0, 1].
func cdfResult(name string, v float64, ok bool) (runtime.Value, error) {
	if !ok {
		return runtime.Null(), fmt.Errorf("stats.%s: did not converge for the given parameters", name)
	}
	if !isFinite(v) {
		return runtime.Null(), fmt.Errorf("stats.%s: result is undefined or infinite", name)
	}
	return runtime.FloatVal(clamp01(v)), nil
}

// --- standard-normal building blocks ---

// stdNormalCdf is Phi(z) = 0.5*erfc(-z/sqrt2).
func stdNormalCdf(z float64) float64 { return 0.5 * math.Erfc(-z/math.Sqrt2) }

// stdNormalInv is the inverse standard-normal CDF (the probit) by Acklam's
// rational approximation plus one Halley refinement, accurate to full double
// precision on (0, 1). p must be in (0, 1) (checked by the caller).
func stdNormalInv(p float64) float64 {
	a := [...]float64{-3.969683028665376e+01, 2.209460984245205e+02, -2.759285104469687e+02, 1.383577518672690e+02, -3.066479806614716e+01, 2.506628277459239e+00}
	b := [...]float64{-5.447609879822406e+01, 1.615858368580409e+02, -1.556989798598866e+02, 6.680131188771972e+01, -1.328068155288572e+01}
	c := [...]float64{-7.784894002430293e-03, -3.223964580411365e-01, -2.400758277161838e+00, -2.549732539343734e+00, 4.374664141464968e+00, 2.938163982698783e+00}
	d := [...]float64{7.784695709041462e-03, 3.224671290700398e-01, 2.445134137142996e+00, 3.754408661907416e+00}
	const plow = 0.02425
	const phigh = 1 - plow
	var x float64
	switch {
	case p < plow:
		q := math.Sqrt(-2 * mathlib.Ln(p))
		x = (((((c[0]*q+c[1])*q+c[2])*q+c[3])*q+c[4])*q + c[5]) / ((((d[0]*q+d[1])*q+d[2])*q+d[3])*q + 1)
	case p <= phigh:
		q := p - 0.5
		r := q * q
		x = (((((a[0]*r+a[1])*r+a[2])*r+a[3])*r+a[4])*r + a[5]) * q / (((((b[0]*r+b[1])*r+b[2])*r+b[3])*r+b[4])*r + 1)
	default:
		q := math.Sqrt(-2 * math.Log(1-p))
		x = -(((((c[0]*q+c[1])*q+c[2])*q+c[3])*q+c[4])*q + c[5]) / ((((d[0]*q+d[1])*q+d[2])*q+d[3])*q + 1)
	}
	// One Halley step against the true CDF for full precision.
	e := stdNormalCdf(x) - p
	u := e * math.Sqrt(2*math.Pi) * math.Exp(x*x/2)
	if !isFinite(u) {
		// exp(x^2/2) overflows past |x| = 37.7 (p below 1e-310).
		h := math.Exp(x * x / 4)
		u = e * h * math.Sqrt(2*math.Pi) * h
	}
	return x - u/(1+x*u/2)
}

// bisectCdf inverts a monotone-increasing CDF for the probability p, over the
// bracket [lo, hi], lo >= 0, on which cdf(lo) <= p <= cdf(hi). The bracket
// shrinks to two adjacent floats. A quantile can lie at any magnitude (that of
// chi-square with df 0.1 at p = 1e-10 is 1e-200), so while the bounds differ by
// more than a factor of 4 the exponent is halved, not the interval. The cdf
// callback returns a convergence flag; a false aborts the inversion.
func bisectCdf(cdf func(float64) (float64, bool), p, lo, hi float64) (float64, bool) {
	for {
		var mid float64
		switch {
		case hi/4 <= lo || hi > 0.5 && lo == 0:
			mid = lo + (hi-lo)/2
		case lo == 0:
			mid = math.Max(hi*hi, math.SmallestNonzeroFloat64)
		default:
			mid = math.Sqrt(lo) * math.Sqrt(hi)
		}
		if mid <= lo || mid >= hi {
			return hi, true
		}
		v, ok := cdf(mid)
		if !ok {
			return 0, false
		}
		if v < p {
			lo = mid
		} else {
			hi = mid
		}
	}
}

// bracketPositive finds an upper bound hi >= 0 with cdf(hi) >= p for a CDF
// supported on [0, inf), doubling from 1. It gives up past 1e300 (returns
// false), which only a pathological p (>= 1) or a broken cdf reaches.
func bracketPositive(cdf func(float64) (float64, bool), p float64) (float64, bool) {
	hi := 1.0
	for hi < 1e300 {
		v, ok := cdf(hi)
		if !ok {
			return 0, false
		}
		if v >= p {
			return hi, true
		}
		hi *= 2
	}
	return 0, false
}

// checkProb rejects a quantile probability outside the open interval (0, 1) -
// the boundaries map to +/-infinity for an unbounded support.
func checkProb(name string, p float64) error {
	if p <= 0 || p >= 1 {
		return fmt.Errorf("stats.%s: probability must be in (0, 1), got %s", name, runtime.DisplayFloat(p))
	}
	return nil
}

// --- Normal ---

func normalPdfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("normalPdf", args, 3)
	if err != nil {
		return runtime.Null(), err
	}
	x, mean, sd := a[0], a[1], a[2]
	if sd <= 0 {
		return runtime.Null(), fmt.Errorf("stats.normalPdf: sd must be positive, got %s", runtime.DisplayFloat(sd))
	}
	z := (x - mean) / sd
	return finiteResult("normalPdf", math.Exp(-0.5*z*z)/(sd*math.Sqrt(2*math.Pi)))
}

func normalCdfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("normalCdf", args, 3)
	if err != nil {
		return runtime.Null(), err
	}
	x, mean, sd := a[0], a[1], a[2]
	if sd <= 0 {
		return runtime.Null(), fmt.Errorf("stats.normalCdf: sd must be positive, got %s", runtime.DisplayFloat(sd))
	}
	return cdfResult("normalCdf", stdNormalCdf((x-mean)/sd), true)
}

func normalQuantileFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("normalQuantile", args, 3)
	if err != nil {
		return runtime.Null(), err
	}
	p, mean, sd := a[0], a[1], a[2]
	if sd <= 0 {
		return runtime.Null(), fmt.Errorf("stats.normalQuantile: sd must be positive, got %s", runtime.DisplayFloat(sd))
	}
	if err := checkProb("normalQuantile", p); err != nil {
		return runtime.Null(), err
	}
	return finiteResult("normalQuantile", mean+sd*stdNormalInv(p))
}

func normalSampleFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("normalSample", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	mean, sd := a[0], a[1]
	if sd <= 0 {
		return runtime.Null(), fmt.Errorf("stats.normalSample: sd must be positive, got %s", runtime.DisplayFloat(sd))
	}
	// Box-Muller: one standard-normal draw from two uniforms (u1 in (0, 1]).
	u1 := 1 - mathlib.SharedFloat64()
	u2 := mathlib.SharedFloat64()
	z := math.Sqrt(-2*math.Log(u1)) * math.Cos(2*math.Pi*u2)
	return finiteResult("normalSample", mean+sd*z)
}

// --- Student's t ---

// tIncBeta returns I_x(df/2, 1/2) with x = df / (df + t^2): the two-sided
// tail P(|T| > |t|). Past |t| = 1e150, t^2 overflows and x underflows (a
// Cauchy quantile at p = 1e-300 is -3.2e299), so the leading term of the
// series, x^a / (a B(a, 1/2)) with ln x = ln df - 2 ln|t|, is used; its
// relative error is O(x) < 1e-290.
func tIncBeta(t, df float64) (float64, bool) {
	if math.Abs(t) < 1e150 {
		ib, ok := mathlib.RegularizedIncBetaC(df/(df+t*t), t*t/(df+t*t), df/2, 0.5)
		return ib, ok && isFinite(ib)
	}
	a := df / 2
	lnx := mathlib.Ln(df) - 2*math.Log(math.Abs(t))
	return math.Exp(a*lnx - math.Log(a) - mathlib.LogBeta(a, 0.5)), true
}

// tCdfStd returns the Student-t CDF at t with df degrees of freedom, plus a
// convergence flag from the incomplete beta.
func tCdfStd(t, df float64) (float64, bool) {
	ib, ok := tIncBeta(t, df)
	// The exported incomplete beta returns the raw value; fold a finiteness
	// check into the ok flag so a non-finite result (extreme parameters) can
	// never leak into a CDF or a downstream p-value.
	if !ok || !isFinite(ib) {
		return 0, false
	}
	if t <= 0 {
		return 0.5 * ib, true
	}
	return 1 - 0.5*ib, true
}

// tSfTwoSidedStd returns the two-sided t tail 2*(1 - tCdf(|t|)) at t, computed
// directly as I_x(df/2, 1/2) with x = df/(df + t^2) - the identity that lets the
// incomplete beta compute the small tail without the 1 - CDF cancellation.
func tSfTwoSidedStd(t, df float64) (float64, bool) {
	ib, ok := tIncBeta(t, df)
	if !ok || !isFinite(ib) {
		return 0, false
	}
	return ib, true
}

func tPdfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("tPdf", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	t, df := a[0], a[1]
	if df <= 0 {
		return runtime.Null(), fmt.Errorf("stats.tPdf: df must be positive, got %s", runtime.DisplayFloat(df))
	}
	return finiteResult("tPdf", tPdf(t, df))
}

// tPdf is the Student-t density in Loader's form (R's dt): the ratio
// Gamma((df+1)/2) / Gamma(df/2) goes through stirlerr / bd0, because the lgamma
// difference cancels for large df (tPdf(0, 1e15) came out above 8).
func tPdf(x, n float64) float64 {
	t := -mathlib.Bd0(n/2, (n+1)/2) + mathlib.Stirlerr((n+1)/2) - mathlib.Stirlerr(n/2)
	x2n := x * x / n
	var u, lx2n float64 // lx2n = ln(1 + x^2/n) / 2
	large := x2n > 1/0x1p-52
	switch {
	case large:
		lx2n = math.Log(math.Abs(x)) - math.Log(n)/2
		u = n * lx2n
	case x2n > 0.2:
		lx2n = math.Log(1+x2n) / 2
		u = n * lx2n
	default:
		lx2n = math.Log1p(x2n) / 2
		u = -mathlib.Bd0(n/2, (n+x*x)/2) + x*x/2
	}
	inv := math.Exp(-lx2n)
	if large {
		inv = math.Sqrt(n) / math.Abs(x)
	}
	return math.Exp(t-u) / math.Sqrt(2*math.Pi) * inv
}

func tCdfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("tCdf", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	t, df := a[0], a[1]
	if df <= 0 {
		return runtime.Null(), fmt.Errorf("stats.tCdf: df must be positive, got %s", runtime.DisplayFloat(df))
	}
	v, ok := tCdfStd(t, df)
	return cdfResult("tCdf", v, ok)
}

func tQuantileFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("tQuantile", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	p, df := a[0], a[1]
	if df <= 0 {
		return runtime.Null(), fmt.Errorf("stats.tQuantile: df must be positive, got %s", runtime.DisplayFloat(df))
	}
	if err := checkProb("tQuantile", p); err != nil {
		return runtime.Null(), err
	}
	v, ok := tQuantile(p, df)
	if !ok {
		return runtime.Null(), fmt.Errorf("stats.tQuantile: did not converge for the given parameters")
	}
	return finiteResult("tQuantile", v)
}

// tQuantile inverts the t CDF by its symmetry about 0: it solves the upper
// tail 0.5 * I_x(df/2, 1/2) = q for t >= 0, with q = p below 0.5 (result
// mirrored) and q = 1 - p above (exact for p >= 0.5). Bisecting the tail
// itself keeps a small q's digits; inverting 1 - cdf(-t) against 1 - p lost
// every p below ~1e-16.
func tQuantile(p, df float64) (float64, bool) {
	if p == 0.5 {
		return 0, true
	}
	q := p
	if p > 0.5 {
		q = 1 - p
	}
	// -tail(t) is increasing in t; invert it against -q.
	negTail := func(t float64) (float64, bool) {
		v, ok := tSfTwoSidedStd(t, df)
		return -0.5 * v, ok
	}
	hi, ok := bracketPositive(negTail, -q)
	if !ok {
		return 0, false
	}
	r, ok := bisectCdf(negTail, -q, 0, hi)
	if p < 0.5 {
		r = -r
	}
	return r, ok
}

// --- Chi-square ---

// chiSquareCdfStd returns the chi-square CDF at x with df degrees of freedom.
func chiSquareCdfStd(x, df float64) (float64, bool) {
	if x <= 0 {
		return 0, true
	}
	v, ok := mathlib.RegularizedGammaP(df/2, x/2)
	return v, ok && isFinite(v)
}

// chiSquareSfStd returns the chi-square upper tail (survival function) 1 - CDF at
// x, computed directly as Q(df/2, x/2) rather than 1 - P, so an extreme-tail
// p-value (a chi-square goodness-of-fit far from the mean) keeps its precision
// instead of flushing to 0.
func chiSquareSfStd(x, df float64) (float64, bool) {
	if x <= 0 {
		return 1, true
	}
	v, ok := mathlib.RegularizedGammaQ(df/2, x/2)
	return v, ok && isFinite(v)
}

func chiSquareCdfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("chiSquareCdf", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	x, df := a[0], a[1]
	if df <= 0 {
		return runtime.Null(), fmt.Errorf("stats.chiSquareCdf: df must be positive, got %s", runtime.DisplayFloat(df))
	}
	if x < 0 {
		return runtime.Null(), fmt.Errorf("stats.chiSquareCdf: x must be non-negative, got %s", runtime.DisplayFloat(x))
	}
	v, ok := chiSquareCdfStd(x, df)
	return cdfResult("chiSquareCdf", v, ok)
}

func chiSquareQuantileFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("chiSquareQuantile", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	p, df := a[0], a[1]
	if df <= 0 {
		return runtime.Null(), fmt.Errorf("stats.chiSquareQuantile: df must be positive, got %s", runtime.DisplayFloat(df))
	}
	if err := checkProb("chiSquareQuantile", p); err != nil {
		return runtime.Null(), err
	}
	cdf := func(x float64) (float64, bool) { return chiSquareCdfStd(x, df) }
	hi, ok := bracketPositive(cdf, p)
	if !ok {
		return runtime.Null(), fmt.Errorf("stats.chiSquareQuantile: did not converge for the given parameters")
	}
	v, ok := bisectCdf(cdf, p, 0, hi)
	if !ok {
		return runtime.Null(), fmt.Errorf("stats.chiSquareQuantile: did not converge for the given parameters")
	}
	return finiteResult("chiSquareQuantile", v)
}

// --- F ---

// fBetaArg returns z = d1*x / (d1*x + d2), the incomplete beta argument of the
// F distribution, and its complement. Far in the upper tail z rounds to 1 and
// only the complement still knows x.
func fBetaArg(x, d1, d2 float64) (z, zc float64) {
	d1x := d1 * x
	if s := d1x + d2; !math.IsInf(s, 0) {
		return d1x / s, d2 / s
	}
	return 1, d2 / d1 / x
}

// fCdfStd returns the F CDF at x with (d1, d2) degrees of freedom.
func fCdfStd(x, d1, d2 float64) (float64, bool) {
	if x <= 0 {
		return 0, true
	}
	z, zc := fBetaArg(x, d1, d2)
	v, ok := mathlib.RegularizedIncBetaC(z, zc, d1/2, d2/2)
	return v, ok && isFinite(v)
}

// fSfStd returns the F upper tail (survival function) 1 - CDF at x, computed
// directly as the complement incomplete beta I_{1-z}(d2/2, d1/2) with
// z = d1*x/(d1*x+d2), i.e. with the arguments swapped, so a small upper-tail
// p-value (fTest / anova) is formed by the beta branch that computes it directly
// rather than as 1 - CDF (which would cancel a value below ~1e-16 to 0).
func fSfStd(x, d1, d2 float64) (float64, bool) {
	if x <= 0 {
		return 1, true
	}
	z, zc := fBetaArg(x, d1, d2)
	v, ok := mathlib.RegularizedIncBetaC(zc, z, d2/2, d1/2)
	return v, ok && isFinite(v)
}

func fCdfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("fCdf", args, 3)
	if err != nil {
		return runtime.Null(), err
	}
	x, d1, d2 := a[0], a[1], a[2]
	if d1 <= 0 || d2 <= 0 {
		return runtime.Null(), fmt.Errorf("stats.fCdf: degrees of freedom must be positive, got %s and %s", runtime.DisplayFloat(d1), runtime.DisplayFloat(d2))
	}
	if x < 0 {
		return runtime.Null(), fmt.Errorf("stats.fCdf: x must be non-negative, got %s", runtime.DisplayFloat(x))
	}
	v, ok := fCdfStd(x, d1, d2)
	return cdfResult("fCdf", v, ok)
}

func fQuantileFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	a, err := scalars("fQuantile", args, 3)
	if err != nil {
		return runtime.Null(), err
	}
	p, d1, d2 := a[0], a[1], a[2]
	if d1 <= 0 || d2 <= 0 {
		return runtime.Null(), fmt.Errorf("stats.fQuantile: degrees of freedom must be positive, got %s and %s", runtime.DisplayFloat(d1), runtime.DisplayFloat(d2))
	}
	if err := checkProb("fQuantile", p); err != nil {
		return runtime.Null(), err
	}
	cdf := func(x float64) (float64, bool) { return fCdfStd(x, d1, d2) }
	if p > 0.5 {
		// Invert the upper tail, as tQuantile does: near 1 the CDF itself has
		// no digits left to tell two x apart. 1 - p is exact here.
		p = -(1 - p)
		cdf = func(x float64) (float64, bool) {
			v, ok := fSfStd(x, d1, d2)
			return -v, ok
		}
	}
	hi, ok := bracketPositive(cdf, p)
	if !ok {
		return runtime.Null(), fmt.Errorf("stats.fQuantile: did not converge for the given parameters")
	}
	v, ok := bisectCdf(cdf, p, 0, hi)
	if !ok {
		return runtime.Null(), fmt.Errorf("stats.fQuantile: did not converge for the given parameters")
	}
	return finiteResult("fQuantile", v)
}

// --- Binomial ---

func binomialPmfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	k, n, p, err := binomialArgs("binomialPmf", args)
	if err != nil {
		return runtime.Null(), err
	}
	if k < 0 || k > n {
		return runtime.FloatVal(0), nil
	}
	switch p {
	case 0:
		return boolFloat(k == 0), nil
	case 1:
		return boolFloat(k == n), nil
	}
	// Loader's saddle-point form: lgamma differences cancel for large n.
	return finiteResult("binomialPmf", mathlib.DbinomRaw(float64(k), float64(n), p, 1-p))
}

func binomialCdfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	k, n, p, err := binomialArgs("binomialCdf", args)
	if err != nil {
		return runtime.Null(), err
	}
	if k < 0 {
		return runtime.FloatVal(0), nil
	}
	if k >= n {
		return runtime.FloatVal(1), nil
	}
	// P(X <= k) = I_{1-p}(n-k, k+1), with the complement p itself: 1 - p keeps
	// few digits of a small p, or none.
	v, ok := mathlib.RegularizedIncBetaC(1-p, p, float64(n-k), float64(k+1))
	return cdfResult("binomialCdf", v, ok)
}

// binomialArgs reads (k int, n int, p float) for the binomial builtins,
// validating n >= 0 and 0 <= p <= 1.
func binomialArgs(name string, args []runtime.Value) (k, n int64, p float64, err error) {
	if len(args) != 3 {
		return 0, 0, 0, fmt.Errorf("stats.%s expects 3 arguments (k, n, p), got %d", name, len(args))
	}
	if args[0].Kind != runtime.KindInt || args[1].Kind != runtime.KindInt {
		return 0, 0, 0, fmt.Errorf("stats.%s: k and n must be ints", name)
	}
	pf, ok := args[2].AsFloat()
	if !ok {
		return 0, 0, 0, fmt.Errorf("stats.%s: p must be int or float, got %s", name, args[2].Kind)
	}
	k, n = args[0].Int(), args[1].Int()
	if n < 0 {
		return 0, 0, 0, fmt.Errorf("stats.%s: n must be non-negative, got %d", name, n)
	}
	if pf < 0 || pf > 1 {
		return 0, 0, 0, fmt.Errorf("stats.%s: p must be in [0, 1], got %s", name, runtime.DisplayFloat(pf))
	}
	return k, n, pf, nil
}

// --- Poisson ---

func poissonPmfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	k, lambda, err := poissonArgs("poissonPmf", args)
	if err != nil {
		return runtime.Null(), err
	}
	if k < 0 {
		return runtime.FloatVal(0), nil
	}
	// Loader's saddle-point form: lgamma differences cancel for large k.
	return finiteResult("poissonPmf", mathlib.DpoisRaw(float64(k), lambda))
}

func poissonCdfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	k, lambda, err := poissonArgs("poissonCdf", args)
	if err != nil {
		return runtime.Null(), err
	}
	if k < 0 {
		return runtime.FloatVal(0), nil
	}
	// P(X <= k) = Q(k+1, lambda), taken straight from the continued fraction
	// (not as 1 - P) so a small CDF for small k / large lambda keeps its precision.
	q, ok := mathlib.RegularizedGammaQ(float64(k)+1, lambda)
	return cdfResult("poissonCdf", q, ok)
}

// poissonArgs reads (k int, lambda float) with lambda > 0.
func poissonArgs(name string, args []runtime.Value) (k int64, lambda float64, err error) {
	if len(args) != 2 {
		return 0, 0, fmt.Errorf("stats.%s expects 2 arguments (k, lambda), got %d", name, len(args))
	}
	if args[0].Kind != runtime.KindInt {
		return 0, 0, fmt.Errorf("stats.%s: k must be an int", name)
	}
	lf, ok := args[1].AsFloat()
	if !ok {
		return 0, 0, fmt.Errorf("stats.%s: lambda must be int or float, got %s", name, args[1].Kind)
	}
	if lf <= 0 {
		return 0, 0, fmt.Errorf("stats.%s: lambda must be positive, got %s", name, runtime.DisplayFloat(lf))
	}
	return args[0].Int(), lf, nil
}

// boolFloat maps a bool to the float 1.0 / 0.0 (a degenerate pmf spike).
func boolFloat(b bool) runtime.Value {
	if b {
		return runtime.FloatVal(1)
	}
	return runtime.FloatVal(0)
}

// betaQuantile inverts the regularized incomplete beta I_x(a,b) = p on [0, 1] -
// the engine behind the Clopper-Pearson proportion interval. p in [0, 1].
func betaQuantile(p, a, b float64) (float64, bool) {
	if p <= 0 {
		return 0, true
	}
	if p >= 1 {
		return 1, true
	}
	return bisectCdf(func(x float64) (float64, bool) { return mathlib.RegularizedIncBeta(x, a, b) }, p, 0, 1)
}
