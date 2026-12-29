// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package linalglib implements Jennifer's `linalg` library: linear algebra over
// the language's own value types, the companion to `stats`. Vectors are a
// `list of float` and matrices a `list of list of float` - idiomatic,
// value-semantic, and consistent with the rest of the language (a Go-backed
// opaque matrix handle is a future escape hatch if big-matrix throughput ever
// demands it). Algorithms are implemented directly (Gaussian / Gauss-Jordan
// elimination for solve / determinant / inverse), so the library is pure Go
// stdlib and TinyGo-clean - no `gonum`.
//
// Strict, like `math` / `stats`: a dimension mismatch, a non-rectangular matrix,
// a singular `inverse` / `solve`, or a non-finite result is a catchable error
// rather than a NaN.
package linalglib

import (
	"fmt"
	"math"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the Jennifer name programs `use` to enable these functions and
// the namespace prefix at call sites.
const LibraryName = "linalg"

// Install registers the linalg builtins.
func Install(in runtime.Registry) {
	// Vectors (list of float).
	in.RegisterNamespaced(LibraryName, "dot", dotFn)
	in.RegisterNamespacedOwned(LibraryName, "cross", crossFn)
	in.RegisterNamespaced(LibraryName, "distance", distanceFn)
	in.RegisterNamespacedOwned(LibraryName, "normalize", normalizeFn)
	// Elementwise / scalar ops, polymorphic over a vector or a matrix.
	in.RegisterNamespaced(LibraryName, "norm", normFn)
	in.RegisterNamespacedOwned(LibraryName, "scale", scaleFn)
	in.RegisterNamespacedOwned(LibraryName, "add", addFn)
	in.RegisterNamespacedOwned(LibraryName, "sub", subFn)
	// Matrices (list of list of float).
	in.RegisterNamespacedOwned(LibraryName, "matmul", matmulFn)
	in.RegisterNamespacedOwned(LibraryName, "transpose", transposeFn)
	in.RegisterNamespaced(LibraryName, "trace", traceFn)
	in.RegisterNamespaced(LibraryName, "determinant", determinantFn)
	in.RegisterNamespacedOwned(LibraryName, "inverse", inverseFn)
	in.RegisterNamespacedOwned(LibraryName, "solve", solveFn)
	in.RegisterNamespacedOwned(LibraryName, "identity", identityFn)
	in.RegisterNamespacedOwned(LibraryName, "zeros", zerosFn)
	in.RegisterNamespacedOwned(LibraryName, "shape", shapeFn)
}

// isMatrixArg reports whether v looks like a matrix (a list whose first element
// is itself a list) rather than a vector. An empty list reads as an empty
// vector. This is what lets `norm` / `scale` / `add` / `sub` / `matmul` accept
// either shape.
func isMatrixArg(v runtime.Value) bool {
	return v.Kind == runtime.KindList && len(v.List()) > 0 && v.List()[0].Kind == runtime.KindList
}

// exceedsElementBudget reports whether an r-by-c value (c = 1 for a vector) would
// exceed MaxMatrixElements. Each dimension is checked before the product, so a
// dimension at or below the cap keeps r*c within int64 range (no overflow). This
// is the single bound every linalg entry point shares: the constructors check it
// before allocating from an integer argument, and the vector / matrix readers
// check it before an oversized input is rebuilt as a 48-byte-per-cell Value tree
// - which also transitively bounds the O(n^3) routines, since a bounded element
// count bounds the dimension.
func exceedsElementBudget(r, c int64) bool {
	max := int64(limits.MaxMatrixElements)
	return r > max || c > max || r*c > max
}

// ---- argument readers ----

// vector validates that args[i] is a non-empty `list of int|float` and returns
// its float64 view.
func vector(name string, args []runtime.Value, i int) ([]float64, error) {
	v := args[i]
	if v.Kind != runtime.KindList {
		return nil, fmt.Errorf("linalg.%s: argument must be a vector (list of float), got %s", name, v.Kind)
	}
	if exceedsElementBudget(int64(len(v.List())), 1) {
		return nil, limits.Capf("linalg.%s: vector too large (%d exceeds the %d-element limit)", name, len(v.List()), limits.MaxMatrixElements)
	}
	out := make([]float64, len(v.List()))
	for j, e := range v.List() {
		f, ok := e.AsFloat()
		if !ok {
			return nil, fmt.Errorf("linalg.%s: vector element %d must be int or float, got %s", name, j, e.Kind)
		}
		out[j] = f
	}
	return out, nil
}

// matrix validates args[i] (checkMatrix) and returns its float64 view.
func matrix(name string, args []runtime.Value, i int) ([][]float64, error) {
	rows, cols, err := checkMatrix(name, args, i)
	if err != nil {
		return nil, err
	}
	out := make([][]float64, rows)
	for r, rowv := range args[i].List() {
		row := make([]float64, cols)
		for c, e := range rowv.List() {
			row[c], _ = e.AsFloat()
		}
		out[r] = row
	}
	return out, nil
}

// checkMatrix requires args[i] to be a rectangular, non-empty
// `list of list of int|float` within the element cap and returns its shape.
func checkMatrix(name string, args []runtime.Value, i int) (rows, cols int, err error) {
	v := args[i]
	if v.Kind != runtime.KindList {
		return 0, 0, fmt.Errorf("linalg.%s: argument must be a matrix (list of list of float), got %s", name, v.Kind)
	}
	rows = len(v.List())
	if rows == 0 {
		return 0, 0, fmt.Errorf("linalg.%s: matrix has no rows", name)
	}
	for r, rowv := range v.List() {
		if rowv.Kind != runtime.KindList {
			return 0, 0, fmt.Errorf("linalg.%s: matrix row %d must be a list, got %s", name, r, rowv.Kind)
		}
		if r == 0 {
			cols = len(rowv.List())
			if cols == 0 {
				return 0, 0, fmt.Errorf("linalg.%s: matrix rows are empty", name)
			}
			// Bound the element count once the shape is known, so an oversized
			// input matrix is a positioned, catchable error rather than a fatal
			// OOM when its 48-byte-per-cell Value tree is rebuilt.
			if exceedsElementBudget(int64(rows), int64(cols)) {
				return 0, 0, limits.Capf("linalg.%s: matrix too large (%dx%d exceeds the %d-element limit)", name, rows, cols, limits.MaxMatrixElements)
			}
		} else if len(rowv.List()) != cols {
			return 0, 0, fmt.Errorf("linalg.%s: matrix is not rectangular (row 0 has %d columns, row %d has %d)", name, cols, r, len(rowv.List()))
		}
		for c, e := range rowv.List() {
			if _, ok := e.AsFloat(); !ok {
				return 0, 0, fmt.Errorf("linalg.%s: matrix element [%d][%d] must be int or float, got %s", name, r, c, e.Kind)
			}
		}
	}
	return rows, cols, nil
}

// requireSquare returns the dimension n of a square matrix, or an error.
func requireSquare(name string, m [][]float64) (int, error) {
	if len(m) != len(m[0]) {
		return 0, fmt.Errorf("linalg.%s: matrix must be square, got %dx%d", name, len(m), len(m[0]))
	}
	return len(m), nil
}

// ---- result builders (strict: non-finite -> catchable error) ----

func isFinite(r float64) bool { return !math.IsNaN(r) && !math.IsInf(r, 0) }

func nonFinite(name string) (runtime.Value, error) {
	return runtime.Null(), fmt.Errorf("linalg.%s: result is undefined or infinite (magnitudes overflow the computation)", name)
}

// scalarVal wraps a computed float, rejecting a non-finite result.
func scalarVal(name string, r float64) (runtime.Value, error) {
	if !isFinite(r) {
		return nonFinite(name)
	}
	return runtime.FloatVal(r), nil
}

// vectorVal builds a `list of float`, rejecting a non-finite element.
func vectorVal(name string, v []float64) (runtime.Value, error) {
	cells := make([]runtime.Value, len(v))
	for i, f := range v {
		if !isFinite(f) {
			return nonFinite(name)
		}
		cells[i] = runtime.FloatVal(f)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeFloat), cells), nil
}

// matrixVal builds a `list of list of float`, rejecting a non-finite element.
func matrixVal(name string, m [][]float64) (runtime.Value, error) {
	rowType := types.ListType(types.PrimitiveType(types.TypeFloat))
	rows := make([]runtime.Value, len(m))
	for i, r := range m {
		cells := make([]runtime.Value, len(r))
		for j, f := range r {
			if !isFinite(f) {
				return nonFinite(name)
			}
			cells[j] = runtime.FloatVal(f)
		}
		rows[i] = runtime.ListVal(types.PrimitiveType(types.TypeFloat), cells)
	}
	return runtime.ListVal(rowType, rows), nil
}

// ---- vectors ----

func dotFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("linalg.dot expects 2 arguments (vector, vector), got %d", len(args))
	}
	a, err := vector("dot", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	b, err := vector("dot", args, 1)
	if err != nil {
		return runtime.Null(), err
	}
	if len(a) != len(b) {
		return runtime.Null(), fmt.Errorf("linalg.dot: vectors must be the same length (%d vs %d)", len(a), len(b))
	}
	s := 0.0
	for i := range a {
		s += a[i] * b[i]
	}
	return scalarVal("dot", s)
}

// normFn returns the Euclidean (L2) norm of a vector, or the Frobenius norm of a
// matrix (the square root of the sum of squared entries).
func normFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("linalg.norm expects 1 argument (vector or matrix), got %d", len(args))
	}
	if isMatrixArg(args[0]) {
		m, err := matrix("norm", args, 0)
		if err != nil {
			return runtime.Null(), err
		}
		return scalarVal("norm", l2(m...))
	}
	v, err := vector("norm", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	return scalarVal("norm", l2(v))
}

// normalizeFn returns the unit vector v / norm(v). The zero vector has no
// direction and is a catchable error.
func normalizeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("linalg.normalize expects 1 argument (vector), got %d", len(args))
	}
	v, err := vector("normalize", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	n := l2(v)
	// A non-finite norm means the magnitudes overflowed; dividing by +Inf would
	// silently yield a bogus all-zero "unit vector", so reject it (strict, and
	// consistent with linalg.norm) rather than return a wrong answer.
	if !isFinite(n) {
		return nonFinite("normalize")
	}
	if n == 0 {
		return runtime.Null(), fmt.Errorf("linalg.normalize: cannot normalize the zero vector (it has no direction)")
	}
	out := make([]float64, len(v))
	for i := range v {
		out[i] = v[i] / n
	}
	return vectorVal("normalize", out)
}

func distanceFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("linalg.distance expects 2 arguments (vector, vector), got %d", len(args))
	}
	a, b, err := twoVectors("distance", args)
	if err != nil {
		return runtime.Null(), err
	}
	d := make([]float64, len(a))
	for i := range a {
		d[i] = a[i] - b[i]
	}
	return scalarVal("distance", l2(d))
}

// scaleFn multiplies every element of a vector or a matrix by a scalar.
func scaleFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("linalg.scale expects 2 arguments (vector or matrix, scalar), got %d", len(args))
	}
	s, ok := args[1].AsFloat()
	if !ok {
		return runtime.Null(), fmt.Errorf("linalg.scale: scalar must be int or float, got %s", args[1].Kind)
	}
	if isMatrixArg(args[0]) {
		m, err := matrix("scale", args, 0)
		if err != nil {
			return runtime.Null(), err
		}
		out := make([][]float64, len(m))
		for i, row := range m {
			out[i] = make([]float64, len(row))
			for j, f := range row {
				out[i][j] = f * s
			}
		}
		return matrixVal("scale", out)
	}
	v, err := vector("scale", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	out := make([]float64, len(v))
	for i := range v {
		out[i] = v[i] * s
	}
	return vectorVal("scale", out)
}

func addFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return elementwise("add", args, func(x, y float64) float64 { return x + y })
}

func subFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return elementwise("sub", args, func(x, y float64) float64 { return x - y })
}

func crossFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("linalg.cross expects 2 arguments (vector, vector), got %d", len(args))
	}
	a, err := vector("cross", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	b, err := vector("cross", args, 1)
	if err != nil {
		return runtime.Null(), err
	}
	if len(a) != 3 || len(b) != 3 {
		return runtime.Null(), fmt.Errorf("linalg.cross: both vectors must have length 3 (got %d and %d)", len(a), len(b))
	}
	out := []float64{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
	return vectorVal("cross", out)
}

// ---- matrices ----

// matmulFn is the general product. Both operands matrices -> the matrix product;
// a matrix times a vector -> the vector `M v` (v as a column); a vector times a
// matrix -> the vector `v M` (v as a row). Two vectors are ambiguous - `dot` is
// the tool for that.
func matmulFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("linalg.matmul expects 2 arguments (matrix or vector, matrix or vector), got %d", len(args))
	}
	leftMat := isMatrixArg(args[0])
	rightMat := isMatrixArg(args[1])
	switch {
	case leftMat && rightMat:
		a, err := matrix("matmul", args, 0)
		if err != nil {
			return runtime.Null(), err
		}
		b, err := matrix("matmul", args, 1)
		if err != nil {
			return runtime.Null(), err
		}
		// a is m x n, b is n x p; the inner dimensions must match.
		if len(a[0]) != len(b) {
			return runtime.Null(), fmt.Errorf("linalg.matmul: inner dimensions must match (left is %dx%d, right is %dx%d)", len(a), len(a[0]), len(b), len(b[0]))
		}
		m, n, p := len(a), len(a[0]), len(b[0])
		// Inputs within the element cap can still give an m x p result far
		// past it (a column times a row). With m*n, n*p and m*p each at most
		// E = MaxMatrixElements, the work m*n*p is at most E^1.5 (2^33).
		if exceedsElementBudget(int64(m), int64(p)) {
			return runtime.Null(), limits.Capf("linalg.matmul: result too large (%dx%d exceeds the %d-element limit)", m, p, limits.MaxMatrixElements)
		}
		stop := cancelCheck(ctx)
		out := make([][]float64, m)
		for i := 0; i < m; i++ {
			if err := stop(); err != nil {
				return runtime.Null(), err
			}
			// i-k-j order walks b and the result row by row instead of
			// striding down b's columns (2048x2048: 73 s in i-j-k order).
			// Each element still sums its products from k = 0 up, starting
			// from 0, so the result is bit-identical to the i-j-k loop.
			row := make([]float64, p)
			for k := 0; k < n; k++ {
				aik, bk := a[i][k], b[k]
				for j := range row {
					row[j] += aik * bk[j]
				}
			}
			out[i] = row
		}
		return matrixVal("matmul", out)

	case leftMat: // matrix x vector -> vector (v as a column)
		a, err := matrix("matmul", args, 0)
		if err != nil {
			return runtime.Null(), err
		}
		v, err := vector("matmul", args, 1)
		if err != nil {
			return runtime.Null(), err
		}
		if len(a[0]) != len(v) {
			return runtime.Null(), fmt.Errorf("linalg.matmul: matrix columns (%d) must match vector length (%d)", len(a[0]), len(v))
		}
		out := make([]float64, len(a))
		for i := range a {
			s := 0.0
			for k := range v {
				s += a[i][k] * v[k]
			}
			out[i] = s
		}
		return vectorVal("matmul", out)

	case rightMat: // vector x matrix -> vector (v as a row)
		v, err := vector("matmul", args, 0)
		if err != nil {
			return runtime.Null(), err
		}
		b, err := matrix("matmul", args, 1)
		if err != nil {
			return runtime.Null(), err
		}
		if len(v) != len(b) {
			return runtime.Null(), fmt.Errorf("linalg.matmul: vector length (%d) must match matrix rows (%d)", len(v), len(b))
		}
		// Row-wise over b, each element summed from k = 0 up as before.
		out := make([]float64, len(b[0]))
		for k := range v {
			vk, bk := v[k], b[k]
			for j := range out {
				out[j] += vk * bk[j]
			}
		}
		return vectorVal("matmul", out)

	default: // vector x vector
		return runtime.Null(), fmt.Errorf("linalg.matmul of two vectors is ambiguous; use linalg.dot for the dot product")
	}
}

func transposeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("linalg.transpose expects 1 argument (matrix), got %d", len(args))
	}
	a, err := matrix("transpose", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	rows, cols := len(a), len(a[0])
	out := make([][]float64, cols)
	for j := 0; j < cols; j++ {
		out[j] = make([]float64, rows)
		for i := 0; i < rows; i++ {
			out[j][i] = a[i][j]
		}
	}
	return matrixVal("transpose", out)
}

func determinantFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("linalg.determinant expects 1 argument (matrix), got %d", len(args))
	}
	a, err := matrix("determinant", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if _, err := requireSquare("determinant", a); err != nil {
		return runtime.Null(), err
	}
	det, err := determinant(a, cancelCheck(ctx))
	if err != nil {
		return runtime.Null(), err
	}
	return scalarVal("determinant", det)
}

func inverseFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("linalg.inverse expects 1 argument (matrix), got %d", len(args))
	}
	a, err := matrix("inverse", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	if _, err := requireSquare("inverse", a); err != nil {
		return runtime.Null(), err
	}
	inv, err := inverse(a, cancelCheck(ctx))
	if err != nil {
		return runtime.Null(), err
	}
	return matrixVal("inverse", inv)
}

func solveFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("linalg.solve expects 2 arguments (matrix, vector), got %d", len(args))
	}
	a, err := matrix("solve", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	n, err := requireSquare("solve", a)
	if err != nil {
		return runtime.Null(), err
	}
	b, err := vector("solve", args, 1)
	if err != nil {
		return runtime.Null(), err
	}
	if len(b) != n {
		return runtime.Null(), fmt.Errorf("linalg.solve: right-hand side length %d must match the %dx%d matrix", len(b), n, n)
	}
	x, err := solve(a, b, cancelCheck(ctx))
	if err != nil {
		return runtime.Null(), err
	}
	return vectorVal("solve", x)
}

func identityFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("linalg.identity expects 1 argument (n), got %d", len(args))
	}
	if args[0].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("linalg.identity: n must be int, got %s", args[0].Kind)
	}
	n := args[0].Int()
	if n < 1 {
		return runtime.Null(), fmt.Errorf("linalg.identity: n must be >= 1, got %d", n)
	}
	// Bound the allocation: identity(n) materialises n*n elements. Reject a
	// dimension that would size make() past the cap, turning an uncatchable OOM
	// into a positioned, catchable error.
	if exceedsElementBudget(n, n) {
		return runtime.Null(), limits.Capf("linalg.identity: matrix too large (%dx%d exceeds the %d-element limit)", n, n, limits.MaxMatrixElements)
	}
	out := make([][]float64, n)
	for i := int64(0); i < n; i++ {
		out[i] = make([]float64, n)
		out[i][i] = 1
	}
	return matrixVal("identity", out)
}

// shapeFn returns [rows, cols] of a matrix as a `list of int`.
func shapeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("linalg.shape expects 1 argument (matrix), got %d", len(args))
	}
	rows, cols, err := checkMatrix("shape", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeInt), []runtime.Value{
		runtime.IntVal(int64(rows)),
		runtime.IntVal(int64(cols)),
	}), nil
}

// traceFn returns the trace (sum of the main-diagonal entries) of a square matrix.
func traceFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("linalg.trace expects 1 argument (matrix), got %d", len(args))
	}
	m, err := matrix("trace", args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	n, err := requireSquare("trace", m)
	if err != nil {
		return runtime.Null(), err
	}
	s := 0.0
	for i := 0; i < n; i++ {
		s += m[i][i]
	}
	return scalarVal("trace", s)
}

// zerosFn builds a `rows x cols` matrix of zeros (the companion to identity).
func zerosFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("linalg.zeros expects 2 arguments (rows, cols), got %d", len(args))
	}
	if args[0].Kind != runtime.KindInt || args[1].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("linalg.zeros: rows and cols must be int")
	}
	rows, cols := args[0].Int(), args[1].Int()
	if rows < 1 || cols < 1 {
		return runtime.Null(), fmt.Errorf("linalg.zeros: rows and cols must be >= 1, got %dx%d", rows, cols)
	}
	// Bound the allocation the same way identity does: reject dimensions that
	// would size make() past the cap (a thin 1 x N / N x 1 shape too).
	if exceedsElementBudget(rows, cols) {
		return runtime.Null(), limits.Capf("linalg.zeros: matrix too large (%dx%d exceeds the %d-element limit)", rows, cols, limits.MaxMatrixElements)
	}
	out := make([][]float64, rows)
	for i := range out {
		out[i] = make([]float64, cols)
	}
	return matrixVal("zeros", out)
}

// ---- shared helpers ----

// l2 is the Euclidean norm of the values of vs taken together, scaled by the
// largest magnitude before squaring (as hypot is), so components below about
// 1e-162 do not underflow to 0 and above about 1e154 do not overflow, when the
// norm itself is representable.
func l2(vs ...[]float64) float64 {
	scale := 0.0
	for _, v := range vs {
		for _, f := range v {
			if a := math.Abs(f); a > scale || math.IsNaN(a) {
				scale = a
			}
		}
	}
	if scale == 0 || math.IsInf(scale, 0) || math.IsNaN(scale) {
		return scale
	}
	s := 0.0
	for _, v := range vs {
		for _, f := range v {
			r := f / scale
			s += r * r
		}
	}
	return scale * math.Sqrt(s)
}

func twoVectors(name string, args []runtime.Value) ([]float64, []float64, error) {
	a, err := vector(name, args, 0)
	if err != nil {
		return nil, nil, err
	}
	b, err := vector(name, args, 1)
	if err != nil {
		return nil, nil, err
	}
	if len(a) != len(b) {
		return nil, nil, fmt.Errorf("linalg.%s: vectors must be the same length (%d vs %d)", name, len(a), len(b))
	}
	return a, b, nil
}

// elementwise applies op pairwise over two vectors or two matrices (both
// operands must be the same shape category and the same dimensions).
func elementwise(name string, args []runtime.Value, op func(x, y float64) float64) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("linalg.%s expects 2 arguments (both vectors or both matrices), got %d", name, len(args))
	}
	if isMatrixArg(args[0]) || isMatrixArg(args[1]) {
		a, err := matrix(name, args, 0)
		if err != nil {
			return runtime.Null(), err
		}
		b, err := matrix(name, args, 1)
		if err != nil {
			return runtime.Null(), err
		}
		if len(a) != len(b) || len(a[0]) != len(b[0]) {
			return runtime.Null(), fmt.Errorf("linalg.%s: matrices must have the same shape (%dx%d vs %dx%d)", name, len(a), len(a[0]), len(b), len(b[0]))
		}
		out := make([][]float64, len(a))
		for i := range a {
			out[i] = make([]float64, len(a[i]))
			for j := range a[i] {
				out[i][j] = op(a[i][j], b[i][j])
			}
		}
		return matrixVal(name, out)
	}
	a, b, err := twoVectors(name, args)
	if err != nil {
		return runtime.Null(), err
	}
	out := make([]float64, len(a))
	for i := range a {
		out[i] = op(a[i], b[i])
	}
	return vectorVal(name, out)
}

// cancelCheck returns the poll the O(n^3) routines run once per outer row or
// column: an error once the calling task is cancelled (task.cancel, a request
// deadline), nil otherwise and always on the main goroutine.
func cancelCheck(ctx runtime.BuiltinCtx) func() error {
	ts := ctx.Cancel
	return func() error {
		if ts != nil && ts.Cancelled.Load() {
			return runtime.ErrTaskCancelled()
		}
		return nil
	}
}

// copyMatrix returns a deep copy of m (the elimination routines mutate their
// working copy, never the caller's input).
func copyMatrix(m [][]float64) [][]float64 {
	out := make([][]float64, len(m))
	for i, r := range m {
		out[i] = append([]float64(nil), r...)
	}
	return out
}

// determinant computes det(a) by Gaussian elimination with partial pivoting. A
// singular matrix returns 0 (a valid, finite result - only inverse / solve treat
// singularity as an error). stop (see cancelCheck) runs once per column.
func determinant(a [][]float64, stop func() error) (float64, error) {
	m := copyMatrix(a)
	n := len(m)
	// The product of the pivots, as det * 2^exp: it can leave the float range on
	// the way to a determinant that does not (diag(1e200, 1e200, 1e-300)).
	det, exp := 1.0, 0
	for i := 0; i < n; i++ {
		if err := stop(); err != nil {
			return 0, err
		}
		p := i
		for r := i + 1; r < n; r++ {
			if math.Abs(m[r][i]) > math.Abs(m[p][i]) {
				p = r
			}
		}
		if m[p][i] == 0 {
			return 0, nil
		}
		if p != i {
			m[i], m[p] = m[p], m[i]
			det = -det
		}
		f, e := math.Frexp(m[i][i])
		det, exp = det*f, exp+e
		f, e = math.Frexp(det)
		det, exp = f, exp+e
		for r := i + 1; r < n; r++ {
			f := m[r][i] / m[i][i]
			for c := i; c < n; c++ {
				m[r][c] -= f * m[i][c]
			}
		}
	}
	return math.Ldexp(det, exp), nil
}

// errSingular is the sentinel a caller turns into a positioned error.
var errSingular = fmt.Errorf("matrix is singular (not invertible)")

// singularScales returns each row's and column's largest magnitude in a. solve
// and inverse treat a pivot as zero when it is at most n * eps times the
// smaller of the scales of its original row and its column: a matrix singular
// up to rounding (such as [[1,2,3],[4,5,6],[7,8,9]]) then errors instead of
// returning entries near 1e16, while a merely badly scaled matrix
// (diag(1e-20, 1)) still inverts.
func singularScales(a [][]float64) (rows, cols []float64) {
	n := len(a)
	rows, cols = make([]float64, n), make([]float64, n)
	for i := range a {
		for j, v := range a[i] {
			v = math.Abs(v)
			rows[i] = math.Max(rows[i], v)
			cols[j] = math.Max(cols[j], v)
		}
	}
	return rows, cols
}

// negligiblePivot reports whether piv counts as zero for a row / column of the
// given scales in an n x n elimination.
func negligiblePivot(piv, rowScale, colScale float64, n int) bool {
	return math.Abs(piv) <= float64(n)*0x1p-52*math.Min(rowScale, colScale)
}

// solve solves a x = b by Gauss-Jordan elimination with partial pivoting.
// stop (see cancelCheck) runs once per column.
func solve(a [][]float64, b []float64, stop func() error) ([]float64, error) {
	n := len(a)
	// Augmented [a | b].
	m := make([][]float64, n)
	for i := 0; i < n; i++ {
		m[i] = append(append([]float64(nil), a[i]...), b[i])
	}
	rowScale, colScale := singularScales(a)
	for i := 0; i < n; i++ {
		if err := stop(); err != nil {
			return nil, err
		}
		p := i
		for r := i + 1; r < n; r++ {
			if math.Abs(m[r][i]) > math.Abs(m[p][i]) {
				p = r
			}
		}
		if negligiblePivot(m[p][i], rowScale[p], colScale[i], n) {
			return nil, fmt.Errorf("linalg.solve: %v", errSingular)
		}
		m[i], m[p] = m[p], m[i]
		rowScale[i], rowScale[p] = rowScale[p], rowScale[i]
		for r := 0; r < n; r++ {
			if r == i {
				continue
			}
			f := m[r][i] / m[i][i]
			for c := i; c <= n; c++ {
				m[r][c] -= f * m[i][c]
			}
		}
	}
	x := make([]float64, n)
	for i := 0; i < n; i++ {
		x[i] = m[i][n] / m[i][i]
	}
	return x, nil
}

// inverse computes a^-1 by Gauss-Jordan elimination on the augmented [a | I].
// stop (see cancelCheck) runs once per column.
func inverse(a [][]float64, stop func() error) ([][]float64, error) {
	n := len(a)
	m := make([][]float64, n)
	for i := 0; i < n; i++ {
		m[i] = make([]float64, 2*n)
		copy(m[i], a[i])
		m[i][n+i] = 1
	}
	rowScale, colScale := singularScales(a)
	for i := 0; i < n; i++ {
		if err := stop(); err != nil {
			return nil, err
		}
		p := i
		for r := i + 1; r < n; r++ {
			if math.Abs(m[r][i]) > math.Abs(m[p][i]) {
				p = r
			}
		}
		if negligiblePivot(m[p][i], rowScale[p], colScale[i], n) {
			return nil, fmt.Errorf("linalg.inverse: %v", errSingular)
		}
		m[i], m[p] = m[p], m[i]
		rowScale[i], rowScale[p] = rowScale[p], rowScale[i]
		piv := m[i][i]
		// The pivot row is 0 left of column i.
		pr := m[i][i:]
		for c := range pr {
			pr[c] /= piv
		}
		for r := 0; r < n; r++ {
			if r == i {
				continue
			}
			row := m[r][i:]
			f := row[0]
			if f == 0 {
				continue
			}
			for c, v := range pr {
				row[c] -= f * v
			}
		}
	}
	inv := make([][]float64, n)
	for i := 0; i < n; i++ {
		inv[i] = append([]float64(nil), m[i][n:]...)
	}
	return inv, nil
}
