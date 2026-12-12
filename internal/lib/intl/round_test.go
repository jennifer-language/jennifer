// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package intllib

import (
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

func TestRoundHalfEvenDigits(t *testing.T) {
	cases := []struct {
		in     string
		digits int
		neg    bool
		whole  string
		frac   string
	}{
		{"2.5", 0, false, "2", ""},
		{"3.5", 0, false, "4", ""},
		{"2.50001", 0, false, "3", ""},
		{"999.995", 2, false, "1000", "00"},
		{"-0.004", 2, false, "0", "00"},
		{"-0.005", 2, false, "0", "00"},
		{"-0.015", 2, true, "0", "02"},
		{"0012.3", 3, false, "12", "300"},
		{"9", 0, false, "9", ""},
		{"0.9", 0, false, "1", ""},
	}
	for _, c := range cases {
		neg, whole, frac, err := roundHalfEven(c.in, c.digits)
		if err != nil || neg != c.neg || whole != c.whole || frac != c.frac {
			t.Errorf("roundHalfEven(%q, %d) = %v %q %q %v, want %v %q %q", c.in, c.digits, neg, whole, frac, err, c.neg, c.whole, c.frac)
		}
	}
}

// Rounding and grouping a million-digit number is linear: the grouping
// prepended each group and the rounding went through big.Int's quadratic
// decimal conversions.
func TestLongNumberFormatsInLinearTime(t *testing.T) {
	whole := strings.Repeat("9", 1_000_000)
	start := time.Now()
	_, w, _, err := roundHalfEven(whole+".5", 0)
	if err != nil || len(w) != len(whole)+1 || w[0] != '1' {
		t.Fatalf("rounding: %v, %d digits", err, len(w))
	}
	g := group(w, numberStyle{primary: 3, secondary: 3, minGroup: 1, group: ","})
	if len(g) != len(w)+(len(w)-1)/3 {
		t.Fatalf("grouped length %d", len(g))
	}
	if d := time.Since(start); d > testslow.Scale(5*time.Second) {
		t.Fatalf("took %v", d)
	}
}
