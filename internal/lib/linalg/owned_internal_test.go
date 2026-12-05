// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package linalglib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned. The internal check of ownCheck also catches a
// matrix whose rows share one row list.
func TestOwnedResults(t *testing.T) {
	iv := runtime.IntVal
	v3 := vec(1, 2, 3)
	w3 := vec(4, 5, 7)
	m := mat([]float64{2, 1}, []float64{1, 3})
	r := mat([]float64{1, 2, 3}, []float64{4, 5, 6})
	cases := []struct {
		name string
		fn   runtime.Builtin
		args []runtime.Value
	}{
		{"cross", crossFn, []runtime.Value{v3, w3}},
		{"normalize", normalizeFn, []runtime.Value{v3}},
		{"normalize unit", normalizeFn, []runtime.Value{vec(1, 0, 0)}},
		{"scale vector by 1", scaleFn, []runtime.Value{v3, iv(1)}},
		{"scale matrix by 1", scaleFn, []runtime.Value{m, iv(1)}},
		{"add vectors", addFn, []runtime.Value{v3, vec(0, 0, 0)}},
		{"add matrices", addFn, []runtime.Value{m, mat([]float64{0, 0}, []float64{0, 0})}},
		{"sub vectors", subFn, []runtime.Value{v3, vec(0, 0, 0)}},
		{"sub matrices", subFn, []runtime.Value{m, m}},
		{"matmul identity", matmulFn, []runtime.Value{m, mat([]float64{1, 0}, []float64{0, 1})}},
		{"matmul matrix vector", matmulFn, []runtime.Value{r, v3}},
		{"matmul vector matrix", matmulFn, []runtime.Value{vec(1, 1), r}},
		{"transpose", transposeFn, []runtime.Value{r}},
		{"transpose 1x1", transposeFn, []runtime.Value{mat([]float64{5})}},
		{"inverse", inverseFn, []runtime.Value{m}},
		{"solve", solveFn, []runtime.Value{m, vec(3, 4)}},
		{"identity", identityFn, []runtime.Value{iv(3)}},
		{"zeros", zerosFn, []runtime.Value{iv(3), iv(2)}},
		{"shape", shapeFn, []runtime.Value{r}},
	}
	for _, c := range cases {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), c.args...)
	}
}
