# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * A Redis client speaking RESP2 (the REdis Serialization Protocol) over the
 * `net` system library. Commands go out as RESP arrays of bulk strings; replies
 * (`+OK`, `-ERR`, `:int`, `$bulk`, `*array`) parse back into a `Reply`. Typed
 * per-command helpers (`get` / `set` / `incr` / `keys` / ...) keep the common
 * path fully typed; `command` is the generic escape hatch for anything else. A
 * `-ERR` reply throws a catchable `redis.RedisError` (kind "redis") whose `code`
 * is the reply's first word (`ERR`, `WRONGTYPE`, `NOAUTH`, `MOVED`, ...). The reply parser
 * frames over bytes and counts bulk-string lengths in bytes, so a value whose
 * byte length differs from its rune length (any non-ASCII UTF-8 text) is read
 * byte-exact. `kvStore` wraps a session as a `kvstore.Store`, the backend
 * `session` and `ratelimit` take. Needs the default `jennifer` binary (uses
 * `net`).
 * @module redis
 * @note `subscribe` returns once confirmed; messages meanwhile stay queued.
 * @example
 * import "transport.j" as transport;
 * def db as redis.Session init redis.connect(redis.Options{
 *     host: "127.0.0.1", port: 6379, security: transport.Security.None,
 *     user: "", password: "", db: 0});
 * redis.set($db, "greeting", "hello");
 * io.printf("%s\n", redis.get($db, "greeting"));
 * redis.quit($db);
 */
use encoding;
use net;
use binary;
use channel;
use crypto;
use maps;
use strings;
use convert;
use math;
import "./transport.j" as transport;
import "./kvstore.j" as kvstore;

/**
 * Connection settings.
 * @field host {string} the server host
 * @field port {int} the server port, 1-65535 (6379 by convention); no default
 * @field security {transport.Security} `transport.Security.None` (plaintext) or `.Tls` (rediss);
 *   `.Starttls` is rejected (Redis has no in-band upgrade)
 * @field user {string} the AUTH username ("" for password-only or no auth)
 * @field password {string} the AUTH password; "" skips AUTH
 * @field db {int} the database to SELECT (0, the server's default database, skips SELECT;
 *   negative throws "redis")
 * @field allowInsecureAuth {bool} send AUTH over `transport.Security.None` to a host that is not
 *   loopback anyway (default false: a `password` over plaintext is refused)
 * @field maxPending {int} the most messages queued while a (un)subscribe waits for its
 *   confirmation: 0 is the default `MAX_PENDING` (65,536), `math.MAX_INT` lifts it (the queue then
 *   stops at 262,144 messages, the channel ceiling); negative throws kind "redis"
 * @field maxPendingBytes {int} the most payload bytes queued then: 0 is the default
 *   `MAX_PENDING_BYTES` (64 MiB), `math.MAX_INT` is unlimited; negative throws kind "redis"
 * @field deadlineMs {int} the most one call may take as a whole, in milliseconds
 *   (`Session.deadlineMs`): 0 (the default) and `math.MAX_INT` are no such limit, negative throws
 *   "redis"
 */
export def struct Options {
    host as string,
    port as int,
    security as transport.Security,
    user as string,
    password as string,
    db as int,
    allowInsecureAuth as bool init false,
    maxPending as int init 0,
    maxPendingBytes as int init 0,
    deadlineMs as int init 0
};

/**
 * The default number of messages queued on a session while a `subscribe` /
 * `unsubscribe` waits for its confirmation. `Options.maxPending` changes it.
 */
export def const MAX_PENDING as int init 65536;
/**
 * The default number of payload bytes queued then. `Options.maxPendingBytes`
 * changes it.
 */
export def const MAX_PENDING_BYTES as int init 67108864;

# PENDING_CHANNEL_MAX is the most messages the queue's channel can buffer (the
# smaller of the two builds' channel.make ceilings).
def const PENDING_CHANNEL_MAX as int init 262144;

# The default idle timeout (ms) of each read and each WRITE_CHUNK written, so a
# hung server fails instead of blocking forever. `Session.timeoutMs` 0 means it;
# `math.MAX_INT` is no deadline.
def const DEFAULT_TIMEOUT_MS as int init 30000;

# MAX_REPLY_BYTES caps a single accumulated reply. A malicious / compromised
# server can declare an enormous bulk-string length (or simply never terminate a
# reply), which would grow the read buffer without bound; this fails the read
# with a catchable error instead.
def const MAX_REPLY_BYTES as int init 67108864;

# MAX_REPLY_VALUES caps the values of one reply, nested arrays included: an
# element takes 4 bytes on the wire and a few hundred in memory, so the byte cap
# alone does not bound a reply.
def const MAX_REPLY_VALUES as int init 1048576;

# MAX_REPLY_DEPTH caps how deep a reply's arrays nest (RESP2 replies nest a few
# levels): a completed array is copied into its parent, once per level.
def const MAX_REPLY_DEPTH as int init 32;

# MAX_LINE_BYTES caps a line of a reply: a type byte with a length, a number, a
# status or an error text, up to its CRLF.
def const MAX_LINE_BYTES as int init 65536;

# WRITE_CHUNK is the most bytes one write sends under one deadline.
def const WRITE_CHUNK as int init 65536;

/**
 * A failed Redis command. Every error of kind `"redis"` is one, so its fields
 * are safe to read once the kind matches.
 * @field kind {string} always `"redis"`
 * @field message {string} the server's error reply (`WRONGTYPE Operation against a key ...`), or
 *   what went wrong
 * @field code {string} the error reply's first word, its error code (`ERR`, `WRONGTYPE`, `NOAUTH`,
 *   `WRONGPASS`, `MOVED`, `LOADING`, `READONLY`, ...); "" for a failure that is no server error
 *   reply
 * @example
 * try {
 *     redis.command($s, ["INCR", "page:views"]);
 * } catch (e) {
 *     if ($e.kind == "redis" and $e.code == "WRONGTYPE") {
 *         io.printf("page:views is not a counter\n");
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct RedisError {
    kind as string,
    message as string,
    code as string
};

# redisError is the RedisError of a failure that is no server error reply.
func redisError(message as string) {
    return RedisError{kind: "redis", message: $message, code: ""};
}

# replyError is the RedisError of a server error reply: its first word, when it
# is an upper-case code, is the code.
func replyError(text as string) {
    def word as string init strings.split(strings.trim($text), " ")[0];
    def code as string init "";
    if ($word != "" and strings.upper($word) == $word and strings.lower($word) != $word) {
        $code = $word;
    }
    return RedisError{kind: "redis", message: $text, code: $code};
}

/**
 * The `RedisError` of an error reply (`kind` "error"), such as one `pipeline`
 * returned: its message is the reply text, its `code` the reply's first word.
 * Throw it to fail as `command` does.
 * @param reply {Reply} an error reply
 * @return {RedisError} the error, kind "redis"
 */
export func errorOf(reply as Reply) as RedisError {
    if ($reply.kind != "error") {
        throw redisError("redis.errorOf: the reply is no error reply (kind " + $reply.kind + ")");
    }
    return replyError($reply.str);
}

# capReply throws when a reply of `n` bytes is past the cap.
func capReply(n as int) {
    if ($n > MAX_REPLY_BYTES) {
        throw Error{
            kind: "limit",
            message: "redis: reply exceeds the {MAX_REPLY_BYTES}-byte limit"
        };
    }
    return;
}

/**
 * A pushed pub/sub message (from `receiveMessage`).
 * @field kind {string} "message" (a plain channel push) or "pmessage" (a
 *   pattern push)
 * @field channel {string} the channel the message was published to
 * @field pattern {string} the subscribed glob pattern ("" for a plain message)
 * @field payload {string} the message body
 */
export def struct Message {
    kind as string,
    channel as string,
    pattern as string,
    payload as string
};

# PubSub is a subscribed connection's read state, held in a one-slot channel so
# every copy of the Session (one in a spawned receive loop, one that subscribes)
# shares it, and so whoever holds it is the one reader of the socket: the bytes
# read past the last reply and the pushed messages read while waiting for a
# (un)subscribe to be confirmed (in arrival order, for `receiveMessage`). The
# queue is a channel, so handing the state on does not copy it; it starts with
# one slot and gets its `maxPending` slots with the second message it has to
# hold. `queuedBytes` counts the payloads on it. `confirmed` is false on the
# state; a value with it true tells a waiting (un)subscribe that another reader
# took its confirmation off the socket. A task that holds the state runs no loop
# outside a `try` that hands it back: a cancelled task would lose it there.
def struct PubSub {
    buf as bytes,
    queue as channel of Message,
    queuedBytes as int,
    maxPending as int,
    maxPendingBytes as int,
    confirmed as bool init false
};

/**
 * An open Redis connection. Build it with `connect`.
 * @field conn {net.Conn} the underlying socket
 * @field timeoutMs {int} idle timeout of each read and each 64 KiB written, in milliseconds
 *   (0 = the 30000 default; `math.MAX_INT` = no deadline; negative throws "redis")
 * @field pubsub {channel of PubSub} the shared pub/sub read state (internal)
 * @field deadlineMs {int} the most one call may take from its start to the end of its reply, in
 *   milliseconds; past it kind "timeout", which closes the connection. 0 and `math.MAX_INT` are no
 *   such limit (`timeoutMs` alone only bounds a stall), negative throws "redis". A command that
 *   waits on the server (`BLPOP`) needs a longer one; `receiveMessage` counts from the first byte
 *   of a message, not the wait for it
 * @field waiting {channel of map of string to channel of PubSub} the (un)subscribe calls that wait
 *   for their confirmation, by barrier token (internal)
 */
export def struct Session {
    conn as net.Conn,
    timeoutMs as int,
    pubsub as channel of PubSub,
    deadlineMs as int init 0,
    waiting as channel of map of string to channel of PubSub
};

/**
 * A parsed RESP reply.
 * @field kind {string} "string" (simple or bulk), "error", "int", "nil", or "array"
 * @field str {string} the string / error text
 * @field num {int} the integer value
 * @field items {list of Reply} an array reply's elements
 */
export def struct Reply {
    kind as string,
    str as string,
    num as int,
    items as list of Reply
};

/**
 * One step of a `scan` cursor walk.
 * @field cursor {int} the cursor to pass to the next `scan` (0 ends the walk)
 * @field keys {list of string} the keys returned by this step
 */
export def struct ScanResult {
    cursor as int,
    keys as list of string
};

# ReadValue carries one decoded reply plus any bytes the socket read past it
# (overshoot from the last chunk), so a pipelined batch keeps the leftover for the
# next reply instead of dropping it. `bad` is "" or why a bulk string in the
# reply is no UTF-8 text: the reply is read whole regardless, so the connection
# stays in step, and the caller throws once it has kept `rest`.
def struct ReadValue {
    reply as Reply,
    rest as bytes,
    bad as string
};

# --- reply constructors (private) ----------------------------------

func replyStr(kind as string, s as string) {
    return Reply{kind: $kind, str: $s, num: 0, items: []};
}

func replyInt(n as int) {
    return Reply{kind: "int", str: "", num: $n, items: []};
}

func replyNil() {
    return Reply{kind: "nil", str: "", num: 0, items: []};
}

func replyArray(items as list of Reply) {
    return Reply{kind: "array", str: "", num: 0, items: $items};
}

# CRLF terminates every RESP header line.
def const CRLF as bytes init encoding.encode("utf-8", "\r\n");

# LineScan looks for the CRLF of a reply line in the chunks read for it: `size`
# counts the line's bytes so far, `endsInCR` whether the last one is a CR.
def struct LineScan {
    size as int,
    endsInCR as bool,
    found as bool
};

# scanLine advances a LineScan over the next chunk. Only a chunk that completes a
# CRLF is `found`, so the chunks are joined once however many LFs without a CR a
# server sends. A line over MAX_LINE_BYTES is kind "limit".
func scanLine(at as LineScan, chunk as bytes) as LineScan {
    def end as int init binary.indexOf($chunk, CRLF);
    def found as bool init $end >= 0;
    if ($at.endsInCR and $chunk[0] == 10) {
        $found = true;
        $end = 0;
    }
    def size as int init $at.size + len($chunk);
    if ($found) {
        $size = $at.size + $end;
    }
    if ($size > MAX_LINE_BYTES) {
        throw replyLimit("line is over {MAX_LINE_BYTES} bytes");
    }
    return LineScan{size: $size, endsInCR: $chunk[len($chunk) - 1] == 13, found: $found};
}

# malformed is the RedisError of a reply that breaks RESP2 framing.
func malformed(what as string) {
    return redisError("redis: malformed reply: " + $what);
}

# decodeLine decodes a RESP header line or error text; a line that is no UTF-8
# is a malformed reply.
func decodeLine(raw as bytes) as string {
    try {
        return encoding.decode("utf-8", $raw);
    } catch (e) {
        throw malformed("a header line is not UTF-8");
    }
}

# respInt parses a RESP integer (an `:` reply, a length or count header):
# an optional `-` and 1 to 19 ASCII digits, nothing else.
func respInt(text as string) as int {
    def raw as bytes init encoding.encode("utf-8", $text);
    def i as int init 0;
    if (len($raw) > 0 and $raw[0] == 45) {
        $i = 1;
    }
    if ($i == len($raw) or len($raw) - $i > 19) {
        throw malformed("bad integer \"{$text}\"");
    }
    while ($i < len($raw)) {
        if ($raw[$i] < 48 or $raw[$i] > 57) {
            throw malformed("bad integer \"{$text}\"");
        }
        $i = $i + 1;
    }
    try {
        return convert.toInt($text);
    } catch (e) {
        throw malformed("bad integer \"{$text}\"");
    }
}

# respLength parses a bulk length or array count: -1 is nil (returned as -1),
# any other negative is malformed.
func respLength(text as string) as int {
    def n as int init respInt($text);
    if ($n < -1) {
        throw malformed("negative length {$n}");
    }
    return $n;
}

# bulkLength is the respLength of a bulk string, capped before anything is
# added to it.
func bulkLength(text as string) as int {
    def n as int init respLength($text);
    capReply($n);
    return $n;
}

# unsupportedType is the RedisError of a reply type byte RESP2 does not have
# (a RESP3 `_`, `%`, `~`, `>`, ... or garbage).
func unsupportedType(typ as int) {
    return malformed("unsupported type byte {$typ}");
}

# --- RESP encode / decode (private, unit-tested) -------------------

# encodeCommand renders a command's arguments as a RESP array of bulk strings.
# Bulk lengths are byte counts. Each argument's piece is appended to a list and
# joined once, so a command with many arguments (a wide MSET / RPUSH / SADD)
# stays linear instead of re-copying the growing accumulator per argument.
func encodeCommand(args as list of string) {
    def parts as list of string init [];
    $parts[] = "*" + convert.toString(len($args)) + "\r\n";
    for (def arg in $args) {
        def blen as int init len(encoding.encode("utf-8", $arg));
        $parts[] = "${$blen}\r\n" + $arg + "\r\n";
    }
    return strings.join($parts, "");
}

# subscribeArgs builds the argument list for a (P)SUBSCRIBE / (P)UNSUBSCRIBE
# command: the verb followed by each channel / pattern. Pure, so the overlay can
# check the encoded wire form without a server.
func subscribeArgs(verb as string, names as list of string) {
    def args as list of string init [$verb];
    for (def name in $names) {
        $args[] = $name;
    }
    return $args;
}

# publishArgs builds the argument list for a PUBLISH command.
func publishArgs(channel as string, message as string) {
    return ["PUBLISH", $channel, $message];
}

# encodePipeline renders several commands into one back-to-back RESP payload, so
# a pipeline is a single write followed by N reads (one network round trip).
# Command payloads are appended in place and joined once, so a long pipeline
# stays linear instead of re-copying the accumulated payload per command.
func encodePipeline(commands as list of list of string) {
    def parts as list of string init [];
    for (def cmd in $commands) {
        $parts[] = encodeCommand($cmd);
    }
    return strings.join($parts, "");
}

# emptyBytes returns a fresh zero-length bytes value.
func emptyBytes() {
    def e as bytes;
    return $e;
}

# encodeCommandBytes renders a command whose arguments are raw `bytes` as a RESP
# array of bulk strings, so a binary value (a serialized blob, a compressed
# payload) reaches the wire byte-for-byte instead of through a UTF-8 string. The
# control framing (`*`, `$`, length headers, CRLF) is ASCII; only the argument
# payloads carry arbitrary bytes.
func encodeCommandBytes(args as list of bytes) {
    def parts as list of bytes init [];
    $parts[] = encoding.encode("utf-8", "*" + convert.toString(len($args)) + "\r\n");
    for (def arg in $args) {
        def hdr as string init "$" + convert.toString(len($arg)) + "\r\n";
        $parts[] = encoding.encode("utf-8", $hdr);
        $parts[] = $arg;
        $parts[] = CRLF;
    }
    return binary.join($parts);
}

# readBulkReply reads one RESP reply expecting a bulk string (a GET-style reply)
# and returns its payload as raw `bytes` - the byte-exact counterpart to the
# string reader, which decodes as UTF-8 and would throw on a binary value. A nil
# (`$-1`) reply yields empty bytes; an error (`-`) reply throws; the bulk length
# is a byte count, so the payload (which may itself contain CRLF) is framed by
# count, not by scanning. Any other failure (a timeout, a malformed reply, the
# cap) leaves the reply partly unread, so it closes the connection: a later call
# throws kind "closed" instead of reading this reply as its own.
func readBulkReply(conn as net.Conn, timeoutMs as int, by? as transport.Deadline) as bytes {
    def r as BulkRead;
    try {
        $r = readBulkReplyRaw($conn, $timeoutMs, $by);
    } catch (e) {
        net.close($conn);
        throw $e;
    }
    if ($r.isError) {
        throw replyError($r.text);
    }
    return $r.data;
}

# BulkRead is a bulk read's outcome: the payload, or a server error reply's text.
def struct BulkRead {
    data as bytes,
    isError as bool,
    text as string
};

func readBulkReplyRaw(conn as net.Conn, timeoutMs as int, by as transport.Deadline) as BulkRead {
    # Read until the reply's header line (the first CRLF) is in hand. The header
    # is short, so this settles in the first read; any payload bytes read
    # alongside it are the "overshoot" carried into the framed read below.
    # Chunks collect in a list and join only once the CRLF is in (scanLine).
    def parts as list of bytes;
    def scan as LineScan;
    def head as bytes;
    def nl as int init -1;
    while ($nl < 0) {
        # 0 clears a deadline an earlier timed read left armed (else a blocking
        # read could hit it).
        net.setReadDeadline($conn, transport.timeLeft($by, $timeoutMs, "redis"));
        def chunk as bytes init net.readBytes($conn, 4096);
        if (len($chunk) == 0) {
            throw Error{
                kind: "closed",
                message: "redis: connection closed before a complete reply"
            };
        }
        $parts[] = $chunk;
        $scan = scanLine($scan, $chunk);
        if ($scan.found) {
            $head = binary.join($parts);
            $nl = binary.indexOf($head, CRLF);
        }
    }

    def typ as int init $head[0];
    def header as string init decodeLine($head[1..$nl]);
    if ($typ == 45) { # '-' error
        return BulkRead{data: emptyBytes(), isError: true, text: $header};
    }
    if ($typ == 43) { # '+' simple string: its payload bytes
        return BulkRead{data: $head[1..$nl], isError: false, text: ""};
    }
    if ($typ == 58) { # ':' integer: checked, returned as its digits
        respInt($header);
        return BulkRead{data: $head[1..$nl], isError: false, text: ""};
    }
    if ($typ != 36) {
        throw unsupportedType($typ);
    }

    # '$' bulk string: framed by a byte count, so the payload (which may itself
    # contain CRLF) is read by count, not by scanning.
    def n as int init bulkLength($header);
    if ($n == -1) {
        return BulkRead{data: emptyBytes(), isError: false, text: ""}; # nil
    }
    def start as int init $nl + 2;
    capReply($start + $n + 2);

    # Payload bytes already read alongside the header, then the exact remainder
    # in one framed read - so a large value is O(value), not the O(value^2) a
    # concat-per-chunk accumulation would cost.
    def have as bytes init $head[$start..];
    def need as int init $n + 2 - len($have);
    if ($need > 0) {
        $have = binary.concat($have, readExact($conn, $need, $timeoutMs, $by));
    }
    if ($have[$n..$n + 2] != CRLF) {
        throw malformed("a bulk string does not end in CRLF");
    }
    return BulkRead{data: $have[0..$n], isError: false, text: ""};
}

# writeAll sends `data` in WRITE_CHUNK pieces, each under a write deadline of
# `timeoutMs` (0 = none; less near the end of `by`), so a server that stops
# reading throws kind "timeout" instead of blocking without limit. A failed
# write may have sent part of a command, so it closes the connection.
func writeAll(conn as net.Conn, data as bytes, timeoutMs as int, by? as transport.Deadline) {
    def n as int init len($data);
    try {
        for (def i as int init 0; $i < $n; $i = $i + WRITE_CHUNK) {
            net.setWriteDeadline($conn, transport.timeLeft($by, $timeoutMs, "redis"));
            net.writeBytes($conn, $data[$i..math.min($i + WRITE_CHUNK, $n)]);
        }
        net.setWriteDeadline($conn, 0);
    } catch (e) {
        net.close($conn);
        throw $e;
    }
}

# readExact reads exactly `n` bytes in one native call; `timeoutMs` is the idle
# timeout, re-armed per underlying read, so it bounds a stall rather than the
# whole value (0 waits without limit), which `by` does.
func readExact(conn as net.Conn, n as int, timeoutMs as int, by as transport.Deadline) {
    net.setReadDeadline($conn, transport.timeLeft($by, 0, "redis"));
    net.setIdleTimeout($conn, $timeoutMs);
    defer net.setIdleTimeout($conn, 0);
    return net.readN($conn, $n);
}

# messageFromReply classifies a pushed pub/sub array into a Message. A `message`
# push is `[ "message", channel, payload ]`; a `pmessage` push is
# `[ "pmessage", pattern, channel, payload ]`; a (un)subscribe confirmation is
# `[ verb, channel, count ]` and keeps its verb as `kind` with an empty payload.
# A non-array or short reply yields an empty-kind Message. Pure and total, so the
# overlay exercises the framing without a socket.
func messageFromReply(reply as Reply) {
    if ($reply.kind != "array" or len($reply.items) < 3) {
        return Message{kind: "", channel: "", pattern: "", payload: ""};
    }
    def tag as string init $reply.items[0].str;
    if ($tag == "message") {
        return Message{
            kind: "message",
            channel: $reply.items[1].str,
            pattern: "",
            payload: $reply.items[2].str
        };
    }
    if ($tag == "pmessage" and len($reply.items) >= 4) {
        return Message{
            kind: "pmessage",
            channel: $reply.items[2].str,
            pattern: $reply.items[1].str,
            payload: $reply.items[3].str
        };
    }
    return Message{kind: $tag, channel: $reply.items[1].str, pattern: "", payload: ""};
}

# scanResultFromReply reads a SCAN reply - a two-element array of the next
# cursor (a bulk string) and an array of keys - into a ScanResult. Pure.
func scanResultFromReply(reply as Reply) {
    def keys as list of string init [];
    if ($reply.kind == "array" and len($reply.items) >= 2) {
        for (def item in $reply.items[1].items) {
            $keys[] = $item.str;
        }
        return ScanResult{cursor: respInt($reply.items[0].str), keys: $keys};
    }
    return ScanResult{cursor: 0, keys: $keys};
}

# --- net dialogue (private) ----------------------------------------

# readOneValue reads one complete RESP reply, decoding it incrementally as bytes
# arrive so the accumulated buffer is never re-parsed from the start (the old
# reader called parseComplete from offset 0 after every chunk, making an
# N-element reply O(N^2)). It parses with a flat value buffer plus an array stack:
# each scalar / bulk is produced once and pushed, and a `*` header opens a frame
# recording where its elements begin; when a frame's count is met, its elements
# are lifted out of the buffer in one window into a `replyArray` and that array is
# itself produced (cascading for nested arrays). `pos` only advances past a fully
# decoded value, so a short buffer re-reads just the current value's header, not
# the whole reply. Returns the reply plus any overshoot bytes read past it, so a
# pipelined caller keeps the leftover. `pending` seeds the buffer with a prior
# call's overshoot.
#
# The buffer only ever holds the value being decoded: a refill first drops the
# bytes before `pos` (already decoded into `output`), counting them in `used`
# for the reply cap, and a bulk string whose payload is not yet in hand is read
# with one framed `net.readN` of exactly the missing bytes. So no byte is copied
# more than a constant number of times and a large reply reads in O(size), not
# the O(size^2) of appending each socket chunk onto the whole reply.
#
# A failure part-way (a malformed reply, the cap, a peer close, or a timeout
# after some of the reply was read) closes the connection, so no later call can
# read the rest of this reply as its own: it throws kind "closed". A timeout
# before any byte of the reply arrived leaves the connection open (a subscribed
# connection's idle wait); a command-mode caller closes it anyway, since its
# reply is still on the way. A bulk string that is no UTF-8 is not a framing
# error: it is read past and reported in `bad`.
func readOneValue(
    conn as net.Conn,
    pending as bytes,
    timeoutMs as int,
    by? as transport.Deadline) as ReadValue {
    try {
        return readValue($conn, $pending, $timeoutMs, $by);
    } catch (e) {
        # A timeout is still "timeout" only when no byte of the reply was read
        # (the reads close the connection otherwise); anything else is out of
        # step.
        if ($e.kind != "timeout") {
            net.close($conn);
        }
        throw $e;
    }
}

# decodeBulk is the bulk string at `buf[after..after + n]`, its CRLF checked.
# A payload that is no UTF-8 comes back in hex with `num` 1, which `readValue`
# counts into its `bad` report and `bulkBytes` reads back; no other string Reply
# has a non-zero `num`.
func decodeBulk(buf as bytes, after as int, n as int) as Reply {
    if ($buf[$after + $n..$after + $n + 2] != CRLF) {
        throw malformed("a bulk string does not end in CRLF");
    }
    try {
        return replyStr("string", encoding.decode("utf-8", $buf[$after..$after + $n]));
    } catch (e) {
        def raw as bytes init $buf[$after..$after + $n];
        return Reply{kind: "string", str: encoding.toText("hex", $raw), num: 1, items: []};
    }
}

# readExactOrClose is `readExact` closing the connection when it fails: it may
# have read part of what it asked for.
func readExactOrClose(
    conn as net.Conn,
    n as int,
    timeoutMs as int,
    by as transport.Deadline) as bytes {
    try {
        return readExact($conn, $n, $timeoutMs, $by);
    } catch (e) {
        net.close($conn);
        throw $e;
    }
}

# readValue is `readOneValue`'s decoder.
func readValue(
    conn as net.Conn,
    pending as bytes,
    timeoutMs as int,
    by as transport.Deadline) as ReadValue {
    def buf as bytes init $pending;
    def pos as int init 0;
    def used as int init 0;
    def output as list of Reply init [];
    def outLen as int init 0;
    def arrBase as list of int init [];
    def arrRemain as list of int init [];
    def asp as int init 0;
    def values as int init 1;
    def result as Reply;
    def haveResult as bool init false;
    def wholeArray as bool init false;
    def badCount as int init 0;
    def fresh as bool init false;
    while (not $haveResult) {
        def nl as int init binary.indexOf($buf, CRLF, $pos);
        if ($nl < 0) {
            $used = $used + $pos;
            $buf = refillReply($conn, $buf[$pos..], $timeoutMs, $used, $fresh, $by);
            $fresh = true;
            $pos = 0;
            continue;
        }
        def typ as int init $buf[$pos];
        def payload as string init decodeLine($buf[$pos + 1..$nl]);
        def after as int init $nl + 2;
        def v as Reply;
        def haveV as bool init false;
        if ($typ == 42) { # '*' array header
            def count as int init respLength($payload);
            $pos = $after;
            if ($count == -1) {
                $v = replyNil();
                $haveV = true;
            } elseif ($count == 0) {
                $v = replyArray([]);
                $haveV = true;
            } else {
                if ($count > MAX_REPLY_VALUES - $values) {
                    throw replyLimit("has over {MAX_REPLY_VALUES} values");
                }
                if ($asp >= MAX_REPLY_DEPTH) {
                    throw replyLimit("nests over {MAX_REPLY_DEPTH} arrays deep");
                }
                $values = $values + $count;
                if ($asp < len($arrBase)) {
                    $arrBase[$asp] = $outLen;
                    $arrRemain[$asp] = $count;
                } else {
                    $arrBase[] = $outLen;
                    $arrRemain[] = $count;
                }
                $asp = $asp + 1;
            }
        } elseif ($typ == 36) { # '$' bulk string
            def n as int init bulkLength($payload);
            if ($n == -1) {
                $pos = $after;
                $v = replyNil();
                $haveV = true;
            } elseif (len($buf) - $after < $n + 2) {
                capReply($used + $after + $n + 2);
                def more as bytes init readExactOrClose(
                    $conn,
                    $n + 2 - (len($buf) - $after),
                    $timeoutMs,
                    $by);
                $used = $used + $pos;
                $buf = binary.concat($buf[$pos..], $more);
                $pos = 0;
                # retry this value now that its payload is in hand
            } else {
                $v = decodeBulk($buf, $after, $n);
                $badCount = $badCount + $v.num;
                $pos = $after + $n + 2;
                $haveV = true;
            }
        } elseif ($typ == 43) { # '+' simple string
            $v = replyStr("string", $payload);
            $pos = $after;
            $haveV = true;
        } elseif ($typ == 45) { # '-' error
            $v = replyStr("error", $payload);
            $pos = $after;
            $haveV = true;
        } elseif ($typ == 58) { # ':' integer
            $v = replyInt(respInt($payload));
            $pos = $after;
            $haveV = true;
        } else {
            throw unsupportedType($typ);
        }
        if ($haveV) {
            # Produce `v`, folding it into the open array (if any); a completed
            # array becomes a produced value in turn, cascading outward.
            def cur as Reply init $v;
            def settling as bool init true;
            while ($settling) {
                $settling = false;
                if ($asp == 0) {
                    $result = $cur;
                    $haveResult = true;
                } else {
                    if ($outLen < len($output)) {
                        $output[$outLen] = $cur;
                    } else {
                        $output[] = $cur;
                    }
                    $outLen = $outLen + 1;
                    $arrRemain[$asp - 1] = $arrRemain[$asp - 1] - 1;
                    if ($arrRemain[$asp - 1] == 0) {
                        if ($asp == 1) {
                            # the reply itself: `output` becomes its items below
                            $wholeArray = true;
                            $haveResult = true;
                            break;
                        }
                        def base as int init $arrBase[$asp - 1];
                        $cur = replyArray($output[$base..$outLen]);
                        $outLen = $base;
                        $asp = $asp - 1;
                        $settling = true;
                    }
                }
            }
        }
    }
    def bad as string init "";
    if ($badCount > 0) {
        $bad = "redis: a reply value is not UTF-8 text; read binary values with getBytes";
    }
    if ($wholeArray) {
        if ($outLen < len($output)) {
            $output = $output[..$outLen]; # drop what nested arrays left behind
        }
        # The last use of `output`: moved into the reply, not copied.
        return ReadValue{
            reply: Reply{kind: "array", str: "", num: 0, items: $output},
            rest: $buf[$pos..],
            bad: $bad
        };
    }
    return ReadValue{reply: $result, rest: $buf[$pos..], bad: $bad};
}

# replyLimit is the error of a reply past MAX_REPLY_VALUES or MAX_REPLY_DEPTH.
func replyLimit(what as string) as Error {
    return Error{kind: "limit", message: "redis: a reply " + $what};
}

# READ_CHUNK is the most one socket read takes while looking for a header line.
def const READ_CHUNK as int init 65536;

# refillReply returns `buf` (the undecoded tail of a reply) with socket reads
# appended until the header line being looked for has its CRLF (scanLine). The
# reads collect in a list and join once, so a long line is no quadratic re-copy
# either. `used` is the number of this reply's bytes already decoded and dropped,
# so the 64 MiB cap counts the whole reply. Throws kind "closed" on a closed
# connection; a failed read after part of the reply arrived closes the
# connection.
func refillReply(
    conn as net.Conn,
    buf as bytes,
    timeoutMs as int,
    used as int,
    fresh as bool,
    by as transport.Deadline) {
    def parts as list of bytes init [$buf];
    def total as int init $used + len($buf);
    def scan as LineScan init LineScan{
        size: len($buf),
        endsInCR: len($buf) > 0 and $buf[len($buf) - 1] == 13,
        found: false
    };
    while (not $scan.found) {
        def chunk as bytes;
        try {
            # 0 clears a deadline an earlier timed read left armed (else a
            # blocking read could hit it).
            net.setReadDeadline($conn, transport.timeLeft($by, $timeoutMs, "redis"));
            $chunk = net.readBytes($conn, READ_CHUNK);
        } catch (e) {
            # Part of the reply was read (`fresh`: by an earlier refill) and
            # would be lost with this failure: out of step.
            if ($fresh or len($parts) > 1) {
                net.close($conn);
            }
            throw $e;
        }
        if (len($chunk) == 0) {
            throw Error{
                kind: "closed",
                message: "redis: connection closed before a complete reply"
            };
        }
        $parts[] = $chunk;
        $total = $total + len($chunk);
        capReply($total);
        $scan = scanLine($scan, $chunk);
    }
    return binary.join($parts);
}

# readReply reads one complete RESP reply. Over-read past the reply is discarded
# (a single-command caller sends one command and reads one reply). A failed
# read closes the connection, a timeout included: the reply is still on its
# way, and the next command would read it as its own.
func readReply(conn as net.Conn, timeoutMs as int, by? as transport.Deadline) as Reply {
    def rv as ReadValue init readRawReply($conn, $timeoutMs, $by);
    if ($rv.bad != "") {
        throw redisError($rv.bad);
    }
    return $rv.reply;
}

# readRawReply is readReply before the check for values that are no UTF-8.
func readRawReply(conn as net.Conn, timeoutMs as int, by as transport.Deadline) as ReadValue {
    try {
        return readOneValue($conn, emptyBytes(), $timeoutMs, $by);
    } catch (e) {
        net.close($conn);
        throw $e;
    }
}

# readReplies reads exactly `count` complete replies, threading any bytes read
# past one reply into the next (a pipelined batch coalesced into one TCP segment),
# so the leftover is never dropped. A failed read closes the connection, as in
# `readReply`.
func readReplies(
    conn as net.Conn,
    timeoutMs as int,
    count as int,
    by as transport.Deadline) as list of Reply {
    def replies as list of Reply init [];
    def pending as bytes init emptyBytes();
    def bad as string init "";
    try {
        while (len($replies) < $count) {
            def rv as ReadValue init readOneValue($conn, $pending, $timeoutMs, $by);
            $replies[] = $rv.reply;
            $pending = $rv.rest;
            if ($bad == "") {
                $bad = $rv.bad;
            }
        }
    } catch (e) {
        net.close($conn);
        throw $e;
    }
    if ($bad != "") {
        throw redisError($bad);
    }
    return $replies;
}

# netTimeout turns a Session.timeoutMs into net's deadline (0 = none), which the
# readers below take as their `timeoutMs`: 0 is DEFAULT_TIMEOUT_MS, math.MAX_INT
# none, a negative value throws.
func netTimeout(ms as int) as int {
    if ($ms < 0) {
        throw redisError("redis: Session.timeoutMs must not be negative (0 = the default, " +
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

# callDeadline is the deadline of a call that starts now (Session.deadlineMs).
func callDeadline(session as Session) as transport.Deadline {
    if ($session.deadlineMs < 0) {
        throw redisError("redis: Session.deadlineMs must not be negative (0 = none), got " +
            "{$session.deadlineMs}");
    }
    return transport.deadlineIn($session.deadlineMs);
}

# connectOptions bounds the connect (and the TLS handshake) by DEFAULT_TIMEOUT_MS
# and the connect call's deadline.
func connectOptions(tls as bool, by as transport.Deadline) {
    return net.ConnectOptions{
        timeoutMs: transport.timeLeft($by, DEFAULT_TIMEOUT_MS, "redis"),
        tls: $tls
    };
}

func dial(opts as Options, by as transport.Deadline) {
    if ($opts.port < 1 or $opts.port > 65535) {
        throw redisError("redis: port must be 1-65535, got {$opts.port}");
    }
    def addr as string init $opts.host + ":{$opts.port}";
    match ($opts.security) {
        when Tls { return net.connect($addr, connectOptions(true, $by)); }
        when None { return net.connect($addr, connectOptions(false, $by)); }
        when Starttls {
            throw redisError("redis: STARTTLS is not supported; use transport.Security.Tls " +
                "(rediss) or .None");
        }
    }
}

# --- commands (exported) -------------------------------------------

/**
 * Send one command (its arguments) and return the reply.
 * @param session {Session} the open session
 * @param args {list of string} the command name and its arguments
 * @return {Reply} the parsed reply
 * @throws {RedisError} kind "redis" on a `-ERR` reply
 */
export func command(session as Session, args as list of string) as Reply {
    def timeoutMs as int init netTimeout($session.timeoutMs);
    def by as transport.Deadline init callDeadline($session);
    writeAll($session.conn, encoding.encode("utf-8", encodeCommand($args)), $timeoutMs, $by);
    def reply as Reply init readReply($session.conn, $timeoutMs, $by);
    if ($reply.kind == "error") {
        throw replyError($reply.str);
    }
    return $reply;
}

/**
 * Send one command and return its reply's bulk strings as raw `bytes`: the
 * counterpart of `command` for values that need not be UTF-8 text (`LPOP`,
 * `HGET`, `MGET`, `BLPOP`, ...). A string or integer reply is a list of one, an
 * array one entry per element (a nil element is empty bytes), a nil reply the
 * empty list.
 * @param session {Session} the open session
 * @param args {list of string} the command name and its arguments
 * @return {list of bytes} the reply's values
 * @throws {RedisError} kind "redis" on a `-ERR` reply, or an array inside an array
 */
export func commandBytes(session as Session, args as list of string) as list of bytes {
    def timeoutMs as int init netTimeout($session.timeoutMs);
    def by as transport.Deadline init callDeadline($session);
    writeAll($session.conn, encoding.encode("utf-8", encodeCommand($args)), $timeoutMs, $by);
    def reply as Reply init readRawReply($session.conn, $timeoutMs, $by).reply;
    def out as list of bytes init [];
    match ($reply.kind) {
        when "error" { throw replyError($reply.str); }
        when "nil" { return $out; }
        when "array" {
            for (def item in $reply.items) {
                $out[] = bulkBytes($item);
            }
        }
        else { $out[] = bulkBytes($reply); }
    }
    return $out;
}

# bulkBytes is the raw value of a reply that is no array.
func bulkBytes(r as Reply) as bytes {
    match ($r.kind) {
        when "error" { throw replyError($r.str); }
        when "array" { throw redisError("redis.commandBytes: the reply nests arrays"); }
        when "int" { return encoding.encode("utf-8", convert.toString($r.num)); }
        when "nil" { return emptyBytes(); }
        else {
            if ($r.num == 1) {
                return encoding.fromText("hex", $r.str); # see decodeBulk
            }
            return encoding.encode("utf-8", $r.str);
        }
    }
}

/**
 * Open a session, authenticating and selecting a database when set.
 * @param opts {Options} the connection settings
 * @return {Session} the open session
 * @throws {RedisError} kind "redis" on a `port` outside 1-65535, a negative `db`, `maxPending`,
 *   `maxPendingBytes` or `deadlineMs`, `.Starttls`, or a `password` over `.None` to a host that is
 *   not loopback without `allowInsecureAuth` (before connecting), or a refused AUTH / SELECT
 */
export func connect(opts as Options) as Session {
    if ($opts.db < 0) {
        throw redisError("redis: Options.db must not be negative (0 = no SELECT), got {$opts.db}");
    }
    if ($opts.maxPending < 0 or $opts.maxPendingBytes < 0) {
        throw redisError("redis: Options.maxPending and maxPendingBytes must not be negative " +
            "(0 = the default)");
    }
    if ($opts.deadlineMs < 0) {
        throw redisError("redis: Options.deadlineMs must not be negative (0 = none), got " +
            "{$opts.deadlineMs}");
    }
    if (len($opts.password) > 0 and not transport.encrypted($opts.security) and
        not transport.isLoopback($opts.host) and
        not $opts.allowInsecureAuth) {
        throw redisError("redis: refusing to send AUTH credentials over an unencrypted " +
            "connection (security None); use Tls, or set allowInsecureAuth to force");
    }
    def by as transport.Deadline init transport.deadlineIn($opts.deadlineMs);
    def session as Session init newSession(dial($opts, $by), DEFAULT_TIMEOUT_MS);
    # A refused AUTH / SELECT must not leak the socket; on success the caller
    # owns the open session.
    errdefer net.close($session.conn);
    setPendingCaps($session, $opts);
    if (len($opts.password) > 0) {
        def auth as list of string init ["AUTH"];
        if (len($opts.user) > 0) {
            $auth[] = $opts.user;
        }
        $auth[] = $opts.password;
        $session.deadlineMs = transport.timeLeft($by, 0, "redis");
        command($session, $auth);
    }
    if ($opts.db > 0) {
        $session.deadlineMs = transport.timeLeft($by, 0, "redis");
        command($session, ["SELECT", convert.toString($opts.db)]);
    }
    $session.deadlineMs = $opts.deadlineMs;
    return $session;
}

/**
 * Return the string value of `key`, or "" when the key is missing.
 * @param session {Session} the open session
 * @param key {string} the key to read
 * @return {string} the value, or "" when missing
 */
export func get(session as Session, key as string) as string {
    return command($session, ["GET", $key]).str;
}

/**
 * Store `value` at `key`.
 * @param session {Session} the open session
 * @param key {string} the key to write
 * @param value {string} the value to store
 */
export func set(session as Session, key as string, value as string) as null {
    command($session, ["SET", $key, $value]);
}

/**
 * Store a raw `bytes` value at `key`, byte-for-byte. Unlike `set` (whose string
 * value is UTF-8-encoded onto the wire), this stores arbitrary binary - a
 * serialized blob, a compressed payload, an image - which `getBytes` reads back
 * exactly. Read it with `getBytes`, not `get` (the string reader throws on a
 * non-UTF-8 value).
 * @param session {Session} the open session
 * @param key {string} the key to write
 * @param value {bytes} the raw value to store
 * @throws {RedisError} kind "redis" on a `-ERR` reply
 */
export func setBytes(session as Session, key as string, value as bytes) as null {
    def args as list of bytes init [
        encoding.encode("utf-8", "SET"),
        encoding.encode("utf-8", $key),
        $value
    ];
    def timeoutMs as int init netTimeout($session.timeoutMs);
    def by as transport.Deadline init callDeadline($session);
    writeAll($session.conn, encodeCommandBytes($args), $timeoutMs, $by);
    def reply as Reply init readReply($session.conn, $timeoutMs, $by);
    if ($reply.kind == "error") {
        throw replyError($reply.str);
    }
    return;
}

/**
 * Return the raw `bytes` value of `key`, or empty `bytes` when the key is
 * missing (use `exists` to tell an empty value from a missing key). The
 * byte-exact counterpart to `get`: it never UTF-8-decodes, so a binary value
 * stored with `setBytes` round-trips exactly.
 * @param session {Session} the open session
 * @param key {string} the key to read
 * @return {bytes} the value, or empty bytes when missing
 * @throws {RedisError} kind "redis" on a `-ERR` reply
 */
export func getBytes(session as Session, key as string) as bytes {
    def timeoutMs as int init netTimeout($session.timeoutMs);
    def by as transport.Deadline init callDeadline($session);
    writeAll(
        $session.conn,
        encoding.encode("utf-8", encodeCommand(["GET", $key])),
        $timeoutMs,
        $by);
    return readBulkReply($session.conn, $timeoutMs, $by);
}

/**
 * Delete `key` and return the number of keys removed (0 or 1).
 * @param session {Session} the open session
 * @param key {string} the key to delete
 * @return {int} the number of keys removed (0 or 1)
 */
export func del(session as Session, key as string) as int {
    return command($session, ["DEL", $key]).num;
}

/**
 * Report whether `key` is present.
 * @param session {Session} the open session
 * @param key {string} the key to test
 * @return {bool} whether the key exists
 */
export func exists(session as Session, key as string) as bool {
    return command($session, ["EXISTS", $key]).num > 0;
}

/**
 * Atomically increment `key` and return the new value.
 * @param session {Session} the open session
 * @param key {string} the counter key
 * @return {int} the new value
 */
export func incr(session as Session, key as string) as int {
    return command($session, ["INCR", $key]).num;
}

/**
 * Atomically decrement `key` and return the new value.
 * @param session {Session} the open session
 * @param key {string} the counter key
 * @return {int} the new value
 */
export func decr(session as Session, key as string) as int {
    return command($session, ["DECR", $key]).num;
}

/**
 * Return the keys matching a glob `pattern` (e.g. "*", "user:*").
 * @param session {Session} the open session
 * @param pattern {string} the glob pattern
 * @return {list of string} the matching keys
 */
export func keys(session as Session, pattern as string) as list of string {
    def out as list of string init [];
    for (def item in command($session, ["KEYS", $pattern]).items) {
        $out[] = $item.str;
    }
    return $out;
}

# --- typed hash / list / set helpers (exported) --------------------
# Thin, string-valued wrappers over `command` for the common Redis container
# types. For a binary field / element / member, build the command yourself with
# `command` + `encodeCommandBytes` (the `setBytes` pattern), or store the blob at
# a plain key with `setBytes`.

# arrayToStrings reads an array Reply's bulk items into a list of string.
func arrayToStrings(reply as Reply) {
    def out as list of string init [];
    for (def item in $reply.items) {
        $out[] = $item.str;
    }
    return $out;
}

/**
 * Set hash `key`'s `field` to `value` (HSET); returns the number of fields newly
 * created (0 when it already existed and was updated).
 * @param session {Session} the open session
 * @param key {string} the hash key
 * @param field {string} the field name
 * @param value {string} the field value
 * @return {int} the number of new fields (0 or 1)
 */
export func hset(session as Session, key as string, field as string, value as string) as int {
    return command($session, ["HSET", $key, $field, $value]).num;
}

/**
 * Return hash `key`'s `field` (HGET), or "" when the field or key is missing.
 * @param session {Session} the open session
 * @param key {string} the hash key
 * @param field {string} the field name
 * @return {string} the value, or "" when missing
 */
export func hget(session as Session, key as string, field as string) as string {
    return command($session, ["HGET", $key, $field]).str;
}

/**
 * Return every field and value of hash `key` (HGETALL) as a `map of string to
 * string` (empty when the key is missing).
 * @param session {Session} the open session
 * @param key {string} the hash key
 * @return {map of string to string} the field -> value pairs
 */
export func hgetAll(session as Session, key as string) as map of string to string {
    def out as map of string to string init {};
    def items as list of Reply init command($session, ["HGETALL", $key]).items;
    def i as int init 0;
    # HGETALL is a flat array [field, value, field, value, ...].
    while ($i + 1 < len($items)) {
        $out[$items[$i].str] = $items[$i + 1].str;
        $i = $i + 2;
    }
    return $out;
}

/**
 * Delete `field` from hash `key` (HDEL); returns the number removed (0 or 1).
 * @param session {Session} the open session
 * @param key {string} the hash key
 * @param field {string} the field to delete
 * @return {int} the number of fields removed
 */
export func hdel(session as Session, key as string, field as string) as int {
    return command($session, ["HDEL", $key, $field]).num;
}

/**
 * Prepend `value` to list `key` (LPUSH); returns the list's new length.
 * @param session {Session} the open session
 * @param key {string} the list key
 * @param value {string} the value to prepend
 * @return {int} the new list length
 */
export func lpush(session as Session, key as string, value as string) as int {
    return command($session, ["LPUSH", $key, $value]).num;
}

/**
 * Append `value` to list `key` (RPUSH); returns the list's new length.
 * @param session {Session} the open session
 * @param key {string} the list key
 * @param value {string} the value to append
 * @return {int} the new list length
 */
export func rpush(session as Session, key as string, value as string) as int {
    return command($session, ["RPUSH", $key, $value]).num;
}

/**
 * Return the elements of list `key` from `start` to `stop` inclusive (LRANGE;
 * negative indices count from the end, so `0, -1` is the whole list).
 * @param session {Session} the open session
 * @param key {string} the list key
 * @param start {int} the start index
 * @param stop {int} the stop index (inclusive)
 * @return {list of string} the elements in range
 */
export func lrange(session as Session, key as string, start as int, stop as int) as list of string {
    return arrayToStrings(command(
        $session,
        ["LRANGE", $key, convert.toString($start), convert.toString($stop)]));
}

/**
 * Return the length of list `key` (LLEN); 0 when the key is missing.
 * @param session {Session} the open session
 * @param key {string} the list key
 * @return {int} the list length
 */
export func llen(session as Session, key as string) as int {
    return command($session, ["LLEN", $key]).num;
}

/**
 * Remove and return the first element of list `key` (LPOP), or "" when empty.
 * @param session {Session} the open session
 * @param key {string} the list key
 * @return {string} the popped element, or "" when the list is empty
 */
export func lpop(session as Session, key as string) as string {
    return command($session, ["LPOP", $key]).str;
}

/**
 * Add `member` to set `key` (SADD); returns the number newly added (0 or 1).
 * @param session {Session} the open session
 * @param key {string} the set key
 * @param member {string} the member to add
 * @return {int} the number of members added
 */
export func sadd(session as Session, key as string, member as string) as int {
    return command($session, ["SADD", $key, $member]).num;
}

/**
 * Remove `member` from set `key` (SREM); returns the number removed (0 or 1).
 * @param session {Session} the open session
 * @param key {string} the set key
 * @param member {string} the member to remove
 * @return {int} the number of members removed
 */
export func srem(session as Session, key as string, member as string) as int {
    return command($session, ["SREM", $key, $member]).num;
}

/**
 * Return every member of set `key` (SMEMBERS) as a list (empty when missing;
 * order is unspecified).
 * @param session {Session} the open session
 * @param key {string} the set key
 * @return {list of string} the members
 */
export func smembers(session as Session, key as string) as list of string {
    return arrayToStrings(command($session, ["SMEMBERS", $key]));
}

/**
 * Report whether `member` is in set `key` (SISMEMBER).
 * @param session {Session} the open session
 * @param key {string} the set key
 * @param member {string} the member to test
 * @return {bool} whether the member is present
 */
export func sismember(session as Session, key as string, member as string) as bool {
    return command($session, ["SISMEMBER", $key, $member]).num > 0;
}

/**
 * Return the number of members in set `key` (SCARD); 0 when missing.
 * @param session {Session} the open session
 * @param key {string} the set key
 * @return {int} the member count
 */
export func scard(session as Session, key as string) as int {
    return command($session, ["SCARD", $key]).num;
}

/**
 * Return the server's PONG (a liveness check).
 * @param session {Session} the open session
 * @return {string} the server's reply ("PONG")
 */
export func ping(session as Session) as string {
    return command($session, ["PING"]).str;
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
    # The socket is shut even when the QUIT dialogue throws (a dead server
    # must not leak the fd).
    defer net.close($session.conn);
    command($session, ["QUIT"]);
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

# --- pub/sub (exported) --------------------------------------------

# Every (un)subscribe call ends its write with `PING <token>`, a barrier: Redis
# answers a connection's commands in order, so once the PING's reply is read,
# every confirmation of the call has arrived. A token is this prefix plus a
# random number, so a waiter tells its own PING reply from another's.
def const TOKEN_PREFIX as string init "jennifer-redis-";

# barrierToken is a fresh PING argument for one (un)subscribe call.
func barrierToken() {
    return TOKEN_PREFIX + convert.toString(crypto.randInt(0, 9007199254740991));
}

# tokenFromReply returns the barrier token a PING reply carries: `["pong",
# token]` on a subscribed connection, the bulk `token` once it has left
# subscribed mode. Any other reply yields "". Pure.
func tokenFromReply(reply as Reply) {
    if ($reply.kind == "array" and len($reply.items) == 2 and $reply.items[0].str == "pong") {
        return $reply.items[1].str;
    }
    if ($reply.kind == "string" and strings.startsWith($reply.str, TOKEN_PREFIX)) {
        return $reply.str;
    }
    return "";
}

# newSession wraps an open socket as a Session with an empty pub/sub state and
# the default queue caps.
func newSession(conn as net.Conn, timeoutMs as int) {
    def pubsub as channel of PubSub init channel.make(1);
    def queue as channel of Message init channel.make(1);
    channel.send(
        $pubsub,
        PubSub{
            buf: emptyBytes(),
            queue: $queue,
            queuedBytes: 0,
            maxPending: MAX_PENDING,
            maxPendingBytes: MAX_PENDING_BYTES
        });
    def waiting as channel of map of string to channel of PubSub init channel.make(1);
    def none as map of string to channel of PubSub init {};
    channel.send($waiting, $none);
    return Session{conn: $conn, timeoutMs: $timeoutMs, pubsub: $pubsub, waiting: $waiting};
}

# setPendingCaps applies the options' queue caps (0 = the default) to a new
# session.
func setPendingCaps(session as Session, opts as Options) {
    def st as PubSub init channel.recv($session.pubsub);
    if ($opts.maxPending > 0) {
        $st.maxPending = math.min($opts.maxPending, PENDING_CHANNEL_MAX);
    }
    if ($opts.maxPendingBytes > 0) {
        $st.maxPendingBytes = $opts.maxPendingBytes;
    }
    channel.send($session.pubsub, $st);
}

# queueMessage keeps a message that arrived while a (un)subscribe waited, for
# `receiveMessage`. The caller holds the state and gets it back changed. Past
# either cap the message cannot be kept: the connection is closed, so
# `receiveMessage` returns what is queued and then throws "closed" instead of
# going on past the gap, and the state is handed back before "limit" is thrown.
func queueMessage(session as Session, st as PubSub, msg as Message) as PubSub {
    def size as int init len(encoding.encode("utf-8", $msg.payload));
    def held as int init channel.size($st.queue);
    if ($held >= $st.maxPending or $size > $st.maxPendingBytes - $st.queuedBytes) {
        net.close($session.conn);
        def caps as string init "{$st.maxPending} messages or {$st.maxPendingBytes} bytes";
        channel.send($session.pubsub, $st);
        throw Error{
            kind: "limit",
            message: "redis: over " + $caps + " arrived while waiting for a (un)subscribe"
        };
    }
    if ($held == channel.capacity($st.queue)) {
        # Full below the cap: the one slot it starts with. (No loop: see PubSub.)
        def wider as channel of Message init channel.make($st.maxPending);
        channel.send($wider, channel.recv($st.queue));
        $st.queue = $wider;
    }
    channel.send($st.queue, $msg);
    $st.queuedBytes = $st.queuedBytes + $size;
    return $st;
}

# readPushed reads the next reply of a subscribed connection, starting with the
# bytes `st.buf` holds, and returns it with the bytes read past it (the new
# `st.buf`). The caller holds the state; on a failed read it is handed back
# before the error propagates, so a receive that timed out before any byte of
# a reply arrived leaves the session usable (any other failure has closed it).
func readPushed(session as Session, st as PubSub, by as transport.Deadline) {
    try {
        return readOneValue($session.conn, $st.buf, netTimeout($session.timeoutMs), $by);
    } catch (e) {
        channel.send($session.pubsub, $st);
        throw $e;
    }
}

# awaitPush waits for the first bytes of a pushed message, when none are in hand
# yet, so that the message's deadline starts with it and not with the wait.
func awaitPush(session as Session, st as PubSub) as PubSub {
    if (len($st.buf) > 0) {
        return $st;
    }
    try {
        net.setReadDeadline($session.conn, netTimeout($session.timeoutMs));
        $st.buf = net.readBytes($session.conn, READ_CHUNK);
        if (len($st.buf) == 0) {
            throw Error{kind: "closed", message: "redis: the server closed the connection"};
        }
    } catch (e) {
        if ($e.kind != "timeout") {
            net.close($session.conn);
        }
        channel.send($session.pubsub, $st);
        throw $e;
    }
    return $st;
}

# expectToken registers an (un)subscribe call by its barrier token and returns
# the channel that tells it when another reader has read the confirmation. It
# runs before the command is written. forgetToken ends it.
func expectToken(session as Session, token as string) as channel of PubSub {
    def confirmed as channel of PubSub init channel.make(1);
    def waiting as map of string to channel of PubSub init channel.recv($session.waiting);
    $waiting[$token] = $confirmed;
    channel.send($session.waiting, $waiting);
    return $confirmed;
}

func forgetToken(session as Session, token as string) {
    def waiting as map of string to channel of PubSub init channel.recv($session.waiting);
    $waiting = maps.delete($waiting, $token);
    channel.send($session.waiting, $waiting);
}

# passToken tells the call waiting for `token` that its confirmation was read.
# A PING reply nobody waits for is dropped.
func passToken(session as Session, token as string) {
    def waiting as map of string to channel of PubSub init channel.recv($session.waiting);
    channel.send($session.waiting, $waiting);
    if (maps.has($waiting, $token) and channel.size($waiting[$token]) == 0) {
        def st as PubSub;
        $st.confirmed = true;
        channel.send($waiting[$token], $st);
    }
}

# handBack gives the read state back after a reply that was no message, passing
# on the barrier token the reply carried. The token goes first: a call that took
# the state before it was told would wait for a reply already read.
func handBack(session as Session, st as PubSub, token as string) {
    defer channel.send($session.pubsub, $st);
    passToken($session, $token);
}

# takeTurn waits for the read state or for the confirmation another reader read
# for this call, whichever comes first: that reader may be back in a read, with
# the state, before this call looks.
func takeTurn(
    session as Session,
    confirmed as channel of PubSub,
    by as transport.Deadline) as PubSub {
    while (true) {
        def left as int init transport.timeLeft($by, 0, "redis");
        if ($left == 0) {
            return channel.select([$confirmed, $session.pubsub]);
        }
        try {
            return channel.selectTimeout([$confirmed, $session.pubsub], $left);
        } catch (e) {
            # past the deadline: timeLeft throws
            if ($e.kind != "timeout") {
                throw $e;
            }
        }
    }
}

# subscribeCommand sends a (P)SUBSCRIBE / (P)UNSUBSCRIBE and a barrier PING in
# one write and returns once the PING's reply is read, so the server has acted
# on the command. A message pushed meanwhile is queued for `receiveMessage`, in
# order; another call's barrier reply is passed to it. A server error reply
# throws once the barrier is reached, so the connection stays in step.
func subscribeCommand(session as Session, verb as string, names as list of string) {
    def token as string init barrierToken();
    def wire as string init encodePipeline([subscribeArgs($verb, $names), ["PING", $token]]);
    def timeoutMs as int init netTimeout($session.timeoutMs);
    def by as transport.Deadline init callDeadline($session);
    def confirmed as channel of PubSub init expectToken($session, $token);
    defer forgetToken($session, $token);
    writeAll($session.conn, encoding.encode("utf-8", $wire), $timeoutMs, $by);
    def failed as bool init false;
    def failure as string init "";
    while (true) {
        def st as PubSub init takeTurn($session, $confirmed, $by);
        if ($st.confirmed) {
            break;
        }
        if (channel.size($confirmed) > 0) {
            channel.send($session.pubsub, $st);
            break;
        }
        def rv as ReadValue init readPushed($session, $st, $by);
        $st.buf = $rv.rest;
        if ($rv.bad != "") {
            channel.send($session.pubsub, $st);
            throw redisError($rv.bad);
        }
        def reply as Reply init $rv.reply;
        def got as string init "";
        if ($reply.kind == "error") {
            if (not $failed) {
                $failed = true;
                $failure = $reply.str;
            }
        } else {
            def msg as Message init messageFromReply($reply);
            if ($msg.kind == "message" or $msg.kind == "pmessage") {
                $st = queueMessage($session, $st, $msg);
            } else {
                $got = tokenFromReply($reply);
            }
        }
        if ($got == $token) {
            channel.send($session.pubsub, $st);
            break;
        }
        handBack($session, $st, $got);
    }
    if ($failed) {
        throw replyError($failure);
    }
}

/**
 * Subscribe to one or more channels and wait until the server has confirmed
 * it, so a message published once this returns is delivered. After
 * subscribing, the connection is in subscribed mode and may only run
 * (P)SUBSCRIBE / (P)UNSUBSCRIBE / PING / QUIT until fully unsubscribed; read
 * pushes with `receiveMessage`. A message that arrives while this waits (on a
 * connection already subscribed elsewhere) is kept for `receiveMessage`, up to
 * `Options.maxPending` messages and `maxPendingBytes` of payload: one more is
 * kind "limit" and closes the connection.
 * @param session {Session} the open session
 * @param channels {list of string} the channels to subscribe to
 * @throws {RedisError} kind "redis" on a server error reply (an empty list is one)
 */
export func subscribe(session as Session, channels as list of string) as null {
    subscribeCommand($session, "SUBSCRIBE", $channels);
}

/**
 * Subscribe to one or more glob patterns (e.g. "news.*") and wait until the
 * server has confirmed it, as `subscribe` does.
 * @param session {Session} the open session
 * @param patterns {list of string} the patterns to subscribe to
 * @throws {RedisError} kind "redis" on a server error reply (an empty list is one)
 */
export func psubscribe(session as Session, patterns as list of string) as null {
    subscribeCommand($session, "PSUBSCRIBE", $patterns);
}

/**
 * Unsubscribe from the given channels, or from all channels when the list is
 * empty, and wait until the server has confirmed it: no message from those
 * channels arrives after this returns (one that arrived before stays queued for
 * `receiveMessage`).
 * @param session {Session} the open session
 * @param channels {list of string} the channels to leave ([] means all)
 * @throws {RedisError} kind "redis" on a server error reply
 */
export func unsubscribe(session as Session, channels as list of string) as null {
    subscribeCommand($session, "UNSUBSCRIBE", $channels);
}

/**
 * Unsubscribe from the given patterns, or from all patterns when the list is
 * empty, and wait until the server has confirmed it, as `unsubscribe` does.
 * @param session {Session} the open session
 * @param patterns {list of string} the patterns to leave ([] means all)
 * @throws {RedisError} kind "redis" on a server error reply
 */
export func punsubscribe(session as Session, patterns as list of string) as null {
    subscribeCommand($session, "PUNSUBSCRIBE", $patterns);
}

/**
 * Publish `message` to `channel` and return the number of subscribers that
 * received it. Runs on an ordinary (non-subscribed) connection.
 * @param session {Session} the open session
 * @param channel {string} the channel to publish to
 * @param message {string} the message body
 * @return {int} the number of subscribers that received the message
 */
export func publish(session as Session, channel as string, message as string) as int {
    return command($session, publishArgs($channel, $message)).num;
}

/**
 * Block until the next `message` / `pmessage` push arrives, skipping the
 * (un)subscribe confirmation frames. Messages come back in the order the server
 * sent them, including those read while a `subscribe` waited for its
 * confirmation and those that arrived in the same read as an earlier one. Wrap
 * the call in a `spawn` to receive concurrently with the rest of the program
 * (the session's copies share their read state, so another task may
 * `subscribe` / `unsubscribe` meanwhile); the per-read idle timeout
 * (`Session.timeoutMs`, milliseconds) bounds the wait and raises a catchable
 * error on a stall, which leaves the session usable.
 * @param session {Session} the open, subscribed session
 * @return {Message} the next channel / pattern push
 * @throws {RedisError} kind "redis" on a server error reply; kind "closed" when the server closes
 *   the connection
 */
export func receiveMessage(session as Session) as Message {
    while (true) {
        def st as PubSub init channel.recv($session.pubsub);
        if (channel.size($st.queue) > 0) {
            def first as Message init channel.recv($st.queue);
            $st.queuedBytes = $st.queuedBytes -
                len(encoding.encode("utf-8", $first.payload));
            channel.send($session.pubsub, $st);
            return $first;
        }
        $st = awaitPush($session, $st);
        def rv as ReadValue init readPushed($session, $st, callDeadline($session));
        $st.buf = $rv.rest;
        if ($rv.bad != "") {
            channel.send($session.pubsub, $st);
            throw redisError($rv.bad);
        }
        def reply as Reply init $rv.reply;
        if ($reply.kind == "error") {
            channel.send($session.pubsub, $st);
            throw replyError($reply.str);
        }
        def msg as Message init messageFromReply($reply);
        if ($msg.kind == "message" or $msg.kind == "pmessage") {
            channel.send($session.pubsub, $st);
            return $msg;
        }
        handBack($session, $st, tokenFromReply($reply));
    }
    return Message{kind: "", channel: "", pattern: "", payload: ""};
}

# --- pipelining (exported) -----------------------------------------

/**
 * Send several commands in one write and read exactly one reply per command
 * (a single network round trip). Unlike `command`, a `-ERR` reply does not
 * throw - each command's outcome is returned in order, so inspect each `Reply`.
 * @param session {Session} the open session
 * @param commands {list of list of string} each command as an argument list
 * @return {list of Reply} one reply per command, in order
 */
export func pipeline(session as Session, commands as list of list of string) as list of Reply {
    def timeoutMs as int init netTimeout($session.timeoutMs);
    def by as transport.Deadline init callDeadline($session);
    writeAll($session.conn, encoding.encode("utf-8", encodePipeline($commands)), $timeoutMs, $by);
    # Read all N replies buffered - the server may return them coalesced in one
    # TCP segment, which a per-reply read would drop past the first.
    return readReplies($session.conn, $timeoutMs, len($commands), $by);
}

# --- transactions (exported) ---------------------------------------

/**
 * Begin a transaction (MULTI). Commands issued after this are queued (each
 * replies "+QUEUED") until `exec` runs them atomically or `discard` drops them.
 * @param session {Session} the open session
 */
export func multi(session as Session) as null {
    command($session, ["MULTI"]);
}

/**
 * Execute the queued transaction (EXEC) and return one reply per queued
 * command, in order. An aborted transaction (a `nil` EXEC reply) yields an
 * empty list.
 * @param session {Session} the open session
 * @return {list of Reply} the queued commands' replies
 */
export func exec(session as Session) as list of Reply {
    def reply as Reply init command($session, ["EXEC"]);
    def out as list of Reply init [];
    if ($reply.kind == "array") {
        for (def item in $reply.items) {
            $out[] = $item;
        }
    }
    return $out;
}

/**
 * Discard the queued transaction (DISCARD).
 * @param session {Session} the open session
 */
export func discard(session as Session) as null {
    command($session, ["DISCARD"]);
}

# --- scan (exported) -----------------------------------------------

/**
 * Walk the keyspace one page at a time (SCAN), the production-safe iterator:
 * start with `cursor` 0 and repeat until the returned cursor is 0 again. Pass
 * `pattern` "" to skip the MATCH glob and `count` 0 to skip the COUNT hint.
 * Prefer this over `keys`, which blocks the server on a large keyspace.
 * @param session {Session} the open session
 * @param cursor {int} the cursor (0 to begin)
 * @param pattern {string} a glob to filter keys ("" for no filter)
 * @param count {int} a per-page size hint (0 for the server default)
 * @return {ScanResult} the next cursor and this page's keys
 * @throws {RedisError} kind "redis" for a negative count, or on a server error reply
 */
export func scan(session as Session, cursor as int, pattern as string, count as int) as ScanResult {
    if ($count < 0) {
        throw redisError("redis.scan: count must not be negative (0 = no hint), got {$count}");
    }
    def args as list of string init ["SCAN", convert.toString($cursor)];
    if (len($pattern) > 0) {
        $args[] = "MATCH";
        $args[] = $pattern;
    }
    if ($count > 0) {
        $args[] = "COUNT";
        $args[] = convert.toString($count);
    }
    return scanResultFromReply(command($session, $args));
}

# --- kvstore backend ----------------------------------------------------------

/**
 * A `kvstore.Store` over this session (a distributed backend for `kvstore`,
 * `session` and `ratelimit`): `kvstore.set` / `get` / `delete` / `touch` /
 * `incrWindow` then run on the server. The session must not be subscribed.
 * @param session {Session} the open session
 * @return {kvstore.Store} a redis-backed store
 */
export func kvStore(session as Session) as kvstore.Store {
    return kvstore.remoteStore(kvstore.Backend{
        name: "redis",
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

# kvSession is a command-mode session over a kvstore.Backend's connection. Its
# pub/sub read state is fresh and unused: a store's connection never
# subscribes, and a command reads its reply straight off the connection.
func kvSession(b as kvstore.Backend) {
    def session as Session init newSession($b.conn, $b.timeoutMs);
    $session.deadlineMs = $b.deadlineMs;
    return $session;
}

func kvSet(b as kvstore.Backend, key as string, value as string, ttlSec as int) {
    if ($ttlSec > 0) {
        command(kvSession($b), ["SET", $key, $value, "EX", convert.toString($ttlSec)]);
    } else {
        command(kvSession($b), ["SET", $key, $value]);
    }
    return null;
}

func kvGet(b as kvstore.Backend, key as string) {
    return get(kvSession($b), $key);
}

func kvDelete(b as kvstore.Backend, key as string) {
    return del(kvSession($b), $key) > 0;
}

# kvTouch: ttlSec 0 means "no expiry" (uniform with memcache / kv). It uses
# PERSIST, not EXPIRE: redis treats a non-positive EXPIRE as an immediate
# delete. It reports whether the key existed, as the other backends do.
func kvTouch(b as kvstore.Backend, key as string, ttlSec as int) {
    def session as Session init kvSession($b);
    if ($ttlSec > 0) {
        return command($session, ["EXPIRE", $key, convert.toString($ttlSec)]).num > 0;
    }
    def present as bool init command($session, ["EXISTS", $key]).num > 0;
    if ($present) {
        command($session, ["PERSIST", $key]);
    }
    return $present;
}

# kvIncrWindow creates the counter at 0 *with* its TTL (SET NX EX) before INCR,
# which keeps the TTL: an INCR-then-EXPIRE pair leaves the key without an
# expiry if the process dies (or EXPIRE fails) in between, and the window
# would then never reset. A counter that expired between the two starts again at
# 1 with no TTL, so a result of 1 re-arms it.
func kvIncrWindow(b as kvstore.Backend, key as string, ttlSec as int) {
    def session as Session init kvSession($b);
    if ($ttlSec > 0) {
        command($session, ["SET", $key, "0", "EX", convert.toString($ttlSec), "NX"]);
    }
    def n as int init command($session, ["INCR", $key]).num;
    if ($n == 1 and $ttlSec > 0) {
        command($session, ["EXPIRE", $key, convert.toString($ttlSec)]);
    }
    return $n;
}
