// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mllib

import (
	"errors"
	"fmt"
	"math"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// linearModel is ordinary-least-squares / ridge linear regression: a coefficient
// per feature plus an intercept.
type linearModel struct {
	coef      []float64 // one per feature
	intercept float64
	nf        int
}

func (m *linearModel) numFeatures() int { return m.nf }
func (m *linearModel) intLabels() bool  { return false }
func (m *linearModel) predictOne(x []float64) float64 {
	s := m.intercept
	for i, c := range m.coef {
		s += c * x[i]
	}
	return s
}

// solveSPD solves the symmetric system a*x = b by Gauss-Jordan elimination with
// partial pivoting, returning false if singular or singular up to rounding, or
// if the task is cancelled.
// The normal-equations matrix is symmetric positive-(semi)definite, so its
// diagonal is positive unless a column is all zeros.
func solveSPD(a [][]float64, b []float64, ts *runtime.TaskState) ([]float64, bool) {
	n := len(b)
	// Scale to unit diagonal (D*a*D y = D*b, x = D*y with D = diag(1/sqrt(a_ii))).
	// A pivot of the scaled matrix is 1 - R^2 of that column on the others, so
	// the singularity test is independent of the columns' units and catches a
	// design that is collinear up to rounding.
	d := make([]float64, n)
	for i := range d {
		if !(a[i][i] > 0) {
			return nil, false
		}
		d[i] = 1 / math.Sqrt(a[i][i])
	}
	m := make([][]float64, n)
	for i := range m {
		m[i] = make([]float64, n+1)
		for j := 0; j < n; j++ {
			m[i][j] = a[i][j] * d[i] * d[j]
		}
		m[i][n] = b[i] * d[i]
	}
	tol := float64(n) * 64 * 0x1p-52
	for col := 0; col < n; col++ {
		if cancelled(ts) {
			return nil, false
		}
		piv := col
		for r := col + 1; r < n; r++ {
			if math.Abs(m[r][col]) > math.Abs(m[piv][col]) {
				piv = r
			}
		}
		if !(math.Abs(m[piv][col]) > tol) {
			return nil, false
		}
		m[col], m[piv] = m[piv], m[col]
		for r := 0; r < n; r++ {
			if r == col {
				continue
			}
			f := m[r][col] / m[col][col]
			for c := col; c <= n; c++ {
				m[r][c] -= f * m[col][c]
			}
		}
	}
	x := make([]float64, n)
	for i := 0; i < n; i++ {
		x[i] = m[i][n] / m[i][i] * d[i]
	}
	return x, true
}

// centred is a regression problem with the column means and the mean of y taken
// out, which drops the intercept from it: intercept = ybar - sum(coef * xbar).
// The normal equations of the raw columns lose what a feature with a large mean
// and a small spread (a Unix timestamp) has to say, or are singular.
type centred struct {
	cols  [][]float64 // by feature, then by row
	norm2 []float64   // squared length of each column, 0 for a constant one
	xbar  []float64
	y     []float64
	ybar  float64
}

func centre(x [][]float64, y []float64) *centred {
	n, k := len(x), len(x[0])
	c := &centred{cols: make([][]float64, k), norm2: make([]float64, k), xbar: make([]float64, k), y: make([]float64, n), ybar: mean(y)}
	for i, v := range y {
		c.y[i] = v - c.ybar
	}
	for j := range c.cols {
		col := make([]float64, n)
		for i := range x {
			col[i] = x[i][j]
		}
		m := mean(col)
		for i := range col {
			col[i] -= m
		}
		c.cols[j], c.xbar[j], c.norm2[j] = col, m, dot(col, col)
		// A spread of a few rounding steps of the mean is a constant column.
		if noise := 8 * 0x1p-52 * m; c.norm2[j] <= float64(n)*noise*noise {
			clear(col)
			c.norm2[j] = 0
		}
	}
	return c
}

func dot(a, b []float64) float64 {
	s := 0.0
	for i, v := range a {
		s += v * b[i]
	}
	return s
}

// model builds the fitted model from the coefficients of the centred problem.
func (c *centred) model(coef []float64) (*linearModel, error) {
	intercept := c.ybar
	for j, b := range coef {
		intercept -= b * c.xbar[j]
		if !isFinite(b) {
			return nil, errOverflow
		}
	}
	if !isFinite(intercept) {
		return nil, errOverflow
	}
	return &linearModel{coef: coef, intercept: intercept, nf: len(coef)}, nil
}

var errOverflow = errors.New("input magnitudes overflow the computation")

// fitLinear solves the (ridge-)regularized normal equations of the centred
// problem. alpha == 0 is plain OLS; alpha > 0 adds alpha to the diagonal
// (standard ridge: the intercept is not penalized).
func fitLinear(x [][]float64, y []float64, alpha float64, ts *runtime.TaskState) (*linearModel, error) {
	nrow := len(x)
	k := len(x[0]) // features
	if nrow <= k+1 {
		return nil, fmt.Errorf("need more rows than coefficients (%d rows, %d features + intercept)", nrow, k)
	}
	c := centre(x, y)
	xtx := make([][]float64, k)
	xty := make([]float64, k)
	for a := range xtx {
		if cancelled(ts) {
			return nil, runtime.ErrTaskCancelled()
		}
		xtx[a] = make([]float64, k)
		for b := 0; b < a; b++ {
			xtx[a][b] = dot(c.cols[a], c.cols[b])
			xtx[b][a] = xtx[a][b]
		}
		xtx[a][a] = c.norm2[a] + alpha
		xty[a] = dot(c.cols[a], c.y)
	}
	coef, ok := solveSPD(xtx, xty, ts)
	if cancelled(ts) {
		return nil, runtime.ErrTaskCancelled()
	}
	if !ok {
		return nil, fmt.Errorf("the design is singular (collinear features?)")
	}
	return c.model(coef)
}

func linearRegressionFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("ml.linearRegression expects 2 arguments (X, y), got %d", len(args))
	}
	x, y, err := fitData("linearRegression", args)
	if err != nil {
		return runtime.Null(), err
	}
	m, err := fitLinear(x, y, 0, ctx.Cancel)
	if err != nil {
		return runtime.Null(), fitError(ctx.Cancel, "linearRegression", err)
	}
	return storeModel(m), nil
}

// softThreshold is the L1 proximal operator sign(x)*max(|x|-lambda, 0).
func softThreshold(x, lambda float64) float64 {
	switch {
	case x > lambda:
		return x - lambda
	case x < -lambda:
		return x + lambda
	default:
		return 0
	}
}

// Coordinate descent stops once a sweep moves no fitted value by more than
// lassoTol of their scale. Strongly correlated features (the powers of
// ml.polynomialFeatures) need many sweeps, so after 100, 1000, ... of them the
// problem is solved exactly for the coefficients found so far to be non-zero
// (exactLasso), which nearly always ends it.
const (
	lassoTol       = 1e-12
	maxLassoSweeps = 100000
)

// fitLasso solves L1-regularized regression by cyclic coordinate descent on the
// centred data (so the intercept is handled by centring, unpenalized).
// The objective is (1/2)||y - Xb||^2 + alpha*||b||_1.
func fitLasso(x [][]float64, y []float64, alpha float64, ts *runtime.TaskState) (*linearModel, error) {
	c := centre(x, y)
	ylen := math.Sqrt(dot(c.y, c.y))
	xlen := make([]float64, len(c.cols))
	for j, q := range c.norm2 {
		xlen[j] = math.Sqrt(q)
		if !isFinite(q) || !isFinite(ylen) {
			return nil, errOverflow
		}
	}
	beta := make([]float64, len(c.cols))
	r := append([]float64(nil), c.y...) // residual = y - X*beta, beta = 0
	exactAt := 100
	for sweep := 1; sweep <= maxLassoSweeps; sweep++ {
		// Both in units of the fitted values, whatever the units of a feature.
		change, scale := 0.0, ylen
		for j, col := range c.cols {
			if c.norm2[j] == 0 {
				continue
			}
			if cancelled(ts) {
				return nil, runtime.ErrTaskCancelled()
			}
			nb := softThreshold(dot(col, r)+beta[j]*c.norm2[j], alpha) / c.norm2[j]
			if diff := beta[j] - nb; diff != 0 {
				for i, v := range col {
					r[i] += diff * v
				}
				change = math.Max(change, math.Abs(diff)*xlen[j])
				beta[j] = nb
			}
			scale = math.Max(scale, math.Abs(nb)*xlen[j])
		}
		if !isFinite(change) || !isFinite(scale) {
			return nil, errOverflow
		}
		if change <= lassoTol*scale {
			return c.model(beta)
		}
		if sweep == exactAt {
			exactAt *= 10
			if exact, ok := exactLasso(c, beta, alpha, ts); ok {
				return c.model(exact)
			}
		}
	}
	return nil, fmt.Errorf("no convergence in %d sweeps (nearly collinear features: raise alpha, scale the features, or use ml.ridge)", maxLassoSweeps)
}

// exactLasso solves the lasso for the features with a non-zero coefficient in
// beta, whose signs make the penalty linear, and reports whether that is the
// solution for all features: the signs hold, and no other feature correlates
// with the residual by more than alpha.
func exactLasso(c *centred, beta []float64, alpha float64, ts *runtime.TaskState) ([]float64, bool) {
	var active []int
	for j, b := range beta {
		if b != 0 {
			active = append(active, j)
		}
	}
	k := len(active)
	if k == 0 || k >= len(c.y) {
		return nil, false
	}
	xtx := make([][]float64, k)
	xty := make([]float64, k)
	for p, j := range active {
		if cancelled(ts) {
			return nil, false
		}
		xtx[p] = make([]float64, k)
		for q := 0; q < p; q++ {
			xtx[p][q] = dot(c.cols[j], c.cols[active[q]])
			xtx[q][p] = xtx[p][q]
		}
		xtx[p][p] = c.norm2[j]
		xty[p] = dot(c.cols[j], c.y) - math.Copysign(alpha, beta[j])
	}
	b, ok := solveSPD(xtx, xty, ts)
	if !ok {
		return nil, false
	}
	exact := make([]float64, len(beta))
	r := append([]float64(nil), c.y...)
	for p, j := range active {
		if !isFinite(b[p]) || alpha > 0 && b[p]*beta[j] <= 0 {
			return nil, false
		}
		exact[j] = b[p]
		for i, v := range c.cols[j] {
			r[i] -= b[p] * v
		}
	}
	ylen := math.Sqrt(dot(c.y, c.y))
	for j, col := range c.cols {
		if beta[j] == 0 && math.Abs(dot(col, r)) > alpha+lassoTol*math.Sqrt(c.norm2[j])*ylen {
			return nil, false
		}
	}
	return exact, true
}

func lassoFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("ml.lasso expects 3 arguments (X, y, alpha), got %d", len(args))
	}
	x, y, err := fitData("lasso", args)
	if err != nil {
		return runtime.Null(), err
	}
	alpha, ok := args[2].AsFloat()
	if !ok || alpha < 0 {
		return runtime.Null(), fmt.Errorf("ml.lasso: alpha must be a non-negative number")
	}
	m, err := fitLasso(x, y, alpha, ctx.Cancel)
	if err != nil {
		return runtime.Null(), fitError(ctx.Cancel, "lasso", err)
	}
	return storeModel(m), nil
}

func ridgeFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("ml.ridge expects 3 arguments (X, y, alpha), got %d", len(args))
	}
	x, y, err := fitData("ridge", args)
	if err != nil {
		return runtime.Null(), err
	}
	alpha, ok := args[2].AsFloat()
	if !ok {
		return runtime.Null(), fmt.Errorf("ml.ridge: alpha must be int or float, got %s", args[2].Kind)
	}
	if alpha < 0 {
		return runtime.Null(), fmt.Errorf("ml.ridge: alpha must be non-negative, got %s", runtime.DisplayFloat(alpha))
	}
	m, err := fitLinear(x, y, alpha, ctx.Cancel)
	if err != nil {
		return runtime.Null(), fitError(ctx.Cancel, "ridge", err)
	}
	return storeModel(m), nil
}
