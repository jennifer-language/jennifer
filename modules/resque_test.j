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

def const PHP_JOB as string init '{"class":"SendWelcome","args":[{"email":"a@example.org",' +
    '"tries":3}],"id":"0123456789abcdef0123456789abcdef","prefix":"","queue_time":1766759999.1234}';

# php-resque's envelope: one map of named arguments, an id, the queueing time.
func testNamedPayload() {
    def args as json.Value init json.map();
    $args = json.set($args, "/email", "a@example.org");
    $args = json.set($args, "/tries", 3);
    testing.assertEqual(
        namedPayload("SendWelcome", $args, "0123456789abcdef0123456789abcdef", 1766759999.1234),
        PHP_JOB);
}

func testReserveKeepsIdAndRaw() {
    def php as Job init decodeJob("mail", PHP_JOB);
    testing.assertEqual($php.id, "0123456789abcdef0123456789abcdef");
    testing.assertEqual($php.raw, PHP_JOB);
    def ruby as Job init decodeJob("mail", '{"class":"C","args":["x"]}');
    testing.assertEqual($ruby.id, "");
    # an id that is no string is another producer's field, not php-resque's
    testing.assertEqual(decodeJob("mail", '{"class":"C","args":[],"id":7}').id, "");
}

func testNamedArgs() {
    def args as json.Value init namedArgs(decodeJob("mail", PHP_JOB));
    testing.assertEqual(json.asString($args, "/email"), "a@example.org");
    testing.assertEqual(json.asInt($args, "/tries"), 3);
    # no arguments: an empty PHP array is [], an older version's null
    for (def none in ["[]", "null", '{}']) {
        def job as Job init decodeJob("mail", '{"class":"C","args":[' + $none + ']}');
        testing.assertEqual(json.encode(namedArgs($job)), '{}');
    }
}

func testPositionalArgsAreNotNamed() {
    for (def args in ['[]', '["x"]', '[["x"]]', '[{"a":1},{"b":2}]']) {
        def job as Job init decodeJob("mail", '{"class":"C","args":' + $args + '}');
        testing.assertThrowsArgs("namedArgs", [$job], "resque");
    }
    def byHand as Job init Job{queue: "mail", class: "C", args: ["x"], id: "", raw: ""};
    testing.assertThrowsArgs("namedArgs", [$byHand], "resque");
}

# A retry from the failed list runs the recorded payload, so it is the envelope
# as popped: argument types, id and queue_time included.
func testAFailureKeepsThePayload() {
    for (def raw in [PHP_JOB, '{"class":"C","args":[42,true,1.50,null,{"a":[1]}]}']) {
        def rec as json.Value init json.decode(failureRecord(decodeJob("mail", $raw), "boom"));
        testing.assertEqual(json.encode(json.get($rec, "/payload")), $raw);
        testing.assertEqual(json.asString($rec, "/error"), "boom");
        testing.assertEqual(json.asString($rec, "/queue"), "mail");
    }
    def byHand as Job init Job{queue: "mail", class: "C", args: ["x"], id: "", raw: ""};
    def rec as json.Value init json.decode(failureRecord($byHand, "boom"));
    testing.assertEqual(json.encode(json.get($rec, "/payload")), '{"class":"C","args":["x"]}');
}

func enqueueNamedWith(s as redis.Session, class as string, args as json.Value) {
    enqueueNamed($s, "q", $class, $args);
}
func testEnqueueNamedRefusesWhatIsNoJob() {
    def none as redis.Session;
    testing.assertThrowsArgs("enqueueNamedWith", [$none, "", json.map()], "resque");
    testing.assertThrowsArgs("enqueueNamedWith", [$none, "C", json.list()], "resque");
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

# The wait of reserveBlocking does not count against the session's deadlineMs; a
# reply that arrives after the deadline but in the window is taken.
func testBlockingOutlastsTheDeadline() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def srv as net.Conn init net.accept($listener);
        for (def i in 0..2) {
            net.readBytes($srv, 4096);
            time.sleep(time.fromMilliseconds(300));
            net.writeBytes($srv, encoding.encode("utf-8", "*-1\r\n"));
        }
        net.close($srv);
    };
    def addr as string init net.address($listener);
    def o as redis.Options;
    $o.host = "127.0.0.1";
    $o.port = convert.toInt($addr[strings.lastIndexOf($addr, ":") + 1..]);
    $o.deadlineMs = 100;
    def s as redis.Session init redis.connect($o);
    for (def sec in [5, 0]) {
        testing.assertEqual(reserveBlocking($s, ["q"], $sec).class, "");
    }
    testing.assertEqual($s.deadlineMs, 100);
    task.wait($server);
    net.close($listener);
}

# A big payload that is not text shows its first bytes only.
func testTheHexOfABadPayloadIsCut() {
    try {
        decodeRaw("q", binary.make(5000000, 255));
        throw Error{kind: "missed", message: "a payload that is not UTF-8"};
    } catch (e) {
        testing.assertEqual($e.kind, "resque");
        testing.assertContains($e.message, "in hex: ffff");
        testing.assertTrue(len($e.message) < 400);
    }
}
