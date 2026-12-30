# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# cron_test.j - white-box tests for cron.j. Run with:
#
#     jennifer test modules/cron_test.j
#
# The overlay splices cron.j in first, so these tests reach its private helpers
# (parseField, parseTerm, dayMatches, fields) and the exported surface by bare
# identifier. cron.j already `use`s time / strings / convert / lists, so the
# overlay only adds testing.
use testing;

# at builds a UTC time.Time from an ISO string (convenience for the tests).
func at(iso as string) {
    return time.fromIso($iso);
}

func testParseFields() {
    def s as Schedule init parse("30 9 * * 1-5");
    testing.assertEqual(len($s.minutes), 1);
    testing.assertEqual($s.minutes[0], 30);
    testing.assertEqual($s.hours[0], 9);
    testing.assertEqual(len($s.weekdays), 5); # Mon..Fri (ISO 1-5)
    testing.assertEqual($s.weekdays[0], 1);
    testing.assertTrue($s.domStar);
    testing.assertFalse($s.dowStar);
}

func testRangesStepsLists() {
    def s as Schedule init parse("0,30 */6 1-3 * *");
    testing.assertEqual(len($s.minutes), 2);
    testing.assertEqual($s.minutes[1], 30);
    testing.assertEqual(len($s.hours), 4); # 0,6,12,18
    testing.assertEqual($s.hours[3], 18);
    testing.assertEqual(len($s.daysOfMonth), 3); # 1,2,3
    testing.assertEqual($s.daysOfMonth[2], 3);
}

func testSundayAliases() {
    testing.assertEqual(parse("0 0 * * 0").weekdays[0], 7); # cron 0 -> ISO 7
    testing.assertEqual(parse("0 0 * * 7").weekdays[0], 7); # cron 7 -> ISO 7
}

func testMatches() {
    def s as Schedule init parse("30 9 * * 1-5");
    testing.assertTrue(matches($s, at("2026-03-16T09:30:00+00:00"))); # Monday 09:30
    testing.assertFalse(matches($s, at("2026-03-16T09:31:00+00:00"))); # wrong minute
    testing.assertFalse(matches($s, at("2026-03-15T09:30:00+00:00"))); # Sunday
    testing.assertTrue(matches($s, at("2026-03-16T09:30:45+00:00"))); # seconds ignored
}

func testNextWeekday() {
    def s as Schedule init parse("30 9 * * 1-5");
    # from Saturday 10:30 -> Monday 09:30
    testing.assertEqual(
        time.iso(next($s, at("2026-03-14T10:30:00+00:00"))),
        "2026-03-16T09:30:00Z");
}

func testNextStep() {
    def s as Schedule init parse("*/15 * * * *");
    testing.assertEqual(
        time.iso(next($s, at("2026-03-14T10:31:00+00:00"))),
        "2026-03-14T10:45:00Z");
    # at an exact matching minute, "at or after" returns that minute
    testing.assertEqual(
        time.iso(next($s, at("2026-03-14T10:45:00+00:00"))),
        "2026-03-14T10:45:00Z");
}

func testNextMonthRollover() {
    def s as Schedule init parse("0 0 1 * *");
    testing.assertEqual(
        time.iso(next($s, at("2026-03-14T10:30:00+00:00"))),
        "2026-04-01T00:00:00Z");
}

func testDomOrDowRule() {
    # "13th OR any Friday" - both fields restricted, so either matches
    def s as Schedule init parse("0 0 13 * 5");
    testing.assertTrue(matches($s, at("2026-03-20T00:00:00+00:00"))); # a Friday
    testing.assertTrue(matches($s, at("2026-02-13T00:00:00+00:00"))); # the 13th (a Friday too)
    testing.assertTrue(matches($s, at("2026-01-13T00:00:00+00:00"))); # the 13th (a Tuesday)
    testing.assertFalse(matches($s, at("2026-03-19T00:00:00+00:00"))); # Thursday, not the 13th
}

func testStepStarDayFields() {
    # a `*/n` day field still restricts: `*/2` day-of-month is days 1,3,5,...
    def d as Schedule init parse("0 0 */2 * *");
    testing.assertTrue(matches($d, at("2024-01-01T00:00:00+00:00")));
    testing.assertFalse(matches($d, at("2024-01-02T00:00:00+00:00")));
    testing.assertEqual(
        time.iso(next($d, at("2024-01-01T00:01:00+00:00"))),
        "2024-01-03T00:00:00Z");
    # `*/2` day-of-week is Sun, Tue, Thu, Sat: a Monday does not fire
    def w as Schedule init parse("0 0 * * */2");
    testing.assertFalse(matches($w, at("2024-01-01T00:00:00+00:00")));
    testing.assertTrue(matches($w, at("2024-01-02T00:00:00+00:00")));
    # a starred field makes the rule AND: odd days that are Mondays
    def m as Schedule init parse("0 0 */2 * 1");
    testing.assertFalse(matches($m, at("2024-01-08T00:00:00+00:00"))); # even Monday
    testing.assertFalse(matches($m, at("2024-01-03T00:00:00+00:00"))); # odd Wednesday
    testing.assertTrue(matches($m, at("2024-01-01T00:00:00+00:00"))); # odd Monday
}

func testKeepsOffset() {
    # next preserves the input's zone offset
    def s as Schedule init parse("0 12 * * *");
    testing.assertEqual(
        time.iso(next($s, at("2026-03-14T08:00:00+02:00"))),
        "2026-03-14T12:00:00+02:00");
}

# --- error cases ------------------------------------------------------------

func badFieldCount() {
    parse("30 9 * *"); # only 4 fields
}

func badRange() {
    parse("99 9 * * *"); # minute 99 out of range
}

func badStep() {
    parse("*/0 * * * *"); # zero step
}

func hugeNumber() {
    parse("99999999999999999999 * * * *"); # past int64
}

func testErrors() {
    testing.assertThrows("hugeNumber", "cron");
    testing.assertEqual(parse("007 * * * *").minutes[0], 7); # leading zeros
    testing.assertThrows("badFieldCount", "cron");
    testing.assertThrows("badRange", "cron");
    testing.assertThrows("badStep", "cron");
}

func testNamedMonths() {
    # names anywhere a number works: single, list, range - case-insensitive
    testing.assertEqual(parse("0 0 1 JAN *").months[0], 1);
    testing.assertEqual(parse("0 0 1 dec *").months[0], 12);
    def lst as Schedule init parse("0 0 1 JAN,JUL *");
    testing.assertEqual(len($lst.months), 2);
    testing.assertEqual($lst.months[1], 7);
    def rng as Schedule init parse("0 0 1 Mar-May *");
    testing.assertEqual(len($rng.months), 3); # 3,4,5
    testing.assertEqual($rng.months[2], 5);
}

func testNamedWeekdays() {
    # SUN=0 folds to ISO 7 like the numeric 0
    testing.assertEqual(parse("0 0 * * SUN").weekdays[0], 7);
    testing.assertEqual(parse("0 0 * * mon").weekdays[0], 1);
    # MON-FRI range works via names
    def wk as Schedule init parse("0 0 * * MON-FRI");
    testing.assertEqual(len($wk.weekdays), 5);
    testing.assertEqual($wk.weekdays[0], 1);
    testing.assertEqual($wk.weekdays[4], 5);
    # matches with named weekdays behaves like the numeric form
    testing.assertTrue(matches(parse("30 9 * * MON-FRI"), at("2026-03-16T09:30:00+00:00")));
}

func badMonthName() {
    parse("0 0 1 FOO *"); # not a real month name
}

func testNamedErrors() {
    testing.assertThrows("badMonthName", "cron");
}

func testMacros() {
    testing.assertEqual(
        time.iso(next(parse("@yearly"), at("2026-03-14T10:30:00+00:00"))),
        "2027-01-01T00:00:00Z");
    testing.assertEqual(
        time.iso(next(parse("@annually"), at("2026-03-14T10:30:00+00:00"))),
        "2027-01-01T00:00:00Z");
    testing.assertEqual(
        time.iso(next(parse("@monthly"), at("2026-03-14T10:30:00+00:00"))),
        "2026-04-01T00:00:00Z");
    testing.assertEqual(
        time.iso(next(parse("@daily"), at("2026-03-14T10:30:00+00:00"))),
        "2026-03-15T00:00:00Z");
    testing.assertEqual(
        time.iso(next(parse("@midnight"), at("2026-03-14T10:30:00+00:00"))),
        "2026-03-15T00:00:00Z");
    testing.assertEqual(
        time.iso(next(parse("@hourly"), at("2026-03-14T10:30:00+00:00"))),
        "2026-03-14T11:00:00Z");
    # @weekly fires Sunday 00:00
    testing.assertTrue(matches(parse("@weekly"), at("2026-03-15T00:00:00+00:00"))); # a Sunday
}

func testRebootSchedule() {
    def r as Schedule init parse("@reboot");
    testing.assertTrue($r.reboot);
    # a @reboot schedule never matches a clock time
    testing.assertFalse(matches($r, at("2026-03-16T09:30:00+00:00")));
    testing.assertFalse(matches($r, at("2026-01-01T00:00:00+00:00")));
}

func rebootNext() {
    next(parse("@reboot"), at("2026-03-14T10:30:00+00:00")); # no scheduled time
}

func badMacro() {
    parse("@nope"); # unknown nickname
}

func testMacroErrors() {
    testing.assertThrows("rebootNext", "cron");
    testing.assertThrows("badMacro", "cron");
}

func testHelpers() {
    testing.assertEqual(len(fields("  30   9 * * 1  ")), 5); # collapses whitespace
    testing.assertEqual(len(parseTerm("1-5", 0, 59, "minute")), 5);
    testing.assertEqual(len(parseTerm("*/20", 0, 59, "minute")), 3); # 0,20,40
    def s as Schedule init parse("0 0 * * *");
    testing.assertTrue(dayMatches($s, at("2026-03-14T00:00:00+00:00"))); # both day fields *
}

func stepOverMinutes() {
    parse("*/60 * * * *");
}
func stepOverHours() {
    parse("0 1/24 * * *");
}
func stepOverMonths() {
    parse("0 0 1 1-6/13 *");
}
func testStepOverTheMaximum() {
    testing.assertThrows("stepOverMinutes", "cron");
    testing.assertThrows("stepOverHours", "cron");
    testing.assertThrows("stepOverMonths", "cron");
    testing.assertEqual(parse("*/59 */23 */31 */12 */7").minutes, [0, 59]);
}

# A field holds each value once and in order, however it is written, so a
# repeated term costs nothing in `matches` and `next`.
func testFieldValuesAreDistinct() {
    def s as Schedule init parse("*,5,*,5 3,1,3,2-4 1,1 2,1 0,7,3-5,SUN");
    testing.assertEqual(len($s.minutes), 60);
    testing.assertEqual($s.hours, [1, 2, 3, 4]);
    testing.assertEqual($s.daysOfMonth, [1]);
    testing.assertEqual($s.months, [1, 2]);
    testing.assertEqual($s.weekdays, [3, 4, 5, 7]);
    testing.assertEqual(parse("0 0 * * 0").weekdays, [7]);
    testing.assertEqual(parse("0 0 * * *").weekdays, [1, 2, 3, 4, 5, 6, 7]);
}

# LIMIT: an expression is short; one that writes every value out still fits.
func testExpressionCap() {
    def every as string init "";
    for (def top in [[0, 59], [0, 23], [1, 31], [1, 12], [0, 7]]) {
        def field as list of string init [];
        for (def v in $top[0]..$top[1] + 1) {
            $field[] = convert.toString($v);
        }
        $every = $every + strings.join($field, ",") + " ";
    }
    testing.assertEqual(len(parse($every).daysOfMonth), 31);
    testing.assertThrowsArgs("parse", [strings.replicate("*,", 600) + "* * * * *"], "limit");
}
