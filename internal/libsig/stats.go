// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	// Data lists accept int and float elements mixed, so they are `list of any`.
	add("stats", "-- note: Population statistics unless `sample*`; `kurtosis` is excess.")
	add("stats", `
mean(list of any) float -- Returns the arithmetic mean of the numbers; throws for an empty list.
median(list of any) float -- Returns the middle value, the mean of the two middles for an even count; throws for an empty list.
mode(list of any) int|float -- Returns the most frequent element, the first to reach the top count on a tie; throws for an empty list.
variance(list of any) float -- Returns the population variance (divided by n); throws for an empty list.
stddev(list of any) float -- Returns the population standard deviation; throws for an empty list.
percentile(list of any, int|float) float -- Returns the p-th percentile (p in [0, 100]) by linear interpolation; throws for an empty list.
min(list of any) int|float -- Returns the smallest element, keeping its kind; throws for an empty list.
max(list of any) int|float -- Returns the largest element, keeping its kind; throws for an empty list.
sum(list of any) int|float -- Returns the sum, an int for an all-int list (overflow-checked) and a float otherwise; 0 for an empty list.
correlation(list of any, list of any) float -- Returns the Pearson correlation of two equal-length lists of at least two non-constant elements.
sampleVariance(list of any) float -- Returns the Bessel-corrected sample variance (divided by n - 1); needs at least two elements.
sampleStddev(list of any) float -- Returns the sample standard deviation, the square root of the sample variance; needs at least two elements.
range(list of any) int|float -- Returns max minus min, keeping the element kind; throws for an empty list.
covariance(list of any, list of any) float -- Returns the population covariance (divided by n) of two equal-length lists.
iqr(list of any) float -- Returns the interquartile range, the 75th minus the 25th percentile; throws for an empty list.
owned quartiles(list of any) list of float -- Returns [Q1, Q2, Q3], the 25th, 50th and 75th percentiles; throws for an empty list.
owned zscore(list of any) list of float -- Returns each element standardized as (x - mean) / population stddev; throws for a constant list.
geometricMean(list of any) float -- Returns the geometric mean, computed via logs; every element must be positive.
harmonicMean(list of any) float -- Returns the harmonic mean, n over the sum of reciprocals; every element must be positive.
skewness(list of any) float -- Returns the population skewness, the standardized third moment; needs two or more non-constant elements.
kurtosis(list of any) float -- Returns the excess kurtosis (standardized fourth moment minus 3); needs two or more non-constant elements.
sampleCovariance(list of any, list of any) float -- Returns the sample covariance (divided by n - 1) of two equal-length lists; needs at least two elements.
mad(list of any) float -- Returns the median absolute deviation from the median; throws for an empty list.
weightedMean(list of any, list of any) float -- Returns sum(x*w) / sum(w) for equal-length value and weight lists; the weights must not sum to 0.
owned modes(list of any) list of any -- Returns every value tied for the top frequency, in first-seen order.
owned describe(list of any) stats.Summary -- Returns a stats.Summary with count, min, q1, median, mean, q3, max and population stddev.
normalPdf(int|float, int|float, int|float) float -- Returns the normal density at x for the given mean and standard deviation.
normalCdf(int|float, int|float, int|float) float -- Returns the normal cumulative probability at x for the given mean and standard deviation.
normalQuantile(int|float, int|float, int|float) float -- Returns the normal quantile for probability p in (0, 1) with the given mean and standard deviation.
normalSample(int|float, int|float) float -- Draws a normal sample with the given mean and standard deviation from the math random source.
tPdf(int|float, int|float) float -- Returns the Student's t density at x for the degrees of freedom.
tCdf(int|float, int|float) float -- Returns the Student's t cumulative probability at x for the degrees of freedom.
tQuantile(int|float, int|float) float -- Returns the Student's t quantile for probability p in (0, 1) and the degrees of freedom.
chiSquareCdf(int|float, int|float) float -- Returns the chi-square cumulative probability at x >= 0 for the degrees of freedom.
chiSquareQuantile(int|float, int|float) float -- Returns the chi-square quantile for probability p in (0, 1) and the degrees of freedom.
fCdf(int|float, int|float, int|float) float -- Returns the F cumulative probability at x >= 0 for the two degrees of freedom.
fQuantile(int|float, int|float, int|float) float -- Returns the F quantile for probability p in (0, 1) and the two degrees of freedom.
binomialPmf(int, int, int|float) float -- Returns the binomial probability of exactly k successes in n trials with success probability p.
binomialCdf(int, int, int|float) float -- Returns the binomial probability of at most k successes in n trials with success probability p.
poissonPmf(int, int|float) float -- Returns the Poisson probability of exactly k events for the rate lambda > 0.
poissonCdf(int, int|float) float -- Returns the Poisson probability of at most k events for the rate lambda > 0.
owned linearRegression(list of any, list of any) stats.Regression -- Fits simple OLS of y on x and returns slope, intercept, r, r2, slope stdErr, pValue and n.
owned confidenceInterval(list of any, int|float) stats.Interval -- Returns the t-based confidence interval for the mean at a confidence level in (0, 1).
owned proportionCi(string, int, int, int|float) stats.Interval -- Returns a binomial-proportion interval by method "wald", "wilson" or "clopper-pearson" for successes, n and level.
owned tTest(list of any, int|float) stats.Test -- Runs a one-sample t-test of the mean against the hypothesized mean, with a two-sided p-value.
owned tTest2(list of any, list of any) stats.Test -- Runs a two-sample Welch t-test (unequal variances), with a two-sided p-value.
owned chiSquareTest(list of any, list of any) stats.Test -- Runs a chi-square goodness-of-fit test of observed against positive expected counts.
owned fTest(list of any, list of any) stats.Test -- Runs a two-sided F-test for equal variances of two samples.
owned anova(list of any) stats.Test -- Runs a one-way ANOVA over a list of sample groups.
owned histogram(list of any, list of any) list of int -- Counts values into bins [edges[i], edges[i+1]), the last bin closed; values outside the edges are not counted.
`)
}
