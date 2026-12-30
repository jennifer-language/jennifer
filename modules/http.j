# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.32.0
# pragma-jennifer-capability: net

/**
 * An HTTP/1.1 client over the `net` system library. Build a request (method,
 * URL, headers, body), send it, and read the response back into a `Response`
 * (status, headers, body). `http://` connects in the clear; `https://`
 * connects with TLS. The one-shot verbs (`get` / `post` /
 * `request` / ...) use one connection per request (`Connection: close`);
 * `connect` / `exchange` reuse a persistent connection to one origin (keep-alive)
 * so a request loop pays a single handshake. `send` adds a request policy on top
 * of the one-shot path: automatic 3xx redirect-following, retry / backoff on
 * 429 / 5xx, and a cookie jar across the redirect chain. Because it uses `net`,
 * this module needs the default `jennifer` binary. A text `Response` body is
 * decoded as UTF-8 (another body throws an `HttpError` carrying the response;
 * use `sendBytes` / `getBytes` for that). Chunked and Content-Length framing are both handled.
 * `openStream` / `readStream` read a body as it arrives (the `sse` module
 * builds on them); `sendFile` / `sendParts` send a body from
 * disk a piece at a time.
 * @module http
 * @note Only `send` and `sendBytes` follow redirects and retry; a text body must
 *   be UTF-8 (`getBytes` for binary), else an `HttpError` with the `status` (0
 *   without a response). Transport failures are `net.NetError`. `Options.socket`
 *   (`unix:/path`) replaces the URL's host; `connectOver` takes an open `net.Conn`.
 * @example
 * use io;
 * import "http.j" as http;
 * def r as http.Response init http.get("http://example.com/", {});
 * io.printf("status %d\n%s\n", $r.status, $r.body);
 * def sent as http.Response init http.post("https://api.example.com/items",
 *     "application/json", '{"name":"ada"}', {"Authorization": "Bearer xyz"});
 */
use net;
use binary;
use strings;
use convert;
use maps;
use lists;
use encoding;
use time;
use regex;
use hash;
use crypto;
use math;
use fs;
import "./uri.j" as uri;
import "./multipart.j" as multipart;
import "./transport.j" as transport;

# A parsed request URL.
def struct Url {
    scheme as string,
    host as string,
    port as int,
    path as string
};

/**
 * An HTTP response. `headers` keys are lowercased (HTTP header names are
 * case-insensitive); use `http.header` for a case-insensitive read.
 * @field status {int} the numeric status code (e.g. 200, 404)
 * @field statusText {string} the reason phrase from the status line
 * @field headers {map of string to string} response headers, keys lowercased
 * @field body {string} the response body decoded as UTF-8 text
 */
export def struct Response {
    status as int,
    statusText as string,
    headers as map of string to string,
    body as string
};

/**
 * A response with a **raw `bytes` body** - the byte-safe counterpart to
 * `Response`, for downloading binary payloads (a `.tar.gz`, an image, any
 * non-text content) that a UTF-8 string body cannot hold. Returned by
 * `sendBytes` / `getBytes`. `headers` keys are
 * lowercased (read `$r.headers["content-type"]` directly, or with `http.header`
 * after wrapping - the map is shared shape with `Response`).
 * @field status {int} the numeric status code
 * @field statusText {string} the reason phrase from the status line
 * @field headers {map of string to string} response headers, keys lowercased
 * @field body {bytes} the response body, exactly as received (no decoding)
 */
export def struct BytesResponse {
    status as int,
    statusText as string,
    headers as map of string to string,
    body as bytes
};

/**
 * Every error of kind `"http"`: a malformed answer, a refused request, or a
 * body that a text `Response` cannot hold. Its fields are safe to read once the
 * kind matches. `status`, `headers` and `body` are the response's when the
 * response arrived whole and only its body is not UTF-8; otherwise `status`
 * is 0 and both are empty.
 * @field kind {string} always `"http"`
 * @field message {string} what went wrong
 * @field status {int} the response's status code, 0 without a complete response
 * @field statusText {string} the reason phrase, `""` without a complete response
 * @field headers {map of string to string} the response headers, keys lowercased
 * @field body {bytes} the response body, exactly as received
 * @example
 * try {
 *     def r as http.Response init http.get($url, {});
 * } catch (e) {
 *     if ($e.kind == "http" and $e.status >= 500) {
 *         io.printf("server error %d\n", $e.status);
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct HttpError {
    kind as string,
    message as string,
    status as int,
    statusText as string,
    headers as map of string to string,
    body as bytes
};

# httpError is the HttpError of a failure without a complete response.
func httpError(message as string) {
    def none as bytes;
    return HttpError{
        kind: "http",
        message: $message,
        status: 0,
        statusText: "",
        headers: {},
        body: $none
    };
}

# --- byte helpers (private) ----------------------------------------

# sliceBytes copies buf[start:end] into a new bytes value.
func sliceBytes(buf as bytes, start as int, end as int) {
    return $buf[$start..$end];
}

# bytesToStr decodes buf[start:end] - a response head or a chunk line - as
# UTF-8 text. A byte sequence that is not UTF-8 is a malformed response, kind
# "http" (decoding is the only thing that can fail here).
func bytesToStr(buf as bytes, start as int, end as int) {
    try {
        return encoding.decode("utf-8", sliceBytes($buf, $start, $end));
    } catch (e) {
        throw httpError("http: response head is not valid UTF-8");
    }
}

def const CRLF as bytes init encoding.encode("utf-8", "\r\n");
def const CRLF2 as bytes init encoding.encode("utf-8", "\r\n\r\n");

# chunkSize reads a chunk-size line: hex digits, then an optional extension after
# a ";", with blanks before it only (RFC 9112 7.1.1). Anything else is an error:
# read leniently, a garbled line would count as the terminal 0 chunk and cut the
# body short without a word.
func chunkSize(line as string) as int {
    # The common line is the bare size.
    if (regex.matches('^[0-9A-Fa-f]{1,15}$', $line)) {
        return convert.toInt($line, 16);
    }
    if (not regex.matches('^[0-9A-Fa-f]{1,15}[ \t]*;', $line)) {
        throw httpError("malformed chunk size line");
    }
    return convert.toInt(strings.trim($line[..strings.indexOf($line, ";")]), 16);
}

# --- request / response (private) ----------------------------------

# parseUrl splits a URL into scheme / host / port / path (with query). The
# scheme must be http or https; defaults: port 80 (443 for https), path "/".
func parseUrl(url as string) {
    # Only http:// and https:// are spoken. A missing or unknown scheme is
    # refused rather than read as plain http: a typo (`htps://`) or a bare
    # `host/path` would otherwise send the request path, often the secret part
    # of a webhook / token URL, in the clear. The URL stays out of the message
    # for the same reason.
    def si as int init strings.indexOf($url, "://");
    if ($si < 0) {
        throw httpError("http: URL has no scheme (want http:// or https://)");
    }
    def scheme as string init strings.lower($url[..$si]);
    if ($scheme != "http" and $scheme != "https") {
        throw httpError("http: unsupported URL scheme (want http:// or https://)");
    }
    def rest as string init $url[$si + 3..];
    # A fragment (#...) is never sent to the server; strip it before anything
    # else so it cannot leak onto the wire.
    def hash as int init strings.indexOf($rest, "#");
    if ($hash >= 0) {
        $rest = $rest[..$hash];
    }
    def authority as string init $rest;
    def path as string init "/";
    # The authority ends at the first `/` or `?`. A query-only URL
    # (`http://host?q=1`, no path) is legal - the `?...` is the request target,
    # not part of the host, so cut on `?` too or it dials `host?q=1:80`.
    def slash as int init strings.indexOf($rest, "/");
    def query as int init strings.indexOf($rest, "?");
    def cut as int init $slash;
    if ($query >= 0 and ($cut < 0 or $query < $cut)) {
        $cut = $query;
    }
    if ($cut >= 0) {
        $authority = $rest[..$cut];
        def target as string init $rest[$cut..];
        if (strings.startsWith($target, "?")) {
            $path = "/" + $target;
        } else {
            $path = $target;
        }
    }
    # Strip userinfo (user[:pass]@) at the LAST '@' - a password may contain '@'.
    def at as int init strings.lastIndexOf($authority, "@");
    if ($at >= 0) {
        $authority = $authority[$at + 1..];
    }
    def host as string init $authority;
    def port as int init 80;
    if ($scheme == "https") {
        $port = 443;
    }
    def portText as string init "";
    if (strings.startsWith($authority, "[")) {
        # Bracketed IPv6 literal: the colon inside the brackets is not the
        # port separator. Keep the brackets on the host so the Host header
        # and net.connect address stay well-formed (`[::1]:8080`).
        def rb as int init strings.indexOf($authority, "]");
        if ($rb < 0) {
            throw httpError("http: URL host has an unclosed \"[\"");
        }
        $host = $authority[..$rb + 1];
        def afterBr as string init $authority[$rb + 1..];
        if (strings.startsWith($afterBr, ":")) {
            $portText = $afterBr[1..];
        } elseif ($afterBr != "") {
            throw httpError("http: URL host is malformed");
        }
    } else {
        def colon as int init strings.indexOf($authority, ":");
        if ($colon >= 0) {
            $host = $authority[..$colon];
            $portText = $authority[$colon + 1..];
        }
    }
    # An empty host would dial ":80", which Go reads as this machine.
    if ($host == "" or $host == "[]" or regex.matches('[\x00-\x20\x7f]', $host)) {
        throw httpError("http: URL has no host, or a malformed one");
    }
    # "host:" is the default port (RFC 3986); otherwise 1 to 65535.
    if ($portText != "") {
        if (not regex.matches('^[0-9]{1,5}$', $portText) or convert.toInt($portText) < 1 or
            convert.toInt($portText) > 65535) {
            throw httpError("http: URL port is not a number from 1 to 65535");
        }
        $port = convert.toInt($portText);
    }
    return Url{scheme: $scheme, host: $host, port: $port, path: $path};
}

# hostHeader renders the Host header value (host, plus port when non-default).
func hostHeader(u as Url) {
    if ($u.scheme == "http" and $u.port == 80) {
        return $u.host;
    }
    if ($u.scheme == "https" and $u.port == 443) {
        return $u.host;
    }
    return "{$u.host}:{$u.port}";
}

# chosenHost is the Host header to send: the caller's own `Host` when it names
# this URL's host and port - with the port written out, which some devices
# (Epson scanners) require even when it is the default - and `hostHeader`
# otherwise. Any other value is dropped, so a caller cannot aim the request at
# a different virtual host, and a header carried across a redirect to another
# origin falls back to the default.
func chosenHost(u as Url, headers as map of string to string) {
    def plain as string init hostHeader($u);
    for (def k in $headers) {
        if (strings.lower($k) == "host") {
            def v as string init strings.lower(strings.trim($headers[$k]));
            if ($v == strings.lower($plain) or $v == strings.lower("{$u.host}:{$u.port}")) {
                return strings.trim($headers[$k]);
            }
        }
    }
    return $plain;
}

# hasControlChar reports whether s contains CR, LF, or NUL - the bytes that let
# a caller-supplied value break out of its field and inject request lines.
func hasControlChar(s as string) {
    return strings.contains($s, "\r") or strings.contains($s, "\n") or strings.contains($s, "\0");
}

# TOKEN is an RFC 9110 token: what a method or a header name may hold.
def const TOKEN as string init "^[!#$%&'*+.^_`|~0-9A-Za-z-]+$";

# rejectInjection throws if any part that goes onto the request line or a header
# carries CR / LF / NUL, which would otherwise smuggle extra headers or a whole
# second request (HTTP request splitting / header injection). The request
# target may hold no whitespace or control character at all (a space would end
# it early on the request line), and must start with "/" or be "*".
func rejectInjection(u as Url, headers as map of string to string) {
    if (hasControlChar($u.host) or hasControlChar($u.path)) {
        throw httpError("request target contains a control character (CR/LF/NUL)");
    }
    if (regex.matches('[\x00-\x20\x7f]', $u.path)) {
        throw httpError("request target contains whitespace or a control character (percent-encode it)");
    }
    if (not strings.startsWith($u.path, "/") and $u.path != "*") {
        throw httpError("request target must start with \"/\"");
    }
    for (def k in $headers) {
        if (hasControlChar($k)) {
            throw httpError("header name contains a control character (CR/LF/NUL)");
        }
        if (not regex.matches(TOKEN, $k)) {
            throw httpError("header name is not a valid token");
        }
        if (hasControlChar($headers[$k])) {
            throw httpError("header value contains a control character (CR/LF/NUL): " + $k);
        }
    }
}

# buildRequest renders the full request text for a method / URL / headers / body.
# replaceHeader returns headers with `name` set to `value`, any entry of that name
# in another case dropped: the two would go out as two header lines.
func replaceHeader(headers as map of string to string, name as string, value as string) {
    def lname as string init strings.lower($name);
    def out as map of string to string init {};
    for (def k in $headers) {
        if (strings.lower($k) != $lname) {
            $out[$k] = $headers[$k];
        }
    }
    $out[$name] = $value;
    return $out;
}

# hasHeaderCI reports whether headers holds a key equal to lname (already
# lowercased), matching case-insensitively per RFC 7230.
func hasHeaderCI(headers as map of string to string, lname as string) {
    for (def k in $headers) {
        if (strings.lower($k) == $lname) {
            return true;
        }
    }
    return false;
}

# buildHead builds the request line + headers + the terminating blank line (no
# body). `contentLen` is the byte length of the body the caller will send (0 for
# none), emitted as Content-Length. The head is pure ASCII, so it is safe to
# UTF-8-encode for the wire even when the body that follows is raw binary.
func buildHead(method as string, u as Url, headers as map of string to string, contentLen as int) {
    return buildHeadConn($method, $u, $headers, $contentLen, false);
}

# buildHeadConn is buildHead with an explicit connection disposition: `keepAlive`
# true emits `Connection: keep-alive` (the persistent-session path reuses the
# socket), false emits `Connection: close` (the one-shot path, so the server ends
# the response with EOF). Everything else - injection checks, framing-header
# ownership, default User-Agent - is identical.
func buildHeadConn(
    method as string,
    u as Url,
    headers as map of string to string,
    contentLen as int,
    keepAlive as bool) {
    rejectInjection($u, $headers);
    # The method goes onto the request line verbatim, so a CR / LF / NUL in it
    # would smuggle extra headers or a second request just like the target does.
    if (hasControlChar($method)) {
        throw httpError("request method contains a control character (CR/LF/NUL)");
    }
    if (not regex.matches(TOKEN, $method)) {
        throw httpError("request method is not a valid token");
    }
    def out as string init $method + " " + $u.path + " HTTP/1.1\r\n";
    $out = $out + "Host: " + chosenHost($u, $headers) + "\r\n";
    def conndisp as string init "close";
    if ($keepAlive) {
        $conndisp = "keep-alive";
    }
    $out = $out + "Connection: " + $conndisp + "\r\n";
    if (not hasHeaderCI($headers, "user-agent")) {
        $out = $out + "User-Agent: jennifer-http\r\n";
    }
    def seen as map of string to bool init {};
    for (def k in $headers) {
        # Skip the framing headers the client owns: re-emitting a caller's Host /
        # Connection / Content-Length yields a duplicate that strict servers
        # reject, and a Transfer-Encoding next to our Content-Length is the
        # classic request-smuggling pair. Compared case-insensitively.
        def lk as string init strings.lower($k);
        if ($lk == "host" or $lk == "connection" or $lk == "content-length" or
            $lk == "transfer-encoding") {
            continue;
        }
        # Two keys differing only in case are one header sent twice: which of the
        # two a server reads (two credentials, two content types) is its choice.
        if (maps.has($seen, $lk)) {
            throw httpError("header given twice, in different case: " + $k);
        }
        $seen[$lk] = true;
        $out = $out + $k + ": " + $headers[$k] + "\r\n";
    }
    # An empty POST / PUT / PATCH still says "Content-Length: 0": without it
    # some servers and proxies answer 411 Length Required.
    def um as string init strings.upper($method);
    if ($contentLen > 0 or $um == "POST" or $um == "PUT" or $um == "PATCH") {
        $out = $out + "Content-Length: {$contentLen}\r\n";
    }
    return $out + "\r\n";
}

# headerFail throws the error for a malformed response head.
func headerFail(what as string) {
    throw httpError("http: malformed response: " + $what);
}

# checkFieldLine refuses a header or trailer field line that is not `name:
# value` with a token name and the colon right after it (RFC 9112 5.1): a line
# without a colon, a space before the colon, a folded continuation line
# (obs-fold, RFC 9112 5.2) or a control character in the value. `field` is
# "header" or "trailer", for the message.
func checkFieldLine(line as string, field as string) {
    if (strings.startsWith($line, " ") or strings.startsWith($line, "\t")) {
        headerFail("folded " + $field + " line (obs-fold)");
    }
    def colon as int init strings.indexOf($line, ":");
    if ($colon < 0) {
        headerFail($field + " line without a colon");
    }
    if (not regex.matches(TOKEN, $line[..$colon])) {
        headerFail($field + " name is not a token");
    }
    if (regex.matches('[\x00-\x08\x0a-\x1f\x7f]', strings.trim($line[$colon + 1..]))) {
        headerFail("control character in a " + $field + " value");
    }
}

# HeadFields are the header lines of a response head, parsed once: `headers`
# by lowercased name, a repeated header's values joined with ", ", and every
# Set-Cookie line's value on its own (an Expires date holds a comma, so the
# joined value cannot be split back).
def struct HeadFields {
    headers as map of string to string,
    setCookies as list of string
};

# headFields parses the header lines (after the status line). A line
# checkFieldLine refuses is a malformed response, kind "http", never a dropped
# line. The values of each name are collected in a list and joined once: a
# string grown per repeated line is quadratic in their count.
func headFields(lines as list of string) as HeadFields {
    def values as map of string to list of string init {};
    def cookies as list of string init [];
    def i as int init 1;
    def n as int init len($lines);
    while ($i < $n) {
        def line as string init $lines[$i];
        checkFieldLine($line, "header");
        def colon as int init strings.indexOf($line, ":");
        def name as string init strings.lower($line[..$colon]);
        def value as string init strings.trim($line[$colon + 1..]);
        # Repeated headers (e.g. two Set-Cookie lines) would otherwise
        # last-wins-collapse, silently dropping all but one. Join them with
        # ", " so no value is lost (RFC 9110 5.3 comma-folding).
        if (maps.has($values, $name)) {
            $values[$name][] = $value;
        } else {
            $values[$name] = [$value];
        }
        if ($name == "set-cookie") {
            $cookies[] = $value;
        }
        $i = $i + 1;
    }
    def headers as map of string to string init {};
    for (def name in $values) {
        $headers[$name] = strings.join($values[$name], ", ");
    }
    return HeadFields{headers: $headers, setCookies: $cookies};
}

# parseHeaders is the header map of headFields.
func parseHeaders(lines as list of string) as map of string to string {
    return headFields($lines).headers;
}

# A parsed status line.
def struct StatusLine {
    status as int,
    text as string
};

# parseStatusLine reads `HTTP/1.x SP code [SP reason]` (RFC 9112 4). The reason
# phrase may be absent ("HTTP/1.1 200"), which every client tolerates; any
# other protocol name or version, a code that is not three digits, or a
# control character in the reason is a malformed response, kind "http".
func parseStatusLine(line as string) {
    def m as regex.Match init regex.find('^HTTP/1\.[0-9] ([0-9]{3})(?: (.*))?$', $line);
    if ($m.start < 0 or regex.matches('[\x00-\x08\x0a-\x1f\x7f]', $line)) {
        headerFail("status line");
    }
    return StatusLine{status: convert.toInt($m.groups[0]), text: $m.groups[1]};
}

# contentLength reads a response's Content-Length: digits, or a list of equal
# values (RFC 9110 8.6, what comma-folding two identical headers gives).
# Anything else, or two different lengths, is an error: the body framing
# cannot be trusted.
func contentLength(headers as map of string to string) {
    def values as list of string init strings.split($headers["content-length"], ",");
    def first as string init strings.trim($values[0]);
    for (def v in $values) {
        def t as string init strings.trim($v);
        if (not regex.matches('^[0-9]{1,15}$', $t) or $t != $first) {
            throw httpError("malformed or conflicting Content-Length");
        }
    }
    return convert.toInt($first);
}

# isChunked reports whether the response uses chunked transfer-encoding. This
# client sends no TE header, so `chunked` is the only transfer coding a server
# may apply (RFC 9112 6.1, 7): any other coding (gzip, a chunked that is not
# last, chunked twice) cannot be decoded and is an error, as is a
# Transfer-Encoding next to a Content-Length (RFC 9112 6.3: a sign of response
# smuggling, to be handled as an error). Kind "http".
func isChunked(headers as map of string to string) {
    if (not maps.has($headers, "transfer-encoding")) {
        return false;
    }
    def codings as list of string init [];
    for (def c in strings.split($headers["transfer-encoding"], ",")) {
        $codings[] = strings.lower(strings.trim($c));
    }
    if ($codings != ["chunked"]) {
        headerFail("unsupported Transfer-Encoding (only chunked is accepted)");
    }
    if (maps.has($headers, "content-length")) {
        headerFail("both Transfer-Encoding and Content-Length");
    }
    return true;
}

# --- net (private) -------------------------------------------------

# The default idle timeout: a read that stalls this long (a hung or
# unreachable server) fails with a "read timed out" error instead of blocking
# forever, and so does a write that cannot hand the next WRITE_CHUNK_BYTES to the
# socket. `Options.timeoutMs` sets another; math.MAX_INT disables it.
def const DEFAULT_TIMEOUT_MS as int init 30000;

# A request is written in pieces of this size, the write deadline re-armed
# before each, so the timeout bounds a stalled send rather than the whole upload.
def const WRITE_CHUNK_BYTES as int init 16384;

# MAX_BODY_BYTES is the default response-body cap. The per-read deadline bounds
# a *stalled* peer, but a fast peer can stream unbounded data; without a size
# limit a hostile server (e.g. behind an untrusted feed URL) could drive the
# interpreter to OOM. 64 MiB is far past any API / feed / page response; a larger
# body is a catchable error, not a crash. A caller that genuinely needs a bigger
# (or unlimited) body sets `Options.maxBytes`. The cap
# counts body bytes only (the decoded data of a chunked body): the status line
# and headers have their own cap, MAX_HEADER_BYTES.
def const MAX_BODY_BYTES as int init 67108864;

# READ_PIECE_BYTES is the most one net.readN call reads of a Content-Length
# body; net.readN refuses more than 256 MiB a call.
def const READ_PIECE_BYTES as int init 67108864;

# MAX_HEADER_BYTES caps a response's status line and headers (each interim 1xx
# head too) whatever `maxBytes` says, so an unlimited body does not also mean
# unlimited headers. 1 MiB is far past real servers' heads (cookie-heavy ones
# run to tens of KiB). Under a body cap, a chunked body's framing - its size
# lines, CRLFs and trailers - may add max(cap, MAX_HEADER_BYTES) on top, so a
# server cannot hide a huge stream behind tiny chunks with long size lines.
def const MAX_HEADER_BYTES as int init 1048576;

# writeIdle writes b to conn in WRITE_CHUNK_BYTES pieces, re-arming the write
# deadline lim.timeoutMs out before each one: an idle timeout, like the reads, so
# a large upload over a slow but live link is not cut off (0: none). lim.by bounds
# it as a whole.
func writeIdle(conn as net.Conn, b as bytes, lim as Limits) {
    def n as int init len($b);
    if ($lim.timeoutMs <= 0 and $lim.by.atMs == 0) {
        net.writeBytes($conn, $b);
        return;
    }
    if ($n <= WRITE_CHUNK_BYTES) {
        net.setWriteDeadline($conn, transport.timeLeft($lim.by, $lim.timeoutMs, "http"));
        net.writeBytes($conn, $b);
        return;
    }
    for (def off as int init 0; $off < $n; $off = $off + WRITE_CHUNK_BYTES) {
        def end as int init $off + WRITE_CHUNK_BYTES;
        if ($end > $n) {
            $end = $n;
        }
        net.setWriteDeadline($conn, transport.timeLeft($lim.by, $lim.timeoutMs, "http"));
        net.writeBytes($conn, $b[$off..$end]);
    }
}

# dial opens the connection. A positive timeoutMs bounds the connect (and the
# TLS handshake) too, so a short timeout is not a 30 s wait on an unreachable
# host; 0 (no idle timeout) connects within net's default deadline (30 s). With
# Options.socket it goes there; TLS still verifies the URL's host. The reads on
# the connection are bounded by lim.by, beside their idle timeout.
func dial(u as Url, lim as Limits) {
    def addr as string init "{$u.host}:{$u.port}";
    if ($lim.socket != "") {
        $addr = $lim.socket;
    }
    def conn as net.Conn init net.connect($addr, connectOptionsOf($u, $lim));
    boundReads($conn, $lim);
    return $conn;
}

# boundReads makes the reads on conn fail once lim.by has passed. The idle timeout
# (armIdle) stays in force beside it.
func boundReads(conn as net.Conn, lim as Limits) {
    if ($lim.by.atMs != 0) {
        errdefer net.close($conn);
        net.setReadDeadline($conn, transport.timeLeft($lim.by, 0, "http"));
    }
}

# unbound ends what boundReads and writeIdle set, on a connection that stays open.
func unbound(conn as net.Conn, lim as Limits) {
    if ($lim.by.atMs != 0) {
        net.setReadDeadline($conn, 0);
        net.setWriteDeadline($conn, 0);
    }
}

# connectOptionsOf is the net.ConnectOptions for the URL u: the deadline and, for
# https, TLS that verifies u's host. The zero net.TLSOptions verifies against
# the system roots.
func connectOptionsOf(u as Url, lim as Limits) as net.ConnectOptions {
    def opts as net.ConnectOptions;
    $opts.timeoutMs = $lim.timeoutMs;
    if ($lim.timeoutMs == 0) {
        $opts.timeoutMs = DEFAULT_TIMEOUT_MS;
    }
    $opts.timeoutMs = transport.timeLeft($lim.by, $opts.timeoutMs, "http");
    if ($u.scheme == "https") {
        $opts.tls = true;
        $opts.tlsOptions = $lim.tls;
        $opts.serverName = $u.host;
    }
    return $opts;
}

# --- API (exported) ------------------------------------------------

# sendCore is the single wire implementation - dial, send, read - returning the
# response as a Reply (head parsed once, body as framed). A text body is UTF-8-encoded by
# its caller; a bytes body reaches the wire byte-for-byte. An `http://` URL
# ignores `lim.tls`.
func sendCore(
    method as string,
    url as string,
    headers as map of string to string,
    body as bytes,
    lim as Limits) as Reply {
    def u as Url init parseUrl($url);
    # Build (and validate) the request before opening a socket, so an injected
    # header / path throws without dialing and nothing malformed hits the wire.
    def head as bytes init encoding.encode("utf-8", buildHead($method, $u, $headers, len($body)));
    def conn as net.Conn init dial($u, $lim);
    # Close the socket exactly once whether the exchange succeeds or throws: a
    # read timeout or a parse error must not leak the connection (a poller
    # hitting timeouts would otherwise exhaust file descriptors).
    defer net.close($conn);
    # Read one framed response (Content-Length / chunked / read-to-EOF, per RFC
    # 9112 6.3), then let the deferred net.close retire the socket. A server that
    # ignores our Connection: close and holds the socket open (Cisco appliances,
    # some proxies) still terminates here as soon as the framing says the body is
    # complete, instead of blocking until the idle timeout.
    return roundTrip($conn, $head, $body, $method, $lim);
}

# roundTrip writes one request and reads its response. writeIdle re-arms the
# write deadline per chunk; readSock arms each response read. A small body goes
# out with the head in one write; a large one is written apart, not copied onto
# the head.
func roundTrip(
    conn as net.Conn,
    head as bytes,
    body as bytes,
    method as string,
    lim as Limits) as Reply {
    try {
        if (len($body) <= WRITE_CHUNK_BYTES) {
            writeIdle($conn, binary.concat($head, $body), $lim);
        } else {
            writeIdle($conn, $head, $lim);
            writeIdle($conn, $body, $lim);
        }
    } catch (e) {
        if ($e.kind != "net") {
            throw $e;
        }
        # The server closed before it read the whole request: it may have answered
        # first (a 413 or a 401 for an upload it does not want).
        try {
            def early as Reply init readReply($conn, $lim.timeoutMs, $lim.limit, $method);
            $early.surplus = true;
            return $early;
        } catch (e2) {
            if (outranksWrite($e2.kind)) {
                throw $e2;
            }
        }
        throw $e;
    }
    return readReply($conn, $lim.timeoutMs, $lim.limit, $method);
}

# outranksWrite reports whether an error reading an early reply is thrown in
# place of the failed write that led to the read: a reached cap or a cancelled
# task. After any other the write error is the one that says what happened.
func outranksWrite(kind as string) as bool {
    return $kind == "limit" or $kind == "cancelled";
}

# textOf turns a BytesResponse into a text Response, decoding the body as
# UTF-8. Strict: a body that is not UTF-8 throws the HttpError that carries the
# response, so its status is not lost (a proxy's Latin-1 error page).
func textOf(r as BytesResponse) {
    def body as string;
    try {
        $body = encoding.decode("utf-8", $r.body);
    } catch (e) {
        throw HttpError{
            kind: "http",
            message: "http: response body is not valid UTF-8 (use the byte verbs); status " +
                convert.toString($r.status),
            status: $r.status,
            statusText: $r.statusText,
            headers: $r.headers,
            body: $r.body
        };
    }
    return Response{status: $r.status, statusText: $r.statusText, headers: $r.headers, body: $body};
}

/**
 * Send one HTTP request and return the response (default idle timeout and body
 * cap, full TLS verification): `send` with zero `Options`.
 * @param method {string} the HTTP method (e.g. "GET", "POST")
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none)
 * @param body {string} the request body ("" for no body)
 * @return {Response} the parsed response
 * @throws {Error} kind "http" if the response or the request is malformed, "limit" past a cap,
 *   "timeout", "closed" for a reply cut short, or a `net.NetError` (kind "net") when the network
 *   fails (see the module docs, "Errors")
 */
export func request(
    method as string,
    url as string,
    headers as map of string to string,
    body as string) as Response {
    return send($method, $url, $headers, $body, defaultOptions());
}

/**
 * GET a URL and return its body as raw `bytes` (the download shortcut):
 * `sendBytes` with zero `Options`.
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none)
 * @return {BytesResponse} the response with a raw bytes body
 * @throws {Error} as `send`
 */
export func getBytes(url as string, headers as map of string to string) as BytesResponse {
    def none as bytes;
    return sendBytes("GET", $url, $headers, $none, defaultOptions());
}

/**
 * Issue a GET request.
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none)
 * @return {Response} the parsed response
 */
export func get(url as string, headers as map of string to string) as Response {
    return request("GET", $url, $headers, "");
}

/**
 * Issue a POST request with `contentType` and `body`.
 * @param url {string} the absolute request URL
 * @param contentType {string} the Content-Type header value
 * @param body {string} the request body
 * @param headers {map of string to string} extra request headers ({} for none)
 * @return {Response} the parsed response
 */
export func post(
    url as string,
    contentType as string,
    body as string,
    headers as map of string to string) as Response {
    def h as map of string to string init replaceHeader($headers, "Content-Type", $contentType);
    return request("POST", $url, $h, $body);
}

/**
 * Issue a PUT request with `contentType` and `body`.
 * @param url {string} the absolute request URL
 * @param contentType {string} the Content-Type header value
 * @param body {string} the request body
 * @param headers {map of string to string} extra request headers ({} for none)
 * @return {Response} the parsed response
 */
export func put(
    url as string,
    contentType as string,
    body as string,
    headers as map of string to string) as Response {
    def h as map of string to string init replaceHeader($headers, "Content-Type", $contentType);
    return request("PUT", $url, $h, $body);
}

/**
 * Issue a PATCH request (a partial update) with `contentType` and `body`.
 * @param url {string} the absolute request URL
 * @param contentType {string} the Content-Type header value
 * @param body {string} the request body
 * @param headers {map of string to string} extra request headers ({} for none)
 * @return {Response} the parsed response
 */
export func patch(
    url as string,
    contentType as string,
    body as string,
    headers as map of string to string) as Response {
    def h as map of string to string init replaceHeader($headers, "Content-Type", $contentType);
    return request("PATCH", $url, $h, $body);
}

/**
 * Issue a DELETE request.
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none)
 * @return {Response} the parsed response
 */
export func delete(url as string, headers as map of string to string) as Response {
    return request("DELETE", $url, $headers, "");
}

/**
 * Issue a HEAD request (status and headers, no body).
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none)
 * @return {Response} the parsed response (empty body)
 */
export func head(url as string, headers as map of string to string) as Response {
    return request("HEAD", $url, $headers, "");
}

/**
 * Issue an OPTIONS request (capability probe; read the `Allow` header).
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none)
 * @return {Response} the parsed response
 */
export func options(url as string, headers as map of string to string) as Response {
    return request("OPTIONS", $url, $headers, "");
}

/**
 * Read a response header by name, case-insensitively.
 * @param resp {Response} the response to read from
 * @param name {string} the header name (case-insensitive)
 * @return {string} the header value, or "" if absent
 */
export func header(resp as Response, name as string) as string {
    def key as string init strings.lower($name);
    if (maps.has($resp.headers, $key)) {
        return $resp.headers[$key];
    }
    return "";
}

/**
 * Reports whether a request to `url` would cross the network in the clear:
 * true for `http://` to any host but a loopback one (127.0.0.0/8, `[::1]`,
 * `localhost`), false for `https://` and loopback `http://`. The host is read
 * the way a request reads it (userinfo cut at the last `@`), so
 * `http://127.0.0.1@evil.example/` is remote. Modules that send credentials
 * use it to refuse plain HTTP unless their caller sets `allowInsecureHttp`.
 * @param url {string} an http:// or https:// URL
 * @return {bool} true when credentials sent to `url` would be readable on the wire
 * @throws {Error} kind "http" for a URL a request would refuse (scheme, host, port)
 * @example
 * http.isCleartextRemote("http://192.0.2.7/api");   # true
 * http.isCleartextRemote("http://127.0.0.1:8080/"); # false
 */
export func isCleartextRemote(url as string) as bool {
    def u as Url init parseUrl($url);
    if ($u.scheme == "https") {
        return false;
    }
    def host as string init strings.lower($u.host);
    if ($host == "localhost" or $host == "[::1]") {
        return false;
    }
    return not regex.matches('^127(\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])){3}$', $host);
}

# --- request policy + persistent sessions --------------------------

# The default first-retry backoff (doubled per attempt) and the ceiling any
# single backoff is clamped to, so an adversarial Retry-After can't park the
# program for hours.
def const DEFAULT_BACKOFF_MS as int init 250;
def const MAX_BACKOFF_MS as int init 30000;

/**
 * Per-request policy for `send` and a persistent `Session`. The zero value (from
 * `http.defaultOptions()` or `def o as http.Options;`) is the safe default: the standard
 * timeout and body cap, TLS fully verified, and **no** redirect-following or
 * retrying (so a bare `send` behaves like `request`). Opt into a behaviour by
 * setting its field. A negative number in any field throws an `HttpError`.
 * @field timeoutMs {int} idle timeout for each read and each 16 KiB written, and the connect's
 *   deadline (0 = the 30 s default; `math.MAX_INT` = no idle timeout, the connect still giving up
 *   after 30 s)
 * @field maxBytes {int} response-body cap (0 = the 64 MiB default; `math.MAX_INT` = unlimited)
 * @field maxRedirects {int} how many 3xx redirects to follow (0 = none; the 3xx is returned)
 * @field maxRetries {int} how many times to retry a 429 / 5xx (0 = none), with exponential backoff
 *   honouring `Retry-After`; any method is retried, a `POST` too
 * @field backoffMs {int} base backoff for the first retry (0 = 250ms), doubled each attempt and
 *   capped at 30s
 * @field tlsOptions {net.TLSOptions} TLS verification options for `https://` (zero = full
 *   verification against the system roots)
 * @field allowInsecureRedirect {bool} follow a redirect from `https://` to plain `http://` (default
 *   false = throw an `HttpError` instead of sending the next request in the clear)
 * @field allowInsecureCrossOriginRedirect {bool} keep every header, the cookies and the client
 *   certificate across a redirect to a different origin (default false = keep only
 *   content-negotiation, caching and range headers)
 * @field socket {string} a Unix socket, `unix:/path`, to send every request to instead of the
 *   URL's host and port (as curl's `--unix-socket`); the URL still gives the scheme, the `Host`
 *   header, the path and the name TLS verifies. A redirect to another origin throws an
 *   `HttpError`. "" = none
 * @field deadlineMs {int} the most the whole call may take, in milliseconds, whatever `timeoutMs`
 *   allows each read: connecting, redirects, retries and their waits included. Past it kind
 *   "timeout". For a session it bounds each `exchange`, for `openStream` the stream up to its last
 *   byte. 0 (the default) and `math.MAX_INT` are none
 */
export def struct Options {
    timeoutMs as int,
    maxBytes as int,
    maxRedirects as int,
    maxRetries as int,
    backoffMs as int,
    tlsOptions as net.TLSOptions,
    allowInsecureRedirect as bool,
    allowInsecureCrossOriginRedirect as bool,
    socket as string,
    deadlineMs as int init 0
};

# Limits is an Options' timeout, body cap, TLS settings and socket as the wire
# code takes them: `timeoutMs` 0 is no idle timeout, `limit` -1 no body cap. `by`
# is the deadline of the call.
def struct Limits {
    timeoutMs as int,
    limit as int,
    tls as net.TLSOptions,
    socket as string,
    by as transport.Deadline
};

# optionFail throws the error for an Options field out of range.
func optionFail(field as string, value as int, meaning as string) {
    throw httpError("http: Options.{$field} must be >= 0 ({$meaning}), got {$value}");
}

# limitsOf checks an Options (a negative number throws) and resolves its
# timeout, cap and TLS settings: 0 is the default, math.MAX_INT none. The call's
# deadline starts here.
func limitsOf(o as Options) {
    if ($o.timeoutMs < 0) {
        optionFail("timeoutMs", $o.timeoutMs, "0 = the 30000 default, math.MAX_INT = none");
    }
    if ($o.maxBytes < 0) {
        optionFail("maxBytes", $o.maxBytes, "0 = the 64 MiB default, math.MAX_INT = unlimited");
    }
    if ($o.maxRedirects < 0) {
        optionFail("maxRedirects", $o.maxRedirects, "0 = none");
    }
    if ($o.maxRetries < 0) {
        optionFail("maxRetries", $o.maxRetries, "0 = none");
    }
    if ($o.backoffMs < 0) {
        optionFail("backoffMs", $o.backoffMs, "0 = the 250 default");
    }
    if ($o.deadlineMs < 0) {
        optionFail("deadlineMs", $o.deadlineMs, "0 = none");
    }
    # Only a Unix socket: a host:port would send a URL's request to another host.
    if ($o.socket != "" and
        (not strings.startsWith($o.socket, "unix:") or $o.socket == "unix:")) {
        throw httpError("http: Options.socket must be a unix: address (unix:/path)");
    }
    def lim as Limits;
    $lim.by = transport.deadlineIn($o.deadlineMs);
    $lim.socket = $o.socket;
    $lim.timeoutMs = $o.timeoutMs;
    if ($o.timeoutMs == 0) {
        $lim.timeoutMs = DEFAULT_TIMEOUT_MS;
    } elseif ($o.timeoutMs == math.MAX_INT) {
        $lim.timeoutMs = 0;
    }
    $lim.limit = $o.maxBytes;
    if ($o.maxBytes == 0) {
        $lim.limit = MAX_BODY_BYTES;
    } elseif ($o.maxBytes == math.MAX_INT) {
        $lim.limit = -1;
    }
    $lim.tls = $o.tlsOptions;
    return $lim;
}

/**
 * The zero `Options` (default timeout / cap, verified TLS, no redirects, no
 * retries), for inline use: `http.send(m, u, {}, "", http.defaultOptions())`.
 * Set fields on the result to opt into behaviour.
 * @return {Options} the default options
 */
export func defaultOptions() as Options {
    def o as Options;
    return $o;
}

/**
 * Build an `Authorization` value for HTTP Basic auth (base64 of "user:password"),
 * to pass as a request header. Mirrors `rest.basic`.
 * @param user {string} the username
 * @param pass {string} the password
 * @return {string} the "Basic <base64>" header value
 * @throws {Error} kind "http" for a user name holding `:`, which would read as the start of the
 *   password (RFC 7617)
 */
export func basic(user as string, pass as string) as string {
    if (strings.contains($user, ":")) {
        throw httpError("http: basic: the user name must not contain \":\"");
    }
    def creds as bytes init encoding.encode("utf-8", $user + ":" + $pass);
    return "Basic " + encoding.toText("base64", $creds);
}

# --- HTTP Digest authentication (RFC 7616, RFC 2617) -----------------

# One challenge of a `WWW-Authenticate` header: its scheme and its parameters
# (names lower-cased, quoted values unquoted).
def struct AuthChallenge {
    scheme as string,
    params as map of string to string
};

# The Digest algorithms answered, by their RFC 7616 names, with the `hash`
# algorithm each uses. Listed best first: the strongest offered is chosen.
def const DIGEST_ALGORITHMS as list of string init ["SHA-256", "SHA-256-SESS", "MD5", "MD5-SESS"];

# MAX_CHALLENGE caps the length of a WWW-Authenticate value read for a Digest
# challenge: real ones are a few hundred characters.
def const MAX_CHALLENGE as int init 16384;

# A control character: refused in anything written into the Authorization
# header, which a server could otherwise use to inject header lines.
def const DIGEST_CONTROL_RE as string init '[\x00-\x1f\x7f]';

func digestFail(message as string) {
    throw httpError("http: digest: " + $message);
}

# charAt is the one-character string at rune index i (strings are not
# indexable by position).
func charAt(text as string, i as int) {
    return $text[$i..$i + 1];
}

# A parameter value read from a challenge, and the position after it.
def struct ParamValue {
    value as string,
    next as int
};

# nextOf is the first position at or after `from` of `sub` in `text`, or
# len(text) when there is none.
func nextOf(text as string, sub as string, from as int) as int {
    def at as int init strings.indexOf($text, $sub, $from);
    if ($at < 0) {
        return len($text);
    }
    return $at;
}

# paramValue reads a quoted-string (backslash escapes undone) or a token from
# position i of a challenge header. It jumps from delimiter to delimiter with
# strings.indexOf, so a long value costs one scan, not a step per character.
func paramValue(header as string, i as int) as ParamValue {
    def n as int init len($header);
    def k as int init $i;
    if ($k >= $n or charAt($header, $k) != "\"") {
        $k = lowerOf(nextOf($header, ",", $k), nextOf($header, " ", $k));
        return ParamValue{value: $header[$i..$k], next: $k};
    }
    $k = $k + 1;
    def parts as list of string init [];
    def quote as int init nextOf($header, "\"", $k);
    while ($k < $n) {
        # Searched again only when the last escape was the quote itself.
        if ($quote < $k) {
            $quote = nextOf($header, "\"", $k);
        }
        def slash as int init nextOf($header, "\\", $k);
        if ($slash >= $quote) {
            $parts[] = $header[$k..$quote];
            $k = $quote;
            break;
        }
        $parts[] = $header[$k..$slash];
        if ($slash + 1 < $n) {
            # an escaped character, taken as it is
            $parts[] = $header[$slash + 1..$slash + 2];
            $k = $slash + 2;
        } else {
            # a lone backslash at the end stays
            $parts[] = "\\";
            $k = $n;
        }
    }
    return ParamValue{value: strings.join($parts, ""), next: $k + 1};
}

/**
 * Split a `WWW-Authenticate` value into its challenges. Several challenges
 * may share one value (and do, when repeated headers are joined with ", "),
 * so the scan tells a new scheme from a parameter by the `=` after it; commas
 * inside quoted strings do not split.
 * @param header {string} the header value
 * @return {list of AuthChallenge} the challenges in order
 */
func authChallenges(header as string) {
    def out as list of AuthChallenge init [];
    def n as int init len($header);
    def i as int init 0;
    while ($i < $n) {
        while ($i < $n and
            (charAt($header, $i) == " " or charAt($header, $i) == "," or
            charAt($header, $i) == "\t")) {
            $i = $i + 1;
        }
        if ($i >= $n) {
            break;
        }
        def start as int init $i;
        while ($i < $n) {
            def c as string init charAt($header, $i);
            if ($c == " " or $c == "," or $c == "=" or $c == "\t") {
                break;
            }
            $i = $i + 1;
        }
        def word as string init $header[$start..$i];
        def j as int init $i;
        while ($j < $n and (charAt($header, $j) == " " or charAt($header, $j) == "\t")) {
            $j = $j + 1;
        }
        if ($j < $n and charAt($header, $j) == "=" and len($out) > 0) {
            # A parameter of the current challenge (or a token68's padding).
            $i = $j + 1;
            while ($i < $n and (charAt($header, $i) == " " or charAt($header, $i) == "\t")) {
                $i = $i + 1;
            }
            def v as ParamValue init paramValue($header, $i);
            $i = $v.next;
            def value as string init $v.value;
            def last as int init len($out) - 1;
            $out[$last].params[strings.lower($word)] = $value;
        } elseif ($word != "") {
            $out[] = AuthChallenge{scheme: $word, params: {}};
        } else {
            $i = $i + 1;
        }
    }
    return $out;
}

/**
 * The Digest challenge to answer: the one with the strongest supported
 * algorithm (SHA-256 before MD5) whose `qop`, if any, offers `auth` or
 * `auth-int`.
 * @param header {string} the `WWW-Authenticate` value
 * @return {AuthChallenge} the challenge
 * @throws {Error} kind "http" when no Digest challenge can be answered, "limit"
 *   for a value longer than MAX_CHALLENGE
 */
func pickDigest(header as string) {
    if (len($header) > MAX_CHALLENGE) {
        throw Error{
            kind: "limit",
            message: "http: digest: WWW-Authenticate exceeds {MAX_CHALLENGE} characters"
        };
    }
    def best as AuthChallenge init AuthChallenge{scheme: "", params: {}};
    def rank as int init len(DIGEST_ALGORITHMS);
    for (def c in authChallenges($header)) {
        if (strings.lower($c.scheme) != "digest" or not maps.has($c.params, "nonce")) {
            continue;
        }
        def alg as string init "MD5";
        if (maps.has($c.params, "algorithm")) {
            $alg = strings.upper($c.params["algorithm"]);
        }
        def r as int init lists.indexOf(DIGEST_ALGORITHMS, $alg);
        if ($r < 0 or $r >= $rank) {
            continue;
        }
        if (maps.has($c.params, "qop")) {
            def offered as list of string init [];
            for (def q in strings.split($c.params["qop"], ",")) {
                $offered[] = strings.lower(strings.trim($q));
            }
            if (not lists.contains($offered, "auth") and not lists.contains($offered, "auth-int")) {
                continue;
            }
        }
        $best = $c;
        $best.params["algorithm"] = $alg;
        $rank = $r;
    }
    if ($best.scheme == "") {
        digestFail("no Digest challenge with a supported algorithm (SHA-256, MD5) and qop");
    }
    return $best;
}

# digestHex is H(text): the lower-case hex digest of its UTF-8 bytes.
func digestHex(text as string, algorithm as string) {
    def alg as string init "md5";
    if (strings.startsWith($algorithm, "SHA-256")) {
        $alg = "sha256";
    }
    return encoding.toText("hex", hash.compute($alg, encoding.encode("utf-8", $text)));
}

# digestQuote writes a quoted-string, escaping `\` and `"`.
func digestQuote(text as string) {
    return "\"" + strings.replace(strings.replace($text, "\\", "\\\\"), "\"", "\\\"") + "\"";
}

/**
 * The Authorization value answering one Digest challenge, with a given client
 * nonce (`digestAuthorization` draws a random one).
 * @param c {AuthChallenge} the challenge, from `pickDigest`
 * @param method {string} the request method
 * @param target {string} the request target as sent (path and query)
 * @param user {string} the user name
 * @param password {string} the password
 * @param body {string} the request body (hashed for `qop=auth-int`)
 * @param cnonce {string} the client nonce
 * @return {string} the header value
 */
func digestAnswer(
    c as AuthChallenge,
    method as string,
    target as string,
    user as string,
    password as string,
    body as string,
    cnonce as string) {
    def realm as string init "";
    if (maps.has($c.params, "realm")) {
        $realm = $c.params["realm"];
    }
    def nonce as string init $c.params["nonce"];
    def opaque as string init "";
    if (maps.has($c.params, "opaque")) {
        $opaque = $c.params["opaque"];
    }
    # Every value written back into the header: a server-sent CR / LF here
    # would inject header lines into our request.
    if (regex.matches(DIGEST_CONTROL_RE, $realm + $nonce + $opaque + $user + $target)) {
        digestFail("a control character in the challenge, the user name or the target");
    }
    def alg as string init $c.params["algorithm"];
    def ha1 as string init digestHex($user + ":" + $realm + ":" + $password, $alg);
    if (strings.endsWith($alg, "-SESS")) {
        $ha1 = digestHex($ha1 + ":" + $nonce + ":" + $cnonce, $alg);
    }
    def qop as string init "";
    if (maps.has($c.params, "qop")) {
        def offered as list of string init [];
        for (def q in strings.split($c.params["qop"], ",")) {
            $offered[] = strings.lower(strings.trim($q));
        }
        $qop = "auth";
        if (not lists.contains($offered, "auth")) {
            $qop = "auth-int";
        }
    }
    def ha2 as string init digestHex($method + ":" + $target, $alg);
    if ($qop == "auth-int") {
        $ha2 = digestHex($method + ":" + $target + ":" + digestHex($body, $alg), $alg);
    }
    def nc as string init "00000001";
    def response as string init "";
    if ($qop == "") {
        # RFC 2069 form: a server that offers no qop.
        $response = digestHex($ha1 + ":" + $nonce + ":" + $ha2, $alg);
    } else {
        $response = digestHex(
            $ha1 + ":" + $nonce + ":" + $nc + ":" + $cnonce + ":" + $qop + ":" + $ha2,
            $alg);
    }
    def name as string init digestQuote($user);
    def userhash as bool init maps.has($c.params, "userhash") and
        strings.lower($c.params["userhash"]) == "true";
    if ($userhash) {
        $name = digestQuote(digestHex($user + ":" + $realm, $alg));
    }
    def parts as list of string init [
        "username=" + $name,
        "realm=" + digestQuote($realm),
        "uri=" + digestQuote($target),
        "algorithm=" + $alg,
        "nonce=" + digestQuote($nonce)
    ];
    if ($qop != "") {
        $parts[] = "nc=" + $nc;
        $parts[] = "cnonce=" + digestQuote($cnonce);
        $parts[] = "qop=" + $qop;
    }
    $parts[] = "response=" + digestQuote($response);
    if ($opaque != "") {
        $parts[] = "opaque=" + digestQuote($opaque);
    }
    if ($userhash) {
        $parts[] = "userhash=true";
    }
    return "Digest " + strings.join($parts, ", ");
}

/**
 * Build an `Authorization` value answering a Digest challenge (RFC 7616; the
 * RFC 2617 / 2069 forms too). Picks the strongest supported challenge
 * (SHA-256, then SHA-256-sess, MD5, MD5-sess), `qop=auth` when offered, else
 * `auth-int` (which hashes `body`), with a fresh random client nonce and
 * `nc=00000001`. For a request made with `sendBytes`, a `Session` or any
 * other call: `sendDigestAuth` does the whole round trip for `send`.
 * @param challenge {string} the 401 response's `WWW-Authenticate` value
 * @param method {string} the method of the request to authenticate
 * @param url {string} its URL; the `uri` answered is its request target
 * @param user {string} the user name
 * @param password {string} the password
 * @param body {string} the request body ("" for none)
 * @return {string} the header value, "Digest username=..."
 * @throws {Error} kind "http" when no Digest challenge can be answered, or a
 *   value would put a control character into the header; "limit" for a challenge
 *   longer than 16384 characters
 */
export func digestAuthorization(
    challenge as string,
    method as string,
    url as string,
    user as string,
    password as string,
    body as string) as string {
    def c as AuthChallenge init pickDigest($challenge);
    def cnonce as string init encoding.toText("hex", crypto.randBytes(16));
    return digestAnswer($c, $method, parseUrl($url).path, $user, $password, $body, $cnonce);
}

/**
 * `send` with HTTP Digest authentication: the request goes out without
 * credentials, and a `401` carrying a Digest challenge is answered once (and
 * once more when the server reports the nonce `stale`). Any other response,
 * a 401 offering only another scheme included, is returned as is.
 *
 * The challenge round follows no redirect, so the credentials answer the URL
 * given and no other origin; a 3xx there is returned to the caller. The
 * authenticated request then uses `options` in full (redirects, retries),
 * and `send` drops `Authorization` on a cross-origin hop. The body is sent
 * with both requests.
 * @param method {string} the HTTP method
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none); an
 *   `Authorization` among them is replaced
 * @param body {string} the request body ("" for none)
 * @param user {string} the user name
 * @param password {string} the password
 * @param options? {Options} the request policy; left out, the defaults
 * @return {Response} the final response
 * @throws {Error} kind "http" as `send`, or as `digestAuthorization`
 */
export func sendDigestAuth(
    method as string,
    url as string,
    headers as map of string to string,
    body as string,
    user as string,
    password as string,
    options? as Options) as Response {
    def plain as map of string to string init {};
    for (def k in $headers) {
        if (strings.lower($k) != "authorization") {
            $plain[$k] = $headers[$k];
        }
    }
    def first as Options init $options;
    $first.maxRedirects = 0;
    # One deadline for all rounds.
    def lim as Limits init limitsOf($options);
    def raw as bytes init encoding.encode("utf-8", $body);
    def r as Response init textOf(sendPolicy($method, $url, $plain, $raw, $first, $lim));
    def tries as int init 0;
    while ($r.status == 401 and $tries < 2) {
        def challenge as string init header($r, "WWW-Authenticate");
        def c as AuthChallenge;
        try {
            $c = pickDigest($challenge);
        } catch (e) {
            if ($e.kind != "http") {
                throw $e;
            }
            # No Digest challenge (Basic only, or none): the 401 is the answer.
            return $r;
        }
        # A second round only for a stale nonce: a wrong password stays a 401.
        if ($tries == 1 and
            not (maps.has($c.params, "stale") and strings.lower($c.params["stale"]) == "true")) {
            return $r;
        }
        def authed as map of string to string init $plain;
        $authed["Authorization"] = digestAuthorization(
            $challenge,
            $method,
            $url,
            $user,
            $password,
            $body);
        $r = textOf(sendPolicy($method, $url, $authed, $raw, $options, $lim));
        $tries = $tries + 1;
    }
    return $r;
}

# isAllDigits reports whether s is one or more ASCII digits (a numeric header).
func isAllDigits(s as string) {
    return regex.matches('^[0-9]+$', $s);
}

# --- cookie jar (private) ------------------------------------------
# A deliberately small, session-scoped jar: cookie name -> value, no domain /
# path / expiry scoping. It preserves *multiple* Set-Cookie lines (read from the
# raw header block, before parseHeaders comma-folds them) so no cookie is lost,
# and replays them as one `Cookie` header. A full RFC 6265 store (attribute
# scoping, expiry) is a documented follow-up.

# MAX_COOKIES caps the cookies of a jar (kind "limit" past it): the 3000 RFC 6265
# asks a client to hold for all sites together.
def const MAX_COOKIES as int init 3000;

# jarAdd stores one Set-Cookie line's name=value (attributes after the first ";"
# are ignored), returning the updated jar.
func jarAdd(jar as map of string to string, setCookie as string) {
    def pair as string init $setCookie;
    def semi as int init strings.indexOf($setCookie, ";");
    if ($semi >= 0) {
        $pair = $setCookie[..$semi];
    }
    def eq as int init strings.indexOf($pair, "=");
    if ($eq < 0) {
        return $jar;
    }
    def name as string init strings.trim($pair[..$eq]);
    if (len($name) == 0) {
        return $jar;
    }
    def out as map of string to string init $jar;
    $out[$name] = strings.trim($pair[$eq + 1..]);
    if (len($out) > MAX_COOKIES) {
        throw Error{kind: "limit", message: "http: more than {MAX_COOKIES} cookies"};
    }
    return $out;
}

# jarAddAll stores every Set-Cookie line of a response. The loop runs over a
# local outside any `try`: only there does `$jar = jarAdd($jar, ...)` hand the
# jar over without a copy.
func jarAddAll(jar as map of string to string, setCookies as list of string) {
    def out as map of string to string init $jar;
    for (def sc in $setCookies) {
        $out = jarAdd($out, $sc);
    }
    return $out;
}

# jarHeader renders the jar as a "Cookie: a=1; b=2" value ("" when empty).
func jarHeader(jar as map of string to string) as string {
    # Joined once: a string grown per cookie is quadratic in their count.
    def pairs as list of string init [];
    for (def k in $jar) {
        $pairs[] = $k + "=" + $jar[$k];
    }
    return strings.join($pairs, "; ");
}

# withCookies returns a copy of headers with a Cookie header set from the jar,
# unless the caller already supplied one (their value wins).
func withCookies(headers as map of string to string, jar as map of string to string) {
    def out as map of string to string init $headers;
    def cookieHdr as string init jarHeader($jar);
    if (len($cookieHdr) > 0 and not hasHeaderCI($out, "cookie")) {
        $out["Cookie"] = $cookieHdr;
    }
    return $out;
}

# --- redirect + retry (private) ------------------------------------

# isRedirect reports whether a status is one this client follows.
func isRedirect(status as int) {
    return $status == 301 or $status == 302 or $status == 303 or
        $status == 307 or $status == 308;
}

# isRetryable reports whether a status warrants a backoff-retry (429 or any 5xx).
func isRetryable(status as int) {
    return $status == 429 or ($status >= 500 and $status <= 599);
}

# retryDelayMs computes the backoff for `attempt` (0-based): base * 2^attempt,
# raised to the server's Retry-After (retryAfterMs) when it asked for longer,
# and clamped to MAX_BACKOFF_MS.
func retryDelayMs(resp as BytesResponse, attempt as int, baseMs as int) {
    def base as int init $baseMs;
    if ($base <= 0) {
        $base = DEFAULT_BACKOFF_MS;
    }
    def delay as int init $base;
    def k as int init 0;
    # Stop doubling at the ceiling: many attempts would overflow an int.
    while ($k < $attempt and $delay < MAX_BACKOFF_MS) {
        $delay = $delay * 2;
        $k = $k + 1;
    }
    if (maps.has($resp.headers, "retry-after")) {
        def raMs as int init retryAfterMs(strings.trim($resp.headers["retry-after"]));
        if ($raMs > $delay) {
            $delay = $raMs;
        }
    }
    if ($delay > MAX_BACKOFF_MS) {
        $delay = MAX_BACKOFF_MS;
    }
    return $delay;
}

# retryAfterMs reads a Retry-After value (RFC 9110 10.2.3) as a wait in
# milliseconds, at most MAX_BACKOFF_MS: delay-seconds, or an HTTP-date, which
# is a wait until then and 0 when it has passed. -1 when the value is
# malformed, so the caller treats it as absent. `time` holds dates up to the
# year 2262 only; a later one is past the cap anyway. Leading zeros do not
# count towards a delay's length: `0000001` is 1 s.
func retryAfterMs(value as string) {
    if (isAllDigits($value)) {
        def digits as string init regex.replace('^0+', $value, "");
        if ($digits == "") {
            return 0;
        }
        # A long number is past the ceiling anyway, and would overflow.
        if (len($digits) > 6) {
            return MAX_BACKOFF_MS;
        }
        return lowerOf(convert.toInt($digits) * 1000, MAX_BACKOFF_MS);
    }
    def stamp as string init httpDateStamp($value);
    if ($stamp == "") {
        return -1;
    }
    def year as int init convert.toInt($stamp[7..11]);
    if ($year < 1970) {
        return 0;
    }
    if ($year >= 2262) {
        return MAX_BACKOFF_MS;
    }
    def at as time.Time;
    try {
        $at = time.parse($stamp, "%d %b %Y %H:%M:%S");
    } catch (e) {
        # an impossible date (31 Feb) or a leap second: malformed
        return -1;
    }
    def ms as int init time.milliseconds(time.sub($at, time.now()));
    if ($ms <= 0) {
        return 0;
    }
    return lowerOf($ms, MAX_BACKOFF_MS);
}

# lowerOf returns the smaller of two ints.
func lowerOf(a as int, b as int) {
    if ($a < $b) {
        return $a;
    }
    return $b;
}

def const HTTP_MONTHS as string init '(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)';
def const HTTP_CLOCK as string init '([0-9]{2}:[0-9]{2}:[0-9]{2})';

# httpDateStamp reads an HTTP-date (RFC 9110 5.6.7) as "DD Mon YYYY HH:MM:SS"
# (GMT), or "" when it is none: the IMF-fixdate `Sun, 06 Nov 1994 08:49:37
# GMT`, and the two obsolete forms a recipient must accept, RFC 850's `Sunday,
# 06-Nov-94 08:49:37 GMT` and asctime's `Sun Nov  6 08:49:37 1994`. Names are
# case-sensitive, as the grammar says. A two-digit year more than 50 years
# ahead is the most recent past year with those digits.
func httpDateStamp(value as string) {
    def m as regex.Match init regex.find(
        '^(Mon|Tue|Wed|Thu|Fri|Sat|Sun), ([0-9]{2}) ' + HTTP_MONTHS + ' ([0-9]{4}) ' + HTTP_CLOCK +
            ' GMT$',
        $value);
    if ($m.start >= 0) {
        return $m.groups[1] + " " + $m.groups[2] + " " + $m.groups[3] + " " + $m.groups[4];
    }
    $m = regex.find(
        '^(Monday|Tuesday|Wednesday|Thursday|Friday|Saturday|Sunday), ([0-9]{2})-' + HTTP_MONTHS +
            '-([0-9]{2}) ' + HTTP_CLOCK + ' GMT$',
        $value);
    if ($m.start >= 0) {
        def now as int init time.year(time.utc());
        def year as int init $now - $now % 100 + convert.toInt($m.groups[3]);
        if ($year > $now + 50) {
            $year = $year - 100;
        } elseif ($year <= $now - 50) {
            $year = $year + 100;
        }
        return $m.groups[1] + " " + $m.groups[2] + " " + convert.toString($year) + " " +
            $m.groups[4];
    }
    $m = regex.find(
        '^(Mon|Tue|Wed|Thu|Fri|Sat|Sun) ' + HTTP_MONTHS + ' ( [1-9]|[0-9]{2}) ' + HTTP_CLOCK +
            ' ([0-9]{4})$',
        $value);
    if ($m.start >= 0) {
        def day as string init $m.groups[2];
        if (strings.startsWith($day, " ")) {
            $day = "0" + $day[1..];
        }
        return $day + " " + $m.groups[1] + " " + $m.groups[4] + " " + $m.groups[3];
    }
    return "";
}

# originOf returns the "scheme://host[:port]" of a URL (its origin).
func originOf(url as string) {
    def u as Url init parseUrl($url);
    return $u.scheme + "://" + hostHeader($u);
}

# resolveLocation resolves a Location value against the current URL per RFC
# 3986 section 5 (`uri.resolve`): an absolute URL is used as-is, `//host/p`
# keeps the current scheme, and a relative one (`../x`, `?page=2`) resolves
# against the current path, dot segments removed. A Location that is no URI
# reference is a malformed response, kind "http".
func resolveLocation(curUrl as string, loc as string) {
    try {
        return uri.resolve($curUrl, strings.trim($loc));
    } catch (e) {
        if ($e.kind != "uri") {
            throw $e;
        }
        throw httpError("http: malformed redirect Location");
    }
}

# isDowngrade reports whether a redirect leaves https for plain http.
func isDowngrade(curUrl as string, nextUrl as string) {
    def a as Url init parseUrl($curUrl);
    def b as Url init parseUrl($nextUrl);
    return $a.scheme == "https" and $b.scheme == "http";
}

# CROSS_ORIGIN_HEADERS are the only request headers (lowercase) that survive a
# redirect to a different origin: content negotiation, caching and range
# headers that carry nothing a server could abuse. Any other header may hold a
# secret (`PRIVATE-TOKEN`, `X-API-Key`, `api-key`, ...), and a caller-set `Host`
# names the old server, so both are dropped.
def const CROSS_ORIGIN_HEADERS as list of string init [
    "accept",
    "accept-encoding",
    "accept-language",
    "cache-control",
    "content-language",
    "content-type",
    "if-match",
    "if-modified-since",
    "if-none-match",
    "if-range",
    "if-unmodified-since",
    "pragma",
    "range",
    "user-agent"
];

# stripCredentialHeaders returns a copy of headers holding only those in
# CROSS_ORIGIN_HEADERS (case-insensitive). Applied before a cross-origin redirect
# hop so a hostile server cannot redirect a credentialed request to an attacker
# origin and harvest a token or cookie in whatever header it travels.
func stripCredentialHeaders(headers as map of string to string) {
    def out as map of string to string init {};
    for (def k in $headers) {
        if (lists.contains(CROSS_ORIGIN_HEADERS, strings.lower($k))) {
            $out[$k] = $headers[$k];
        }
    }
    return $out;
}

# withoutContent is the headers less the ones that describe a request's body
# (Content-Type, Content-Encoding, ...), for a redirect that drops it (RFC 9110
# 15.4).
func withoutContent(headers as map of string to string) {
    def out as map of string to string init {};
    for (def k in $headers) {
        if (not strings.startsWith(strings.lower($k), "content-")) {
            $out[$k] = $headers[$k];
        }
    }
    return $out;
}

# sendOnce runs one request through the retry loop (no redirects): it dials,
# sends (Connection: close), and retries a 429 / 5xx up to opts.maxRetries with
# backoff. Returns the raw response bytes.
func sendOnce(
    method as string,
    url as string,
    headers as map of string to string,
    body as bytes,
    opts as Options,
    lim as Limits) as Reply {
    def attempt as int init 0;
    while (true) {
        def reply as Reply init sendCore($method, $url, $headers, $body, $lim);
        if ($attempt >= $opts.maxRetries or not isRetryable($reply.status)) {
            return $reply;
        }
        def waitMs as int init retryDelayMs(responseOf($reply), $attempt, $opts.backoffMs);
        time.sleep(time.fromMilliseconds(transport.timeLeft($lim.by, $waitMs, "http")));
        $attempt = $attempt + 1;
    }
    return sendCore($method, $url, $headers, $body, $lim);
}

# sendPolicy is send / sendBytes: the request policy over a bytes body,
# returning the final response with its raw body. Without redirects or retries
# it is the bare one-shot request, parsed once. `lim` is limitsOf($options).
func sendPolicy(
    method as string,
    url as string,
    headers as map of string to string,
    body as bytes,
    options as Options,
    lim as Limits) {
    if ($options.maxRedirects == 0 and $options.maxRetries == 0) {
        return responseOf(sendCore($method, $url, $headers, $body, $lim));
    }
    def curMethod as string init $method;
    def curUrl as string init $url;
    def curBody as bytes init $body;
    # curHeaders is sanitized (only CROSS_ORIGIN_HEADERS kept) on a cross-origin hop.
    def curHeaders as map of string to string init $headers;
    def redirectsLeft as int init $options.maxRedirects;
    def jar as map of string to string init {};
    while (true) {
        def reply as Reply init sendOnce(
            $curMethod,
            $curUrl,
            withCookies($curHeaders, $jar),
            $curBody,
            $options,
            $lim);
        def r as BytesResponse init responseOf($reply);
        $jar = jarAddAll($jar, $reply.fields.setCookies);
        def follow as bool init isRedirect($r.status) and $redirectsLeft > 0 and
            maps.has($r.headers, "location");
        if (not $follow) {
            return $r;
        }
        def nextUrl as string init resolveLocation($curUrl, $r.headers["location"]);
        # An https -> http hop would send the next request (path, and the body
        # on a 307 / 308) unencrypted; refuse it unless the caller opted in.
        if (not $options.allowInsecureRedirect and isDowngrade($curUrl, $nextUrl)) {
            throw httpError("http: refused redirect from https:// to http://");
        }
        # A redirect to a different origin drops every header that may carry a
        # credential, the cookie jar (whose entries are unscoped) and the client
        # certificate, unless the caller explicitly opted into cross-origin
        # credential forwarding.
        def crossOrigin as bool init originOf($nextUrl) != originOf($curUrl);
        # The socket is one server; the other origin is not behind it, and a
        # local service must not make this client dial out.
        if ($crossOrigin and $lim.socket != "") {
            throw httpError("http: refused redirect to another origin from Options.socket");
        }
        if ($crossOrigin and not $options.allowInsecureCrossOriginRedirect) {
            $curHeaders = stripCredentialHeaders($curHeaders);
            $jar = {};
            def none as bytes;
            $lim.tls.certPem = $none;
            $lim.tls.keyPem = $none;
        }
        $curUrl = $nextUrl;
        # A HEAD stays one (RFC 9110 15.4.4): as a GET it would bring a body.
        if (($r.status == 303 and strings.upper($curMethod) != "HEAD") or
            (($r.status == 301 or $r.status == 302) and $curMethod == "POST")) {
            $curMethod = "GET";
            $curBody = $curBody[0..0];
            $curHeaders = withoutContent($curHeaders);
        }
        $redirectsLeft = $redirectsLeft - 1;
    }
    return BytesResponse{status: 0, statusText: "", headers: {}, body: $body[0..0]};
}

/**
 * Send a request with a policy: follow up to `options.maxRedirects` 3xx
 * redirects, retry a 429 / 5xx up to `options.maxRetries` with exponential
 * backoff (honouring `Retry-After`, seconds or an HTTP-date), and carry cookies across the
 * redirect chain (at most 3000 of them, kind "limit" past that). A `303` (and a
 * `301`/`302` on a `POST`) becomes a bodyless `GET`, except that a `HEAD` stays
 * one; `307`/`308` preserve the method and body. With a zero `Options` it is a
 * one-shot request, exactly like `request`.
 * @param method {string} the HTTP method
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none)
 * @param body {string} the request body ("" for none), sent UTF-8-encoded
 * @param options? {Options} the request policy; left out, the defaults
 * @return {Response} the final response (after any redirects / retries)
 * @throws {Error} kind "http" if the response or the request is malformed or `options` is out of
 *   range, "limit" past a cap, "timeout", "closed" for a reply cut short, or a `net.NetError` (kind
 *   "net") when the network fails (see the module docs, "Errors")
 */
export func send(
    method as string,
    url as string,
    headers as map of string to string,
    body as string,
    options? as Options) as Response {
    def raw as bytes init encoding.encode("utf-8", $body);
    return textOf(sendPolicy($method, $url, $headers, $raw, $options, limitsOf($options)));
}

/**
 * `send` with a **raw `bytes` body** and a `BytesResponse`: the body goes onto
 * the wire byte-for-byte (a `multipart/form-data` file upload, a protobuf) and
 * the response body comes back undecoded (a `.tar.gz`, an image). Redirects,
 * retries and cookies as `send`.
 * @param method {string} the HTTP method
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none; set your own Content-Type)
 * @param body {bytes} the raw request body (empty for none)
 * @param options? {Options} the request policy; left out, the defaults
 * @return {BytesResponse} the final response, its body raw bytes
 * @throws {Error} as `send`
 * @example
 * def o as http.Options;
 * $o.maxBytes = math.MAX_INT;   # a large download: no body cap
 * def none as bytes;
 * def r as http.BytesResponse init http.sendBytes("GET", $url, {}, $none, $o);
 */
export func sendBytes(
    method as string,
    url as string,
    headers as map of string to string,
    body as bytes,
    options? as Options) as BytesResponse {
    return sendPolicy($method, $url, $headers, $body, $options, limitsOf($options));
}

# --- framed read for keep-alive (private) --------------------------
# The one-shot path reads to EOF (the server sends Connection: close). A
# persistent connection never EOFs between responses, so a reused socket must be
# read one response at a time, framed by Content-Length or chunked encoding.

# readSock does one buffered read, re-arming the idle deadline first. Empty means
# EOF.
func readSock(conn as net.Conn, timeoutMs as int) {
    armIdle($conn, $timeoutMs);
    return net.readBytes($conn, 4096);
}

# armIdle sets the connection's idle timeout to timeoutMs (0: none), so every
# read, a whole-body net.readN / net.readAll included, fails on a stall of
# timeoutMs while a slow but steady transfer runs on.
func armIdle(conn as net.Conn, timeoutMs as int) {
    if ($timeoutMs > 0) {
        net.setIdleTimeout($conn, $timeoutMs);
        return;
    }
    net.setIdleTimeout($conn, 0);
}

# capGuard throws when a body's size passes a positive cap (limit <= 0 is
# unlimited). A body of exactly `limit` bytes is within it.
func capGuard(size as int, limit as int) {
    if ($limit > 0 and $size > $limit) {
        throw Error{kind: "limit", message: "http: response body exceeds {$limit} bytes"};
    }
}

# chunkGuard checks a chunked body after a read: its declared data against the
# body cap, and its framing (`wire` bytes read past the head, less the data
# declared so far) against max(limit, MAX_HEADER_BYTES). An unlimited body gets
# no framing bound either: its data is unbounded already, and a long stream of
# small chunks has framing to match. Data declared but not yet received only
# lowers the framing figure, so the check is never stricter than the framing.
func chunkGuard(scan as ChunkScan, wire as int, limit as int) {
    if ($limit <= 0) {
        return;
    }
    capGuard($scan.data, $limit);
    def allowance as int init MAX_HEADER_BYTES;
    if ($limit > $allowance) {
        $allowance = $limit;
    }
    if ($wire - $scan.data > $allowance) {
        throw Error{kind: "limit", message: "http: chunked framing exceeds {$allowance} bytes"};
    }
}

# headGuard throws when a response head (status line and headers) passes
# MAX_HEADER_BYTES.
func headGuard(size as int) {
    if ($size > MAX_HEADER_BYTES) {
        throw Error{
            kind: "limit",
            message: "http: response headers exceed {MAX_HEADER_BYTES} bytes"
        };
    }
}

# LF ends a chunk-size or trailer line (its CR is trimmed with the line).
def const LF as bytes init encoding.encode("utf-8", "\n");

# MAX_CHUNK_LINE caps a chunk-size or trailer line, so a server cannot grow
# one without end.
def const MAX_CHUNK_LINE as int init 8192;

# MAX_INTERIM caps the 1xx responses skipped before the final one.
def const MAX_INTERIM as int init 32;

# MAX_CHUNKS caps the chunks of a chunked body. Each chunk costs a size line,
# its data and its CRLF in the interpreter, so a peer streaming 1-byte chunks
# would hold a read for minutes while every byte arrives in time. A body
# capped below 16 MiB gets one chunk per 16 bytes of its cap (at least 1024).
def const MAX_CHUNKS as int init 1048576;
def const MIN_CHUNKS as int init 1024;

# chunkCap is the chunk cap of a body capped at `limit` (<= 0: unlimited).
func chunkCap(limit as int) as int {
    if ($limit <= 0 or $limit // 16 >= MAX_CHUNKS) {
        return MAX_CHUNKS;
    }
    if ($limit // 16 < MIN_CHUNKS) {
        return MIN_CHUNKS;
    }
    return $limit // 16;
}

func chunkCapError(max as int) as Error {
    return Error{kind: "limit", message: "http: chunked body has more than {$max} chunks"};
}

# The states of a ChunkScan.
def const CHUNK_SIZE as int init 0;
def const CHUNK_DATA as int init 1;
def const CHUNK_TRAILER as int init 2;
def const CHUNK_DONE as int init 3;
def const CHUNK_CRLF as int init 4;

# ChunkScan decodes a chunked body as it arrives, read by read, so the reader
# knows when the terminal chunk and its trailers are complete and holds the
# decoded data without a second pass. `mode` is CHUNK_SIZE while reading a size
# line, CHUNK_DATA inside chunk data, CHUNK_CRLF in the CRLF after it,
# CHUNK_TRAILER in the trailers and CHUNK_DONE when done; `remaining` counts
# the data or CRLF bytes still to come. `line` holds a size or trailer line
# split across reads. `data` sums the chunk sizes declared so far: the decoded
# body length the cap is checked against, known as soon as a size line arrives,
# before its data is read. `parts` holds the decoded data. `surplus` is set when
# bytes followed the last chunk's trailers.
def struct ChunkScan {
    mode as int,
    remaining as int,
    line as bytes,
    data as int,
    chunks as int,
    maxChunks as int,
    parts as list of bytes,
    surplus as bool
};

# newChunkScan starts a ChunkScan allowing `maxChunks` chunks.
func newChunkScan(maxChunks as int) as ChunkScan {
    def empty as bytes;
    return ChunkScan{
        mode: CHUNK_SIZE,
        remaining: 0,
        line: $empty,
        data: 0,
        chunks: 0,
        maxChunks: $maxChunks,
        parts: [],
        surplus: false
    };
}

# chunkLine is a complete size or trailer line: the bytes held over from
# earlier reads plus b[from:lf], which must end in CR (a bare LF is malformed),
# without the CR.
func chunkLine(held as bytes, b as bytes, from as int, lf as int) as string {
    if (len($held) + $lf - $from > MAX_CHUNK_LINE) {
        throw Error{kind: "limit", message: "chunk size or trailer line too long"};
    }
    def text as string;
    if (len($held) == 0) {
        $text = bytesToStr($b, $from, $lf);
    } else {
        def whole as bytes init binary.concat($held, $b[$from..$lf]);
        $text = bytesToStr($whole, 0, len($whole));
    }
    if (not strings.endsWith($text, "\r")) {
        throw httpError("malformed chunk: line not ended by CRLF");
    }
    return $text[..len($text) - 1];
}

# scanChunks advances a ChunkScan over `b` from offset `from` and returns it.
# Data is cut out by arithmetic, and only size and trailer lines are looked
# at, so a read costs its own length. It updates `st` in place: call it as
# `$scan = scanChunks($scan, ...)`, which hands the scan over without a copy.
func scanChunks(st as ChunkScan, b as bytes, from as int) as ChunkScan {
    # The hot fields live in locals while the loop runs (a local costs less
    # than a field of a parameter), and go back into `st` at the end.
    def mode as int init $st.mode;
    def remaining as int init $st.remaining;
    def data as int init $st.data;
    def chunks as int init $st.chunks;
    def i as int init $from;
    def n as int init len($b);
    while ($i < $n and $mode != CHUNK_DONE) {
        if ($mode == CHUNK_DATA) {
            def take as int init $n - $i;
            if ($take > $remaining) {
                $take = $remaining;
            }
            $st.parts[] = $b[$i..$i + $take];
            $remaining = $remaining - $take;
            $i = $i + $take;
            if ($remaining == 0) {
                $mode = CHUNK_CRLF;
                $remaining = 2;
            }
        } elseif ($mode == CHUNK_CRLF) {
            # CR then LF, both at once when this read holds them; the two may
            # arrive in different reads.
            if ($remaining == 2 and $i + 2 <= $n and $b[$i] == 13 and $b[$i + 1] == 10) {
                $i = $i + 2;
                $remaining = 0;
            } elseif (($remaining == 2 and $b[$i] == 13) or ($remaining == 1 and $b[$i] == 10)) {
                $i = $i + 1;
                $remaining = $remaining - 1;
            } else {
                throw httpError("malformed chunk: data not followed by CRLF");
            }
            if ($remaining == 0) {
                $mode = CHUNK_SIZE;
            }
        } else {
            def lf as int init binary.indexOf($b, LF, $i);
            if ($lf < 0) {
                $st.line = binary.concat($st.line, $b[$i..$n]);
                if (len($st.line) > MAX_CHUNK_LINE) {
                    throw Error{kind: "limit", message: "chunk size or trailer line too long"};
                }
                $i = $n;
            } else {
                def text as string init chunkLine($st.line, $b, $i, $lf);
                if (len($st.line) > 0) {
                    $st.line = $b[0..0];
                }
                $i = $lf + 1;
                if ($mode == CHUNK_SIZE) {
                    $remaining = chunkSize($text);
                    if ($remaining == 0) {
                        $mode = CHUNK_TRAILER;
                    } else {
                        $chunks = $chunks + 1;
                        if ($chunks > $st.maxChunks and $st.maxChunks > 0) {
                            throw chunkCapError($st.maxChunks);
                        }
                        $mode = CHUNK_DATA;
                        $data = $data + $remaining;
                    }
                } elseif ($text == "") {
                    $mode = CHUNK_DONE;
                } else {
                    checkFieldLine($text, "trailer");
                }
            }
        }
    }
    $st.mode = $mode;
    $st.remaining = $remaining;
    $st.data = $data;
    $st.chunks = $chunks;
    $st.surplus = $i < $n;
    return $st;
}

# chunkEnd is the error for a chunked body that ended in the middle: what the
# scan was waiting for says what is missing.
func chunkEnd(st as ChunkScan) {
    if ($st.mode == CHUNK_DATA or $st.mode == CHUNK_CRLF) {
        return httpError("truncated body: chunk declares more bytes than received");
    }
    if ($st.mode == CHUNK_TRAILER) {
        return httpError("truncated body: trailer line has no CRLF");
    }
    if (len($st.line) > 0) {
        return httpError("truncated body: chunk size line has no CRLF");
    }
    return httpError("truncated body: missing terminal chunk");
}

# statusOf reads the status code from a response head ("HTTP/1.1 304 Not
# Modified\r\n..."), throwing kind "http" for a malformed status line, so a
# garbled head is refused before its headers decide how the body is read.
func statusOf(head as string) {
    return parseStatusLine(strings.split($head, "\r\n")[0]).status;
}

# hasNoBody reports whether a response carries no body whatever its headers say
# (RFC 9110 6.4.1 / 9.3.2): the answer to a HEAD request, and every 1xx / 204 /
# 304. Its Content-Length (or Transfer-Encoding) describes the body a GET would
# have returned, so reading that many bytes would block on bytes that never come.
func hasNoBody(method as string, status as int) {
    return strings.upper($method) == "HEAD" or ($status >= 100 and $status < 200) or
        $status == 204 or $status == 304;
}

# Reply is one response read off a connection, its head parsed once: the
# status line, the header fields, the body as framed (de-chunked, cut at the
# Content-Length), whether it is HTTP/1.0, and whether the connection is out of
# step after it (`surplus`: bytes followed the framed body, or the request was
# not written whole), so nothing more can be read from it.
def struct Reply {
    status as int,
    statusText as string,
    fields as HeadFields,
    body as bytes,
    http10 as bool,
    surplus as bool
};

# Body is a framed response body and whether bytes followed it.
def struct Body {
    data as bytes,
    surplus as bool
};

# readReply reads exactly one response off a (possibly reused) connection.
# Frames by Content-Length or chunked encoding; a response with neither is read
# to EOF (and the caller must not reuse the socket). `method` is the request's:
# the answer to HEAD - like a 204 / 304 - has no body, so only its head is read.
# An interim 1xx response (100 Continue, 103 Early Hints) is skipped and the
# final response read in its place; 101 Switching Protocols is final, returned
# as-is.
func readReply(conn as net.Conn, timeoutMs as int, maxBytes as int, method as string) as Reply {
    def limit as int init $maxBytes;
    if ($limit == 0) {
        $limit = MAX_BODY_BYTES;
    }
    def h as Head init readHead($conn, $timeoutMs);
    def lines as list of string init strings.split($h.text, "\r\n");
    def sl as StatusLine init parseStatusLine($lines[0]);
    def fields as HeadFields init headFields($lines);
    try {
        def b as Body init readBody(
            $conn,
            $h.buf,
            $h.hend,
            $fields.headers,
            $h.status,
            $timeoutMs,
            $limit,
            $method);
        return Reply{
            status: $sl.status,
            statusText: $sl.text,
            fields: $fields,
            body: $b.data,
            http10: strings.startsWith($lines[0], "HTTP/1.0"),
            surplus: $b.surplus
        };
    } catch (e) {
        if ($e.kind == "net") {
            throw withFacts($e, true, true);
        }
        throw $e;
    }
}

# responseOf is the BytesResponse of a Reply.
func responseOf(r as Reply) as BytesResponse {
    return BytesResponse{
        status: $r.status,
        statusText: $r.statusText,
        headers: $r.fields.headers,
        body: $r.body
    };
}

# Head is a final response head read off a connection: `buf` holds it and any
# body bytes read with it, the head ending at `hend` (its CRLFCRLF).
def struct Head {
    buf as bytes,
    hend as int,
    status as int,
    text as string
};

# readHead reads the final response head (skipping interim 1xx responses, 101
# excepted), bounded by MAX_HEADER_BYTES. A failed read is a NetError with the
# exchange facts set, a close after part of the head is kind "closed".
func readHead(conn as net.Conn, timeoutMs as int) {
    def buf as bytes;
    def hend as int init -1;
    def status as int init 0;
    def interim as int init 0;
    def text as string init "";
    # Where the terminator search resumes: a read only adds to the end, so the
    # bytes before it were searched already (less 3, for a CRLFCRLF split
    # across reads).
    def from as int init 0;
    while (true) {
        $hend = binary.indexOf($buf, CRLF2, $from);
        if ($hend >= 0) {
            headGuard($hend + 4);
            $text = bytesToStr($buf, 0, $hend);
            $status = statusOf($text);
            if ($status >= 100 and $status < 200 and $status != 101) {
                # Interim response: drop its head (keeping any bytes of the
                # final response already read) and look for the next head.
                $interim = $interim + 1;
                if ($interim > MAX_INTERIM) {
                    throw Error{kind: "limit", message: "too many interim (1xx) responses"};
                }
                $buf = sliceBytes($buf, $hend + 4, len($buf));
                $from = 0;
                continue;
            }
            break;
        }
        # No head end yet: everything read is head (or the start of one), so a
        # buffer past the cap holds a head past it. A head that does end within
        # the cap is checked above, once its end is known.
        headGuard(len($buf));
        # Any byte read so far, an interim response's too, is part of the reply.
        def replied as bool init len($buf) > 0 or $interim > 0;
        def chunk as bytes;
        try {
            $chunk = readSock($conn, $timeoutMs);
        } catch (e) {
            if ($e.kind == "net") {
                throw withFacts($e, true, $replied);
            }
            throw $e;
        }
        if (len($chunk) == 0) {
            if (not $replied) {
                # Closed with no answer at all: a transport failure, told apart
                # from a reply cut short (kind "closed") by the NetError's facts.
                throw net.NetError{
                    kind: "net",
                    message: "connection closed before response headers",
                    op: "read",
                    reason: "closed",
                    sent: true,
                    replied: false
                };
            }
            throw Error{kind: "closed", message: "connection closed before response headers"};
        }
        $from = len($buf) - 3;
        if ($from < 0) {
            $from = 0;
        }
        $buf = binary.concat($buf, $chunk);
    }
    return Head{buf: $buf, hend: $hend, status: $status, text: $text};
}

# withFacts returns a NetError with the exchange facts set: whether the whole
# request was written (`sent`) and whether any byte of the reply arrived
# (`replied`). Message, op and reason stay as net set them.
func withFacts(e as net.NetError, sent as bool, replied as bool) {
    def out as net.NetError init $e;
    $out.sent = $sent;
    $out.replied = $replied;
    return $out;
}

# readBody reads the body of the response whose head ends at `hend` in `buf`,
# its header fields `headers`, and returns it as framed: de-chunked, cut at the
# Content-Length, or read to the server's close.
func readBody(
    conn as net.Conn,
    buf as bytes,
    hend as int,
    headers as map of string to string,
    status as int,
    timeoutMs as int,
    limit as int,
    method as string) as Body {
    def bodyStart as int init $hend + 4;
    if (hasNoBody($method, $status)) {
        return Body{data: $buf[0..0], surplus: len($buf) > $bodyStart};
    }
    if (isChunked($headers)) {
        return readChunked($conn, $buf, $bodyStart, $limit, $timeoutMs);
    }
    if (maps.has($headers, "content-length")) {
        def length as int init contentLength($headers);
        capGuard($length, $limit);
        def need as int init $bodyStart + $length;
        # The remaining body length is known: one net.readN reads it in a single
        # Go loop, so a large body is one read + one concat instead of a
        # per-chunk re-copy of the whole accumulating buffer (O(N^2)).
        if (len($buf) < $need) {
            # The idle timeout re-arms the read deadline per internal read (as
            # the readSock loop does). Returned as it is, with no store: the
            # concat is exactly the body, copied once.
            def remaining as int init $need - len($buf);
            armIdle($conn, $timeoutMs);
            if ($remaining <= READ_PIECE_BYTES) {
                return Body{
                    data: binary.concat($buf[$bodyStart..], net.readN($conn, $remaining)),
                    surplus: false
                };
            }
            # net.readN refuses more than 256 MiB a call, so a larger body (an
            # uncapped download) is read in pieces and joined once.
            def pieces as list of bytes init [$buf[$bodyStart..]];
            while ($remaining > 0) {
                def n as int init lowerOf($remaining, READ_PIECE_BYTES);
                $pieces[] = net.readN($conn, $n);
                $remaining = $remaining - $n;
            }
            return Body{data: binary.join($pieces), surplus: false};
        }
        return Body{data: $buf[$bodyStart..$need], surplus: len($buf) > $need};
    }
    # No Content-Length, no chunked: the body runs to the server's close.
    return Body{data: readToClose($conn, $buf, $bodyStart, $limit, $timeoutMs), surplus: false};
}

# readChunked reads the rest of a chunked response whose head (and whatever
# followed it in the same reads) is `buf`, the body starting at `bodyStart`,
# and returns the decoded body.
func readChunked(
    conn as net.Conn,
    buf as bytes,
    bodyStart as int,
    limit as int,
    timeoutMs as int) as Body {
    # A ChunkScan decodes the framing read by read, so the end is known
    # exactly, trailers included, and the data pieces are joined once. The cap
    # counts the decoded data (the declared chunk sizes), checked as each size
    # line arrives; the framing around it is bounded separately (chunkGuard),
    # so the wire total stays within a constant factor of the cap, and so is
    # the number of chunks (chunkCap).
    def wire as int init len($buf) - $bodyStart;
    def scan as ChunkScan init newChunkScan(chunkCap($limit));
    $scan = scanChunks($scan, $buf, $bodyStart);
    chunkGuard($scan, $wire, $limit);
    while ($scan.mode != CHUNK_DONE) {
        def chunk as bytes init readSock($conn, $timeoutMs);
        if (len($chunk) == 0) {
            throw Error{kind: "closed", message: "connection closed mid chunked body"};
        }
        $wire = $wire + len($chunk);
        $scan = scanChunks($scan, $chunk, 0);
        chunkGuard($scan, $wire, $limit);
    }
    return Body{data: binary.join($scan.parts), surplus: $scan.surplus};
}

# readToClose reads the rest of a response framed by the server closing the
# connection, whose head (and any body bytes read with it) is `buf`, and
# returns the body.
func readToClose(conn as net.Conn, buf as bytes, bodyStart as int, limit as int, timeoutMs as int) {
    # The body is framed by the server closing the connection (RFC 9112 6.3
    # rule 7), so the caller retires the socket after. Read the remainder in one
    # native net.readAllWith rather than an interpreted per-4KB accumulate loop,
    # so a large unframed body (a big getBytes download) runs at native speed.
    # The cap is what is left of the body budget after any body bytes over-read
    # while reading the headers; net.readAllWith enforces it. Its maxBytes is
    # math.MAX_INT for no cap and 0 for its own 256 MiB default, so an unlimited
    # $limit passes math.MAX_INT, and a budget already used up exactly passes 1
    # (one more byte is then one too many, caught below).
    def rest as int init -1;
    def readCap as int init math.MAX_INT;
    if ($limit > 0) {
        capGuard(len($buf) - $bodyStart, $limit);
        $rest = $limit - (len($buf) - $bodyStart);
        $readCap = $rest;
        if ($readCap == 0) {
            $readCap = 1;
        }
    }
    armIdle($conn, $timeoutMs);
    try {
        def tail as bytes init net.readAll($conn, net.ReadOptions{maxBytes: $readCap});
        if ($rest >= 0 and len($tail) > $rest) {
            throw Error{kind: "limit", message: "http: response body exceeds {$limit} bytes"};
        }
        return binary.concat($buf[$bodyStart..], $tail);
    } catch (e) {
        # net.readAllWith's cap (kind "limit") is reported as this body's cap, like
        # the other framing paths; anything else (timeout, I/O) is re-raised
        # unchanged.
        if ($e.kind == "limit") {
            throw Error{kind: "limit", message: "http: response body exceeds {$limit} bytes"};
        }
        throw $e;
    }
}

# responseClosesConn reports whether a response ends the connection (RFC 9112
# 9.3): a `close` among its Connection options (a list such as `keep-alive,
# close` too), an HTTP/1.0 response without `keep-alive`, or the
# framing-to-EOF case (a body with no Content-Length, no chunked), which only
# terminates by the server closing the socket. After a 101 the connection speaks
# another protocol.
func responseClosesConn(
    headers as map of string to string,
    http10 as bool,
    method as string,
    status as int) {
    def options as list of string init [];
    if (maps.has($headers, "connection")) {
        for (def o in strings.split($headers["connection"], ",")) {
            $options[] = strings.lower(strings.trim($o));
        }
    }
    if (lists.contains($options, "close")) {
        return true;
    }
    if ($http10 and not lists.contains($options, "keep-alive")) {
        return true;
    }
    if (hasNoBody($method, $status)) {
        return $status == 101;
    }
    return not isChunked($headers) and not maps.has($headers, "content-length");
}

# IDEMPOTENT_METHODS are the methods RFC 9110 9.2.2 defines as idempotent:
# sending one twice has the effect of sending it once.
def const IDEMPOTENT_METHODS as list of string init [
    "GET",
    "HEAD",
    "OPTIONS",
    "TRACE",
    "PUT",
    "DELETE"
];

# isReplayable reports whether a request may be sent again after a reused
# connection failed under it, when the server may already have acted on it
# (RFC 9112 9.3.1: only an idempotent request, or one the caller marked with an
# Idempotency-Key header).
func isReplayable(method as string, headers as map of string to string) {
    return lists.contains(IDEMPOTENT_METHODS, strings.upper($method)) or
        hasHeaderCI($headers, "idempotency-key");
}

# isStaleClose reports whether a read failed because the peer closed or reset
# the connection before any byte of its reply: what a keep-alive socket the
# server timed out looks like. A timeout, or a reply cut short, is not one.
func isStaleClose(ne as net.NetError) {
    return not $ne.replied and ($ne.reason == "closed" or $ne.reason == "reset");
}

# IDLE_CHECK_MS is how long a session must have been idle before `exchange` looks
# at its connection: a request loop does not pay the 2 ms of the look.
def const IDLE_CHECK_MS as int init 10;

# isQuiet reports whether an idle keep-alive connection can take a request:
# open, with nothing to read. Bytes there belong to no request of ours (a late
# second answer, a `408` before the close) and would be read as the answer to
# the next one; an end of stream is a server that closed it while idle. The
# read waits 1 ms, the shortest idle timeout there is. A process paused for that
# long before the read starts gets a timeout whatever the socket holds, so a
# quiet connection is looked at twice.
func isQuiet(conn as net.Conn) as bool {
    return timesOut($conn) and timesOut($conn);
}

# timesOut reports whether a 1 ms read brings nothing, not even an end of stream.
func timesOut(conn as net.Conn) as bool {
    try {
        armIdle($conn, 1);
        net.readBytes($conn, 1);
        return false;
    } catch (e) {
        if ($e.kind == "cancelled") {
            throw $e;
        }
        return $e.kind == "timeout";
    }
}

# closeQuietly closes a socket that may already be closed.
func closeQuietly(conn as net.Conn) {
    try {
        net.close($conn);
    } catch (e) {
        if ($e.kind != "closed") {
            throw $e;
        }
    }
}

# isHeld reports whether conn is a handle still open here: an `exchange` that
# failed closed it under a session that still says `open`.
func isHeld(conn as net.Conn) as bool {
    try {
        net.address($conn);
        return true;
    } catch (e) {
        return false;
    }
}

# givenGone is the error of a session from `connectOver` whose connection is
# over: there is nothing to dial again.
func givenGone() as Error {
    return Error{
        kind: "closed",
        message: "http: the connection given to connectOver is closed; make a new one"
    };
}

# --- persistent session (exported) ---------------------------------

/**
 * A persistent HTTP connection to one origin (scheme + host + port), holding the
 * reused socket, a cookie jar, and the request options. Value-semantic, but the
 * `conn` handle is shared across copies (a `net.Conn`), so the live socket
 * survives being threaded through `exchange`. Build with `connect` or
 * `connectOver`; retire with `close`.
 * @field conn {net.Conn} the underlying socket (shared across copies)
 * @field scheme {string} "http" or "https"
 * @field host {string} the origin host
 * @field port {int} the origin port
 * @field open {bool} whether `conn` is currently usable (false after the server closed it)
 * @field jar {map of string to string} the accumulated cookies (name -> value)
 * @field options {Options} the request options (timeout, cap, tls)
 * @field lastUsed {time.Time} when the last `exchange` ended (internal)
 * @field given {bool} whether `conn` came from the caller (`connectOver`), so it is never reopened
 */
export def struct Session {
    conn as net.Conn,
    scheme as string,
    host as string,
    port as int,
    open as bool,
    jar as map of string to string,
    options as Options,
    lastUsed as time.Time,
    given as bool
};

/**
 * The result of an `exchange`: the response, and the updated session to thread
 * into the next `exchange` (it carries the reused socket and any new cookies).
 * @field response {Response} the response
 * @field session {Session} the session to use for the next request
 */
export def struct Exchange {
    response as Response,
    session as Session
};

/**
 * The result of an `exchangeBytes`: an `Exchange` whose response has a raw
 * `bytes` body.
 * @field response {BytesResponse} the response
 * @field session {Session} the session to use for the next request
 */
export def struct BytesExchange {
    response as BytesResponse,
    session as Session
};

# Exchanged is a complete exchange: the reply, the session after it, and whether
# this call dialed the session's connection.
def struct Exchanged {
    response as BytesResponse,
    session as Session,
    dialed as bool
};

/**
 * Open a persistent connection to the origin of `url` (its scheme / host / port;
 * the path is ignored - `exchange` supplies per-request paths). The socket is
 * reused across `exchange` calls to the same origin, so a request loop pays one
 * handshake instead of N.
 * @param url {string} a URL whose origin to connect to
 * @param options? {Options} the request options (timeout, cap, tls); left out, the defaults
 * @return {Session} an open session
 * @throws {Error} kind "http" for a malformed URL, or a `net.NetError` (kind "net") or "timeout" if
 *   the connection cannot be opened
 */
export func connect(url as string, options? as Options) as Session {
    def u as Url init parseUrl($url);
    def lim as Limits init limitsOf($options);
    def conn as net.Conn init dial($u, $lim);
    unbound($conn, $lim);
    return sessionOn($conn, $u, $options, false);
}

# sessionOn is the open session on conn, connected to u's origin.
func sessionOn(conn as net.Conn, u as Url, options as Options, given as bool) as Session {
    def emptyJar as map of string to string init {};
    return Session{
        conn: $conn,
        scheme: $u.scheme,
        host: $u.host,
        port: $u.port,
        open: true,
        jar: $emptyJar,
        options: $options,
        lastUsed: time.now(),
        given: $given
    };
}

/**
 * Open a session on a connection the caller made: a child process's
 * (`os.SpawnOptions.stdio`), a tunnel's, one after a proxy's `CONNECT`. `url`
 * gives the scheme, the `Host` header and the origin (its path is ignored); for
 * `https://` the TLS handshake runs on `conn` first and verifies the URL's host.
 * `exchange` and `close` work as for `connect`, except that the session cannot
 * open its connection again: an `exchange` that finds it closed throws kind
 * "closed", and then the request may be sent again on a new connection. The
 * session owns `conn` from here on, `close` closes it; when `connectOver`
 * throws, the caller still does.
 * @param conn {net.Conn} an open connection to the server, with nothing unread
 * @param url {string} a URL of the origin the connection reaches
 * @param options? {Options} the request options (timeout, cap, tls; no `socket`); left out, the
 *   defaults
 * @return {Session} an open session
 * @throws {Error} kind "http" for a malformed URL or an `Options.socket`, "timeout" or a
 *   `net.NetError` (kind "net") for a failed handshake
 * @example
 * def p as os.Process init os.spawn(["ssh", $host, "docker", "system", "dial-stdio"],
 *     os.SpawnOptions{stdio: "conn"});
 * def s as http.Session init http.connectOver($p.conn, "http://localhost/");
 * def x as http.Exchange init http.exchange($s, "GET", "/info", {}, "");
 */
export func connectOver(conn as net.Conn, url as string, options? as Options) as Session {
    def u as Url init parseUrl($url);
    def lim as Limits init limitsOf($options);
    if ($lim.socket != "") {
        throw httpError("http: connectOver takes no Options.socket (the connection is given)");
    }
    if ($u.scheme == "https") {
        net.startTLS($conn, connectOptionsOf($u, $lim));
    }
    return sessionOn($conn, $u, $options, true);
}

/**
 * Send one request over a session's reused connection and return the response
 * plus the updated session (reassign it: `def x as http.Exchange init
 * http.exchange($s, ...); $s = $x.session;`). `path` is a request target on the
 * session's origin (e.g. "/items?page=2"). Cookies from the response are folded
 * into the session jar and replayed on later requests. If the connection was
 * closed (by a prior `Connection: close` or a to-EOF response, or by an
 * `exchange` that failed), it is transparently reopened, and so is one that
 * the server closed, or sent bytes on that no request asked for, during a pause
 * of 10 ms or more (looking takes 2 ms). When a reused socket turns out stale
 * only after the request was written (the server closed or reset it before any
 * byte of the answer), the request is sent once more on a new connection if that
 * is safe: an idempotent method (GET, HEAD, OPTIONS, TRACE, PUT, DELETE) or an
 * `Idempotency-Key` header; otherwise the `net.NetError` is thrown. A session
 * from `connectOver` throws kind "closed" where this one would reopen. Redirects
 * are **not** followed here (that can cross origins and break the socket) - use
 * `send` for redirect-following; `exchange` returns the 3xx.
 * @param session {Session} the session (from `connect` or a prior `exchange`)
 * @param method {string} the HTTP method
 * @param path {string} the request path on the session's origin
 * @param headers {map of string to string} request headers ({} for none)
 * @param body {string} the request body ("" for none)
 * @return {Exchange} the response and the session to thread onward
 * @throws {Error} kind "http" if the response or the request is malformed, "limit" past a cap,
 *   "timeout", "closed" for a reply cut short, or a `net.NetError` (kind "net") when the network
 *   fails (see the module docs, "Errors"). A body that is not UTF-8 is kind "http" too, and leaves
 *   the session usable: the reply was read whole (`exchangeBytes` returns such a body)
 */
export func exchange(
    session as Session,
    method as string,
    path as string,
    headers as map of string to string,
    body as string) as Exchange {
    def raw as bytes init encoding.encode("utf-8", $body);
    def x as Exchanged init exchangeRaw($session, $method, $path, $headers, $raw);
    try {
        return Exchange{response: textOf($x.response), session: $x.session};
    } catch (e) {
        # The caller has the connection it passed in, not one dialed here.
        if ($x.dialed) {
            closeQuietly($x.session.conn);
        }
        throw $e;
    }
}

/**
 * `exchange` with a **raw `bytes` body** both ways, for a request or a response
 * that is not text (an image, a `.tar.gz`).
 * @param session {Session} the session (from `connect` or a prior exchange)
 * @param method {string} the HTTP method
 * @param path {string} the request path on the session's origin
 * @param headers {map of string to string} request headers ({} for none; set your own Content-Type)
 * @param body {bytes} the raw request body (empty for none)
 * @return {BytesExchange} the response and the session to thread onward
 * @throws {Error} as `exchange`
 * @example
 * def none as bytes;
 * def x as http.BytesExchange init http.exchangeBytes($s, "GET", "/logo.png", {}, $none);
 * $s = $x.session;
 */
export func exchangeBytes(
    session as Session,
    method as string,
    path as string,
    headers as map of string to string,
    body as bytes) as BytesExchange {
    def x as Exchanged init exchangeRaw($session, $method, $path, $headers, $body);
    return BytesExchange{response: $x.response, session: $x.session};
}

# exchangeRaw is exchange and exchangeBytes.
func exchangeRaw(
    session as Session,
    method as string,
    path as string,
    headers as map of string to string,
    payload as bytes) as Exchanged {
    def s as Session init $session;
    def u as Url init Url{scheme: $s.scheme, host: $s.host, port: $s.port, path: $path};
    def lim as Limits init limitsOf($s.options);
    # The request is built (and validated) before a socket is opened: a bad path
    # or header must not leave one behind.
    def head as bytes init encoding.encode(
        "utf-8",
        buildHeadConn($method, $u, withCookies($headers, $s.jar), len($payload), true));
    # reused: the socket was not dialed by this call, so the server may still
    # close it under the request (a keep-alive timeout).
    def idleMs as int init time.milliseconds(time.sub(time.now(), $s.lastUsed));
    def reused as bool init $s.open and isHeld($s.conn) and
        (($idleMs >= 0 and $idleMs < IDLE_CHECK_MS) or isQuiet($s.conn));
    if (not $reused) {
        if ($s.open) {
            closeQuietly($s.conn);
        }
        if ($s.given) {
            throw givenGone();
        }
        $s.conn = dial($u, $lim);
        $s.open = true;
    }
    def dialed as bool init not $reused;
    def reply as Reply;
    try {
        boundReads($s.conn, $lim);
        $reply = roundTrip($s.conn, $head, $payload, $method, $lim);
    } catch (e) {
        # A failed write may have sent part of the request, and a timeout or bad
        # framing leaves the rest of the response on the socket, where the next
        # exchange would read it as its own answer. Close it; the next exchange
        # on this session dials a new one.
        closeQuietly($s.conn);
        def stale as bool init false;
        if ($reused and $e.kind == "net" and isReplayable($method, $headers)) {
            def ne as net.NetError init $e;
            $stale = $ne.op == "write" or isStaleClose($ne);
        }
        if (not $stale) {
            throw $e;
        }
        if ($s.given) {
            throw givenGone();
        }
        # The reused socket was closed or reset before a single byte of the
        # reply: the server dropped an idle keep-alive connection, racing this
        # request. Resend once on a new connection (RFC 9112 9.3.1).
        $s.conn = dial($u, $lim);
        $dialed = true;
        try {
            $reply = roundTrip($s.conn, $head, $payload, $method, $lim);
        } catch (e2) {
            closeQuietly($s.conn);
            throw $e2;
        }
    }
    try {
        $s.jar = jarAddAll($s.jar, $reply.fields.setCookies);
        def r as BytesResponse init responseOf($reply);
        if ($reply.surplus or
            responseClosesConn($r.headers, $reply.http10, $method, $r.status)) {
            closeQuietly($s.conn);
            $s.open = false;
        } else {
            unbound($s.conn, $lim);
        }
        $s.lastUsed = time.now();
        return Exchanged{response: $r, session: $s, dialed: $dialed};
    } catch (e) {
        # The caller never sees a socket dialed above.
        closeQuietly($s.conn);
        throw $e;
    }
}

/**
 * Close a session's connection. Idempotent-safe to call once; do not use the
 * session afterwards.
 * @param session {Session} the session to close
 */
export func close(session as Session) as null {
    if ($session.open) {
        try {
            net.close($session.conn);
        } catch (e) {
            # Already closed by a failed exchange.
            if ($e.kind != "closed") {
                throw $e;
            }
        }
    }
    return;
}

# --- streaming responses (exported) --------------------------------

# A body framing a Stream reads: none (a bodiless answer), Content-Length,
# chunked, or up to the server's close.
def const FRAME_NONE as int init 0;
def const FRAME_LENGTH as int init 1;
def const FRAME_CHUNKED as int init 2;
def const FRAME_CLOSE as int init 3;

# A chunked Stream is at a size line, in chunk data, at the CRLF after the
# data, or in the trailers.
def const PHASE_SIZE as int init 0;
def const PHASE_DATA as int init 1;
def const PHASE_CRLF as int init 2;
def const PHASE_TRAILER as int init 3;

# STREAM_PIECE_BYTES is the most one `readStream` returns.
def const STREAM_PIECE_BYTES as int init 65536;

# CR ends a chunk line before its LF.
def const CR as bytes init encoding.encode("utf-8", "\r");

/**
 * A response whose body is read as it arrives (`openStream`). `status`,
 * `statusText` and `headers` are set when `openStream` returns; the other
 * fields are the read state `readStream` threads forward, not to be set by
 * hand. Copies share the connection (a `net.Conn`), so read on from the
 * `stream` of the last `StreamRead` only.
 * @field status {int} the numeric status code
 * @field statusText {string} the reason phrase from the status line
 * @field headers {map of string to string} response headers, keys lowercased
 * @field conn {net.Conn} the connection (shared across copies)
 * @field framing {int} the body framing (internal)
 * @field remaining {int} body or chunk bytes still due (internal)
 * @field phase {int} the position in a chunked body (internal)
 * @field pending {bytes} bytes read but not yet returned (internal)
 * @field received {int} body bytes returned so far
 * @field overhead {int} chunked framing bytes read so far (internal)
 * @field limit {int} the body cap in bytes, -1 for none (internal)
 * @field timeoutMs {int} the idle timeout per read, 0 for none (internal)
 * @field done {bool} whether the body is complete and the connection closed
 * @field pieceBytes {int} the most one `readStream` returns, 1 to 65536 (0 = 64 KiB; outside,
 *   `readStream` throws "http"); a caller may set it
 * @field chunks {int} the chunks of a chunked body begun so far (internal)
 */
export def struct Stream {
    status as int,
    statusText as string,
    headers as map of string to string,
    conn as net.Conn,
    framing as int,
    remaining as int,
    phase as int,
    pending as bytes,
    received as int,
    overhead as int,
    limit as int,
    timeoutMs as int,
    done as bool,
    pieceBytes as int,
    chunks as int init 0
};

/**
 * One `readStream` result: the next piece of the body, or `done`.
 * @field data {bytes} the next body bytes (empty when `done`)
 * @field done {bool} true once the body is complete; `data` is then empty
 * @field stream {Stream} the stream to read on from
 */
export def struct StreamRead {
    data as bytes,
    done as bool,
    stream as Stream
};

# LineRead is a chunk size or trailer line, the bytes read past it and the
# framing bytes counted so far. It carries no Stream: passing one copies its
# header map, which per chunk would cost more than the read.
def struct LineRead {
    line as string,
    pending as bytes,
    overhead as int
};

# singleLimits checks Options for a call that follows no redirects and makes
# no retries: a positive maxRedirects or maxRetries is refused, not ignored.
func singleLimits(o as Options, call as string) {
    def lim as Limits init limitsOf($o);
    if ($o.maxRedirects > 0 or $o.maxRetries > 0) {
        throw httpError("http: {$call} follows no redirects and makes no retries " +
            "(Options.maxRedirects and maxRetries must be 0)");
    }
    return $lim;
}

/**
 * Send a request and return once the response head is read, its body unread:
 * check `status` and `headers` before reading, then call `readStream` until
 * `done`. The request is sent as `send` sends it (`Connection: close`).
 * Redirects are not followed and nothing is retried (a 3xx comes back like any
 * status). `options` gives the TLS settings, the cap on the whole body (64 MiB
 * by default, checked as it arrives) and the idle timeout, which bounds each
 * read, so a stalled stream fails with kind "timeout"; a `deadlineMs` bounds the
 * stream to its last byte, the time between reads included. Closing the stream's
 * connection from another task ends a read blocked on it with kind "closed".
 * @param method {string} the HTTP method
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none)
 * @param body {string} the request body ("" for none), sent UTF-8-encoded
 * @param options? {Options} timeout, body cap and TLS; maxRedirects and maxRetries must be 0; left out, the defaults
 * @return {Stream} the open stream, `status` and `headers` set
 * @throws {Error} as `send`; kind "http" also for a positive maxRedirects or maxRetries
 * @example
 * def s as http.Stream init http.openStream("GET", $url, {}, "", http.defaultOptions());
 * while (true) {
 *     def r as http.StreamRead init http.readStream($s);
 *     $s = $r.stream;
 *     if ($r.done) {
 *         break;
 *     }
 *     io.printf("%d bytes\n", len($r.data));
 * }
 */
export func openStream(
    method as string,
    url as string,
    headers as map of string to string,
    body as string,
    options? as Options) as Stream {
    def lim as Limits init singleLimits($options, "openStream");
    def u as Url init parseUrl($url);
    def payload as bytes init encoding.encode("utf-8", $body);
    def head as bytes init encoding.encode(
        "utf-8",
        buildHead($method, $u, $headers, len($payload)));
    def conn as net.Conn init dial($u, $lim);
    errdefer net.close($conn);
    try {
        writeIdle($conn, binary.concat($head, $payload), $lim);
    } catch (e) {
        if ($e.kind != "net") {
            throw $e;
        }
        # As in roundTrip: the server may have answered before it closed.
        try {
            return startStream($conn, readHead($conn, $lim.timeoutMs), $method, $lim);
        } catch (e2) {
            if (outranksWrite($e2.kind)) {
                throw $e2;
            }
        }
        throw $e;
    }
    return startStream($conn, readHead($conn, $lim.timeoutMs), $method, $lim);
}

# startStream parses a response head and sets up the body framing.
func startStream(conn as net.Conn, h as Head, method as string, lim as Limits) {
    def lines as list of string init strings.split($h.text, "\r\n");
    def sl as StatusLine init parseStatusLine($lines[0]);
    def s as Stream;
    $s.status = $sl.status;
    $s.statusText = $sl.text;
    $s.headers = parseHeaders($lines);
    $s.conn = $conn;
    $s.limit = $lim.limit;
    $s.timeoutMs = $lim.timeoutMs;
    $s.pending = sliceBytes($h.buf, $h.hend + 4, len($h.buf));
    $s.framing = FRAME_CLOSE;
    if (hasNoBody($method, $s.status)) {
        $s.framing = FRAME_NONE;
    } elseif (isChunked($s.headers)) {
        $s.framing = FRAME_CHUNKED;
        $s.phase = PHASE_SIZE;
    } elseif (maps.has($s.headers, "content-length")) {
        $s.framing = FRAME_LENGTH;
        $s.remaining = contentLength($s.headers);
    }
    if ($s.framing == FRAME_NONE or ($s.framing == FRAME_LENGTH and $s.remaining == 0)) {
        return finishStream($s).stream;
    }
    return $s;
}

# finishStream closes a stream's connection and returns the final read.
func finishStream(stream as Stream) {
    def s as Stream init $stream;
    closeQuietly($s.conn);
    $s.done = true;
    $s.pending = $s.pending[0..0];
    $s.remaining = 0;
    return StreamRead{data: $s.pending, done: true, stream: $s};
}

# pieceOf is the most one readStream returns: the stream's pieceBytes (1 to
# STREAM_PIECE_BYTES, which readStream has checked), 0 meaning STREAM_PIECE_BYTES.
func pieceOf(pieceBytes as int) {
    if ($pieceBytes > 0) {
        return $pieceBytes;
    }
    return STREAM_PIECE_BYTES;
}

# fromSocket does one read of at most `want` bytes, arming the idle timeout
# first. Empty means the server closed.
func fromSocket(conn as net.Conn, timeoutMs as int, want as int) {
    armIdle($conn, $timeoutMs);
    return net.readBytes($conn, $want);
}

# streamLine reads a chunk size or trailer line, which must end in CRLF, from
# the bytes read ahead and then the socket. Its bytes count as framing, bounded
# as `chunkGuard` bounds them.
func streamLine(conn as net.Conn, timeoutMs as int, ahead as bytes, overhead as int, limit as int) {
    def buf as bytes init $ahead;
    while (true) {
        def lf as int init binary.indexOf($buf, LF);
        if ($lf > MAX_CHUNK_LINE or ($lf < 0 and len($buf) > MAX_CHUNK_LINE)) {
            throw Error{kind: "limit", message: "chunk size or trailer line too long"};
        }
        if ($lf >= 0) {
            if ($lf == 0 or $buf[$lf - 1..$lf] != CR) {
                headerFail("chunk line not ended by CRLF");
            }
            def used as int init $overhead + $lf + 1;
            framingGuard($used, $limit);
            return LineRead{
                line: bytesToStr($buf, 0, $lf - 1),
                pending: $buf[$lf + 1..],
                overhead: $used
            };
        }
        def more as bytes init fromSocket($conn, $timeoutMs, 4096);
        if (len($more) == 0) {
            throw Error{kind: "closed", message: "connection closed mid chunked body"};
        }
        $buf = binary.concat($buf, $more);
    }
    return LineRead{line: "", pending: $buf, overhead: $overhead};
}

# framingGuard bounds a streamed chunked body's framing (its size lines,
# CRLFs and trailers) by max(limit, MAX_HEADER_BYTES), as chunkGuard does; an
# unlimited body has no framing bound.
func framingGuard(overhead as int, limit as int) {
    if ($limit <= 0) {
        return;
    }
    def allowance as int init $limit;
    if ($allowance < MAX_HEADER_BYTES) {
        $allowance = MAX_HEADER_BYTES;
    }
    if ($overhead > $allowance) {
        throw Error{kind: "limit", message: "http: chunked framing exceeds {$allowance} bytes"};
    }
}

# takeBody returns up to `want` body bytes: the pending ones first, else one
# socket read. A close before the body is complete is kind "closed".
func takeBody(conn as net.Conn, timeoutMs as int, ahead as bytes, want as int) {
    if (len($ahead) > 0) {
        return $ahead[0..lowerOf(len($ahead), $want)];
    }
    def got as bytes init fromSocket($conn, $timeoutMs, $want);
    if (len($got) == 0) {
        throw Error{kind: "closed", message: "connection closed mid body"};
    }
    return $got;
}

# streamStep is readStream without the error handling.
func streamStep(stream as Stream) {
    def s as Stream init $stream;
    if ($s.done) {
        return StreamRead{data: $s.pending[0..0], done: true, stream: $s};
    }
    if ($s.framing == FRAME_LENGTH) {
        if ($s.remaining == 0) {
            return finishStream($s);
        }
        # A Content-Length over the cap fails on the first read, before any
        # byte of the body; the status and headers stay readable on the Stream.
        capGuard($s.received + $s.remaining, $s.limit);
        def piece as bytes init takeBody(
            $s.conn,
            $s.timeoutMs,
            $s.pending,
            lowerOf($s.remaining, pieceOf($s.pieceBytes)));
        $s.pending = without($s.pending, len($piece));
        $s.received = $s.received + len($piece);
        $s.remaining = $s.remaining - len($piece);
        return StreamRead{data: $piece, done: false, stream: $s};
    }
    if ($s.framing == FRAME_CLOSE) {
        def got as bytes;
        if (len($s.pending) > 0) {
            $got = $s.pending[0..lowerOf(len($s.pending), pieceOf($s.pieceBytes))];
        } else {
            $got = fromSocket($s.conn, $s.timeoutMs, pieceOf($s.pieceBytes));
            if (len($got) == 0) {
                return finishStream($s);
            }
        }
        $s.pending = without($s.pending, len($got));
        $s.received = $s.received + len($got);
        capGuard($s.received, $s.limit);
        return StreamRead{data: $got, done: false, stream: $s};
    }
    while (true) {
        if ($s.phase == PHASE_DATA) {
            def chunk as bytes init takeBody(
                $s.conn,
                $s.timeoutMs,
                $s.pending,
                lowerOf($s.remaining, pieceOf($s.pieceBytes)));
            $s.pending = without($s.pending, len($chunk));
            $s.received = $s.received + len($chunk);
            $s.remaining = $s.remaining - len($chunk);
            if ($s.remaining == 0) {
                $s.phase = PHASE_CRLF;
            }
            return StreamRead{data: $chunk, done: false, stream: $s};
        }
        def lr as LineRead init streamLine(
            $s.conn,
            $s.timeoutMs,
            $s.pending,
            $s.overhead,
            $s.limit);
        $s.pending = $lr.pending;
        $s.overhead = $lr.overhead;
        if ($s.phase == PHASE_SIZE) {
            def size as int init chunkSize($lr.line);
            if ($size == 0) {
                $s.phase = PHASE_TRAILER;
            } else {
                capGuard($s.received + $size, $s.limit);
                $s.chunks = $s.chunks + 1;
                # As in scanChunks; an unlimited stream may run for ever.
                if ($s.limit > 0 and $s.chunks > chunkCap($s.limit)) {
                    throw chunkCapError(chunkCap($s.limit));
                }
                $s.remaining = $size;
                $s.phase = PHASE_DATA;
            }
        } elseif ($s.phase == PHASE_CRLF) {
            if ($lr.line != "") {
                headerFail("chunk data not followed by CRLF");
            }
            $s.phase = PHASE_SIZE;
        } elseif ($lr.line == "") {
            return finishStream($s);
        } else {
            checkFieldLine($lr.line, "trailer");
        }
    }
    return finishStream($s);
}

# without is the bytes read ahead after `n` body bytes were returned; those came
# from the socket when there were none ahead.
func without(ahead as bytes, n as int) {
    if (len($ahead) == 0) {
        return $ahead;
    }
    return $ahead[$n..];
}

/**
 * Read the next piece of a stream's body: one chunk under chunked framing (a
 * chunk over 64 KiB in pieces of at most 64 KiB), otherwise what has arrived,
 * up to 64 KiB (`Stream.pieceBytes` lowers that bound). Returns `done` (and
 * empty `data`) once the body is complete, and closes the connection then.
 * Reassign the stream: `$s = $r.stream;`. After an error the connection is
 * closed and the stream is unusable, except for a `pieceBytes` outside 0 to
 * 65536: refused before reading, kind "http", the stream left as it was.
 * @param stream {Stream} the stream (from `openStream` or the last `StreamRead`)
 * @return {StreamRead} the data, whether the body is done, and the stream to read on from
 * @throws {Error} kind "timeout" past the idle timeout, "closed" when the server closes mid body or
 *   the stream was closed, "limit" past the body cap or a chunk line cap, "http" for malformed
 *   chunked framing or a `pieceBytes` outside 0 to 65536, or a `net.NetError` (kind "net")
 */
export func readStream(stream as Stream) as StreamRead {
    if ($stream.pieceBytes < 0 or $stream.pieceBytes > STREAM_PIECE_BYTES) {
        throw httpError("http: readStream: Stream.pieceBytes must be 0 to 65536 " +
            "(0 = 64 KiB), got {$stream.pieceBytes}");
    }
    try {
        return streamStep($stream);
    } catch (e) {
        closeQuietly($stream.conn);
        if ($e.kind == "net") {
            throw withFacts($e, true, true);
        }
        throw $e;
    }
}

/**
 * Close a stream before its body is complete (or after: closing twice is
 * safe). A read blocked on the stream in another task fails with kind "closed".
 * @param stream {Stream} the stream to close
 */
export func closeStream(stream as Stream) as null {
    closeQuietly($stream.conn);
    return;
}

# --- streaming request bodies (exported) ---------------------------

# FILE_PIECE_BYTES is how much of a file is read for each write.
def const FILE_PIECE_BYTES as int init 1048576;

# fileChanged throws the error for a file whose size changed while sent.
func fileChanged(path as string) {
    throw httpError("http: file changed size while being sent: " + $path);
}

# partSizes checks each BodyPart (data or a regular file, not both) and
# returns their sizes: a data part's length, a file's size now.
func partSizes(parts as list of multipart.BodyPart) {
    def sizes as list of int init [];
    for (def p in $parts) {
        if ($p.path == "") {
            $sizes[] = len($p.data);
            continue;
        }
        if (len($p.data) > 0) {
            throw httpError("http: a BodyPart sets both data and path");
        }
        if (not fs.isFile($p.path)) {
            throw httpError("http: not a regular file: " + $p.path);
        }
        $sizes[] = fs.stat($p.path).size;
    }
    return $sizes;
}

# writeFileBody writes the `size` bytes of the file at `path` to conn, a piece at a
# time. A file that ends early, or holds more than `size` bytes at the end,
# changed size while sent: an error, the request incomplete or not trusted.
func writeFileBody(conn as net.Conn, path as string, size as int, lim as Limits) {
    def f as fs.File init fs.open($path, "read");
    defer fs.close($f);
    def sent as int init 0;
    while ($sent < $size) {
        def piece as bytes init fs.readBytes($f, lowerOf($size - $sent, FILE_PIECE_BYTES));
        if (len($piece) == 0) {
            fileChanged($path);
        }
        writeIdle($conn, $piece, $lim);
        $sent = $sent + len($piece);
    }
    if (len(fs.readBytes($f, 1)) > 0 or fs.stat($path).size != $size) {
        fileChanged($path);
    }
}

/**
 * Send a request whose body is the file at `path`, read and written a piece
 * (1 MiB) at a time, so the file is never held in memory. `Content-Length` is
 * the file's size (no chunked encoding). The file must be a regular file and
 * must not change size while it is sent. Redirects are not followed and
 * nothing is retried: a streamed body is not replayed.
 * @param method {string} the HTTP method (e.g. "PUT", "POST")
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none; set your own Content-Type)
 * @param path {string} the file to send
 * @param options? {Options} timeout, body cap and TLS; maxRedirects and maxRetries must be 0; left out, the defaults
 * @return {Response} the response
 * @throws {Error} as `send`; kind "http" also for a path that is not a regular file, a file that
 *   changed size while sent, or a positive maxRedirects or maxRetries
 */
export func sendFile(
    method as string,
    url as string,
    headers as map of string to string,
    path as string,
    options? as Options) as Response {
    def none as bytes;
    def parts as list of multipart.BodyPart init [multipart.BodyPart{data: $none, path: $path}];
    return sendParts($method, $url, $headers, $parts, $options);
}

/**
 * Send a request whose body is a list of pieces, each in-memory `data` or the
 * file at `path` (read and written a piece at a time, as `sendFile`).
 * `Content-Length` is the sum of the sizes. `multipart.buildParts` builds such
 * a list for a `multipart/form-data` upload. Redirects are not followed and
 * nothing is retried.
 * @param method {string} the HTTP method
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none; set your own Content-Type)
 * @param parts {list of multipart.BodyPart} the body pieces, in order
 * @param options? {Options} timeout, body cap and TLS; maxRedirects and maxRetries must be 0; left out, the defaults
 * @return {Response} the response
 * @throws {Error} as `sendFile`; kind "http" also for a part that sets both data and path
 * @example
 * def form as multipart.Streamed init multipart.buildParts([
 *     multipart.field("purpose", "upload"),
 *     multipart.fileFrom("file", "big.bin", "application/octet-stream", "/data/big.bin")
 * ]);
 * def r as http.Response init http.sendParts("POST", $url,
 *     {"Content-Type": $form.contentType}, $form.parts, http.defaultOptions());
 */
export func sendParts(
    method as string,
    url as string,
    headers as map of string to string,
    parts as list of multipart.BodyPart,
    options? as Options) as Response {
    def lim as Limits init singleLimits($options, "sendParts");
    def u as Url init parseUrl($url);
    def sizes as list of int init partSizes($parts);
    def total as int init 0;
    for (def n in $sizes) {
        $total = $total + $n;
    }
    def head as bytes init encoding.encode("utf-8", buildHead($method, $u, $headers, $total));
    def conn as net.Conn init dial($u, $lim);
    defer net.close($conn);
    try {
        writeIdle($conn, $head, $lim);
        for (def i in 0..len($parts)) {
            if ($parts[$i].path == "") {
                writeIdle($conn, $parts[$i].data, $lim);
            } else {
                writeFileBody($conn, $parts[$i].path, $sizes[$i], $lim);
            }
        }
    } catch (e) {
        if ($e.kind != "net") {
            throw $e;
        }
        # As in roundTrip: the server may have answered before it closed.
        try {
            return textOf(responseOf(readReply($conn, $lim.timeoutMs, $lim.limit, $method)));
        } catch (e2) {
            if (outranksWrite($e2.kind)) {
                throw $e2;
            }
        }
        throw $e;
    }
    return textOf(responseOf(readReply($conn, $lim.timeoutMs, $lim.limit, $method)));
}
