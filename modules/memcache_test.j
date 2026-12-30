# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# memcache_test.j - white-box tests for memcache.j's pure helpers. Run with:
#
#     jennifer test modules/memcache_test.j
#
# The overlay splices memcache.j in front of this file, so the tests reach its
# private storage-header builder by bare identifier. The networked command path
# (set / add / get / delete / incr / touch) is verified against an in-process
# memcached server in the Go suite (TestMemcacheCommands); the byte-length
# framing that a protocol depends on is what the overlay pins.
use encoding;
use testing;
use lists;
use task;
use time;
use strings;
use convert;
use channel;

func testStoreHeaderSet() {
    testing.assertEqual(storeHeader("set", "greeting", "hello", 60), "set greeting 0 60 5");
}

func testStoreHeaderAdd() {
    testing.assertEqual(storeHeader("add", "lock", "1", 30), "add lock 0 30 1");
}

func testStoreHeaderEmptyValue() {
    testing.assertEqual(storeHeader("set", "k", "", 0), "set k 0 0 0");
}

func testStoreHeaderByteLength() {
    # bytes is the UTF-8 *byte* length, not the rune count: "café" is 5 bytes.
    testing.assertEqual(storeHeader("set", "k", "café", 0), "set k 0 0 5");
    # "über" is ü(2) + b(1) + e(1) + r(1) = 5 bytes (4 runes)
    testing.assertEqual(storeHeader("set", "k", "über", 120), "set k 0 120 5");
}

# Helpers for testCheckKeyRejectsInjection (assertThrows invokes by name).
func injectCRLF() {
    checkKey("sess:abc\r\nset pwned 0 0 5\r\nOWNED");
}
func injectSpace() {
    checkKey("a b");
}
func injectEmpty() {
    checkKey("");
}
func injectLong() {
    checkKey(strings.replicate("k", 251));
}
func injectDEL() {
    checkKey("a" + convert.fromCodepoint(127) + "b");
}

func testCheckKeyRejectsInjection() {
    testing.assertThrows("injectCRLF", "memcache"); # CRLF would inject commands
    testing.assertThrows("injectSpace", "memcache");
    testing.assertThrows("injectEmpty", "memcache");
    testing.assertThrows("injectLong", "memcache"); # > 250 bytes
    testing.assertThrows("injectDEL", "memcache");
    checkKey("sess:abc123-valid_key"); # a normal key does not throw
}

# A server-declared VALUE length beyond the cap is rejected before it
# sizes a read (the sibling MAX_*_BYTES house rule). Over the cap is the
# generic kind "limit"; a negative length is a malformed reply.
func overValueCap() {
    checkValueLen(MAX_VALUE_BYTES + 1);
}
func negValueCap() {
    checkValueLen(-1);
}
func testValueLenCap() {
    testing.assertThrows("overValueCap", "limit");
    testing.assertThrows("negValueCap", "memcache");
    checkValueLen(MAX_VALUE_BYTES); # exactly at the limit does not throw
    checkValueLen(0);
}

# A server error line is a MemcacheError with the reply word and the text; a
# local check has neither.
func testServerErrorsAreMemcacheErrors() {
    try {
        checkError("SERVER_ERROR out of memory storing object");
        throw Error{kind: "missed", message: "a SERVER_ERROR"};
    } catch (e) {
        testing.assertEqual($e.kind, "memcache");
        testing.assertEqual($e.reply, "SERVER_ERROR");
        testing.assertEqual($e.text, "out of memory storing object");
        testing.assertEqual($e.message, "SERVER_ERROR out of memory storing object");
    }
    try {
        checkError("ERROR");
        throw Error{kind: "missed", message: "an ERROR"};
    } catch (e) {
        testing.assertEqual($e.reply, "ERROR");
        testing.assertEqual($e.text, "");
    }
    try {
        checkKey("");
        throw Error{kind: "missed", message: "an empty key"};
    } catch (e) {
        testing.assertEqual($e.reply, "");
    }
}

# replyKind serves one canned reply to a get and returns the error kind it
# raised ("" when none).
func replyKind(reply as bytes) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        net.readBytes($conn, 1024);
        net.writeBytes($conn, $reply);
        net.close($conn);
    };
    def s as Session init Session{conn: net.connect(net.address($listener)), timeoutMs: 2000};
    def kind as string init "";
    try {
        get($s, "k");
    } catch (e) {
        $kind = $e.kind;
    }
    task.wait($server);
    net.close($s.conn);
    net.close($listener);
    return $kind;
}

# A server closing mid-value or mid-line is kind "closed" (a cut-off value was
# a slice runtime error, a cut-off line a malformed-reply MemcacheError).
func testAPeerCloseIsClosed() {
    testing.assertEqual(replyKind(encoding.encode("utf-8", "VALUE k 0 10\r\nabc")), "closed");
    testing.assertEqual(replyKind(encoding.encode("utf-8", "VALUE k 0 3\r\nabc\r\nEN")), "closed");
}

# A reply line with no CRLF is capped at MAX_LINE_BYTES, kind "limit".
func testLongLineIsLimit() {
    testing.assertEqual(replyKind(binary.make(MAX_LINE_BYTES + 2048, 0x41)), "limit");
}

# serverErrorOf is a SERVER_ERROR reply whose line (without CRLF) is `n` bytes.
func serverErrorOf(n as int) {
    def head as string init "SERVER_ERROR ";
    return encoding.encode(
        "utf-8",
        $head + strings.replicate("x", $n - len($head)) + "\r\nEND\r\n");
}

# A line of exactly MAX_LINE_BYTES (CRLF not counted) is read and answered as
# the server's error; one byte more is kind "limit".
func testLineAtTheCapIsRead() {
    testing.assertEqual(replyKind(serverErrorOf(MAX_LINE_BYTES)), "memcache");
    testing.assertEqual(replyKind(serverErrorOf(MAX_LINE_BYTES + 1)), "limit");
}

# ---- strict replies ----

# A get reply must be `VALUE <requested key> <flags> <bytes>` blocks and an
# exact `END`: a VALUE line with a CAS field, for another key, with a bad flags
# or length field, a value not ending in CRLF, an `END` with trailing bytes, or
# any other line is a MemcacheError: `ENDxx` does not end the reply, a 4-word
# line is not VALUE by its shape alone, and a bad number is not kind "convert".
func testStrictValueLines() {
    def bad as list of string init [
        "VALUE k 0 3 9\r\nabc\r\nEND\r\n",
        "VALUE other 0 3\r\nabc\r\nEND\r\n",
        "VALUE k 0 3\r\nabc\r\nENDxx\r\n",
        "VALUE k x 3\r\nabc\r\nEND\r\n",
        "VALUE k 0 3x\r\nabc\r\nEND\r\n",
        "VALUE k 0 -3\r\nabc\r\nEND\r\n",
        "VALUE k 0 3\r\nabcde\r\nEND\r\n",
        "VALUES k 0 3\r\nabc\r\nEND\r\n",
        "STORED\r\n"
    ];
    for (def reply in $bad) {
        testing.assertEqual(replyKind(encoding.encode("utf-8", $reply)), "memcache");
    }
    testing.assertEqual(replyKind(encoding.encode("utf-8", "VALUE k 0 3\r\nabc\r\nEND\r\n")), "");
    testing.assertEqual(replyKind(encoding.encode("utf-8", "END\r\n")), "");
}

# A reply line or a value that is no UTF-8 is a MemcacheError, not kind
# "encoding".
func testNonUtf8IsMemcacheError() {
    def value as bytes init binary.join([
        encoding.encode("utf-8", "VALUE k 0 2\r\n"),
        binary.make(2, 0xff),
        encoding.encode("utf-8", "\r\nEND\r\n")
    ]);
    testing.assertEqual(replyKind($value), "memcache");
    def line as bytes init binary.join([binary.make(2, 0xff), encoding.encode("utf-8", "\r\n")]);
    testing.assertEqual(replyKind($line), "memcache");
}

# serveEach accepts one connection and answers each command it reads with the
# next of `replies`; a client that closed ends it early.
func serveEach(listener as net.Listener, replies as list of string) {
    def srv as net.Conn init net.accept($listener);
    try {
        for (def r in $replies) {
            if (len(net.readBytes($srv, 4096)) == 0) {
                break;
            }
            net.writeBytes($srv, encoding.encode("utf-8", $r));
        }
        net.readBytes($srv, 1);
    } catch (e) { # lint-disable: L103
        # the client closed the connection mid-script
    }
    net.close($srv);
}

# A VALUE length over the cap is kind "limit", and the session is closed after
# it: the value's bytes are still on the wire, where the next command would
# read them as its reply.
func testValueOverCapClosesSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach($listener, ["VALUE k 0 {MAX_VALUE_BYTES + 1}\r\n", "END\r\n"]);
    };
    def s as Session init Session{conn: net.connect(net.address($listener)), timeoutMs: 2000};
    try {
        get($s, "k");
        throw Error{kind: "missed", message: "a value over the cap"};
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
    }
    try {
        get($s, "k");
        throw Error{kind: "missed", message: "an open session after the cap"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# A counter reply that is no number is a MemcacheError (not kind "convert"),
# and the session is closed after it.
func testBadCounterReply() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach($listener, ["12x\r\n", "5\r\n"]);
    };
    def s as Session init Session{conn: net.connect(net.address($listener)), timeoutMs: 2000};
    try {
        incr($s, "n", 1);
        throw Error{kind: "missed", message: "a bad counter"};
    } catch (e) {
        testing.assertEqual($e.kind, "memcache");
    }
    try {
        incr($s, "n", 1);
        throw Error{kind: "missed", message: "an open session after a bad reply"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# ---- a session out of step is closed ----

# serveLate accepts one connection, reads a command, and answers it only once
# `release` says the client gave up on it; `answered` then reports the late
# reply on the wire. It ends when the client closes.
func serveLate(
    listener as net.Listener,
    reply as string,
    release as channel of bool,
    answered as channel of bool) {
    def srv as net.Conn init net.accept($listener);
    try {
        net.readBytes($srv, 4096);
        channel.recvTimeout($release, 30000);
        net.writeBytes($srv, encoding.encode("utf-8", $reply));
    } catch (e) { # lint-disable: L103
        # the client closed the connection
    }
    channel.send($answered, true);
    try {
        net.readBytes($srv, 1);
    } catch (e) { # lint-disable: L103
        # the client closed the connection
    }
    net.close($srv);
}

# A reply that arrives after its command timed out must not answer the next
# command (get(b) must not return a's value). The timeout closes the session, so
# the next call throws kind "closed".
func testATimeoutClosesTheSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def release as channel of bool init channel.make(1);
    def answered as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveLate($listener, "VALUE a 0 1\r\nA\r\nEND\r\n", $release, $answered);
    };
    def s as Session init Session{conn: net.connect(net.address($listener)), timeoutMs: 200};
    try {
        get($s, "a");
        throw Error{kind: "missed", message: "a timeout"};
    } catch (e) {
        testing.assertEqual($e.kind, "timeout");
    }
    channel.send($release, true);
    channel.recvTimeout($answered, 30000);
    try {
        def v as string init get($s, "b");
        throw Error{kind: "missed", message: "a closed session answered " + $v};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# A malformed reply closes the session as well: the rest of it is unread.
func testAMalformedReplyClosesTheSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach($listener, ["VALUE zz 0 1\r\nA\r\nEND\r\n", "END\r\n"]);
    };
    def s as Session init Session{conn: net.connect(net.address($listener)), timeoutMs: 2000};
    try {
        get($s, "a");
        throw Error{kind: "missed", message: "a VALUE for another key"};
    } catch (e) {
        testing.assertEqual($e.kind, "memcache");
    }
    try {
        get($s, "b");
        throw Error{kind: "missed", message: "an open session after a malformed reply"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# ---- TTLs over 30 days ----

# memcached reads an exptime over 30 days (2592000 s) as a Unix time, so such a
# TTL expired at once; it goes out as now + TTL.
func testLongTtlIsSentAsAUnixTime() {
    testing.assertEqual(storeHeader("set", "k", "v", 2592000), "set k 0 2592000 1");
    def fields as list of string init strings.split(storeHeader("set", "k", "v", 2592001), " ");
    def sent as int init convert.toInt($fields[3]);
    def now as int init time.unix(time.now());
    testing.assertTrue($sent >= $now + 2592001 - 5 and $sent <= $now + 2592001 + 5);
}

# A port outside 1-65535 is refused as "memcache" before any connection is
# attempted (127.0.0.1:0 would otherwise fail in net as "net").
func connectWithPort(port as int) {
    def o as Options;
    $o.host = "127.0.0.1";
    $o.port = $port;
    connect($o);
}
func testPortRange() {
    for (def p in [0, -1, 65536]) {
        testing.assertThrowsArgs("connectWithPort", [$p], "memcache");
    }
}

# Session.timeoutMs follows the cap rule: 0 is the default, math.MAX_INT no
# deadline (net's 0), a negative value throws "memcache".
func netTimeoutOf(ms as int) {
    netTimeout($ms);
}
func testSessionTimeoutMeaning() {
    testing.assertEqual(netTimeout(0), DEFAULT_TIMEOUT_MS);
    testing.assertEqual(netTimeout(math.MAX_INT), 0);
    testing.assertEqual(netTimeout(5000), 5000);
    testing.assertThrowsArgs("netTimeoutOf", [-1], "memcache");
}

# A negative Session.timeoutMs throws "memcache" before the command is sent, so
# the session stays in step.
func getWithTimeout(conn as net.Conn, ms as int) {
    get(Session{conn: $conn, timeoutMs: $ms}, "a");
}
func testNegativeSessionTimeoutThrows() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach($listener, ["VALUE a 0 1\r\nA\r\nEND\r\n"]);
    };
    def conn as net.Conn init net.connect(net.address($listener));
    testing.assertThrowsArgs("getWithTimeout", [$conn, -1], "memcache");
    testing.assertEqual(get(Session{conn: $conn, timeoutMs: math.MAX_INT}, "a"), "A");
    net.close($conn);
    task.wait($server);
    net.close($listener);
}

# A kvstore over a session keeps its timeoutMs as is, so the cap rule holds
# there too: a negative one throws "memcache" when a verb runs.
func kvSetWithTimeout(conn as net.Conn, ms as int) {
    kvstore.set(kvStore(Session{conn: $conn, timeoutMs: $ms}), "k", "v", 60);
}
func testKvStoreNegativeTimeoutThrows() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach($listener, ["STORED\r\n"]);
    };
    def conn as net.Conn init net.connect(net.address($listener));
    testing.assertThrowsArgs("kvSetWithTimeout", [$conn, -1], "memcache");
    net.close($conn);
    task.wait($server);
    net.close($listener);
}

# scripted runs a session against a serveEach server and returns what `run`
# made of it: its value, or the error kind.
func scripted(replies as list of string, run as func(Session) as string) as string {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach($listener, $replies);
    };
    def s as Session init Session{conn: net.connect(net.address($listener)), timeoutMs: 2000};
    def out as string init "";
    try {
        $out = $run($s);
    } catch (e) {
        $out = $e.kind;
    }
    quit($s);
    quit($s);
    task.wait($server);
    net.close($listener);
    return $out;
}

# No keys is an empty map, with no request sent: the reply there goes to the
# get after it.
func multiThenGet(s as Session) as string {
    def none as list of string init [];
    return "{len(getMulti($s, $none))} " + get($s, "k");
}
func testGetMultiOfNothing() {
    testing.assertEqual(scripted(["VALUE k 0 1\r\nv\r\nEND\r\n"], multiThenGet), "0 v");
}

# A counter past the int range is an error, and the session goes on: the reply
# was read whole.
func bigCounterThenIncr(s as Session) as string {
    try {
        incr($s, "k", 1);
        return "no error";
    } catch (e) {
        testing.assertEqual($e.kind, "memcache");
        testing.assertContains($e.message, "18446744073709551615");
    }
    return "{incr($s, "k", 1)}"; # lint-disable: L204
}
func testACounterPastTheIntRange() {
    testing.assertEqual(scripted(["18446744073709551615\r\n", "3\r\n"], bigCounterThenIncr), "3");
}

# incrWindow starts over when the counter is gone after a lost add, and gives up
# with an error, never -1.
func windowHit(s as Session) as string {
    return convert.toString(kvstore.incrWindow(kvStore($s), "k", 60));
}
func testIncrWindowNeverReturnsAbsent() {
    def lost as list of string init ["NOT_FOUND\r\n", "NOT_STORED\r\n"];
    testing.assertEqual(
        scripted(lists.concat($lost, ["NOT_FOUND\r\n", "STORED\r\n"]), windowHit),
        "1");
    testing.assertEqual(scripted(lists.concat($lost, ["4\r\n"]), windowHit), "4");
    def always as list of string init [];
    for (def i in 0..INCR_ATTEMPTS) {
        $always = lists.concat($always, $lost);
    }
    testing.assertEqual(scripted($always, windowHit), "memcache");
}

# A server that stops reading times a write out, and the connection, with part
# of a command out, is closed.
func testAWriteToAStalledServerTimesOut() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def s as Session init Session{conn: net.connect(net.address($listener)), timeoutMs: 100};
    def srv as net.Conn init net.accept($listener);
    testing.assertThrowsArgs("setBytes", [$s, "k", binary.make(33554432), 0], "timeout");
    testing.assertThrowsArgs("get", [$s, "k"], "closed");
    net.close($srv);
    net.close($listener);
}

# A negative TTL is refused by every call that takes one: the server would report
# STORED and expire the item at once.
func testANegativeTtlIsRefused() {
    def s as Session;
    testing.assertThrowsArgs("set", [$s, "k", "v", -1], "memcache");
    testing.assertThrowsArgs("setBytes", [$s, "k", emptyBytes(), -1], "memcache");
    testing.assertThrowsArgs("add", [$s, "k", "v", -1], "memcache");
    testing.assertThrowsArgs("cas", [$s, "k", "v", -1, 1], "memcache");
    testing.assertThrowsArgs("touch", [$s, "k", -1], "memcache");
}

# deadlineMs bounds a whole call: a server that keeps sending within the idle
# timeout is cut off, and the connection closed.
func testDeadlineBoundsTheWholeCall() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def srv as net.Conn init net.accept($listener);
        try {
            while (true) { # lint-disable: L105
                net.writeBytes($srv, encoding.encode("utf-8", "V"));
                time.sleep(time.fromMilliseconds(20));
            }
        } catch (e) { # lint-disable: L103
            # the client closed the connection
        }
        net.close($srv);
    };
    def s as Session init Session{
        conn: net.connect(net.address($listener)),
        timeoutMs: 2000,
        deadlineMs: 200
    };
    def start as time.Time init time.now();
    testing.assertThrowsArgs("get", [$s, "k"], "timeout");
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < 2000);
    testing.assertThrowsArgs("get", [$s, "k"], "closed");
    task.wait($server);
    net.close($listener);
    $s.deadlineMs = -1;
    testing.assertThrowsArgs("get", [$s, "k"], "memcache");
    testing.assertThrowsArgs(
        "connect",
        [Options{host: "127.0.0.1", port: 1, deadlineMs: -1}],
        "memcache");
}
