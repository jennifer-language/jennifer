# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# redis_test.j - white-box tests for redis.j's pure RESP helpers. Run with:
#
#     jennifer test modules/redis_test.j
#
# The overlay splices redis.j in front of this file, so the tests reach its
# private RESP encoder / decoder (encodeCommand, readOneValue) by bare
# identifier; the decoder reads a reply a local listener serves. The networked session is verified
# end to end against an in-process RESP server in the Go suite (TestRedisCommands).
use encoding;
use testing;
use task;
use time;
use channel;

# The RESP parser frames over bytes; these helpers keep the string-literal
# test inputs readable by converting at the call boundary.
func b(s as string) {
    return encoding.encode("utf-8", $s);
}

# reststr decodes the bytes read past a reply.
func reststr(rv as ReadValue) {
    return encoding.decode("utf-8", $rv.rest);
}

# wireWithin serves `payload` on a fresh connection, then waits for the client
# to close it, and reads one reply from it with a `timeoutMs` idle timeout.
func wireWithin(payload as bytes, timeoutMs as int) as ReadValue {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveBytes($listener, $payload);
    };
    def conn as net.Conn init net.connect(
        net.address($listener),
        net.ConnectOptions{timeoutMs: 2000});
    def rv as ReadValue;
    try {
        $rv = readOneValue($conn, emptyBytes(), $timeoutMs);
    } catch (e) {
        net.close($conn);
        task.wait($server);
        net.close($listener);
        throw $e;
    }
    net.close($conn);
    task.wait($server);
    net.close($listener);
    return $rv;
}

# wire reads the one reply `payload` holds.
func wire(payload as string) as ReadValue {
    return wireWithin(b($payload), 2000);
}

func testEncodeCommand() {
    testing.assertEqual(
        encodeCommand(["SET", "key", "value"]),
        "*3\r\n$3\r\nSET\r\n$3\r\nkey\r\n$5\r\nvalue\r\n");
    testing.assertEqual(encodeCommand(["PING"]), "*1\r\n$4\r\nPING\r\n");
}

func testParseSimpleString() {
    def pr as ReadValue init wire("+OK\r\n");
    testing.assertEqual($pr.reply.kind, "string");
    testing.assertEqual($pr.reply.str, "OK");
    testing.assertEqual(reststr($pr), "");
}

func testParseError() {
    def pr as ReadValue init wire("-ERR unknown command\r\n");
    testing.assertEqual($pr.reply.kind, "error");
    testing.assertEqual($pr.reply.str, "ERR unknown command");
}

func testParseInteger() {
    def pr as ReadValue init wire(":42\r\n");
    testing.assertEqual($pr.reply.kind, "int");
    testing.assertEqual($pr.reply.num, 42);
}

func testParseBulkString() {
    def pr as ReadValue init wire("$5\r\nhello\r\n");
    testing.assertEqual($pr.reply.kind, "string");
    testing.assertEqual($pr.reply.str, "hello");
    testing.assertEqual(reststr($pr), "");
}

# A bulk string whose byte length exceeds its rune count ("café" is 5 bytes,
# 4 runes) must frame on the byte count. A rune-indexed parser reads the reply
# as incomplete (hang) or slices the CRLF into the payload.
func testParseBulkMultibyte() {
    def pr as ReadValue init wire("$5\r\ncafé\r\n");
    testing.assertEqual($pr.reply.str, "café");
    testing.assertEqual(reststr($pr), "");
}

# A trailing reply after a multi-byte bulk still frames cleanly (the byte
# cursor lands exactly on the next reply's type byte).
func testParseBulkMultibyteLeavesRest() {
    def pr as ReadValue init wire("$5\r\ncafé\r\n+NEXT\r\n");
    testing.assertEqual($pr.reply.str, "café");
    testing.assertEqual(reststr($pr), "+NEXT\r\n");
}

func testParseNilBulk() {
    def pr as ReadValue init wire("$-1\r\n");
    testing.assertEqual($pr.reply.kind, "nil");
}

func testParseArray() {
    def pr as ReadValue init wire("*2\r\n$3\r\nfoo\r\n$3\r\nbar\r\n");
    testing.assertEqual($pr.reply.kind, "array");
    testing.assertEqual(len($pr.reply.items), 2);
    testing.assertEqual($pr.reply.items[0].str, "foo");
    testing.assertEqual($pr.reply.items[1].str, "bar");
}

func testParseMixedArray() {
    def pr as ReadValue init wire("*2\r\n:1\r\n$3\r\nfoo\r\n");
    testing.assertEqual($pr.reply.items[0].kind, "int");
    testing.assertEqual($pr.reply.items[0].num, 1);
    testing.assertEqual($pr.reply.items[1].str, "foo");
}

# A reply cut short is no reply: the reader waits for the rest and times out.
func testParseIncomplete() {
    for (def partial in ["+OK", "$5\r\nhel", "*2\r\n$3\r\nfoo\r\n"]) {
        try {
            wireWithin(b($partial), 200);
            throw Error{kind: "missed", message: "an incomplete reply"};
        } catch (e) {
            testing.assertEqual($e.kind, "timeout");
        }
    }
}

func testParseLeavesRest() {
    # A reply followed by the start of the next one leaves the remainder.
    def pr as ReadValue init wire(":7\r\n+NEXT\r\n");
    testing.assertEqual($pr.reply.num, 7);
    testing.assertEqual(reststr($pr), "+NEXT\r\n");
}

# ---- read cap (DoS from an oversized reply) ----
func testReplyCapRejectsOversized() {
    testing.assertThrows("overReplyCap", "limit");
}
func overReplyCap() {
    capReply(MAX_REPLY_BYTES + 1);
}
func testReplyCapAllowsAtLimit() {
    capReply(MAX_REPLY_BYTES);
    testing.assertTrue(true);
}

# ---- pub/sub command encoding ----
func testEncodeSubscribe() {
    testing.assertEqual(
        encodeCommand(subscribeArgs("SUBSCRIBE", ["news", "weather"])),
        "*3\r\n$9\r\nSUBSCRIBE\r\n$4\r\nnews\r\n$7\r\nweather\r\n");
    testing.assertEqual(
        encodeCommand(subscribeArgs("PSUBSCRIBE", ["news.*"])),
        "*2\r\n$10\r\nPSUBSCRIBE\r\n$6\r\nnews.*\r\n");
}

func testEncodeUnsubscribeAll() {
    # An empty channel list is UNSUBSCRIBE-from-all (just the verb).
    testing.assertEqual(
        encodeCommand(subscribeArgs("UNSUBSCRIBE", [])),
        "*1\r\n$11\r\nUNSUBSCRIBE\r\n");
}

func testEncodePublish() {
    testing.assertEqual(
        encodeCommand(publishArgs("news", "hello")),
        "*3\r\n$7\r\nPUBLISH\r\n$4\r\nnews\r\n$5\r\nhello\r\n");
}

# ---- pushed message parsing ----
func testMessageFromReply() {
    def pr as ReadValue init wire("*3\r\n$7\r\nmessage\r\n$4\r\nnews\r\n$5\r\nhello\r\n");
    def m as Message init messageFromReply($pr.reply);
    testing.assertEqual($m.kind, "message");
    testing.assertEqual($m.channel, "news");
    testing.assertEqual($m.pattern, "");
    testing.assertEqual($m.payload, "hello");
}

func testPmessageFromReply() {
    def pr as ReadValue init wire("*4\r\n$8\r\npmessage\r\n$6\r\nnews.*\r\n$8\r\nnews.tec\r\n" +
        "$2\r\nhi\r\n");
    def m as Message init messageFromReply($pr.reply);
    testing.assertEqual($m.kind, "pmessage");
    testing.assertEqual($m.pattern, "news.*");
    testing.assertEqual($m.channel, "news.tec");
    testing.assertEqual($m.payload, "hi");
}

func testSubscribeConfirmationNotAMessage() {
    # A subscribe confirmation carries its verb as kind, so receiveMessage skips
    # it (kind is neither "message" nor "pmessage").
    def pr as ReadValue init wire("*3\r\n$9\r\nsubscribe\r\n$4\r\nnews\r\n:1\r\n");
    def m as Message init messageFromReply($pr.reply);
    testing.assertEqual($m.kind, "subscribe");
    testing.assertEqual($m.channel, "news");
}

func testMessageFromNonArray() {
    testing.assertEqual(messageFromReply(replyInt(7)).kind, "");
}

# ---- pipeline encoding ----
func testEncodePipeline() {
    testing.assertEqual(
        encodePipeline([["PING"], ["SET", "k", "v"]]),
        "*1\r\n$4\r\nPING\r\n*3\r\n$3\r\nSET\r\n$1\r\nk\r\n$1\r\nv\r\n");
    testing.assertEqual(encodePipeline([]), "");
}

# ---- SCAN reply parsing ----
func testScanResultFromReply() {
    # SCAN returns [ nextCursor(bulk), [ keys... ] ].
    def pr as ReadValue init wire("*2\r\n$2\r\n17\r\n*2\r\n$4\r\nkey1\r\n$4\r\nkey2\r\n");
    def sr as ScanResult init scanResultFromReply($pr.reply);
    testing.assertEqual($sr.cursor, 17);
    testing.assertEqual(len($sr.keys), 2);
    testing.assertEqual($sr.keys[0], "key1");
    testing.assertEqual($sr.keys[1], "key2");
}

func testScanResultTerminalCursor() {
    def pr as ReadValue init wire("*2\r\n$1\r\n0\r\n*0\r\n");
    def sr as ScanResult init scanResultFromReply($pr.reply);
    testing.assertEqual($sr.cursor, 0);
    testing.assertEqual(len($sr.keys), 0);
}

# ---- byte-exact command encoding ----
func testEncodeCommandBytesBinary() {
    # A value carrying NUL, CR, LF, and 0xFF must be framed by its byte count
    # (3 args, value length 4) and reach the wire verbatim.
    def val as bytes;
    $val[] = 0;
    $val[] = 13;
    $val[] = 10;
    $val[] = 255;
    def enc as bytes init encodeCommandBytes([
        encoding.encode("utf-8", "SET"),
        encoding.encode("utf-8", "k"),
        $val
    ]);
    def expected as bytes init encoding.encode("utf-8", "*3\r\n$3\r\nSET\r\n$1\r\nk\r\n$4\r\n");
    $expected = binary.concat($expected, $val);
    $expected = binary.concat($expected, encoding.encode("utf-8", "\r\n"));
    testing.assertEqual($enc, $expected);
}

# PERFORMANCE/DOS: readReply must decode an N-element array reply in O(N), not
# re-parse the whole accumulated buffer after every socket chunk (O(N^2): tens
# of seconds for a 20k-element LRANGE / SMEMBERS / KEYS). A fake
# server sends a large array; the incremental reader decodes it promptly and
# correctly, including the overshoot-carrying path.
func testReadOneValueLargeArrayFast() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def n as int init 20000;
    def server as task of null init spawn {
        def srv as net.Conn init net.accept($listener);
        def parts as list of string init ["*{$n}\r\n"];
        def i as int init 0;
        while ($i < $n) {
            $parts[] = "$1\r\na\r\n";
            $i = $i + 1;
        }
        net.writeBytes($srv, encoding.encode("utf-8", strings.join($parts, "")));
        net.close($srv);
    };
    def conn as net.Conn init net.connect($addr, net.ConnectOptions{timeoutMs: 2000});
    def rv as ReadValue init readOneValue($conn, emptyBytes(), 2000);
    testing.assertEqual($rv.reply.kind, "array");
    testing.assertEqual(len($rv.reply.items), $n);
    testing.assertEqual($rv.reply.items[0].str, "a");
    testing.assertEqual($rv.reply.items[$n - 1].str, "a");
    net.close($conn);
    net.close($listener);
    task.wait($server);
}

# A server error reply is a RedisError with its code; another failure has none.
func testErrorRepliesAreRedisErrors() {
    def e as RedisError init replyError("WRONGTYPE Operation against a key holding the wrong " +
        "kind of value");
    testing.assertEqual($e.kind, "redis");
    testing.assertEqual($e.code, "WRONGTYPE");
    testing.assertEqual(
        $e.message,
        "WRONGTYPE Operation against a key holding the wrong kind of value");
    testing.assertEqual(replyError("ERR unknown command 'FOO'").code, "ERR");
    testing.assertEqual(replyError("MOVED 3999 127.0.0.1:6381").code, "MOVED");
    testing.assertEqual(replyError("something odd").code, "");
    testing.assertEqual(redisError("redis: connection closed").code, "");
}

# A server that closes mid-reply, or while a subscriber waits, is kind
# "closed", not a RedisError.
func testAPeerCloseIsClosed() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        for (def reply in ["$10\r\nAB", ""]) {
            def conn as net.Conn init net.accept($listener);
            if ($reply != "") {
                net.writeBytes($conn, encoding.encode("utf-8", $reply));
            }
            net.close($conn);
        }
    };
    def c as net.Conn init net.connect(net.address($listener));
    try {
        readReply($c, 2000);
        throw Error{kind: "missed", message: "a close mid-reply"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    net.close($c);
    def s as Session init newSession(net.connect(net.address($listener)), 2000);
    try {
        receiveMessage($s);
        throw Error{kind: "missed", message: "a close while subscribed"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# serveSlowly accepts one connection and answers each of `replies` after a
# 300 ms pause, one per command read.
func serveSlowly(listener as net.Listener, replies as list of string) {
    def srv as net.Conn init net.accept($listener);
    for (def r in $replies) {
        net.readBytes($srv, 4096);
        time.sleep(time.fromMilliseconds(300));
        net.writeBytes($srv, b($r));
    }
    net.readBytes($srv, 1);
    net.close($srv);
}

# No deadline (Session.timeoutMs math.MAX_INT, the readers' 0) blocks: it clears
# the deadline an earlier timed read left armed, which has passed by now
# (resque.reserveBlocking(s, queues, 0) timed out on it). Both the reply reader
# and the bulk reader.
func testNoDeadlineClearsAnEarlierDeadline() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveSlowly($listener, ["+OK\r\n", ":7\r\n", "$3\r\nabc\r\n"]);
    };
    def s as Session init newSession(
        net.connect(net.address($listener), net.ConnectOptions{timeoutMs: 2000}),
        1000);
    testing.assertEqual(command($s, ["PING"]).str, "OK"); # arms a 1 s deadline
    time.sleep(time.fromMilliseconds(800)); # with the 300 ms reply, it has passed
    $s.timeoutMs = math.MAX_INT;
    testing.assertEqual(command($s, ["INCR", "k"]).num, 7);
    net.writeBytes($s.conn, b(encodeCommand(["GET", "k"])));
    net.setReadDeadline($s.conn, 50);
    time.sleep(time.fromMilliseconds(100));
    testing.assertEqual(readBulkReply($s.conn, 0), b("abc"));
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# ---- large replies ----

# serveBytes accepts one connection, writes `payload` to it, then waits for the
# client to close it.
func serveBytes(listener as net.Listener, payload as bytes) {
    def srv as net.Conn init net.accept($listener);
    net.writeBytes($srv, $payload);
    net.readBytes($srv, 1);
    net.close($srv);
}

# A multi-MiB bulk reply is read whole and byte-exact, and the reply after it,
# sent in the same write, stays in `rest` for the next read. The payload's
# missing bytes are one framed read (appending each 4 KiB read onto the whole
# buffer takes seconds for 8 MiB).
func testReadOneValueLargeBulk() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def size as int init 8 * 1024 * 1024;
    def value as bytes init binary.make($size, 120);
    $value[$size - 1] = 121;
    def wire as bytes init binary.join([b("${$size}\r\n"), $value, b("\r\n+NEXT\r\n")]);
    def server as task of null init spawn {
        serveBytes($listener, $wire);
    };
    def conn as net.Conn init net.connect(
        net.address($listener),
        net.ConnectOptions{timeoutMs: 2000});
    def rv as ReadValue init readOneValue($conn, emptyBytes(), 5000);
    testing.assertEqual($rv.reply.kind, "string");
    testing.assertEqual(len($rv.reply.str), $size);
    testing.assertEqual($rv.reply.str[$size - 2..], "xy");
    def next as ReadValue init readOneValue($conn, $rv.rest, 5000);
    testing.assertEqual($next.reply.str, "NEXT");
    net.close($conn);
    task.wait($server);
    net.close($listener);
}

# A bulk string declaring more than the reply cap fails with kind "limit" as
# soon as its header is read, not after 64 MiB have been buffered (or, as here,
# a stalled server has run into the read timeout).
func testOversizedBulkFailsAtItsHeader() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveBytes($listener, b("*2\r\n$1\r\na\r\n$70000000\r\nabc"));
    };
    def conn as net.Conn init net.connect(
        net.address($listener),
        net.ConnectOptions{timeoutMs: 2000});
    try {
        readOneValue($conn, emptyBytes(), 1500);
        throw Error{kind: "missed", message: "an oversized bulk string"};
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
    }
    net.close($conn);
    task.wait($server);
    net.close($listener);
}

# ---- pub/sub confirmation ----

func testTokenFromReply() {
    def pong as Reply init replyArray([
        replyStr("string", "pong"),
        replyStr("string", "jennifer-redis-7")
    ]);
    testing.assertEqual(tokenFromReply($pong), "jennifer-redis-7");
    testing.assertEqual(tokenFromReply(replyStr("string", "jennifer-redis-7")), "jennifer-redis-7");
    testing.assertEqual(tokenFromReply(replyStr("string", "OK")), "");
    def confirm as ReadValue init wire("*3\r\n$9\r\nsubscribe\r\n$4\r\nnews\r\n:1\r\n");
    testing.assertEqual(tokenFromReply($confirm.reply), "");
}

# push3 renders a pushed `[verb, a, b]` array.
func push3(verb as string, a as string, c as string) {
    return encodeCommand([$verb, $a, $c]);
}

# A scripted subscribed connection: it reads the SUBSCRIBE and its barrier PING,
# signals `answered` before it replies, then sends a message pushed before the
# confirmation (on a connection already subscribed elsewhere), the confirmation,
# the PING's reply and a second message, all in one write.
func serveSubscribe(listener as net.Listener, answered as channel of bool) {
    def srv as net.Conn init net.accept($listener);
    def cmd as ReadValue init readOneValue($srv, emptyBytes(), 5000);
    def ping as ReadValue init readOneValue($srv, $cmd.rest, 5000);
    time.sleep(time.fromMilliseconds(200));
    channel.send($answered, true);
    def token as string init $ping.reply.items[1].str;
    def wire as string init push3("message", "news", "first") +
        "*3\r\n$9\r\nsubscribe\r\n$4\r\nnews\r\n:1\r\n" +
        "*2\r\n$4\r\npong\r\n${len($token)}\r\n{$token}\r\n" + push3("message", "news", "second");
    net.writeBytes($srv, b($wire));
    net.readBytes($srv, 1);
    net.close($srv);
}

# subscribe returns only once the server has confirmed it, and the messages
# read meanwhile or coalesced with the confirmation reach receiveMessage in
# order. Returning as soon as the command was written would let a publish right
# after it reach no subscriber.
func testSubscribeWaitsForConfirmation() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def answered as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveSubscribe($listener, $answered);
    };
    def s as Session init newSession(
        net.connect(net.address($listener), net.ConnectOptions{timeoutMs: 2000}),
        5000);
    subscribe($s, ["news"]);
    testing.assertEqual(channel.size($answered), 1);
    testing.assertEqual(receiveMessage($s).payload, "first");
    testing.assertEqual(receiveMessage($s).payload, "second");
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# A server error reply to a subscribe call throws once its barrier is read, so
# the connection stays in step for the next call.
func testSubscribeErrorReplyThrows() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def srv as net.Conn init net.accept($listener);
        def cmd as ReadValue init readOneValue($srv, emptyBytes(), 5000);
        def ping as ReadValue init readOneValue($srv, $cmd.rest, 5000);
        def token as string init $ping.reply.items[1].str;
        net.writeBytes(
            $srv,
            b("-ERR wrong number of arguments for 'subscribe' command\r\n" +
                "${len($token)}\r\n{$token}\r\n"));
        net.readBytes($srv, 1);
        net.close($srv);
    };
    def s as Session init newSession(
        net.connect(net.address($listener), net.ConnectOptions{timeoutMs: 2000}),
        5000);
    try {
        subscribe($s, []);
        throw Error{kind: "missed", message: "an error reply"};
    } catch (e) {
        testing.assertEqual($e.kind, "redis");
        testing.assertEqual($e.code, "ERR");
    }
    def st as PubSub init channel.recv($s.pubsub);
    testing.assertEqual(len($st.buf), 0);
    testing.assertEqual(len(channel.recv($s.waiting)), 0);
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# waitHeld returns once another task has taken the session's read state (a
# receiver then blocks on the socket holding it); 10 s is the failure bound.
func waitHeld(s as Session) {
    def deadline as time.Time init time.add(time.now(), time.fromSeconds(10));
    while (channel.size($s.pubsub) > 0) {
        testing.assertTrue(time.before(time.now(), $deadline));
        time.sleep(time.fromMilliseconds(1));
    }
}

# A receive loop in another task holds the socket while a psubscribe waits: the
# receiver reads the barrier reply and hands it over, and still gets the
# message after it.
func testSubscribeWhileAnotherTaskReceives() {
    def confirmed as channel of bool init channel.make(1);
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def srv as net.Conn init net.accept($listener);
        def cmd as ReadValue init readOneValue($srv, emptyBytes(), 5000);
        def ping as ReadValue init readOneValue($srv, $cmd.rest, 5000);
        def token as string init $ping.reply.items[1].str;
        net.writeBytes(
            $srv,
            b("*3\r\n$10\r\npsubscribe\r\n$6\r\nnews.*\r\n:1\r\n" +
                "*2\r\n$4\r\npong\r\n${len($token)}\r\n{$token}\r\n"));
        channel.recvTimeout($confirmed, 10000);
        net.writeBytes($srv, b(encodeCommand(["pmessage", "news.*", "news.tech", "hi"])));
        net.readBytes($srv, 1);
        net.close($srv);
    };
    def s as Session init newSession(
        net.connect(net.address($listener), net.ConnectOptions{timeoutMs: 2000}),
        5000);
    def receiver as task of string init spawn {
        def m as Message init receiveMessage($s);
        return "{$m.kind} {$m.pattern} {$m.channel} {$m.payload}";
    };
    waitHeld($s);
    # It returns with its confirmation, though the receiver may be waiting on the
    # socket with the read state again by then: the message comes only after it.
    psubscribe($s, ["news.*"]);
    channel.send($confirmed, true);
    testing.assertEqual(task.wait($receiver), "pmessage news.* news.tech hi");
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# The reader of a call's confirmation tells that call before it gives the read
# state back: the call would otherwise take the state and wait for the reply
# that was just read. The call's registry is held, so telling it blocks.
func testConfirmationIsPassedBeforeTheState() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def srv as net.Conn init net.accept($listener);
        net.writeBytes($srv, b("*2\r\n$4\r\npong\r\n$1\r\nt\r\n"));
        net.readBytes($srv, 1);
        net.close($srv);
    };
    def s as Session init newSession(
        net.connect(net.address($listener), net.ConnectOptions{timeoutMs: 2000}),
        5000);
    def confirmed as channel of PubSub init expectToken($s, "t");
    def held as map of string to channel of PubSub init channel.recv($s.waiting);
    def receiver as task of null init spawn {
        receiveMessage($s);
        return null;
    };
    waitHeld($s);
    time.sleep(time.fromMilliseconds(200));
    testing.assertEqual(channel.size($s.pubsub), 0);
    channel.send($s.waiting, $held);
    testing.assertTrue(channel.recvTimeout($confirmed, 10000).confirmed);
    net.close($s.conn);
    try {
        task.wait($receiver);
        throw Error{kind: "missed", message: "a closed session"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    task.wait($server);
    net.close($listener);
}

# ---- a session out of step is closed ----

# serveEach accepts one connection and answers each command it reads with the
# next of `replies`. A client that has closed the connection ends it early.
func serveEach(listener as net.Listener, replies as list of bytes) {
    def srv as net.Conn init net.accept($listener);
    try {
        for (def r in $replies) {
            if (len(net.readBytes($srv, 4096)) == 0) {
                break;
            }
            net.writeBytes($srv, $r);
        }
        net.readBytes($srv, 1);
    } catch (e) { # lint-disable: L103
        # the client closed the connection mid-script
    }
    net.close($srv);
}

# serveLate accepts one connection, reads a command, and answers it with
# `reply` only once `release` says the client gave up on it; `answered` then
# reports the late reply on the wire. It ends when the client closes.
func serveLate(
    listener as net.Listener,
    reply as bytes,
    release as channel of bool,
    answered as channel of bool) {
    def srv as net.Conn init net.accept($listener);
    try {
        net.readBytes($srv, 4096);
        channel.recvTimeout($release, 30000);
        net.writeBytes($srv, $reply);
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

# scripted opens a session to a serveEach or serveLate server.
func scripted(listener as net.Listener, timeoutMs as int) as Session {
    return newSession(
        net.connect(net.address($listener), net.ConnectOptions{timeoutMs: 2000}),
        $timeoutMs);
}

# A reply that arrives after its command timed out must not answer the next
# command (get(b) must not return a's value). The timeout closes the session, so
# the next call throws kind "closed".
func testATimeoutClosesTheSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def release as channel of bool init channel.make(1);
    def answered as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveLate($listener, b("$1\r\nA\r\n"), $release, $answered);
    };
    def s as Session init scripted($listener, 200);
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

# The byte reader closes the session on a timeout too.
func testABytesTimeoutClosesTheSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def release as channel of bool init channel.make(1);
    def answered as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveLate($listener, b("$1\r\nA\r\n"), $release, $answered);
    };
    def s as Session init scripted($listener, 200);
    try {
        getBytes($s, "a");
        throw Error{kind: "missed", message: "a timeout"};
    } catch (e) {
        testing.assertEqual($e.kind, "timeout");
    }
    channel.send($release, true);
    channel.recvTimeout($answered, 30000);
    try {
        def v as bytes init getBytes($s, "b");
        throw Error{kind: "missed", message: "a closed session answered {len($v)} bytes"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# A subscribed connection's idle wait is no failure: a receive that times out
# before any byte arrived leaves the session usable.
func testAnIdleReceiveTimeoutKeepsTheSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def release as channel of bool init channel.make(1);
    def server as task of null init spawn {
        def srv as net.Conn init net.accept($listener);
        channel.recvTimeout($release, 30000);
        net.writeBytes($srv, b(push3("message", "news", "late")));
        net.readBytes($srv, 1);
        net.close($srv);
    };
    def s as Session init scripted($listener, 200);
    try {
        receiveMessage($s);
        throw Error{kind: "missed", message: "a timeout"};
    } catch (e) {
        testing.assertEqual($e.kind, "timeout");
    }
    channel.send($release, true);
    $s.timeoutMs = 2000;
    testing.assertEqual(receiveMessage($s).payload, "late");
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# ---- strict replies ----

# A reply that breaks RESP2 framing is a RedisError: a bad integer or length,
# a length below -1 (only -1 is nil), a RESP3 or unknown type byte, a bulk
# string not ending in CRLF, a header line that is no UTF-8. None throws kind
# "convert" / "encoding" or reads as nil or as a string.
func testMalformedRepliesAreRedisErrors() {
    def bad as list of bytes init [
        b(":4x\r\n"),
        b("*two\r\n"),
        b("$1a\r\nx\r\n"),
        b("$-2\r\n"),
        b("*-3\r\n"),
        b("_\r\n"),
        b("%1\r\n+a\r\n+b\r\n"),
        b(">2\r\n+a\r\n+b\r\n"),
        b("$1\r\nxyz\r\n"),
        b(":\r\n"),
        raw([43, 255, 13, 10])
    ];
    for (def w in $bad) {
        try {
            def rv as ReadValue init wireWithin($w, 2000);
            throw Error{kind: "missed", message: "accepted " + $rv.reply.kind};
        } catch (e) {
            testing.assertEqual($e.kind, "redis");
        }
    }
    testing.assertEqual(wire("$-1\r\n").reply.kind, "nil");
    testing.assertEqual(wire("*-1\r\n").reply.kind, "nil");
    testing.assertEqual(wire(":-12\r\n").reply.num, -12);
}

# getBytes reads a reply as strictly, and a malformed reply closes the session.
func testMalformedBytesReplyClosesTheSession() {
    for (def w in ["$-2\r\n", "_\r\n", "$1\r\nxyz\r\n", ":1x\r\n"]) {
        def listener as net.Listener init net.listen("127.0.0.1:0");
        def server as task of null init spawn {
            serveEach($listener, [b($w), b("+PONG\r\n")]);
        };
        def s as Session init scripted($listener, 2000);
        try {
            getBytes($s, "k");
            throw Error{kind: "missed", message: "a malformed reply to getBytes: " + $w};
        } catch (e) {
            testing.assertEqual($e.kind, "redis");
        }
        try {
            ping($s);
            throw Error{kind: "missed", message: "an open session after a malformed reply"};
        } catch (e) {
            testing.assertEqual($e.kind, "closed");
        }
        net.close($s.conn);
        task.wait($server);
        net.close($listener);
    }
}

# A malformed reply to a command closes the session as well.
func testMalformedReplyClosesTheSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach($listener, [b("*2\r\n:1\r\n_\r\n:2\r\n"), b("+PONG\r\n")]);
    };
    def s as Session init scripted($listener, 2000);
    try {
        command($s, ["LRANGE", "k", "0", "-1"]);
        throw Error{kind: "missed", message: "a malformed reply"};
    } catch (e) {
        testing.assertEqual($e.kind, "redis");
    }
    try {
        ping($s);
        throw Error{kind: "missed", message: "an open session after a malformed reply"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# A value that is no UTF-8 read with `get` is a RedisError, not kind
# "encoding", and the reply is read whole, so the session stays in step.
func testANonUtf8ValueKeepsTheSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach(
            $listener,
            [binary.join([b("*2\r\n$2\r\n"), raw([255, 254]), b("\r\n+x\r\n")]), b("+PONG\r\n")]);
    };
    def s as Session init scripted($listener, 2000);
    try {
        command($s, ["MGET", "a", "b"]);
        throw Error{kind: "missed", message: "a non-UTF-8 value"};
    } catch (e) {
        testing.assertEqual($e.kind, "redis");
        testing.assertEqual($e.code, "");
    }
    testing.assertEqual(ping($s), "PONG");
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# A SCAN cursor that is no integer is a RedisError.
func testScanResultBadCursor() {
    testing.assertThrows("scanBadCursor", "redis");
}
func scanBadCursor() {
    scanResultFromReply(replyArray([replyStr("string", "1x"), replyArray([])]));
}

# raw is the bytes of `xs`.
func raw(xs as list of int) as bytes {
    def out as bytes;
    for (def x in $xs) {
        $out[] = $x;
    }
    return $out;
}

# A port outside 1-65535 is refused as "redis" before any connection is
# attempted (127.0.0.1:0 would otherwise fail in net as "net").
func connectWithPort(port as int) {
    def o as Options;
    $o.host = "127.0.0.1";
    $o.port = $port;
    connect($o);
}
func testPortRange() {
    for (def p in [0, -1, 65536]) {
        testing.assertThrowsArgs("connectWithPort", [$p], "redis");
    }
}

# Session.timeoutMs follows the cap rule: 0 is the default, math.MAX_INT no
# deadline (net's 0), a negative value throws "redis".
func netTimeoutOf(ms as int) {
    netTimeout($ms);
}
func testSessionTimeoutMeaning() {
    testing.assertEqual(netTimeout(0), DEFAULT_TIMEOUT_MS);
    testing.assertEqual(netTimeout(math.MAX_INT), 0);
    testing.assertEqual(netTimeout(5000), 5000);
    testing.assertThrowsArgs("netTimeoutOf", [-1], "redis");
}

# A negative Session.timeoutMs throws "redis" before the command is sent, so
# the session stays in step for the next command.
func commandWithTimeout(s as Session, ms as int) {
    $s.timeoutMs = $ms;
    command($s, ["PING"]);
}
func pipelineWithTimeout(s as Session, ms as int) {
    $s.timeoutMs = $ms;
    pipeline($s, [["PING"]]);
}
func testNegativeSessionTimeoutThrows() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach($listener, [b("+PONG\r\n")]);
    };
    def s as Session init scripted($listener, math.MAX_INT);
    testing.assertThrowsArgs("commandWithTimeout", [$s, -1], "redis");
    testing.assertThrowsArgs("pipelineWithTimeout", [$s, -5], "redis");
    testing.assertEqual(command($s, ["PING"]).str, "PONG");
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# A negative Options.db throws "redis" before connecting (port 1 is never
# dialled); 0 is the server's default database and skips SELECT.
func connectWithDb(db as int) {
    def o as Options;
    $o.host = "127.0.0.1";
    $o.port = 1;
    $o.db = $db;
    connect($o);
}
func testNegativeDbThrows() {
    try {
        connectWithDb(-1);
        throw Error{kind: "missed", message: "a negative db connected"};
    } catch (e) {
        testing.assertEqual($e.kind, "redis");
        testing.assertContains($e.message, "db");
    }
}

# A kvstore over a session keeps its timeoutMs as is, so the cap rule holds
# there too: a negative one throws "redis" when a verb runs.
func kvSetWithTimeout(s as Session, ms as int) {
    $s.timeoutMs = $ms;
    kvstore.set(kvStore($s), "k", "v", 60);
}
func testKvStoreNegativeTimeoutThrows() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach($listener, [b("+OK\r\n")]);
    };
    def s as Session init scripted($listener, 2000);
    testing.assertThrowsArgs("kvSetWithTimeout", [$s, -1], "redis");
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# A password over Security.None is refused before dialling unless
# allowInsecureAuth or a loopback host; port 1 on loopback refuses the dial, so a
# "net" error shows the check let the call through (the IPv4-mapped host is no
# loopback name to the check).
func testInsecureAuthRefused() {
    def o as Options init Options{
        host: "[::ffff:127.0.0.1]",
        port: 1,
        security: transport.Security.None,
        user: "",
        password: "secret",
        db: 0
    };
    try {
        connect($o);
        throw Error{kind: "missed", message: "a plaintext AUTH"};
    } catch (e) {
        testing.assertEqual($e.kind, "redis");
        testing.assertContains($e.message, "refusing to send AUTH credentials");
    }
    $o.allowInsecureAuth = true; # lint-disable: L124
    testing.assertThrowsArgs("connect", [$o], "net");
    $o.allowInsecureAuth = false;
    testing.assertThrowsArgs("connect", [$o], "redis");
    $o.host = "127.0.0.1";
    testing.assertThrowsArgs("connect", [$o], "net");
    $o.host = "[::ffff:127.0.0.1]";
    $o.password = "";
    testing.assertThrowsArgs("connect", [$o], "net");
}

# A short reply can hold many values or nest deeply; both are capped at the
# array header, before the elements are read. Just inside, they parse.
func wireKind(text as string) as string {
    try {
        wire($text);
    } catch (e) {
        return $e.kind;
    }
    return "";
}
func testReplyValuesAndNestingAreCapped() {
    testing.assertEqual(wireKind("*{MAX_REPLY_VALUES}\r\n:1\r\n"), "limit");
    testing.assertEqual(wireKind("*9223372036854775807\r\n:1\r\n"), "limit");
    # the values of nested arrays count together
    def half as int init MAX_REPLY_VALUES // 2;
    testing.assertEqual(wireKind("*2\r\n*{$half}\r\n*{$half}\r\n"), "limit");
    def nested as string init strings.replicate("*1\r\n", MAX_REPLY_DEPTH);
    testing.assertEqual(wireKind($nested + ":1\r\n"), "");
    testing.assertEqual(wireKind("*1\r\n" + $nested + ":1\r\n"), "limit");
}

# Arrays inside a reply leave nothing of theirs behind in it.
func testNestedArraysKeepTheirShape() {
    def r as Reply init wire(
        "*4\r\n*3\r\n:1\r\n:2\r\n*2\r\n:3\r\n:4\r\n*0\r\n*1\r\n:5\r\n:6\r\n").reply;
    testing.assertEqual(len($r.items), 4);
    testing.assertEqual(len($r.items[0].items), 3);
    testing.assertEqual($r.items[0].items[2].items[1].num, 4);
    testing.assertEqual(len($r.items[1].items), 0);
    testing.assertEqual($r.items[2].items[0].num, 5);
    testing.assertEqual($r.items[3].num, 6);
}

# A bulk length near 2^63 is over the cap, not an integer overflow.
func testAHugeBulkLengthIsALimit() {
    testing.assertEqual(wireKind("$9223372036854775807\r\n"), "limit");
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveEach($listener, [b("$9223372036854775807\r\n")]);
    };
    def s as Session init scripted($listener, 2000);
    testing.assertThrowsArgs("getBytes", [$s, "k"], "limit");
    testing.assertThrowsArgs("getBytes", [$s, "k"], "closed");
    task.wait($server);
    net.close($listener);
}

# serveBurst answers a subscribe with `n` messages ahead of its confirmation.
func serveBurst(listener as net.Listener, n as int) {
    def srv as net.Conn init net.accept($listener);
    def ping as ReadValue init readOneValue($srv, emptyBytes(), 2000);
    $ping = readOneValue($srv, $ping.rest, 2000);
    def token as string init $ping.reply.items[1].str;
    def parts as list of string init [];
    for (def i in 0..$n) {
        $parts[] = push3("message", "news", "m{$i}");
    }
    $parts[] = "*2\r\n$4\r\npong\r\n${len($token)}\r\n{$token}\r\n";
    try {
        net.writeBytes($srv, b(strings.join($parts, "")));
        net.readBytes($srv, 1);
    } catch (e) { # lint-disable: L103
        # the client closed the connection
    }
    net.close($srv);
}

# Messages queued during a subscribe come back in order. The queue is capped by
# count and by bytes: one message more is kind "limit" and closes the
# connection, and receiveMessage returns what was kept before it throws.
func testTheSubscribeQueueIsCapped() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveBurst($listener, 3);
        serveBurst($listener, 4);
        serveBurst($listener, 4);
    };
    for (def caps in [[3, 0], [3, 0], [0, 6]]) {
        def o as Options;
        $o.maxPending = $caps[0];
        $o.maxPendingBytes = $caps[1];
        def s as Session init scripted($listener, 5000);
        setPendingCaps($s, $o);
        def kind as string init "";
        try {
            subscribe($s, ["news"]);
        } catch (e) {
            $kind = $e.kind;
        }
        for (def i in 0..3) {
            testing.assertEqual(receiveMessage($s).payload, "m{$i}");
        }
        if ($kind == "") {
            net.close($s.conn);
        } else {
            testing.assertEqual($kind, "limit");
            testing.assertThrowsArgs("receiveMessage", [$s], "closed");
        }
    }
    task.wait($server);
    net.close($listener);
    def bad as Options;
    $bad.host = "127.0.0.1";
    $bad.port = 1;
    $bad.maxPending = -1;
    testing.assertThrowsArgs("connect", [$bad], "redis");
}

# A server that stops reading times a write out, and the connection, with part
# of a command out, is closed. quit then does nothing.
func testAWriteToAStalledServerTimesOut() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def s as Session init scripted($listener, 100);
    def srv as net.Conn init net.accept($listener);
    testing.assertThrowsArgs("setBytes", [$s, "k", binary.make(33554432)], "timeout");
    testing.assertThrowsArgs("ping", [$s], "closed");
    quit($s);
    quit($s);
    net.close($srv);
    net.close($listener);
}

# serveCommands answers each command with the next of `replies` and returns the
# commands, space-separated.
func serveCommands(listener as net.Listener, replies as list of string) as list of string {
    def srv as net.Conn init net.accept($listener);
    def got as list of string init [];
    for (def r in $replies) {
        def cmd as ReadValue init readOneValue($srv, emptyBytes(), 2000);
        def words as list of string init [];
        for (def item in $cmd.reply.items) {
            $words[] = $item.str;
        }
        $got[] = strings.join($words, " ");
        net.writeBytes($srv, b($r));
    }
    net.close($srv);
    return $got;
}

# A counter that expires between SET NX EX and INCR starts again at 1 without a
# TTL, so incrWindow arms it again; a later hit does not.
func testIncrWindowRearmsAnExpiredCounter() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of string init spawn {
        return serveCommands($listener, ["$-1\r\n", ":1\r\n", ":1\r\n", "$-1\r\n", ":2\r\n"]);
    };
    def s as Session init scripted($listener, 2000);
    testing.assertEqual(kvstore.incrWindow(kvStore($s), "k", 60), 1);
    testing.assertEqual(kvstore.incrWindow(kvStore($s), "k", 60), 2);
    testing.assertEqual(
        task.wait($server),
        ["SET k 0 EX 60 NX", "INCR k", "EXPIRE k 60", "SET k 0 EX 60 NX", "INCR k"]);
    net.close($s.conn);
    net.close($listener);
}

# A negative COUNT is refused, not dropped.
func testScanRefusesANegativeCount() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def s as Session init scripted($listener, 2000);
    testing.assertThrowsArgs("scan", [$s, 0, "", -1], "redis");
    net.close($s.conn);
    net.close($listener);
}

# commandBytes returns a reply's values as they are, one per element.
func testCommandBytes() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def ff as bytes init raw([0xff]);
    def server as task of null init spawn {
        serveEach(
            $listener,
            [
                binary.join([b("*4\r\n$1\r\n"), $ff, b("\r\n$-1\r\n:7\r\n$2\r\nhi\r\n")]),
                b("$-1\r\n"),
                b("$0\r\n\r\n"),
                b("-ERR no\r\n"),
                b("*1\r\n*1\r\n:1\r\n"),
                b("+OK\r\n")
            ]);
    };
    def s as Session init scripted($listener, 2000);
    testing.assertEqual(commandBytes($s, ["MGET"]), [$ff, emptyBytes(), b("7"), b("hi")]);
    testing.assertEqual(len(commandBytes($s, ["LPOP"])), 0);
    testing.assertEqual(commandBytes($s, ["LPOP"]), [emptyBytes()]);
    testing.assertThrowsArgs("commandBytes", [$s, ["X"]], "redis");
    testing.assertThrowsArgs("commandBytes", [$s, ["X"]], "redis");
    testing.assertEqual(commandBytes($s, ["PING"]), [b("OK")]);
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# serveChunks answers the first command with `chunks`, `pauseMs` apart, and stops
# when the client closes.
func serveChunks(listener as net.Listener, chunks as list of bytes, pauseMs as int) {
    def srv as net.Conn init net.accept($listener);
    try {
        net.readBytes($srv, 4096);
        for (def c in $chunks) {
            net.writeBytes($srv, $c);
            time.sleep(time.fromMilliseconds($pauseMs));
        }
        net.readBytes($srv, 1);
    } catch (e) { # lint-disable: L103
        # the client closed the connection
    }
    net.close($srv);
}

# scanLine finds a CRLF within a chunk and across two, no bare LF, and caps the
# line.
func testScanLine() {
    def at as LineScan init scanLine(
        LineScan{size: 0, endsInCR: false, found: false},
        b("a\nb\n\r"));
    testing.assertFalse($at.found);
    testing.assertFalse(scanLine($at, b("\r")).found);
    testing.assertTrue(scanLine($at, b("\nx")).found);
    testing.assertTrue(scanLine($at, b("x\r\n")).found);
    def long as bytes init binary.make(MAX_LINE_BYTES - 5, 120);
    testing.assertFalse(scanLine($at, $long).found);
    testing.assertThrowsArgs("scanLine", [$at, binary.concat($long, b("\n"))], "limit");
}

# A reply line of LFs without a CR is refused at the line cap, by the reply reader
# and the bulk reader; a CRLF split across two reads still ends a line.
func testBareLineFeedsDoNotEndALine() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def lfs as bytes init binary.make(MAX_LINE_BYTES + 2, 10);
    def server as task of null init spawn {
        serveChunks($listener, [$lfs], 0);
        serveChunks($listener, [$lfs], 0);
        serveChunks($listener, [b("+O\nK\r"), b("\n")], 30);
        serveChunks($listener, [b("$2\r"), b("\nhi\r"), b("\n")], 30);
    };
    def s as Session init scripted($listener, 5000);
    testing.assertThrowsArgs("ping", [$s], "limit");
    $s = scripted($listener, 5000);
    testing.assertThrowsArgs("getBytes", [$s, "k"], "limit");
    $s = scripted($listener, 5000);
    testing.assertEqual(ping($s), "O\nK");
    net.close($s.conn);
    $s = scripted($listener, 5000);
    testing.assertEqual(getBytes($s, "k"), b("hi"));
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}

# deadlineMs bounds a whole call: a server that keeps sending within the idle
# timeout is cut off, and the connection closed.
func testDeadlineBoundsTheWholeCall() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def slow as list of bytes init [];
    for (def i in 0..200) {
        $slow[] = b("x");
    }
    def server as task of null init spawn {
        serveChunks($listener, $slow, 20);
    };
    def s as Session init scripted($listener, 2000);
    $s.deadlineMs = 200;
    def start as time.Time init time.now();
    testing.assertThrowsArgs("ping", [$s], "timeout");
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < 2000);
    testing.assertThrowsArgs("ping", [$s], "closed");
    task.wait($server);
    net.close($listener);
    $s.deadlineMs = -1;
    testing.assertThrowsArgs("ping", [$s], "redis");
    def bad as Options;
    $bad.host = "127.0.0.1";
    $bad.port = 1;
    $bad.deadlineMs = -1;
    testing.assertThrowsArgs("connect", [$bad], "redis");
}

# The wait for a pushed message does not count against deadlineMs, its reading
# does.
func testDeadlineStartsWithAPushedMessage() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def s as Session init scripted($listener, 5000);
    $s.deadlineMs = 150;
    def server as task of null init spawn {
        def srv as net.Conn init net.accept($listener);
        time.sleep(time.fromMilliseconds(400));
        net.writeBytes($srv, b(push3("message", "news", "late")));
        net.writeBytes($srv, b("*3\r\n"));
        net.readBytes($srv, 1);
        net.close($srv);
    };
    testing.assertEqual(receiveMessage($s).payload, "late");
    testing.assertThrowsArgs("receiveMessage", [$s], "timeout");
    net.close($s.conn);
    task.wait($server);
    net.close($listener);
}
