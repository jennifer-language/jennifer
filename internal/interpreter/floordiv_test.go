// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import "testing"

// `//` with a float operand is the floor of the rounded quotient, folded at
// parse time or not.
func TestFloatFloorDivision(t *testing.T) {
	out, err := runAllLibs(t, `use io;
		def a as float init 1.0; def b as float init 0.1;
		io.printf("%v %v %v %v", 1.0 // 0.1, $a // $b, -7.5 // 2, 6.0 // 0.5);`)
	if err != nil {
		t.Fatal(err)
	}
	if want := "10.0 10.0 -4.0 12.0"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}
