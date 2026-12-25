# `rest` - an ergonomic REST client

Import with `import "rest.j" as rest;`. A REST convenience layer over the
[`http`](http.md) client and [`json`](../libraries/json.md): hold a
value-semantic `Client` (base URL + default headers) and call JSON-aware verbs.
It is **pure composition** - base-URL joining, query strings, `Content-Type`,
and auth headers are string / map work; the transport (verbs, TLS, framing) is
`http`'s and the bodies are `json`'s. Because it builds on `http` (which uses
`net`), this module needs the default **`jennifer`** binary.

> **On `jennifer-tiny`:** "needs the default `jennifer` binary" refers to the
> **stock** tiny build, which ships without a network driver - not a TinyGo
> limitation. A `jennifer-tiny` rebuilt with a network stack runs this module
> too; see the
> [note on `net` and TinyGo](../technical/tinygo.md#net-on-tinygo-is-a-build-choice-not-a-hard-limit).

```jennifer
import "rest.j" as rest;
use io;
use json;

def api as rest.Client init rest.withHeader(rest.client("https://api.example.com"),
    "Authorization", rest.bearer("my-token"));

def user as json.Value init rest.getJson($api, "/users/1", {});
def created as rest.Response init rest.postJson($api, "/users",
    json.decode('{"name":"ada"}'));
io.printf("created -> %d\n", $created.status);
```

Runnable: [`examples/modules/rest_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/rest_demo.j).

## Surface

The `Client` is value-semantic: pass it to each call, auth lives in its
`headers`. Every verb returns a `rest.Response` (`status`, lowercased `headers`,
`body`), except the `*Json` reads which decode the body to a `json.Value`.

| Call / type                                   | Notes                                                            |
| --------------------------------------------- | ---------------------------------------------------------------- |
| `rest.Client`                                 | `baseUrl`, default `headers`, an `http.Options` request policy (`options`) applied to every request, and `allowInsecureHttp` (see [Cleartext credentials](#cleartext-credentials)). |
| `rest.Response`                               | `status`, `headers`, `body`.                                     |
| `rest.client(baseUrl)`                        | Build a client: no default headers, full TLS verification.       |
| `rest.get(c, path, query)`                    | GET; `query` is a `map of string to string` ({} for none).       |
| `rest.delete(c, path, query)`                 | DELETE.                                                          |
| `rest.post(c, path, contentType, body)`       | POST with a raw body.                                            |
| `rest.put(c, path, contentType, body)`        | PUT with a raw body.                                             |
| `rest.patch(c, path, contentType, body)`      | PATCH with a raw body.                                           |
| `rest.getJson(c, path, query)`                | GET, decode the body -> `json.Value`.                            |
| `rest.postJson(c, path, body)`                | POST a `json.Value` (encodes, sets `Content-Type`); -> `Response`. |
| `rest.putJson(c, path, body)`                 | PUT a `json.Value`.                                              |
| `rest.patchJson(c, path, body)`               | PATCH a `json.Value`.                                            |
| `rest.bearer(token)`                          | An `Authorization` value: `Bearer <token>`.                      |
| `rest.basic(user, pass)`                      | An `Authorization` value: `Basic <base64(user:pass)>`. A `:` in `user` throws kind `"rest"`. |
| `rest.withHeader(c, name, value)`             | A copy of the client with one default header set, replacing one of that name in any case. |
| `rest.withCA(c, pem)`                         | A copy trusting a private-CA / self-signed PEM cert (`bytes`) for `https://`. The safer TLS opt-out: the server is still authenticated. |
| `rest.withSkipVerify(c)`                      | A copy that skips TLS certificate verification (accepts any cert). Disables authentication - trusted-LAN endpoints only; prefer `withCA`. |
| `rest.withTimeout(c, timeoutMs)`              | A copy with a per-request idle timeout (ms; 0 = 30s default).     |
| `rest.withRedirects(c, maxRedirects)`         | A copy that follows up to `maxRedirects` 3xx (0 = none). Inherits `http.send`'s rules. |
| `rest.withRetries(c, maxRetries)`             | A copy that retries a 429 / 5xx up to `maxRetries` with backoff.  |
| `rest.withBackoff(c, backoffMs)`              | A copy with a base retry backoff (ms; 0 = 250ms default).         |
| `rest.paginate(c, path, query, maxPages)`     | Walk a **Link-header** collection (`rel="next"`); returns `list of json.Value` (one per page). |
| `rest.paginateCursor(c, path, query, cursorPointer, cursorParam, maxPages)` | Walk a **cursor** collection: read the next cursor at `cursorPointer`, resend it as `cursorParam`; returns `list of json.Value`. |

## URLs, queries, and auth

- **Base-URL joining** puts exactly one slash between `baseUrl` and `path`, so
  `"https://api"` + `"/users"` and `"https://api/"` + `"users"` both give
  `https://api/users`. A base URL with a query or a fragment is refused (kind
  `"rest"`): send a key such as `?key=K` in each call's query map.
- **Path values are not escaped.** A path is sent as given, so a value spliced
  into it from untrusted input can add segments, a query or a fragment
  (`"/users/" + "../admin?x="`). Percent-encode each such segment with
  `uri.encode` (from [`uri`](uri.md)): `"/users/" + uri.encode($id)`. A whole
  path that is an absolute `http(s)://` URL is requested as is, with the client's
  headers - never pass an untrusted string as the entire path.
- **Query strings** are built from a `map of string to string` and
  form-encoded by `uri.buildQuery` (`{"q": "a b&c"}` -> `?q=a+b%26c`: a space
  becomes `+`). A path that already has a query is continued with `&`
  (`"/x?a=1"` + `{"b": "2"}` -> `/x?a=1&b=2`); its fragment is dropped.
- **Auth** is a header: set `Client.headers["Authorization"]` to `rest.bearer(token)`
  or `rest.basic(user, pass)` when building the client, or add it later with
  `rest.withHeader`. Basic base64-encodes `user:pass` through `encoding`.

### Cleartext credentials

A call whose client headers hold `Authorization`, `Proxy-Authorization` or
`Cookie` is refused before it is sent (`HttpError`, kind `"rest"`, status 0) when
its URL is plain `http://` to a host other than loopback (`127.0.0.0/8`,
`[::1]`, `localhost`). For a trusted network, set the client's field:

```jennifer
import "rest.j" as rest;
def api as rest.Client init rest.withHeader(rest.client("http://192.168.1.10"),
    "Authorization", rest.basic("admin", "secret"));
$api.allowInsecureHttp = true;
```

A key in another header (`X-API-Key`) or in the query is not recognised as a
credential.

## TLS (self-signed / private CA)

Every `https://` request full-verifies the server certificate by default. A LAN
appliance (Proxmox, Synology, an internal service) usually ships a self-signed
cert, which that default rejects. Two per-client opt-outs, both returning a copy:

- **`rest.withCA(client, pem)`** trusts a specific PEM certificate (`bytes`, e.g.
  from `fs.readBytes`) instead of the system roots. **Preferred** - the
  server is still authenticated, just against the appliance's own CA. Both
  set `options.tlsOptions` (a `net.TLSOptions`).
- **`rest.withSkipVerify(client)`** accepts *any* certificate. This disables server
  authentication and exposes the connection to a man-in-the-middle; use it only
  for a trusted LAN endpoint you cannot give a proper CA.

```jennifer
use fs;
import "rest.j" as rest;
def ca as bytes init fs.readBytes("appliance-ca.pem");
def api as rest.Client init rest.withCA(rest.client("https://192.168.1.10"), $ca);
# or, last resort on a trusted LAN:
def loose as rest.Client init rest.withSkipVerify(rest.client("https://192.168.1.10"));
```

## Request policy (redirects, retries, timeout)

A `Client` carries an `http.Options` request policy applied to every call,
configured by copy-returning builders (like `withHeader`):

```jennifer
import "rest.j" as rest;
def api as rest.Client init rest.withRetries(
    rest.withRedirects(rest.withTimeout(rest.client("https://api.example.com"), 5000), 5), 3);
```

`withRedirects` inherits `http.send`'s method rules (`0` returns the 3xx).
`withRetries` backs off exponentially from the `withBackoff` base (doubled each
attempt, capped at 30 s) and honours a numeric `Retry-After`.

A field without a builder is set on the client directly, with no `http` import
needed (`$c.options.allowInsecureCrossOriginRedirect = true;`); naming the type
`http.Options` itself does need `import "http.j" as http;`.

## Pagination

Two walkers fetch every page of a collection and return the list of decoded page
bodies (`list of json.Value`), each capped by `maxPages`:

```jennifer
import "rest.j" as rest;
use json;
def api as rest.Client init rest.client("https://api.example.com");

# Link-header (GitHub / GitLab): follows Link: <url>; rel="next"
def pages as list of json.Value init rest.paginate($api, "/repos/x/y/issues", {"state": "open"}, 20);

# cursor: reads the next cursor from the body, resends it as a query param
def all as list of json.Value init rest.paginateCursor($api, "/v2/records", {}, "/meta/next_cursor", "cursor", 50);
```

`paginate` follows each response's `Link` header until there is no `rel="next"`.
The header is parsed whole (RFC 8288): a comma inside `<...>` or a quoted
parameter does not split it, `rel` may list several types (`rel="prev next"`),
relation types compare case-insensitively, and a relative target resolves
against the page's URL. A next link to another origin (scheme, host or port)
throws instead of ending the walk early with part of the collection: following
it would send the client's headers, its credentials among them, to a host the
server named. Set `allowInsecureCrossOriginRedirect` on the client's options
to follow it anyway. A `Link` header that does not parse throws as well.
`paginateCursor` reads the cursor at a JSON Pointer (string or integer) and stops
when it is absent, null, or empty. Both throw a `rest.HttpError` on a non-2xx page.

## Errors

A non-2xx status is a value, not an error: a 404 or 500 comes back as a
normal `Response` with that `status` for you to branch on. `getJson` and the
pagination walkers need a JSON body, so they throw on a non-2xx: a
`rest.HttpError`, kind `"rest"`, with the response as fields. Every error of
kind `"rest"` is one, so the fields are safe to read once the kind matches. A
`Response` holds text, so every verb throws it for a non-2xx whose body is not
UTF-8; a 2xx with such a body is an [`http.HttpError`](http.md#errors), which
carries the bytes:

| Field | Meaning |
|---|---|
| `kind` | always `"rest"` |
| `message` | `<function>: HTTP <status>: <body>`; for a `Link` header `paginate` cannot follow, `rest.paginate: <reason>` (the page's status, a 2xx); for a request refused before it is sent, `rest: <reason>`; for a non-2xx whose body is not UTF-8, `rest: HTTP <status>: the body is not UTF-8` |
| `status` | the HTTP status, 0 for a refused request |
| `headers` | the response headers, keys lowercased (`retry-after`, ...) |
| `body` | the response body, `""` when it is not UTF-8 |

```jennifer
use io;
use json;
import "rest.j" as rest;
def api as rest.Client init rest.client("https://api.example.com");
try {
    def user as json.Value init rest.getJson($api, "/users/1", {});
} catch (e) {
    if ($e.kind == "rest" and $e.status == 404) {
        io.printf("no such user\n");
    } else {
        throw $e;
    }
}
```

A 2xx body that is not valid JSON throws the `json` library's error; guard with
`get` + a status check when a server may answer non-JSON.

## Out of scope

- **No stateful keep-alive session.** A `Client` is a value threaded per call;
  connection reuse across calls lives on the `http` side
  (`http.connect` / `exchange`). `rest` inherits per-request policy (redirects,
  retries, timeout) and per-redirect-chain cookies from `http.send`, but keeps no
  cookies across separate `rest` calls.

## See also

- [http.md](http.md) - the client `rest` composes over.
- [json.md](../libraries/json.md) - the `json.Value` request / response bodies.
- [modules/index.md](index.md) - the module catalog and import rules.

## API reference

Every exported function, struct and constant of `rest`, with its signature, generated
from the module's doc comments: [the `rest` API reference](../api/rest.md).
