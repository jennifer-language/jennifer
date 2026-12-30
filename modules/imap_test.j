# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# imap_test.j - white-box tests for imap.j's pure protocol helpers. Run with:
#
#     jennifer test modules/imap_test.j
#
# The overlay splices imap.j in front of this file, so the tests reach its
# private helpers (literalLength, fetchBody, parseExists, parseSearch,
# isTagged, quoteArg, expectTaggedOK) by bare identifier. The dialogue
# regressions run against a scripted in-process server (serveScript below); the
# networked session is verified end to end in the Go suite (TestImapReceive).
use testing;
use task;
use encoding;
use lists;
use binary;
use time;
use channel;
use os;
use convert;
use math;

func testLiteralLength() {
    testing.assertEqual(literalLength('* 1 FETCH (BODY[] {1234}'), 1234);
    testing.assertEqual(literalLength("* 2 EXISTS"), -1);
}

# bodyOf runs fetchBody over a response given as text.
func bodyOf(resp as string, uid as int) {
    return encoding.decode("utf-8", fetchBody(encoding.encode("utf-8", $resp), $uid));
}

func testFetchBody() {
    def resp as string init "* 1 FETCH (UID 7 BODY[] \{11\}\r\nHELLO WORLD)\r\nJEN OK\r\n";
    testing.assertEqual(bodyOf($resp, 7), "HELLO WORLD");
    # The UID may follow the literal.
    testing.assertEqual(bodyOf("* 1 FETCH (BODY[] \{2\}\r\nhi UID 7)\r\nJEN OK\r\n", 7), "hi");
    # A quoted or NIL body section.
    testing.assertEqual(bodyOf("* 1 FETCH (UID 7 BODY[] \"a\\\"b\")\r\nJEN OK\r\n", 7), "a\"b");
    testing.assertEqual(bodyOf("* 1 FETCH (UID 7 BODY[] NIL)\r\nJEN OK\r\n", 7), "");
}

# A FETCH of a UID that does not exist is answered OK with no FETCH response;
# fetchBody must not return "" for it.
func fetchMissingUid() {
    bodyOf("JEN OK UID FETCH completed\r\n", 999);
}
# A FETCH response for another message is not the one asked for.
func fetchOtherUid() {
    bodyOf("* 1 FETCH (UID 8 BODY[] \{2\}\r\nhi)\r\nJEN OK\r\n", 7);
}
func testFetchBodyNeedsTheUid() {
    testing.assertThrows("fetchMissingUid", "imap");
    testing.assertThrows("fetchOtherUid", "imap");
}

func testParseExists() {
    testing.assertEqual(parseExists("* 2 EXISTS\r\n* 0 RECENT\r\nJEN OK done\r\n"), 2);
}
func existsMissing() {
    parseExists("JEN OK nothing\r\n");
}
func testParseExistsMissing() {
    testing.assertThrows("existsMissing", "imap");
}

func testParseSearch() {
    def nums as list of int init parseSearch("* SEARCH 1 2 5\r\nJEN OK done\r\n");
    testing.assertEqual(len($nums), 3);
    testing.assertEqual($nums[0], 1);
    testing.assertEqual($nums[2], 5);
    testing.assertEqual(len(parseSearch("* SEARCH\r\nJEN OK done\r\n")), 0);
}
func searchMissing() {
    parseSearch("JEN OK done\r\n");
}
func searchMalformed() {
    parseSearch("* SEARCH 1 x2\r\nJEN OK done\r\n");
}
func testParseSearchStrict() {
    testing.assertThrows("searchMissing", "imap");
    testing.assertThrows("searchMalformed", "imap");
}

func testIsTagged() {
    testing.assertTrue(isTagged("JEN OK completed", "JEN"));
    testing.assertFalse(isTagged("* 1 EXISTS", "JEN"));
}

func testQuoteArg() {
    testing.assertEqual(quoteArg("simple"), "\"simple\"");
    # a quote and a backslash are escaped
    testing.assertEqual(quoteArg("a\"b\\c"), "\"a\\\"b\\\\c\"");
}

func testExpectTaggedOKThrows() {
    testing.assertThrows("taggedNo", "imap");
}
func taggedNo() {
    expectTaggedOK("JEN NO login failed", "JEN");
}

func testExpectTaggedOKPasses() {
    expectTaggedOK("JEN OK completed", "JEN"); # no throw
    testing.assertTrue(true);
}

# ---- read cap (DoS from an oversized literal / unterminated response) ----
func testResponseCapRejectsOversized() {
    testing.assertThrows("overRespCap", "limit");
}
func overRespCap() {
    def s as Session;
    capResponse($s, MAX_RESPONSE_BYTES + 1);
}
func testResponseCapAllowsAtLimit() {
    def s as Session;
    capResponse($s, MAX_RESPONSE_BYTES);
    $s.maxBytes = 10;
    capResponse($s, 10);
    testing.assertTrue(true);
}

func injectImapCRLF() {
    quoteArg("user\r\nA1 LOGOUT");
}
# A raw-interpolated argument (a STORE flag list, as addFlags/removeFlags build)
# is caught by the command() choke-point guard, which runs before the socket
# write - so a zero Conn is fine here, rejectControl throws first.
func injectImapFlags() {
    def c as net.Conn;
    command(newSession($c), "STORE 1 +FLAGS.SILENT (x)\r\nA1 LOGOUT\r\n(y)");
}
func testImapInjectionBlocked() {
    testing.assertThrows("injectImapCRLF", "imap");
    testing.assertThrows("injectImapFlags", "imap");
    quoteArg("normal.user@example.com"); # a valid arg does not throw
}

# --- criteria-based search (pure helpers) -----------------------------------

func testBuildSearchAll() {
    testing.assertEqual(buildSearchCommand(criteria()), "SEARCH ALL");
}

func testBuildSearchMultiField() {
    def c as Criteria;
    $c.subject = "hi";
    $c.unseen = true;
    $c.since = time.fromIso("2026-01-01T00:00:00Z"); # rendered internally
    $c.largerThan = 1000;
    testing.assertEqual(
        buildSearchCommand($c),
        "SEARCH SUBJECT \"hi\" SINCE 31-Dec-2025 UNSEEN LARGER 1000");
    # from / to / text / before / flags render too, in order.
    def d as Criteria;
    $d.from = "billing@x.com";
    $d.flagged = true;
    $d.before = time.fromIso("2026-03-01T00:00:00Z");
    testing.assertEqual(
        buildSearchCommand($d),
        "SEARCH FROM \"billing@x.com\" BEFORE 03-Mar-2026 FLAGGED");
    # A client-side-only criteria still needs a server search (defaults to ALL).
    def e as Criteria;
    $e.subjectRegex = "INV-[0-9]+";
    testing.assertEqual(buildSearchCommand($e), "SEARCH ALL");
}

# A negative size bound throws instead of being read as unset (M32.20).
func largerNegative() {
    def c as Criteria;
    $c.largerThan = -1;
    buildSearchCommand($c);
}
func smallerNegative() {
    def c as Criteria;
    $c.smallerThan = -5;
    buildSearchCommand($c);
}
func testNegativeSizeBoundThrows() {
    testing.assertThrows("largerNegative", "imap");
    testing.assertThrows("smallerNegative", "imap");
}

# The date range comes from time.Time values rendered internally, so a zero-value
# date is simply omitted (no SINCE / BEFORE token) and there is no date string to
# validate or inject.
func testUnsetDateOmitted() {
    def c as Criteria;
    $c.subject = "x"; # since / before left at their zero-value time
    testing.assertEqual(buildSearchCommand($c), "SEARCH SUBJECT \"x\"");
}

# A search substring with a control character is rejected before the wire
# (quoteArg control-checks it).
func injectSearchSubject() {
    def c as Criteria;
    $c.subject = "x\r\nA1 LOGOUT";
    buildSearchCommand($c);
}
func testSearchInjectionBlocked() {
    testing.assertThrows("injectSearchSubject", "imap");
}

func testBodyStructureAttachmentHeuristic() {
    def withAtt as string init "* 1 FETCH (BODYSTRUCTURE ((\"text\" \"plain\" " +
        "...)(\"application\" \"pdf\" (\"name\" \"a.pdf\") NIL NIL \"base64\" " +
        "1234)(\"attachment\" (\"filename\" \"a.pdf\")) ...))";
    testing.assertTrue(bodyStructureShowsAttachment($withAtt));
    def plain as string init "* 1 FETCH (BODYSTRUCTURE (\"text\" \"plain\" " +
        "(\"charset\" \"utf-8\") NIL NIL \"7bit\" 42 3))";
    testing.assertFalse(bodyStructureShowsAttachment($plain));
    # Case-insensitive (some servers upper-case the disposition).
    testing.assertTrue(bodyStructureShowsAttachment("(\"ATTACHMENT\" NIL)"));
}

# --- date bounds ------------------------------------------------------------

# The server compares the calendar day of its own zone, so both bounds go out a
# day wider than their UTC day, whatever zone they were written in.
func testDateBoundsWiden() {
    def c as Criteria;
    $c.before = time.fromIso("2026-01-20T00:00:00Z");
    testing.assertEqual(buildSearchCommand($c), "SEARCH BEFORE 22-Jan-2026");
    def s as Criteria;
    $s.since = time.fromIso("2026-01-09T23:00:00Z");
    testing.assertEqual(buildSearchCommand($s), "SEARCH SINCE 08-Jan-2026");
    $s.since = time.fromIso("2026-01-10T01:00:00+02:00"); # the same instant
    testing.assertEqual(buildSearchCommand($s), "SEARCH SINCE 08-Jan-2026");
}

# The candidates are refined on their INTERNALDATE, in one request. A message
# gone since the search is left out.
func testDateRangeIsExact() {
    def d as Dialogue init dialogue([
        "<",
        "* SEARCH 4 5 6 7\r\nJEN OK\r\n",
        "<",
        "* 1 FETCH (UID 4 INTERNALDATE \"09-Jan-2026 22:59:59 +0000\")\r\n" +
            "* 2 FETCH (INTERNALDATE \"09-Jan-2026 23:00:00 +0000\" UID 5)\r\n" +
            "* 3 FETCH (UID 6 INTERNALDATE \"10-Jan-2026 12:00:00 +1300\")\r\nJEN OK\r\n"
    ]);
    def c as Criteria init criteria();
    $c.since = time.fromIso("2026-01-10T01:00:00+02:00");
    $c.before = time.fromIso("2026-01-10T00:00:00Z");
    testing.assertEqual(search($d.session, $c), [5, 6]);
    testing.assertEqual(finish($d)[2], "JEN UID FETCH 4,5,6,7 INTERNALDATE");
}

func testParseInternalDate() {
    def id as time.Time init parseInternalDate("* 1 FETCH (INTERNALDATE \"15-Jan-2026 " +
        "14:30:00 +0100\")");
    testing.assertEqual(time.format($id, "%Y-%m-%dT%H:%M:%S%z"), "2026-01-15T14:30:00+0100");
    # A single-digit day is space-padded on the wire; it still parses.
    def sp as time.Time init parseInternalDate("* 2 FETCH (INTERNALDATE \" 5-Jan-2026 " +
        "09:00:00 +0000\")");
    testing.assertEqual(time.format($sp, "%Y-%m-%dT%H:%M:%S%z"), "2026-01-05T09:00:00+0000");
}
func missingInternalDate() {
    parseInternalDate("* 1 FETCH (FLAGS ())");
}
func testParseInternalDateMissing() {
    testing.assertThrows("missingInternalDate", "imap");
}

# An inverted date range (since after before) is a catchable error, not a silent
# empty result; since == before (an empty range) is allowed.
func invertedRange() {
    def c as Criteria;
    $c.since = time.fromIso("2026-03-01T00:00:00Z");
    $c.before = time.fromIso("2026-01-01T00:00:00Z");
    buildSearchCommand($c);
}
func testInvertedRangeRejected() {
    testing.assertThrows("invertedRange", "imap");
    # since <= before is fine (a valid, possibly-empty range).
    def ok as Criteria;
    $ok.since = time.fromIso("2026-01-01T00:00:00Z");
    $ok.before = time.fromIso("2026-03-01T00:00:00Z");
    testing.assertEqual(buildSearchCommand($ok), "SEARCH SINCE 31-Dec-2025 BEFORE 03-Mar-2026");
}

# --- LIST / STATUS parsing (pure helpers) -----------------------------------

func testParseListLine() {
    def mb as Folder init parseListLine("* LIST (\\HasNoChildren \\Marked) \"/\" \"INBOX\"", []);
    testing.assertEqual($mb.name, "INBOX");
    testing.assertEqual($mb.delimiter, "/");
    testing.assertEqual(len($mb.flags), 2);
    testing.assertEqual($mb.flags[0], "\\HasNoChildren");
    # A \Noselect parent with a NIL delimiter and an atom name.
    def nil as Folder init parseListLine("* LIST (\\Noselect) NIL Archive", []);
    testing.assertEqual($nil.name, "Archive");
    testing.assertEqual($nil.delimiter, "");
    testing.assertEqual($nil.flags[0], "\\Noselect");
}

func testParseList() {
    def resp as string init "* LIST (\\HasNoChildren) \"/\" \"INBOX\"\r\n" +
        "* LIST (\\HasChildren) \"/\" \"Archive\"\r\n* LIST " +
        "(\\HasNoChildren) \"/\" \"Archive/2024\"\r\nJEN OK LIST completed\r\n";
    def boxes as list of Folder init parseList(encoding.encode("utf-8", $resp));
    testing.assertEqual(len($boxes), 3);
    testing.assertEqual($boxes[0].name, "INBOX");
    testing.assertEqual($boxes[2].name, "Archive/2024");
}

func testParseStatus() {
    def s as Status init parseStatus("* STATUS \"INBOX\" (MESSAGES 231 RECENT 0 UNSEEN 5 UIDNEXT " +
        "4321 UIDVALIDITY 1)\r\nJEN OK STATUS completed\r\n");
    testing.assertEqual($s.messages, 231);
    testing.assertEqual($s.unseen, 5);
    testing.assertEqual($s.recent, 0);
    testing.assertEqual($s.uidnext, 4321);
    testing.assertEqual($s.uidvalidity, 1);
    # Items may arrive in any order; only requested keys set, the rest stay 0.
    def partial as Status init parseStatus("* STATUS \"Sent\" (UNSEEN 2 MESSAGES 40)\r\n" +
        "JEN OK done\r\n");
    testing.assertEqual($partial.messages, 40);
    testing.assertEqual($partial.unseen, 2);
    testing.assertEqual($partial.uidnext, 0);
}

# --- byte counts, literals and malformed replies ----------------------------

# fetchBody: the {N} is a BYTE count, so a multi-byte body must come back
# byte-exact, not over-read by (bytes - runes) into the trailing `)`/CRLF/tag.
# "HÉLLO" is 6 bytes / 5 runes -> marker {6}. (assertEqual, not assertContains.)
func testFetchBodyMultibyte() {
    testing.assertEqual(
        bodyOf("* 1 FETCH (UID 1 BODY[] \{6\}\r\nHÉLLO)\r\nJEN OK\r\n", 1),
        "HÉLLO");
    # An ASCII body still round-trips exactly.
    testing.assertEqual(
        bodyOf("* 1 FETCH (UID 1 BODY[] \{5\}\r\nplain)\r\nJEN OK\r\n", 1),
        "plain");
}

# parseStatus: a folder name containing a '(' must not be mistaken for the item
# list (the items are the trailing paren group).
func testParseStatusParenInName() {
    def s as Status init parseStatus("* STATUS \"My(Folder\" (MESSAGES 7 UNSEEN 2)\r\nJEN OK\r\n");
    testing.assertEqual($s.messages, 7);
    testing.assertEqual($s.unseen, 2);
}

# --- IDLE / server-push parsing (pure helpers) ------------------------------

# parseNotification turns an untagged push line into a typed Notification; a
# non-push line (tagged completion, "* SEARCH", anything else) is the empty
# sentinel. The live IDLE dialogue is Go-tested against the imap mock.
func testParseNotification() {
    def exists as Notification init parseNotification("* 5 EXISTS");
    testing.assertEqual($exists.kind, "exists");
    testing.assertEqual($exists.number, 5);
    def expunge as Notification init parseNotification("* 2 EXPUNGE");
    testing.assertEqual($expunge.kind, "expunge");
    testing.assertEqual($expunge.number, 2);
    def recent as Notification init parseNotification("* 3 RECENT");
    testing.assertEqual($recent.kind, "recent");
    testing.assertEqual($recent.number, 3);
    # A lower-case keyword still parses (kind is normalized to lower).
    testing.assertEqual(parseNotification("* 9 exists").kind, "exists");
}

# A line that is not a modeled push becomes the empty sentinel (kind "").
func testParseNotificationSentinel() {
    testing.assertEqual(parseNotification("JEN OK IDLE completed").kind, "");
    testing.assertEqual(parseNotification("* SEARCH 1 2 5").kind, "");
    testing.assertEqual(parseNotification("* 4 FETCH (FLAGS (\\Seen))").kind, "");
    def none as Notification init noNotification();
    testing.assertEqual($none.kind, "");
    testing.assertEqual($none.number, 0);
}

# isContinuation recognizes the "+ idling" (or bare "+") IDLE continuation.
func testIsContinuation() {
    testing.assertTrue(isContinuation("+ idling"));
    testing.assertTrue(isContinuation("+"));
    testing.assertTrue(isContinuation("+ OK still here"));
    testing.assertFalse(isContinuation("* 5 EXISTS"));
    testing.assertFalse(isContinuation("JEN OK completed"));
}

# hasCapability detects a whole-token capability, case-insensitively, in a
# CAPABILITY response (the gate supportsIdle uses).
func testHasCapability() {
    def resp as string init "* CAPABILITY IMAP4rev1 IDLE STARTTLS AUTH=PLAIN\r\n" +
        "JEN OK CAPABILITY completed\r\n";
    testing.assertTrue(hasCapability($resp, "IDLE"));
    testing.assertTrue(hasCapability($resp, "idle")); # case-insensitive
    testing.assertTrue(hasCapability($resp, "STARTTLS"));
    testing.assertFalse(hasCapability($resp, "MOVE"));
    # A capability name that is only a substring of a token does not match.
    testing.assertFalse(hasCapability($resp, "IDL"));
}

# A NO / BAD completion is an ImapError with the status, the response code and
# the text; another failure has none.
func testCompletionsAreImapErrors() {
    def e as ImapError init completionError(
        "a1 NO [AUTHENTICATIONFAILED] Invalid credentials",
        "a1");
    testing.assertEqual($e.kind, "imap");
    testing.assertEqual($e.status, "NO");
    testing.assertEqual($e.responseCode, "AUTHENTICATIONFAILED");
    testing.assertEqual($e.text, "Invalid credentials");
    testing.assertEqual($e.message, "a1 NO [AUTHENTICATIONFAILED] Invalid credentials");
    $e = completionError("a1 NO [TRYCREATE \"Archive\"] no such mailbox", "a1");
    testing.assertEqual($e.responseCode, "TRYCREATE");
    testing.assertEqual($e.text, "no such mailbox");
    $e = completionError("a1 BAD command unknown", "a1");
    testing.assertEqual($e.status, "BAD");
    testing.assertEqual($e.responseCode, "");
    testing.assertEqual($e.text, "command unknown");
    try {
        expectTaggedOK("a1 NO [OVERQUOTA] over quota", "a1");
        throw Error{kind: "missed", message: "a NO"};
    } catch (err) {
        testing.assertEqual($err.responseCode, "OVERQUOTA");
    }
    testing.assertEqual(imapError("x").status, "");
}

# A server that closes before the tagged completion is kind "closed", not an
# ImapError.
func testAPeerCloseIsClosed() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        net.writeBytes($conn, encoding.encode("utf-8", "* 1 FETCH (BODY[] \{10\}\r\nAB"));
        net.close($conn);
    };
    def c as net.Conn init net.connect(net.address($listener));
    try {
        readResponse(newSession($c), "A1", false);
        throw Error{kind: "missed", message: "a close mid-literal"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    task.wait($server);
    net.close($c);
    net.close($listener);
}

# scramFirstFor answers a base64 client-first with a base64 server-first whose
# nonce extends the client's (salt "salt", 4096 iterations).
func scramFirstFor(clientFirst as string) {
    def cf as string init encoding.decode(
        "utf-8",
        encoding.fromText("base64", strings.trim($clientFirst)));
    def nonce as string init $cf[strings.indexOf($cf, ",r=") + 3..];
    return encoding.toText(
        "base64",
        encoding.encode("utf-8", "r=" + $nonce + "srv,s=c2FsdA==,i=4096"));
}

# A tagged OK straight after the client-final skips the server-final: the
# server never proved it knows the password, so the session is refused.
func testScramWithoutServerFinalIsRefused() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        net.readBytes($conn, 512);
        net.writeBytes($conn, encoding.encode("utf-8", "+ \r\n"));
        def line as string init encoding.decode("utf-8", net.readBytes($conn, 512));
        net.writeBytes($conn, encoding.encode("utf-8", "+ " + scramFirstFor($line) + "\r\n"));
        net.readBytes($conn, 512);
        net.writeBytes($conn, encoding.encode("utf-8", TAG + " OK AUTHENTICATE completed\r\n"));
        net.readBytes($conn, 512);
        net.close($conn);
    };
    def c as net.Conn init net.connect(net.address($listener));
    def opts as Options init Options{
        host: "",
        port: 0,
        security: transport.Security.None,
        user: "u",
        pass: "p",
        auth: "scram-sha-256",
        allowInsecureAuth: true
    };
    try {
        scramAuth(newSession($c), $opts, "scram-sha-256");
        throw Error{kind: "missed", message: "a SCRAM success without server-final"};
    } catch (e) {
        testing.assertEqual($e.kind, "imap");
    }
    net.close($c);
    task.wait($server);
    net.close($listener);
}

# --- scripted dialogues ------------------------------------------------------

# clientLine reads one line the client sent, CRLF stripped ("" at EOF).
func clientLine(conn as net.Conn) {
    def parts as list of bytes init [];
    while (true) {
        def c as bytes init net.readBytes($conn, 1);
        if (len($c) == 0 or $c == encoding.encode("utf-8", "\n")) {
            break;
        }
        $parts[] = $c;
    }
    return strings.trim(encoding.decode("utf-8", binary.join($parts)));
}

# serveScript accepts one client and plays `script`: "<" reads one client line
# (collected into the result), "!close" hangs up, "!pause" waits 100 ms, "hex:"
# sends raw bytes, anything else is sent as is. At the end it waits for the
# client to hang up.
func serveScript(listener as net.Listener, script as list of string) {
    def conn as net.Conn init net.accept($listener);
    def got as list of string init [];
    for (def st in $script) {
        if ($st == "<") {
            $got[] = clientLine($conn);
        } elseif ($st == "!close") {
            net.close($conn);
            return $got;
        } elseif ($st == "!pause") {
            time.sleep(time.fromMilliseconds(100));
        } elseif (strings.startsWith($st, "hex:")) {
            net.writeBytes($conn, encoding.fromText("hex", $st[4..]));
        } else {
            net.writeBytes($conn, encoding.encode("utf-8", $st));
        }
    }
    try {
        net.readAll($conn);
    } catch (e) {
        testing.assertTrue(true);
    }
    net.close($conn);
    return $got;
}

# Dialogue is a scripted server and the session connected to it (LOGIN done).
def struct Dialogue {
    listener as net.Listener,
    server as task of list of string,
    session as Session
};

# dialogue starts a scripted server whose script follows the greeting and the
# LOGIN completion, and connects to it.
func dialogue(script as list of string) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def full as list of string init lists.concat(["* OK hi\r\n", "<", "JEN OK done\r\n"], $script);
    def server as task of list of string init spawn {
        return serveScript($listener, $full);
    };
    def port as int init convert.toInt(strings.split(net.address($listener), ":")[1]);
    def s as Session init connect(Options{
        host: "127.0.0.1",
        port: $port,
        security: transport.Security.None,
        user: "me",
        pass: "secret",
        auth: "login",
        allowInsecureAuth: true
    });
    return Dialogue{listener: $listener, server: $server, session: $s};
}

# finish hangs up and returns the client lines the server read.
func finish(d as Dialogue) {
    net.close($d.session.conn);
    def got as list of string init task.wait($d.server);
    net.close($d.listener);
    return $got;
}

# Two pushes in one read, and a push in the same read as "+ idling": none is
# lost (the 512-byte line reader dropped every byte after the first line).
func testIdleKeepsPushesReadTogether() {
    def d as Dialogue init dialogue([
        "<",
        "+ idling\r\n* 4 EXISTS\r\n",
        "!pause",
        "* 5 EXISTS\r\n* 1 RECENT\r\n"
    ]);
    idle($d.session);
    testing.assertEqual(pollNotification($d.session, 2000).number, 4);
    testing.assertEqual(pollNotification($d.session, 2000).number, 5);
    def r as Notification init pollNotification($d.session, 2000);
    testing.assertEqual($r.kind, "recent");
    testing.assertEqual($r.number, 1);
    finish($d);
}

# A push the server sends before "+ idling" is kept for the first poll.
func testIdleKeepsPushBeforeContinuation() {
    def d as Dialogue init dialogue(["<", "* 9 EXISTS\r\n+ idling\r\n"]);
    idle($d.session);
    testing.assertEqual(pollNotification($d.session, 2000).number, 9);
    finish($d);
}

# done() with a push and the tagged completion in one read returns at once
# (it waited 30 s, then threw a runtime slice error).
func testDoneReadsCompletionAfterPush() {
    def d as Dialogue init dialogue([
        "<",
        "+ idling\r\n",
        "<",
        "* 6 EXISTS\r\nJEN OK IDLE terminated\r\n"
    ]);
    idle($d.session);
    def start as time.Time init time.now();
    done($d.session);
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < timeBudget(5000));
    testing.assertEqual(finish($d)[2], "DONE");
}

# A response's completion and the next response's data in one read: the second
# command still gets its own data.
func testResponseLeavesTheRestBuffered() {
    def d as Dialogue init dialogue([
        "<",
        "* 3 EXISTS\r\nJEN OK selected\r\n* SEARCH 4 5\r\n",
        "<",
        "JEN OK searched\r\n"
    ]);
    testing.assertEqual(selectFolder($d.session, "INBOX"), 3);
    testing.assertEqual(search($d.session, criteria()), [4, 5]);
    finish($d);
}

# A peer that closes during IDLE is kind "closed", not an endless sentinel.
func idleOnClosed() {
    def d as Dialogue init dialogue(["<", "+ idling\r\n", "!close"]);
    idle($d.session);
    try {
        pollNotification($d.session, 2000);
    } catch (e) {
        net.close($d.listener);
        throw $e;
    }
}
func testIdleClosedPeerIsClosed() {
    testing.assertThrows("idleOnClosed", "closed");
}

# fetch / flags of a UID the server does not report throw instead of "".
func fetchUnknown() {
    def d as Dialogue init dialogue(["<", "JEN OK UID FETCH completed\r\n"]);
    try {
        fetch($d.session, 999);
    } catch (e) {
        finish($d);
        throw $e;
    }
}
func flagsUnknown() {
    def d as Dialogue init dialogue(["<", "* 1 FETCH (FLAGS (\\Seen))\r\nJEN OK done\r\n"]);
    try {
        flags($d.session, 999);
    } catch (e) {
        finish($d);
        throw $e;
    }
}
func testUnknownUidThrows() {
    testing.assertThrows("fetchUnknown", "imap");
    testing.assertThrows("flagsUnknown", "imap");
}

# flags() reads the FETCH carrying the UID, not an unsolicited one before it.
func testFlagsMatchTheUid() {
    def d as Dialogue init dialogue([
        "<",
        "* 1 FETCH (FLAGS (\\Seen \\Deleted))\r\n* 7 FETCH (UID 42 FLAGS (\\Flagged))\r\nJEN OK\r\n"
    ]);
    testing.assertEqual(flags($d.session, 42), "\\Flagged");
    finish($d);
}

# An 8-bit (Latin-1) body: fetchBytes returns it byte-exact, fetch throws an
# ImapError naming fetchBytes (not a runtime error).
func latin1Fetch() {
    def d as Dialogue init dialogue([
        "<",
        "* 1 FETCH (UID 1 BODY[] \{5\}\r\n",
        "hex:6162e96364",
        ")\r\nJEN OK\r\n"
    ]);
    try {
        fetch($d.session, 1);
    } catch (e) {
        finish($d);
        throw $e;
    }
}
func testEightBitBody() {
    def d as Dialogue init dialogue([
        "<",
        "* 1 FETCH (UID 1 BODY[] \{5\}\r\n",
        "hex:6162e96364",
        ")\r\nJEN OK\r\n"
    ]);
    testing.assertEqual(encoding.toText("hex", fetchBytes($d.session, 1)), "6162e96364");
    finish($d);
    testing.assertThrows("latin1Fetch", "imap");
}

# A LIST name sent as a literal is the literal's content (not its count, "7").
func testListLiteralName() {
    def d as Dialogue init dialogue([
        "<",
        "* LIST () \"/\" \{7\}\r\nfoo\"bar\r\n* LIST () \"/\" INBOX\r\nJEN OK\r\n"
    ]);
    def boxes as list of Folder init folders($d.session, "*");
    testing.assertEqual($boxes[0].name, "foo\"bar");
    testing.assertEqual($boxes[1].name, "INBOX");
    finish($d);
}
func malformedList() {
    parseListLine("* LIST garbage", []);
}
func missingStatus() {
    parseStatus("JEN OK STATUS completed\r\n");
}
func malformedStatus() {
    parseStatus("* STATUS INBOX (MESSAGES x)\r\nJEN OK\r\n");
}
func testListAndStatusStrict() {
    testing.assertThrows("malformedList", "imap");
    testing.assertThrows("missingStatus", "imap");
    testing.assertThrows("malformedStatus", "imap");
}

# CRAM-MD5 with an untagged CAPABILITY before the tagged OK (not read as the
# completion). CRAM never sends the password, so it needs no
# allowInsecureAuth over Security.None.
func testCramSkipsUntagged() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of string init spawn {
        return serveScript(
            $listener,
            [
                "* OK hi\r\n",
                "<",
                "+ PDE4OTYuNjk3MTcwOTUyQHBvc3RvZmZpY2UucmVzdG9uLm1jaS5uZXQ+\r\n",
                "<",
                "* CAPABILITY IMAP4rev1 IDLE\r\nJEN OK authenticated\r\n"
            ]);
    };
    def port as int init convert.toInt(strings.split(net.address($listener), ":")[1]);
    def s as Session init connect(Options{
        host: "127.0.0.1",
        port: $port,
        security: transport.Security.None,
        user: "me",
        pass: "secret",
        auth: "cram",
        allowInsecureAuth: false
    });
    net.close($s.conn);
    testing.assertEqual(task.wait($server)[0], "JEN AUTHENTICATE CRAM-MD5");
    net.close($listener);
}

# A peer closing mid-SASL is kind "closed" (not a runtime slice error).
func cramOnClosed() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of string init spawn {
        return serveScript($listener, ["* OK hi\r\n", "<", "!close"]);
    };
    def port as int init convert.toInt(strings.split(net.address($listener), ":")[1]);
    try {
        connect(Options{
            host: "127.0.0.1",
            port: $port,
            security: transport.Security.None,
            user: "me",
            pass: "secret",
            auth: "cram",
            allowInsecureAuth: true
        });
    } catch (e) {
        task.wait($server);
        net.close($listener);
        throw $e;
    }
}
func testSaslClosedPeerIsClosed() {
    testing.assertThrows("cramOnClosed", "closed");
}

# Over Security.None, no mechanism runs with another host unless
# allowInsecureAuth: the server sees no command at all. A loopback host needs no
# opt-in.
func plainAuth(mech as string, host as string) {
    def d as Dialogue init dialogue(["<", "JEN OK\r\n"]);
    def o as Options init Options{
        host: $host,
        port: 143,
        security: transport.Security.None,
        user: "me",
        pass: "secret",
        auth: $mech,
        allowInsecureAuth: false
    };
    try {
        authenticate($d.session, $o);
    } catch (e) {
        testing.assertEqual(finish($d)[1], "");
        throw $e;
    }
    testing.assertTrue(strings.startsWith(finish($d)[1], "JEN "));
}
func testPlaintextAuthRefused() {
    for (def host in ["mail.example.org", "127.0.0.1.example.org", "192.0.2.1", "::2"]) {
        testing.assertThrowsArgs("plainAuth", ["login", $host], "imap");
    }
    for (def mech in AUTH_MECHS) {
        testing.assertThrowsArgs("plainAuth", [$mech, "192.0.2.1"], "imap");
    }
    for (def host in ["127.0.0.1", "127.8.9.10", "::1", "[::1]", "localhost"]) {
        plainAuth("login", $host);
    }
}

# auth defaults to "login"; "" or an unknown mechanism is refused before
# connecting.
func authUnknown(mech as string) {
    def o as Options;
    $o.host = "127.0.0.1";
    $o.port = 1;
    $o.auth = $mech;
    connect($o);
}
func testAuthDefault() {
    def o as Options;
    testing.assertEqual($o.auth, "login");
    testing.assertThrowsArgs("authUnknown", [""], "imap");
    testing.assertThrowsArgs("authUnknown", ["plain"], "imap");
}

# Bytes behind the STARTTLS reply are refused (they would be read as if they
# had come over TLS).
func starttlsInjection() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of string init spawn {
        return serveScript($listener, ["* OK hi\r\n", "<", "JEN OK begin TLS\r\n* injected\r\n"]);
    };
    def port as int init convert.toInt(strings.split(net.address($listener), ":")[1]);
    try {
        connect(Options{
            host: "127.0.0.1",
            port: $port,
            security: transport.Security.Starttls,
            user: "me",
            pass: "secret",
            auth: "login",
            allowInsecureAuth: false
        });
    } catch (e) {
        task.wait($server);
        net.close($listener);
        throw $e;
    }
}
func testStarttlsInjectionRefused() {
    testing.assertThrows("starttlsInjection", "imap");
}

# APPEND skips any number of untagged lines before "+", and a tagged OK before
# the literal is an error (not read as success).
func testAppendSkipsUntagged() {
    def script as list of string init ["<"];
    for (def i in 0..40) {
        $script[] = "* {$i} EXISTS\r\n";
    }
    $script[] = "+ go ahead\r\n";
    $script[] = "<";
    $script[] = "JEN OK APPEND completed\r\n";
    def d as Dialogue init dialogue($script);
    append($d.session, "Sent", "hi");
    def got as list of string init finish($d);
    testing.assertEqual($got[2], "hi");
}
func appendOkEarly() {
    def d as Dialogue init dialogue(["<", "JEN OK APPEND completed\r\n"]);
    try {
        append($d.session, "Sent", "hi");
    } catch (e) {
        finish($d);
        throw $e;
    }
}
func testAppendOkBeforeLiteralIsError() {
    testing.assertThrows("appendOkEarly", "imap");
}

# appendFlagged sends the flag list before the literal's byte count.
func testAppendFlaggedSendsFlags() {
    def d as Dialogue init dialogue(["<", "+ go ahead\r\n", "<", "JEN OK APPEND completed\r\n"]);
    appendFlagged($d.session, "Drafts", "hi", "\\Draft \\Seen");
    def got as list of string init finish($d);
    testing.assertEqual($got[1], "JEN APPEND \"Drafts\" (\\Draft \\Seen) " + '{2}');
    testing.assertEqual($got[2], "hi");
}

# appendWith was removed in 0.30.0: calling it is an error.
func testRemovedAppendWith() {
    def msg as string init "defined";
    try {
        testing.assertThrowsArgs("appendWith", [], "imap");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "function \"appendWith\" is not defined");
}

# fetchAll closes the socket when a step after connect fails (a NO to SELECT):
# the server sees the client hang up instead of waiting for its timeout.
func testFetchAllClosesOnFailure() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of string init spawn {
        def conn as net.Conn init net.accept($listener);
        net.writeBytes($conn, encoding.encode("utf-8", "* OK hi\r\n"));
        clientLine($conn);
        net.writeBytes($conn, encoding.encode("utf-8", "JEN OK done\r\n"));
        clientLine($conn);
        net.writeBytes($conn, encoding.encode("utf-8", "JEN NO [NONEXISTENT] no such folder\r\n"));
        net.setReadDeadline($conn, 3000);
        def seen as string init "closed";
        try {
            net.readAll($conn);
        } catch (e) {
            $seen = $e.kind;
        }
        net.close($conn);
        return $seen;
    };
    def port as int init convert.toInt(strings.split(net.address($listener), ":")[1]);
    def kind as string init "";
    try {
        fetchAll(
            Options{
                host: "127.0.0.1",
                port: $port,
                security: transport.Security.None,
                user: "me",
                pass: "secret",
                auth: "login",
                allowInsecureAuth: true
            },
            "Nope");
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "imap");
    testing.assertEqual(task.wait($server), "closed");
    net.close($listener);
}

# A server that sends the APPEND continuation and then stops reading: the
# literal write fills the socket buffers and throws kind "timeout" instead of
# blocking forever, and the connection is closed.
func testStalledAppendTimesOut() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def release as channel of bool init channel.make(1);
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        clientLine($conn);
        net.writeBytes($conn, encoding.encode("utf-8", "+ go ahead\r\n"));
        channel.recv($release);
        net.close($conn);
        return null;
    };
    def s as Session init newSession(net.connect(net.address($listener)));
    $s.timeoutMs = 500;
    def kind as string init "none";
    try {
        appendLiteral($s, "Sent", "", strings.replicate("x", 33554432));
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "timeout");
    $kind = "none";
    try {
        net.writeBytes($s.conn, CRLF);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "closed");
    channel.send($release, true);
    task.wait($server);
    net.close($listener);
}

# Numbers past int64 in a response are an ImapError (a literal count past the
# response cap is kind "limit"), not kind "convert".
func hugeExists() {
    parseExists("* 99999999999999999999 EXISTS\r\nJEN OK\r\n");
}
func hugeSearch() {
    parseSearch("* SEARCH 1 99999999999999999999\r\nJEN OK\r\n");
}
func hugeStatus() {
    parseStatus("* STATUS INBOX (MESSAGES 99999999999999999999)\r\nJEN OK\r\n");
}
func hugePush() {
    parseNotification("* 99999999999999999999 EXISTS");
}
func hugeLiteral() {
    literalLength('* 1 FETCH (BODY[] {99999999999999999999}');
}
func testHugeNumbersAreImapErrors() {
    testing.assertThrows("hugeExists", "imap");
    testing.assertThrows("hugeSearch", "imap");
    testing.assertThrows("hugeStatus", "imap");
    testing.assertThrows("hugePush", "imap");
    testing.assertThrows("hugeLiteral", "limit");
    testing.assertEqual(parseExists("* 999999999999999999 EXISTS\r\n"), 999999999999999999);
}

# Mailbox names go out in modified UTF-7 (RFC 3501 5.1.3) and LIST names are
# decoded from it; they went out as raw UTF-8 in a quoted string, which RFC
# 3501 does not allow. The RFC's own example round-trips.
func testModifiedUtf7() {
    testing.assertEqual(encodeMailbox("Entwürfe"), "Entw&APw-rfe");
    testing.assertEqual(encodeMailbox("A & B"), "A &- B");
    testing.assertEqual(encodeMailbox("INBOX"), "INBOX");
    def jp as string init "~peter/mail/台北/日本語";
    testing.assertEqual(encodeMailbox($jp), "~peter/mail/&U,BTFw-/&ZeVnLIqe-");
    testing.assertEqual(decodeMailbox("~peter/mail/&U,BTFw-/&ZeVnLIqe-"), $jp);
    testing.assertEqual(decodeMailbox("A &- B"), "A & B");
    testing.assertEqual(decodeMailbox(encodeMailbox("\U0001F600 x")), "\U0001F600 x");
    testing.assertThrows("mutf7Unterminated", "imap");
    testing.assertThrows("mutf7Ascii", "imap");
    testing.assertThrows("mutf7Raw8bit", "imap");
}
func mutf7Unterminated() {
    decodeMailbox("&Jjo");
}
func mutf7Ascii() {
    decodeMailbox("&AGE-");
}
func mutf7Raw8bit() {
    decodeMailbox("Entwürfe");
}

# SELECT / CREATE send the encoded name; LIST hands back the decoded one.
func testMailboxNamesOnTheWire() {
    def d as Dialogue init dialogue([
        "<",
        "* 0 EXISTS\r\nJEN OK\r\n",
        "<",
        "JEN OK\r\n",
        "<",
        "* LIST () \"/\" \"Entw&APw-rfe\"\r\nJEN OK\r\n"
    ]);
    selectFolder($d.session, "Entwürfe");
    createFolder($d.session, "A & B");
    testing.assertEqual(folders($d.session, "*")[0].name, "Entwürfe");
    def got as list of string init finish($d);
    testing.assertEqual($got[1], "JEN SELECT \"Entw&APw-rfe\"");
    testing.assertEqual($got[2], "JEN CREATE \"A &- B\"");
}

# A non-ASCII search value is sent as a UTF-8 literal under CHARSET UTF-8,
# after the server's continuation.
func testSearchNonAsciiIsLiteral() {
    def d as Dialogue init dialogue(["<", "+ go ahead\r\n", "<", "* SEARCH 3\r\nJEN OK\r\n"]);
    def c as Criteria init criteria();
    $c.subject = "Grüße";
    $c.from = "bob";
    testing.assertEqual(search($d.session, $c), [3]);
    def got as list of string init finish($d);
    testing.assertEqual($got[1], "JEN UID SEARCH CHARSET UTF-8 SUBJECT \{7\}");
    testing.assertEqual($got[2], "Grüße FROM \"bob\"");
    testing.assertEqual(buildSearchCommand(criteria()), "SEARCH ALL");
}

# LOGIN with a non-ASCII password is refused before anything is sent: a quoted
# string cannot carry it.
func loginNonAscii() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of string init spawn {
        return serveScript($listener, ["* OK hi\r\n"]);
    };
    def port as int init convert.toInt(strings.split(net.address($listener), ":")[1]);
    try {
        connect(Options{
            host: "127.0.0.1",
            port: $port,
            security: transport.Security.None,
            user: "me",
            pass: "geheïm",
            auth: "login",
            allowInsecureAuth: true
        });
    } catch (e) {
        testing.assertEqual(len(task.wait($server)), 0);
        net.close($listener);
        throw $e;
    }
}
func testLoginNonAsciiRefused() {
    testing.assertThrows("loginNonAscii", "imap");
}

# A 4 MB response reads in linear time (appending each chunk to the read
# buffer one byte per interpreter step takes 4.7 s of 6 s on a 2.7 MB
# response).
func testLargeResponseIsLinear() {
    def line as string init "* OK [ALERT] " + strings.replicate("x", 3986) + "\r\n";
    def big as string init strings.replicate($line, 1000) + "JEN OK\r\n";
    def d as Dialogue init dialogue(["<", $big, "* SEARCH 1 2\r\n", $big]);
    def start as time.Time init time.now();
    testing.assertEqual(len(commandRaw($d.session, "NOOP")), len($big));
    testing.assertEqual(readLineFrom($d.session, false).line, "* SEARCH 1 2");
    for (def i in 0..1000) {
        readLineFrom($d.session, false);
    }
    def ms as int init time.milliseconds(time.sub(time.now(), $start));
    finish($d);
    testing.assertTrue($ms < timeBudget(2500));
}

# timeBudget stretches a wall-clock upper bound by $JENNIFER_TEST_SLOWDOWN (a
# number >= 1, default 1; CI sets it on its slow jobs and the release
# workflow's QEMU rows). Any other value fails the test. Lower bounds are never
# stretched.
func timeBudget(ms as int) as int {
    def name as string init "JENNIFER_TEST_SLOWDOWN";
    def v as string init os.getEnv($name);
    if ($v == "") {
        return $ms;
    }
    def f as float init 0.0;
    try {
        $f = convert.toFloat($v);
    } catch (e) {
        if ($e.kind != "convert") {
            throw $e;
        }
    }
    testing.assertEqual("{$name}={$v} is >= 1: {$f >= 1.0}", "{$name}={$v} is >= 1: true");
    return math.ceil($ms * $f);
}

# A port outside 1-65535 is refused as "imap" before any connection is
# attempted (127.0.0.1:0 would otherwise fail in net as "net").
func connectWithPort(port as int) {
    def o as Options;
    $o.host = "127.0.0.1";
    $o.port = $port;
    connect($o);
}
func testPortRange() {
    for (def p in [0, -1, 65536]) {
        testing.assertThrowsArgs("connectWithPort", [$p], "imap");
    }
}

# --- a failed read closes the connection ------------------------------------

# kindOf returns the kind `call` throws, "none" when it does not.
func kindOf(call as func()) {
    try {
        $call();
    } catch (e) {
        return $e.kind;
    }
    return "none";
}

# After a failed read the rest of the reply is still to come, so the connection
# is closed: the next command never takes bytes of the old reply (a message its
# sender wrote, a late completion) as its own.
func testFailedReadClosesTheSession() {
    def forged as string init "* 1 FETCH (UID 2 BODY[] \{3\}\r\nbad)\r\nJEN OK\r\n";
    # A literal over the cap.
    def d as Dialogue init dialogue(["<", "* 1 FETCH (UID 1 BODY[] \{100\}\r\n" + $forged]);
    $d.session.maxBytes = 64;
    def s as Session init $d.session;
    testing.assertEqual(kindOf(func() {
        fetchBytes($s, 1);
    }), "limit");
    testing.assertEqual(kindOf(func() {
        fetchBytes($s, 2);
    }), "closed");
    finish($d);
    # A reply that comes too late.
    $d = dialogue(["<"]);
    $d.session.timeoutMs = 50;
    $s = $d.session;
    testing.assertEqual(kindOf(func() {
        copy($s, 1, "Archive");
    }), "timeout");
    testing.assertEqual(kindOf(func() {
        copy($s, 1, "Archive");
    }), "closed");
    finish($d);
    # A line that is not UTF-8, and one that is no answer to an APPEND.
    $d = dialogue(["<", "hex:2a20ff0d0a", $forged]);
    $s = $d.session;
    testing.assertEqual(kindOf(func() {
        fetchBytes($s, 1);
    }), "imap");
    testing.assertEqual(kindOf(func() {
        fetchBytes($s, 2);
    }), "closed");
    finish($d);
    $d = dialogue(["<", "what\r\n" + $forged]);
    $s = $d.session;
    testing.assertEqual(kindOf(func() {
        append($s, "Sent", "x");
    }), "imap");
    testing.assertEqual(kindOf(func() {
        fetchBytes($s, 2);
    }), "closed");
    finish($d);
}

# A NO leaves the session usable; logout ends it, and a second one does
# nothing.
func testSecondLogout() {
    def d as Dialogue init dialogue(["<", "JEN NO gone\r\n", "<", "* BYE\r\nJEN OK\r\n"]);
    def s as Session init $d.session;
    testing.assertEqual(kindOf(func() {
        copy($s, 1, "Archive");
    }), "imap");
    logout($s);
    logout($s);
    finish($d);
}

# A cancelled push loop leaves the session idling, so `done` and the next
# command work.
func testCancelledReceiveKeepsTheSession() {
    def d as Dialogue init dialogue(["<", "+ idling\r\n", "<", "JEN OK\r\n", "<", "JEN OK\r\n"]);
    def s as Session init $d.session;
    idle($s);
    def reader as task of string init spawn {
        try {
            receiveNotification($s);
        } catch (e) {
            return $e.kind;
        }
        return "none";
    };
    time.sleep(time.fromMilliseconds(50));
    task.cancel($reader);
    kindOf(func() {
        task.wait($reader);
    });
    done($s);
    expunge($s);
    testing.assertEqual(finish($d)[2..4], ["DONE", "JEN EXPUNGE"]);
}

# A poll with 0 checks once, for a push that is there and for none; a negative
# wait is refused.
func testPollOnce() {
    def d as Dialogue init dialogue(["<", "+ idling\r\n* 3 EXISTS\r\n"]);
    def s as Session init $d.session;
    idle($s);
    testing.assertEqual(pollNotification($s, 0).number, 3);
    testing.assertEqual(pollNotification($s, 0).kind, "");
    testing.assertEqual(kindOf(func() {
        pollNotification($s, -1);
    }), "imap");
    finish($d);
}

# LIMIT: an empty literal costs 5 bytes, so their number is capped.
func testLiteralsCap() {
    def many as string init "* LIST" + strings.replicate(" \{0\}\r\n", MAX_LITERALS + 1);
    def d as Dialogue init dialogue(["<", $many + "\r\nJEN OK\r\n"]);
    def s as Session init $d.session;
    testing.assertEqual(kindOf(func() {
        commandRaw($s, "NOOP");
    }), "limit");
    finish($d);
}

# LIMIT: so are the lines, which nothing else bounds.
func testLinesCap() {
    capCount(MAX_LINES, MAX_LINES, "lines");
    testing.assertEqual(kindOf(func() {
        capCount(MAX_LINES + 1, MAX_LINES, "lines");
    }), "limit");
}

# Only the wanted untagged responses are kept, and the literal of another one is
# still skipped as data.
func testUntaggedWanted() {
    def raw as bytes init encoding.encode(
        "utf-8",
        "* 1\r\n* LIST () \"/\" \{12\}\r\n* 1 FETCH (\r\n\r\n" +
            "* 2 fetch (UID 7 BODY[] \{2\}\r\nhi)\r\n" +
            "JEN OK\r\n");
    def got as list of Untagged init untaggedResponses($raw, FETCH_LINE);
    testing.assertEqual(len($got), 1);
    testing.assertEqual($got[0].literals, [encoding.encode("utf-8", "hi")]);
    testing.assertEqual(len(untaggedResponses($raw, LIST_LINE)), 1);
}

# A flag that is no atom could close the list and add arguments to the command.
func testFlagList() {
    testing.assertEqual(flagList("\\Seen $cl_1 a]b"), "(\\Seen $cl_1 a]b)");
    testing.assertEqual(flagList(""), "()");
    def zero as Session;
    for (def bad in [
        "x) \"01-Jan-2020 00:00:00 +0000\"",
        "a(b",
        "a\\b",
        "\\",
        'a{3}',
        "\\*",
        "a%",
        "a\"",
        "a  b",
        " a",
        "a\r\nb",
        "\u00e9"
    ]) {
        testing.assertThrowsArgs("flagList", [$bad], "imap");
        testing.assertEqual(kindOf(func() {
            addFlags($zero, 1, $bad);
        }), "imap");
        testing.assertEqual(kindOf(func() {
            appendFlagged($zero, "Sent", "m", $bad);
        }), "imap");
    }
}

# --- mail that is not UTF-8 -------------------------------------------------

# fetchMessage decodes an 8bit body from its bytes.
func testFetchMessageEightBit() {
    def head as string init "Content-Type: text/plain; charset=iso-8859-1\r\n\r\n";
    def d as Dialogue init dialogue([
        "<",
        "* 1 FETCH (UID 1 BODY[] \{{len($head) + 4}\}\r\n" + $head,
        "hex:636166e9",
        ")\r\nJEN OK\r\n"
    ]);
    testing.assertEqual(fetchMessage($d.session, 1).body, "café");
    finish($d);
}

# A message with a raw 8-bit or malformed header does not fail the search.
func testSearchPastBadHeaders() {
    def d as Dialogue init dialogue([
        "<",
        "* SEARCH 1 2 3\r\nJEN OK\r\n",
        "<",
        "* 1 FETCH (UID 1 BODY[HEADER.FIELDS (SUBJECT FROM)] \{14\}\r\nSubject: hi ",
        "hex:e9",
        ")\r\nJEN OK\r\n",
        "<",
        "* 2 FETCH (UID 2 BODY[HEADER.FIELDS (SUBJECT FROM)] \{12\}\r\nno colon hi\n)\r\n" +
            "JEN OK\r\n",
        "<",
        "* 3 FETCH (UID 3 BODY[HEADER.FIELDS (SUBJECT FROM)] \{11\}\r\nSubject: hi)\r\nJEN OK\r\n"
    ]);
    def c as Criteria init criteria();
    $c.subjectRegex = "^hi";
    testing.assertEqual(search($d.session, $c), [1, 3]);
    finish($d);
}

# --- options and fetchAll ---------------------------------------------------

func mailboxServer(listener as net.Listener) {
    return serveScript(
        $listener,
        [
            "* OK hi\r\n",
            "<",
            "JEN OK\r\n",
            "<",
            "* 2 EXISTS\r\nJEN OK\r\n",
            "<",
            "* SEARCH 1 2\r\nJEN OK\r\n",
            "<",
            "* 1 FETCH (UID 1 BODY[] \{3\}\r\none)\r\nJEN OK\r\n",
            "<",
            "* 2 FETCH (UID 2 BODY[] \{3\}\r\n",
            "hex:74e974",
            ")\r\nJEN OK\r\n",
            "<",
            "JEN BAD no\r\n"
        ]);
}
func loopbackOptions(listener as net.Listener) {
    return Options{
        host: "127.0.0.1",
        port: convert.toInt(strings.split(net.address($listener), ":")[1]),
        security: transport.Security.None,
        user: "me",
        pass: "secret",
        allowInsecureAuth: false
    };
}
# fetchAllBytes takes a message in any charset, and a failed LOGOUT does not
# lose the messages; fetchAll refuses the one that is no text; the total is
# capped.
func testFetchAllBytes() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def o as Options init loopbackOptions($listener);
    def server as task of list of string init spawn {
        return mailboxServer($listener);
    };
    def all as list of bytes init fetchAllBytes($o, "INBOX");
    testing.assertEqual(encoding.toText("hex", $all[1]), "74e974");
    task.wait($server);
    $server = spawn {
        return mailboxServer($listener);
    };
    testing.assertEqual(kindOf(func() {
        fetchAll($o, "INBOX");
    }), "imap");
    task.discard($server);
    $o.maxTotalBytes = 5;
    $server = spawn {
        return mailboxServer($listener);
    };
    testing.assertEqual(kindOf(func() {
        fetchAllBytes($o, "INBOX");
    }), "limit");
    task.discard($server);
    net.close($listener);
}

# Bad option values are refused as "imap" before connecting.
func testOptionsRefused() {
    def good as Options init Options{
        host: "127.0.0.1",
        port: 1,
        security: transport.Security.None,
        user: "me",
        pass: "p",
        allowInsecureAuth: false
    };
    for (def host in ["", "a:b:c:g", "[::1", "a b"]) {
        def o as Options init $good;
        $o.host = $host;
        testing.assertEqual($host + kindOf(func() {
            connect($o);
        }), $host + "imap");
    }
    def o as Options init $good;
    $o.timeoutMs = -1;
    testing.assertEqual(kindOf(func() {
        connect($o);
    }), "imap");
    $o = $good;
    $o.maxBytes = -1;
    testing.assertEqual(kindOf(func() {
        connect($o);
    }), "imap");
}
# A bare or bracketed IPv6 literal is a host; math.MAX_INT is no timeout.
func testAddressAndTimeout() {
    testing.assertEqual(hostPort("::1", 143), "[::1]:143");
    testing.assertEqual(hostPort("[fe80::1%eth0]", 143), "[fe80::1%eth0]:143");
    testing.assertEqual(hostPort("bücher.example", 143), "xn--bcher-kva.example:143");
    testing.assertEqual(waitMs(0), 30000);
    testing.assertEqual(waitMs(math.MAX_INT), 0);
}
