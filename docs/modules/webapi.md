# `webapi` - a JSON-API conventions layer over `web`

Import with `import "webapi.j" as webapi;`. A layer over the bundled
[`web`](web.md) module with the pieces every JSON API otherwise re-implements: a uniform error envelope,
request validation (reusing [`validate`](validate.md)), versioned route mounting,
pluggable bearer auth and rate limiting, content negotiation, and pagination.
`web` stays the HTTP framework; `webapi` carries the JSON-API opinions, so an
application can take one without the other.

```jennifer
use json;
import "web.j" as web;
import "webapi.j" as webapi;
import "validate.j" as validate;

def app as web.App init web.new();
def api as webapi.Api init webapi.new();

# How a token is checked stays the application's business.
func verifyToken(token as string) {
    if ($token == "admin-token") {
        return webapi.Identity{ok: true, subject: "u-admin", display: "admin", scopes: ["publish"]};
    }
    def anonymous as webapi.Identity;
    return $anonymous;
}

func getDeck(ctx as web.Context) {
    webapi.sendJson($ctx, 200, json.set(json.map(), "/deck", web.param($ctx, "name")));
}

func publish(ctx as web.Context) {
    def form as map of string to string init webapi.validated($api, $ctx);
    webapi.sendJson($ctx, 201, json.set(json.map(), "/published", $form["tag"]));
}

$api = webapi.mount($api, 1, "/v1");
$api = webapi.alias($api, 1);
$api = webapi.authenticator($api, verifyToken);
$api = webapi.get($api, "/deck/:name", getDeck, webapi.public());
$api = webapi.post($api, "/publish", publish, webapi.Spec{
    summary: "publish a deck version",
    auth: webapi.Auth.Bearer, scopes: ["publish"],
    rules: {"tag": [validate.required(), validate.maxLen(16)]},
    rateLimit: 30, produces: webapi.Produces.Json
});

$app = webapi.attach($app, $api);
web.run($app, "127.0.0.1:8080");
```

Runnable: [`examples/modules/webapi_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/webapi_demo.j).

## The builder

`webapi.new()` returns a value-semantic `Api` you finish before the server runs;
every builder returns a fresh `Api`. Its `mounts`, `routes` and `table` fields
hold `webapi.Mount`, `webapi.RouteDef` and `webapi.RouteEntry` values the
builders keep up to date; read them if you need to, never build them.

| Call | Does |
| ---- | ---- |
| `webapi.mount(a, version, path)` | serve the routes under `path` (labelled `version`) |
| `webapi.alias(a, version)` | additionally serve `version` at the bare root |
| `webapi.deprecate(a, version, sunset)` | mark a version deprecated, with its sunset date (`Sunset` header) |
| `webapi.deprecatedSince(a, version, since)` | mark a version deprecated as of a date (`Deprecation` header) |
| `webapi.authenticator(a, fn)` | the token-verifier `func` value |
| `webapi.limiter(a, fn)` | the rate-limit `func` value (returns a `ratelimit.Result`) |
| `webapi.limitKey(a, fn)` | how an unauthenticated request is keyed for rate limiting (default: the client host, IPv6 by /64) |
| `webapi.get/post/put/patch/delete(a, pattern, handler, spec)` | register a route (`handler` a `func` value) with a `Spec`; a `:` or `*` segment without a name throws kind `webapi` |
| `webapi.feature(a, name)` | label the last route for the discovery document |
| `webapi.attach(app, a)` | register every route (once per mount) with the guard as its handler, holding the `Api` as it is now |
| `webapi.install(a, app, guard)` | deprecated (removed in 0.32.0): `attach` with an entry-program guard function; `jennifer fix` rewrites it |

`webapi.public()` returns a zero `Spec` - an unauthenticated JSON route with no
scopes, rules, or rate limit.

### The `Spec`

| Field | Type | |
| ----- | ---- | - |
| `summary` | `string` | a one-line description (used in discovery) |
| `auth` | `Auth` | `Auth.None` (public) or `Auth.Bearer` |
| `scopes` | `list of string` | the permissions the identity needs |
| `rules` | `map of string to list of validate.Rule` | request validation |
| `rateLimit` | `int` | requests per identity per window; 0 = none, a negative throws kind `webapi` at registration |
| `produces` | `Produces` | `Produces.Json`, `Html` or `Negotiate`: a description only, not enforced; the handler picks the body (`webapi.wants`, `webapi.negotiate`) |

An `Identity` (from the authenticator) has `ok` (false = rejected), `subject`
(a stable id), `display` and `scopes`.

`Auth` and `Produces` are enums, not strings, so a `match` on them is
exhaustiveness-checked and a typo is a compile error.

## The guard

Routes, the authenticator and the limiter are `func` values, called through
their home interpreter so they resolve their own imports and can build a
`webapi.Identity` across the module boundary. `attach` registers the guard as
every route's `web` handler, holding the `Api` as it is when `attach` runs:
build the `Api` completely first, as a later change does not reach it.

The guard runs after every `web.before` middleware (registered before or after
`attach`). Per request it matches the route, then, in this order:

1. sets `Deprecation` / `Sunset` for a deprecated version (see below);
2. authenticates (the authenticator runs once; `webapi.identity` reuses it);
3. rate-limits (`429`) - before any check that rejects, so every request counts;
4. answers a `Bearer` route without a token `401`;
5. checks `limit` / `offset` (`400`), the identity (`401`), the scopes (`403`)
   and the `rules` (`422`);
6. runs the route's handler.

A failure is answered with the error envelope. Limiting before the checks means
a flood of bad tokens or invalid bodies (say, at a login route) is limited like
any other traffic; the authenticator comes first only because the limit key
needs the identity.

A throw from the handler - or from the authenticator, limiter or key function -
is answered `500` with `{"error": "internal server error"}` (nothing of the
error itself is sent, nor the headers the handler set for its body, see
`web.resetForError`), unless the handler had already answered. The guard then
rethrows it, so `web` writes it to stderr and calls the `web.onError` hook
(`webapi.onError`) with it; the hook observes, it cannot change the response.
A `web.WebError` with a 4xx status (a body that cannot be read, `400`; one
past a body parser's cap, `413`) is a client fault: the guard rethrows it
unanswered, and `web` answers it with its status and does not log it.

Wired by hand as a `web.before` middleware (without `attach`), the guard only
checks: it answers and returns false on a failure, true otherwise, and a request
matching no API route passes through untouched.

The authenticator and limiter signatures:

```text
func verifyToken(token as string) -> webapi.Identity        # ok:false = reject
func countHit(key as string, limit as int) -> ratelimit.Result
```

## Rate limiting

A route with `Spec.rateLimit > 0` calls the limiter with a key and the route's
limit, for every request of the route (also those the guard then rejects).
Without a `limiter`, `rateLimit` has no effect. The
limiter returns a [`ratelimit.Result`](ratelimit.md); when it is not `allowed`, the guard answers `429` with `Retry-After` set from its `retryAfterSec`.
The usual limiter is `ratelimit.check` over a limiter built for the route's
limit:

```jennifer
import "ratelimit.j" as ratelimit;
import "kvstore.j" as kvstore;

def store as kvstore.Store init kvstore.inProcessStore();

func countHit(key as string, limit as int) {
    return ratelimit.check(ratelimit.slidingWindow($store, $limit, 60), $key);
}
```

The key is chosen in this order:

1. **The identity's subject**, as `subject:<subject>`, when the request is
   authenticated.
2. **The `limitKey` function's result**, as returned, when one is set. Do not
   let it start with `subject:`, which is a signed-in caller's bucket.
3. **The client host** otherwise, as `address:<host>`: `web.remoteHost`, never the `host:port`
   address (a client opens a new port per connection, which would give it a
   fresh bucket every time). An IPv6 client is keyed by its /64, since one host
   routinely holds a whole /64; an IPv4-mapped address counts as IPv4.

**Behind a reverse proxy** every request comes from the proxy, so the default
key puts all clients in one bucket. Supply a key function that reads the
forwarding header your proxy sets - and trust it only from the proxy, because
any client can send `X-Forwarded-For` and would otherwise pick its own bucket:

```jennifer
use strings;

func clientKey(ctx as web.Context) {
    if (web.remoteHost($ctx) == "10.0.0.5") {             # the proxy
        def fwd as list of string init strings.split(web.header($ctx, "X-Forwarded-For"), ",");
        return strings.trim($fwd[len($fwd) - 1]);         # the address the proxy saw
    }
    return web.remoteHost($ctx);
}

$api = webapi.limitKey($api, clientKey);
```

The `Spec` evaluation itself is a **pure** function you can test without a
server: `webapi.evaluate(spec, identity, data) -> Decision{proceed, status,
message, failures}`.

## Error envelopes

Every failure uses one shape, so a client parses one thing:

```json
{ "error": "no such deck" }
{ "error": "invalid request", "failures": [{ "field": "tag", "rule": "required", "message": "is required" }] }
```

| Call | Does |
| ---- | ---- |
| `webapi.fail(ctx, status, message)` | send the envelope at a status |
| `webapi.failFields(ctx, status, message, failures)` | with `validate.Failure` detail |
| `webapi.notFound(ctx, message)` | `404` |
| `webapi.denied(ctx, message)` | `403` |
| `webapi.unauthorized(ctx, message)` | `401` with a `WWW-Authenticate` header |
| `webapi.onError(app, fn)` | the `web.onError` hook: called with a handler's error after the guard has answered it `500` in the envelope |

## Request data

The guard validates a route's `rules` before the handler runs (a failure
short-circuits to `422`), so a handler never has to ask whether its input is
sane. Data is read from the query, then the body, and the first source holding
a field wins. The body is read by its `Content-Type`:

| Content-Type | Read |
| ---- | ---- |
| `application/json`, `application/*+json` | the top-level scalars (an empty body: none); an integer as its digits, also one outside the `int` range |
| `application/x-www-form-urlencoded` | the form fields |
| anything else (`multipart/form-data`, ...) | nothing; the handler reads it |

A body of the declared type that cannot be read is web's `400` (`413` past a
cap). Read checked fields
through `webapi.validated` only: a request can carry the same name in several
places (`?tag=ok` plus a long `tag` in the body), and `web.bodyJson` or
`web.form` would hand the handler the copy that was never checked.

A HEAD request is guarded by the spec of the GET route that web serves it with.

| Call | Does |
| ---- | ---- |
| `webapi.queryData(ctx, fields)` | named query parameters as a string map |
| `webapi.formData(ctx)` | the form body as a string map |
| `webapi.jsonData(ctx, fields)` | named top-level JSON fields, flattened to strings (a body not declared JSON: none) |
| `webapi.validated(a, ctx)` | inside a handler: the checked data for this request |
| `webapi.identity(a, ctx)` | inside a handler: the caller the guard authenticated (no second authenticator call) |

A nested or array-valued body is the handler's own business, read with
`web.bodyJson`.

## Negotiation, pagination, discovery

| Call | Does |
| ---- | ---- |
| `webapi.wants(ctx)` | `"json"` or `"html"` from `Accept` (JSON on a tie or no match) |
| `webapi.negotiate(ctx, offered)` | the best of the `offered` media types for `Accept`, or `""` when none is acceptable |
| `webapi.sendJson(ctx, status, value)` | send a `json.Value` |
| `webapi.page(ctx, defaultLimit, maxLimit)` | parse `offset`/`limit` -> `Page`, `limit` lowered to `maxLimit` |
| `webapi.sendPage(ctx, items, page, total)` | a `{items, offset, limit, total}` response |
| `webapi.discovery(a, registry, specVersion)` | a discovery `json.Value` derived from the route table |

`negotiate` follows RFC 9110: each offered type takes the `q` of the most
specific matching range (`text/html` over `text/*` over `*/*`, default `q=1`),
`q=0` excludes a type, the highest positive `q` wins, and a tie goes to the type
listed first. A range whose `q` is not an RFC 9110 qvalue (0 to 1 with at most
three decimals, so not `q=2`, `q=-1`, `q=0.1234` or `q=bogus`) is ignored, as is
a range without a `/`. Only the first 64 ranges are read, and the first 16
`;` pieces of each. An absent `Accept` header picks the first offered type. So
`Accept: application/json, text/html;q=0.1` gets JSON from `wants`, and a
browser's `text/html,...,*/*;q=0.8` gets HTML. Answer `406` yourself when
`negotiate` returns `""` and the handler cannot fall back.

`page` lowers `limit` to `maxLimit` so a client cannot ask for the whole table;
an absent `limit` is `defaultLimit`, an absent `offset` 0. `limit` and `offset`
are webapi's paging parameters, so `guard` checks them on every API route: a
value that is not a whole number of at most 18 digits (`abc`, `-1`, `+5`, a
20-digit number) or a `limit` of 0 is answered with a `400` envelope listing
the bad fields (`{"error": "invalid paging parameters", "failures": [...]}`)
before the handler runs, instead of becoming the default. On a route the guard
does not cover, `page` throws `Error{kind: "webapi"}` for such a value.
`discovery` builds its `apis[]` and `features[]` from what is actually
registered, so the advertised surface cannot drift from the routes that exist.

## Deprecated versions

```jennifer
$api = webapi.mount($api, 1, "/v1");
$api = webapi.deprecatedSince($api, 1, "2026-01-01");
$api = webapi.deprecate($api, 1, "2027-06-30");
```

Both mark the mounts of the version that exist when they are called, so call
them after `mount` / `alias`; a version with no mount yet throws `"webapi"`. Every response of a route served under a mount of
that version (the bare-root alias included) then carries

```text
Deprecation: @1767225600
Sunset: Wed, 30 Jun 2027 00:00:00 GMT
```

`Deprecation` is RFC 9745's structured-field date (a future date announces a
coming deprecation), `Sunset` RFC 8594's HTTP-date; each is sent only when its
date is set. A date is `YYYY-MM-DD` (midnight UTC) or an RFC 3339 timestamp;
anything else, or a sunset before the deprecation date, throws
`Error{kind: "webapi"}` while the `Api` is built. The discovery document lists
the version as `deprecated` with its `deprecatedSince` and `sunset`.

## Placement

- Depends on `web`, `validate`, `ratelimit`, `ipnet`, `json`, `strings`,
  `lists`, `maps`, `convert`, `regex`, `time`, `httpd` - all bundled, so no new
  external dependency.
- Needs the default `jennifer` binary (`web` needs `net`); it carries
  `# pragma-jennifer-capability: net` and is unavailable under `jennifer-tiny`.

See also: [`web`](web.md), [`validate`](validate.md), [`json`](../libraries/json.md).

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [A production web API in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/web-api/) | versioned routes, one error envelope, paging and schema contracts |

## API reference

Every exported function, struct and constant of `webapi`, with its signature, generated
from the module's doc comments: [the `webapi` API reference](../api/webapi.md).
