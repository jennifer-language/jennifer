# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * An RFC 6455 WebSocket client over `net`. `connect` performs the HTTP
 * `Upgrade` handshake (verifying the server's `Sec-WebSocket-Accept`, which is
 * SHA-1 + base64 of the client key), then `send` / `sendBytes` write masked
 * text / binary frames and `receive` reads the next message, transparently
 * answering pings with pongs and reassembling fragmented messages. `close`
 * sends a close frame and shuts the socket. `ws://` is plain TCP, `wss://` is
 * TLS.
 *
 * `connect` takes an optional `Options`: extra handshake headers (an API key or
 * a token), the subprotocols to offer (`graphql-transport-ws`), and TLS trust
 * for a self-signed or private-CA server. The subprotocol the server chose is
 * `Conn.protocol`.
 *
 * Client-to-server frames are masked (required by the spec); server frames are
 * not. Needs the default `jennifer` binary (`net`); a protocol error throws
 * `Error{kind: "websocket"}`, a connection dropped mid-frame kind `"closed"`.
 * After any failure but a `receive` that timed out before a message started,
 * the connection is closed.
 * A server-side upgrade
 * is out of scope (it needs an `httpd` connection-hijack hook).
 * @module websocket
 * @example
 * import "websocket.j" as websocket;
 * def ws as websocket.Conn init websocket.connect("ws://echo.example.com/");
 * websocket.send($ws, "hello");
 * def m as websocket.Message init websocket.receive($ws);   # m.kind == "text", m.text == "hello"
 * websocket.close($ws);
 */
use net;
use binary;
use strings;
use convert;
use hash;
use encoding;
use crypto;
use regex;
use lists;
use math;

# The RFC 6455 handshake GUID, concatenated with the client key before SHA-1.
def const WS_MAGIC as string init "258EAFA5-E914-47DA-95CA-C5AB0DC85B11";
def const HANDSHAKE_TIMEOUT_MS as int init 10000;
# Default per-receive read timeout in milliseconds.
def const DEFAULT_TIMEOUT_MS as int init 30000;

# MAX_MESSAGE_BYTES caps a received message. A malicious peer can declare a
# 64-bit frame length (opcode 127) or stream unbounded continuation fragments
# (fin = 0); without a cap either drives the interpreter to OOM. A frame or a
# reassembled message larger than this is refused (a 1009 close where possible).
def const MAX_MESSAGE_BYTES as int init 67108864;
# How many fragments of a message `receive` holds before joining them.
def const FRAGMENT_BATCH as int init 1024;
# MAX_FRAGMENTS caps the data frames of one message: each costs a frame read,
# so a peer streaming 1-byte (or empty) continuations would hold `receive`
# far longer than its size cap suggests, and the read timeout never fires.
def const MAX_FRAGMENTS as int init 65536;

# Frame opcodes.
def const OP_CONT as int init 0;
def const OP_TEXT as int init 1;
def const OP_BINARY as int init 2;
def const OP_CLOSE as int init 8;
def const OP_PING as int init 9;
def const OP_PONG as int init 10;

/**
 * An open WebSocket connection.
 * @field socket {net.Conn} the underlying (plain or TLS) connection
 * @field timeoutMs {int} the per-receive read timeout in milliseconds (0 = the 30 s default;
 *   `math.MAX_INT` = none; negative throws "websocket")
 * @field protocol {string} the subprotocol the server chose from those offered, "" for none
 */
export def struct Conn {
    socket as net.Conn,
    timeoutMs as int,
    protocol as string
};

/**
 * How `connect` opens a connection. The zero value (from
 * `websocket.defaultOptions()`) is what it does without it: the 30 s receive
 * timeout, no extra headers, no subprotocol, and TLS verified against the
 * system roots.
 * @field timeoutMs {int} the per-receive read timeout in milliseconds (0 = the 30 s default;
 *   `math.MAX_INT` = none; negative throws "websocket")
 * @field headers {map of string to string} extra headers for the handshake request, such as an API
 *   key
 * @field protocols {list of string} the subprotocols to offer, in order of preference
 *   (`Sec-WebSocket-Protocol`)
 * @field tlsOptions {net.TLSOptions} the TLS configuration for `wss://` (`caCert` for a private CA
 *   or a self-signed server, `skipVerify`, `minVersion`, `keyExchange`, ...)
 */
export def struct Options {
    timeoutMs as int,
    headers as map of string to string,
    protocols as list of string,
    tlsOptions as net.TLSOptions
};

# TOKEN is an RFC 9110 token: a header name, or a subprotocol name.
def const TOKEN as string init "^[!#$%&'*+.^_`|~0-9A-Za-z-]+$";

# OWNED are the handshake headers the client writes itself. A caller's copy
# would duplicate them, and Sec-WebSocket-Extensions would ask for a framing
# (compression) this module cannot decode.
def const OWNED as list of string init [
    "host",
    "upgrade",
    "connection",
    "sec-websocket-key",
    "sec-websocket-version",
    "sec-websocket-protocol",
    "sec-websocket-extensions",
    "content-length",
    "transfer-encoding"
];

/**
 * A received message.
 * @field kind {string} "text", "binary", "close", or "pong"
 * @field text {string} the decoded text (for a "text" message; "" otherwise)
 * @field data {bytes} the raw payload bytes
 */
export def struct Message {
    kind as string,
    text as string,
    data as bytes
};

# A parsed ws:// / wss:// target (private).
def struct Target {
    secure as bool,
    host as string,
    port as int,
    path as string
};

# A decoded frame (private).
def struct Frame {
    opcode as int,
    fin as int,
    payload as bytes
};

func fail(msg as string) {
    throw Error{kind: "websocket", message: "websocket: " + $msg};
}

# --- byte helpers (private) -------------------------------------------------

# readN reads exactly n bytes, looping over the "up to n" net.readBytes. The
# common case - a single read that satisfies the whole request (a frame header,
# or a body the peer wrote in one go) - is returned as-is, skipping any copy.
# Only a short read falls back to collecting the chunks and joining them once
# (binary.join, a native Go copy); appending byte by byte would feed every byte
# of a large frame through the interpreter, and `$out = binary.concat($out, $chunk)`
# would recopy the whole growing buffer on every short read (O(n^2)).
func readN(socket as net.Conn, n as int) {
    if ($n <= 0) {
        def e as bytes;
        return $e;
    }
    def chunk as bytes init net.readBytes($socket, $n);
    if (len($chunk) == 0) {
        throw Error{kind: "closed", message: "websocket: connection closed mid-frame"};
    }
    if (len($chunk) == $n) {
        return $chunk;
    }
    def parts as list of bytes init [$chunk];
    def total as int init len($chunk);
    while ($total < $n) {
        def more as bytes init net.readBytes($socket, $n - $total);
        if (len($more) == 0) {
            throw Error{kind: "closed", message: "websocket: connection closed mid-frame"};
        }
        $parts[] = $more;
        $total = $total + len($more);
    }
    return binary.join($parts);
}

# randomBytes returns n crypto-grade random bytes. RFC 6455 (section 5.3)
# requires the frame masking key be "derived from a strong source of entropy"
# and hard to predict frame to frame (it is what stops a malicious script from
# steering the on-the-wire bytes to poison an intermediary cache); the
# handshake nonce (Sec-WebSocket-Key) is a random value too. `crypto` satisfies
# both - `math`'s seedable RNG would not.
func randomBytes(n as int) {
    return crypto.randBytes($n);
}

# --- handshake (private) ----------------------------------------------------

# parseUrl splits a ws:// or wss:// URL into a Target.
func parseUrl(url as string) {
    # The host and path are written verbatim into the GET / Host lines of the
    # upgrade request, so a CR / LF / NUL in the URL would smuggle arbitrary HTTP
    # headers (request splitting) into the handshake.
    if (strings.contains($url, "\r") or strings.contains($url, "\n") or
        strings.contains($url, "\0")) {
        fail("URL contains a control character (CR/LF/NUL)");
    }
    def secure as bool init false;
    def rest as string init $url;
    if (strings.startsWith($url, "wss://")) {
        $secure = true;
        $rest = $url[6..];
    } elseif (strings.startsWith($url, "ws://")) {
        $rest = $url[5..];
    } else {
        fail("URL must start with ws:// or wss://");
    }
    # A fragment never goes on the wire (RFC 6455 forbids one).
    def hash as int init strings.indexOf($rest, "#");
    if ($hash >= 0) {
        $rest = $rest[..$hash];
    }
    # The authority ends at the first "/" or "?": "ws://h?x" has the target
    # "/?x", not the host "h?x".
    def path as string init "/";
    def hostport as string init $rest;
    def cut as int init strings.indexOf($rest, "/");
    def q as int init strings.indexOf($rest, "?");
    if ($q >= 0 and ($cut < 0 or $q < $cut)) {
        $cut = $q;
    }
    if ($cut >= 0) {
        $hostport = $rest[..$cut];
        $path = $rest[$cut..];
        if (strings.startsWith($path, "?")) {
            $path = "/" + $path;
        }
    }
    if (strings.contains($hostport, "@")) {
        fail("URL must not hold credentials; send them as a header (Options.headers)");
    }
    def host as string init $hostport;
    def portText as string init "";
    if (strings.startsWith($hostport, "[")) {
        # A bracketed IPv6 literal keeps its brackets, as the Host header and
        # the dial address both want them.
        def rb as int init strings.indexOf($hostport, "]");
        if ($rb < 0) {
            fail("URL host has an unclosed \"[\"");
        }
        $host = $hostport[..$rb + 1];
        def after as string init $hostport[$rb + 1..];
        if (strings.startsWith($after, ":")) {
            $portText = $after[1..];
        } elseif ($after != "") {
            fail("URL host is malformed");
        }
    } else {
        def colon as int init strings.indexOf($hostport, ":");
        if ($colon >= 0) {
            $host = $hostport[..$colon];
            $portText = $hostport[$colon + 1..];
        }
    }
    if ($host == "" or $host == "[]" or regex.matches('[\x00-\x20\x7f]', $host)) {
        fail("URL has no host, or a malformed one");
    }
    if (regex.matches('[\x00-\x20\x7f]', $path)) {
        fail("URL path contains whitespace or a control character (percent-encode it)");
    }
    def port as int init 80;
    if ($secure) {
        $port = 443;
    }
    if ($portText != "") {
        if (not regex.matches('^[0-9]{1,5}$', $portText) or convert.toInt($portText) < 1 or
            convert.toInt($portText) > 65535) {
            fail("URL port is not a number from 1 to 65535");
        }
        $port = convert.toInt($portText);
    }
    return Target{secure: $secure, host: $host, port: $port, path: $path};
}

# makeKey returns a fresh base64 Sec-WebSocket-Key (16 random bytes).
func makeKey() {
    return encoding.toText("base64", randomBytes(16));
}

# acceptFor computes the expected Sec-WebSocket-Accept for a client key:
# base64(SHA1(key + magic)). hash.compute returns the raw 20 digest bytes.
func acceptFor(key as string) {
    def concat as bytes init encoding.encode("utf-8", $key + WS_MAGIC);
    def raw as bytes init hash.compute("sha1", $concat);
    return encoding.toText("base64", $raw);
}

# readHandshakeResponse reads bytes until the CRLFCRLF header terminator.
# It reads a byte at a time (the terminator must not be over-read into the first
# frame, and readN blocks for exactly its count), but accumulates into a byte
# buffer and decodes once - a growing `string +` per byte would be O(N^2).
func readHandshakeResponse(socket as net.Conn) as string {
    def buf as bytes;
    def done as bool init false;
    repeat {
        def one as bytes init readN($socket, 1);
        $buf[] = $one[0];
        def m as int init len($buf);
        # `\r\n\r\n` is 13,10,13,10.
        if ($m >= 4 and $buf[$m - 1] == 10 and $buf[$m - 2] == 13 and $buf[$m - 3] == 10 and
            $buf[$m - 4] == 13) {
            $done = true;
        }
        if ($m > 8192) {
            throw Error{kind: "limit", message: "websocket: handshake response too large"};
        }
    } until ($done);
    def text as string;
    try {
        $text = encoding.decode("utf-8", $buf);
    } catch (e) {
        fail("handshake response is not valid UTF-8");
    }
    return $text;
}

# statusCodeOf extracts the numeric status code (the token after the first
# space) from an HTTP status line, so a code check can't be fooled by "101"
# appearing elsewhere on the line.
func statusCodeOf(statusLine as string) {
    def sp as int init strings.indexOf($statusLine, " ");
    if ($sp < 0) {
        return "";
    }
    def rest as string init $statusLine[$sp + 1..];
    def spTwo as int init strings.indexOf($rest, " ");
    if ($spTwo < 0) {
        return strings.trim($rest);
    }
    return $rest[..$spTwo];
}

# headerValue finds a header's value (case-insensitive name) in the response
# lines, preserving the value's original case.
func headerValue(lines as list of string, name as string) {
    for (def i in 1..len($lines)) {
        def line as string init $lines[$i];
        def colon as int init strings.indexOf($line, ":");
        if ($colon >= 0) {
            def key as string init strings.lower(strings.trim($line[..$colon]));
            if ($key == $name) {
                return strings.trim($line[$colon + 1..]);
            }
        }
    }
    return "";
}

# checkOptions refuses extra headers and subprotocols that would break the
# handshake: a name that is not a token, a value with CR / LF / NUL (request
# splitting), or a header the client writes itself (OWNED).
func checkOptions(o as Options) {
    for (def name in $o.headers) {
        if (not regex.matches(TOKEN, $name)) {
            fail("header name is not a valid token");
        }
        if (regex.matches('[\x00-\x08\x0a-\x1f\x7f]', $o.headers[$name])) {
            fail("header " + $name + " value contains a control character");
        }
        if (lists.contains(OWNED, strings.lower($name))) {
            fail("header " + $name + " is set by the client itself");
        }
    }
    for (def p in $o.protocols) {
        if (not regex.matches(TOKEN, $p)) {
            fail("subprotocol name is not a valid token");
        }
    }
}

# hasToken reports whether a comma-separated header value holds token
# (case-insensitive), as "Connection: keep-alive, Upgrade" holds "upgrade".
func hasToken(value as string, token as string) {
    for (def part in strings.split($value, ",")) {
        if (strings.lower(strings.trim($part)) == $token) {
            return true;
        }
    }
    return false;
}

# handshake sends the Upgrade request, checks the response as RFC 6455
# section 4.1 asks (101, Upgrade, Connection, the accept key, no subprotocol
# or extension that was not offered), and returns the chosen subprotocol.
func handshake(socket as net.Conn, t as Target, key as string, o as Options) {
    def hostHeader as string init $t.host;
    if ((not $t.secure and not ($t.port == 80)) or ($t.secure and not ($t.port == 443))) {
        $hostHeader = "{$t.host}:{$t.port}";
    }
    def req as string init "GET " + $t.path + " HTTP/1.1\r\n" +
        "Host: " + $hostHeader + "\r\n" +
        "Upgrade: websocket\r\n" +
        "Connection: Upgrade\r\n" +
        "Sec-WebSocket-Key: " + $key + "\r\n" +
        "Sec-WebSocket-Version: 13\r\n";
    if (len($o.protocols) > 0) {
        $req = $req + "Sec-WebSocket-Protocol: " + strings.join($o.protocols, ", ") + "\r\n";
    }
    for (def name in $o.headers) {
        $req = $req + $name + ": " + $o.headers[$name] + "\r\n";
    }
    net.writeBytes($socket, encoding.encode("utf-8", $req + "\r\n"));
    def resp as string init readHandshakeResponse($socket);
    def lines as list of string init strings.split($resp, "\r\n");
    if (not strings.startsWith($lines[0], "HTTP/1.1 ") or statusCodeOf($lines[0]) != "101") {
        fail("handshake rejected: " + regex.replace('[\x00-\x1f\x7f]', $lines[0], " "));
    }
    if (strings.lower(headerValue($lines, "upgrade")) != "websocket" or
        not hasToken(headerValue($lines, "connection"), "upgrade")) {
        fail("handshake response is not a WebSocket upgrade");
    }
    if (not (headerValue($lines, "sec-websocket-accept") == acceptFor($key))) {
        fail("invalid Sec-WebSocket-Accept");
    }
    if (headerValue($lines, "sec-websocket-extensions") != "") {
        fail("server enabled an extension that was not offered");
    }
    def chosen as string init headerValue($lines, "sec-websocket-protocol");
    if ($chosen != "" and not lists.contains($o.protocols, $chosen)) {
        fail("server chose a subprotocol that was not offered");
    }
    return $chosen;
}

# --- framing (private) ------------------------------------------------------

# encodeFrameMasked builds one client frame (FIN set, masked) with an explicit
# mask - the deterministic core `encodeFrame` wraps with a random mask.
func encodeFrameMasked(opcode as int, payload as bytes, mask as bytes) {
    def frame as bytes;
    $frame[] = 0x80 | $opcode;
    def n as int init len($payload);
    if ($n < 126) {
        $frame[] = 0x80 | $n;
    } elseif ($n < 65536) {
        $frame[] = 0x80 | 126;
        $frame[] = ($n >> 8) & 0xff;
        $frame[] = $n & 0xff;
    } else {
        $frame[] = 0x80 | 127;
        def s as int init 56;
        while ($s >= 0) {
            $frame[] = ($n >> $s) & 0xff;
            $s = $s - 8;
        }
    }
    return binary.join([$frame, $mask, binary.bitXor($payload, $mask)]);
}

# encodeFrame builds one client frame with a fresh random mask.
func encodeFrame(opcode as int, payload as bytes) {
    return encodeFrameMasked($opcode, $payload, randomBytes(4));
}

# readFrame reads and decodes one server frame off the socket; a server frame
# is never masked.
func readFrame(socket as net.Conn) {
    return readFrameAfter($socket, readN($socket, 1));
}

# readFrameAfter reads the rest of a frame whose first byte is in hand.
func readFrameAfter(socket as net.Conn, first as bytes) {
    def h as bytes init binary.concat($first, readN($socket, 1));
    # RSV1-3 belong to an extension (RSV1 is compression), and none was
    # negotiated: a frame with one set cannot be read correctly.
    if (($h[0] & 0x70) != 0) {
        fail("frame has reserved bits set (an extension that was not negotiated)");
    }
    def opcode as int init $h[0] & 0x0f;
    def fin as int init ($h[0] >> 7) & 1;
    def masked as int init ($h[1] >> 7) & 1;
    def n as int init $h[1] & 0x7f;
    # RFC 6455 section 5: a client fails the connection on a masked server
    # frame, an opcode it does not know, and a control frame that is
    # fragmented or longer than 125 bytes.
    if ($masked == 1) {
        fail("server frame is masked");
    }
    if (($opcode > OP_BINARY and $opcode < OP_CLOSE) or $opcode > OP_PONG) {
        fail("frame has an unknown opcode {$opcode}");
    }
    if ($opcode >= OP_CLOSE and ($fin == 0 or $n > 125)) {
        fail("control frame is fragmented or longer than 125 bytes");
    }
    if ($n == 126) {
        $n = binary.readUint("be", readN($socket, 2), 0, 2);
        minimalLength($n, 126);
    } elseif ($n == 127) {
        def e as bytes init readN($socket, 8);
        # Anything with a high byte set is far past the cap; refuse it with the
        # module's own error before reading the length.
        if ($e[0] != 0 or $e[1] != 0 or $e[2] != 0 or $e[3] != 0) {
            throw Error{
                kind: "limit",
                message: "websocket: frame declares more than the {MAX_MESSAGE_BYTES}-byte limit"
            };
        }
        $n = binary.readUint("be", $e, 0, 8);
        minimalLength($n, 65536);
    }
    if ($n > MAX_MESSAGE_BYTES) {
        throw Error{
            kind: "limit",
            message: "websocket: frame declares {$n} bytes, over the {MAX_MESSAGE_BYTES}-byte limit"
        };
    }
    def payload as bytes;
    if ($n > 0) {
        $payload = readN($socket, $n);
    }
    return Frame{opcode: $opcode, fin: $fin, payload: $payload};
}

# minimalLength refuses a payload length sent in a longer form than it needs
# (RFC 6455 5.2): this form starts at `least`.
func minimalLength(n as int, least as int) {
    if ($n < $least) {
        fail("frame length {$n} is not in its shortest form");
    }
}

# checkClose refuses a close payload RFC 6455 does not allow (5.5.1, 7.4): it is
# empty, or a status code that may be sent and a UTF-8 reason.
func checkClose(payload as bytes) {
    if (len($payload) == 0) {
        return;
    }
    if (len($payload) == 1) {
        fail("close frame has a 1-byte payload");
    }
    def code as int init binary.readUint("be", $payload, 0, 2);
    # 1004 to 1006 are reserved for local use, 1012 to 1014 registered later.
    if (not (($code >= 1000 and $code <= 1003) or ($code >= 1007 and $code <= 1014) or
        ($code >= 3000 and $code <= 4999))) {
        fail("close frame has the status code {$code}, which may not be sent");
    }
    try {
        encoding.decode("utf-8", $payload[2..]);
    } catch (e) {
        fail("close frame has a reason that is not valid UTF-8");
    }
}

# --- API (exported) ---------------------------------------------------------

/**
 * The zero `Options`: what `connect` does without them. Set fields on the
 * result.
 * @return {Options} the default options
 */
export func defaultOptions() as Options {
    def o as Options;
    return $o;
}

/**
 * Open a WebSocket connection to a ws:// or wss:// URL. `Options` sets extra
 * handshake headers, the subprotocols to offer, TLS trust and the receive
 * timeout; left out, the 30 s receive timeout, no extra headers or
 * subprotocols, TLS verified against the system roots. The subprotocol the
 * server picked is `protocol` on the returned `Conn` ("" when it picked none;
 * whether that is acceptable is the caller's call).
 * @param url {string} the ws:// or wss:// URL
 * @param options? {Options} how to connect; left out, the defaults
 * @return {Conn} the open connection
 * @throws {Error} kind "websocket" on a bad URL or option, or a failed handshake
 */
export func connect(url as string, options? as Options) as Conn {
    if ($options.timeoutMs < 0) {
        fail("Options.timeoutMs must be >= 0 (0 = the 30000 default, math.MAX_INT = none), " +
            "got " + convert.toString($options.timeoutMs));
    }
    def t as Target init parseUrl($url);
    checkOptions($options);
    def timeoutMs as int init $options.timeoutMs;
    if ($timeoutMs == 0) {
        $timeoutMs = DEFAULT_TIMEOUT_MS;
    }
    def addr as string init "{$t.host}:{$t.port}";
    def socket as net.Conn;
    if ($t.secure) {
        $socket = net.connect(
            $addr,
            net.ConnectOptions{
                timeoutMs: HANDSHAKE_TIMEOUT_MS,
                tls: true,
                tlsOptions: $options.tlsOptions
            });
    } else {
        $socket = net.connect($addr, net.ConnectOptions{timeoutMs: HANDSHAKE_TIMEOUT_MS});
    }
    # A failed HTTP upgrade must not leak the socket; on success the caller
    # owns the open connection.
    errdefer net.close($socket);
    # The handshake both writes the upgrade request and reads the response, so
    # bound each direction.
    net.setWriteDeadline($socket, HANDSHAKE_TIMEOUT_MS);
    net.setReadDeadline($socket, HANDSHAKE_TIMEOUT_MS);
    def chosen as string init handshake($socket, $t, makeKey(), $options);
    net.setWriteDeadline($socket, 0);
    net.setReadDeadline($socket, 0);
    return Conn{socket: $socket, timeoutMs: $timeoutMs, protocol: $chosen};
}

# netTimeout turns a Conn's timeoutMs into net's deadline: 0 is the default,
# math.MAX_INT none (net's 0), a negative value throws.
func netTimeout(ms as int) as int {
    if ($ms < 0) {
        fail("Conn.timeoutMs must be >= 0 (0 = the {DEFAULT_TIMEOUT_MS} default, " +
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

# sendFrame writes one masked frame, bounded by the connection timeout. A failed
# write may have sent part of the frame, so it closes the connection.
func sendFrame(c as Conn, opcode as int, payload as bytes) {
    def timeoutMs as int init netTimeout($c.timeoutMs);
    try {
        net.setWriteDeadline($c.socket, $timeoutMs);
        net.writeBytes($c.socket, encodeFrame($opcode, $payload));
        net.setWriteDeadline($c.socket, 0);
    } catch (e) {
        net.close($c.socket);
        throw $e;
    }
}

/**
 * Send a text message.
 * @param c {Conn} the connection
 * @param text {string} the message text
 */
export func send(c as Conn, text as string) as null {
    sendFrame($c, OP_TEXT, encoding.encode("utf-8", $text));
}

/**
 * Send a binary message.
 * @param c {Conn} the connection
 * @param data {bytes} the message payload
 */
export func sendBytes(c as Conn, data as bytes) as null {
    sendFrame($c, OP_BINARY, $data);
}

/**
 * Send a ping (empty payload).
 * @param c {Conn} the connection
 */
export func ping(c as Conn) as null {
    def empty as bytes;
    sendFrame($c, OP_PING, $empty);
}

# fragmentGuard refuses a message's `frames`-th data frame past MAX_FRAGMENTS
# with a 1009 (message too big) close and kind "limit".
func fragmentGuard(c as Conn, frames as int) as null {
    if ($frames <= MAX_FRAGMENTS) {
        return;
    }
    def code as bytes;
    $code[] = 3;
    $code[] = 241;
    sendFrame($c, OP_CLOSE, $code);
    throw Error{
        kind: "limit",
        message: "websocket: message has more than {MAX_FRAGMENTS} fragments"
    };
}

/**
 * Receive the next message. Pings are answered with pongs and skipped;
 * fragmented text / binary messages are reassembled. A close frame is returned
 * as kind "close". The connection timeout bounds the whole call. A timeout (or
 * a cancelled task) before the first byte of a message leaves the connection
 * open, so `receive` may be called again; any other failure closes it (RFC 6455
 * section 7.1.7), since the rest of the frame would be read as frames of its
 * own.
 * @param c {Conn} the connection
 * @return {Message} the next message
 * @throws {Error} kind "websocket" on a protocol error, "limit" for a message over 64 MiB or 65,536
 *   fragments, "timeout" when no whole message arrives in time, "closed" for a connection dropped
 *   mid-frame or already closed
 */
export func receive(c as Conn) as Message {
    net.setReadDeadline($c.socket, netTimeout($c.timeoutMs));
    def m as Message;
    while ($m.kind == "") {
        def first as bytes init firstByte($c.socket);
        try {
            $m = receiveAfter($c, $first);
        } catch (e) {
            net.close($c.socket);
            throw $e;
        }
    }
    return $m;
}

# firstByte reads the first byte of a frame with no message begun. A timeout or
# a cancelled task there leaves the stream in step and the connection open; any
# other failure closes it.
func firstByte(socket as net.Conn) as bytes {
    try {
        return readN($socket, 1);
    } catch (e) {
        if ($e.kind == "timeout" or $e.kind == "cancelled") {
            net.setReadDeadline($socket, 0);
        } else {
            net.close($socket);
        }
        throw $e;
    }
}

# receiveAfter reads the message whose first byte is in hand. A ping with no
# message begun is answered and comes back as a Message of kind "".
func receiveAfter(c as Conn, first as bytes) as Message {
    # Data fragments collect in a list and join once (binary.join, a native Go
    # copy) when the message completes; accLen tracks the reassembled size.
    # Every FRAGMENT_BATCH fragments are joined into one entry of `fragments`,
    # and empty ones are dropped: a list entry costs far more than a 1-byte
    # payload, so a peer sending tiny fragments would otherwise use many times
    # MAX_MESSAGE_BYTES.
    def fragments as list of bytes init [];
    def pending as list of bytes init [];
    def accLen as int init 0;
    def frames as int init 0;
    def dataOpcode as int init OP_TEXT;
    # `started` marks that a data message is being reassembled, so a control
    # frame (ping / pong) interleaved between fragments does not abandon the
    # partial message: RFC 6455 allows control frames between data fragments.
    def started as bool init false;
    def done as bool init false;
    def control as Message;
    def isControl as bool init false;
    def f as Frame init readFrameAfter($c.socket, $first);
    repeat {
        if ($f.opcode == OP_PING) {
            sendFrame($c, OP_PONG, $f.payload);
            if (not $started) {
                # back to waiting for a message, with nothing of one read
                return Message{kind: "", text: "", data: $f.payload};
            }
        } elseif ($f.opcode == OP_PONG) {
            # A pong interleaved in a fragmented message is ignored so
            # reassembly continues; only a standalone pong surfaces as a
            # message.
            if (not $started) {
                $control = Message{kind: "pong", text: "", data: $f.payload};
                $isControl = true;
                $done = true;
            }
        } elseif ($f.opcode == OP_CLOSE) {
            checkClose($f.payload);
            $control = Message{kind: "close", text: "", data: $f.payload};
            $isControl = true;
            $done = true;
        } else {
            # A continuation must follow a started message, and a new message
            # must not start inside one.
            if ($f.opcode == OP_CONT and not $started) {
                fail("continuation frame without a message to continue");
            }
            if ($f.opcode != OP_CONT and $started) {
                fail("new message started inside a fragmented one");
            }
            $started = true;
            $frames = $frames + 1;
            fragmentGuard($c, $frames);
            if (not ($f.opcode == OP_CONT)) {
                $dataOpcode = $f.opcode;
            }
            if (len($f.payload) > 0) {
                $pending[] = $f.payload;
                if (len($pending) >= FRAGMENT_BATCH) {
                    $fragments[] = binary.join($pending);
                    $pending = [];
                }
            }
            $accLen = $accLen + len($f.payload);
            if ($accLen > MAX_MESSAGE_BYTES) {
                # Refuse the oversized message: send a 1009 (message too big)
                # close and abort, rather than growing memory unbounded.
                def code as bytes;
                $code[] = 3;
                $code[] = 241;
                sendFrame($c, OP_CLOSE, $code);
                throw Error{
                    kind: "limit",
                    message: "websocket: reassembled message exceeds the " +
                        "{MAX_MESSAGE_BYTES}-byte limit"
                };
            }
            if ($f.fin == 1) {
                $done = true;
            }
        }
        if (not $done) {
            $f = readFrame($c.socket);
        }
    } until ($done);
    net.setReadDeadline($c.socket, 0);
    if ($isControl) {
        return $control;
    }
    $fragments[] = binary.join($pending);
    def acc as bytes init binary.join($fragments);
    if ($dataOpcode == OP_TEXT) {
        def text as string;
        try {
            $text = encoding.decode("utf-8", $acc);
        } catch (e) {
            fail("text message is not valid UTF-8");
        }
        return Message{kind: "text", text: $text, data: $acc};
    }
    return Message{kind: "binary", text: "", data: $acc};
}

# isClosed reports whether this side has closed the socket.
func isClosed(socket as net.Conn) as bool {
    try {
        net.setReadDeadline($socket, 0);
        return false;
    } catch (e) {
        return $e.kind == "closed";
    }
}

/**
 * Send a close frame and shut the connection. On a connection already closed (by
 * an earlier `close`, or by a failure) it does nothing.
 * @param c {Conn} the connection
 */
export func close(c as Conn) as null {
    if (isClosed($c.socket)) {
        return;
    }
    # The socket is shut even when the close-frame write throws (a dead peer
    # must not leak the fd).
    defer net.close($c.socket);
    def empty as bytes;
    sendFrame($c, OP_CLOSE, $empty);
}
