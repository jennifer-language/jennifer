// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package mathlib

import (
	"math"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

func callPowInt(b, e int64) (runtime.Value, error) {
	return powIntFn(ctx(), []runtime.Value{iv(b), iv(e)})
}

// wantPowInt calls powInt and fails unless it returns want as an int.
func wantPowInt(t *testing.T, b, e, want int64) {
	t.Helper()
	v, err := callPowInt(b, e)
	if err != nil {
		t.Fatalf("powInt(%d, %d): %v", b, e, err)
	}
	if v.Kind != runtime.KindInt || v.Int() != want {
		t.Fatalf("powInt(%d, %d) = %+v, want int %d", b, e, v, want)
	}
}

// Small powers, negative bases included, match repeated multiplication.
func TestPowIntRepeatedMultiplication(t *testing.T) {
	for b := int64(-12); b <= 12; b++ {
		want := int64(1)
		for e := int64(0); e <= 15; e++ {
			wantPowInt(t, b, e, want)
			want *= b
		}
	}
	wantPowInt(t, -3, 3, -27)
	wantPowInt(t, -3, 4, 81)
	wantPowInt(t, 3, 39, 4052555153018976267)
	wantPowInt(t, -3, 39, -4052555153018976267)
	wantPowInt(t, 10, 18, 1000000000000000000)
}

func TestPowIntZeroAndOneExponent(t *testing.T) {
	for _, b := range []int64{0, 1, -1, 7, -7, math.MaxInt64, math.MinInt64} {
		wantPowInt(t, b, 0, 1)
		wantPowInt(t, b, 1, b)
	}
}

// The int64 edge: 2^62 fits, 2^63 does not, (-2)^63 is exactly MIN_INT.
func TestPowIntEdges(t *testing.T) {
	wantPowInt(t, 2, 62, 1<<62)
	wantPowInt(t, -2, 62, 1<<62)
	wantPowInt(t, -2, 63, math.MinInt64)
	wantPowInt(t, 3037000499, 2, 3037000499*3037000499)
	for _, c := range [][2]int64{{2, 63}, {-2, 64}, {2, 64}, {3, 40}, {-3, 40}, {10, 19}, {3037000500, 2}, {math.MinInt64, 2}, {math.MaxInt64, 2}, {2, math.MaxInt64}} {
		v, err := callPowInt(c[0], c[1])
		if err == nil {
			t.Fatalf("powInt(%d, %d) = %+v, want an overflow error", c[0], c[1], v)
		}
		kind, msg, _, _, _ := runtime.ClassifyError(err)
		want := "integer overflow: math.powInt(" + runtime.IntVal(c[0]).Display() + ", " + runtime.IntVal(c[1]).Display() + ")"
		if kind != "runtime" || msg != want {
			t.Errorf("powInt(%d, %d): kind %q message %q, want %q %q", c[0], c[1], kind, msg, "runtime", want)
		}
	}
}

// Bases 0, 1 and -1 with the largest exponents: squaring, not a loop of exp
// multiplications.
func TestPowIntLargeExponentTrivialBases(t *testing.T) {
	start := time.Now()
	wantPowInt(t, 0, math.MaxInt64, 0)
	wantPowInt(t, 1, math.MaxInt64, 1)
	wantPowInt(t, -1, math.MaxInt64, -1)
	wantPowInt(t, -1, math.MaxInt64-1, 1)
	wantPowInt(t, 0, 0, 1)
	if d := time.Since(start); d > time.Second {
		t.Errorf("trivial bases took %v", d)
	}
}

func TestPowIntRefusals(t *testing.T) {
	for _, e := range []int64{-1, math.MinInt64} {
		_, err := callPowInt(2, e)
		kind, _, _, _, _ := runtime.ClassifyError(err)
		if err == nil || kind != "value" {
			t.Errorf("powInt(2, %d): err %v kind %q, want kind value", e, err, kind)
		}
	}
	if _, err := powIntFn(ctx(), []runtime.Value{fl(2), iv(3)}); err == nil {
		t.Error("powInt(float, int) should error")
	}
	if _, err := powIntFn(ctx(), []runtime.Value{iv(2), fl(3)}); err == nil {
		t.Error("powInt(int, float) should error")
	}
	if _, err := powIntFn(ctx(), []runtime.Value{iv(2)}); err == nil {
		t.Error("powInt arity error expected")
	}
}
