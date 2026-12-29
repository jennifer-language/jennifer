// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package decimallib

import (
	"math/big"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestDivExactLargeOperands: whether a quotient of two large values is finite
// is decided without a quadratic GCD.
func TestDivExactLargeOperands(t *testing.T) {
	n := int64(maxDigits)
	big3 := dec{coef: new(big.Int).Exp(big.NewInt(3), big.NewInt(2*n), nil)}
	seven := dec{coef: new(big.Int).Exp(big.NewInt(7), big.NewInt(n), nil)}
	within(t, 3*time.Second, "div(3^2n, 7^n)", func() {
		if _, err := divExact(big3, seven); err != errInexact {
			t.Errorf("got %v, want errInexact", err)
		}
	})
}

// TestDivExactScale: the quotient takes no more places than it needs, also
// when the operands share factors 2 and 5.
func TestDivExactScale(t *testing.T) {
	for _, c := range [][3]string{
		{"10", "4", "2.5"}, {"-10", "4", "-2.5"}, {"10", "-4", "-2.5"}, {"6", "3", "2"}, {"21", "24", "0.875"},
		{"50", "125", "0.4"}, {"1000", "8", "125"}, {"0", "8", "0"}, {"0.00", "3", "0.00"}, {"1.00", "4", "0.25"},
		{"1", "0.5", "2"}, {"7.5", "0.0003", "25000"}, {"100", "100", "1"}, {"3125", "6250", "0.5"},
	} {
		a, _ := parse(c[0])
		b, _ := parse(c[1])
		q, err := divExact(a, b)
		if err != nil || q.String() != c[2] {
			t.Errorf("%s / %s = %v (%v), want %s", c[0], c[1], q, err, c[2])
		}
	}
}

// TestCompareWithoutAligning: values of far apart magnitudes compare without
// building the product that aligns their scales; close ones stay exact.
func TestCompareWithoutAligning(t *testing.T) {
	tiny := dec{coef: big.NewInt(1), scale: maxDigits}
	large := dec{coef: new(big.Int).Exp(big.NewInt(3), big.NewInt(2*maxDigits), nil)}
	within(t, time.Second, "5000 compares", func() {
		for range 5000 {
			if cmp(tiny, large) != -1 || cmp(large, tiny) != 1 {
				t.Fatal("wrong order")
			}
		}
	})
	vals := []string{"-1000", "-999.99", "-1.01", "-1.0", "-0.5", "0", "0.00", "0.0001", "0.099", "0.1", "0.999", "1", "1.00", "1.0001", "9", "9.99", "10", "10.00", "99.5", "100", "1024", "1024.0"}
	for _, x := range vals {
		for _, y := range vals {
			a, _ := parse(x)
			b, _ := parse(y)
			p, q, _ := align(a, b)
			if got := cmp(a, b); got != p.Cmp(q) {
				t.Errorf("cmp(%s, %s) = %d, want %d", x, y, got, p.Cmp(q))
			}
			if a.residue() == b.residue() != (p.Cmp(q) == 0) {
				t.Errorf("residue(%s) and residue(%s) do not follow equality", x, y)
			}
		}
	}
}

// TestScaleOverCap: a scale past the digit cap is a cap, a negative one a
// wrong argument.
func TestScaleOverCap(t *testing.T) {
	fails(t, "limit", "digits", roundFn, str("1.5"), num(maxDigits+1))
	fails(t, "limit", "digits", divRoundFn, str("1"), str("3"), num(maxDigits+1))
	fails(t, "runtime", "scale must be in", roundFn, runtime.StringVal("1.5"), num(-1))
}
