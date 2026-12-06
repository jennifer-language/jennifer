// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("time", "time")
	add("time", `
owned now() time.Time
owned utc() time.Time
owned fromUnix(int) time.Time
owned fromUnixMilliseconds(int) time.Time
owned fromUnixNanos(int) time.Time
unix(time.Time) int
unixMilliseconds(time.Time) int
unixNanos(time.Time) int
year(time.Time) int
month(time.Time) int
day(time.Time) int
hour(time.Time) int
minute(time.Time) int
second(time.Time) int
nanosecond(time.Time) int
weekday(time.Time) int
owned fromSeconds(int) time.Duration
owned fromMilliseconds(int) time.Duration
owned fromMinutes(int) time.Duration
owned fromHours(int) time.Duration
seconds(time.Duration) int
milliseconds(time.Duration) int
minutes(time.Duration) int
hours(time.Duration) int
owned add(time.Time, time.Duration) time.Time
owned sub(time.Time, time.Time) time.Duration
before(time.Time, time.Time) bool
after(time.Time, time.Time) bool
equal(time.Time, time.Time) bool
sleep(time.Duration) null
owned zone(int, string) time.Zone
owned inZone(time.Time, time.Zone|string) time.Time
owned local() time.Zone
format(time.Time, string) string
owned parse(string, string) time.Time
owned parseIn(string, string, string) time.Time
hasZone(string) bool
iso(time.Time) string
owned fromIso(string) time.Time
`)
}
