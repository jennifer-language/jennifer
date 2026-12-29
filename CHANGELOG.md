# Changelog

User-visible changes to the Jennifer interpreter, its built-in libraries and
its bundled modules in the current release. Earlier releases are described in
the release notes of each tag at
<https://github.com/jennifer-language/jennifer/releases>. Versions are the git
tags (bare semver, no `v`). Each `(Mxx.n)` reference points at the entry in
[docs/roadmap.md](docs/roadmap.md) (or [docs/milestones.md](docs/milestones.md)
once the release is tagged) that explains the change in depth.


## 0.32.0 (unreleased)

Milestone M33.

### Added

- Generic functions: `func maxOf[T ordered](a as T, b as T) as T` works for every
  type its constraint admits. A call binds `T` from its arguments, or names it
  where they do not say, `quicksort[int]([])`; `ordered` and `number` allow the
  comparison and arithmetic operators, and the body is checked against them at
  load (lint L126) (M33.1).

- Variadic functions: `func sum(...xs as list of int)` collects the remaining
  arguments of a call into a list, and `sum(...$list)` passes one. A signature may
  be variadic, `func(...list of int) as int`; `docblock` reads `@param ...xs {T}`
  (M33.2).

- `os.SpawnOptions{stdio: "conn"}` makes a child's stdin and stdout a
  `net.Conn`, `Process.conn`, to speak a protocol with it (`ssh -W`,
  `docker system dial-stdio`); `net.closeWrite` ends the sending direction of
  any connection while its answer is still read (M33.16).

- `http` over a Unix socket, `http.Options.socket` (`unix:/var/run/docker.sock`),
  and over a connection the caller opened, `http.connectOver(conn, url)`: a
  child's, a tunnel's. `net.ConnectOptions.serverName` is the name TLS verifies
  when the connection was not dialled to it, so TLS also runs over a `unix:`
  socket (M33.17).

- `httpd` sends a response in parts, `httpd.respondStream` with `write`, `flush`
  and `close` (server-sent events, large downloads), and hands a connection to
  the program for another protocol, `httpd.upgrade`. `httpd.Options.maxStreams`
  (256) bounds both; they hold no in-flight slot (M33.5).

- Mutual TLS: `net.TLSOptions.certPem` and `keyPem` are the certificate a
  client presents to a server that asks for one, in every module that takes a
  `net.TLSOptions`; `http` drops it on a redirect to another origin.
  `sql.Options` has `caCert`, `certPem` and `keyPem`, so MySQL can use a private
  CA too (M33.31).

- The limits of a `sql` connection pool are options, `sql.Options.maxOpen`,
  `maxIdle`, `maxLifetimeMs` and `maxIdleTimeMs`, and `sql.stats` reports how
  full it is and how often calls waited (M33.14).

- `net.TLSOptions.allowInsecureRsaKeyExchange` reaches devices that speak only
  TLS 1.2 with RSA key exchange, which Go stopped offering (`tls: handshake
  failure`); it works in every module that takes a `net.TLSOptions` (M33.29).

- `compress.unpack` reads CCITT Group 4 (`"ccittg4"`, with
  `UnpackOptions.columns`, `rows`, `blackIs1` and `byteAlign`) and byte runs
  (`"packbits"` as in TIFF, `"runlength"` as in PDF), and
  `binary.reverseBits` mirrors the bits of every byte (M33.24).

- `resque` reads and writes php-resque's jobs (M33.30): `resque.enqueueNamed`
  queues a job with named arguments and returns its id, `resque.namedArgs`
  reads them, and `Job` has `id` and `raw` (the envelope as popped). `enqueue`
  still writes Ruby-resque's positional form.

- `jennifer fix DIR` also takes the scripts whose `#!` line runs `jennifer`
  or `jennifer-tiny`, whatever their name; it skipped a `bin/serve` without
  the `.j` extension.

### Changed

- A `sql.Connection` opens at most 20 connections, keeps as many idle, and
  closes one after 30 minutes, or 5 minutes idle; it opened any number, kept 2
  and never replaced one. A program that holds more than 20 cursors or
  transactions at once raises `sql.Options.maxOpen` (M33.14).

### Removed

- What 0.31.0 deprecated (M33.21). Lint names each replacement (L302), and
  `jennifer fix -w` rewrites the calls.

  | Gone | Instead |
  |---|---|
  | every `xWith` that only added options, in the libraries and bundled modules (`json.decodeWith`, `os.spawnWith`, `net.connectWith`, `jwt.verifyWith`, ...), `csv.*Dialect`, `oauth.discoverTls` / `discoverMetadataTls` | `x`, with the options as its optional last argument |
  | `net.connectTLS`; `net.startTLS(conn, net.TLSOptions)`; `serial.open(path, baud)` | `net.connect` with `tls: true`; the TLS options in a `net.ConnectOptions`; `serial.Options{baud: ...}` |
  | `barcode.defaults`, `plot.defaults`, `ical.calendar`, `password.schema` | the struct's literal without fields |
  | `webapi.install` | `webapi.attach` |
  | `orm.notNull`, `unique`, `autoIncrement`, `withDefault`; `orm.count`; `orm.dropIndex` | `orm.ColumnOptions`; `aggregate` or `countRows`; `dropIndexOn` |
  | `webhook.stripeSign` / `stripeVerify` / `slackSign` / `slackVerify` / `timestampedSign` / `timestampedVerify` | `signStripe`, `verifyStripe`, `signSlack`, `verifySlack`, `signTimestamped`, `verifyTimestamped` |
  | `http.sendDigest`, `label.text` / `barcode`, `mime.multipart`, `plot.save`, `screen.newScreen`, `totp.uri`, `bloom.merge` | `sendDigestAuth`, `textAt` / `barcodeAt`, `multipartOf`, `writeFile`, `buffer`, `keyUri`, `union` |
  | `acme.pollAuthorization` / `finalize`, `jwt.verifyLeeway`, `mqtt.publishRetain` / `publishBytesRetain` / `publishQos1` | `waitAuthorization` / `finalizeOrder`, `verify` with `Policy{leewaySec}`, `publish` / `publishBytes` with `PublishOptions` |
  | the fields `acme.AcmeError.retryAfter`, `jwt.Policy.leeway`, `mqtt.Options.keepalive`, `ratelimit.Limiter.window`, `ratelimit.Result.retryAfter` / `resetSeconds`, `web.CookieOptions.maxAge`, `web.CorsOptions.maxAge` | `retryAfterSec`, `leewaySec`, `keepaliveSec`, `windowSec`, `retryAfterSec` / `resetSec`, `maxAgeSec` |

- **Breaking:** a function parameter may not share its name with a top-level
  variable or constant: the program is refused at load, like every other
  shadowing. A test overlay shares its module's scope, so a top-level `def` in
  a `_test.j` clashes with a parameter of the module too (M33.21).

### Fixed

- `http.exchange` reopens the connection right after an `exchange` that failed;
  within 10 ms it threw `"closed"` instead.

- `tengine.add` keeps a `{{ define }}` that has the source's own name. Since
  0.27.0 the blank text around it replaced it, so
  `add(set, "main", '{{ define "main" }}...{{ end }}')` rendered as nothing.
  Such a define beside other text throws `"tengine"`, as in Go.

- `resque.fail` records a reserved job's payload unchanged. Its arguments had
  become strings and php-resque's `id` was lost, so a retry from the failed
  list ran a different job (M33.30).
