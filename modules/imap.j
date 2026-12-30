# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * An IMAP4rev1 client (RFC 3501): tagged commands and untagged "*"
 * responses over the `net` system library, with plaintext / implicit TLS /
 * STARTTLS and auth by LOGIN, XOAUTH2, CRAM-MD5, or SCRAM-SHA-1 / SCRAM-SHA-256.
 * A practical subset covering both reading and basic folder management, not the
 * full protocol: SELECT a folder, SEARCH it (filtered), FETCH whole messages or
 * named headers, and manage messages - STORE flags, COPY, CREATE a folder,
 * mark + EXPUNGE (so, delete and move). It is not read-only.
 * Retrieved messages come back as strings for the `mime` module to parse. Uses
 * `net`, so it needs the default `jennifer` binary. A session is stateful:
 * `connect`, `selectFolder`, `search` / `fetch` / `fetchHeaders`, optional
 * `addFlags` / `expunge`, `logout`. A "NO" / "BAD" completion throws a catchable
 * `imap.ImapError` (kind "imap") with the `status`, the RFC 5530 `responseCode`
 * (`AUTHENTICATIONFAILED`, `TRYCREATE`, `OVERQUOTA`, ...) and the server's `text`;
 * so does a reply the module cannot read (a FETCH that names no such UID, a
 * SELECT without its EXISTS count, a malformed LIST / STATUS / SEARCH line). A
 * peer that closes mid-dialogue is kind "closed". One fixed command tag is used,
 * which is safe for this synchronous client (one command in flight at a time).
 * Message literals (`{N}`) are framed over bytes by their byte count, so a
 * multi-byte UTF-8 body is read byte-exact; `fetchBytes` returns any body (8-bit
 * charsets included) as raw bytes. Authentication over `transport.Security.None`
 * is refused unless `allowInsecureAuth` is set.
 * @module imap
 * @example
 * use io;
 * import "imap.j" as imap;
 * import "mime.j" as mime;
 * import "transport.j" as transport;
 * def opts as imap.Options init imap.Options{host: "mail.example.com",
 *     port: 993, security: transport.Security.Tls, user: "me", pass: "secret"};
 * for (def raw in imap.fetchAll($opts, "INBOX")) {
 *     def msg as mime.Part init mime.parse($raw);
 *     io.printf("subject: %s\n", mime.headerValue($msg, "Subject"));
 * }
 */
use encoding;
use net;
use strings;
use convert;
use regex;
use binary;
use time;
use channel;
use math;
use lists;
use maps;
import "./sasl.j" as sasl;
import "./idna.j" as idna;
import "./mime.j" as mime;
import "./transport.j" as transport;
include "mail_shared.inc.j";
include "server_text.inc.j";

/**
 * The parameters for opening an IMAP session.
 * @field host {string} the server's host name or IP address (an IPv6 one bare or in brackets)
 * @field port {int} the server port, 1-65535 (e.g. 993 for implicit TLS); no default
 * @field security {transport.Security} the transport: `transport.Security.None` (plaintext) /
 *   `.Tls` (implicit) / `.Starttls`
 * @field user {string} the login username
 * @field pass {string} the login password, or the OAuth2 access token when auth is "xoauth2"
 * @field auth {string} the auth mechanism: "login" (the default), "auto" (probe CAPABILITY and
 *   pick the strongest SCRAM mechanism, else LOGIN), "xoauth2", "cram" (CRAM-MD5),
 *   "scram-sha-1", or "scram-sha-256"; any other value (also "") is refused
 * @field allowInsecureAuth {bool} authenticate over an unencrypted
 *   (`transport.Security.None`) connection (default false - refused, whatever the mechanism; a
 *   loopback host needs no opt-in)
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
    auth as string init "login",
    allowInsecureAuth as bool,
    timeoutMs as int init 0,
    maxBytes as int init 0,
    maxTotalBytes as int init 0
};

/**
 * An open IMAP session.
 * @field conn {net.Conn} the underlying connection
 * @field rx {channel of bytes} the bytes read past the last line or response, shared by every copy
 *   of the session (internal)
 * @field timeoutMs {int} `Options.timeoutMs` of the session (0 = the default)
 * @field maxBytes {int} `Options.maxBytes` of the session (0 = the default)
 */
export def struct Session {
    conn as net.Conn,
    rx as channel of bytes,
    timeoutMs as int init 0,
    maxBytes as int init 0
};

# The single command tag. Distinctive so it never collides with response data.
def const TAG as string init "JEN";

# --- pure protocol helpers (private, unit-tested) ------------------

# rejectControl throws if s contains a control byte. RFC 3501's QUOTED-CHAR
# excludes CR and LF, so a value carrying them cannot be sent as a quoted string
# at all - unchecked it splits the command line and injects IMAP commands.
# A single RE2 character-class scan replaces a per-rune loop (one call, no char
# list), and it runs on every command, so this is on the command hot path.
func rejectControl(s as string, what as string) {
    if (regex.matches('[\x00-\x1f\x7f]', $s)) {
        throw imapError($what + " contains a control character (IMAP command injection)");
    }
    return;
}

# quoteArg wraps an argument as an IMAP quoted string, escaping `\` and `"`.
# Control characters and non-ASCII text (which a quoted string cannot
# represent, RFC 3501 9 QUOTED-CHAR) are rejected first: a mailbox name goes
# through `mailbox` (modified UTF-7), a search value through `searchArg` (a
# literal).
func quoteArg(s as string) {
    rejectControl($s, "IMAP argument");
    if (not idna.isAscii($s)) {
        throw imapError("imap: a quoted IMAP argument must be ASCII: " + $s);
    }
    def esc as string init strings.replace($s, "\\", "\\\\");
    $esc = strings.replace($esc, "\"", "\\\"");
    return "\"" + $esc + "\"";
}

# --- modified UTF-7 mailbox names (RFC 3501 5.1.3) ---------------------

# mutf7Segment encodes a run of characters that are not printable ASCII as
# `&` + modified base64 of their UTF-16BE form + `-`.
func mutf7Segment(run as list of string) {
    def b64 as string init encoding.toText(
        "base64",
        encoding.encode("utf-16be", strings.join($run, "")));
    $b64 = strings.replace(strings.replace($b64, "=", ""), "/", ",");
    return "&" + $b64 + "-";
}

# encodeMailbox encodes a mailbox name in modified UTF-7: printable ASCII but
# `&` stands for itself, `&` is `&-`, anything else is a base64 segment.
func encodeMailbox(name as string) {
    rejectControl($name, "mailbox name");
    if (idna.isAscii($name) and not strings.contains($name, "&")) {
        return $name;
    }
    def out as list of string init [];
    def run as list of string init [];
    for (def c in strings.chars($name)) {
        def cp as int init convert.toCodepoint($c);
        if ($cp >= 32 and $cp <= 126) {
            if (len($run) > 0) {
                $out[] = mutf7Segment($run);
                $run = [];
            }
            if ($c == "&") {
                $out[] = "&-";
            } else {
                $out[] = $c;
            }
        } else {
            $run[] = $c;
        }
    }
    if (len($run) > 0) {
        $out[] = mutf7Segment($run);
    }
    return strings.join($out, "");
}

# decodeMailbox decodes a modified UTF-7 mailbox name from the server. A name
# that is not modified UTF-7 (a raw 8-bit character, an unterminated or
# non-canonical segment, a segment holding printable ASCII) throws.
func decodeMailbox(name as string) {
    if (not regex.matches('^[\x20-\x7e]*$', $name)) {
        throw imapError("imap: mailbox name is not modified UTF-7: " + $name);
    }
    if (not strings.contains($name, "&")) {
        return $name;
    }
    def out as list of string init [];
    def pos as int init 0;
    while ($pos < len($name)) {
        def amp as int init strings.indexOf($name, "&", $pos);
        if ($amp < 0) {
            $out[] = $name[$pos..];
            break;
        }
        $out[] = $name[$pos..$amp];
        def dash as int init strings.indexOf($name, "-", $amp);
        if ($dash < 0) {
            throw imapError("imap: mailbox name has an unterminated & segment: " + $name);
        }
        if ($dash == $amp + 1) {
            $out[] = "&";
        } else {
            $out[] = decodeMutf7Segment($name[$amp..$dash + 1], $name);
        }
        $pos = $dash + 1;
    }
    return strings.join($out, "");
}

# decodeMutf7Segment decodes one `&...-` segment; it must be the canonical
# encoding of characters that are not printable ASCII.
func decodeMutf7Segment(seg as string, name as string) {
    def b64 as string init strings.replace($seg[1..len($seg) - 1], ",", "/");
    def r as int init len($b64) % 4;
    if ($r == 2) {
        $b64 = $b64 + "==";
    } elseif ($r == 3) {
        $b64 = $b64 + "=";
    }
    def text as string init "";
    try {
        $text = encoding.decode("utf-16be", encoding.fromText("base64", $b64));
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
        throw imapError("imap: mailbox name has a malformed & segment: " + $name);
    }
    if (len($text) == 0 or mutf7Segment(strings.chars($text)) != $seg or
        regex.matches('[\x20-\x7e]', $text)) {
        throw imapError("imap: mailbox name has a non-canonical & segment: " + $name);
    }
    return $text;
}

# mailbox is a mailbox name as a command argument: modified UTF-7, quoted.
func mailbox(name as string) {
    return quoteArg(encodeMailbox($name));
}

# searchArg is a SEARCH string argument: a quoted string when ASCII, else a
# synchronizing literal `{N}` CRLF + the UTF-8 bytes (the command then names
# CHARSET UTF-8). The CRLF is the only one a command line can carry, since
# every value is control-checked: commandLiterals splits on it.
func searchArg(s as string) {
    rejectControl($s, "IMAP search value");
    if (idna.isAscii($s)) {
        return quoteArg($s);
    }
    def n as int init len(encoding.encode("utf-8", $s));
    return '{' + convert.toString($n) + '}' + "\r\n" + $s;
}

# isTagged reports whether a response line is the tagged completion.
func isTagged(line as string, tag as string) {
    return strings.startsWith($line, $tag + " ");
}

# literalLength returns N when a line ends with an IMAP literal marker `{N}`,
# else -1.
func literalLength(line as string) {
    if (not strings.endsWith($line, '}')) {
        return -1;
    }
    def m as regex.Match init regex.find('\{([0-9]+)\}$', $line);
    if ($m.start < 0) {
        return -1;
    }
    # A count past 18 digits is past any response cap (and past int64): the
    # cap's kind "limit", not a convert error.
    if (len($m.groups[0]) > 18) {
        throw Error{
            kind: "limit",
            message: "imap: literal of " + $m.groups[0] + " bytes exceeds the response limit"
        };
    }
    return convert.toInt($m.groups[0]);
}

# number reads a decimal number the server sent; more than 18 digits (past
# int64) is a malformed response, an ImapError.
func number(digits as string, line as string) {
    if (len($digits) > 18) {
        throw imapError("imap: number out of range in response: " + $line);
    }
    return convert.toInt($digits);
}

# Untagged is one untagged response of a raw response: its lines joined with
# every literal left out (the `{N}` markers stay in the text), and the literals
# in order.
def struct Untagged {
    text as string,
    literals as list of bytes
};

# untaggedResponses splits a raw response into its untagged responses whose
# first line matches `wanted`, each literal framed by its byte count. A
# literal's content is never decoded, so an 8-bit body stays byte-exact; the
# lines around it must be UTF-8.
func untaggedResponses(raw as bytes, wanted as string) as list of Untagged {
    def out as list of Untagged init [];
    def text as list of string init [];
    def literals as list of bytes init [];
    def inside as bool init false;
    def keep as bool init false;
    def pos as int init 0;
    while ($pos < len($raw)) {
        def nl as int init binary.indexOf($raw, CRLF, $pos);
        if ($nl < 0) {
            break;
        }
        def line as string init decodeText($raw[$pos..$nl]);
        $pos = $nl + 2;
        if ($inside) {
            if ($keep) {
                $text[] = $line;
            }
        } elseif (strings.startsWith($line, "* ")) {
            $inside = true;
            $keep = regex.matches($wanted, $line);
            if ($keep) {
                $text = [$line];
                $literals = [];
            }
        } elseif (isContinuation($line)) {
            continue;
        }
        def n as int init literalLength($line);
        if ($n >= 0) {
            if ($n > len($raw) - $pos) {
                closedEarly();
            }
            if ($inside and $keep) {
                $literals[] = $raw[$pos..$pos + $n];
            }
            $pos = $pos + $n;
            continue;
        }
        if ($inside and $keep) {
            $out[] = Untagged{text: strings.join($text, ""), literals: $literals};
        }
        $inside = false;
    }
    return $out;
}

# The first line of an untagged FETCH / LIST response.
def const FETCH_LINE as string init '(?i)^\* [0-9]+ FETCH \(';
def const LIST_LINE as string init '(?i)^\* LIST ';

# fetchResponses returns the untagged FETCH responses of a raw response that
# carry `UID <uid>`. An unsolicited FETCH for another message (a flag change a
# second client made) is left out.
func fetchResponses(raw as bytes, uid as int) {
    def out as list of Untagged init [];
    for (def u in untaggedResponses($raw, FETCH_LINE)) {
        if (regex.matches("(?i)[( ]UID {$uid}[ )]", $u.text)) {
            $out[] = $u;
        }
    }
    return $out;
}

# noSuchUid is the error for a FETCH whose response names no message `uid`:
# the server answers OK with no FETCH for a UID that does not exist.
func noSuchUid(uid as int) {
    return imapError("imap: no message with UID {$uid} in the selected folder");
}

# fetchBody returns the body section of `uid`'s FETCH response as bytes: its
# literal, or a quoted string / NIL (an empty section). A response without one
# throws.
func fetchBody(raw as bytes, uid as int) {
    for (def u in fetchResponses($raw, $uid)) {
        if (len($u.literals) > 0) {
            return $u.literals[0];
        }
        def m as regex.Match init regex.find(
            '(?i)BODY\[[^\]]*\](<[0-9]+>)? (NIL|"((?:[^"\\]|\\.)*)")',
            $u.text);
        if ($m.start >= 0) {
            if (strings.upper($m.groups[1]) == "NIL") {
                return emptyBytes();
            }
            return encoding.encode("utf-8", unquote($m.groups[2]));
        }
    }
    throw noSuchUid($uid);
}

# unquote undoes an IMAP quoted string's `\\` and `\"` escapes (the quotes are
# already stripped).
func unquote(s as string) {
    if (not strings.contains($s, "\\")) {
        return $s;
    }
    def out as list of string init [];
    def i as int init 0;
    while ($i < len($s)) {
        def c as string init $s[$i..$i + 1];
        if ($c == "\\" and $i + 1 < len($s)) {
            $i = $i + 1;
            $c = $s[$i..$i + 1];
        }
        $out[] = $c;
        $i = $i + 1;
    }
    return strings.join($out, "");
}

# parseExists returns the message count from the untagged "* N EXISTS" line a
# SELECT response must carry.
func parseExists(response as string) {
    for (def line in strings.split($response, "\r\n")) {
        def m as regex.Match init regex.find("^\\* ([0-9]+) EXISTS", $line);
        if ($m.start >= 0) {
            return number($m.groups[0], $line);
        }
    }
    throw imapError("imap: the SELECT response has no EXISTS count");
}

# parseSearch reads the message numbers from the "* SEARCH" line a SEARCH
# response must carry (empty when nothing matched).
func parseSearch(response as string) {
    def line as string init "";
    for (def l in strings.split($response, "\r\n")) {
        if ($l == "* SEARCH" or strings.startsWith($l, "* SEARCH ")) {
            $line = $l;
            break;
        }
    }
    if (len($line) == 0) {
        throw imapError("imap: the SEARCH response has no SEARCH line");
    }
    def out as list of int init [];
    for (def tok in strings.split($line[8..], " ")) {
        if (len($tok) == 0) {
            continue;
        }
        if (not regex.matches("^[0-9]+$", $tok)) {
            throw imapError("imap: malformed SEARCH response: " + $line);
        }
        $out[] = number($tok, $line);
    }
    return $out;
}

/**
 * A failed IMAP operation. Every error of kind `"imap"` is one, so its fields
 * are safe to read once the kind matches.
 * @field kind {string} always `"imap"`
 * @field message {string} the server's completion line, or what went wrong
 * @field status {string} `"NO"` (the command failed) or `"BAD"` (the server did not accept it) for
 *   a tagged completion; "" for another failure
 * @field responseCode {string} the bracketed response code's name (RFC 5530:
 *   `AUTHENTICATIONFAILED`, `TRYCREATE`, `NONEXISTENT`, `OVERQUOTA`, `UNAVAILABLE`, ...), "" when
 *   none
 * @field text {string} the server's human-readable text after the code, "" for another failure
 * @example
 * try {
 *     $s = imap.connect($opts);
 * } catch (e) {
 *     if ($e.kind == "imap" and $e.responseCode == "AUTHENTICATIONFAILED") {
 *         io.printf("wrong user name or password\n");
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct ImapError {
    kind as string,
    message as string,
    status as string,
    responseCode as string,
    text as string
};

# imapError is the ImapError of a failure that is no tagged completion. The
# message may quote the server, so it is made plain.
func imapError(message as string) {
    return ImapError{
        kind: "imap",
        message: plain($message, SERVER_TEXT_MAX),
        status: "",
        responseCode: "",
        text: ""
    };
}

# completionError reads a tagged NO / BAD completion (`TAG NO [CODE args] text`)
# into an ImapError.
func completionError(line as string, tag as string) {
    def rest as string init strings.trim($line[len($tag) + 1..]);
    def m as regex.Match init regex.find(
        '^(NO|BAD)\b\s*(\[([A-Za-z0-9.-]+)[^\]]*\])?\s*(.*)$',
        $rest);
    def err as ImapError init imapError(strings.trim($line));
    if ($m.start >= 0) {
        $err.status = $m.groups[0];
        $err.responseCode = strings.upper($m.groups[2]);
        $err.text = $m.groups[3];
    }
    return $err;
}

# expectTaggedOK throws unless a tagged completion line reports "OK".
func expectTaggedOK(line as string, tag as string) {
    def rest as string init $line[len($tag) + 1..];
    if (not strings.startsWith($rest, "OK")) {
        throw completionError($line, $tag);
    }
}

# --- net dialogue (private) ----------------------------------------

# refuseOption throws the error for an option the module cannot use.
func refuseOption(message as string) as null {
    throw imapError("imap: " + $message);
}

# CRLF is the IMAP line terminator, as bytes for the framing scans.
def const CRLF as bytes init encoding.encode("utf-8", "\r\n");

# MAX_RESPONSE_BYTES caps a single accumulated response. A literal's `{N}` byte
# count is attacker-declarable, and a malicious / compromised server could also
# stream untagged lines that never reach the tagged completion; either grows the
# read buffer without bound, so crossing the limit fails with a catchable error.
def const MAX_RESPONSE_BYTES as int init 67108864;

# MAX_TOTAL_BYTES is the default cap on what fetchAll collects.
def const MAX_TOTAL_BYTES as int init 268435456;

# MAX_LITERALS caps the literals of one response: an empty one costs the server
# 5 bytes, and reading it far more. A LIST has at most one per folder.
def const MAX_LITERALS as int init 50000;

# MAX_LINES caps the lines of one response: a short one costs the server 5 bytes,
# and handling it far more. An EXPUNGE has one per message it removes.
def const MAX_LINES as int init 1000000;

# capCount throws when a response has more than `most` lines or literals.
func capCount(n as int, most as int, what as string) as null {
    if ($n > $most) {
        throw Error{kind: "limit", message: "imap: response has more than {$most} {$what}"};
    }
    return;
}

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
        throw Error{kind: "limit", message: "imap: response exceeds the {$cap}-byte limit"};
    }
    return;
}

# --- the per-session read buffer -----------------------------------
# One socket read can return more than the line or response asked for: a push
# behind the "+ idling" continuation, a tagged completion behind the last
# untagged line. Those bytes belong to the next read, so they stay in the
# session. A Session is a value, copied on every call, so they cannot sit in a
# plain field: `rx` is a 1-slot channel every copy shares. A reader takes the
# buffer out, consumes from its front, and puts the rest back on every exit (a
# throw too); while it holds the buffer, any other reader of the session waits.
#
# IMAP literals (`{N}`) carry N raw bytes of arbitrary message content, so the
# reader frames over bytes with a forward cursor: it never re-slices the buffer
# per line (which would be O(N^2) in the response size) and never decodes a
# partial chunk to a string (which would split a multi-byte sequence).

func emptyBytes() {
    def e as bytes;
    return $e;
}

# byteSlice returns buf[start:end] as a fresh bytes value.
func byteSlice(buf as bytes, start as int, end as int) {
    return $buf[$start..$end];
}

# READ_CHUNK is the most bytes one socket read asks for.
def const READ_CHUNK as int init 4096;

# newSession wraps an open connection with an empty read buffer.
func newSession(conn as net.Conn) {
    def rx as channel of bytes init channel.make(1);
    channel.send($rx, emptyBytes());
    return Session{conn: $conn, rx: $rx};
}

# optionSession is newSession with the timeout and the cap of the options.
func optionSession(conn as net.Conn, opts as Options) {
    def session as Session init newSession($conn);
    $session.timeoutMs = $opts.timeoutMs;
    $session.maxBytes = $opts.maxBytes;
    return $session;
}

# decodeText decodes response text (never a literal's content) as UTF-8.
func decodeText(b as bytes) {
    try {
        return encoding.decode("utf-8", $b);
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
        throw imapError("imap: the server sent a response line that is not valid UTF-8");
    }
}

# readChunk reads the next bytes from the socket. A closed peer throws kind
# "closed", or with `eofOk` returns empty bytes. With `gap` the caller armed the
# deadline, and reaching it returns empty bytes (an idle gap is a value, not a
# throw); without it the per-read timeout is re-armed and reaching it throws
# kind "timeout".
func readChunk(session as Session, gap as bool, eofOk as bool) {
    if (not $gap) {
        net.setReadDeadline($session.conn, waitMs($session.timeoutMs));
    }
    def chunk as bytes;
    try {
        $chunk = net.readBytes($session.conn, READ_CHUNK);
    } catch (e) {
        if ($gap and $e.kind == "timeout") {
            return emptyBytes();
        }
        if ($eofOk and $e.kind == "closed") {
            return emptyBytes();
        }
        throw $e;
    }
    if (len($chunk) == 0 and not $eofOk) {
        closedEarly();
    }
    return $chunk;
}

# Split is a response cut from the front of the session buffer: its raw bytes,
# the bytes after it, and its tagged completion line ("" when the peer closed
# first, which only LOGOUT accepts).
def struct Split {
    raw as bytes,
    rest as bytes,
    line as string
};

# readResponse accumulates a full IMAP response - untagged lines, literals read
# by their byte count, then the tagged completion - and returns it as raw bytes;
# a NO / BAD completion throws. Bytes after the completion stay in the session
# buffer, so a NO leaves the session usable. A connection that closes before the
# tagged completion throws kind "closed" (a message cut off mid-literal must not
# pass for a whole one), unless `eofOk` - LOGOUT, where a server may close right
# after its BYE. After any other failure (a timeout, a cap, a malformed line, a
# cancelled task) the rest of the reply is still to come, and its bytes may be
# a message its sender wrote, so the connection is closed: the next call throws
# "closed" instead of reading them as its own reply.
func readResponse(session as Session, tag as string, eofOk as bool) {
    def buf as bytes init channel.recv($session.rx);
    def r as Split;
    try {
        $r = scanResponse($session, $buf, $tag, $eofOk);
    } catch (e) {
        dropConn($session.conn);
        channel.send($session.rx, emptyBytes());
        throw $e;
    }
    channel.send($session.rx, $r.rest);
    if (len($r.line) > 0) {
        expectTaggedOK($r.line, $tag);
    }
    return $r.raw;
}

# Pending is what readToLineEnd read. `ended` reports a read that gave no data,
# `cancelled` that the task was cancelled while it waited for a push.
def struct Pending {
    data as bytes,
    ended as bool,
    cancelled as bool
};

# readToLineEnd reads after the unconsumed bytes `start` until a chunk completes
# a CRLF, and returns `start` and what it read. A read without data (a closed
# peer with `eofOk`, a gap or a cancelled task with `gap`) ends it early.
# `before` is the size already accumulated in the response, for the cap.
func readToLineEnd(
    session as Session,
    start as bytes,
    gap as bool,
    eofOk as bool,
    before as int) as Pending {
    def data as bytes init $start;
    while (true) {
        def chunk as bytes;
        def cancelled as bool init false;
        try {
            $chunk = readChunk($session, $gap, $eofOk);
        } catch (e) {
            if (not $gap or $e.kind != "cancelled") {
                throw $e;
            }
            $cancelled = true;
        }
        if (len($chunk) == 0) {
            return Pending{data: $data, ended: true, cancelled: $cancelled};
        }
        # a CRLF may straddle the read boundary
        def scanFrom as int init math.max(len($data) - 1, 0);
        $data = binary.concat($data, $chunk);
        capResponse($session, $before + len($data));
        if (binary.indexOf($data, CRLF, $scanFrom) >= 0) {
            return Pending{data: $data, ended: false, cancelled: false};
        }
    }
}

# scanResponse is readResponse's reader, starting from the buffered bytes `buf`.
# `cur` holds the bytes not yet consumed from `pos` on; consumed bytes move to
# `done` before new data is added, so every byte is copied a bounded number of
# times.
func scanResponse(session as Session, buf as bytes, tag as string, eofOk as bool) {
    def done as list of bytes init [];
    def total as int init 0;
    def literals as int init 0;
    def lines as int init 0;
    def cur as bytes init $buf;
    def pos as int init 0;
    def scanFrom as int init 0;
    while (true) {
        def nl as int init binary.indexOf($cur, CRLF, $scanFrom);
        if ($nl < 0) {
            # Move the consumed bytes out, then read until a line ends.
            if ($pos > 0) {
                $done[] = $cur[0..$pos];
                $total = $total + $pos;
                $cur = $cur[$pos..];
                $pos = 0;
            }
            def got as Pending init readToLineEnd($session, $cur, false, $eofOk, $total);
            if ($got.ended) {
                return Split{raw: binary.join($done), rest: emptyBytes(), line: ""};
            }
            $scanFrom = math.max(len($cur) - 1, 0); # a CRLF may straddle
            $cur = $got.data;
            continue;
        }
        def line as string init decodeText($cur[$pos..$nl]);
        $lines = $lines + 1;
        capCount($lines, MAX_LINES, "lines");
        $pos = $nl + 2;
        $scanFrom = $pos;
        # An unexpected `+ ...` continuation (e.g. a SASL error mid-AUTHENTICATE)
        # would otherwise read as an untagged line and the loop would block until
        # timeout. Answer with an empty line so the server sends its tagged NO.
        if (isContinuation($line)) {
            writeAll($session, CRLF);
            continue;
        }
        if (isTagged($line, $tag)) {
            $done[] = $cur[0..$pos];
            return Split{raw: binary.join($done), rest: $cur[$pos..], line: $line};
        }
        def litlen as int init literalLength($line);
        if ($litlen < 0) {
            continue;
        }
        # Reject an oversized declared literal before allocating for it: a
        # malicious server's `{2000000000}` must fail catchably, not force a huge
        # net.readN allocation. A literal is exactly `litlen` bytes, read in one
        # Go call; bytes already in the buffer count toward it. A peer closing
        # mid-literal is net's kind "closed", passed on.
        capResponse($session, $litlen);
        $literals = $literals + 1;
        capCount($literals, MAX_LITERALS, "literals");
        def need as int init $litlen - (len($cur) - $pos);
        if ($need > 0) {
            $done[] = $cur;
            $total = $total + len($cur);
            $done[] = readExact($session, $need);
            $total = $total + $need;
            capResponse($session, $total);
            $cur = emptyBytes();
            $pos = 0;
        } else {
            $pos = $pos + $litlen;
        }
        $scanFrom = $pos;
    }
    return Split{raw: emptyBytes(), rest: emptyBytes(), line: ""};
}

# closedEarly throws the error for a connection closed before the server's
# reply was complete: the generic kind "closed", not an ImapError.
func closedEarly() {
    throw Error{kind: "closed", message: "imap: connection closed before the command completed"};
}

# commandLiterals sends a tagged command whose arguments may hold synchronizing
# literals (`{N}` CRLF + N bytes, from searchArg) and returns the full response
# as text. Each line but the last ends in a literal's `{N}`: it is sent, the
# server's `+` continuation awaited (a tagged NO / BAD instead throws), and
# the next line, which starts with the literal's bytes, follows.
func commandLiterals(session as Session, line as string) {
    if (not strings.contains($line, "\r\n")) {
        return command($session, $line);
    }
    def pieces as list of string init strings.split($line, "\r\n");
    def i as int init 0;
    while ($i < len($pieces) - 1) {
        def piece as string init $pieces[$i];
        rejectControl($piece, "command");
        if ($i == 0) {
            $piece = TAG + " " + $piece;
        }
        writeLine($session, $piece);
        def cont as string init readStep($session, "a command literal");
        if (not isContinuation($cont)) {
            expectTaggedOK($cont, TAG);
            throw imapError("imap: the command completed before its literal was sent: " + $cont);
        }
        $i = $i + 1;
    }
    def last as string init $pieces[len($pieces) - 1];
    rejectControl($last, "command");
    writeLine($session, $last);
    return decodeText(readResponse($session, TAG, false));
}

# command sends a tagged command and returns the full response as text.
func command(session as Session, line as string) {
    return decodeText(commandRaw($session, $line));
}

# commandRaw sends a tagged command and returns the full response as raw bytes
# (for a FETCH, whose literals may hold any bytes).
func commandRaw(session as Session, line as string) {
    # Reject a control character in the whole command line at this single choke
    # point (every command passes through here), so a caller-supplied argument
    # interpolated raw - a folder name, a FETCH field list, a STORE flag list -
    # cannot inject a CR/LF and smuggle a second command. Quoted args are
    # additionally control-checked before quoting; this is the backstop.
    rejectControl($line, "command");
    writeAll($session, encoding.encode("utf-8", TAG + " " + $line + "\r\n"));
    return readResponse($session, TAG, strings.upper($line) == "LOGOUT");
}

# LineRead is one line from readLineFrom; `gap` reports that the caller's
# deadline passed first, `cancelled` that the task was cancelled (the line is
# then "").
def struct LineRead {
    line as string,
    gap as bool,
    rest as bytes,
    cancelled as bool
};

# readLineFrom reads one CRLF-terminated line (no literal handling) and leaves
# the bytes after it in the session buffer. With `gap`, the caller has armed the
# read deadline and reaching it returns a gap, the partial line kept for the next
# read, as it is when the task is cancelled (a push loop is ended that way, and
# the session goes on with `done`); without it every read re-arms the timeout and
# reaching it throws. After any other failure the stream is out of step, so the
# connection is closed.
func readLineFrom(session as Session, gap as bool) {
    def buf as bytes init channel.recv($session.rx);
    def r as LineRead;
    try {
        $r = scanLine($session, $buf, $gap);
    } catch (e) {
        dropConn($session.conn);
        channel.send($session.rx, emptyBytes());
        throw $e;
    }
    channel.send($session.rx, $r.rest);
    if ($r.cancelled) {
        throw Error{
            kind: "cancelled",
            message: "imap: the task was cancelled while it waited for a notification"
        };
    }
    return $r;
}

# scanLine is readLineFrom's reader, starting from the buffered bytes `buf`.
func scanLine(session as Session, buf as bytes, gap as bool) {
    def scanFrom as int init 0;
    while (true) {
        def nl as int init binary.indexOf($buf, CRLF, $scanFrom);
        if ($nl >= 0) {
            return LineRead{
                line: decodeText(byteSlice($buf, 0, $nl)),
                gap: false,
                rest: byteSlice($buf, $nl + 2, len($buf)),
                cancelled: false
            };
        }
        def got as Pending init readToLineEnd($session, $buf, $gap, false, 0);
        if ($got.ended) {
            return LineRead{line: "", gap: true, rest: $got.data, cancelled: $got.cancelled};
        }
        $scanFrom = math.max(len($buf) - 1, 0);
        $buf = $got.data;
    }
    return LineRead{line: "", gap: true, rest: $buf, cancelled: false};
}

# readExact reads exactly `n` bytes in one native call; the timeout is an idle
# one, re-armed per underlying read, so it bounds a stall rather than the whole
# literal.
func readExact(session as Session, n as int) {
    net.setReadDeadline($session.conn, 0);
    net.setIdleTimeout($session.conn, waitMs($session.timeoutMs));
    defer net.setIdleTimeout($session.conn, 0);
    return net.readN($session.conn, $n);
}

# readLine reads one CRLF-terminated line: the greeting, a SASL step, the APPEND
# and IDLE continuations.
func readLine(session as Session) {
    return readLineFrom($session, false).line;
}

# skipLiteral consumes the literal that follows `line`, a line read by
# readLineFrom, and returns its size (-1 for none). `seen` is the size already
# read, for the cap. A failure closes the connection, as in readLineFrom.
func skipLiteral(session as Session, line as string, seen as int) as int {
    def rest as bytes;
    def n as int init -1;
    def buf as bytes init channel.recv($session.rx);
    try {
        $n = literalLength($line);
        capResponse($session, $seen + len($line) + 2 + math.max($n, 0));
        if ($n > len($buf)) {
            readExact($session, $n - len($buf));
        } else {
            $rest = byteSlice($buf, math.max($n, 0), len($buf));
        }
    } catch (e) {
        dropConn($session.conn);
        channel.send($session.rx, emptyBytes());
        throw $e;
    }
    channel.send($session.rx, $rest);
    return $n;
}

# unshiftLines puts lines back in front of the session buffer, so the next read
# returns them first.
func unshiftLines(session as Session, lines as list of string) {
    def front as bytes init encoding.encode("utf-8", strings.join($lines, "\r\n") + "\r\n");
    channel.send($session.rx, binary.concat($front, channel.recv($session.rx)));
    return;
}

# readStep reads the server's answer to a command that waits for a "+"
# continuation (AUTHENTICATE steps, APPEND): the continuation or the tagged
# completion. Untagged lines in between (a CAPABILITY or EXISTS update) are
# skipped, with their literals; anything else is a protocol error.
func readStep(session as Session, what as string) {
    def seen as int init 0;
    while (true) {
        def line as string init readLine($session);
        if (isContinuation($line) or isTagged($line, TAG)) {
            return $line;
        }
        if (not strings.startsWith($line, "* ")) {
            dropConn($session.conn);
            throw imapError("imap: unexpected line during " + $what + ": " + strings.trim($line));
        }
        def n as int init skipLiteral($session, $line, $seen);
        $seen = $seen + len($line) + 2 + math.max($n, 0);
    }
    return "";
}

# readGreeting consumes the untagged "* OK" server greeting.
func readGreeting(session as Session) {
    def line as string init readLine($session);
    if (not strings.startsWith($line, "* OK")) {
        def msg as string init "greeting: " + strings.trim($line);
        throw imapError($msg);
    }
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
 * Open a session: greeting, optional STARTTLS, then LOGIN (or the `auth`
 * mechanism). Over `transport.Security.None` authentication is refused unless
 * the host is a loopback one or `allowInsecureAuth` is set.
 * @param opts {Options} the connection and auth parameters
 * @return {Session} the open session
 * @throws {ImapError} on an unknown `auth`, a `port` outside 1-65535, an empty or malformed `host`,
 *   a negative `timeoutMs`, `maxBytes` or `maxTotalBytes` (all before connecting), a
 *   bad greeting, a "NO" / "BAD" login completion, authentication over an unencrypted connection
 *   without `allowInsecureAuth`, bytes the server sent after its STARTTLS reply, or a SCRAM tagged
 *   OK that skips the server-final (its signature was then never verified; kind "imap")
 */
export func connect(opts as Options) as Session {
    if (not lists.contains(AUTH_MECHS, $opts.auth)) {
        throw imapError("imap: unknown auth mechanism \"" + $opts.auth + "\"");
    }
    if ($opts.port < 1 or $opts.port > 65535) {
        throw imapError("imap: port must be 1-65535, got {$opts.port}");
    }
    waitMs($opts.timeoutMs);
    if ($opts.maxBytes < 0 or $opts.maxTotalBytes < 0) {
        throw imapError("imap: maxBytes and maxTotalBytes must be >= 0 (0 = the default)");
    }
    def conn as net.Conn init dial($opts);
    # A greeting / STARTTLS / auth failure must not leak the socket; on success
    # the caller owns the open connection. (The handle id survives net.startTLS.)
    errdefer net.close($conn);
    def session as Session init optionSession($conn, $opts);
    readGreeting($session);
    if ($opts.security == transport.Security.Starttls) {
        command($session, "STARTTLS");
        # Bytes after the STARTTLS reply arrived in plaintext; read later as if
        # they came over TLS they would be an injected response.
        if (len(channel.recv($session.rx)) > 0) {
            throw imapError("imap: data after the STARTTLS reply (possible injection)");
        }
        $conn = net.startTLS($conn, net.ConnectOptions{timeoutMs: $opts.timeoutMs});
        $session = optionSession($conn, $opts);
    }
    authenticate($session, $opts);
    return $session;
}

# WRITE_CHUNK is the most bytes one write sends under one deadline.
def const WRITE_CHUNK as int init 65536;

# writeAll sends `data` in WRITE_CHUNK pieces, each under a write deadline of
# the session's timeout, so a server that stops reading (a full socket buffer
# during an APPEND literal) throws kind "timeout" instead of blocking forever,
# while a slow but moving transfer runs to the end. A write that fails leaves
# the stream out of step, so the connection is closed before the error goes on.
func writeAll(session as Session, data as bytes) {
    def conn as net.Conn init $session.conn;
    def timeoutMs as int init waitMs($session.timeoutMs);
    def n as int init len($data);
    def i as int init 0;
    try {
        while ($i < $n) {
            def end as int init math.min($i + WRITE_CHUNK, $n);
            net.setWriteDeadline($conn, $timeoutMs);
            if ($i == 0 and $end == $n) {
                net.writeBytes($conn, $data);
            } else {
                net.writeBytes($conn, $data[$i..$end]);
            }
            $i = $end;
        }
    } catch (e) {
        dropConn($conn);
        if ($e.kind == "timeout") {
            throw Error{
                kind: "timeout",
                message: "imap: the server stopped reading: " + $e.message
            };
        }
        throw $e;
    }
    net.setWriteDeadline($conn, 0);
    return;
}

# writeLine sends one CRLF-terminated line.
func writeLine(session as Session, line as string) {
    writeAll($session, encoding.encode("utf-8", $line + "\r\n"));
}

# imapChallenge extracts the base64 payload from a "+ <base64>" continuation.
func imapChallenge(line as string) {
    def t as string init strings.trim($line);
    if (strings.startsWith($t, "+ ")) {
        return strings.trim($t[2..]);
    }
    return "";
}

# requirePlus throws unless the line is a "+"/"+ ..." SASL continuation: a
# tagged NO / BAD as its ImapError, anything else as a protocol error.
func requirePlus(line as string, ctx as string) {
    if (isContinuation($line)) {
        return;
    }
    if (isTagged($line, TAG)) {
        expectTaggedOK($line, TAG);
    }
    throw imapError($ctx + ": " + strings.trim($line));
}

# imapCapaMechs asks CAPABILITY and returns the mechanism names from its
# "AUTH=<mech>" capability tokens (or an empty list), so auth "auto" can pick
# the strongest.
func imapCapaMechs(session as Session) {
    def resp as string init command($session, "CAPABILITY");
    def out as list of string init [];
    for (def tk in strings.split(strings.replace($resp, "\r\n", " "), " ")) {
        def t as string init strings.trim($tk);
        if (strings.startsWith(strings.upper($t), "AUTH=")) {
            $out[] = $t[5..];
        }
    }
    return $out;
}

# The `Options.auth` values.
def const AUTH_MECHS as list of string init [
    "login",
    "auto",
    "xoauth2",
    "cram",
    "scram-sha-1",
    "scram-sha-256"
];

# authenticate runs the IMAP auth. "auto" probes CAPABILITY and picks the
# strongest SCRAM mechanism, else LOGIN; any other opts.auth forces that
# mechanism. Over a plaintext connection to another machine every one is refused
# unless allowInsecureAuth: LOGIN and XOAUTH2 send the secret itself, and what
# CRAM-MD5 and SCRAM send lets a listener test guessed passwords offline.
func authenticate(session as Session, opts as Options) {
    if (not transport.encrypted($opts.security) and not transport.isLoopback($opts.host) and
        not $opts.allowInsecureAuth) {
        throw imapError("imap: refusing to authenticate (auth \"" + $opts.auth +
            "\") over an unencrypted connection (security None); " +
            "use Tls or Starttls, or set allowInsecureAuth to force");
    }
    def mech as string init $opts.auth;
    if ($mech == "auto") {
        $mech = sasl.negotiate(imapCapaMechs($session));
        if ($mech == "") {
            $mech = "login";
        }
    }
    match ($mech) {
        when "xoauth2" {
            command($session, "AUTHENTICATE XOAUTH2 " + sasl.bearer($opts.user, $opts.pass));
            return;
        }
        when "cram" {
            writeLine($session, TAG + " AUTHENTICATE CRAM-MD5");
            def chal as string init readStep($session, "AUTHENTICATE CRAM-MD5");
            requirePlus($chal, "AUTHENTICATE CRAM-MD5");
            writeLine($session, sasl.cram($opts.user, $opts.pass, imapChallenge($chal)));
            readResponse($session, TAG, false);
            return;
        }
        when "scram-sha-1", "scram-sha-256" {
            scramAuth($session, $opts, $mech);
            return;
        }
        else {
            # A quoted string is ASCII only, and LOGIN leaves the charset of
            # a literal undefined: a non-ASCII user or password needs SASL.
            if (not idna.isAscii($opts.user) or not idna.isAscii($opts.pass)) {
                throw imapError("imap: LOGIN needs an ASCII user name and password; " +
                    "use a SCRAM auth mechanism");
            }
            command($session, "LOGIN " + quoteArg($opts.user) + " " + quoteArg($opts.pass));
        }
    }
}

# scramAuth runs the SCRAM exchange (RFC 5802) over IMAP AUTHENTICATE in the
# non-initial-response form (the server sends an empty "+" first). The server
# signature on the server-final is verified before the session is accepted; a
# tagged OK straight after the client-final skips the server-final, so the
# server never proved it knows the password (a MITM can do that): the session
# is refused.
func scramAuth(session as Session, opts as Options, mech as string) {
    def algo as string init "sha256";
    def wire as string init "SCRAM-SHA-256";
    if ($mech == "scram-sha-1") {
        $algo = "sha1";
        $wire = "SCRAM-SHA-1";
    }
    def what as string init "AUTHENTICATE " + $wire;
    def sc as sasl.Scram init sasl.scramStart($algo, $opts.user);
    writeLine($session, TAG + " " + $what);
    requirePlus(readStep($session, $what), $wire + " initial");
    writeLine($session, sasl.scramClientFirst($sc));
    def first as string init readStep($session, $what);
    requirePlus($first, $wire + " server-first");
    $sc = sasl.scramClientFinal($sc, imapChallenge($first), $opts.pass);
    writeLine($session, sasl.scramFinalToken($sc));
    def final as string init readStep($session, $what);
    if (isContinuation($final)) {
        if (not sasl.scramVerify($sc, imapChallenge($final))) {
            writeLine($session, "*");
            throw imapError($wire + ": server signature verification failed");
        }
        writeLine($session, "");
        readResponse($session, TAG, false);
        return;
    }
    expectTaggedOK($final, TAG);
    throw imapError($wire + ": server accepted without sending the server-final; " +
        "its signature was not verified, session refused");
}

/**
 * Select a folder (e.g. "INBOX") and return its message count.
 * @param session {Session} the open session
 * @param name {string} the folder name
 * @return {int} the number of messages in the folder
 * @throws {ImapError} on a "NO" / "BAD" completion or a reply without its EXISTS count (kind
 *   "imap")
 */
export func selectFolder(session as Session, name as string) as int {
    return parseExists(command($session, "SELECT " + mailbox($name)));
}

/**
 * One folder as reported by `list`.
 * @field name {string} the folder name, decoded from modified UTF-7 (RFC 3501 5.1.3)
 * @field delimiter {string} the hierarchy separator (e.g. "/" or "."), "" for a flat namespace
 * @field flags {list of string} the folder attribute flags (e.g. "\HasChildren", "\Noselect")
 */
export def struct Folder {
    name as string,
    delimiter as string,
    flags as list of string
};

# parseListLine parses one untagged "* LIST (flags) delim name" response into
# a Folder. The name is an atom, a quoted string, or a literal (`{N}`, its
# content in `literals`); a line that is none of these throws.
func parseListLine(line as string, literals as list of bytes) {
    def m as regex.Match init regex.find(
        '^\* LIST \(([^)]*)\) (NIL|"((?:[^"\\]|\\.)*)") (.+)$',
        $line);
    if ($m.start < 0) {
        throw imapError("imap: malformed LIST response: " + $line);
    }
    def flags as list of string init [];
    for (def f in strings.split(strings.trim($m.groups[0]), " ")) {
        if (len($f) > 0) {
            $flags[] = $f;
        }
    }
    def delim as string init "";
    if (not (strings.upper($m.groups[1]) == "NIL")) {
        $delim = unquote($m.groups[2]);
    }
    def name as string init $m.groups[3];
    if (regex.matches('^\{[0-9]+\}$', $name)) {
        if (len($literals) != 1) {
            throw imapError("imap: malformed LIST response: " + $line);
        }
        $name = decodeText($literals[0]);
    } elseif (strings.startsWith($name, "\"")) {
        if (not regex.matches('^"(?:[^"\\]|\\.)*"$', $name)) {
            throw imapError("imap: malformed LIST response: " + $line);
        }
        $name = unquote($name[1..len($name) - 1]);
    } elseif (strings.contains($name, " ")) {
        throw imapError("imap: malformed LIST response: " + $line);
    }
    return Folder{name: decodeMailbox($name), delimiter: $delim, flags: $flags};
}

# parseList collects the Folder entries from a raw LIST response.
func parseList(raw as bytes) {
    def out as list of Folder init [];
    for (def u in untaggedResponses($raw, LIST_LINE)) {
        $out[] = parseListLine($u.text, $u.literals);
    }
    return $out;
}

/**
 * List the folders matching `pattern` (the IMAP `LIST "" pattern`). Use `"*"`
 * for every folder at any depth, `"%"` for the top level only, or scope to a
 * subtree with a prefix (all of Archive is the pattern `Archive/` then `*`). The
 * reference is empty, so put any prefix in the pattern. (Named `folders`, not
 * `list`, since `list` is a reserved type keyword.)
 * @param session {Session} the open session
 * @param pattern {string} the folder pattern (`*` = any depth, `%` = one level)
 * @return {list of Folder} the matching folders (name, delimiter, flags)
 * @throws {ImapError} on a "NO" / "BAD" completion or a malformed LIST line (kind "imap")
 */
export func folders(session as Session, pattern as string) as list of Folder {
    return parseList(commandRaw($session, "LIST \"\" " + mailbox($pattern)));
}

/**
 * Folder status counts, as reported by `status`. A field the server did not
 * return stays 0.
 * @field messages {int} total messages (MESSAGES)
 * @field recent {int} messages with the `\Recent` flag (RECENT)
 * @field unseen {int} messages without `\Seen` (UNSEEN)
 * @field uidnext {int} the UID that will be assigned to the next message (UIDNEXT)
 * @field uidvalidity {int} the folder's UID-validity value (UIDVALIDITY)
 */
export def struct Status {
    messages as int,
    recent as int,
    unseen as int,
    uidnext as int,
    uidvalidity as int
};

# parseStatus reads the "* STATUS folder (KEY val KEY val ...)" line into a
# Status. The items may arrive in any order; only requested keys are set. The
# items are the trailing parenthesized group: `[^\r\n]*` stays on the STATUS line
# and (leftmost-longest) lands the capture on the last `(...)`, and `[^()]` keeps
# it to the innermost group, so a folder name containing a `(` can't be mistaken
# for the item list.
func parseStatus(resp as string) {
    def s as Status init Status{messages: 0, recent: 0, unseen: 0, uidnext: 0, uidvalidity: 0};
    def m as regex.Match init regex.find('(?mi)^\* STATUS [^\r\n]*\(([^()]*)\)', $resp);
    if ($m.start < 0) {
        throw imapError("imap: the STATUS response has no STATUS line");
    }
    def toks as list of string init [];
    for (def t in strings.split(strings.trim($m.groups[0]), " ")) {
        if (len($t) > 0) {
            $toks[] = $t;
        }
    }
    if (len($toks) % 2 != 0) {
        throw imapError("imap: malformed STATUS response: " + $m.groups[0]);
    }
    def i as int init 0;
    while ($i + 1 < len($toks)) {
        def key as string init strings.upper($toks[$i]);
        if (not regex.matches("^[0-9]+$", $toks[$i + 1])) {
            throw imapError("imap: malformed STATUS response: " + $m.groups[0]);
        }
        def val as int init number($toks[$i + 1], $m.groups[0]);
        match ($key) {
            when "MESSAGES" { $s.messages = $val; }
            when "RECENT" { $s.recent = $val; }
            when "UNSEEN" { $s.unseen = $val; }
            when "UIDNEXT" { $s.uidnext = $val; }
            when "UIDVALIDITY" { $s.uidvalidity = $val; }
        }
        $i = $i + 2;
    }
    return $s;
}

/**
 * Query a folder's counts without selecting it (`STATUS`) - message / unseen /
 * recent totals plus UIDNEXT / UIDVALIDITY. Handy for a folder badge or a "new
 * mail?" poll on a folder other than the selected one.
 * @param session {Session} the open session
 * @param folder {string} the folder name
 * @return {Status} the folder counts
 * @throws {ImapError} on a "NO" / "BAD" completion or a missing / malformed STATUS line (kind
 *   "imap")
 */
export func status(session as Session, folder as string) as Status {
    return parseStatus(command(
        $session,
        "STATUS " + mailbox($folder) + " (MESSAGES RECENT UNSEEN UIDNEXT UIDVALIDITY)"));
}

/**
 * A message-search filter. Every field is optional; a zero-value `Criteria`
 * (from `imap.criteria()`) matches all messages, so `search($s, imap.criteria())`
 * is IMAP's `SEARCH ALL`. Fields split into two groups by where they run:
 *
 * Server-side (mapped straight to one IMAP `SEARCH`, one round-trip, no bodies
 * downloaded; all conditions are ANDed): `subject` / `from` / `to` / `text` are
 * case-insensitive **substring** matches (`text` covers headers + body);
 * `since` / `before` are an inclusive-since / exclusive-before range as
 * `time.Time` values (a zero-value time - the default - ignores the bound). IMAP
 * `SEARCH` compares calendar **days** in the server's own time zone, so the
 * server is asked for a range up to two days wider, and the candidates are refined
 * to the exact instants client-side against their `INTERNALDATE`, the arrival
 * clock `SEARCH` itself uses (one FETCH per 400 candidates). `seen` / `unseen` /
 * `flagged` / `answered` filter on flags; `largerThan` / `smallerThan` filter on
 * size in bytes.
 *
 * Client-side (applied only to the messages the server-side search returns, by
 * fetching just their headers or structure - never full bodies): `subjectRegex`
 * / `fromRegex` are RE2 patterns matched against the decoded `Subject` / `From`
 * header; `hasAttachments` keeps only messages whose `BODYSTRUCTURE` shows an
 * attachment (a heuristic - it looks for an `attachment` content-disposition,
 * without downloading the body). A message whose `Subject` / `From` lines are
 * malformed matches no pattern.
 *
 * @field subject {string} `SUBJECT` substring ("" ignores it)
 * @field from {string} `FROM` substring
 * @field to {string} `TO` substring
 * @field text {string} `TEXT` substring (whole message)
 * @field since {time.Time} only messages on/after this instant (a zero time ignores it)
 * @field before {time.Time} only messages strictly before this instant (a zero time ignores it)
 * @field seen {bool} only `\Seen` messages
 * @field unseen {bool} only unseen messages
 * @field flagged {bool} only `\Flagged` messages
 * @field answered {bool} only `\Answered` messages
 * @field largerThan {int} `LARGER` than n bytes (0 ignores it, a negative throws)
 * @field smallerThan {int} `SMALLER` than n bytes (0 ignores it, a negative throws)
 * @field subjectRegex {string} RE2 pattern on the `Subject` header (client-side, "" ignores it)
 * @field fromRegex {string} RE2 pattern on the `From` header (client-side)
 * @field hasAttachments {bool} keep only messages with an attachment (client-side heuristic)
 */
export def struct Criteria {
    subject as string,
    from as string,
    to as string,
    text as string,
    since as time.Time,
    before as time.Time,
    seen as bool,
    unseen as bool,
    flagged as bool,
    answered as bool,
    largerThan as int,
    smallerThan as int,
    subjectRegex as string,
    fromRegex as string,
    hasAttachments as bool
};

/**
 * An empty `Criteria` (matches all messages). Set the fields you want to filter
 * on, then pass it to `search`.
 * @return {Criteria} a zero-value criteria
 */
export func criteria() as Criteria {
    def c as Criteria;
    return $c;
}

# timeSet reports whether a Criteria date field was set (a non-zero time.Time).
# The zero value (an unset field) is the all-zero struct - which the Unix epoch
# also happens to be, so a `since`/`before` of exactly 1970-01-01T00:00:00Z reads
# as unset (harmless: no mail predates the epoch).
func timeSet(t as time.Time) {
    def zero as time.Time;
    return not ($t == $zero);
}

# searchDay renders the UTC calendar day `days` days after an instant's as an
# IMAP date.
func searchDay(t as time.Time, days as int) {
    def day as time.Time init time.add(time.inZone($t, "UTC"), time.fromHours(24 * $days));
    return time.format($day, "%d-%b-%Y");
}

# buildSearchCommand renders the server-side fields of a Criteria into one IMAP
# SEARCH command (its conditions ANDed). Substrings go through quoteArg (control-
# checked + escaped + quoted); dates are rendered from time.Time (a controlled
# dd-Mon-yyyy, no user-supplied string); sizes are ints; flags are fixed tokens -
# so no field can inject a command. No server-side field set -> "SEARCH ALL".
func buildSearchCommand(c as Criteria) {
    def toks as list of string init [];
    if (len($c.subject) > 0) {
        $toks[] = "SUBJECT " + searchArg($c.subject);
    }
    if (len($c.from) > 0) {
        $toks[] = "FROM " + searchArg($c.from);
    }
    if (len($c.to) > 0) {
        $toks[] = "TO " + searchArg($c.to);
    }
    if (len($c.text) > 0) {
        $toks[] = "TEXT " + searchArg($c.text);
    }
    # A zero-value time.Time (the default) means the bound is unset; only a date
    # the caller actually set becomes a SINCE / BEFORE token.
    def hasSince as bool init timeSet($c.since);
    def hasBefore as bool init timeSet($c.before);
    # An inverted range (`since` strictly after `before`) matches nothing and is
    # almost always a mistake - reject it as a catchable error rather than
    # silently returning no messages. `since == before` (empty range) is allowed.
    if ($hasSince and $hasBefore and time.before($c.before, $c.since)) {
        throw imapError("imap.search: `since` must be on or before `before` (the date " +
            "range is inverted)");
    }
    # A size bound of 0 is unset; a negative one is refused, never read as unset.
    if ($c.largerThan < 0) {
        throw imapError("imap.search: `largerThan` must be 0 (unset) or a positive byte " +
            "count, got {$c.largerThan}");
    }
    if ($c.smallerThan < 0) {
        throw imapError("imap.search: `smallerThan` must be 0 (unset) or a positive byte " +
            "count, got {$c.smallerThan}");
    }
    # The server drops the time and the zone of a message's INTERNALDATE and
    # compares the day that is left, which may be the one before or after the
    # UTC day. Both bounds are so a day wider than the UTC days they fall on
    # (BEFORE, which leaves its own day out, two), and refineDates drops the
    # messages outside the exact range.
    if ($hasSince) {
        $toks[] = "SINCE " + searchDay($c.since, -1);
    }
    if ($hasBefore) {
        $toks[] = "BEFORE " + searchDay($c.before, 2);
    }
    if ($c.seen) {
        $toks[] = "SEEN";
    }
    if ($c.unseen) {
        $toks[] = "UNSEEN";
    }
    if ($c.flagged) {
        $toks[] = "FLAGGED";
    }
    if ($c.answered) {
        $toks[] = "ANSWERED";
    }
    if ($c.largerThan > 0) {
        $toks[] = "LARGER {$c.largerThan}";
    }
    if ($c.smallerThan > 0) {
        $toks[] = "SMALLER {$c.smallerThan}";
    }
    if (len($toks) == 0) {
        return "SEARCH ALL";
    }
    def joined as string init strings.join($toks, " ");
    # A non-ASCII value went out as a UTF-8 literal, which the server reads in
    # the charset the command names.
    if (strings.contains($joined, "\r\n")) {
        return "SEARCH CHARSET UTF-8 " + $joined;
    }
    return "SEARCH " + $joined;
}

# bodyStructureShowsAttachment applies the has-attachment heuristic to a raw
# BODYSTRUCTURE response: an attached part renders its disposition as the quoted
# atom "attachment". Structure metadata only, so no body was downloaded.
func bodyStructureShowsAttachment(resp as string) {
    return strings.contains(strings.lower($resp), "\"attachment\"");
}

# The whole module addresses messages by their stable UID (UID FETCH / STORE /
# COPY / MOVE / SEARCH), never by volatile sequence numbers: a UID keeps naming
# the same message across an expunge, so a captured id is safe to reuse within
# and across sessions. Sequence numbers appear only where the server emits them
# as data (the selectFolder count, IDLE EXISTS / EXPUNGE numbers), never as an
# addressing input.

# bodyStructureHasAttachment probes a message's structure (no body download).
func bodyStructureHasAttachment(session as Session, uid as int) {
    def raw as bytes init commandRaw($session, "UID FETCH {$uid} BODYSTRUCTURE");
    for (def u in fetchResponses($raw, $uid)) {
        if (regex.matches("(?i)BODYSTRUCTURE", $u.text)) {
            return bodyStructureShowsAttachment($u.text);
        }
    }
    throw noSuchUid($uid);
}

# parseInternalDate extracts and parses the INTERNALDATE from a FETCH response.
# IMAP renders it `"dd-Mon-yyyy HH:MM:SS +ZZZZ"`; a single-digit day is space-
# padded (` 5-Jan-...`), normalized here to a leading zero so the `%d` field parses.
func parseInternalDate(resp as string) {
    def m as regex.Match init regex.find("INTERNALDATE \"([^\"]*)\"", $resp);
    if ($m.start < 0) {
        throw imapError("imap.search: no INTERNALDATE in FETCH response");
    }
    def raw as string init $m.groups[0];
    if (strings.startsWith($raw, " ")) {
        $raw = "0" + $raw[1..];
    }
    try {
        return time.parse($raw, "%d-%b-%Y %H:%M:%S %z");
    } catch (e) {
        if (isSharedKind($e.kind)) {
            throw $e;
        }
        throw imapError("imap.search: malformed INTERNALDATE \"" + $raw + "\"");
    }
}

# DATE_BATCH is the most UIDs one INTERNALDATE request names, which keeps the
# command line under the 8000 octets a server must accept.
def const DATE_BATCH as int init 400;

# refineDates keeps the UIDs whose INTERNALDATE lies in the criteria's exact
# range, in their order. A message that is gone since the search has no date
# and is left out.
func refineDates(session as Session, uids as list of int, c as Criteria) {
    def inRange as map of int to bool init {};
    for (def at in lists.range(0, len($uids), DATE_BATCH)) {
        def names as list of string init [];
        for (def uid in $uids[$at..math.min($at + DATE_BATCH, len($uids))]) {
            $names[] = convert.toString($uid);
        }
        def raw as bytes init commandRaw(
            $session,
            "UID FETCH " + strings.join($names, ",") + " INTERNALDATE");
        for (def u in untaggedResponses($raw, FETCH_LINE)) {
            def m as regex.Match init regex.find(
                '(?i)^\* [0-9]+ FETCH \((?:.* )?UID ([0-9]+)[ )]',
                $u.text);
            if ($m.start < 0 or not regex.matches("(?i)INTERNALDATE", $u.text)) {
                continue;
            }
            def date as time.Time init parseInternalDate($u.text);
            $inRange[number($m.groups[0], $u.text)] = not (timeSet($c.since) and
                time.before($date, $c.since)) and
                not (timeSet($c.before) and not time.before($date, $c.before));
        }
    }
    def out as list of int init [];
    for (def uid in $uids) {
        if (maps.has($inRange, $uid) and $inRange[$uid]) {
            $out[] = $uid;
        }
    }
    return $out;
}

# headersMatch applies the subjectRegex / fromRegex criteria to one message. A
# header block mime refuses has no Subject or From to match, so one malformed
# message does not fail the whole search.
func headersMatch(session as Session, uid as int, c as Criteria) {
    def raw as bytes init headerBytes($session, $uid, "SUBJECT FROM");
    def part as mime.Part;
    try {
        $part = mime.parseBytes($raw);
    } catch (e) {
        if ($e.kind != "mime") {
            throw $e;
        }
        return false;
    }
    return (len($c.subjectRegex) == 0 or
        regex.matches($c.subjectRegex, mime.headerValue($part, "Subject"))) and
        (len($c.fromRegex) == 0 or
        regex.matches($c.fromRegex, mime.headerValue($part, "From")));
}

/**
 * Return the **UIDs** of the messages in the selected folder matching `criteria`
 * (`UID SEARCH`). A UID is stable across an expunge - it keeps addressing the
 * same message after others are removed - so the returned ids are the correct
 * input to every other verb here and the basis for "fetch only what is new since
 * last run". The server-side fields become one round-trip (no bodies); if any
 * client-side condition is set - `since` / `before`, a `subjectRegex` /
 * `fromRegex`, or `hasAttachments` - the candidates are then refined by fetching
 * just their INTERNALDATE / headers / structure. An empty
 * `imap.criteria()` returns every message (`UID SEARCH ALL`).
 * @param session {Session} the open session
 * @param criteria {Criteria} the filter (build with `imap.criteria()` + fields)
 * @return {list of int} the matching message UIDs
 * @throws {ImapError} kind "imap" on a "NO" / "BAD" completion, an inverted date
 *   range (`since` after `before`), or a control character in a substring field
 */
export func search(session as Session, criteria as Criteria) as list of int {
    def uids as list of int init parseSearch(commandLiterals(
        $session,
        "UID " + buildSearchCommand($criteria)));
    if (len($uids) > 0 and (timeSet($criteria.since) or timeSet($criteria.before))) {
        $uids = refineDates($session, $uids, $criteria);
    }
    def byHeader as bool init len($criteria.subjectRegex) > 0 or len($criteria.fromRegex) > 0;
    if (not $byHeader and not $criteria.hasAttachments) {
        return $uids;
    }
    def out as list of int init [];
    for (def uid in $uids) {
        if ($byHeader and not headersMatch($session, $uid, $criteria)) {
            continue;
        }
        if ($criteria.hasAttachments and not bodyStructureHasAttachment($session, $uid)) {
            continue;
        }
        $out[] = $uid;
    }
    return $out;
}

# bodyText decodes a fetched body section, which must be UTF-8 to be a string.
func bodyText(body as bytes, uid as int, bytesVariant as string) {
    try {
        return encoding.decode("utf-8", $body);
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
        throw imapError("imap: the body of message UID {$uid} is not valid UTF-8; use imap." +
            $bytesVariant + " for its raw bytes");
    }
}

/**
 * Retrieve a message (its full body) as a raw string for `mime.parse`, addressed
 * by its stable UID (`UID FETCH ... BODY.PEEK[]`). Get a UID from `search`. A
 * message that is not valid UTF-8 (an 8-bit body in a legacy charset) throws;
 * read it with `fetchBytes`.
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @return {string} the raw message body
 * @throws {ImapError} on a "NO" / "BAD" completion, no message with that UID, or a body that is not
 *   valid UTF-8 (kind "imap")
 */
export func fetch(session as Session, uid as int) as string {
    return bodyText(fetchBytes($session, $uid), $uid, "fetchBytes");
}

/**
 * Retrieve a message (its full body) byte-exact, whatever its charset or
 * transfer encoding (`UID FETCH ... BODY.PEEK[]`).
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @return {bytes} the raw message
 * @throws {ImapError} on a "NO" / "BAD" completion or no message with that UID (kind "imap")
 */
export func fetchBytes(session as Session, uid as int) as bytes {
    return fetchBody(commandRaw($session, "UID FETCH {$uid} BODY.PEEK[]"), $uid);
}

/**
 * Retrieve a **byte range** of a message's body (`UID FETCH ...
 * BODY.PEEK[]<offset.length>`), so a large message can be pulled in bounded
 * chunks instead of one huge literal. `offset` is the 0-based start, `length` the
 * number of octets (the server returns fewer at end-of-body). Both must be >= 0.
 * A range that is not valid UTF-8 - an 8-bit body, or a cut through a multi-byte
 * character - throws; read ranges with `fetchPartialBytes`.
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @param offset {int} the 0-based byte offset into the body
 * @param length {int} the number of octets to retrieve
 * @return {string} the requested byte range of the body
 * @throws {ImapError} kind "imap" on a bad range, a "NO" / "BAD" completion, no message with that
 *   UID, or a range that is not valid UTF-8
 */
export func fetchPartial(session as Session, uid as int, offset as int, length as int) as string {
    return bodyText(fetchPartialBytes($session, $uid, $offset, $length), $uid, "fetchPartialBytes");
}

/**
 * Like `fetchPartial`, but returns the byte range as raw bytes, so chunks can be
 * joined byte-exact whatever they cut through.
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @param offset {int} the 0-based byte offset into the body
 * @param length {int} the number of octets to retrieve
 * @return {bytes} the requested byte range of the body
 * @throws {ImapError} kind "imap" on a bad range, a "NO" / "BAD" completion, or no message with
 *   that UID
 */
export func fetchPartialBytes(
    session as Session,
    uid as int,
    offset as int,
    length as int) as bytes {
    if ($offset < 0 or $length < 0) {
        throw imapError("imap.fetchPartial: offset and length must be >= 0");
    }
    def cmd as string init "UID FETCH {$uid} BODY.PEEK[]<{$offset}.{$length}>";
    return fetchBody(commandRaw($session, $cmd), $uid);
}

/**
 * Fetch a message by UID and parse it into a `mime.Part` tree, ready for
 * `mime.attachments` / `mime.textBodies` / `mime.data`, whatever its charset
 * (`mime.parseBytes(imap.fetchBytes(...))`); import `mime` too to walk the
 * result.
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @return {mime.Part} the parsed message tree
 * @throws {ImapError} as `fetchBytes` (kind "imap")
 * @throws {Error} as `mime.parseBytes`: kind "mime" for a malformed message, "limit" for one with
 *   too many or too deeply nested parts
 */
export func fetchMessage(session as Session, uid as int) as mime.Part {
    return mime.parseBytes(fetchBytes($session, $uid));
}

/**
 * Retrieve only the named header fields of a message (space-separated, e.g.
 * "SUBJECT DATE") as a raw header block for `mime.parse` - far cheaper than
 * fetching the whole body when you only need a few headers. Addressed by UID.
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @param fields {string} the space-separated header names, e.g. "SUBJECT DATE"
 * @return {string} the raw header block (the fields plus the terminating blank line)
 * @throws {ImapError} on a "NO" / "BAD" completion, no message with that UID, or headers that are
 *   not valid UTF-8 (kind "imap")
 */
export func fetchHeaders(session as Session, uid as int, fields as string) as string {
    return bodyText(headerBytes($session, $uid, $fields), $uid, "fetchBytes");
}

# headerBytes is fetchHeaders' header block as raw bytes.
func headerBytes(session as Session, uid as int, fields as string) {
    # `fields` is interpolated raw (not a quoted string), so it must not carry a
    # CR/LF or the `)]` that would close the fetch item and inject a command.
    rejectControl($fields, "IMAP header field list");
    if (strings.contains($fields, ")") or strings.contains($fields, "]")) {
        throw imapError("imap.fetchHeaders: a header field list cannot contain `)` or `]`");
    }
    def cmd as string init "UID FETCH {$uid} BODY.PEEK[HEADER.FIELDS ({$fields})]";
    return fetchBody(commandRaw($session, $cmd), $uid);
}

/**
 * Return the flags currently set on a message (by UID) as a space-separated
 * string (e.g. "\\Seen $cl_1"), or "" when none. Useful to confirm a STORE
 * actually persisted: a server that does not allow a custom keyword answers OK
 * but drops it, so the keyword will be absent here. Only the FETCH response for
 * this UID counts, not an unsolicited one for another message.
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @return {string} the flags, space-separated (no surrounding parentheses)
 * @throws {ImapError} on a "NO" / "BAD" completion or no message with that UID (kind "imap")
 */
export func flags(session as Session, uid as int) as string {
    def raw as bytes init commandRaw($session, "UID FETCH {$uid} (FLAGS)");
    for (def u in fetchResponses($raw, $uid)) {
        def m as regex.Match init regex.find('(?i)[( ]FLAGS \(([^)]*)\)', $u.text);
        if ($m.start >= 0) {
            return strings.trim($m.groups[0]);
        }
    }
    throw noSuchUid($uid);
}

# flagList is a space-separated flag string as a parenthesized list. A flag is
# an atom, a system flag one behind a `\`; anything else could close the list and
# add arguments to the command.
func flagList(flags as string) as string {
    if ($flags != "") {
        for (def f in strings.split($flags, " ")) {
            if (not regex.matches('^\\?[^\x00-\x20\x7F-\x{10FFFF}(){%*"\\]+$', $f)) {
                throw imapError("imap: malformed flag \"" + $f + "\" in the flag list");
            }
        }
    }
    return "(" + $flags + ")";
}

# storeFlags runs UID STORE +/-FLAGS.SILENT (shared by addFlags / removeFlags).
func storeFlags(session as Session, uid as int, sign as string, flags as string) {
    command($session, "UID STORE {$uid} {$sign}FLAGS.SILENT " + flagList($flags));
    return;
}

/**
 * Add IMAP flags / keywords to a message (`UID STORE +FLAGS.SILENT`). Use a
 * keyword like "$cl_1" to colour the message in Thunderbird, or the system flag
 * "\\Deleted" to mark it for `expunge`. The folder is selected read-write by
 * `selectFolder`, so the store is permitted.
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @param flags {string} the space-separated flags, e.g. "$cl_1" or "\\Deleted"
 * @throws {ImapError} on a "NO" / "BAD" completion or a malformed flag (kind "imap")
 */
export func addFlags(session as Session, uid as int, flags as string) as null {
    storeFlags($session, $uid, "+", $flags);
    return;
}

/**
 * Remove IMAP flags / keywords from a message (`UID STORE -FLAGS.SILENT`), the
 * inverse of addFlags. Removing a flag that is not set is a harmless no-op, e.g.
 * removeFlags(session, uid, "$cl_1") clears that tag, "\\Deleted" un-marks a
 * pending delete.
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @param flags {string} the space-separated flags to clear, e.g. "$cl_1"
 * @throws {ImapError} on a "NO" / "BAD" completion or a malformed flag (kind "imap")
 */
export func removeFlags(session as Session, uid as int, flags as string) as null {
    storeFlags($session, $uid, "-", $flags);
    return;
}

/**
 * Create a folder (CREATE). A server answers "NO" if it already exists (often
 * with an "[ALREADYEXISTS]" response code), so wrap this in try / catch for a
 * create-if-missing.
 * @param session {Session} the open session
 * @param folder {string} the folder name to create
 * @throws {ImapError} on a "NO" / "BAD" completion (kind "imap"), including when the folder already
 *   exists
 */
export func createFolder(session as Session, folder as string) as null {
    command($session, "CREATE " + mailbox($folder));
    return;
}

/**
 * Copy a message (by UID) into another folder (`UID COPY`). The source copy stays
 * until it is deleted, so the standard "move" is copy + addFlags(..., "\\Deleted")
 * + expunge - or the atomic `move` below. The destination folder must already
 * exist - COPY to a missing one is a "NO [TRYCREATE]" error.
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @param folder {string} the destination folder name
 * @throws {ImapError} on a "NO" / "BAD" completion (kind "imap")
 */
export func copy(session as Session, uid as int, folder as string) as null {
    command($session, "UID COPY {$uid} " + mailbox($folder));
    return;
}

/**
 * Move a message (by UID) into another folder in one atomic step (`UID MOVE`,
 * RFC 6851) - the server copies then removes and expunges the source, so unlike
 * the copy + `\\Deleted` + expunge dance there is no window with a duplicate and
 * no manual expunge. The destination folder must already exist. `MOVE` is widely
 * but not universally supported; a server lacking it answers "BAD", so fall back
 * to `copy` + `addFlags(..., "\\Deleted")` + `expunge` when catching that.
 * @param session {Session} the open session
 * @param uid {int} the message UID
 * @param folder {string} the destination folder name
 * @throws {ImapError} on a "NO" / "BAD" completion (kind "imap"), including an unsupported MOVE
 */
export func move(session as Session, uid as int, folder as string) as null {
    command($session, "UID MOVE {$uid} " + mailbox($folder));
    return;
}

# appendLiteral runs the APPEND literal-continuation dialogue: send the command
# up to the `{N}` byte count, wait for the server's `+` continuation, then send
# the exact message bytes and read the tagged completion. `flagsPart` is "" or
# " (\Seen ...)"; the folder is quoted and the whole head is control-checked, so
# no argument can inject a command (the message body is an opaque literal, so its
# own CR/LF are data, not a command boundary).
func appendLiteral(session as Session, folder as string, flagsPart as string, message as string) {
    def raw as bytes init encoding.encode("utf-8", $message);
    def head as string init TAG + " APPEND " + mailbox($folder) + $flagsPart + ' {' +
        convert.toString(len($raw)) + '}';
    rejectControl($head, "APPEND command");
    writeLine($session, $head);
    # The server answers with the `+` continuation or a tagged completion,
    # possibly after untagged status lines, which readStep skips.
    def cont as string init readStep($session, "APPEND");
    if (not isContinuation($cont)) {
        # The server refused before the literal (e.g. `NO [TRYCREATE]` for a
        # missing folder); surface its tagged completion as the error.
        expectTaggedOK($cont, TAG);
        throw imapError("imap: APPEND completed before the message was sent: " + $cont);
    }
    writeAll($session, binary.concat($raw, CRLF));
    readResponse($session, TAG, false);
    return;
}

/**
 * Upload `message` (a full RFC 5322 message - headers, a blank line, then the
 * body, e.g. built with the `mime` module) into `folder` (APPEND). The folder
 * must already exist. Use this to save a copy to "Sent" after sending, or to
 * store a message a client composed. The message is sent as a byte-counted
 * literal, so any 8-bit / multi-byte content is uploaded exactly.
 * @param session {Session} the open session
 * @param folder {string} the destination folder name
 * @param message {string} the full RFC 5322 message
 * @throws {ImapError} on a "NO" / "BAD" completion (kind "imap"), e.g. a missing folder
 * @throws {Error} kind "timeout" when the server stops reading the message for the
 *   session's `timeoutMs` (the connection is then closed)
 */
export func append(session as Session, folder as string, message as string) as null {
    appendLiteral($session, $folder, "", $message);
    return;
}

/**
 * Like `append`, but sets initial flags on the stored message (APPEND with a
 * flag list) - e.g. `"\\Seen"` for a copy to Sent (already read) or `"\\Draft"`
 * for a saved draft. `flags` is a space-separated flag string, as `addFlags`.
 * @param session {Session} the open session
 * @param folder {string} the destination folder name
 * @param message {string} the full RFC 5322 message
 * @param flags {string} the space-separated initial flags, e.g. "\\Seen"
 * @throws {ImapError} on a "NO" / "BAD" completion or a malformed flag (kind "imap")
 * @throws {Error} kind "timeout" when the server stops reading the message for the
 *   session's `timeoutMs` (the connection is then closed)
 * @example
 * imap.appendFlagged($s, "Drafts", $draft, "\\Draft");
 */
export func appendFlagged(
    session as Session,
    folder as string,
    message as string,
    flags as string) as null {
    appendLiteral($session, $folder, " " + flagList($flags), $message);
    return;
}

/**
 * Permanently remove every message flagged "\\Deleted" in the selected folder
 * (EXPUNGE). Sequence numbers shift as messages are removed, so mark all the
 * target messages with `addFlags(..., "\\Deleted")` first and call this once.
 * @param session {Session} the open session
 * @throws {ImapError} on a "NO" / "BAD" completion (kind "imap")
 */
export func expunge(session as Session) as null {
    command($session, "EXPUNGE");
    return;
}

/**
 * End the session and close the connection. On a session that is closed (by an
 * earlier `logout`, or by a failed call) it does nothing.
 * @param session {Session} the open session
 * @throws {ImapError} on a "NO" / "BAD" completion (kind "imap")
 */
export func logout(session as Session) as null {
    if (not isOpen($session.conn)) {
        return;
    }
    # The socket is shut even when the LOGOUT dialogue throws (a dead server
    # must not leak the fd).
    defer net.close($session.conn);
    command($session, "LOGOUT");
}

/**
 * Connect, select `folder`, retrieve every message, and log out. A message that
 * is not valid UTF-8 throws; `fetchAllBytes` takes every one.
 * @param opts {Options} the connection and auth parameters
 * @param folder {string} the folder name
 * @return {list of string} the raw body of every message
 * @throws {ImapError} on a bad greeting, a "NO" / "BAD" completion or a message that is not valid
 *   UTF-8 (kind "imap"); a failed LOGOUT after the last message does not discard the result
 * @throws {Error} kind "limit" when the messages together pass `maxTotalBytes`
 */
export func fetchAll(opts as Options, folder as string) as list of string {
    def session as Session init connect($opts);
    # A SELECT / SEARCH / FETCH failure must not leak the socket (logout closes
    # it on success).
    errdefer net.close($session.conn);
    def msgs as list of string init [];
    def total as int init 0;
    for (def uid in allUids($session, $folder)) {
        def raw as bytes init fetchBytes($session, $uid);
        $total = addTotal($total, len($raw), $opts);
        $msgs[] = bodyText($raw, $uid, "fetchAllBytes");
    }
    goodbye($session);
    return $msgs;
}

/**
 * Like `fetchAll`, but returns every message byte-exact, whatever its charset,
 * e.g. for `mime.parseBytes`.
 * @param opts {Options} the connection and auth parameters
 * @param folder {string} the folder name
 * @return {list of bytes} every raw message
 * @throws {ImapError} on a bad greeting or a "NO" / "BAD" completion (kind "imap"); a failed LOGOUT
 *   after the last message does not discard the result
 * @throws {Error} kind "limit" when the messages together pass `maxTotalBytes`
 */
export func fetchAllBytes(opts as Options, folder as string) as list of bytes {
    def session as Session init connect($opts);
    errdefer net.close($session.conn);
    def msgs as list of bytes init [];
    def total as int init 0;
    for (def uid in allUids($session, $folder)) {
        def raw as bytes init fetchBytes($session, $uid);
        $total = addTotal($total, len($raw), $opts);
        $msgs[] = $raw;
    }
    goodbye($session);
    return $msgs;
}

# allUids selects `folder` and returns the UID of every message in it.
func allUids(session as Session, folder as string) {
    selectFolder($session, $folder);
    return search($session, criteria());
}

# addTotal adds one message's size to fetchAll's total, up to the cap.
func addTotal(total as int, size as int, opts as Options) as int {
    def cap as int init byteCap($opts.maxTotalBytes, MAX_TOTAL_BYTES);
    if ($size > $cap - $total) {
        throw Error{
            kind: "limit",
            message: "imap: the messages of the folder together exceed the {$cap}-byte limit"
        };
    }
    return $total + $size;
}

# goodbye logs out after a complete fetch: the messages are there, so a server
# that fails the LOGOUT does not lose them.
func goodbye(session as Session) as null {
    try {
        logout($session);
    } catch (e) {
        if ($e.kind == "cancelled") {
            throw $e;
        }
    }
    return;
}

# --- IDLE / server push (RFC 2177) ---------------------------------
# A cooperative read loop rather than callbacks: enter IDLE, then block in
# receiveNotification (or poll with a timeout) for the server's untagged pushes,
# and break out with done. The app wraps the loop in its own `spawn` when it
# wants push handling to run alongside other work. This is the
# streaming / server-push shape shared with the other read loops.

/**
 * One server-pushed mailbox change delivered during IDLE (RFC 2177). A `kind` of
 * "" is the idle-gap sentinel (`imap.pollNotification` timed out, or the server ended IDLE)
 * carrying no push.
 * @field kind {string} the push kind: "exists" (new message count), "expunge" (a message was
 *   removed), "recent" (recent-count change), or "" (no push / idle gap)
 * @field number {int} the sequence number or count the push carried (0 for the sentinel)
 */
export def struct Notification {
    kind as string,
    number as int
};

# noNotification is the idle-gap sentinel: a poll timed out or IDLE ended, so no
# push is available. The caller tests `len($n.kind) == 0`.
func noNotification() {
    return Notification{kind: "", number: 0};
}

# parseNotification turns one untagged line into a typed Notification: a
# "* N EXISTS" / "* N EXPUNGE" / "* N RECENT" push becomes {kind, number}; any
# other line (a tagged completion, a "* SEARCH", an unmodeled untagged response)
# becomes the empty sentinel. Pure: unit-tested without a server.
func parseNotification(line as string) {
    def m as regex.Match init regex.find("(?i)^\\* ([0-9]+) (EXISTS|EXPUNGE|RECENT)", $line);
    if ($m.start < 0) {
        return noNotification();
    }
    return Notification{kind: strings.lower($m.groups[1]), number: number($m.groups[0], $line)};
}

# isContinuation reports whether a line is a "+"/"+ ..." command continuation -
# the server's "+ idling" reply that means IDLE is active and it will now push.
# Pure: unit-tested without a server.
func isContinuation(line as string) {
    def t as string init strings.trim($line);
    return strings.startsWith($t, "+ ") or $t == "+";
}

# hasCapability reports whether a CAPABILITY response advertises `token`
# (case-insensitive, whole-token). Pure: unit-tested without a server.
func hasCapability(resp as string, token as string) {
    def want as string init strings.upper($token);
    for (def tk in strings.split(strings.replace($resp, "\r\n", " "), " ")) {
        if (strings.upper(strings.trim($tk)) == $want) {
            return true;
        }
    }
    return false;
}

/**
 * Report whether the server advertises the IDLE extension (RFC 2177) in its
 * `CAPABILITY` reply. Call before `idle`: a server without IDLE answers the
 * `IDLE` command with a tagged "NO"/"BAD", which `idle` surfaces as an `Error`.
 * @param session {Session} the open session
 * @return {bool} true when IDLE is advertised
 * @throws {ImapError} on a "NO" / "BAD" completion (kind "imap")
 */
export func supportsIdle(session as Session) as bool {
    return hasCapability(command($session, "CAPABILITY"), "IDLE");
}

# clearReadDeadline drops the read deadline of a connection, open or not.
func clearReadDeadline(conn as net.Conn) as null {
    if (isOpen($conn)) {
        net.setReadDeadline($conn, 0);
    }
    return;
}

# readNotification is the shared receive core: under one read deadline
# (`timeoutMs`, 0 = block), read lines until a modeled push arrives (returned
# typed) or there is nothing to return - the deadline passed, or the tagged
# completion that ends IDLE - in which case the empty sentinel is returned. An
# untagged line the module does not model (e.g. "* n FETCH") is skipped, with
# any literal it carries. A partial line stays buffered for the next call, and
# a peer that closes throws kind "closed".
func readNotification(session as Session, timeoutMs as int) {
    # Clear the read deadline on every exit path so a timed-out poll does not leave
    # one armed for a later read on this connection (e.g. `done`'s tagged reply).
    defer clearReadDeadline($session.conn);
    net.setReadDeadline($session.conn, $timeoutMs);
    while (true) {
        def got as LineRead init readLineFrom($session, true);
        if ($got.gap) {
            return noNotification();
        }
        def n as Notification init parseNotification($got.line);
        if (len($n.kind) > 0) {
            return $n;
        }
        if (isTagged($got.line, TAG)) {
            return noNotification();
        }
        if (skipLiteral($session, $got.line, 0) >= 0) {
            net.setReadDeadline($session.conn, $timeoutMs);
        }
    }
    return noNotification();
}

/**
 * Enter IDLE (RFC 2177): send `IDLE` and wait for the server's "+ idling"
 * continuation, leaving the session in the idling state so the server pushes
 * mailbox changes (call `supportsIdle` first - a server that lacks the extension
 * answers with a tagged "NO"/"BAD", surfaced here as an `Error`). Follow with
 * `receiveNotification` / `pollNotification` to read pushes, then `done` to
 * return to command mode. A server drops an idle session after about 29 minutes,
 * so a long-lived client must periodically `done` and `idle` again.
 * @param session {Session} the open session
 * @throws {ImapError} kind "imap" when the server does not enter IDLE (e.g. a tagged "NO"/"BAD")
 */
export func idle(session as Session) as null {
    writeLine($session, TAG + " IDLE");
    # A push the server sends before its "+ idling" continuation is kept for
    # receiveNotification / pollNotification.
    def early as list of string init [];
    def seen as int init 0;
    while (true) {
        def line as string init readLine($session);
        if (isContinuation($line)) {
            break;
        }
        if (not strings.startsWith($line, "* ")) {
            # Not the "+ idling" continuation - surface the server's tagged
            # completion (a "NO"/"BAD" throws; anything else is unexpected).
            if (isTagged($line, TAG)) {
                expectTaggedOK($line, TAG);
            }
            dropConn($session.conn);
            throw imapError("imap.idle: server did not enter IDLE: " + strings.trim($line));
        }
        def lit as int init skipLiteral($session, $line, $seen);
        if ($lit < 0) {
            $early[] = $line;
        }
        $seen = $seen + len($line) + 2 + math.max($lit, 0);
    }
    if (len($early) > 0) {
        unshiftLines($session, $early);
    }
    return;
}

/**
 * Block until the next server push arrives while idling and return it as a typed
 * `Notification` ("exists" new-mail / "expunge" / "recent"). Returns the empty
 * sentinel (`kind == ""`) only if the server ends IDLE with its tagged
 * completion. No callbacks - wrap this in a loop, and in a `spawn` to run it
 * beside other work. Requires an `idle` first.
 * @param session {Session} the idling session
 * @return {Notification} the next push, or the empty sentinel when IDLE ends
 * @throws {Error} kind "closed" when the peer closes the connection; a read failure is passed on
 */
export func receiveNotification(session as Session) as Notification {
    return readNotification($session, 0);
}

/**
 * Like `receiveNotification`, but wait at most `timeoutMs` milliseconds (armed
 * with `net.setReadDeadline`): return the next push if one arrives in time, else the
 * empty sentinel (`kind == ""`) so a poll loop can do other work between checks.
 * Requires an `idle` first.
 * @param session {Session} the idling session
 * @param timeoutMs {int} the maximum time to wait, in milliseconds (0 = check once without waiting,
 *   `math.MAX_INT` = no limit)
 * @return {Notification} the next push, or the empty sentinel on a timeout
 * @throws {Error} kind "closed" when the peer closes the connection; a read failure other than the
 *   timeout is passed on
 * @throws {ImapError} kind "imap" for a negative `timeoutMs`
 */
export func pollNotification(session as Session, timeoutMs as int) as Notification {
    if ($timeoutMs < 0) {
        throw imapError("imap.pollNotification: timeoutMs must be >= 0, got {$timeoutMs}");
    }
    # net reads a deadline of 0 as none: a check without waiting is the shortest
    # one.
    return readNotification($session, math.max($timeoutMs, 1));
}

/**
 * Leave IDLE: send `DONE`, drain any pending pushes, and read the tagged
 * completion of the `IDLE` command, returning the session to command mode so
 * ordinary calls (`fetch`, `search`, ...) work again. Pair every `idle` with a
 * `done`.
 * @param session {Session} the idling session
 * @throws {ImapError} on a "NO" / "BAD" completion (kind "imap")
 */
export func done(session as Session) as null {
    writeLine($session, "DONE");
    # After DONE the server may flush buffered untagged pushes before the tagged
    # completion of the IDLE command; readResponse reads through them (under the
    # response cap) to that tagged line.
    readResponse($session, TAG, false);
    return;
}
