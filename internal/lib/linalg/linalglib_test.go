// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package linalglib

import (
	"math"
	"testing"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// vec builds a `list of float` Value from raw floats.
func vec(fs ...float64) runtime.Value {
	cells := make([]runtime.Value, len(fs))
	for i, f := range fs {
		cells[i] = runtime.FloatVal(f)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeFloat), cells)
}

// mat builds a `list of list of float` Value from raw rows.
func mat(rows ...[]float64) runtime.Value {
	rowType := types.ListType(types.PrimitiveType(types.TypeFloat))
	vals := make([]runtime.Value, len(rows))
	for i, r := range rows {
		vals[i] = vec(r...)
	}
	return runtime.ListVal(rowType, vals)
}

// call invokes a builtin with the given args.
func call(fn runtime.Builtin, args ...runtime.Value) (runtime.Value, error) {
	return fn(runtime.BuiltinCtx{}, args)
}

// floats reads back a `list of float` result.
func floats(t *testing.T, v runtime.Value) []float64 {
	t.Helper()
	if v.Kind != runtime.KindList {
		t.Fatalf("expected list result, got %s", v.Kind)
	}
	out := make([]float64, len(v.List()))
	for i, e := range v.List() {
		f, ok := e.AsFloat()
		if !ok {
			t.Fatalf("element %d is not numeric: %s", i, e.Kind)
		}
		out[i] = f
	}
	return out
}

func approxEq(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestVectors(t *testing.T) {
	if v, err := call(dotFn, vec(1, 2, 3), vec(4, 5, 6)); err != nil || v.Float() != 32 {
		t.Fatalf("dot = %v, %v; want 32", v, err)
	}
	if v, err := call(normFn, vec(3, 4)); err != nil || v.Float() != 5 {
		t.Fatalf("norm = %v, %v; want 5", v, err)
	}
	if v, err := call(distanceFn, vec(0, 0), vec(3, 4)); err != nil || v.Float() != 5 {
		t.Fatalf("distance = %v, %v; want 5", v, err)
	}
	if v, err := call(scaleFn, vec(1, 2), runtime.FloatVal(3)); err != nil {
		t.Fatalf("scale err %v", err)
	} else if got := floats(t, v); got[0] != 3 || got[1] != 6 {
		t.Fatalf("scale = %v; want [3 6]", got)
	}
	if v, err := call(addFn, vec(1, 2), vec(3, 4)); err != nil {
		t.Fatalf("add err %v", err)
	} else if got := floats(t, v); got[0] != 4 || got[1] != 6 {
		t.Fatalf("add = %v; want [4 6]", got)
	}
	if v, err := call(subFn, vec(5, 7), vec(3, 4)); err != nil {
		t.Fatalf("sub err %v", err)
	} else if got := floats(t, v); got[0] != 2 || got[1] != 3 {
		t.Fatalf("sub = %v; want [2 3]", got)
	}
	// x cross y = z (right-hand rule).
	if v, err := call(crossFn, vec(1, 0, 0), vec(0, 1, 0)); err != nil {
		t.Fatalf("cross err %v", err)
	} else if got := floats(t, v); got[0] != 0 || got[1] != 0 || got[2] != 1 {
		t.Fatalf("cross = %v; want [0 0 1]", got)
	}
}

func TestMatrices(t *testing.T) {
	a := mat([]float64{1, 2}, []float64{3, 4})
	if v, err := call(matmulFn, a, mat([]float64{5, 6}, []float64{7, 8})); err != nil {
		t.Fatalf("matmul err %v", err)
	} else {
		got := v.List()
		r0 := floats(t, got[0])
		r1 := floats(t, got[1])
		if r0[0] != 19 || r0[1] != 22 || r1[0] != 43 || r1[1] != 50 {
			t.Fatalf("matmul = [%v %v]; want [[19 22][43 50]]", r0, r1)
		}
	}
	if v, err := call(determinantFn, a); err != nil || v.Float() != -2 {
		t.Fatalf("det = %v, %v; want -2", v, err)
	}
	if v, err := call(transposeFn, a); err != nil {
		t.Fatalf("transpose err %v", err)
	} else {
		r0 := floats(t, v.List()[0])
		if r0[0] != 1 || r0[1] != 3 {
			t.Fatalf("transpose row0 = %v; want [1 3]", r0)
		}
	}
	// inverse then multiply back -> identity.
	inv, err := call(inverseFn, a)
	if err != nil {
		t.Fatalf("inverse err %v", err)
	}
	prod, err := call(matmulFn, a, inv)
	if err != nil {
		t.Fatalf("matmul(a, inv) err %v", err)
	}
	id := prod.List()
	if !approxEq(floats(t, id[0])[0], 1) || !approxEq(floats(t, id[0])[1], 0) ||
		!approxEq(floats(t, id[1])[0], 0) || !approxEq(floats(t, id[1])[1], 1) {
		t.Fatalf("a * inverse(a) is not identity: %v", prod)
	}
}

func TestSolve(t *testing.T) {
	// 2x + y = 3 ; x + 3y = 5  ->  x = 0.8, y = 1.4
	x, err := call(solveFn, mat([]float64{2, 1}, []float64{1, 3}), vec(3, 5))
	if err != nil {
		t.Fatalf("solve err %v", err)
	}
	got := floats(t, x)
	if !approxEq(got[0], 0.8) || !approxEq(got[1], 1.4) {
		t.Fatalf("solve = %v; want [0.8 1.4]", got)
	}
}

func TestIdentityAndShape(t *testing.T) {
	id, err := call(identityFn, runtime.IntVal(3))
	if err != nil {
		t.Fatalf("identity err %v", err)
	}
	if len(id.List()) != 3 {
		t.Fatalf("identity rows = %d; want 3", len(id.List()))
	}
	diag := floats(t, id.List()[1])
	if diag[0] != 0 || diag[1] != 1 || diag[2] != 0 {
		t.Fatalf("identity row1 = %v; want [0 1 0]", diag)
	}
	sh, err := call(shapeFn, mat([]float64{1, 2, 3}, []float64{4, 5, 6}))
	if err != nil {
		t.Fatalf("shape err %v", err)
	}
	if sh.List()[0].Int() != 2 || sh.List()[1].Int() != 3 {
		t.Fatalf("shape = [%d %d]; want [2 3]", sh.List()[0].Int(), sh.List()[1].Int())
	}
}

func TestMatrixArithmetic(t *testing.T) {
	a := mat([]float64{1, 2}, []float64{3, 4})
	b := mat([]float64{5, 6}, []float64{7, 8})
	// add / sub / scale are polymorphic over matrices.
	if v, err := call(addFn, a, b); err != nil {
		t.Fatalf("mat add err %v", err)
	} else if r := floats(t, v.List()[0]); r[0] != 6 || r[1] != 8 {
		t.Fatalf("mat add row0 = %v; want [6 8]", r)
	}
	if v, err := call(subFn, b, a); err != nil {
		t.Fatalf("mat sub err %v", err)
	} else if r := floats(t, v.List()[1]); r[0] != 4 || r[1] != 4 {
		t.Fatalf("mat sub row1 = %v; want [4 4]", r)
	}
	if v, err := call(scaleFn, a, runtime.FloatVal(2)); err != nil {
		t.Fatalf("mat scale err %v", err)
	} else if r := floats(t, v.List()[0]); r[0] != 2 || r[1] != 4 {
		t.Fatalf("mat scale row0 = %v; want [2 4]", r)
	}
	// trace of the main diagonal.
	if v, err := call(traceFn, a); err != nil || v.Float() != 5 {
		t.Fatalf("trace = %v, %v; want 5", v, err)
	}
	// zeros builds a rows x cols matrix.
	if v, err := call(zerosFn, runtime.IntVal(2), runtime.IntVal(3)); err != nil {
		t.Fatalf("zeros err %v", err)
	} else if len(v.List()) != 2 || len(v.List()[0].List()) != 3 || floats(t, v.List()[0])[2] != 0 {
		t.Fatalf("zeros = %v; want 2x3 of 0", v)
	}
}

func TestMatVec(t *testing.T) {
	a := mat([]float64{1, 2}, []float64{3, 4})
	// matrix x vector -> vector (column).
	if v, err := call(matmulFn, a, vec(1, 1)); err != nil {
		t.Fatalf("M*v err %v", err)
	} else if got := floats(t, v); got[0] != 3 || got[1] != 7 {
		t.Fatalf("M*v = %v; want [3 7]", got)
	}
	// vector x matrix -> vector (row).
	if v, err := call(matmulFn, vec(1, 1), a); err != nil {
		t.Fatalf("v*M err %v", err)
	} else if got := floats(t, v); got[0] != 4 || got[1] != 6 {
		t.Fatalf("v*M = %v; want [4 6]", got)
	}
	// two vectors are ambiguous - an error, not a silent dot product.
	if _, err := call(matmulFn, vec(1, 2), vec(3, 4)); err == nil {
		t.Error("matmul of two vectors: expected an error, got nil")
	}
}

func TestNormAndNormalize(t *testing.T) {
	// normalize -> unit vector.
	if v, err := call(normalizeFn, vec(3, 4)); err != nil {
		t.Fatalf("normalize err %v", err)
	} else if got := floats(t, v); !approxEq(got[0], 0.6) || !approxEq(got[1], 0.8) {
		t.Fatalf("normalize = %v; want [0.6 0.8]", got)
	}
	// the zero vector has no direction.
	if _, err := call(normalizeFn, vec(0, 0)); err == nil {
		t.Error("normalize(zero): expected an error, got nil")
	}
	// norm is polymorphic: Frobenius norm of a matrix.
	if v, err := call(normFn, mat([]float64{3, 0}, []float64{0, 4})); err != nil || v.Float() != 5 {
		t.Fatalf("frobenius norm = %v, %v; want 5", v, err)
	}
	// Strict: a norm past the float64 range must error, not silently return a
	// zero vector (which dividing by +Inf would yield) - consistent with norm.
	// (Components near the ceiling whose norm fits normalize fine.)
	big := math.MaxFloat64
	if _, err := call(normalizeFn, vec(big, big)); err == nil {
		t.Error("normalize of an overflowing vector: expected an error, got nil")
	}
}

// TestElementBudget pins the shared allocation bound directly, without building
// an oversized value: exceedsElementBudget is the single check every entry point
// uses (both constructors and the vector / matrix readers), so exercising its
// logic covers the reader guard - which otherwise could only be tested by
// actually materialising a ~285 MiB input. A square shape at the cap is allowed;
// one element past it, an oversized single dimension, and a thin N x 1 shape whose
// product exceeds the cap are all rejected.
func TestElementBudget(t *testing.T) {
	budget := int64(limits.MaxMatrixElements)
	isqrt := int64(1) << 10 // 1024; 1024*1024 == 1<<20 == cap on the default build
	cases := []struct {
		r, c   int64
		exceed bool
	}{
		{1, 1, false},
		{isqrt, isqrt, isqrt*isqrt > budget}, // square at (or under) the cap
		{budget, 1, false},                   // a full column, exactly the cap
		{budget + 1, 1, true},                // one past the cap in one dimension
		{1, budget + 1, true},                // thin row past the cap
		{budget, 2, true},                    // product exceeds the cap
		{budget / 2, 3, true},                // product exceeds the cap without a huge single dim
	}
	for _, c := range cases {
		if got := exceedsElementBudget(c.r, c.c); got != c.exceed {
			t.Errorf("exceedsElementBudget(%d, %d) = %t, want %t", c.r, c.c, got, c.exceed)
		}
	}
}

// TestConstructorAllocationBounded pins the OOM guard at the builtin boundary:
// identity / zeros size their allocation from an integer argument, so an oversize
// dimension must be a catchable error rather than a fatal, uncatchable make() OOM.
// The guard fires before any allocation, so these stay cheap. A dimension at or
// below the cap still builds.
func TestConstructorAllocationBounded(t *testing.T) {
	over := int64(limits.MaxMatrixElements) + 1
	if _, err := call(identityFn, runtime.IntVal(over)); err == nil {
		t.Error("identity past the element cap: expected an error, got nil")
	}
	if _, err := call(zerosFn, runtime.IntVal(over), runtime.IntVal(2)); err == nil {
		t.Error("zeros past the element cap: expected an error, got nil")
	}
	// A thin N x 1 shape must not slip past via the product check.
	if _, err := call(zerosFn, runtime.IntVal(over), runtime.IntVal(1)); err == nil {
		t.Error("zeros with an oversized thin dimension: expected an error, got nil")
	}
	// A modest matrix still builds.
	if v, err := call(identityFn, runtime.IntVal(4)); err != nil || len(v.List()) != 4 {
		t.Fatalf("identity(4) = %v, %v; want a 4x4 matrix", v, err)
	}
}

// TestStrictErrors pins the catchable-error contract: dimension mismatches,
// non-rectangular matrices, non-square operands, singular inverse/solve, and a
// bad cross length are all errors rather than silent wrong answers.
func TestStrictErrors(t *testing.T) {
	cases := []struct {
		name string
		call func() (runtime.Value, error)
	}{
		{"dot mismatch", func() (runtime.Value, error) { return call(dotFn, vec(1, 2), vec(1)) }},
		{"non-rectangular", func() (runtime.Value, error) {
			return call(transposeFn, mat([]float64{1, 2}, []float64{3}))
		}},
		{"matmul inner mismatch", func() (runtime.Value, error) {
			return call(matmulFn, mat([]float64{1, 2, 3}), mat([]float64{1, 2}))
		}},
		{"non-square determinant", func() (runtime.Value, error) {
			return call(determinantFn, mat([]float64{1, 2, 3}, []float64{4, 5, 6}))
		}},
		{"singular inverse", func() (runtime.Value, error) {
			return call(inverseFn, mat([]float64{1, 2}, []float64{2, 4}))
		}},
		{"singular solve", func() (runtime.Value, error) {
			return call(solveFn, mat([]float64{1, 2}, []float64{2, 4}), vec(1, 2))
		}},
		{"cross non-3", func() (runtime.Value, error) { return call(crossFn, vec(1, 2), vec(3, 4)) }},
		{"identity zero", func() (runtime.Value, error) { return call(identityFn, runtime.IntVal(0)) }},
		{"matrix shape mismatch", func() (runtime.Value, error) {
			return call(addFn, mat([]float64{1, 2}), mat([]float64{1, 2}, []float64{3, 4}))
		}},
		{"vector plus matrix", func() (runtime.Value, error) {
			return call(addFn, vec(1, 2), mat([]float64{1, 2}))
		}},
		{"matvec dim mismatch", func() (runtime.Value, error) {
			return call(matmulFn, mat([]float64{1, 2}), vec(1, 2, 3))
		}},
		{"trace non-square", func() (runtime.Value, error) {
			return call(traceFn, mat([]float64{1, 2, 3}, []float64{4, 5, 6}))
		}},
		{"zeros non-positive", func() (runtime.Value, error) {
			return call(zerosFn, runtime.IntVal(0), runtime.IntVal(3))
		}},
	}
	for _, c := range cases {
		if _, err := c.call(); err == nil {
			t.Errorf("%s: expected an error, got nil", c.name)
		}
	}
	// A singular matrix has determinant 0 (a valid, finite result), not an error.
	if v, err := call(determinantFn, mat([]float64{1, 2}, []float64{2, 4})); err != nil || v.Float() != 0 {
		t.Errorf("determinant of singular = %v, %v; want 0, nil", v, err)
	}
}

// TestNonFiniteRejected pins the strict stance: a computation whose magnitudes
// overflow float64 (to +/-Inf, and thence NaN) is a catchable error, never a
// non-finite Value leaking into the type system.
func TestNonFiniteRejected(t *testing.T) {
	big := math.Pow(2, 1023) // doubling this overflows to +Inf
	if _, err := call(dotFn, vec(big, big), vec(big, big)); err == nil {
		t.Error("dot of overflowing vectors: expected an error, got nil")
	}
	if _, err := call(scaleFn, vec(big), runtime.FloatVal(4)); err == nil {
		t.Error("scale past the float ceiling: expected an error, got nil")
	}
	if _, err := call(matmulFn, mat([]float64{big, big}), mat([]float64{big}, []float64{big})); err == nil {
		t.Error("matmul overflow: expected an error, got nil")
	}
}

// Norms scale by the largest component before squaring: tiny and huge
// components give their representable norm instead of 0 or an overflow.
func TestNormNoUnderOrOverflow(t *testing.T) {
	for _, tc := range []struct {
		v    runtime.Value
		want float64
	}{
		{vec(1e-200, 1e-200), math.Sqrt2 * 1e-200},
		{vec(3e200, 4e200), 5e200},
		{vec(3, 4), 5},
	} {
		v, err := call(normFn, tc.v)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(v.Float()-tc.want) > tc.want*1e-15 {
			t.Errorf("norm = %v, want %v", v.Float(), tc.want)
		}
	}
	u, err := call(normalizeFn, vec(3e-200, 4e-200))
	if err != nil {
		t.Fatalf("normalize of a tiny vector: %v", err)
	}
	if f := floats(t, u); math.Abs(f[0]-0.6) > 1e-15 || math.Abs(f[1]-0.8) > 1e-15 {
		t.Errorf("normalize = %v", f)
	}
	d, err := call(distanceFn, vec(0, 0), vec(3e200, 4e200))
	if err != nil || math.Abs(d.Float()-5e200) > 5e185 {
		t.Errorf("distance = %v, %v", d, err)
	}
}

// TestDeterminantIntermediateRange: the product of the pivots may leave the
// float range as long as the determinant does not.
func TestDeterminantIntermediateRange(t *testing.T) {
	none := func() error { return nil }
	diag := func(d ...float64) [][]float64 {
		m := make([][]float64, len(d))
		for i := range m {
			m[i] = make([]float64, len(d))
			m[i][i] = d[i]
		}
		return m
	}
	for _, c := range []struct {
		m    [][]float64
		want float64
	}{
		{diag(1e200, 1e200, 1e-300), 1e100},
		{diag(1e-200, 1e-200, 1e300), 1e-100},
		{diag(2, -3, 4), -24},
		{diag(1e200, 1e200), math.Inf(1)},
		{diag(1e-200, 1e-200), 0},
	} {
		got, err := determinant(c.m, none)
		if err != nil || got != c.want && math.Abs(got-c.want) > 1e-14*math.Abs(c.want) {
			t.Errorf("determinant = %v (%v), want %v", got, err, c.want)
		}
	}
}

// TestInversePermuted: rows that need swaps and hold zeros invert exactly.
func TestInversePermuted(t *testing.T) {
	a := [][]float64{{0, 2, 0, 1}, {4, 0, 0, 0}, {0, 0, 0, 8}, {1, 0, 2, 0}}
	inv, err := inverse(a, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	for i := range a {
		for j := range a {
			s := 0.0
			for k := range a {
				s += a[i][k] * inv[k][j]
			}
			want := 0.0
			if i == j {
				want = 1
			}
			if !approxEq(s, want) {
				t.Errorf("(a * inv)[%d][%d] = %v", i, j, s)
			}
		}
	}
}
