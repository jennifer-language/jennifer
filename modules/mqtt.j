# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
# pragma-jennifer-capability: net

/**
 * An MQTT 3.1.1 publish/subscribe client over the `net` system library - the
 * same "protocol clients are modules, `net` is the transport" line the other
 * network clients follow. MQTT packets are a 1-byte fixed header, a variable
 * remaining-length integer, then a length-prefixed payload, all built and
 * parsed here with Jennifer's bitwise operators and `bytes`. QoS 0 and QoS 1
 * publish / subscribe (a synchronous PUBACK handshake), retained messages, a
 * Last-Will set in the CONNECT, and `reconnect` for session resumption, on top
 * of a single-threaded `poll` with timeout (via `net.setReadDeadline`) so one flow
 * can wait for a packet and send keepalives without a spawned reader, plus
 * blocking `receive`, `ping`, and `disconnect`. A PUBLISH that arrives while a
 * call waits for its PUBACK or SUBACK is acknowledged and queued on the Client,
 * and the next `receive` / `poll` returns it, in arrival order. QoS 2 and MQTT 5
 * properties are out of scope. Needs the default `jennifer` binary (uses `net`).
 *
 * A protocol failure throws an `mqtt.MqttError` (kind `"mqtt"`); a broker
 * refusing the connection sets its CONNACK `connackCode` (4 bad user name or
 * password, 5 not authorized, ...), a refused subscription its `topic`. The
 * generic kinds pass as they are: a peer closing mid-packet `"closed"`, a
 * packet over the cap or a full message queue `"limit"`, a stall `"timeout"`,
 * a socket failure `"net"`.
 * @module mqtt
 * @example
 * import "transport.j" as transport;
 * def c as mqtt.Client init mqtt.connect(mqtt.Options{host: "127.0.0.1", port: 1883, clientId: "demo", keepalive: 30, security: transport.Security.None, username: "", password: ""});
 * $c = mqtt.subscribe($c, "sensors/temp");
 * mqtt.publish($c, "sensors/temp", "21.5");
 * def m as mqtt.Message init mqtt.receive($c);
 * mqtt.disconnect($c);
 */
use encoding;
use net;
use binary;
use strings;
use lists;
use channel;
import "./transport.j" as transport;

# --- types ------------------------------------------------------------------

/**
 * A Last-Will-and-Testament message the broker publishes on this client's
 * behalf if the connection drops without a clean DISCONNECT. An empty `topic`
 * means "no will" (the CONNECT sets no will flags).
 * @field topic {string} the will topic ("" disables the will)
 * @field payload {bytes} the will message bytes
 * @field qos {int} the will QoS (0 or 1)
 * @field retain {bool} whether the broker retains the will message
 */
export def struct Will {
    topic as string,
    payload as bytes,
    qos as int,
    retain as bool
};

/**
 * Connection settings for mqtt.connect.
 * @field host {string} the broker host
 * @field port {int} the broker port (1883 plaintext, 8883 TLS by convention)
 * @field clientId {string} the client identifier the broker sees
 * @field keepalive {int} the keepalive interval in seconds (0 disables)
 * @field security {transport.Security} `transport.Security.None` (plaintext) or `.Tls` (mqtts); `.Starttls` is rejected (MQTT has no in-band upgrade)
 * @field username {string} the CONNECT username ("" to omit)
 * @field password {string} the CONNECT password ("" to omit)
 * @field will {Will} the Last-Will registered in the CONNECT (the zero value, topic "", registers none)
 * @field resumeSession {bool} true asks the broker to resume the persistent session keyed by `clientId` (clean-session flag off); false (the default) starts a clean session
 * @field maxPending {int} the most messages queued while a call waits for an ack: 0 is the default `MAX_PENDING` (1000), a smaller value lowers it; negative or above the default throws kind "mqtt"
 * @field maxPendingBytes {int} the most payload bytes queued while a call waits for an ack: 0 is the default `MAX_PENDING_BYTES` (64 MiB), a smaller value lowers it; negative or above the default throws kind "mqtt"
 */
export def struct Options {
    host as string,
    port as int,
    clientId as string,
    keepalive as int,
    security as transport.Security,
    username as string,
    password as string,
    will as Will,
    resumeSession as bool,
    maxPending as int,
    maxPendingBytes as int
};

/**
 * One tracked subscription, remembered on the Client so `reconnect` can restore
 * the session's routes.
 * @field topic {string} the subscribed topic filter
 * @field qos {int} the QoS the broker granted (0x80 means it was rejected)
 */
export def struct Subscription {
    topic as string,
    qos as int
};

/**
 * An open MQTT connection. Beyond the socket it carries the settings needed to
 * re-establish the session (`opts`, `will`, `cleanSession`) and the list of
 * subscriptions `subscribe` / `subscribeQos1` have tracked, so `reconnect` can
 * re-dial and re-subscribe. Value-semantic: copies share the socket handle and
 * the queue of messages that arrived while a call waited for an ack, but each
 * carries its own settings and subscription list.
 * @field conn {net.Conn} the underlying socket
 * @field opts {Options} the settings this client connected with
 * @field will {Will} the Last-Will registered in the CONNECT ("" topic = none)
 * @field cleanSession {bool} the clean-session flag (false resumes the session)
 * @field subs {list of Subscription} the tracked subscriptions for reconnect
 * @field pending {channel of Message} messages that arrived while `publishQos1` or `subscribe` waited for an ack; `receive` / `poll` return them first
 * @field pendingBytes {channel of int} one value: the payload bytes queued on `pending`
 */
export def struct Client {
    conn as net.Conn,
    opts as Options,
    will as Will,
    cleanSession as bool,
    subs as list of Subscription,
    pending as channel of Message,
    pendingBytes as channel of int
};

/**
 * One received application message.
 * @field topic {string} the topic it was published to
 * @field payload {bytes} the raw message bytes (convert to text as needed)
 */
export def struct Message {
    topic as string,
    payload as bytes
};

# One decoded control packet: the type nibble, the flags nibble, and the
# variable-header-plus-payload body. Private (never in an exported signature).
def struct Packet {
    typ as int,
    flags as int,
    body as bytes
};

# The result of decoding a remaining-length varint: its value and how many
# bytes it occupied. Private.
def struct DecodedLen {
    value as int,
    size as int
};

/**
 * A failed MQTT operation. Every error of kind `"mqtt"` is one, so its fields
 * are safe to read once the kind matches.
 * @field kind {string} always `"mqtt"`
 * @field message {string} `mqtt: ` and what went wrong
 * @field connackCode {int} the broker's CONNACK return code when it refused the connection: 1 unacceptable protocol version, 2 identifier rejected, 3 server unavailable, 4 bad user name or password, 5 not authorized; 0 otherwise
 * @field topic {string} the topic of a subscription the broker rejected; "" otherwise
 * @example
 * try {
 *     def c as mqtt.Client init mqtt.connect($opts);
 * } catch (e) {
 *     if ($e.kind == "mqtt" and ($e.connackCode == 4 or $e.connackCode == 5)) {
 *         io.printf("the broker refused the credentials\n");
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct MqttError {
    kind as string,
    message as string,
    connackCode as int,
    topic as string
};

# mqttError is the MqttError of a failure that is no CONNACK or SUBACK refusal.
func mqttError(message as string) {
    return MqttError{kind: "mqtt", message: $message, connackCode: 0, topic: ""};
}

# connackRefusal is the MqttError of a CONNACK that refused the connection.
func connackRefusal(code as int) {
    def why as string init "";
    if ($code > 0 and $code < len(CONNACK_REASONS)) {
        $why = " (" + CONNACK_REASONS[$code] + ")";
    }
    return MqttError{
        kind: "mqtt",
        message: "mqtt: connection refused, CONNACK code {$code}" + $why,
        connackCode: $code,
        topic: ""
    };
}

# CONNACK_REASONS names the MQTT 3.1.1 CONNACK return codes 1 to 5.
def const CONNACK_REASONS as list of string init [
    "",
    "unacceptable protocol version",
    "identifier rejected",
    "server unavailable",
    "bad user name or password",
    "not authorized"
];

# --- byte building (pure helpers) -------------------------------------------

# appendBytes copies every byte of src onto dst and returns dst.
func appendBytes(dst as bytes, src as bytes) {
    return binary.concat($dst, $src);
}

# putBytesField appends a 2-byte big-endian length prefix and then the raw
# bytes (MQTT's binary-data and UTF-8-string wire shape) to b and returns b.
func putBytesField(b as bytes, raw as bytes) {
    def n as int init len($raw);
    # The length prefix is 2 bytes: a longer field would wrap it and desync the
    # stream.
    if ($n > 65535) {
        throw mqttError("mqtt: string or binary field over 65535 bytes ({$n})");
    }
    $b[] = ($n >> 8) & 0xff;
    $b[] = $n & 0xff;
    return appendBytes($b, $raw);
}

# putString appends an MQTT UTF-8 string (2-byte big-endian length prefix, then
# the bytes) to b and returns b.
func putString(b as bytes, s as string) {
    return putBytesField($b, encoding.encode("utf-8", $s));
}

# encodeRemLen encodes a remaining-length as MQTT's 1-to-4-byte varint (7 bits
# per byte, high bit = continuation).
func encodeRemLen(n as int) {
    def out as bytes;
    def x as int init $n;
    repeat {
        def enc as int init $x & 0x7f;
        $x = $x >> 7;
        if ($x > 0) {
            $enc = $enc | 0x80;
        }
        $out[] = $enc;
    } until ($x == 0);
    return $out;
}

# decodeRemLen decodes a remaining-length varint from buf starting at `start`.
func decodeRemLen(buf as bytes, start as int) {
    def mult as int init 1;
    def value as int init 0;
    def i as int init $start;
    def more as bool init true;
    repeat {
        # MQTT's remaining-length varint is at most 4 bytes; a 5th continuation
        # byte is malformed (and would otherwise overflow the multiplier / run off
        # the buffer). Fail typed instead.
        if ($i - $start >= 4) {
            throw mqttError("mqtt: malformed remaining-length (over 4 bytes)");
        }
        def b as int init $buf[$i];
        $value = $value + ($b & 0x7f) * $mult;
        $mult = $mult * 128;
        $i = $i + 1;
        if (($b & 0x80) == 0) {
            $more = false;
        }
    } until (not $more);
    return DecodedLen{value: $value, size: $i - $start};
}

# frame assembles a control packet: the fixed-header byte, the encoded
# remaining length, then the variable header and payload.
func frame(header as int, vh as bytes, pl as bytes) {
    def out as bytes;
    $out[] = $header;
    def total as int init len($vh) + len($pl);
    # The remaining-length varint is at most 4 bytes (MQTT 3.1.1 2.2.3).
    if ($total > 268435455) {
        throw mqttError("mqtt: packet over the 268435455-byte protocol maximum");
    }
    return binary.join([$out, encodeRemLen($total), $vh, $pl]);
}

# noWill returns the "no Last-Will" sentinel (an empty topic).
func noWill() {
    return Will{topic: "", payload: emptyBytes(), qos: 0, retain: false};
}

# buildConnectFull builds the CONNECT packet (type 1) for the given options,
# Last-Will, and clean-session flag. A `will` with an empty topic sets no will
# flags; `cleanSession` false asks the broker to resume a persistent session.
func buildConnectFull(opts as Options, will as Will, cleanSession as bool) {
    def vh as bytes;
    $vh = putString($vh, "MQTT");
    $vh[] = 4;
    def flags as int init 0;
    if ($cleanSession) {
        $flags = $flags | 0x02;
    }
    def hasWill as bool init len($will.topic) > 0;
    if ($hasWill) {
        $flags = $flags | 0x04;
        $flags = $flags | (($will.qos & 0x03) << 3);
        if ($will.retain) {
            $flags = $flags | 0x20;
        }
    }
    if (len($opts.username) > 0) {
        $flags = $flags | 0x80;
    }
    if (len($opts.password) > 0) {
        $flags = $flags | 0x40;
    }
    $vh[] = $flags;
    $vh[] = ($opts.keepalive >> 8) & 0xff;
    $vh[] = $opts.keepalive & 0xff;
    def pl as bytes;
    $pl = putString($pl, $opts.clientId);
    if ($hasWill) {
        $pl = putString($pl, $will.topic);
        $pl = putBytesField($pl, $will.payload);
    }
    if (len($opts.username) > 0) {
        $pl = putString($pl, $opts.username);
    }
    if (len($opts.password) > 0) {
        $pl = putString($pl, $opts.password);
    }
    return frame(0x10, $vh, $pl);
}

# buildConnect builds the CONNECT for the options: their `will`, and a clean
# session unless `resumeSession` is set.
func buildConnect(opts as Options) {
    return buildConnectFull($opts, $opts.will, not $opts.resumeSession);
}

# buildPublish builds a PUBLISH packet (type 3). The flags nibble carries DUP
# (bit 3), the QoS (bits 2-1), and retain (bit 0); a QoS>0 packet inserts the
# 2-byte packet identifier after the topic.
func buildPublish(
    topic as string,
    payload as bytes,
    qos as int,
    packetId as int,
    dup as bool,
    retain as bool) {
    def header as int init 0x30;
    if ($dup) {
        $header = $header | 0x08;
    }
    $header = $header | (($qos & 0x03) << 1);
    if ($retain) {
        $header = $header | 0x01;
    }
    # A topic name (unlike a subscription filter) is non-empty and carries no
    # wildcard or NUL; a broker disconnects a client that publishes to one.
    if ($topic == "" or strings.contains($topic, "+") or strings.contains($topic, "#") or
        strings.contains($topic, "\u0000")) {
        throw mqttError("mqtt: invalid publish topic: " + $topic);
    }
    def vh as bytes;
    $vh = putString($vh, $topic);
    if ($qos > 0) {
        $vh[] = ($packetId >> 8) & 0xff;
        $vh[] = $packetId & 0xff;
    }
    return frame($header, $vh, $payload);
}

# buildPuback builds a PUBACK packet (type 4): a 2-byte packet identifier and no
# payload. Sent to acknowledge a received QoS-1 PUBLISH.
func buildPuback(packetId as int) {
    def vh as bytes;
    $vh[] = ($packetId >> 8) & 0xff;
    $vh[] = $packetId & 0xff;
    def pl as bytes;
    return frame(0x40, $vh, $pl);
}

# requireBody throws an MqttError when a broker's packet body is shorter than
# `n` bytes, so a malformed packet is the module's error, not a runtime one.
func requireBody(pkt as Packet, n as int, what as string) {
    if (len($pkt.body) < $n) {
        throw mqttError("mqtt: malformed " + $what + " packet ({len($pkt.body)} bytes)");
    }
    return;
}

# parsePuback returns the packet identifier a PUBACK acknowledges.
func parsePuback(pkt as Packet) {
    requireBody($pkt, 2, "PUBACK");
    return binary.readUint("be", $pkt.body, 0, 2);
}

# parseSubackQos returns the granted QoS the broker reported in a single-topic
# SUBACK (0, 1, or 2), or 0x80 when it rejected the subscription. The granted
# byte follows the 2-byte packet identifier.
func parseSubackQos(pkt as Packet) {
    requireBody($pkt, 3, "SUBACK");
    return $pkt.body[2];
}

# publishPacketId returns the packet identifier of a QoS>0 PUBLISH (the 2-byte
# value after the topic), or -1 for a QoS-0 PUBLISH (which carries none).
func publishPacketId(pkt as Packet) {
    def idx as int init publishTopicEnd($pkt);
    if ((($pkt.flags >> 1) & 0x03) == 0) {
        return -1;
    }
    return binary.readUint("be", $pkt.body, $idx, 2);
}

# publishTopicEnd checks a PUBLISH body's framing - a QoS of 0 to 2, the topic
# and (QoS>0) the packet identifier within the body - and returns the offset
# after the topic.
func publishTopicEnd(pkt as Packet) {
    def qos as int init ($pkt.flags >> 1) & 0x03;
    requireBody($pkt, 2, "PUBLISH");
    def idx as int init 2 + binary.readUint("be", $pkt.body, 0, 2);
    def need as int init $idx;
    if ($qos > 0) {
        $need = $need + 2;
    }
    if ($qos == 3 or len($pkt.body) < $need) {
        throw mqttError("mqtt: malformed PUBLISH packet");
    }
    return $idx;
}

# parsePublish turns a PUBLISH packet's body into a Message. A QoS>0 packet
# carries a 2-byte packet identifier after the topic, which is skipped here (the
# PUBACK is sent by the receive / poll loop, which reads the id directly).
func parsePublish(pkt as Packet) {
    def body as bytes init $pkt.body;
    def idx as int init publishTopicEnd($pkt);
    def topic as string init encoding.decode("utf-8", $body[2..$idx]);
    def qos as int init ($pkt.flags >> 1) & 0x03;
    if ($qos > 0) {
        $idx = $idx + 2;
    }
    def payload as bytes init $body[$idx..];
    return Message{topic: $topic, payload: $payload};
}

# --- socket reading ---------------------------------------------------------

# MAX_PACKET_BYTES caps a single control packet's body. The remaining-length
# varint is attacker-declarable (up to 256 MiB), so a malicious / compromised
# broker could force an unbounded allocation; a larger declared length fails the
# read with a catchable error instead.
def const MAX_PACKET_BYTES as int init 67108864;

# capPacket throws when a declared packet length is over the cap.
func capPacket(n as int) {
    if ($n > MAX_PACKET_BYTES) {
        throw Error{
            kind: "limit",
            message: "mqtt: packet declares {$n} bytes, over the {MAX_PACKET_BYTES}-byte limit"
        };
    }
    return;
}

# readN reads exactly n bytes from conn. net.readN reads the whole packet in
# one Go loop, not a per-byte interpreted accumulation. Its failures go on
# unchanged: a peer that closes before n bytes is kind "closed", a deadline
# "timeout", a socket failure a net.NetError (kind "net").
func readN(conn as net.Conn, n as int) {
    capPacket($n);
    return net.readN($conn, $n);
}

# readRemLen reads a remaining-length varint one byte at a time off the socket,
# then decodes it.
func readRemLen(conn as net.Conn) {
    def buf as bytes;
    def more as bool init true;
    repeat {
        def one as bytes init readN($conn, 1);
        def b as int init $one[0];
        $buf[] = $b;
        if (($b & 0x80) == 0) {
            $more = false;
        }
        # a fifth byte is one too many: decodeRemLen refuses it
    } until (not $more or len($buf) > 4);
    return decodeRemLen($buf, 0).value;
}

# readPacketBody reads the remaining length and body for an already-consumed
# fixed-header byte and returns the decoded Packet.
func readPacketBody(conn as net.Conn, hb as int) {
    def typ as int init ($hb >> 4) & 0x0f;
    def flags as int init $hb & 0x0f;
    def rem as int init readRemLen($conn);
    # The remaining length is broker-declared: cap it before driving readN, so a
    # hostile / desynced broker cannot force an unbounded read.
    transport.checkReceiveSize($rem, "mqtt packet body");
    def body as bytes;
    if ($rem > 0) {
        $body = readN($conn, $rem);
    }
    return Packet{typ: $typ, flags: $flags, body: $body};
}

/**
 * The default and largest number of messages queued on a Client while
 * `publishQos1` / `subscribe` wait for their ack (a broker flooding the wait
 * would otherwise grow the queue without bound). `Options.maxPending` can
 * only lower it.
 */
export def const MAX_PENDING as int init 1000;
/**
 * The default and largest number of payload bytes queued on a Client while a
 * call waits for an ack (1000 packets of up to 64 MiB each would be 64 GiB).
 * `Options.maxPendingBytes` can only lower it.
 */
export def const MAX_PENDING_BYTES as int init 67108864;

# pendingCap resolves an Options queue cap: 0 is the default dflt, a negative
# value or one above dflt is the caller's mistake.
func pendingCap(name as string, v as int, dflt as int) {
    if ($v == 0) {
        return $dflt;
    }
    if ($v < 0 or $v > $dflt) {
        throw mqttError("mqtt: opts.{$name} must be 0 (the default) or 1-{$dflt}, got {$v}");
    }
    return $v;
}

# queuePublish acknowledges an incoming PUBLISH that arrived while a call waited
# for an ack and queues its Message for the next receive / poll. A full queue
# throws kind "limit" before the PUBACK, so the broker still owns a QoS-1
# message the client could not keep.
func queuePublish(client as Client, pkt as Packet) {
    def maxMessages as int init pendingCap("maxPending", $client.opts.maxPending, MAX_PENDING);
    if (channel.len($client.pending) >= $maxMessages) {
        throw Error{
            kind: "limit",
            message: "mqtt: over {$maxMessages} messages arrived while waiting for an ack"
        };
    }
    def m as Message init parsePublish($pkt);
    def maxBytes as int init pendingCap(
        "maxPendingBytes",
        $client.opts.maxPendingBytes,
        MAX_PENDING_BYTES);
    def queued as int init channel.recv($client.pendingBytes);
    if ($queued + len($m.payload) > $maxBytes) {
        channel.send($client.pendingBytes, $queued);
        throw Error{
            kind: "limit",
            message: "mqtt: over {$maxBytes} payload bytes arrived while waiting for an ack"
        };
    }
    try {
        ackIfQos1($client, $pkt);
    } catch (e) {
        channel.send($client.pendingBytes, $queued);
        throw $e;
    }
    channel.send($client.pending, $m);
    channel.send($client.pendingBytes, $queued + len($m.payload));
    return null;
}

# pendingCounter is a new pendingBytes channel holding 0.
func pendingCounter() {
    def c as channel of int init channel.make(1);
    channel.send($c, 0);
    return $c;
}

# takePending returns the oldest queued Message as a one-element list, or an
# empty list when nothing is queued.
func takePending(client as Client) {
    def out as list of Message init [];
    if (channel.len($client.pending) > 0) {
        $out[] = channel.recv($client.pending);
        def queued as int init channel.recv($client.pendingBytes);
        channel.send($client.pendingBytes, $queued - len($out[0].payload));
    }
    return $out;
}

# ackIfQos1 sends the PUBACK for an incoming PUBLISH when it is QoS 1 (a QoS-0
# PUBLISH needs none); a no-op otherwise.
func ackIfQos1(client as Client, pkt as Packet) {
    def pid as int init publishPacketId($pkt);
    if ($pid >= 0) {
        net.writeBytes($client.conn, buildPuback($pid));
    }
    return null;
}

# The handshake read timeout (ms), so a broker that accepts but never sends the
# CONNACK / SUBACK fails instead of blocking forever. Cleared after the ack so
# `poll` / `receive` keep managing their own deadlines.
def const HANDSHAKE_TIMEOUT_MS as int init 30000;

# QoS-1 PUBACK wait. publishQos1 is synchronous (only one message is ever in
# flight, because it blocks for the PUBACK), so the packet identifier is a fixed
# non-zero value and an unacknowledged send is retried as a DUP up to
# PUBACK_RETRIES times, PUBACK_TIMEOUT_MS apart.
def const QOS1_PACKET_ID as int init 1;
def const PUBACK_TIMEOUT_MS as int init 5000;
def const PUBACK_RETRIES as int init 5;

# --- connection lifecycle (exported) ----------------------------------------

# connectOptions bounds the connect (and the TLS handshake) by
# HANDSHAKE_TIMEOUT_MS.
func connectOptions(tls as bool) {
    return net.ConnectOptions{timeoutMs: HANDSHAKE_TIMEOUT_MS, tls: $tls};
}

/**
 * Open a connection, send CONNECT, and check the CONNACK return code.
 * `opts.will` registers a Last-Will (topic "" registers none), and
 * `opts.resumeSession` asks the broker to resume the persistent session keyed
 * by `opts.clientId` (retained subscriptions and queued QoS-1 messages); the
 * zero values give a clean session with no will.
 * @param opts {Options} the connection settings
 * @return {Client} the open client
 * @throws {MqttError} kind "mqtt" when the broker refuses the connection, or on
 *     a negative `maxPending` / `maxPendingBytes` or one above its default
 */
export func connect(opts as Options) as Client {
    def maxMessages as int init pendingCap("maxPending", $opts.maxPending, MAX_PENDING);
    pendingCap("maxPendingBytes", $opts.maxPendingBytes, MAX_PENDING_BYTES);
    def cleanSession as bool init not $opts.resumeSession;
    def addr as string init "{$opts.host}:{$opts.port}";
    def conn as net.Conn;
    match ($opts.security) {
        when Tls { $conn = net.connectWith($addr, connectOptions(true)); }
        when None { $conn = net.connectWith($addr, connectOptions(false)); }
        when Starttls {
            throw mqttError("mqtt: STARTTLS is not supported; use transport.Security.Tls (mqtts) or .None");
        }
    }
    # A refused / malformed CONNACK must not leak the socket; on success the
    # caller owns the open client.
    errdefer net.close($conn);
    net.writeBytes($conn, buildConnect($opts));
    net.setReadDeadline($conn, HANDSHAKE_TIMEOUT_MS);
    def h as bytes init readN($conn, 1);
    def pkt as Packet init readPacketBody($conn, $h[0]);
    net.setReadDeadline($conn, 0);
    if (not ($pkt.typ == 2)) {
        throw mqttError("mqtt: expected CONNACK, got packet type {$pkt.typ}");
    }
    requireBody($pkt, 2, "CONNACK");
    def code as int init $pkt.body[1];
    if (not ($code == 0)) {
        throw connackRefusal($code);
    }
    def subs as list of Subscription init [];
    def pending as channel of Message init channel.make($maxMessages);
    return Client{
        conn: $conn,
        opts: $opts,
        will: $opts.will,
        cleanSession: $cleanSession,
        subs: $subs,
        pending: $pending,
        pendingBytes: pendingCounter()
    };
}

/**
 * Open a connection with an explicit Last-Will and clean-session flag.
 * @deprecated use `mqtt.connect` with `Options.will` / `Options.resumeSession`; removed in 0.30.0
 * @param opts {Options} the connection settings
 * @param will {Will} the Last-Will to register ("" topic disables it)
 * @param cleanSession {bool} false to resume a persistent session
 * @return {Client} the open client
 * @throws {MqttError} kind "mqtt" when the broker refuses the connection
 */
export func connectWith(opts as Options, will as Will, cleanSession as bool) as Client {
    $opts.will = $will;
    $opts.resumeSession = not $cleanSession;
    return connect($opts);
}

/**
 * Re-dial the broker and re-CONNECT with this client's stored settings, then
 * re-subscribe every tracked subscription. Returns a fresh Client the caller
 * reassigns (value semantics - the old handle is best-effort closed). Messages
 * still queued on the old Client move to the new one, ahead of any the
 * re-subscribe queues.
 *
 * Session resumption: when the client connected with `opts.resumeSession` (its
 * `cleanSession` false), the broker keeps the session (subscriptions and queued
 * QoS-1 messages) across the drop and reports it in the CONNACK; the
 * re-subscribe here is idempotent and
 * also covers the clean-session case, where the broker discarded the session.
 * @param client {Client} the (typically disconnected) client to re-establish
 * @return {Client} a freshly connected client with the tracked routes restored
 * @throws {MqttError} kind "mqtt" when the re-connect or a re-subscribe fails
 */
export func reconnect(client as Client) as Client {
    def opts as Options init $client.opts;
    $opts.will = $client.will;
    $opts.resumeSession = not $client.cleanSession;
    def subs as list of Subscription init $client.subs;
    # Best-effort close of the old (likely dead) socket so its fd is not leaked.
    closeQuietly($client.conn);
    def out as Client init connect($opts);
    errdefer closeQuietly($out.conn);
    # The queued messages are copied, not moved: if a re-subscribe below
    # throws, the caller still holds the old Client, and a retry (or a
    # queuePublish on it) must find its queue and byte count as they were.
    def queued as list of Message;
    while (channel.len($client.pending) > 0) {
        $queued[] = channel.recv($client.pending);
    }
    for (def m in $queued) {
        channel.send($client.pending, $m);
        channel.send($out.pending, $m);
    }
    def bytesQueued as int init channel.recv($client.pendingBytes);
    channel.send($client.pendingBytes, $bytesQueued);
    channel.recv($out.pendingBytes);
    channel.send($out.pendingBytes, $bytesQueued);
    for (def s in $subs) {
        if ($s.qos > 0) {
            $out = subscribeQos1($out, $s.topic);
        } else {
            $out = subscribe($out, $s.topic);
        }
    }
    return $out;
}

# closeQuietly closes a socket, swallowing an error (the peer may already be
# gone). Used by reconnect on the stale handle.
func closeQuietly(conn as net.Conn) {
    try {
        net.close($conn);
    } catch (e) {
        return null;
    }
    return null;
}

/**
 * Publish a raw byte payload to a topic at QoS 0 (fire and forget).
 * @param client {Client} the open client
 * @param topic {string} the topic to publish to
 * @param payload {bytes} the message bytes
 */
export func publishBytes(client as Client, topic as string, payload as bytes) {
    net.writeBytes($client.conn, buildPublish($topic, $payload, 0, 0, false, false));
    return null;
}

/**
 * Publish a text message to a topic at QoS 0 (UTF-8 encoded).
 * @param client {Client} the open client
 * @param topic {string} the topic to publish to
 * @param message {string} the message text
 */
export func publish(client as Client, topic as string, message as string) {
    return publishBytes($client, $topic, encoding.encode("utf-8", $message));
}

/**
 * Publish a raw byte payload at QoS 0 with an explicit retain flag. A retained
 * message is stored by the broker and delivered to every future subscriber of
 * the topic; publishing an empty payload with retain true clears it.
 * @param client {Client} the open client
 * @param topic {string} the topic to publish to
 * @param payload {bytes} the message bytes
 * @param retain {bool} whether the broker retains the message
 */
export func publishBytesRetain(
    client as Client,
    topic as string,
    payload as bytes,
    retain as bool) {
    net.writeBytes($client.conn, buildPublish($topic, $payload, 0, 0, false, $retain));
    return null;
}

/**
 * Publish a text message at QoS 0 with an explicit retain flag (UTF-8 encoded).
 * @param client {Client} the open client
 * @param topic {string} the topic to publish to
 * @param message {string} the message text
 * @param retain {bool} whether the broker retains the message
 */
export func publishRetain(client as Client, topic as string, message as string, retain as bool) {
    return publishBytesRetain($client, $topic, encoding.encode("utf-8", $message), $retain);
}

/**
 * Publish a raw byte payload at QoS 1 (at-least-once) and block until the
 * matching PUBACK. The PUBLISH carries a packet identifier; an unacknowledged
 * send is retried as a DUP (the duplicate-delivery flag set) up to a fixed
 * number of attempts, so at-least-once delivery is honored across a slow or
 * flapping link. Because the call blocks for the PUBACK, only one message is
 * ever in flight, so a fixed non-zero packet identifier is safe. A duplicate
 * the broker already delivered is de-duplicated by the packet id on its side.
 * A PUBLISH that arrives during the wait is acknowledged and queued for the
 * next `receive` / `poll`.
 * @param client {Client} the open client
 * @param topic {string} the topic to publish to
 * @param payload {bytes} the message bytes
 * @param retain {bool} whether the broker retains the message
 * @throws {MqttError} kind "mqtt" when no PUBACK arrives within the retry budget
 */
export func publishQos1(client as Client, topic as string, payload as bytes, retain as bool) {
    def pid as int init QOS1_PACKET_ID;
    net.writeBytes($client.conn, buildPublish($topic, $payload, 1, $pid, false, $retain));
    def attempt as int init 1;
    while ($attempt <= PUBACK_RETRIES) {
        if (awaitPuback($client, $pid, PUBACK_TIMEOUT_MS)) {
            return null;
        }
        $attempt = $attempt + 1;
        if ($attempt <= PUBACK_RETRIES) {
            # Re-send as a duplicate (DUP set) with the same packet id.
            net.writeBytes($client.conn, buildPublish($topic, $payload, 1, $pid, true, $retain));
        }
    }
    throw mqttError("mqtt: no PUBACK for packet id {$pid} after {PUBACK_RETRIES} attempts");
}

# awaitPuback waits up to timeoutMs for the PUBACK matching pid, returning true
# on a match and false on timeout. An incoming PUBLISH seen while waiting is
# acknowledged and queued for the next receive / poll; other control packets (a
# PINGRESP) are consumed. Non-timeout I/O errors propagate.
func awaitPuback(client as Client, pid as int, timeoutMs as int) {
    net.setReadDeadline($client.conn, $timeoutMs);
    def result as bool init false;
    def waiting as bool init true;
    try {
        while ($waiting) {
            def h as bytes init readN($client.conn, 1);
            def pkt as Packet init readPacketBody($client.conn, $h[0]);
            if ($pkt.typ == 4) {
                if (parsePuback($pkt) == $pid) {
                    $result = true;
                }
                $waiting = false;
            } elseif ($pkt.typ == 3) {
                queuePublish($client, $pkt);
            }
        }
    } catch (e) {
        net.setReadDeadline($client.conn, 0);
        if ($e.kind == "timeout") {
            return false;
        }
        throw $e;
    }
    net.setReadDeadline($client.conn, 0);
    return $result;
}

/**
 * Subscribe to a topic filter at QoS 0, wait for the SUBACK, and track the
 * subscription on the returned Client (so `reconnect` can restore it). Reassign
 * the result: `$c = mqtt.subscribe($c, "topic");`.
 * @param client {Client} the open client
 * @param topic {string} the topic filter (may contain `+` / `#` wildcards)
 * @return {Client} the client with the subscription tracked
 * @throws {MqttError} kind "mqtt" when the broker rejects the subscription
 */
export func subscribe(client as Client, topic as string) as Client {
    return subscribeAt($client, $topic, 0);
}

/**
 * Subscribe to a topic filter requesting QoS 1, wait for the SUBACK, and track
 * the subscription (with the QoS the broker granted) on the returned Client.
 * With QoS 1 the broker delivers each matching message as a QoS-1 PUBLISH,
 * which `receive` / `poll` acknowledge with a PUBACK. Reassign the result:
 * `$c = mqtt.subscribeQos1($c, "topic");`.
 * @param client {Client} the open client
 * @param topic {string} the topic filter (may contain `+` / `#` wildcards)
 * @return {Client} the client with the subscription tracked
 * @throws {MqttError} kind "mqtt" when the broker rejects the subscription
 */
export func subscribeQos1(client as Client, topic as string) as Client {
    return subscribeAt($client, $topic, 1);
}

# subscribeAt sends a SUBSCRIBE requesting the given QoS, waits for the SUBACK,
# and returns the client with the subscription (topic + granted QoS) tracked. A
# PUBLISH that arrives first (an earlier subscription's traffic, or a resumed
# session's queue) is acknowledged and queued for the next receive / poll; a
# PINGRESP (from `ping`) and a PUBACK (the late ack of a DUP re-send) are
# skipped. Any other packet is a protocol error.
func subscribeAt(client as Client, topic as string, qos as int) {
    def vh as bytes;
    $vh[] = 0x00;
    $vh[] = 0x01;
    def pl as bytes;
    $pl = putString($pl, $topic);
    $pl[] = $qos & 0x03;
    net.writeBytes($client.conn, frame(0x82, $vh, $pl));
    net.setReadDeadline($client.conn, HANDSHAKE_TIMEOUT_MS);
    def pkt as Packet;
    def waiting as bool init true;
    while ($waiting) {
        def h as bytes init readN($client.conn, 1);
        $pkt = readPacketBody($client.conn, $h[0]);
        if ($pkt.typ == 9) {
            $waiting = false;
        } elseif ($pkt.typ == 3) {
            queuePublish($client, $pkt);
        } elseif (not ($pkt.typ == 4 or $pkt.typ == 13)) {
            throw mqttError("mqtt: expected SUBACK, got packet type {$pkt.typ}");
        }
    }
    net.setReadDeadline($client.conn, 0);
    def granted as int init parseSubackQos($pkt);
    if ($granted == 0x80) {
        throw MqttError{
            kind: "mqtt",
            message: "mqtt: subscribe rejected for topic " + $topic,
            connackCode: 0,
            topic: $topic
        };
    }
    def updated as Client init $client;
    $updated.subs = lists.push($client.subs, Subscription{topic: $topic, qos: $granted});
    return $updated;
}

/**
 * Block until the next application message arrives, returning it. A message
 * queued while `publishQos1` / `subscribe` waited for an ack comes first. A
 * QoS-1 PUBLISH is acknowledged with a PUBACK before it is returned.
 * Non-PUBLISH control packets (e.g. a PINGRESP) are consumed and skipped.
 * @param client {Client} the open client
 * @return {Message} the next received message
 */
export func receive(client as Client) as Message {
    def queued as list of Message init takePending($client);
    if (len($queued) > 0) {
        return $queued[0];
    }
    net.setReadDeadline($client.conn, 0);
    def msg as Message init Message{topic: "", payload: emptyBytes()};
    def waiting as bool init true;
    while ($waiting) {
        def h as bytes init readN($client.conn, 1);
        def pkt as Packet init readPacketBody($client.conn, $h[0]);
        if ($pkt.typ == 3) {
            ackIfQos1($client, $pkt);
            $msg = parsePublish($pkt);
            $waiting = false;
        }
    }
    return $msg;
}

/**
 * Poll for a message, waiting up to timeoutMs milliseconds. Returns a list of
 * zero or one Message: empty when nothing arrived in the window (the caller can
 * then `ping` and loop), one Message when a PUBLISH was received. A message
 * queued while `publishQos1` / `subscribe` waited for an ack is returned first,
 * without reading the socket. A QoS-1
 * PUBLISH is acknowledged with a PUBACK before it is returned. Non-PUBLISH
 * control packets are consumed and reported as an empty poll.
 * @param client {Client} the open client
 * @param timeoutMs {int} how long to wait for the next packet, in milliseconds
 * @return {list of Message} zero or one received message
 */
export func poll(client as Client, timeoutMs as int) as list of Message {
    def out as list of Message init takePending($client);
    if (len($out) > 0) {
        return $out;
    }
    net.setReadDeadline($client.conn, $timeoutMs);
    def hb as int init 0;
    def gotByte as bool init true;
    try {
        def h as bytes init readN($client.conn, 1);
        $hb = $h[0];
    } catch (err) {
        net.setReadDeadline($client.conn, 0);
        if ($err.kind == "timeout") {
            $gotByte = false;
        } else {
            throw $err;
        }
    }
    if (not $gotByte) {
        return $out;
    }
    # Keep a read deadline active while reading the body: a broker that sends the
    # fixed-header byte then stalls must not hang poll forever (the body read would
    # block with no deadline). Cleared once the whole packet is in.
    net.setReadDeadline($client.conn, HANDSHAKE_TIMEOUT_MS);
    def pkt as Packet init readPacketBody($client.conn, $hb);
    net.setReadDeadline($client.conn, 0);
    if ($pkt.typ == 3) {
        ackIfQos1($client, $pkt);
        $out[] = parsePublish($pkt);
    }
    return $out;
}

/**
 * Send a PINGREQ keepalive (fire and forget). The matching PINGRESP is consumed
 * by the next `poll` / `receive`.
 * @param client {Client} the open client
 */
export func ping(client as Client) {
    def f as bytes;
    $f[] = 0xc0;
    $f[] = 0x00;
    net.writeBytes($client.conn, $f);
    return null;
}

/**
 * Send DISCONNECT and close the connection.
 * @param client {Client} the open client
 */
export func disconnect(client as Client) {
    # The socket is shut even when the DISCONNECT write throws (a dead broker
    # must not leak the fd).
    defer net.close($client.conn);
    def f as bytes;
    $f[] = 0xe0;
    $f[] = 0x00;
    net.writeBytes($client.conn, $f);
    return null;
}

# emptyBytes returns a fresh empty bytes value (the zero payload for a
# not-yet-populated Message).
func emptyBytes() {
    def b as bytes;
    return $b;
}
