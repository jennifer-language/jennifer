# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * Server-sent events (`text/event-stream`, WHATWG HTML "Server-sent events")
 * over `http.openStream`: `open` sends the request (any method and body, so a
 * `POST` with a JSON body works as the LLM APIs need) and checks the answer,
 * `next` returns one event at a time as it arrives, `close` ends the stream
 * early. `parse` reads a body already read whole and `format` writes one event
 * for a server to send. The parser follows the spec: CR, LF and CRLF line
 * ends, a leading BOM dropped, `:` comment lines skipped, multi-line `data`
 * joined with `\n`, an event dispatched on a blank line, `event` defaulting to
 * `"message"`, `retry` taken only when all digits, and the last `id` kept.
 * Reconnecting stays with the caller: `Stream.lastId` holds the value for a
 * `Last-Event-ID` header. Needs the default `jennifer` binary, like `http`.
 * @module sse
 * @example
 * use io;
 * import "http.j" as http;
 * import "sse.j" as sse;
 * def s as sse.Stream init sse.open("GET", "https://example.com/events", {}, "",
 *     http.defaultOptions());
 * while (true) {
 *     def r as sse.Read init sse.next($s);
 *     $s = $r.stream;
 *     if ($r.done) {
 *         break;
 *     }
 *     io.printf("%s: %s\n", $r.event.event, $r.event.data);
 * }
 */
use binary;
use convert;
use encoding;
use maps;
use regex;
use strings;
import "./http.j" as http;

# MAX_EVENT_BYTES caps one line (a line not yet ended) and one event's data,
# so a server cannot grow either without end. kind "limit".
def const MAX_EVENT_BYTES as int init 16777216;

# MAX_EVENT_LINES caps the data lines of one event: an empty one is 5 bytes on the
# wire and a few hundred in memory, so the byte caps alone do not bound an event.
# kind "limit".
def const MAX_EVENT_LINES as int init 65536;

# PIECE_BYTES is the most the stream reads at a time (http.Stream.pieceBytes).
def const PIECE_BYTES as int init 4096;

# ERROR_BODY_BYTES is the most of a refused response's body read and kept in
# SseError.body; the rest is left unread, so an endless body cannot fill memory.
def const ERROR_BODY_BYTES as int init 65536;

def const BOM as bytes init encoding.encode("utf-8", "\uFEFF");
def const CR as bytes init encoding.encode("utf-8", "\r");
def const LF as bytes init encoding.encode("utf-8", "\n");

/**
 * The error `sse` throws for every failure of its own (kind `"sse"`): a
 * response that is not an event stream, invalid UTF-8 in the stream, or an
 * event `format` cannot write. Errors of `http` and the generic kinds
 * (`"limit"`, `"timeout"`, `"closed"`) pass through unchanged.
 * @field kind {string} always "sse"
 * @field message {string} what went wrong
 * @field status {int} the response status for a refused response, else 0
 * @field headers {map of string to string} a refused response's headers (lowercased), else {}
 * @field body {string} the body of a non-200 response, at most its first 64 KiB, else ""
 */
export def struct SseError {
    kind as string,
    message as string,
    status as int,
    headers as map of string to string,
    body as string
};

/**
 * One event. `id` and `retryMs` are the stream's values when it was
 * dispatched: the last `id` field seen (it carries over to later events) and
 * the last valid `retry` field in milliseconds (0 when none).
 * @field event {string} the event type ("message" when the event set none)
 * @field data {string} the data lines joined with "\n"
 * @field id {string} the last event ID ("" for none)
 * @field retryMs {int} the reconnection time in milliseconds, from the `retry` field (0 for none)
 */
export def struct Event {
    event as string,
    data as string,
    id as string,
    retryMs as int
};

/**
 * An open event stream: the `http` stream under it and the parser state,
 * threaded forward by `next` (`$s = $r.stream;`). `status` and `headers` are
 * the response's; the other fields are internal.
 * @field source {http.Stream} the response body being read
 * @field status {int} the response status (200)
 * @field headers {map of string to string} the response headers, keys lowercased
 * @field buffer {bytes} bytes read, parsed up to `offset` (internal)
 * @field pending {list of bytes} the start of a line not yet ended, in the pieces read (internal)
 * @field pendingBytes {int} the size of `pending` (internal)
 * @field offset {int} where the unparsed bytes in `buffer` start (internal)
 * @field nextCR {int} the next CR in `buffer` at or after `offset`, `len(buffer)` for none, -1
 *   unknown (internal)
 * @field nextLF {int} the same for LF (internal)
 * @field ready {list of Event} an event parsed but not yet returned (internal)
 * @field bomDone {bool} whether the start of the stream was checked for a BOM (internal)
 * @field skipLF {bool} whether the last line ended in CR, so an LF next is skipped (internal)
 * @field data {list of string} the data lines of the event being built (internal)
 * @field dataBytes {int} the size of `data` (internal)
 * @field eventType {string} the event type of the event being built (internal)
 * @field idBuffer {string} the last `id` field seen (internal)
 * @field lastId {string} the last event ID as of the last blank line, for the
 *   `Last-Event-ID` header of a reconnect ("" when the server sent none)
 * @field retryMs {int} the last valid `retry` field, in milliseconds (0 for none)
 * @field done {bool} whether the stream has ended
 */
export def struct Stream {
    source as http.Stream,
    status as int,
    headers as map of string to string,
    buffer as bytes,
    pending as list of bytes,
    pendingBytes as int,
    offset as int,
    nextCR as int,
    nextLF as int,
    ready as list of Event,
    bomDone as bool,
    skipLF as bool,
    data as list of string,
    dataBytes as int,
    eventType as string,
    idBuffer as string,
    lastId as string,
    retryMs as int,
    done as bool
};

/**
 * One `next` result: an event, or `done` once the stream has ended.
 * @field event {Event} the event (the zero `Event` when `done`)
 * @field done {bool} true once the stream has ended (an unfinished last event is dropped)
 * @field stream {Stream} the stream to read on from
 */
export def struct Read {
    event as Event,
    done as bool,
    stream as Stream
};

# fail throws the module's error for a failure not tied to a response.
func fail(message as string) {
    throw SseError{kind: "sse", message: "sse: " + $message, status: 0, headers: {}, body: ""};
}

# limitFail throws the generic cap error.
func limitFail(what as string) {
    throw Error{kind: "limit", message: "sse: {$what} exceeds {MAX_EVENT_BYTES} bytes"};
}

# nextAt returns the index of `needle` in `b` at or after `from`, or len(b)
# when there is none, so a caller can keep it until its position passes it.
func nextAt(b as bytes, needle as bytes, from as int) {
    def i as int init binary.indexOf($b, $needle, $from);
    if ($i < 0) {
        return len($b);
    }
    return $i;
}

# lineText decodes one line of the stream, which must be UTF-8.
func lineText(b as bytes, start as int, end as int) {
    try {
        return encoding.decode("utf-8", $b[$start..$end]);
    } catch (e) {
        fail("stream is not valid UTF-8");
    }
    return "";
}

# lineOf decodes the line ending at b[end]: its start in `pending` (the
# pieces read before, `pendingBytes` long) and b[pos..end].
func lineOf(pending as list of bytes, pendingBytes as int, b as bytes, pos as int, end as int) {
    if ($pendingBytes + $end - $pos > MAX_EVENT_BYTES) {
        limitFail("line");
    }
    if (len($pending) == 0) {
        return lineText($b, $pos, $end);
    }
    def whole as bytes init binary.concat(binary.join($pending), $b[$pos..$end]);
    return lineText($whole, 0, len($whole));
}

# Field is one field line: its name and value.
def struct Field {
    name as string,
    value as string
};

# fieldOf splits a field line at its first colon, dropping one space after
# it; a line without a colon is a field name with an empty value.
func fieldOf(line as string) {
    def colon as int init strings.indexOf($line, ":");
    if ($colon < 0) {
        return Field{name: $line, value: ""};
    }
    def value as string init $line[$colon + 1..];
    if (strings.startsWith($value, " ")) {
        $value = $value[1..];
    }
    return Field{name: $line[..$colon], value: $value};
}

# eventOf builds the event the stream's buffers hold, at its dispatch.
func eventOf(s as Stream) {
    def kind as string init $s.eventType;
    if ($kind == "") {
        $kind = "message";
    }
    return Event{
        event: $kind,
        data: strings.join($s.data, "\n"),
        id: $s.lastId,
        retryMs: $s.retryMs
    };
}

# scan parses the complete lines in the stream's buffer from `offset` into
# `ready`, stopping once it holds `max` events (0 = no limit), and moves
# `offset` past what it parsed. Each byte is looked at once: the next CR and
# LF positions are kept until passed, and the buffer is not cut per event. The
# start of a line not yet ended moves to `pending`, so a long line is neither
# copied nor searched again on each read; it is joined once when it ends.
func scan(stream as Stream, max as int) {
    def s as Stream init $stream;
    def n as int init len($s.buffer);
    def pos as int init $s.offset;
    if ($pos == 0) {
        # A new buffer (or the zero Stream): no CR / LF position known yet.
        $s.nextCR = -1;
        $s.nextLF = -1;
    }
    if (not $s.bomDone) {
        if ($n < 3 and $s.buffer == BOM[0..$n]) {
            return $s;
        }
        $s.bomDone = true;
        if ($n >= 3 and $s.buffer[0..3] == BOM) {
            $pos = 3;
        }
    }
    while ($pos < $n and ($max == 0 or len($s.ready) < $max)) {
        if ($s.skipLF) {
            $s.skipLF = false;
            if ($s.buffer[$pos..$pos + 1] == LF) {
                $pos = $pos + 1;
                continue;
            }
        }
        if ($s.nextCR < $pos) {
            $s.nextCR = nextAt($s.buffer, CR, $pos);
        }
        if ($s.nextLF < $pos) {
            $s.nextLF = nextAt($s.buffer, LF, $pos);
        }
        def end as int init $s.nextLF;
        if ($s.nextCR < $end) {
            $end = $s.nextCR;
            $s.skipLF = true;
        }
        if ($end == $n) {
            $s.skipLF = false;
            $s.pending[] = $s.buffer[$pos..$n];
            $s.pendingBytes = $s.pendingBytes + $n - $pos;
            $pos = $n;
            break;
        }
        def line as string init lineOf($s.pending, $s.pendingBytes, $s.buffer, $pos, $end);
        $s.pending = [];
        $s.pendingBytes = 0;
        $pos = $end + 1;
        if ($line == "") {
            # Dispatch (WHATWG "dispatch the event"): the last event ID is set
            # even when no event goes out, and an event without data is none.
            $s.lastId = $s.idBuffer;
            if (len($s.data) > 0) {
                $s.ready[] = eventOf($s);
            }
            $s.data = [];
            $s.dataBytes = 0;
            $s.eventType = "";
            continue;
        }
        if (strings.startsWith($line, ":")) {
            continue;
        }
        def f as Field init fieldOf($line);
        if ($f.name == "data") {
            if (len($s.data) >= MAX_EVENT_LINES) {
                throw Error{
                    kind: "limit",
                    message: "sse: event has over {MAX_EVENT_LINES} data lines"
                };
            }
            $s.data[] = $f.value;
            $s.dataBytes = $s.dataBytes + len(encoding.encode("utf-8", $f.value)) + 1;
        } elseif ($f.name == "event") {
            $s.eventType = $f.value;
        } elseif ($f.name == "id" and not strings.contains($f.value, "\0")) {
            $s.idBuffer = $f.value;
        } elseif ($f.name == "retry" and regex.matches('^[0-9]{1,15}$', $f.value)) {
            $s.retryMs = convert.toInt($f.value);
        }
        if ($s.dataBytes > MAX_EVENT_BYTES) {
            limitFail("event data");
        }
    }
    if ($s.pendingBytes + $n - $pos > MAX_EVENT_BYTES) {
        limitFail("line");
    }
    $s.offset = $pos;
    return $s;
}

# feed reads the next piece of the body into the buffer, dropping the part
# already parsed; at the end of the body the stream is done and an event not
# finished by a blank line is dropped.
func feed(stream as Stream) {
    def s as Stream init $stream;
    def r as http.StreamRead init http.readStream($s.source);
    $s.source = $r.stream;
    if ($r.done) {
        $s.done = true;
        $s.buffer = $r.data;
        $s.pending = [];
        $s.pendingBytes = 0;
        $s.data = [];
        $s.dataBytes = 0;
        $s.eventType = "";
    } else {
        $s.buffer = binary.concat($s.buffer[$s.offset..], $r.data);
    }
    $s.offset = 0;
    $s.nextCR = -1;
    $s.nextLF = -1;
    return $s;
}

# isEventStream reports whether a Content-Type is text/event-stream.
func isEventStream(headers as map of string to string) {
    if (not maps.has($headers, "content-type")) {
        return false;
    }
    def media as string init strings.split($headers["content-type"], ";")[0];
    return strings.lower(strings.trim($media)) == "text/event-stream";
}

# ErrorBody is the start of a refused response's body and why the read
# stopped short ("" when the body ended within ERROR_BODY_BYTES).
def struct ErrorBody {
    data as bytes,
    cut as string
};

# errorBody reads at most ERROR_BODY_BYTES of a refused response's body. A body
# longer than that is cut at a UTF-8 character boundary; an error reading it
# (the body cap, the idle timeout, a cut connection) ends the read too, so the
# caller still reports the status. Only a cancelled task passes through.
func errorBody(source as http.Stream) {
    def s as http.Stream init $source;
    def pieces as list of bytes init [];
    def got as int init 0;
    def cut as string init "";
    while ($got <= ERROR_BODY_BYTES) {
        try {
            def r as http.StreamRead init http.readStream($s);
            $s = $r.stream;
            if ($r.done) {
                break;
            }
            $pieces[] = $r.data;
            $got = $got + len($r.data);
        } catch (e) {
            if ($e.kind == "cancelled") {
                throw $e;
            }
            $cut = $e.kind;
            break;
        }
    }
    def data as bytes init binary.join($pieces);
    if (len($data) > ERROR_BODY_BYTES) {
        def end as int init ERROR_BODY_BYTES;
        # Back off to the start of a character split by the cut.
        while ($end > 0 and ($data[$end] & 0xC0) == 0x80) {
            $end = $end - 1;
        }
        $data = $data[..$end];
        $cut = "truncated";
    }
    return ErrorBody{data: $data, cut: $cut};
}

# refuse closes a response that is not an event stream and throws SseError
# with its status, headers and (for a non-200) the start of its body.
func refuse(source as http.Stream) {
    def body as string init "";
    def message as string init "sse: response is not text/event-stream";
    if ($source.status != 200) {
        $message = "sse: server answered {$source.status}";
        def eb as ErrorBody init errorBody($source);
        if ($eb.cut == "truncated") {
            $message = $message + " (body truncated to {ERROR_BODY_BYTES} bytes)";
        } elseif ($eb.cut != "") {
            $message = $message + " (body cut short: {$eb.cut})";
        }
        try {
            $body = encoding.decode("utf-8", $eb.data);
        } catch (e) {
            if ($e.kind != "encoding") {
                throw $e;
            }
            $message = $message + " (body is not valid UTF-8)";
        }
    }
    http.closeStream($source);
    throw SseError{
        kind: "sse",
        message: $message,
        status: $source.status,
        headers: $source.headers,
        body: $body
    };
}

/**
 * Open an event stream: send the request with `Accept: text/event-stream` (in
 * place of any `Accept` in `headers`) and check the answer is `200` with
 * Content-Type `text/event-stream` (WHATWG: anything else fails the
 * connection). Redirects are not followed. `options` work as for
 * `http.openStream`: the body cap bounds the whole stream (64 MiB by default;
 * `math.MAX_INT` for a long-lived one) and the idle timeout each read, so a
 * server's keep-alive comments must come more often than it. A `deadlineMs`
 * bounds the whole stream, from `open` to its end.
 * @param method {string} the HTTP method ("GET", or "POST" with a JSON body)
 * @param url {string} the absolute request URL
 * @param headers {map of string to string} request headers ({} for none)
 * @param body {string} the request body ("" for none)
 * @param options? {http.Options} timeout, body cap and TLS; maxRedirects and maxRetries must be 0;
 *   left out, the defaults
 * @return {Stream} the open stream
 * @throws {SseError} kind "sse" for a status other than 200 (with its status, headers and
 *   at most the first 64 KiB of its body) or another Content-Type; errors of
 *   `http.openStream` pass through
 */
export func open(
    method as string,
    url as string,
    headers as map of string to string,
    body as string,
    options? as http.Options) as Stream {
    def h as map of string to string init {};
    for (def k in $headers) {
        if (strings.lower($k) != "accept") {
            $h[$k] = $headers[$k];
        }
    }
    $h["Accept"] = "text/event-stream";
    def source as http.Stream init http.openStream($method, $url, $h, $body, $options);
    if ($source.status != 200 or not isEventStream($source.headers)) {
        refuse($source);
    }
    def s as Stream;
    # Small reads keep the unparsed bytes a Stream carries from one `next` to
    # the next small: they are copied with it on every call.
    $source.pieceBytes = PIECE_BYTES;
    $s.source = $source;
    $s.status = $source.status;
    $s.headers = $source.headers;
    return $s;
}

/**
 * Read the next event, waiting for it to arrive. Returns `done` once the
 * server ends the stream (an event not finished by a blank line is dropped).
 * Reassign the stream: `$s = $r.stream;`. After an error the connection is
 * closed.
 * @param stream {Stream} the stream (from `open` or the last `Read`)
 * @return {Read} the event, whether the stream is done, and the stream to read on from
 * @throws {Error} kind "limit" for a line or an event's data over 16 MiB, or over 65536 data lines
 *   in one event (or the body cap), "sse" (`SseError`) for invalid UTF-8, and the errors of
 *   `http.readStream` ("timeout", "closed", ...)
 */
export func next(stream as Stream) as Read {
    # The stream is threaded as `$s = f($s)`, which moves it rather than
    # copying the buffer.
    def s as Stream init $stream;
    errdefer http.closeStream($s.source);
    while (true) {
        $s = scan($s, 1);
        if (len($s.ready) > 0) {
            def event as Event init $s.ready[0];
            $s.ready = [];
            return Read{event: $event, done: false, stream: $s};
        }
        if ($s.done) {
            def none as Event;
            return Read{event: $none, done: true, stream: $s};
        }
        $s = feed($s);
    }
    return Read{event: Event{event: "", data: "", id: "", retryMs: 0}, done: true, stream: $s};
}

/**
 * Close a stream early (or after it ended: closing twice is safe). A `next`
 * blocked on it in another task fails with kind "closed".
 * @param stream {Stream} the stream to close
 */
export func close(stream as Stream) as null {
    http.closeStream($stream.source);
    return;
}

/**
 * Parse a whole `text/event-stream` body already read (by the same rules as
 * `next`): the events in order; an event not finished by a blank line is
 * dropped.
 * @param text {string} the stream text
 * @return {list of Event} the events
 * @throws {Error} kind "limit" for a line, or an event's data, past the caps of `next`
 * @example
 * def events as list of sse.Event init sse.parse("data: a\ndata: b\n\nevent: x\ndata: c\n\n");
 * # [Event{event: "message", data: "a\nb", ...}, Event{event: "x", data: "c", ...}]
 */
export func parse(text as string) as list of Event {
    def s as Stream;
    $s.buffer = encoding.encode("utf-8", $text);
    return scan($s, 0).ready;
}

/**
 * Write one event in the event-stream format, ending with the blank line that
 * dispatches it: `event:` when set, `id:` when set, `retry:` when `retryMs` is
 * positive, then one `data:` line per line of `data` (split at CR, LF and
 * CRLF).
 * @param event {Event} the event
 * @return {string} the event's lines
 * @throws {SseError} kind "sse" for CR or LF in the type or id, NUL in the id, or a
 *   negative retryMs
 * @example
 * sse.format(sse.Event{event: "update", data: "a\nb", id: "7", retryMs: 0});
 * # "event: update\nid: 7\ndata: a\ndata: b\n\n"
 */
export func format(event as Event) as string {
    if (regex.matches('[\r\n]', $event.event)) {
        fail("event type holds a line break");
    }
    if (regex.matches('[\r\n\x00]', $event.id)) {
        fail("event id holds a line break or NUL");
    }
    if ($event.retryMs < 0) {
        fail("retryMs must be >= 0, got {$event.retryMs}");
    }
    def out as list of string init [];
    if ($event.event != "") {
        $out[] = "event: " + $event.event + "\n";
    }
    if ($event.id != "") {
        $out[] = "id: " + $event.id + "\n";
    }
    if ($event.retryMs > 0) {
        $out[] = "retry: {$event.retryMs}\n";
    }
    def data as string init strings.replace(strings.replace($event.data, "\r\n", "\n"), "\r", "\n");
    for (def line in strings.split($data, "\n")) {
        $out[] = "data: " + $line + "\n";
    }
    return strings.join($out, "") + "\n";
}
