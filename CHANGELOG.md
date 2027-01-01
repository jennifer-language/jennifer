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

- `web` handlers respond in parts: `web.stream(ctx, status, contentType)`, and
  `web.events(ctx)` for server-sent events, return a `web.ResponseStream` for
  `write`, `writeBytes`, `flush` and `close`. A client that leaves is not a
  handler error. `httpd.maxStreams(srv)` and `httpd.streamEnded(stream)` help
  other serve loops do the same (M33.6).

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

- `Options.deadlineMs` in `http`, `redis`, `amqp` and `memcache` bounds a call as
  a whole, kind `"timeout"`; `timeoutMs` bounds a stall only. In `http` it covers
  redirects, retries and the whole stream of `openStream` and `sse.open`. The
  default is none. `transport.deadlineIn` and `timeLeft` do the same for other
  modules.

- `httpd.Options.maxQueued` bounds the requests waiting for an in-flight slot
  (default 4 x `maxInFlight`, at least 1024; past it `503` with `Retry-After`)
  and `maxConnections` the open connections (default 10,000).

- `time.isoWeek` and `time.isoWeekYear`, the ISO 8601 week of a time and the year
  it belongs to, and the layout codes `%V` and `%G` for `time.format` (M33.33).

- Calendar arithmetic in `time` (M33.33): `date`, `dateTime` and `fromIsoWeek`
  build a time from numbers, `addDays`, `addMonths` and `addYears` step it at the
  same wall clock, `startOf` gives the start of its day, ISO week, month or year.
  All take a zone, by IANA name with its daylight saving. `yearDay`,
  `daysInMonth` and `isLeapYear` answer the rest.

- `io.capture(f)` returns what a function prints, for a test, a page or a mail
  (M33.34).

- `httpd.formFields` parses an urlencoded body once per request, which
  `web.form` and `formValue` now use; `meta.signatureMain` gives the type of a
  function of the entry program.

- `jsonrpc.dispatch(requestBody, methods)` answers a request from a table of
  methods. Prefer it to `handle`, through which a client can call every top-level
  function with one `json.Value` parameter.

- `http.exchangeBytes` is `exchange` with `bytes` bodies; `zmq.acceptConn` and
  `handshakeOn` split `accept`, so a silent peer does not hold up the others;
  `ldap.escapeDnValue` escapes text for a DN; `snmp.Options.maxWalkBytes` caps a
  `walk` (64 MiB); `smtp.SmtpError` and `s3.S3Error` have `text`, the server's
  whole message.

- Lint `L127` (bidi-control, warning) finds invisible characters that change the
  direction text is shown in, and `L304` (misplaced-requirement-header, error) a
  `# pragma-jennifer-*` line after the first statement.

- `jwt` signs and verifies `ML-DSA-44`, `ML-DSA-65` and `ML-DSA-87` (RFC 9964),
  quantum-resistant, with raw or PEM keys and with `AKP` keys from a JWKS;
  `crypto.jwkPublic` and `crypto.jwkToPem` convert ML-DSA keys (M33.35).

- `acme` orders a certificate profile, `acme.OrderOptions.profile`, from those the
  CA offers in `Client.profiles`; takes ML-DSA account keys; and
  `acme.fetchCertificate` returns a chain with the URLs of its alternates, the
  landmark-relative certificate of a Merkle Tree CA among them (M33.36).

### Changed

- A `sql.Connection` opens at most 20 connections, keeps as many idle, and
  closes one after 30 minutes, or 5 minutes idle; it opened any number, kept 2
  and never replaced one. A program that holds more than 20 cursors or
  transactions at once raises `sql.Options.maxOpen` (M33.14).

- **Breaking:** in the language and its libraries:

  | Where | Now |
  |---|---|
  | map reads | a key of another type than the map's is an error, as in a write: `$m[1.0]` on a `map of int to string`, and in `maps.has`, `get`, `delete` and `without`. `maps.intersect` refuses maps of different key types |
  | `lists.push`, `lists.concat`, `maps.merge` | check the declared types, as `$xs[] = v` does |
  | `# pragma-jennifer-*` | refused below the first statement; it was a plain comment there, so its requirement went unchecked |
  | `task.cancel` | wakes `os.wait`, `os.waitBytes` and `fs.next`, kind `"cancelled"`, and in `os.run` / `runBytes` kills the child. A deferred call is exempt, and so is a wait for a child the program has asked to end |
  | `httpd` | answers `400` and closes for `Transfer-Encoding` beside `Content-Length` or in HTTP/1.0, a folded `Content-Length` and a malformed host; closes after every chunked HTTP/1.1 request. `accept` in a cancelled task throws `"cancelled"`. `etag` ignores an unquoted `If-None-Match` |
  | `crypto` | a PEM key is one block of a type the function takes, with nothing after it, and at most 16 KiB. `jwkToPem` refuses EC coordinates that are not full size and RSA numbers with a leading zero byte |
  | `encoding.fromText("ascii85", ...)` | takes the canonical text only, as base64 does |
  | `asn1.sequence`, `set`, `tagged` | throw `"limit"` past the depth `encode` writes |
  | `archive` | refuses a member named `.` or with a control character in its name; `pack` takes a `mode` of 0 to `0o777` |
  | `sql` | `close` also closes cursors and rolls back open transactions; a timeout or pool limit too large to represent is an error |
  | `os.getEnv`, `getEnvBytes` | refuse a name no variable can have, as `os.hasEnv` does |
  | `xml` | names follow XML 1.0 in `decode` and the build functions |
  | `ml`, `math` | `predict` and `kMeans` throw on an overflow; `trainTestSplit` needs two rows; `math.log(x, 0)` throws |

- **Breaking:** in the bundled modules:

  | Module | Now |
  |---|---|
  | `pop`, `imap`, `ldap` | refuse APOP, CRAM-MD5 and SCRAM over an unencrypted connection to a remote host unless `allowInsecureAuth` is set. `auth: "auto"` uses SCRAM or the protocol's own login; CRAM-MD5 and APOP must be named |
  | `soap`, `jsonrpc`, `graphql`, `mcp`, `webdav` | refuse a `Cookie` (`webdav`: a `Proxy-Authorization`) over plain `http://` to a remote host, as other credentials |
  | `uri` | a space, control character or backslash is kind `"uri"`: percent-encode it. In `http` a redirect to such a URL is a malformed answer |
  | `idna` | refuses a label that is not NFC, begins with a combining mark or has compatibility characters. Compose first: `strings.normalize("nfc", $domain)` |
  | `http` | refuses white space around a chunk size. A redirect that turns a `POST` into a `GET` drops the `Content-*` headers |
  | `rest` | the `message` of an `HttpError` holds at most 500 characters of the body; `body` holds all of it |
  | `mqtt`, `amqp`, `zmq`, `websocket` | end the connection for packets and frames their protocol forbids; some were skipped before. `amqp` also refuses a frame-max under 4096 and a NUL in `user` or `password` |
  | `memcache` | refuses a negative `ttlSec`; use `delete` |
  | `acme` | throws for an HTTP status RFC 8555 does not name and for a certificate that is not PEM |
  | `dotenv` | a file that is not UTF-8 is kind `"dotenv"` |
  | `web.serveOn` | returns only when its server is shut down and throws any other `accept` error |
  | `html.parse` | implies the end tags HTML lets a document leave out: `<li>a<li>b` is two items; also `dt`, `dd`, `td`, `th`, `tr`, `option` and a `p` before a block |
  | `ical`, `vcard` | refuse a control character other than tab, a line break in a value that cannot hold one and a misplaced quote. `ical` also checks alarms, `VALUE` and the `BY*` items of a rule |
  | `feed.parse` | refuses markup that is not escaped in any text element of RSS or Atom, and an unknown `type`. Atom content of an XML type is its element's markup, not its text |
  | `jsonrpc.handle` | calls only functions declared with exactly one `json.Value` parameter; generic, variadic and optional ones are `-32601` |
  | `label` | sizes are 0.001 to 10,000 mm, a ratio 1 to 100. `checkDigit` is refused on EAN, and by the ZPL render for any pair but `mod10` on `itf` and `mod43` on `code39` |
  | `font.parse` | refuses a malformed `CFF ` table and a format-4 character map with a wrong `length` |
  | `pdf`, `plot`, `screen` | `pdf.info` refuses an empty key or U+0000; `plot` a side over 100,000 or a `fontSize` over 1000; `screen.buffer` more than 4,194,304 cells |

- **Breaking:** new or lower limits, kind `"limit"`:

  | Module | Limit |
  |---|---|
  | `markdown`, `myst`, `rst` | a source of 2,097,152 characters (was 4,194,304) |
  | `markdown`, `myst` | 200,000 lines; 100,000 nodes and 100,000 inline tokens in a paragraph (were 200,000); `myst` directives 4,194,304 characters together |
  | `pop`, `imap` | 1,000,000 messages or response lines |
  | `mime.parse` | 100,000 header lines, 1 MiB for a header field |
  | `ldap` server | a request of 256 KiB, 1000 filter items or attributes, 30 s of a search without a match |
  | `archive.unpack` | a zip of 2 x `maxEntries` + 1024 records, directories included |
  | `sse`, `redis`, `zmq`, `cron` | 65,536 `data` lines in an event; 64 KiB for a reply line; 64 KiB for a command; 1024 characters |

- Growing a string is linear: `$s = $s + $x`, `$s = "{$s}..."` and the same
  through a field or an index write behind the old text instead of copying it.
  100,000 appends of one character take about 0.1 s, before 2 s with `+` and 16 s
  with an interpolated string.

- An allocation budget counts what `$s = $s + $x`, `$xs = lists.push($xs, $x)` and
  `$b = binary.concat($b, $x)` add in place, so such a loop ends in `"limit"`.

- `jennifer fmt` keeps a `/* */` comment after a statement on its line. `fmt -w`
  and `fix -w` leave a file alone, with exit 1, when it changed on disk after
  they read it.

- `jennifer profile --out` refuses a name ending in `.j`. `--format=trace` writes
  compact JSON and says how many calls past 2,000,000 are left out; `--sample`
  holds at most 500,000 stack statements. The REPL ends with exit 1 on a
  submission over the source size cap.

- `include`, `import`, `fs.realpath` and `kv` store paths resolve a symlink before
  the `..` that follows it, as the OS does.

- `httpd` answers `413` from the declared `Content-Length`, before it reads the
  body.

- `fs.watch` caps a tree at the entry limit of `fs.walk`, kind `"limit"`;
  `yaml.decode` applies `maxNodes` before it parses.

- `stats.mode` and `modes` count `1` and `1.0` as one value.

- `ansi`: a colour or style inside another returns to the outer one,
  `ansi.red("a " + ansi.blue("b") + " c")`.

- `pop`, `imap`, `smtp`, `acme` and `s3` show server text in an error message as
  one line of printable ASCII of bounded length.

- `markdown.write`, `myst.write` and `rst.write` convert footnotes between the
  formats, and keep more text under `onLoss: "drop"`. `myst` warns of a repeated
  label and gives it an id of its own (`a-2`). `doctree.fromHtml` makes an element
  outside its parent a paragraph, and `doctree.renderText` shows a control
  character as U+FFFD.

- Faster: `lists.unique` on lists, maps and structs, `decimal` on very long
  values, `ipnet.scope` and its predicates (about 50 times), `barcode` QR codes
  (3 times), `ldap`'s server, reads in a task from a `net.Conn` whose bytes have
  arrived (up to 3 times), `http.readStream` on chunks, whatever the number of
  headers, and writes to a `kv` file nobody else changed.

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

- Input that took minutes or gigabytes now takes time in proportion to its
  length or ends in `"limit"`: in the parser (long chains of string literals,
  nested interpolated strings), a recursion that copies nested values, `regex`
  Unicode classes, `compress.unpack("ccittg4")`, oversized RSA keys, `pop`,
  `smtp`, `mime`, `html`, `markdown`, `rst`, `docblock`, `barcode`, `plot`, and in
  lint, `fmt`, the language server and the REPL.

- A long string is no longer kept in memory after its last use because it was
  sliced or searched by position.

- Error, lint and debugger output shows Unicode bidirectional controls in a
  source line as `\uXXXX`, so they cannot reorder the text on a terminal.

- `net.connect` to a name with several addresses gives each a share of the time,
  so one dead address does not use it all; `net.sendTo` takes an address of the
  socket's family. A `net.readN` or `readAll` retried after a timeout no longer
  copies the part already read. `net.setReadDeadline` on a UDP socket could be
  undone by a cancelled `recvFrom`.

- `httpd`: a client that fails a TLS handshake no longer writes a line to the
  program's stderr.

- `i2c` calls that waited while the bus was closed throw kind `"closed"`.

- `==` on equal `asn1.Value` trees deeper than 1000 levels was `false`.

- `fs.watch` no longer reports a directory's whole content as deleted while it
  cannot be read, and `fs.list` stops at its entry cap instead of reading the
  whole directory first.

- `strings.upper`, `strings.lower` and `regex.escape` keep to the 256 MiB result
  cap.

- `sql` reads a MySQL row whose first column is 16 MiB or longer, and a
  transaction deadline no longer aborts a connection whose statement just
  succeeded.

- `ml.featureImportances` is the same on every run under a fixed `math.randSeed`,
  and `stats.median` no longer overflows on very large values.

- `kv.openFile` refuses an expiry with leading zeros as a damaged file.

- `mqtt`: `publish`, `subscribe` and `ping` work while another task waits in
  `receive`. `redis`: `subscribe` and `unsubscribe` work while another task waits
  in `receiveMessage`. `amqp`: a cancelled `waitConfirm` no longer blocks every
  other task using the connection.

- `http.exchange`: a body that is not UTF-8 leaves the session usable.

- `snmp` request ids and the `ntp` request timestamp come from the system's random
  source; `ntp` no longer sends the local time.

- `mime` changed CRLF to LF in the data of parts that are not text; `encode` now
  checks a boundary set on the struct. `imap` refuses a flag that would end its
  flag list. `s3` signs the endpoint's host in lower case, as it is sent.

- `dotenv`: trailing white space on the first line of a multi-line value was lost,
  and `KEY= # note` read as `# note`.

- `flatdb.save` that lost its lock to another writer throws instead of replacing
  that writer's file.

- `html.renderXhtml` wrote `script` and `style` text holding a CDATA section
  unescaped even with markup outside it, which could end the element.

- `doctree`'s PDF lost the tabs in a code block; they are expanded to every fourth
  column.

- `semver.subset`, `gtr` and `ltr` on ranges with prereleases or exclusive
  bounds. `screen.decodeKey` returned an encoded C1 control as a printable
  character. A small `label` size no longer reaches a cab printer in exponent
  notation.

- `myst.write` and `rst.write` lost or changed raw HTML, local contents lists,
  table titles, figure targets, inline targets and symbol footnotes;
  `markdown.write` a wrapped line of `=`. The size of a tagged `doctree` PDF no
  longer explodes with a long link.

- Lint `L104` on a thrown field, element or module function result typed `Error`;
  `L119` taking the `@return` of an earlier function; `L125` on a callback set by
  the struct literal.

- The language server's rename and references mixed up a type, an enum variant
  and a function of the same name. `jennifer fix` damaged a file that starts with
  a byte order mark. Breakpoints were one line off in debug clients that count
  lines from 0.

- The released `jennifer-tiny` records the TinyGo version it was built with;
  `meta.TOOLCHAIN` and `version -v` said "version not recorded".
