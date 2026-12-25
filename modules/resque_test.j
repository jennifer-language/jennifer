# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# resque_test.j - white-box tests for resque.j's pure envelope helpers. Run with:
#
#     jennifer test modules/resque_test.j
#
# The overlay splices resque.j in front of this file, so the tests reach its
# private key builders and JSON envelope encode / decode by bare identifier. The
# networked enqueue / reserve round-trip is verified against an in-process RESP
# server in the Go suite (TestResqueJobs).
use testing;
use binary;
use task;
use net;

func testKeys() {
    testing.assertEqual(queuesKey(), "resque:queues");
    testing.assertEqual(queueKey("email"), "resque:queue:email");
    testing.assertEqual(failedKey(), "resque:failed");
}

func testQueueFromKey() {
    # the inverse of queueKey, as BLPOP echoes the popped key
    testing.assertEqual(queueFromKey("resque:queue:email"), "email");
    testing.assertEqual(queueFromKey("resque:queue:high"), "high");
    testing.assertEqual(queueFromKey(queueKey("work")), "work");
    # a key without the prefix is returned unchanged (defensive)
    testing.assertEqual(queueFromKey("other"), "other");
}

func testEncodePayload() {
    testing.assertEqual(
        encodePayload("SendWelcome", ["a@b.c", "en"]),
        '{"class":"SendWelcome","args":["a@b.c","en"]}');
}

func testEncodePayloadEmptyArgs() {
    testing.assertEqual(encodePayload("Ping", []), '{"class":"Ping","args":[]}');
}

func testDecodeJob() {
    def job as Job init decodeJob("email", '{"class":"X","args":["p","q"]}');
    testing.assertEqual($job.queue, "email");
    testing.assertEqual($job.class, "X");
    testing.assertEqual(len($job.args), 2);
    testing.assertEqual($job.args[0], "p");
    testing.assertEqual($job.args[1], "q");
}

func testDecodeJobEmptyArgs() {
    def job as Job init decodeJob("high", '{"class":"Ping","args":[]}');
    testing.assertEqual($job.class, "Ping");
    testing.assertEqual(len($job.args), 0);
}

func testDecodeJobNonStringArgs() {
    # a job enqueued elsewhere with int / bool / float args still reserves as strings
    def job as Job init decodeJob("q", '{"class":"C","args":[1,true,2.5]}');
    testing.assertEqual($job.args[0], "1");
    testing.assertEqual($job.args[1], "true");
    testing.assertEqual($job.args[2], "2.5");
}

func testRoundTrip() {
    def job as Job init decodeJob("work", encodePayload("Resize", ["img.png", "800"]));
    testing.assertEqual($job.class, "Resize");
    testing.assertEqual($job.args[0], "img.png");
    testing.assertEqual($job.args[1], "800");
}

func poison() {
    return decodeJob("email", "not json");
}
func noArgs() {
    return decodeJob("email", '{"class":"X"}');
}
# A malformed envelope is a resque error naming the queue, not a bare json one.
func testMalformedJob() {
    testing.assertThrows("poison", "resque");
    testing.assertThrows("noArgs", "resque");
}

# A job past json's nesting cap is kind "limit", not a malformed-job error.
func testADecodingCapIsALimit() {
    try {
        decodeJob("q", strings.replicate("[", 1001));
        throw Error{kind: "missed", message: "a decoding cap"};
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
    }
}

# A server error reply in a pipelined batch is the RedisError `command` throws,
# its code kept (rewrapping it as Error{kind: "resque"} would lose the code).
func testPipelineErrorKeepsItsCode() {
    def replies as list of redis.Reply init [
        redis.Reply{kind: "int", str: "", num: 1, items: []},
        redis.Reply{
            kind: "error",
            str: "WRONGTYPE Operation against a key holding the wrong kind of value",
            num: 0,
            items: []
        }
    ];
    try {
        checkReplies($replies);
        throw Error{kind: "missed", message: "an error reply"};
    } catch (e) {
        testing.assertEqual($e.kind, "redis");
        testing.assertEqual($e.code, "WRONGTYPE");
    }
}

# An empty class would read as a drained queue: refused in a popped job, and in
# enqueue before anything is sent.
func enqueueNoClass(s as redis.Session) {
    enqueue($s, "q", "", ["x"]);
}
func testAnEmptyClassIsRefused() {
    testing.assertThrowsArgs("decodeJob", ["q", '{"class":"","args":["x"]}'], "resque");
    def none as redis.Session;
    testing.assertThrowsArgs("enqueueNoClass", [$none], "resque");
}

# An integer argument past the int range keeps its digits.
func testABigIntegerArgKeepsItsDigits() {
    def job as Job init decodeJob("q", '{"class":"C","args":[12345678901234567890,-7]}');
    testing.assertEqual($job.args, ["12345678901234567890", "-7"]);
}

# servePops answers each command it reads with the next of `replies`.
func servePops(listener as net.Listener, replies as list of bytes) {
    def srv as net.Conn init net.accept($listener);
    for (def r in $replies) {
        net.readBytes($srv, 4096);
        net.writeBytes($srv, $r);
    }
    net.close($srv);
}

# A popped payload that is not UTF-8 is a resque error that shows it, from
# reserve and reserveBlocking alike; the session goes on, and a nil is drained.
func testANonUtf8PayloadIsAMalformedJob() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def bad as bytes init encoding.fromText("hex", "ff41");
    def crlf as bytes init encoding.encode("utf-8", "\r\n");
    def bulk as bytes init binary.join([encoding.encode("utf-8", "$2\r\n"), $bad, $crlf]);
    def head as bytes init encoding.encode("utf-8", "*2\r\n$14\r\nresque:queue:q\r\n");
    def server as task of null init spawn {
        servePops(
            $listener,
            [
                $bulk,
                binary.concat($head, $bulk),
                encoding.encode("utf-8", "$-1\r\n"),
                encoding.encode("utf-8", "+OK\r\n")
            ]);
    };
    def addr as string init net.address($listener);
    def o as redis.Options;
    $o.host = "127.0.0.1";
    $o.port = convert.toInt($addr[strings.lastIndexOf($addr, ":") + 1..]);
    def s as redis.Session init redis.connect($o);
    for (def blocking in [false, true]) {
        try {
            if ($blocking) {
                reserveBlocking($s, ["q"], 1);
            } else {
                reserve($s, ["q"]);
            }
            throw Error{kind: "missed", message: "a payload that is not UTF-8"};
        } catch (e) {
            testing.assertEqual($e.kind, "resque");
            testing.assertContains($e.message, "queue q: not UTF-8, in hex: ff41");
        }
    }
    testing.assertEqual(reserve($s, ["q"]).class, "");
    redis.quit($s);
    task.wait($server);
    net.close($listener);
}
