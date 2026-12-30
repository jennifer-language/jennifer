# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# ical_test.j - white-box tests for ical.j. Run with:
#
#     jennifer test modules/ical_test.j
#
# The overlay splices ical.j in front of this file, so the tests reach its
# private helpers (escapeText, unescapeText, fold, unfold, formatDateTime,
# parseDt, propName) by bare identifier as well as its exported surface.
# ical.j already `use`s strings / lists / time, so the overlay only adds testing.
use encoding;
use meta;
use testing;

# emptyCalendar is `ical.Calendar{}` to a caller; here the overlay makes
# Calendar a local struct, whose literal must name its lists.
func emptyCalendar() as Calendar {
    def c as Calendar;
    return $c;
}

func at(iso as string) {
    return time.fromIso($iso);
}

func sampleEvent() {
    def ev as Event init event(
        "evt-1@example.com",
        at("2024-06-15T13:00:00Z"),
        at("2024-06-15T14:00:00Z"),
        "Launch; party, cake");
    $ev = describe($ev, "Line one\nLine two with, comma");
    $ev = locate($ev, "Room 5");
    return $ev;
}

# --- escaping (private) -----------------------------------------------------

func testEscapeText() {
    testing.assertEqual(escapeText("a,b"), "a\\,b");
    testing.assertEqual(escapeText("a;b"), "a\\;b");
    testing.assertEqual(escapeText("a\nb"), "a\\nb");
    testing.assertEqual(escapeText("a\\b"), "a\\\\b");
}

func testUnescapeText() {
    testing.assertEqual(unescapeText("a\\,b"), "a,b");
    testing.assertEqual(unescapeText("a\\;b"), "a;b");
    testing.assertEqual(unescapeText("x\\ny"), "x\ny");
    testing.assertEqual(unescapeText("p\\\\q"), "p\\q");
}

func testEscapeRoundTrips() {
    def s as string init "semis; commas, backslash \\ and\na newline";
    testing.assertEqual(unescapeText(escapeText($s)), $s);
}

# --- folding (private) ------------------------------------------------------

func testFoldShortUnchanged() {
    testing.assertEqual(fold("SUMMARY:short line"), "SUMMARY:short line");
}

func testFoldLongWraps() {
    def long as string init "SUMMARY:" + strings.replicate("x", 200);
    def folded as string init fold($long);
    # A wrapped line carries CRLF + space continuations, and unfolding restores it.
    testing.assertTrue(strings.contains($folded, "\r\n "));
    testing.assertEqual(unfold($folded), $long);
}

func testUnfoldTabAndLf() {
    testing.assertEqual(unfold("abc\r\n def"), "abcdef");
    testing.assertEqual(unfold("abc\r\n\tdef"), "abcdef");
    testing.assertEqual(unfold("abc\n def"), "abcdef");
}

# --- date-time (private) ----------------------------------------------------

func testFormatDateTimeUtc() {
    testing.assertEqual(formatDateTime(at("2024-06-15T13:00:00Z")), "20240615T130000Z");
}

func testFormatDateTimeNormalisesToUtc() {
    # A +01:00 wall-clock of 14:00 is 13:00 UTC.
    testing.assertEqual(formatDateTime(at("2024-06-15T14:00:00+01:00")), "20240615T130000Z");
}

func testParseDtForms() {
    testing.assertTrue(time.equal(
        parseDt("20240615T130000Z", false, 1, "X"),
        at("2024-06-15T13:00:00Z")));
    testing.assertTrue(time.equal(
        parseDt("20240615T130000", false, 1, "X"),
        at("2024-06-15T13:00:00Z")));
    testing.assertTrue(time.equal(parseDt("20240615", true, 1, "X"), at("2024-06-15T00:00:00Z")));
}

# --- property name parsing (private) ----------------------------------------

func testPropName() {
    testing.assertEqual(propName("DTSTART"), "DTSTART");
    testing.assertEqual(propName("DTSTART;VALUE=DATE-TIME"), "DTSTART");
    testing.assertEqual(propName("dtstart"), "DTSTART");
}

# --- encode (exported) ------------------------------------------------------

func testEncodeStructure() {
    def cal as Calendar init add(emptyCalendar(), sampleEvent());
    def text as string init encode($cal);
    testing.assertTrue(strings.startsWith($text, "BEGIN:VCALENDAR\r\n"));
    testing.assertTrue(strings.contains($text, "VERSION:2.0\r\n"));
    testing.assertTrue(strings.contains($text, "BEGIN:VEVENT\r\n"));
    testing.assertTrue(strings.contains($text, "UID:evt-1@example.com\r\n"));
    testing.assertTrue(strings.contains($text, "SUMMARY:Launch\\; party\\, cake\r\n"));
    testing.assertTrue(strings.contains($text, "END:VCALENDAR\r\n"));
}

func testEncodeOmitsEmptyOptionalFields() {
    def ev as Event init event("u", at("2024-06-15T13:00:00Z"), at("2024-06-15T14:00:00Z"), "Bare");
    def text as string init encode(add(emptyCalendar(), $ev));
    testing.assertFalse(strings.contains($text, "DESCRIPTION"));
    testing.assertFalse(strings.contains($text, "LOCATION"));
}

# A caller outside the module may leave the lists out of the literal (a shipped
# module's struct); inside it, every field is named.
func testCustomProdid() {
    def cal as Calendar init Calendar{prodid: "-//Acme//Cal//EN", events: [], todos: []};
    $cal = add($cal, sampleEvent());
    testing.assertTrue(strings.contains(encode($cal), "PRODID:-//Acme//Cal//EN\r\n"));
    testing.assertEqual(parse(encode($cal)).prodid, "-//Acme//Cal//EN");
}

# calendarWith was removed in 0.30.0: calling it is an error.
func testRemovedCalendarWith() {
    def msg as string init "defined";
    try {
        testing.assertThrowsArgs("calendarWith", [], "ical");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "function \"calendarWith\" is not defined");
}

# --- parse + round-trip (exported) ------------------------------------------

func testRoundTrip() {
    def cal as Calendar init add(emptyCalendar(), sampleEvent());
    def back as Calendar init parse(encode($cal));
    testing.assertEqual($back.prodid, "-//Jennifer//ical//EN");
    testing.assertEqual(len($back.events), 1);
    def r as Event init $back.events[0];
    testing.assertEqual($r.uid, "evt-1@example.com");
    testing.assertEqual($r.summary, "Launch; party, cake");
    testing.assertEqual($r.description, "Line one\nLine two with, comma");
    testing.assertEqual($r.location, "Room 5");
    testing.assertTrue(time.equal($r.start, at("2024-06-15T13:00:00Z")));
    testing.assertTrue(time.equal($r.end, at("2024-06-15T14:00:00Z")));
    testing.assertTrue(time.equal($r.stamp, at("2024-06-15T13:00:00Z")));
}

func testParseTwoEvents() {
    def cal as Calendar;
    $cal = add($cal, event("a", at("2024-01-01T10:00:00Z"), at("2024-01-01T11:00:00Z"), "One"));
    $cal = add($cal, event("b", at("2024-02-02T10:00:00Z"), at("2024-02-02T11:00:00Z"), "Two"));
    def back as Calendar init parse(encode($cal));
    testing.assertEqual(len($back.events), 2);
    testing.assertEqual($back.events[0].summary, "One");
    testing.assertEqual($back.events[1].uid, "b");
}

func testParseIgnoresParameters() {
    def src as string init "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:x\r\n" +
        "DTSTART;VALUE=DATE-TIME:20240615T130000Z\r\nDTEND:20240615T140000Z\r\nSUMMARY:Hi\r\n" +
        "END:VEVENT\r\nEND:VCALENDAR\r\n";
    def cal as Calendar init parse($src);
    testing.assertEqual(len($cal.events), 1);
    testing.assertEqual($cal.events[0].summary, "Hi");
    testing.assertTrue(time.equal($cal.events[0].start, at("2024-06-15T13:00:00Z")));
}

# A nested VALARM carries its own DESCRIPTION / SUMMARY; those must not
# overwrite the enclosing VEVENT's fields (real Google / Outlook exports embed
# alarms). The parser skips a sub-component's properties until its END.
func testParseIgnoresNestedValarm() {
    def src as string init "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:x\r\n" +
        "DTSTART:20240615T130000Z\r\nDTEND:20240615T140000Z\r\nSUMMARY:Real Summary\r\n" +
        "DESCRIPTION:Real Description\r\nBEGIN:VALARM\r\nACTION:DISPLAY\r\n" +
        "DESCRIPTION:Reminder popup\r\nSUMMARY:Alarm summary\r\nTRIGGER:-PT15M\r\nEND:VALARM\r\n" +
        "END:VEVENT\r\nEND:VCALENDAR\r\n";
    def cal as Calendar init parse($src);
    testing.assertEqual(len($cal.events), 1);
    testing.assertEqual($cal.events[0].summary, "Real Summary");
    testing.assertEqual($cal.events[0].description, "Real Description");
}

func testParseSkipsEventWithoutStart() {
    def src as string init "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:x\r\nSUMMARY:No start\r\n" +
        "END:VEVENT\r\nEND:VCALENDAR\r\n";
    testing.assertEqual(len(parse($src).events), 0);
}

func testParseDefaultsEndToStart() {
    def src as string init "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:x\r\n" +
        "DTSTART:20240615T130000Z\r\nSUMMARY:Point\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n";
    def cal as Calendar init parse($src);
    testing.assertEqual(len($cal.events), 1);
    testing.assertTrue(time.equal($cal.events[0].end, $cal.events[0].start));
}

func testParseFoldedLine() {
    # A DESCRIPTION folded across two physical lines unfolds to one value.
    def src as string init "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:x\r\n" +
        "DTSTART:20240615T130000Z\r\nDTEND:20240615T140000Z\r\nDESCRIPTION:first part \r\n" +
        " and second part\r\nSUMMARY:Folded\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n";
    def cal as Calendar init parse($src);
    testing.assertEqual($cal.events[0].description, "first part and second part");
}

# --- all-day / TZID / recurrence / VALARM / attendees / VTODO ---

func testAllDayRoundTrip() {
    def ev as Event init withAllDay(
        event("h", at("2024-06-15T00:00:00Z"), at("2024-06-16T00:00:00Z"), "Holiday"),
        true);
    def text as string init encode(add(emptyCalendar(), $ev));
    testing.assertContains($text, "DTSTART;VALUE=DATE:20240615\r\n");
    def back as Event init parse($text).events[0];
    testing.assertTrue($back.allDay);
}

func testTzidRoundTrip() {
    def ev as Event init withZone(
        event("z", at("2024-06-15T13:00:00Z"), at("2024-06-15T14:00:00Z"), "Local"),
        "Europe/London");
    def text as string init encode(add(emptyCalendar(), $ev));
    # a TZID value is floating (no trailing Z) and carries the zone parameter
    testing.assertContains($text, "DTSTART;TZID=Europe/London:20240615T130000\r\n");
    def back as Event init parse($text).events[0];
    testing.assertEqual($back.tzid, "Europe/London");
}

func testRuleBuilder() {
    testing.assertEqual(rule("weekly", 1, 3), "FREQ=WEEKLY;COUNT=3");
    testing.assertEqual(rule("DAILY", 2, 0), "FREQ=DAILY;INTERVAL=2");
    testing.assertEqual(rule("MONTHLY", 1, 0), "FREQ=MONTHLY");
}

func testRecurrenceRoundTrip() {
    def ev as Event init recur(
        event("r", at("2024-06-15T13:00:00Z"), at("2024-06-15T14:00:00Z"), "Standup"),
        "FREQ=WEEKLY;COUNT=3");
    def back as Event init parse(encode(add(emptyCalendar(), $ev))).events[0];
    testing.assertEqual($back.rrule, "FREQ=WEEKLY;COUNT=3");
}

func testOccurrencesWeekly() {
    def ev as Event init recur(
        event("r", at("2024-06-15T13:00:00Z"), at("2024-06-15T14:00:00Z"), "S"),
        rule("WEEKLY", 1, 3));
    def occ as list of time.Time init occurrences($ev, 10);
    testing.assertEqual(len($occ), 3);
    testing.assertTrue(time.equal($occ[0], at("2024-06-15T13:00:00Z")));
    testing.assertTrue(time.equal($occ[2], at("2024-06-29T13:00:00Z")));
}

# A MONTHLY instance on a day the month lacks is skipped and not counted (RFC
# 5545 3.3.10), never clamped: Jan 31 -> Mar 31 -> May 31 -> Jul 31.
func testOccurrencesMonthlySkipsInvalidDates() {
    def ev as Event init recur(
        event("m", at("2024-01-31T09:00:00Z"), at("2024-01-31T09:00:00Z"), "M"),
        rule("MONTHLY", 1, 4));
    def occ as list of time.Time init occurrences($ev, 10);
    testing.assertEqual(len($occ), 4);
    testing.assertTrue(time.equal($occ[1], at("2024-03-31T09:00:00Z")));
    testing.assertTrue(time.equal($occ[2], at("2024-05-31T09:00:00Z")));
    testing.assertTrue(time.equal($occ[3], at("2024-07-31T09:00:00Z")));
    def leap as Event init recur(
        event("y", at("2024-02-29T09:00:00Z"), at("2024-02-29T09:00:00Z"), "Y"),
        rule("YEARLY", 1, 2));
    def yo as list of time.Time init occurrences($leap, 10);
    testing.assertEqual(len($yo), 2);
    testing.assertTrue(time.equal($yo[1], at("2028-02-29T09:00:00Z")));
}

func testOccurrencesExdateAndRdate() {
    def ev as Event init recur(
        event("d", at("2024-06-01T08:00:00Z"), at("2024-06-01T08:00:00Z"), "D"),
        rule("DAILY", 1, 5));
    $ev = addExdate($ev, at("2024-06-03T08:00:00Z")); # remove day 3
    $ev = addRdate($ev, at("2024-06-20T08:00:00Z")); # add an extra
    def occ as list of time.Time init occurrences($ev, 20);
    # 5 daily - 1 excluded + 1 rdate = 5
    testing.assertEqual(len($occ), 5);
    testing.assertTrue(time.equal($occ[4], at("2024-06-20T08:00:00Z")));
}

# A VALARM inside a VEVENT is parsed into the event's alarms (and its DESCRIPTION
# still does not clobber the event's).
func testValarmRoundTrip() {
    def ev as Event init addAlarm(
        event("a", at("2024-06-15T13:00:00Z"), at("2024-06-15T14:00:00Z"), "Meet"),
        alarm("DISPLAY", "-PT15M", "Reminder"));
    $ev = describe($ev, "Event body");
    def back as Event init parse(encode(add(emptyCalendar(), $ev))).events[0];
    testing.assertEqual($back.description, "Event body");
    testing.assertEqual(len($back.alarms), 1);
    testing.assertEqual($back.alarms[0].action, "DISPLAY");
    testing.assertEqual($back.alarms[0].trigger, "-PT15M");
    testing.assertEqual($back.alarms[0].description, "Reminder");
}

func testOrganizerAttendeeRoundTrip() {
    def ev as Event init withOrganizer(
        event("o", at("2024-06-15T13:00:00Z"), at("2024-06-15T14:00:00Z"), "Sync"),
        "mailto:boss@x.com");
    $ev = addAttendee($ev, attendee("mailto:bob@x.com", "Bob", "REQ-PARTICIPANT"));
    def text as string init encode(add(emptyCalendar(), $ev));
    testing.assertContains($text, "ATTENDEE;CN=Bob;ROLE=REQ-PARTICIPANT:mailto:bob@x.com\r\n");
    def back as Event init parse($text).events[0];
    testing.assertEqual($back.organizer, "mailto:boss@x.com");
    testing.assertEqual($back.attendees[0].cn, "Bob");
    testing.assertEqual($back.attendees[0].role, "REQ-PARTICIPANT");
}

# An attendee CN containing a `:` is quoted, so it does not truncate the line at
# the wrong colon (an unquoted CN colon otherwise corrupts the address).
func testAttendeeCnQuotedWhenSpecial() {
    def ev as Event init addAttendee(
        event("x", at("2024-06-15T13:00:00Z"), at("2024-06-15T14:00:00Z"), "M"),
        attendee("mailto:b@x", "Bob: The 3rd", "REQ"));
    def text as string init encode(add(emptyCalendar(), $ev));
    testing.assertContains($text, "ATTENDEE;CN=\"Bob: The 3rd\";ROLE=REQ:mailto:b@x\r\n");
    def back as Event init parse($text).events[0];
    testing.assertEqual($back.attendees[0].cn, "Bob: The 3rd");
    testing.assertEqual($back.attendees[0].address, "mailto:b@x");
}

func testVtodoRoundTrip() {
    def td as Todo init withStatus(
        withDue(todo("t1", at("2024-06-15T13:00:00Z"), "Ship it"), at("2024-06-20T17:00:00Z")),
        "NEEDS-ACTION");
    def cal as Calendar init addTodo(emptyCalendar(), $td);
    def text as string init encode($cal);
    testing.assertContains($text, "BEGIN:VTODO\r\n");
    testing.assertContains($text, "DUE:20240620T170000Z\r\n");
    def back as Calendar init parse($text);
    testing.assertEqual(len($back.todos), 1);
    testing.assertEqual($back.todos[0].summary, "Ship it");
    testing.assertEqual($back.todos[0].status, "NEEDS-ACTION");
    testing.assertTrue($back.todos[0].hasDue);
    testing.assertTrue(time.equal($back.todos[0].due, at("2024-06-20T17:00:00Z")));
}

# A VTIMEZONE component is parsed and skipped, so an event after it still parses.
func testVtimezoneSkipped() {
    def src as string init "BEGIN:VCALENDAR\r\nBEGIN:VTIMEZONE\r\nTZID:Europe/London\r\n" +
        "BEGIN:STANDARD\r\nTZOFFSETTO:+0000\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\nBEGIN:VEVENT\r\n" +
        "UID:x\r\nDTSTART:20240615T130000Z\r\nSUMMARY:After TZ\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n";
    def cal as Calendar init parse($src);
    testing.assertEqual(len($cal.events), 1);
    testing.assertEqual($cal.events[0].summary, "After TZ");
}

# A parameter value holding a quote or a line break cannot break out of its
# quoted string or line: RFC 6868 caret-encodes them, and paramValue decodes.
func testParamValueCannotInject() {
    def cn as string init "Bob\";ROLE=CHAIR;X=\"y";
    def line as string init emitLine("ATTENDEE;CN=" + quoteParam($cn), "mailto:b@x.org");
    # The quote is caret-encoded, so the `;` stay inside one quoted value.
    testing.assertFalse(strings.contains($line, "Bob\";"));
    def nameSection as string init $line[..strings.indexOf($line, ":mailto")];
    testing.assertEqual(paramValue($nameSection, "CN"), $cn);
    testing.assertEqual(paramValue($nameSection, "ROLE"), "");
    def multi as string init emitLine("X;CN=" + quoteParam("a\nb^c"), "v");
    testing.assertFalse(strings.contains($multi, "\n"));
    testing.assertEqual(paramValue($multi[..strings.indexOf($multi, ":v")], "CN"), "a\nb^c");
}

# A long line folds into 75-octet physical lines on rune boundaries.
func testFoldLongLine() {
    def folded as string init fold("X:" + strings.replicate("é", 200));
    for (def part in strings.split($folded, "\r\n")) {
        testing.assertTrue(len(encoding.encode("utf-8", $part)) <= 75);
    }
    testing.assertEqual(unfold($folded), "X:" + strings.replicate("é", 200));
}

# --- strict parsing: IcalError ----------------------------------------------

# calText wraps VEVENT properties (one per line, LF-separated) in a calendar;
# the properties start on line 5.
func calText(props as string) {
    def body as string init "BEGIN:VCALENDAR\nVERSION:2.0\nBEGIN:VEVENT\nUID:u\n" + $props +
        "END:VEVENT\nEND:VCALENDAR\n";
    return strings.replace($body, "\n", "\r\n");
}

# parseFault returns "kind@line" of the error parse throws, or "ok".
func parseFault(text as string) {
    try {
        parse($text);
    } catch (e) {
        if ($e.kind == "ical") {
            def ie as IcalError init $e;
            return "ical@{$ie.line}";
        }
        return $e.kind;
    }
    return "ok";
}

# occurrencesFault returns the kind of the error occurrences throws, or "ok".
func occurrencesFault(rrule as string, max as int) {
    def ev as Event init recur(
        event("r", at("2024-01-31T10:00:00Z"), at("2024-01-31T11:00:00Z"), "R"),
        $rrule);
    try {
        occurrences($ev, $max);
    } catch (e) {
        return $e.kind;
    }
    return "ok";
}

func testParseRejectsStructuralFaults() {
    testing.assertEqual(parseFault(""), "ical@0");
    testing.assertEqual(parseFault("hello world"), "ical@1");
    testing.assertEqual(parseFault("BEGIN:VEVENT\r\nUID:u\r\nEND:VEVENT\r\n"), "ical@1");
    testing.assertEqual(parseFault("UID:u\r\n"), "ical@1");
    testing.assertEqual(parseFault(calText("DTSTART:20240615T130000Z\nNO COLON HERE\n")), "ical@6");
    # missing END: reported at the unclosed BEGIN
    testing.assertEqual(
        parseFault("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:u\r\nEND:VEVENT\r\n"),
        "ical@1");
    # mismatched END
    testing.assertEqual(
        parseFault("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nEND:VTODO\r\nEND:VCALENDAR\r\n"),
        "ical@3");
    # a VEVENT inside a VEVENT
    testing.assertEqual(parseFault(calText("BEGIN:VEVENT\nEND:VEVENT\n")), "ical@5");
    # a property after the calendar
    testing.assertEqual(parseFault(calText("") + "X-AFTER:1\r\n"), "ical@7");
}

func testParseFoldedLineNumbers() {
    # The bad line starts on physical line 7, after a value folded over lines 5-6.
    testing.assertEqual(parseFault(calText("SUMMARY:a\n b\nDTSTART:2024\n")), "ical@7");
}

func testParseRejectsBadEscapes() {
    testing.assertEqual(parseFault(calText("DTSTART:20240615T130000Z\nSUMMARY:a\\qb\n")), "ical@6");
    testing.assertEqual(parseFault(calText("DTSTART:20240615T130000Z\nSUMMARY:ab\\\n")), "ical@6");
    testing.assertEqual(
        parse(calText("DTSTART:20240615T130000Z\nSUMMARY:a\\Nb\\\\c\n")).events[0].summary,
        "a\nb\\c");
}

func testParseBadDatesAreIcalErrors() {
    testing.assertEqual(parseFault(calText("DTSTART:20240231T130000Z\n")), "ical@5");
    testing.assertEqual(parseFault(calText("DTSTART:20240615T250000Z\n")), "ical@5");
    testing.assertEqual(parseFault(calText("DTSTART:hello\n")), "ical@5");
    testing.assertEqual(parseFault(calText("DTSTART:20240615T130000+0200\n")), "ical@5");
    testing.assertEqual(parseFault(calText("DTSTART;VALUE=DATE:20241315\n")), "ical@5");
    testing.assertEqual(parseFault(calText("DTSTART;VALUE=DATE:20240615T130000\n")), "ical@5");
    testing.assertEqual(
        parseFault(calText("DTSTART:20240615T130000Z\nEXDATE:20240616T130000Z,junk\n")),
        "ical@6");
    testing.assertEqual(
        parseFault(calText("DTSTART:20240615T130000Z\nRDATE;VALUE=PERIOD:20240616T130000Z/PT1H\n")),
        "ical@6");
}

func testParseDuration() {
    def ev as Event init parse(calText("DTSTART:20240615T130000Z\nDURATION:PT1H30M\n")).events[0];
    testing.assertTrue(time.equal($ev.end, at("2024-06-15T14:30:00Z")));
    $ev = parse(calText("DTSTART:20240615T130000Z\nDURATION:P1DT2H\n")).events[0];
    testing.assertTrue(time.equal($ev.end, at("2024-06-16T15:00:00Z")));
    $ev = parse(calText("DTSTART;VALUE=DATE:20240615\nDURATION:P2W\n")).events[0];
    testing.assertTrue(time.equal($ev.end, at("2024-06-29T00:00:00Z")));
    testing.assertEqual(
        parseFault(calText("DTSTART:20240615T130000Z\nDURATION:-PT1H\n")),
        "ical@6");
    testing.assertEqual(
        parseFault(calText("DTSTART:20240615T130000Z\nDURATION:PT1H5S\n")),
        "ical@6");
    testing.assertEqual(parseFault(calText("DTSTART:20240615T130000Z\nDURATION:P\n")), "ical@6");
    testing.assertEqual(
        parseFault(calText("DTSTART:20240615T130000Z\nDURATION:P1W2D\n")),
        "ical@6");
    testing.assertEqual(
        parseFault(calText("DTSTART:20240615T130000Z\nDURATION:PT9999999999H\n")),
        "ical@6");
}

func testParseEndChecks() {
    testing.assertEqual(
        parseFault(calText("DTSTART:20240615T130000Z\nDTEND:20240615T140000Z\nDURATION:PT1H\n")),
        "ical@7");
    testing.assertEqual(
        parseFault(calText("DTSTART:20240615T130000Z\nDTEND:20240614T130000Z\n")),
        "ical@6");
    testing.assertEqual(
        parseFault(calText("DTSTART;VALUE=DATE:20240615\nDTEND:20240616T000000Z\n")),
        "ical@6");
}

func testParseAllDayWithoutEndLastsOneDay() {
    def ev as Event init parse(calText("DTSTART;VALUE=DATE:20240615\n")).events[0];
    testing.assertTrue($ev.allDay);
    testing.assertTrue(time.equal($ev.end, at("2024-06-16T00:00:00Z")));
}

func testParseChecksRruleSyntax() {
    testing.assertEqual(parseFault(calText("DTSTART:20240615T130000Z\nRRULE:FOO=BAR\n")), "ical@6");
    testing.assertEqual(parseFault(calText("DTSTART:20240615T130000Z\nRRULE:COUNT=2\n")), "ical@6");
    # BY* parts are valid RRULE syntax and round-trip, though occurrences rejects them.
    testing.assertEqual(
        parse(calText("DTSTART:20240615T130000Z\nRRULE:FREQ=WEEKLY;BYDAY=MO,WE\n")).events[0].rrule,
        "FREQ=WEEKLY;BYDAY=MO,WE");
}

func testParseErrorIsIcalError() {
    def caught as bool init false;
    try {
        parse(calText("DTSTART:20240615T130000Z\nDTEND:x\n"));
    } catch (e) {
        $caught = true;
        def ie as IcalError init $e;
        testing.assertEqual($ie.kind, "ical");
        testing.assertEqual($ie.line, 6);
        testing.assertTrue(strings.startsWith($ie.message, "line 6: DTEND"));
    }
    testing.assertTrue($caught);
}

# --- recurrence: frequencies, validation, limits ----------------------------

func testOccurrencesSubDaily() {
    def ev as Event init recur(
        event("s", at("2024-01-31T10:00:00Z"), at("2024-01-31T10:00:00Z"), "S"),
        "FREQ=HOURLY;INTERVAL=2;COUNT=3");
    def occ as list of time.Time init occurrences($ev, 10);
    testing.assertEqual(len($occ), 3);
    testing.assertTrue(time.equal($occ[2], at("2024-01-31T14:00:00Z")));
    $ev = recur($ev, "FREQ=MINUTELY;COUNT=2");
    testing.assertTrue(time.equal(occurrences($ev, 10)[1], at("2024-01-31T10:01:00Z")));
    $ev = recur($ev, "FREQ=SECONDLY;COUNT=2");
    testing.assertTrue(time.equal(occurrences($ev, 10)[1], at("2024-01-31T10:00:01Z")));
}

func testOccurrencesRejectsBadRules() {
    for (def rr in [
        "FREQ=DAILY;INTERVAL=0;COUNT=3",
        "FREQ=DAILY;INTERVAL=-1",
        "FREQ=DAILY;COUNT=-3",
        "FREQ=DAILY;COUNT=abc",
        "FREQ=DAILY;COUNT=99999999999999999999",
        "FREQ=DAILY;UNTIL=garbage",
        "FREQ=DAILY;UNTIL=20240203",
        "FREQ=FORTNIGHTLY",
        "COUNT=3",
        "FOO=BAR",
        "FREQ=DAILY;;COUNT=2",
        "FREQ=DAILY;FREQ=WEEKLY",
        "FREQ=DAILY;COUNT=3;UNTIL=20240203T000000Z",
        "FREQ=WEEKLY;BYDAY=MO,WE",
        "FREQ=MONTHLY;BYMONTHDAY=-1",
        "FREQ=WEEKLY;WKST=XX"
    ]) {
        testing.assertEqual(occurrencesFault($rr, 10), "ical");
    }
    testing.assertEqual(occurrencesFault("FREQ=WEEKLY;WKST=MO;COUNT=2", 10), "ok");
}

func testOccurrencesUntilInclusive() {
    def ev as Event init recur(
        event("u", at("2024-01-31T10:00:00Z"), at("2024-01-31T10:00:00Z"), "U"),
        "FREQ=DAILY;UNTIL=20240202T100000Z");
    testing.assertEqual(len(occurrences($ev, 10)), 3);
}

func testOccurrencesLimit() {
    testing.assertEqual(occurrencesFault("FREQ=MINUTELY", 200000), "limit");
    testing.assertEqual(occurrencesFault("FREQ=HOURLY;COUNT=150000", 150000), "limit");
}

func testOccurrencesTimeOverflowIsIcalError() {
    testing.assertEqual(occurrencesFault("FREQ=DAILY;INTERVAL=999999999", 5), "ical");
    testing.assertEqual(occurrencesFault("FREQ=YEARLY;INTERVAL=999999999", 5), "ical");
}

# DTSTART is always part of the set, even with RDATEs and no RRULE; RDATEs merge
# in date order without duplicates.
func testOccurrencesRdatesSortedWithStart() {
    def ev as Event init event("r", at("2024-01-10T10:00:00Z"), at("2024-01-10T11:00:00Z"), "R");
    $ev = addRdate($ev, at("2024-01-05T10:00:00Z"));
    def occ as list of time.Time init occurrences($ev, 10);
    testing.assertEqual(len($occ), 2);
    testing.assertTrue(time.equal($occ[0], at("2024-01-05T10:00:00Z")));
    testing.assertTrue(time.equal($occ[1], at("2024-01-10T10:00:00Z")));
    $ev = recur($ev, "FREQ=DAILY;COUNT=2");
    $ev = addRdate($ev, at("2024-01-11T10:00:00Z"));
    $occ = occurrences($ev, 10);
    testing.assertEqual(len($occ), 3);
    testing.assertTrue(time.equal($occ[2], at("2024-01-11T10:00:00Z")));
    testing.assertEqual(len(occurrences($ev, 2)), 2);
}

# --- strict cardinality (RFC 5545 3.6) --------------------------------------

# wrapEvent puts property lines into one VEVENT of one VCALENDAR.
func wrapEvent(body as string) {
    return "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\n" + $body + "END:VEVENT\r\nEND:VCALENDAR\r\n";
}

# A property allowed once per component is refused when repeated, not read
# last-wins; the count restarts in each component.
func testParseRejectsRepeatedProperty() {
    testing.assertEqual(
        parseFault(wrapEvent("UID:x\r\nUID:y\r\nDTSTART:20240101T090000Z\r\n")),
        "ical@4");
    testing.assertEqual(
        parseFault(wrapEvent("UID:x\r\nDTSTART:20240101T090000Z\r\nDTSTART:20250101T090000Z\r\n")),
        "ical@5");
    testing.assertEqual(
        parseFault(wrapEvent("UID:x\r\nDTSTART:20240101T090000Z\r\nRRULE:FREQ=DAILY\r\n" +
            "RRULE:FREQ=WEEKLY\r\n")),
        "ical@6");
    testing.assertEqual(
        parseFault("BEGIN:VCALENDAR\r\nPRODID:a\r\nPRODID:b\r\nEND:VCALENDAR\r\n"),
        "ical@3");
    testing.assertEqual(
        parseFault("BEGIN:VCALENDAR\r\nBEGIN:VTODO\r\nUID:t\r\nDUE:20240101T090000Z\r\n" +
            "DUE:20240102T090000Z\r\nEND:VTODO\r\nEND:VCALENDAR\r\n"),
        "ical@5");
    testing.assertEqual(
        parseFault(wrapEvent("UID:x\r\nDTSTART:20240101T090000Z\r\nBEGIN:VALARM\r\n" +
            "ACTION:DISPLAY\r\n" +
            "ACTION:AUDIO\r\nEND:VALARM\r\n")),
        "ical@7");
    # Two events, two alarms and two calendars each hold their own UID / ACTION / PRODID.
    def two as string init "BEGIN:VCALENDAR\r\nPRODID:a\r\nBEGIN:VEVENT\r\nUID:x\r\n" +
        "DTSTART:20240101T090000Z\r\n" +
        "BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER:-PT5M\r\nEND:VALARM\r\n" +
        "BEGIN:VALARM\r\nACTION:AUDIO\r\nTRIGGER:-PT1M\r\nEND:VALARM\r\n" +
        "END:VEVENT\r\nBEGIN:VEVENT\r\nUID:y\r\nDTSTART:20240101T090000Z\r\nEND:VEVENT\r\n" +
        "END:VCALENDAR\r\n" +
        "BEGIN:VCALENDAR\r\nPRODID:b\r\nEND:VCALENDAR\r\n";
    testing.assertEqual(parseFault($two), "ok");
    testing.assertEqual(len(parse($two).events), 2);
}

# --- unescape / fold edge cases (the split-based scan) ----------------------

func testUnescapeTextEdgeCases() {
    testing.assertEqual(unescapeText("plain"), "plain");
    testing.assertEqual(unescapeText("a\\\\nb"), "a\\nb"); # escaped backslash, then a plain n
    testing.assertEqual(unescapeText("a\\\\\\nb"), "a\\\nb"); # escaped backslash, then a newline
    testing.assertEqual(unescapeText("a\\"), "a\\"); # a trailing backslash stays
    testing.assertEqual(unescapeText("\\\\\\\\"), "\\\\");
    testing.assertEqual(unescapeText("\\Nü\\,é"), "\nü,é");
    testing.assertEqual(badEscape("a\\,b\\\\c\\n"), "");
    testing.assertEqual(badEscape("a\\qb"), "\\q");
    testing.assertEqual(badEscape("a\\\\\\"), "\\");
}

# Folding cuts by UTF-8 bytes on character boundaries, whatever the mix.
func testFoldMixedWidthBoundaries() {
    def line as string init "X:" + strings.replicate("aé€😀", 60);
    def folded as string init fold($line);
    for (def p in strings.split($folded, "\r\n")) {
        testing.assertTrue(len(encoding.encode("utf-8", $p)) <= 75);
    }
    testing.assertEqual(unfold($folded), $line);
}

# --- time bases: TZID / DATE / UTC (RFC 5545 3.3.5, 3.8.5) -------------------

# A zoned event's RDATE / EXDATE are wall-clock values in its zone and an
# all-day event's are dates, so they are written that way, not as UTC `...Z`.
func testEncodeDatesInEventBasis() {
    def ev as Event init withZone(
        event("z", at("2024-01-01T09:00:00Z"), at("2024-01-01T10:00:00Z"), "Z"),
        "America/New_York");
    $ev = recur($ev, "FREQ=DAILY;COUNT=3");
    $ev = addExdate($ev, at("2024-01-02T09:00:00Z"));
    $ev = addRdate($ev, at("2024-01-10T09:00:00Z"));
    def text as string init encode(add(emptyCalendar(), $ev));
    testing.assertContains($text, "EXDATE;TZID=America/New_York:20240102T090000\r\n");
    testing.assertContains($text, "RDATE;TZID=America/New_York:20240110T090000\r\n");
    def back as Event init parse($text).events[0];
    def occ as list of time.Time init occurrences($back, 10);
    testing.assertEqual(len($occ), 3);
    testing.assertTrue(time.equal($occ[1], at("2024-01-03T09:00:00Z")));
    def day as Event init withAllDay(
        event("d", at("2024-01-01T00:00:00Z"), at("2024-01-02T00:00:00Z"), "D"),
        true);
    $day = addExdate(recur($day, "FREQ=DAILY;COUNT=3"), at("2024-01-02T00:00:00Z"));
    def dtext as string init encode(add(emptyCalendar(), $day));
    testing.assertContains($dtext, "EXDATE;VALUE=DATE:20240102\r\n");
    testing.assertEqual(len(occurrences(parse($dtext).events[0], 10)), 2);
}

# A DTEND / EXDATE in another basis than DTSTART cannot be converted (`time`
# has no IANA zones): it is refused as unsupported, never compared as if both
# were UTC (which would fail a valid Berlin event "DTEND is before DTSTART").
func testParseMixedBasisConverts() {
    def berlin as string init "UID:x\r\nDTSTART;TZID=Europe/Berlin:20240101T090000\r\n";
    # A UTC DTEND becomes Berlin's wall clock: 08:30Z is 09:30 CET.
    def ev as Event init parse(wrapEvent($berlin + "DTEND:20240101T083000Z\r\n")).events[0];
    testing.assertEqual(time.iso($ev.end), "2024-01-01T09:30:00Z");
    # RDATEs from UTC (in summer, CEST) and from New York, an EXDATE from UTC.
    $ev = parse(wrapEvent($berlin + "RRULE:FREQ=DAILY;COUNT=3\r\n" +
        "RDATE:20240701T070000Z\r\n" +
        "RDATE;TZID=America/New_York:20240102T090000\r\n" +
        "EXDATE:20240102T080000Z\r\n")).events[0];
    testing.assertEqual(time.iso($ev.rdates[0]), "2024-07-01T09:00:00Z");
    testing.assertEqual(time.iso($ev.rdates[1]), "2024-01-02T15:00:00Z");
    testing.assertEqual(time.iso($ev.exdates[0]), "2024-01-02T09:00:00Z");
    def got as list of string init [];
    for (def t in occurrences($ev, 10)) {
        $got[] = time.iso(instantOf($ev, $t));
    }
    testing.assertEqual(
        $got,
        [
            "2024-01-01T09:00:00+01:00",
            "2024-01-02T15:00:00+01:00",
            "2024-01-03T09:00:00+01:00",
            "2024-07-01T09:00:00+02:00"
        ]);
    # Still refused: another value type, a UTC value with a TZID, and a TZID
    # that is no IANA name when a value needs converting.
    testing.assertEqual(
        parseFault(wrapEvent($berlin + "EXDATE;VALUE=DATE:20240102\r\n")),
        "ical@5");
    testing.assertEqual(
        parseFault(wrapEvent("UID:x\r\nDTSTART;TZID=Europe/Berlin:20240101T090000Z\r\n")),
        "ical@4");
    def custom as string init "UID:x\r\nDTSTART;TZID=Eastern Standard Time:20240101T090000\r\n";
    testing.assertEqual(parseFault(wrapEvent($custom + "DTEND:20240101T150000Z\r\n")), "ical@5");
    testing.assertEqual(
        parseFault(wrapEvent($custom + "DTEND;TZID=Eastern Standard Time:20240101T100000\r\n")),
        "ok");
    # The same zone, and a floating value (the event's wall clock), are fine.
    testing.assertEqual(
        parseFault(wrapEvent($berlin + "DTEND;TZID=Europe/Berlin:20240101T100000\r\n" +
            "EXDATE;TZID=Europe/Berlin:20240102T090000\r\nRDATE:20240105T090000\r\n")),
        "ok");
}

# instantOf reads a TZID event's wall clock in its zone, daylight saving
# included; an event without a TZID keeps instants as they are.
func testInstantOf() {
    def ev as Event init withZone(
        event("v", at("2026-03-28T09:00:00Z"), at("2026-03-28T10:00:00Z"), "V"),
        "Europe/Vienna");
    $ev = recur($ev, "FREQ=DAILY;COUNT=2");
    def got as list of string init [];
    for (def t in occurrences($ev, 5)) {
        $got[] = time.iso(instantOf($ev, $t));
    }
    testing.assertEqual($got, ["2026-03-28T09:00:00+01:00", "2026-03-29T09:00:00+02:00"]);
    def plain as Event init event("p", at("2026-03-28T09:00:00Z"), at("2026-03-28T10:00:00Z"), "P");
    testing.assertEqual(time.iso(instantOf($plain, $plain.start)), "2026-03-28T09:00:00Z");
    testing.assertThrows("instantOfCustomZone", "ical");
}
func instantOfCustomZone() {
    def ev as Event init withZone(
        event("c", at("2026-03-28T09:00:00Z"), at("2026-03-28T10:00:00Z"), "C"),
        "Eastern Standard Time");
    instantOf($ev, $ev.start);
}
# zonedDaily is a daily 09:00 New York event with the given RRULE tail.
func zonedDaily(tail as string) {
    def ev as Event init withZone(
        event("u", at("2024-01-01T09:00:00Z"), at("2024-01-01T09:00:00Z"), "U"),
        "America/New_York");
    return recur($ev, "FREQ=DAILY;" + $tail);
}

# A UTC UNTIL on a zoned event is not compared with the wall clock as if it
# were UTC: instances whatever the zone's offset are decided, and one the
# offset decides is an error rather than a guess.
func testOccurrencesUtcUntilOnZonedEvent() {
    def weekly as Event init withZone(
        event("w", at("2024-01-01T09:00:00Z"), at("2024-01-01T09:00:00Z"), "W"),
        "America/New_York");
    $weekly = recur($weekly, "FREQ=WEEKLY;UNTIL=20240110T000000Z");
    testing.assertEqual(len(occurrences($weekly, 10)), 2);
    # 09:00 New York on Jan 3 is 14:00Z: past an UNTIL one second earlier, and
    # not past one at 14:00Z (read as UTC it would be 09:00Z either way).
    testing.assertEqual(len(occurrences(zonedDaily("UNTIL=20240103T135959Z"), 10)), 2);
    testing.assertEqual(len(occurrences(zonedDaily("UNTIL=20240103T140000Z"), 10)), 3);
    # A floating UNTIL is the event's own wall clock and compares directly.
    testing.assertEqual(len(occurrences(zonedDaily("UNTIL=20240102T090000"), 10)), 2);
    # A TZID that is no IANA name cannot be resolved: still refused where the
    # offset decides.
    def custom as Event init withZone(
        event("c", at("2024-01-01T09:00:00Z"), at("2024-01-01T09:00:00Z"), "C"),
        "Eastern Standard Time");
    $custom = recur($custom, "FREQ=DAILY;UNTIL=20240103T135959Z");
    def kind as string init "ok";
    try {
        occurrences($custom, 10);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "ical");
}
# --- linear RDATE / EXDATE handling -----------------------------------------

# rdateParseMillis parses an event with n RDATE lines and returns the time taken.
func rdateParseMillis(n as int) {
    def parts as list of string init [
        "BEGIN:VCALENDAR",
        "BEGIN:VEVENT",
        "UID:x",
        "DTSTART:20240101T000000Z"
    ];
    for (def i in 0..$n) {
        $parts[] = "RDATE:20240101T000000Z";
        $parts[] = "EXDATE:20240102T000000Z";
    }
    $parts[] = "END:VEVENT";
    $parts[] = "END:VCALENDAR";
    def text as string init strings.join($parts, "\r\n");
    def t0 as int init time.unixMilliseconds(time.now());
    def c as Calendar init parse($text);
    def ms as int init time.unixMilliseconds(time.now()) - $t0;
    testing.assertEqual(len($c.events[0].rdates), $n);
    return $ms;
}

# Each RDATE / EXDATE line is appended in place (a concat per line was
# quadratic: 20000 lines took 50 s).
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testParseRdatesLinear() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init rdateParseMillis(1500);
        def big as int init rdateParseMillis(6000);
        if ($big < 8 * $small + 300) {
            break;
        }
        $tries[] = "1500 in {$small} ms, 6000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# exdateMillis expands n daily occurrences with n EXDATEs that never match.
func exdateMillis(n as int) {
    def ev as Event init recur(
        event("x", at("2024-01-01T09:00:00Z"), at("2024-01-01T09:00:00Z"), "s"),
        "FREQ=DAILY");
    for (def i in 0..$n) {
        $ev.exdates[] = time.add(at("2024-01-01T10:00:00Z"), time.fromSeconds(86400 * $i));
    }
    def t0 as int init time.unixMilliseconds(time.now());
    def occ as list of time.Time init occurrences($ev, $n);
    def ms as int init time.unixMilliseconds(time.now()) - $t0;
    testing.assertEqual(len($occ), $n);
    return $ms;
}

# The EXDATEs are a set built once, not scanned per step (steps x EXDATEs).
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testOccurrencesExdatesLinear() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init exdateMillis(500);
        def big as int init exdateMillis(2000);
        if ($big < 8 * $small + 300) {
            break;
        }
        $tries[] = "500 in {$small} ms, 2000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# charsMillis is the time strings.chars takes over `v`: a native linear pass,
# the yardstick a per-character scan would be many times slower than.
func charsMillis(v as string) {
    def t0 as int init time.unixMilliseconds(time.now());
    def cs as list of string init strings.chars($v);
    testing.assertTrue(len($cs) > 0);
    return time.unixMilliseconds(time.now()) - $t0;
}

# fold cuts by bytes once per physical line, and unescapeText returns a value
# with no backslash as is, instead of walking each character in the
# interpreter (a 3.1 MB calendar took 14 s to fold and 12.9 s to unescape).
func testFoldAndUnescapeAvoidPerCharacterScan() {
    # jennifer-tiny's strings.chars takes at most 262144 runes.
    def repeats as int init 40000;
    if (meta.BUILD == "tinygo") {
        $repeats = 15000;
    }
    def v as string init "X:" + strings.replicate("abc def ghi é ", $repeats);
    # Up to three attempts (timing is noisy on a loaded machine); a scan per
    # character fails all three.
    def tries as list of string init [];
    while (len($tries) < 3) {
        def base as int init charsMillis($v);
        def t0 as int init time.unixMilliseconds(time.now());
        def folded as string init fold($v);
        def foldMs as int init time.unixMilliseconds(time.now()) - $t0;
        $t0 = time.unixMilliseconds(time.now());
        def plain as string init unescapeText($v);
        def unescMs as int init time.unixMilliseconds(time.now()) - $t0;
        testing.assertEqual(unfold($folded), $v);
        testing.assertEqual($plain, $v);
        if ($foldMs < 5 * $base + 100 and $unescMs < 5 * $base + 100) {
            break;
        }
        $tries[] = "chars {$base} ms, fold {$foldMs} ms, unescape {$unescMs} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# Calendar declares the Jennifer PRODID, so a zero Calendar has it.
func testCalendarFieldDefaults() {
    def c as Calendar;
    testing.assertEqual($c.prodid, "-//Jennifer//ical//EN");
    testing.assertTrue(strings.contains(encode($c), "PRODID:-//Jennifer//ical//EN\r\n"));
}

# --- due times, alarm triggers, offsets, rule input, strict structure --------

func oneTodo(lines as string) as Todo {
    return parse("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VTODO\r\nUID:t\r\n" + $lines +
        "\r\nEND:VTODO\r\nEND:VCALENDAR\r\n").todos[0];
}

func wrapTodo(td as Todo) as string {
    return encode(addTodo(emptyCalendar(), $td));
}

func testDueIsReadInItsZone() {
    def td as Todo init oneTodo("DUE;TZID=America/New_York:20260701T170000");
    testing.assertTrue(time.equal($td.due, at("2026-07-01T21:00:00Z")));
    testing.assertFalse($td.dueAllDay);
    testing.assertContains(wrapTodo($td), "DUE:20260701T210000Z\r\n");
    testing.assertThrowsArgs("oneTodo", ["DUE;TZID=Nowhere/X:20260701T170000"], "ical");
    testing.assertThrowsArgs("oneTodo", ["DUE;TZID=America/New_York:20260701T170000Z"], "ical");
    def day as Todo init oneTodo("DUE;VALUE=DATE:20260701");
    testing.assertTrue($day.dueAllDay);
    testing.assertContains(wrapTodo($day), "DUE;VALUE=DATE:20260701\r\n");
    testing.assertContains(
        wrapTodo(withDue($day, at("2026-07-02T10:00:00+02:00"))),
        "DUE:20260702T080000Z\r\n");
}

func alarmEvent(trigger as string) as Event {
    return parse("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:e\r\n" +
        "DTSTART:20260701T090000Z\r\nBEGIN:VALARM\r\nACTION:DISPLAY\r\nDESCRIPTION:d\r\n" +
        $trigger + "\r\nEND:VALARM\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n").events[0];
}

func encodeAlarm(trigger as string, related as string) as string {
    def ev as Event init alarmEvent("TRIGGER:-PT5M");
    $ev.alarms[0].trigger = $trigger;
    $ev.alarms[0].related = $related;
    return encode(add(emptyCalendar(), $ev));
}

func testAlarmTriggerRoundTrip() {
    def ev as Event init alarmEvent("TRIGGER;RELATED=END:-PT5M");
    testing.assertEqual($ev.alarms[0].related, "END");
    testing.assertContains(encode(add(emptyCalendar(), $ev)), "TRIGGER;RELATED=END:-PT5M\r\n");
    def abs as Event init alarmEvent("TRIGGER;VALUE=DATE-TIME:20260701T080000Z");
    testing.assertContains(
        encode(add(emptyCalendar(), $abs)),
        "TRIGGER;VALUE=DATE-TIME:20260701T080000Z\r\n");
    testing.assertContains(encodeAlarm("-PT5M", ""), "TRIGGER:-PT5M\r\n");
    testing.assertThrowsArgs("encodeAlarm", ["-PT5M", "MIDDLE"], "ical");
    testing.assertThrowsArgs("encodeAlarm", ["20260701T080000Z", "END"], "ical");
    testing.assertThrowsArgs("alarmEvent", ["TRIGGER;RELATED=MIDDLE:-PT5M"], "ical");
    testing.assertThrowsArgs("alarmEvent", ["TRIGGER;VALUE=DATE-TIME:20260701T080000"], "ical");
}

# An all-day date and a TZID wall clock are what the time shows, whatever its
# offset.
func testOwnOffsetDatesAndWallClocks() {
    def s as time.Time init at("2024-06-20T00:00:00+02:00");
    def day as Event init withAllDay(event("u", $s, at("2024-06-21T00:00:00+02:00"), "s"), true);
    def text as string init encode(add(emptyCalendar(), $day));
    testing.assertContains($text, "DTSTART;VALUE=DATE:20240620\r\n");
    testing.assertContains($text, "DTEND;VALUE=DATE:20240621\r\n");
    def ev as Event init withZone(event("u", $s, $s, "s"), "Europe/Berlin");
    testing.assertContains(
        encode(add(emptyCalendar(), $ev)),
        "DTSTART;TZID=Europe/Berlin:20240620T000000\r\n");
    testing.assertTrue(time.equal(instantOf($ev, $ev.start), $s));
}

# The expansion of such an event uses the same clock: May 31 has no June day.
func testOccurrencesUseTheWallClock() {
    def s as time.Time init at("2024-06-01T00:00:00+02:00");
    def ev as Event init recur(withAllDay(event("u", $s, $s, "s"), true), rule("MONTHLY", 1, 3));
    $ev = addExdate($ev, at("2024-07-01T00:00:00+02:00"));
    def days as list of string init [];
    for (def t in occurrences($ev, 5)) {
        $days[] = formatDate($t);
    }
    testing.assertEqual($days, ["20240601", "20240801"]);
}

func testRuleRefusesBadInput() {
    testing.assertThrowsArgs("rule", ["NOPE", 1, 0], "ical");
    testing.assertThrowsArgs("rule", ["DAILY", 0, 0], "ical");
    testing.assertThrowsArgs("rule", ["DAILY", -3, 0], "ical");
    testing.assertThrowsArgs("rule", ["DAILY", 1, -5], "ical");
    testing.assertThrowsArgs("rule", ["DAILY", 1000000000, 0], "ical");
    testing.assertEqual(rule("DAILY", 3, 5), "FREQ=DAILY;INTERVAL=3;COUNT=5");
}

func testVersionAndNamelessTodoRefused() {
    testing.assertEqual(
        parseFault("BEGIN:VCALENDAR\r\nVERSION:1.0\r\nEND:VCALENDAR\r\n"),
        "ical@2");
    testing.assertEqual(
        parseFault("BEGIN:VCALENDAR\r\nBEGIN:VTODO\r\nDUE:20260101T000000Z\r\n" +
            "END:VTODO\r\nEND:VCALENDAR\r\n"),
        "ical@2");
}

func nested(levels as int) {
    parse("BEGIN:VCALENDAR\r\n" + strings.replicate("BEGIN:X\r\n", $levels - 1) +
        strings.replicate("END:X\r\n", $levels - 1) + "END:VCALENDAR\r\n");
}

func testNestingLimit() {
    nested(MAX_DEPTH);
    testing.assertThrowsArgs("nested", [MAX_DEPTH + 1], "limit");
}

func encodeSummary(summary as string) {
    encode(add(
        emptyCalendar(),
        event("u", at("2024-06-20T00:00:00Z"), at("2024-06-20T00:00:00Z"), $summary)));
}

func testEncodeRefusesControls() {
    testing.assertThrowsArgs("encodeSummary", ["a\u0000b"], "ical");
    testing.assertThrowsArgs("encodeSummary", ["a\u001bb"], "ical");
    encodeSummary("a\tb\nc");
}

func encodeEventWith(rrule as string, organizer as string, action as string) as string {
    def ev as Event init event("u", at("2026-07-01T09:00:00Z"), at("2026-07-01T10:00:00Z"), "s");
    $ev = recur($ev, $rrule);
    $ev = withOrganizer($ev, $organizer);
    $ev = addAlarm($ev, alarm($action, "PT0S", "d"));
    return encode(add(emptyCalendar(), $ev));
}

# A value that is not text cannot hold a line break; it is refused, not joined.
func testEncodeRefusesLineBreaks() {
    testing.assertContains(
        encodeEventWith("FREQ=DAILY", "mailto:a@b", "AUDIO"),
        "ORGANIZER:mailto:a@b");
    testing.assertThrowsArgs(
        "encodeEventWith",
        ["FREQ=DAILY\r\nX:1", "mailto:a@b", "AUDIO"],
        "ical");
    testing.assertThrowsArgs("encodeEventWith", ["FREQ=DAILY", "mailto:a@b\nX:1", "AUDIO"], "ical");
    testing.assertThrowsArgs("encodeEventWith", ["FREQ=DAILY", "mailto:a@b", ""], "ical");
}

func testAlarmIsComplete() {
    for (def bad in ["soon", "20260701T080000Z", "P1", ""]) {
        testing.assertThrowsArgs("alarmEvent", ["TRIGGER:" + $bad], "ical");
    }
    testing.assertThrowsArgs("alarmEvent", ["TRIGGER;VALUE=DURATION:20260701T080000Z"], "ical");
    testing.assertThrowsArgs("alarmEvent", ["X-NOTE:no trigger"], "ical");
    testing.assertThrowsArgs("encodeAlarm", ["soon", ""], "ical");
    testing.assertEqual(alarmEvent("TRIGGER;VALUE=DURATION:P1DT2H").alarms[0].trigger, "P1DT2H");
    testing.assertEqual(
        parseFault(wrapEvent("DTSTART:20240101T090000Z\r\nBEGIN:VALARM\r\nTRIGGER:PT1M\r\n" +
            "END:VALARM\r\n")),
        "ical@4");
}

func testParseRefusesWhatEncodeCannotWrite() {
    def start as string init "DTSTART:20240101T090000Z\r\n";
    for (def bad in [
        "SUMMARY:a\u0000b",
        "X-NOTE:a\u007f",
        "DTEND;VALUE=FOO:20240101T100000Z",
        "RRULE:FREQ=WEEKLY;BYDAY=XX",
        "RRULE:FREQ=WEEKLY;BYDAY=54MO",
        "RRULE:FREQ=WEEKLY;BYDAY=MO,",
        "RRULE:FREQ=YEARLY;BYMONTH=13",
        "RRULE:FREQ=YEARLY;BYYEARDAY=367",
        "RRULE:FREQ=YEARLY;BYMONTHDAY=0",
        "ATTENDEE;CN=\"a\"\"b\":mailto:a@b",
        "ATTENDEE;CN=a\"b\":mailto:a@b"
    ]) {
        testing.assertEqual(parseFault(wrapEvent($start + $bad + "\r\n")), "ical@4");
    }
    for (def ok in [
        "SUMMARY:a\tb",
        "DTEND;VALUE=DATE-TIME:20240101T100000Z",
        "RRULE:FREQ=MONTHLY;BYDAY=-1FR,+2mo,SU;BYSETPOS=-366,1",
        "RRULE:FREQ=YEARLY;BYMONTH=1,12;BYMONTHDAY=-31,31;BYYEARDAY=100,366;BYWEEKNO=53",
        "RRULE:FREQ=DAILY;BYHOUR=0,23;BYMINUTE=59;BYSECOND=60",
        "ATTENDEE;CN=\"a;b\";DELEGATED-TO=\"mailto:x\",\"mailto:y\":mailto:a@b"
    ]) {
        testing.assertEqual(parseFault(wrapEvent($start + $ok + "\r\n")), "ok");
    }
}
