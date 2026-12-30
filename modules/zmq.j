# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * A ZeroMQ peer over the `net` system library: ZMTP 3.1 (RFC 37), the wire
 * protocol libzmq, pyzmq, JeroMQ and the other ZeroMQ stacks speak over TCP, so a
 * Jennifer program can talk to them. Socket types PAIR, PUB / SUB, REQ / REP,
 * DEALER / ROUTER and PUSH / PULL, multipart messages as `list of bytes`, and the
 * NULL (no security) and PLAIN (username / password, sent in clear text)
 * mechanisms. CURVE encryption is not supported.
 *
 * Unlike libzmq, a socket is **one connection to one peer**, and nothing happens
 * in the background: `connect` dials a peer, `listen` + `accept` take peers one
 * at a time (spawn a task per accepted socket to serve several), and the program
 * reads with `receive` or `poll` (with a timeout). There is no automatic
 * reconnect and no send queue: a `send` writes to the connection, and fails if
 * it is gone. Needs the default `jennifer` binary (uses `net`).
 *
 * Every failure throws a `zmq.ZmqError` (kind `"zmq"`); a peer that refuses
 * the handshake with an `ERROR` command puts its reason in `peerReason`. A
 * message over the size cap is kind `"limit"`. A failure inside a message (a
 * cap, a stall, a malformed frame) or a failed write closes the connection.
 * @module zmq
 * @note One socket per peer connection; SUB receives nothing until
 *   `$s = zmq.subscribe($s, prefix)`; no CURVE, ipc, inproc or reconnect.
 * @example
 * import "zmq.j" as zmq;
 * def s as zmq.Socket init zmq.connect("REQ", "127.0.0.1:5555");
 * zmq.sendText($s, "hello");
 * def m as zmq.Message init zmq.receive($s);
 * zmq.close($s);
 */
use encoding;
use net;
use binary;
use convert;
use strings;
use crypto;
use hash;
use maps;
use math;
import "./transport.j" as transport;

# --- types ------------------------------------------------------------------

/**
 * Connection settings for `connect` / `listen`. `defaultOptions()` gives the
 * NULL mechanism, no identity, a 5 s timeout and a 64 MiB message cap; a zero
 * cap also takes its default, so `Options{}` is the same.
 * @field mechanism {string} the security mechanism: "NULL" (the default) or "PLAIN"; both peers
 *   must use the same one
 * @field username {string} PLAIN: the username a client sends, or the one a listener accepts
 * @field password {string} PLAIN: the password a client sends, or the one a listener accepts
 * @field identity {bytes} the routing id a ROUTER peer sees for this REQ / DEALER / ROUTER socket
 *   (empty: the ROUTER picks one); at most 255 bytes, not starting with a zero byte
 * @field timeoutMs {int} how long to wait for a connection and its handshake, how long a peer may
 *   stall inside a message it has started, and how long it may take a message sent to it (per
 *   started MiB), in milliseconds (0 = 5000; `math.MAX_INT` = none; negative throws "zmq")
 * @field maxMessageBytes {int} the largest message accepted from the peer, all frames together (0 =
 *   64 MiB; `math.MAX_INT` = no cap; negative throws "zmq"); a larger one throws
 *   `Error{kind: "limit"}`
 * @field allowInsecureAuth {bool} use PLAIN, whose credentials cross the network in clear text,
 *   with an address that is not loopback (default false: `connect` and `listen` refuse it)
 */
export def struct Options {
    mechanism as string init "NULL",
    username as string,
    password as string,
    identity as bytes,
    timeoutMs as int,
    maxMessageBytes as int,
    allowInsecureAuth as bool init false
};

/**
 * An open connection to one peer, after the ZMTP handshake. Value-semantic,
 * but every copy shares the one connection.
 * @field conn {net.Conn} the TCP connection
 * @field kind {string} this socket's type ("REQ", "SUB", ...)
 * @field peerKind {string} the peer's socket type, from its handshake
 * @field peerIdentity {bytes} the peer's routing id: the identity it sent, or for a ROUTER one
 *   generated when it sent none
 * @field peerMinor {int} the peer's ZMTP minor version (0 or 1; decides how subscriptions are sent)
 * @field timeoutMs {int} the timeout from the options, in milliseconds (0 = 5000; `math.MAX_INT` =
 *   none; negative throws "zmq")
 * @field maxMessageBytes {int} the message size cap from the options (0 = 64 MiB; `math.MAX_INT` =
 *   no cap; negative throws "zmq")
 * @field subscriptions {list of bytes} a SUB socket's topic prefixes (see `subscribe`)
 */
export def struct Socket {
    conn as net.Conn,
    kind as string,
    peerKind as string,
    peerIdentity as bytes,
    peerMinor as int,
    timeoutMs as int,
    maxMessageBytes as int,
    subscriptions as list of bytes
};

/**
 * A listening socket from `listen`; `accept` takes one peer from it.
 * @field listener {net.Listener} the TCP listener
 * @field kind {string} the socket type every accepted socket gets
 * @field opts {Options} the options every accepted socket gets
 */
export def struct Listener {
    listener as net.Listener,
    kind as string,
    opts as Options
};

/**
 * One received message. `frames` is the message body. `envelope` is what a REP
 * or ROUTER socket needs to answer it with `reply`: the routing frames a REP
 * socket stripped, or for a ROUTER the peer's routing id. It is empty for the
 * other socket types.
 * @field frames {list of bytes} the message frames, in order
 * @field envelope {list of bytes} the reply envelope (REP / ROUTER only)
 */
export def struct Message {
    frames as list of bytes,
    envelope as list of bytes
};

# One wire frame: the flags byte and the body. Private.
def struct Frame {
    flags as int,
    body as bytes
};

# One decoded command frame: its name and its data. Private.
def struct Command {
    name as string,
    data as bytes
};

# What a handshake learned about the peer. Private.
def struct PeerInfo {
    kind as string,
    identity as bytes,
    minor as int
};

# --- constants --------------------------------------------------------------

def const FLAG_MORE as int init 1;
def const FLAG_LONG as int init 2;
def const FLAG_COMMAND as int init 4;
# The flag bits ZMTP reserves; a frame that sets one is refused.
def const FLAG_RESERVED as int init 0xf8;
def const DEFAULT_TIMEOUT_MS as int init 5000;
def const DEFAULT_MAX_MESSAGE_BYTES as int init 67108864;
# WRITE_UNIT is the part of a message that gets one timeout of its own on a
# write: n bytes have 1 + n // WRITE_UNIT timeouts.
def const WRITE_UNIT as int init 1048576;
# MAX_WRITE_MS bounds the timeout that is multiplied (about 34 years).
def const MAX_WRITE_MS as int init 1099511627776;
# The most frames one message may carry, so a peer cannot pile up empty frames.
def const MAX_FRAMES as int init 65536;
# The largest command read from a peer, and the longest context of a PING (RFC 37).
def const MAX_COMMAND_BYTES as int init 65536;
def const MAX_PING_CONTEXT as int init 16;

# The peer types each socket type may talk to (RFC 37, "Socket semantics").
def const PEERS as map of string to list of string init {
    "PAIR": ["PAIR"],
    "PUB": ["SUB", "XSUB"],
    "SUB": ["PUB", "XPUB"],
    "REQ": ["REP", "ROUTER"],
    "REP": ["REQ", "DEALER"],
    "DEALER": ["REP", "DEALER", "ROUTER"],
    "ROUTER": ["REQ", "DEALER", "ROUTER"],
    "PULL": ["PUSH"],
    "PUSH": ["PULL"]
};

# --- small helpers -------------------------------------------------------------

/**
 * A failed ZeroMQ exchange. Every error of kind `"zmq"` is one, so its fields
 * are safe to read once the kind matches. (A frame over the size cap is kind
 * `"limit"`.)
 * @field kind {string} always `"zmq"`
 * @field message {string} `zmq: ` and what went wrong
 * @field peerReason {string} the reason of the peer's `ERROR` command when it refused the handshake
 *   (a ZAP authentication failure, an unsupported mechanism, ...); "" for any other failure
 */
export def struct ZmqError {
    kind as string,
    message as string,
    peerReason as string
};

func fail(msg as string) {
    throw ZmqError{kind: "zmq", message: "zmq: " + $msg, peerReason: ""};
}

func utf8(s as string) {
    return encoding.encode("utf-8", $s);
}

# peerText decodes a name or value the peer sent during the handshake; one that
# is not UTF-8 is the peer's protocol error, a ZmqError.
func peerText(b as bytes, what as string) as string {
    try {
        return encoding.decode("utf-8", $b);
    } catch (e) {
        fail("the peer's " + $what + " is not valid UTF-8");
    }
    return "";
}

func emptyBytes() {
    def b as bytes;
    return $b;
}

# beBytes encodes n as `width` big-endian bytes.
func beBytes(n as int, width as int) {
    def out as bytes;
    def shift as int init ($width - 1) * 8;
    while ($shift >= 0) {
        $out[] = ($n >> $shift) & 0xff;
        $shift = $shift - 8;
    }
    return $out;
}

# beInt decodes big-endian bytes.
func beInt(b as bytes) {
    def n as int init 0;
    for (def i in 0..len($b)) {
        $n = ($n << 8) | $b[$i];
    }
    return $n;
}

func isKnownKind(kind as string) {
    for (def k in PEERS) {
        if ($k == $kind) {
            return true;
        }
    }
    return false;
}

func checkKind(kind as string) {
    if (not isKnownKind($kind)) {
        fail("unknown socket type '" + $kind +
            "' (want PAIR, PUB, SUB, REQ, REP, DEALER, ROUTER, PULL or PUSH)");
    }
}

# normalized fills in the defaults and checks the options.
func normalized(opts as Options) {
    def o as Options init $opts;
    if ($o.mechanism != "NULL" and $o.mechanism != "PLAIN") {
        fail("unsupported mechanism '" + $o.mechanism + "' (want NULL or PLAIN)");
    }
    if ($o.timeoutMs < 0 or $o.maxMessageBytes < 0) {
        fail("timeoutMs and maxMessageBytes must not be negative " +
            "(0 = the default, math.MAX_INT = none)");
    }
    if ($o.timeoutMs == 0) {
        $o.timeoutMs = DEFAULT_TIMEOUT_MS;
    }
    if ($o.maxMessageBytes == 0) {
        $o.maxMessageBytes = DEFAULT_MAX_MESSAGE_BYTES;
    }
    if (len($o.identity) > 255 or (len($o.identity) > 0 and $o.identity[0] == 0)) {
        fail("identity must be at most 255 bytes and must not start with a zero byte");
    }
    if (len(utf8($o.username)) > 255 or len(utf8($o.password)) > 255) {
        fail("PLAIN username and password must each be at most 255 bytes");
    }
    # An empty password (an unset config value, typically) would make a PLAIN
    # listener accept anyone who sends empty credentials.
    if ($o.mechanism == "PLAIN" and $o.password == "") {
        fail("PLAIN needs a non-empty password");
    }
    return $o;
}

# --- wire encoding ----------------------------------------------------------------

# encodeFrame builds one frame: flags, a 1- or 8-byte length, then the body.
func encodeFrame(flags as int, body as bytes) {
    def n as int init len($body);
    def out as bytes;
    if ($n > 255) {
        $out[] = $flags | FLAG_LONG;
        $out = binary.concat($out, beBytes($n, 8));
    } else {
        $out[] = $flags;
        $out[] = $n;
    }
    return binary.concat($out, $body);
}

# encodeCommand builds a command frame: a name-length byte, the name, the data.
func encodeCommand(name as string, data as bytes) {
    def body as bytes;
    def nameBytes as bytes init utf8($name);
    $body[] = len($nameBytes);
    return encodeFrame(FLAG_COMMAND, binary.concat(binary.concat($body, $nameBytes), $data));
}

# encodeMessage builds the frames of one message, MORE set on all but the last.
func encodeMessage(frames as list of bytes) {
    def parts as list of bytes init [];
    def last as int init len($frames) - 1;
    for (def i in 0..len($frames)) {
        def flags as int init 0;
        if ($i < $last) {
            $flags = FLAG_MORE;
        }
        $parts[] = encodeFrame($flags, $frames[$i]);
    }
    return binary.join($parts);
}

# metadata encodes handshake properties: name length, name, 4-byte value
# length, value.
func metadata(kind as string, identity as bytes) {
    def out as bytes;
    def names as list of string init ["Socket-Type"];
    def values as list of bytes init [utf8($kind)];
    if (len($identity) > 0) {
        $names[] = "Identity";
        $values[] = $identity;
    }
    for (def i in 0..len($names)) {
        def n as bytes init utf8($names[$i]);
        $out[] = len($n);
        $out = binary.concat(binary.concat($out, $n), beBytes(len($values[$i]), 4));
        $out = binary.concat($out, $values[$i]);
    }
    return $out;
}

# parseMetadata reads handshake properties into a map keyed by lower-case
# name (names are case-insensitive).
func parseMetadata(data as bytes) {
    def out as map of string to bytes init {};
    def i as int init 0;
    def n as int init len($data);
    while ($i < $n) {
        def nl as int init $data[$i];
        if ($i + 1 + $nl + 4 > $n) {
            fail("malformed handshake metadata");
        }
        def name as string init strings.lower(
            peerText($data[$i + 1..$i + 1 + $nl], "metadata name"));
        $i = $i + 1 + $nl;
        def vl as int init beInt($data[$i..$i + 4]);
        $i = $i + 4;
        if ($i + $vl > $n) {
            fail("malformed handshake metadata");
        }
        $out[$name] = $data[$i..$i + $vl];
        $i = $i + $vl;
    }
    return $out;
}

# greeting builds the 64-byte ZMTP 3.1 greeting.
func greeting(mechanism as string, asServer as bool) {
    def out as bytes;
    $out[] = 0xff;
    for (def i in 0..8) {
        $out[] = 0;
    }
    $out[] = 0x7f;
    $out[] = 3;
    $out[] = 1;
    def mech as bytes init utf8($mechanism);
    for (def i in 0..20) {
        if ($i < len($mech)) {
            $out[] = $mech[$i];
        } else {
            $out[] = 0;
        }
    }
    if ($asServer) {
        $out[] = 1;
    } else {
        $out[] = 0;
    }
    for (def i in 0..31) {
        $out[] = 0;
    }
    return $out;
}

# writeWire sends one command or message. It is one write, so what two tasks
# send (a `receive` loop's PONG beside a `send`) never interleaves; the deadline
# grows with the size instead. A failed write may have sent part of it, so it
# closes the connection. `timeoutMs` is net's (0 = none).
func writeWire(conn as net.Conn, wire as bytes, timeoutMs as int) {
    try {
        net.setWriteDeadline(
            $conn,
            math.min($timeoutMs, MAX_WRITE_MS) * (1 + len($wire) // WRITE_UNIT));
        net.writeBytes($conn, $wire);
        net.setWriteDeadline($conn, 0);
    } catch (e) {
        net.close($conn);
        throw $e;
    }
}

# --- wire decoding ----------------------------------------------------------------

# readFrameAfter reads the rest of a frame whose flags byte has been read.
# `budget` is how many body bytes the message may still take.
func readFrameAfter(conn as net.Conn, flags as int, budget as int) {
    if (($flags & FLAG_RESERVED) != 0) {
        fail("a frame with reserved flag bits set ({$flags})");
    }
    if (($flags & FLAG_COMMAND) != 0 and ($flags & FLAG_MORE) != 0) {
        fail("a command frame with the MORE flag");
    }
    def size as int init 0;
    if (($flags & FLAG_LONG) != 0) {
        $size = beInt(net.readN($conn, 8));
        if ($size < 0) {
            fail("frame length out of range");
        }
    } else {
        $size = net.readN($conn, 1)[0];
    }
    if ($size > $budget) {
        throw Error{
            kind: "limit",
            message: "zmq: a message from the peer is larger than maxMessageBytes"
        };
    }
    def body as bytes;
    if ($size > 0) {
        $body = net.readN($conn, $size);
    }
    return Frame{flags: $flags, body: $body};
}

func readFrame(conn as net.Conn, budget as int) {
    return readFrameAfter($conn, net.readN($conn, 1)[0], $budget);
}

func parseCommand(f as Frame) {
    if (($f.flags & FLAG_COMMAND) == 0) {
        fail("expected a command frame during the handshake");
    }
    def b as bytes init $f.body;
    # libzmq 4.3 writes the ERROR it sends after a failed ZAP check as
    # 0x5e "RROR" <reason>: the name-length byte and the "E" merged into one,
    # one byte short. Read that as the ERROR it is, so the reason gets through.
    if (len($b) >= 5 and $b[0] == 0x5e and $b[1..5] == utf8("RROR")) {
        return Command{name: "ERROR", data: $b[5..]};
    }
    if (len($b) < 1 or 1 + $b[0] > len($b)) {
        fail("malformed command frame");
    }
    def nl as int init $b[0];
    return Command{name: peerText($b[1..1 + $nl], "command name"), data: $b[1 + $nl..]};
}

# expectCommand reads the next command, turning a peer ERROR into a zmq error.
func expectCommand(conn as net.Conn, want as string) {
    def c as Command init parseCommand(readFrame($conn, MAX_COMMAND_BYTES));
    if ($c.name == "ERROR") {
        throw handshakeRefusal($c.data);
    }
    if ($c.name != $want) {
        fail("expected " + $want + " from the peer, got " + $c.name);
    }
    return $c;
}

# handshakeRefusal is the ZmqError of a peer's ERROR command.
func handshakeRefusal(data as bytes) {
    def reason as string init errorReason($data);
    return ZmqError{
        kind: "zmq",
        message: "zmq: peer refused the handshake: " + $reason,
        peerReason: $reason
    };
}

func errorReason(data as bytes) {
    if (len($data) < 1 or 1 + $data[0] > len($data)) {
        return "(no reason given)";
    }
    return peerText($data[1..1 + $data[0]], "error reason");
}

func sendError(conn as net.Conn, reason as string, timeoutMs as int) {
    def body as bytes;
    def r as bytes init utf8($reason);
    $body[] = len($r);
    try {
        writeWire($conn, encodeCommand("ERROR", binary.concat($body, $r)), $timeoutMs);
    } catch (e) { # lint-disable: L103
        # the peer may already be gone; the handshake fails either way
    }
}

# --- handshake --------------------------------------------------------------

# peerFrom checks the peer's READY / INITIATE metadata against our socket type.
func peerFrom(conn as net.Conn, kind as string, data as bytes, minor as int, waitMs as int) {
    def props as map of string to bytes init parseMetadata($data);
    if (not maps.has($props, "socket-type")) {
        sendError($conn, "missing Socket-Type", $waitMs);
        fail("the peer sent no socket type");
    }
    def peerKind as string init peerText($props["socket-type"], "socket type");
    def allowed as bool init false;
    for (def k in PEERS[$kind]) {
        if ($k == $peerKind) {
            $allowed = true;
        }
    }
    if (not $allowed) {
        sendError($conn, "invalid socket type", $waitMs);
        fail("a " + $kind + " socket cannot talk to a " + $peerKind + " peer");
    }
    def identity as bytes;
    if (maps.has($props, "identity")) {
        $identity = $props["identity"];
    }
    if ($kind == "ROUTER" and len($identity) == 0) {
        # libzmq's form for a generated routing id: a zero byte, then 4 bytes
        $identity[] = 0;
        $identity = binary.concat($identity, crypto.randBytes(4));
    }
    return PeerInfo{kind: $peerKind, identity: $identity, minor: $minor};
}

# netTimeout turns a Socket's or Options' timeoutMs into net's read deadline:
# 0 is the default, math.MAX_INT none (net's 0), a negative value throws.
func netTimeout(ms as int) as int {
    if ($ms < 0) {
        fail("timeoutMs must be >= 0 (0 = the {DEFAULT_TIMEOUT_MS} default, " +
            "math.MAX_INT = none), got {$ms}");
    }
    if ($ms == 0) {
        return DEFAULT_TIMEOUT_MS;
    }
    if ($ms == math.MAX_INT) {
        return 0;
    }
    return $ms;
}

# handshake runs the ZMTP greeting and the mechanism's commands on a fresh
# connection. asServer is true on the accepting side (the PLAIN server).
func handshake(conn as net.Conn, kind as string, opts as Options, asServer as bool) {
    def waitMs as int init netTimeout($opts.timeoutMs);
    net.setReadDeadline($conn, $waitMs);
    writeWire($conn, greeting($opts.mechanism, $asServer), $waitMs);
    def g as bytes init net.readN($conn, 64);
    if ($g[0] != 0xff or $g[9] != 0x7f) {
        fail("the peer is not speaking ZMTP (bad greeting signature)");
    }
    if ($g[10] < 3) {
        fail("the peer speaks ZMTP " + convert.toString($g[10]) + ".x; ZMTP 3 is required");
    }
    def minor as int init $g[11];
    if ($g[10] > 3) {
        $minor = 1;
    }
    def mechEnd as int init 12;
    while ($mechEnd < 32 and $g[$mechEnd] != 0) {
        $mechEnd = $mechEnd + 1;
    }
    def peerMech as string init peerText($g[12..$mechEnd], "mechanism name");
    if ($peerMech != $opts.mechanism) {
        fail("the peer uses the " + $peerMech + " mechanism, this socket " + $opts.mechanism);
    }
    def ours as bytes init metadata($kind, $opts.identity);
    def info as PeerInfo;
    if ($opts.mechanism == "NULL") {
        writeWire($conn, encodeCommand("READY", $ours), $waitMs);
        $info = peerFrom($conn, $kind, expectCommand($conn, "READY").data, $minor, $waitMs);
    } elseif ($asServer) {
        $info = plainServer($conn, $kind, $opts, $ours, $minor);
    } else {
        # The connecting side is the PLAIN client. The greeting's as-server byte is
        # not checked: libzmq leaves it 0 on a PLAIN server too.
        $info = plainClient($conn, $kind, $opts, $ours, $minor);
    }
    net.setReadDeadline($conn, 0);
    return Socket{
        conn: $conn,
        kind: $kind,
        peerKind: $info.kind,
        peerIdentity: $info.identity,
        peerMinor: $info.minor,
        timeoutMs: $opts.timeoutMs,
        maxMessageBytes: $opts.maxMessageBytes,
        subscriptions: []
    };
}

func plainClient(conn as net.Conn, kind as string, opts as Options, ours as bytes, minor as int) {
    def waitMs as int init netTimeout($opts.timeoutMs);
    def hello as bytes;
    def u as bytes init utf8($opts.username);
    def p as bytes init utf8($opts.password);
    $hello[] = len($u);
    $hello = binary.concat($hello, $u);
    $hello[] = len($p);
    $hello = binary.concat($hello, $p);
    writeWire($conn, encodeCommand("HELLO", $hello), $waitMs);
    expectCommand($conn, "WELCOME");
    writeWire($conn, encodeCommand("INITIATE", $ours), $waitMs);
    return peerFrom($conn, $kind, expectCommand($conn, "READY").data, $minor, $waitMs);
}

func plainServer(conn as net.Conn, kind as string, opts as Options, ours as bytes, minor as int) {
    def waitMs as int init netTimeout($opts.timeoutMs);
    def hello as bytes init expectCommand($conn, "HELLO").data;
    def ok as bool init false;
    if (len($hello) >= 1 and 1 + $hello[0] < len($hello)) {
        def ul as int init $hello[0];
        def u as bytes init $hello[1..1 + $ul];
        def pl as int init $hello[1 + $ul];
        if (2 + $ul + $pl == len($hello)) {
            def p as bytes init $hello[2 + $ul..];
            # both compared in constant time, and both always compared
            def userOk as bool init hash.equal($u, utf8($opts.username));
            def passOk as bool init hash.equal($p, utf8($opts.password));
            $ok = $userOk and $passOk;
        }
    }
    if (not $ok) {
        sendError($conn, "invalid username or password", $waitMs);
        fail("PLAIN authentication failed");
    }
    writeWire($conn, encodeCommand("WELCOME", emptyBytes()), $waitMs);
    def hi as bytes init expectCommand($conn, "INITIATE").data;
    def info as PeerInfo init peerFrom($conn, $kind, $hi, $minor, $waitMs);
    writeWire($conn, encodeCommand("READY", $ours), $waitMs);
    return $info;
}

# --- connecting -----------------------------------------------------------------

/**
 * The default options: NULL mechanism, no identity, a 5 s timeout and a 64 MiB
 * message cap. Set fields on the result for PLAIN or an identity.
 * @return {Options} the defaults
 */
export func defaultOptions() as Options {
    def none as bytes;
    return Options{
        mechanism: "NULL",
        username: "",
        password: "",
        identity: $none,
        timeoutMs: DEFAULT_TIMEOUT_MS,
        maxMessageBytes: DEFAULT_MAX_MESSAGE_BYTES
    };
}

/**
 * Connect a socket of type `kind` to a peer listening at `address` and run the
 * handshake, with the default options or the given ones (a PLAIN client, an
 * identity, a timeout).
 * @param kind {string} the socket type: "PAIR", "PUB", "SUB", "REQ", "REP", "DEALER", "ROUTER",
 *   "PULL" or "PUSH"
 * @param address {string} the peer, "host:port" or "tcp://host:port" (another scheme throws "zmq")
 * @param opts? {Options} the options; left out, `defaultOptions()`
 * @return {Socket} the connected socket
 * @throws {ZmqError} kind "zmq" for an unknown type, bad options, PLAIN to an address that is not
 *   loopback without `allowInsecureAuth`, a refused or failed handshake or an incompatible peer; a
 *   net error (kind "timeout", "closed", or a `net.NetError`, kind "net")
 *   if the connection fails
 */
export func connect(kind as string, address as string, opts? as Options) as Socket {
    checkKind($kind);
    def o as Options init normalized($opts);
    checkPlain($o, stripScheme($address));
    # ConnectOptions.timeoutMs already reads 0 as net's default and math.MAX_INT
    # as none; normalized has replaced 0 with this module's default.
    def conn as net.Conn init net.connect(
        stripScheme($address),
        net.ConnectOptions{timeoutMs: $o.timeoutMs});
    errdefer net.close($conn);
    return handshake($conn, $kind, $o, false);
}

# checkPlain refuses PLAIN on an address ("host:port") whose traffic leaves the
# machine, since its credentials are readable on the wire. ":port" is every
# interface.
func checkPlain(o as Options, address as string) {
    if ($o.mechanism != "PLAIN" or $o.allowInsecureAuth) {
        return;
    }
    def colon as int init strings.lastIndexOf($address, ":");
    if ($colon < 0 or not transport.isLoopback($address[..$colon])) {
        fail("refusing PLAIN credentials in clear text on '" + $address +
            "', which is not a loopback address; set allowInsecureAuth to force");
    }
}

# stripScheme accepts a libzmq-style "tcp://host:port" too.
func stripScheme(address as string) {
    if (strings.startsWith($address, "tcp://")) {
        return $address[6..];
    }
    if (strings.contains($address, "://")) {
        fail("only TCP is supported, not '" + $address + "'");
    }
    return $address;
}

/**
 * Listen for peers at `address`, with the default options or the given ones.
 * Each `accept` takes one peer and returns a socket of type `kind` for it. For
 * PLAIN, the listener is the server: it accepts a peer only if it sends
 * `opts.username` and `opts.password`.
 * @param kind {string} the socket type of every accepted socket
 * @param address {string} where to listen, "host:port" or "tcp://host:port" (":0" picks a free
 *   port)
 * @param opts? {Options} the options every accepted socket gets; left out, `defaultOptions()`
 * @return {Listener} the listener
 * @throws {ZmqError} kind "zmq" for an unknown type, bad options, or PLAIN on an address that is
 *   not loopback without `allowInsecureAuth`
 */
export func listen(kind as string, address as string, opts? as Options) as Listener {
    checkKind($kind);
    def o as Options init normalized($opts);
    checkPlain($o, stripScheme($address));
    return Listener{listener: net.listen(stripScheme($address)), kind: $kind, opts: $o};
}

/**
 * Wait for the next peer to connect, run the handshake, and return a socket for
 * it. A peer whose handshake fails (wrong mechanism, bad PLAIN credentials,
 * incompatible socket type) is disconnected and the call throws; call `accept`
 * again for the next one. A peer that connects and stays silent holds the call
 * for `Options.timeoutMs`, and the peers behind it with it: a server open to
 * many takes them with `acceptConn` and `handshakeOn`.
 * @param l {Listener} the listener
 * @return {Socket} the socket for the new peer
 * @throws {ZmqError} kind "zmq" if the peer's handshake fails; a net error (kind "timeout",
 *   "closed") if it stalls or leaves
 */
export func accept(l as Listener) as Socket {
    return handshakeOn($l, acceptConn($l));
}

/**
 * Wait for the next peer to connect, without its handshake: the first half of
 * `accept`. Pass the connection to `handshakeOn` in a task of its own, so that
 * no peer holds up the next.
 * @param l {Listener} the listener
 * @return {net.Conn} the peer's connection, on which nothing has been read
 * @example
 * while (true) {
 *     def conn as net.Conn init zmq.acceptConn($l);
 *     spawn {
 *         serve(zmq.handshakeOn($l, $conn));
 *     };
 * }
 */
export func acceptConn(l as Listener) as net.Conn {
    return net.accept($l.listener);
}

/**
 * Run the handshake on a connection from `acceptConn` and return its socket. A
 * handshake that fails closes the connection.
 * @param l {Listener} the listener the connection came from
 * @param conn {net.Conn} the connection
 * @return {Socket} the socket for the peer
 * @throws {ZmqError} kind "zmq" if the peer's handshake fails; a net error (kind "timeout",
 *   "closed") if it stalls or leaves
 */
export func handshakeOn(l as Listener, conn as net.Conn) as Socket {
    errdefer net.close($conn);
    return handshake($conn, $l.kind, $l.opts, true);
}

/**
 * The address a listener is bound to, "host:port" - the real port after
 * listening on ":0".
 * @param l {Listener} the listener
 * @return {string} the bound address
 */
export func address(l as Listener) as string {
    return net.address($l.listener);
}

/**
 * Close a socket's connection.
 * @param s {Socket} the socket
 */
export func close(s as Socket) as null {
    net.close($s.conn);
    return;
}

/**
 * Stop listening.
 * @param l {Listener} the listener
 */
export func closeListener(l as Listener) as null {
    net.close($l.listener);
    return;
}

# --- sending ------------------------------------------------------------------

/**
 * Send a message, one frame per list element. A REQ socket adds the empty
 * delimiter frame REP peers expect. A ROUTER socket takes the peer's routing id
 * as the first frame (as libzmq's ROUTER does) and does not send it. REP sockets
 * answer with `reply`; SUB and PULL sockets cannot send.
 * @param s {Socket} the socket
 * @param frames {list of bytes} the message frames (at least one)
 * @throws {ZmqError} kind "zmq" if the socket type cannot send, the message is empty, or (ROUTER)
 *   the routing id is not the peer's; kind "timeout" when the peer does not take the message in
 *   time (`Options.timeoutMs`), which closes the connection
 */
export func send(s as Socket, frames as list of bytes) as null {
    if (len($frames) == 0) {
        fail("a message needs at least one frame");
    }
    def wire as list of bytes init $frames;
    match ($s.kind) {
        when "SUB", "PULL" { fail("a " + $s.kind + " socket cannot send"); }
        when "REP" { fail("a REP socket answers with zmq.reply, not zmq.send"); }
        when "REQ" { $wire = [emptyBytes()];
        for (def f in $frames) {
            $wire[] = $f;
        }
        }
        when "ROUTER" {
            if ($frames[0] != $s.peerIdentity) {
                fail("the routing id is not this socket's peer");
            }
            if (len($frames) < 2) {
                fail("a ROUTER message needs the routing id and at least one frame");
            }
            $wire = $frames[1..];
        }
    }
    writeWire($s.conn, encodeMessage($wire), netTimeout($s.timeoutMs));
    return;
}

/**
 * Send a one-frame text message (UTF-8), with `send`'s rules.
 * @param s {Socket} the socket
 * @param text {string} the message
 */
export func sendText(s as Socket, text as string) as null {
    send($s, [utf8($text)]);
    return;
}

/**
 * Answer a request received on a REP or ROUTER socket. On REP the request's
 * envelope (the routing frames and the empty delimiter) goes back in front of
 * `frames`, so the reply reaches its requester through any ROUTER in between.
 * On ROUTER the request's routing id selects the peer and `frames` are sent as
 * they are - include the empty delimiter frame yourself when the peer is a REQ.
 * @param s {Socket} the REP or ROUTER socket
 * @param request {Message} the request being answered
 * @param frames {list of bytes} the reply frames (at least one)
 */
export func reply(s as Socket, request as Message, frames as list of bytes) as null {
    if (len($frames) == 0) {
        fail("a message needs at least one frame");
    }
    def wire as list of bytes init [];
    if ($s.kind == "REP") {
        for (def f in $request.envelope) {
            $wire[] = $f;
        }
        $wire[] = emptyBytes();
    } elseif ($s.kind == "ROUTER") {
        if (len($request.envelope) != 1 or $request.envelope[0] != $s.peerIdentity) {
            fail("the request did not come from this socket's peer");
        }
    } else {
        fail("zmq.reply needs a REP or ROUTER socket, not " + $s.kind);
    }
    for (def f in $frames) {
        $wire[] = $f;
    }
    writeWire($s.conn, encodeMessage($wire), netTimeout($s.timeoutMs));
    return;
}

/**
 * A copy of a SUB socket that receives messages whose first frame starts with
 * `prefix` ("" subscribes to everything). The subscription is sent to the
 * publisher, which may then filter at its end; `receive` filters too. A SUB
 * socket with no subscription receives nothing.
 * @param s {Socket} the SUB socket
 * @param prefix {string} the topic prefix
 * @return {Socket} the socket with the subscription added
 */
export func subscribe(s as Socket, prefix as string) as Socket {
    sendSubscription($s, utf8($prefix), true);
    $s.subscriptions[] = utf8($prefix);
    return $s;
}

/**
 * A copy of a SUB socket with one subscription to `prefix` removed (the
 * publisher is told). Removing a prefix that was never subscribed does nothing.
 * @param s {Socket} the SUB socket
 * @param prefix {string} the topic prefix
 * @return {Socket} the socket with the subscription removed
 */
export func unsubscribe(s as Socket, prefix as string) as Socket {
    if ($s.kind != "SUB") {
        fail("only a SUB socket subscribes, not " + $s.kind);
    }
    def p as bytes init utf8($prefix);
    def kept as list of bytes init [];
    def removed as bool init false;
    for (def sub in $s.subscriptions) {
        if (not $removed and $sub == $p) {
            $removed = true;
        } else {
            $kept[] = $sub;
        }
    }
    if ($removed) {
        sendSubscription($s, $p, false);
    }
    $s.subscriptions = $kept;
    return $s;
}

# sendSubscription tells the publisher: a SUBSCRIBE / CANCEL command to a ZMTP
# 3.1 peer, a message starting with byte 1 / 0 to a ZMTP 3.0 one.
func sendSubscription(s as Socket, prefix as bytes, on as bool) {
    if ($s.kind != "SUB") {
        fail("only a SUB socket subscribes, not " + $s.kind);
    }
    if ($s.peerMinor >= 1) {
        def name as string init "CANCEL";
        if ($on) {
            $name = "SUBSCRIBE";
        }
        writeWire($s.conn, encodeCommand($name, $prefix), netTimeout($s.timeoutMs));
    } else {
        def body as bytes;
        if ($on) {
            $body[] = 1;
        } else {
            $body[] = 0;
        }
        def wire as bytes init encodeFrame(0, binary.concat($body, $prefix));
        writeWire($s.conn, $wire, netTimeout($s.timeoutMs));
    }
    return null;
}

# --- receiving ----------------------------------------------------------------

# messageCap reads a Socket's maxMessageBytes: 0 is the default, a negative
# value throws; math.MAX_INT is no cap (the budget is only ever lowered).
func messageCap(n as int) as int {
    if ($n < 0) {
        fail("maxMessageBytes must be >= 0 (0 = the {DEFAULT_MAX_MESSAGE_BYTES} default, " +
            "math.MAX_INT = no cap), got {$n}");
    }
    if ($n == 0) {
        return DEFAULT_MAX_MESSAGE_BYTES;
    }
    return $n;
}

# readRest reads the rest of a message whose first frame's flags byte is in
# hand. A command between messages is answered (PING) or rejected (ERROR) and
# skipped; it returns an empty list then. ZMTP allows none inside a message.
#
# The wait for the first byte is the caller's; from here a stall of the socket's
# `timeoutMs` fails. Any failure (that stall, a cap, a malformed frame, a
# cancelled task) closes the connection: the rest of the message is still on the
# wire and would be read as frames of its own.
func readRest(s as Socket, firstFlags as int) {
    try {
        net.setReadDeadline($s.conn, 0);
        net.setIdleTimeout($s.conn, netTimeout($s.timeoutMs));
        def frames as list of bytes init readFrames($s, $firstFlags);
        net.setIdleTimeout($s.conn, 0);
        return $frames;
    } catch (e) {
        net.close($s.conn);
        throw $e;
    }
}

# readFrames is readRest's reader.
func readFrames(s as Socket, firstFlags as int) {
    def frames as list of bytes init [];
    def budget as int init messageCap($s.maxMessageBytes);
    def flags as int init $firstFlags;
    if (($flags & FLAG_COMMAND) != 0) {
        def cap as int init math.min($budget, MAX_COMMAND_BYTES);
        handleCommand($s, parseCommand(readFrameAfter($s.conn, $flags, $cap)));
        return $frames;
    }
    while (true) {
        if (($flags & FLAG_COMMAND) != 0) {
            fail("a command inside a message from the peer");
        }
        def f as Frame init readFrameAfter($s.conn, $flags, $budget);
        $frames[] = $f.body;
        $budget = $budget - len($f.body);
        if (len($frames) > MAX_FRAMES) {
            throw Error{kind: "limit", message: "zmq: a message from the peer has too many frames"};
        }
        if (($f.flags & FLAG_MORE) == 0) {
            return $frames;
        }
        $flags = net.readN($s.conn, 1)[0];
    }
    return $frames;
}

func handleCommand(s as Socket, c as Command) {
    match ($c.name) {
        when "PING" {
            # PING: a 2-byte TTL, then a context the PONG echoes back
            if (len($c.data) > 2 + MAX_PING_CONTEXT) {
                fail("a PING context over {MAX_PING_CONTEXT} bytes");
            }
            def ctx as bytes;
            if (len($c.data) > 2) {
                $ctx = $c.data[2..];
            }
            writeWire($s.conn, encodeCommand("PONG", $ctx), netTimeout($s.timeoutMs));
        }
        when "ERROR" { fail("the peer reported an error: " + errorReason($c.data)); }
    }
    return null;
}

# deliver applies the socket type's receive rules to a raw message: a list of
# zero or one Message (empty when the message is dropped).
func deliver(s as Socket, frames as list of bytes) {
    def out as list of Message init [];
    def none as list of bytes init [];
    match ($s.kind) {
        when "PUB", "PUSH" {
            # these never receive; a peer's data (stray subscriptions) is dropped
            return $out;
        }
        when "REQ" {
            if (len($frames) < 2 or len($frames[0]) != 0) {
                return $out; # not a reply envelope: dropped, as libzmq does
            }
            $out[] = Message{frames: $frames[1..], envelope: $none};
        }
        when "REP" {
            def d as int init -1;
            for (def i in 0..len($frames)) {
                if ($d < 0 and len($frames[$i]) == 0) {
                    $d = $i;
                }
            }
            if ($d < 0 or $d == len($frames) - 1) {
                return $out; # no delimiter, or no body: dropped
            }
            $out[] = Message{frames: $frames[$d + 1..], envelope: $frames[..$d]};
        }
        when "ROUTER" { $out[] = Message{frames: $frames, envelope: [$s.peerIdentity]}; }
        when "SUB" {
            for (def p in $s.subscriptions) {
                if (len($out) == 0 and binary.startsWith($frames[0], $p)) {
                    $out[] = Message{frames: $frames, envelope: $none};
                }
            }
        }
        else { $out[] = Message{frames: $frames, envelope: $none}; }
    }
    return $out;
}

/**
 * Block until the next message arrives and return it. Messages the socket type
 * drops - a SUB message no subscription matches, a malformed REQ / REP envelope -
 * are skipped. A PING from the peer is answered on the way. The wait has no
 * limit, but a peer that stalls inside a message for `Options.timeoutMs` throws
 * kind "timeout". A failure inside a message closes the connection.
 * @param s {Socket} the socket
 * @return {Message} the next message
 * @throws {ZmqError} kind "zmq" if the peer reports an error or the socket type cannot receive;
 *   kind "limit" for a message over maxMessageBytes; kind "closed" when the peer disconnects
 */
export func receive(s as Socket) as Message {
    if ($s.kind == "PUB" or $s.kind == "PUSH") {
        fail("a " + $s.kind + " socket cannot receive");
    }
    net.setReadDeadline($s.conn, 0);
    while (true) {
        def frames as list of bytes init readRest($s, net.readN($s.conn, 1)[0]);
        if (len($frames) > 0) {
            def got as list of Message init deliver($s, $frames);
            if (len($got) > 0) {
                return $got[0];
            }
        }
    }
    return Message{frames: [], envelope: []};
}

/**
 * Wait up to `timeoutMs` for a message. Returns a list of zero or one Message:
 * empty when nothing arrived in time (or only a command or a dropped message
 * did), one Message otherwise. Once a message has started arriving, a stall of
 * the socket's `timeoutMs` option throws kind "timeout"; like every failure
 * inside a message, it closes the connection. A `timeoutMs` of 0 is a
 * non-blocking check: it returns what has already arrived (waiting at most 1 ms).
 * @param s {Socket} the socket
 * @param timeoutMs {int} how long to wait, in milliseconds (0 = do not wait; `math.MAX_INT` = no
 *   deadline)
 * @return {list of Message} zero or one message
 * @throws {ZmqError} kind "zmq" for a negative timeoutMs or a socket type that cannot receive
 */
export func poll(s as Socket, timeoutMs as int) as list of Message {
    if ($s.kind == "PUB" or $s.kind == "PUSH") {
        fail("a " + $s.kind + " socket cannot receive");
    }
    if ($timeoutMs < 0) {
        fail("poll timeout must not be negative, got " + convert.toString($timeoutMs));
    }
    def none as list of Message init [];
    # A read deadline of 0 clears it (a blocking read), so 0 arms the shortest
    # one: a byte already received is still read, an idle socket times out.
    # math.MAX_INT waits with no deadline (net's 0).
    def wait as int init $timeoutMs;
    if ($wait == 0) {
        $wait = 1;
    } elseif ($wait == math.MAX_INT) {
        $wait = 0;
    }
    net.setReadDeadline($s.conn, $wait);
    def first as int init 0;
    try {
        $first = net.readN($s.conn, 1)[0];
    } catch (e) {
        net.setReadDeadline($s.conn, 0);
        if ($e.kind == "timeout") {
            return $none;
        }
        throw $e;
    }
    def frames as list of bytes init readRest($s, $first);
    if (len($frames) == 0) {
        return $none;
    }
    return deliver($s, $frames);
}

/**
 * The first frame of a message as UTF-8 text.
 * @param m {Message} the message
 * @return {string} the text ("" for a message with no frames)
 */
export func text(m as Message) as string {
    if (len($m.frames) == 0) {
        return "";
    }
    return encoding.decode("utf-8", $m.frames[0]);
}
