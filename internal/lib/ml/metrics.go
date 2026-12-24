// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mllib

import (
	"fmt"
	"math"
	"sort"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// twoVectors reads two equal-length numeric-list arguments (yTrue, yPred) from a
// call taking 2 to max arguments; the caller reads any optional ones past them.
func twoVectors(name string, args []runtime.Value, max int) ([]float64, []float64, error) {
	if len(args) < 2 || len(args) > max {
		if max == 2 {
			return nil, nil, fmt.Errorf("ml.%s expects 2 arguments (yTrue, yPred), got %d", name, len(args))
		}
		return nil, nil, fmt.Errorf("ml.%s expects 2 or 3 arguments (yTrue, yPred [, positive]), got %d", name, len(args))
	}
	a, err := vector(name, args, 0)
	if err != nil {
		return nil, nil, err
	}
	b, err := vector(name, args, 1)
	if err != nil {
		return nil, nil, err
	}
	if len(a) != len(b) {
		return nil, nil, fmt.Errorf("ml.%s: the two lists must have equal length (%d vs %d)", name, len(a), len(b))
	}
	if len(a) == 0 {
		return nil, nil, fmt.Errorf("ml.%s: lists are empty", name)
	}
	return a, b, nil
}

// labelVectors is twoVectors for class labels: no int label, nor the positive
// label, may lose digits as a float.
func labelVectors(name string, args []runtime.Value, max int) ([]float64, []float64, error) {
	a, b, err := twoVectors(name, args, max)
	if err != nil {
		return nil, nil, err
	}
	lists := []runtime.Value{args[0], args[1]}
	if len(args) == 3 {
		lists = append(lists, runtime.GenericListVal(args[2:]))
	}
	for _, v := range lists {
		if err := exactInts(name, v); err != nil {
			return nil, nil, err
		}
	}
	return a, b, nil
}

func floatResult(name string, r float64) (runtime.Value, error) {
	if !isFinite(r) {
		return runtime.Null(), fmt.Errorf("ml.%s: result is undefined or infinite", name)
	}
	return runtime.FloatVal(r), nil
}

// --- classification metrics ---

func accuracyFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, yp, err := labelVectors("accuracy", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	correct := 0
	for i := range yt {
		if yt[i] == yp[i] {
			correct++
		}
	}
	return runtime.FloatVal(float64(correct) / float64(len(yt))), nil
}

// binaryCounts tallies TP / FP / FN for a given positive label.
func binaryCounts(yt, yp []float64, pos float64) (tp, fp, fn int) {
	for i := range yt {
		predPos := yp[i] == pos
		actualPos := yt[i] == pos
		switch {
		case predPos && actualPos:
			tp++
		case predPos && !actualPos:
			fp++
		case !predPos && actualPos:
			fn++
		}
	}
	return
}

// posLabelArg reads an optional third argument as the positive class label
// (default 1).
func posLabelArg(args []runtime.Value) (float64, error) {
	if len(args) < 3 {
		return 1, nil
	}
	p, ok := args[2].AsFloat()
	if !ok {
		return 0, fmt.Errorf("positive label must be int or float, got %s", args[2].Kind)
	}
	return p, nil
}

func precisionFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, yp, err := labelVectors("precision", args, 3)
	if err != nil {
		return runtime.Null(), err
	}
	pos, err := posLabelArg(args)
	if err != nil {
		return runtime.Null(), fmt.Errorf("ml.precision: %v", err)
	}
	tp, fp, _ := binaryCounts(yt, yp, pos)
	if tp+fp == 0 {
		return runtime.FloatVal(0), nil // no positive predictions
	}
	return runtime.FloatVal(float64(tp) / float64(tp+fp)), nil
}

func recallFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, yp, err := labelVectors("recall", args, 3)
	if err != nil {
		return runtime.Null(), err
	}
	pos, err := posLabelArg(args)
	if err != nil {
		return runtime.Null(), fmt.Errorf("ml.recall: %v", err)
	}
	tp, _, fn := binaryCounts(yt, yp, pos)
	if tp+fn == 0 {
		return runtime.FloatVal(0), nil // no actual positives
	}
	return runtime.FloatVal(float64(tp) / float64(tp+fn)), nil
}

func f1Fn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, yp, err := labelVectors("f1", args, 3)
	if err != nil {
		return runtime.Null(), err
	}
	pos, err := posLabelArg(args)
	if err != nil {
		return runtime.Null(), fmt.Errorf("ml.f1: %v", err)
	}
	tp, fp, fn := binaryCounts(yt, yp, pos)
	if 2*tp+fp+fn == 0 {
		return runtime.FloatVal(0), nil
	}
	return runtime.FloatVal(2 * float64(tp) / float64(2*tp+fp+fn)), nil
}

func confusionMatrixFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, yp, err := twoVectors("confusionMatrix", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	if err := classLabels("confusionMatrix", args[0], yt); err != nil {
		return runtime.Null(), err
	}
	if err := classLabels("confusionMatrix", args[1], yp); err != nil {
		return runtime.Null(), err
	}
	// Labels = sorted union of true and predicted.
	all := append(append([]float64{}, yt...), yp...)
	labels := uniqueSorted(all)
	// The matrix is labels x labels: cap it before allocating.
	if cells, ok := limits.MulInt64(int64(len(labels)), int64(len(labels))); !ok || cells > limits.MaxMatrixElements {
		return runtime.Null(), limits.Capf("ml.confusionMatrix: %d distinct labels need a %dx%d matrix, over the %d-element limit", len(labels), len(labels), len(labels), limits.MaxMatrixElements)
	}
	idx := map[float64]int{}
	for i, l := range labels {
		idx[l] = i
	}
	m := make([][]int64, len(labels))
	for i := range m {
		m[i] = make([]int64, len(labels))
	}
	for i := range yt {
		m[idx[yt[i]]][idx[yp[i]]]++
	}
	li := make([]int64, len(labels))
	for i, l := range labels {
		v, err := labelToInt("ml.confusionMatrix", l)
		if err != nil {
			return runtime.Null(), err
		}
		li[i] = v
	}
	return runtime.NamespacedStructVal(LibraryName, "Confusion", []runtime.StructField{
		{Name: "labels", Value: intVec(li)},
		{Name: "matrix", Value: intMat(m)},
	}), nil
}

// rocAucFn computes the binary ROC-AUC from true 0/1 labels and predicted
// scores via the rank (Mann-Whitney U) statistic, with tie-aware average ranks.
func rocAucFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, scores, err := twoVectors("rocAuc", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	var nPos, nNeg int
	for _, v := range yt {
		switch v {
		case 1:
			nPos++
		case 0:
			nNeg++
		default:
			return runtime.Null(), fmt.Errorf("ml.rocAuc: true labels must be 0 or 1, got %s", runtime.DisplayFloat(v))
		}
	}
	if nPos == 0 || nNeg == 0 {
		return runtime.Null(), fmt.Errorf("ml.rocAuc: need both positive and negative examples")
	}
	// Average ranks (1-based) of the scores, ties shared.
	order := make([]int, len(scores))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return scores[order[a]] < scores[order[b]] })
	ranks := make([]float64, len(scores))
	for i := 0; i < len(order); {
		j := i
		for j < len(order) && scores[order[j]] == scores[order[i]] {
			j++
		}
		avg := float64(i+j+1) / 2 // mean of ranks (i+1 .. j), 1-based
		for t := i; t < j; t++ {
			ranks[order[t]] = avg
		}
		i = j
	}
	sumPos := 0.0
	for i := range yt {
		if yt[i] == 1 {
			sumPos += ranks[i]
		}
	}
	auc := (sumPos - float64(nPos)*float64(nPos+1)/2) / (float64(nPos) * float64(nNeg))
	return floatResult("rocAuc", auc)
}

// --- regression metrics ---

func rmseFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, yp, err := twoVectors("rmse", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	s := 0.0
	d := make([]float64, len(yt))
	for i := range yt {
		d[i] = yt[i] - yp[i]
		s += d[i] * d[i]
	}
	if k := maxAbs(d); (math.IsInf(s, 0) || s < minSquares) && k > 0 {
		// The squares leave the float range, not their root.
		s = 0
		for _, v := range d {
			s += (v / k) * (v / k)
		}
		return floatResult("rmse", math.Sqrt(s/float64(len(yt)))*k)
	}
	return floatResult("rmse", math.Sqrt(s/float64(len(yt))))
}

func mseFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, yp, err := twoVectors("mse", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	s := 0.0
	for i := range yt {
		d := yt[i] - yp[i]
		s += d * d
	}
	return floatResult("mse", s/float64(len(yt)))
}

// logLossFn is the binary cross-entropy between 0/1 labels and predicted
// probabilities, with the probabilities clipped away from 0 and 1 so the log
// stays finite.
func logLossFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, p, err := twoVectors("logLoss", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	const eps = 1e-15
	s := 0.0
	for i := range yt {
		if yt[i] != 0 && yt[i] != 1 {
			return runtime.Null(), fmt.Errorf("ml.logLoss: true labels must be 0 or 1, got %s", runtime.DisplayFloat(yt[i]))
		}
		pi := p[i]
		if pi < 0 || pi > 1 {
			return runtime.Null(), fmt.Errorf("ml.logLoss: probability %d must be in [0, 1], got %s", i, runtime.DisplayFloat(pi))
		}
		// Clip away from the exact endpoints so log(0) / log(1) stay finite.
		if pi < eps {
			pi = eps
		} else if pi > 1-eps {
			pi = 1 - eps
		}
		s += yt[i]*math.Log(pi) + (1-yt[i])*math.Log(1-pi)
	}
	return floatResult("logLoss", -s/float64(len(yt)))
}

func maeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, yp, err := twoVectors("mae", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	s := 0.0
	for i := range yt {
		s += math.Abs(yt[i] - yp[i])
	}
	return floatResult("mae", s/float64(len(yt)))
}

func r2Fn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	yt, yp, err := twoVectors("r2", args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	m := mean(yt)
	var ssRes, ssTot float64
	for i := range yt {
		dr := yt[i] - yp[i]
		dt := yt[i] - m
		ssRes += dr * dr
		ssTot += dt * dt
	}
	if ssTot == 0 {
		return runtime.Null(), fmt.Errorf("ml.r2: true values have zero variance (R^2 is undefined)")
	}
	return floatResult("r2", 1-ssRes/ssTot)
}
