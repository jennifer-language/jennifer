// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package timelib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// fromIso and parse refuse a UTC offset hour past 23 or minute past 59 (kind
// "time"), which time.Parse lets through: +24:00 stored an offset iso and
// format then refused, +00:60 read as +01:00.
func TestParsedOffsetInRange(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	for _, z := range []string{"+24:00", "-24:00", "-23:60", "+00:60", "+99:99"} {
		s := "2026-01-02T03:04:05" + z
		_, err := fromIsoFn(ctx, []runtime.Value{runtime.StringVal(s)})
		if err == nil || dataerr.KindOf(err) != "time" || !strings.Contains(err.Error(), "outside") {
			t.Errorf("fromIso(%q): err = %v (kind %q), want a time error", s, err, dataerr.KindOf(err))
		}
		zz := strings.Replace(z, ":", "", 1)
		_, err = parseFn(ctx, []runtime.Value{runtime.StringVal("2026-01-02 03:04" + zz), runtime.StringVal("%Y-%m-%d %H:%M%z")})
		if err == nil || dataerr.KindOf(err) != "time" {
			t.Errorf("parse(%q): err = %v (kind %q), want a time error", zz, err, dataerr.KindOf(err))
		}
	}
	for z, want := range map[string]int64{"+23:59": maxOffsetSeconds, "-23:59": -maxOffsetSeconds, "+00:59": 3540, "Z": 0, "-00:00": 0} {
		v, err := fromIsoFn(ctx, []runtime.Value{runtime.StringVal("2026-01-02T03:04:05" + z)})
		if err != nil {
			t.Errorf("fromIso(%s): %v", z, err)
			continue
		}
		if _, off, err := extractTime("t", v); err != nil || off != want {
			t.Errorf("fromIso(%s): offset %d (%v), want %d", z, off, err, want)
		}
		if _, err := isoFn(ctx, []runtime.Value{v}); err != nil {
			t.Errorf("iso(fromIso(%s)): %v", z, err)
		}
	}
}
