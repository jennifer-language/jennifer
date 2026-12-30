# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * A POP3 receive client (RFC 1939): the line-oriented status dialogue ("+OK" /
 * "-ERR") over the `net` system library, with plaintext, implicit TLS, or STLS,
 * and auth by USER / PASS, XOAUTH2, CRAM-MD5, or SCRAM-SHA-1 / SCRAM-SHA-256.
 * Retrieved messages come back as strings, ready for the
 * `mime` module to parse. Because it uses `net`, this module needs the default
 * `jennifer` binary (`jennifer-tiny` has no network stack). A session is
 * stateful: `connect`, then `stat` / `listSizes` / `retrieve` / `deleteMessage`,
 * then `quit`. `fetchAll` wraps the common "get every message" case. A server
 * "-ERR" throws a catchable `pop.PopError` (kind "pop3") with the refused
 * `command`, the server's `text` and its RFC 2449 / 3206 `responseCode`
 * (`AUTH`, `IN-USE`, `SYS/TEMP`, ...).
 * @module pop
 * @example
 * use io;
 * import "pop.j" as pop;
 * import "mime.j" as mime;
 * import "transport.j" as transport;
 * def opts as pop.Options init pop.Options{host: "mail.example.com",
 *     port: 995, security: transport.Security.Tls, user: "me", pass: "secret"};
 * for (def raw in pop.fetchAllBytes($opts)) {
 *     def msg as mime.Part init mime.parseBytes($raw);
 *     io.printf("subject: %s\n", mime.headerValue($msg, "Subject"));
 * }
 */
use net;
use binary;
use strings;
use regex;
use convert;
use hash;
use encoding;
use lists;
use math;
import "./idna.j" as idna;
import "./sasl.j" as sasl;
import "./transport.j" as transport;
include "mail_shared.inc.j";
include "server_text.inc.j";

/**
 * Connection settings. Over `transport.Security.None` authentication is
 * refused, whatever the mechanism, unless the host is a loopback one or
 * `allowInsecureAuth` is set: USER / PASS and XOAUTH2 send the secret as it is,
 * and what APOP, CRAM-MD5 and SCRAM send can be attacked offline.
 * @field host {string} the server's host name or IP address (an IPv6 one bare or in brackets)
 * @field port {int} the server port, 1-65535 (110 plaintext / STLS, 995 implicit TLS); no default
 * @field security {transport.Security} `transport.Security.None`, `.Tls`, or `.Starttls`
 * @field user {string} the account username
 * @field pass {string} the password (or access token for xoauth2)
 * @field auth {string} "user" (the default: USER / PASS), "auto" (the strongest SCRAM
 *   mechanism the server offers, else USER / PASS), "apop" (RFC 1939 APOP), "xoauth2" (`pass`
 *   holds the access token), "cram" (CRAM-MD5), "scram-sha-1", or "scram-sha-256"; any other
 *   value (also "") is refused
 * @field allowInsecureAuth {bool} authenticate over an unencrypted (`.None`)
 *   connection to another host (default false - refused)
 * @field timeoutMs {int} the connect's deadline and the idle timeout of each read and write, in
 *   milliseconds (0 = the 30 s default, `math.MAX_INT` = none; a negative value throws)
 * @field maxBytes {int} the most bytes one response may have (0 = the 64 MiB default,
 *   `math.MAX_INT` = no cap; a negative value throws)
 * @field maxTotalBytes {int} the most bytes `fetchAll` / `fetchAllBytes` collect over all messages
 *   (0 = the 256 MiB default, `math.MAX_INT` = no cap; a negative value throws)
 */
export def struct Options {
    host as string,
    port as int,
    security as transport.Security,
    user as string,
    pass as string,
    auth as string init "user",
    allowInsecureAuth as bool,
    timeoutMs as int init 0,
    maxBytes as int init 0,
    maxTotalBytes as int init 0
};

/**
 * A live POP3 session over one connection.
 * @field conn {net.Conn} the underlying network connection
 * @field timeoutMs {int} `Options.timeoutMs` of the session (0 = the default)
 * @field maxBytes {int} `Options.maxBytes` of the session (0 = the default)
 */
export def struct Session {
    conn as net.Conn,
    timeoutMs as int init 0,
    maxBytes as int init 0
};

/**
 * Mailbox totals from STAT.
 * @field count {int} the number of messages in the mailbox
 * @field size {int} the total mailbox size in octets
 */
export def struct Stat {
    count as int,
    size as int
};

/**
 * One message's UIDL entry: its message number and its server-assigned unique id.
 * The `id` is stable across sessions (unlike the `number`, which is per-session),
 * so it is the key for "download only what is new": remember the ids you have
 * seen, and on the next connection retrieve only the numbers whose id is new.
 * @field number {int} the 1-based message number this session
 * @field id {string} the persistent unique id (RFC 1939 UIDL)
 */
export def struct MessageId {
    number as int,
    id as string
};

/**
 * One message's LIST entry: its message number and its size.
 * @field number {int} the 1-based message number this session
 * @field size {int} the message size in octets
 */
export def struct MessageSize {
    number as int,
    size as int
};

# --- pure protocol helpers (private, unit-tested) ------------------

# A UIDL line is "<number> <uid>", the uid 1 to 70 printable ASCII characters
# (RFC 1939). A LIST scan listing and a STAT drop listing are numbers, and RFC
# 1939 allows any text after them.
def const UIDL_LINE as string init '^([0-9]{1,18}) ([\x21-\x7E]{1,70})$';
def const LIST_LINE as string init '^([0-9]{1,18}) ([0-9]{1,18})( .*)?$';
def const STAT_LINE as string init '^\+OK ([0-9]{1,18}) ([0-9]{1,18})( .*)?$';

# malformed is the PopError of a reply that does not have the form its command
# needs.
func malformed(ctx as string, line as string) {
    def e as PopError init popError($ctx + ": malformed reply: " + $line);
    $e.command = $ctx;
    return $e;
}

# MAX_MESSAGES caps the messages of one mailbox: the server picks the count,
# and each costs memory (a listing entry) or a round trip (fetchAll).
def const MAX_MESSAGES as int init 1000000;

# capMessages throws when a mailbox holds more messages than MAX_MESSAGES.
func capMessages(n as int) as null {
    if ($n > MAX_MESSAGES) {
        throw Error{
            kind: "limit",
            message: "pop: the server reports more than {MAX_MESSAGES} messages"
        };
    }
    return;
}

# bodyLines splits a multi-line body into its lines; an empty body has none.
func bodyLines(body as string) {
    if ($body == "") {
        def none as list of string init [];
        return $none;
    }
    capMessages(strings.count($body, "\r\n") + 1);
    return strings.split($body, "\r\n");
}

# parseUidl reads a UIDL multiline body ("<number> <uid>" per line) into a list
# of MessageId. A malformed line throws a PopError.
func parseUidl(body as string) {
    def out as list of MessageId init [];
    for (def line in bodyLines($body)) {
        def m as regex.Match init regex.find(UIDL_LINE, $line);
        if ($m.start < 0) {
            throw malformed("UIDL", $line);
        }
        $out[] = MessageId{number: convert.toInt($m.groups[0]), id: $m.groups[1]};
    }
    return $out;
}

# statusOK reports whether a reply line is a "+OK" status.
func statusOK(line as string) {
    return $line == "+OK" or strings.startsWith($line, "+OK ");
}

# stripCR drops a single trailing CR.
func stripCR(line as string) {
    if (strings.endsWith($line, "\r")) {
        return $line[..len($line) - 1];
    }
    return $line;
}

# parseStat reads "+OK <count> <size>" into a Stat; any other reply throws a
# PopError.
func parseStat(line as string) {
    def m as regex.Match init regex.find(STAT_LINE, $line);
    if ($m.start < 0) {
        throw malformed("STAT", $line);
    }
    return Stat{count: convert.toInt($m.groups[0]), size: convert.toInt($m.groups[1])};
}

# parseDotBytes extracts a multi-line body up to its "." terminator line,
# undoing the byte-stuffing (a body line that began with "." was sent doubled).
# Lines end in CRLF only, so the body comes back byte for byte: a bare LF or CR
# inside a line is kept. The line before the terminator loses its CRLF, which
# belongs to the terminator. The body is never cut into a list of lines: one of
# short lines would cost a hundred times its size. No terminator line means the
# body was cut off: kind "closed".
func parseDotBytes(rest as bytes) as bytes {
    def body as bytes;
    if (binary.startsWith($rest, DOT_CRLF)) {
        return $body;
    }
    def stop as int init binary.indexOf($rest, DOT_TERM);
    if ($stop < 0) {
        closedEarly();
    }
    def start as int init 0;
    if (binary.startsWith($rest, DOT)) {
        $start = 1;
    }
    $body = $rest[$start..$stop];
    if (not binary.contains($body, CRLF_DOT)) {
        return $body;
    }
    # ISO 8859-1 maps every byte to one character and back.
    def text as string init strings.replace(encoding.decode("iso-8859-1", $body), "\r\n.", "\r\n");
    return encoding.encode("iso-8859-1", $text);
}

# parseList reads a LIST body ("<number> <size>" per line) into MessageSize
# pairs, in the order listed. A malformed line throws a PopError.
func parseList(body as string) {
    def out as list of MessageSize init [];
    for (def line in bodyLines($body)) {
        def m as regex.Match init regex.find(LIST_LINE, $line);
        if ($m.start < 0) {
            throw malformed("LIST", $line);
        }
        $out[] = MessageSize{
            number: convert.toInt($m.groups[0]),
            size: convert.toInt($m.groups[1])
        };
    }
    return $out;
}

/**
 * A failed POP3 operation. Every error of kind `"pop3"` or `"pop"` is one, so
 * its fields are safe to read once the kind matches.
 * @field kind {string} `"pop3"`; `"pop"` for a local guard (a control character in an
 *   argument, authentication refused over `.None`)
 * @field message {string} `<command>: -ERR ...`, or what went wrong
 * @field command {string} the command the server refused (`PASS`, `RETR`, ...); "" for another
 *   failure
 * @field responseCode {string} the bracketed response code of the `-ERR` (RFC 2449 / 3206: `AUTH`,
 *   `IN-USE`, `LOGIN-DELAY`, `SYS/TEMP`, `SYS/PERM`), "" when none
 * @field text {string} the server's text after `-ERR` and the code, "" for another failure
 * @example
 * try {
 *     def s as pop.Session init pop.connect($opts);
 * } catch (e) {
 *     if ($e.kind == "pop3" and $e.responseCode == "IN-USE") {
 *         io.printf("another client holds the mailbox\n");
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct PopError {
    kind as string,
    message as string,
    command as string,
    responseCode as string,
    text as string
};

# popError is the PopError of a failure that is no -ERR reply. The message may
# quote the server, so it is made plain.
func popError(message as string) {
    return PopError{
        kind: "pop3",
        message: plain($message, SERVER_TEXT_MAX),
        command: "",
        responseCode: "",
        text: ""
    };
}

# guardError is the PopError of a local guard: a control character in an
# argument, or authentication over an unencrypted connection. It has
# always been kind "pop", not "pop3"; the kind is kept so
# existing handlers keep matching. The generic kinds are not guards: a
# response over the cap is kind "limit", a server closing mid-response
# "closed".
func guardError(message as string) {
    def e as PopError init popError($message);
    $e.kind = "pop";
    return $e;
}

# replyError reads a `-ERR [CODE] text` reply into a PopError.
func replyError(line as string, ctx as string) {
    def t as string init strings.trim($line);
    def err as PopError init popError($ctx + ": " + $t);
    $err.command = $ctx;
    def m as regex.Match init regex.find('^-ERR\s*(\[([A-Za-z0-9/-]+)[^\]]*\])?\s*(.*)$', $t);
    if ($m.start >= 0) {
        $err.responseCode = strings.upper($m.groups[1]);
        $err.text = $m.groups[2];
    }
    return $err;
}

func expectOK(line as string, ctx as string) {
    if (not statusOK($line)) {
        throw replyError($line, $ctx);
    }
}

# --- net dialogue (private) ----------------------------------------

# refuseOption throws the error for an option the module cannot use.
func refuseOption(message as string) as null {
    throw guardError("pop: " + $message);
}

# MAX_RESPONSE_BYTES caps a single accumulated response (a status line or a
# multiline body). A malicious / compromised server could stream a line or a
# dot-body that never terminates, growing the buffer without bound; crossing the
# limit fails the read with a catchable error instead.
def const MAX_RESPONSE_BYTES as int init 67108864;

# MAX_TOTAL_BYTES is the default cap on what fetchAll collects.
def const MAX_TOTAL_BYTES as int init 268435456;

# byteCap is a byte-cap option's value: 0 stands for `default`.
func byteCap(n as int, default as int) as int {
    if ($n == 0) {
        return $default;
    }
    return $n;
}

# capResponse throws when a session's accumulated response has grown past the
# cap.
func capResponse(session as Session, n as int) {
    def cap as int init byteCap($session.maxBytes, MAX_RESPONSE_BYTES);
    if ($n > $cap) {
        throw Error{kind: "limit", message: "pop: response exceeds the {$cap}-byte limit"};
    }
    return;
}

# READ_CHUNK is the most bytes one socket read asks for (512 took 42k reads
# for a 21.9 MB message).
def const READ_CHUNK as int init 4096;

# --- byte-buffer helpers -------------------------------------------
# POP3 message bodies carry arbitrary 8-bit / UTF-8 content framed by a "."
# terminator line, so the readers accumulate raw bytes and decode to a string
# only once the whole response is in hand. Decoding each chunk
# separately would split a multi-byte sequence across a chunk boundary and
# corrupt the body.

def const LF as bytes init encoding.encode("utf-8", "\n");
def const DOT as bytes init encoding.encode("utf-8", ".");
def const DOT_CRLF as bytes init encoding.encode("utf-8", ".\r\n");
def const DOT_TERM as bytes init encoding.encode("utf-8", "\r\n.\r\n");
def const CRLF_DOT as bytes init encoding.encode("utf-8", "\r\n.");

# readChunk reads the next bytes; empty means the peer closed.
func readChunk(session as Session) {
    net.setReadDeadline($session.conn, waitMs($session.timeoutMs));
    return net.readBytes($session.conn, READ_CHUNK);
}

# readHead reads until an LF has arrived and returns everything read so far.
# Only the newest chunk is searched: earlier ones held no LF. Returns what was
# read when the connection closes first; the caller finds the LF with
# binary.indexOf.
func readHead(session as Session) as bytes {
    def buf as bytes;
    while (true) {
        def chunk as bytes init readChunk($session);
        if (len($chunk) == 0) {
            return $buf;
        }
        $buf = binary.concat($buf, $chunk);
        capResponse($session, len($buf));
        if (binary.contains($chunk, LF)) {
            return $buf;
        }
    }
}

# decodeText turns a response into a string; one that is not valid UTF-8
# throws a PopError (the bytes forms, retrieveBytes / topBytes, take any octet).
func decodeText(b as bytes, ctx as string) {
    try {
        return encoding.decode("utf-8", $b);
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
    }
    def err as PopError init popError(
        $ctx + ": the response is not valid UTF-8 (use retrieveBytes / topBytes)");
    $err.command = $ctx;
    throw $err;
}

# readLine reads one CRLF-terminated status line (single-line responses do not
# over-read: the server sends the line and waits). A connection that closes
# before the line ends is kind "closed": a partial "+OK" is no reply. After a
# failed read (a timeout, a cap, a cancelled task) the reply is still to come, so
# the connection is closed: the next command throws "closed" instead of taking
# it as its own.
func readLine(session as Session) {
    def buf as bytes;
    try {
        $buf = readStatus($session);
    } catch (e) {
        dropConn($session.conn);
        throw $e;
    }
    return stripCR(decodeText($buf[..binary.indexOf($buf, LF)], "reply"));
}

# readStatus reads a status line and what came with it.
func readStatus(session as Session) {
    def buf as bytes init readHead($session);
    if (binary.indexOf($buf, LF) < 0) {
        closedEarly();
    }
    return $buf;
}

# rejectControl throws if s carries a control byte. POP3 commands are CRLF
# terminated single lines, so a CR/LF in an argument (user, password) would inject
# extra commands. Checked once here, the choke every command passes through.
func rejectControl(s as string, what as string) {
    for (def c in strings.chars($s)) {
        def cp as int init convert.toCodepoint($c);
        if ($cp < 32 or $cp == 127) {
            throw guardError($what + " contains a control character (POP3 command injection)");
        }
    }
    return;
}

# closedEarly throws the error for a server that closed mid-response: the
# generic kind "closed", not a PopError.
func closedEarly() {
    throw Error{kind: "closed", message: "pop: connection closed before the response completed"};
}

# sendLine sends one command line. A write that fails leaves the stream out of
# step, so the connection is closed.
func sendLine(session as Session, line as string) {
    rejectControl($line, "POP3 command");
    try {
        net.setWriteDeadline($session.conn, waitMs($session.timeoutMs));
        net.writeBytes($session.conn, encoding.encode("utf-8", $line + "\r\n"));
    } catch (e) {
        dropConn($session.conn);
        throw $e;
    }
    return;
}

# command sends one line and returns the single-line status reply.
func command(session as Session, line as string) {
    sendLine($session, $line);
    return readLine($session);
}

# readMultiline reads a multi-line response as text (readMultilineBytes,
# decoded as UTF-8).
func readMultiline(session as Session, ctx as string) {
    return decodeText(readMultilineBytes($session, $ctx), $ctx);
}

# readMultilineBytes sends nothing; it reads a status line and, on "+OK", the
# dot-terminated body that follows, returning the un-stuffed body bytes. A
# "-ERR" status throws (no body follows, so it must not wait for a terminator)
# and leaves the session usable; a failed read closes the connection, as in
# readLine.
func readMultilineBytes(session as Session, ctx as string) {
    def buf as bytes;
    def nl as int init 0;
    def status as string init "";
    try {
        $buf = readStatus($session);
        $nl = binary.indexOf($buf, LF);
        $status = stripCR(decodeText($buf[..$nl], $ctx));
    } catch (e) {
        dropConn($session.conn);
        throw $e;
    }
    expectOK($status, $ctx);
    try {
        return readDotBody($session, $buf[$nl + 1..]);
    } catch (e) {
        dropConn($session.conn);
        throw $e;
    }
}

# readDotBody reads a dot-terminated body, starting from the bytes that came
# with its status line. The body is complete once it holds "\r\n.\r\n" (or
# starts with a lone "." line = empty body). Each search starts 4 bytes before
# the newest chunk, so a terminator across a read boundary is found and the
# scan stays linear.
func readDotBody(session as Session, first as bytes) as bytes {
    def body as bytes init $first;
    def from as int init 0;
    while (not binary.startsWith($body, DOT_CRLF) and
        binary.indexOf($body, DOT_TERM, $from) < 0) {
        $from = math.max(0, len($body) - 4);
        def chunk as bytes init readChunk($session);
        if (len($chunk) == 0) {
            # Closed before the terminator: the body is cut off, and must not
            # be returned as a whole message.
            closedEarly();
        }
        $body = binary.concat($body, $chunk);
        capResponse($session, len($body));
    }
    return parseDotBytes($body);
}

func dial(opts as Options) {
    return net.connect(
        hostPort($opts.host, $opts.port),
        net.ConnectOptions{
            timeoutMs: $opts.timeoutMs,
            tls: $opts.security == transport.Security.Tls
        });
}

# --- session (exported) --------------------------------------------

/**
 * Open a session: greet, optional STLS upgrade, then USER / PASS auth.
 * @param opts {Options} the connection settings
 * @return {Session} a live authenticated session
 * @throws {PopError} kind "pop3" on a server "-ERR" reply, or a SCRAM "+OK" that skips the
 *   server-final (the server signature was never verified); kind "pop" on an unknown `auth`, a
 *   `port` outside 1-65535, an empty or malformed `host`, a negative `timeoutMs`, `maxBytes` or
 *   `maxTotalBytes`, or authentication refused over an unencrypted connection
 */
export func connect(opts as Options) as Session {
    if (not lists.contains(AUTH_MECHS, $opts.auth)) {
        throw guardError("pop: unknown auth mechanism \"" + $opts.auth + "\"");
    }
    if ($opts.port < 1 or $opts.port > 65535) {
        throw guardError("pop: port must be 1-65535, got {$opts.port}");
    }
    waitMs($opts.timeoutMs);
    if ($opts.maxBytes < 0 or $opts.maxTotalBytes < 0) {
        throw guardError("pop: maxBytes and maxTotalBytes must be >= 0 (0 = the default)");
    }
    def conn as net.Conn init dial($opts);
    # A greeting / STLS / auth failure must not leak the socket; on success the
    # caller owns the open connection. (The handle id survives net.startTLS.)
    errdefer net.close($conn);
    def session as Session init Session{
        conn: $conn,
        timeoutMs: $opts.timeoutMs,
        maxBytes: $opts.maxBytes
    };
    def greeting as string init readLine($session);
    expectOK($greeting, "greeting");
    if ($opts.security == transport.Security.Starttls) {
        expectOK(command($session, "STLS"), "STLS");
        $session.conn = net.startTLS($conn, net.ConnectOptions{timeoutMs: $opts.timeoutMs});
    }
    authenticate($session, $opts, $greeting);
    return $session;
}

# APOP_STAMP is a timestamp banner: an RFC 822 msg-id, "<local@domain>" in
# printable ASCII. Other text in angle brackets is refused: a server that picks
# the hashed text freely can choose one that gives the password away.
def const APOP_STAMP as string init '<[\x21-\x3B\x3D\x3F\x41-\x7E]+@[\x21-\x3B\x3D\x3F\x41-\x7E]+>';

# apopTimestamp extracts the timestamp banner from a POP3 greeting (RFC 1939),
# or "" when it holds no valid one.
func apopTimestamp(greeting as string) as string {
    return regex.find(APOP_STAMP, $greeting).text;
}

# apopDigest is the lowercase-hex MD5 of the timestamp banner concatenated with
# the password - the APOP shared-secret proof (RFC 1939).
func apopDigest(stamp as string, pass as string) {
    return encoding.toText("hex", hash.compute("md5", encoding.encode("utf-8", $stamp + $pass)));
}

# apopAuth runs POP3 APOP (RFC 1939): the shared secret is proved by sending
# "APOP <user> <hex>", where <hex> is MD5(timestamp banner + password). The
# password itself never crosses the wire.
func apopAuth(session as Session, opts as Options, greeting as string) {
    def stamp as string init apopTimestamp($greeting);
    if ($stamp == "") {
        throw popError("APOP: the server greeting carries no valid timestamp (<local@domain>)");
    }
    expectOK(
        command($session, "APOP " + $opts.user + " " + apopDigest($stamp, $opts.pass)),
        "APOP");
}

# popChallenge extracts the base64 payload from a "+ <base64>" SASL continuation.
func popChallenge(line as string) {
    def t as string init strings.trim($line);
    if (strings.startsWith($t, "+ ")) {
        return strings.trim($t[2..]);
    }
    return "";
}

# popCapaMechs asks the server for its SASL mechanisms via CAPA (RFC 2449),
# returning the names on the "SASL ..." capability line, or an empty list when
# the server has no CAPA / no SASL line (the caller then uses USER / PASS). Only
# a "-ERR" answer means no CAPA; a cap, a close or a timeout goes on.
func popCapaMechs(session as Session) {
    sendLine($session, "CAPA");
    def body as string init "";
    try {
        $body = readMultiline($session, "CAPA");
    } catch (e) {
        if ($e.kind != "pop3") {
            throw $e;
        }
        return [];
    }
    def out as list of string init [];
    for (def line in strings.split($body, "\n")) {
        def l as string init strings.trim($line);
        if (strings.startsWith(strings.upper($l), "SASL ")) {
            for (def tk in strings.split($l[5..], " ")) {
                if (not (strings.trim($tk) == "")) {
                    $out[] = strings.trim($tk);
                }
            }
        }
    }
    return $out;
}

# The `Options.auth` values.
def const AUTH_MECHS as list of string init [
    "user",
    "auto",
    "apop",
    "xoauth2",
    "cram",
    "scram-sha-1",
    "scram-sha-256"
];

# authenticate runs the POP3 auth exchange. "auto" probes CAPA and picks the
# strongest SCRAM mechanism, else USER / PASS; any other opts.auth forces that
# mechanism.
func authenticate(session as Session, opts as Options, greeting as string) {
    refusePlaintext($opts);
    def mech as string init $opts.auth;
    if ($mech == "auto") {
        $mech = sasl.negotiate(popCapaMechs($session));
    }
    match ($mech) {
        when "apop" {
            apopAuth($session, $opts, $greeting);
            return;
        }
        when "xoauth2" {
            expectOK(
                command($session, "AUTH XOAUTH2 " + sasl.bearer($opts.user, $opts.pass)),
                "AUTH XOAUTH2");
            return;
        }
        when "cram" {
            def chal as string init command($session, "AUTH CRAM-MD5");
            if (not strings.startsWith(strings.trim($chal), "+ ")) {
                throw popError("AUTH CRAM-MD5: " + strings.trim($chal));
            }
            expectOK(
                command($session, sasl.cram($opts.user, $opts.pass, popChallenge($chal))),
                "CRAM-MD5 response");
            return;
        }
        when "scram-sha-1", "scram-sha-256" {
            scramAuth($session, $opts, $mech);
            return;
        }
        else {
            expectOK(command($session, "USER " + $opts.user), "USER");
            expectOK(command($session, "PASS " + $opts.pass), "PASS");
        }
    }
}

# refusePlaintext throws unless the connection is encrypted or stays on this
# machine, or the caller set allowInsecureAuth. USER / PASS and XOAUTH2 send the
# secret as it is; what APOP, CRAM-MD5 and SCRAM send lets a listener test
# guessed passwords offline.
func refusePlaintext(opts as Options) as null {
    if (not transport.encrypted($opts.security) and not transport.isLoopback($opts.host) and
        not $opts.allowInsecureAuth) {
        throw guardError("pop: refusing to authenticate (auth \"" + $opts.auth +
            "\") over an unencrypted connection (security .None); " +
            "use .Tls or .Starttls, or set allowInsecureAuth to force");
    }
    return;
}

# scramAuth runs the SCRAM exchange (RFC 5802) over POP3: the server-first and
# server-final arrive as "+ ..." continuations; the client verifies the server
# signature before accepting. A "+OK" straight after the client-final skips
# the server-final, so the server never proved it knows the password (a MITM
# can do that): the session is refused.
func scramAuth(session as Session, opts as Options, mech as string) {
    def algo as string init "sha256";
    def wire as string init "SCRAM-SHA-256";
    if ($mech == "scram-sha-1") {
        $algo = "sha1";
        $wire = "SCRAM-SHA-1";
    }
    def sc as sasl.Scram init sasl.scramStart($algo, $opts.user);
    def first as string init command($session, "AUTH " + $wire + " " + sasl.scramClientFirst($sc));
    if (not strings.startsWith(strings.trim($first), "+ ")) {
        throw popError($wire + " server-first: " + strings.trim($first));
    }
    $sc = sasl.scramClientFinal($sc, popChallenge($first), $opts.pass);
    def final as string init command($session, sasl.scramFinalToken($sc));
    if (strings.startsWith(strings.trim($final), "+ ")) {
        if (not sasl.scramVerify($sc, popChallenge($final))) {
            command($session, "*");
            throw popError($wire + ": server signature verification failed");
        }
        expectOK(command($session, ""), $wire + " completion");
        return;
    }
    expectOK($final, $wire);
    throw popError($wire + ": server accepted without sending the server-final; " +
        "its signature was not verified, session refused");
}

/**
 * Return the mailbox message count and total size.
 * @param session {Session} the live session
 * @return {Stat} the mailbox totals
 * @throws {PopError} kind "pop3" on a server "-ERR" reply or a malformed STAT reply
 */
export func stat(session as Session) as Stat {
    def line as string init command($session, "STAT");
    expectOK($line, "STAT");
    return parseStat($line);
}

/**
 * Return just the number of messages waiting.
 * @param session {Session} the live session
 * @return {int} the message count
 * @throws {PopError} kind "pop3" on a server "-ERR" reply
 */
export func count(session as Session) as int {
    return stat($session).count;
}

/**
 * Return the number and octet size of each message (LIST), in the order the
 * server lists them. A message marked for deletion this session is not listed,
 * so the numbers can have gaps: key on `number`, not on the list position.
 * @param session {Session} the live session
 * @return {list of MessageSize} the number and size of each message
 * @throws {PopError} kind "pop3" on a server "-ERR" reply or a malformed LIST line
 */
export func listSizes(session as Session) as list of MessageSize {
    sendLine($session, "LIST");
    return parseList(readMultiline($session, "LIST"));
}

/**
 * Return the octet size of each message (LIST), in the order listed, without
 * the message numbers. Once a message is marked for deletion this session it is
 * not listed, and a position no longer maps to a message number; use
 * `listSizes` for the number of each size.
 * @param session {Session} the live session
 * @return {list of int} the size in octets of each listed message
 * @throws {PopError} kind "pop3" on a server "-ERR" reply or a malformed LIST line
 */
export func sizes(session as Session) as list of int {
    def out as list of int init [];
    for (def e in listSizes($session)) {
        $out[] = $e.size;
    }
    return $out;
}

/**
 * Fetch message `n` as a raw message string (RETR), ready for `mime.parse`.
 * The text is the message as sent, dot-stuffing undone, without the final
 * CRLF. A message that is not valid UTF-8 (raw 8-bit Latin-1, say) throws; read
 * it with `retrieveBytes`.
 * @param session {Session} the live session
 * @param n {int} the 1-based message number
 * @return {string} the raw message text
 * @throws {PopError} kind "pop3" on a server "-ERR" reply or a message that is not valid UTF-8
 */
export func retrieve(session as Session, n as int) as string {
    return decodeText(retrieveBytes($session, $n), "RETR");
}

/**
 * Fetch message `n` as its exact bytes (RETR): any octet, dot-stuffing undone,
 * without the final CRLF.
 * @param session {Session} the live session
 * @param n {int} the 1-based message number
 * @return {bytes} the raw message
 * @throws {PopError} kind "pop3" on a server "-ERR" reply
 */
export func retrieveBytes(session as Session, n as int) as bytes {
    sendLine($session, "RETR {$n}");
    return readMultilineBytes($session, "RETR");
}

/**
 * Return the stable unique id of every message (UIDL), as `MessageId`
 * `{number, id}` pairs in message order. Unlike the per-session message number,
 * a UIDL `id` persists across sessions, so this is the key to leave-on-server /
 * skip-seen: keep the ids you have processed, and next time retrieve only the
 * `number`s whose `id` is new.
 * @param session {Session} the live session
 * @return {list of MessageId} the unique id of each message
 * @throws {PopError} kind "pop3" on a server "-ERR" reply (or no UIDL support) or a
 *   malformed UIDL line
 */
export func uidl(session as Session) as list of MessageId {
    sendLine($session, "UIDL");
    return parseUidl(readMultiline($session, "UIDL"));
}

/**
 * Return the stable unique id of one message (UIDL n).
 * @param session {Session} the live session
 * @param n {int} the 1-based message number
 * @return {string} the message's persistent unique id
 * @throws {PopError} kind "pop3" on a server "-ERR" reply, or a reply that is not
 *   "+OK <n> <uid>" for this `n`
 */
export func uidlOne(session as Session, n as int) as string {
    def line as string init command($session, "UIDL {$n}");
    expectOK($line, "UIDL");
    return parseUidlOne($line, $n);
}

# parseUidlOne reads "+OK <n> <uid>" (a UIDL id is printable ASCII with no
# spaces, RFC 1939); another form, or another message's number, throws.
func parseUidlOne(line as string, n as int) {
    if (not strings.startsWith($line, "+OK ")) {
        throw malformed("UIDL", $line);
    }
    def m as regex.Match init regex.find(UIDL_LINE, $line[4..]);
    if ($m.start < 0 or convert.toInt($m.groups[0]) != $n) {
        throw malformed("UIDL", $line);
    }
    return $m.groups[1];
}

/**
 * Preview message `n`: its full headers plus the first `lines` body lines (TOP).
 * `lines` = 0 fetches headers only - a cheap way to read Subject / From / Date
 * (parse the result with `mime.parse`) and decide whether to `retrieve` the whole
 * body. TOP is widely but not universally supported (a server lacking it answers
 * "-ERR").
 * @param session {Session} the live session
 * @param n {int} the 1-based message number
 * @param lines {int} how many leading body lines to include (0 = headers only)
 * @return {string} the header block plus the requested body lines
 * @throws {PopError} kind "pop3" on a server "-ERR" reply (or no TOP support), or a
 *   response that is not valid UTF-8
 */
export func top(session as Session, n as int, lines as int) as string {
    return decodeText(topBytes($session, $n, $lines), "TOP");
}

/**
 * `top` as exact bytes: any octet, dot-stuffing undone.
 * @param session {Session} the live session
 * @param n {int} the 1-based message number
 * @param lines {int} how many leading body lines to include (0 = headers only)
 * @return {bytes} the header block plus the requested body lines
 * @throws {PopError} kind "pop3" on a server "-ERR" reply (or no TOP support)
 */
export func topBytes(session as Session, n as int, lines as int) as bytes {
    sendLine($session, "TOP {$n} {$lines}");
    return readMultilineBytes($session, "TOP");
}

/**
 * Unmark every message marked for deletion this session (RSET), so a QUIT after
 * it deletes nothing. Use it to abort a batch of `deleteMessage` calls before
 * committing.
 * @param session {Session} the live session
 * @throws {PopError} kind "pop3" on a server "-ERR" reply
 */
export func reset(session as Session) as null {
    expectOK(command($session, "RSET"), "RSET");
    return;
}

/**
 * Do nothing but keep the connection alive (NOOP) - the server resets its idle
 * timer and replies "+OK". Useful between long pauses in a session.
 * @param session {Session} the live session
 * @throws {PopError} kind "pop3" on a server "-ERR" reply
 */
export func noop(session as Session) as null {
    expectOK(command($session, "NOOP"), "NOOP");
    return;
}

/**
 * Mark message `n` for deletion (DELE); it is removed at QUIT.
 * @param session {Session} the live session
 * @param n {int} the 1-based message number
 * @throws {PopError} kind "pop3" on a server "-ERR" reply
 */
export func deleteMessage(session as Session, n as int) as null {
    expectOK(command($session, "DELE {$n}"), "DELE");
}

/**
 * End the session (committing any deletions) and close the connection. On a
 * session that is closed (by an earlier `quit`, or by a failed call) it does
 * nothing.
 * @param session {Session} the live session
 * @throws {PopError} kind "pop3" on a server "-ERR" reply: messages marked for deletion may not
 *   have been removed (RFC 1939 6); the connection is closed all the same
 */
export func quit(session as Session) as null {
    if (not isOpen($session.conn)) {
        return;
    }
    # The socket is shut even when the QUIT dialogue throws (a dead server
    # must not leak the fd).
    defer net.close($session.conn);
    expectOK(command($session, "QUIT"), "QUIT");
}

/**
 * Connect, retrieve every message (without deleting), and quit. A message that
 * is not valid UTF-8 throws; `fetchAllBytes` takes every one.
 * @param opts {Options} the connection settings
 * @return {list of string} every message as a raw string, in message order
 * @throws {PopError} kind "pop3" on a server "-ERR" reply or a message that is not valid UTF-8 (the
 *   connection is closed); a failed QUIT after the last message does not discard the result
 * @throws {Error} kind "limit" when the messages together pass `maxTotalBytes`, or the server
 *   reports more than 1,000,000 of them
 */
export func fetchAll(opts as Options) as list of string {
    def session as Session init connect($opts);
    # A STAT / RETR failure must not leak the socket.
    errdefer net.close($session.conn);
    def msgs as list of string init [];
    def total as int init 0;
    def waiting as int init count($session);
    capMessages($waiting);
    for (def i in 0..$waiting) {
        def raw as bytes init retrieveBytes($session, $i + 1);
        $total = addTotal($total, len($raw), $opts);
        $msgs[] = decodeText($raw, "RETR");
    }
    goodbye($session);
    return $msgs;
}

/**
 * Like `fetchAll`, but returns every message as its exact bytes, whatever its
 * charset, e.g. for `mime.parseBytes`.
 * @param opts {Options} the connection settings
 * @return {list of bytes} every raw message, in message order
 * @throws {PopError} kind "pop3" on a server "-ERR" reply (the connection is closed); a failed QUIT
 *   after the last message does not discard the result
 * @throws {Error} kind "limit" when the messages together pass `maxTotalBytes`, or the server
 *   reports more than 1,000,000 of them
 */
export func fetchAllBytes(opts as Options) as list of bytes {
    def session as Session init connect($opts);
    errdefer net.close($session.conn);
    def msgs as list of bytes init [];
    def total as int init 0;
    def waiting as int init count($session);
    capMessages($waiting);
    for (def i in 0..$waiting) {
        def raw as bytes init retrieveBytes($session, $i + 1);
        $total = addTotal($total, len($raw), $opts);
        $msgs[] = $raw;
    }
    goodbye($session);
    return $msgs;
}

# addTotal adds one message's size to fetchAll's total, up to the cap.
func addTotal(total as int, size as int, opts as Options) as int {
    def cap as int init byteCap($opts.maxTotalBytes, MAX_TOTAL_BYTES);
    if ($size > $cap - $total) {
        throw Error{
            kind: "limit",
            message: "pop: the messages of the mailbox together exceed the {$cap}-byte limit"
        };
    }
    return $total + $size;
}

# goodbye quits after a complete fetch: the messages are there and none is
# marked for deletion, so a server that fails the QUIT does not lose them.
func goodbye(session as Session) as null {
    try {
        quit($session);
    } catch (e) {
        if ($e.kind == "cancelled") {
            throw $e;
        }
    }
    return;
}
