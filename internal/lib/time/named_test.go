// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package timelib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestParseInGapsAndOverlaps reads wall-clock text in named zones around both
// daylight-saving changes, in both hemispheres and at a 30-minute offset. A
// time in a gap takes the offset before the gap (02:30 reads as 03:30); one in
// an overlap is the earlier instant (Go's time.Date takes the later one).
func TestParseInGapsAndOverlaps(t *testing.T) {
	cases := []struct {
		zone, wall, want string
	}{
		// Vienna: 2026-03-29 02:00 -> 03:00, 2026-10-25 03:00 -> 02:00.
		{"Europe/Vienna", "2026-03-29 01:59", "2026-03-29T01:59:00+01:00"},
		{"Europe/Vienna", "2026-03-29 02:30", "2026-03-29T03:30:00+02:00"},
		{"Europe/Vienna", "2026-03-29 03:00", "2026-03-29T03:00:00+02:00"},
		{"Europe/Vienna", "2026-10-25 02:30", "2026-10-25T02:30:00+02:00"},
		{"Europe/Vienna", "2026-10-25 03:00", "2026-10-25T03:00:00+01:00"},
		{"Europe/Vienna", "2026-07-01 12:00", "2026-07-01T12:00:00+02:00"},
		{"Europe/Vienna", "2026-01-01 12:00", "2026-01-01T12:00:00+01:00"},
		// New York: 2026-03-08 02:00 -> 03:00, 2026-11-01 02:00 -> 01:00.
		{"America/New_York", "2026-03-08 02:30", "2026-03-08T03:30:00-04:00"},
		{"America/New_York", "2026-11-01 01:30", "2026-11-01T01:30:00-04:00"},
		{"America/New_York", "2026-11-01 02:00", "2026-11-01T02:00:00-05:00"},
		// Sydney: 2026-04-05 03:00 -> 02:00, 2026-10-04 02:00 -> 03:00.
		{"Australia/Sydney", "2026-04-05 02:30", "2026-04-05T02:30:00+11:00"},
		{"Australia/Sydney", "2026-10-04 02:30", "2026-10-04T03:30:00+11:00"},
		{"Australia/Sydney", "2026-07-01 12:00", "2026-07-01T12:00:00+10:00"},
		// Kolkata: +05:30 all year.
		{"Asia/Kolkata", "2026-06-15 09:00", "2026-06-15T09:00:00+05:30"},
		{"UTC", "2026-06-15 09:00", "2026-06-15T09:00:00Z"},
	}
	for _, c := range cases {
		got := runProg(t, `use io; use time;
io.printf("%s", time.iso(time.parseIn("`+c.wall+`", "%Y-%m-%d %H:%M", "`+c.zone+`")));`)
		if got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.zone, c.wall, got, c.want)
		}
	}
}

// TestInZoneByName: a name gives the zone's offset at that instant; the
// instant itself is unchanged; a time.Zone still works.
func TestInZoneByName(t *testing.T) {
	got := runProg(t, `use io; use time;
def summer as time.Time init time.fromIso("2026-07-01T10:00:00Z");
def winter as time.Time init time.fromIso("2026-01-01T10:00:00Z");
io.printf("%s %s %s %t\n",
    time.iso(time.inZone($summer, "Europe/Vienna")),
    time.iso(time.inZone($winter, "Europe/Vienna")),
    time.iso(time.inZone($summer, "America/New_York")),
    time.equal(time.inZone($summer, "Asia/Kolkata"), $summer));
io.printf("%s\n", time.iso(time.inZone($summer, time.zone(3600, "X"))));`)
	want := "2026-07-01T12:00:00+02:00 2026-01-01T11:00:00+01:00 2026-07-01T06:00:00-04:00 true\n" +
		"2026-07-01T11:00:00+01:00\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestZoneNamesRefused: "", "Local", unknown names and paths are kind "time";
// hasZone answers false for each and true for a real name.
func TestZoneNamesRefused(t *testing.T) {
	for _, name := range []string{"", "Local", "Mars/Olympus", "../etc/passwd", "/etc/localtime", "Europe/../UTC"} {
		_, err := loadZone("time.inZone", name)
		if err == nil {
			t.Errorf("%q: accepted", name)
			continue
		}
		if k := dataerr.KindOf(err); k != "time" {
			t.Errorf("%q: kind %q, want time (%v)", name, k, err)
		}
		v, err := hasZoneFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal(name)})
		if err != nil || v.Bool() {
			t.Errorf("hasZone(%q) = %v, %v; want false", name, v.Bool(), err)
		}
	}
	v, _ := hasZoneFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal("Europe/Vienna")})
	if !v.Bool() {
		t.Error("hasZone(Europe/Vienna) = false")
	}
}

// TestParseInRefusesAnOffset: the zone gives the offset, so %z is refused;
// a malformed input is still kind "time".
func TestParseInRefusesAnOffset(t *testing.T) {
	msg := expectErr(t, `use time; time.parseIn("2026-01-01 +0100", "%Y-%m-%d %z", "Europe/Vienna");`)
	if !strings.Contains(msg, "%z") {
		t.Errorf("got %q", msg)
	}
	_, err := parseInFn(runtime.BuiltinCtx{}, []runtime.Value{
		runtime.StringVal("2026-02-31"), runtime.StringVal("%Y-%m-%d"), runtime.StringVal("UTC")})
	if k := dataerr.KindOf(err); k != "time" {
		t.Errorf("impossible date: kind %q (%v)", k, err)
	}
}

// TestZoneNameSpellings: a name has one accepted spelling, so the cache holds
// one entry a zone however many ways a client writes it, and the files some
// systems keep beside the zones are no zone names.
func TestZoneNameSpellings(t *testing.T) {
	for _, name := range []string{
		"Europe//Vienna", "Europe/./Vienna", "./Europe/Vienna", "Europe/Vienna/", "Europe/Vienna/.",
		"right/Europe/Vienna", "posix/Europe/Vienna", "posixrules", "localtime",
	} {
		if _, err := loadZone("time.inZone", name); dataerr.KindOf(err) != "time" {
			t.Errorf("%q: got %v, want kind time", name, err)
		}
		if _, ok := zones.Load(name); ok {
			t.Errorf("%q is cached", name)
		}
	}
}

// TestOffsetWithSeconds: a zone's offset before its standard time may have
// seconds; the time.Time gets the nearest whole minute, so every reader takes
// it, and text read in the zone shows its own wall clock again.
func TestOffsetWithSeconds(t *testing.T) {
	got := runProg(t, `use io; use time;
def epoch as time.Time init time.fromUnix(0);
def liberia as time.Time init time.inZone($epoch, "Africa/Monrovia");
io.printf("%s %d %t\n", time.iso($liberia), time.year($liberia), time.equal($epoch, $liberia));
def vienna as time.Time init time.parseIn("1890-01-01", "%Y-%m-%d", "Europe/Vienna");
io.printf("%s %s\n", time.iso($vienna), time.format(time.inZone($vienna, "Europe/Vienna"), "%Y-%m-%d %H:%M:%S %z"));
io.printf("%t\n", time.equal(time.fromIso(time.iso($vienna)), $vienna));`)
	// tzdata: Monrovia -0:44:30 until 1972, Vienna +1:05:21 until April 1893.
	want := "1969-12-31T23:15:00-00:45 1969 true\n" +
		"1890-01-01T00:00:00+01:05 1890-01-01 00:00:00 +0105\n" +
		"true\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	for in, want := range map[int]int{0: 0, 3600: 3600, 3921: 3900, 3930: 3960, -2670: -2700, -2669: -2640, 1172: 1200} {
		if got := wholeMinutes(in); got != want {
			t.Errorf("wholeMinutes(%d) = %d, want %d", in, got, want)
		}
	}
}
