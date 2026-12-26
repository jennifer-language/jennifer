// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mllib

import (
	"fmt"
	"math"
	"sort"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// treeNode is a CART node: an internal split (feature < threshold, children set)
// or a leaf (value set). `n` and `decrease` record the sample count and the
// impurity decrease at a split, for feature-importance accounting.
type treeNode struct {
	feature   int
	threshold float64
	value     float64 // leaf prediction (class label or mean target)
	n         int
	decrease  float64
	left      *treeNode
	right     *treeNode
}

func (t *treeNode) predict(x []float64) float64 {
	for t.left != nil {
		if x[t.feature] < t.threshold {
			t = t.left
		} else {
			t = t.right
		}
	}
	return t.value
}

type treeModel struct {
	root    *treeNode
	nf      int
	regress bool
}

func (m *treeModel) numFeatures() int               { return m.nf }
func (m *treeModel) intLabels() bool                { return !m.regress }
func (m *treeModel) predictOne(x []float64) float64 { return m.root.predict(x) }

// gini is the Gini impurity of a label multiset (classification criterion).
func gini(y []float64) float64 {
	if len(y) == 0 {
		return 0
	}
	counts := map[float64]int{}
	for _, v := range y {
		counts[v]++
	}
	imp := 1.0
	n := float64(len(y))
	for _, c := range counts {
		p := float64(c) / n
		imp -= p * p
	}
	return imp
}

// varImpurity is the population variance of the targets (regression criterion).
func varImpurity(y []float64) float64 {
	if len(y) < 2 {
		return 0
	}
	return popVar(y)
}

// majority returns the most frequent label (smallest label wins a tie); 0 for
// an empty slice (buildTree never makes an empty leaf).
func majority(y []float64) float64 {
	if len(y) == 0 {
		return 0
	}
	counts := map[float64]int{}
	for _, v := range y {
		counts[v]++
	}
	best, bestN := y[0], 0
	for _, v := range uniqueSorted(y) {
		if counts[v] > bestN {
			bestN, best = counts[v], v
		}
	}
	return best
}

// buildTree grows a CART node recursively for either criterion (impurity) and
// leaf rule (leaf). mtry > 0 makes each split consider a fresh random subset of
// mtry features (random forest); 0 considers every feature. A cancelled task
// (ts) ends the growth; the caller discards the tree.
func buildTree(x [][]float64, y []float64, depth, maxDepth, mtry int,
	impurity func([]float64) float64, leaf func([]float64) float64, regress bool, ts *runtime.TaskState) *treeNode {
	node := &treeNode{n: len(y)}
	parentImp := impurity(y)
	if depth >= maxDepth || parentImp == 0 || len(y) < 2 || cancelled(ts) {
		node.value = leaf(y)
		return node
	}
	var feats []int
	if mtry > 0 {
		feats = sampleFeatures(len(x[0]), mtry)
	} else {
		feats = make([]int, len(x[0]))
		for i := range feats {
			feats[i] = i
		}
	}
	bestFeat, bestThr := bestSplit(x, y, feats, regress, ts)
	if bestFeat == -1 {
		node.value = leaf(y)
		return node
	}
	var lx, rx [][]float64
	var ly, ry []float64
	for i := range x {
		if x[i][bestFeat] < bestThr {
			lx = append(lx, x[i])
			ly = append(ly, y[i])
		} else {
			rx = append(rx, x[i])
			ry = append(ry, y[i])
		}
	}
	if len(ly) == 0 || len(ry) == 0 {
		// splitThreshold separates the two values, so this is a safety net.
		node.value = leaf(y)
		return node
	}
	node.feature = bestFeat
	node.threshold = bestThr
	parentN := float64(len(y))
	// Impurity decrease (weighted by samples), for feature importance.
	// Rounding can put that of a split without gain just below 0.
	// Not max(0, ...): TinyGo's compiler cannot build that for 32-bit ARM.
	node.decrease = parentN*parentImp - float64(len(ly))*impurity(ly) - float64(len(ry))*impurity(ry)
	if node.decrease < 0 {
		node.decrease = 0
	}
	node.left = buildTree(lx, ly, depth+1, maxDepth, mtry, impurity, leaf, regress, ts)
	node.right = buildTree(rx, ry, depth+1, maxDepth, mtry, impurity, leaf, regress, ts)
	return node
}

// splitThreshold returns a threshold t with a < t <= b for adjacent distinct
// feature values a < b, so `x < t` sends a left and b right. The midpoint
// a/2 + b/2 cannot overflow; for adjacent floats it rounds to a, then b is used.
func splitThreshold(a, b float64) float64 {
	t := a/2 + b/2
	if !(t > a) || t > b {
		return b
	}
	return t
}

// bestSplit finds the (feature, threshold) with the lowest weighted child
// impurity, or (-1, 0) if every feature is constant. A split need not lower the
// impurity: for y = x0 XOR x1 no first split does, and the ones below it
// separate the classes. Each
// feature is sorted once and swept in order with running impurity - running
// per-class counts for Gini, running sum and sum-of-squares of the targets minus
// the node mean for variance (centred, so a large target offset does not cancel
// the split's variance) - so a
// node costs O(features * n log n) instead of re-partitioning the whole node for
// every candidate threshold (the O(features * unique * n), ~O(d * n^2) cost the
// per-threshold search had). Thresholds are midpoints of adjacent distinct
// feature values and the first lowest-scoring split wins, matching the search it
// replaces.
func bestSplit(x [][]float64, y []float64, feats []int, regress bool, ts *runtime.TaskState) (int, float64) {
	n := len(y)
	parentN := float64(n)
	bestScore, bestFeat, bestThr := math.Inf(1), -1, 0.0

	// Classification sweeps per-class counts; index the labels seen at this node.
	var classOf map[float64]int
	nClasses := 0
	mu := 0.0
	if regress {
		mu = mean(y)
	} else {
		classOf = make(map[float64]int, 8)
		for _, v := range y {
			if _, ok := classOf[v]; !ok {
				classOf[v] = nClasses
				nClasses++
			}
		}
	}

	order := make([]int, n)
	cntL := make([]int, nClasses)
	cntR := make([]int, nClasses)
	for _, f := range feats {
		if cancelled(ts) {
			return -1, 0
		}
		ff := f
		for i := range order {
			order[i] = i
		}
		sort.Slice(order, func(a, b int) bool { return x[order[a]][ff] < x[order[b]][ff] })

		if regress {
			// gain is tracked as the weighted child variance; move one sample from
			// the right side to the left at each step, updating sum / sum-of-squares.
			var sumL, sqL, sumR, sqR float64
			for _, v := range y {
				v -= mu
				sumR += v
				sqR += v * v
			}
			nL := 0
			for i := 0; i+1 < n; i++ {
				oi := order[i]
				v := y[oi] - mu
				sumL += v
				sqL += v * v
				sumR -= v
				sqR -= v * v
				nL++
				// A split is valid only between two distinct feature values.
				if x[oi][ff] == x[order[i+1]][ff] {
					continue
				}
				nR := n - nL
				// nSide * variance(side) = sumSq - sum^2 / nSide.
				wImp := ((sqL - sumL*sumL/float64(nL)) + (sqR - sumR*sumR/float64(nR))) / parentN
				if wImp < bestScore {
					bestScore, bestFeat, bestThr = wImp, ff, splitThreshold(x[oi][ff], x[order[i+1]][ff])
				}
			}
			continue
		}

		for c := range cntL {
			cntL[c] = 0
			cntR[c] = 0
		}
		var sqL, sqR float64
		for _, v := range y {
			cntR[classOf[v]]++
		}
		for _, c := range cntR {
			sqR += float64(c) * float64(c)
		}
		nL := 0
		for i := 0; i+1 < n; i++ {
			oi := order[i]
			c := classOf[y[oi]]
			// (k+1)^2 - k^2 = 2k+1 on the left; (k-1)^2 - k^2 = 1-2k on the right.
			sqL += float64(2*cntL[c] + 1)
			cntL[c]++
			sqR += float64(1 - 2*cntR[c])
			cntR[c]--
			nL++
			if x[oi][ff] == x[order[i+1]][ff] {
				continue
			}
			nR := n - nL
			// nSide * gini(side) = nSide - sumSq(counts) / nSide, so the weighted
			// child Gini is parentN - sqL/nL - sqR/nR, all over parentN.
			wImp := (parentN - sqL/float64(nL) - sqR/float64(nR)) / parentN
			if wImp < bestScore {
				bestScore, bestFeat, bestThr = wImp, ff, splitThreshold(x[oi][ff], x[order[i+1]][ff])
			}
		}
	}
	return bestFeat, bestThr
}

// treeCriteria returns the (impurity, leaf) pair for a classification or
// regression tree.
func treeCriteria(regress bool) (func([]float64) float64, func([]float64) float64) {
	if regress {
		return varImpurity, mean
	}
	return gini, majority
}

// accumulateImportance sums each feature's impurity decrease over the tree.
func accumulateImportance(root *treeNode, imp []float64) {
	if root == nil || root.left == nil {
		return
	}
	imp[root.feature] += root.decrease
	accumulateImportance(root.left, imp)
	accumulateImportance(root.right, imp)
}

func decisionTreeFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return fitTree("decisionTree", args, false, ctx.Cancel)
}
func decisionTreeRegressorFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return fitTree("decisionTreeRegressor", args, true, ctx.Cancel)
}

func decisionTreeWithFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return fitTreeWith("decisionTreeWith", args, false, ctx.Cancel)
}
func decisionTreeRegressorWithFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return fitTreeWith("decisionTreeRegressorWith", args, true, ctx.Cancel)
}

// Defaults of ml.TreeOptions' and ml.ForestOptions' zero fields.
const (
	defaultMaxDepth = 8
	defaultNTrees   = 10
)

// fitTree fits with the default depth, or with an ml.TreeOptions as the
// optional third argument (fitTreeWith).
func fitTree(name string, args []runtime.Value, regress bool, ts *runtime.TaskState) (runtime.Value, error) {
	if len(args) == 3 {
		return fitTreeWith(name, args, regress, ts)
	}
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("ml.%s expects 2 or 3 arguments (X, y, ml.TreeOptions?), got %d", name, len(args))
	}
	x, y, err := fitData(name, args)
	if err != nil {
		return runtime.Null(), err
	}
	if !regress {
		if err := classLabels(name, args[1], y); err != nil {
			return runtime.Null(), err
		}
	}
	return trainTree(x, y, defaultMaxDepth, regress, ts)
}

// fitTreeWith implements `ml.decisionTree[Regressor](X, y, ml.TreeOptions)`
// and the deprecated alias `ml.decisionTree[Regressor]With`; name names the
// call.
func fitTreeWith(name string, args []runtime.Value, regress bool, ts *runtime.TaskState) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("ml.%s expects 3 arguments (X, y, ml.TreeOptions), got %d", name, len(args))
	}
	o, err := options(name, args[2], "TreeOptions")
	if err != nil {
		return runtime.Null(), err
	}
	maxDepth, err := o.count("maxDepth", defaultMaxDepth, maxTreeDepth)
	if err != nil {
		return runtime.Null(), err
	}
	x, y, err := fitData(name, args)
	if err != nil {
		return runtime.Null(), err
	}
	if !regress {
		if err := classLabels(name, args[1], y); err != nil {
			return runtime.Null(), err
		}
	}
	return trainTree(x, y, maxDepth, regress, ts)
}

func trainTree(x [][]float64, y []float64, maxDepth int, regress bool, ts *runtime.TaskState) (runtime.Value, error) {
	imp, leaf := treeCriteria(regress)
	root := buildTree(x, y, 0, maxDepth, 0, imp, leaf, regress, ts)
	if cancelled(ts) {
		return runtime.Null(), runtime.ErrTaskCancelled()
	}
	return storeModel(&treeModel{root: root, nf: len(x[0]), regress: regress}), nil
}

// --- random forest ---

type forestModel struct {
	trees   []*treeNode
	nf      int
	regress bool
}

func (m *forestModel) numFeatures() int { return m.nf }
func (m *forestModel) intLabels() bool  { return !m.regress }
func (m *forestModel) predictOne(x []float64) float64 {
	votes := make([]float64, len(m.trees))
	for i, t := range m.trees {
		votes[i] = t.predict(x)
	}
	if m.regress {
		return mean(votes)
	}
	return majority(votes)
}

func randomForestFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return fitForest("randomForest", args, false, ctx.Cancel)
}
func randomForestRegressorFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return fitForest("randomForestRegressor", args, true, ctx.Cancel)
}

// fitForest fits with the default tree count and depth, or with an
// ml.ForestOptions as the optional third argument (fitForestWith).
func fitForest(name string, args []runtime.Value, regress bool, ts *runtime.TaskState) (runtime.Value, error) {
	if len(args) == 3 {
		return fitForestWith(name, args, regress, ts)
	}
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("ml.%s expects 2 or 3 arguments (X, y, ml.ForestOptions?), got %d", name, len(args))
	}
	x, y, err := fitData(name, args)
	if err != nil {
		return runtime.Null(), err
	}
	if !regress {
		if err := classLabels(name, args[1], y); err != nil {
			return runtime.Null(), err
		}
	}
	return trainForest(x, y, defaultNTrees, defaultMaxDepth, regress, ts)
}

func randomForestWithFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return fitForestWith("randomForestWith", args, false, ctx.Cancel)
}
func randomForestRegressorWithFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return fitForestWith("randomForestRegressorWith", args, true, ctx.Cancel)
}

// fitForestWith implements `ml.randomForest[Regressor](X, y, ml.ForestOptions)`
// and the deprecated alias `ml.randomForest[Regressor]With`; name names the
// call.
func fitForestWith(name string, args []runtime.Value, regress bool, ts *runtime.TaskState) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("ml.%s expects 3 arguments (X, y, ml.ForestOptions), got %d", name, len(args))
	}
	o, err := options(name, args[2], "ForestOptions")
	if err != nil {
		return runtime.Null(), err
	}
	nTrees, err := o.count("nTrees", defaultNTrees, maxForestTrees)
	if err != nil {
		return runtime.Null(), err
	}
	maxDepth, err := o.count("maxDepth", defaultMaxDepth, maxTreeDepth)
	if err != nil {
		return runtime.Null(), err
	}
	x, y, err := fitData(name, args)
	if err != nil {
		return runtime.Null(), err
	}
	if !regress {
		if err := classLabels(name, args[1], y); err != nil {
			return runtime.Null(), err
		}
	}
	return trainForest(x, y, nTrees, maxDepth, regress, ts)
}

func trainForest(x [][]float64, y []float64, nTrees, maxDepth int, regress bool, ts *runtime.TaskState) (runtime.Value, error) {
	n, d := len(x), len(x[0])
	mtry := int(sqrtInt(d))
	if mtry < 1 {
		mtry = 1
	}
	imp, leaf := treeCriteria(regress)
	trees := make([]*treeNode, nTrees)
	for t := 0; t < nTrees; t++ {
		if cancelled(ts) {
			return runtime.Null(), runtime.ErrTaskCancelled()
		}
		bx := make([][]float64, n)
		by := make([]float64, n)
		for i := 0; i < n; i++ {
			s := randIntN(n)
			bx[i], by[i] = x[s], y[s]
		}
		trees[t] = buildTree(bx, by, 0, maxDepth, mtry, imp, leaf, regress, ts)
	}
	if cancelled(ts) {
		return runtime.Null(), runtime.ErrTaskCancelled()
	}
	return storeModel(&forestModel{trees: trees, nf: d, regress: regress}), nil
}

// sqrtInt returns sqrt(n) as a float (local Newton iteration).
func sqrtInt(n int) float64 {
	x := float64(n)
	if x <= 0 {
		return 0
	}
	g := x
	for i := 0; i < 40; i++ {
		g = 0.5 * (g + x/g)
	}
	return g
}

// sampleFeatures picks `m` distinct feature indices out of d (partial
// Fisher-Yates) from the shared random source.
func sampleFeatures(d, m int) []int {
	idx := make([]int, d)
	for i := range idx {
		idx[i] = i
	}
	for i := 0; i < m; i++ {
		j := i + randIntN(d-i)
		idx[i], idx[j] = idx[j], idx[i]
	}
	return idx[:m]
}
