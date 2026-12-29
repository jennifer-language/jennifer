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

// --- k-nearest-neighbours (classifier) ---

type knnModel struct {
	x       [][]float64
	y       []float64 // class labels, or targets for a regressor
	k       int
	nf      int
	regress bool
}

func (m *knnModel) numFeatures() int { return m.nf }
func (m *knnModel) intLabels() bool  { return !m.regress }
func (m *knnModel) predictOne(x []float64) float64 {
	nbs := m.nearest(x)
	kk := len(nbs)
	if math.IsInf(nbs[kk-1].d, 1) {
		return math.NaN() // an overflowed distance: its rank among the rows is unknown
	}
	if m.regress {
		s := 0.0
		for i := 0; i < kk; i++ {
			s += m.y[nbs[i].i]
		}
		return s / float64(kk)
	}
	votes := map[float64]int{}
	best, bestN := m.y[nbs[0].i], 0
	for i := 0; i < kk; i++ {
		y := m.y[nbs[i].i]
		votes[y]++
		if v := votes[y]; v > bestN {
			bestN, best = v, y
		}
	}
	return best
}

// neighbour is a training row index and its squared distance to the query.
type neighbour struct {
	d float64
	i int
}

// farther orders neighbours by distance, then by row index (ties go to the
// earlier training row).
func farther(a, b neighbour) bool {
	return a.d > b.d || (a.d == b.d && a.i > b.i)
}

// nearest returns the k nearest training rows to x, nearest first. A size-k
// max-heap keeps the selection at O(n log k) per query instead of sorting all
// n distances.
func (m *knnModel) nearest(x []float64) []neighbour {
	k := m.k
	if k > len(m.x) {
		k = len(m.x)
	}
	h := make([]neighbour, 0, k)
	down := func(i int) {
		for {
			c := 2*i + 1
			if c >= len(h) {
				return
			}
			if c+1 < len(h) && farther(h[c+1], h[c]) {
				c++
			}
			if !farther(h[c], h[i]) {
				return
			}
			h[i], h[c] = h[c], h[i]
			i = c
		}
	}
	for i := range m.x {
		nb := neighbour{euclid2(x, m.x[i]), i}
		if len(h) < k {
			h = append(h, nb)
			for j := len(h) - 1; j > 0; {
				p := (j - 1) / 2
				if !farther(h[j], h[p]) {
					break
				}
				h[j], h[p] = h[p], h[j]
				j = p
			}
			continue
		}
		if farther(h[0], nb) {
			h[0] = nb
			down(0)
		}
	}
	sort.Slice(h, func(a, b int) bool { return farther(h[b], h[a]) })
	return h
}

func kNNFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return fitKNN("kNN", args, false)
}
func kNNRegressorFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return fitKNN("kNNRegressor", args, true)
}

func fitKNN(name string, args []runtime.Value, regress bool) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("ml.%s expects 3 arguments (X, y, k), got %d", name, len(args))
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
	if args[2].Kind != runtime.KindInt || args[2].Int() < 1 {
		return runtime.Null(), fmt.Errorf("ml.%s: k must be a positive int", name)
	}
	// int64 compare before narrowing (32-bit int safety).
	if args[2].Int() > int64(len(x)) {
		return runtime.Null(), fmt.Errorf("ml.%s: k=%d exceeds the %d training rows", name, args[2].Int(), len(x))
	}
	k := int(args[2].Int())
	return storeModel(&knnModel{x: x, y: y, k: k, nf: len(x[0]), regress: regress}), nil
}

// --- Gaussian naive Bayes ---

type naiveBayesModel struct {
	classes []float64
	priors  []float64
	means   [][]float64 // [class][feature]
	vars    [][]float64
	nf      int
}

func (m *naiveBayesModel) numFeatures() int { return m.nf }
func (m *naiveBayesModel) intLabels() bool  { return true }
func (m *naiveBayesModel) predictOne(x []float64) float64 {
	best, bestLL := m.classes[0], math.Inf(-1)
	for c := range m.classes {
		ll := math.Log(m.priors[c])
		for j := 0; j < m.nf; j++ {
			v := m.vars[c][j]
			d := x[j] - m.means[c][j]
			ll += -0.5*math.Log(2*math.Pi*v) - d*d/(2*v)
		}
		if ll > bestLL {
			bestLL, best = ll, m.classes[c]
		}
	}
	if !isFinite(bestLL) {
		return math.NaN()
	}
	return best
}

func naiveBayesFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("ml.naiveBayes expects 2 arguments (X, y), got %d", len(args))
	}
	x, y, err := fitData("naiveBayes", args)
	if err != nil {
		return runtime.Null(), err
	}
	if err := classLabels("naiveBayes", args[1], y); err != nil {
		return runtime.Null(), err
	}
	classes := uniqueSorted(y)
	nf := len(x[0])
	m := &naiveBayesModel{classes: classes, nf: nf,
		priors: make([]float64, len(classes)),
		means:  make([][]float64, len(classes)),
		vars:   make([][]float64, len(classes))}
	// A tiny variance floor keeps a zero-variance feature from dividing by zero
	// (Gaussian NB's standard epsilon smoothing).
	globalVar := 0.0
	for j := 0; j < nf; j++ {
		col := make([]float64, len(x))
		for i := range x {
			col[i] = x[i][j]
		}
		globalVar += popVar(col)
	}
	eps := 1e-9 * globalVar / float64(nf)
	if eps <= 0 {
		eps = 1e-9
	}
	classOf := make(map[float64]int, len(classes))
	for ci, c := range classes {
		classOf[c] = ci
	}
	members := make([][][]float64, len(classes))
	for i, row := range x {
		ci := classOf[y[i]]
		members[ci] = append(members[ci], row)
	}
	for ci, rows := range members {
		if cancelled(ctx.Cancel) {
			return runtime.Null(), runtime.ErrTaskCancelled()
		}
		m.priors[ci] = float64(len(rows)) / float64(len(x))
		m.means[ci] = make([]float64, nf)
		m.vars[ci] = make([]float64, nf)
		for j := 0; j < nf; j++ {
			col := make([]float64, len(rows))
			for i := range rows {
				col[i] = rows[i][j]
			}
			m.means[ci][j] = mean(col)
			m.vars[ci][j] = popVar(col) + eps
			if !isFinite(m.means[ci][j]) || !isFinite(m.vars[ci][j]) {
				return runtime.Null(), fmt.Errorf("ml.naiveBayes: %v (the variance of feature %d)", errOverflow, j)
			}
		}
	}
	return storeModel(m), nil
}

// --- logistic regression (binary + multiclass one-vs-rest) ---

// logisticModel is a binary logistic classifier over two classes. It is the
// only classifier that also produces probabilities (`ml.predictProba`).
type logisticModel struct {
	classes [2]float64 // [negative, positive]
	w       []float64
	b       float64
	nf      int
}

func (m *logisticModel) numFeatures() int { return m.nf }
func (m *logisticModel) intLabels() bool  { return true }
func (m *logisticModel) probaOne(x []float64) float64 {
	z := m.b
	for i, wi := range m.w {
		z += wi * x[i]
	}
	return sigmoid(z)
}
func (m *logisticModel) predictOne(x []float64) float64 {
	switch p := m.probaOne(x); {
	case p >= 0.5:
		return m.classes[1]
	case p < 0.5:
		return m.classes[0]
	}
	return math.NaN()
}

// logisticMultiModel is one-vs-rest multiclass logistic regression: one binary
// classifier per class, predicting the arg-max score. It does not produce a
// single positive-class probability, so it is not a `prober`.
type logisticMultiModel struct {
	classes []float64
	w       [][]float64
	b       []float64
	nf      int
}

func (m *logisticMultiModel) numFeatures() int { return m.nf }
func (m *logisticMultiModel) intLabels() bool  { return true }
func (m *logisticMultiModel) predictOne(x []float64) float64 {
	best, bestScore := m.classes[0], math.Inf(-1)
	for c := range m.classes {
		z := m.b[c]
		for i, wi := range m.w[c] {
			z += wi * x[i]
		}
		if !isFinite(z) {
			return math.NaN()
		}
		if z > bestScore {
			bestScore, best = z, m.classes[c]
		}
	}
	return best
}

func sigmoid(z float64) float64 {
	if z >= 0 {
		return 1 / (1 + math.Exp(-z))
	}
	e := math.Exp(z)
	return e / (1 + e)
}

// fitBinaryLogistic runs batch gradient descent on the log-loss for 0/1 targets,
// returning the weights and bias (or an error if it diverges).
func fitBinaryLogistic(x [][]float64, t []float64, lr float64, epochs int, ts *runtime.TaskState) ([]float64, float64, error) {
	nf := len(x[0])
	w := make([]float64, nf)
	b := 0.0
	n := float64(len(x))
	gw := make([]float64, nf)
	for e := 0; e < epochs; e++ {
		if cancelled(ts) {
			return nil, 0, runtime.ErrTaskCancelled()
		}
		clear(gw)
		gb := 0.0
		for i := range x {
			z := b
			for j := 0; j < nf; j++ {
				z += w[j] * x[i][j]
			}
			err := sigmoid(z) - t[i]
			gb += err
			for j := 0; j < nf; j++ {
				gw[j] += err * x[i][j]
			}
		}
		b -= lr * gb / n
		for j := 0; j < nf; j++ {
			w[j] -= lr * gw[j] / n
		}
	}
	for _, wj := range w {
		if !isFinite(wj) || !isFinite(b) {
			return nil, 0, fmt.Errorf("training diverged (try a smaller lr or scaled features)")
		}
	}
	return w, b, nil
}

// Defaults of ml.LogisticOptions' zero fields.
const (
	defaultLearningRate = 0.1
	defaultEpochs       = 1000
)

// logisticRegressionFn fits with the default learning rate and epochs, or
// with an ml.LogisticOptions as the optional third argument.
func logisticRegressionFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) == 3 {
		return logisticRegressionOpts(ctx, "logisticRegression", args)
	}
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("ml.logisticRegression expects 2 or 3 arguments (X, y, ml.LogisticOptions?), got %d", len(args))
	}
	x, y, err := fitData("logisticRegression", args)
	if err != nil {
		return runtime.Null(), err
	}
	if err := classLabels("logisticRegression", args[1], y); err != nil {
		return runtime.Null(), err
	}
	return fitLogistic("logisticRegression", x, y, defaultLearningRate, defaultEpochs, ctx.Cancel)
}

// logisticRegressionOpts implements `ml.logisticRegression(X, y,
// ml.LogisticOptions{learningRate, epochs})`; name names the call.
func logisticRegressionOpts(ctx runtime.BuiltinCtx, name string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("ml.%s expects 3 arguments (X, y, ml.LogisticOptions), got %d", name, len(args))
	}
	o, err := options(name, args[2], "LogisticOptions")
	if err != nil {
		return runtime.Null(), err
	}
	lr, err := o.rate("learningRate", defaultLearningRate)
	if err != nil {
		return runtime.Null(), err
	}
	epochs, err := o.count("epochs", defaultEpochs, maxLogisticEpochs)
	if err != nil {
		return runtime.Null(), err
	}
	x, y, err := fitData(name, args)
	if err != nil {
		return runtime.Null(), err
	}
	if err := classLabels(name, args[1], y); err != nil {
		return runtime.Null(), err
	}
	return fitLogistic(name, x, y, lr, epochs, ctx.Cancel)
}

// fitLogistic trains binary or one-vs-rest logistic regression.
func fitLogistic(name string, x [][]float64, y []float64, lr float64, epochs int, ts *runtime.TaskState) (runtime.Value, error) {
	classes := uniqueSorted(y)
	if len(classes) < 2 {
		return runtime.Null(), fmt.Errorf("ml.%s: need at least 2 classes, got %d", name, len(classes))
	}
	// One-vs-rest trains one classifier per class; an unbounded class count
	// (e.g. continuous y mistaken for labels) would train that many models.
	if len(classes) > maxClasses {
		return runtime.Null(), limits.Capf("ml.%s: %d distinct labels exceed the %d-class limit (is y continuous? use a regressor)", name, len(classes), maxClasses)
	}
	nf := len(x[0])
	if len(classes) == 2 {
		// Binary: positive = the larger label.
		t := make([]float64, len(y))
		for i, v := range y {
			if v == classes[1] {
				t[i] = 1
			}
		}
		w, b, err := fitBinaryLogistic(x, t, lr, epochs, ts)
		if err != nil {
			return runtime.Null(), fitError(ts, name, err)
		}
		return storeModel(&logisticModel{classes: [2]float64{classes[0], classes[1]}, w: w, b: b, nf: nf}), nil
	}
	// Multiclass: one-vs-rest, one binary classifier per class.
	ws := make([][]float64, len(classes))
	bs := make([]float64, len(classes))
	for c, cls := range classes {
		t := make([]float64, len(y))
		for i, v := range y {
			if v == cls {
				t[i] = 1
			}
		}
		w, b, err := fitBinaryLogistic(x, t, lr, epochs, ts)
		if err != nil {
			return runtime.Null(), fitError(ts, name, err)
		}
		ws[c], bs[c] = w, b
	}
	return storeModel(&logisticMultiModel{classes: classes, w: ws, b: bs, nf: nf}), nil
}

// --- shared helpers ---

// mean is the arithmetic mean, corrected by one pass over the residuals, and
// exact for a constant column (see stats' meanOf): a constant column must
// get the zero variance standardScaler stores as scale 1.
func mean(fs []float64) float64 {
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
		// linalg's l2 does (stats' meanOf). k = 1 above keeps ordinary results unchanged.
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

// popVar is the population variance.
func popVar(fs []float64) float64 {
	v, k := meanSqDev(fs)
	return v * k * k
}

// popStddev is the population standard deviation, representable also where the
// variance is not.
func popStddev(fs []float64) float64 {
	v, k := meanSqDev(fs)
	return math.Sqrt(v) * k
}

// minSquares is the sum of squares below which a square may have been
// subnormal and lost digits.
const minSquares = 0x1p-960

// meanSqDev is the population variance as v*k*k: k is 1 unless the squares
// leave the float range at either end, when they are summed scaled by the
// largest magnitude (stats' sqDev).
func meanSqDev(fs []float64) (v, k float64) {
	m := mean(fs)
	n := float64(len(fs))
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
			return t / n, k
		}
	}
	return s / n, 1
}

// uniqueSorted returns the distinct values of y in ascending order.
func uniqueSorted(y []float64) []float64 {
	seen := map[float64]bool{}
	var out []float64
	for _, v := range y {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Float64s(out)
	return out
}
