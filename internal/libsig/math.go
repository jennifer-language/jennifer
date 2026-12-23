// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("math", "-- note: `rand` is not crypto-grade (`crypto.randInt`); `floor ceil round trunc` return int; no NaN: undefined results throw.")
	add("math", `
abs(int|float) int|float -- Returns the absolute value, keeping int or float; throws for math.MIN_INT.
min(int|float, int|float) int|float -- Returns the smaller of two numbers, as an int when both are ints and a float otherwise.
max(int|float, int|float) int|float -- Returns the larger of two numbers, as an int when both are ints and a float otherwise.
sqrt(int|float) float -- Returns the square root; throws for negative input.
pow(int|float, int|float) float -- Returns the base raised to the exponent; throws when the result would be NaN or infinite.
powInt(int, int) int -- Returns the base raised to a non-negative exponent exactly as an int; throws "value" for a negative exponent and "runtime" (integer overflow) past int.
floor(int|float) int -- Rounds toward negative infinity to an int; throws when the result does not fit in 64 bits.
ceil(int|float) int -- Rounds toward positive infinity to an int; throws when the result does not fit in 64 bits.
round(int|float) int -- Rounds to the nearest int, halves away from zero; throws when the result does not fit in 64 bits.
rand() float -- Returns a pseudo-random float in [0, 1) from the shared seedable source; not cryptographically secure.
randInt(int, int) int -- Returns a pseudo-random int in the inclusive range [low, high]; throws if low > high.
randSeed(int) null -- Reseeds the shared pseudo-random source (also used by lists.shuffle) for reproducible output.
sin(int|float) float -- Returns the sine of an angle in radians.
cos(int|float) float -- Returns the cosine of an angle in radians.
tan(int|float) float -- Returns the tangent of an angle in radians.
asin(int|float) float -- Returns the arcsine in radians; throws outside [-1, 1].
acos(int|float) float -- Returns the arccosine in radians; throws outside [-1, 1].
atan(int|float) float -- Returns the arctangent in radians.
atan2(int|float, int|float) float -- Returns the quadrant-aware arctangent of y/x in radians, taking y first and x second.
sinh(int|float) float -- Returns the hyperbolic sine; throws on overflow.
cosh(int|float) float -- Returns the hyperbolic cosine; throws on overflow.
tanh(int|float) float -- Returns the hyperbolic tangent.
asinh(int|float) float -- Returns the inverse hyperbolic sine.
acosh(int|float) float -- Returns the inverse hyperbolic cosine; throws for input below 1.
atanh(int|float) float -- Returns the inverse hyperbolic tangent; throws outside (-1, 1).
exp(int|float) float -- Returns e raised to the power; throws on overflow.
expm1(int|float) float -- Returns e^x - 1, accurate for small x.
ln(int|float) float -- Returns the natural logarithm; throws for input <= 0.
log10(int|float) float -- Returns the base-10 logarithm; throws for input <= 0.
log2(int|float) float -- Returns the base-2 logarithm; throws for input <= 0.
log1p(int|float) float -- Returns ln(1 + x), accurate for small x; throws for x <= -1.
log(int|float, int|float) float -- Returns the logarithm of the value to the given base, exact at integer powers; throws for non-positive input or base 1.
cbrt(int|float) float -- Returns the real cube root, negative for negative input.
hypot(int|float, int|float) float -- Returns sqrt(x*x + y*y) without intermediate overflow.
sign(int|float) int|float -- Returns -1, 0 or 1 with the sign of the number, keeping int or float.
trunc(int|float) int -- Rounds toward zero to an int.
factorial(int) int -- Returns n!; throws for negative n or on overflow (n > 20).
comb(int, int) int -- Returns the binomial coefficient nCr exactly, 0 when k > n; throws for negative arguments or overflow.
perm(int, int) int -- Returns the number of k-permutations of n (nPr) exactly, 0 when k > n; throws on overflow.
gcd(int, int) int -- Returns the non-negative greatest common divisor, 0 for gcd(0, 0).
lcm(int, int) int -- Returns the least common multiple, 0 when either is 0; throws on overflow.
erf(int|float) float -- Returns the error function.
erfc(int|float) float -- Returns the complementary error function, 1 - erf(x).
gamma(int|float) float -- Returns the gamma function; throws at the poles (0, negative integers) and on overflow.
lgamma(int|float) float -- Returns the natural log of the absolute gamma function; throws at the poles.
beta(int|float, int|float) float -- Returns the beta function B(a, b) for positive a and b.
lbeta(int|float, int|float) float -- Returns ln B(a, b), the stable log of the beta function, for positive a and b.
regGammaP(int|float, int|float) float -- Returns the regularized lower incomplete gamma P(a, x) in [0, 1] for a > 0 and x >= 0.
regGammaQ(int|float, int|float) float -- Returns the regularized upper incomplete gamma Q(a, x) = 1 - P(a, x).
regBetaI(int|float, int|float, int|float) float -- Returns the regularized incomplete beta I_x(a, b) in [0, 1], taking x first, for 0 <= x <= 1 and a, b > 0.
`)
}
