// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package linalglib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned. The internal check of ownCheck also catches a
// matrix whose rows share one row list.
func TestOwnedResults(t *testing.T) {
	iv := interpreter.IntVal
	v3 := vec(1, 2, 3)
	w3 := vec(4, 5, 7)
	m := mat([]float64{2, 1}, []float64{1, 3})
	r := mat([]float64{1, 2, 3}, []float64{4, 5, 6})
	cases := []struct {
		name string
		fn   interpreter.Builtin
		args []interpreter.Value
	}{
		{"cross", crossFn, []interpreter.Value{v3, w3}},
		{"normalize", normalizeFn, []interpreter.Value{v3}},
		{"normalize unit", normalizeFn, []interpreter.Value{vec(1, 0, 0)}},
		{"scale vector by 1", scaleFn, []interpreter.Value{v3, iv(1)}},
		{"scale matrix by 1", scaleFn, []interpreter.Value{m, iv(1)}},
		{"add vectors", addFn, []interpreter.Value{v3, vec(0, 0, 0)}},
		{"add matrices", addFn, []interpreter.Value{m, mat([]float64{0, 0}, []float64{0, 0})}},
		{"sub vectors", subFn, []interpreter.Value{v3, vec(0, 0, 0)}},
		{"sub matrices", subFn, []interpreter.Value{m, m}},
		{"matmul identity", matmulFn, []interpreter.Value{m, mat([]float64{1, 0}, []float64{0, 1})}},
		{"matmul matrix vector", matmulFn, []interpreter.Value{r, v3}},
		{"matmul vector matrix", matmulFn, []interpreter.Value{vec(1, 1), r}},
		{"transpose", transposeFn, []interpreter.Value{r}},
		{"transpose 1x1", transposeFn, []interpreter.Value{mat([]float64{5})}},
		{"inverse", inverseFn, []interpreter.Value{m}},
		{"solve", solveFn, []interpreter.Value{m, vec(3, 4)}},
		{"identity", identityFn, []interpreter.Value{iv(3)}},
		{"zeros", zerosFn, []interpreter.Value{iv(3), iv(2)}},
		{"shape", shapeFn, []interpreter.Value{r}},
	}
	for _, c := range cases {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), c.args...)
	}
}
