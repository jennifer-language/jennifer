# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# websocket_test.j - white-box tests for websocket.j. Run with:
#
#     jennifer test modules/websocket_test.j
#
# These exercise the pure handshake-accept computation, URL parsing, and frame
# encoding / masking with no network; the live handshake + send / receive round
# trip is driven against a minimal WebSocket server in the Go suite
# (cmd/jennifer/websocket_test.go). websocket.j already `use`s net / strings /
# convert / hash / encoding / math, so the overlay only adds testing. The
# handshake options and the frame checks run against a raw `net` server below.
use encoding;
use testing;
use task;

# hex renders a bytes value as lowercase hex for byte-exact assertions.
func hex(b as bytes) {
    return encoding.toText("hex", $b);
}

func testAcceptRfcVector() {
    # The canonical RFC 6455 section 1.3 example.
    testing.assertEqual(acceptFor("dGhlIHNhbXBsZSBub25jZQ=="), "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=");
}

func testParseUrlPlain() {
    def t as Target init parseUrl("ws://example.com/chat");
    testing.assertTrue(not $t.secure);
    testing.assertEqual($t.host, "example.com");
    testing.assertEqual($t.port, 80);
    testing.assertEqual($t.path, "/chat");
}

func testParseUrlSecureWithPort() {
    def t as Target init parseUrl("wss://host.local:8443/a/b");
    testing.assertTrue($t.secure);
    testing.assertEqual($t.host, "host.local");
    testing.assertEqual($t.port, 8443);
    testing.assertEqual($t.path, "/a/b");
}

func testParseUrlNoPathDefaults() {
    def t as Target init parseUrl("ws://h:9001");
    testing.assertEqual($t.port, 9001);
    testing.assertEqual($t.path, "/");
}

func testEncodeSmallTextFrame() {
    # "Hi" masked with 01 02 03 04: FIN|text=0x81, MASK|len2=0x82, mask, then
    # 0x48^01=0x49, 0x69^02=0x6b.
    def mask as bytes init encoding.fromText("hex", "01020304");
    def frame as bytes init encodeFrameMasked(OP_TEXT, encoding.encode("utf-8", "Hi"), $mask);
    testing.assertEqual(hex($frame), "818201020304496b");
}

func testEncodeMediumFrameLength() {
    # A 200-byte payload uses the 16-bit length form: 0x80|126, then 0x00 0xC8.
    def payload as bytes;
    def i as int init 0;
    while ($i < 200) {
        $payload[] = 65;
        $i = $i + 1;
    }
    def mask as bytes init encoding.fromText("hex", "00000000");
    def frame as bytes init encodeFrameMasked(OP_BINARY, $payload, $mask);
    # header: 82 (FIN|binary), FE (MASK|126), 00 C8 (200), then 4 mask bytes
    testing.assertEqual($frame[0], 0x82);
    testing.assertEqual($frame[1], 0xfe);
    testing.assertEqual($frame[2], 0x00);
    testing.assertEqual($frame[3], 0xc8);
    # zero mask leaves payload unchanged: first data byte after the 4-byte mask
    testing.assertEqual($frame[8], 65);
    testing.assertEqual(len($frame), 2 + 2 + 4 + 200);
}

func testEncodeCloseFrameOpcode() {
    def mask as bytes init encoding.fromText("hex", "00000000");
    def empty as bytes;
    def frame as bytes init encodeFrameMasked(OP_CLOSE, $empty, $mask);
    # 88 = FIN|close, 80 = MASK|len0, then 4 mask bytes
    testing.assertEqual(hex($frame), "888000000000");
}

func testMakeKeyLength() {
    # 16 random bytes -> 24-char base64 (ends with "==").
    def key as string init makeKey();
    testing.assertEqual(len($key), 24);
    testing.assertTrue(strings.endsWith($key, "=="));
}

# ---- CRLF injection in the handshake URL ----

func injectUrl() {
    parseUrl("ws://example.com/path\r\nX-Injected: 1");
}
func testUrlRejectsCrlf() {
    testing.assertThrows("injectUrl", "websocket");
}
func testCleanUrlParsed() {
    def t as Target init parseUrl("ws://example.com/chat");
    testing.assertEqual($t.host, "example.com");
    testing.assertEqual($t.path, "/chat");
}

# --- URL parsing ---

func testParseUrlForms() {
    def v6 as Target init parseUrl("ws://[::1]:8080/x");
    testing.assertEqual($v6.host, "[::1]");
    testing.assertEqual($v6.port, 8080);
    def q as Target init parseUrl("wss://h?token=1#frag");
    testing.assertEqual($q.host, "h");
    testing.assertEqual($q.path, "/?token=1");
    testing.assertEqual(parseUrl("ws://h/p#f").path, "/p");
}

func urlNoHost() {
    parseUrl("ws:///x");
}

func urlBadPort() {
    parseUrl("ws://h:abc/");
}

func urlPortRange() {
    parseUrl("ws://h:70000/");
}

func urlCredentials() {
    parseUrl("ws://user:pw@h/");
}

func urlOpenBracket() {
    parseUrl("ws://[::1/");
}

func urlSpace() {
    parseUrl("ws://h/a b");
}

func testParseUrlRefuses() {
    for (def f in [
        "urlNoHost",
        "urlBadPort",
        "urlPortRange",
        "urlCredentials",
        "urlOpenBracket",
        "urlSpace"
    ]) {
        testing.assertThrows($f, "websocket");
    }
}

# --- option checks ---

func optionsWith(headers as map of string to string, protocols as list of string) {
    def o as Options init defaultOptions();
    $o.headers = $headers;
    $o.protocols = $protocols;
    return $o;
}

func optOwnedHeader() {
    checkOptions(optionsWith({"Sec-WebSocket-Extensions": "permessage-deflate"}, []));
}

func optHostHeader() {
    checkOptions(optionsWith({"HOST": "evil"}, []));
}

func optBadName() {
    checkOptions(optionsWith({"X Key": "v"}, []));
}

func optCrlfValue() {
    checkOptions(optionsWith({"X-Key": "v\r\nX-Injected: 1"}, []));
}

func optBadProtocol() {
    checkOptions(optionsWith({}, ["graphql ws"]));
}

func optNegativeTimeout() {
    def o as Options init defaultOptions();
    $o.timeoutMs = -1;
    connect("ws://127.0.0.1:1/", $o);
}

func testCheckOptions() {
    checkOptions(optionsWith(
        {"x-api-key": "k\tv", "Authorization": "Bearer t"},
        ["graphql-transport-ws"]));
    for (def f in [
        "optOwnedHeader",
        "optHostHeader",
        "optBadName",
        "optCrlfValue",
        "optBadProtocol",
        "optNegativeTimeout"
    ]) {
        testing.assertThrows($f, "websocket");
    }
    testing.assertTrue(hasToken("keep-alive, Upgrade", "upgrade"));
    testing.assertFalse(hasToken("keep-alive", "upgrade"));
}

# A minVersion net refuses shows tlsOptions reaches net.connect: "runtime"
# before the dial, not a refused connection.
func tlsBadMinVersion() {
    def o as Options;
    $o.tlsOptions.minVersion = "1.1";
    connect("wss://127.0.0.1:1/", $o);
}

# Options.tlsOptions reaches the wss:// dial.
func testTlsOptions() {
    testing.assertThrows("tlsBadMinVersion", "runtime");
}

# connectOptions was removed in 0.30.0: calling it is an error.
func testRemovedConnectOptions() {
    def msg as string init "defined";
    try {
        testing.assertThrowsArgs("connectOptions", [], "websocket");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "function \"connectOptions\" is not defined");
}

# Options.caCert and Options.skipVerify were removed in 0.30.0 (tlsOptions
# holds them): setting one is an error.
func testRemovedTlsFields() {
    def o as Options;
    def msg as string init "set";
    try {
        $o.caCert = encoding.encode("utf-8", "pem"); # lint-disable: L123
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "struct \"Options\" has no field \"caCert\"");
    $msg = "set";
    try {
        $o.skipVerify = true; # lint-disable: L123
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "struct \"Options\" has no field \"skipVerify\"");
}

# --- a raw server for the handshake and frame checks ---

# serverFrame builds one unmasked frame, as a server sends it.
func serverFrame(first as int, payload as bytes) {
    def f as bytes;
    $f[] = $first;
    def n as int init len($payload);
    if ($n < 126) {
        $f[] = $n;
    } else {
        $f[] = 126;
        $f[] = ($n >> 8) & 0xff;
        $f[] = $n & 0xff;
    }
    return binary.concat($f, $payload);
}

# fakeServer answers one handshake with `respHeaders` after the accept key,
# then sends `frame`, or, when `frame` is empty, the request it got as a text
# message. It then waits for the client to hang up.
func fakeServer(listener as net.Listener, respHeaders as string, frame as bytes) {
    try {
        def srv as net.Conn init net.accept($listener);
        def got as bytes;
        while (not binary.contains($got, encoding.encode("utf-8", "\r\n\r\n"))) {
            def more as bytes init net.readBytes($srv, 4096);
            if (len($more) == 0) {
                net.close($srv);
                return;
            }
            $got = binary.concat($got, $more);
        }
        def req as string init encoding.decode("utf-8", $got);
        def key as string init headerValue(strings.split($req, "\r\n"), "sec-websocket-key");
        def head as string init "HTTP/1.1 101 Switching Protocols\r\nSec-WebSocket-Accept: " +
            acceptFor($key) + "\r\n" + $respHeaders + "\r\n";
        net.writeBytes($srv, encoding.encode("utf-8", $head));
        if (len($frame) > 0) {
            net.writeBytes($srv, $frame);
        } else {
            net.writeBytes($srv, serverFrame(0x81, $got));
        }
        net.readBytes($srv, 1);
        net.close($srv);
    } catch (e) { # lint-disable: L103
        # the client hung up first
    }
}

def const UPGRADE as string init "Upgrade: websocket\r\nConnection: Upgrade\r\n";

# scenario connects to a fakeServer and returns the received message's text,
# or, with receiveIt false, the negotiated subprotocol.
func scenario(respHeaders as string, frame as bytes, o as Options, receiveIt as bool) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        fakeServer($listener, $respHeaders, $frame);
    };
    defer task.wait($server);
    defer net.close($listener);
    def c as Conn init connect("ws://" + net.address($listener) + "/live", $o);
    defer net.close($c.socket);
    if ($receiveIt) {
        return receive($c).text;
    }
    return $c.protocol;
}

func noFrame() {
    def b as bytes;
    return $b;
}

func testHandshakeSendsOptions() {
    def o as Options init optionsWith({"x-api-key": "k1"}, ["graphql-transport-ws", "graphql-ws"]);
    def req as string init scenario(
        UPGRADE + "Sec-WebSocket-Protocol: graphql-transport-ws\r\n",
        noFrame(),
        $o,
        true);
    testing.assertContains($req, "GET /live HTTP/1.1\r\n");
    testing.assertContains($req, "x-api-key: k1\r\n");
    testing.assertContains($req, "Sec-WebSocket-Protocol: graphql-transport-ws, graphql-ws\r\n");
    testing.assertEqual(
        scenario(
            UPGRADE + "Sec-WebSocket-Protocol: graphql-transport-ws\r\n",
            noFrame(),
            $o,
            false),
        "graphql-transport-ws");
    testing.assertEqual(scenario(UPGRADE, noFrame(), $o, false), "");
}

func unofferedProtocol() {
    scenario(
        UPGRADE + "Sec-WebSocket-Protocol: mqtt\r\n",
        noFrame(),
        optionsWith({}, ["graphql-transport-ws"]),
        false);
}

func unofferedExtension() {
    scenario(
        UPGRADE + "Sec-WebSocket-Extensions: permessage-deflate\r\n",
        noFrame(),
        defaultOptions(),
        false);
}

func noUpgradeHeader() {
    scenario("Connection: Upgrade\r\n", noFrame(), defaultOptions(), false);
}

func reservedBits() {
    # RSV1 (compression) set on a text frame
    scenario(UPGRADE, serverFrame(0xc1, encoding.encode("utf-8", "x")), defaultOptions(), true);
}

func hugeLength() {
    # a 64-bit length with the top bit set
    scenario(UPGRADE, encoding.fromText("hex", "817fff00000000000001"), defaultOptions(), true);
}

func overCapLength() {
    # high four bytes clear, 2^32 - 1 declared: past the 64 MiB cap
    scenario(UPGRADE, encoding.fromText("hex", "817f00000000ffffffff"), defaultOptions(), true);
}

func testSixtyFourBitLengthOverTheCap() {
    testing.assertThrows("overCapLength", "limit");
}

func badUtf8() {
    scenario(UPGRADE, serverFrame(0x81, encoding.fromText("hex", "c328")), defaultOptions(), true);
}

func maskedFrame() {
    scenario(UPGRADE, encoding.fromText("hex", "818100000000" + "78"), defaultOptions(), true);
}

func unknownOpcode() {
    scenario(UPGRADE, serverFrame(0x83, encoding.encode("utf-8", "x")), defaultOptions(), true);
}

func fragmentedPing() {
    scenario(UPGRADE, serverFrame(0x09, encoding.encode("utf-8", "x")), defaultOptions(), true);
}

func longPing() {
    scenario(UPGRADE, serverFrame(0x89, binary.make(126, 0)), defaultOptions(), true);
}

func strayContinuation() {
    scenario(UPGRADE, serverFrame(0x80, encoding.encode("utf-8", "x")), defaultOptions(), true);
}

func messageInsideMessage() {
    def two as bytes init binary.concat(
        serverFrame(0x01, encoding.encode("utf-8", "a")),
        serverFrame(0x81, encoding.encode("utf-8", "b")));
    scenario(UPGRADE, $two, defaultOptions(), true);
}

# RFC 6455 section 5.5.1: a close body is empty or a 2-byte code first.
func oneByteClose() {
    def one as bytes;
    $one[] = 3;
    scenario(UPGRADE, serverFrame(0x88, $one), defaultOptions(), true);
}

func testTwoByteCloseAccepted() {
    def code as bytes;
    $code[] = 3;
    $code[] = 232;
    testing.assertEqual(scenario(UPGRADE, serverFrame(0x88, $code), defaultOptions(), true), "");
}

# rawHandshakeServer reads one request head and answers it with `resp` as is.
func rawHandshakeServer(listener as net.Listener, resp as bytes) {
    try {
        def srv as net.Conn init net.accept($listener);
        def got as bytes;
        while (not binary.contains($got, encoding.encode("utf-8", "\r\n\r\n"))) {
            def more as bytes init net.readBytes($srv, 4096);
            if (len($more) == 0) {
                net.close($srv);
                return;
            }
            $got = binary.concat($got, $more);
        }
        net.writeBytes($srv, $resp);
        net.readBytes($srv, 1);
        net.close($srv);
    } catch (e) { # lint-disable: L103
        # the client hung up first
    }
}

# A handshake response that is not UTF-8 is a failed handshake, not an
# "encoding" error.
func nonUtf8Handshake() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def resp as bytes init binary.join([
        encoding.encode("utf-8", "HTTP/1.1 101 Sw"),
        encoding.fromText("hex", "ff"),
        encoding.encode("utf-8", "itching\r\n" + UPGRADE + "\r\n")
    ]);
    def server as task of null init spawn {
        rawHandshakeServer($listener, $resp);
    };
    defer task.wait($server);
    defer net.close($listener);
    def c as Conn init connect("ws://" + net.address($listener) + "/", defaultOptions());
    net.close($c.socket);
}

# A message in more than MAX_FRAGMENTS frames is refused with "limit" (each
# frame costs a read, so tiny fragments would hold receive far past its cap).
func tooManyFragments() {
    def one as bytes init binary.make(1, 0x61);
    def cont as bytes init serverFrame(0x00, $one);
    def parts as list of bytes init [serverFrame(0x01, $one)];
    # 65536 is MAX_FRAGMENTS: with the first and last frames, one too many.
    for (def i in 0..65536) {
        $parts[] = $cont;
    }
    $parts[] = serverFrame(0x80, $one);
    scenario(UPGRADE, binary.join($parts), defaultOptions(), true);
}

func testNonUtf8HandshakeRefused() {
    testing.assertThrows("nonUtf8Handshake", "websocket");
}

func testFragmentCountCapped() {
    testing.assertThrows("tooManyFragments", "limit");
}

# a ping between two fragments is answered and the message still assembles
func testFragmentsAroundPing() {
    def frames as bytes init binary.join([
        serverFrame(0x01, encoding.encode("utf-8", "he")),
        serverFrame(0x89, encoding.encode("utf-8", "p")),
        serverFrame(0x80, encoding.encode("utf-8", "llo"))
    ]);
    testing.assertEqual(scenario(UPGRADE, $frames, defaultOptions(), true), "hello");
}

func testHandshakeAndFramesRefused() {
    for (def f in [
        "unofferedProtocol",
        "unofferedExtension",
        "noUpgradeHeader",
        "reservedBits",
        "badUtf8",
        "maskedFrame",
        "unknownOpcode",
        "fragmentedPing",
        "longPing",
        "strayContinuation",
        "messageInsideMessage",
        "oneByteClose"
    ]) {
        testing.assertThrows($f, "websocket");
    }
    # a frame over the size cap is a reached limit, not a protocol error
    testing.assertThrows("hugeLength", "limit");
}

# A server that drops the connection mid-frame is kind "closed".
func testAPeerCloseMidFrameIsClosed() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        net.writeBytes($conn, encoding.encode("utf-8", "AB"));
        net.close($conn);
    };
    def c as net.Conn init net.connect(net.address($listener));
    try {
        readN($c, 8);
        throw Error{kind: "missed", message: "a close mid-frame"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    task.wait($server);
    net.close($c);
    net.close($listener);
}

# Many tiny and empty fragments, across the FRAGMENT_BATCH joins, assemble in
# order (a peer's 1-byte fragments must not cost a list entry each).
func testManySmallFragments() {
    def parts as list of bytes init [serverFrame(0x02, binary.make(1, 0))];
    def want as list of bytes init [binary.make(1, 0)];
    for (def i in 1..2500) {
        def b as bytes;
        $b[] = $i & 0xff;
        $parts[] = serverFrame(0x00, $b);
        $parts[] = serverFrame(0x00, noFrame());
        $want[] = $b;
    }
    $parts[] = serverFrame(0x80, encoding.encode("utf-8", "z"));
    $want[] = encoding.encode("utf-8", "z");
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        fakeServer($listener, UPGRADE, binary.join($parts));
    };
    def c as Conn init connect("ws://" + net.address($listener) + "/", defaultOptions());
    def m as Message init receive($c);
    net.close($c.socket);
    task.wait($server);
    net.close($listener);
    testing.assertEqual($m.kind, "binary");
    testing.assertEqual(hex($m.data), hex(binary.join($want)));
}

# Conn.timeoutMs reads like Options.timeoutMs: 0 is the 30 s default,
# math.MAX_INT no deadline (net's 0), a negative value throws "websocket".
func negativeConnTimeout() {
    netTimeout(-1);
}

func testConnTimeoutFollowsTheCapRule() {
    testing.assertEqual(netTimeout(0), DEFAULT_TIMEOUT_MS);
    testing.assertEqual(netTimeout(0), 30000);
    testing.assertEqual(netTimeout(math.MAX_INT), 0);
    testing.assertEqual(netTimeout(250), 250);
    testing.assertThrows("negativeConnTimeout", "websocket");
}

# pair is a client Conn with a 50 ms timeout and its server's socket.
def struct Pair {
    client as Conn,
    server as net.Conn
};
func pair() as Pair {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def socket as net.Conn init net.connect(net.address($listener));
    def server as net.Conn init net.accept($listener);
    net.close($listener);
    return Pair{client: Conn{socket: $socket, timeoutMs: 50, protocol: ""}, server: $server};
}

# A timeout before a message starts keeps the connection, also behind a ping
# (which is answered): the next receive gets the next message.
func testAnIdleTimeoutKeepsTheConnection() {
    def p as Pair init pair();
    testing.assertThrowsArgs("receive", [$p.client], "timeout");
    net.writeBytes($p.server, serverFrame(0x89, encoding.encode("utf-8", "hi")));
    testing.assertThrowsArgs("receive", [$p.client], "timeout");
    net.writeBytes($p.server, serverFrame(0x81, encoding.encode("utf-8", "next")));
    testing.assertEqual(receive($p.client).text, "next");
    testing.assertEqual(net.readN($p.server, 2)[0], 0x8a);
    close($p.client);
    close($p.client);
    net.close($p.server);
}

# A failure once a message has started closes the connection: the rest of the
# payload (here a whole frame) never comes back as a message.
func testAFailureInsideAMessageClosesTheConnection() {
    def forged as bytes init serverFrame(0x81, encoding.encode("utf-8", "admin"));
    def overCap as bytes init encoding.fromText("hex", "817f0000000004000001");
    def stalled as bytes init encoding.fromText("hex", "811b"); # 27 bytes, 7 come
    def between as bytes init serverFrame(0x01, encoding.encode("utf-8", "part"));
    def badPayload as bytes init serverFrame(0x81, encoding.fromText("hex", "ff"));
    def cases as map of string to bytes init {
        "limit": binary.concat($overCap, $forged),
        "timeout": binary.concat($stalled, $forged),
        "websocket": binary.concat($badPayload, $forged)
    };
    for (def kind in $cases) {
        def p as Pair init pair();
        net.writeBytes($p.server, $cases[$kind]);
        testing.assertThrowsArgs("receive", [$p.client], $kind);
        testing.assertThrowsArgs("receive", [$p.client], "closed");
        net.close($p.server);
    }
    def q as Pair init pair();
    net.writeBytes($q.server, $between);
    testing.assertThrowsArgs("receive", [$q.client], "timeout");
    testing.assertThrowsArgs("receive", [$q.client], "closed");
    net.close($q.server);
}

# A failed write closes the connection, since part of the frame may be out.
func testAWriteToAStalledPeerTimesOut() {
    def p as Pair init pair();
    testing.assertThrowsArgs("sendBytes", [$p.client, binary.make(33554432)], "timeout");
    testing.assertThrowsArgs("send", [$p.client, "x"], "closed");
    net.close($p.server);
}

# A close payload is empty, or a code that may be sent and a UTF-8 reason.
func testClosePayloads() {
    for (def ok in ["", "03e8", "03f5", "0bb8", "1387616263"]) {
        checkClose(encoding.fromText("hex", $ok));
    }
    for (def bad in ["03", "03e7", "03ec", "03ed", "03ee", "03f7", "07d0", "1388", "03e8ff"]) {
        testing.assertThrowsArgs("checkClose", [encoding.fromText("hex", $bad)], "websocket");
    }
}

# readWire is readFrame on what a server wrote.
func readWire(wire as bytes) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    defer net.close($listener);
    def c as net.Conn init net.connect(net.address($listener));
    defer net.close($c);
    def srv as net.Conn init net.accept($listener);
    defer net.close($srv);
    net.writeBytes($srv, $wire);
    return len(readFrame($c).payload);
}

# A payload length must be in its shortest form.
func testFrameLengthsAreMinimal() {
    def pad as bytes init binary.make(65536, 0);
    def min16 as bytes init encoding.fromText("hex", "827e007e");
    testing.assertEqual(readWire(binary.concat($min16, $pad[..126])), 126);
    def min64 as bytes init encoding.fromText("hex", "827f0000000000010000");
    testing.assertEqual(readWire(binary.concat($min64, $pad)), 65536);
    for (def bad in ["827e007d", "827e0000", "827f000000000000ffff", "827f0000000000000001"]) {
        testing.assertThrowsArgs("readWire", [encoding.fromText("hex", $bad)], "websocket");
    }
}

# rawConnect connects to a server that answers the handshake with `status`, all
# else being right.
func rawConnect(status as string) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def srv as net.Conn init net.accept($listener);
        def req as string init readHandshakeResponse($srv);
        def key as string init headerValue(strings.split($req, "\r\n"), "sec-websocket-key");
        net.writeBytes(
            $srv,
            encoding.encode(
                "utf-8",
                $status + "\r\n" + UPGRADE + "Sec-WebSocket-Accept: " + acceptFor($key) +
                    "\r\n\r\n"));
        net.close($srv);
    };
    defer task.wait($server);
    defer net.close($listener);
    net.close(connect("ws://" + net.address($listener) + "/").socket);
}

# The handshake is answered in HTTP/1.1.
func testTheHandshakeIsHttp11() {
    rawConnect("HTTP/1.1 101 Switching Protocols");
    for (def line in ["HTTP/1.0 101 x", "HTTP/2 101 x", "ICY 101 x", "HTTP/1.1 200 101"]) {
        testing.assertThrowsArgs("rawConnect", [$line], "websocket");
    }
}
