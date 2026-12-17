#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Read server-sent events with the sse module. A loopback server in a spawned
 * task writes a `text/event-stream` body a frame at a time, with a keep-alive
 * comment between events; the client reads each event as it arrives. Then
 * `format` writes an event and `parse` reads a whole body back. Needs the
 * default `jennifer` binary (the module uses `net`).
 * @module sse_demo
 */
use io;
use net;
use task;
use time;
use encoding;
use strings;
import "../../modules/http.j" as http;
import "../../modules/sse.j" as sse;

# serve answers one request with an event stream: the head, then each frame
# after a short pause, then the end of the body (the server closes).
func serve(listenerArg as net.Listener, framesArg as list of string) {
    def c as net.Conn init net.accept($listenerArg);
    net.readBytes($c, 4096);
    net.writeBytes(
        $c,
        encoding.encode("utf-8", "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n"));
    for (def f in $framesArg) {
        time.sleep(time.fromMilliseconds(50));
        net.writeBytes($c, encoding.encode("utf-8", $f));
    }
    net.close($c);
}

def listener as net.Listener init net.listen("127.0.0.1:0");
def frames as list of string init [
    "id: 1\nevent: token\ndata: Hello\n\n",
    ": keep-alive\n\n",
    "id: 2\nevent: token\ndata: world\n\n",
    "event: done\ndata: " + '{"tokens": 2}' + "\n\n"
];
def server as task of null init spawn {
    serve($listener, $frames);
};

# A POST with a JSON body, as the LLM APIs stream; the idle timeout bounds each
# wait for the next event.
def o as http.Options;
$o.timeoutMs = 5000;
def s as sse.Stream init sse.open(
    "POST",
    "http://" + net.address($listener) + "/v1/stream",
    {"Content-Type": "application/json"},
    '{"stream": true}',
    $o);
io.printf("status %d, %s\n", $s.status, $s.headers["content-type"]);
while (true) {
    def r as sse.Read init sse.next($s);
    $s = $r.stream;
    if ($r.done) {
        break;
    }
    io.printf("event %s, id %s, data %s\n", $r.event.event, $r.event.id, $r.event.data);
}
io.printf("last event id: %s (send it as Last-Event-ID to resume)\n", $s.lastId);
task.wait($server);
net.close($listener);

# The server side of the format, and a body read whole.
def text as string init sse.format(sse.Event{
    event: "update",
    data: "line 1\nline 2",
    id: "9",
    retryMs: 0
});
io.printf("%s", $text);
for (def e in sse.parse($text + "data: plain\n\n")) {
    io.printf("parsed: %s, %d data line(s)\n", $e.event, len(strings.split($e.data, "\n")));
}
