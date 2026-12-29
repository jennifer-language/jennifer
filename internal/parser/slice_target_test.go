// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"errors"
	"testing"
)

// A slice anywhere in an assignment target is a parse error at the slice.
func TestSliceInAssignmentTarget(t *testing.T) {
	for _, stmt := range []string{
		`$xs[0..2] = [1];`,
		`$xs[0..2][0] = 9;`,
		`$xs[0..2][] = 5;`,
		`$xs[0..2][0].x = 9;`,
		`$xs[0..2][0].x[1][] = 9;`,
		`$xs[..][0] = 9;`,
	} {
		_, err := Parse(stmt)
		var pe *ParseError
		if !errors.As(err, &pe) || pe.Col != 4 || pe.Msg != "slice assignment (`$xs[a..b] = ...`) is not supported; a slice is a read-only copy" {
			t.Errorf("%s: %v", stmt, err)
		}
	}
	// A slice in an index, or in a chain that is only read, is fine.
	for _, stmt := range []string{`$xs[len($s[0..2])] = 1;`, `$xs[0..2][0];`} {
		if _, err := Parse(stmt); err != nil {
			t.Errorf("%s: %v", stmt, err)
		}
	}
}
