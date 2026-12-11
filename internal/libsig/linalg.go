// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	// Vectors and matrices accept int and float elements mixed, so arguments
	// are `list of any`; a matrix is a list of rows.
	add("linalg", `
dot(list of any, list of any) float -- Returns the dot product of two equal-length vectors.
owned cross(list of any, list of any) list of float -- Returns the cross product of two 3-element vectors.
distance(list of any, list of any) float -- Returns the Euclidean distance between two equal-length vectors.
owned normalize(list of any) list of float -- Returns the unit vector in the direction of the vector; throws for the zero vector.
norm(list of any) float -- Returns the Euclidean norm of a vector or the Frobenius norm of a matrix.
owned scale(list of any, int|float) list of float|list of list of float -- Returns the vector or matrix with every element multiplied by the scalar.
owned add(list of any, list of any) list of float|list of list of float -- Returns the element-wise sum of two vectors or matrices of the same shape.
owned sub(list of any, list of any) list of float|list of list of float -- Returns the element-wise difference of two vectors or matrices of the same shape.
owned matmul(list of any, list of any) list of float|list of list of float -- Multiplies matrix by matrix, matrix by column vector, or row vector by matrix; two vectors throw.
owned transpose(list of any) list of list of float -- Returns the matrix with rows turned into columns.
trace(list of any) float -- Returns the sum of the main diagonal of a square matrix.
determinant(list of any) float -- Returns the determinant of a square matrix by Gaussian elimination, 0 for a singular one.
owned inverse(list of any) list of list of float -- Returns the inverse of a square matrix by Gauss-Jordan elimination; throws for a singular matrix.
owned solve(list of any, list of any) list of float -- Solves the linear system A x = b for x with a square matrix; throws for a singular matrix.
owned identity(int) list of list of float -- Returns the n x n identity matrix for n >= 1.
owned zeros(int, int) list of list of float -- Returns a matrix of zeros with the given row and column counts, both at least 1.
owned shape(list of any) list of int -- Returns [rows, cols] of a matrix.
`)
}
