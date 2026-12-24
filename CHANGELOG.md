# Changelog

User-visible changes to the Jennifer interpreter, its built-in libraries and
its bundled modules in the current release. Earlier releases are described in
the release notes of each tag at
<https://github.com/jennifer-language/jennifer/releases>. Versions are the git
tags (bare semver, no `v`). Each `(Mxx.n)` reference points at the entry in
[docs/roadmap.md](docs/roadmap.md) (or [docs/milestones.md](docs/milestones.md)
once the release is tagged) that explains the change in depth.


## 0.31.0 (unreleased)

Milestone M32.

### Added

- `jennifer doc NAME` prints a symbol's signatures, summary, parameters,
  errors and examples, or a library's or module's surface, from the
  `symbols.json` installed with the binary (`--index FILE` for another):
  an exact name, else a unique prefix, else the candidates and exit 1
  (M32.14).
- `orm` (M32.28): `ColumnOptions` (`notNull`, `unique`, `autoIncrement`,
  `maxLength` for `VARCHAR(n)`, `hasDefault` / `default`, `defaultNow`,
  `references` a `ForeignKey` with `onDelete` / `onUpdate`) as `column`'s
  optional last argument; `ColumnKind.Time`; `CreateOptions{ifNotExists}`,
  `DropOptions{ifExists}`, `ForeignKeyOptions`; `upsert` options
  (`keep`, `doNothing`), `WriteOptions{nulls}` for writing NULL,
  `WhereOptions{allRows}` / `UpdateWhereOptions`, `JoinOptions{pairs}` for
  more column pairs in a join, `selectAs`, `selectLength`, `countRows`.
- `sqlmigrate` (M32.28): the SHA-256 of each applied migration's `up` is
  recorded, and `Migration.run as func(sql.Tx) init null` is a data step run
  after `up` in the same transaction under the lock; left out or `null`,
  there is none (M32.35).
- CI runs the `orm` and `sqlmigrate` database tests against MySQL 8.4,
  MariaDB 11 and PostgreSQL 17 (`test-db`); they never ran there before.
- `strings.normalize(form, s)` and `strings.isNormalized(form, s)`: Unicode
  normalization forms NFC, NFD, NFKC and NFKD (Unicode 17.0.0), in both
  binaries (M32.21).
- `os.listEnv(prefix?)` returns the names of the set environment variables,
  sorted, optionally only those starting with a prefix (M32.27).
- `maps.get(m, key, fallback)`: the value under `key`, else `fallback`, a
  copy either way; the fallback must be the map's value type (a runtime
  error, and L110) (M32.39).
- `lists.runs(xs)`: the list cut into maximal runs of equal adjacent
  elements (`==`, as `lists.unique`), in order; `[]` gives `[]`; O(n), in
  both binaries (M32.40).
- `math.powInt(base, exp)`: an exact `int` power by squaring;
  `powInt(0, 0)` is 1, a negative `exp` throws `"value"`, a result past
  `int` throws `"runtime"` (`integer overflow`, as `*`), in both binaries
  (M32.41).
- `for (def v in $ch)` over a `channel of T`: each pass receives one value,
  and the loop ends when the channel is closed and drained, and only then.
  A `"closed"` thrown by the body propagates; `break` leaves the channel
  open; the receive is a cancellation point. Lint (L110 / L111) types `v`
  as `T`. It replaces the `while` / `try` drain idiom (M32.37).
- `args.Result.commands`: every subcommand word chosen, outermost first
  (`["user", "add"]`); `args.dispatch` takes a handler keyed by that path
  (`"user add"`) (M32.29).
- `web.csrfCheck` reads the `csrf` field of a `multipart/form-data` body
  (an upload form), not only of a urlencoded one (M32.30).
- `orm.ColumnOptions.exact`: a `String` compared and sorted by code point on
  both servers (`COLLATE "C"`, `utf8mb4_0900_bin`: NO PAD, so trailing
  spaces count; MySQL 8.0.17+, MariaDB 11.4.5+), whatever the database's
  collation (M32.31).
- `orm.alterColumn(schema, name, kind, opts?)`: change a column's kind,
  length, collation, `NOT NULL` and default in one statement, from the
  table's current schema; `Bytes` and `String` convert as UTF-8 on both
  servers, an auto-increment column keeps it with `autoIncrement: true`
  and throws `"orm"` without (M32.32).
- `orm.JoinOptions.schema`: the joined table's schema, whose kinds convert
  `where` values on its columns and read its result columns; `joinRelation`
  passes the target's (M32.36).
- `os.SpawnOptions.stdin` (`"null"`, `"inherit"` or a file) and `input`:
  bytes fed to a spawned child's stdin from a goroutine, then closed, so
  input combines with `os.waitTimeout` and `os.kill` (M32.34).
- Lint L124 (info) names each security opt-out a program sets to a literal
  `true`: an `allowInsecure...` option or `skipVerify` (M32.23).
- `dotenv.resolveFiles(env, Options?)` replaces each `NAME_FILE` variable by
  `NAME` with the content of the file it names (the Docker / Compose secrets
  convention), one trailing newline dropped, under the same file checks
  (M32.23).
- `kv.update(store, keys, fn)` reads and writes several keys in one step
  under the store's lock, one flush on an `openFile` store: `fn` gets the
  present values and returns a `kv.Update{set, delete, ttl}`. A call on the
  store from inside `fn` throws instead of deadlocking (M32.22).
- Func literals: `func(n as int) as int { return $n * $k; }` in expression
  position is an anonymous function. It captures a copy of the enclosing
  locals its body reads when the literal is evaluated (read-only in the body);
  globals are read live. `jennifer fmt`, `lint`, the debugger and coverage
  handle literal bodies (M32.4). At the REPL, which does not resolve its
  input, a literal inside a function or block of an input is refused, as is
  a top-level literal whose parameter or local reuses a global's name.
- An optional last parameter of struct type: `func decode(text as string,
  opts? as Options)`. Left out, it is `Options` made without fields. A
  signature marks the slot as `func(string, Options?)`; docblocks tag it
  `@param opts? {Options}`; lint L109 accepts both arities (M32.13). The type
  must be a struct, in a parameter and in a signature's slot alike: a scalar,
  list, map, enum, library object (`json.Value`) or handle (`fs.File`) is a
  load error.
- Struct field defaults: `level as int init 6` on a struct or enum variant
  field. A literal may leave the field out and `def x as T;` takes the default;
  an explicit `0` stays 0. The default is a constant (a literal, `def const`,
  enum variant, or list, map or struct literal of those), checked at load,
  where defaults whose literals leave out a field leading back to them are
  refused, and a literal in a default with an unknown or missing field is
  refused as any other literal is. `jennifer lint` checks a default as it
  does other expressions (L106, L112, L113, L114) and reports a left-out field only when it has no
  default (L113), so `init 0` makes a field optional in a literal; hover,
  `jennifer doc --json` and `symbols.json` (a `default` member per field)
  show it (M32.12).
- An optional callback (M32.35): `null` binds to a func type, as a field
  default (`cb as func(int) init null`), in a literal (`T{cb: null}`), by
  assignment, in a `def` and as an argument to a `func(...)` parameter of a
  user or module function; every other type still refuses it. A call through
  the null func throws `"runtime"` naming the variable, field or element
  (`` `$x.cb` is null: no function was assigned ``, `$fs[0]`) before its
  arguments are evaluated. Lint L125 (warning) reports a call through a func
  that may be null (a field declared `init null` or set to null, a variable
  with no or a null initializer or given null, a global set to null in any
  function or func literal) on a path no `!= null` test or early `return` /
  `throw` guards, followed within one function; a func literal does not
  inherit what is known of a global where it is written, since it reads the
  global when it runs. L110 / L111 accept the null bindings.
- `webapi.attach(app, api)` registers the API's routes with a guard it builds
  itself, holding the `Api` as it is then: no guard function in the program.
  `webapi.install(api, app, guard)` is deprecated (lint L301) and removed in
  0.32.0; `jennifer fix` rewrites it where the two provably behave alike
  (the variable assigned no more after the call, a guard that only calls
  `webapi.guard`) and lists every other call (M32.17).
- `web` routes, middleware, the not-found handler and the error hook take
  func literals: a factory such as `listing(db, path) as func(web.Context)`
  returns a handler that captures its configuration at registration, with
  no top-level `def` (M32.18).
- `args.dispatch` handlers may be func literals that capture a setting the
  program computed before dispatch (M32.19).
- `jennifer lint` reports a struct field default that builds itself without
  end (L122, an error), as `jennifer run` refuses it at load, and a field
  access to a field the struct does not have (L123), which `run` throws at.
- `doctree.transformKinds(tree, fn, kinds)`: `transform` for the named node
  kinds only, keeping every subtree without them as it is, so a rewrite that
  touches a few nodes of a large tree is much cheaper than `transform`
  (M32.10).
- `doctree.dropAt(tree, at)`: the tree without the member a pointer from
  `losses` or `difference` names (a child, attributes, a metadata field or
  `extra` key, a field set to its zero; a `kind` takes its node), the tree
  itself when it names nothing that can go; what the text writers leave out
  under `onLoss: "drop"` (M32.11).
- `plot.gantt(tasks, opts?)` draws a schedule of `plot.Task`s: one row per
  task along a date axis, sections in a column on the left, progress as the
  darker part of a bar, milestones as diamonds and `after` links as arrows;
  a bad id, date, progress, link or a cycle of links throws `"value"`, and
  an option it draws nothing with (`color`, `xLog`, `yLog`, `xDate`,
  `legend`, `legendPos`, `barMode`, `barLabels`) set to other than its
  default throws `"plot"` naming it (M32.33).
- Every subcommand takes `-h` / `--help`: its usage on stdout, exit 0.
  `jennifer help <command>` prints the same; the general help says so.
  `jennifer serve --vendor DIR` sets the vendor root as `run` does.
- Each release carries the VS Code extension as
  `jennifer-vscode-<version>.vsix` with a `.sha256`. It holds the language
  client, so `code --install-extension` installs it without npm, in VS Code,
  Code - OSS and VSCodium.
- The Windows release zip carries the bundled modules in `modules/`; point
  `JENNIFER_SYSMODDIR` at that folder.

### Changed

- A top-level `$v = f(..., $v, ...)` hands `$v` to `f` without a copy when
  nothing the call runs can reach the global `$v` (no function it reaches
  names it, calls a function value or a callback builtin, or spawns), outside
  a `try`, in a program without a top-level `defer` (M32.38). 20,000 appends
  through `$xs = add($xs, $i)` at top level take 0.02 s instead of 11 s. Lint
  L205 no longer reports a function whose every call is such a move.
- JENNIFER.md is generated (M32.14): the hand-written language reference
  from `docs/jennifer-md/JENNIFER.template.md`, the library and module lists
  as an index of current names built from `symbols.json`, with a short note
  each where a trap or convention needs stating (`-- note:` in
  `internal/libsig`, `@note` in a module's docblock). 70 KB instead of
  97 KB, and it cannot drift: `make jennifer-md` writes it, and CI and the
  release fail on a stale copy. `jennifer doc NAME` gives the signatures the
  index leaves out.
- `orm` runs one schema on MySQL / MariaDB as on PostgreSQL, and its review's
  findings are fixed (M32.28). **Breaking:**
  - SQL and DDL: every identifier is quoted (index and constraint names
    too); on MySQL an unbounded `String` is `LONGTEXT` and `Bytes`
    `LONGBLOB` (existing tables keep their type: `ALTER TABLE t MODIFY c
    LONGTEXT`); a MySQL key, unique, indexed or foreign-key column must be
    a `String` with `maxLength` (not `Bytes`), a key at most 3,072 bytes,
    and an unbounded `String` takes no default, all refused before any SQL;
    names over 63 characters and `autoIncrement` on a non-`Int` column or
    with a default are refused.
  - Values: `Bool` is `"true"` / `"false"` both ways on both dialects (MySQL
    no longer returns `1` / `0`) for a column of the query's schema or of a
    join's schema, also under a `selectAs` alias and through `MIN` / `MAX`;
    other result columns (`COUNT` / `SUM` / `AVG`, a column of a table joined
    without a schema) are the server's text. `Bytes` values are base64 in
    records (text kept in `Bytes` must be encoded). `Int` and `Float` values
    must be numbers (`"1abc"` throws; MySQL read it as 1), and a `Bool`
    default `"true"` / `"false"` (no longer `1` / `0` or other case) (M32.36).
  - Joins: a result column takes the kind of the column it projects, so a
    joined table's column no longer takes the kind of a base column of the
    same name; a `where` value on a column of a table joined without
    `JoinOptions.schema` throws `"orm"`; `countRows` of a distinct or grouped
    query over a join without a projection throws `"orm"` (M32.36).
  - `page` with a page size over 10,000 throws `"limit"`, not `"orm"`
    (M32.36).
  - Signatures, changed in place: `createIndex(schema, name, columns,
    isUnique)`; `dropTable(table, dialect, opts?)`, `dropColumn(table, name,
    dialect)`, `renameColumn(table, from, to, dialect)`,
    `addForeignKey(..., dialect, opts?)`; relations take the target
    `Schema` (`belongsTo` / `manyToMany` no longer assume a key named `id`).
  - Behaviour: `find` returns `{}` when no row matches; `select(q, [])`,
    `SUM(*)` and the like, duplicate result column names, `save` without a
    key, an unchecked `upsert` conflict column or `updateWhere` key, and an
    unknown relation in `with` throw; over 60,000 bound values is `"limit"`;
    many-to-many related rows hold the target's columns only (the join
    table's `id` no longer replaces the target's); `insertReturning` on MySQL
    returns the record's own key; `offset` without `limit` works on MySQL.
  - Deprecated, removed in 0.32.0 (`jennifer fix` folds or lists them):
    `notNull`, `unique`, `autoIncrement`, `withDefault`, `count`.
- `sqlmigrate` refuses an applied migration whose `up` changed and an
  applied version missing from the list, before anything runs (kind
  `"sqlmigrate"`); a tracking table from an older release gets its checksum
  column on the next run (M32.28). **Breaking** for a list that no longer
  holds every applied migration.
- `sqlmigrate` on MySQL / MariaDB runs each step with autocommit off, so
  after an implicitly committing DDL statement the rest of the step (later
  statements, `run`, the tracking row) still commits or rolls back
  together; a failing `run` used to keep its writes (M32.36).
- `sql.asString` of a timestamp keeps its fractional seconds (RFC 3339 with
  nanoseconds).
- The benchmark moved from `examples/benchmark.j` to `bench/` (M32.24), with
  `bench/run.sh` to run it under both binaries. Its new default, suite v5
  (also `--suite all`), scales each workload to about 200 ms and reports
  the median nanoseconds per operation with the minimum and maximum
  (`--target-ms`, `--runs`, `--format json`): JSON, markdown to HTML, regex,
  sorting, maps, string building, `fib` and `primes`. v1 to v4 stay frozen
  and runnable with `--suite v1` ... v4, one file per suite
  (`bench/v1.inc.j` ...); allocation tests now guard what v3 and v4 timed.
  Every report names the toolchain.
- `meta.TOOLCHAIN` and `jennifer version -v` give the toolchain that built
  the binary, as `go version` / `tinygo version` print it (with TinyGo's Go
  and LLVM versions) (M32.24).
- One meaning per value across the options (M32.20). **Breaking:** a
  `timeoutMs` of 0 on a module's handle (`memcache.Session`,
  `redis.Session`, `s3.Client`, `ldap.Conn`, `websocket.Conn`,
  `snmp.Client`, `zmq.Socket`) is now the module's default, as in its
  `Options`, not "no deadline"; set `math.MAX_INT` for none. A negative
  timeout there throws the module's kind before anything is sent. Each of
  these now throws the module's kind for a negative instead of reading it as
  0: `redis.Options.db`, `imap` `largerThan` / `smallerThan`,
  `mcp` `stdioTimeoutMs`, `web` `CorsOptions.maxAge` and `App.allocBudget`,
  `webapi` `Spec.rateLimit`; `doctree.PdfOptions.imageDpi` refuses 0 and a
  negative instead of falling back to 96. `soap`'s `maxBytes` 0 set on a
  `Client` is soap's 16 MiB default, as from `withMaxBytes(c, 0)` (it was
  `http`'s 64 MiB). `zmq` takes `math.MAX_INT` for `timeoutMs`,
  `maxMessageBytes` and `poll`, and a `Socket` with `maxMessageBytes` 0
  uses the 64 MiB default (it refused every message). `httpd`'s
  `respondTimeoutMs`, `bodyTimeoutMs` and `writeTimeoutMs` refuse
  `math.MAX_INT` by name: a server timeout is always bounded.
- `mcp`'s `stdioTimeoutMs` of `math.MAX_INT` waits without a limit; it
  overflowed (M32.20).
- `dotenv` reads every `.env` file with the checks of `fs.readSecretBytes`
  (mode 0600, owned by the caller or root; on a read-only mount only the
  write bits count) and refuses one that fails them with kind `"dotenv"`
  before any variable is set (M32.23). **Breaking:** a `.env` at 0644, the
  usual mode in a checkout (git stores no other), or one owned by another
  user is refused until `chmod 600` or
  `dotenv.Options{allowInsecureFiles: true}`, the new optional last argument
  of `read`, `load`, `readCascade`, `resolve`, `loadCascade` and `autoload`.
  A checked file with invalid UTF-8 is kind `"encoding"` (was `"fs"`).
- `redis`, `amqp` and `mqtt` refuse to send credentials over
  `transport.Security.None` unless the new `allowInsecureAuth` option field
  (default `false`) is set, as `smtp`, `imap`, `pop` and `ldap` do: a
  `password` for redis AUTH, a `user` or `password` for amqp's SASL PLAIN, a
  `username` or `password` in an MQTT CONNECT. The refusal is the module's
  kind, thrown before connecting. **Breaking:** a plaintext connection with
  credentials (a local broker, `amqp.options(host, user, password)`) needs
  `.Tls` or the opt-in (`amqp.withInsecureAuth(o)`, new).
- `os.spawn` refuses `os.SpawnOptions{group: true}` with `stdin: "inherit"`
  (`"runtime"`): the new group is not the terminal's foreground group, so the
  child stopped (SIGTTIN) at its first read of a terminal and never ended.
  **Breaking** for a spawn that combined the two.
- `s3` refuses an object key with a `.` or `..` segment (kind `"s3"`): a
  path-style URL resolves it, so `../other/k` could address another bucket,
  and percent-encoding is no way out (servers decode `%2E`; MinIO refuses
  both). Dots inside a segment are names as before.
- One name per operation (M32.13): a function that took tuning options under
  a second name, `x(a)` and `xWith(a, Options)`, is now `x(a, Options?)`.
  `json.decode($s, json.DecodeOptions{maxDepth: 8})`, `markdown.toPdf($md,
  o)`, `flatdb.save($db, o)`. 37 builtins (`json`, `xml`, `yaml`, `toml`,
  `asn1`, `cbor`, `msgpack`, `protobuf`, `compress`, `archive`, `decimal`,
  `images`, `ml`, `net`, `httpd`, `os`, `fs`, `heap`, `spi`, `sql`) and 38
  module functions (`acme`, `amqp`, `flatdb`, `jwt`, `label`, `ldap`,
  `markdown`, `myst`, `ntp`, `rst`, `s3`, `snmp`, `soap`, `webdav`,
  `websocket`, `zmq`); `csv.parseDialect` and its family become
  `csv.parse(text, d?)` and the like, `oauth.discoverTls` /
  `discoverMetadataTls` become `discover` / `discoverMetadata`. The old names
  still work, are deprecated (lint L301) and are removed in 0.32.0; `jennifer
  fix` rewrites them.
- `serial` and `net` follow (M32.26): `serial.open(path, serial.Options?)`
  replaces `open(path, baud)` and `openWith` (`open(path)` is 9600 8N1),
  `net.startTLS(conn, net.ConnectOptions?)` takes the handshake's
  `timeoutMs` and `tlsOptions` and replaces `startTLSWith` and the
  `startTLS(conn, net.TLSOptions)` shape, and `net.connect` with `tls: true`
  replaces `net.connectTLS`. The old names and shapes still work, are
  deprecated (lint L301) and are removed in 0.32.0; `jennifer fix` rewrites
  them. `imap`, `pop`, `smtp` and `ldap` use the new forms.
- `httpd.listen(addr)` is checked against the memory budget like
  `httpd.listen(addr, httpd.Options{})`: a budget lowered below the defaults'
  256 x 10 MiB with `setMaxBufferBudget` or `setMaxBufferBudgetFromRAM`
  refuses it instead of leaving it unchecked.
- Options and settings declare their defaults on the struct (M32.12): `T{}`,
  a literal leaving the field out and a left-out options argument get them,
  and `jennifer doc`, hover and `symbols.json` show them. A setting whose
  empty or zero value used to stand for the default now refuses it
  (breaking where `""` / `0` was written out); leave the field out instead.
  Libraries: `compress.PackOptions.level` `"default"` (`lzw` now takes
  `"default"`), `decimal.RoundOptions.mode` `"half-even"`,
  `fs.WatchOptions.intervalMs` 300, `heap.Options.order` `"min"`,
  `images.ResizeOptions.filter` `"catmullrom"`, `ml` `learningRate` 0.1,
  `os.SpawnOptions.stdout` / `stderr` `"capture"`, `serial.Options` `baud`
  9600, `dataBits` 8, `parity` and
  `flowControl` `"none"`, `stopBits` 1, `spi.Options` `speedHz` 500000,
  `bitsPerWord` 8; `archive.Entry.mode` 0o644, where an explicit 0 is now
  mode 0; `net.TLSOptions` / `httpd.Options` `minVersion` `"auto"` (TLS 1.2,
  or 1.3 with `keyExchange` `"hybrid"`, as `""` meant) and `keyExchange`
  `"default"`. Modules: `doctree.TextOptions` `bullet` / `headingStyle`,
  `doctree.NumberOptions.lastLevel` 6, the `markdown`, `myst` and `rst`
  `WriteOptions` (`bullet`, `emphasis`, `strong`, `headingStyle`,
  `headingChars`), `rst.Options.initialHeadingLevel` 1, `imap` / `pop`
  `auth` (`"login"` / `"user"`), `smtp.Options.clientName` `"localhost"`,
  `log.Logger` `level` / `format` / `sink`, `ratelimit`
  `algorithm` `"fixed"`, `s3` / `webdav` `PutOptions.contentType`,
  `totp` `digits` 6 / `periodSec` 30, `ntp` port 123, `snmp` port 161,
  `zmq.Options.mechanism` `"NULL"`, `mime.Part.encoding` `"7bit"`,
  `plot.RefLine.color`, `smtp.Options.auth` `"plain"` (an explicit `"plain"`
  without a user no longer sends `AUTH PLAIN`), and every `onLoss`: `"drop"`
  in `doctree.HtmlOptions` / `PdfOptions`, `"refuse"` in `TextOptions` and
  the `markdown` / `myst` / `rst` `WriteOptions`. An unknown `log` level /
  format / sink, `imap` / `pop` / `smtp` auth, `ratelimit` algorithm, `mime`
  encoding or `plot.RefLine.axis` throws instead of falling back. `plot`,
  `barcode`, `password.Schema`, `amqp`, `ical.Calendar.prodid` and
  `label.Label.quantity` declare the values their constructors set, so
  `T{}` works. Caps and timeouts keep `0` = the default.
- `barcode.defaults()`, `plot.defaults()`, `password.schema()` and
  `ical.calendar()` are deprecated (lint L301) for `T{}`, which they now
  return; removed in 0.32.0, `jennifer fix` rewrites them.
- An options argument whose `T{}` is the documented default is optional:
  `barcode.encode` / `svg` / `png`, the `plot` charts, every `totp`
  function taking `Options`, `doctree.renderHtml` / `renderText` /
  `renderPdf` / `renderPdfDoc` / `layoutPdf` / `number` / `fromHtml`,
  `markdown` / `myst` / `rst` `write` and `rst.parseChecked`.
- A function parameter that shares a global's name is deprecated (lint
  L301) and removed in 0.32.0, the last exception to no-shadowing;
  `jennifer fix` renames it to `<name>Arg` (`<name>Arg2`, ... when taken),
  with its docblock `@param` and every read and write in the body, and adds
  no version pragma (M32.25).
- `csv.Dialect` declares its defaults (`delimiter ","`, `quote '"'`), so
  `csv.Dialect{}` is standard CSV instead of a "bad delimiter" error.
- `doctree.PdfOptions` declares `pdfDefaults()` as its field defaults: a
  literal or `def` that leaves a field out gets the default page size,
  margins, fonts and sizes instead of zero.
- Modules that use an optional parameter, or call a builtin with its options
  argument, require 0.31.0 (`# pragma-jennifer-version`).
- `web` routes a request with less repeated work: the root route's pattern is
  not split again per request, and a path is split without a per-segment
  loop or a regex, so each request spends less interpreter time in routing
  (M32.16).
- PDF layout through `doctree` measures text with less repeated work: a
  standard-14 font check is one lookup, a width sum one loop per font, and a
  word is measured once per paragraph. The output is byte-identical (M32.8).
- `markdown.write` and `myst.write` take time linear in a paragraph's
  length (a long paragraph with inline markup was quadratic: 400 sentences
  took 16 s), escape text in one regex pass, and `doctree.fitTo` rebuilds
  a tree only when it holds something the target lacks; on the Jennifer
  book `markdown.write` takes 174 µs per node instead of 265. The output is
  byte-identical (M32.9).
- `rst.write` writes back every tree `rst.parse` builds from the M32.11 fuzz
  (8 seeds of 1,500 documents, none refused); a tree it cannot write is
  refused, naming the part where it can, and never written wrong. It writes
  option lists, `.. _id:`
  before a block with an `id`, `.. class::` for the classes a block's own
  markup does not write, a code directive's `:class:`, an empty definition, a
  run of maths as one directive and a paragraph's edge spaces. Under
  `onLoss: "drop"` the output is read back too and must hold the tree less
  what was left out, or the write is refused (M32.11).
- `rst.parse` reads as docutils does (M32.11): a list item with text after its
  marker is indented to that text, so `- a::` and `- .. code::` open their
  block on the item's first line and a line indented less ends the item; a
  section title or transition in a nested body is an error and leaves
  nothing (it was kept as a paragraph); a line opening another body element
  ends a definition list; a paragraph or quote of nothing (a lone `\`, an
  indented `----`) is left out; a paragraph with a class stays in a list item.
- Map reads, writes and key tests allocate nothing, and copying a map no
  longer re-encodes its keys, so map-heavy code and map copies run faster
  (M32.1).
- `jennifer fmt` counts what follows an operator's last operand on the line
  (the `) {` of an `if` header, a `;`), so a condition no longer ends at 101
  or 102 columns.
- `jennifer fmt` keeps a call whose last argument is a func literal on one
  line up to the literal's body when that fits, the body on its own lines
  and `});` closing it, instead of one argument per line.
- Every subcommand refuses an empty directory or file flag (`--vendor=`,
  `--sysmoddir ""`, `-I=`, `debug --commands=`, `profile --out=`) instead of
  using the default: `jennifer <cmd>: <flag> needs a directory argument`,
  exit 2.
- `imap`, `pop`, `smtp`, `mqtt`, `redis`, `memcache`, `amqp` and `ntp` check
  `port` (1-65535) before connecting and throw their own error for one outside
  it (`amqp` port 0, `ntp` `port: 0`), instead of a `"net"` error from the
  attempt; `amqp` also refuses an empty `vhost`.
- `jennifer lint` reports long lines (L203) in included files too, at their
  own path and line, once per run however often a file is included. A
  deck's entry file now shows the long lines of its `src/topics/` files
  (M32.15).
- VS Code extension 0.3.1 supports Restricted Mode: highlighting and the
  language server work in an untrusted workspace, with `jennifer.path` and
  the `jennifer.server.*` paths and arguments read from user settings only.
  Debugging needs a trusted workspace.
- `smtp.send` checks the envelope addresses before it connects: a bad
  address or an empty recipient list throws its `SmtpError` without opening a
  connection (`sendOn` refuses an empty list too).
- `web.multipartForm` parses a request's multipart body once, through the
  new `httpd.formParts`: after `web.csrfCheck` has read the token, or on a
  second call, it returns the same parts, or throws the same error, without
  parsing the body again (M32.30).

### Fixed

- `sql`: a server reply the driver cannot read is a `sql.SqlError` (it ended
  the process), and a server message over 256 MiB is kind `"limit"`; both also
  before the login. MySQL under TLS or `compress=true` checks the first only.
- `sql.open`: a Postgres DSN ending in an empty value (`... password=`)
  dropped the added `sslmode=verify-full` and could connect in plaintext.
- `httpd`: `writeTimeoutMs` also ends an HTTP/2 response whose client stopped
  reading.
- `archive`: `maxTotal` holds when an entry uses it up exactly; the entries
  after it were unpacked without a cap.
- `crypto`: scrypt parameters with 128 x r x p over 64 MiB (8 MiB on
  `jennifer-tiny`) are kind `"limit"`; they could exhaust memory at a small n.
- `images.decode`: a JPEG of over 100 scans, or a progressive one needing over
  12 bytes a pixel of the cap to decode, is kind `"limit"`; a decode stops
  when its task is cancelled.
- `yaml.decode`: aliases count the text they repeat (256 MiB, 32 MiB on
  `jennifer-tiny`), and a document may have 100 directives; both kind
  `"limit"`.
- `toml.decode`: memory no longer grows with key length times line count; a
  nested inline table past the depth cap is refused before it is built.
- `json`, `toml`, `yaml` and `xml` encoders refuse text over 256 MiB (32 MiB on
  `jennifer-tiny`), kind `"limit"`.
- `$g = Node{kids: [$g], n: f()}` on a global kept a change `f` made to `$g`
  afterwards in the stored element.
- `lists.map`, `filter`, `reduce`, `find`, `any`, `all`, `sortBy` and
  `sortWith` work on the list as it was at the call: a callback that wrote the
  same global list in place changed the elements still to come.

- `rst.write` under `onLoss: "drop"`: a loss in a tight list item, definition,
  field or classifier names that content (the pointer was one level too
  deep, so the write was refused); a heading level rst cannot write (the
  first not 1, one skipping a level, a lone level-2 title after a lone title)
  and metadata the reader would not take back (a front-matter `title`) are
  named losses under `"refuse"` and taken in under `"drop"` (the level
  clamped, the field left out) instead of read-back failures. Text holding a
  URL or address is escaped instead of refused, as are a URL or address in
  emphasis or strong, an empty admonition, a line-block line with a space at
  an end and `:math:` holding backticks. `markdown.write` names the same
  tight-item losses right too.
- `rst.parse` reads escapes around a standalone link as docutils:
  `a\ http://x.y` is `a` and a link, `\http://x.y` and `x\@y.z` are text. A
  heading's id is slugged from its title without a diagnostic's text
  (``` ``a ``` gave `inline-literal-start-string-without-end-string-a`), and
  ids for repeated titles (rst, MyST contents) take linear time: 8,000 took
  27 s, now 1.3 s.
- `markdown.write` writes two lists in one item (the second takes the other
  marker), empty items nested on one line (no `- - -`, which is a thematic
  break) and text after a sublist ending in an empty item.
- `doctree.dropAt` unescapes `~1` / `~0` in a metadata `extra` key, refuses
  an index with a leading zero, drops the metadata fields `difference`
  reports, and returns the tree unchanged for an absent attribute or a field
  already at its zero (it dropped the holding node).
- `plot`: an `xDate` x value outside the years 1678 to 2262 and a
  `dateFormat` `time.format` refuses throw `"plot"` (they threw `"runtime"`).
- `barcode.svg` refuses an empty `foreground` or `background` (`"barcode"`);
  it wrote `fill=""`.

- `os.kill`, and `os.signal` with `"term"`, `"int"`, `"hup"` or `"quit"`,
  follow the signal with SIGCONT to the same child or group, so a stopped
  child (SIGTSTP, SIGTTIN) ends instead of keeping the signal pending.
- An unknown `os.SpawnOptions` stream mode no longer suggests `(./)` for an
  empty one.
- `smtp` ends DATA with `.` alone after a message that already ends in CRLF
  (all `mime.encode` output); it added an empty line to every such message.
- `mcp`'s stdio client reads the server's stdout from where the last poll
  stopped; each poll re-read the whole output (up to 16 MiB), quadratic over
  a long exchange.
- `dotenv` parse errors name the line and, for text after a closing quote or
  an invalid key, the column, never the text: `PASSWORD="a"hunter2` quoted
  `hunter2` in the message, an invalid key and an unknown escape quoted
  their text too. A directory is refused without the `allowInsecureFiles`
  hint, which reads none.

- `jennifer lint` L106 counts a namespace used only in a function's return
  type, a func literal's parameter or result type, or a `func(...) as T`
  type, so such an import is no longer reported as unused.
- `jennifer lint` checks every written type, nested ones included: L121 an
  unknown type in a func literal's parameters or result, L114 an unknown
  `ns.Type` inside a `func(...)` type or as a return type or a func
  literal's, and L112 a namespace without `use` or `import` used only in a
  type (`x as math.Nope`), which `run` refuses at load.
- `jennifer fmt` measures a call or literal with the rest of its line: the
  `) {` after a call in an `if` condition and a `.field;` tail are counted,
  so such a call is no longer joined to 101 or 102 columns; a call ending a
  multiline list no longer counts the `]` on the next line, so one that fits
  in exactly 100 columns is joined. A one-statement `when` arm counts the
  spaces inside its braces and no longer stays inline at 101 or 102 columns.
- `jennifer debug --dap`: at a stop in top-level code inside a block (a
  loop, an `if`), the block's variables are listed under `Locals`. A
  top-level frame had only `Globals`, so they were shown nowhere.
- `docblock.parse` reads a struct whose declaration runs past 4 KiB after its
  doc comment whole. Its doc comment was reported as orphaned, or the fields
  past that point were missing.
- `mime.encode` matches a part's encoding without regard to case: a parsed
  `BASE64` part was sent unencoded under its base64 header.
- memcache: a reply announcing a value over the size cap closes the
  connection before throwing `"limit"`. The unread value was left on the
  wire, and the next command on the session read it as its reply.
- `rst.parse` numbers auto-numbered footnotes nested on one line apart:
  `.. [#] .. [#] x` gave both the same number and id.
