// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("time", "time")
	add("time", "-- note: A `Time` keeps its offset, not its zone (`inZone(t, \"Europe/Vienna\")` for DST); `sleep` takes a `Duration`.")
	add("time", `
owned now() time.Time -- Returns the current instant in the host's local zone.
owned utc() time.Time -- Returns the current instant in UTC.
owned fromUnix(int) time.Time -- Returns the UTC time the given count of Unix seconds after the epoch.
owned fromUnixMilliseconds(int) time.Time -- Returns the UTC time the given count of Unix milliseconds after the epoch.
owned fromUnixNanos(int) time.Time -- Returns the UTC time the given count of Unix nanoseconds after the epoch.
unix(time.Time) int -- Returns the time as Unix seconds since 1970-01-01T00:00:00Z, floored.
unixMilliseconds(time.Time) int -- Returns the time as Unix milliseconds, floored.
unixNanos(time.Time) int -- Returns the time as Unix nanoseconds.
year(time.Time) int -- Returns the full year of the time.
month(time.Time) int -- Returns the month of the time, 1 (January) to 12.
day(time.Time) int -- Returns the day of the month of the time, 1 to 31.
hour(time.Time) int -- Returns the hour of the time on the 24-hour clock, 0 to 23.
minute(time.Time) int -- Returns the minute of the time, 0 to 59.
second(time.Time) int -- Returns the whole second of the time, 0 to 59.
nanosecond(time.Time) int -- Returns the fractional second of the time in nanoseconds, 0 to 999999999.
weekday(time.Time) int -- Returns the ISO 8601 weekday of the time, Monday 1 to Sunday 7.
isoWeek(time.Time) int -- Returns the ISO 8601 week number of the time, 1 to 53; weeks start on Monday.
isoWeekYear(time.Time) int -- Returns the year the ISO week of the time belongs to, which near New Year can differ from year.
owned fromSeconds(int) time.Duration -- Returns a duration of the given count of seconds.
owned fromMilliseconds(int) time.Duration -- Returns a duration of the given count of milliseconds.
owned fromMinutes(int) time.Duration -- Returns a duration of the given count of minutes.
owned fromHours(int) time.Duration -- Returns a duration of the given count of hours.
seconds(time.Duration) int -- Returns the whole seconds in the duration.
milliseconds(time.Duration) int -- Returns the whole milliseconds in the duration.
minutes(time.Duration) int -- Returns the whole minutes in the duration.
hours(time.Duration) int -- Returns the whole hours in the duration.
owned add(time.Time, time.Duration) time.Time -- Returns the time shifted by the duration, keeping its offset.
owned sub(time.Time, time.Time) time.Duration -- Returns the signed duration from the second time to the first; negative when the first is earlier.
before(time.Time, time.Time) bool -- Reports whether the first time is strictly earlier than the second.
after(time.Time, time.Time) bool -- Reports whether the first time is strictly later than the second.
equal(time.Time, time.Time) bool -- Reports whether the two times are the same instant, ignoring their offsets.
sleep(time.Duration) null -- Blocks the running task for the duration; a negative duration throws.
owned zone(int, string) time.Zone -- Returns a fixed zone with the offset in seconds east of UTC (whole minutes, at most 23:59) and the name.
owned inZone(time.Time, time.Zone|string) time.Time -- Returns the same instant rendered in the zone or IANA zone name.
owned local() time.Zone -- Returns the host's zone with its offset at the moment of the call.
format(time.Time, string) string -- Formats the time with a strftime-style layout.
owned parse(string, string) time.Time -- Parses the text with a strftime-style layout; missing parts default to 1970-01-01 00:00:00 UTC.
owned parseIn(string, string, string) time.Time -- Parses wall-clock text with a strftime-style layout in the IANA zone named third; a layout with %z throws.
hasZone(string) bool -- Reports whether the name is an IANA zone that time.inZone and time.parseIn accept.
iso(time.Time) string -- Formats the time as RFC 3339, with Z for UTC and fractional seconds only when non-zero.
owned fromIso(string) time.Time -- Parses an RFC 3339 timestamp; any other shape throws kind "time".
`)
}
