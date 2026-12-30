# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * A client for a memcached server, speaking its classic text protocol over the
 * `net` system library. Store with an expiration (`set` / `add`), read (`get`),
 * remove (`delete`), count atomically (`incr` / `decr`), and re-arm a key's
 * expiry (`touch`). memcached is a volatile cache - keys expire on their
 * `exptime` and the server evicts under memory pressure - so it suits sessions,
 * rate limits, and derived data, not a system of record. `exptime` is seconds
 * (0 = never expire, until evicted); memcached reads a value over 30 days as a
 * Unix time, so a longer TTL is sent as now plus the TTL. A protocol error
 * (`ERROR` / `CLIENT_ERROR` / `SERVER_ERROR`) throws a catchable `memcache.MemcacheError` (kind
 * "memcache") with the `reply` and the server's `text`. The value
 * block is framed over bytes by the server's byte count, so a value whose byte
 * length differs from its rune length (any non-ASCII UTF-8 text) round-trips
 * byte-exact. `kvStore` wraps a session as a `kvstore.Store`, the backend
 * `session` and `ratelimit` take. Needs the default `jennifer` binary (uses
 * `net`).
 * @module memcache
 * @note Absent keys: `get` returns `""`, `incr` / `decr` -1.
 * @example
 * def mc as memcache.Session init memcache.connect(
 *     memcache.Options{host: "127.0.0.1", port: 11211});
 * memcache.set($mc, "greeting", "hello", 60);
 * io.printf("%s\n", memcache.get($mc, "greeting"));
 * memcache.quit($mc);
 */
use encoding;
use net;
use binary;
use strings;
use convert;
use time;
use math;
use regex;
import "./kvstore.j" as kvstore;
import "./transport.j" as transport;

/**
 * Connection settings (plaintext; memcached's text protocol has no auth / TLS).
 * @field host {string} the server host
 * @field port {int} the server port, 1-65535 (11211 by convention); no default
 * @field deadlineMs {int} the most one call may take as a whole, in milliseconds
 *   (`Session.deadlineMs`): 0 (the default) and `math.MAX_INT` are no such limit, negative throws
 *   "memcache"
 */
export def struct Options {
    host as string,
    port as int,
    deadlineMs as int init 0
};

# The default per-read idle timeout (ms), so a hung server fails instead of
# blocking forever. `Session.timeoutMs` 0 means it; `math.MAX_INT` is no deadline.
def const DEFAULT_TIMEOUT_MS as int init 30000;

# Cap on a server-declared value length (64 MiB, the tree-wide house rule): a
# hostile or desynchronised server declaring a huge `VALUE ... <bytes>` would
# otherwise drive `fillBytes` to OOM the (recover-less) interpreter.
def const MAX_VALUE_BYTES as int init 67108864;
# MAX_LINE_BYTES caps a reply line (a VALUE header, a status, an error text),
# not counting its CRLF: a server sending no CRLF fails with kind "limit"
# instead of growing the buffer.
def const MAX_LINE_BYTES as int init 65536;
# memcached reads an exptime over 30 days as an absolute Unix time.
def const MAX_RELATIVE_EXPTIME as int init 2592000;
# READ_CHUNK is the most one socket read takes.
def const READ_CHUNK as int init 4096;
# WRITE_CHUNK is the most bytes one write sends under one deadline.
def const WRITE_CHUNK as int init 65536;
# INCR_ATTEMPTS is how often incrWindow starts over when the counter expires or
# is evicted between two of its commands.
def const INCR_ATTEMPTS as int init 5;

/**
 * An open memcached connection.
 * @field conn {net.Conn} the underlying socket
 * @field timeoutMs {int} idle timeout of each read and each 64 KiB written, in milliseconds
 *   (0 = the 30000 default; `math.MAX_INT` = no deadline; negative throws "memcache")
 * @field deadlineMs {int} the most one call may take from its start to the end of its reply, in
 *   milliseconds; past it kind "timeout", which closes the connection. 0 and `math.MAX_INT` are no
 *   such limit (`timeoutMs` alone only bounds a stall), negative throws "memcache"
 */
export def struct Session {
    conn as net.Conn,
    timeoutMs as int,
    deadlineMs as int init 0
};

/**
 * One value read by `gets`: its string value, the server's CAS token (an opaque
 * version counter), and whether the key was found. Pass `cas` to `cas` for a
 * check-and-set that only stores if no one else changed the value meanwhile.
 * @field value {string} the value ("" when not found)
 * @field cas {int} the CAS token to hand to `cas` (0 when not found)
 * @field found {bool} whether the key was present
 */
export def struct Item {
    value as string,
    cas as int,
    found as bool
};

# One CRLF-terminated protocol line plus the still-buffered remainder. `rest`
# is `bytes`: a value block is framed by a byte count and the remainder after a
# line can hold the start of one, so the buffer stays bytes and a payload is
# decoded to a string only once fully extracted.
def struct Line {
    text as string,
    rest as bytes
};

# One raw value block parsed from a get / gets reply: the key, the value as bytes
# (decoded to a string only by the string-returning verbs), and the CAS token
# (0 unless the command was `gets`).
def const CRLF as bytes init encoding.encode("utf-8", "\r\n");

def struct RawItem {
    key as string,
    value as bytes,
    cas as int
};

# --- wire helpers (private) ----------------------------------------

# writeCmd is writeAll for a command's text.
func writeCmd(session as Session, text as string) as transport.Deadline {
    return writeAll($session, encoding.encode("utf-8", $text));
}

# writeAll sends `data` in WRITE_CHUNK pieces, each under a write deadline of the
# session's timeout, so a server that stops reading throws kind "timeout"
# instead of blocking without limit. A failed write may have sent part of a
# command, so it closes the connection. The exchange starts here: it returns its
# deadline, for the reads of the reply.
func writeAll(session as Session, data as bytes) as transport.Deadline {
    # A bad timeoutMs or deadlineMs throws before anything is on the wire.
    def timeoutMs as int init netTimeout($session.timeoutMs);
    checkDeadline("Session", $session.deadlineMs);
    def by as transport.Deadline init transport.deadlineIn($session.deadlineMs);
    def n as int init len($data);
    try {
        for (def i as int init 0; $i < $n; $i = $i + WRITE_CHUNK) {
            net.setWriteDeadline($session.conn, transport.timeLeft($by, $timeoutMs, "memcache"));
            net.writeBytes($session.conn, $data[$i..math.min($i + WRITE_CHUNK, $n)]);
        }
        net.setWriteDeadline($session.conn, 0);
    } catch (e) {
        net.close($session.conn);
        throw $e;
    }
    return $by;
}

# checkDeadline refuses a negative deadlineMs of `what` (Options or Session).
func checkDeadline(what as string, ms as int) {
    if ($ms < 0) {
        fail("memcache: {$what}.deadlineMs must not be negative (0 = none), got {$ms}");
    }
}

# armRead sets the read deadline of the next socket read: the session's idle
# timeout, or what is left of the exchange.
func armRead(session as Session, by as transport.Deadline) {
    net.setReadDeadline(
        $session.conn,
        transport.timeLeft($by, netTimeout($session.timeoutMs), "memcache"));
}

# netTimeout turns a Session.timeoutMs into net's deadline (0 = none): 0 is
# DEFAULT_TIMEOUT_MS, math.MAX_INT none, a negative value throws.
func netTimeout(ms as int) as int {
    if ($ms < 0) {
        fail("memcache: Session.timeoutMs must not be negative (0 = the default, " +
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

# emptyBytes returns a fresh empty bytes value (a zero-length starting buffer).
func emptyBytes() {
    def e as bytes;
    return $e;
}

# closedEarly throws the error for a server that closed mid-reply: the generic
# kind "closed", not a MemcacheError (a cut-off value must not be returned).
func closedEarly() {
    throw Error{kind: "closed", message: "memcache: connection closed before the reply completed"};
}

# recvLine reads one CRLF-terminated line, returning it (without the CRLF, as a
# string - protocol lines are ASCII) and the raw byte remainder after it. A
# failure (a timeout, a peer close, the cap, a line that is no UTF-8) leaves the
# reply partly unread, so it closes the connection: a later call throws kind
# "closed" instead of reading the rest as its own reply.
func recvLine(session as Session, buf as bytes, by as transport.Deadline) as Line {
    try {
        return readLine($session, $buf, $by);
    } catch (e) {
        net.close($session.conn);
        throw $e;
    }
}

# readLine is `recvLine`'s reader. Socket reads take up to READ_CHUNK bytes
# and append in place; the CRLF scan resumes near the old end.
func readLine(session as Session, buf as bytes, by as transport.Deadline) as Line {
    def b as bytes init $buf;
    def crlf as bytes init encoding.encode("utf-8", "\r\n");
    def scanFrom as int init 0;
    while (true) {
        # Scan for CRLF, resuming near the buffer end (1-byte overlap for a
        # straddling CRLF), so a server sending a very long line stays O(n).
        # The cap counts the line without its CRLF. Without a CRLF yet, a
        # buffer of MAX_LINE_BYTES + 1 bytes may still end in the CR.
        def blen as int init len($b);
        def nl as int init binary.indexOf($b, $crlf, $scanFrom);
        if ($nl > MAX_LINE_BYTES or ($nl < 0 and $blen > MAX_LINE_BYTES + 1)) {
            throw Error{
                kind: "limit",
                message: "memcache: a reply line exceeds the {MAX_LINE_BYTES}-byte limit"
            };
        }
        if ($nl >= 0) {
            return Line{text: decodeLine($b[..$nl]), rest: $b[$nl + 2..]};
        }
        armRead($session, $by);
        def chunk as bytes init net.readBytes($session.conn, READ_CHUNK);
        if (len($chunk) == 0) {
            closedEarly();
        }
        $b = binary.concat($b, $chunk);
        $scanFrom = $blen - 1;
        if ($scanFrom < 0) {
            $scanFrom = 0;
        }
    }
    return Line{text: "", rest: emptyBytes()};
}

# decodeLine decodes a reply line; one that is no UTF-8 is a malformed reply.
func decodeLine(raw as bytes) as string {
    try {
        return encoding.decode("utf-8", $raw);
    } catch (e) {
        fail("malformed reply: a line is not UTF-8");
    }
    return "";
}

# fillBytes reads until the buffer holds at least `n` bytes, framing over the
# raw byte stream (`n` is a byte count). A failure closes the connection, as
# in `recvLine`.
func fillBytes(session as Session, buf as bytes, n as int, by as transport.Deadline) as bytes {
    try {
        return readAtLeast($session, $buf, $n, $by);
    } catch (e) {
        net.close($session.conn);
        throw $e;
    }
}

func readAtLeast(session as Session, buf as bytes, n as int, by as transport.Deadline) as bytes {
    def parts as list of bytes init [$buf];
    def have as int init len($buf);
    while ($have < $n) {
        armRead($session, $by);
        def chunk as bytes init net.readBytes($session.conn, READ_CHUNK);
        if (len($chunk) == 0) {
            closedEarly();
        }
        $parts[] = $chunk;
        $have = $have + len($chunk);
    }
    return binary.join($parts);
}

/**
 * A failed memcached operation. Every error of kind `"memcache"` is one, so its
 * fields are safe to read once the kind matches.
 * @field kind {string} always `"memcache"`
 * @field message {string} the server's error line, or what went wrong
 * @field reply {string} the server's error reply: `ERROR` (an unknown command), `CLIENT_ERROR` (the
 *   request was malformed) or `SERVER_ERROR` (the server failed, e.g. out of memory: retry later);
 *   "" for another failure
 * @field text {string} the server's text after the reply word, "" when none
 * @example
 * try {
 *     memcache.set($s, "k", "v", 60);
 * } catch (e) {
 *     if ($e.kind == "memcache" and $e.reply == "SERVER_ERROR") {
 *         io.printf("the server failed: %s\n", $e.text);
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct MemcacheError {
    kind as string,
    message as string,
    reply as string,
    text as string
};

# fail throws a catchable memcache error.
func fail(message as string) {
    throw MemcacheError{kind: "memcache", message: $message, reply: "", text: ""};
}

# replyError throws the MemcacheError of a server error line: its reply word
# and the text after it.
func replyError(line as string, reply as string) {
    throw MemcacheError{
        kind: "memcache",
        message: $line,
        reply: $reply,
        text: strings.trim($line[len($reply)..])
    };
}

# outOfStep closes a session whose reply could not be parsed (the rest of it is
# still on the wire) and throws a MemcacheError for it.
func outOfStep(session as Session, message as string) {
    net.close($session.conn);
    fail("malformed reply: " + $message);
}

# decimal parses an unsigned decimal field of a reply (a length, flags, a CAS
# token, a counter): 1 to 19 ASCII digits; -1 when it is none.
func decimal(text as string) as int {
    def raw as bytes init encoding.encode("utf-8", $text);
    if (len($raw) == 0 or len($raw) > 19) {
        return -1;
    }
    for (def c in $raw) {
        if ($c < 48 or $c > 57) {
            return -1;
        }
    }
    try {
        return convert.toInt($text);
    } catch (e) {
        return -1;
    }
}

# wireExptime is the exptime sent for a TTL of `ttl` seconds at Unix time
# `nowSec`: memcached reads a value over 30 days as an absolute Unix time, so a
# longer TTL goes out as `nowSec + ttl`.
func wireExptime(ttl as int, nowSec as int) as int {
    if ($ttl > MAX_RELATIVE_EXPTIME) {
        return $nowSec + $ttl;
    }
    return $ttl;
}

# exptimeNow is wireExptime at the current time. A negative TTL is refused:
# memcached would answer STORED and expire the item at once.
func exptimeNow(ttl as int) as int {
    if ($ttl < 0) {
        fail("memcache: ttlSec must not be negative (0 = never expire), got {$ttl}");
    }
    if ($ttl > MAX_RELATIVE_EXPTIME) {
        return wireExptime($ttl, time.unix(time.now()));
    }
    return $ttl;
}

# checkValueLen rejects a server-declared VALUE length outside [0, MAX_VALUE_BYTES]
# before it is used to size a read. Over the cap is the generic kind "limit".
func checkValueLen(n as int) {
    if ($n < 0) {
        fail("VALUE length out of range: {$n}");
    }
    if ($n > MAX_VALUE_BYTES) {
        throw Error{
            kind: "limit",
            message: "memcache: VALUE length {$n} exceeds the cap of {MAX_VALUE_BYTES} bytes"
        };
    }
    return;
}

# checkKey rejects a key that would corrupt the text protocol. memcached keys may
# not be empty, exceed 250 bytes, or contain a space, control byte (<= 0x20), or
# DEL (0x7f); a CR/LF in particular would inject extra command lines the server
# executes, so this is validated in the module - once - rather than left
# to every caller (session ids, rate-limit keys, and app data all flow here).
func checkKey(key as string) {
    def raw as bytes init encoding.encode("utf-8", $key);
    if (len($raw) == 0) {
        fail("key must not be empty");
    }
    if (len($raw) > 250) {
        fail("key exceeds the 250-byte memcached limit");
    }
    def i as int init 0;
    while ($i < len($raw)) {
        def b as int init $raw[$i];
        if ($b <= 32 or $b == 127) {
            fail("key contains an illegal byte (space, control, or DEL) at position {$i}");
        }
        $i = $i + 1;
    }
}

# checkError throws on a protocol-error reply line.
func checkError(line as string) {
    if (strings.startsWith($line, "ERROR")) {
        replyError($line, "ERROR");
    }
    if (strings.startsWith($line, "CLIENT_ERROR")) {
        replyError($line, "CLIENT_ERROR");
    }
    if (strings.startsWith($line, "SERVER_ERROR")) {
        replyError($line, "SERVER_ERROR");
    }
}

# storeHeader builds a storage command's first line (`verb key flags exptime
# bytes`); flags are unused (0) and `bytes` is the value's UTF-8 byte length.
func storeHeader(verb as string, key as string, value as string, exptime as int) {
    def n as int init len(encoding.encode("utf-8", $value));
    def sent as int init exptimeNow($exptime);
    return "{$verb} {$key} 0 {$sent} {$n}";
}

# store runs a storage command and returns its reply line.
func store(session as Session, verb as string, key as string, value as string, exptime as int) {
    checkKey($key);
    def by as transport.Deadline init writeCmd(
        $session,
        storeHeader($verb, $key, $value, $exptime) + "\r\n" + $value + "\r\n");
    def resp as Line init recvLine($session, emptyBytes(), $by);
    checkError($resp.text);
    return $resp.text;
}

# storeBytes runs a storage command whose value is raw `bytes`, so a binary value
# reaches the wire byte-for-byte. `extra` is "" for set / add or " <casId>" for
# cas (the trailing field on the storage line). Returns the reply line.
func storeBytes(
    session as Session,
    verb as string,
    key as string,
    value as bytes,
    exptime as int,
    extra as string) {
    checkKey($key);
    def n as int init len($value);
    def sent as int init exptimeNow($exptime);
    def header as string init "{$verb} {$key} 0 {$sent} {$n}{$extra}";
    def crlf as bytes init encoding.encode("utf-8", "\r\n");
    def by as transport.Deadline init writeAll(
        $session,
        binary.join([encoding.encode("utf-8", $header + "\r\n"), $value, $crlf]));
    def resp as Line init recvLine($session, emptyBytes(), $by);
    checkError($resp.text);
    return $resp.text;
}

# fetchValues runs a `get` / `gets` for one or more keys and returns the value
# blocks parsed byte-exact (each `RawItem` keeps its value as bytes and, for
# `gets`, its CAS token). The reply is zero or more `VALUE <key> <flags> <bytes>
# [<cas>]\r\n<data>\r\n` blocks terminated by an `END` line; a missing key simply
# has no block. The value is framed by its byte count, so a binary value round-
# trips exactly and a value containing CRLF is not mis-split.
func fetchValues(session as Session, verb as string, keys as list of string, withCas as bool) {
    def cmdParts as list of string init [$verb];
    for (def k in $keys) {
        checkKey($k);
        $cmdParts[] = $k;
    }
    def by as transport.Deadline init writeCmd($session, strings.join($cmdParts, " ") + "\r\n");
    def items as list of RawItem init [];
    def fields as int init 4;
    if ($withCas) {
        $fields = 5;
    }
    # memcached answers in request order, so each VALUE names a requested key
    # at or after the previous one.
    def next as int init 0;
    def line as Line init recvLine($session, emptyBytes(), $by);
    while ($line.text != "END") {
        checkError($line.text);
        def parts as list of string init strings.split($line.text, " ");
        if (len($parts) != $fields or $parts[0] != "VALUE") {
            outOfStep($session, "expected VALUE or END, got: " + $line.text);
        }
        def at as int init indexFrom($keys, $parts[1], $next);
        if ($at < 0) {
            outOfStep($session, "VALUE for a key not requested: " + $parts[1]);
        }
        $next = $at + 1;
        def nbytes as int init decimal($parts[3]);
        if (decimal($parts[2]) < 0 or $nbytes < 0) {
            outOfStep($session, "bad VALUE flags or length: " + $line.text);
        }
        if ($nbytes > MAX_VALUE_BYTES) {
            # the value is left unread on the wire: close before the throw
            net.close($session.conn);
        }
        checkValueLen($nbytes);
        def cas as int init 0;
        if ($withCas) {
            $cas = decimal($parts[4]);
            if ($cas < 0) {
                outOfStep($session, "bad VALUE CAS token: " + $line.text);
            }
        }
        # Read the value plus its trailing CRLF, framed by the byte count.
        def data as bytes init fillBytes($session, $line.rest, $nbytes + 2, $by);
        if ($data[$nbytes..$nbytes + 2] != CRLF) {
            outOfStep($session, "a value does not end in CRLF");
        }
        $items[] = RawItem{key: $parts[1], value: $data[..$nbytes], cas: $cas};
        # The next line (another VALUE or END) starts after the value + CRLF.
        $line = recvLine($session, $data[$nbytes + 2..], $by);
    }
    return $items;
}

# indexFrom is the first index at or after `from` where `keys` holds `key`, or
# -1.
func indexFrom(keys as list of string, key as string, from as int) as int {
    def i as int init $from;
    while ($i < len($keys)) {
        if ($keys[$i] == $key) {
            return $i;
        }
        $i = $i + 1;
    }
    return -1;
}

# textOf decodes a value read by the string verbs; one that is no UTF-8 is a
# MemcacheError (the reply was read whole, so the session stays in step).
func textOf(value as bytes) as string {
    try {
        return encoding.decode("utf-8", $value);
    } catch (e) {
        fail("the value is not UTF-8 text; read binary values with getBytes");
    }
    return "";
}

# --- commands (exported) -------------------------------------------

/**
 * Open a session to the memcached server.
 * @param opts {Options} the connection settings
 * @return {Session} the open session
 * @throws {MemcacheError} kind "memcache" on a `port` outside 1-65535 or a negative `deadlineMs`
 *   (before connecting)
 */
export func connect(opts as Options) as Session {
    if ($opts.port < 1 or $opts.port > 65535) {
        fail("memcache: port must be 1-65535, got {$opts.port}");
    }
    checkDeadline("Options", $opts.deadlineMs);
    def by as transport.Deadline init transport.deadlineIn($opts.deadlineMs);
    def dialMs as int init transport.timeLeft($by, DEFAULT_TIMEOUT_MS, "memcache");
    def addr as string init "{$opts.host}:{$opts.port}";
    return Session{
        conn: net.connect($addr, net.ConnectOptions{timeoutMs: $dialMs}),
        timeoutMs: DEFAULT_TIMEOUT_MS,
        deadlineMs: $opts.deadlineMs
    };
}

/**
 * Store `value` at `key` with an `ttlSec`-second TTL, replacing any existing
 * value.
 * @param session {Session} the open session
 * @param key {string} the key to write
 * @param value {string} the value to store
 * @param ttlSec {int} the TTL in seconds (0 = never expire, until evicted; negative throws)
 * @throws {MemcacheError} kind "memcache" on a non-STORED reply
 */
export func set(session as Session, key as string, value as string, ttlSec as int) as null {
    def r as string init store($session, "set", $key, $value, $ttlSec);
    if (not ($r == "STORED")) {
        fail($r);
    }
}

/**
 * Store a raw `bytes` value at `key`, byte-for-byte (the binary counterpart to
 * `set`). A serialized blob, a compressed payload, or an image round-trips
 * exactly; read it back with `getBytes`, not `get` (the string reader throws on a
 * non-UTF-8 value).
 * @param session {Session} the open session
 * @param key {string} the key to write
 * @param value {bytes} the raw value to store
 * @param ttlSec {int} the TTL in seconds (0 = never expire, until evicted; negative throws)
 * @throws {MemcacheError} kind "memcache" on a non-STORED reply
 */
export func setBytes(session as Session, key as string, value as bytes, ttlSec as int) as null {
    def r as string init storeBytes($session, "set", $key, $value, $ttlSec, "");
    if (not ($r == "STORED")) {
        fail($r);
    }
}

/**
 * Store `value` at `key` only if the key is absent. The atomic build block for
 * locks and "create if new".
 * @param session {Session} the open session
 * @param key {string} the key to write
 * @param value {string} the value to store
 * @param ttlSec {int} the TTL in seconds (0 = never expire, until evicted; negative throws)
 * @return {bool} whether it was stored (false when the key already exists)
 * @throws {MemcacheError} kind "memcache" on an unexpected reply
 */
export func add(session as Session, key as string, value as string, ttlSec as int) as bool {
    def r as string init store($session, "add", $key, $value, $ttlSec);
    match ($r) {
        when "STORED" { return true; }
        when "NOT_STORED" { return false; }
        else { fail($r); }
    }
}

/**
 * Return the string value of `key`, or "" when the key is absent / expired.
 * @param session {Session} the open session
 * @param key {string} the key to read
 * @return {string} the value, or "" when absent / expired
 */
export func get(session as Session, key as string) as string {
    def items as list of RawItem init fetchValues($session, "get", [$key], false);
    if (len($items) == 0) {
        return "";
    }
    return textOf($items[0].value);
}

/**
 * Return the raw `bytes` value of `key`, or empty `bytes` when absent / expired
 * (the binary counterpart to `get`). It never UTF-8-decodes, so a value stored
 * with `setBytes` round-trips exactly.
 * @param session {Session} the open session
 * @param key {string} the key to read
 * @return {bytes} the value, or empty bytes when absent / expired
 */
export func getBytes(session as Session, key as string) as bytes {
    def items as list of RawItem init fetchValues($session, "get", [$key], false);
    if (len($items) == 0) {
        return emptyBytes();
    }
    return $items[0].value;
}

/**
 * Fetch several keys in one round-trip (multi-key `get`) as a `map of string to
 * string`; a missing / expired key is simply absent from the map, so `maps.has`
 * distinguishes it. Cheaper than N separate `get`s. No keys is an empty map,
 * without a request.
 * @param session {Session} the open session
 * @param keys {list of string} the keys to read
 * @return {map of string to string} the found key -> value pairs
 */
export func getMulti(session as Session, keys as list of string) as map of string to string {
    def out as map of string to string init {};
    if (len($keys) == 0) {
        return $out;
    }
    for (def item in fetchValues($session, "get", $keys, false)) {
        $out[$item.key] = textOf($item.value);
    }
    return $out;
}

/**
 * Read `key` with its CAS token (`gets`), for a check-and-set update. The
 * returned `Item` carries the `value`, the `cas` token, and whether the key was
 * `found`; pass its `cas` to `cas` so the store only succeeds if no one else
 * changed the value meanwhile.
 * @param session {Session} the open session
 * @param key {string} the key to read
 * @return {Item} the value, CAS token, and found flag
 */
export func gets(session as Session, key as string) as Item {
    def items as list of RawItem init fetchValues($session, "gets", [$key], true);
    if (len($items) == 0) {
        return Item{value: "", cas: 0, found: false};
    }
    return Item{value: textOf($items[0].value), cas: $items[0].cas, found: true};
}

/**
 * Check-and-set: store `value` at `key` only if its CAS token still matches
 * `casId` (from a prior `gets`) - i.e. only if no one else changed it meanwhile.
 * The optimistic-concurrency primitive: `gets`, compute a new value, `cas`, and
 * retry on `"exists"`. Returns `"stored"` (success), `"exists"` (someone else
 * changed it - retry), or `"not_found"` (the key is gone / expired).
 * @param session {Session} the open session
 * @param key {string} the key to write
 * @param value {string} the new value
 * @param ttlSec {int} the TTL in seconds (0 = never expire, until evicted; negative throws)
 * @param casId {int} the CAS token from a prior `gets`
 * @return {string} "stored", "exists", or "not_found"
 * @throws {MemcacheError} kind "memcache" on an unexpected reply
 */
export func cas(
    session as Session,
    key as string,
    value as string,
    ttlSec as int,
    casId as int) as string {
    def r as string init storeBytes(
        $session,
        "cas",
        $key,
        encoding.encode("utf-8", $value),
        $ttlSec,
        " {$casId}");
    match ($r) {
        when "STORED" { return "stored"; }
        when "EXISTS" { return "exists"; }
        when "NOT_FOUND" { return "not_found"; }
        else { fail($r); }
    }
}

/**
 * Remove `key`.
 * @param session {Session} the open session
 * @param key {string} the key to remove
 * @return {bool} whether the key existed
 * @throws {MemcacheError} kind "memcache" on an unexpected reply
 */
export func delete(session as Session, key as string) as bool {
    checkKey($key);
    def by as transport.Deadline init writeCmd($session, "delete " + $key + "\r\n");
    def r as Line init recvLine($session, emptyBytes(), $by);
    checkError($r.text);
    match ($r.text) {
        when "DELETED" { return true; }
        when "NOT_FOUND" { return false; }
        else { fail($r.text); }
    }
}

/**
 * Re-arm `key`'s expiry to `ttlSec` seconds.
 * @param session {Session} the open session
 * @param key {string} the key to re-arm
 * @param ttlSec {int} the new TTL in seconds (0 = never expire, until evicted; negative throws)
 * @return {bool} whether the key existed
 * @throws {MemcacheError} kind "memcache" on an unexpected reply
 */
export func touch(session as Session, key as string, ttlSec as int) as bool {
    checkKey($key);
    def sent as int init exptimeNow($ttlSec);
    def by as transport.Deadline init writeCmd($session, "touch {$key} {$sent}\r\n");
    def r as Line init recvLine($session, emptyBytes(), $by);
    checkError($r.text);
    match ($r.text) {
        when "TOUCHED" { return true; }
        when "NOT_FOUND" { return false; }
        else { fail($r.text); }
    }
}

# isCounter reports whether a reply is a memcached counter: an unsigned 64-bit
# decimal, so 1 to 20 digits.
func isCounter(text as string) as bool {
    return len($text) <= 20 and regex.matches('^[0-9]+$', $text);
}

# counter runs incr / decr and returns the new value, or -1 when the key is
# absent (memcached will not create it). A value over 2^63 - 1 does not fit an
# int; the reply was read whole, so the session stays usable.
func counter(session as Session, verb as string, key as string, delta as int) {
    checkKey($key);
    def by as transport.Deadline init writeCmd($session, "{$verb} {$key} {$delta}\r\n");
    def r as Line init recvLine($session, emptyBytes(), $by);
    checkError($r.text);
    if ($r.text == "NOT_FOUND") {
        return -1;
    }
    def n as int init decimal($r.text);
    if ($n < 0 and isCounter($r.text)) {
        fail("memcache: the counter is now " + $r.text + ", over the int range (2^63 - 1)");
    }
    if ($n < 0) {
        outOfStep($session, "expected a counter value, got: " + $r.text);
    }
    return $n;
}

/**
 * Atomically add `delta` to the counter at `key`.
 * @param session {Session} the open session
 * @param key {string} the counter key
 * @param delta {int} the amount to add
 * @return {int} the new value, or -1 when the key is absent
 * @throws {MemcacheError} kind "memcache" on an error reply, or a new value over 2^63 - 1
 */
export func incr(session as Session, key as string, delta as int) as int {
    return counter($session, "incr", $key, $delta);
}

/**
 * Atomically subtract `delta` from the counter at `key` (not below 0).
 * @param session {Session} the open session
 * @param key {string} the counter key
 * @param delta {int} the amount to subtract
 * @return {int} the new value, or -1 when the key is absent
 * @throws {MemcacheError} kind "memcache" on an error reply, or a new value over 2^63 - 1
 */
export func decr(session as Session, key as string, delta as int) as int {
    return counter($session, "decr", $key, $delta);
}

/**
 * End the session and close the connection. On a session already closed (by an
 * earlier `quit`, or by a failure) it does nothing.
 * @param session {Session} the open session
 */
export func quit(session as Session) as null {
    if (isClosed($session.conn)) {
        return;
    }
    # The socket is shut even when the quit write throws (a dead server must
    # not leak the fd).
    defer net.close($session.conn);
    writeCmd($session, "quit\r\n");
}

# isClosed reports whether this side has closed the connection.
func isClosed(conn as net.Conn) as bool {
    try {
        net.setReadDeadline($conn, 0);
        return false;
    } catch (e) {
        return $e.kind == "closed";
    }
}

# --- kvstore backend ----------------------------------------------------------

/**
 * A `kvstore.Store` over this session (a distributed backend for `kvstore`,
 * `session` and `ratelimit`): `kvstore.set` / `get` / `delete` / `touch` /
 * `incrWindow` then run on the server.
 * @param session {Session} the open session
 * @return {kvstore.Store} a memcache-backed store
 */
export func kvStore(session as Session) as kvstore.Store {
    return kvstore.remoteStore(kvstore.Backend{
        name: "memcache",
        conn: $session.conn,
        timeoutMs: $session.timeoutMs,
        deadlineMs: $session.deadlineMs,
        set: kvSet,
        get: kvGet,
        delete: kvDelete,
        touch: kvTouch,
        incrWindow: kvIncrWindow
    });
}

# kvSession is the session a kvstore.Backend was built from.
func kvSession(b as kvstore.Backend) {
    return Session{conn: $b.conn, timeoutMs: $b.timeoutMs, deadlineMs: $b.deadlineMs};
}

func kvSet(b as kvstore.Backend, key as string, value as string, ttlSec as int) {
    set(kvSession($b), $key, $value, $ttlSec);
    return null;
}

func kvGet(b as kvstore.Backend, key as string) {
    return get(kvSession($b), $key);
}

func kvDelete(b as kvstore.Backend, key as string) {
    return delete(kvSession($b), $key);
}

func kvTouch(b as kvstore.Backend, key as string, ttlSec as int) {
    return touch(kvSession($b), $key, $ttlSec);
}

# kvIncrWindow: incr does not create a key, so incr-else-add arms the window
# TTL; a lost add race means another client created it, so incr again. That
# counter can be gone by then (expired, evicted): start over, a few times.
func kvIncrWindow(b as kvstore.Backend, key as string, ttlSec as int) {
    def session as Session init kvSession($b);
    for (def attempt in 0..INCR_ATTEMPTS) {
        def n as int init incr($session, $key, 1);
        if ($n >= 0) {
            return $n;
        }
        if (add($session, $key, "1", $ttlSec)) {
            return 1;
        }
    }
    fail("memcache: the counter " + $key + " kept disappearing between incr and add");
    return 0;
}
