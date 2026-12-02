// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	// Vectors and matrices accept int and float elements mixed, so arguments
	// are `list of any`; a matrix is a list of rows.
	add("linalg", `
dot(list of any, list of any) float
owned cross(list of any, list of any) list of float
distance(list of any, list of any) float
owned normalize(list of any) list of float
norm(list of any) float
owned scale(list of any, int|float) list of float|list of list of float
owned add(list of any, list of any) list of float|list of list of float
owned sub(list of any, list of any) list of float|list of list of float
owned matmul(list of any, list of any) list of float|list of list of float
owned transpose(list of any) list of list of float
trace(list of any) float
determinant(list of any) float
owned inverse(list of any) list of list of float
owned solve(list of any, list of any) list of float
owned identity(int) list of list of float
owned zeros(int, int) list of list of float
owned shape(list of any) list of int
`)
}
