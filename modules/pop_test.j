# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# pop_test.j - white-box tests for pop.j's pure protocol helpers. Run with:
#
#     jennifer test modules/pop_test.j
#
# The overlay splices pop.j in front of this file, so the tests reach its
# private helpers (statusOK, parseStat, parseDotBytes, parseList, parseUidl,
# ...) by bare identifier. The networked session is not covered here
# (it needs a live server); it is verified end to end against an in-process
# POP3 server in the Go suite (TestPop3Receive).
use encoding;
use testing;
use task;
use time;

func testStatusOK() {
    testing.assertTrue(statusOK("+OK 2 34"));
    testing.assertFalse(statusOK("-ERR no such message"));
}

func testParseStat() {
    def st as Stat init parseStat("+OK 3 320");
    testing.assertEqual($st.count, 3);
    testing.assertEqual($st.size, 320);
}

# parseDotBody runs parseDotBytes over a text body.
func parseDotBody(rest as string) {
    return encoding.decode("utf-8", parseDotBytes(encoding.encode("utf-8", $rest)));
}

func testParseDotBodyBasic() {
    testing.assertEqual(parseDotBody("line1\r\nline2\r\n.\r\n"), "line1\r\nline2");
}

func testParseDotBodyEmpty() {
    testing.assertEqual(parseDotBody(".\r\n"), "");
}

func testParseDotBodyUnstuffs() {
    # A body line sent as "..dotted" un-stuffs to ".dotted".
    testing.assertEqual(parseDotBody("..dotted\r\n.\r\n"), ".dotted");
    testing.assertEqual(parseDotBody("a\r\n..\r\n..\r\n...b\r\n.\r\n"), "a\r\n.\r\n.\r\n..b");
    testing.assertEqual(parseDotBody("a..\r\n\r\n\r\n.\r\nrest"), "a..\r\n\r\n");
    testing.assertEqual(parseDotBody("\r\n.\r\n"), "");
    # every octet survives, also next to a stuffed line
    def wire as string init "0080ff9f0a0d410d0a";
    testing.assertEqual(parseDotHex($wire + "2e0d0a"), "0080ff9f0a0d41");
    testing.assertEqual(
        parseDotHex($wire + "2e2e0d0a" + $wire + "2e0d0a"),
        $wire + "2e0d0a0080ff9f0a0d41");
}

# parseDotHex runs parseDotBytes over a body in hex.
func parseDotHex(rest as string) {
    return encoding.toText("hex", parseDotBytes(encoding.fromText("hex", $rest)));
}

# A body of a million short lines is not cut into a list of them, which takes
# seconds and hundreds of MB.
func testManyShortLines() {
    def n as int init 1000000;
    def bodies as list of string init [
        strings.replicate("\r\n", $n),
        strings.replicate("..\r\n", $n)
    ];
    def t0 as time.Time init time.now();
    testing.assertEqual(len(parseDotBody($bodies[0] + ".\r\n")), 2 * $n - 2);
    testing.assertEqual(len(parseDotBody($bodies[1] + ".\r\n")), 3 * $n - 2);
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < 2000);
}

# The server picks the message count: listings and fetchAll stop at a cap.
func testMessageCap() {
    testing.assertEqual(
        kindOf(func() {
            parseUidl(strings.replicate("1 a\r\n", MAX_MESSAGES) + "1 a");
        }),
        "limit");
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def o as Options init Options{
        host: "127.0.0.1",
        port: convert.toInt($addr[strings.lastIndexOf($addr, ":") + 1..]),
        security: transport.Security.None,
        user: "u",
        pass: "p",
        allowInsecureAuth: false
    };
    for (def fetch in [func() {
        fetchAll($o);
    }, func() {
        fetchAllBytes($o);
    }
    ]) {
        def server as task of list of string init spawn {
            return playServer(
                $listener,
                ["+OK\r\n", "<", "+OK\r\n", "<", "+OK\r\n", "<", "+OK 999999999999 0\r\n"]);
        };
        testing.assertEqual(kindOf($fetch), "limit");
        testing.assertEqual(task.wait($server), ["USER u", "PASS p", "STAT"]);
    }
    net.close($listener);
}

func testParseUidl() {
    def ids as list of MessageId init parseUidl("1 whqtswO00WBw418f9t5JxYwZ\r\n" +
        "2 QhdPYR:00WBw1Ph7x7");
    testing.assertEqual(len($ids), 2);
    testing.assertEqual($ids[0].number, 1);
    testing.assertEqual($ids[0].id, "whqtswO00WBw418f9t5JxYwZ");
    testing.assertEqual($ids[1].number, 2);
    testing.assertEqual($ids[1].id, "QhdPYR:00WBw1Ph7x7");
}

func testApopTimestamp() {
    testing.assertEqual(
        apopTimestamp("+OK POP3 ready <1896.697170952@dbc.mtview.ca.us>"),
        "<1896.697170952@dbc.mtview.ca.us>");
    testing.assertEqual(apopTimestamp("+OK no timestamp here"), "");
    # only a msg-id: anything else is text a server chose to attack the password
    for (def bad in ["<abc>", "<a@>", "<@b>", "<a b@c>", "<a@b\u0001>", "<\u00e9@b>", "a@b>"]) {
        testing.assertEqual(apopTimestamp("+OK " + $bad), "");
    }
}

func testApopDigest() {
    # RFC 1939 worked example: <1896.697170952@dbc.mtview.ca.us> + "tanstaaf".
    testing.assertEqual(
        apopDigest("<1896.697170952@dbc.mtview.ca.us>", "tanstaaf"),
        "c4c9334bac560ecc979e58001b3e22fb");
}

# ---- read cap (DoS from an unterminated / oversized response) ----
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

func injectPop() {
    rejectControl("USER a\r\nPASS x", "USER");
}
func testPopInjectionBlocked() {
    testing.assertThrows("injectPop", "pop");
}

# An -ERR reply is a PopError with the command, the response code and the
# text; another failure has none, and every failure is kind "pop3".
func testErrRepliesArePopErrors() {
    def e as PopError init replyError("-ERR [IN-USE] mailbox locked by another session", "PASS");
    testing.assertEqual($e.kind, "pop3");
    testing.assertEqual($e.command, "PASS");
    testing.assertEqual($e.responseCode, "IN-USE");
    testing.assertEqual($e.text, "mailbox locked by another session");
    testing.assertEqual($e.message, "PASS: -ERR [IN-USE] mailbox locked by another session");
    $e = replyError("-ERR [SYS/TEMP] try later", "RETR");
    testing.assertEqual($e.responseCode, "SYS/TEMP");
    $e = replyError("-ERR no such message", "RETR");
    testing.assertEqual($e.responseCode, "");
    testing.assertEqual($e.text, "no such message");
    testing.assertThrows("injectedUser", "pop");
    testing.assertThrows("hugeResponse", "limit");
}

func injectedUser() {
    rejectControl("me\r\nDELE 1", "user");
}

func hugeResponse() {
    def s as Session;
    capResponse($s, MAX_RESPONSE_BYTES + 1);
}

# A server that closes mid-response is kind "closed", not a PopError.
func testAPeerCloseIsClosed() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        net.writeBytes($conn, encoding.encode("utf-8", "+OK 1 octets\r\npartial"));
        net.close($conn);
    };
    def c as net.Conn init net.connect(net.address($listener));
    try {
        readMultiline(Session{conn: $c}, "RETR");
        throw Error{kind: "missed", message: "a close mid-response"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    task.wait($server);
    net.close($c);
    net.close($listener);
}

# CAPA: a "-ERR" answer is no SASL mechanism; a server closing mid-answer is
# kind "closed", not taken for a server without CAPA.
func testCapaErrIsNoMechanisms() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        net.readBytes($conn, 512);
        net.writeBytes($conn, encoding.encode("utf-8", "-ERR no CAPA\r\n"));
        net.readBytes($conn, 512);
        net.writeBytes($conn, encoding.encode("utf-8", "+OK\r\nSASL SCRAM-SHA-256\r\n"));
        net.close($conn);
    };
    def c as net.Conn init net.connect(net.address($listener));
    testing.assertEqual(len(popCapaMechs(Session{conn: $c})), 0);
    try {
        popCapaMechs(Session{conn: $c});
        throw Error{kind: "missed", message: "a close mid-CAPA"};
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

# A "+OK" straight after the client-final skips the server-final: the server
# never proved it knows the password, so the session is refused.
func testScramWithoutServerFinalIsRefused() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        def line as string init encoding.decode("utf-8", net.readBytes($conn, 512));
        def parts as list of string init strings.split(strings.trim($line), " ");
        net.writeBytes($conn, encoding.encode("utf-8", "+ " + scramFirstFor($parts[2]) + "\r\n"));
        net.readBytes($conn, 512);
        net.writeBytes($conn, encoding.encode("utf-8", "+OK logged in\r\n"));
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
        allowInsecureAuth: false
    };
    try {
        scramAuth(Session{conn: $c}, $opts, "scram-sha-256");
        throw Error{kind: "missed", message: "a SCRAM success without server-final"};
    } catch (e) {
        testing.assertEqual($e.kind, "pop3");
    }
    net.close($c);
    task.wait($server);
    net.close($listener);
}

# ---- strict replies: a malformed reply is a PopError, not a default ----

func bareStat() {
    parseStat("+OK");
}
func wordStat() {
    parseStat("+OK two 300");
}
func testParseStatIsStrict() {
    testing.assertThrows("bareStat", "pop3");
    testing.assertThrows("wordStat", "pop3");
    # RFC 1939 allows text after the size
    testing.assertEqual(parseStat("+OK 2 300 octets").count, 2);
}

func testStatusOKIsExact() {
    testing.assertTrue(statusOK("+OK"));
    testing.assertFalse(statusOK("+OKAY 1 2"));
}

func uidlNoSpace() {
    parseUidl("1 abc\r\ngarbage-line-no-space\r\n3 xyz");
}
func uidlWordNumber() {
    parseUidl("one abc");
}
func uidlBlank() {
    parseUidl("1 abc\r\n\r\n2 def");
}
func testParseUidlIsStrict() {
    testing.assertThrows("uidlNoSpace", "pop3");
    testing.assertThrows("uidlWordNumber", "pop3");
    testing.assertThrows("uidlBlank", "pop3");
    testing.assertEqual(len(parseUidl("")), 0);
}

func listWord() {
    parseList("1 big");
}
func testParseListKeepsNumbers() {
    # Message 2 is marked deleted: LIST skips it, and the numbers say so.
    def l as list of MessageSize init parseList("1 100\r\n3 300 extra info");
    testing.assertEqual(len($l), 2);
    testing.assertEqual($l[1].number, 3);
    testing.assertEqual($l[1].size, 300);
    testing.assertThrows("listWord", "pop3");
    testing.assertEqual(len(parseList("")), 0);
}

func uidlOneOther() {
    parseUidlOne("+OK 3 abc", 2);
}
func uidlOneBare() {
    parseUidlOne("+OK", 2);
}
func testParseUidlOneIsStrict() {
    testing.assertEqual(parseUidlOne("+OK 2 bbb222", 2), "bbb222");
    testing.assertThrows("uidlOneOther", "pop3");
    testing.assertThrows("uidlOneBare", "pop3");
}

# The body comes back byte for byte: lines end in CRLF only, a bare LF stays.
func testParseDotBodyKeepsBareLF() {
    testing.assertEqual(parseDotBody("a\nb\r\n.\r\n"), "a\nb");
    testing.assertEqual(parseDotBody("a\n.\r\nb\r\n.\r\n"), "a\n.\r\nb");
}

func noTerminator() {
    parseDotBody("line\r\n");
}
func testParseDotBodyWithoutTerminatorIsClosed() {
    testing.assertThrows("noTerminator", "closed");
}

# serveRaw accepts one connection, reads one line when asked, writes `reply`
# and closes.
func serveRaw(listener as net.Listener, readFirst as bool, reply as bytes) {
    def conn as net.Conn init net.accept($listener);
    if ($readFirst) {
        net.readBytes($conn, 512);
    }
    net.writeBytes($conn, $reply);
    net.close($conn);
    return;
}

# A connection that closes before a status line ends is kind "closed": a
# partial "+OK" is no reply, and nothing at all is not an empty -ERR.
func testReadLineEofIsClosed() {
    for (def reply in ["+OK", ""]) {
        def listener as net.Listener init net.listen("127.0.0.1:0");
        def server as task of null init spawn {
            serveRaw($listener, false, encoding.encode("utf-8", $reply));
        };
        def c as net.Conn init net.connect(net.address($listener));
        def kind as string init "none";
        try {
            readLine(Session{conn: $c});
        } catch (e) {
            $kind = $e.kind;
        }
        testing.assertEqual($kind, "closed");
        task.wait($server);
        net.close($c);
        net.close($listener);
    }
}

# An 8-bit (Latin-1) message is read byte-exact by retrieveBytes; the text
# form throws a PopError instead of a runtime error.
func testNonUtf8Body() {
    def wire as bytes init encoding.fromText("hex", "2b4f4b0d0a6162e963640d0a2e0d0a");
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveRaw($listener, true, $wire);
    };
    def s as Session init Session{conn: net.connect(net.address($listener))};
    testing.assertEqual(encoding.toText("hex", retrieveBytes($s, 1)), "6162e96364");
    task.wait($server);
    net.close($s.conn);
    def server2 as task of null init spawn {
        serveRaw($listener, true, $wire);
    };
    def s2 as Session init Session{conn: net.connect(net.address($listener))};
    def kind as string init "none";
    try {
        retrieve($s2, 1);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "pop3");
    task.wait($server2);
    net.close($s2.conn);
    net.close($listener);
}

# Every mechanism over .None is refused before anything is sent, unless the host
# is a loopback one or allowInsecureAuth is set.
func testPlaintextCredentialsRefused() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        def got as string init encoding.decode("utf-8", net.readBytes($conn, 512));
        net.writeBytes($conn, encoding.encode("utf-8", "+OK\r\n"));
        def got2 as string init encoding.decode("utf-8", net.readBytes($conn, 512));
        net.writeBytes($conn, encoding.encode("utf-8", "+OK\r\n"));
        net.close($conn);
        testing.assertEqual($got + $got2, "USER u\r\nPASS p\r\n");
    };
    def c as net.Conn init net.connect(net.address($listener));
    def opts as Options init Options{
        host: "",
        port: 0,
        security: transport.Security.None,
        user: "u",
        pass: "p",
        auth: "user",
        allowInsecureAuth: false
    };
    for (def mech in AUTH_MECHS) {
        $opts.auth = $mech;
        def kind as string init "none";
        try {
            authenticate(Session{conn: $c}, $opts, "+OK hi");
        } catch (e) {
            $kind = $e.kind;
        }
        testing.assertEqual($kind, "pop");
    }
    $opts.auth = "";
    $opts.allowInsecureAuth = true;
    authenticate(Session{conn: $c}, $opts, "+OK hi");
    task.wait($server);
    net.close($c);
    net.close($listener);
    # an encrypted connection needs no opt-in
    $opts.allowInsecureAuth = false;
    $opts.security = transport.Security.Tls;
    refusePlaintext($opts);
    $opts.security = transport.Security.None;
    for (def host in ["127.0.0.1", "localhost", "[::1]"]) {
        $opts.host = $host;
        refusePlaintext($opts);
    }
}

# fetchAll closes the socket when a RETR fails partway: the server sees the
# client hang up instead of waiting on a leaked connection.
func testFetchAllClosesOnError() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of string init spawn {
        def conn as net.Conn init net.accept($listener);
        net.setIdleTimeout($conn, 3000);
        net.writeBytes($conn, encoding.encode("utf-8", "+OK ready\r\n"));
        for (def reply in ["+OK\r\n", "+OK\r\n", "+OK 2 10\r\n", "-ERR gone\r\n"]) {
            net.readBytes($conn, 512);
            net.writeBytes($conn, encoding.encode("utf-8", $reply));
        }
        def outcome as string init "open";
        try {
            if (len(net.readBytes($conn, 512)) == 0) {
                $outcome = "closed";
            }
        } catch (e) {
            $outcome = $e.kind;
        }
        net.close($conn);
        return $outcome;
    };
    def addr as string init net.address($listener);
    def port as int init convert.toInt($addr[strings.lastIndexOf($addr, ":") + 1..]);
    def opts as Options init Options{
        host: "127.0.0.1",
        port: $port,
        security: transport.Security.None,
        user: "u",
        pass: "p",
        auth: "user",
        allowInsecureAuth: true
    };
    try {
        fetchAll($opts);
        throw Error{kind: "missed", message: "a RETR -ERR"};
    } catch (e) {
        testing.assertEqual($e.kind, "pop3");
    }
    testing.assertEqual(task.wait($server), "closed");
    net.close($listener);
}

# auth defaults to "user" (USER / PASS); "" or an unknown mechanism is refused
# before connecting.
func authUnknown(mech as string) {
    def o as Options;
    $o.host = "127.0.0.1";
    $o.port = 1;
    $o.auth = $mech;
    connect($o);
}
func testAuthDefault() {
    def o as Options;
    testing.assertEqual($o.auth, "user");
    testing.assertThrowsArgs("authUnknown", [""], "pop");
    testing.assertThrowsArgs("authUnknown", ["plain"], "pop");
}

# A port outside 1-65535 is refused as "pop" before any connection is
# attempted (127.0.0.1:0 would otherwise fail in net as "net").
func connectWithPort(port as int) {
    def o as Options;
    $o.host = "127.0.0.1";
    $o.port = $port;
    connect($o);
}
func testPortRange() {
    for (def p in [0, -1, 65536]) {
        testing.assertThrowsArgs("connectWithPort", [$p], "pop");
    }
}

# --- scripted sessions ------------------------------------------------------

# playServer accepts one client and plays `script`: "<" reads one client line
# (collected into the result), "hex:" sends raw bytes, anything else is sent as
# is. At the end it waits for the client to hang up.
func playServer(listener as net.Listener, script as list of string) {
    def conn as net.Conn init net.accept($listener);
    net.setIdleTimeout($conn, 10000);
    def got as list of string init [];
    for (def st in $script) {
        if ($st == "<") {
            $got[] = strings.trim(encoding.decode("utf-8", net.readBytes($conn, 512)));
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

# kindOf returns the kind `call` throws, "none" when it does not.
func kindOf(call as func()) {
    try {
        $call();
    } catch (e) {
        return $e.kind;
    }
    return "none";
}

# After a failed read the reply is still to come, so the connection is closed:
# the next command throws "closed" instead of taking it as its own.
func testFailedReadClosesTheSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of string init spawn {
        return playServer($listener, ["<"]);
    };
    def s as Session init Session{conn: net.connect(net.address($listener)), timeoutMs: 50};
    testing.assertEqual(kindOf(func() {
        retrieve($s, 1);
    }), "timeout");
    testing.assertEqual(kindOf(func() {
        retrieve($s, 2);
    }), "closed");
    task.wait($server);
    # A body over the cap, and a timeout on a one-line reply.
    $server = spawn {
        return playServer($listener, ["<", "+OK\r\n0123456789\r\n.\r\n"]);
    };
    $s = Session{conn: net.connect(net.address($listener)), maxBytes: 12};
    testing.assertEqual(kindOf(func() {
        retrieve($s, 1);
    }), "limit");
    testing.assertEqual(kindOf(func() {
        noop($s);
    }), "closed");
    task.wait($server);
    $server = spawn {
        return playServer($listener, ["<"]);
    };
    $s = Session{conn: net.connect(net.address($listener)), timeoutMs: 50};
    testing.assertEqual(kindOf(func() {
        deleteMessage($s, 1);
    }), "timeout");
    testing.assertEqual(kindOf(func() {
        deleteMessage($s, 2);
    }), "closed");
    task.wait($server);
    net.close($listener);
}

# An "-ERR" leaves the session usable; a refused QUIT throws (marked messages
# may still be there) and closes, and a second quit does nothing.
func testQuitReportsErr() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of string init spawn {
        return playServer(
            $listener,
            ["<", "-ERR no such message\r\n", "<", "+OK\r\n", "<", "-ERR not removed\r\n"]);
    };
    def s as Session init Session{conn: net.connect(net.address($listener))};
    testing.assertEqual(kindOf(func() {
        retrieve($s, 9);
    }), "pop3");
    deleteMessage($s, 1);
    testing.assertEqual(kindOf(func() {
        quit($s);
    }), "pop3");
    quit($s);
    testing.assertEqual(task.wait($server), ["RETR 9", "DELE 1", "QUIT"]);
    net.close($listener);
}

# fetchAllBytes takes a message in any charset, and a failed QUIT does not lose
# the messages; fetchAll refuses the one that is no text; the total is capped.
func testFetchAllBytes() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def script as list of string init [
        "+OK\r\n",
        "<",
        "+OK\r\n",
        "<",
        "+OK\r\n",
        "<",
        "+OK 2 6\r\n",
        "<",
        "+OK\r\none\r\n.\r\n",
        "<",
        "hex:2b4f4b0d0a74e9740d0a2e0d0a",
        "<",
        "-ERR\r\n"
    ];
    def addr as string init net.address($listener);
    def o as Options init Options{
        host: "127.0.0.1",
        port: convert.toInt($addr[strings.lastIndexOf($addr, ":") + 1..]),
        security: transport.Security.None,
        user: "u",
        pass: "p",
        allowInsecureAuth: false
    };
    def server as task of list of string init spawn {
        return playServer($listener, $script);
    };
    def all as list of bytes init fetchAllBytes($o);
    testing.assertEqual(encoding.toText("hex", $all[1]), "74e974");
    task.wait($server);
    $server = spawn {
        return playServer($listener, $script);
    };
    testing.assertEqual(kindOf(func() {
        fetchAll($o);
    }), "pop3");
    task.discard($server);
    $o.maxTotalBytes = 5;
    $server = spawn {
        return playServer($listener, $script);
    };
    testing.assertEqual(kindOf(func() {
        fetchAllBytes($o);
    }), "limit");
    task.discard($server);
    net.close($listener);
}

# Bad option values are refused as "pop" before connecting.
func testOptionsRefused() {
    def good as Options init Options{
        host: "127.0.0.1",
        port: 1,
        security: transport.Security.None,
        user: "u",
        pass: "p",
        allowInsecureAuth: false
    };
    for (def host in ["", "[::1", "a b"]) {
        def o as Options init $good;
        $o.host = $host;
        testing.assertEqual($host + kindOf(func() {
            connect($o);
        }), $host + "pop");
    }
    def o as Options init $good;
    $o.timeoutMs = -1;
    testing.assertEqual(kindOf(func() {
        connect($o);
    }), "pop");
    $o = $good;
    $o.maxTotalBytes = -1;
    testing.assertEqual(kindOf(func() {
        connect($o);
    }), "pop");
    testing.assertEqual(hostPort("::1", 995), "[::1]:995");
}
