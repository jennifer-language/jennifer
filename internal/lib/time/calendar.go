// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Calendar arithmetic (M33.33): a time from numbers, steps by days, months and
// years, and the start of a calendar unit. All of it works on the wall clock:
// the fields are read in a zone, changed, and resolved in it again by
// resolveWall's rule for daylight-saving gaps and overlaps.

package timelib

import (
	"fmt"
	stdtime "time"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// The years a Time can lie in. A year outside is refused before the calendar
// math, which works in int (32 bits on some targets).
const (
	minYear = 1677
	maxYear = 2262
)

// maxStepDays is more days than the representable range has, so a larger step
// always leaves it; months and years are bounded the same way.
const (
	maxStepYears  = maxYear - minYear + 1
	maxStepMonths = maxStepYears * 12
	maxStepDays   = maxStepYears * 366
)

func isLeap(year int64) bool {
	return year%4 == 0 && (year%100 != 0 || year%400 == 0)
}

// monthDays is the number of days in month (1 to 12) of year.
func monthDays(year, month int64) int64 {
	switch month {
	case 2:
		if isLeap(year) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

// zoneAt returns the zone argument at idx, a time.Zone or an IANA name, or def
// when the call leaves it out.
func zoneAt(fnName string, args []runtime.Value, idx int, def *stdtime.Location) (*stdtime.Location, error) {
	if len(args) <= idx {
		return def, nil
	}
	if args[idx].Kind == runtime.KindString {
		return loadZone(fnName, args[idx].Str())
	}
	offset, _, err := extractZone(fnName, args[idx])
	if err != nil {
		return nil, err
	}
	return stdtime.FixedZone("", int(offset)), nil
}

// intArgs reads the leading len(names) arguments as ints; a call may have one
// more, the zone.
func intArgs(fnName string, args []runtime.Value, names ...string) ([]int64, error) {
	if len(args) != len(names) && len(args) != len(names)+1 {
		return nil, fmt.Errorf("%s expects %d or %d arguments, got %d", fnName, len(names), len(names)+1, len(args))
	}
	out := make([]int64, len(names))
	for i, name := range names {
		if args[i].Kind != runtime.KindInt {
			return nil, fmt.Errorf("%s: %s must be int, got %s", fnName, name, args[i].Kind)
		}
		out[i] = args[i].Int()
	}
	return out, nil
}

func checkField(fnName, what string, v, lo, hi int64) error {
	if v < lo || v > hi {
		return dataerr.New("time", "%s: %s %d is outside %d to %d", fnName, what, v, lo, hi)
	}
	return nil
}

func checkYear(fnName string, year int64) error {
	return checkField(fnName, "year", year, minYear, maxYear)
}

// buildTime implements date and dateTime: f is year, month, day, hour, minute,
// second.
func buildTime(fnName string, f []int64, loc *stdtime.Location) (runtime.Value, error) {
	if err := checkYear(fnName, f[0]); err != nil {
		return runtime.Null(), err
	}
	if err := checkField(fnName, "month", f[1], 1, 12); err != nil {
		return runtime.Null(), err
	}
	if n := monthDays(f[0], f[1]); f[2] < 1 || f[2] > n {
		return runtime.Null(), dataerr.New("time", "%s: %04d-%02d has %d days, got day %d", fnName, f[0], f[1], n, f[2])
	}
	for i, what := range []string{"hour", "minute", "second"} {
		hi := int64(59)
		if i == 0 {
			hi = 23
		}
		if err := checkField(fnName, what, f[3+i], 0, hi); err != nil {
			return runtime.Null(), err
		}
	}
	wall := stdtime.Date(int(f[0]), stdtime.Month(f[1]), int(f[2]), int(f[3]), int(f[4]), int(f[5]), 0, stdtime.UTC)
	return wallTime(fnName, wall, loc)
}

// wallTime is the Time showing wall's fields in loc, for fields the caller was
// given as data.
func wallTime(fnName string, wall stdtime.Time, loc *stdtime.Location) (runtime.Value, error) {
	v, err := makeTime(resolveWall(wall, loc))
	if err != nil {
		return runtime.Null(), dataerr.New("time", "%s: %v", fnName, err)
	}
	return v, nil
}

// dateFn implements `time.date(year, month, day[, zone])`.
func dateFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fnName = "time.date"
	f, err := intArgs(fnName, args, "year", "month", "day")
	if err != nil {
		return runtime.Null(), err
	}
	loc, err := zoneAt(fnName, args, 3, stdtime.UTC)
	if err != nil {
		return runtime.Null(), err
	}
	return buildTime(fnName, append(f, 0, 0, 0), loc)
}

// dateTimeFn implements `time.dateTime(year, month, day, hour, minute, second[,
// zone])`.
func dateTimeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fnName = "time.dateTime"
	f, err := intArgs(fnName, args, "year", "month", "day", "hour", "minute", "second")
	if err != nil {
		return runtime.Null(), err
	}
	loc, err := zoneAt(fnName, args, 6, stdtime.UTC)
	if err != nil {
		return runtime.Null(), err
	}
	return buildTime(fnName, f, loc)
}

// fromIsoWeekFn implements `time.fromIsoWeek(year, week, weekday[, zone])`.
func fromIsoWeekFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fnName = "time.fromIsoWeek"
	f, err := intArgs(fnName, args, "year", "week", "weekday")
	if err != nil {
		return runtime.Null(), err
	}
	loc, err := zoneAt(fnName, args, 3, stdtime.UTC)
	if err != nil {
		return runtime.Null(), err
	}
	if err := checkYear(fnName, f[0]); err != nil {
		return runtime.Null(), err
	}
	if err := checkField(fnName, "week", f[1], 1, 53); err != nil {
		return runtime.Null(), err
	}
	if err := checkField(fnName, "weekday", f[2], 1, 7); err != nil {
		return runtime.Null(), err
	}
	// 4 January is always in week 1.
	first := weekStart(stdtime.Date(int(f[0]), 1, 4, 0, 0, 0, 0, stdtime.UTC))
	wall := first.AddDate(0, 0, int((f[1]-1)*7+f[2]-1))
	if y, _ := wall.ISOWeek(); int64(y) != f[0] {
		return runtime.Null(), dataerr.New("time", "%s: %d has 52 ISO weeks, got week 53", fnName, f[0])
	}
	return wallTime(fnName, wall, loc)
}

// weekStart is the Monday of t's ISO week, at t's time of day.
func weekStart(t stdtime.Time) stdtime.Time {
	return t.AddDate(0, 0, -(int(t.Weekday())+6)%7)
}

// wallIn returns t's wall clock in loc as UTC fields, with the offset rounded
// to the minute as the stored Time has it.
func wallIn(t stdtime.Time, loc *stdtime.Location) stdtime.Time {
	_, off := t.In(loc).Zone()
	return t.UTC().Add(stdtime.Duration(wholeMinutes(off)) * stdtime.Second)
}

// timeAndZone reads a Time and the optional zone at idx, by default the Time's
// own offset.
func timeAndZone(fnName string, args []runtime.Value, idx int) (stdtime.Time, *stdtime.Location, error) {
	nanos, offset, err := extractTime(fnName, args[0])
	if err != nil {
		return stdtime.Time{}, nil, err
	}
	t := goTimeFrom(nanos, offset)
	loc, err := zoneAt(fnName, args, idx, t.Location())
	return t, loc, err
}

// stepFn builds addDays, addMonths and addYears: a step of 0 is the same
// instant, any other moves the wall clock by n units with move.
func stepFn(fnName, unit string, limit int64, move func(wall stdtime.Time, n int) stdtime.Time) runtime.Builtin {
	return func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 2 && len(args) != 3 {
			return runtime.Null(), fmt.Errorf("%s expects 2 or 3 arguments (time, %s, zone), got %d", fnName, unit, len(args))
		}
		t, loc, err := timeAndZone(fnName, args, 2)
		if err != nil {
			return runtime.Null(), err
		}
		if args[1].Kind != runtime.KindInt {
			return runtime.Null(), fmt.Errorf("%s: %s must be int, got %s", fnName, unit, args[1].Kind)
		}
		n := args[1].Int()
		if n == 0 {
			return makeTime(t.In(loc))
		}
		if n < -limit || n > limit {
			return runtime.Null(), fmt.Errorf("%s: result overflows the representable range", fnName)
		}
		v, err := makeTime(resolveWall(move(wallIn(t, loc), int(n)), loc))
		if err != nil {
			return runtime.Null(), fmt.Errorf("%s: %w", fnName, err)
		}
		return v, nil
	}
}

// addMonths moves the wall clock by n months. A day the target month lacks
// becomes its last day.
func addMonths(wall stdtime.Time, n int) stdtime.Time {
	months := wall.Year()*12 + int(wall.Month()) - 1 + n
	year, month := months/12, months%12+1
	day := min(int64(wall.Day()), monthDays(int64(year), int64(month)))
	return stdtime.Date(year, stdtime.Month(month), int(day), wall.Hour(), wall.Minute(), wall.Second(), wall.Nanosecond(), stdtime.UTC)
}

var (
	addDaysFn = stepFn("time.addDays", "days", maxStepDays, func(wall stdtime.Time, n int) stdtime.Time {
		return wall.AddDate(0, 0, n)
	})
	addMonthsFn = stepFn("time.addMonths", "months", maxStepMonths, addMonths)
	addYearsFn  = stepFn("time.addYears", "years", maxStepYears, func(wall stdtime.Time, n int) stdtime.Time {
		return addMonths(wall, n*12)
	})
)

// startOfFn implements `time.startOf($t, unit[, zone])`.
func startOfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fnName = "time.startOf"
	if len(args) != 2 && len(args) != 3 {
		return runtime.Null(), fmt.Errorf("%s expects 2 or 3 arguments (time, unit, zone), got %d", fnName, len(args))
	}
	t, loc, err := timeAndZone(fnName, args, 2)
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: unit must be string, got %s", fnName, args[1].Kind)
	}
	wall := wallIn(t, loc)
	y, m, d := wall.Date()
	switch args[1].Str() {
	case "day":
	case "week":
		y, m, d = weekStart(wall).Date()
	case "month":
		d = 1
	case "year":
		m, d = 1, 1
	default:
		return runtime.Null(), fmt.Errorf("%s: unknown unit %q; known: \"day\", \"week\", \"month\", \"year\"", fnName, args[1].Str())
	}
	v, err := makeTime(resolveWall(stdtime.Date(y, m, d, 0, 0, 0, 0, stdtime.UTC), loc))
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fnName, err)
	}
	return v, nil
}

func yearDayFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return calendarPart("time.yearDay", args, func(t stdtime.Time) int64 { return int64(t.YearDay()) })
}

// daysInMonthFn implements `time.daysInMonth(year, month)`, for any year of the
// Gregorian calendar carried backwards.
func daysInMonthFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fnName = "time.daysInMonth"
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (year, month), got %d", fnName, len(args))
	}
	f, err := intArgs(fnName, args, "year", "month")
	if err != nil {
		return runtime.Null(), err
	}
	if err := checkField(fnName, "month", f[1], 1, 12); err != nil {
		return runtime.Null(), err
	}
	return runtime.IntVal(monthDays(f[0], f[1])), nil
}

func isLeapYearFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	year, err := intArg("time.isLeapYear", "year", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BoolVal(isLeap(year)), nil
}
