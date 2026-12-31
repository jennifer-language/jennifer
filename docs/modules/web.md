# `web` - a small HTTP framework

Import with `import "web.j" as web;`. An HTTP framework over the
[`httpd`](../libraries/httpd.md) server engine. Register routes against handler **`func` values**, then `web.run` owns
the accept loop, matches each request, and dispatches to the handler - so a web
app reads as a set of handlers plus a route table, not a hand-written server
loop.

Needs the default `jennifer` binary (the `httpd` engine is net-backed; the
constrained `jennifer-tiny` has no network stack).

## Concurrency: requests are handled concurrently

The serve loop handles requests **concurrently**: it accepts a request, hands it
to its own `spawn`ed worker, and immediately accepts the next. A handler that
blocks - a `sql` query, an outbound `http` / `rest` call, `memcache`, a slow file
read - does not stall the requests behind it; each runs on its own worker.
In-flight concurrency is bounded by the `httpd` engine's in-flight limit.

Dispatch calls each handler `func` value, which runs in its home (entry-program)
context. The workers are tasks started in the `web` module, so a handler
**reads** the entry program's live top-level constants and variables (and the
maps / lists they hold), without a copy, while the main program may go on
changing them; a value a handler has read never changes under it.

A handler **cannot change** a top-level variable of the entry program: assigning
one, or writing into the map or list it holds, throws `"runtime"`. Keep mutable
state where it belongs:

- **In the request / response.** The `web.Context` and its helpers are per-request.
- **In a synchronized store.** Server-side session state goes through the
  `session` module; a counter or cache that several handlers update goes into a
  `kv` store (`kv.incr`, `kv.set`), or over a channel to a task that owns it.
- **Offload slow, response-independent work** (sending mail, writing an audit log)
  to a `spawn` the handler does not wait on.

### Sharing a large parsed document

A document every request reads - a `flatdb` store, a parsed JSON / YAML / TOML
file - belongs in a top-level `def`, loaded **once** at startup. Handlers read it
concurrently, and reading it costs no copy: a `json.Value` (and every opaque
library value) is immutable, so binding it, passing it to a handler, or
capturing it in a `spawn` shares the one parsed tree. Parsing it again in each
handler instead multiplies its in-memory size (from about its file size for
text-heavy documents up to roughly 15 times it for one made of many small
values) by the number of requests in flight.

```jennifer
import "flatdb.j" as flatdb;
import "web.j" as web;

def store as flatdb.DB init flatdb.open("registry.json");   # parsed once

func listDecks(ctx as web.Context) {
    web.sendJson($ctx, 200, flatdb.get($store, "/decks"));   # shared, not copied
}
```

A [factory](#handlers) does the same without the top-level `def`: the literal
captures the store when the route is registered, and capturing it shares the
parsed tree as well.

When the document **changes while the server runs**, a handler cannot reassign
the top-level `def`. Publish each new version through a
`kv` store instead: `kv.setValue($cache, "registry", $db.data, 0)` replaces the
shared value atomically, and `kv.getValue($cache, "registry")` hands each request
the current one, again without copying the tree. See
[`kv` values](../libraries/kv.md#values-shared-parsed-data).

### Shutdown and handler lifecycle

Per-request workers have two consequences:

- **Shutdown does not drain in-flight workers.** `httpd.shutdown` (from another
  task or a signal handler) stops the accept loop; workers already running are
  *not* waited on. Their clients still get a clean `503` (the engine unblocks
  them), but a handler mid-way through response-independent work (a started write,
  an outbound call) is abandoned when the process exits. If you need in-flight
  requests to finish, quiesce the load before shutting down.
- **`exit` from a handler does not stop the server.** Each worker is
  `task.discard`ed, and `discard` suppresses a task's `exit` (standard task
  semantics), so `exit` / `exit N` called inside a handler is inert - one request
  cannot unilaterally terminate a multi-request server. Stop the server with
  `httpd.shutdown` (optionally from an `os.catchSignal` handler), not `exit`.

## Handlers

A handler is a function taking a `web.Context`, a top-level one or a func
literal:

```jennifer
import "web.j" as web;

func showUser(ctx as web.Context) {
    web.text($ctx, 200, "user " + web.param($ctx, "id"));
}

def app as web.App init web.new();
$app = web.get($app, "/users/:id", showUser);
web.run($app, ":8080");
```

A route stores the handler as a **`func` value**: a function by its bare name
(`web.get($app, "/x", showUser)`) or a func literal. A func value carries its home
interpreter, so a handler defined in the entry program is called back in the entry
program's context across the module boundary - it resolves its own imports and can
build the app's own structs. A bare name that is not a defined function is a
parse-time error at the call site, so a mistyped handler fails before the server
ever starts.

A handler that needs configuration - a store, a path, a limit - takes it from a
**factory**: a function that returns a literal capturing its arguments. The
values are copied once, when the route is registered, not per request (a
`json.Value` or other opaque library value is shared, not copied), and the
literal reads them without a top-level `def`:

```jennifer
import "flatdb.j" as flatdb;
import "web.j" as web;

func listing(db as flatdb.DB, path as string) as func(web.Context) {
    return func(ctx as web.Context) {
        web.sendJson($ctx, 200, flatdb.get($db, $path));
    };
}

def app as web.App init web.new();
$app = web.get($app, "/decks", listing(flatdb.open("registry.json"), "/decks"));
$app = web.get($app, "/users", listing(flatdb.open("users.json"), "/users"));
```

Middleware (`web.before`), the not-found handler (`web.notFound`) and the
error hook (`web.onError`) take literals the same way. A literal runs on the
same worker tasks as a named handler, with the same rules (see
[Concurrency](#concurrency-requests-are-handled-concurrently)): what it
captured is its own read-only copy, globals are read live, and assigning one
throws `"runtime"`.

## The `web.Context`

Everything a handler needs hangs off the `web.Context` it receives, so it rarely
touches `httpd` directly:

| Call | Returns | |
| ---- | ------- | - |
| `web.method($ctx)` | `string` | Request method. |
| `web.path($ctx)` | `string` | Request path, written as the matched route writes it: `/admin` for a request to `/admin/` served by the `/admin` route (see [Registering routes](#registering-routes)). |
| `web.param($ctx, name)` | `string` | A captured `:param` (`""` if none). |
| `web.query($ctx, name)` | `string` | A query-string parameter. |
| `web.rawQuery($ctx)` | `string` | The whole query string as sent, no `?` (`""` if none): still encoded, repeats and order kept. For a redirect that must keep the query. |
| `web.header($ctx, name)` | `string` | A request header. |
| `web.body($ctx)` | `bytes` | The raw request body (binary-safe). |
| `web.bodyJson($ctx)` | `json.Value` | The request body decoded as JSON. |
| `web.form($ctx)` | `map of string to string` | The `x-www-form-urlencoded` body, decoded. |
| `web.formValue($ctx, name)` | `string` | One form field (`""` if absent). Each call parses the body: for several fields, read `web.form($ctx)` once. |
| `web.multipartForm($ctx)` | `list of multipart.Part` | The `multipart/form-data` body (file uploads), parsed via the [`multipart`](multipart.md) module. Import `multipart.j` in the handler to name `multipart.Part` / use `multipart.isFile` / `multipart.text`. |
| `web.remoteAddr($ctx)` | `string` | The client's `host:port`. |
| `web.remoteHost($ctx)` | `string` | The client's host without the port (`2001:db8::1` for `[2001:db8::1]:5000`). Key per-client state on this: the port changes with every connection. Behind a reverse proxy it is the proxy. |
| `web.setHeader($ctx, name, value)` | `null` | Set a response header (before responding), replacing one of that name. `Set-Cookie` and `Vary` add to what is set. |
| `web.resetForError($ctx)` | `null` | Drop the headers that describe a body (`Content-*`, `Cache-Control`, `ETag`, `Expires`, `Last-Modified`, `Accept-Ranges`, `Location`) and set `Cache-Control: no-store`, before an error answer replaces that body. |
| `web.respond($ctx, status, body)` | `null` | Send a response (body is a string). |
| `web.text($ctx, status, body)` | `null` | Respond with `text/plain`. |
| `web.html($ctx, status, body)` | `null` | Respond with `text/html`. |
| `web.sendJson($ctx, status, doc)` | `null` | Respond with `application/json` from a `json.Value`. |
| `web.sendGzip($ctx, status, body)` | `null` | Respond, gzip-compressed when the client accepts it (`Accept-Encoding` names `gzip` or `*`, not with `q=0`). |
| `web.redirect($ctx, status, location)` | `null` | Redirect (301/302/303/307/308) with a `Location` header. |
| `web.serveFile($ctx, path)` | `null` | Respond with a file from disk. |
| `web.serveDir($ctx, root)` | `null` | Serve static files from a directory root (`httpd.serveDir`: dotfiles, unindexed directories and symlinks out of `root` are `404`). |
| `web.stream($ctx, status, contentType)` | `web.ResponseStream` | Respond in parts (see [Streaming responses](#streaming-responses)). |
| `web.events($ctx)` | `web.ResponseStream` | Respond with server-sent events. |

## Streaming responses

`web.stream` sends the head at once, with every header set on the context, and
returns the stream the handler writes the body to:

```jennifer
import "web.j" as web;

func export(ctx as web.Context) {
    def out as web.ResponseStream init web.stream($ctx, 200, "text/csv; charset=utf-8");
    for (def id in 1..1000001) {
        web.write($out, "{$id}\n");
    }
}
```

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `web.write($out, text)` / `web.writeBytes($out, data)` | `null` | Write a part. A few KiB are buffered. |
| `web.flush($out)` | `null` | Send what is buffered now. |
| `web.close($out)` | `null` | End the response before the handler returns. A second `close` does nothing. |

`web.events` is `stream` with status 200 and the headers of an event stream:
`Content-Type: text/event-stream`, `Cache-Control: no-store` and
`X-Accel-Buffering: no`, without which nginx holds events back. The
[`sse`](sse.md) module writes the events:

```jennifer
use time;
import "web.j" as web;
import "sse.j" as sse;

func clock(ctx as web.Context) {
    def out as web.ResponseStream init web.events($ctx);
    while (true) {
        def tick as sse.Event;
        $tick.data = time.iso(time.now());
        web.write($out, sse.format($tick));
        web.flush($out);
        time.sleep(time.fromSeconds(1));
    }
}
```

| Point | Rule |
| ----- | ---- |
| The handler returns | the stream is closed for it, so a task it started cannot go on writing: wait for the task in the handler |
| The handler throws | the connection is broken off, so the client does not take a part for the whole. The error is reported as any other |
| The client leaves | the next call throws `"closed"`. It may escape: `web` neither logs it nor calls the error handler. A handler that only waits does not notice, so write something now and then (an SSE comment line, `": ping\n\n"`) |
| The client stops reading | a write throws `"timeout"` after the server's `writeTimeoutMs`, treated the same. `httpd.setIdleTimeout($out.handle, ms)` changes the time, `httpd.setWriteDeadline($out.handle, ms)` bounds the whole stream |
| Respond timeout | ends when the head is sent |
| Limits | a streaming handler counts against `httpd.Options.maxStreams` (256) until it returns, not against `maxInFlight`. Past it, `stream` and `events` throw a `WebError` (`"limit"`, status 503) with the request still open; one that escapes is answered `503` with `Retry-After` |
| `web.allocBudget` | keeps counting everything the handler allocates, so it ends an endless stream at some point |
| `204`, `304` | refused, they have no body |

## Cookies

Pure HTTP-header work over `httpd`, no extra dependency:

| Call | Returns | |
| ---- | ------- | - |
| `web.cookie($ctx, name)` | `string` | The request cookie's value (`""` if absent). |
| `web.setCookie($ctx, name, value, opts?)` | `null` | Emit a `Set-Cookie` response header. |

`opts` is a `web.CookieOptions` - `path`, `domain`, `maxAgeSec` (int; `0`
omits the attribute, negative expires the cookie now), `httpOnly`, `secure`,
`sameSite` (`"Lax"` / `"Strict"` / `"None"` / `""`; any other value, including
another spelling, throws kind `web`, and `"None"` requires `secure`). Left
out, it is a plain session cookie. The name must be a token (letters,
digits and ``!#$%&'*+-.^_`|~``, so no `=` and not empty), else kind `web`. Several `setCookie` calls emit
several `Set-Cookie` headers (they are not collapsed).

## Sessions

`web` owns only the session **id cookie**; the session **data** lives in a store
the **app** owns, so `web` forces no store or network-client dependency (it
never imports `session` / `memcache` / `redis`).

| Call | Returns | |
| ---- | ------- | - |
| `web.sessionId($ctx, cookieName)` | `string` | The request's session id, minting a new UUID + `Secure` / `HttpOnly` / `SameSite=Lax` / path-`/` cookie on first use (no `Secure` under `JENNIFER_WEB_INSECURE_COOKIES=1`). |
| `web.renewSession($ctx, cookieName)` | `string` | Rotate the id: mint a fresh UUID and set it as the cookie (the same attributes as `sessionId`), returning the new id. |

`sessionId` only accepts an incoming cookie that matches the UUID shape it mints;
a malformed or non-UUID value is discarded and a fresh id issued. That check
stops an attacker from smuggling metacharacters through the id into a store keyed
by it, but it does **not** by itself stop session **fixation** - a well-formed
UUID an attacker plants (via a sibling subdomain or a stray XSS) still passes.
The fixation defence is to **rotate** the id: after any privilege change - a
successful login, a logout, a role change - call `web.renewSession` and move your
session data to the returned id.

Call `web.sessionId` once per request and pair the id with your own store. The
[`session`](session.md) module (over [`memcache`](memcache.md) / `redis` for
multi-process serving) mints its own ids and saves only sessions it created, so
with it carry its id in a cookie of your own instead:

```jennifer
use json;
use uuid;
import "web.j" as web;
import "session.j" as session;
import "kvstore.j" as kvstore;

def store as kvstore.Store init kvstore.inProcessStore();   # the app's store

func profile(ctx as web.Context) {
    def id as string init web.cookie($ctx, "sid");
    if (not (uuid.isValid($id) and session.exists($store, $id))) {
        $id = session.create($store, 3600);
        def opts as web.CookieOptions;
        $opts.path = "/";
        $opts.httpOnly = true;
        $opts.secure = true;
        $opts.sameSite = "Lax";
        web.setCookie($ctx, "sid", $id, $opts);
    }
    def data as json.Value init session.load($store, $id);
    # ... read / write $data ...
    session.save($store, $id, $data, 3600);   # false: logged out meanwhile
    web.text($ctx, 200, "ok\n");
}
```

Stateless signed-cookie sessions (data in the cookie, no store) are not
provided; an app can build one over `hash.hmac` / `hash.equal`.

## Registering routes

Each registrar returns a **new** `App` (value semantics; its `routes` field is a
list of `web.Route`, which the registrars build), so build the app by
threading it through:

| Call | |
| ---- | - |
| `web.new()` | An empty app. |
| `web.get($app, pattern, handler)` | Register a `GET` route. |
| `web.post` / `web.put` / `web.patch` / `web.delete` | The other verbs. |
| `web.route($app, method, pattern, handler)` | The general form. |
| `web.mount($app, prefix, $sub)` | Re-register every route of the sub-router `$sub` under `prefix` (`"/v1"`; `""` or `"/"` = root). Only routes are composed: middleware, the not-found and error handlers, and CORS stay `$app`'s. |
| `web.joinRoute(prefix, pattern)` | The pattern a mounted route is served under: joins the two with a single leading slash, dropping empty segments (`"/v1" + "/deck"` -> `"/v1/deck"`, `"" + ""` -> `"/"`). |
| `web.before($app, handler)` | Add a middleware (runs before each route handler). |
| `web.notFound($app, handler)` | A custom handler for unmatched requests (default: a plain 404). |
| `web.onError($app, handler)` | An error handler for a throwing route / middleware (default: log to stderr). |
| `web.onServerError($app, handler)` | The same, but not called for a client fault (an error answered 4xx). |
| `web.allocBudget($app, maxBytes)` | A per-request allocation budget in bytes (see [Memory per request](#memory-per-request)); `math.MAX_INT` removes it, 0 or negative throws a `WebError` (500). |

A `HEAD` request is served by the matching **`GET`** route automatically (HTTP
requires it, and health checks / caches rely on it); the response body is
suppressed by the server, so the handler needs no special-casing.

Patterns are `/`-separated. A segment beginning with `:` captures a single
parameter: `/users/:id/posts/:pid` matches `/users/7/posts/9` and captures `id`
= `7`, `pid` = `9`. A trailing segment beginning with `*` is a **wildcard** that
captures the entire remainder (joined by `/`, possibly empty): `/files/*path`
matches `/files/css/app.css` with `path` = `css/app.css`, and `/*path` is a
catch-all - a natural **SPA fallback**. Read either with `web.param($ctx, name)`.

The first matching route wins, so register specific routes **before** a wildcard
(a greedy `/*path` registered first would swallow everything). A wildcard is only
special as the last pattern segment. A `:` or `*` without a name throws a
`web.WebError` (500) at registration.

A request path with an empty segment (`//admin`, `/a//b`) is answered `400`
before routing or any middleware runs, as `httpd` answers one with a `.` or `..`
segment. A trailing slash does not matter for matching: `/admin/` runs the
`/admin` route, and `/list` a `/list/` one. `web.path` then gives the route's
form, so a middleware that compares it with `"/admin"` covers both:

| Matched | `web.path` | `httpd.path($ctx.req)` |
|---|---|---|
| a route without a wildcard | the path with the pattern's trailing slash, or without one | as sent |
| a wildcard route | as sent, a trailing slash kept (the captured parameter drops it) | as sent |
| no route (`web.notFound`) | as sent | as sent |

A path of more than 128 segments matches no route,
wildcards included, so it is a 404: routing runs before any handler or
middleware, and the request line may be as long as the 64 KiB header cap.

```jennifer
$app = web.get($app, "/static/*path", serveStatic); # nested static files
$app = web.get($app, "/*page", spaIndex);           # fallback, registered last
```

## Middleware

A middleware is a handler that runs before the route handler and returns a
`bool`: `true` to continue, or **respond and return `false`** to halt (e.g. an
auth gate):

```jennifer
use encoding;
use os;
use hash;

def const API_KEY as string init os.getEnv("API_KEY");

func requireKey(ctx as web.Context) {
    def given as bytes init encoding.encode("utf-8", web.header($ctx, "X-Api-Key"));
    # hash.equal compares in constant time; == would leak the key's prefix
    # through response timing. An unset key never matches.
    if (not (API_KEY == "") and hash.equal($given, encoding.encode("utf-8", API_KEY))) {
        return true;
    }
    web.text($ctx, 401, "unauthorized\n");
    return false;
}

$app = web.before($app, requireKey);
```

Every request is answered exactly once: if a handler throws or forgets to
respond, the framework sends a `500` so the connection never hangs. An error
answer drops the headers the handler set for its body (`Content-Encoding`,
`Cache-Control`, `ETag`, ..., as `web.resetForError`) and is sent
`Cache-Control: no-store`; cookies, `Vary`, CORS and other headers stay.

## Error handling

When a handler or middleware throws, `web` contains the error (so one bad request
never stops the accept loop) and answers it:

| Escaped error | Answer | stderr |
|---|---|---|
| `web.WebError` with a 4xx `status` (400: a request body that cannot be read) | that status, `400 <message>` | no |
| `web.WebError` of kind `"limit"`, status 413 (a body past a parser cap, such as 10000 form fields) | `413 content too large` | no |
| the same while the request's allocation budget (`web.allocBudget`) is spent | `500 internal server error` | kind / message |
| `web.WebError` of kind `"limit"`, status 503 (over `maxStreams`, see [Streaming responses](#streaming-responses)) | `503 service unavailable` | kind / message |
| `"closed"` or `"timeout"` because the client of a response stream left or stopped reading | none, it is gone | no |
| any other kind `"limit"` (a cap the server hit on its own work: an outbound response, a query result, the allocation budget) | `500 internal server error` | kind / message / position |
| anything else | `500 internal server error` | kind / message / position |

`web.WebError{kind: "web", message, status}` is every error of kind `"web"`:
400 from the body readers below, 500 for a misconfiguration (an empty CSRF
secret, a bad cookie option, CORS credentials with a wildcard origin). The body
readers also throw it with kind `"limit"` and status 413 for a body past their
caps, so a catch matching the generic kind still sees `"limit"`. A handler
that wants its own answer catches it as usual. Register an error
handler to route errors somewhere else (a log file, an alerting service):

```jennifer
use io;

func logError(err as Error) {
    io.eprintf("request failed: %s: %s (%s:%d)\n", $err.kind, $err.message, $err.file, $err.line);
}
$app = web.onError($app, logError);
```

The handler receives the thrown value (the `Error` struct by convention), every
answered status included; it is for observability and cannot change the
response. A client can therefore call it once per malformed request; a hook
that pages or sends mail is registered with `web.onServerError($app, handler)`
instead, which skips every error answered 4xx (one registration replaces the
other). A module's own error struct that escapes a route (`web.WebError`,
`rest.HttpError`, `smtp.SmtpError`, ...: any struct with string `kind` and
`message` fields) arrives as an `Error` with that kind and message, so a handler
typed `as Error` sees it too; its extra fields are in the stderr line, and its
`file` / `line` are empty. Any other thrown value arrives as it is. An error
thrown by the error handler itself is caught and logged, never re-raised. An
error outside a handler (routing, the CORS headers) is answered `500`, logged and
passed to the hook too.

## Reading form bodies

`web.form($ctx)` parses an `application/x-www-form-urlencoded` body into a map,
and `web.formValue($ctx, name)` reads one field. Both are **strict**: a `%`
without two hex digits, or a body or value that is not UTF-8, throws a
`web.WebError` with status 400, answered `400` unless the handler catches it.
Browsers never send either from a UTF-8 page; a page in another charset makes
them send it, so serve forms with `charset=utf-8` (`web.html` does).
`web.bodyJson` (a body that is not UTF-8 or not JSON) and `web.multipartForm`
(a missing boundary, a malformed part) throw the same 400. The split runs in
Go, once per request (`httpd.formFields`), so a hostile `&&&...` body costs no
more than its size; more than 10000 fields throw a `web.WebError` of kind `"limit"`, status
413, answered `413`. With `csrfCheck` as middleware the form is parsed before
any route or login check, and a malformed form body is answered `400` there.
`web.cookie` reads the `Cookie` header the same way (`encoding.parseCookies`).
`web.csrfCheck` falls back to the `csrf` form field only for an actual form
body: urlencoded, or `multipart/form-data` (an upload form, which cannot send
a header), where it is the first non-file part named `csrf`. A JSON request
must send the `X-CSRF-Token` header. A malformed multipart body carries no
token (false); one past the part caps throws the `"limit"` `WebError` (413).
A multipart body is parsed once per request (`httpd.formParts`): the
handler's `web.multipartForm` after `csrfCheck`, or a second call of its own,
returns the same parts, or throws the same error, without parsing it again.

## Authentication

`web` parses the incoming `Authorization` header; **checking** the credentials
(against your user store) and sending the `401` challenge stay app code.

| Call | Returns | |
| ---- | ------- | - |
| `web.basicAuth($ctx)` | `BasicCredentials` | Decode `Authorization: Basic base64(user:pass)`. |
| `web.bearerToken($ctx)` | `string` | The token from `Authorization: Bearer <token>` (`""` if absent). |

`BasicCredentials` is `{ user, password, present }`; `present` is false when the
header was missing or malformed. A Basic-auth gate is a middleware:

```jennifer
func requireLogin(ctx as web.Context) {
    def cred as web.BasicCredentials init web.basicAuth($ctx);
    if ($cred.present and checkUser($cred.user, $cred.password)) {
        return true;
    }
    web.setHeader($ctx, "WWW-Authenticate", "Basic realm=\"app\"");   # the 401 challenge
    web.text($ctx, 401, "unauthorized\n");
    return false;
}
$app = web.before($app, requireLogin);
```

For **bearer** tokens, `web.bearerToken($ctx)` extracts the token; validate it
yourself (an opaque lookup, or [`jwt.verify`](jwt.md)). Client-side auth
(sending `Authorization`) lives in the [`rest`](rest.md) module
(`rest.basic` / `rest.bearer`). **Digest** auth is not supported (a legacy,
challenge/nonce scheme; use Basic over TLS or a bearer token).

## CSRF

Stateless, HMAC-signed double-submit tokens. `web` holds no secret or session
state - the **app supplies a secret** (a stable per-deployment string) and opts
in with a middleware. A token is `<random>.<hmac(secret, random)>`, minted into
the CSRF cookie and echoed by the client; a request is accepted only when the
submitted token equals the cookie *and* its signature verifies, so a forger
without the secret cannot mint one. An empty secret throws a `web.WebError`
with status 500, because with `""` as the key anyone could mint a token.

A token is not bound to a client or session: any token the app minted is valid.
What keeps an attacker from planting their own token in a victim's browser is
the cookie's name. With Secure cookies (the default) it is **`__Host-csrf`**,
which a browser accepts only from an HTTPS origin, with `Path=/` and without
`Domain` - so neither a sibling subdomain nor a man in the middle on plaintext
HTTP can set it. Under `JENNIFER_WEB_INSECURE_COOKIES=1` the prefix is not
allowed, and the cookie is plain **`csrf`**: that mode is for plaintext-HTTP
development only. (Chrome and Firefox treat `http://localhost` as secure and
accept `__Host-` cookies there; Safari does not, so develop with
`JENNIFER_WEB_INSECURE_COOKIES=1` when you test in Safari over plain HTTP.)

| Call | Returns | |
| ---- | ------- | - |
| `web.csrfToken($ctx, secret)` | `string` | The token of the request's CSRF cookie when its signature verifies, else a new one, set in the `__Host-csrf` cookie (`csrf` in insecure dev mode). Put it in the form or an `X-CSRF-Token` header. Idempotent per request. |
| `web.csrfCheck($ctx, secret)` | `bool` | True when the request carries a valid token. |

`web.csrfToken` is **idempotent per request**: the token and its cookie are
minted on the first call and memoized for the rest of the request, so every call
returns the *same* token. A multi-form page can call `web.csrfToken` once per
form, including in a loop or in page chrome (a header sign-out button): all
forms carry one token bound to the one CSRF cookie, so all of them validate.
(The cookie holds a single value; a second, different token would replace it
and break every form already rendered.) A request that brings a valid CSRF cookie
gets that token back and no new cookie, so a form open in another tab stays
valid.

Mint the token in the GET handler that renders a form; guard the unsafe methods
with a middleware:

```jennifer
use os;

def const CSRF as string init os.getEnv("CSRF_SECRET");   # a stable secret

func showForm(ctx as web.Context) {
    def token as string init web.csrfToken($ctx, CSRF);
    web.html($ctx, 200, "<form method=post><input type=hidden name=csrf value=" + $token + ">...</form>");
}

func guardCsrf(ctx as web.Context) {
    def m as string init web.method($ctx);
    if ($m == "GET" or $m == "HEAD") {
        return true;                       # safe methods
    }
    if (web.csrfCheck($ctx, CSRF)) {
        return true;
    }
    web.text($ctx, 403, "CSRF check failed\n");
    return false;
}
$app = web.before($app, guardCsrf);
```

The submitted token is read from the `X-CSRF-Token` header (for JSON / fetch
clients) or the `csrf` form field (for HTML forms).

## CORS

`web.cors($app, opts) -> App` sets a cross-origin policy for the whole app.
When it is set, the serve loop adds the `Access-Control-*` headers to **every**
response and answers a preflight `OPTIONS` request with a `204` before routing,
so no handler repeats it.

```jennifer
def opts as web.CorsOptions;
$opts.allowOrigin = "*";
$opts.allowMethods = "GET, POST, PUT, DELETE, OPTIONS";
$opts.allowHeaders = "Content-Type, Authorization";
$app = web.cors($app, $opts);
```

`opts` is a `web.CorsOptions` - `allowOrigin` (`"*"` or a specific origin; `""`
leaves CORS off), `allowMethods`, `allowHeaders`, `allowCredentials` (bool), and
`maxAgeSec` (int, `0` omits it; a negative throws kind `web`, from
`web.cors` or, set on the App directly, from `web.serveOn` / `web.run`, as does a
control character in a value). A
zero-value struct is CORS off, so
`web.new()` starts with no policy.

## Caching

**Static files are already cached:** `web.serveFile` / `web.serveDir` ride Go's
file server (`httpd.serveFile` / `httpd.serveDir`), which sets `Last-Modified`
and answers `If-Modified-Since` (and `Range`) on its own. They add a
content-hash `ETag` when the server was opened with `httpd.Options{etag: true}`
(`httpd.listen` with options). **Plain cache headers** are a one-liner -
`web.setHeader($ctx, "Cache-Control", "max-age=3600")` - so there is no wrapper
for them.

For a **dynamic** response, `web.etag($ctx, tag) -> bool` handles the conditional
GET: it sets the `ETag` header and, if the request's `If-None-Match` matches,
answers `304 Not Modified` (`412 Precondition Failed` for a write such as a
`PUT`) and returns `true` so the handler stops before sending the body. `tag`
is your choice of validator - a content hash (via `hash`), a database row
version, an mtime - so `web` needs no hashing of its own.

```jennifer
func page(ctx as web.Context) {
    def body as string init render();
    def tag as string init hashOf($body); # your validator
    if (web.etag($ctx, $tag)) {
        return;                            # 304 sent; skip the body
    }
    web.text($ctx, 200, $body);
}
```

The match follows RFC 7232: `*` matches, the `If-None-Match` value is parsed as
a comma list, and a weak `W/` prefix is stripped before comparing (it wraps
`httpd.etag`).

### Compression

`web.sendGzip($ctx, status, body)` answers with the body gzip-compressed when the
client's `Accept-Encoding` accepts gzip (`gzip` or `*`, without `q=0`), otherwise
plain. It always adds `Accept-Encoding` to `Vary` (so caches don't cross the
wires), next to the CORS policy's `Origin`, and, when compressing,
`Content-Encoding: gzip`. Set the `Content-Type` yourself first. Worth it for
large text / JSON / HTML; skip it for already-compressed payloads (images,
archives).

```jennifer
use fs;
use json;
import "web.j" as web;

def report as json.Value init json.decode(fs.readString("report.json"));

func sendReport(ctx as web.Context) {
    web.setHeader($ctx, "Content-Type", "application/json");
    web.sendGzip($ctx, 200, json.encode($report));
}
```

## Serving

| Call | |
| ---- | - |
| `web.run($app, addr)` | Listen on `addr` and serve forever (blocks; interrupt to stop). |
| `web.serveOn($app, srv)` | Serve on an already-listening `httpd.Server` you hold - so you can shut it down (or serve from a `spawn`). Runs at most `httpd.maxInFlight(srv)` handlers at once, plus `httpd.maxStreams(srv)` that stream; further requests wait in the engine. Returns once the server is shut down; any other error of `httpd.accept` (`"cancelled"` in a cancelled task) is thrown. A request no worker can be started for is answered `503` and logged. |

`web.run` is the common path. Use `web.serveOn` when you want the server handle,
e.g. to shut down from another task, or to open the server with
`httpd.listen` and its optional `httpd.Options` (body cap, in-flight limit, respond
timeout):

```jennifer
use httpd;
use task;

def srv as httpd.Server init httpd.listen(":8080");
def worker as task of null init spawn { web.serveOn($app, $srv); };
# ... later ...
httpd.shutdown($srv);
task.wait($worker);
```

### Memory per request

`web.allocBudget($app, maxBytes)` gives every request an allocation budget: the
worker task that handles it calls `task.setAllocBudget(limit)` before routing,
so the middleware, the handler, the module code they call and the tasks they
spawn count the bytes they allocate against it (see
[the task library](../libraries/task.md#allocation-budget)). A request that
builds a value past the budget raises a catchable `Error{kind: "limit"}` in its
handler instead of running the process out of memory; one that escapes is
answered `500` and written to stderr, and every other request goes on.

```jennifer
$app = web.allocBudget($app, 64 * 1024 * 1024);   # 64 MiB per request
```

An `App.allocBudget` of 0 is no budget; a negative one, set on the struct
directly, makes `web.serveOn` / `web.run` throw kind `web` before serving.

The answer is `500`, not the `413` of a parser cap: the request may be small,
it is the server that declines to spend more on it, and retrying it trips again
(a `503` would invite clients and proxies to retry). The count is cumulative
(allocated, not live: building a string by `+` in a loop counts every
intermediate string), so size the budget from `task.allocatedBytes()` logged by a
representative request, with headroom.

### Slow handlers and the respond timeout

The `httpd` engine answers a request **`503`** itself when the handler has not
answered within the server's respond timeout (60 s by default; see
[the respond timeout](../libraries/httpd.md#the-respond-timeout)). A handler that
legitimately runs longer needs a server opened with a larger
`respondTimeoutMs`, served with `web.serveOn`:

```jennifer
use httpd;

def srv as httpd.Server init httpd.listen(":8080",
    httpd.Options{respondTimeoutMs: 5 * 60 * 1000});   # other fields 0: defaults
web.serveOn($app, $srv);
```

A handler that overruns anyway can no longer answer. `web.isOpen($ctx)` returns
`false` once the request has been answered, so a long handler can check it
before doing work whose reply has nowhere to go. If the handler still tries to
reply, `web` notes it in one stderr line (`the client already got 503, so its
reply was dropped`) instead of reporting a handler error, and does not call the
`onError` hook: nothing failed, the reply was too late. Any other error the
handler throws after the timeout is still a handler failure, reported on stderr
and to `onError` as usual.

| Call | |
| ---- | - |
| `web.isOpen($ctx)` | `bool`: `true` while a reply can still be sent; `false` once answered (by the handler, or by the server after the respond timeout). |

## Running with `jennifer serve`

`jennifer serve app.j` runs a web app; `--watch` restarts it whenever the
entry file changes - a Hugo-style edit / reload loop:

```sh
jennifer serve app.j            # run the app
jennifer serve app.j --watch    # reload on change
```

`--watch` is not web-specific: it re-runs *any* program on every change to the
entry file, so it doubles as an autorun / edit-and-rerun loop for plain
scripts too. See [the `serve` command](../technical/cli.md#the-serve-command).

## See also

- [`httpd`](../libraries/httpd.md) - the server engine `web` is built on.
- [`http`](http.md) - the HTTP client module (talk to other servers).
- [`json`](../libraries/json.md) - encode response bodies for `web.sendJson`.
- [`rest`](rest.md), [`session`](session.md), [`ratelimit`](ratelimit.md) -
  companions for a fuller serving stack.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [A production web API in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/web-api/) | the app, context and middleware beneath webapi |
| [A web app in Jennifer from scratch](https://academy.jennifer-lang.dev/talks/mplx/web-app/) | routes, middleware, forms, CSRF tokens and a clean stop |
| [Errors done right in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/errors/) | web.onError handing every caught error over as Error |
| [From PHP to Jennifer](https://academy.jennifer-lang.dev/talks/mplx/from-php/) | a long-running web server instead of a request per script |
| [Jennifer facing hostile input](https://academy.jennifer-lang.dev/talks/mplx/security/) | what the web module enforces at the request boundary |
| [Your own MCP server in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/mcp/) | Streamable HTTP endpoint with a bearer token |

## API reference

Every exported function, struct and constant of `web`, with its signature, generated
from the module's doc comments: [the `web` API reference](../api/web.md).
