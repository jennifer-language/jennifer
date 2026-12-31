// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package timelib implements Jennifer's `time` library: the
// core type set, Unix conversions, and arithmetic. Formatting, parsing,
// and the fixed-offset Zone type live in format.go and zone.go.
//
// Two namespaced structs anchor the library:
//
//   - `time.Time { nanos as int, offset as int }` - an instant on the
//     wall-clock timeline. `nanos` is the UTC nanosecond count since the
//     Unix epoch; `offset` is the seconds east of UTC the instant is
//     interpreted in when calendar accessors run. Fields are private API;
//     users interact through the function set.
//   - `time.Duration { nanos as int }` - a signed span of nanoseconds.
//
// The Go package is named timelib to avoid colliding with Go's standard
// `time` package, which this implementation depends on.
package timelib

import (
	"fmt"
	stdtime "time"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// durationFromUnits scales a signed count of a time unit into nanoseconds,
// raising the language's int64-overflow error (rather than wrapping to a
// negative/tiny duration) when the product does not fit.
func durationFromUnits(fnName, what string, n int64, unit stdtime.Duration) (int64, error) {
	ns, ok := limits.DurationFromUnits(n, unit)
	if !ok {
		return 0, fmt.Errorf("%s: %d %s overflows the representable duration range", fnName, n, what)
	}
	return ns, nil
}

// LibraryName is the Jennifer name programs `use` to enable these names,
// and doubles as the namespace prefix.
const LibraryName = "time"

// nowFunc is the wall-clock source. Tests swap it to get deterministic
// output without rewriting the constructor surface.
var nowFunc = stdtime.Now

// sleepFunc is the pause primitive `time.sleep` calls. Defaults to the
// real Go sleep; tests swap it to a no-op (or to a clock-advancing
// stub) so the test suite doesn't actually block. Parallels nowFunc.
var sleepFunc = stdtime.Sleep

// Install registers the `time` library: two structs and the
// function set (constructors, accessors, arithmetic, comparison).
func Install(in runtime.Registry) {
	intT := types.PrimitiveType(types.TypeInt)
	strT := types.PrimitiveType(types.TypeString)
	in.RegisterNamespacedStruct(LibraryName, "Time", []types.Field{
		{Name: "nanos", Type: intT},
		{Name: "offset", Type: intT},
	})
	in.RegisterNamespacedStruct(LibraryName, "Duration", []types.Field{
		{Name: "nanos", Type: intT},
	})
	in.RegisterNamespacedStruct(LibraryName, "Zone", []types.Field{
		{Name: "offset", Type: intT},
		{Name: "name", Type: strT},
	})

	in.RegisterNamespacedOwned(LibraryName, "now", nowFn)
	in.RegisterNamespacedOwned(LibraryName, "utc", utcFn)
	in.RegisterNamespacedOwned(LibraryName, "fromUnix", fromUnixFn)
	in.RegisterNamespacedOwned(LibraryName, "fromUnixMilliseconds", fromUnixMillisecondsFn("time.fromUnixMilliseconds"))
	// Deprecated (M29.52): fromUnixMilliseconds; removed in 0.29.0.
	in.RegisterNamespacedOwned(LibraryName, "fromUnixNanos", fromUnixNanosFn)

	in.RegisterNamespaced(LibraryName, "unix", unixFn)
	in.RegisterNamespaced(LibraryName, "unixMilliseconds", unixMillisecondsFn("time.unixMilliseconds"))
	// Deprecated (M29.52): unixMilliseconds; removed in 0.29.0.
	in.RegisterNamespaced(LibraryName, "unixNanos", unixNanosFn)

	in.RegisterNamespaced(LibraryName, "year", yearFn)
	in.RegisterNamespaced(LibraryName, "month", monthFn)
	in.RegisterNamespaced(LibraryName, "day", dayFn)
	in.RegisterNamespaced(LibraryName, "hour", hourFn)
	in.RegisterNamespaced(LibraryName, "minute", minuteFn)
	in.RegisterNamespaced(LibraryName, "second", secondFn)
	in.RegisterNamespaced(LibraryName, "nanosecond", nanosecondFn)
	in.RegisterNamespaced(LibraryName, "weekday", weekdayFn)
	in.RegisterNamespaced(LibraryName, "isoWeek", isoWeekFn)
	in.RegisterNamespaced(LibraryName, "isoWeekYear", isoWeekYearFn)

	in.RegisterNamespaced(LibraryName, "yearDay", yearDayFn)
	in.RegisterNamespaced(LibraryName, "daysInMonth", daysInMonthFn)
	in.RegisterNamespaced(LibraryName, "isLeapYear", isLeapYearFn)

	in.RegisterNamespacedOwned(LibraryName, "date", dateFn)
	in.RegisterNamespacedOwned(LibraryName, "dateTime", dateTimeFn)
	in.RegisterNamespacedOwned(LibraryName, "fromIsoWeek", fromIsoWeekFn)
	in.RegisterNamespacedOwned(LibraryName, "addDays", addDaysFn)
	in.RegisterNamespacedOwned(LibraryName, "addMonths", addMonthsFn)
	in.RegisterNamespacedOwned(LibraryName, "addYears", addYearsFn)
	in.RegisterNamespacedOwned(LibraryName, "startOf", startOfFn)

	in.RegisterNamespacedOwned(LibraryName, "fromSeconds", fromSecondsFn)
	in.RegisterNamespacedOwned(LibraryName, "fromMilliseconds", fromMillisecondsFn)
	in.RegisterNamespacedOwned(LibraryName, "fromMinutes", fromMinutesFn)
	in.RegisterNamespacedOwned(LibraryName, "fromHours", fromHoursFn)

	in.RegisterNamespaced(LibraryName, "seconds", secondsFn)
	in.RegisterNamespaced(LibraryName, "milliseconds", millisecondsFn)
	in.RegisterNamespaced(LibraryName, "minutes", minutesFn)
	in.RegisterNamespaced(LibraryName, "hours", hoursFn)

	in.RegisterNamespacedOwned(LibraryName, "add", addFn)
	in.RegisterNamespacedOwned(LibraryName, "sub", subFn)
	in.RegisterNamespaced(LibraryName, "before", beforeFn)
	in.RegisterNamespaced(LibraryName, "after", afterFn)
	in.RegisterNamespaced(LibraryName, "equal", equalFn)
	in.RegisterNamespaced(LibraryName, "sleep", sleepFn)

	// Zones, format/parse, ISO round-trip.
	in.RegisterNamespacedOwned(LibraryName, "zone", zoneFn)
	in.RegisterNamespacedOwned(LibraryName, "inZone", inZoneFn)
	in.RegisterNamespacedOwned(LibraryName, "parseIn", parseInFn)
	in.RegisterNamespaced(LibraryName, "hasZone", hasZoneFn)
	in.RegisterNamespacedOwned(LibraryName, "local", localFn)
	in.RegisterNamespacedConst(LibraryName, "UTC", utcConst)

	// `time.PROGRAM_START` captures the moment the time library was
	// installed. In the CLI / REPL that's the start of the user's
	// program run, before the source file is even read (see main.go
	// and repl.go, which call every library's Install up front).
	// Captured through `nowFunc` so tests that freeze the clock pick
	// up the frozen instant.
	in.RegisterNamespacedConst(LibraryName, "PROGRAM_START", makeTimeUnchecked(nowFunc()))

	in.RegisterNamespaced(LibraryName, "format", formatFn)
	in.RegisterNamespacedOwned(LibraryName, "parse", parseFn)
	in.RegisterNamespaced(LibraryName, "iso", isoFn)
	in.RegisterNamespacedOwned(LibraryName, "fromIso", fromIsoFn)
}

// The instant range a Time can represent: UnixNano is stored in an int64, so
// an instant before ~1678 or after ~2262 has no representation and UnixNano
// would silently wrap to a wrong date. Boundaries are the times at the int64
// nanosecond extremes.
var (
	minRepresentable = stdtime.Unix(0, -1<<63)
	maxRepresentable = stdtime.Unix(0, 1<<63-1)
)

// makeTime constructs a `time.Time{...}` Value from a Go time.Time, rejecting
// an instant outside the representable int64-nanosecond range. Use it wherever
// the instant derives from user input (parse, fromUnix, arithmetic).
func makeTime(t stdtime.Time) (runtime.Value, error) {
	if t.Before(minRepresentable) || t.After(maxRepresentable) {
		return runtime.Null(), fmt.Errorf("time %s is outside the representable range (roughly year 1678 to 2262)", t.UTC().Format("2006-01-02T15:04:05Z"))
	}
	return makeTimeUnchecked(t), nil
}

// makeTimeUnchecked skips the range check for instants known to be in range
// (the wall clock, and a nanosecond count that is itself the stored value).
// The offset is stored in whole minutes, as every reader requires.
func makeTimeUnchecked(t stdtime.Time) runtime.Value {
	_, offset := t.Zone()
	return runtime.NamespacedStructVal(LibraryName, "Time", []runtime.StructField{
		{Name: "nanos", Value: runtime.IntVal(t.UnixNano())},
		{Name: "offset", Value: runtime.IntVal(int64(wholeMinutes(offset)))},
	})
}

// makeDuration constructs a `time.Duration{nanos}` Value.
func makeDuration(nanos int64) runtime.Value {
	return runtime.NamespacedStructVal(LibraryName, "Duration", []runtime.StructField{
		{Name: "nanos", Value: runtime.IntVal(nanos)},
	})
}

// extractTime pulls (nanos, offset) out of a `time.Time` Value, with
// boundary type checking. Mismatched argument kind / wrong struct
// shape are plain Go errors; the interpreter positions them at the
// call site.
func extractTime(fnName string, v runtime.Value) (int64, int64, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Time" {
		return 0, 0, fmt.Errorf("%s: argument must be a time.Time, got %s", fnName, v.Kind)
	}
	var nanos, offset int64
	var sawNanos, sawOffset bool
	for _, f := range v.Fields() {
		switch f.Name {
		case "nanos":
			if f.Value.Kind != runtime.KindInt {
				return 0, 0, fmt.Errorf("%s: time.Time.nanos is not int (got %s)", fnName, f.Value.Kind)
			}
			nanos = f.Value.Int()
			sawNanos = true
		case "offset":
			if f.Value.Kind != runtime.KindInt {
				return 0, 0, fmt.Errorf("%s: time.Time.offset is not int (got %s)", fnName, f.Value.Kind)
			}
			offset = f.Value.Int()
			sawOffset = true
		}
	}
	if !sawNanos || !sawOffset {
		return 0, 0, fmt.Errorf("%s: time.Time missing nanos/offset field", fnName)
	}
	// A program can build a time.Time literal; re-check the offset the
	// constructors enforce so formatting and calendar math stay in range.
	if err := checkOffset(fnName, offset); err != nil {
		return 0, 0, err
	}
	return nanos, offset, nil
}

// extractDuration pulls nanos out of a `time.Duration` Value.
func extractDuration(fnName string, v runtime.Value) (int64, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Duration" {
		hint := ""
		if v.Kind == runtime.KindInt {
			// The common trap: `seconds` / `milliseconds` are accessors
			// (Duration -> int), not constructors. Point at the real ones so a
			// caller (e.g. a lock retry loop) does not just retry the same
			// mistake and crash under the very concurrency it is trying to fix.
			hint = " (build one with time.fromSeconds(n) / time.fromMilliseconds(n) / time.fromMinutes(n) / time.fromHours(n))"
		}
		return 0, fmt.Errorf("%s: argument must be a time.Duration, got %s%s", fnName, v.Kind, hint)
	}
	for _, f := range v.Fields() {
		if f.Name == "nanos" {
			if f.Value.Kind != runtime.KindInt {
				return 0, fmt.Errorf("%s: time.Duration.nanos is not int (got %s)", fnName, f.Value.Kind)
			}
			return f.Value.Int(), nil
		}
	}
	return 0, fmt.Errorf("%s: time.Duration has no nanos field", fnName)
}

// goTimeFrom reconstructs a Go time.Time from the stored (nanos, offset)
// pair so calendar accessors can lean on Go's calendar math.
func goTimeFrom(nanos, offset int64) stdtime.Time {
	loc := stdtime.FixedZone("", int(offset))
	return stdtime.Unix(0, nanos).In(loc)
}

// ----- constructors ---------------------------------------------------

func nowFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 0 {
		return runtime.Null(), fmt.Errorf("time.now expects 0 arguments, got %d", len(args))
	}
	return makeTimeUnchecked(nowFunc()), nil
}

func utcFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 0 {
		return runtime.Null(), fmt.Errorf("time.utc expects 0 arguments, got %d", len(args))
	}
	return makeTimeUnchecked(nowFunc().UTC()), nil
}

func intArg(fnName, paramName string, args []runtime.Value) (int64, error) {
	if len(args) != 1 {
		return 0, fmt.Errorf("%s expects 1 argument (%s), got %d", fnName, paramName, len(args))
	}
	if args[0].Kind != runtime.KindInt {
		return 0, fmt.Errorf("%s: %s must be int, got %s", fnName, paramName, args[0].Kind)
	}
	return args[0].Int(), nil
}

func fromUnixFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	seconds, err := intArg("time.fromUnix", "seconds", args)
	if err != nil {
		return runtime.Null(), err
	}
	return makeTime(stdtime.Unix(seconds, 0).UTC())
}

// fromUnixMillisecondsFn builds time.fromUnixMilliseconds under the name its
// messages report.
func fromUnixMillisecondsFn(name string) runtime.Builtin {
	return func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		ms, err := intArg(name, "milliseconds", args)
		if err != nil {
			return runtime.Null(), err
		}
		return makeTime(stdtime.UnixMilli(ms).UTC())
	}
}

func fromUnixNanosFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	ns, err := intArg("time.fromUnixNanos", "nanoseconds", args)
	if err != nil {
		return runtime.Null(), err
	}
	// A nanosecond count is exactly the stored value, always in range.
	return makeTimeUnchecked(stdtime.Unix(0, ns).UTC()), nil
}

// ----- unix accessors -------------------------------------------------

func unixFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("time.unix expects 1 argument, got %d", len(args))
	}
	nanos, _, err := extractTime("time.unix", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	// Unix seconds floor toward negative infinity; Go integer division
	// truncates toward zero, so a pre-epoch instant would be off by one.
	// stdtime.Unix(0, nanos).Unix() floors correctly.
	return runtime.IntVal(stdtime.Unix(0, nanos).Unix()), nil
}

// unixMillisecondsFn builds time.unixMilliseconds under the name its messages
// report.
func unixMillisecondsFn(name string) runtime.Builtin {
	return func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("%s expects 1 argument, got %d", name, len(args))
		}
		nanos, _, err := extractTime(name, args[0])
		if err != nil {
			return runtime.Null(), err
		}
		// Floor toward negative infinity (see time.unix) for pre-epoch instants.
		return runtime.IntVal(stdtime.Unix(0, nanos).UnixMilli()), nil
	}
}

func unixNanosFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("time.unixNanos expects 1 argument, got %d", len(args))
	}
	nanos, _, err := extractTime("time.unixNanos", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.IntVal(nanos), nil
}

// ----- calendar accessors --------------------------------------------

func calendarPart(fnName string, args []runtime.Value, pick func(stdtime.Time) int64) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument, got %d", fnName, len(args))
	}
	nanos, offset, err := extractTime(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.IntVal(pick(goTimeFrom(nanos, offset))), nil
}

func yearFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.year", args, func(t stdtime.Time) int64 { return int64(t.Year()) })
}

func monthFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.month", args, func(t stdtime.Time) int64 { return int64(t.Month()) })
}

func dayFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.day", args, func(t stdtime.Time) int64 { return int64(t.Day()) })
}

func hourFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.hour", args, func(t stdtime.Time) int64 { return int64(t.Hour()) })
}

func minuteFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.minute", args, func(t stdtime.Time) int64 { return int64(t.Minute()) })
}

func secondFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.second", args, func(t stdtime.Time) int64 { return int64(t.Second()) })
}

func nanosecondFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.nanosecond", args, func(t stdtime.Time) int64 { return int64(t.Nanosecond()) })
}

// weekdayFn returns the ISO 8601 weekday: Monday=1 ... Sunday=7. Go's
// own Weekday() is Sunday=0 ... Saturday=6; we remap so the API stays
// consistent with Jennifer's 1-based calendar accessors (month 1-12,
// day 1-31).
func weekdayFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.weekday", args, func(t stdtime.Time) int64 {
		// Go: Sunday=0, Monday=1, ..., Saturday=6.
		// ISO: Monday=1, Tuesday=2, ..., Sunday=7.
		wd := int64(t.Weekday())
		if wd == 0 {
			return 7
		}
		return wd
	})
}

// isoWeekFn returns the ISO 8601 week number, 1 to 53: weeks start on Monday,
// and week 1 is the one with the year's first Thursday.
func isoWeekFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.isoWeek", args, func(t stdtime.Time) int64 {
		_, week := t.ISOWeek()
		return int64(week)
	})
}

// isoWeekYearFn returns the year the ISO week belongs to, which around New Year
// is not always the calendar year.
func isoWeekYearFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.isoWeekYear", args, func(t stdtime.Time) int64 {
		year, _ := t.ISOWeek()
		return int64(year)
	})
}

// ----- duration constructors -----------------------------------------

func fromSecondsFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	n, err := intArg("time.fromSeconds", "seconds", args)
	if err != nil {
		return runtime.Null(), err
	}
	ns, err := durationFromUnits("time.fromSeconds", "seconds", n, stdtime.Second)
	if err != nil {
		return runtime.Null(), err
	}
	return makeDuration(ns), nil
}

func fromMillisecondsFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	n, err := intArg("time.fromMilliseconds", "milliseconds", args)
	if err != nil {
		return runtime.Null(), err
	}
	ns, err := durationFromUnits("time.fromMilliseconds", "milliseconds", n, stdtime.Millisecond)
	if err != nil {
		return runtime.Null(), err
	}
	return makeDuration(ns), nil
}

func fromMinutesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	n, err := intArg("time.fromMinutes", "minutes", args)
	if err != nil {
		return runtime.Null(), err
	}
	ns, err := durationFromUnits("time.fromMinutes", "minutes", n, stdtime.Minute)
	if err != nil {
		return runtime.Null(), err
	}
	return makeDuration(ns), nil
}

func fromHoursFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	n, err := intArg("time.fromHours", "hours", args)
	if err != nil {
		return runtime.Null(), err
	}
	ns, err := durationFromUnits("time.fromHours", "hours", n, stdtime.Hour)
	if err != nil {
		return runtime.Null(), err
	}
	return makeDuration(ns), nil
}

// ----- duration accessors --------------------------------------------

func durationAs(fnName string, args []runtime.Value, unit int64) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument, got %d", fnName, len(args))
	}
	nanos, err := extractDuration(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.IntVal(nanos / unit), nil
}

func secondsFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return durationAs("time.seconds", args, int64(stdtime.Second))
}

func millisecondsFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return durationAs("time.milliseconds", args, int64(stdtime.Millisecond))
}

func minutesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return durationAs("time.minutes", args, int64(stdtime.Minute))
}

func hoursFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return durationAs("time.hours", args, int64(stdtime.Hour))
}

// ----- arithmetic ----------------------------------------------------

func addFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("time.add expects 2 arguments (time, duration), got %d", len(args))
	}
	nanos, offset, err := extractTime("time.add", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	dn, err := extractDuration("time.add", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	// Detect int64 wrap in the nanosecond sum before it lands an instant in a
	// wrong era (a wrapped value could otherwise pass the range check).
	sum := nanos + dn
	if (nanos > 0 && dn > 0 && sum < 0) || (nanos < 0 && dn < 0 && sum >= 0) {
		return runtime.Null(), fmt.Errorf("time.add: result overflows the representable range")
	}
	loc := stdtime.FixedZone("", int(offset))
	result := stdtime.Unix(0, sum).In(loc)
	return makeTime(result)
}

func subFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("time.sub expects 2 arguments (time, time), got %d", len(args))
	}
	an, _, err := extractTime("time.sub", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	bn, _, err := extractTime("time.sub", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	// Detect int64 wrap in the nanosecond difference (two in-range instants far
	// apart in sign can still overflow), mirroring time.add.
	diff := an - bn
	if (an >= 0 && bn < 0 && diff < 0) || (an < 0 && bn >= 0 && diff >= 0) {
		return runtime.Null(), fmt.Errorf("time.sub: result overflows the representable duration range")
	}
	return makeDuration(diff), nil
}

func cmpFn(fnName string, args []runtime.Value, pick func(a, b int64) bool) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (time, time), got %d", fnName, len(args))
	}
	an, _, err := extractTime(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	bn, _, err := extractTime(fnName, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BoolVal(pick(an, bn)), nil
}

func beforeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return cmpFn("time.before", args, func(a, b int64) bool { return a < b })
}

func afterFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return cmpFn("time.after", args, func(a, b int64) bool { return a > b })
}

func equalFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return cmpFn("time.equal", args, func(a, b int64) bool { return a == b })
}

// sleepFn implements `time.sleep($d)`. Blocks the current goroutine
// for the requested duration; a zero `Duration` returns at once and a
// negative one throws (M29.45: a negative wait is an error everywhere;
// a Duration cannot be oversized). Returns null - callers who want the
// wake-up instant call `time.now()` afterward. Inside a spawn body,
// task.cancel ends the sleep with "task cancelled".
func sleepFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("time.sleep expects 1 argument (duration), got %d", len(args))
	}
	nanos, err := extractDuration("time.sleep", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if nanos < 0 {
		return runtime.Null(), fmt.Errorf("time.sleep: duration must be >= 0, got %d ns", nanos)
	}
	if ctx.Cancel == nil || nanos == 0 {
		sleepFunc(stdtime.Duration(nanos))
		return runtime.Null(), nil
	}
	timer := stdtime.NewTimer(stdtime.Duration(nanos))
	defer timer.Stop()
	select {
	case <-timer.C:
		return runtime.Null(), nil
	case <-ctx.Cancel.CancelSignal():
		return runtime.Null(), runtime.ErrTaskCancelled()
	}
}
