# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# zmq_test.j - white-box tests for zmq.j. Run with:
#
#     jennifer test modules/zmq_test.j
#
# Each test pairs two Jennifer sockets on a loopback port: the listener side
# in the test body, the connecting side in a spawned task. zmq.j already `use`s
# net / binary / convert / strings / crypto / maps.
use encoding;
use testing;
use task;
use time;
use os;
use convert;
use math;

func b(s as string) {
    return encoding.encode("utf-8", $s);
}

func str(x as bytes) {
    return encoding.decode("utf-8", $x);
}

func lst(m as Message) {
    def out as list of string init [];
    for (def f in $m.frames) {
        $out[] = str($f);
    }
    return $out;
}

# --- wire format --------------------------------------------------------------

func testGreetingLayout() {
    def g as bytes init greeting("PLAIN", true);
    testing.assertEqual(len($g), 64);
    testing.assertEqual($g[0], 0xff);
    testing.assertEqual($g[9], 0x7f);
    testing.assertEqual([$g[10], $g[11]], [3, 1]);
    testing.assertEqual(str($g[12..17]), "PLAIN");
    testing.assertEqual($g[17], 0);
    testing.assertEqual($g[32], 1);
    testing.assertEqual(greeting("NULL", false)[32], 0);
}

func testFrameEncoding() {
    def short as bytes init encodeFrame(FLAG_MORE, b("hi"));
    testing.assertEqual(len($short), 4);
    testing.assertEqual([$short[0], $short[1]], [1, 2]);
    def big as bytes init encodeFrame(0, binary.make(300, 7));
    testing.assertEqual($big[0], FLAG_LONG);
    testing.assertEqual(beInt($big[1..9]), 300);
    testing.assertEqual(len($big), 309);
    def cmd as bytes init encodeCommand("READY", metadata("REQ", b("me")));
    testing.assertEqual($cmd[0], FLAG_COMMAND);
    def c as Command init parseCommand(Frame{flags: $cmd[0], body: $cmd[2..]});
    testing.assertEqual($c.name, "READY");
    def props as map of string to bytes init parseMetadata($c.data);
    testing.assertEqual(str($props["socket-type"]), "REQ");
    testing.assertEqual(str($props["identity"]), "me");
}

func badMetadata() {
    parseMetadata(b("\u0005Sock"));
}

func unknownKind() {
    connect("XREQ", "127.0.0.1:1");
}

func ipcAddress() {
    connect("REQ", "ipc:///tmp/x");
}

func zeroIdentity() {
    def o as Options init defaultOptions();
    $o.identity = binary.make(3, 0);
    connect("DEALER", "127.0.0.1:1", $o);
}

# A handshake name or value that is not UTF-8 is the peer's protocol
# error, a ZmqError, not an "encoding" error.
func badUtf8() {
    def raw as bytes init b("xx");
    $raw[0] = 0xff;
    $raw[1] = 0xfe;
    return $raw;
}
func metadataNameNotUtf8() {
    def data as bytes;
    $data[] = 2;
    $data = binary.concat($data, badUtf8());
    $data = binary.concat($data, beBytes(0, 4));
    parseMetadata($data);
}
func commandNameNotUtf8() {
    def body as bytes;
    $body[] = 2;
    parseCommand(Frame{flags: FLAG_COMMAND, body: binary.concat($body, badUtf8())});
}
func socketTypeNotUtf8() {
    def l as net.Listener init net.listen("127.0.0.1:0");
    def c as net.Conn init net.connect(net.address($l));
    defer net.close($c);
    defer net.close($l);
    def props as bytes;
    $props[] = 11;
    $props = binary.join([$props, b("Socket-Type"), beBytes(2, 4), badUtf8()]);
    peerFrom($c, "REP", $props, 1, 1000);
}
func errorReasonNotUtf8() {
    def data as bytes;
    $data[] = 2;
    errorReason(binary.concat($data, badUtf8()));
}
func testPeerTextMustBeUtf8() {
    testing.assertThrows("metadataNameNotUtf8", "zmq");
    testing.assertThrows("commandNameNotUtf8", "zmq");
    testing.assertThrows("socketTypeNotUtf8", "zmq");
    testing.assertThrows("errorReasonNotUtf8", "zmq");
}

func testArgumentErrors() {
    testing.assertThrows("badMetadata", "zmq");
    testing.assertThrows("unknownKind", "zmq");
    testing.assertThrows("ipcAddress", "zmq");
    testing.assertThrows("zeroIdentity", "zmq");
    testing.assertEqual(stripScheme("tcp://h:1"), "h:1");
}

# --- socket pairs ---------------------------------------------------------------

func testReqRep() {
    def l as Listener init listen("REP", "127.0.0.1:0");
    def addr as string init address($l);
    def client as task of string init spawn {
        def s as Socket init connect("REQ", $addr);
        sendText($s, "ping");
        def m as Message init receive($s);
        close($s);
        return text($m);
    };
    def srv as Socket init accept($l);
    testing.assertEqual($srv.peerKind, "REQ");
    def req as Message init receive($srv);
    testing.assertEqual(lst($req), ["ping"]);
    testing.assertEqual(len($req.envelope), 0);
    reply($srv, $req, [b("pong")]);
    testing.assertEqual(task.wait($client), "pong");
    close($srv);
    closeListener($l);
}

# PUB sends everything; SUB keeps only what a subscription matches, and a
# multipart topic frame stays with its body.
func testPubSub() {
    def l as Listener init listen("PUB", "127.0.0.1:0");
    def addr as string init address($l);
    def client as task of list of string init spawn {
        def s as Socket init connect("SUB", $addr);
        $s = subscribe($s, "weather.");
        $s = subscribe($s, "news");
        $s = unsubscribe($s, "news");
        def got as list of string init [];
        for (def i in 0..2) {
            def m as Message init receive($s);
            $got[] = str($m.frames[0]) + "=" + str($m.frames[1]);
        }
        close($s);
        return $got;
    };
    def pub as Socket init accept($l);
    send($pub, [b("news"), b("ignored")]);
    send($pub, [b("weather.vienna"), b("12")]);
    send($pub, [b("sport"), b("ignored")]);
    send($pub, [b("weather.graz"), b("14")]);
    testing.assertEqual(task.wait($client), ["weather.vienna=12", "weather.graz=14"]);
    close($pub);
    closeListener($l);
}

# Frames survive as sent: empty ones, and long ones past the 255-byte short form.
func testPushPullMultipart() {
    def l as Listener init listen("PULL", "127.0.0.1:0");
    def addr as string init address($l);
    def big as bytes init binary.make(100000, 65);
    def client as task of null init spawn {
        def s as Socket init connect("PUSH", $addr);
        send($s, [b("a"), emptyBytes(), $big]);
        close($s);
        return;
    };
    def pull as Socket init accept($l);
    def m as Message init receive($pull);
    testing.assertEqual(len($m.frames), 3);
    testing.assertEqual(str($m.frames[0]), "a");
    testing.assertEqual(len($m.frames[1]), 0);
    testing.assertEqual($m.frames[2], $big);
    task.wait($client);
    close($pull);
    closeListener($l);
}

# A ROUTER sees the DEALER's identity as the envelope and addresses it with it.
func testDealerRouter() {
    def l as Listener init listen("ROUTER", "127.0.0.1:0");
    def addr as string init address($l);
    def client as task of string init spawn {
        def o as Options init defaultOptions();
        $o.identity = b("worker-1");
        def s as Socket init connect("DEALER", $addr, $o);
        send($s, [b("job"), b("42")]);
        def m as Message init receive($s);
        close($s);
        return text($m);
    };
    def r as Socket init accept($l);
    testing.assertEqual(str($r.peerIdentity), "worker-1");
    def m as Message init receive($r);
    testing.assertEqual(lst($m), ["job", "42"]);
    testing.assertEqual(str($m.envelope[0]), "worker-1");
    send($r, [b("worker-1"), b("done")]);
    testing.assertEqual(task.wait($client), "done");
    close($r);
    closeListener($l);
}

# A REP socket strips routing frames into the envelope and puts them back on
# the reply, as a REP behind a ROUTER-DEALER broker must.
func testRepKeepsEnvelope() {
    def l as Listener init listen("REP", "127.0.0.1:0");
    def addr as string init address($l);
    def client as task of list of string init spawn {
        def s as Socket init connect("DEALER", $addr);
        send($s, [b("client-7"), emptyBytes(), b("question")]);
        def m as Message init receive($s);
        close($s);
        return lst($m);
    };
    def rep as Socket init accept($l);
    def m as Message init receive($rep);
    testing.assertEqual(lst($m), ["question"]);
    testing.assertEqual(str($m.envelope[0]), "client-7");
    reply($rep, $m, [b("answer")]);
    testing.assertEqual(task.wait($client), ["client-7", "", "answer"]);
    close($rep);
    closeListener($l);
}

# A ROUTER with a peer that sent no identity makes one up, libzmq-style.
func testRouterGeneratesIdentity() {
    def l as Listener init listen("ROUTER", "127.0.0.1:0");
    def addr as string init address($l);
    def client as task of null init spawn {
        def s as Socket init connect("REQ", $addr);
        sendText($s, "hi");
        def m as Message init receive($s);
        close($s);
        return;
    };
    def r as Socket init accept($l);
    testing.assertEqual(len($r.peerIdentity), 5);
    testing.assertEqual($r.peerIdentity[0], 0);
    def m as Message init receive($r);
    testing.assertEqual(len($m.frames[0]), 0); # the REQ's empty delimiter
    reply($r, $m, [emptyBytes(), b("ok")]);
    task.wait($client);
    close($r);
    closeListener($l);
}

# --- PLAIN ------------------------------------------------------------------------

func plainOpts(user as string, pass as string) {
    def o as Options init defaultOptions();
    $o.mechanism = "PLAIN";
    $o.username = $user;
    $o.password = $pass;
    return $o;
}

# Options made without fields normalises to defaultOptions(), so it is the
# omitted argument.
func testEmptyOptionsAreTheDefaults() {
    def none as Options;
    testing.assertEqual(normalized($none), normalized(defaultOptions()));
    def l as Listener init listen("PAIR", "127.0.0.1:0", $none);
    def plain as Listener init listen("PAIR", "127.0.0.1:0");
    testing.assertEqual($l.opts, $plain.opts);
    closeListener($l);
    closeListener($plain);
}

func emptyMechanism() {
    def o as Options;
    $o.mechanism = "";
    return normalized($o);
}
# Options declares the NULL mechanism; an explicit "" is refused.
func testMechanismDefault() {
    def o as Options;
    testing.assertEqual($o.mechanism, "NULL");
    testing.assertThrows("emptyMechanism", "zmq");
}

# listen and connect pass their options on.
func testPlainAccepts() {
    def l as Listener init listen("PAIR", "127.0.0.1:0", plainOpts("admin", "s3cret"));
    def addr as string init address($l);
    def client as task of string init spawn {
        def s as Socket init connect("PAIR", $addr, plainOpts("admin", "s3cret"));
        def m as Message init receive($s);
        close($s);
        return text($m);
    };
    def srv as Socket init accept($l);
    sendText($srv, "welcome");
    testing.assertEqual(task.wait($client), "welcome");
    close($srv);
    closeListener($l);
}

func testPlainRejectsBadPassword() {
    def l as Listener init listen("PAIR", "127.0.0.1:0", plainOpts("admin", "s3cret"));
    def addr as string init address($l);
    def client as task of string init spawn {
        def why as string init "";
        try {
            connect("PAIR", $addr, plainOpts("admin", "guess"));
        } catch (e) {
            $why = $e.kind + ": " + $e.message;
        }
        return $why;
    };
    def kind as string init "";
    try {
        accept($l);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "zmq");
    testing.assertContains(task.wait($client), "invalid username or password");
    closeListener($l);
}

# --- mismatches ----------------------------------------------------------------------

func testIncompatibleTypes() {
    def l as Listener init listen("PULL", "127.0.0.1:0");
    def addr as string init address($l);
    def client as task of string init spawn {
        def why as string init "";
        try {
            connect("REQ", $addr);
        } catch (e) {
            $why = $e.message;
        }
        return $why;
    };
    def msg as string init "";
    try {
        accept($l);
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "cannot talk to a");
    testing.assertTrue(len(task.wait($client)) > 0);
    closeListener($l);
}

func testMechanismMismatch() {
    def l as Listener init listen("PAIR", "127.0.0.1:0", plainOpts("u", "p"));
    def addr as string init address($l);
    def client as task of string init spawn {
        def why as string init "";
        try {
            connect("PAIR", $addr);
        } catch (e) {
            $why = $e.message;
        }
        return $why;
    };
    def msg as string init "";
    try {
        accept($l);
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "mechanism");
    testing.assertContains(task.wait($client), "mechanism");
    closeListener($l);
}

# --- limits, poll and commands ---------------------------------------------------------

func testMessageLimit() {
    def o as Options init defaultOptions();
    $o.maxMessageBytes = 1000;
    def l as Listener init listen("PULL", "127.0.0.1:0", $o);
    def addr as string init address($l);
    def client as task of null init spawn {
        def s as Socket init connect("PUSH", $addr);
        send($s, [binary.make(600, 1), binary.make(600, 2)]);
        close($s);
        return;
    };
    def pull as Socket init accept($l);
    def kind as string init "";
    try {
        receive($pull);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "limit");
    task.wait($client);
    close($pull);
    closeListener($l);
}

# A failure inside a message closes the connection: what is left of it on the
# wire (here a whole frame inside the body) never comes back as a message.
func testAFailureInsideAMessageClosesTheConnection() {
    def l as Listener init listen(
        "PULL",
        "127.0.0.1:0",
        Options{
            mechanism: "NULL",
            username: "",
            password: "",
            identity: emptyBytes(),
            timeoutMs: 1000,
            maxMessageBytes: 100
        });
    def addr as string init address($l);
    def inner as bytes init encodeFrame(0, b("forged"));
    for (def what in ["limit", "timeout"]) {
        for (def polled in [true, false]) {
            def dial as task of Socket init spawn {
                return connect("PUSH", $addr);
            };
            def pull as Socket init accept($l);
            def peer as Socket init task.wait($dial);
            $pull.timeoutMs = 50;
            def wire as bytes;
            if ($what == "limit") {
                $wire[] = 0;
                $wire[] = 200; # over the cap of 100; its body follows
            } else {
                $wire[] = 0;
                $wire[] = 99; # the body stops short
            }
            net.writeBytes($peer.conn, binary.concat($wire, $inner));
            if ($polled) {
                testing.assertThrowsArgs("poll", [$pull, 5000], $what);
                testing.assertThrowsArgs("poll", [$pull, 5000], "closed");
            } else {
                testing.assertThrowsArgs("receive", [$pull], $what);
                testing.assertThrowsArgs("receive", [$pull], "closed");
            }
            close($pull);
            close($peer);
        }
    }
    closeListener($l);
}

# A send to a peer that stops reading times out (Options.timeoutMs) and closes
# the connection, since part of the message may be out.
func testASendToAStalledPeerTimesOut() {
    def l as Listener init listen("PULL", "127.0.0.1:0");
    def addr as string init address($l);
    def dial as task of Socket init spawn {
        return connect("PUSH", $addr);
    };
    def pull as Socket init accept($l);
    def push as Socket init task.wait($dial);
    $push.timeoutMs = 5;
    testing.assertThrowsArgs("send", [$push, [binary.make(33554432)]], "timeout");
    testing.assertThrowsArgs("sendText", [$push, "next"], "closed");
    close($push);
    close($pull);
    closeListener($l);
}

# poll comes back empty when nothing arrives; a PING is answered with a PONG
# carrying its context, and the message behind it is delivered.
func testPollAndPing() {
    def l as Listener init listen("PAIR", "127.0.0.1:0");
    def addr as string init address($l);
    def dial as task of Socket init spawn {
        return connect("PAIR", $addr);
    };
    def srv as Socket init accept($l);
    def peer as Socket init task.wait($dial);
    testing.assertEqual(len(poll($srv, 20)), 0);
    def ping as bytes init beBytes(0, 2);
    net.writeBytes($peer.conn, encodeCommand("PING", binary.concat($ping, b("ctx"))));
    sendText($peer, "after");
    def got as list of Message init poll($srv, 2000);
    if (len($got) == 0) {
        $got = poll($srv, 2000);
    }
    testing.assertEqual(text($got[0]), "after");
    def pong as Command init parseCommand(readFrame($peer.conn, 100));
    testing.assertEqual($pong.name, "PONG");
    testing.assertEqual(str($pong.data), "ctx");
    close($peer);
    close($srv);
    closeListener($l);
}

func pollNegative() {
    def l as Listener init listen("PAIR", "127.0.0.1:0");
    def addr as string init address($l);
    def dial as task of Socket init spawn {
        return connect("PAIR", $addr);
    };
    def srv as Socket init accept($l);
    def peer as Socket init task.wait($dial);
    defer closeListener($l);
    defer close($srv);
    defer close($peer);
    return poll($srv, -1);
}

# poll(s, 0) checks without blocking: empty on an idle socket, the message once
# one has arrived. A negative timeout is a ZmqError, not a blocking read.
func testPollZeroDoesNotBlock() {
    def l as Listener init listen("PAIR", "127.0.0.1:0");
    def addr as string init address($l);
    def dial as task of Socket init spawn {
        return connect("PAIR", $addr);
    };
    def srv as Socket init accept($l);
    def peer as Socket init task.wait($dial);
    def t0 as time.Time init time.now();
    testing.assertEqual(len(poll($srv, 0)), 0);
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(1000));
    sendText($peer, "ready");
    # poll until it arrives; 10 s is the failure bound
    def deadline as time.Time init time.add(time.now(), time.fromSeconds(10));
    def got as list of Message init poll($srv, 0);
    while (len($got) == 0 and time.before(time.now(), $deadline)) {
        time.sleep(time.fromMilliseconds(5));
        $got = poll($srv, 0);
    }
    testing.assertEqual(len($got), 1);
    testing.assertEqual(text($got[0]), "ready");
    testing.assertThrows("pollNegative", "zmq");
    close($peer);
    close($srv);
    closeListener($l);
}

func testWrongDirection() {
    def l as Listener init listen("PULL", "127.0.0.1:0");
    def addr as string init address($l);
    def dial as task of Socket init spawn {
        return connect("PUSH", $addr);
    };
    def pull as Socket init accept($l);
    def push as Socket init task.wait($dial);
    def msg as string init "";
    try {
        sendText($pull, "x");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "cannot send");
    try {
        receive($push);
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "cannot receive");
    close($push);
    close($pull);
    closeListener($l);
}

func plainNoPassword() {
    def o as Options init defaultOptions();
    $o.mechanism = "PLAIN";
    $o.username = "u";
    return normalized($o);
}
# A PLAIN socket without a password would let a listener accept anyone.
func testPlainNeedsPassword() {
    testing.assertThrows("plainNoPassword", "zmq");
}

# PLAIN sends its credentials in clear text, so an address that is not loopback
# is refused, before connecting or listening, unless allowInsecureAuth is set
# (0.0.0.0:0 is every interface; an IPv4-mapped 127.0.0.1 stands for a host that
# is no loopback name to the check). NULL has nothing to protect.
func testPlainNeedsLoopbackOrTheOptIn() {
    def o as Options init plainOpts("admin", "s3cret");
    for (def addr in ["0.0.0.0:0", ":0", "tcp://[::ffff:127.0.0.1]:0", "nohost"]) {
        testing.assertThrowsArgs("listen", ["PAIR", $addr, $o], "zmq");
        testing.assertThrowsArgs("connect", ["PAIR", $addr, $o], "zmq");
    }
    $o.allowInsecureAuth = true; # lint-disable: L124
    closeListener(listen("PAIR", "[::ffff:127.0.0.1]:0", $o));
    testing.assertThrowsArgs("connect", ["PAIR", "[::ffff:127.0.0.1]:1", $o], "net");
    closeListener(listen("PAIR", "[::ffff:127.0.0.1]:0"));
}

# A peer's ERROR command is a ZmqError with the peer's reason; another failure
# has none.
func testAHandshakeRefusalCarriesTheReason() {
    def data as bytes init encoding.encode("utf-8", "\u000eaccess denied!");
    $data[0] = 14;
    def e as ZmqError init handshakeRefusal($data);
    testing.assertEqual($e.kind, "zmq");
    testing.assertEqual($e.peerReason, "access denied!");
    testing.assertEqual($e.message, "zmq: peer refused the handshake: access denied!");
    try {
        fail("expected READY");
        throw Error{kind: "missed", message: "a local failure"};
    } catch (err) {
        testing.assertEqual($err.peerReason, "");
    }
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

# Socket.timeoutMs and maxMessageBytes read like the Options fields: 0 is the
# default, math.MAX_INT none, a negative value throws "zmq".
func negativeSocketTimeout() {
    netTimeout(-1);
}

func negativeSocketCap() {
    messageCap(-1);
}

func negativeOptionsTimeout() {
    def o as Options;
    $o.timeoutMs = -1;
    return normalized($o);
}

func testSocketLimitsFollowTheCapRule() {
    testing.assertEqual(netTimeout(0), DEFAULT_TIMEOUT_MS);
    testing.assertEqual(netTimeout(0), 5000);
    testing.assertEqual(netTimeout(math.MAX_INT), 0);
    testing.assertEqual(netTimeout(250), 250);
    testing.assertEqual(messageCap(0), DEFAULT_MAX_MESSAGE_BYTES);
    testing.assertEqual(messageCap(math.MAX_INT), math.MAX_INT);
    testing.assertEqual(messageCap(1000), 1000);
    testing.assertThrows("negativeSocketTimeout", "zmq");
    testing.assertThrows("negativeSocketCap", "zmq");
    testing.assertThrows("negativeOptionsTimeout", "zmq");
}

# math.MAX_INT is accepted for both Options fields and kept on the socket; a
# message still arrives, poll(s, math.MAX_INT) waits with no deadline, and a
# socket whose maxMessageBytes is 0 reads it as the default cap.
func testMaxIntOptions() {
    def o as Options;
    $o.timeoutMs = math.MAX_INT;
    $o.maxMessageBytes = math.MAX_INT;
    def n as Options init normalized($o);
    testing.assertEqual($n.timeoutMs, math.MAX_INT);
    testing.assertEqual($n.maxMessageBytes, math.MAX_INT);
    def l as Listener init listen("PAIR", "127.0.0.1:0", $o);
    def addr as string init address($l);
    def dial as task of Socket init spawn {
        return connect("PAIR", $addr, $o);
    };
    def srv as Socket init accept($l);
    def peer as Socket init task.wait($dial);
    testing.assertEqual($srv.timeoutMs, math.MAX_INT);
    testing.assertEqual($srv.maxMessageBytes, math.MAX_INT);
    send($peer, [binary.make(2000, 7), binary.make(3000, 8)]);
    def got as list of Message init poll($srv, math.MAX_INT);
    testing.assertEqual(len($got), 1);
    testing.assertEqual(len($got[0].frames[1]), 3000);
    def zero as Socket init $srv;
    $zero.timeoutMs = 0;
    $zero.maxMessageBytes = 0;
    sendText($peer, "zero");
    testing.assertEqual(text(receive($zero)), "zero");
    sendText($peer, "polled");
    testing.assertEqual(text(poll($zero, 2000)[0]), "polled");
    close($peer);
    close($srv);
    closeListener($l);
}

# afterFrames is the error kind of a PULL socket's receive once its peer has sent
# `wire`; the failure closes the connection.
func afterFrames(wire as bytes) as string {
    def l as Listener init listen("PULL", "127.0.0.1:0");
    def dial as task of Socket init spawn {
        return connect("PUSH", address($l));
    };
    def pull as Socket init accept($l);
    def peer as Socket init task.wait($dial);
    net.writeBytes($peer.conn, $wire);
    def kind as string init "none";
    try {
        receive($pull);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertThrowsArgs("receive", [$pull], "closed");
    close($peer);
    closeListener($l);
    return $kind;
}

# What ZMTP does not allow after the handshake is refused: a command inside a
# message, a command with MORE, a reserved flag bit, a PING context over 16 bytes;
# a command is capped at 64 KiB whatever the message cap.
func testFramesThatBreakTheGrammar() {
    def ping as bytes init encodeCommand("PING", binary.make(18, 0));
    testing.assertEqual(afterFrames(binary.concat(encodeFrame(FLAG_MORE, b("a")), $ping)), "zmq");
    testing.assertEqual(afterFrames(encodeFrame(FLAG_COMMAND | FLAG_MORE, b("x"))), "zmq");
    testing.assertEqual(afterFrames(encodeFrame(8, b("x"))), "zmq");
    testing.assertEqual(afterFrames(encodeCommand("PING", binary.make(19, 0))), "zmq");
    testing.assertEqual(afterFrames(encodeCommand("PING", binary.make(65536, 0))), "limit");
}

# With acceptConn and handshakeOn a silent peer holds up only its own task.
func testASilentPeerDoesNotHoldUpTheNext() {
    def o as Options init defaultOptions();
    $o.timeoutMs = 300000;
    def l as Listener init listen("PULL", "127.0.0.1:0", $o);
    def silent as net.Conn init net.connect(address($l));
    def first as net.Conn init acceptConn($l);
    def stalled as task of bool init spawn {
        try {
            handshakeOn($l, $first);
        } catch (e) { # lint-disable: L103
            return true; # reset or closed by the peer
        }
        return false;
    };
    def dial as task of Socket init spawn {
        return connect("PUSH", address($l));
    };
    def pull as Socket init handshakeOn($l, acceptConn($l));
    def push as Socket init task.wait($dial);
    send($push, [b("x")]);
    testing.assertEqual(receive($pull).frames[0], b("x"));
    net.close($silent);
    testing.assertTrue(task.wait($stalled));
    close($push);
    close($pull);
    closeListener($l);
}
