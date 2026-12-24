// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mllib

import (
	"fmt"
	"math"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// kMeansModel holds the learned centroids; predict assigns the nearest one.
type kMeansModel struct {
	centroids [][]float64
	nf        int
}

func (m *kMeansModel) numFeatures() int { return m.nf }
func (m *kMeansModel) intLabels() bool  { return true }
func (m *kMeansModel) predictOne(x []float64) float64 {
	best, bestD := 0, math.Inf(1)
	for c, cen := range m.centroids {
		if d := euclid2(x, cen); d < bestD {
			bestD, best = d, c
		}
	}
	return float64(best)
}

// defaultMaxIter is ml.KMeansOptions' maxIter when zero.
const defaultMaxIter = 100

// kMeansArgs reads (X, k) of kMeans.
func kMeansArgs(name string, args []runtime.Value) ([][]float64, int, error) {
	x, err := matrix(name, args, 0)
	if err != nil {
		return nil, 0, err
	}
	if args[1].Kind != runtime.KindInt {
		return nil, 0, fmt.Errorf("ml.%s: k must be an int", name)
	}
	// Compared as int64 before narrowing: on a 32-bit int, 1<<32 + 1 would
	// truncate to a valid k of 1.
	if k64 := args[1].Int(); k64 < 1 || k64 > int64(len(x)) {
		return nil, 0, fmt.Errorf("ml.%s: k must be in [1, rows] (got k=%d, rows=%d)", name, k64, len(x))
	}
	k := int(args[1].Int())
	return x, k, nil
}

// kMeansWithFn implements `ml.kMeansWith`, the deprecated alias of kMeans
// with options.
func kMeansWithFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return kMeansOpts(ctx, "kMeansWith", args)
}

// kMeansOpts implements `ml.kMeans(X, k, ml.KMeansOptions{maxIter})`; name
// names the call.
func kMeansOpts(ctx runtime.BuiltinCtx, name string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("ml.%s expects 3 arguments (X, k, ml.KMeansOptions), got %d", name, len(args))
	}
	o, err := options(name, args[2], "KMeansOptions")
	if err != nil {
		return runtime.Null(), err
	}
	maxIter, err := o.count("maxIter", defaultMaxIter, maxKMeansIter)
	if err != nil {
		return runtime.Null(), err
	}
	x, k, err := kMeansArgs(name, args)
	if err != nil {
		return runtime.Null(), err
	}
	return trainKMeans(name, x, k, maxIter, ctx.Cancel)
}

// kMeansFn fits with the default iteration cap, or with an ml.KMeansOptions
// as the optional third argument.
func kMeansFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) == 3 {
		return kMeansOpts(ctx, "kMeans", args)
	}
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("ml.kMeans expects 2 or 3 arguments (X, k, ml.KMeansOptions?), got %d", len(args))
	}
	x, k, err := kMeansArgs("kMeans", args)
	if err != nil {
		return runtime.Null(), err
	}
	return trainKMeans("kMeans", x, k, defaultMaxIter, ctx.Cancel)
}

func trainKMeans(name string, x [][]float64, k, maxIter int, ts *runtime.TaskState) (runtime.Value, error) {
	cen, err := kMeansFit(x, k, maxIter, ts)
	if err != nil {
		return runtime.Null(), fitError(ts, name, err)
	}
	return storeModel(&kMeansModel{centroids: cen, nf: len(x[0])}), nil
}

// kMeansFit runs Lloyd's algorithm with k-means++ seeding, drawing from `math`'s
// shared random source (so `math.randSeed` makes it reproducible).
func kMeansFit(x [][]float64, k, maxIter int, ts *runtime.TaskState) ([][]float64, error) {
	n, d := len(x), len(x[0])
	centroids := kmeansppSeed(x, k, ts)
	assign := make([]int, n)
	for iter := 0; iter < maxIter; iter++ {
		if cancelled(ts) {
			return nil, runtime.ErrTaskCancelled()
		}
		changed := false
		for i, row := range x {
			if cancelled(ts) {
				return nil, runtime.ErrTaskCancelled()
			}
			best, bestD := 0, math.Inf(1)
			for c, cen := range centroids {
				if dd := euclid2(row, cen); dd < bestD {
					bestD, best = dd, c
				}
			}
			if best != assign[i] {
				changed = true
			}
			assign[i] = best
		}
		// Recompute centroids as the mean of their members.
		sums := make([][]float64, k)
		counts := make([]int, k)
		for c := range sums {
			sums[c] = make([]float64, d)
		}
		for i, row := range x {
			c := assign[i]
			counts[c]++
			for j := 0; j < d; j++ {
				sums[c][j] += row[j]
			}
		}
		for c := 0; c < k; c++ {
			if counts[c] == 0 {
				// Empty cluster: reseed it to a random point so k clusters persist.
				copy(centroids[c], x[randIntN(n)])
				changed = true
				continue
			}
			for j := 0; j < d; j++ {
				centroids[c][j] = sums[c][j] / float64(counts[c])
			}
		}
		if !changed {
			break
		}
	}
	for _, cen := range centroids {
		for _, v := range cen {
			if !isFinite(v) {
				return nil, fmt.Errorf("input magnitudes overflow the computation")
			}
		}
	}
	return centroids, nil
}

// kmeansppSeed picks k initial centroids by the k-means++ rule: the first
// uniformly at random, each next with probability proportional to its squared
// distance from the nearest already-chosen centroid. A cancelled task ends it
// early, with centroids the caller discards.
func kmeansppSeed(x [][]float64, k int, ts *runtime.TaskState) [][]float64 {
	n, d := len(x), len(x[0])
	centroids := make([][]float64, k)
	centroids[0] = append([]float64{}, x[randIntN(n)]...)
	dist := make([]float64, n)
	for i := range dist {
		dist[i] = euclid2(x[i], centroids[0])
	}
	for c := 1; c < k && !cancelled(ts); c++ {
		sum := 0.0
		for _, dd := range dist {
			sum += dd
		}
		centroids[c] = make([]float64, d)
		if sum == 0 { // all points identical / already covered
			copy(centroids[c], x[randIntN(n)])
		} else {
			target := randFloat() * sum
			acc, pick := 0.0, n-1
			for i, dd := range dist {
				acc += dd
				if acc >= target {
					pick = i
					break
				}
			}
			copy(centroids[c], x[pick])
		}
		for i := range dist {
			if nd := euclid2(x[i], centroids[c]); nd < dist[i] {
				dist[i] = nd
			}
		}
	}
	return centroids
}
