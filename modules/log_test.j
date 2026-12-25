# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# log_test.j - white-box tests for log.j. Run with:
#
#     jennifer test modules/log_test.j
#
# The overlay splices log.j in first, so these tests reach its private helpers
# (render, quoteIfNeeded, shouldLog, syslogLine) with a fixed timestamp for
# determinism. The sinks (stdout / stderr / file / syslog) are exercised in the
# Go suite (TestLog). log.j already `use`s io / fs / net / json / strings /
# convert / time / os, so the overlay only adds testing.
use meta;
use testing;

func fixed() {
    return time.fromIso("2026-01-02T03:04:05Z");
}

func fields() {
    def f as map of string to string init {"user": "ada", "id": "42"};
    return $f;
}

func none() {
    def f as map of string to string init {};
    return $f;
}

func testRenderText() {
    def lg as Logger init new("text", "info");
    testing.assertEqual(
        render($lg, "info", "hello", fields(), fixed()),
        "2026-01-02T03:04:05Z INFO hello user=ada id=42");
}

func testRenderLogfmt() {
    def lg as Logger init new("logfmt", "info");
    testing.assertEqual(
        render($lg, "warn", "disk low", fields(), fixed()),
        "time=2026-01-02T03:04:05Z level=warn msg=\"disk low\" user=ada id=42");
}

func testRenderJson() {
    def lg as Logger init new("json", "info");
    testing.assertEqual(
        render($lg, "error", "boom", none(), fixed()),
        '{"time":"2026-01-02T03:04:05Z","level":"error","msg":"boom"}');
    testing.assertEqual(
        render($lg, "info", "hi", fields(), fixed()),
        '{"time":"2026-01-02T03:04:05Z","level":"info","msg":"hi","user":"ada","id":"42"}');
}

func testQuoteIfNeeded() {
    testing.assertEqual(quoteIfNeeded("plain"), "plain");
    testing.assertEqual(quoteIfNeeded("a b"), "\"a b\"");
    testing.assertEqual(quoteIfNeeded("k=v"), "\"k=v\"");
    testing.assertEqual(quoteIfNeeded("say \"hi\""), "\"say \\\"hi\\\"\"");
}

# A backslash must be escaped (and escaped first, so it does not double up with
# the quote escape), an embedded newline must be encoded (not left to forge a
# second record), and an empty value must be quoted so the field stays present.
func testQuoteEscapesBackslashAndNewline() {
    testing.assertEqual(quoteIfNeeded("a\\b"), "\"a\\\\b\"");
    testing.assertEqual(quoteIfNeeded("c:\\path\""), "\"c:\\\\path\\\"\"");
    testing.assertEqual(quoteIfNeeded("line1\nline2"), "\"line1\\nline2\"");
    testing.assertEqual(quoteIfNeeded(""), "\"\"");
}

# A field value carrying a newline must not split the rendered record into two
# lines (classic log injection).
func testRenderTextNoInjection() {
    def fields as map of string to string init {"user": "eve\ninjected=evil"};
    def line as string init renderText("info", "hello", $fields, "T");
    testing.assertFalse(strings.contains($line, "\n"));
    # a message newline is neutralised too
    def m as string init renderText("info", "one\ntwo", {}, "T");
    testing.assertFalse(strings.contains($m, "\n"));
}

func testLevelFiltering() {
    def lg as Logger init new("text", "warn");
    testing.assertFalse(shouldLog($lg, "debug"));
    testing.assertFalse(shouldLog($lg, "info"));
    testing.assertTrue(shouldLog($lg, "warn"));
    testing.assertTrue(shouldLog($lg, "error"));
    # a debug logger passes everything
    testing.assertTrue(shouldLog(new("text", "debug"), "debug"));
}

func testSyslogLine() {
    def lg as Logger init toSyslog("info", "localhost:514", "myapp");
    def line as string init syslogLine($lg, "error", "boom", fields(), fixed());
    # PRI = facility 1 * 8 + severity 3 (err) = 11; RFC 5424 structure after the host.
    testing.assertTrue(strings.startsWith($line, "<11>1 2026-01-02T03:04:05Z "));
    testing.assertTrue(strings.contains($line, " myapp - - - boom user=ada id=42"));
    # warn -> severity 4 -> PRI 12
    testing.assertTrue(strings.startsWith(syslogLine($lg, "warn", "x", none(), fixed()), "<12>1 "));
}

# SECURITY: the syslog sink escapes CR/LF in the message and the app name, and
# field keys lose every separator (safeKey), so a crafted log value cannot inject
# a second forged RFC 5424 record (receivers split a UDP payload on LF).
func testSyslogLineInjectionEscaped() {
    def lg as Logger init toSyslog("info", "localhost:514", "app\r\nX");
    def fs as map of string to string init {"k\r\ninj": "v"};
    def line as string init syslogLine($lg, "error", "hi\r\n<11>1 FORGED", $fs, fixed());
    testing.assertTrue(not strings.contains($line, "\n")); # one datagram line only
    testing.assertTrue(not strings.contains($line, "\r"));
    testing.assertContains($line, "hi\\r\\n<11>1 FORGED"); # message CR/LF escaped
    testing.assertContains($line, "k__inj=v"); # field key separators replaced
    testing.assertContains($line, " app__X "); # app: each non-PRINTUSASCII is `_`
}

# with overlays the new fields over the carried ones; the new key wins on collision.
func testMergeFields() {
    def base as Logger init with(new("text", "info"), {"user": "ada"});
    def m as map of string to string init with($base, {"user": "bob", "x": "1"}).fields;
    testing.assertEqual($m["user"], "bob");
    testing.assertEqual($m["x"], "1");
    # the carried fields are preserved when the new ones are empty
    def b as map of string to string init with(with(new("text", "info"), {"a": "1"}), {}).fields;
    testing.assertEqual($b["a"], "1");
}

# with stores persistent context fields on the returned logger.
func testWithStoresFields() {
    def lg as Logger init with(new("text", "info"), fields());
    testing.assertEqual($lg.fields["user"], "ada");
    testing.assertEqual($lg.fields["id"], "42");
    # the parent is unchanged (value semantics)
    testing.assertEqual(len(new("text", "info").fields), 0);
}

# with composes: a second with merges on top of the carried fields.
func testWithComposes() {
    def a as Logger init with(new("text", "info"), {"a": "1"});
    def b as Logger init with($a, {"b": "2"});
    testing.assertEqual($b.fields["a"], "1");
    testing.assertEqual($b.fields["b"], "2");
    # a later with of the same key wins
    def c as Logger init with($b, {"a": "9"});
    testing.assertEqual($c.fields["a"], "9");
}

# fatal ranks above every level, so it clears any threshold and always logs.
func testFatalAlwaysLogs() {
    testing.assertTrue(shouldLog(new("text", "error"), "fatal"));
    testing.assertTrue(shouldLog(new("text", "info"), "fatal"));
    testing.assertTrue(shouldLog(new("text", "debug"), "fatal"));
}

# fatal maps to RFC 5424 severity critical (2), just above error (3).
func testFatalSeverity() {
    testing.assertEqual(syslogSeverity("fatal"), 2);
    testing.assertEqual(syslogSeverity("error"), 3);
}

func testConstructors() {
    testing.assertEqual(new("text", "info").sink, "stdout");
    testing.assertEqual(toStderr("text", "info").sink, "stderr");
    def fl as Logger init toFile("json", "info", "/tmp/x.log");
    testing.assertEqual($fl.sink, "file");
    testing.assertEqual($fl.target, "/tmp/x.log");
    def sl as Logger init toSyslog("info", "h:514", "app");
    testing.assertEqual($sl.sink, "syslog");
    testing.assertEqual($sl.target, "h:514");
    testing.assertEqual($sl.app, "app");
}

# --- emit paths via a temp file + the stdout/stderr sinks ---
# log.j `use`s fs / strings / io, so the overlay reaches them directly. fatal()
# is skipped here (it calls exit 1).

func testFileLoggerWritesLevels() {
    def p as string init fs.makeTempFile("", "log-", ".log");
    def lg as Logger init toFile("text", "debug", $p);
    def empty as map of string to string;
    debug($lg, "tracing", $empty);
    info($lg, "hello", $empty);
    warn($lg, "careful", $empty);
    error($lg, "boom", $empty);
    def content as string init fs.readString($p);
    fs.remove($p);
    testing.assertTrue(strings.contains($content, "hello"));
    testing.assertTrue(strings.contains($content, "boom"));
}

func testLevelFilteringDropsBelowThreshold() {
    def p as string init fs.makeTempFile("", "log-lvl-", ".log");
    def lg as Logger init toFile("text", "error", $p);
    def empty as map of string to string;
    info($lg, "should-drop", $empty); # below the error threshold
    error($lg, "should-keep", $empty);
    def content as string init fs.readString($p);
    fs.remove($p);
    testing.assertFalse(strings.contains($content, "should-drop"));
    testing.assertTrue(strings.contains($content, "should-keep"));
}

func testChildLoggerAddsFields() {
    def p as string init fs.makeTempFile("", "log-child-", ".log");
    def base as Logger init toFile("logfmt", "info", $p);
    def fields as map of string to string;
    $fields["req"] = "42";
    def child as Logger init with($base, $fields);
    def empty as map of string to string;
    info($child, "handled", $empty);
    def content as string init fs.readString($p);
    fs.remove($p);
    testing.assertTrue(strings.contains($content, "req"));
    testing.assertTrue(strings.contains($content, "42"));
}

func testStdoutAndStderrSinks() {
    def empty as map of string to string;
    info(new("text", "info"), "to stdout", $empty); # io.printf branch
    info(toStderr("text", "info"), "to stderr", $empty); # io.eprintf branch
    testing.assertTrue(true);
}

# A field key cannot forge fields or records: separators in it become `_`.
func testFieldKeysSanitized() {
    def f as map of string to string init {"a b=c\nd": "v"};
    def line as string init renderLogfmt("info", "m", $f, "T");
    testing.assertEqual($line, "time=T level=info msg=m a_b_c_d=v");
    testing.assertFalse(strings.contains(renderText("info", "m", $f, "T"), "\n"));
}

# The constructors reject an unknown format or level, so a call with the two
# strings swapped fails instead of logging at the wrong level in the wrong format.
func newSwapped() {
    new("warn", "json");
}

func stderrBadLevel() {
    toStderr("json", "verbose");
}

func fileBadFormat() {
    toFile("xml", "info", "/dev/null");
}

func syslogBadLevel() {
    toSyslog("loud", "localhost:514", "app");
}

func testConstructorsRejectUnknownNames() {
    testing.assertThrows("newSwapped", "log");
    testing.assertThrows("stderrBadLevel", "log");
    testing.assertThrows("fileBadFormat", "log");
    testing.assertThrows("syslogBadLevel", "log");
}

# Logger declares level "info", format "text" and sink "stdout"; an explicit
# "" or an unknown value of any of them is refused when a record is logged,
# even one below the level. An app of "" is none: the syslog line carries the
# NILVALUE "-" there, and `toSyslog` accepts "".
func logWith(lg as Logger) {
    debug($lg, "m", {});
}
func testLoggerDefaults() {
    def lg as Logger;
    testing.assertEqual($lg.level, "info");
    testing.assertEqual($lg.format, "text");
    testing.assertEqual($lg.sink, "stdout");
    testing.assertEqual($lg.app, "");
    testing.assertEqual(new("text", "info"), $lg);
    for (def k in 0..6) {
        def bad as Logger init $lg;
        match ($k) {
            when 0 { $bad.level = ""; }
            when 1 { $bad.level = "verbose"; }
            when 2 { $bad.format = ""; }
            when 3 { $bad.format = "syslog"; }
            when 4 { $bad.sink = ""; }
            else { $bad.sink = "stdot"; }
        }
        testing.assertThrowsArgs("logWith", [$bad], "log");
    }
    logWith($lg);
}

func testSyslogEmptyApp() {
    def sl as Logger init toSyslog("info", "localhost:514", "");
    testing.assertEqual($sl.app, "");
    checkLogger($sl);
    def line as string init syslogLine($sl, "info", "m", {}, fixed());
    testing.assertContains($line, " - - - - m");
}

# Every control character (not just CR / LF / TAB) is escaped: an ESC in a field
# value or the text-format message must not reach a terminal raw.
func testControlCharsEscaped() {
    def f as map of string to string init {"v": "a\u001b[31mred\u0007b"};
    testing.assertEqual(
        renderLogfmt("info", "m", $f, "T"),
        "time=T level=info msg=m v=\"a\\u001b[31mred\\u0007b\"");
    testing.assertEqual(
        renderText("info", "x\u001b[2Jy\u007f", {}, "T"),
        "T INFO x\\u001b[2Jy\\u007f");
    testing.assertEqual(quoteIfNeeded("nul\u0000"), "\"nul\\u0000\"");
    def k as map of string to string init {"a\u001bb": "1"};
    testing.assertEqual(renderLogfmt("info", "m", $k, "T"), "time=T level=info msg=m a_b=1");
}

# A caller field named time / level / msg is prefixed in logfmt / text, as in
# JSON, so it cannot forge the record's own level.
func testReservedKeysPrefixed() {
    def f as map of string to string init {"level": "debug", "msg": "x", "time": "1970"};
    testing.assertEqual(
        renderLogfmt("warn", "m", $f, "T"),
        "time=T level=warn msg=m field.level=debug field.msg=x field.time=1970");
    testing.assertEqual(
        renderText("warn", "m", $f, "T"),
        "T WARN m field.level=debug field.msg=x field.time=1970");
}

func atUnknownLevel() {
    at(new("logfmt", "warn"), "critical", "m", {});
}

# log.at refuses an unknown level instead of ranking it as info.
func testAtRejectsUnknownLevel() {
    testing.assertThrows("atUnknownLevel", "log");
}

# C1 controls (U+0080-U+009F) are escaped like C0: U+009B is a one-character
# CSI that a terminal acts on.
func testC1ControlsEscaped() {
    def csi as string init convert.fromCodepoint(155);
    def nel as string init convert.fromCodepoint(133);
    def lg as Logger init new("text", "info");
    def line as string init render($lg, "info", $csi + "31mRED" + $nel, none(), fixed());
    testing.assertContains($line, "\\u009b31mRED\\u0085");
    testing.assertFalse(strings.contains($line, $csi));
    def f as map of string to string init {"k": "a" + $csi};
    $line = render(new("logfmt", "info"), "info", "m", $f, fixed());
    testing.assertContains($line, "k=\"a\\u009b\"");
}

# A message that reads as fields is quoted in the text and syslog forms, so
# "hi user=root" cannot forge a user field.
func testMessageCannotForgeFields() {
    def line as string init render(new("text", "info"), "info", "hi user=root", none(), fixed());
    testing.assertEqual($line, "2026-01-02T03:04:05Z INFO \"hi user=root\"");
    $line = syslogLine(toSyslog("info", "localhost:514", "app"), "info", "a=b", none(), fixed());
    testing.assertContains($line, " - - - \"a=b\"");
    # A plain message is still written as it is.
    $line = render(new("text", "info"), "info", "user logged in", none(), fixed());
    testing.assertEqual($line, "2026-01-02T03:04:05Z INFO user logged in");
}

# `time` and `field.time` stay two keys, the same in logfmt and JSON.
func testPrefixedKeysDistinct() {
    def f as map of string to string init {"time": "a", "field.time": "b"};
    def lf as string init render(new("logfmt", "info"), "info", "m", $f, fixed());
    testing.assertContains($lf, "field.time=a field.field.time=b");
    def js as json.Value init json.decode(render(new("json", "info"), "info", "m", $f, fixed()));
    testing.assertEqual(json.asString(json.get($js, "/field.time")), "a");
    testing.assertEqual(json.asString(json.get($js, "/field.field.time")), "b");
}

# Two keys written as one are refused, in every format.
func logCollidingKeys() {
    def f as map of string to string init {"a b": "1", "a_b": "2"};
    at(new("json", "info"), "info", "m", $f);
}
func testCollidingKeysRefused() {
    testing.assertThrows("logCollidingKeys", "log");
}

# RFC 5424 header fields are PRINTUSASCII, cut to 48 (APP-NAME) and 255
# (HOSTNAME) characters; a space would shift every field after it.
func testSyslogHeaderFields() {
    def line as string init syslogLine(
        toSyslog("info", "localhost:514", "my app" + strings.replicate("x", 60)),
        "info",
        "m",
        none(),
        fixed());
    testing.assertContains($line, " my_app" + strings.replicate("x", 42) + " - - - m");
    testing.assertEqual(headerField(strings.replicate("h", 300), 255), strings.replicate("h", 255));
    testing.assertEqual(headerField("", 48), "-");
    testing.assertEqual(headerField("\u00e9", 48), "_");
}

# TIME-SECFRAC has at most 6 digits: the time is rounded to the microsecond.
func testSyslogTimeMicroseconds() {
    def t as time.Time init time.fromIso("2026-01-02T03:04:05.123456789Z");
    def line as string init syslogLine(toSyslog("info", "h:514", "a"), "info", "m", none(), $t);
    testing.assertContains($line, " 2026-01-02T03:04:05.123457Z ");
}

# DEL and the C1 controls (U+009B is the one-character CSI) are legal in JSON
# text; written raw they would reach a terminal.
func testJsonEscapesHighControls() {
    def out as string init renderJson(
        "info",
        "a\u009b31m\u007f\u0080é",
        {"k\u009f": "\u009b2J"},
        "t");
    testing.assertContains($out, '"a\u009b31m\u007f\u0080é"');
    testing.assertContains($out, '"k\u009f":"\u009b2J"');
    testing.assertFalse(hasControl($out));
    testing.assertEqual(json.asString(json.decode($out), "/msg"), "a\u009b31m\u007f\u0080é");
}

func testSyslogRecordFitsADatagram() {
    testing.assertEqual(len(datagram(strings.replicate("x", 65507))), 65507);
    for (def pad in ["", "a", "ab"]) {
        def cut as bytes init datagram($pad + strings.replicate("€", 30000));
        testing.assertTrue(len($cut) <= 65507 and len($cut) > 65500);
        testing.assertTrue(strings.endsWith(encoding.decode("utf-8", $cut), "€ [cut]"));
    }
    if (not meta.hasCapability("net")) {
        return null;
    }
    def sock as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    defer net.close($sock);
    def lg as Logger init toSyslog("info", net.address($sock), "a");
    error($lg, strings.replicate("x", 70000), {});
    testing.assertEqual(len(net.recvFrom($sock, 65535).data), 65507);
}
