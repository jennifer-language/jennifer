#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * A tiny web app with the web framework module.
 * Registers routes against handler func values, serves them on an ephemeral local port in a spawned
 * task, then acts as its own client to exercise the routes and prints the results. Self-contained,
 * so it needs no external service - just the default jennifer binary (the httpd engine is
 * net-backed).
 * @module web_demo
 */
use io;
use httpd;
use task;
use json;
use kv;
use strings;
use time;
import "../../modules/web.j" as web;
import "../../modules/http.j" as http;
import "../../modules/sse.j" as sse;

# The app owns its session store. A real app would use the `session` module; here
# a `kv` store of counts keyed by session id keeps the demo self-contained: its
# handlers run at the same time and may not change a global. `web` only manages
# the id cookie.
def visits as kv.Store init kv.open();

# --- handlers: each takes a web.Context ------------------------------------

/**
 * Handle GET / - the welcome page.
 * @param ctx {web.Context} the request context
 */
func showHome(ctx as web.Context) {
    web.text($ctx, 200, "welcome to the jennifer web demo\n");
}

/**
 * Handle GET /users/:id - echo the captured id as JSON.
 * @param ctx {web.Context} the request context
 */
func showUser(ctx as web.Context) {
    def id as string init web.param($ctx, "id");
    def out as json.Value init json.map();
    $out = json.set($out, "/id", $id);
    $out = json.set($out, "/method", web.method($ctx));
    web.sendJson($ctx, 200, $out);
}

/**
 * Handle GET /hit - count visits per session. web.sessionId mints an id cookie
 * on first use; the count lives in the app-owned store keyed by that id.
 * @param ctx {web.Context} the request context
 */
func hit(ctx as web.Context) {
    def id as string init web.sessionId($ctx, "sid");
    def n as int init kv.incr($visits, $id, 1);
    web.text($ctx, 200, "visits this session: {$n}\n");
}

/**
 * Handle GET /progress - report a job's progress as server-sent events. The
 * stream ends when the handler returns.
 * @param ctx {web.Context} the request context
 */
func progress(ctx as web.Context) {
    def out as web.ResponseStream init web.events($ctx);
    for (def percent in [0, 50, 100]) {
        def e as sse.Event;
        $e.event = "progress";
        $e.data = "{$percent}%";
        web.write($out, sse.format($e));
        web.flush($out);
        time.sleep(time.fromMilliseconds(20));
    }
}

/**
 * Middleware: tag every response with an X-Powered-By header.
 * @param ctx {web.Context} the request context
 * @return {bool} true to continue to the route handler
 */
func addServerHeader(ctx as web.Context) {
    web.setHeader($ctx, "X-Powered-By", "jennifer/web");
    return true;
}

# --- build the app ----------------------------------------------------------

def app as web.App init web.new();
$app = web.before($app, addServerHeader);
$app = web.get($app, "/", showHome);
$app = web.get($app, "/users/:id", showUser);
$app = web.get($app, "/hit", hit);
$app = web.get($app, "/progress", progress);

# --- serve on an ephemeral port, in the background --------------------------

def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn {
    web.serveOn($app, $srv);
};

# --- act as our own client --------------------------------------------------

def noHeaders as map of string to string init {};

def home as http.Response init http.get("http://" + $addr + "/", $noHeaders);
io.printf("GET /          -> %d %s", $home.status, $home.body);

def user as http.Response init http.get("http://" + $addr + "/users/7", $noHeaders);
io.printf("GET /users/7   -> %d %s\n", $user.status, $user.body);

def missing as http.Response init http.get("http://" + $addr + "/missing", $noHeaders);
io.printf("GET /missing   -> %d %s", $missing.status, $missing.body);

# A session round-trip: the first hit mints a cookie; replaying it counts up.
def firstHit as http.Response init http.get("http://" + $addr + "/hit", $noHeaders);
io.printf("GET /hit (new) -> %d %s", $firstHit.status, $firstHit.body);
def setCookie as string init http.header($firstHit, "Set-Cookie");
def pair as string init $setCookie[..strings.indexOf($setCookie, ";")];
def withCookie as map of string to string init {};
$withCookie["Cookie"] = $pair;
def secondHit as http.Response init http.get("http://" + $addr + "/hit", $withCookie);
io.printf("GET /hit (same)-> %d %s", $secondHit.status, $secondHit.body);

# Each event is read as the handler sends it.
def events as sse.Stream init sse.open(
    "GET",
    "http://" + $addr + "/progress",
    $noHeaders,
    "",
    http.defaultOptions());
io.printf("GET /progress  -> %d", $events.status);
while (true) {
    def r as sse.Read init sse.next($events);
    $events = $r.stream;
    if ($r.done) {
        break;
    }
    io.printf(" %s", $r.event.data);
}
io.printf("\n");
sse.close($events);

# --- shut down cleanly ------------------------------------------------------

httpd.shutdown($srv);
task.wait($server);
io.printf("server stopped cleanly\n");
