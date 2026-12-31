// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package timelib

import (
	"math"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func TestCalendar(t *testing.T) {
	const vie = `"Europe/Vienna"`
	for _, tc := range []struct{ expr, want string }{
		{`time.date(2026, 2, 28)`, "2026-02-28T00:00:00Z"},
		{`time.date(2024, 2, 29, time.zone(-3600, "x"))`, "2024-02-29T00:00:00-01:00"},
		{`time.dateTime(2026, 7, 1, 23, 59, 59, ` + vie + `)`, "2026-07-01T23:59:59+02:00"},
		// a gap reads with the offset before it, an overlap as the earlier instant
		{`time.dateTime(2026, 3, 29, 2, 30, 0, ` + vie + `)`, "2026-03-29T03:30:00+02:00"},
		{`time.dateTime(2026, 10, 25, 2, 30, 0, ` + vie + `)`, "2026-10-25T02:30:00+02:00"},
		// the zone abolished midnight that day
		{`time.date(2018, 11, 4, "America/Sao_Paulo")`, "2018-11-04T01:00:00-02:00"},

		// one calendar day keeps the wall clock, with 23 or 25 hours between
		{`time.addDays(time.dateTime(2026, 3, 28, 9, 0, 0, ` + vie + `), 1, ` + vie + `)`, "2026-03-29T09:00:00+02:00"},
		{`time.addDays(time.dateTime(2026, 10, 26, 9, 0, 0, ` + vie + `), -2, ` + vie + `)`, "2026-10-24T09:00:00+02:00"},
		// without a zone the offset stays
		{`time.addDays(time.dateTime(2026, 3, 28, 9, 0, 0, ` + vie + `), 1)`, "2026-03-29T09:00:00+01:00"},
		// the zone also says which wall clock: 23:30Z is the next day in Vienna
		{`time.addMonths(time.dateTime(2026, 1, 30, 23, 30, 0), 1, ` + vie + `)`, "2026-02-28T00:30:00+01:00"},
		// a step of 0 is the same instant, the second one of an overlap too
		{`time.addDays(time.fromIso("2026-10-25T01:30:00Z"), 0, ` + vie + `)`, "2026-10-25T02:30:00+01:00"},

		{`time.addMonths(time.date(2026, 1, 31), 1)`, "2026-02-28T00:00:00Z"},
		{`time.addMonths(time.date(2024, 1, 31), 1)`, "2024-02-29T00:00:00Z"},
		{`time.addMonths(time.date(2026, 1, 31), -2)`, "2025-11-30T00:00:00Z"},
		{`time.addMonths(time.date(2026, 12, 15), 13)`, "2028-01-15T00:00:00Z"},
		{`time.addMonths(time.fromIso("2026-01-31T12:00:00.123456789Z"), 2)`, "2026-03-31T12:00:00.123456789Z"},
		{`time.addYears(time.date(2024, 2, 29), 1)`, "2025-02-28T00:00:00Z"},
		{`time.addYears(time.date(2024, 2, 29), -4)`, "2020-02-29T00:00:00Z"},

		{`time.startOf(time.dateTime(2026, 5, 13, 9, 30, 1), "day")`, "2026-05-13T00:00:00Z"},
		{`time.startOf(time.dateTime(2027, 1, 3, 9, 30, 1), "week")`, "2026-12-28T00:00:00Z"},
		{`time.startOf(time.date(2026, 5, 11), "week")`, "2026-05-11T00:00:00Z"},
		{`time.startOf(time.dateTime(2026, 5, 13, 9, 30, 1), "month")`, "2026-05-01T00:00:00Z"},
		{`time.startOf(time.dateTime(2026, 5, 13, 9, 30, 1, ` + vie + `), "year", ` + vie + `)`, "2026-01-01T00:00:00+01:00"},
		{`time.startOf(time.dateTime(2026, 12, 31, 23, 30, 0), "year", ` + vie + `)`, "2027-01-01T00:00:00+01:00"},

		{`time.fromIsoWeek(2026, 53, 5)`, "2027-01-01T00:00:00Z"},
		{`time.fromIsoWeek(2025, 1, 1)`, "2024-12-30T00:00:00Z"},
		{`time.fromIsoWeek(2026, 1, 7, ` + vie + `)`, "2026-01-04T00:00:00+01:00"},
		// Vienna's old offset has seconds; the wall clock is kept
		{`time.addDays(time.date(1890, 5, 1, ` + vie + `), 1, ` + vie + `)`, "1890-05-02T00:00:00+01:05"},
	} {
		got := runProg(t, `use io; use time; io.printf("%s", time.iso(`+tc.expr+`));`)
		if got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.expr, got, tc.want)
		}
	}
}

func TestCalendarParts(t *testing.T) {
	got := runProg(t, `
		use io;
		use time;
		io.printf("%d %d %d; ", time.yearDay(time.date(2026, 1, 1)),
			time.yearDay(time.date(2024, 12, 31)), time.yearDay(time.date(2026, 12, 31)));
		for (def m in 1..13) { io.printf("%d ", time.daysInMonth(2026, $m)); }
		io.printf("%d; ", time.daysInMonth(2024, 2));
		for (def y in [2024, 2026, 1900, 2000, 0, -4]) { io.printf("%t ", time.isLeapYear($y)); }`)
	want := "1 366 365; 31 28 31 30 31 30 31 31 30 31 30 31 29; true false false true true true "
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Every date of a leap and a common year survives its ISO week.
func TestIsoWeekRoundTrip(t *testing.T) {
	got := runProg(t, `
		use io;
		use time;
		def day as time.Time init time.date(2020, 1, 1);
		def bad as int init 0;
		for (def i in 0..2600) {
			def back as time.Time init time.fromIsoWeek(time.isoWeekYear($day), time.isoWeek($day), time.weekday($day));
			if (not time.equal($back, $day)) { $bad = $bad + 1; }
			$day = time.addDays($day, 1);
		}
		io.printf("%d %s", $bad, time.iso($day));`)
	if got != "0 2027-02-13T00:00:00Z" {
		t.Errorf("got %q", got)
	}
}

// Impossible dates are kind "time"; misuse and a result past the range are
// "runtime" (""), as in time.add.
func TestCalendarErrorKinds(t *testing.T) {
	ints := func(xs ...int64) []runtime.Value {
		var out []runtime.Value
		for _, x := range xs {
			out = append(out, runtime.IntVal(x))
		}
		return out
	}
	at := func(nanos int64) runtime.Value {
		return runtime.NamespacedStructVal(LibraryName, "Time", []runtime.StructField{
			{Name: "nanos", Value: runtime.IntVal(nanos)}, {Name: "offset", Value: runtime.IntVal(0)}})
	}
	step := func(nanos, n int64) []runtime.Value { return []runtime.Value{at(nanos), runtime.IntVal(n)} }
	str := runtime.StringVal
	for _, c := range []struct {
		name string
		fn   runtime.Builtin
		args []runtime.Value
		kind string
	}{
		{"29 February", dateFn, ints(2026, 2, 29), "time"},
		{"day 0", dateFn, ints(2026, 1, 0), "time"},
		{"month 13", dateFn, ints(2026, 13, 1), "time"},
		{"year too late", dateFn, ints(2263, 1, 1), "time"},
		{"in the last year, past the range", dateFn, ints(2262, 5, 1), "time"},
		{"huge year", dateFn, ints(math.MaxInt64, 1, 1), "time"},
		{"hour 24", dateTimeFn, ints(2026, 1, 1, 24, 0, 0), "time"},
		{"second 60", dateTimeFn, ints(2026, 1, 1, 23, 59, 60), "time"},
		{"unknown zone", dateFn, append(ints(2026, 1, 1), str("Mars/Base")), "time"},
		{"week 53 of a short year", fromIsoWeekFn, ints(2025, 53, 1), "time"},
		{"week 0", fromIsoWeekFn, ints(2025, 0, 1), "time"},
		{"weekday 8", fromIsoWeekFn, ints(2025, 1, 8), "time"},
		{"daysInMonth 0", daysInMonthFn, ints(2025, 0), "time"},
		{"date of 2 arguments", dateFn, ints(2026, 1), ""},
		{"zone of the wrong type", dateFn, ints(2026, 1, 1, 3600), ""},
		{"daysInMonth of 3 arguments", daysInMonthFn, ints(2025, 1, 1), ""},
		{"unknown unit", startOfFn, []runtime.Value{at(0), str("hour")}, ""},
		{"days past the end", addDaysFn, step(math.MaxInt64, 1), ""},
		{"days past the start", addDaysFn, step(math.MinInt64, -1), ""},
		{"start of the first year", startOfFn, []runtime.Value{at(math.MinInt64), str("year")}, ""},
		{"huge days", addDaysFn, step(0, math.MaxInt64), ""},
		{"huge months", addMonthsFn, step(0, math.MinInt64), ""},
		{"huge years", addYearsFn, step(0, math.MaxInt64/12+1), ""},
	} {
		_, err := c.fn(runtime.BuiltinCtx{}, c.args)
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if got := dataerr.KindOf(err); got != c.kind {
			t.Errorf("%s: %v: kind %q, want %q", c.name, err, got, c.kind)
		}
	}
	for _, nanos := range []int64{math.MinInt64, math.MaxInt64} {
		if _, err := addDaysFn(runtime.BuiltinCtx{}, step(nanos, 0)); err != nil {
			t.Errorf("a step of 0 at %d: %v", nanos, err)
		}
	}
}
