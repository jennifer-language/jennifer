// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package timelib

import (
	"math"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestHandBuiltOffsetRejected: a time.Time or time.Zone literal with an offset
// past the 26 h cap is refused at the call boundary, as time.zone refuses it.
// Unchecked, iso/format would print nonsense offsets and inZone shift the
// calendar by centuries.
func TestHandBuiltOffsetRejected(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	tm := func(off int64) runtime.Value {
		return runtime.NamespacedStructVal(LibraryName, "Time", []runtime.StructField{
			{Name: "nanos", Value: runtime.IntVal(0)},
			{Name: "offset", Value: runtime.IntVal(off)},
		})
	}
	for _, off := range []int64{math.MinInt64, math.MaxInt64, maxOffsetSeconds + 1, -maxOffsetSeconds - 1} {
		if _, err := isoFn(ctx, []runtime.Value{tm(off)}); err == nil || !strings.Contains(err.Error(), "outside") {
			t.Errorf("iso(offset %d): err = %v, want an out-of-range error", off, err)
		}
		if _, err := formatFn(ctx, []runtime.Value{tm(off), runtime.StringVal("%z")}); err == nil || !strings.Contains(err.Error(), "outside") {
			t.Errorf("format(offset %d): err = %v, want an out-of-range error", off, err)
		}
		zone := makeZone(off, "x")
		if _, err := inZoneFn(ctx, []runtime.Value{tm(0), zone}); err == nil || !strings.Contains(err.Error(), "outside") {
			t.Errorf("inZone(zone offset %d): err = %v, want an out-of-range error", off, err)
		}
	}
	if _, err := isoFn(ctx, []runtime.Value{tm(maxOffsetSeconds)}); err != nil {
		t.Errorf("iso(offset %d): %v", maxOffsetSeconds, err)
	}
	if _, err := inZoneFn(ctx, []runtime.Value{tm(0), makeZone(-maxOffsetSeconds, "x")}); err != nil {
		t.Errorf("inZone(offset %d): %v", -maxOffsetSeconds, err)
	}
}
