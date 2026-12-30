# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# smtp_test.j - white-box tests for smtp.j's pure protocol helpers. Run with:
#
#     jennifer test modules/smtp_test.j
#
# The overlay splices smtp.j in front of this file, so the tests reach its
# private helpers (parseCode, finalCode, authPlain, dotStuff, crlf,
# clientName) by bare identifier. The networked `send` path is not covered
# here (it needs a live server); it is verified end to end against a local
# SMTP daemon, outside the offline suite.
use testing;
use task;
use encoding;
use time;
use binary;
use channel;
use strings;
use os;
use convert;
use math;

func testParseCode() {
    testing.assertEqual(parseCode("250 OK"), 250);
    testing.assertEqual(parseCode("354 Go ahead"), 354);
    testing.assertEqual(parseCode("ab"), 0); # too short
}

# replyFinalCode is finalCode over the complete lines of a text, as scanReply
# goes through them.
func replyFinalCode(text as string) {
    def lines as list of string init strings.split($text, "\n");
    for (def line in $lines[..len($lines) - 1]) {
        def code as int init finalCode(stripCR($line));
        if ($code >= 0) {
            return $code;
        }
    }
    return -1;
}

func testReplyFinalCodeSingleLine() {
    testing.assertEqual(replyFinalCode("220 mail.example.com ready\r\n"), 220);
    testing.assertEqual(replyFinalCode("354 End data with <CR><LF>.<CR><LF>\r\n"), 354);
}

func testReplyFinalCodeMultiLine() {
    # Continuation lines use "250-"; only the final "250 " completes the reply.
    def r as string init "250-mail.example.com\r\n250-PIPELINING\r\n250 STARTTLS\r\n";
    testing.assertEqual(replyFinalCode($r), 250);
}

func testReplyFinalCodeIncomplete() {
    # Only a continuation line so far.
    testing.assertEqual(replyFinalCode("250-mail.example.com\r\n"), -1);
    testing.assertEqual(replyFinalCode(""), -1);
    testing.assertEqual(replyFinalCode("220 partial with no newline yet"), -1);
}

func testDotStuff() {
    testing.assertEqual(dotStuff(".leading"), "..leading");
    testing.assertEqual(dotStuff("normal\r\n.dot line\r\nend"), "normal\r\n..dot line\r\nend");
    testing.assertEqual(dotStuff("no dots here"), "no dots here");
}

func testCrlf() {
    testing.assertEqual(crlf("a\nb"), "a\r\nb");
    testing.assertEqual(crlf("a\r\nb"), "a\r\nb");
}

func testAsciiEnvelopeIdnDomain() {
    # An IDN domain is Punycode-encoded; the ASCII local part is kept.
    testing.assertEqual(asciiEnvelope("me@münchen.de"), "me@xn--mnchen-3ya.de");
    testing.assertEqual(asciiEnvelope("ok@example.com"), "ok@example.com");
}

func testAsciiEnvelopeRejectsNonAsciiLocal() {
    testing.assertThrows("idnLocal", "smtp");
}
func idnLocal() {
    return asciiEnvelope("kü@example.com");
}

func emptyClientName() {
    def o as Options;
    $o.clientName = "";
    clientName($o);
}

# clientName defaults to "localhost"; an explicit "" is refused.
func testClientNameDefault() {
    def bare as Options;
    testing.assertEqual(clientName($bare), "localhost");
    testing.assertThrows("emptyClientName", "smtp");
    def named as Options init Options{
        host: "h",
        port: 25,
        security: transport.Security.None,
        clientName: "me.example",
        user: "",
        pass: "",
        auth: "plain",
        allowInsecureAuth: false
    };
    testing.assertEqual(clientName($named), "me.example");
}

# A port outside 1-65535 is refused as "smtp" before any connection is
# attempted (127.0.0.1:0 would otherwise fail in net as "net").
func openWithPort(port as int) {
    def o as Options;
    $o.host = "127.0.0.1";
    $o.port = $port;
    open($o);
}
func testPortRange() {
    for (def p in [0, -1, 65536]) {
        testing.assertThrowsArgs("openWithPort", [$p], "smtp");
    }
}

# ---- CRLF / control-character injection in addresses + EHLO name ----

func injectAddress() {
    asciiEnvelope("alice@example.com\r\nRCPT TO:<evil@x>");
}
func injectHelper() {
    rejectControl("host\r\nDATA", "test");
}

func testEnvelopeRejectsCrlf() {
    testing.assertThrows("injectAddress", "smtp");
}
func testRejectControlHelper() {
    testing.assertThrows("injectHelper", "smtp");
}
func testCleanEnvelopeAccepted() {
    testing.assertEqual(asciiEnvelope("alice@example.com"), "alice@example.com");
}

# ---- hardening: STARTTLS advertise, envelope validation, cleartext auth ----

func testEhloAdvertisesStartTls() {
    def caps as string init "250-mail.example.com\n250-STARTTLS\n250 AUTH PLAIN LOGIN";
    testing.assertTrue(ehloAdvertises($caps, "STARTTLS"));
    testing.assertTrue(ehloAdvertises($caps, "starttls"));
    testing.assertTrue(ehloAdvertises($caps, "AUTH"));
    testing.assertFalse(ehloAdvertises($caps, "PIPELINING"));
}

func testEhloStartTlsAbsent() {
    def caps as string init "250-mail.example.com\n250 AUTH PLAIN";
    testing.assertFalse(ehloAdvertises($caps, "STARTTLS"));
}

func testEnvelopeRejectsMissingAt() {
    testing.assertThrows("envNoAt", "smtp");
}
func envNoAt() {
    asciiEnvelope("nobody");
}

func testEnvelopeRejectsEmptyLocal() {
    testing.assertThrows("envEmptyLocal", "smtp");
}
func envEmptyLocal() {
    asciiEnvelope("@example.com");
}

func testEnvelopeRejectsEmptyDomain() {
    testing.assertThrows("envEmptyDomain", "smtp");
}
func envEmptyDomain() {
    asciiEnvelope("alice@");
}

func testAuthRefusedOverCleartext() {
    testing.assertThrows("cleartextAuth", "smtp");
}
func cleartextAuth() {
    def o as Options;
    $o.security = transport.Security.None;
    $o.user = "me@example.com";
    $o.pass = "secret";
    $o.auth = "plain";
    # allowInsecureAuth defaults false; the refusal must throw before any I/O.
    authenticate(Session{conn: net.Conn{id: -1}, open: true}, $o, "");
}

func testAuthForcedSkipsCleartextRefusal() {
    def o as Options;
    $o.security = transport.Security.None;
    $o.user = "me@example.com";
    $o.pass = "secret";
    $o.auth = "plain";
    $o.allowInsecureAuth = true;
    def refused as bool init false;
    try {
        authenticate(Session{conn: net.Conn{id: -1}, open: true}, $o, "");
    } catch (e) {
        # Still fails on the invalid conn, but NOT with the cleartext refusal.
        $refused = strings.contains($e.message, "refusing to send SASL");
    }
    testing.assertFalse($refused);
}

# sendOn on a closed session fails fast (before touching the wire).
func sendOnClosed() {
    def s as Session init Session{conn: net.Conn{id: -1}, open: false};
    sendOn($s, "from@example.com", ["to@example.com"], "hi");
}

func testSendOnClosedSessionThrows() {
    testing.assertThrows("sendOnClosed", "smtp");
}

# A bare CR or LF before "." cannot end DATA early on a lenient server: every
# line ending becomes CRLF and the "." line is stuffed.
func testSmugglingNormalized() {
    testing.assertEqual(dotStuff(crlf("a\r.\rb")), "a\r\n..\r\nb");
    testing.assertEqual(dotStuff(crlf("a\n.\r\nb")), "a\r\n..\r\nb");
}

# A rejected command is an SmtpError with the reply code, the enhanced status
# code, the command, and whether it is temporary; a local check has code 0.
func testRejectionsAreSmtpErrors() {
    try {
        fail(Reply{code: 550, text: "550 5.1.1 <x@example.com>: User unknown\r\n"}, "RCPT TO");
        throw Error{kind: "missed", message: "a 550"};
    } catch (e) {
        testing.assertEqual($e.kind, "smtp");
        testing.assertEqual($e.code, 550);
        testing.assertEqual($e.enhancedCode, "5.1.1");
        testing.assertEqual($e.command, "RCPT TO");
        testing.assertFalse($e.temporary);
        testing.assertEqual($e.message, "RCPT TO: 550 550 5.1.1 <x@example.com>: User unknown");
    }
    try {
        fail(Reply{code: 451, text: "451-Greylisted\r\n451 4.7.1 try again later\r\n"}, "DATA");
        throw Error{kind: "missed", message: "a 451"};
    } catch (e) {
        testing.assertEqual($e.code, 451);
        testing.assertEqual($e.enhancedCode, "4.7.1");
        testing.assertTrue($e.temporary);
        testing.assertEqual($e.message, "DATA: 451 451-Greylisted 451 4.7.1 try again later");
        testing.assertEqual($e.text, "451-Greylisted\r\n451 4.7.1 try again later");
    }
    try {
        fail(Reply{code: 554, text: "554 no thanks\r\n"}, "MAIL FROM");
        throw Error{kind: "missed", message: "a 554"};
    } catch (e) {
        testing.assertEqual($e.enhancedCode, "");
    }
    testing.assertThrows("controlInAddress", "smtp");
}

# The server's text reaches the message on one line, cut, without a terminal
# escape; the text field keeps it.
func testServerTextIsMadePlain() {
    def raw as string init "550 \u001b[2J\u202eno" + strings.replicate("x", 2000);
    try {
        fail(Reply{code: 550, text: $raw}, "RCPT TO");
        throw Error{kind: "missed", message: "a 550"};
    } catch (e) {
        testing.assertTrue(strings.startsWith($e.message, "RCPT TO: 550 550 ?[2J?nox"));
        testing.assertTrue(len($e.message) < 600);
        testing.assertEqual($e.text, $raw);
    }
}

# A long reply of short lines is read in linear time.
func testLongReplyIsLinear() {
    def start as time.Time init time.now();
    def text as string init strings.replicate("250-x\r\n", 30000) + "250 ok\r\n";
    def r as Reply init readReplyFrom([encoding.encode("utf-8", $text)]);
    testing.assertEqual($r.code, 250);
    testing.assertEqual($r.text, $text);
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < timeBudget(5000));
}

func controlInAddress() {
    rejectControl("a\nb@example.com", "address");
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

# A 235 straight after the client-final skips the server-final: the server
# never proved it knows the password, so the session is refused.
func testScramWithoutServerFinalIsRefused() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        def line as string init encoding.decode("utf-8", net.readBytes($conn, 512));
        def parts as list of string init strings.split(strings.trim($line), " ");
        net.writeBytes($conn, encoding.encode("utf-8", "334 " + scramFirstFor($parts[2]) + "\r\n"));
        net.readBytes($conn, 512);
        net.writeBytes($conn, encoding.encode("utf-8", "235 2.7.0 accepted\r\n"));
        net.readBytes($conn, 512);
        net.close($conn);
    };
    def c as net.Conn init net.connect(net.address($listener));
    def opts as Options init Options{
        host: "",
        port: 0,
        security: transport.Security.None,
        clientName: "localhost",
        user: "u",
        pass: "p",
        auth: "scram-sha-256",
        allowInsecureAuth: true
    };
    try {
        scramAuth(Session{conn: $c, open: true}, $opts, "scram-sha-256");
        throw Error{kind: "missed", message: "a SCRAM success without server-final"};
    } catch (e) {
        testing.assertEqual($e.kind, "smtp");
    }
    net.close($c);
    task.wait($server);
    net.close($listener);
}

# send checks the envelope before it connects: a bad address is the address
# error even with no server to reach (here a port nothing listens on).
func testSendChecksEnvelopeBeforeConnecting() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    net.close($listener);
    def opts as Options init Options{
        host: "127.0.0.1",
        port: convert.toInt(strings.split($addr, ":")[1]),
        security: transport.Security.None,
        clientName: "localhost",
        user: "",
        pass: "",
        auth: "plain",
        allowInsecureAuth: false
    };
    testing.assertEqual(sendKind($opts, "no-at-sign", ["ok@example.com"]), "smtp");
    testing.assertEqual(sendKind($opts, "ok@example.com", ["x@y>\r\nRSET"]), "smtp");
    testing.assertEqual(sendKind($opts, "ok@example.com", []), "smtp");
}

# sendKind is the error kind `send` raises ("" when none).
func sendKind(opts as Options, from as string, recipients as list of string) {
    try {
        send($opts, $from, $recipients, "Subject: x\r\n\r\nbody\r\n");
    } catch (e) {
        return $e.kind;
    }
    return "";
}

# An address that closes its angle brackets, or carries a space, could append
# ESMTP parameters to MAIL FROM / RCPT TO (`a@b> NOTIFY=NEVER`): only the RFC
# 5321 grammar passes - a dot-string or quoted local part, an LDH domain or an
# address literal.
func testEnvelopeRejectsParameterInjection() {
    def bad as list of string init [
        "a@example.com> RET=HDRS",
        "a@example.com>",
        "a b@example.com",
        "a<b@example.com",
        "a@exa mple.com",
        "a..b@example.com",
        ".a@example.com",
        "\"open@example.com",
        "a@[192.0.2.1> X]",
        "a@-example.com"
    ];
    def wrong as list of string init [];
    for (def addr in $bad) {
        def kind as string init "none";
        try {
            asciiEnvelope($addr);
        } catch (e) {
            $kind = $e.kind;
        }
        if ($kind != "smtp") {
            $wrong[] = $kind + ": " + $addr;
        }
    }
    testing.assertEqual($wrong, []);
    testing.assertEqual(asciiEnvelope("\"a b<c>\"@example.com"), "\"a b<c>\"@example.com");
    testing.assertEqual(asciiEnvelope("a.b+tag@example.com"), "a.b+tag@example.com");
    testing.assertEqual(asciiEnvelope("a@[192.0.2.1]"), "a@[192.0.2.1]");
}

# replyServer answers one client read with each chunk of `chunks` in turn,
# pausing between them so each arrives as its own read, then closes.
func replyServer(listener as net.Listener, chunks as list of bytes) {
    def conn as net.Conn init net.accept($listener);
    for (def c in $chunks) {
        net.writeBytes($conn, $c);
        time.sleep(time.fromMilliseconds(100));
    }
    net.close($conn);
    return null;
}

func readReplyFrom(chunks as list of bytes) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        return replyServer($listener, $chunks);
    };
    def c as net.Conn init net.connect(net.address($listener));
    defer net.close($listener);
    defer task.wait($server);
    defer net.close($c);
    return readReply(Session{conn: $c, open: true}, waitMs(0));
}

# A UTF-8 character split across two reads is decoded once whole.
func testReplyUtf8SplitAcrossReads() {
    def text as bytes init encoding.encode("utf-8", "250 grüße\r\n");
    def r as Reply init readReplyFrom([$text[0..7], $text[7..]]);
    testing.assertEqual($r.code, 250);
    testing.assertEqual($r.text, "250 grüße\r\n");
}

# A final line cut off by the server closing ("250 que", no CRLF) is not a
# reply: the outcome is unknown, so it throws "closed" instead of succeeding.
func testTruncatedReplyIsClosed() {
    def kind as string init "none";
    try {
        readReplyFrom([encoding.encode("utf-8", "250 que")]);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "closed");
    $kind = "none";
    try {
        readReplyFrom([]);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "closed");
}

# serverLine reads one line the client sent, CRLF stripped ("" at EOF).
func serverLine(conn as net.Conn) {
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

# A server that answers DATA with 354 and then stops reading: the message write
# fills the socket buffers and throws kind "timeout" instead of blocking forever,
# and the connection is closed.
func testStalledDataWriteTimesOut() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def release as channel of bool init channel.make(1);
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        for (def reply in ["250 ok", "250 ok", "250 ok", "354 go"]) {
            serverLine($conn);
            net.writeBytes($conn, encoding.encode("utf-8", $reply + "\r\n"));
        }
        channel.recv($release);
        net.close($conn);
        return null;
    };
    def s as Session init Session{
        conn: net.connect(net.address($listener)),
        open: true,
        timeoutMs: 500
    };
    def kind as string init "none";
    def start as time.Time init time.now();
    try {
        sendOn($s, "a@example.com", ["b@example.com"], strings.replicate("x", 33554432));
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "timeout");
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < timeBudget(20000));
    # The stalled connection was closed.
    $kind = "none";
    try {
        net.writeBytes($s.conn, encoding.encode("utf-8", "QUIT\r\n"));
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "closed");
    channel.send($release, true);
    task.wait($server);
    net.close($listener);
}

# replyKind runs readReply over the chunks and returns the thrown kind, or "ok".
func replyKind(chunks as list of bytes) {
    try {
        readReplyFrom($chunks);
    } catch (e) {
        return $e.kind;
    }
    return "ok";
}

# A hostile reply is an SmtpError: a non-numeric code (not kind "convert"),
# bytes that are not UTF-8 (not kind "encoding"), and `-50 hi` (not taken for
# an incomplete reply that waits out the 30 s timeout).
func testMalformedReplyIsSmtpError() {
    testing.assertEqual(replyKind([encoding.encode("utf-8", "abc hello\r\n")]), "smtp");
    testing.assertEqual(replyKind([encoding.fromText("hex", "fffe0d0a")]), "smtp");
    testing.assertEqual(replyKind([encoding.fromText("hex", "3235302066ff0d0a")]), "smtp");
    def start as time.Time init time.now();
    testing.assertEqual(replyKind([encoding.encode("utf-8", "-50 hi\r\n")]), "smtp");
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < timeBudget(5000));
    testing.assertEqual(replyKind([encoding.encode("utf-8", "25 x\r\n")]), "smtp");
    # A continuation line longer than one read, with multi-byte characters, is
    # still read whole.
    def long as string init "250-" + strings.replicate("é", 3000) + "\r\n250 ok\r\n";
    def r as Reply init readReplyFrom([encoding.encode("utf-8", $long)]);
    testing.assertEqual($r.code, 250);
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

# ---- Options.auth: "plain" by default, "" refused, no user skips AUTH ----

func testAuthDefaultsToPlain() {
    def o as Options;
    testing.assertEqual($o.auth, "plain");
}

# openWithAuth opens a session to a port nothing listens on, with opts.auth
# set: a refused auth throws "smtp" before the connection fails as "net".
func openWithAuth(auth as string) {
    def o as Options;
    $o.host = "127.0.0.1";
    $o.port = 1;
    $o.auth = $auth;
    open($o);
}
func testEmptyAuthRefused() {
    for (def a in ["", "PLAIN", "md5"]) {
        testing.assertThrowsArgs("openWithAuth", [$a], "smtp");
    }
    def msg as string init "";
    try {
        openWithAuth("");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertEqual(
        $msg,
        "smtp: auth must be \"plain\", \"auto\", \"login\", \"xoauth2\", " +
            "\"cram\", \"scram-sha-1\" or \"scram-sha-256\", got \"\"");
}

# authServer greets, answers EHLO advertising AUTH, and returns the next
# command the client sends (QUIT when it skipped AUTH).
func authServer(listener as net.Listener) {
    def conn as net.Conn init net.accept($listener);
    net.writeBytes($conn, encoding.encode("utf-8", "220 hi\r\n"));
    serverLine($conn);
    net.writeBytes($conn, encoding.encode("utf-8", "250-h\r\n250 AUTH PLAIN LOGIN\r\n"));
    def next as string init serverLine($conn);
    net.writeBytes($conn, encoding.encode("utf-8", "221 bye\r\n"));
    net.close($conn);
    return $next;
}

# With no user, "plain" (the default) and "auto" open a session without AUTH.
func testNoUserSkipsAuth() {
    for (def auth in ["plain", "auto"]) {
        def listener as net.Listener init net.listen("127.0.0.1:0");
        def server as task of string init spawn {
            return authServer($listener);
        };
        def o as Options;
        $o.host = "127.0.0.1";
        $o.port = convert.toInt(strings.split(net.address($listener), ":")[1]);
        $o.auth = $auth;
        close(open($o));
        testing.assertEqual(task.wait($server), "QUIT");
        net.close($listener);
    }
}

# DATA ends with "." on a line of its own: a message already ending in CRLF (as
# mime.encode output does) gains no empty line, one without gets its last line
# ended, and an empty one is just the terminator.
func testDataPayloadTerminator() {
    testing.assertEqual(
        dataPayload("Subject: t\r\n\r\nbody\r\n"),
        "Subject: t\r\n\r\nbody\r\n.\r\n");
    testing.assertEqual(dataPayload("Subject: t\n\nbody\n"), "Subject: t\r\n\r\nbody\r\n.\r\n");
    testing.assertEqual(dataPayload("Subject: t\r\n\r\nbody"), "Subject: t\r\n\r\nbody\r\n.\r\n");
    testing.assertEqual(dataPayload("a\r\n\r\n"), "a\r\n\r\n.\r\n");
    testing.assertEqual(dataPayload(".x\r\n"), "..x\r\n.\r\n");
    testing.assertEqual(dataPayload(""), ".\r\n");
}

# --- timeouts, session state, options ---------------------------------------

# kindOf returns the kind `call` throws, "none" when it does not.
func kindOf(call as func()) {
    try {
        $call();
    } catch (e) {
        return $e.kind;
    }
    return "none";
}

# messageServer accepts one client, answers a transaction up to the message
# data and, after `delayMs`, the data. It returns the commands it read.
func messageServer(listener as net.Listener, delayMs as int) {
    def conn as net.Conn init net.accept($listener);
    net.setIdleTimeout($conn, 10000);
    def got as list of string init [];
    try {
        while (true) {
            def line as string init serverLine($conn);
            if ($line == "") {
                break;
            }
            $got[] = $line;
            if ($line == "DATA") {
                net.writeBytes($conn, encoding.encode("utf-8", "354 go\r\n"));
                while (serverLine($conn) != ".") {
                    continue;
                }
                time.sleep(time.fromMilliseconds($delayMs));
            }
            net.writeBytes($conn, encoding.encode("utf-8", "250 ok\r\n"));
        }
    } catch (e) {
        testing.assertNotEqual($e.kind, "assertion");
    }
    net.close($conn);
    return $got;
}
func sendHi(session as Session) {
    sendOn($session, "a@example.com", ["b@example.com"], "hi");
}
# The reply to the message data has its own, longer wait. Reaching it closes the
# session, so the late reply is not taken for the next command's.
func testDataReplyTimeout() {
    testing.assertEqual(dataWaitMs(0), 600000);
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of string init spawn {
        return messageServer($listener, 300);
    };
    def s as Session init Session{
        conn: net.connect(net.address($listener)),
        open: true,
        timeoutMs: 100
    };
    sendHi($s);
    close($s);
    close($s);
    testing.assertEqual(task.wait($server)[4], "QUIT");
    $server = spawn {
        return messageServer($listener, 300);
    };
    $s = Session{conn: net.connect(net.address($listener)), open: true, dataTimeoutMs: 50};
    testing.assertEqual(kindOf(func() {
        sendHi($s);
    }), "timeout");
    testing.assertEqual(kindOf(func() {
        sendHi($s);
    }), "closed");
    task.wait($server);
    net.close($listener);
}

# LIMIT: a reply over the session's cap throws and closes the session.
func testReplyCapClosesTheSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        return replyServer($listener, [encoding.encode("utf-8", "250-aaaaaaaaaaaaaaa\r\n")]);
    };
    def s as Session init Session{
        conn: net.connect(net.address($listener)),
        open: true,
        maxBytes: 10
    };
    testing.assertEqual(kindOf(func() {
        command($s, "RSET");
    }), "limit");
    testing.assertEqual(kindOf(func() {
        command($s, "RSET");
    }), "closed");
    task.wait($server);
    net.close($listener);
}

# Credentials go to a loopback host over plaintext without an opt-in (the
# refusal would be kind "smtp"; the closed connection is "closed").
func testLoopbackNeedsNoOptIn() {
    def o as Options;
    $o.user = "me@example.com";
    $o.pass = "secret";
    def s as Session init Session{conn: net.Conn{id: -1}, open: true};
    for (def host in ["127.0.0.1", "127.255.0.1", "::1", "[::1]", "LOCALHOST"]) {
        $o.host = $host;
        testing.assertEqual(kindOf(func() {
            authenticate($s, $o, "");
        }), "closed");
    }
    for (def host in ["mail.example.org", "127.0.0.1.example.org", "1270.0.0.1", "10.0.0.1"]) {
        $o.host = $host;
        testing.assertEqual(kindOf(func() {
            authenticate($s, $o, "");
        }), "smtp");
    }
}

# Bad option values and envelope domains are refused as "smtp" before
# connecting.
func testOptionsRefused() {
    def good as Options;
    $good.host = "127.0.0.1";
    $good.port = 1;
    for (def host in ["", "[::1", "a b"]) {
        def o as Options init $good;
        $o.host = $host;
        testing.assertEqual($host + kindOf(func() {
            open($o);
        }), $host + "smtp");
    }
    def o as Options init $good;
    $o.timeoutMs = -1;
    testing.assertEqual(kindOf(func() {
        open($o);
    }), "smtp");
    $o = $good;
    $o.dataTimeoutMs = -1;
    testing.assertEqual(kindOf(func() {
        open($o);
    }), "smtp");
    $o = $good;
    $o.maxBytes = -1;
    testing.assertEqual(kindOf(func() {
        open($o);
    }), "smtp");
    testing.assertEqual(hostPort("::1", 587), "[::1]:587");
    testing.assertEqual(kindOf(func() {
        asciiEnvelope("a@ü\u00a0x.org");
    }), "smtp");
    testing.assertEqual(kindOf(func() {
        asciiEnvelope("a@" + strings.replicate("ü", 80));
    }), "smtp");
}
