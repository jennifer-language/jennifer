# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.32.0
# pragma-jennifer-capability: net

/**
 * An ergonomic HTTP framework over the `httpd` server engine. Register routes
 * against handler **func values**, then `web.run` owns the accept loop, matches
 * each request, and dispatches to the handler. A handler is a `func` value: a
 * function passed by its bare name (`web.get($app, "/x", showUser)`) or a func
 * literal (`func(ctx as web.Context) { ... }`), which can capture what it
 * needs. It is called through its home interpreter, so an entry-program
 * handler runs in the entry program's context across the module boundary.
 * Routing supports `:param` segments, a middleware
 * chain, and a custom not-found handler. Response and request helpers hang off
 * the `web.Context` so a handler rarely reaches for `httpd` directly. Needs the
 * default `jennifer` binary (the `httpd` engine is net-backed; the constrained
 * `jennifer-tiny` has no network stack).
 *
 * CONCURRENCY: the serve loop handles requests **concurrently** - it accepts a
 * request, hands it to its own `spawn`ed worker, and immediately accepts the
 * next, so a handler that blocks (a `sql` query, an outbound `http` call, a slow
 * filesystem read) does not stall every other request. In-flight concurrency
 * is bounded by the `httpd` engine's accept rate. Dispatch calls each handler
 * func value, which runs in its home (entry-program) context. The workers are
 * tasks started in this module, so a handler reads the entry program's live
 * globals but may not change them: assigning a top-level variable throws
 * `"runtime"`. Keep state shared between requests in a `kv` store, the `session`
 * module or a channel. A handler that streams (`web.stream`, `web.events`) counts
 * against `httpd.Options.maxStreams` instead of the in-flight limit.
 * @module web
 * @note Handlers run concurrently: they read globals live, assigning one throws
 *   "runtime"; share state via `kv`, `session` or a channel. A throw is a
 *   logged 500. `path` is the matched route's form (`/admin/` reads
 *   `/admin`); `httpd.path` is the path as sent.
 * @example
 * import "web.j" as web;
 *
 * func hello(ctx as web.Context) {
 *     web.text($ctx, 200, "hello " + web.param($ctx, "name") + "\n");
 * }
 *
 * def app as web.App init web.new();
 * $app = web.get($app, "/hello/:name", hello);
 * web.run($app, ":8080");
 */

use httpd;
use io;
use json;
use maps;
use strings;
use convert;
use uuid;
use encoding;
use hash;
use compress;
use os;
use task;
use channel;
use regex;
use math;
import "./multipart.j" as formdata;

/**
 * One registered (method, pattern, handler) triple. Exported only to
 * satisfy the referential-closure rule (App exposes a list of Route); programs
 * never build one directly - they call web.get / web.route.
 * @field method {string} the HTTP method (e.g. "GET")
 * @field pattern {string} the route pattern, with optional `:param` segments
 * @field handler {func} the handler func value to dispatch to
 * @field segs {list of string} the pattern split into segments once, when the
 *   route is registered, so a request does not split every pattern again
 */
export def struct Route {
    method as string,
    pattern as string,
    handler as func,
    segs as list of string
};

/**
 * The value-semantic router state: the routes, the middleware chain (handler
 * func values run before each route), and an optional not-found handler
 * (`hasNotFound` false = the built-in 404). Every registrar returns a fresh App.
 * @field routes {list of Route} the registered routes
 * @field middleware {list of func} handler func values run before each route
 * @field notFound {func} the not-found handler (only when hasNotFound)
 * @field hasNotFound {bool} whether a custom not-found handler is set (else built-in 404)
 * @field cors {CorsOptions} the CORS policy applied by the serve loop (zero-value = off)
 * @field onError {func} the error-handler (only when hasOnError); see web.onError
 * @field hasOnError {bool} whether an error handler is set (stderr always logs regardless)
 * @field onErrorClient {bool} whether the error handler also sees client faults
 *   (answered 4xx): true for web.onError, false for web.onServerError
 * @field allocBudget {int} the per-request allocation budget in bytes (0 = none); see
 *   web.allocBudget; a negative one makes `web.serveOn` / `web.run` throw kind "web"
 */
export def struct App {
    routes as list of Route,
    middleware as list of func,
    notFound as func,
    hasNotFound as bool,
    cors as CorsOptions,
    onError as func,
    hasOnError as bool,
    onErrorClient as bool,
    allocBudget as int
};

/**
 * A cross-origin (CORS) policy. When set on an App via `web.cors`, the serve
 * loop adds the `Access-Control-*` headers to every response and answers a
 * preflight `OPTIONS` request with `204`. A zero-value struct (empty
 * `allowOrigin`) leaves CORS off.
 * @field allowOrigin {string} the `Access-Control-Allow-Origin` value ("*" or an origin; "" = off)
 * @field allowMethods {string} the `Access-Control-Allow-Methods` value ("" omits it)
 * @field allowHeaders {string} the `Access-Control-Allow-Headers` value ("" omits it)
 * @field allowCredentials {bool} add `Access-Control-Allow-Credentials: true`
 * @field maxAgeSec {int} the `Access-Control-Max-Age` (0 omits it; a negative throws kind "web" from
 *   `web.cors` and `web.serveOn`)
 */
export def struct CorsOptions {
    allowOrigin as string,
    allowMethods as string,
    allowHeaders as string,
    allowCredentials as bool,
    maxAgeSec as int
};

/**
 * A request's place in the serve loop. Exported only to satisfy the
 * referential-closure rule (Context holds one); programs never build one.
 * @field slots {channel of bool} the loop's places for requests, one value each
 * @field streaming {channel of bool} its places for handlers that stream, one value each
 * @field maxStreams {int} how many handlers may stream (0 = not under a serve loop)
 * @field opened {channel of int} the id of the response stream the handler opened, 0 for
 *   one whose client had left; closed when the request is done
 */
export def struct Place {
    slots as channel of bool,
    streaming as channel of bool,
    maxStreams as int,
    opened as channel of int
};

/**
 * What a handler receives: the underlying request handle plus the path
 * parameters captured from the matched route (`:id` -> params["id"]).
 * @field req {httpd.Request} the underlying request handle
 * @field params {map of string to string} the captured path parameters
 * @field place {Place} the request's place in the serve loop
 */
export def struct Context {
    req as httpd.Request,
    params as map of string to string,
    place as Place
};

/**
 * A response written in parts, from `web.stream` or `web.events`.
 * @field handle {httpd.Stream} the underlying stream, for `httpd.setWriteDeadline`
 *   and `httpd.setIdleTimeout`
 */
export def struct ResponseStream {
    handle as httpd.Stream
};

/**
 * The error `web` throws, for every error of kind `"web"`: a request body that
 * cannot be read (status 400) or a misconfiguration (status 500). A body parser
 * (`bodyJson`, `form`, `multipartForm`) also throws it, with kind `"limit"` and
 * status 413, for a request body past one of its caps, and `stream` / `events`
 * with kind `"limit"` and status 503 over the server's stream limit. One that
 * escapes a handler or middleware is answered with its `status`; a 4xx is
 * answered without the 500 error dump.
 * @field kind {string} "web", or "limit" for a cap: of a body parser, on open streams
 * @field message {string} what went wrong
 * @field status {int} the HTTP status the safety net answers it with
 */
export def struct WebError {
    kind as string,
    message as string,
    status as int
};

# Match is the internal result of routing a request. Private: it never appears
# in an exported signature. `pattern` is the matched route's.
def struct Match {
    found as bool,
    handler as func,
    params as map of string to string,
    pattern as string
};

# --- registration ----------------------------------------------------------

/**
 * Return an empty App with no routes or middleware.
 * @return {App} a fresh, empty router
 */
export func new() as App {
    def routes as list of Route init [];
    def mw as list of func init [];
    def noCors as CorsOptions;
    def noHandler as func;
    return App{
        routes: $routes,
        middleware: $mw,
        notFound: $noHandler,
        hasNotFound: false,
        cors: $noCors,
        onError: $noHandler,
        hasOnError: false,
        onErrorClient: false,
        allocBudget: 0
    };
}

# routeSegs splits a route pattern for matching. A `:` or `*` with no name is
# refused: it would capture nothing, and a `*` match one segment, not the rest.
func routeSegs(pattern as string) {
    def segs as list of string init splitPath($pattern);
    for (def s in $segs) {
        if ($s == ":" or $s == "*") {
            throw WebError{
                kind: "web",
                message: "web: the route pattern \"{$pattern}\" has a \"{$s}\" without a name " +
                    "(\":id\", \"*rest\")",
                status: 500
            };
        }
    }
    return $segs;
}

/**
 * Register a handler for a method + pattern, returning a new App.
 * @param app {App} the router to extend
 * @param method {string} the HTTP method to match
 * @param pattern {string} the route pattern, with optional `:param` segments
 * @param handler {func} the handler func value
 * @return {App} a new App with the route added
 * @throws {WebError} kind "web", status 500, for a pattern with an unnamed `:` or `*` segment (the
 *   other registrars too)
 */
export func route(app as App, method as string, pattern as string, handler as func) as App {
    def r as Route init Route{
        method: $method,
        pattern: $pattern,
        handler: $handler,
        segs: routeSegs($pattern)
    };
    def out as App init $app;
    $out.routes[] = $r;
    return $out;
}

/**
 * Register a GET handler for a pattern, returning a new App.
 * @param app {App} the router to extend
 * @param pattern {string} the route pattern, with optional `:param` segments
 * @param handler {func} the handler func value
 * @return {App} a new App with the route added
 */
export func get(app as App, pattern as string, handler as func) as App {
    return route($app, "GET", $pattern, $handler);
}

/**
 * Register a POST handler for a pattern, returning a new App.
 * @param app {App} the router to extend
 * @param pattern {string} the route pattern, with optional `:param` segments
 * @param handler {func} the handler func value
 * @return {App} a new App with the route added
 */
export func post(app as App, pattern as string, handler as func) as App {
    return route($app, "POST", $pattern, $handler);
}

/**
 * Register a PUT handler for a pattern, returning a new App.
 * @param app {App} the router to extend
 * @param pattern {string} the route pattern, with optional `:param` segments
 * @param handler {func} the handler func value
 * @return {App} a new App with the route added
 */
export func put(app as App, pattern as string, handler as func) as App {
    return route($app, "PUT", $pattern, $handler);
}

/**
 * Register a PATCH handler for a pattern, returning a new App.
 * @param app {App} the router to extend
 * @param pattern {string} the route pattern, with optional `:param` segments
 * @param handler {func} the handler func value
 * @return {App} a new App with the route added
 */
export func patch(app as App, pattern as string, handler as func) as App {
    return route($app, "PATCH", $pattern, $handler);
}

/**
 * Register a DELETE handler for a pattern, returning a new App.
 * @param app {App} the router to extend
 * @param pattern {string} the route pattern, with optional `:param` segments
 * @param handler {func} the handler func value
 * @return {App} a new App with the route added
 */
export func delete(app as App, pattern as string, handler as func) as App {
    return route($app, "DELETE", $pattern, $handler);
}

/**
 * Concatenate a mount prefix and a route pattern into one clean pattern: drops
 * empty segments (so stray or doubled slashes never matter) and always yields a
 * single leading slash. `:param` and trailing `*wildcard` segments carry no
 * slash, so they pass through intact. `"" + "/deck"` -> `"/deck"`; `"/v1" + "/"`
 * -> `"/v1"`; `"" + ""` -> `"/"`. Exposed so a layer above (e.g. `webapi`) can
 * reconstruct the full pattern a mounted route is served under.
 * @param prefix {string} the mount prefix
 * @param pattern {string} the route pattern
 * @return {string} the joined pattern
 */
export func joinRoute(prefix as string, pattern as string) as string {
    def segs as list of string init [];
    for (def s in strings.split($prefix, "/")) {
        if (not ($s == "")) {
            $segs[] = $s;
        }
    }
    for (def s in strings.split($pattern, "/")) {
        if (not ($s == "")) {
            $segs[] = $s;
        }
    }
    return "/" + strings.join($segs, "/");
}

/**
 * Mount a sub-router's routes under a path prefix, returning a new App. Every
 * route in `sub` is re-registered on `app` with `prefix` prepended to its pattern
 * (`web.mount($app, "/v1", $apiV1)` serves `apiV1`'s `/deck` at `/v1/deck`). A
 * `prefix` of `""` (or `"/"`) mounts at the root, so the same sub-router can be
 * mounted under several prefixes to serve one route set at many base paths.
 *
 * Only the sub-router's **routes** are composed; app-level middleware, the
 * not-found handler, CORS, and the error handler stay `app`'s. `:param` and
 * trailing `*wildcard` segments are preserved.
 * @param app {App} the router to extend
 * @param prefix {string} the base path to mount under ("" / "/" = root)
 * @param sub {App} the sub-router whose routes are mounted
 * @return {App} a new App with the sub-router's routes added under the prefix
 */
export func mount(app as App, prefix as string, sub as App) as App {
    def out as App init $app;
    for (def r in $sub.routes) {
        def full as string init joinRoute($prefix, $r.pattern);
        def mounted as Route init Route{
            method: $r.method,
            pattern: $full,
            handler: $r.handler,
            segs: routeSegs($full)
        };
        $out.routes[] = $mounted;
    }
    return $out;
}

/**
 * Register a middleware handler, run before each route handler. A middleware is
 * `func name(ctx as web.Context) { ...; return true; }`: return true to continue
 * to the route handler, or respond and return false to halt.
 * @param app {App} the router to extend
 * @param handler {func} the middleware func value
 * @return {App} a new App with the middleware appended to the chain
 */
export func before(app as App, handler as func) as App {
    def out as App init $app;
    $out.middleware[] = $handler;
    return $out;
}

/**
 * Set a custom handler for unmatched requests (default: a plain 404).
 * @param app {App} the router to extend
 * @param handler {func} the not-found handler func value
 * @return {App} a new App with the not-found handler set
 */
export func notFound(app as App, handler as func) as App {
    def out as App init $app;
    $out.notFound = $handler;
    $out.hasNotFound = true;
    return $out;
}

/**
 * Register an error handler, returning a new App. When a handler or
 * middleware throws, `web` catches it (so one failing request never stops the
 * server) and answers it: a `WebError` with its 4xx status (400 for a body that
 * cannot be read, 413 for one past a body parser's cap), anything else with
 * 500, written to stderr. Any other `"limit"` is a cap the server hit on its
 * own work (an outbound response, a query result, the allocation budget), so it
 * is a 500 too. It *then also* invokes this handler with the thrown value - the
 * `Error` struct `{kind, message, file, line, col}` for a runtime failure or a
 * thrown `Error` (which crosses the module boundary intact, so the handler may
 * declare its parameter `as Error`; a module's error struct such as
 * `WebError` arrives as an `Error` with its kind and message; any other thrown
 * value is delivered as it is). The hook is **additive**: stderr always gets a
 * 500's error, so registering a handler adds alerting / structured logging
 * without ever losing the default diagnostic. The handler cannot change the
 * response; it is for observability. An error *from* the error handler is
 * itself caught and logged, never re-raised. The handler sees client faults
 * (4xx) too, so a client can call it once per malformed request; for a hook
 * that pages or sends mail, register it with `web.onServerError` instead.
 * @param app {App} the router to extend
 * @param handler {func} the error-handler func value
 * @return {App} a new App with the error handler set
 */
export func onError(app as App, handler as func) as App {
    def out as App init $app;
    $out.onError = $handler;
    $out.hasOnError = true;
    $out.onErrorClient = true;
    return $out;
}

/**
 * Register an error handler for server faults only, returning a new App: as
 * `web.onError`, but the handler is not called for an error answered with a
 * 4xx (a body that cannot be read, a request body past a cap, a `WebError`
 * with a 4xx status), so clients cannot drive it. It replaces a handler set
 * with `web.onError`, and the other way round.
 * @param app {App} the router to extend
 * @param handler {func} the error-handler func value
 * @return {App} a new App with the error handler set
 */
export func onServerError(app as App, handler as func) as App {
    def out as App init $app;
    $out.onError = $handler;
    $out.hasOnError = true;
    $out.onErrorClient = false;
    return $out;
}

/**
 * Set a per-request allocation budget, returning a new App. Each request's
 * worker task calls `task.setAllocBudget(bytes)` before routing, so the
 * middleware, the handler and every task they spawn count what they allocate
 * against it. A request that passes it raises a catchable `"limit"` in its
 * handler; one that escapes is answered `500` and written to stderr (the server
 * refusing to spend more on the request, not a client sending too much, even
 * when a body parser hit it), and
 * the other requests are unaffected. The count is cumulative (bytes allocated,
 * not live), see `task.setAllocBudget`. `math.MAX_INT` removes the budget.
 * @param app {App} the router to extend
 * @param maxBytes {int} the budget per request in bytes, > 0 (`math.MAX_INT` for none)
 * @return {App} a new App with the budget set
 * @throws {WebError} kind "web", status 500, for 0 or a negative `maxBytes`
 */
export func allocBudget(app as App, maxBytes as int) as App {
    if ($maxBytes <= 0) {
        throw WebError{
            kind: "web",
            message: "web.allocBudget: maxBytes must be > 0 (math.MAX_INT for no budget), got " +
                convert.toString($maxBytes),
            status: 500
        };
    }
    def out as App init $app;
    $out.allocBudget = $maxBytes;
    if ($maxBytes == math.MAX_INT) {
        $out.allocBudget = 0;
    }
    return $out;
}

# overBudget reports whether the calling request worker's allocation budget
# (web.allocBudget) has been passed, which tells a "limit" the budget raised
# while a body parser ran from a request body past the parser's cap (413).
func overBudget(app as App) {
    return $app.allocBudget > 0 and task.allocatedBytes() > $app.allocBudget;
}

# --- request / response helpers (on a Context) ------------------------------

/**
 * Return the request's HTTP method.
 * @param ctx {Context} the request context
 * @return {string} the HTTP method (e.g. "GET")
 */
export func method(ctx as Context) as string {
    return httpd.method($ctx.req);
}

# PATH_NOTE holds the path of the matched route when the request spelled its
# trailing slash differently.
def const PATH_NOTE as string init "web.path";

/**
 * Return the request's URL path. When a route without a `*wildcard` matched,
 * it is written as that route's pattern writes it: a request for `/admin/`
 * runs the `/admin` route, and its path reads `/admin`, so a middleware that
 * compares paths sees the one that is served. Under a wildcard route, and
 * when no route matched, it is the path as sent, which `httpd.path($ctx.req)`
 * always gives.
 * @param ctx {Context} the request context
 * @return {string} the request path
 */
export func path(ctx as Context) as string {
    def noted as string init httpd.requestValue($ctx.req, PATH_NOTE);
    if ($noted != "") {
        return $noted;
    }
    return httpd.path($ctx.req);
}

/**
 * Return a query-string parameter value.
 * @param ctx {Context} the request context
 * @param name {string} the query parameter name
 * @return {string} the parameter value, or "" if absent
 */
export func query(ctx as Context, name as string) as string {
    return httpd.query($ctx.req, $name);
}

/**
 * Return the whole query string as the client sent it, without the "?": still
 * percent-encoded, with every key and repeated key in order. Use it to rebuild
 * a URL faithfully (a redirect that keeps the query); `query` reads one value.
 * @param ctx {Context} the request context
 * @return {string} the raw query string, or "" if the request has none
 */
export func rawQuery(ctx as Context) as string {
    return httpd.rawQuery($ctx.req);
}

/**
 * Return a request header value.
 * @param ctx {Context} the request context
 * @param name {string} the header name
 * @return {string} the header value, or "" if absent
 */
export func header(ctx as Context, name as string) as string {
    return httpd.header($ctx.req, $name);
}

/**
 * Return the raw request body as bytes (binary-safe). Use `web.form` /
 * `web.bodyJson` for the common structured bodies, or `encoding.decode("utf-8", ...)`
 * for text.
 * @param ctx {Context} the request context
 * @return {bytes} the request body
 */
export func body(ctx as Context) as bytes {
    return httpd.body($ctx.req);
}

/**
 * Return the client's network address (host:port).
 * @param ctx {Context} the request context
 * @return {string} the remote address
 */
export func remoteAddr(ctx as Context) as string {
    return httpd.remoteAddr($ctx.req);
}

/**
 * Return the client's host without the port: `192.0.2.7` for `192.0.2.7:53412`,
 * `2001:db8::1` for `[2001:db8::1]:53412`. The port changes with every new
 * connection, so key anything per client (a rate limit, an allow-list, a log
 * line) on this, not on `remoteAddr`. This is the peer the server sees; behind a
 * reverse proxy that is the proxy.
 * @param ctx {Context} the request context
 * @return {string} the remote host
 */
export func remoteHost(ctx as Context) as string {
    return hostOnly(httpd.remoteAddr($ctx.req));
}

# hostOnly strips the port from a `host:port` / `[v6]:port` address. A bare host
# (no port) is returned as is, including a bare IPv6 address, whose colons are not
# a port separator.
func hostOnly(addr as string) {
    if (strings.startsWith($addr, "[")) {
        def close as int init strings.indexOf($addr, "]");
        if ($close > 0) {
            return $addr[1..$close];
        }
        return $addr;
    }
    def colon as int init strings.lastIndexOf($addr, ":");
    if ($colon < 0 or strings.contains($addr[0..$colon], ":")) {
        return $addr;
    }
    return $addr[0..$colon];
}

/**
 * Decode the request body as JSON. A body that is not UTF-8 or not JSON throws
 * a `WebError` with status 400, which the safety net answers as such unless the
 * handler catches it.
 * @param ctx {Context} the request context
 * @return {json.Value} the decoded request body
 * @throws {WebError} kind "web", status 400, for a malformed body; kind
 *   "limit", status 413, past the decoder's caps
 */
export func bodyJson(ctx as Context) as json.Value {
    try {
        return json.decode(encoding.decode("utf-8", httpd.body($ctx.req)));
    } catch (e) {
        if ($e.kind == "json" or $e.kind == "encoding") {
            throw badBody("web.bodyJson", $e.message);
        }
        if ($e.kind == "limit") {
            throw bodyTooLarge("web.bodyJson", $e.message);
        }
        throw $e;
    }
}

# badBody is the WebError for a request body that cannot be read: the client's
# fault, answered 400.
func badBody(fn as string, message as string) {
    return WebError{
        kind: "web",
        message: $fn + ": malformed request body: " + $message,
        status: 400
    };
}

# bodyTooLarge is the WebError for a request body past a body parser's cap: the
# client's fault, answered 413. It keeps the generic kind "limit"; the struct
# and its status are what tell it from a cap the server hit on its own work,
# which escapes as a plain "limit" and is a 500.
func bodyTooLarge(fn as string, message as string) {
    return WebError{
        kind: "limit",
        message: $fn + ": request body too large: " + $message,
        status: 413
    };
}

/**
 * Parse an `application/x-www-form-urlencoded` request body into a map of
 * decoded field names to values. Strict: a `%` without two hex digits, or a
 * body or decoded value that is not UTF-8, throws a `WebError` with status
 * 400, which the safety net answers as such unless the handler catches it.
 * @param ctx {Context} the request context
 * @return {map of string to string} the form fields
 * @throws {WebError} kind "web", status 400, for a malformed body; kind
 *   "limit", status 413, past 10000 fields
 */
export func form(ctx as Context) as map of string to string {
    try {
        return httpd.formFields($ctx.req);
    } catch (e) {
        if ($e.kind == "encoding") {
            throw badBody("web.form", $e.message);
        }
        if ($e.kind == "limit") {
            throw bodyTooLarge("web.form", $e.message);
        }
        throw $e;
    }
}

/**
 * Return one form field's value, or "" when absent. The body is parsed once per
 * request.
 * @param ctx {Context} the request context
 * @param name {string} the field name
 * @return {string} the field value, or "" when absent
 */
export func formValue(ctx as Context, name as string) as string {
    def fields as map of string to string init form($ctx);
    if (maps.has($fields, $name)) {
        return $fields[$name];
    }
    return "";
}

/**
 * Parse a `multipart/form-data` request body (a file-upload form) into its
 * parts, using the request's Content-Type header (with the boundary) and the
 * raw body. The completion of the body-parser family alongside `web.form`
 * (urlencoded) and `web.bodyJson` (JSON). Each `multipart.Part` is a field or a
 * file (`multipart.isFile` / `multipart.text` distinguish them); the handler
 * imports `multipart.j` to name the type. A missing boundary or a malformed
 * part throws a `WebError` with status 400, which the safety net answers as
 * such unless the handler catches it. The body is parsed once per request
 * (`httpd.formParts`): a later call, `csrfCheck`'s included, returns the same
 * parts, or throws the same error, without parsing it again.
 * @param ctx {Context} the request context
 * @return {list of multipart.Part} the form parts (fields and files)
 * @throws {WebError} kind "web", status 400, for a malformed body; kind
 *   "limit", status 413, past the part caps
 */
export func multipartForm(ctx as Context) as list of multipart.Part {
    def raw as list of encoding.FormPart;
    try {
        $raw = httpd.formParts($ctx.req);
    } catch (e) {
        # The message multipart.parse gives an "encoding" error.
        if ($e.kind == "encoding") {
            throw badBody("web.multipartForm", "multipart: " + $e.message);
        }
        if ($e.kind == "limit") {
            throw bodyTooLarge("web.multipartForm", $e.message);
        }
        throw $e;
    }
    def parts as list of multipart.Part init [];
    for (def p in $raw) {
        $parts[] = formdata.Part{
            name: $p.name,
            filename: $p.filename,
            contentType: $p.contentType,
            data: $p.data,
            path: ""
        };
    }
    return $parts;
}

/**
 * Return a captured path parameter, or "" if the route had none by that name.
 * @param ctx {Context} the request context
 * @param name {string} the path parameter name
 * @return {string} the captured value, or "" if absent
 */
export func param(ctx as Context, name as string) as string {
    if (maps.has($ctx.params, $name)) {
        return $ctx.params[$name];
    }
    return "";
}

/**
 * Set a response header, replacing one of that name; `Set-Cookie` and `Vary`
 * add to what is set (a `Vary` names every header the answer depends on, and
 * the CORS policy and `sendGzip` name theirs).
 * @param ctx {Context} the request context
 * @param name {string} the header name
 * @param value {string} the header value
 */
export func setHeader(ctx as Context, name as string, value as string) as null {
    if (strings.lower($name) == "vary") {
        addVary($ctx.req, $value);
        return;
    }
    httpd.setHeader($ctx.req, $name, $value);
}

# VARY_NOTE holds the Vary value set so far: httpd keeps the last one only.
def const VARY_NOTE as string init "web.vary";

# mergeVary joins two Vary values, naming each header once.
func mergeVary(have as string, more as string) as string {
    def names as list of string init [];
    def seen as map of string to bool init {};
    for (def piece in strings.split($have + "," + $more, ",")) {
        def name as string init strings.trim($piece);
        if ($name != "" and not maps.has($seen, strings.lower($name))) {
            $seen[strings.lower($name)] = true;
            $names[] = $name;
        }
    }
    return strings.join($names, ", ");
}

# addVary adds the header names in `value` to the response's Vary.
func addVary(req as httpd.Request, value as string) {
    def merged as string init mergeVary(httpd.requestValue($req, VARY_NOTE), $value);
    httpd.setHeader($req, "Vary", $merged);
    httpd.setRequestValue($req, VARY_NOTE, $merged);
}

# BODY_HEADERS describe the body a handler was about to send, or how long to
# keep it: wrong for the error answer sent in its place.
def const BODY_HEADERS as list of string init [
    "Accept-Ranges",
    "Cache-Control",
    "Content-Disposition",
    "Content-Encoding",
    "Content-Language",
    "Content-Length",
    "Content-Location",
    "Content-Range",
    "Content-Type",
    "ETag",
    "Expires",
    "Last-Modified",
    "Location"
];

/**
 * Drop the response headers that describe a body (`Content-Type`,
 * `Content-Encoding`, `Content-Length`, `Cache-Control`, `ETag`, `Location`, ...)
 * and set `Cache-Control: no-store`, before answering with an error in place of
 * the body they were set for. Cookies, `Vary`, the CORS headers and any other
 * header stay. The safety net does this before its own error answers.
 * @param ctx {Context} the request context
 */
export func resetForError(ctx as Context) as null {
    dropBodyHeaders($ctx.req);
}

func dropBodyHeaders(req as httpd.Request) {
    for (def name in BODY_HEADERS) {
        httpd.removeHeader($req, $name);
    }
    httpd.setHeader($req, "Cache-Control", "no-store");
}

/**
 * Whether the request is still waiting for its answer. False once it has been
 * answered - by the handler, or by the server itself after the respond timeout
 * (`httpd.Options.respondTimeoutMs`, 60 s by default), when the client already got
 * a 503. A slow handler can check it before work whose reply could no longer be
 * sent.
 * @param ctx {Context} the request context
 * @return {bool} true while a reply can still be sent
 */
export func isOpen(ctx as Context) as bool {
    return httpd.isOpen($ctx.req);
}

/**
 * Answer the request with a status code and body.
 * @param ctx {Context} the request context
 * @param status {int} the HTTP status code
 * @param body {string} the response body
 */
export func respond(ctx as Context, status as int, body as string) as null {
    httpd.respond($ctx.req, $status, $body);
}

/**
 * Answer with a text/plain body.
 * @param ctx {Context} the request context
 * @param status {int} the HTTP status code
 * @param body {string} the response body
 */
export func text(ctx as Context, status as int, body as string) as null {
    httpd.setHeader($ctx.req, "Content-Type", "text/plain; charset=utf-8");
    httpd.respond($ctx.req, $status, $body);
}

/**
 * Answer with an application/json body encoded from a json.Value. (Named
 * sendJson, not json, because a function may not shadow the `json` namespace this
 * module imports.)
 * @param ctx {Context} the request context
 * @param status {int} the HTTP status code
 * @param doc {json.Value} the JSON document to encode
 */
export func sendJson(ctx as Context, status as int, doc as json.Value) as null {
    httpd.setHeader($ctx.req, "Content-Type", "application/json");
    httpd.respond($ctx.req, $status, json.encode($doc));
}

/**
 * Answer with a text/html body.
 * @param ctx {Context} the request context
 * @param status {int} the HTTP status code
 * @param body {string} the HTML body
 */
export func html(ctx as Context, status as int, body as string) as null {
    httpd.setHeader($ctx.req, "Content-Type", "text/html; charset=utf-8");
    httpd.respond($ctx.req, $status, $body);
}

/**
 * Redirect to `location` with the given status (301 / 302 / 303 / 307 / 308).
 * @param ctx {Context} the request context
 * @param status {int} the redirect status code
 * @param location {string} the target URL for the Location header
 */
export func redirect(ctx as Context, status as int, location as string) as null {
    httpd.setHeader($ctx.req, "Location", $location);
    httpd.respond($ctx.req, $status, "");
}

/**
 * Answer with a file from disk.
 * @param ctx {Context} the request context
 * @param path {string} the filesystem path to serve
 */
export func serveFile(ctx as Context, path as string) as null {
    httpd.serveFile($ctx.req, $path);
}

/**
 * Serve static files from a directory root (path-safe; 404 for a missing file, a
 * dotfile other than `.well-known/`, or a directory without an index.html).
 * @param ctx {Context} the request context
 * @param root {string} the directory to serve from
 */
export func serveDir(ctx as Context, root as string) as null {
    httpd.serveDir($ctx.req, $root);
}

# acceptsGzip reports whether an Accept-Encoding header accepts gzip: named
# itself, or else covered by `*`, and not with a weight of 0 (RFC 9110 12.5.3).
func acceptsGzip(accept as string) {
    for (def coding in ['(?:x-)?gzip', '\*']) {
        def m as regex.Match init regex.find(
            '(?i)(?:^|,)[ \t]*' + $coding + '[ \t]*(;[^,]*)?(?:,|$)',
            $accept);
        if ($m.start >= 0) {
            return not regex.matches('(?i);[ \t]*q[ \t]*=[ \t]*0(\.0*)?[ \t]*(;|$)', $m.groups[0]);
        }
    }
    return false;
}

/**
 * Answer with a body, gzip-compressed when the client accepts it. Sets `Vary:
 * Accept-Encoding` always; if the request's `Accept-Encoding` accepts gzip, the
 * body is compressed and sent with `Content-Encoding: gzip`, otherwise it is
 * sent as-is. Set the `Content-Type` yourself (via `web.setHeader`) before
 * calling. Worth it for large text / JSON / HTML; skip it for already-compressed
 * payloads (images, archives).
 * @param ctx {Context} the request context
 * @param status {int} the HTTP status code
 * @param body {string} the response body
 */
export func sendGzip(ctx as Context, status as int, body as string) as null {
    addVary($ctx.req, "Accept-Encoding");
    if (acceptsGzip(httpd.header($ctx.req, "Accept-Encoding"))) {
        # Packed first: a failure here must not leave the header behind.
        def packed as bytes init compress.pack("gzip", encoding.encode("utf-8", $body));
        httpd.setHeader($ctx.req, "Content-Encoding", "gzip");
        httpd.respond($ctx.req, $status, $packed);
        return;
    }
    httpd.respond($ctx.req, $status, $body);
}

# --- streaming ---------------------------------------------------------------

/**
 * Answer in parts: send the response head and return the stream the handler
 * writes the body to, with `write` / `writeBytes`, `flush` and `close`. The
 * headers set on the context go out with the head, and the request is answered:
 * no `respond` after it. The respond timeout ends here.
 *
 * The stream ends when the handler returns. A handler that throws breaks the
 * connection off, so the client does not take the part it has for the whole.
 * Once the client has left, the next call throws `"closed"`; when it stops
 * reading, a write throws `"timeout"`. Neither is logged nor given to the error
 * handler when it escapes.
 * @param ctx {Context} the request context
 * @param status {int} the HTTP status code
 * @param contentType {string} the Content-Type header
 * @return {ResponseStream} the open stream
 * @throws {WebError} kind "limit", status 503, when `httpd.Options.maxStreams` handlers
 *   stream already; the request can still be answered
 * @example
 * func export(ctx as web.Context) {
 *     def out as web.ResponseStream init web.stream($ctx, 200, "text/csv; charset=utf-8");
 *     for (def id in 1..1000001) {
 *         web.write($out, "{$id}\n");
 *     }
 * }
 */
export func stream(ctx as Context, status as int, contentType as string) as ResponseStream {
    return openStream($ctx, $status, {"Content-Type": $contentType});
}

/**
 * Answer with server-sent events: `stream` with status 200, `Content-Type:
 * text/event-stream`, `Cache-Control: no-store` and `X-Accel-Buffering: no`
 * (nginx would hold events back). Write each event with `sse.format`, then
 * `flush`.
 * @param ctx {Context} the request context
 * @return {ResponseStream} the open stream
 * @throws {WebError} as `stream`
 */
export func events(ctx as Context) as ResponseStream {
    return openStream(
        $ctx,
        200,
        {
            "Content-Type": "text/event-stream",
            "Cache-Control": "no-store",
            "X-Accel-Buffering": "no"
        });
}

/**
 * Write text to a response stream. A few KiB are buffered; `flush` sends them.
 * Several tasks may write to one stream; each call's text stays in one piece.
 * @param out {ResponseStream} the open stream
 * @param text {string} the text
 * @throws {Error} kind "closed" when the client has left or the stream is closed, "timeout"
 *   when the client stopped reading
 */
export func write(out as ResponseStream, text as string) as null {
    httpd.write($out.handle, $text);
}

/**
 * Write bytes to a response stream, as `write` does text.
 * @param out {ResponseStream} the open stream
 * @param data {bytes} the bytes
 * @throws {Error} as `write`
 */
export func writeBytes(out as ResponseStream, data as bytes) as null {
    httpd.write($out.handle, $data);
}

/**
 * Send what `write` has buffered.
 * @param out {ResponseStream} the open stream
 * @throws {Error} as `write`
 */
export func flush(out as ResponseStream) as null {
    httpd.flush($out.handle);
}

/**
 * Flush and end the response before the handler returns. A second `close` does
 * nothing.
 * @param out {ResponseStream} the stream
 * @throws {Error} as `write`; kind "runtime" when a Content-Length was set and less was written
 */
export func close(out as ResponseStream) as null {
    httpd.close($out.handle);
}

func openStream(ctx as Context, status as int, headers as map of string to string) {
    if ($ctx.place.maxStreams == 0) {
        # a Context built by the program, not by serveOn
        return ResponseStream{handle: httpd.respondStream($ctx.req, $status, $headers)};
    }
    return ResponseStream{handle: httpd.Stream{id: takeStream($ctx, $status, $headers)}};
}

# takeStream sends the head and moves the request from the serve loop's places
# for requests to those for streams, so that open streams keep no request out.
# It returns the stream's id. The id and the places are plain values: a request
# over its allocation budget cannot fail between the steps of the move.
func takeStream(ctx as Context, status as int, headers as map of string to string) as int {
    def p as Place init $ctx.place;
    if (channel.size($p.streaming) >= $p.maxStreams) {
        throw tooManyStreams($p);
    }
    channel.send($p.streaming, true);
    def waiting as bool init httpd.isOpen($ctx.req);
    def id as int init 0;
    try {
        $id = sendHead($ctx.req, $status, $headers);
        channel.send($p.opened, $id);
    } catch (e) {
        channel.recv($p.streaming);
        def waits as bool init httpd.isOpen($ctx.req);
        if ($e.kind == "limit" and $waits) {
            throw tooManyStreams($p);
        }
        if ($id > 0) {
            # The handler has returned, and left this task behind.
            breakOff(httpd.Stream{id: $id});
        } elseif ($waiting and not $waits and ($e.kind == "closed" or $e.kind == "timeout")) {
            channel.send($p.opened, 0);
        }
        throw $e;
    }
    channel.recv($p.slots);
    return $id;
}

func sendHead(req as httpd.Request, status as int, headers as map of string to string) as int {
    def handle as httpd.Stream init httpd.respondStream($req, $status, $headers);
    return $handle.id;
}

func tooManyStreams(p as Place) {
    return WebError{
        kind: "limit",
        message: "web.stream: the server already has {$p.maxStreams} open streams " +
            "(httpd.Options.maxStreams)",
        status: 503
    };
}

# breakOff ends a stream without its regular end, so the client sees that the
# response is not whole. On one that has ended it does nothing.
func breakOff(handle as httpd.Stream) {
    try {
        httpd.setWriteDeadline($handle, 1);
    } catch (e) { # lint-disable: L103
        # it has ended
    }
}

# openedStream is the id of the stream the handler opened: 0 for one whose
# client had left before the head, -1 for none.
func openedStream(p as Place) as int {
    if ($p.maxStreams == 0 or channel.size($p.opened) == 0) {
        return -1;
    }
    def id as int init channel.recv($p.opened);
    channel.send($p.opened, $id);
    return $id;
}

# clientLeft reports whether an error of the given kind, thrown by a handler, is
# what ended its response stream: the client left or stopped reading.
func clientLeft(id as int, kind as string) as bool {
    if ($kind != "closed" and $kind != "timeout") {
        return false;
    }
    return $id == 0 or $id > 0 and httpd.streamEnded(httpd.Stream{id: $id}) == $kind;
}

# leave gives a request's place back, and ends a stream still open. `opened` is
# closed first: a task the handler left behind can open no stream any more.
func leave(p as Place) {
    channel.close($p.opened);
    def id as int init 0;
    for (def opened in $p.opened) {
        $id = $opened;
    }
    if ($id == 0) {
        channel.recv($p.slots);
        return;
    }
    channel.recv($p.streaming);
    breakOff(httpd.Stream{id: $id});
}

# --- cookies ----------------------------------------------------------------

/**
 * Attributes for a Set-Cookie header. A zero-value struct is a session cookie
 * (no attributes); set the fields you need.
 * @field path {string} the Path attribute ("" omits it)
 * @field domain {string} the Domain attribute ("" omits it)
 * @field httpOnly {bool} add HttpOnly (hide the cookie from JavaScript)
 * @field secure {bool} add Secure (send only over HTTPS)
 * @field sameSite {string} the SameSite attribute: "Lax", "Strict", "None", or "" to omit
 *   (any other value throws kind "web"; "None" requires `secure`)
 * @field maxAgeSec {int} the Max-Age; 0 omits it, a negative value expires the cookie now
 */
export def struct CookieOptions {
    path as string,
    domain as string,
    httpOnly as bool,
    secure as bool,
    sameSite as string,
    maxAgeSec as int
};

# parseCookie finds `name` in a raw `Cookie` header ("k1=v1; k2=v2"), returning
# its value or "" when absent. The header is parsed in Go
# (`encoding.parseCookies`): no list of pieces, so a header of 64 KiB of `;`
# costs nothing.
func parseCookie(header as string, name as string) {
    def all as map of string to string init encoding.parseCookies($header);
    if (maps.has($all, $name)) {
        return $all[$name];
    }
    return "";
}

# formatSetCookie renders a Set-Cookie header value from name, value, and options.
# rejectCookieInjection throws when a cookie value or attribute carries a character
# that would break out of its field: a `;` / `,` injects extra attributes and a
# CR/LF reaches the response header, so both are attribute/header-injection
# vectors (RFC 6265 excludes these from cookie names and values anyway).
func rejectCookieInjection(s as string, what as string) {
    if (regex.matches('[;,\r\n\x00 \t]', $s)) {
        throw WebError{
            kind: "web",
            message: "web cookie " + $what +
                " contains an illegal character (control, ';', ',', or whitespace)",
            status: 500
        };
    }
}

# secureCookies reports whether the framework-minted session-id and CSRF
# cookies carry the `Secure` attribute (never sent over plaintext HTTP). On by
# default - a session / CSRF cookie leaking over HTTP is a real hijacking
# vector, and the common TLS-terminating-proxy deployment sees the app on HTTP
# while the client connection is HTTPS, so keying `Secure` off the app-side
# scheme would wrongly drop it. Set JENNIFER_WEB_INSECURE_COOKIES=1 for local
# plaintext-HTTP development only.
func secureCookies() {
    return os.getEnv("JENNIFER_WEB_INSECURE_COOKIES") == "";
}

func formatSetCookie(name as string, value as string, opts as CookieOptions) {
    if (not regex.matches("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$", $name)) {
        throw WebError{
            kind: "web",
            message: "web cookie name must be a token: letters, digits and !#$%&'*+-.^_`|~, " +
                "at least one",
            status: 500
        };
    }
    rejectCookieInjection($value, "value");
    def out as string init $name + "=" + $value;
    if (len($opts.path) > 0) {
        rejectCookieInjection($opts.path, "path");
        $out = $out + "; Path=" + $opts.path;
    }
    if (len($opts.domain) > 0) {
        rejectCookieInjection($opts.domain, "domain");
        $out = $out + "; Domain=" + $opts.domain;
    }
    def age as int init $opts.maxAgeSec;
    if ($age != 0) {
        $out = $out + "; Max-Age={$age}";
    }
    if ($opts.httpOnly) {
        $out = $out + "; HttpOnly";
    }
    if ($opts.secure) {
        $out = $out + "; Secure";
    }
    if (len($opts.sameSite) > 0) {
        # Only the three RFC 6265bis values: anything else would be written
        # verbatim, an attribute-injection hole for a caller passing user input.
        def ss as string init $opts.sameSite;
        if (not ($ss == "Lax" or $ss == "Strict" or $ss == "None")) {
            throw WebError{
                kind: "web",
                message: "web cookie sameSite must be \"Lax\", \"Strict\", \"None\" or \"\"",
                status: 500
            };
        }
        # Browsers drop a SameSite=None cookie that is not Secure.
        if ($opts.sameSite == "None" and not $opts.secure) {
            throw WebError{
                kind: "web",
                message: "web cookie sameSite \"None\" requires secure",
                status: 500
            };
        }
        $out = $out + "; SameSite=" + $opts.sameSite;
    }
    return $out;
}

/**
 * Return the value of the request cookie named `name`, or "" if absent.
 * @param ctx {Context} the request context
 * @param name {string} the cookie name
 * @return {string} the cookie value, or "" when absent
 */
export func cookie(ctx as Context, name as string) as string {
    return parseCookie(httpd.header($ctx.req, "Cookie"), $name);
}

/**
 * Set a response cookie with the given attributes (a `Set-Cookie` header).
 * @param ctx {Context} the request context
 * @param name {string} the cookie name, a token (no `=`, space or separator)
 * @param value {string} the cookie value
 * @param opts? {CookieOptions} the cookie attributes; left out, a session cookie without any
 * @throws {WebError} kind "web", status 500, for a name that is not a token, or a value or
 *   attribute that would break out of its field
 */
export func setCookie(
    ctx as Context,
    name as string,
    value as string,
    opts? as CookieOptions) as null {
    httpd.setHeader($ctx.req, "Set-Cookie", formatSetCookie($name, $value, $opts));
}

# --- sessions ---------------------------------------------------------------

/**
 * Return the request's session id, minting a new one on first use. If the
 * `cookieName` cookie is present its value is returned; otherwise a fresh UUID
 * v4 (crypto-grade random, so unguessable as a session token) is generated and
 * set as a `Secure`, `HttpOnly`, `SameSite=Lax`, path-`/` cookie (`Secure` is on
 * by default; set `JENNIFER_WEB_INSECURE_COOKIES=1` for local plaintext-HTTP
 * dev). `web`
 * manages only the id cookie - the session data itself lives in a store the app
 * owns (e.g. the `session` module over `memcache`), so `web` forces no store or
 * network dependency. Call once per request and capture the returned id.
 * @param ctx {Context} the request context
 * @param cookieName {string} the session-id cookie name (e.g. "sid")
 * @return {string} the session id (existing or newly minted)
 */
export func sessionId(ctx as Context, cookieName as string) as string {
    def id as string init cookie($ctx, $cookieName);
    # Only accept a cookie that matches the shape this module mints (a UUID). A
    # malformed or non-UUID value is discarded and a fresh id minted - this blocks
    # smuggling metacharacters through the id into a downstream store keyed by it
    # (e.g. the `session`-over-`memcache` command line). It does NOT on its own
    # prevent session fixation: a well-formed UUID an attacker plants still passes
    # this check, so rotate the id with `web.renewSession` after any privilege
    # change (login) - that is the fixation defence.
    if (len($id) > 0 and uuid.isValid($id)) {
        return $id;
    }
    return mintSession($ctx, $cookieName);
}

# mintSession generates a fresh UUID session id, sets it as the session cookie
# (Secure / HttpOnly / SameSite=Lax, path /), and returns it.
func mintSession(ctx as Context, cookieName as string) {
    def id as string init uuid.v4();
    def opts as CookieOptions;
    $opts.path = "/";
    $opts.httpOnly = true;
    $opts.sameSite = "Lax";
    $opts.secure = secureCookies();
    setCookie($ctx, $cookieName, $id, $opts);
    return $id;
}

/**
 * Rotate the session id: mint a fresh UUID, set it as the session cookie, and
 * return the new id. Call this right after any privilege change - a successful
 * login, a logout, a role change - so a session id an attacker may have fixed
 * before authentication is thrown away. This is the standard session-fixation
 * defence; the application must also move its own session data to the new id.
 * @param ctx {Context} the request context
 * @param cookieName {string} the session-id cookie name (e.g. "sid")
 * @return {string} the freshly minted session id
 */
export func renewSession(ctx as Context, cookieName as string) as string {
    return mintSession($ctx, $cookieName);
}

# --- routing internals ------------------------------------------------------

# splitPath breaks a URL path into non-empty segments ("/a/b/" -> ["a", "b"]).
func splitPath(p as string) {
    def raw as list of string init strings.split($p, "/");
    def out as list of string init [];
    for (def seg in $raw) {
        if (not ($seg == "")) {
            $out[] = $seg;
        }
    }
    return $out;
}

# pathSegments splits a request path that holds no empty segment between two
# slashes (matchRoute collapses `//` runs first) into its segments: only the
# first and the last piece can be empty, for the leading and a trailing "/".
func pathSegments(p as string) as list of string {
    def segs as list of string init strings.split($p, "/");
    if (len($segs) > 0 and $segs[0] == "") {
        $segs = $segs[1..];
    }
    if (len($segs) > 0 and $segs[len($segs) - 1] == "") {
        $segs = $segs[..len($segs) - 1];
    }
    return $segs;
}

# matchMiss is the "no match" Match value.
func matchMiss() {
    def empty as map of string to string init {};
    def noHandler as func;
    return Match{found: false, handler: $noHandler, params: $empty, pattern: ""};
}

# matchPattern tries one route against the request's path segments. A `:name`
# segment captures one segment; a trailing `*name` segment is a wildcard that
# captures all remaining segments (joined by "/", possibly empty), so
# `/files/*path` matches `/files/a/b` with path = "a/b" and `/*path` matches any
# path. The wildcard is only special as the last pattern segment.
func matchPattern(r as Route, segs as list of string) {
    # Split once at registration; a Route built some other way (an empty
    # `segs`) is split here. The root route's `segs` is empty because "/" has
    # no segment, so "/" is not split again.
    def pat as list of string init $r.segs;
    if (len($pat) == 0 and $r.pattern != "/") {
        $pat = splitPath($r.pattern);
    }
    def wildKey as string init "";
    def fixed as int init len($pat);
    if (len($pat) > 0 and strings.startsWith($pat[len($pat) - 1], "*")) {
        def last as string init $pat[len($pat) - 1];
        $wildKey = $last[1..];
        $fixed = len($pat) - 1;
    }
    if (len($wildKey) > 0) {
        if (len($segs) < $fixed) {
            return matchMiss();
        }
    } elseif (not (len($pat) == len($segs))) {
        return matchMiss();
    }
    def params as map of string to string init {};
    for (def idx in 0..$fixed) {
        def ps as string init $pat[$idx];
        if (strings.startsWith($ps, ":")) {
            $params[$ps[1..]] = $segs[$idx];
        } elseif (not ($ps == $segs[$idx])) {
            return matchMiss();
        }
    }
    if (len($wildKey) > 0) {
        $params[$wildKey] = strings.join($segs[$fixed..], "/");
    }
    return Match{found: true, handler: $r.handler, params: $params, pattern: $r.pattern};
}

# servedPath is the request path `p` as the pattern of the route that matched
# it writes it: with the pattern's trailing slash or without one. A wildcard
# route takes any path below its prefix, a trailing slash included, so there
# the path stays as sent.
func servedPath(p as string, pattern as string) as string {
    def slashed as bool init strings.endsWith($p, "/");
    if ($slashed == strings.endsWith($pattern, "/")) {
        return $p;
    }
    def segs as list of string init splitPath($pattern);
    if (len($segs) == 0 or strings.startsWith($segs[len($segs) - 1], "*")) {
        return $p;
    }
    if ($slashed) {
        return $p[..len($p) - 1];
    }
    return $p + "/";
}

# matchRoute finds the first route matching method + path, capturing any `:param`
# and trailing `*name` wildcard segments. Returns a Match with found=false when
# nothing matches.
func matchFor(app as App, method as string, segs as list of string) {
    def n as int init len($segs);
    for (def r in $app.routes) {
        # A route whose segment count cannot fit the path is skipped without a
        # call: only a trailing wildcard (or an unsplit Route) takes more or less.
        def k as int init len($r.segs);
        if ($r.method == $method and
            ($k == $n or $k == 0 or strings.startsWith($r.segs[$k - 1], "*"))) {
            def m as Match init matchPattern($r, $segs);
            if ($m.found) {
                return $m;
            }
        }
    }
    return matchMiss();
}

# MAX_PATH_SEGMENTS bounds the segments of a request path that routing splits.
# Routing runs before any handler, middleware or login check, and the request
# line may be as long as the header cap (64 KiB by default): a path of 65,536
# "/" split as it is costs about 2 MiB per request. Runs of "/" collapse first
# (they never make a segment), and a path with more segments than this matches
# no route, so it is a 404 without being split.
def const MAX_PATH_SEGMENTS as int init 128;

func matchRoute(app as App, method as string, path as string) {
    # A request reaching routing holds no "//" (handleOne answers 400), so the
    # collapse only runs for a caller that passes one.
    def collapsed as string init $path;
    if (strings.contains($path, "//")) {
        $collapsed = regex.replace('/+', $path, "/");
    }
    if (strings.count($collapsed, "/") > MAX_PATH_SEGMENTS) {
        return matchMiss();
    }
    def segs as list of string init pathSegments($collapsed);
    def m as Match init matchFor($app, $method, $segs);
    if ($m.found) {
        return $m;
    }
    # HTTP requires HEAD to be served wherever GET is: fall back to the GET
    # routes for a HEAD request. net/http suppresses the response body for a HEAD
    # request automatically, so the handler needs no special-casing.
    if ($method == "HEAD") {
        return matchFor($app, "GET", $segs);
    }
    return $m;
}

# runMiddleware runs the chain; returns false as soon as one middleware halts.
func runMiddleware(app as App, ctx as Context) {
    for (def mw in $app.middleware) {
        def keep as bool init $mw($ctx);
        if (not $keep) {
            return false;
        }
    }
    return true;
}

# ensureAnswered guarantees a request is answered exactly once: a handler that
# failed, or forgot to respond, still gets a response instead of hanging the
# connection, without the headers set for the body it did not send. One
# answered meanwhile makes httpd throw, which we swallow.
func ensureAnswered(req as httpd.Request, status as int, body as string) {
    if (not httpd.isOpen($req)) {
        return;
    }
    try {
        dropBodyHeaders($req);
        if ($status == 503) {
            httpd.setHeader($req, "Retry-After", "1");
        }
        httpd.respond($req, $status, $body);
    } catch (err) { # lint-disable: L103
        # already answered - nothing to do.
    }
}

# logSafe is a request value for a log line: a decoded path may hold a line
# break or an escape sequence, so control characters become "?".
func logSafe(value as string) as string {
    return regex.replace('[\x00-\x1f\x7f-\x9f]', $value, "?");
}

# runRoute runs the middleware chain and the handler, and ends the response
# stream they opened.
func runRoute(app as App, handler as func, ctx as Context) {
    def cont as bool init runMiddleware($app, $ctx);
    if ($cont) {
        $handler($ctx);
    }
    def opened as int init openedStream($ctx.place);
    if ($opened > 0) {
        httpd.close(httpd.Stream{id: $opened});
    }
}

# dispatch runs the middleware chain then the handler, guaranteeing a response.
# Both the middleware chain and the handler run under one try: a throw from
# either is contained here and turned into a 500 by the safety net below - it
# must never propagate to serveOn, which would read it as a shutdown signal and
# stop the whole server (a one-request DoS).
func dispatch(app as App, handler as func, ctx as Context, req as httpd.Request) {
    # Read now: once the server answers a slow request itself, it is closed and
    # these accessors would throw.
    def where as string init httpd.method($req) + " " + logSafe(httpd.path($req));
    try {
        runRoute($app, $handler, $ctx);
    } catch (err) {
        def opened as int init openedStream($ctx.place);
        def kind as string init "";
        try {
            $kind = $err.kind;
        } catch (notShaped) {
            $kind = "";
        }
        if (clientLeft($opened, $kind)) {
            return;
        }
        if ($opened > 0) {
            breakOff(httpd.Stream{id: $opened});
        }
        # A late reply is the engine refusing a write to a request it already
        # answered with 503 after the respond timeout: an Error of kind
        # "closed" once httpd.timedOut is true. A handler may throw any value;
        # one that is not an Error fails the typed def and is not a late reply.
        def late as bool init false;
        if (httpd.timedOut($req)) {
            try {
                def caught as Error init $err;
                $late = $caught.kind == "closed";
            } catch (notError) {
                $late = false;
            }
        }
        if ($late) {
            # Not a handler failure: it finished after the server had already
            # answered 503 for it (the respond timeout), so its reply had nowhere
            # to go. Note that once, without the error dump or the onError hook.
            # Any other error is a real failure (one that happened to come after
            # the timeout) and is reported below as usual.
            io.eprintf(
                "web: %s: the handler finished after the respond timeout; the client already got " +
                    "503, so its reply was dropped\n",
                $where);
            return;
        }
        # Middleware or handler failed. A client fault is answered with its
        # status: a WebError with a 4xx status (400 for a body that cannot be
        # read, 413 for one past a body parser's cap). Anything else is a 500:
        # a plain "limit" is a cap the server hit on its own work, and a 413
        # raised while the request's allocation budget (web.allocBudget) is
        # spent is the server declining to spend more on it. A "limit" with
        # status 503 is the cap on open streams (web.stream).
        # A typed def throws for a value of another type, which tells them apart.
        def status as int init 500;
        def reason as string init "500 internal server error\n";
        def we as WebError;
        def isWeb as bool init false;
        try {
            $we = $err;
            $isWeb = true;
        } catch (notWeb) {
            $isWeb = false;
        }
        if ($isWeb and $we.status == 413 and $we.kind == "limit") {
            if (not overBudget($app)) {
                $status = 413;
                $reason = "413 content too large\n";
            }
        } elseif ($isWeb and $we.status == 503 and $we.kind == "limit") {
            $status = 503;
            $reason = "503 service unavailable\n";
        } elseif ($isWeb and $we.status >= 400 and $we.status < 500) {
            $status = $we.status;
            $reason = convert.toString($status) + " " + $we.message + "\n";
        }
        # A 500 is written to stderr, *then* (if set) the onError hook is also
        # invoked; a client fault (4xx) only reaches a hook registered with
        # web.onError, not one from web.onServerError. The hook is
        # additive, never a replacement: registering it must not make a
        # deployment lose the diagnostic it would get without one.
        # `err` is the thrown value - the canonical Error struct for a runtime
        # failure or a thrown Error (which crosses the module boundary intact, so an
        # onError handler may bind it `as Error`). A module's own error struct
        # (rest.HttpError, smtp.SmtpError, ...: string `kind` and `message`) is
        # handed over as an Error with that kind and message, so a handler
        # declared `func(e as Error)` still receives it; its extra fields stay
        # in the stderr line above. Any other thrown value is delivered as it
        # is. The hook call is wrapped in its own try so the reporting path can
        # never take the request down.
        if ($status >= 500) {
            io.eprintf("web: unhandled handler error: %s\n", convert.toString($err));
        }
        if ($app.hasOnError and ($status >= 500 or $app.onErrorClient)) {
            def report as Error;
            def asError as bool init false;
            try {
                $report = $err;
                $asError = true;
            } catch (notError) {
                try {
                    $report = Error{kind: $err.kind, message: $err.message};
                    $asError = true;
                } catch (notShaped) {
                    $asError = false;
                }
            }
            try {
                def eh as func init $app.onError;
                if ($asError) {
                    $eh($report);
                } else {
                    $eh($err);
                }
            } catch (reportErr) {
                io.eprintf("web: onError handler failed: %s\n", convert.toString($reportErr));
            }
        }
        ensureAnswered($req, $status, $reason);
    }
    ensureAnswered($req, 500, "500 internal server error\n");
}

# --- authentication ---------------------------------------------------------

/**
 * Parsed HTTP Basic credentials from the request. `present` is false when the
 * request carried no valid `Authorization: Basic` header.
 * @field user {string} the username
 * @field password {string} the password
 * @field present {bool} true when valid Basic credentials were supplied
 */
export def struct BasicCredentials {
    user as string,
    password as string,
    present as bool
};

# parseBasicAuth decodes an `Authorization: Basic base64(user:pass)` header value.
func parseBasicAuth(header as string) {
    def absent as BasicCredentials init BasicCredentials{user: "", password: "", present: false};
    def sp as int init strings.indexOf($header, " ");
    if ($sp < 0) {
        return $absent;
    }
    if (not (strings.lower($header[..$sp]) == "basic")) {
        return $absent;
    }
    def raw as string init strings.trim($header[$sp + 1..]);
    def decoded as string init "";
    try {
        $decoded = encoding.decode("utf-8", encoding.fromText("base64", $raw));
    } catch (err) {
        return $absent;
    }
    def colon as int init strings.indexOf($decoded, ":");
    if ($colon < 0) {
        return $absent;
    }
    return BasicCredentials{
        user: $decoded[..$colon],
        password: $decoded[$colon + 1..],
        present: true
    };
}

# parseBearer extracts the token from an `Authorization: Bearer <token>` header
# value, or "" when the scheme is not Bearer.
func parseBearer(header as string) {
    def sp as int init strings.indexOf($header, " ");
    if ($sp < 0) {
        return "";
    }
    if (not (strings.lower($header[..$sp]) == "bearer")) {
        return "";
    }
    return strings.trim($header[$sp + 1..]);
}

/**
 * Parse the request's HTTP Basic credentials. Checking them (against a user
 * store) and sending a `401` challenge are the app's - web only decodes the
 * header.
 * @param ctx {Context} the request context
 * @return {BasicCredentials} the decoded credentials (`present` false if absent / invalid)
 */
export func basicAuth(ctx as Context) as BasicCredentials {
    return parseBasicAuth(httpd.header($ctx.req, "Authorization"));
}

/**
 * Return the request's bearer token (the `<token>` in `Authorization: Bearer
 * <token>`), or "" when absent. Validate it yourself (an opaque lookup, or
 * the `jwt` module's `jwt.verify`).
 * @param ctx {Context} the request context
 * @return {string} the bearer token, or "" when absent
 */
export func bearerToken(ctx as Context) as string {
    return parseBearer(httpd.header($ctx.req, "Authorization"));
}

# --- CSRF -------------------------------------------------------------------
#
# Stateless, HMAC-signed double-submit tokens. `web` holds no secret or session
# state: the app supplies the secret (a stable per-deployment string) and opts in
# with a middleware. A token is `<random>.<hmac(secret, random)>`; it is minted
# into a cookie and echoed in the form (or the `X-CSRF-Token` header), and a
# request is accepted only when the submitted token equals the cookie and its
# signature verifies - so a forger without the secret cannot mint a valid one.
#
# A token is not bound to a client, so the cookie must not be plantable: with
# Secure cookies (the default) it is named `__Host-csrf`, which a browser only
# accepts from a secure origin, with Path=/ and without Domain - a sibling
# subdomain or a plaintext-HTTP man in the middle cannot set it. Under
# JENNIFER_WEB_INSECURE_COOKIES=1 (plaintext dev) the prefix cannot be used and
# the cookie is plain `csrf`.

# csrfCookieName is the CSRF cookie's name: `__Host-csrf` with Secure cookies.
func csrfCookieName() {
    if (secureCookies()) {
        return "__Host-csrf";
    }
    return "csrf";
}

# csrfSign returns the hex HMAC-SHA256 of `rand` under `secret`.
func csrfSign(secret as string, rand as string) {
    # An empty secret (an unset env variable, typically) would let anyone mint
    # a valid token.
    if ($secret == "") {
        throw WebError{kind: "web", message: "web: the CSRF secret is empty", status: 500};
    }
    def mac as bytes init hash.hmac(
        "sha256",
        encoding.encode("utf-8", $rand),
        encoding.encode("utf-8", $secret));
    return encoding.toText("hex", $mac);
}

# constantTimeEqual compares two strings without leaking, through timing, how
# many leading characters of a secret matched. Delegates to hash.equal
# (Go's vetted subtle.ConstantTimeCompare) over the UTF-8 bytes.
func constantTimeEqual(a as string, b as string) {
    return hash.equal(encoding.encode("utf-8", $a), encoding.encode("utf-8", $b));
}

# csrfValid reports whether a "<rand>.<sig>" token's signature verifies.
func csrfValid(secret as string, token as string) {
    def dot as int init strings.indexOf($token, ".");
    if ($dot < 0) {
        return false;
    }
    def rand as string init $token[..$dot];
    def sig as string init $token[$dot + 1..];
    # Constant-time compare so an attacker can't recover the signature byte by
    # byte from response-timing differences.
    return constantTimeEqual($sig, csrfSign($secret, $rand));
}

/**
 * Mint a CSRF token, set it in the `__Host-csrf` cookie (`csrf` under
 * JENNIFER_WEB_INSECURE_COOKIES=1), and return it for embedding in a form (a
 * hidden `csrf` field) or handing to the client for an `X-CSRF-Token` header.
 * Call from the GET handler that renders the form.
 *
 * Idempotent per request: the token (and the cookie) are minted on the first
 * call and memoized for the rest of the request, so calling it once per form is
 * safe. A page that renders many forms in a loop, or page chrome (a header
 * sign-out button) that mints its own token after the body, all get the *same*
 * token bound to the one CSRF cookie - every form on the page validates. (The
 * cookie carries a single value; a second, different token would replace it and
 * invalidate every form already rendered.) For the same reason a request that
 * brings a valid CSRF cookie gets its token back, so a form open in another tab
 * stays valid.
 * @param ctx {Context} the request context
 * @param secret {string} the app's CSRF secret (stable per deployment)
 * @return {string} the token to embed in the form / send as a header
 * @throws {Error} kind "web" when `secret` is empty (an unset environment
 *   variable, typically), since anyone could then mint a valid token
 */
export func csrfToken(ctx as Context, secret as string) as string {
    # Return the token already minted for this request, if any - so calling
    # csrfToken once per form on a multi-form page does not reset the cookie
    # (each reset would invalidate every form rendered before it).
    def existing as string init httpd.requestValue($ctx.req, "web.csrfToken");
    if (not ($existing == "")) {
        return $existing;
    }
    def held as string init cookie($ctx, csrfCookieName());
    if ($held != "" and csrfValid($secret, $held)) {
        httpd.setRequestValue($ctx.req, "web.csrfToken", $held);
        return $held;
    }
    def rand as string init uuid.v4();
    def token as string init $rand + "." + csrfSign($secret, $rand);
    def opts as CookieOptions;
    $opts.path = "/";
    $opts.httpOnly = true;
    $opts.sameSite = "Lax";
    $opts.secure = secureCookies();
    setCookie($ctx, csrfCookieName(), $token, $opts);
    httpd.setRequestValue($ctx.req, "web.csrfToken", $token);
    return $token;
}

/**
 * Validate the request's CSRF token: the submitted token (the `X-CSRF-Token`
 * header, else the `csrf` form field) must equal the CSRF cookie and its
 * signature must verify. Guard unsafe methods (POST / PUT / PATCH / DELETE) with
 * a `web.before` middleware that calls this and rejects on false.
 *
 * The form field is read from a urlencoded body and from a
 * `multipart/form-data` one (an upload form, which cannot send the header):
 * there it is the first part named `csrf` that is not a file. A malformed
 * multipart body carries no token (false); the handler's own
 * `web.multipartForm` then reports it.
 * @param ctx {Context} the request context
 * @param secret {string} the app's CSRF secret
 * @return {bool} true when the request carries a valid token
 * @throws {Error} kind "web" when `secret` is empty and the request carries a
 *   token matching its CSRF cookie (the signature check needs the secret); a
 *   request without one is refused (false) before that
 * @throws {WebError} kind "limit", status 413, for a multipart body past the
 *   part caps
 */
export func csrfCheck(ctx as Context, secret as string) as bool {
    def submitted as string init header($ctx, "X-CSRF-Token");
    if ($submitted == "") {
        # Only fall back to the form field for an actual form body: a JSON
        # body is not a form to parse, and trying makes every such request
        # fail the check for the wrong reason.
        def ct as string init strings.lower(header($ctx, "Content-Type"));
        if (strings.startsWith($ct, "application/x-www-form-urlencoded")) {
            $submitted = formValue($ctx, "csrf");
        } elseif (strings.startsWith($ct, "multipart/form-data")) {
            $submitted = multipartCsrf($ctx);
        }
    }
    if ($submitted == "") {
        return false;
    }
    if (not constantTimeEqual($submitted, cookie($ctx, csrfCookieName()))) {
        return false;
    }
    return csrfValid($secret, $submitted);
}

# multipartCsrf is the `csrf` field of a multipart form: the first part of that
# name that is not a file, "" for none or for a malformed body. A reached cap
# passes on (413).
func multipartCsrf(ctx as Context) as string {
    def parts as list of multipart.Part;
    try {
        $parts = multipartForm($ctx);
    } catch (e) {
        if ($e.kind == "limit") {
            throw $e;
        }
        return "";
    }
    for (def p in $parts) {
        if ($p.name == "csrf" and not formdata.isFile($p)) {
            return formdata.text($p);
        }
    }
    return "";
}

# --- caching ----------------------------------------------------------------

/**
 * Set an `ETag` and honour a conditional GET. Delegates to the engine's
 * `httpd.etag`: sets the `ETag` response header to `tag` (quoted) and, if the
 * request's `If-None-Match` matches, answers `304 Not Modified` (`412` for a
 * method other than GET / HEAD) and returns true - the handler should then
 * stop. Returns false when the client has no
 * matching cached copy, so the handler sends the full body. The engine handles
 * the RFC 7232 comma-list and weak-validator (`W/`) forms a proxy may add.
 * `tag` is the app's choice of validator: a content hash (via `hash`), a row
 * version, an mtime - so `web` needs no hashing of its own.
 * @param ctx {Context} the request context
 * @param tag {string} the entity tag identifying this version of the response
 * @return {bool} true if a 304 was sent (stop), false to send the full response
 */
export func etag(ctx as Context, tag as string) as bool {
    return httpd.etag($ctx.req, $tag);
}

# --- CORS -------------------------------------------------------------------

/**
 * Set the CORS policy for the whole app, returning a new App. When set (a
 * non-empty `opts.allowOrigin`), the serve loop adds the `Access-Control-*`
 * headers to every response and answers a preflight `OPTIONS` request with a
 * `204` before routing.
 * @param app {App} the router to configure
 * @param opts {CorsOptions} the CORS policy
 * @return {App} a new App with the policy set
 * @throws {WebError} kind "web", status 500, for a negative `opts.maxAgeSec`, a control character in a
 *   value, or credentials with a wildcard origin
 */
export func cors(app as App, opts as CorsOptions) as App {
    checkCors($opts);
    # A wildcard origin with credentials is forbidden by the Fetch spec and
    # every browser hard-rejects it; catch the misconfiguration at setup.
    if ($opts.allowCredentials and $opts.allowOrigin == "*") {
        throw WebError{
            kind: "web",
            message: "web.cors: allowCredentials cannot be combined with a wildcard allowOrigin; " +
                "name an explicit origin",
            status: 500
        };
    }
    def out as App init $app;
    $out.cors = $opts;
    return $out;
}

# checkCors refuses a negative Access-Control-Max-Age (the header is
# delta-seconds, and 0 already omits it) and a value no header can carry, which
# would fail every request.
func checkCors(opts as CorsOptions) {
    def age as int init $opts.maxAgeSec;
    if ($age < 0) {
        throw WebError{
            kind: "web",
            message: "web.cors: maxAgeSec must be 0 (omit the header) or positive, got {$age}",
            status: 500
        };
    }
    if (regex.matches(
        '[\x00-\x08\x0a-\x1f\x7f]',
        $opts.allowOrigin + $opts.allowMethods + $opts.allowHeaders)) {
        throw WebError{
            kind: "web",
            message: "web.cors: a header value contains a control character",
            status: 500
        };
    }
    return null;
}

# checkApp refuses an App whose fields were set to a negative value directly
# (past web.allocBudget / web.cors) before serving it.
func checkApp(app as App) {
    if ($app.allocBudget < 0) {
        throw WebError{
            kind: "web",
            message: "web.serveOn: allocBudget must be 0 (none) or a positive number of bytes, " +
                "got {$app.allocBudget}",
            status: 500
        };
    }
    checkCors($app.cors);
    return null;
}

# corsEnabled reports whether a CORS policy is set (a non-empty allow-origin).
func corsEnabled(app as App) {
    return not ($app.cors.allowOrigin == "");
}

# applyCors adds the configured Access-Control-* response headers.
func applyCors(ctx as Context, opts as CorsOptions) {
    httpd.setHeader($ctx.req, "Access-Control-Allow-Origin", $opts.allowOrigin);
    # A specific allow-origin makes the response vary by request Origin; tell
    # caches so they don't serve one origin's CORS response to another.
    if (not ($opts.allowOrigin == "*")) {
        addVary($ctx.req, "Origin");
    }
    if (len($opts.allowMethods) > 0) {
        httpd.setHeader($ctx.req, "Access-Control-Allow-Methods", $opts.allowMethods);
    }
    if (len($opts.allowHeaders) > 0) {
        httpd.setHeader($ctx.req, "Access-Control-Allow-Headers", $opts.allowHeaders);
    }
    if ($opts.allowCredentials) {
        httpd.setHeader($ctx.req, "Access-Control-Allow-Credentials", "true");
    }
    def age as int init $opts.maxAgeSec;
    if ($age > 0) {
        httpd.setHeader($ctx.req, "Access-Control-Max-Age", convert.toString($age));
    }
    return null;
}

# --- serving ----------------------------------------------------------------

# loopFailed reports an error raised outside a handler (routing, the CORS
# headers): to stderr, then to the onError hook.
func loopFailed(app as App, err as Error) {
    io.eprintf("web: request failed: %s\n", convert.toString($err));
    if (not $app.hasOnError) {
        return;
    }
    try {
        def eh as func init $app.onError;
        $eh($err);
    } catch (reportErr) {
        io.eprintf("web: onError handler failed: %s\n", convert.toString($reportErr));
    }
}

# handleOne routes and answers a single accepted request. Any error it raises
# is caught per-request in serveOn (turned into a 500), never ending the loop.
func handleOne(app as App, req as httpd.Request, place as Place) {
    def m as string init httpd.method($req);
    def p as string init httpd.path($req);
    # An empty segment ("//admin", "/a//b") never comes from a link, and
    # routing would read it as the path without it while `web.path` and every
    # middleware see it as sent: a gate on the "/admin" prefix would pass
    # "//admin" through to the admin route. Refused like `.` and `..`.
    if (strings.contains($p, "//")) {
        httpd.setHeader($req, "Connection", "close");
        httpd.respond($req, 400, "bad request: path contains an empty segment\n");
        return;
    }
    def matched as Match init matchRoute($app, $m, $p);
    if ($matched.found) {
        def served as string init servedPath($p, $matched.pattern);
        if ($served != $p) {
            httpd.setRequestValue($req, PATH_NOTE, $served);
        }
    }
    def ctx as Context init Context{req: $req, params: $matched.params, place: $place};
    if (corsEnabled($app)) {
        applyCors($ctx, $app.cors);
    }
    if (corsEnabled($app) and $m == "OPTIONS" and len(httpd.header($req, "Origin")) > 0 and
        len(httpd.header($req, "Access-Control-Request-Method")) > 0) {
        # A genuine CORS preflight (carries Origin + Access-Control-Request-
        # Method): the CORS headers are set, answer 204 without routing. A
        # plain OPTIONS (no preflight headers) routes normally, so a registered
        # OPTIONS handler stays reachable.
        httpd.respond($req, 204, "");
    } elseif ($matched.found) {
        dispatch($app, $matched.handler, $ctx, $req);
    } elseif ($app.hasNotFound) {
        def nf as func init $app.notFound;
        dispatch($app, $nf, $ctx, $req);
    } else {
        httpd.respond($req, 404, "404 not found\n");
    }
}

# STREAMING_CEILING bounds the handlers that stream at once when
# httpd.Options.maxStreams is larger or none.
def const STREAMING_CEILING as int init 65536;

/**
 * Serve on an already-listening httpd.Server, dispatching each request to its
 * matched handler. Blocks until the server is shut down. Use this when you want to
 * hold the server handle yourself - e.g. to shut it down from another task, or to serve from a
 * `spawn`. `web.run` is the listen-and-serve convenience over it.
 * @param app {App} the router
 * @param srv {httpd.Server} the already-listening server handle
 * @throws {WebError} kind "web", status 500, for a negative `allocBudget` or `cors.maxAgeSec`, or a
 *   control character in a CORS value; any error of `httpd.accept` but the shutdown, such as kind
 *   "cancelled" in a cancelled task
 */
export func serveOn(app as App, srv as httpd.Server) as null {
    checkApp($app);
    # At most maxInFlight workers run at once. The engine frees a request's
    # in-flight slot when it answers 503 after the respond timeout, but the
    # worker handling it keeps running; without this bound, slow handlers under
    # load would pile up workers (and the memory each holds) without limit. A
    # full channel parks the loop before accept, so further requests wait in the
    # engine and get its 503 instead of a worker.
    # A handler that streams gives its slot back and takes one of `streaming`,
    # which its client leaving does not free: the handler notices only when it
    # writes, and many such must not pile up either.
    def slots as channel of bool init channel.make(httpd.maxInFlight($srv));
    def maxStreams as int init math.min(httpd.maxStreams($srv), STREAMING_CEILING);
    def streaming as channel of bool init channel.make($maxStreams);
    while (true) {
        channel.send($slots, true);
        def req as httpd.Request;
        try {
            $req = httpd.accept($srv);
        } catch (acceptErr) {
            if ($acceptErr.kind == "closed") {
                return; # the server was shut down
            }
            throw $acceptErr;
        }
        startWorker(
            $app,
            $req,
            Place{
                slots: $slots,
                streaming: $streaming,
                maxStreams: $maxStreams,
                opened: channel.make(1)
            });
    }
}

# work handles one request in its worker. It throws nothing: an error is
# reported and the request answered 500.
func work(app as App, req as httpd.Request, place as Place) as null {
    try {
        if ($app.allocBudget > 0) {
            task.setAllocBudget($app.allocBudget);
        }
        handleOne($app, $req, $place);
    } catch (reqErr) {
        def report as Error init Error{kind: $reqErr.kind, message: $reqErr.message};
        try {
            $report = $reqErr; # keeps the position of a plain Error
        } catch (notError) { # lint-disable: L103
            # a module's error struct: its kind and message will do
        }
        loopFailed($app, $report);
        ensureAnswered($req, 500, "500 internal server error\n");
    }
    return;
}

# startWorker handles one request in a spawned worker of its own, so a slow
# handler does not block the accept loop or the requests behind it. The worker
# holds one of the loop's places and gives it back; task.discard marks the
# worker observed so the task registry prunes it once done - a per-request spawn
# must not accumulate handles for the life of the server. A request no worker
# could be started for is answered 503, and the server goes on.
func startWorker(app as App, req as httpd.Request, place as Place) as null {
    def worker as task of null;
    try {
        $worker = spawn {
            defer leave($place);
            work($app, $req, $place);
        };
    } catch (spawnErr) {
        channel.recv($place.slots);
        loopFailed($app, $spawnErr);
        ensureAnswered($req, 503, "503 service unavailable\n");
        return;
    }
    task.discard($worker);
    return;
}

/**
 * Listen on addr and serve forever, dispatching each request to its matched
 * handler. Blocks; interrupt to stop.
 * @param app {App} the router
 * @param addr {string} the listen address (e.g. ":8080")
 */
export func run(app as App, addr as string) as null {
    def srv as httpd.Server init httpd.listen($addr);
    serveOn($app, $srv);
}
