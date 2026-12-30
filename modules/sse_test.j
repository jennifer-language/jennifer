# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# sse_test.j - tests for sse.j. Run with:
#
#     jennifer test modules/sse_test.j
#
# The overlay splices sse.j in front of this file. The parser is tested on
# whole texts (`parse`) and, through `open` / `next`, against a fake server on
# `net.listen` that writes chunked frames with pauses between them.
use testing;
use net;
use task;
use time;
use math;
use io;
use os;
use convert;
use channel;

# --- the parser (WHATWG "Server-sent events", "Parsing an event stream") ---

func testParseFieldsAndDefaults() {
    def evs as list of Event init parse("data: hello\n\nevent: add\ndata: 2\nid: 7\n\n");
    testing.assertEqual(len($evs), 2);
    testing.assertEqual($evs[0], Event{event: "message", data: "hello", id: "", retryMs: 0});
    testing.assertEqual($evs[1], Event{event: "add", data: "2", id: "7", retryMs: 0});
}

# CR, LF and CRLF all end a line, mixed in one stream.
func testParseLineEnds() {
    def evs as list of Event init parse("data: a\rdata: b\r\ndata: c\n\r\ndata: d\r\r");
    testing.assertEqual(len($evs), 2);
    testing.assertEqual($evs[0].data, "a\nb\nc");
    testing.assertEqual($evs[1].data, "d");
}

# A leading BOM is dropped once; a second one is data.
func testParseBom() {
    def evs as list of Event init parse("﻿data: x\n\n﻿data: y\n\n");
    testing.assertEqual(len($evs), 1);
    testing.assertEqual($evs[0].data, "x");
    testing.assertEqual(parse("﻿: c\ndata: z\n\n")[0].data, "z");
}

# Comment lines are skipped; one space after the colon is dropped, not two; a
# line without a colon is a field with an empty value; unknown fields are
# ignored; an event without data is none (WHATWG's examples).
func testParseFieldRules() {
    def evs as list of Event init parse(
        ": keep-alive\n\ndata:no space\ndata:  two\nfoo: bar\n\n" +
            "data\n\ndata\ndata\n\nevent: e\n\n");
    testing.assertEqual(len($evs), 3);
    testing.assertEqual($evs[0].data, "no space\n two");
    testing.assertEqual($evs[1].data, "");
    testing.assertEqual($evs[2].data, "\n");
    testing.assertEqual($evs[2].event, "message");
}

# The id carries over to later events; an empty id resets it; an id with NUL is
# ignored. retry is taken only when all digits.
func testParseIdAndRetry() {
    def evs as list of Event init parse(
        "id: 1\ndata: a\n\ndata: b\n\nid\ndata: c\n\n" +
            "id: 2\0x\nretry: 1x\ndata: d\n\nretry: 3000\n\ndata: e\n\n");
    testing.assertEqual(len($evs), 5);
    testing.assertEqual($evs[0].id, "1");
    testing.assertEqual($evs[1].id, "1");
    testing.assertEqual($evs[2].id, "");
    testing.assertEqual($evs[3].id, "");
    testing.assertEqual($evs[3].retryMs, 0);
    testing.assertEqual($evs[4].retryMs, 3000);
}

# An event not finished by a blank line is dropped, a half line too.
func testParseDropsUnfinished() {
    testing.assertEqual(len(parse("data: a\n\ndata: b\n")), 1);
    testing.assertEqual(len(parse("data: a\n\ndata: b")), 1);
    testing.assertEqual(len(parse("")), 0);
}

func testFormatRoundTrips() {
    testing.assertEqual(
        format(Event{event: "update", data: "a\nb", id: "7", retryMs: 0}),
        "event: update\nid: 7\ndata: a\ndata: b\n\n");
    testing.assertEqual(format(Event{event: "", data: "", id: "", retryMs: 0}), "data: \n\n");
    def cases as list of Event init [
        Event{event: "message", data: "x", id: "", retryMs: 0},
        Event{event: "e", data: "one\ntwo\n", id: "id-1", retryMs: 2500},
        Event{event: "message", data: " lead", id: "", retryMs: 0}
    ];
    for (def e in $cases) {
        testing.assertEqual(parse(format($e)), [$e]);
    }
    testing.assertEqual(
        parse(format(Event{event: "", data: "a\r\nb\rc", id: "", retryMs: 0}))[0].data,
        "a\nb\nc");
}

func formatBadEvent() {
    format(Event{event: "a\nb", data: "", id: "", retryMs: 0});
}

func formatBadId() {
    format(Event{event: "", data: "", id: "a\0", retryMs: 0});
}

func formatBadRetry() {
    format(Event{event: "", data: "", id: "", retryMs: -1});
}

func testFormatRefusals() {
    testing.assertThrows("formatBadEvent", "sse");
    testing.assertThrows("formatBadId", "sse");
    testing.assertThrows("formatBadRetry", "sse");
}

# Invalid UTF-8 in the stream is an error, not replaced.
func testParseInvalidUtf8() {
    def kind as string init "";
    try {
        def s as Stream;
        $s.buffer = encoding.fromText("hex", "646174613a20ff0a0a");
        scan($s, 0);
    } catch (e) {
        def se as SseError init $e;
        $kind = $se.kind + " " + $se.message;
    }
    testing.assertEqual($kind, "sse sse: stream is not valid UTF-8");
}

# Many events in one buffer are parsed in one pass, not one rescan each.
func testParseManyEvents() {
    def text as string init strings.replicate("data: 0123456789\n\n", 20000);
    def t0 as time.Time init time.now();
    testing.assertEqual(len(parse($text)), 20000);
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(5000));
}

# --- over the wire ------------------------------------------------------

def const SSE_HEAD as string init "HTTP/1.1 200 OK\r\n" +
    "Content-Type: text/event-stream; charset=utf-8\r\n" +
    "Transfer-Encoding: chunked\r\n\r\n";

# chunk frames `text` as one chunk.
func chunk(text as string) {
    return io.sprintf("%d|base=16", len(encoding.encode("utf-8", $text))) + "\r\n" + $text + "\r\n";
}

# readHead reads a request head (and a Content-Length body) off `c`.
func readHead(c as net.Conn) {
    def crlf2 as bytes init encoding.encode("utf-8", "\r\n\r\n");
    def buf as bytes init net.readBytes($c, 4096);
    while (binary.indexOf($buf, $crlf2) < 0) {
        $buf = binary.concat($buf, net.readBytes($c, 4096));
    }
    def text as string init encoding.decode("utf-8", $buf);
    def m as regex.Match init regex.find('(?i)content-length: ([0-9]+)', $text);
    if ($m.start >= 0) {
        def want as int init binary.indexOf($buf, $crlf2) + 4 + convert.toInt($m.groups[0]);
        while (len($buf) < $want) {
            $buf = binary.concat($buf, net.readBytes($c, 4096));
        }
    }
    return encoding.decode("utf-8", $buf);
}

# serve accepts one connection, reads the request, writes each frame with
# `pauseMs` between them, and closes. Returns the request.
func serve(listener as net.Listener, frames as list of string, pauseMs as int) {
    def c as net.Conn init net.accept($listener);
    def req as string init readHead($c);
    for (def f in $frames) {
        time.sleep(time.fromMilliseconds($pauseMs));
        try {
            net.writeBytes($c, encoding.encode("utf-8", $f));
        } catch (e) {
            break;
        }
    }
    net.close($c);
    return $req;
}

# serveHeld accepts one connection, reads the request, writes `frames`, and
# keeps the connection open until `release` says so.
func serveHeld(listener as net.Listener, frames as list of string, release as channel of bool) {
    def c as net.Conn init net.accept($listener);
    readHead($c);
    try {
        for (def f in $frames) {
            net.writeBytes($c, encoding.encode("utf-8", $f));
        }
    } catch (e) { # lint-disable: L103
        # the client closed early
    }
    channel.recvTimeout($release, 30000);
    net.close($c);
}

# Run is what a stream read to the end saw.
def struct Run {
    events as list of Event,
    kind as string,
    request as string,
    lastId as string
};

# run opens an event stream to a server writing `frames` and reads it to the end.
func run(frames as list of string, pauseMs as int, o as http.Options) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of string init spawn {
        return serve($listener, $frames, $pauseMs);
    };
    def out as Run init Run{events: [], kind: "", request: "", lastId: ""};
    try {
        def s as Stream init open("GET", "http://" + $addr + "/events", {"accept": "*/*"}, "", $o);
        while (true) {
            def r as Read init next($s);
            $s = $r.stream;
            if ($r.done) {
                break;
            }
            $out.events[] = $r.event;
        }
        $out.lastId = $s.lastId;
    } catch (e) {
        $out.kind = $e.kind;
    }
    $out.request = task.wait($server);
    net.close($listener);
    return $out;
}

# Events come through as the frames arrive: a frame split across reads, a
# CRLF split between two chunks, keep-alive comments, the BOM; Accept is sent
# in place of the caller's.
func testStreamEvents() {
    def r as Run init run(
        [
            SSE_HEAD + chunk("﻿: hi\r\n\r\n"),
            chunk("id: 1\r"),
            chunk("\ndata: par"),
            chunk("t one\r\ndata: two\r"),
            chunk("\n\r"),
            chunk("\n: keep-alive\n\n"),
            chunk("event: done\ndata: end\n\n"),
            chunk("data: unfinished\n"),
            "0\r\n\r\n"
        ],
        15,
        http.defaultOptions());
    testing.assertEqual($r.kind, "");
    testing.assertEqual(len($r.events), 2);
    testing.assertEqual(
        $r.events[0],
        Event{event: "message", data: "part one\ntwo", id: "1", retryMs: 0});
    testing.assertEqual($r.events[1], Event{event: "done", data: "end", id: "1", retryMs: 0});
    testing.assertEqual($r.lastId, "1");
    testing.assertContains($r.request, "\r\nAccept: text/event-stream\r\n");
    testing.assertFalse(strings.contains($r.request, "*/*"));
}

# The idle timeout bounds each wait: a server silent past it is "timeout".
func testStreamIdleTimeout() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def release as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveHeld($listener, [SSE_HEAD + chunk("data: a\n\n")], $release);
    };
    def o as http.Options;
    $o.timeoutMs = 150;
    def kind as string init "";
    try {
        def s as Stream init open("GET", "http://" + net.address($listener) + "/", {}, "", $o);
        while (true) {
            def r as Read init next($s);
            $s = $r.stream;
            if ($r.done) {
                break;
            }
        }
    } catch (e) {
        $kind = $e.kind;
    }
    channel.send($release, true);
    task.wait($server);
    net.close($listener);
    testing.assertEqual($kind, "timeout");
}

# A cut stream is "closed"; a line or an event's data past 16 MiB is "limit".
func testStreamCutAndCaps() {
    testing.assertEqual(
        run([SSE_HEAD + chunk("data: a\n\n") + "5\r\nda"], 0, http.defaultOptions()).kind,
        "closed");
    def o as http.Options;
    $o.maxBytes = math.MAX_INT;
    def line as string init strings.replicate("x", 9000000);
    def long as Run init run(
        [
            SSE_HEAD + chunk("data: " + $line),
            chunk($line),
            chunk("\n\n0\r\n\r\n")
        ],
        0,
        $o);
    testing.assertEqual($long.kind, "limit");
    def many as Run init run(
        [
            SSE_HEAD + chunk("data: " + $line + "\n"),
            chunk("data: " + $line + "\n\n"),
            "0\r\n\r\n"
        ],
        0,
        $o);
    testing.assertEqual($many.kind, "limit");
    # the cap counts bytes: 18,000,000 bytes in 9,000,000 characters
    def wide as string init strings.replicate("é", 4500000);
    def bytesOver as Run init run(
        [
            SSE_HEAD + chunk("data: " + $wide + "\n"),
            chunk("data: " + $wide + "\n\n"),
            "0\r\n\r\n"
        ],
        0,
        $o);
    testing.assertEqual($bytesOver.kind, "limit");
    def small as http.Options;
    $small.maxBytes = 20;
    testing.assertEqual(
        run([SSE_HEAD + chunk("data: 0123456789\n\n"), chunk("data: 012\n\n")], 0, $small).kind,
        "limit");
}

# refused opens a stream to a server answering `reply` and returns its SseError.
func refused(reply as string) {
    return refusedWith([$reply], http.defaultOptions());
}

# refusedWith is `refused` for a reply written in `frames`, with options `o`.
func refusedWith(frames as list of string, o as http.Options) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of string init spawn {
        return serve($listener, $frames, 0);
    };
    def got as SseError init SseError{kind: "", message: "", status: 0, headers: {}, body: ""};
    try {
        open("POST", "http://" + $addr + "/v1/messages", {}, '{"stream":true}', $o);
    } catch (e) {
        $got = $e;
    }
    task.wait($server);
    net.close($listener);
    return $got;
}

# A status other than 200 is SseError with the status, headers and body; a 200
# of another Content-Type is SseError too.
func testOpenRefusals() {
    def a as SseError init refused(
        "HTTP/1.1 429 Too Many Requests\r\nContent-Type: application/json\r\n" +
            "Content-Length: 16\r\n\r\n" +
            '{"error":"slow"}');
    testing.assertEqual($a.kind, "sse");
    testing.assertEqual($a.status, 429);
    testing.assertEqual($a.body, '{"error":"slow"}');
    testing.assertEqual($a.headers["content-type"], "application/json");
    def b as SseError init refused(
        "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n\{\}");
    testing.assertEqual($b.kind, "sse");
    testing.assertEqual($b.status, 200);
    testing.assertEqual($b.body, "");
    def c as SseError init refused("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nhi");
    testing.assertEqual($c.kind, "sse");
}

# A refused response's body is read only up to its first 64 KiB (cut at a
# character boundary), whatever the body cap, so an endless error body cannot
# fill memory; the error stays SseError with the status even when reading the
# body fails.
func testOpenRefusalBodyBounded() {
    # Claims 1 GiB, sends 1 MiB of "x" + "é"..., then closes.
    def head as string init "HTTP/1.1 503 Service Unavailable\r\nContent-Type: text/plain\r\n" +
        "Content-Length: 1073741824\r\n\r\nx";
    def frames as list of string init [$head];
    for (def i in 0..16) {
        $frames[] = strings.replicate("é", 32768);
    }
    def o as http.Options;
    $o.maxBytes = math.MAX_INT;
    def a as SseError init refusedWith($frames, $o);
    testing.assertEqual($a.kind, "sse");
    testing.assertEqual($a.status, 503);
    testing.assertEqual($a.message, "sse: server answered 503 (body truncated to 65536 bytes)");
    # Byte 65536 is the second byte of an "é": the cut backs off before it.
    testing.assertEqual(len(encoding.encode("utf-8", $a.body)), 65535);
    testing.assertEqual($a.body, "x" + strings.replicate("é", 32767));
    testing.assertEqual($a.headers["content-type"], "text/plain");
    # Past a small body cap, whether the body is ended by closing or declares a
    # Content-Length over the cap: still SseError, the status kept.
    $frames[0] = "HTTP/1.1 503 Service Unavailable\r\nConnection: close\r\n\r\nx";
    def small as http.Options;
    $small.maxBytes = 1000;
    def b as SseError init refusedWith($frames, $small);
    testing.assertEqual($b.kind, "sse");
    testing.assertEqual($b.status, 503);
    testing.assertEqual($b.message, "sse: server answered 503 (body cut short: limit)");
    $frames[0] = "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 5000\r\n\r\nx";
    def c as SseError init refusedWith($frames, $small);
    testing.assertEqual($c.kind, "sse");
    testing.assertEqual($c.status, 503);
    testing.assertEqual($c.message, "sse: server answered 503 (body cut short: limit)");
}

# timedRun is how long `run` takes, in milliseconds; it must read `want` events.
func timedRun(frames as list of string, want as int) {
    def o as http.Options;
    $o.maxBytes = math.MAX_INT;
    def t0 as time.Time init time.now();
    def r as Run init run($frames, 0, $o);
    def took as int init time.milliseconds(time.sub(time.now(), $t0));
    testing.assertEqual($r.kind, "");
    testing.assertEqual(len($r.events), $want);
    return $took;
}

# A long line costs what the same bytes in short lines do: the unfinished line
# is neither copied nor searched again on each read (which would make an
# 8 MiB line take about 25 times as long).
func testStreamLongLineLinear() {
    def size as int init 8388608;
    def longText as string init "data: " + strings.replicate("x", $size) + "\n\n";
    def line as string init "data: " + strings.replicate("x", 1016) + "\n";
    def shortText as string init strings.replicate($line, $size // 1024) + "\n";
    def long as int init timedRun([SSE_HEAD + chunk($longText) + "0\r\n\r\n"], 1);
    def short as int init timedRun([SSE_HEAD + chunk($shortText) + "0\r\n\r\n"], 1);
    testing.assertTrue($long < 4 * $short + 1500);
}

# Closing a stream from another task ends a `next` blocked on it ("closed").
func testCloseFromAnotherTask() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def release as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveHeld($listener, [SSE_HEAD + chunk("data: a\n\n")], $release);
    };
    def s as Stream init open("GET", "http://" + $addr + "/", {}, "", http.defaultOptions());
    def r as Read init next($s);
    $s = $r.stream;
    testing.assertEqual($r.event.data, "a");
    def shared as Stream init $s;
    # The server sends nothing more, so `next` blocks until the close. The
    # pause aims the close at a `next` already blocked; a close that lands
    # first ends it with "closed" all the same.
    def closer as task of null init spawn {
        time.sleep(time.fromMilliseconds(100));
        close($shared);
    };
    def kind as string init "";
    try {
        next($s);
    } catch (e) {
        $kind = $e.kind;
    }
    task.wait($closer);
    close($s);
    channel.send($release, true);
    task.wait($server);
    net.close($listener);
    testing.assertEqual($kind, "closed");
}

# timeBudget stretches a wall-clock upper bound by $JENNIFER_TEST_SLOWDOWN (a
# number >= 1, default 1; CI sets it on its slow jobs and the release
# workflow's QEMU rows). Any other value fails the test. Lower bounds are never
# stretched.
func timeBudget(ms as int) as int {
    def name as string init "JENNIFER_TEST_SLOWDOWN";
    def v as string init os.getEnv($name);
    if ($v == "") {
        return $ms;
    }
    def f as float init 0.0;
    try {
        $f = convert.toFloat($v);
    } catch (e) {
        if ($e.kind != "convert") {
            throw $e;
        }
    }
    testing.assertEqual("{$name}={$v} is >= 1: {$f >= 1.0}", "{$name}={$v} is >= 1: true");
    return math.ceil($ms * $f);
}

# An event of more than MAX_EVENT_LINES data lines is kind "limit": an empty data
# line counts one byte against the byte cap and costs far more in memory.
func testDataLinesAreCapped() {
    def lines as string init strings.replicate("data\n", MAX_EVENT_LINES);
    def got as list of Event init parse($lines + "\ndata: x\n\n");
    testing.assertEqual(len($got), 2);
    testing.assertEqual(len($got[0].data), MAX_EVENT_LINES - 1);
    testing.assertThrowsArgs("parse", [$lines + "data\n\n"], "limit");
}
