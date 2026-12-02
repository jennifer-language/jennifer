// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package timelib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned. A zero duration and a zone the time already has
// are the no-op cases where returning the argument would be tempting; the
// time.UTC constant is passed along wherever a zone result could be it.
func TestOwnedResults(t *testing.T) {
	iv := interpreter.IntVal
	sv := interpreter.StringVal
	t0 := makeTimeUnchecked(nowFunc())
	zero := makeDuration(0)
	cases := []struct {
		name string
		fn   interpreter.Builtin
		args []interpreter.Value
	}{
		{"now", nowFn, nil},
		{"utc", utcFn, nil},
		{"fromUnix", fromUnixFn, []interpreter.Value{iv(1_700_000_000)}},
		{"fromUnixMilliseconds", fromUnixMillisecondsFn("time.fromUnixMilliseconds"), []interpreter.Value{iv(1_700_000_000_000)}},
		{"fromUnixNanos", fromUnixNanosFn, []interpreter.Value{iv(1_700_000_000_000_000_000)}},
		{"fromSeconds", fromSecondsFn, []interpreter.Value{iv(0)}},
		{"fromMilliseconds", fromMillisecondsFn, []interpreter.Value{iv(5)}},
		{"fromMinutes", fromMinutesFn, []interpreter.Value{iv(5)}},
		{"fromHours", fromHoursFn, []interpreter.Value{iv(5)}},
		{"add zero", addFn, []interpreter.Value{t0, zero}},
		{"add", addFn, []interpreter.Value{t0, makeDuration(1)}},
		{"sub", subFn, []interpreter.Value{t0, t0}},
		{"zone", zoneFn, []interpreter.Value{iv(0), sv("UTC"), utcConst}},
		{"inZone same zone", inZoneFn, []interpreter.Value{ownedtest.Call(t, utcFn), utcConst}},
		{"local", localFn, []interpreter.Value{utcConst}},
		{"parse", parseFn, []interpreter.Value{sv("2026-12-02"), sv("%Y-%m-%d")}},
		{"fromIso", fromIsoFn, []interpreter.Value{sv("2026-12-02T10:00:00Z")}},
	}
	for _, c := range cases {
		args := c.args
		if c.name == "zone" || c.name == "local" {
			// The trailing time.UTC is not an argument, only checked against.
			args = args[:len(args)-1]
		}
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, args...), c.args...)
	}
}
