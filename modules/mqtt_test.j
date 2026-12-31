# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# mqtt_test.j - white-box tests for mqtt.j's pure packet-building helpers. Run:
#
#     jennifer test modules/mqtt_test.j
#
# The overlay splices mqtt.j in front of this file, so the tests reach its
# private encoders / decoders (encodeRemLen, decodeRemLen, putString, frame,
# buildConnect, parsePublish) by bare identifier. The networked connect /
# publish / subscribe / poll round-trip runs against an in-process MQTT-broker
# fake in the Go suite (TestMqttPubSub); the tests at the end run small spawned
# brokers here for the packets that arrive while a call waits for an ack.
use convert;
use encoding;
use testing;
use task;
use channel;
use time;
use math;

# bytesOf builds a bytes value from a list of int byte values (test convenience).
func bytesOf(xs as list of int) {
    def b as bytes;
    for (def x in $xs) {
        $b[] = $x;
    }
    return $b;
}

func testEncodeRemLenBoundaries() {
    testing.assertEqual(encodeRemLen(0), bytesOf([0]));
    testing.assertEqual(encodeRemLen(127), bytesOf([127]));
    testing.assertEqual(encodeRemLen(128), bytesOf([0x80, 1]));
    testing.assertEqual(encodeRemLen(16383), bytesOf([0xff, 0x7f]));
    testing.assertEqual(encodeRemLen(16384), bytesOf([0x80, 0x80, 1]));
}

func testRemLenRoundTrip() {
    def cases as list of int init [0, 1, 127, 128, 8192, 16383, 16384, 2097151];
    for (def n in $cases) {
        def enc as bytes init encodeRemLen($n);
        def dec as DecodedLen init decodeRemLen($enc, 0);
        testing.assertEqual($dec.value, $n);
        testing.assertEqual($dec.size, len($enc));
    }
}

# A malformed remaining-length with a 5th continuation byte (all high bits set)
# is rejected typed, not looped / overflowed.
func testRemLenTooLongRejected() {
    def bad as bytes init bytesOf([0xff, 0xff, 0xff, 0xff, 0xff]);
    def threw as bool init false;
    def kind as string init "";
    try {
        decodeRemLen($bad, 0);
    } catch (e) {
        $threw = true;
        $kind = $e.kind;
    }
    testing.assertTrue($threw);
    testing.assertEqual($kind, "mqtt");
}

func testPutStringPrefix() {
    def b as bytes;
    testing.assertEqual(putString($b, "MQTT"), bytesOf([0, 4, 77, 81, 84, 84]));
}

func testBuildConnectBytes() {
    def opts as Options init Options{
        host: "h",
        port: 1883,
        clientId: "a",
        keepaliveSec: 60,
        security: transport.Security.None,
        username: "",
        password: "",
        will: noWill(),
        resumeSession: false,
        maxPending: 0,
        maxPendingBytes: 0
    };
    # [type 0x10][remlen 13][vh: "MQTT" level 4 flags 0x02 keepalive 60][pl: "a"]
    def want as bytes init bytesOf([16, 13, 0, 4, 77, 81, 84, 84, 4, 2, 0, 60, 0, 1, 97]);
    testing.assertEqual(buildConnect($opts), $want);
}

func testBuildConnectSetsCredentialFlags() {
    def opts as Options init Options{
        host: "h",
        port: 1883,
        clientId: "a",
        keepaliveSec: 0,
        security: transport.Security.None,
        username: "u",
        password: "p",
        will: noWill(),
        resumeSession: false,
        maxPending: 0,
        maxPendingBytes: 0
    };
    def packet as bytes init buildConnect($opts);
    # flags byte sits after the 6-byte "MQTT" string and the 1-byte level, at
    # offset 2 (header+remlen) + 6 + 1 = 9: clean-session|username|password.
    testing.assertEqual($packet[9], 0x02 | 0x80 | 0x40);
}

func testFrameAssembly() {
    def vh as bytes;
    $vh = putString($vh, "a");
    def frame as bytes init frame(0x30, $vh, bytesOf([1, 2]));
    testing.assertEqual($frame, bytesOf([48, 5, 0, 1, 97, 1, 2]));
}

func testParsePublishQosZero() {
    # body = topic "t/x" (length-prefixed) + payload "hi"
    def body as bytes init bytesOf([0, 3, 116, 47, 120, 104, 105]);
    def pkt as Packet init Packet{typ: 3, flags: 0, body: $body};
    def m as Message init parsePublish($pkt);
    testing.assertEqual($m.topic, "t/x");
    testing.assertEqual(encoding.decode("utf-8", $m.payload), "hi");
}

func testParsePublishSkipsPacketIdAtQosOne() {
    # QoS 1 PUBLISH: flags 0x02, body = topic "a" + packet-id (2 bytes) + "hi"
    def body as bytes init bytesOf([0, 1, 97, 0, 5, 104, 105]);
    def pkt as Packet init Packet{typ: 3, flags: 0x02, body: $body};
    def m as Message init parsePublish($pkt);
    testing.assertEqual($m.topic, "a");
    testing.assertEqual(encoding.decode("utf-8", $m.payload), "hi");
}

# ---- read cap (DoS from an attacker-declared packet length) ----
func testPacketCapRejectsOversized() {
    testing.assertThrows("overPacketCap", "limit");
}
func overPacketCap() {
    capPacket(MAX_PACKET_BYTES + 1);
}
func testPacketCapAllowsAtLimit() {
    capPacket(MAX_PACKET_BYTES);
    testing.assertTrue(true);
}

# ---- QoS-1 PUBLISH framing (packet id + DUP / retain flags) ----
func testBuildPublishQosZeroNoFlags() {
    # QoS 0, no dup / retain: header 0x30, topic "a", payload "hi".
    def got as bytes init buildPublish("a", bytesOf([104, 105]), 0, 0, false, false);
    testing.assertEqual($got, bytesOf([48, 5, 0, 1, 97, 104, 105]));
}
func testBuildPublishQosOneWithPacketIdAndFlags() {
    # QoS 1 + DUP + retain: header 0x30|0x08|0x02|0x01 = 0x3B (59); the 2-byte
    # packet id (5) follows the topic; payload "hi".
    def got as bytes init buildPublish("a", bytesOf([104, 105]), 1, 5, true, true);
    testing.assertEqual($got, bytesOf([59, 7, 0, 1, 97, 0, 5, 104, 105]));
}
func testBuildPublishRetainOnlyFlag() {
    # QoS 0, retain set (no DUP, no packet id): header 0x30|0x01 = 0x31 (49).
    def got as bytes init buildPublish("a", bytesOf([104, 105]), 0, 0, false, true);
    testing.assertEqual($got, bytesOf([49, 5, 0, 1, 97, 104, 105]));
}
func testPublishPacketIdExtraction() {
    # QoS 1 PUBLISH body: topic "a" + packet id 5 + payload "hi".
    def q1 as Packet init Packet{typ: 3, flags: 0x02, body: bytesOf([0, 1, 97, 0, 5, 104, 105])};
    testing.assertEqual(publishPacketId($q1), 5);
    # QoS 0 PUBLISH carries no packet id: -1.
    def q0 as Packet init Packet{typ: 3, flags: 0x00, body: bytesOf([0, 1, 97, 104, 105])};
    testing.assertEqual(publishPacketId($q0), -1);
    # A packet id above 255 reads its high byte too.
    def big as Packet init Packet{typ: 3, flags: 0x02, body: bytesOf([0, 1, 97, 0xAB, 0xCD])};
    testing.assertEqual(publishPacketId($big), 0xABCD);
}

# ---- PUBACK build / parse ----
func testBuildPuback() {
    testing.assertEqual(buildPuback(5), bytesOf([64, 2, 0, 5]));
    # 258 = 0x0102 exercises the big-endian split.
    testing.assertEqual(buildPuback(258), bytesOf([64, 2, 1, 2]));
}
func testParsePuback() {
    def a as Packet init Packet{typ: 4, flags: 0, body: bytesOf([0, 5])};
    testing.assertEqual(parsePuback($a), 5);
    def b as Packet init Packet{typ: 4, flags: 0, body: bytesOf([1, 2])};
    testing.assertEqual(parsePuback($b), 258);
    def c as Packet init Packet{typ: 4, flags: 0, body: bytesOf([0xAB, 0xCD])};
    testing.assertEqual(parsePuback($c), 0xABCD);
}
func testPubackRoundTrip() {
    # A built PUBACK's body (after the [type][remlen] fixed header) parses back
    # to the same packet id.
    def full as bytes init buildPuback(4242);
    def body as bytes init bytesOf([$full[2], $full[3]]);
    def pkt as Packet init Packet{typ: 4, flags: 0, body: $body};
    testing.assertEqual(parsePuback($pkt), 4242);
}

# ---- CONNECT with Last-Will + clean-session flags ----
func testBuildConnectFullWithWill() {
    def opts as Options init Options{
        host: "h",
        port: 1883,
        clientId: "a",
        keepaliveSec: 60,
        security: transport.Security.None,
        username: "",
        password: "",
        will: noWill(),
        resumeSession: false,
        maxPending: 0,
        maxPendingBytes: 0
    };
    def will as Will init Will{topic: "w", payload: bytesOf([98, 121, 101]), qos: 1, retain: true};
    # clean-session false, will flag 0x04, will-QoS 1 (0x08), will-retain 0x20
    # => flags 0x2C (44). Payload: clientId "a", will topic "w", will payload "bye".
    def want as bytes init bytesOf([
        16,
        21,
        0,
        4,
        77,
        81,
        84,
        84,
        4,
        44,
        0,
        60,
        0,
        1,
        97,
        0,
        1,
        119,
        0,
        3,
        98,
        121,
        101
    ]);
    testing.assertEqual(buildConnectFull($opts, $will, false), $want);
}
func testBuildConnectFullCleanSessionFlag() {
    def opts as Options init Options{
        host: "h",
        port: 1883,
        clientId: "a",
        keepaliveSec: 0,
        security: transport.Security.None,
        username: "",
        password: "",
        will: noWill(),
        resumeSession: false,
        maxPending: 0,
        maxPendingBytes: 0
    };
    def none as Will init Will{topic: "", payload: bytesOf([]), qos: 0, retain: false};
    # No will, clean-session true => flags byte (offset 9) is 0x02.
    testing.assertEqual(buildConnectFull($opts, $none, true)[9], 0x02);
    # No will, clean-session false => flags byte is 0x00.
    testing.assertEqual(buildConnectFull($opts, $none, false)[9], 0x00);
}
func testBuildConnectFullWillFlagsCombine() {
    def opts as Options init Options{
        host: "h",
        port: 1883,
        clientId: "a",
        keepaliveSec: 0,
        security: transport.Security.None,
        username: "",
        password: "",
        will: noWill(),
        resumeSession: false,
        maxPending: 0,
        maxPendingBytes: 0
    };
    def will as Will init Will{topic: "w", payload: bytesOf([1]), qos: 1, retain: true};
    # clean-session true (0x02) + will (0x04) + will-QoS 1 (0x08) + retain (0x20)
    # => 0x2E (46).
    testing.assertEqual(buildConnectFull($opts, $will, true)[9], 0x2E);
}

# ---- SUBACK granted-QoS parse ----
func testParseSubackQosGranted() {
    def s0 as Packet init Packet{typ: 9, flags: 0, body: bytesOf([0, 1, 0])};
    testing.assertEqual(parseSubackQos($s0), 0);
    def s1 as Packet init Packet{typ: 9, flags: 0, body: bytesOf([0, 1, 1])};
    testing.assertEqual(parseSubackQos($s1), 1);
    # 0x80 signals the broker rejected the subscription.
    def fail as Packet init Packet{typ: 9, flags: 0, body: bytesOf([0, 1, 128])};
    testing.assertEqual(parseSubackQos($fail), 128);
}

func publishWildcard() {
    def e as bytes;
    return buildPublish("a/+/b", $e, 0, 0, false, false);
}
func longTopic() {
    def e as bytes;
    return buildPublish(strings.replicate("t", 70000), $e, 0, 0, false, false);
}
# A publish topic with a wildcard, or a field too long for its 2-byte length
# prefix, is refused instead of desyncing the stream.
func testPublishTopicGuards() {
    testing.assertThrows("publishWildcard", "mqtt");
    testing.assertThrows("longTopic", "mqtt");
}

# A refused CONNACK is an MqttError with the return code, named in the message;
# any other failure has code 0.
func testARefusedConnackIsAnMqttError() {
    def e as MqttError init connackRefusal(5);
    testing.assertEqual($e.kind, "mqtt");
    testing.assertEqual($e.connackCode, 5);
    testing.assertEqual($e.message, "mqtt: connection refused, CONNACK code 5 (not authorized)");
    testing.assertEqual(
        connackRefusal(4).message,
        "mqtt: connection refused, CONNACK code 4 (bad user name or password)");
    testing.assertEqual(connackRefusal(9).message, "mqtt: connection refused, CONNACK code 9");
    try {
        throw mqttError("mqtt: malformed remaining-length (over 4 bytes)");
    } catch (err) {
        testing.assertEqual($err.kind, "mqtt");
        testing.assertEqual($err.connackCode, 0);
        testing.assertEqual($err.topic, "");
    }
}

# A broker that closes the connection mid-packet is kind "closed", passed on
# as net threw it, not re-tagged as an MqttError.
func testAPeerCloseMidPacketIsClosed() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        net.writeBytes($conn, encoding.encode("utf-8", "AB"));
        net.close($conn);
    };
    def c as net.Conn init net.connect(net.address($listener));
    try {
        readN($c, 8);
        throw Error{kind: "missed", message: "a close mid-packet"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    task.wait($server);
    net.close($c);
    net.close($listener);
}

# byteList builds bytes from a list of byte values.
func byteList(values as list of int) {
    def out as bytes;
    for (def v in $values) {
        $out[] = $v;
    }
    return $out;
}

# A broker packet too short for its fields is an MqttError, not a runtime
# slice / read error: a topic length past the body, a missing packet id, a
# QoS of 3, and short PUBACK / SUBACK bodies.
func shortTopic() {
    parsePublish(Packet{typ: 3, flags: 0, body: byteList([0, 50, 0x61])});
}
func missingPacketId() {
    publishPacketId(Packet{typ: 3, flags: 2, body: byteList([0, 1, 0x61])});
}
func qosThree() {
    parsePublish(Packet{typ: 3, flags: 6, body: byteList([0, 1, 0x61, 0, 1])});
}
func emptyPublish() {
    parsePublish(Packet{typ: 3, flags: 0, body: binary.make(0, 0)});
}
func shortPuback() {
    parsePuback(Packet{typ: 4, flags: 0, body: byteList([1])});
}
func shortSuback() {
    parseSubackQos(Packet{typ: 9, flags: 0, body: byteList([0, 1])});
}
func testMalformedPacketsAreMqttErrors() {
    testing.assertThrows("shortTopic", "mqtt");
    testing.assertThrows("missingPacketId", "mqtt");
    testing.assertThrows("qosThree", "mqtt");
    testing.assertThrows("emptyPublish", "mqtt");
    testing.assertThrows("shortPuback", "mqtt");
    testing.assertThrows("shortSuback", "mqtt");
    # a well-formed QoS-1 PUBLISH still parses
    def ok as Packet init Packet{typ: 3, flags: 2, body: byteList([0, 1, 0x61, 0, 7, 0x7a])};
    testing.assertEqual(publishPacketId($ok), 7);
    testing.assertEqual(parsePublish($ok).topic, "a");
}

# A remaining length that keeps its continuation bit past four bytes is
# refused after the fifth byte, not read for as long as the broker sends.
func testEndlessRemainingLengthIsRefused() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        def conn as net.Conn init net.accept($listener);
        net.writeBytes($conn, binary.make(4096, 0xff));
        net.close($conn);
    };
    def c as net.Conn init net.connect(net.address($listener));
    try {
        readRemLen($c);
        throw Error{kind: "missed", message: "an endless remaining length"};
    } catch (e) {
        testing.assertEqual($e.kind, "mqtt");
    }
    task.wait($server);
    net.close($c);
    net.close($listener);
}

# ---- PUBLISH packets that arrive while a call waits for an ack ----

# fakeOptions points a client at a fake broker's listener.
func fakeOptions(listener as net.Listener) {
    def addr as string init net.address($listener);
    def parts as list of string init strings.split($addr, ":");
    return Options{
        host: "127.0.0.1",
        port: convert.toInt($parts[len($parts) - 1]),
        clientId: "t",
        keepaliveSec: 0,
        security: transport.Security.None,
        username: "",
        password: "",
        will: noWill(),
        resumeSession: false,
        maxPending: 0,
        maxPendingBytes: 0
    };
}

# brokerRead reads the next client packet and checks its type.
func brokerRead(conn as net.Conn, typ as int) {
    def h as bytes init readN($conn, 1);
    def pkt as Packet init readPacketBody($conn, $h[0]);
    testing.assertEqual($pkt.typ, $typ);
    return $pkt;
}

# brokerConnack answers the client's CONNECT.
func brokerConnack(conn as net.Conn) {
    brokerRead($conn, 1);
    net.writeBytes($conn, bytesOf([0x20, 2, 0, 0]));
    return null;
}

# A broker that sends a PUBLISH (and a PINGRESP) before the SUBACK, as one does
# for a client that already has subscriptions: subscribe queues the message
# instead of throwing "expected SUBACK", and receive returns it before the one
# that follows on the socket.
func brokerPublishBeforeSuback(listener as net.Listener) {
    def conn as net.Conn init net.accept($listener);
    defer net.close($conn);
    brokerConnack($conn);
    brokerRead($conn, 8);
    net.writeBytes($conn, buildPublish("a", encoding.encode("utf-8", "early"), 0, 0, false, false));
    net.writeBytes($conn, bytesOf([0xd0, 0]));
    net.writeBytes($conn, bytesOf([0x90, 3, 0, 1, 0]));
    net.writeBytes($conn, buildPublish("a", encoding.encode("utf-8", "late"), 0, 0, false, false));
    brokerRead($conn, 14);
    return null;
}
func testSubscribeKeepsAnEarlierPublish() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        return brokerPublishBeforeSuback($listener);
    };
    def c as Client init connect(fakeOptions($listener));
    $c = subscribe($c, "b");
    testing.assertEqual(len($c.subs), 1);
    def first as Message init receive($c);
    testing.assertEqual($first.topic, "a");
    testing.assertEqual(encoding.decode("utf-8", $first.payload), "early");
    def second as Message init receive($c);
    testing.assertEqual(encoding.decode("utf-8", $second.payload), "late");
    disconnect($c);
    task.wait($server);
    net.close($listener);
}

# A broker that delivers a QoS-1 PUBLISH before the PUBACK of the client's own
# QoS-1 publish: publish acknowledges and queues it, poll returns it.
# Returns the packet id the client acknowledged.
func brokerPublishBeforePuback(listener as net.Listener) {
    def conn as net.Conn init net.accept($listener);
    defer net.close($conn);
    brokerConnack($conn);
    def pub as Packet init brokerRead($conn, 3);
    net.writeBytes($conn, buildPublish("cmd", encoding.encode("utf-8", "mid"), 1, 9, false, false));
    net.writeBytes($conn, buildPuback(publishPacketId($pub)));
    def ack as Packet init brokerRead($conn, 4);
    brokerRead($conn, 14);
    return parsePuback($ack);
}
func testPublishQos1KeepsAPublishBeforeItsPuback() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of int init spawn {
        return brokerPublishBeforePuback($listener);
    };
    def c as Client init connect(fakeOptions($listener));
    publishBytes($c, "cmd", encoding.encode("utf-8", "go"), PublishOptions{retain: false, qos: 1});
    def got as list of Message init poll($c, 1000);
    testing.assertEqual(len($got), 1);
    testing.assertEqual($got[0].topic, "cmd");
    testing.assertEqual(encoding.decode("utf-8", $got[0].payload), "mid");
    testing.assertEqual(len(poll($c, 50)), 0);
    disconnect($c);
    testing.assertEqual(task.wait($server), 9);
    net.close($listener);
}

# Messages still queued when the connection drops move to the reconnected
# client, ahead of anything the re-subscribe queues.
func brokerTwoSessions(listener as net.Listener) {
    def first as net.Conn init net.accept($listener);
    brokerConnack($first);
    brokerRead($first, 8);
    net.writeBytes($first, buildPublish("a", encoding.encode("utf-8", "one"), 0, 0, false, false));
    net.writeBytes($first, bytesOf([0x90, 3, 0, 1, 0]));
    net.close($first);
    def second as net.Conn init net.accept($listener);
    defer net.close($second);
    brokerConnack($second);
    brokerRead($second, 8);
    net.writeBytes($second, buildPublish("a", encoding.encode("utf-8", "two"), 0, 0, false, false));
    net.writeBytes($second, bytesOf([0x90, 3, 0, 1, 0]));
    brokerRead($second, 14);
    return null;
}
func testReconnectKeepsQueuedMessages() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        return brokerTwoSessions($listener);
    };
    def c as Client init connect(fakeOptions($listener));
    $c = subscribe($c, "a");
    $c = reconnect($c);
    testing.assertEqual(encoding.decode("utf-8", receive($c).payload), "one");
    testing.assertEqual(encoding.decode("utf-8", receive($c).payload), "two");
    disconnect($c);
    task.wait($server);
    net.close($listener);
}

# A reconnect whose re-subscribe fails leaves the old Client as it was: a
# retry neither hangs on its queue counter nor loses the queued message.
func brokerFailedResubscribe(listener as net.Listener) {
    def first as net.Conn init net.accept($listener);
    brokerConnack($first);
    brokerRead($first, 8);
    net.writeBytes($first, buildPublish("a", encoding.encode("utf-8", "one"), 0, 0, false, false));
    net.writeBytes($first, bytesOf([0x90, 3, 0, 1, 0]));
    net.close($first);
    def second as net.Conn init net.accept($listener);
    brokerConnack($second);
    brokerRead($second, 8);
    net.close($second);
    def third as net.Conn init net.accept($listener);
    defer net.close($third);
    brokerConnack($third);
    brokerRead($third, 8);
    net.writeBytes($third, bytesOf([0x90, 3, 0, 1, 0]));
    brokerRead($third, 14);
    return null;
}
func testAReconnectCanBeRetried() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        return brokerFailedResubscribe($listener);
    };
    def c as Client init connect(fakeOptions($listener));
    $c = subscribe($c, "a");
    def failed as bool init false;
    try {
        $c = reconnect($c);
    } catch (e) {
        $failed = true;
    }
    testing.assertTrue($failed);
    $c = reconnect($c);
    testing.assertEqual(encoding.decode("utf-8", receive($c).payload), "one");
    disconnect($c);
    task.wait($server);
    net.close($listener);
}

# A full queue throws kind "limit" before acknowledging the message.
func overfullQueue() {
    def pending as channel of Message init channel.make(MAX_PENDING);
    def c as Client;
    $c.pending = $pending;
    $c.pendingBytes = pendingCounter();
    def pkt as Packet init Packet{typ: 3, flags: 0, body: bytesOf([0, 1, 97])};
    def i as int init 0;
    while ($i <= MAX_PENDING) {
        queuePublish($c, $pkt);
        $i = $i + 1;
    }
}
func testAFullQueueIsALimit() {
    testing.assertThrows("overfullQueue", "limit");
}

# Three 30 MB payloads are over MAX_PENDING_BYTES (two fit): the third throws
# kind "limit", and taking a queued one frees its bytes again. 30 MB stays
# under jennifer-tiny's 32 MiB binary.make cap, so the module's own cap fires
# on both builds.
func overByteBudget(c as Client) {
    def body as bytes init binary.concat(bytesOf([0, 1, 97]), binary.make(30000000, 0));
    queuePublish($c, Packet{typ: 3, flags: 0, body: $body});
    queuePublish($c, Packet{typ: 3, flags: 0, body: $body});
    queuePublish($c, Packet{typ: 3, flags: 0, body: $body});
}
func testQueuedBytesAreCapped() {
    testing.assertEqual(MAX_PENDING_BYTES, 67108864);
    def c as Client;
    $c.pending = channel.make(MAX_PENDING);
    $c.pendingBytes = pendingCounter();
    def kind as string init "";
    try {
        overByteBudget($c);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "limit");
    testing.assertEqual(channel.size($c.pending), 2);
    testing.assertEqual(len(takePending($c)[0].payload), 30000000);
    def left as int init channel.recv($c.pendingBytes);
    testing.assertEqual($left, 30000000);
    channel.send($c.pendingBytes, $left);
    testing.assertEqual(len(takePending($c)[0].payload), 30000000);
    testing.assertEqual(channel.recv($c.pendingBytes), 0);
}

# ---- Options: will, resumeSession and the queue caps ----

# brokerConnectFlags answers a CONNECT and returns its flags byte (after the
# 6-byte "MQTT" string and the level byte).
func brokerConnectFlags(listener as net.Listener) {
    def conn as net.Conn init net.accept($listener);
    defer net.close($conn);
    def pkt as Packet init brokerRead($conn, 1);
    net.writeBytes($conn, bytesOf([0x20, 2, 0, 0]));
    brokerRead($conn, 14);
    return $pkt.body[7];
}

func willOptions(listener as net.Listener) {
    def o as Options init fakeOptions($listener);
    $o.will = Will{topic: "w", payload: bytesOf([1]), qos: 1, retain: true};
    $o.resumeSession = true;
    return $o;
}

# connect registers opts.will and resumes the session for opts.resumeSession:
# will 0x04, will-QoS 1 0x08, will-retain 0x20, no clean-session bit.
func testConnectHonoursWillAndResumeSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of int init spawn {
        return brokerConnectFlags($listener);
    };
    def c as Client init connect(willOptions($listener));
    testing.assertFalse($c.cleanSession);
    testing.assertEqual($c.will.topic, "w");
    disconnect($c);
    testing.assertEqual(task.wait($server), 0x2C);
    net.close($listener);
}

# A will with a clean session: the CONNECT carries both flags.
func testConnectWillCleanSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of int init spawn {
        return brokerConnectFlags($listener);
    };
    def o as Options init fakeOptions($listener);
    $o.will = Will{topic: "w", payload: bytesOf([1]), qos: 1, retain: true};
    def c as Client init connect($o);
    testing.assertTrue($c.cleanSession);
    testing.assertFalse($c.opts.resumeSession);
    testing.assertEqual($c.opts.will.topic, "w");
    disconnect($c);
    testing.assertEqual(task.wait($server), 0x2E);
    net.close($listener);
}

# connectWith was removed in 0.30.0: calling it is an error.
func testRemovedConnectWith() {
    def msg as string init "defined";
    try {
        testing.assertThrowsArgs("connectWith", [], "mqtt");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "function \"connectWith\" is not defined");
}

# The zero Options is a clean session with no will.
func testBuildConnectZeroOptionsIsClean() {
    def o as Options;
    testing.assertEqual(buildConnect($o)[9], 0x02);
    $o.resumeSession = true;
    testing.assertEqual(buildConnect($o)[9], 0x00);
}

# A client whose opts lower the queue caps.
func cappedClient(maxPending as int, maxPendingBytes as int) {
    def c as Client;
    $c.opts.maxPending = $maxPending;
    $c.opts.maxPendingBytes = $maxPendingBytes;
    $c.pending = channel.make(MAX_PENDING);
    $c.pendingBytes = pendingCounter();
    return $c;
}

func overLoweredQueue() {
    def c as Client init cappedClient(2, 0);
    def pkt as Packet init Packet{typ: 3, flags: 0, body: bytesOf([0, 1, 97])};
    queuePublish($c, $pkt);
    queuePublish($c, $pkt);
    queuePublish($c, $pkt);
}

func overLoweredByteBudget() {
    def c as Client init cappedClient(0, 10);
    def pkt as Packet init Packet{typ: 3, flags: 0, body: bytesOf([0, 1, 97, 1, 2, 3, 4, 5, 6])};
    queuePublish($c, $pkt);
    queuePublish($c, $pkt);
}

func connectNegativeMaxPending() {
    def o as Options;
    $o.maxPending = -1;
    connect($o);
}

# opts.maxPending / maxPendingBytes lower the queue caps ("limit" when
# reached); a negative value is kind "mqtt", thrown before connect dials.
func testQueueCapsAreOptions() {
    testing.assertEqual(MAX_PENDING, 1000);
    testing.assertThrows("overLoweredQueue", "limit");
    testing.assertThrows("overLoweredByteBudget", "limit");
    testing.assertThrows("connectNegativeMaxPending", "mqtt");
}

# A cap above the default raises it: 1001 messages fit under maxPending 1001,
# and math.MAX_INT lifts both caps.
func testQueueCapsRise() {
    def c as Client init cappedClient(MAX_PENDING + 1, math.MAX_INT);
    $c.pending = channel.make(MAX_PENDING + 1);
    def pkt as Packet init Packet{typ: 3, flags: 0, body: bytesOf([0, 1, 97])};
    for (def i in 0..MAX_PENDING + 1) {
        queuePublish($c, $pkt);
    }
    testing.assertEqual(channel.size($c.pending), MAX_PENDING + 1);
    def u as Client init cappedClient(math.MAX_INT, math.MAX_INT);
    queuePublish($u, $pkt);
    testing.assertEqual(channel.size($u.pending), 1);
}

# connect takes math.MAX_INT for both caps; the pending channel then holds up
# to PENDING_CHANNEL_MAX messages.
func testConnectTakesUnlimitedQueueCaps() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of int init spawn {
        return brokerConnectFlags($listener);
    };
    def o as Options init fakeOptions($listener);
    $o.maxPending = math.MAX_INT;
    $o.maxPendingBytes = math.MAX_INT;
    def c as Client init connect($o);
    testing.assertEqual(channel.capacity($c.pending), PENDING_CHANNEL_MAX);
    disconnect($c);
    task.wait($server);
    net.close($listener);
}

# ---- validation, QoS 2, poll(0), packet ids ----

func keepaliveOver16Bits() {
    def o as Options;
    $o.keepaliveSec = 70000;
    buildConnect($o);
}
func keepaliveNegative() {
    def o as Options;
    $o.keepaliveSec = -1;
    buildConnect($o);
}
func willQosThree() {
    def o as Options;
    $o.will = Will{topic: "w", payload: bytesOf([1]), qos: 3, retain: false};
    buildConnect($o);
}
func connectKeepaliveOver16Bits() {
    def o as Options;
    $o.keepaliveSec = 65536;
    connect($o);
}
# A keepalive outside 16 bits and a will QoS outside 0-2 are refused before
# connect dials, instead of a truncated keepalive or a malformed CONNECT.
func testConnectFieldsAreChecked() {
    testing.assertThrows("keepaliveOver16Bits", "mqtt");
    testing.assertThrows("keepaliveNegative", "mqtt");
    testing.assertThrows("willQosThree", "mqtt");
    testing.assertThrows("connectKeepaliveOver16Bits", "mqtt");
    def o as Options;
    $o.keepaliveSec = 65535;
    $o.will = Will{topic: "w", payload: bytesOf([1]), qos: 2, retain: false};
    def p as bytes init buildConnect($o);
    testing.assertEqual([$p[10], $p[11]], [0xff, 0xff]);
    testing.assertEqual($p[9] & 0x18, 0x10);
}

func topicNotUtf8() {
    parsePublish(Packet{typ: 3, flags: 0, body: bytesOf([0, 2, 0xff, 0xfe, 104])});
}
# A PUBLISH topic that is not UTF-8 is the broker's protocol error.
func testPublishTopicMustBeUtf8() {
    testing.assertThrows("topicNotUtf8", "mqtt");
}

func qosTwoPublish() {
    parsePublish(Packet{typ: 3, flags: 4, body: bytesOf([0, 1, 97, 0, 3, 104])});
}
func qosTwoPacketId() {
    publishPacketId(Packet{typ: 3, flags: 4, body: bytesOf([0, 1, 97, 0, 3, 104])});
}
# The client subscribes at QoS 1 at most, so a QoS-2 delivery is refused rather
# than answered with the PUBACK QoS 2 does not use.
func testAQos2PublishIsRefused() {
    testing.assertThrows("qosTwoPublish", "mqtt");
    testing.assertThrows("qosTwoPacketId", "mqtt");
}

# A broker that grants QoS 2 to a QoS-1 subscription.
func brokerGrantsQos2(listener as net.Listener) {
    def conn as net.Conn init net.accept($listener);
    defer net.close($conn);
    brokerConnack($conn);
    def sub as Packet init brokerRead($conn, 8);
    net.writeBytes(
        $conn,
        binary.concat(bytesOf([0x90, 3]), bytesOf([$sub.body[0], $sub.body[1], 2])));
    try {
        brokerRead($conn, 14);
    } catch (e) { # lint-disable: L103
        # the client may close without a DISCONNECT
    }
    return null;
}
func testAGrantAboveTheAskedQosIsRefused() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        return brokerGrantsQos2($listener);
    };
    def c as Client init connect(fakeOptions($listener));
    def kind as string init "";
    try {
        $c = subscribeQos1($c, "t");
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "mqtt");
    disconnect($c);
    task.wait($server);
    net.close($listener);
}

# A broker that never sends anything until the client goes away.
func brokerSilent(listener as net.Listener) {
    def conn as net.Conn init net.accept($listener);
    defer net.close($conn);
    brokerConnack($conn);
    try {
        brokerRead($conn, 14);
    } catch (e) { # lint-disable: L103
        # the client may close without a DISCONNECT
    }
    return null;
}
func pollNegative() {
    def c as Client;
    poll($c, -1);
}
# poll(c, 0) takes only a packet already there; it does not clear the deadline
# and block without limit.
func testPollZeroDoesNotBlock() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        return brokerSilent($listener);
    };
    def c as Client init connect(fakeOptions($listener));
    def poller as task of int init spawn {
        return len(poll($c, 0));
    };
    def got as int init -1;
    try {
        $got = task.waitTimeout($poller, 3000);
    } catch (e) {
        $got = -2;
    }
    disconnect($c);
    task.wait($server);
    net.close($listener);
    testing.assertEqual($got, 0);
    testing.assertThrows("pollNegative", "mqtt");
}

# A broker that acknowledges the first QoS-1 publish twice (a DUP re-send's
# late PUBACK), then answers the second publish only after a QoS-0 PUBLISH.
# Returns the two packet ids it saw.
func brokerDoubleAck(listener as net.Listener) {
    def conn as net.Conn init net.accept($listener);
    defer net.close($conn);
    brokerConnack($conn);
    def first as Packet init brokerRead($conn, 3);
    net.writeBytes($conn, buildPuback(publishPacketId($first)));
    net.writeBytes($conn, buildPuback(publishPacketId($first)));
    def second as Packet init brokerRead($conn, 3);
    time.sleep(time.fromMilliseconds(200));
    net.writeBytes(
        $conn,
        buildPublish("a", encoding.encode("utf-8", "between"), 0, 0, false, false));
    net.writeBytes($conn, buildPuback(publishPacketId($second)));
    brokerRead($conn, 14);
    return [publishPacketId($first), publishPacketId($second)];
}
# Each QoS-1 publish takes its own packet id, so the stale second PUBACK of the
# first publish does not complete the second one: it waits for its own, and
# queues the PUBLISH that came before it.
func testALatePubackDoesNotAckTheNextPublish() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of int init spawn {
        return brokerDoubleAck($listener);
    };
    def c as Client init connect(fakeOptions($listener));
    publishBytes($c, "t", encoding.encode("utf-8", "one"), PublishOptions{retain: false, qos: 1});
    publishBytes($c, "t", encoding.encode("utf-8", "two"), PublishOptions{retain: false, qos: 1});
    testing.assertEqual(channel.size($c.pending), 1);
    disconnect($c);
    testing.assertEqual(task.wait($server), [1, 2]);
    net.close($listener);
}

# Packet ids run 1 to 65535 and wrap to 1, never 0.
func testPacketIdsWrap() {
    def c as Client;
    $c.packetId = channel.make(1);
    channel.send($c.packetId, 65534);
    testing.assertEqual(nextPacketId($c), 65535);
    testing.assertEqual(nextPacketId($c), 1);
    testing.assertEqual(nextPacketId($c), 2);
}

# A broker that starts a PUBACK and stalls: the stream is out of step, so the
# client closes the connection and the timeout propagates instead of reading
# as a missing PUBACK (which would re-send and misread the rest as a header).
func brokerStallsMidPacket(listener as net.Listener) {
    def conn as net.Conn init net.accept($listener);
    defer net.close($conn);
    brokerConnack($conn);
    net.writeBytes($conn, bytesOf([0x40]));
    try {
        net.readN($conn, 1);
    } catch (e) { # lint-disable: L103
        # the client closes the connection
    }
    return null;
}
func testATimeoutMidPacketClosesTheSession() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of null init spawn {
        return brokerStallsMidPacket($listener);
    };
    def c as Client init connect(fakeOptions($listener));
    def kind as string init "";
    try {
        awaitAck($c, expectAck($c, 1, 4), 300);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "timeout");
    task.waitTimeout($server, 3000);
    net.close($listener);
}

# A port outside 1-65535 is refused as "mqtt" before any connection is
# attempted (127.0.0.1:0 would otherwise fail in net as "net").
func connectWithPort(port as int) {
    def o as Options;
    $o.host = "127.0.0.1";
    $o.clientId = "t";
    $o.port = $port;
    connect($o);
}
func testPortRange() {
    for (def p in [0, -1, 65536]) {
        testing.assertThrowsArgs("connectWithPort", [$p], "mqtt");
    }
}

# A username or password over Security.None is refused before dialling unless
# allowInsecureAuth or a loopback host; port 1 on loopback refuses the dial, so a
# "net" error shows the check let the call through (the IPv4-mapped host is no
# loopback name to the check).
func testInsecureAuthRefused() {
    def o as Options init Options{
        host: "[::ffff:127.0.0.1]",
        port: 1,
        clientId: "a",
        keepaliveSec: 0,
        security: transport.Security.None,
        username: "u",
        password: "",
        will: noWill(),
        resumeSession: false,
        maxPending: 0,
        maxPendingBytes: 0
    };
    try {
        connect($o);
        throw Error{kind: "missed", message: "plaintext CONNECT credentials"};
    } catch (e) {
        testing.assertEqual($e.kind, "mqtt");
        testing.assertContains($e.message, "refusing to send CONNECT credentials");
    }
    $o.password = "p";
    testing.assertThrowsArgs("connect", [$o], "mqtt");
    $o.allowInsecureAuth = true; # lint-disable: L124
    testing.assertThrowsArgs("connect", [$o], "net");
    $o.allowInsecureAuth = false;
    $o.host = "127.0.0.1";
    testing.assertThrowsArgs("connect", [$o], "net");
    $o.host = "[::ffff:127.0.0.1]";
    $o.username = "";
    $o.password = "";
    testing.assertThrowsArgs("connect", [$o], "net");
}

# MQTT 3.1.1 allows no password flag without the user name flag.
func testAPasswordNeedsAUsername() {
    def o as Options;
    $o.password = "secret";
    testing.assertThrowsArgs("buildConnect", [$o], "mqtt");
    $o.username = "u";
    testing.assertEqual(buildConnect($o)[9] & 0xc0, 0xc0);
}

# brokerSlowPublish starts a PUBLISH, tells `started`, and sends the rest of it
# and the PUBACK for packet 1 only after 300 ms. It then waits for one packet.
func brokerSlowPublish(listener as net.Listener, started as channel of bool) {
    def srv as net.Conn init net.accept($listener);
    brokerConnack($srv);
    def packet as bytes init buildPublish("t", encoding.encode("utf-8", "x"), 0, 0, false, false);
    net.writeBytes($srv, $packet[..1]);
    channel.send($started, true);
    time.sleep(time.fromMilliseconds(300));
    net.writeBytes($srv, $packet[1..]);
    net.writeBytes($srv, buildPuback(1));
    def kind as int init brokerRead($srv, 12).typ;
    net.close($srv);
    return $kind;
}

# A PUBACK wait that runs out while an incoming packet is half read ends the
# wait, not the connection: the packet is read whole and kept.
func testAnAckWaitEndingInsideAPacketKeepsTheConnection() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def started as channel of bool init channel.make(1);
    def server as task of int init spawn {
        return brokerSlowPublish($listener, $started);
    };
    def c as Client init connect(willOptions($listener));
    channel.recv($started);
    awaitAck($c, expectAck($c, 1, 4), 100);
    testing.assertEqual(receive($c).topic, "t");
    ping($c);
    task.wait($server);
    disconnect($c);
    disconnect($c);
    net.close($listener);
}

# A broker that stalls inside a packet it has started times out, whatever wait
# the caller had, and the connection is closed.
func testAStallInsideAPacketClosesTheConnection() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def conn as net.Conn init net.connect(net.address($listener));
    def srv as net.Conn init net.accept($listener);
    net.writeBytes($srv, encoding.fromText("hex", "0a00"));
    testing.assertThrowsArgs("readPacketRest", [$conn, 0x30, 50], "timeout");
    testing.assertTrue(isClosed($conn));
    net.close($srv);
    net.close($listener);
}

# A write to a broker that stops reading throws "timeout" and closes the
# connection, since part of the packet may be out.
func testAWriteToAStalledBrokerTimesOut() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def conn as net.Conn init net.connect(net.address($listener));
    def srv as net.Conn init net.accept($listener);
    testing.assertThrowsArgs("writePacket", [$conn, binary.make(33554432), 5], "timeout");
    testing.assertTrue(isClosed($conn));
    net.close($srv);
    net.close($listener);
}

# brokerBadTopic sends `n` QoS 1 PUBLISHes with a topic that is not UTF-8 and
# returns how many bytes the client answered before it closed.
func brokerBadTopic(listener as net.Listener, n as int) {
    def srv as net.Conn init net.accept($listener);
    brokerConnack($srv);
    for (def i in 0..$n) {
        net.writeBytes($srv, encoding.fromText("hex", "32060002ff410005"));
    }
    net.setReadDeadline($srv, 5000);
    def got as int init 0;
    try {
        def piece as bytes init net.readBytes($srv, 4096);
        while (len($piece) > 0) {
            $got = $got + len($piece);
            $piece = net.readBytes($srv, 4096);
        }
    } catch (e) {
        # The client closes with a packet unread, which may reset the connection.
        testing.assertEqual($e.reason, "reset");
    }
    net.close($srv);
    return $got;
}

# A PUBLISH that cannot be parsed is refused before its PUBACK, so the broker
# still owns the message, and the connection is closed (MQTT 3.1.1, 4.8).
func testAMalformedPublishIsNotAcknowledged() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of int init spawn {
        return brokerBadTopic($listener, 2);
    };
    def c as Client init connect(willOptions($listener));
    testing.assertThrowsArgs("receive", [$c], "mqtt");
    testing.assertThrowsArgs("poll", [$c, 5000], "closed");
    testing.assertEqual(task.wait($server), 0);
    net.close($listener);
}

# A `qos` other than 0 or 1 is refused.
func testPublishQosIsChecked() {
    def c as Client;
    testing.assertThrowsArgs(
        "publish",
        [$c, "t", "x", PublishOptions{retain: false, qos: 2}],
        "mqtt");
}

# brokerTwoTasks acknowledges a QoS 1 PUBLISH and a SUBSCRIBE at once, then
# sends a message. It returns how many PUBLISHes came as a DUP re-send.
func brokerTwoTasks(listener as net.Listener) {
    def srv as net.Conn init net.accept($listener);
    defer net.close($srv);
    brokerConnack($srv);
    def dups as int init 0;
    def pkt as Packet init brokerRead($srv, 3);
    if (($pkt.flags & 8) != 0) {
        $dups = $dups + 1;
    }
    net.writeBytes($srv, buildPuback(publishPacketId($pkt)));
    $pkt = brokerRead($srv, 8);
    net.writeBytes($srv, bytesOf([0x90, 3, $pkt.body[0], $pkt.body[1], 0]));
    net.writeBytes($srv, buildPublish("t", encoding.encode("utf-8", "x"), 0, 0, false, false));
    brokerRead($srv, 14);
    return $dups;
}

# A receive loop in one task and a QoS 1 publish / subscribe in another share the
# connection: each gets its own packet, and the receive keeps waiting without a
# limit whatever the other call's wait is.
func testReceiveAndPublishInTwoTasks() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of int init spawn {
        return brokerTwoTasks($listener);
    };
    def c as Client init connect(willOptions($listener));
    def receiver as task of string init spawn {
        return receive($c).topic;
    };
    time.sleep(time.fromMilliseconds(100));
    def start as time.Time init time.now();
    publish($c, "a", "one", PublishOptions{qos: 1});
    $c = subscribe($c, "t");
    # An ack lost to the receiver would take a 5 s wait and a re-send.
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < 4000);
    testing.assertEqual(task.waitTimeout($receiver, 5000), "t");
    disconnect($c);
    testing.assertEqual(task.wait($server), 0);
    net.close($listener);
}

# A receive cancelled while it holds the reader gives it back.
func testACancelledReceiveGivesTheReaderBack() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of int init spawn {
        return brokerTwoTasks($listener);
    };
    def c as Client init connect(willOptions($listener));
    def receiver as task of string init spawn {
        return receive($c).topic;
    };
    time.sleep(time.fromMilliseconds(100));
    task.cancel($receiver);
    try {
        task.wait($receiver);
        throw Error{kind: "missed", message: "the receive went on"};
    } catch (e) {
        testing.assertEqual($e.kind, "cancelled");
    }
    publish($c, "a", "one", PublishOptions{qos: 1});
    $c = subscribe($c, "t");
    testing.assertEqual(receive($c).topic, "t");
    disconnect($c);
    task.wait($server);
    net.close($listener);
}

# brokerSends sends `packet` after the CONNACK and waits for the close.
func brokerSends(listener as net.Listener, packet as bytes) {
    def srv as net.Conn init net.accept($listener);
    brokerConnack($srv);
    net.writeBytes($srv, $packet);
    net.setReadDeadline($srv, 5000);
    net.readAll($srv);
    net.close($srv);
}

# A packet a broker may not send this client is an MqttError and closes the
# connection: a reserved type, a CONNECT, a second CONNACK, a QoS 2 packet, flags
# or a length that do not fit the type, packet identifier 0, a length not in its
# shortest form.
func testPacketsABrokerMayNotSend() {
    def bad as list of string init [
        "0000",
        "f000",
        "1000",
        "20020000",
        "50020001",
        "41020001",
        "4003000100",
        "40020000",
        "9002000100",
        "d10100",
        "d001ff",
        "3206000161000078",
        "d08000"
    ];
    def listener as net.Listener init net.listen("127.0.0.1:0");
    for (def hex in $bad) {
        def server as task of null init spawn {
            brokerSends($listener, encoding.fromText("hex", $hex));
        };
        def c as Client init connect(willOptions($listener));
        testing.assertThrowsArgs("receive", [$c], "mqtt");
        testing.assertTrue(isClosed($c.conn));
        task.wait($server);
    }
    net.close($listener);
}
