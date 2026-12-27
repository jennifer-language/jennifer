# Jennifer - Roadmap

Where Jennifer is going: the planned releases up to 1.0.0, what 1.0.0
requires, and the work that follows it: governance and contribution policy
(M34) and the platforms (M35). What has shipped, up to 0.31.0 (M32), is in
[milestones](milestones.md), ideas beyond 1.0.0 in the
[horizon](horizon.md), and deck ideas in Deckyard's
[IDEAS.md](https://github.com/deckyard/.github/blob/main/IDEAS.md).

Each milestone from M28 on is one release. Its entries are numbered `Mx.y`;
numbers are stable IDs, never reused, and an entry moved to another release
gets a new number and keeps `(was Mx.y)`. Each entry starts with **Planned**
or **Done**; an entry done during a cycle stays here, marked **Done**, until its
release is tagged and the section moves to [milestones](milestones.md).

| Milestone | Release | What |
|---|---|---|
| [M33](#m33---0320) | 0.32.0 | generic functions and typed variadics, a SQL `kvstore` backend, in-memory `web` requests for tests, streaming and WebSocket in `web`, a `diff` module, `orm` locks / expressions / composite keys, auto-escaping `tengine`, `sql` pool options, more formats in `compress` (CCITT Group 4, PackBits, bzip2, zstd, brotli, lz4, snappy), an RSA key exchange opt-in for old TLS devices, single-file executables |
| [1.0.0](#requirements-for-100-stable) | 1.0.0 | the requirements for a stable release, the licence terms included |
| [M34](#m34---project-governance-licensing-and-contribution-policy-was-m33) | after 1.0.0, or before the first outside contribution | governance, CLA vs. DCO, contribution policy |
| [M35](#m35---multiplatform-promote-macos--windows-to-supported-was-m34) | after 1.0.0 | macOS and Windows promoted to supported platforms |

---

## M33 - 0.32.0

What a built-in can do and a user function cannot: take a type parameter
(`lists.sort` over any element type) and a variable number of arguments
(`path.join`). Both change the function signature M32.3, M32.4 and M32.13
reshape in 0.31.0, so they follow it closely, before the 1.0.0 freeze. The
release also removes what 0.31.0 deprecated (M33.21, done). A SQL backend for `kvstore` (M33.3) builds on
M32.4's closures; in-memory `web` requests for tests (M33.4) are a smaller
library addition. From user feedback: streaming responses and a WebSocket
server in `web` (M33.6, M33.7) on an `httpd` that can stream and upgrade a
connection (M33.5). A bundled `diff` with a three-way merge (M33.8), and two
gaps in bundled modules: row locks, column expressions and composite keys in
`orm` (M33.9), and an auto-escaping HTML mode in `tengine` (M33.10). Three small additions for
signed and encrypted objects, which the `jose` and `cose` deck ideas need:
ECDH on the NIST curves in `crypto.agree` (M33.11), any CBOR tag in `cbor`
(M33.12), and JWK thumbprints in `jwt` (M33.13). From user feedback: the
`sql` connection pool's limits as options (M33.14). For a Docker daemon on
its socket or behind `ssh`: a child process's standard streams as a
connection in `os.spawn` (M33.16), and `http` over a Unix socket or a
connection the caller opened (M33.17). Moved from 0.31.0: single-file
executables on a runtime-only build, `jennifer-rt` (M33.22), optionally
compressed with UPX (M33.23). From user feedback: reading CCITT Group 4, the
1-bit images of scanners, fax and TIFF, and PackBits in `compress` (M33.24);
beside them bzip2 (M33.25), zstd (M33.26), brotli (M33.27), and lz4 and snappy
(M33.28), all for reading and none with a new dependency. For devices with old
TLS: RSA key exchange as an opt-in in `net.TLSOptions` (M33.29). `resque` reads
and writes php-resque's jobs beside Ruby's (M33.30). Mutual TLS: a client
certificate in `net.TLSOptions` and `sql` (M33.31), and an `httpd` server that
asks for one (M33.32).

#### M33.1 - generic functions (was DRAFT#33)

**Planned.** Every parameter names one concrete type, so an algorithm over
"a list of things that can be ordered" is written once per element type:
Rosetta Code's `Sorting algorithms/Quicksort` in `jennifer-language/rosetta`
sorts `list of int` only, and the bundled `ringbuffer` stores strings and
tells callers to serialize anything else.

```text
func quicksort[T ordered](xs as list of T) as list of T {
    if (len($xs) <= 1) {
        return $xs;
    }
    def pivot as T init $xs[len($xs) // 2];
    ...
}

def words as list of string init quicksort(["pear", "apple", "fig"]);
def nums as list of int init quicksort([3, 1, 2]);
```

- **Bound per call.** The first argument whose parameter type mentions `T`
  fixes it; every other occurrence must match exactly (no int / float
  promotion across a binding). A call where nothing binds `T` (only an
  empty `[]`) names it: `quicksort[int]([])`; naming it where an argument
  already binds it is refused, so a call has one spelling. A declared return
  type (M30.21) may use `T` and is checked at each `return`.
- **Not `any`.** The rejected top type (rejected.md, "A language `any` /
  top type") lets one variable hold different types. A type parameter is one
  concrete type per call: `list of T` stays homogeneous, `def x as T` holds
  only that type.
- **A closed set of constraints**, from the operators, since there are no
  methods to hang interfaces on: none (store, copy, pass, return, and `len`
  / iterate / index for `list of T`), `ordered` (`<` `<=` `>` `>=`: `int`,
  `float`, `string`), `number` (arithmetic: `int`, `float`). The body is
  checked against the constraint at load: `<` on an unconstrained `T` is a
  load-time error naming the constraint it needs.
- **The interpreter** checks parameter types at each call already; binding
  `T` is one more step there, and `def x as T` / `list of T` in the body
  resolve through the call frame. Across a module boundary `T` binds to the
  caller's type, a consumer's struct keeping its `alias.Struct` identity.
- **What it buys:** one quicksort, merge sort or binary search for every
  ordered type, a `max` / `clamp` / `sum` over `int` and `float`, modules
  holding any element type, and with closures (M32.4) generic higher-order
  helpers (`compose`, `memoize`); `args.dispatch[T]` gets a return type
  (horizon.md, "A return type for `args.dispatch`").
- **No shadowing (stance 6):** a type parameter may not reuse the name of a
  type in scope (a struct, an enum, a library type) or of another type
  parameter.
- **A design-decisions record.** Binding `T` from the arguments is
  inference, which reads against stance 2 (explicit over implicit); the
  entry ships with a record in design-decisions.md: one concrete type per
  call, fixed where the call is written, checked like any argument.
- **Generic structs and enums** (`def struct Stack[T]`, used as
  `Stack of int`) are a follow-on entry: functions first.

Settle in the entry: the spelling (`func f[T ordered](...)` against
`func f(...) for T ordered`); whether `==` / `!=` need a constraint (every
value kind must compare); map keys of type `T`; a generic function as a
`func` value (instantiated where it is bound, or at each call through the
value) and how a function type writes it, with M32.3's signatures;
`lint`, `jennifer fmt`, `libsig` and docblocks (`@param xs {list of T}`).

- **Tests:** binding per call and its mismatch errors; each constraint's
  load-time refusal; a return type over `T`; a consumer's struct across a
  module boundary; the explicit `f[int]([])`; a generic quicksort in
  `rosetta`.

**Requires:** M32.3. Composes with M32.4 and M33.2.

#### M33.2 - variadic user functions (was DRAFT#32)

**Planned.** Built-ins take a variable number of arguments (`path.join`,
`meta.call`); a user function takes a list
instead (`sum([1, 2, 3])`). The homogeneous form fits the language as it is:

- **`...xs as list of T`, last parameter.** The remaining arguments are
  collected into a `list of T` (zero or more); in the body it is an
  ordinary list, so value semantics, borrowing and the frame pool are
  unchanged. Each argument is checked against `T` at the call site; lint
  L109 knows variadic counts from `libsig` already.
- **Spread:** `sum(...$xs)` passes an existing list.
- **When a function is variadic (stances 1 and 8):** the values are written
  out at the call site (`path.join(a, b, c)`, `maxOf(x, y)`); data that
  already lives in a list is a `list of T` parameter. A library offers one
  of the two for an operation, never both; the rule goes into
  conventions.md.
- **One trailing special parameter.** A function ends in either an optional
  options struct (M32.13) or a variadic, never both: either one makes the
  call's last arguments positional by count, and together a call cannot say
  which it filled.
- **With generics** (M33.1), `func maxOf[T ordered](first as T, ...rest as
  list of T) as T` covers what most variadic built-ins do.
- **Mixed types stay out.** A `printf`-like API needs arguments of
  different types, which runs into the rejected `any`; that is
  `DRAFT#37` in horizon.md.

Settle in the entry: how a function type and `meta.call` pass a variadic,
and the cross-module rebuild cost of a list of a module's own structs.

- **Tests:** zero, one and many arguments; a wrong element type at the call
  site and by L109; spread, and spread of a wrong element type; a variadic
  after required parameters; refused next to `opts?`.

**Requires:** none. Composes with M33.1.

#### M33.3 - `kvstore.sqlStore`: sessions and rate limits on SQL

**Planned.** `kvstore` has two local backends (`inProcessStore`, `fileStore`)
and two distributed ones (`memcache.kvStore`, `redis.kvStore`); an app whose
only server is a database (PostgreSQL or MySQL) must
run memcached or Redis beside it for `session` and `ratelimit` to share state
across processes. An app is not meant to add a backend itself:
`kvstore.Backend` is documented as built by `memcache` / `redis` only ("Not
built by hand"), though it and `remoteStore(Backend)` are exported, and it
carries a `conn as net.Conn`, which an `sql` connection is not.

- **`sqlStore(conn, driver, table) -> Store`**, `[full]`, over an open
  `sql.Connection`, its driver (`"postgres"` placeholders `$1`, `"mysql"`
  `?`) and a table the caller names. A `sql.Connection` does not report its
  driver; an `sql.driver(conn)` accessor would drop the argument.
- **`sqlSchema(driver, table) -> list of string`**: the DDL (`key` primary
  key, `value` text, `expires_at` nullable, a counter column for
  `incrWindow`), for the app's own `sqlmigrate` migration; `sqlStore` creates
  nothing.
- **The verbs as the other backends have them.** `get` treats an expired row
  as absent; `set` / `touch` are upserts (`ON CONFLICT ... DO UPDATE`,
  `ON DUPLICATE KEY UPDATE`); `incrWindow` is one atomic upsert that starts
  the window when the row is absent or expired, so a fixed-window counter
  holds across processes as on memcached. Expired rows are deleted lazily,
  a bounded batch per write, plus `sqlPurge(store)` for a periodic job.
- **How the backend plugs in.** With closures (M32.4) a `Backend`'s verbs can
  capture their own connection, so `conn` / `timeoutMs` need not be fields;
  either `Backend` becomes a struct of verbs that any module may build (and
  `memcache` / `redis` move to captures), or `Store` gains an `Sql` variant.
  The first also lets an app write a backend of its own.

Settle in the entry: the variant against a buildable `Backend`, and whether
`kvstore` (which loads on `jennifer-tiny` today, naming only `net.Conn`) can
name `sql.Connection` there or the SQL backend lives in a module of its own;
the value column type for binary-safe session data; whether `sqlStore` takes
a `sql.Tx`.

- **Tests:** every verb against PostgreSQL and MySQL (CI service containers),
  expiry and lazy purge, concurrent `incrWindow` from several tasks giving
  exact counts, `session` and `ratelimit` run unchanged over the store.

**Requires:** M32.4 for the buildable `Backend`.

#### M33.4 - `web`: a request in memory, for tests

**Planned.** A `web` app's end-to-end tests must start a server on a
loopback port and talk to it with the `http` client: `web` dispatches only
an `httpd.Request` that a real connection produced, and a test cannot build
a `web.Context`. Every web app's suite pays for that with ports, timing and
the `net` capability.

- **`web.handle(app, TestRequest{method, path, query, headers, body,
  remoteAddr}) -> TestResponse{status, headers, body}`** runs the app's
  routing, `before` middleware, handler, `notFound` and `onError` exactly as
  `serveOn` does, on one request built in the test, with no socket. The
  response is what a client would receive (redirects not followed, cookies
  in `headers`).
- **Below it:** `httpd` grows a request bound to no connection
  (`httpd.memoryRequest(...)`) whose `respond` / `setHeader` / `serveFile`
  record into a value instead of writing, so `web` needs no second code path
  and `webapi.attach` is covered too.
- **Handlers run as in production:** on a worker where assigning a global
  throws, so a test sees what `serveOn` would.
- **Not a fake client:** the listener's TLS, timeouts and body caps are not
  exercised; tests of those keep a real socket.

Settle in the entry: the struct names; the default `remoteAddr` (code that
trusts proxies by address reads it); streaming replies (`sendGzip`, a large
`serveFile`) recorded whole or refused.

- **Tests:** every reply helper (`text html sendJson redirect respond
  serveFile serveDir sendGzip`) through `handle` and through a socket, giving
  the same status, headers and body; a middleware short-circuit; a handler
  throw turned into a 500; cookies and CSRF across two `handle` calls; the
  Go suites that start a server only to reach a handler
  (`cmd/jennifer/web_test.go`, `webapi_test.go`) moved onto it.

**Requires:** none. Composes with M32.16 (`web` routing).

#### M33.5 - `httpd`: streaming responses and connection upgrade

**Planned.** `httpd` answers each request with one complete body
(`respond`), so a server cannot send a response in parts (server-sent
events, a large download, long polling) or take over the connection for
another protocol (WebSocket). The `sse` docs tell a server holding a stream
open to "write the response itself over `net`". M33.6 and M33.7 build on
this entry.

- **Streaming:** `httpd.respondStream(req, status, headers) -> Stream`,
  then `write(stream, data)`, `flush(stream)` and `close(stream)`: chunked
  transfer on HTTP/1.1, DATA frames on HTTP/2. A stream has the settings
  `net` streams have (conventions.md, the wait shapes): a deadline bounding
  the whole stream and an idle timeout bounding a stall, `0` none;
  `writeTimeoutMs` keeps bounding the response head only. A client gone
  mid-stream throws `"closed"`, and control-flow.md's "Error kinds" gains
  that write side (today it names a peer closing mid-read).
- **Upgrade:** `httpd.upgrade(req, status, headers) -> net.Conn` writes the
  response head (`101 Switching Protocols`) and hands the HTTP/1.1
  connection to the program; HTTP/2 refuses it (`"runtime"`). The
  connection leaves the server's in-flight count and its timeouts, so the
  program owns it.
- **Limits:** an upgraded or streaming connection counts against a separate
  cap, `Options.maxStreams`, with the caps' rules (`0` the default, a
  negative value throws, `math.MAX_INT` none), so long-lived connections
  cannot use up the request slots.
- **Tests:** chunked output read by `http` and by a raw socket; a client
  closing mid-stream; an upgrade exchanging bytes both ways; HTTP/2 refusing
  the upgrade; the stream cap.

**Requires:** none.

#### M33.6 - `web`: streaming responses

**Planned.** User feedback: "server side response needs a streaming
response in `web`". With M33.5, a `web` handler can write its response in
parts.

- **`web.stream(ctx, status, contentType) -> web.ResponseStream`**, `write`,
  `flush`, `close`: headers set on the context (`setHeader`, cookies, CORS)
  go out with the head; `ctx` cannot `respond` afterwards.
- **Server-sent events:** `web.events(ctx) -> web.ResponseStream` sets
  `text/event-stream` and no caching, so a handler writes `sse.format`
  events; the `sse` "Serving" section shows it instead of raw `net`.
- **Lifecycle:** the respond timeout ends when the head is sent; a stream
  ends when the handler returns (closed for it) or the client leaves
  (`"closed"` from `write`, which `web` does not log as an error).
- **Name:** `ResponseStream`, not `Stream`: `http.Stream` and `sse.Stream`
  are read from, this one is written to.
- **Budget:** `web.allocBudget` keeps applying to a streaming handler, as to
  any other.
- **Tests:** a handler streaming numbered chunks read with
  `http.openStream` / `readStream`; an
  SSE handler read by `sse`; a client leaving mid-stream.

**Requires:** M33.5.

#### M33.7 - `web`: WebSocket server

**Planned.** User feedback: "Jennifer has a WebSocket client but no server
side in `web`". The `websocket` module connects to a server; nothing
accepts a connection.

```jennifer
$app = web.websocket($app, "/chat", func(ws as websocket.Conn) {
    def msg as websocket.Message init websocket.receive($ws);
    websocket.send($ws, "echo: " + $msg.text);
});
```

- **`web.websocket(app, pattern, handler)`** registers a route that checks
  the handshake (`Upgrade`, `Sec-WebSocket-Key`, version 13), answers `101`
  with `Sec-WebSocket-Accept`, and calls the handler with a `websocket.Conn`
  over the upgraded connection (M33.5).
- **Same origin by default.** A cross-origin handshake is refused `403`
  unless its `Origin` is in the route's allowlist; accepting any origin is
  an explicit `allowInsecureAnyOrigin` (conventions.md: an option that
  weakens security says so). Without the check, any page a logged-in user
  visits could open a connection with their cookies (cross-site WebSocket
  hijacking).
- **One `Conn` for both sides:** the `websocket` module's frame code gains
  the server role (frames unmasked on send, masked ones required on
  receive), so `send`, `receive`, `ping` and `close` are the client's
  functions. The module gains what a server needs and the client lacks
  today: a close code and reason (`close(conn, code, reason)`, the peer's in
  its `"close"` message), `pong`, and `Options.maxMessageBytes` (a fixed
  64 MiB now; with the caps' rules). The receive timeout applies as for a
  client.
- **Subprotocols:** the route names the ones it accepts; the first the
  client offers is chosen.
- **Tests:** the `websocket` client against the server route (text, binary,
  fragmented frames, ping / pong, close codes); an unmasked client frame and
  an oversized message refused; a handshake with a bad key answered 400; a
  cross-origin handshake refused by default and accepted from the
  allowlist.

**Requires:** M33.5.

#### M33.8 - `diff`: line and word diff, unified output, three-way merge

**Planned.** Nothing bundled compares two texts. An app that shows what
changed between two versions (a wiki's history, a config tool, a test
reporting a mismatch) or merges two edits of one text writes its own Myers
diff, and a three-way merge on top of it is easy to get subtly wrong.

- **`diff.lines(a, b, Options?) -> list of Edit`** over two `list of string`
  (the lines, as `strings.split` gives them): `Edit{kind ("equal" "insert"
  "delete"), aStart, aEnd, bStart, bEnd}`, minimal (Myers, linear space).
  `diff.text(a, b, Options?)` splits two strings into lines first and keeps
  a missing final newline as a difference.
- **Words inside a changed line:** `diff.words(a, b) -> list of Edit` over
  runs of letters / digits, whitespace and single other characters, the
  granularity a reader sees highlighted in a changed line.
- **Output:** `hunks(edits, context) -> list of Hunk` (3 lines of context by
  default), `unified(a, b, UnifiedOptions{context, fromName, toName}?) ->
  string` in the format `patch` and `git apply` read, including
  `\ No newline at end of file`.
- **Three-way merge:** `merge3(base, ours, theirs, MergeOptions?) ->
  Merge{clean, lines, conflicts}` (diff3): changes on one side only, or the
  same change on both, apply; overlapping different changes are a
  `Conflict{baseStart, baseEnd, ours, theirs, base}`, and `lines` carries
  them as `<<<<<<<` / `|||||||` / `=======` / `>>>>>>>` markers when
  `MergeOptions.markers` is set.
- **Bounds:** inputs over `maxLines` (default 1,000,000) or an edit distance
  over `maxEdits` throw `"limit"`, never a quadratic stall; `0` = default,
  `math.MAX_INT` none.
- **Not here:** applying a patch, directory diffs, binary diffs, and
  semantic or syntax-aware diffs.

Settle in the entry: `Edit.kind` a string or an enum (`diff.Kind.Insert`,
as result kinds are elsewhere); a `.j` module (both binaries, readable) or a
Go library (`diff.lines` on a 100,000-line file); the word tokenizer for
scripts without spaces (graphemes, or `strings.graphemes` runs); whether
`testing.assertEqual` on long strings shows a `diff.unified` of them; with
generics (M33.1), `lines` over any `list of T`.

- **Tests:** the classic Myers cases and empty inputs; minimality against
  GNU `diff` on a corpus; `unified` output accepted by `patch`; `merge3`
  against `git merge-file` on clean, one-sided, identical and conflicting
  changes; the limits.

**Requires:** none. Composes with M33.1.

#### M33.9 - `orm`: row locks, column expressions, composite keys

**Planned.** Three statements an application commonly needs have no `orm`
form, so code that otherwise never writes SQL text falls back to a raw
`sql.exec` or works around them:

- **Row locks.** `orm.lockForUpdate(q)` (and `lockShared(q)`) adds `FOR
  UPDATE` / `FOR SHARE` (MySQL: `LOCK IN SHARE MODE` before 8.0, `FOR SHARE`
  after) to a query run on an `orm.transaction` session; on a plain session
  it throws `"orm"`, since a lock outside a transaction ends at once.
  Without it a counter or a reservation is read and then updated by
  compare-and-set in a retry loop.
- **Column expressions in an update.** `orm.updateWhere` binds every
  assignment as a parameter, so `SET rev = rev + 1` cannot be written.
  `orm.expr(column, op, value)`, for `+ - *` over a numeric column of the same
  table, is an assignment `updateWhere` takes; `rev = rev + 1` is
  `orm.expr("rev", "+", 1)`. No separate `increment` (stance 1: it would be
  that one call). Arbitrary SQL fragments stay out: identifiers are
  allowlisted, values are parameters.
- **Composite primary keys.** `orm.schema` names one key column, so a table
  keyed by two columns (`(page, rev)`, a join table) needs a surrogate `id`
  and a `UNIQUE` index beside it. One way to declare the key, not a second
  constructor beside `schema` (stance 1): `find`, `update`, `delete` and
  `upsert` match on all its columns; `createTable` writes `PRIMARY KEY (a,
  b)`; relations keep one-column keys until a need shows.
- **Not here:** typed records (rows are `map of string to string`), which
  change every `orm` call and want generic structs (M33.1's follow-on), and
  `SKIP LOCKED` / `NOWAIT`.

Settle in the entry: the names; how the key is declared, either `schema`
taking the key as a `list of string` (every caller changes, before 1.0.0)
or a modifier as `notNull` / `unique` are (`orm.primaryKey(s, ["page",
"rev"])`); whether an `updateWhere` with an `expr` can return the new values
(`RETURNING` on PostgreSQL, a second read on MySQL); `upsert` on a composite
key as `ON CONFLICT (a, b)` / `ON DUPLICATE KEY`.

- **Tests:** the SQL each renders for both dialects (`toSql`); against
  PostgreSQL and MySQL in CI: two transactions contending for a locked row
  (the second waits), concurrent `expr` increments giving exact counts, CRUD
  on a two-column key, a lock on a non-transaction session refused.

**Requires:** none.

#### M33.10 - `tengine`: an auto-escaping HTML mode

**Planned.** `tengine` is Go's `text/template`, so it escapes nothing: every
value printed into an HTML page needs `| html`, and one forgotten pipe is a
cross-site-scripting hole. Applications enforce the pipe with their own
tests that read the templates; Go solved it once, in `html/template`.

- **`tengine.newHtmlSet()`**: a set whose templates are HTML. Each output
  is escaped for the context it lands in, found by a small HTML tokenizer at
  parse time: element text (`html.escape`), a quoted attribute value, a URL
  attribute (`href`, `src`, `action`: `html.safeUrl`, then escaping), and
  refused outright inside `<script>`, `<style>`, an event handler attribute
  (`on*`) or an unquoted attribute, where no escaping is safe (the template
  throws `"tengine"` at `add`, naming the line).
- **Trusted HTML, one way (stances 1 and 2):** a value marked `| safe` is
  printed as is, for HTML another renderer already escaped
  (`doctree.renderHtml` output). The mark stands where the value is printed;
  no list of trusted data keys elsewhere, so `newHtmlSet` takes no options.
- **`| html` refused in an HTML set:** `add` throws `"tengine"` naming the
  line, so an HTML template has one form. Lint cannot do it: templates are
  strings, often read from files, which lint does not see. Moving a template
  from a plain set to an HTML set is then a one-time edit that drops its
  `| html` pipes; the error names each.
- **Not here:** full `html/template` parity (CSS and JavaScript contexts,
  JSON in `<script>`): refused instead of escaped.

Settle in the entry: the pipe's name (`safe` / `raw`); whether a `{{ }}`
inside an HTML comment is refused or dropped.

- **Tests:** each context with `<script>`, quotes and `javascript:` URLs in
  the data; every refused context; `| safe`; `| html` refused in an HTML set
  and accepted in a plain one; the existing `tengine` suite unchanged on a
  plain set.

**Requires:** none.

---

#### M33.11 - `crypto.agree` on P-256, P-384 and P-521

**Planned.** `crypto.agree` computes an X25519 shared secret only. JOSE's
`ECDH-ES` (RFC 7518) and COSE's `ECDH-ES` / `ECDH-SS` (RFC 9053) are used
with P-256 above all, so neither the `jose` nor the `cose` deck idea
(`deckyard/profile/IDEAS.md`) can do key agreement with most peers.
`keypair("p256")` already makes the keys; only the agreement is missing.

- **`agree("p256" | "p384" | "p521", priv, peerPub)`**: `priv` is the SEC1
  PEM `keypair` returns, `peerPub` a PKIX PEM (`jwkToPem` turns a JWK into
  one). Returns the shared secret, the x coordinate: 32, 48 or 66 bytes. The
  peer point is checked to be on the curve before use (Go's `crypto/ecdh`
  does), so an invalid-curve key throws instead of leaking the private key.
- **Raw points:** COSE keys carry `x` and `y` as byte strings. Accept the
  uncompressed point (`0x04 || x || y`) as `peerPub` too, told apart from a
  PEM by its first byte.
- **Not here:** the KDFs on top (JOSE's Concat KDF, COSE's HKDF context):
  each deck builds them from `crypto.hash` and `deriveKey`.

Settle in the entry: whether a key made for `sign` (`ecdsa-*`) may be used
for `agree` (the docs advise separate keypairs; refuse or allow).

- **Docs:** `crypto` row and section in `JENNIFER.md`,
  `internal/libsig/crypto.go`, `docs/libraries/crypto.md`.
- **Tests:** the RFC 5903 test vectors for P-256 / P-384 / P-521; both
  sides of a fresh keypair agree; a point off the curve, the point at
  infinity and a key of the wrong curve each throw; a raw point equals its
  PEM.

**Requires:** none.

---

#### M33.12 - `cbor`: any tag

**Planned.** `cbor.decode` maps tags 0 / 1 (datetime), 2 / 3 (bignum within
int64) and 55799, and refuses every other tag. COSE messages are tagged
(16 to 18, 96 to 98), CWT adds 61, and payloads carry tags of their own
(URIs 32, embedded CBOR 24), so a COSE reader has to peel the outer tag off
the bytes by hand and cannot read a tagged payload at all.

- **Decode:** any other tag becomes a tagged node holding its number and the
  enclosed item. `cbor.typeOf` gives `"tagged"`; `cbor.tagOf(v[, ptr]) ->
  int` and `cbor.untag(v[, ptr]) -> cbor.Value` (the enclosed item) read it.
  A pointer reaches through a tag to the item inside (`"/0"` on a tagged
  array), so code that does not care about the tag reads on unchanged.
- **Encode:** `cbor.tagged(n, v) -> cbor.Value`; deterministic encoding
  keeps the tag's head in shortest form, like any other integer.
- **The mapped tags stay as they are:** 0 / 1 still decode to `datetime`,
  2 / 3 to `int` (a bignum past int64 still throws).
- **Caps:** a tag counts toward `maxDepth` and `maxNodes`, so a chain of
  nested tags hits the depth cap.

Settle in the entry: whether a tagged node converts to `json` (drop the tag,
or refuse); whether reading through a tag without `untag` is right for
every reader or should be opt-in.

- **Docs:** `cbor` entry in `JENNIFER.md`, `internal/libsig/cbor.go`,
  `docs/libraries/cbor.md` (the mapping table and the decode errors).
- **Tests:** a `COSE_Sign1` from RFC 9052's examples (tag 18) decodes and
  re-encodes byte-exact; nested tags; a tag inside a map value; the depth cap
  on 10,000 nested tags; tags 0 / 1 / 2 / 3 / 55799 unchanged.

**Requires:** none.

---

#### M33.13 - `jwt.thumbprint`: JWK thumbprints

**Planned.** A JWK thumbprint (RFC 7638) is the usual `kid`, and DPoP (RFC
9449) binds a token to one (`jkt`). `crypto.jwkPublic` gives the canonical
JWK of an own RSA or EC key, so hashing it is the thumbprint; but a key that
arrives as a JWK (from a JWKS, a DPoP proof's header) or an Ed25519 key has
no such path.

- **`jwt.thumbprint(jwkJson as string) as string`**: the required members
  only (RSA `e kty n`, EC `crv kty x y`, OKP `crv kty x`), sorted, no
  whitespace, SHA-256, base64url without padding. Other members are
  ignored; a missing required member or an unknown `kty` throws `"value"`.
- **`jwt.thumbprintUri(jwkJson)`**: the RFC 9278 form,
  `urn:ietf:params:oauth:jwk-thumbprint:sha-256:<thumbprint>`.
- **Not here:** other hashes than SHA-256 (the RFC allows them, nothing in
  use needs them); building JWKs (the `jose` deck idea).

- **Docs:** `jwt` entry in `JENNIFER.md`, the module's doc comments.
- **Tests:** RFC 7638's RSA example; RFC 8037's Ed25519 example; an EC key
  equal to `crypto.hash` over `crypto.jwkPublic`; extra members (`kid`,
  `use`) change nothing; a missing member and an unknown `kty` throw.

**Requires:** none.

#### M33.14 - `sql`: the connection pool's limits as options

**Done.** `sql.open` returns a pool (Go's `database/sql`): connections
are reused for the life of the `sql.Connection`, so a long-running program
(an `httpd` or `web` server that opens it once at startup) already has what
PHP's persistent connections give. But the pool runs on Go's defaults, and
none of them can be changed: any number of open connections, two kept idle,
no maximum lifetime. Under load one process can open more connections than
the server allows (MySQL's `max_connections` is 151 by default, PostgreSQL's
100, shared by every process), and a connection a proxy or failover has
dropped stays in the pool until a query fails on it.

- **Four `sql.Options` fields,** caps by the three-way zero rule (M32.12):
  0 is the default, `math.MAX_INT` none, a negative value throws
  `"runtime"`.

| Field | Default (0) | Effect |
|---|---|---|
| `maxOpen` | 20 | Open connections at most, in use or idle. A query that finds all of them busy waits, within `queryTimeoutMs` (kind `"timeout"`, as today). |
| `maxIdle` | as `maxOpen` | Idle connections kept for reuse; more are closed when returned. Above `maxOpen` throws `"runtime"` (Go would lower it silently). |
| `maxLifetimeMs` | 1,800,000 (30 min) | A connection is closed when returned after this long, so failover, DNS changes and server-side timeouts are picked up. |
| `maxIdleTimeMs` | 300,000 (5 min) | An idle connection is closed after this long, so a quiet program does not hold connections the server could use. |

- **`sql.stats(conn) -> sql.PoolStats{open, inUse, idle, waitCount,
  waitMs}`** for a health or metrics endpoint: how often a query waited for
  a connection, and for how long in total.
- **The default changes:** `maxOpen` was unlimited and becomes 20, lifetime
  and idle time were unlimited and become 30 and 5 minutes. A program that
  needs more says so in its options; the CHANGELOG names the change.
- **Not here:** a connection kept across separate runs (each `jennifer run`
  is its own process; a long-running server is the way to keep one),
  read replicas and routing, a hook run on each new connection (session
  variables: the DSN's parameters do that).

- **Measured** (2026-12-27): a `web` app on 8 cores, a query of 5 ms, 50 clients,
  requests per second against local servers:

  | `maxOpen` | `maxIdle` | PostgreSQL 17 | MySQL 8.4 |
  |---|---|---|---|
  | none | 2 (the defaults before) | 1,232 | |
  | 20 | 2 | 3,354 | 3,273 |
  | 20 | 20 | 3,388 | 3,066 |
  | 50 | 2 | 1,235 | 4,986 |
  | 50 | 50 | 6,825 | 6,691 |

  Two idle connections make a pool that is not full reconnect all the time, so
  `maxIdle` follows `maxOpen`, and `maxIdleTimeMs` gives back what a quiet
  program does not use. 20 leaves room for several processes on PostgreSQL's 100.
- **A timeout while the pool is exhausted names it**, instead of advising a
  longer `queryTimeoutMs`.

- **Docs:** `docs/libraries/sql.md` (the options table and a "Pool" section:
  what is reused, what waits, what PHP's `pconnect` maps to), libsig,
  `JENNIFER.md`, CHANGELOG.
- **Tests:** against the CI databases: `maxOpen: 2` with three concurrent
  queries makes the third wait and then run, and time out past
  `queryTimeoutMs`; `maxIdle` above `maxOpen` and a negative value throw
  before connecting; `maxLifetimeMs` and `maxIdleTimeMs` close a connection
  (`stats.open` drops); `stats` counts a wait; `0` and an empty `Options`
  give the defaults.

**Requires:** none. Composes with M33.3 (`kvstore.sqlStore` shares the
pool of its `sql.Connection`).

#### M33.15 - `sql`: PostgreSQL LISTEN / NOTIFY

**Planned.** A program that reacts to changes in a PostgreSQL database polls
on a timer today: NOTIFY works (`sql.exec($conn, "SELECT pg_notify($1, $2)",
channel, payload)`), but LISTEN cannot. LISTEN belongs to one database
session, and `sql.Connection` is a pool whose connections come and go, so
nothing holds the session or waits on it. The driver has what is needed
(pgx's `WaitForNotification` on a dedicated connection).

- **`sql.listen(conn, channels as list of string) -> sql.Listener`:** a
  connection of its own, opened with the pool's DSN and `sql.Options`
  (verified TLS as for any query), outside the pool and not counted in
  M33.14's `maxOpen`, with `LISTEN` sent for each channel. A channel is a
  PostgreSQL identifier, quoted by the library; an empty name or one over 63
  bytes throws `"sql"`. The `"mysql"` driver refuses it with `"sql"`:
  MySQL and MariaDB have no equivalent.
- **`sql.receive(l, timeoutMs as int) -> sql.Notification{channel, payload,
  pid}`:** the next notification, waiting at most `timeoutMs`
  (`math.MAX_INT` waits without a limit; 0 or less throws `"runtime"`).
  Past the limit it throws `"timeout"`; a lost connection throws `"closed"`;
  a task cancelled while it waits throws `"cancelled"`. A notification that
  arrived while the program was busy waits in the listener's queue, so a
  `spawn`ed task looping on `receive` and feeding a `channel` turns the poll
  timer into an event loop.
- **`sql.closeListener(l)`:** closes the connection (an implicit
  `UNLISTEN *`); a second close does nothing, as `closeRows` and
  `closeStmt`.
- **No reconnect:** a listener whose connection dropped stays closed, and a
  notification sent while no session listened is lost, which is PostgreSQL's
  rule, not the library's. The program opens a new listener and re-reads its
  state once, so what polling did on every tick it does once per reconnect.
  Reconnecting quietly would hide exactly that gap.
- **What the server guarantees, documented:** a notification is delivered
  when its transaction commits, in commit order, once per distinct payload
  within a transaction; a payload is under 8,000 bytes (larger is the
  server's error, `"sql"` with its SQLSTATE).
- **Not here:** a `notify` function (`pg_notify` through `sql.exec` is one
  statement already, and one name per operation); changing the channels of
  an open listener (close it and listen again); MySQL emulation over a
  polled table.

Settle in the entry: the name `receive` (against `next`, already the
cursor's, or `wait`); whether `listen` takes `sql.Options` of its own (a
separate `queryTimeoutMs` for the `LISTEN` statements) or always the pool's.

- **Docs:** `docs/libraries/sql.md` (a "Notifications" section: one
  listener per process, the receive loop in a task, resync after a
  reconnect), libsig, `JENNIFER.md`, CHANGELOG.
- **Tests:** against the CI PostgreSQL: a notification from another
  connection arrives with its channel, payload and sender; two channels; a
  rolled-back transaction delivers nothing; `receive` past its limit throws
  `"timeout"`; a listener whose backend is terminated
  (`pg_terminate_backend`) throws `"closed"`; a cancelled task throws
  `"cancelled"`; the `"mysql"` driver and a bad channel name are refused;
  a closed listener closes again quietly.

**Requires:** none. Composes with M33.14 (the listener's connection is
outside the pool's limits).

#### M33.16 - `os.spawn`: a child's standard streams as a connection

**Planned.** A spawned child's streams are captured and read back when it
ends (`os.wait`), or fed once from a buffer (`os.run`'s `stdin`); there is
no interleaved session, so a program cannot speak a protocol with a child
over its stdin and stdout. Tools built for that are common:
`docker system dial-stdio` (what Docker's client runs over `ssh` for an
`ssh://` daemon), `ssh -W host:port`, `nc`, language servers, and any
`ProxyCommand`.

- **`os.SpawnOptions.stdio as string`:** `""` keeps today's routing;
  `"conn"` gives the child one end of a Unix socket pair as both stdin and
  stdout, and the program the other end as `p.conn as net.Conn`. Every
  `net` call on a `Conn` works on it (`readBytes`, `readN`, `writeBytes`,
  the deadlines, `close`), and so does every module that takes a
  `net.Conn`. `stderr` keeps its own routing; with `stdio: "conn"`, setting
  `stdout` as well is refused.
- **Half-close:** `net.closeWrite(conn)` (new, for TCP too: `shutdown`
  with `SHUT_WR`) sends the child EOF on its stdin while its answer is
  still read, as `os.run`'s `stdin` does by closing.
- **Ending:** closing the connection leaves the child to see EOF and exit;
  `os.wait` / `os.waitTimeout` reap it and return its exit code and
  stderr, with `stdout` empty. `os.kill` and `group` work as for any child.
- **Default binary only**, as `net`; needs the `exec` capability (the
  child) and nothing more (no `net`: no address is dialled). On Windows,
  which has no socket pairs, `"conn"` throws `"runtime"`.
- **Docs:** `docs/libraries/os.md` ("A child as a connection": the
  socket pair, half-close, reaping), `docs/libraries/net.md`
  (`closeWrite`), libsig, `JENNIFER.md`, CHANGELOG.
- **Tests:** a child echoing what it reads (`cat`), byte for byte across
  writes larger than a socket buffer; `closeWrite` ending its input while
  its output is still read; a read deadline throwing `"timeout"`; a child
  that exits mid-read giving `"closed"`, then its exit code from `os.wait`;
  `stdout` with `stdio: "conn"` refused; `closeWrite` on a TCP connection.

**Requires:** none. M33.17 builds on it for `http` over a child.

#### M33.17 - `http` over a Unix socket or a given connection

**Planned.** `http` dials `host:port` itself, so it reaches a server on TCP
only, though `net.connect` has taken `unix:` addresses since 0.29.0. A
server on a Unix socket (the Docker and Podman daemons,
`/var/run/docker.sock`; systemd's and many local services' sockets) needs
a TCP proxy in front, and one behind a tunnel or a child process (M33.16)
cannot be reached at all. `@deckyard/docker` refuses `unix://` and
`ssh://` for this reason.

- **`Options.socket as string`:** a `unix:` address the request goes to
  instead of the URL's host and port, as curl's `--unix-socket`; the URL
  still gives the scheme, the `Host` header and the path
  (`http://localhost/v1.47/info`). Every one-shot verb, `send`, `connect`
  and `openStream` take it. Only `unix:` addresses: a `host:port` here
  would be a way to send a URL's request to another host, and is refused
  (`"http"`). `https://` over a socket is TLS on that socket, verified
  against the URL's host as usual.
- **`http.connectOver(conn as net.Conn, url as string, options?) as
  Session`:** a session on a connection the caller opened (a child's from
  M33.16, a tunnel, a connection after a proxy's `CONNECT`), for
  `exchange` and `close` as any session. The URL gives the scheme, the
  `Host` header and the origin; with `https://` the library runs
  `net.startTLS` on it first. Such a session cannot reopen itself: where a
  `connect` session redials a closed or stale connection, this one throws
  `"closed"`, and the caller makes a new connection.
- **Not here:** a pool of connections over sockets, HTTP/2, and an
  `ssh://` scheme in `http` (the `ssh` and `docker` decks build that from
  M33.16 and `connectOver`).
- **Docs:** `docs/modules/http.md` ("Unix sockets and given
  connections"), `JENNIFER.md`, CHANGELOG.
- **Tests:** a test server on a `unix:` listener answering a
  one-shot `get`, a `send` with a redirect on the same socket and an
  `openStream`; a `host:port` socket refused; `connectOver` on a socket
  pair from M33.16 with several `exchange`s, `"closed"` once the child
  exits and no redial; `https://` over a socket against a test CA.

**Requires:** M33.16 for the child's connection (the socket option needs
nothing new).

#### M33.18 - `crypto.keyWrap`: AES Key Wrap

**Planned.** AES Key Wrap (RFC 3394) and its padded form (RFC 5649) wrap a
content key under a symmetric key-encryption key: JWE's `A128KW`..`A256KW`
and `ECDH-ES+A*KW`, COSE's `A*KW`, CMS, PKCS#11 exports and KMIP. Core has
none, so `@deckyard/jose` builds RFC 3394 in `.j` over `"aes-ecb-nopad"`,
block by block, with a constant-time check of the integrity value written by
hand. `crypto.wrap` / `unwrap` take a public key, so the symmetric wrap gets
its own pair.

- **`crypto.keyWrap(algo, key as bytes, kek as bytes) as bytes`** and
  **`crypto.keyUnwrap(algo, wrapped as bytes, kek as bytes) as bytes`**:
  `"aes-kw"` (RFC 3394: `key` a multiple of 8 bytes, at least 16) and
  `"aes-kwp"` (RFC 5649: any length from 1 byte). `kek` is 16, 24 or 32
  bytes. Go's standard library has neither, so both are written over
  `crypto/aes` with the RFC's default and alternative IVs.
- **Errors:** a wrong `kek` length or a `key` the mode cannot take is
  `"value"`; every unwrap failure (integrity value, length, padding) is the
  same `"crypto"` error, `key unwrap failed`, as `unwrap`'s single
  `decryption failed`.
- **Both binaries**, as the other AES calls.
- **Docs:** `docs/libraries/crypto.md` (a "Key wrap" section next to the
  block modes), libsig, `JENNIFER.md`, CHANGELOG.
- **Tests:** RFC 3394 section 4 (all six vectors) and RFC 5649 section 6,
  both ways; every byte of a wrapped key flipped refused with the one
  message; wrong lengths refused; `jennifer-tiny` giving the same bytes.

**Requires:** none. `@deckyard/jose` and a future `cose` drop their `.j`
copies once their floor reaches the release.

#### M33.19 - `asn1`: an INTEGER from bytes, a BIT STRING builder

**Planned.** `asn1.integer` takes an `int`, so an RSA modulus or an EC
private key (hundreds of bits) cannot be built, and there is no builder for
`BIT STRING`, which every SubjectPublicKeyInfo holds. `@deckyard/jose`
builds PKCS#1 / PKCS#8 / SEC 1 keys from JWKs by building an octet string
and `asn1.retag`ging it, with the two's-complement and unused-bits rules
written by hand.

- **`asn1.integerBytes(magnitude as bytes, negative? as bool)`**: an
  `INTEGER` from an unsigned big-endian magnitude, written in DER's
  minimal two's complement (a leading zero byte added when the top bit is
  set, leading zeros dropped). An empty magnitude is 0; `negative` with 0 is
  0. **`asn1.asIntegerBytes(v[, ptr])`** reads one back as its magnitude,
  throwing `"asn1"` for a negative value; `asn1.asInt` keeps reading those
  that fit an `int`.
- **`asn1.bitString(data as bytes, unusedBits? as int)`**: `BIT STRING`
  with 0 to 7 unused bits in the last byte, which must be zero (DER); a
  non-zero unused bit, more than 7, or unused bits with empty data is
  `"value"`. **`asn1.asBitString(v[, ptr]) as BitString`** reads one back
  (`data`, `unusedBits`); today only `asBytes` reaches its content, the
  unused-bits byte included.
- **Both binaries.**
- **Docs:** `docs/libraries/asn1.md` (the building table), libsig,
  `JENNIFER.md`, CHANGELOG.
- **Tests:** DER encodings of 0, 127, 128, 255, 256 and a 2048-bit modulus
  compared with Go's `encoding/asn1`; the negative forms; a round trip
  through `decode`; a SubjectPublicKeyInfo built from parts equal to
  `crypto`'s PEM for the same key; each refusal.

**Requires:** none.

#### M33.20 - deck manifests: `platforms`

**Planned.** A manifest says which interpreter builds can run a deck
(`[engines]`, `capabilities`), not which operating systems it runs on. A
pure-`.j` deck runs anywhere the interpreter does; a deck that drives a
program often does not: `@deckyard/ssh` needs a POSIX `sh` and `tar` and
kills process groups (`os.SpawnOptions.group` throws on Windows);
`@skiffyard/slurm`, `tesseract` and `pdftools` likewise. Installed on
another system, such a deck fails at its first call.

- **`[engines] platforms = ["linux", "darwin"]`**: the systems the deck runs
  on, by `os.PLATFORM`'s names (`linux`, `darwin`, `windows`, `freebsd`,
  ...), so a program, jvc and CI compare the same strings. Absent means no
  restriction (a deck with nothing platform-specific); an empty list, a
  duplicate or an unknown name is refused. No negation.
- **A reserved key.** Every other `[engines]` key is an engine with a version
  range (deck-spec 5.1); `platforms` is reserved, never an engine name, and
  its value is an array. A jvc before this change reads it as an engine and
  refuses the manifest at parse, loudly; the registry refuses to publish a
  manifest with it until the jvc that reads it is released, and the
  deck-spec says which jvc version that is.
- **jvc enforces it at install**: on a system not listed, `jvc install`
  refuses the deck (resolution skips the version, as for `[engines]`; when
  none fits, the error lists the versions and their platforms);
  `--ignore-platform` installs anyway with a warning. **Dependencies narrow
  it:** a deck's effective platforms are the intersection of its own and its
  dependencies'; `jvc publish` refuses a manifest that claims a platform a
  dependency does not allow, as `capabilities` must cover what the code
  uses.
- **A claim is checked, as `jennifer-tiny` is.** The shared CI layer
  (deck-template `test.yml`) runs the suites on a runner per declared
  platform (`ubuntu-latest`, `macos-latest`, `windows-latest`); a deck that
  declares none runs on Linux only, as today. Until M35 makes macOS and
  Windows supported, the deck-spec says a platform is only as supported as
  the interpreter build on it.
- **Required with `exec`.** `jvc publish` refuses a deck whose
  `capabilities` include `exec` but which declares no `platforms`: running
  a program is what ties a deck to a system. Existing `exec` decks add it at
  their next release.
- **Not in the manifest: the programs a deck runs.** Where a program lives
  is the deck's concern (a path the caller gives, `PATH`, or the deck's own
  search), so jvc could not check it reliably; a deck documents its programs
  and reports a missing one as a typed error.
- **Registry:** `platforms` stored per version, shown on the deck page and
  in the API, and a platform filter in search.
- **Docs:** `apps/jvc/docs/deck-spec.md` (5.1, the key, the reserved name,
  the jvc version), `apps/jvc/docs/cli.md` (`install`, `--ignore-platform`,
  `publish`), the registry's API docs, deck-template `README.md` and
  `AGENTS.md`, `deckyard/profile` CONTRIBUTING (the `exec` rule).
- **Tests:** jvc: parse and refusals (empty list, unknown name, duplicate,
  an array under another key), install refused and `--ignore-platform`,
  resolution skipping a version for its platform, the intersection through
  a dependency and `publish` refusing a wider claim, `exec` without
  `platforms` refused; registry: stored and filtered; the CI matrix built
  from the manifest in deck-template's own CI.

**Requires:** none in the interpreter (`os.PLATFORM` exists). Work lands in
`apps/jvc`, `apps/registry` and `decks/deck-template` (then synced to every
deck); the decks using `exec` (ssh, slurm, tesseract, pdftools, virtualbox,
mikrotik, mactelnet, ...) declare it at their next release.

#### M33.21 - remove what 0.31.0 deprecated

**Done.** **Breaking.** Every form 0.31.0 marked deprecated is gone, as M31.27
did for 0.29.0. The list is the `jennifer fix` rule table for 0.31.0
([cli_fix.md](technical/cli_fix.md)); by origin:

| Deprecated by | Gone |
|---|---|
| M32.13 | the `xWith` functions of the libraries and bundled modules, the `csv.*Dialect` functions, `oauth.discoverTls` / `discoverMetadataTls` |
| M32.12 | `barcode.defaults`, `plot.defaults`, `ical.calendar`, `password.schema` |
| M32.17 | `webapi.install` |
| M32.25 | a function parameter that shares a global's name: a load error |
| M32.26 | `serial.open(path, baud)`, `net.startTLS(conn, net.TLSOptions)`, `net.connectTLS` |
| M32.28 | `orm.notNull`, `unique`, `autoIncrement`, `withDefault`, `count` |
| argument order | `webhook.stripeSign` / `stripeVerify` / `slackSign` / `slackVerify` / `timestampedSign` / `timestampedVerify`, `http.sendDigest`, `label.text` / `barcode`, `mime.multipart`, `orm.dropIndex`, `plot.save`, `screen.newScreen`, `totp.uri` |
| settings as arguments | `acme.pollAuthorization` / `finalize`, `jwt.verifyLeeway`, `mqtt.publishRetain` / `publishBytesRetain` / `publishQos1` |
| a second name | `bloom.merge` |
| duration fields without a unit | `acme.AcmeError.retryAfter`, `jwt.Policy.leeway`, `mqtt.Options.keepalive`, `ratelimit.Limiter.window`, `ratelimit.Result.retryAfter` / `resetSeconds`, `web.CookieOptions.maxAge`, `web.CorsOptions.maxAge` |

- **Lint and fix:** 0.32.0 joins `removedReleases` in `internal/fix/rules.go`,
  so L302 names each replacement; `jennifer fix` keeps the rules.
- **With the fields go their fallbacks:** the helpers that read either name
  (`web`'s `maxAgeOf`, `jwt`'s `leewayOf`, `ratelimit`'s `windowOf`, `mqtt`'s
  `keepaliveOf`, `webapi`'s `retryAfterOf`).
- **Callers first:** decks, apps, academy talks and rosetta are rewritten with
  `jennifer fix -w` once their floor is 0.31.0, before this entry lands.
- **Docs:** the module and library pages lose the deprecated rows, CHANGELOG
  lists the removals, `JENNIFER.md` is regenerated.
- **Tests:** the 0.31.0 rules reported as L302 and still rewritten (as
  `TestFixRulesAreL302`), `TestGoneRulesAreRemoved` over the new release, the
  tests of the old names deleted.

**Requires:** the 0.31.0 release.

#### M33.22 - `jennifer pack`: single-file executables (was M32.6, DRAFT#30)

**Planned.** `jennifer pack app.j -o app` copies an interpreter binary and
appends a payload; at startup a binary that finds the trailer (magic and
length) at its end runs the payload instead of the CLI.

| Part | Rule |
|---|---|
| Payload | the entry program and every file it reaches: imports, includes, bundled modules, vendored decks. Imports resolve inside the payload only. Source text first; a pre-parsed form can replace it later |
| Pack-time checks | version and capability pragmas of every packed file against the target binary: a `net` program packed into `jennifer-tiny` fails at pack time |
| Target info | every build embeds a build-info marker (version, capabilities, build kind), set at link time as the version is; `pack` reads it from the target's bytes without running it, so another platform's build is a valid target |
| Payload format | chosen by the target's build kind: zip (deflate) for `jennifer` and `jennifer-rt`, tar for `jennifer-tiny`, which carries no deflate reader. `jennifer` and `jennifer-rt` read both; `jennifer-tiny` refuses a zip payload with a message naming the cause |
| Trailer | at the end of the file: magic, format (`zip` or `tar`), format version, payload length |
| Targets | `jennifer-rt` (below) by default; `--runtime PATH` packs into another binary: `jennifer`, `jennifer-tiny`, or another platform's build |
| Arguments | a packed binary takes no interpreter flags; every argument reaches `os.ARGS` |
| Not obfuscation | the source is readable in the file; appended data invalidates code signatures, so sign after packing |

**`jennifer-rt`, the runtime-only build.** The full Go interpreter with every
library, without the development tooling, for bundling into other projects
and as the binary a packed program runs on.

| Part | Rule |
|---|---|
| Subcommands | `run` (`-` reads stdin), `version`, `help`; everything else (`repl`, `tokens`, `ast`, `fmt`, `lint`, `profile`, `debug`, `test`, `serve`) is a stub that names the full `jennifer` binary and exits 2, as on `jennifer-tiny` |
| Libraries | all of them, `testing` included (a program may `use` it); the runtime and its caps are the default binary's |
| Build | a `jennifer_rt` build tag reusing the existing split: the dev subcommands are `//go:build !tinygo \|\| tinygo_devtools` with stubs in `devtools_tinygo.go`; the tag expressions grow a `!jennifer_rt` term, plus a `make build-rt` target |
| Release | a tarball asset per architecture next to `jennifer` and `jennifer-tiny`; no `.deb` or Arch package until one is asked for |
| CI | the golden examples run on it, as they do on `jennifer-tiny`; a test that every dev subcommand is stubbed |

The size gain is small: the dev tooling is about 0.5 MB of the 20.5 MB
stripped binary (`internal/lint` 168 KB, `internal/profile` 61 KB, the
`cmd/jennifer` subcommands 216 KB; measured 2026-12-07). The point is the
contract: a shipped binary that only runs programs, with no REPL, debugger,
profiler or file watcher. Size is build-time library selection's job (on the
horizon).

Design the command family once: build-time library selection and
compile-to-Go (both on the horizon) would share it.

#### M33.23 - optional UPX compression for packed programs (was M32.7)

**Planned.** `jennifer pack --compress` runs an installed `upx` on the
runtime before the program is appended, for deployments where disk size
matters more than start-up time. Opt-in only: no binary the project ships is
compressed, and `pack` without the flag never calls `upx`.

Measured with UPX 5.2 on stripped release builds of the 0.29.0 tree,
linux/amd64 (2026-12-07), a "hello" program:

| Binary | Size | Start-up | Peak RSS |
|---|---|---|---|
| `jennifer` | 20.5 MB | 4 ms | 17.1 MB |
| `jennifer`, `upx` | 7.5 MB | 74 ms | 24.6 MB |
| `jennifer`, `upx --lzma` | 5.7 MB | 351 ms | 22.4 MB |
| `jennifer-tiny` | 5.9 MB | 12 ms | 20.0 MB |
| `jennifer-tiny`, `upx` | 1.6 MB | 34 ms | 20.9 MB |
| `jennifer-tiny`, `upx --lzma` | 1.2 MB | 103 ms | 21.0 MB |

The image is decompressed into memory on every start, so it is not paged in
from disk or shared between processes: a short command pays the start-up on
each run.

| Part | Rule |
|---|---|
| Order | compress the runtime, then append the payload. A compressed binary with data appended still runs, and `/proc/self/exe` is the file on disk, so the payload is read back as without compression (checked with UPX 5.2) |
| Level | `--compress` uses UPX's default; `--compress=lzma` the smaller, slower form. No other UPX options are passed |
| Tool | `upx` from `PATH` or `--upx PATH`; missing, or older than the version CI tests, is an error naming it, never a silent uncompressed result |
| Platforms | Linux targets. macOS (UPX breaks code signatures and does not support every architecture) and Windows (antivirus false positives on compressed executables) are refused with a message, unless `--compress` is forced explicitly for that target |
| Not for packages | the `.deb`, Arch and container binaries stay uncompressed |

CI: a compressed packed program on `jennifer-rt` and `jennifer-tiny` finds and
runs its payload, `os.ARGS` arrive unchanged, and the sizes and start-up times
above are re-measured per release (a regression note, not a gate).

**Requires:** M33.22.

#### M33.24 - `compress.unpack`: CCITT Group 4 and PackBits

**Done.** Black and white pages in scanner PDFs, fax archives and TIFF
files are mostly CCITT Group 4 (ITU-T T.6), which nothing in core reads. It
belongs beside `"lzw"`, there for the same two formats. `@deckyard/escl`
decodes it in `.j` to repair the Epson ES-C380W's scans: one A4 text page
takes 0.3 to 0.5 s at 200 dpi and 1.2 to 1.4 s at 600 (2026-12-26), so a
100-page job at 600 dpi spends over two minutes decoding.

- **`compress.unpack("ccittg4", data, opts)`** returns the packed rows, 8
  pixels to a byte, the first in the highest bit, each row starting on a byte.
  New `UnpackOptions` fields, refused for another `algo` as `lateChange` is:

  | Field | Meaning |
  |---|---|
  | `columns as int` | pixels per row, 1 to 16777216, required: the data does not carry it |
  | `rows as int` | rows to read; `0` reads to the end-of-block code |
  | `blackIs1 as bool` | black pixels are 1 bits (PDF's `/BlackIs1`); by default they are 0 |
  | `byteAlign as bool` | every row starts on a byte (PDF's `/EncodedByteAlign`) |

- **Strict:** an unknown code, a change left of the last one, a run past the
  row, and data that ends before `rows` are `"compress"`; part of a page is
  never returned. Bytes after the last row or the end-of-block code follow the
  rule for `"lzw"`. The output cap counts packed rows, checked before a row is
  added: a blank row is one bit of input.
- **`"packbits"` and `"runlength"`**: byte runs, TIFF's compression 32773 and
  PDF's `RunLengthDecode`. The two differ in the length byte 128 only, so each
  gets its name: it does nothing in `"packbits"` and ends the data in
  `"runlength"`, where it is required and nothing may follow it. A run or a
  literal past the end of the input is `"compress"`.
- **`binary.reverseBits(data as bytes) as bytes`**: every byte's bits
  mirrored, for TIFF's `FillOrder` 2 and that scanner.
- **Unpacking only.** `pack` refuses all three; writing Group 4 would need
  `pdf` to embed such an image, and waits for a request. Group 3 (fax's own
  form) too.
- **Our own decoder**, some 200 lines, instead of a dependency on
  `golang.org/x/image/ccitt`.
- **Not included:** packed 1-bit rows in `images`, whose `fromPixels` wants 4
  bytes a pixel.
- **Both binaries.**
- **Checked** against the encoders of libtiff and Ghostscript 10.08.1
  (2026-12-26): 594 coded pages of 1 to 12000 columns, both polarities, with and
  without byte alignment and the end-of-block code, byte for byte.

**Requires:** none. `@deckyard/escl` drops its `ccitt.j` once its floor
reaches the release.

#### M33.25 - `compress.unpack("bzip2")`

**Planned.** `.bz2` and `.tar.bz2` are common in older source and data
archives, and nothing in core reads them. Go's `compress/bzip2` does, in both
binaries (checked with TinyGo 0.45.0, 2026-12-26); it has no writer.

- **`compress.unpack("bzip2", data, opts?)`**: several streams in a row, as
  `cat a.bz2 b.bz2` or `pbzip2` make them, give their output joined, as
  `"gzip"` members do. A wrong block checksum, a stream that ends early and any
  byte after the last stream are `"compress"`; Go's reader reports all three.
- **The output cap matters more here** than for the other formats: 100 MB of
  zeros are 113 bytes of bzip2. The cap is applied while reading, as for `"gzip"`.
- **`archive.unpack("tar.bz2", ...)`**, read-only, under the caps of
  `"tar.gz"`.
- **Unpacking only:** `pack` and `stream` refuse `"bzip2"` with a message that
  says so, in `compress` and in `archive`.
- **Docs:** `docs/libraries/compress.md`, `docs/libraries/archive.md`, libsig,
  `JENNIFER.md`, CHANGELOG.
- **Tests:** files written by `bzip2` at levels 1 and 9, an empty one, two
  joined streams; each kind of damage refused; the cap reached on the file of
  zeros without allocating its size; a `.tar.bz2`; `jennifer-tiny` giving the
  same bytes.

**Requires:** none.

#### M33.26 - `compress.unpack("zstd")`

**Planned.** Zstandard (RFC 8878) is what Linux packages, backups
(`vzdump`), container layers and HTTP's `Content-Encoding: zstd` use today.
Go's standard library has a reader, but in `internal/zstd`, which only Go
itself can import. A copy of it goes into `internal/`: no dependency is added.

Measured with a copy of Go 1.27's reader (2277 lines, 2026-12-26):

| | Go | TinyGo 0.45.0 |
|---|---|---|
| Growth of a small stripped program | 155 KB | 78 KB |
| Unpacking a 23 MB tar from `zstd -3` | 0.13 s | 0.17 s |

- **`compress.unpack("zstd", data, opts?)`**: several frames in a row give
  their output joined, as `"gzip"` members do; skippable frames are skipped. A
  wrong checksum, a stream that ends early and any byte after the last frame
  are `"compress"`; the copied reader reports all three.
- **The window is a limit of its own.** Go's reader keeps at most 8 MiB of
  history and fails on a frame that reaches further back ("offset past window",
  seen with `zstd --ultra -22 --long=27`). Ours keeps the window the frame
  declares, up to 128 MiB (`zstd -d`'s own default) and 8 MiB on
  `jennifer-tiny`; a frame that declares more is `"limit"`, refused before it
  allocates.
- **The output cap** is checked against the declared content size first, then
  while reading: 100 MB of zeros are 3 KB of zstd.
- **Dictionaries are refused** with a message that says so.
- **`archive.unpack("tar.zst", ...)`**, read-only, under the caps of
  `"tar.gz"`.
- **Unpacking only:** `pack` and `stream` refuse `"zstd"`, in `compress` and in
  `archive`. A writer waits for a request.
- **Upkeep:** the copy names the Go version it comes from and lists our changes
  at its top; a script compares it with the installed Go's, run when the Go
  version moves, so a fix there is not missed. Go's BSD licence ships with it.
- **Not automatic in `http`**, as for `"brotli"`.
- **Docs:** `docs/libraries/compress.md`, `docs/libraries/archive.md`, libsig,
  `JENNIFER.md`, CHANGELOG, the licence notice.
- **Tests:** files written by `zstd` at levels 1, 3, 19 and 22, with and
  without a checksum and a content size, an empty one, joined and skippable
  frames, a window over 8 MiB; every kind of damage refused; both caps; a
  `.tar.zst`; Go's own test data and a fuzz target; `jennifer-tiny` giving the
  same bytes.

**Requires:** none. With M33.25 for the read-only formats of `archive`.

#### M33.27 - `compress.unpack("brotli")`

**Planned.** Brotli (RFC 7932) is HTTP's `Content-Encoding: br` and the
compression inside WOFF2 fonts. Go's standard library has no brotli, so the
decoder is our own: no dependency is added.

- **`compress.unpack("brotli", data, opts?)`**: one stream, any window the RFC
  allows (up to 16 MiB); the "large window" extension is refused. An invalid
  prefix code, a distance past the window and the dictionary, a stream that
  ends early, a non-zero padding bit and any byte after the stream are
  `"compress"`. The format carries no checksum: damage that still decodes
  cannot be seen, which the page says.
- **The static dictionary** of the RFC's appendix A is 122784 bytes, embedded
  compressed and expanded on first use. Its source and licence are recorded
  with the file.
- **Size is a condition:** the growth of both binaries is measured and noted
  here. If it is too much for `jennifer-tiny`, that binary refuses `"brotli"`
  with a message naming the default one.
- **Not automatic in `http`:** a client that wants `br` asks for it and unpacks
  the body, as for gzip.
- **Unpacking only.** A good brotli writer is far larger than the reader.
- **Docs:** `docs/libraries/compress.md`, libsig, `JENNIFER.md`, CHANGELOG, the
  licence notice of the dictionary.
- **Tests:** files written by `brotli` at qualities 0, 5 and 11 and at the
  smallest and largest window, text that uses the dictionary and its transforms,
  an empty stream; every truncation of one refused; the output cap; a fuzz target.

**Requires:** none.

#### M33.28 - `compress.unpack`: lz4 and snappy

**Planned.** The fast formats of databases and message queues: Parquet pages,
Kafka batches, LevelDB blocks, `.lz4` and `.sz` files. Both are a few hundred
lines of our own, with no dependency. Each has a bare block form, which leaves
sizes and checksums to the file around it, and a framed form:

| `algo` | Format | Checked |
|---|---|---|
| `"lz4"` | the LZ4 frame (`lz4(1)`, Kafka), linked and independent blocks | header, block and content checksums (xxHash32) where present; the content size where given |
| `"lz4-block"` | a bare LZ4 block (Parquet's `LZ4_RAW`) | the format only |
| `"snappy"` | a bare Snappy block (Parquet, LevelDB) | the length it starts with |
| `"snappy-framed"` | the Snappy framing format (`.sz`) | each chunk's masked CRC-32C |

- **Strict:** an offset of 0 or before the start of the output, a literal or
  match past the end, a wrong checksum or length, an unknown required chunk and
  bytes after the data are `"compress"`. Several LZ4 frames in a row give their
  output joined, as `lz4 -d` does; skippable frames and chunks are skipped. A
  frame that names a dictionary is refused.
- **The output cap is checked against the declared size first**, so a block that
  claims 4 GiB allocates nothing.
- **Unpacking only** for now; writers are small too, and wait for a request.
- **Both binaries.**
- **Docs:** `docs/libraries/compress.md` (the format table, with which name
  Parquet and Kafka need), libsig, `JENNIFER.md`, CHANGELOG.
- **Tests:** the reference tools' and libraries' output for each form, `lz4`
  with and without each checksum and with linked blocks, overlapping matches,
  empty input; each kind of damage refused; a fuzz target per format;
  `jennifer-tiny` giving the same bytes.

**Requires:** none.

#### M33.29 - `net.TLSOptions`: RSA key exchange for old devices

**Done.** Some embedded devices speak only TLS 1.2 with RSA key exchange (no
ECDHE, no TLS 1.3): printers, scanners, network gear. Go does not offer
those cipher suites by default, and Go 1.27 removed the `tlsrsakex` setting that
brought them back, so the connection ends in `tls: handshake failure` while
`curl` connects. Go still negotiates the suites when they are listed by name
(checked with Go 1.27 against `openssl s_server`, 2026-12-26).

- **`net.TLSOptions.allowInsecureRsaKeyExchange as bool`** (default false) adds
  the RSA suites with AES-GCM after Go's own list, so a server that can do
  better still does. The name says what is given up: without forward secrecy, a
  key that leaks later opens every recorded connection. CBC, RC4 and 3DES
  suites stay out.
- **The certificate is still verified.** The option changes no other field; a
  self-signed device is pinned with `caCert` as before.
- **It needs TLS 1.2:** with `minVersion` `"1.3"` or `keyExchange` `"hybrid"`,
  which imply TLS 1.3, it is refused before the dial.
- **Where it works:** `net.connect`, `net.startTLS`, and every module that takes
  a `net.TLSOptions` (`http`'s `tlsOptions` among them) without a change of its
  own. No option for servers: `httpd` keeps its suites.
- **Docs:** `docs/libraries/net.md` (the option, and `tls: handshake failure`
  against an old device as the reason to need it), libsig, `JENNIFER.md`,
  CHANGELOG.
- **Tests:** a TLS 1.2 server that offers only `TLS_RSA_WITH_AES_256_GCM_SHA384`:
  refused by default, reached with the option, still refused with an untrusted
  certificate; a server with ECDHE too negotiates ECDHE; the two refused
  combinations; the same through `http`.

**Requires:** none.

#### M33.30 - `resque`: php-resque's job format

**Done.** Ruby-resque and php-resque share keys and envelope but not `args`:
Ruby has positional arguments, PHP one map of named ones plus `id`, `queue_time`
and `prefix`. The module wrote only Ruby's form, and php-resque fails on it with
a `TypeError`.

- **`resque.enqueueNamed(session, queue, class, args)`** writes PHP's form from a
  `json.Value` map and returns the id. A function rather than a mode on the
  session: one queue may hold both forms.
- **`resque.namedArgs(job)`** gives the map back, and throws `"resque"` for
  positional arguments. `Job.args` is unchanged for both forms.
- **`Job.id` and `Job.raw`**, the envelope as popped.
- **`resque.fail` records that envelope.** It rebuilt the payload from
  `Job.args`, so a retry ran with every argument a string (`42` became `"42"`)
  and without PHP's `id`.
- **Not included:** php-resque's status tracking and a configurable namespace.
- **Checked** against php-resque's development branch and Ruby Resque 3.3.1
  (2026-12-26): each side runs the other's jobs, and a job failed in Jennifer
  and requeued from the failed list runs with its original arguments.

**Requires:** none.

#### M33.31 - mutual TLS: a client certificate in `net` and `sql`

**Done.** A server can require its clients to present a certificate
(mutual TLS): service meshes and Kubernetes, MQTT brokers, banking and
government APIs.

- **`net.TLSOptions.certPem as bytes` and `keyPem as bytes`**, named as in
  `httpd.Options`: the client's certificate, followed by its intermediates, and
  its private key. One without the other, a key that does not belong to the
  certificate and an encrypted key are `"runtime"` before the dial.
- **Sent only when the server asks,** as TLS does it. Verification of the
  server is unchanged.
- **Where it works:** `net.connect`, `net.startTLS` and every module that takes
  a `net.TLSOptions`. `http` drops the certificate on a redirect to another
  origin, as it does credentials, so a redirect cannot make a client identify
  itself elsewhere.
- **A refusal arrives late in TLS 1.3:** the client's handshake is over before
  the server has checked the certificate, so the error comes from the first
  read, not from `connect`. It stays a `"net"` error with reason `"tls"`, and
  the docs say where to expect it.
- **`sql.Options` has `caCert`, `certPem` and `keyPem`,** for both databases: a
  MySQL DSN can name neither a CA nor a certificate. Fields of its own, not a
  `net.TLSOptions`: `skipVerify` and the version floor would be a second way to
  say what the DSN's `tls` / `sslmode` and `allowInsecure` say. They ask for
  verified TLS, so a DSN that rules it out is refused, and so is a PostgreSQL
  DSN that names the same thing (`sslrootcert`, `sslcert`, `sslkey`).
- **The certificate is sent even when the server's list of CAs does not name
  its issuer** (Go leaves it out then), so the server's alert says what is
  wrong instead of that none was sent.
- **Not here:** keys in a hardware token or an agent, and OAuth's
  certificate-bound tokens (RFC 8705), which build on this.

- **Docs:** `docs/libraries/net.md` ("Client certificates"),
  `docs/libraries/sql.md`, `docs/modules/http.md`, libsig, `JENNIFER.md`,
  CHANGELOG.
- **Tests:** a server that requires a certificate: refused without one, reached
  with it, refused with one from another CA, in TLS 1.2 and 1.3; an intermediate
  sent along; `startTLS`; each bad pair refused before the dial; `http` keeping
  the certificate on a same-origin redirect and dropping it on another; both
  databases in CI with an account that needs a certificate.

**Requires:** none. Touches `sql.Options` as M33.14 does.

#### M33.32 - mutual TLS: `httpd` asks for a client certificate

**Planned.** An `httpd` server cannot ask its clients for a certificate, so an
internal API that identifies its callers that way needs a proxy in front, which
passes the name on in a header the app has to trust.

- **`httpd.Options.clientCaPem as bytes`**: the CAs whose certificates the server
  accepts, one or more. Setting it turns the check on; it needs `certPem` and
  `keyPem`. The system roots are never used for it: any public certificate would
  pass.
- **`httpd.Options.clientCert as string init "required"`**: `"required"` refuses
  a client without one in the handshake, before any request reaches the program;
  `"optional"` lets it through, for a health check or a login page on the same
  port. A certificate that is presented must be valid in both. A value other than
  the default without `clientCaPem` is refused.
- **`httpd.clientCert(req) -> httpd.ClientCert`**: the verified certificate:
  subject and common name, DNS names, URIs (SPIFFE ids), e-mail addresses,
  serial number, expiry, SHA-256 fingerprint and the DER bytes. A `web` handler
  calls it with `$ctx.req`; `web` gets no function of its own.
- **A valid certificate is not permission.** It says who the caller is; which
  callers may do what is the app's decision, and the docs show an allowlist by
  DNS name or URI in a `before` middleware. The common name alone is not used
  for that.
- **Not here:** revocation lists and OCSP (short-lived certificates are the
  answer the docs give), changing the CAs of a running server, and a different
  CA per route.

Settle in the entry: what `clientCert` gives for a client without a certificate
(`null`, or a field that says so); how a request built in memory (M33.4) carries
one.

- **Docs:** `docs/libraries/httpd.md` ("Client certificates"),
  `docs/modules/web.md`, libsig, `JENNIFER.md`, CHANGELOG.
- **Tests:** both modes with no certificate, a valid one, an expired one, one
  from another CA and a server-only one, over TLS 1.2, 1.3 and HTTP/2; every
  field of `ClientCert`; a bad `clientCaPem` and the option without TLS refused;
  a `web` middleware refusing a caller that is not on its list; a Jennifer client
  from M33.31 against a Jennifer server.

**Requires:** none. The Jennifer client in the tests needs M33.31. Touches
`httpd` as M33.5 does.

---

## Requirements for 1.0.0 stable

- **One convention everywhere** - stance 8: the conventions survey (`M30.28`)
  has no open finding in the built-in libraries, the bundled modules and the
  `@jennifer` decks, every rule it can test is a gate, and each remaining
  exception is recorded in the catalogue. A **hard requirement**: after 1.0 a
  fix is a major release.
- **Licence terms final.** 1.0.0 commits to its licence as much as to its
  API: `LGPL-3.0-only` for the interpreter and the bundled modules, with or
  without the static-linking exception for an embedded `jennifer-tiny`
  ([M34](#m34---project-governance-licensing-and-contribution-policy-was-m33),
  "CLA vs. DCO"), and what loading a plugin (M30.16) asks of the plugin's
  licence. Changing any of it after 1.0.0 breaks the stability promise even
  when no code changes. The rest of the governance work is M34, after 1.0.0.
- **Real apt repository** (replacing the "GitHub Release
  artifact" install of the M15.8 `.deb`) if user demand
  warrants the maintenance.
- **Container image (OCI).** Done - `.github/workflows/docker.yml`
  builds and pushes multi-arch (`linux/amd64` + `linux/arm64`)
  `ghcr.io/<owner>/jennifer` images on each release tag: a Debian-slim
  default (`:latest` / `:<ver>`, full host features) and a distroless
  `:static` variant. The image bundles both binaries and the system
  modules under the compile-default module dir, so a bare
  `import "name.j";` resolves with no env var. See `packaging/docker/`.
- **Homebrew tap (macOS, best-effort unsupported).** Available -
  `packaging/homebrew/jennifer.rb` builds the standard `jennifer` from
  source (so Intel + Apple Silicon work with no Gatekeeper friction) and
  bakes the version and module path via `-ldflags -X`, so a bare
  `import "name.j";` resolves with no env var. Published to the
  `jennifer-language/tap` tap by a manual `publish.sh` (the AUR convention;
  no CI secret). The `-UNSUPPORTED` macOS tarball stays alongside it.

The extra Linux / macOS distribution formats (Homebrew, Snap,
Nix, Flatpak, AppImage, ...) are not requirements; they ship when there's
user demand and a maintainer willing to keep one green (M35).

---

## M34 - project governance, licensing, and contribution policy (was M33)

**Planned. After 1.0.0, or before the first external contribution is merged,
whichever comes first.** The licence terms themselves, including whether the
static-linking exception below is added, are a
[1.0.0 requirement](#requirements-for-100-stable). The rules for
*how the project is run and how outside contributions are taken* - organizational,
not code.
It must be settled
**before the first external contribution is merged**: several of the choices are
hard to reverse once other people's copyrightable work is in the tree. The open
questions, roughly by urgency:

- **Copyright-holder model.** Under distributed copyright (the default, no
  paperwork) every non-trivial contributor automatically holds copyright in their
  patch, so the tree becomes a mosaic of holders and any future relicensing needs
  each one's agreement. The alternatives are a **CLA** (contributor grants the
  project a broad license, keeps their own copyright) or an **assignment / CAA**
  (contributor transfers copyright to a single holder) - both consolidate the
  rights but add contributor friction, and assignment needs an entity to hold
  them. This is the decision that is expensive to undo.
- **The copyright *notice*.** Whether headers stay per-author (`(C) <name>`) or
  move to a collective label (`(C) The Jennifer Authors`, defined by git
  history). The trap to avoid: a two-file `AUTHORS` (holders) / `CONTRIBUTORS`
  (credit) split only carries information when a **work-for-hire** contributor
  exists (employer holds copyright, individual is merely credited); for an
  all-volunteer project the two lists are identical, so the split is pointless.
  Either keep no enumerated holder file (the collective label refers to git
  history) or consolidate ownership via CLA / assignment.
- **Relicensing headroom.** LGPL already lets anyone embed / link Jennifer
  without permission, so ordinary use never needs a contributor's sign-off. The
  only thing distributed copyright forecloses is issuing a *different* license -
  e.g. a commercial embedding exception for a deep-embedded `jennifer-tiny`
  target that cannot meet LGPL's static-relink terms. If keeping that option open
  matters (embedding is a first-class goal), a CLA is the tool; if "LGPL-only
  forever" is acceptable, distributed copyright is fine and the constraint never
  bites.
- **Contribution mechanics.** `CONTRIBUTING.md`, the sign-off mechanism (a
  lightweight **DCO** `Signed-off-by` line, which asserts "I have the right to
  submit this" without a license grant, vs a full CLA-bot, which also grants
  one - the choice follows from the relicensing decision above), a code of
  conduct, and the PR / review workflow.
- **Project governance.** Who decides (BDFL vs a maintainer group), how commit
  rights are granted (judgment and sustained involvement, never an LOC or
  commit-count threshold - metrics are a bad proxy and get gamed), and a
  `MAINTAINERS` file once more than one decision-maker exists. Being listed as a
  contributor confers no authority; credit and governance are separate.
- **Name / mark.** Whether the "Jennifer" / `jennifer-lang` identity needs any
  trademark-style usage policy (forks, the deck registry) or stays informal.

The license itself stays **`LGPL-3.0-only`** unless a deliberate relicensing
decision above changes it; this milestone is about the *process and ownership*
around it, not a license change. Not legal advice - the chosen model should get a
real legal review before it is published.

**CLA vs. DCO.** The sign-off decision from "Contribution mechanics", worked
through for this project. **Recommendation: the DCO (Developer Certificate of
Origin 1.1) in every repository the project runs, and no CLA**, with one
license decision taken first (below).

- *What each is.* The DCO is a `Signed-off-by: Name <email>` trailer on every
  commit (`git commit -s`): the contributor certifies they may submit the work
  under the license of the file it lands in. No extra grant, no paperwork, no
  bot; copyright stays distributed and inbound = outbound. A CLA is a signed
  agreement that grants a named recipient a broad license, usually including
  the right to relicense. It needs that recipient, a signing service, a record
  per contributor, and contributors increasingly decline CLAs that let one
  party relicense their work.
- *Why the DCO here.*
  - The one relicensing need this milestone names is an exception for a
    statically linked, embedded `jennifer-tiny` that cannot meet LGPL's relink
    terms. That needs no CLA: while mplx is the only copyright holder, a
    static-linking exception can be added to the license now (LGPL-3.0 plus a
    linking exception, as several embedded libraries ship), and every later
    contribution arrives under it. A CLA would only add the right to relicense
    arbitrarily later, which nothing here plans. **Decide the exception before
    the first outside merge**: after it, adding one needs every contributor.
  - There is no entity to receive a CLA. A CLA to a private person asks for
    trust a foundation would not need, and moving it to an entity later is
    paperwork per contributor.
  - Two forges with no mirroring: CLA services are GitHub apps, Forgejo has
    none. A DCO check is a short script over `git log` that runs the same in
    both CI systems and locally.
  - Code moves between repositories: bundled modules become `@jennifer/*`
    decks and fixes are ported both ways until the bundled copy is removed. A
    CLA on `jennifer` alone would leave code ported in from a DCO-only deck
    uncovered; one rule everywhere keeps its provenance uniform.
- *Effects on the repositories.*
  - **`jennifer-language`** (`jennifer`, `website`, `academy`, `apps/*`,
    `decks/*`, `profile`): one contribution page in the org's `.github`
    repository, linked from each repo's README. A `check-signoff` step fails a
    pull request whose commits lack a sign-off matching the commit author.
    Decks get it through the shared CI layer (`deck-template`, kind `shared`,
    synced out); `jennifer`, `website`, `academy` and the apps add it to their
    workflows on both forges. Maintainers sign off too, so `commit.txt` lines
    become `git commit -s -m "..."`. An assistant's `Co-Authored-By` trailer is
    credit, never a sign-off: only the person who submits certifies the DCO.
  - **`academy`**: keeps its contributor declaration, which covers more than
    the DCO (rights to images and text, CC BY 4.0, the content policy,
    responsibility); the sign-off is added so every repository has one rule,
    and it covers the MIT-0 code samples.
  - **`@mplx`** (`openconnect-saml`, MIT): a personal repository outside the
    policy; using the same check is recommended.
  - **`deckyard`** and **`skiffyard`**: run by the project, so the same rule
    and the same check, through the shared layer. Its decks may use any OSI licence (its
    CONTRIBUTING); the DCO certifies against each deck's own license, which
    a CLA bound to one license holder would not fit.
  - **Third-party scopes in the registry** (`@acme/...`): outside the policy.
    The project holds no rights in them and asks for none; the registry
    records the declared license and does not vet it. Vendoring copies them
    into a consumer's tree under their own license. Code copied from such a
    deck into a project repository must be under a compatible license, which
    the contributor certifies with clause (b) of the DCO.
- *Still to decide before adopting it:* the exact exception text (legal
  review); whether the sign-off email must match the commit author
  (recommended: yes); whether a pseudonym is accepted, as many DCO projects
  now allow.

**Requires:** none (organizational, independent of the codebase). Socially paired
with the M19.8 org move and triggered by the first external contribution, but no
code prerequisite. Until it is settled, no outside pull request is merged.

---

## M35 - multiplatform: promote macOS / Windows to supported (was M34)

Linux is the only *supported* platform, but best-effort **unsupported** macOS /
Windows binaries (the standard-Go `jennifer`, via cross-compile) already ship each
release - so the work is not "add the ports" but **promoting them to supported**.
Planned after 1.0.0: the language and its conventions settle first, then
the platforms they run on; until then macOS and Windows stay best-effort
unsupported builds. A portability audit found the surface small: separators / EOL /
`$HOME` / temp are already `runtime.GOOS`-derived (`internal/lib/os/oslib.go`),
`os/exec` keys on `runtime.Compiler != "tinygo"` (not GOOS, so it is enabled on
Windows), and signals + the four Linux-only hardware libs (`serial` / `spi` /
`i2c` / `gpio`) stub cleanly on non-Linux (`*_other.go`). **Extra distribution
packaging** (a Homebrew tap, Snap, Nix flake, Flatpak / AppImage) stays a
per-format nice-to-have, shipped only when a user asks and a maintainer keeps it
green - none blocks a release. Flatpak's sandbox suits desktop apps, not a
CLI that reads host files and runs host commands, and AppImage bundles shared
libraries a static binary does not have; the "unpack anywhere and run" case is
the exe-relative module directory in `M35.1`.

### M35.1 - Windows: promote to supported (was M34.1)

**Planned.** The **Windows** track is a handful of concrete gaps, not a rewrite:

- **Exe-relative module directory, on every platform.** `compileDefaultSysmoddir`
  bakes one POSIX path (`/usr/share/jennifer/modules`,
  `internal/module/sysmoddir.go`) into every binary, so the modules a release
  archive ships are found only through `JENNIFER_SYSMODDIR`: an unpacked Linux
  or macOS tarball runs, but `import "name.j";` fails, and on Windows the path is
  meaningless. Add a layer that looks next to the binary, resolved from
  `os.Executable()` through `filepath.EvalSymlinks` (a Homebrew or `/usr/local/bin`
  symlink points into the real prefix):
  - `<exe dir>/share/jennifer/modules`, the release archive layout (`jennifer`
    and `share/` side by side);
  - `<exe dir>/../share/jennifer/modules`, a prefix install (`/usr/local`,
    `/opt/jennifer`, Homebrew).

  Precedence: `--sysmoddir` > `JENNIFER_SYSMODDIR` > exe-relative (the first
  directory that exists) > the compile-time default. The binary's own modules
  come before `/usr/share`, so a newer archive unpacked on a host with an older
  distro package does not load the older modules; for a distro install the
  `../share` candidate is `/usr/share/jennifer/modules` anyway. Report the layer
  as a new `Source` (`exe`) in `meta` and `jennifer version -v`. The `M21.13`
  installer's `JENNIFER_SYSMODDIR` stays the explicit override. `jennifer-tiny`
  takes the same layer where TinyGo provides `os.Executable`, else keeps the
  compile-time default. Tests: a relocated archive (binary and `share/` copied to
  a temp directory) resolves its modules with no env var; a symlinked binary
  resolves through the link; an env var still wins. This makes AppImage
  unnecessary for the "unpack anywhere" case.
- **Per-OS golden strategy.** `examples/expected/osinfo.txt` is the sole
  platform-pinned golden (pins `linux` / `amd64` / `/` / `:`, compared byte-exact in
  `cmd/jennifer/examples_test.go`); add per-OS expected-file selection or a
  `runtime.GOOS`-gated skip for the osinfo canary (already flagged at
  `examples/osinfo.j`).
- **`fs.chmod` / `fs.chown` on Windows.** Define the Windows behaviour (a friendly
  catchable error is acceptable; the `chown` test is already Linux-gated), and
  document that signal-based graceful shutdown is limited on Windows
  (`signal_other.go` stubs `os.catchSignal`).
- **A `windows-latest` CI test job** running `go test ./...` so Windows correctness
  is verified (the exec suite self-skips off Linux; the osinfo golden is
  the known failure the item above resolves); once green, move windows/amd64 out of
  the `build-unsupported` matrix into the supported set and drop the "unsupported"
  labelling for that arch.

**Requires:** none.

### M35.2 - macOS: promote to supported (was M34.2)

**Planned.** The parallel case: the same "already ships unsupported, promote it"
shape as `M35.1`, and simpler: the exe-relative module directory from `M35.1`
covers the tarball and Homebrew layouts, and its separators / EOL / `$HOME`
match Linux. A `macos-latest` CI test job running `go test ./...` verifies
correctness (reusing the per-OS osinfo golden strategy from `M35.1`); once green,
move darwin/amd64 + darwin/arm64 out of the `build-unsupported` matrix into the
supported set and drop the "unsupported" labelling. **Requires:** none.

---

## Long horizon

Ideas *beyond* 1.0.0 - embedding, a WASM runtime, specialised-domain
libraries, and smaller possibilities - live in the
[beyond-1.0.0 idea collection](horizon.md), so this file stays focused on the
road to 1.0.0.
