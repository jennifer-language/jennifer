// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// IANA-named zones (M30.48): `time.inZone($t, "Europe/Vienna")`,
// `time.parseIn(s, layout, name)` and `time.hasZone(name)`.
//
// A time.Time keeps an offset, not a zone: a name is resolved to the offset
// it has at one instant. Zone data comes from Go's lookup - ZONEINFO, the
// system's zone files, then the time/tzdata copy embedded below - so a name
// resolves in a scratch container, on a jennifer-tiny device and on Windows.
//
// Wall-clock text read in a zone follows RFC 5545 3.3.5 (as java.time does):
// a time in a daylight-saving gap takes the offset before the gap, and one in
// an overlap is the earlier instant. Go's time.Date agrees on the gap but
// takes the later instant in an overlap, so resolveWall does it itself.
package timelib

import (
	"fmt"
	"strings"
	"sync"
	stdtime "time"
	_ "time/tzdata" // the embedded zone database, the last place Go looks

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// zones caches each loaded name: zone data does not change during a run, and
// time.LoadLocation reads and parses a file on every call.
var zones sync.Map // name -> *stdtime.Location

// loadZone resolves an IANA name. "" and "Local" are refused (the host's zone
// is time.local(), kept apart so a named zone never depends on the host), as
// is an unknown name; LoadLocation itself refuses ".." and absolute paths.
func loadZone(fnName, name string) (*stdtime.Location, error) {
	if loc, ok := zones.Load(name); ok {
		return loc.(*stdtime.Location), nil
	}
	if name == "" || name == "Local" || strings.ContainsRune(name, 0) {
		return nil, dataerr.New("time", "%s: %q is not an IANA time-zone name", fnName, name)
	}
	loc, err := stdtime.LoadLocation(name)
	if err != nil {
		return nil, dataerr.New("time", "%s: unknown time zone %q", fnName, name)
	}
	zones.Store(name, loc)
	return loc, nil
}

// resolveWall returns the instant whose wall clock in loc is wall's UTC
// fields (wall carries no offset of its own), by RFC 5545's rule. Offsets
// stay within +/-14 hours, so every instant with that wall clock lies within
// 15 hours of it; the offsets 15 hours either side are the ones before and
// after any change in between.
func resolveWall(wall stdtime.Time, loc *stdtime.Location) stdtime.Time {
	w := wall.Unix()
	_, before := stdtime.Unix(w-15*3600, 0).In(loc).Zone()
	_, after := stdtime.Unix(w+15*3600, 0).In(loc).Zone()
	ns := int64(wall.Nanosecond())
	valid := func(off int) (int64, bool) {
		i := w - int64(off)
		_, got := stdtime.Unix(i, 0).In(loc).Zone()
		return i, got == off
	}
	ib, okb := valid(before)
	ia, oka := valid(after)
	switch {
	case okb && oka:
		// An overlap (or no change at all): the earlier instant.
		return stdtime.Unix(min(ib, ia), ns).In(loc)
	case okb:
		return stdtime.Unix(ib, ns).In(loc)
	case oka:
		return stdtime.Unix(ia, ns).In(loc)
	}
	// A gap: the offset before it.
	return stdtime.Unix(ib, ns).In(loc)
}

// inZoneNamed is time.inZone with an IANA name: the same instant with the
// zone's offset at that instant.
func inZoneNamed(nanos int64, name string) (runtime.Value, error) {
	loc, err := loadZone("time.inZone", name)
	if err != nil {
		return runtime.Null(), err
	}
	return makeTime(stdtime.Unix(0, nanos).In(loc))
}

// parseInFn implements `time.parseIn(s, layout, name)`: wall-clock text read
// in the named zone. A layout with %z is refused: the zone gives the offset.
func parseInFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("time.parseIn expects 3 arguments (string, layout, zone name), got %d", len(args))
	}
	for i, what := range []string{"input", "layout", "zone name"} {
		if args[i].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("time.parseIn: %s must be string, got %s", what, args[i].Kind)
		}
	}
	loc, err := loadZone("time.parseIn", args[2].Str())
	if err != nil {
		return runtime.Null(), err
	}
	wall, sawZone, err := parseWall(args[1].Str(), args[0].Str())
	if err != nil {
		return runtime.Null(), fmt.Errorf("time.parseIn: %w", err)
	}
	if sawZone {
		return runtime.Null(), fmt.Errorf("time.parseIn: the layout reads an offset (%%z); the zone %q gives it", args[2].Str())
	}
	v, err := makeTime(resolveWall(wall, loc))
	return v, dataerr.Wrap("time", err)
}

// hasZoneFn implements `time.hasZone(name)`: whether loadZone accepts it.
func hasZoneFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("time.hasZone expects 1 argument (zone name), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("time.hasZone: zone name must be string, got %s", args[0].Kind)
	}
	_, err := loadZone("time.hasZone", args[0].Str())
	return runtime.BoolVal(err == nil), nil
}
