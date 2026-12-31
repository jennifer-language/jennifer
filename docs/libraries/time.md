# `time` - instants, durations, and arithmetic

Enable with `use time;`. One type for absolute instants (`time.Time`),
one for signed spans (`time.Duration`), and fixed-offset zones
(`time.Zone`), with constructors, calendar accessors, arithmetic /
comparison, formatting and parsing. IANA zone names (`"Europe/Vienna"`)
resolve with daylight saving (see [Zones](#zones)).

```jennifer
use io;
use time;

def start as time.Time init time.now();
# ... do work ...
def gap as time.Duration init time.sub(time.now(), $start);
io.printf("took %d ms\n", time.milliseconds($gap));
```

## Types

The library registers these namespaced structs. Their fields are
visible (Jennifer structs have no privacy), but use the functions
below - `time.unix($t)` rather than `$t.nanos / 1000000000` - since
the field shape can change between releases.

```text
def struct time.Time { nanos as int, offset as int };
def struct time.Duration { nanos as int };
def struct time.Zone { offset as int, name as string };
```

- `time.Time.nanos` - UTC nanoseconds since the Unix epoch
  (1970-01-01T00:00:00Z). Fits in `int` (Go `int64`) for any year
  between 1678 and 2262.
- `time.Time.offset` - seconds east of UTC. The calendar accessors
  use this to compute wall-clock parts.
- `time.Duration.nanos` - signed nanosecond span. Subtracting a
  later time from an earlier one produces a negative duration. A duration is an
  int64 nanosecond count, so a constructor given a count too large to represent
  (e.g. `time.fromSeconds` of ~9.2e9 or more), and a `time.sub` whose difference
  overflows, raise a catchable error instead of wrapping, like the language's
  integer arithmetic.
- `time.Zone.offset` - seconds east of UTC (`3600` for CET,
  `-28800` for PST, `0` for UTC). A whole number of minutes within
  +/- 23:59, what RFC 3339 can write; the same range holds for `%z`, a
  `time.Time` literal's `offset`, and the `toml` / `yaml` encoders.
- `time.Zone.name` - display string (e.g. `"CET"`, `"UTC"`).
  Free-form; the empty string is allowed but `%z` and the ISO
  formatter use the numeric offset regardless of the name.

## Constructors

| Call                              | Returns         | Notes                                                                            |
| --------------------------------- | --------------- | -------------------------------------------------------------------------------- |
| `time.now()`                      | `time.Time`     | Current instant in the host's local zone.                                        |
| `time.utc()`                      | `time.Time`     | Current instant in UTC (offset = 0).                                             |
| `time.fromUnix(seconds)`          | `time.Time`     | At UTC. `seconds` is `int`.                                                      |
| `time.fromUnixMilliseconds(ms)`   | `time.Time`     | At UTC. `ms` is `int`.                                                           |
| `time.fromUnixNanos(ns)`          | `time.Time`     | At UTC. `ns` is `int`.                                                           |
| `time.fromIso(s)`                 | `time.Time`     | Parse an RFC 3339 string: `YYYY-MM-DDTHH:MM:SS`, an optional `.` and 1 to 9 fraction digits, then `Z` or `+HH:MM` / `-HH:MM` with `HH` 00 to 23 and `MM` 00 to 59. Any other shape or offset is an error of kind `"time"`. |
| `time.parse(s, layout)`           | `time.Time`     | Parse using a strftime layout. See [Format codes](#format-codes) below.          |
| `time.date(y, m, d[, zone])`      | `time.Time`     | Midnight of a date, at UTC or in `zone`. See [Calendar arithmetic](#calendar-arithmetic). |
| `time.dateTime(y, m, d, h, mi, s[, zone])` | `time.Time` | A date with its time of day.                                               |
| `time.fromIsoWeek(y, week, weekday[, zone])` | `time.Time` | Midnight of an ISO 8601 week date: `2026-W53-5` is `time.fromIsoWeek(2026, 53, 5)`. |
| `time.fromSeconds(n)`             | `time.Duration` | Span of `n` seconds.                                                             |
| `time.fromMilliseconds(n)`        | `time.Duration` | Span of `n` milliseconds.                                                        |
| `time.fromMinutes(n)`             | `time.Duration` | Span of `n` minutes.                                                             |
| `time.fromHours(n)`               | `time.Duration` | Span of `n` hours.                                                               |
| `time.zone(offset, name)`         | `time.Zone`     | Fixed-offset zone constructor. `offset` is seconds east of UTC.                  |
| `time.local()`                    | `time.Zone`     | Host's current zone (name + offset).                                            |

All scalar arguments are strict: a non-int / non-string argument is
a positioned runtime error. There is no float-seconds form; pass
milliseconds or nanoseconds when sub-second precision is needed.

Two constants live alongside the constructors:

- **`time.UTC`** (= `Zone{offset: 0, name: "UTC"}`) - the UTC zone. Not to
  be confused with the `time.utc()` function, the *current* instant in UTC.
- **`time.PROGRAM_START`** (`time.Time`) - the moment the time
  library was installed, just before the user's source file is read. See
  [Measuring total runtime](#measuring-total-runtime).

## Accessors

### Unix integer accessors

| Call                        | Returns | Notes                                                                     |
| --------------------------- | ------- | ------------------------------------------------------------------------- |
| `time.unix($t)`             | `int`   | Unix seconds since 1970-01-01T00:00:00Z, floored (pre-epoch -1 ms -> -1). |
| `time.unixMilliseconds($t)` | `int`   | Unix milliseconds. Floored.                                               |
| `time.unixNanos($t)`        | `int`   | Unix nanoseconds (no loss of precision).                                  |

### Calendar accessors

All take a `time.Time` and return `int`. The wall-clock parts honour
the time's stored `offset`.

| Call                   | Range            | Notes                                                                |
| ---------------------- | ---------------- | -------------------------------------------------------------------- |
| `time.year($t)`        | full year        | E.g. `2024`. No two-digit year form.                                 |
| `time.month($t)`       | 1-12             | January = 1.                                                         |
| `time.day($t)`         | 1-31             | Day of month.                                                        |
| `time.hour($t)`        | 0-23             | 24-hour clock.                                                       |
| `time.minute($t)`      | 0-59             |                                                                      |
| `time.second($t)`      | 0-59             | Whole seconds; sub-second precision lives in `nanosecond` / `unixNanos`. |
| `time.nanosecond($t)`  | 0-999_999_999    | Fractional second.                                                   |
| `time.weekday($t)`     | 1-7 (ISO 8601)   | Monday = 1, Sunday = 7 (not Go's 0-based).                           |
| `time.isoWeek($t)`     | 1-53 (ISO 8601)  | Weeks start on Monday; week 1 holds the year's first Thursday.       |
| `time.isoWeekYear($t)` | full year        | The year that week belongs to: 1 January 2027 is in week 53 of 2026. |
| `time.yearDay($t)`     | 1-366            | Day of the year.                                                     |

### Duration accessors

All take a `time.Duration` and return `int`, truncating toward zero
at the requested unit.

| Call                       | Notes                                |
| -------------------------- | ------------------------------------ |
| `time.seconds($d)`         | Whole seconds in the span.           |
| `time.milliseconds($d)`    | Whole milliseconds.                  |
| `time.minutes($d)`         | Whole minutes.                       |
| `time.hours($d)`           | Whole hours.                         |

## Arithmetic and comparison

| Call                       | Returns         | Notes                                                  |
| -------------------------- | --------------- | ------------------------------------------------------ |
| `time.add($t, $d)`         | `time.Time`     | `$t` shifted by `$d`. Preserves the time's offset.     |
| `time.sub($a, $b)`         | `time.Duration` | Signed: negative when `$a` is earlier than `$b`.       |
| `time.before($a, $b)`      | `bool`          | Strictly earlier (UTC instant compare).                |
| `time.after($a, $b)`       | `bool`          | Strictly later.                                        |
| `time.equal($a, $b)`       | `bool`          | Same UTC instant (the stored `offset` is ignored).     |
| `time.sleep($d)`           | `null`          | Block the running task for the requested duration. A zero `$d` returns at once; a negative one throws `"runtime"`. |

Comparison is on the underlying UTC instant, so `13:00 CET` and
`12:00 UTC` compare equal. The library has no operator overloading:
write `time.add($t, $d)`, not `$t + $d`.

## Calendar arithmetic

`time.add` moves an instant by a span. These move the wall clock by calendar
units, whose length varies: a day of 23 or 25 hours, a month of 28 to 31 days.

| Call | Returns | Notes |
|---|---|---|
| `time.addDays($t, n[, zone])` | `time.Time` | `n` days later at the same wall clock; a negative `n` goes back |
| `time.addMonths($t, n[, zone])` | `time.Time` | the same day `n` months later; a day the month lacks becomes its last day |
| `time.addYears($t, n[, zone])` | `time.Time` | the same date `n` years later; 29 February becomes 28 February in a common year |
| `time.startOf($t, unit[, zone])` | `time.Time` | the start of the `"day"`, `"week"` (ISO, Monday), `"month"` or `"year"` |
| `time.daysInMonth(year, month)` | `int` | 28 to 31 |
| `time.isLeapYear(year)` | `bool` | whether the year has a 29 February |

```jennifer
use io;
use time;

def zone as string init "Europe/Vienna";
def start as time.Time init time.dateTime(2026, 1, 31, 9, 0, 0, $zone);
for (def n in 0..4) {
    io.printf("%s\n", time.iso(time.addMonths($start, $n, $zone)));
}
# 2026-01-31T09:00:00+01:00
# 2026-02-28T09:00:00+01:00
# 2026-03-31T09:00:00+02:00
# 2026-04-30T09:00:00+02:00
```

- **`zone`** is a `time.Zone` or an IANA name. The step then happens on the wall
  clock there, and the offset is the one that zone has afterwards, by the rules
  for [gaps and overlaps](#iana-zones-and-daylight-saving). Without it a step
  keeps the offset of `$t`, and a constructor reads UTC. Pass the name on every
  step: a `time.Time` does not remember it.
- **Step from the start, not from the last result.** 31 January plus one month
  twice is 28 March; plus two months it is 31 March.
- **A step of 0** is the same instant, with the zone's offset.
- An impossible date (`time.date(2026, 2, 29)`) is kind `"time"`.

## Measuring total runtime

Subtract `time.PROGRAM_START` from the current instant for the total
runtime:

```jennifer
use io;
use time;

# ... script body ...

def elapsed as time.Duration init time.sub(time.now(), time.PROGRAM_START);
io.printf("ran for %d ms\n", time.milliseconds($elapsed));
```

For one section, subtract a `time.now()` snapshot instead:

```jennifer
def stepStart as time.Time init time.now();
# ... one step of the workload ...
def stepMs as int init time.milliseconds(time.sub(time.now(), $stepStart));
io.printf("step took %d ms\n", $stepMs);
```

## Pausing execution

`time.sleep($d)` blocks the running task for `$d`:

```jennifer
use time;
time.sleep(time.fromMilliseconds(250));   # 250 ms pause
time.sleep(time.fromSeconds(2));          # 2 second pause
```

A zero duration returns at once; a negative one throws `"runtime"`, as a
negative wait does everywhere, so a computed "remaining budget" checks its
sign:

```jennifer
def deadline as time.Time init time.add(time.now(), time.fromSeconds(5));
# ... some work that may already overshoot ...
def remaining as time.Duration init time.sub($deadline, time.now());
if (time.milliseconds($remaining) > 0) {
    time.sleep($remaining);
}
```

`time.sleep` returns `null`; call `time.now()` afterwards for the
wake-up instant. Under `spawn`, sleep blocks one task, not the whole
interpreter, and `task.cancel` ends the sleep early with a catchable
"task cancelled".

## Zones

A `time.Zone` is a fixed offset plus a display name. To view a `time.Time`
in another wall-clock, build a `Zone` with the wanted offset and call
`time.inZone`:

```jennifer
def t as time.Time init time.now();
def cet as time.Zone init time.zone(3600, "CET");
def tc as time.Time init time.inZone($t, $cet);
# $tc represents the same UTC instant as $t, but calendar
# accessors and formatters now report wall-clock parts for CET.
```

| Call                       | Returns       | Notes                                                                    |
| -------------------------- | ------------- | ------------------------------------------------------------------------ |
| `time.zone(offset, name)`  | `time.Zone`   | `offset` in seconds east of UTC: whole minutes, at most +/- 23:59.       |
| `time.inZone($t, $z)`      | `time.Time`   | Re-render `$t` in `$z`'s wall-clock. UTC instant is preserved. `$z` is a `time.Zone` or an IANA name (`"Europe/Vienna"`), whose offset at that instant is used. |
| `time.parseIn(s, layout, name)` | `time.Time` | Read wall-clock text in the named zone (see below). A layout with `%z` is refused: the zone gives the offset. |
| `time.hasZone(name)`       | `bool`        | Whether `name` is an IANA zone `inZone` / `parseIn` accept.             |
| `time.local()`             | `time.Zone`   | Host's zone with its offset at the moment of the call.                  |
| `time.UTC` (constant)      | `time.Zone`   | `Zone{offset: 0, name: "UTC"}`. Canonical UTC.                           |

### IANA zones and daylight saving

`inZone` and `parseIn` also take an IANA name, and resolve it with its
daylight-saving rules at the instant in question:

```jennifer
use io;
use time;

def summer as time.Time init time.fromIso("2026-07-01T10:00:00Z");
io.printf("%s\n", time.iso(time.inZone($summer, "Europe/Vienna"))); # 2026-07-01T12:00:00+02:00
def meeting as time.Time init time.parseIn(
    "2026-01-15 09:00",
    "%Y-%m-%d %H:%M",
    "America/New_York");
io.printf("%s\n", time.iso($meeting)); # 2026-01-15T09:00:00-05:00
```

- **A `time.Time` keeps an offset, not a zone.** A name fixes the offset of
  one instant; `time.add` keeps it, so adding a day across a daylight-saving
  change moves the instant by 24 hours and the wall clock by 23 or 25. To
  step in a zone's wall clock, use [`addDays`](#calendar-arithmetic) with the
  zone.
- **Gaps and overlaps** follow RFC 5545 (as `java.time` does). A wall-clock
  time that a spring change skips (02:30 on a day that jumps from 02:00 to
  03:00) takes the offset before the gap, so it reads as 03:30; one that an
  autumn change repeats is the earlier of the two instants.
- **Zone data:** the `ZONEINFO` directory if set, then the system's zone
  files (`/usr/share/zoneinfo`, updated with the OS), then a copy of the
  IANA database built into both binaries, so names resolve in a container
  without zone files, on `jennifer-tiny` and on Windows. A program that
  must not depend on the host sets `ZONEINFO`.
- **Names** are IANA names as `"Europe/Vienna"` or `"UTC"`. An unknown name,
  `""` and `"Local"` are kind `"time"`; the host's zone is `time.local()`,
  kept apart so a named zone never depends on the host. A name has one
  spelling (`"Europe//Vienna"` is unknown). Files of the system's zone
  directory that are not IANA names are unknown too: `posixrules`,
  `localtime`, and everything under `posix/` and `right/` (whose clocks count
  leap seconds).
- **Offsets with seconds:** a `time.Time` holds whole minutes, so an offset
  from before standard time (Vienna was at +01:05:21 until 1893) is rounded to
  the nearest minute. `parseIn` keeps the wall clock it read, so its instant is
  up to 30 seconds from the exact one.

## Formatting and parsing

`time.format` and `time.parse` use a strftime-style layout. Any code not
listed below is a positioned error.

```jennifer
def t as time.Time init time.fromUnix(1718454896);
def s as string init time.format($t, "%Y-%m-%dT%H:%M:%S%z");
# s = "2024-06-15T12:34:56+0000"
def back as time.Time init time.parse($s, "%Y-%m-%dT%H:%M:%S%z");
```

### Format codes

| Code | Meaning                                  | Format output    | Parse expectation       |
| ---- | ---------------------------------------- | ---------------- | ----------------------- |
| `%Y` | 4-digit year                             | `2024`           | exactly 4 digits        |
| `%m` | Month 01-12                              | `06`             | exactly 2 digits, 1..12 |
| `%d` | Day of month 01-31                       | `15`             | exactly 2 digits, 1..31 |
| `%H` | Hour 00-23                               | `12`             | exactly 2 digits, 0..23 |
| `%I` | Hour 01-12 (12-hour clock)               | `01`             | exactly 2 digits, 1..12; combine with `%p` |
| `%p` | Meridiem `AM` / `PM`                     | `PM`             | `AM`/`PM`, case-insensitive; selects the half for `%I`. Beside `%H` it must agree with the hour |
| `%M` | Minute 00-59                             | `34`             | exactly 2 digits, 0..59 |
| `%S` | Second 00-59                             | `56`             | exactly 2 digits, 0..59 |
| `%z` | UTC offset                               | `+0000`, `+0100` | `+HHMM`, `-HHMM`, or `Z` |
| `%a` | Short weekday (English)                  | `Sat`            | 3 letters, case-insensitive (informational, does not set the date) |
| `%A` | Long weekday (English)                   | `Saturday`       | full name, case-insensitive (informational) |
| `%b` | Short month name (English)               | `Jun`            | 3 letters, case-insensitive (sets the month) |
| `%B` | Long month name (English)                | `June`           | full name, case-insensitive (sets the month) |
| `%j` | Day of year 001-366                      | `167`            | format-only             |
| `%u` | ISO weekday 1-7 (Mon=1, Sun=7)           | `6`              | format-only             |
| `%V` | ISO week 01-53                           | `24`             | format-only             |
| `%G` | Year of the ISO week                     | `2024`           | format-only; `%G-W%V` is the ISO form, `%Y` is wrong beside `%V` near New Year |
| `%%` | Literal `%`                              | `%`              | matches `%` in input    |

Codes not listed (e.g. `%y`, `%e`) are reserved.

### Number width: `pad`

The numeric codes are zero-padded to a default width: `%m %d %H %I %M %S %V`
to 2, `%j` to 3, `%Y %G` to 4. Each takes `io.printf`'s modifier syntax with one
modifier, `pad`, the minimum width: `pad=0` prints the number unpadded, a
larger `pad` widens it with zeros.

```jennifer
def d as time.Time init time.parse("2027-11-05", "%Y-%m-%d");
io.printf("%s\n", time.format($d, "%A, %B %d|pad=0, %Y"));   # Friday, November 5, 2027
io.printf("%s\n", time.format($d, "%d|pad=0.%m|pad=0.%Y"));  # 5.11.2027
io.printf("%s\n", time.format($d, "%j|pad=0 %Y|pad=6"));     # 309 002027
```

The [modifier rules](io.md#format-modifiers) are printf's: a `|` right after a code
always starts a modifier list (write `||` for a literal `|` there), a bare
value ends at the first character outside `[A-Za-z0-9_]` (so the `,` above
ends `pad=0`), and an unknown modifier, a second `pad`, or a modifier on a
code that takes none (`%A %B %a %b %p %z %u`) is an error. A `pad` above 4096
is an error of kind `"limit"`.

`time.parse` reads the same layouts: a code with `pad=0` reads one digit up to
its default width (greedily, so `%H|pad=0%M` reads `123` as 12:3), and a `pad`
above the default reads exactly that many digits. A code without `pad` keeps
its exact width.

**Weekday and month names are English only.** `%a` / `%A` / `%b` /
`%B` render (and parse) the English names regardless of the process
locale; `time` ships no locale data (CLDR). For a regional name, read
the numeric field (`time.month($t)` 1..12, `time.weekday($t)` 1..7 ISO,
or the `%m` / `%u` verbs) and index a name table.

Missing parts default to year 1970, month 1, day 1, all the
time-of-day at zero, offset 0 (UTC). Trailing input after the
layout consumed errors with a positioned message.

### `time.iso` / `time.fromIso`

ISO 8601 / RFC 3339 round-trip without a layout. The
output uses `Z` for UTC and `+HH:MM` for any other offset;
fractional seconds appear only when non-zero, with trailing zeros
trimmed.

```jennifer
def t as time.Time init time.utc();
io.printf("%s\n", time.iso($t));         # e.g. 2024-06-15T12:34:56.123456789Z
def parsed as time.Time init time.fromIso("2024-06-15T13:34:56+01:00");
```

## Errors and messages

### Errors

| Kind | Raised for |
|---|---|
| `"time"` | an input string in `parse` / `parseIn` / `fromIso` that does not match the layout or RFC 3339, names an impossible date or a UTC offset past 23:59, has a `%H` that contradicts its `%I` or `%p` (`"03:00 PM"` with `%H:%M %p`), or lies outside the representable range; an unknown zone name, `""` or `"Local"` wherever a name is taken; an impossible date, time of day or ISO week in `date` / `dateTime` / `fromIsoWeek` / `daysInMonth` |
| `"limit"` | a `pad` above 4096 |
| `"runtime"` | misuse: a wrong argument count or type, a malformed layout (unknown code, bad modifier), an offset past +/- 23:59 or not in whole minutes, arithmetic or `fromUnix*` past the representable range, an unknown `startOf` unit, a negative `sleep` |

### Messages

| Case | Message |
| --- | --- |
| Wrong argument count | `time.now expects 0 arguments, got 1`, `time.fromUnix expects 1 argument (seconds), got 2` |
| Wrong scalar type | `time.fromUnix: seconds must be int, got float` |
| Wrong struct type | `time.seconds: argument must be a time.Duration, got struct` |
| Offset past +/- 23:59 or not in whole minutes (also a hand-built `time.Time` or `time.Zone`) | `time.zone: offset 99999 is outside +/-86340 seconds (23:59)`, `time.zone: offset 3601 is not a whole number of minutes` |
| Layout errors carry the offending verb or position | `time.format: unknown format verb %Q at position 3` |
| Input errors carry the verb or position | `time.parse: %m: month 13 out of range 1..12` |
| `pad` above 4096, kind `"limit"` | `time.format: %d: pad=5000 exceeds the maximum 4096` |

All errors are positioned at the call site.

## See also

- [imports.md](../user-guide/imports.md) - the library catalog.
- [io.md](io.md) - `io.printf` for displaying results.
