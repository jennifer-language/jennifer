# Changelog

User-visible changes to the Jennifer interpreter, its built-in libraries and
its bundled modules in the current release. Earlier releases are described in
the release notes of each tag at
<https://github.com/jennifer-language/jennifer/releases>. Versions are the git
tags (bare semver, no `v`). Each `(Mxx.n)` reference points at the entry in
[docs/roadmap.md](docs/roadmap.md) (or [docs/milestones.md](docs/milestones.md)
once the release is tagged) that explains the change in depth.


## 0.29.0

Milestone M30.

### Breaking changes

- **Stricter bundled modules** (full module validation): input that used to
  pass silently is refused, with the module's kind unless noted.
  - `orm`: a NULL column is absent from row maps (was `""`; check with
    `maps.has`); unknown record keys, empty writes, dotted column names and a
    `updateWhere` / `deleteWhere` query with other clauses or another table
    throw; mixed-case identifiers are quoted per dialect, and the DDL builders
    without a dialect take lowercase names only.
  - `web`: a path with an empty segment (`//admin`) is answered 400.
  - `mime`: `address` throws on CR / LF / NUL in a name; `encode` refuses a
    part holding its boundary line. `imap`: `folders` returns decoded names,
    non-ASCII LOGIN is refused. `ldap.bindSasl` takes `"sha1"` / `"sha256"`.
  - `redis`, `memcache`: a failed read closes the session (`"closed"` after);
    RESP3 replies are refused. `mqtt`: QoS 2 is refused.
  - `tengine`: a malformed template throws before any output; new per-render
    caps (64 Mi built characters, 250,000 steps; `"limit"`).
  - `feed`: errors are kind `"feed"` (were `"value"`), malformed XML
    included (was `xml`'s `"xml"`); a decoder cap stays `"limit"`. An Atom
    feed needs a link, an author and a date. `ical`: repeated
    single-occurrence properties and a DTEND / RDATE / EXDATE of another
    value type than DTSTART are refused. `dotenv`: keys `[A-Za-z_][A-Za-z0-9_.]*`.
  - `pdf`: `loadFont` refuses standard-14 names; `render` refuses repeated or
    edited resource names; PNG data is checked (64 Mpx, `"limit"`).
    `doctree.layoutPdf` checks `PdfOptions`.
  - `html.parse` decodes character references; `html` selectors refuse a
    malformed index. `markdown.link` writes `[text](<url>)`.
  - `screen` cells are one grapheme; `args` enforces `required()` on lists and
    counts and refuses unmatchable definitions; `label.render` re-checks every
    field; bloom and screen size caps throw `"limit"`.
  - `idna` refuses empty labels; `websocket` caps a message at 65,536
    fragments; `http` caps chunk counts (`"limit"`).

- **The bundled modules declare their return types** (M30.21): 1,087
  exported functions now carry the type of their `@return` tag, checked at
  every `return`. A path that returned another type than documented now
  throws there instead of handing the value on. 122 exported functions with
  no tag, or a result of more than one type, stay untyped. Their
  `# pragma-jennifer-version` is `>=0.29.0`, as 0.28.0 cannot parse a
  return type.

- **What 0.28.0 deprecated is removed** (M30.25); `jennifer lint` reports a
  leftover use as `L302` with the replacement:
  - `time.fromUnixMillis` / `unixMillis` (`fromUnixMilliseconds` /
    `unixMilliseconds`).
  - The trailing `timeoutMs` of `net.connect` / `connectTLS` / `startTLS`
    (`connectWith` / `startTLSWith`) and the trailing idle timeout of
    `readAll` / `readN` (`setIdleTimeout`); `net.eof` (an empty `readBytes`
    means the peer closed).
  - `fs.watch(path, intervalMs)` (`watchWith`), the options map of
    `os.spawn` (`spawnWith`), `os.hasFlag` / `os.flag` (the `args` module).
  - `http.requestWith`, `requestTls`, `requestWithTls`, `requestRawBody`,
    `requestRawBodyTls`, `requestBytes`, `requestWithBytes` (`send` /
    `sendBytes` with `http.Options`), `http.TlsOptions` and `Options.tls`
    (`net.TLSOptions` in `Options.tlsOptions`). The `tls` fields of
    `oauth.Config`, `soap.Client` and `webdav.Client` are renamed
    `tlsOptions` (`net.TLSOptions`, as in `http` / `net` / `websocket`); the
    `tls` argument of `oauth.discoverTls` / `discoverMetadataTls` is a
    `net.TLSOptions`.
  - `sql`: the driver names `"mariadb"` and `"postgresql"` are refused
    (`"mysql"`, `"postgres"`); `sql.setQueryTimeout` and its process-wide
    deadline are gone (`sql.Options.queryTimeoutMs`; 0 is 30 s).
  - `crypto.sign` / `verify` refuse `"rsa-sha256"` / `"rsa-sha384"` /
    `"rsa-sha512"` (`"rsa-pkcs1-sha*"`); `hashPassword` / `verifyPassword`
    refuse a `string` password (pass `bytes`).
  - The two-argument `xml.decode(s, ns)` (`decodeWith` with
    `DecodeOptions{namespaces}`), the positional caps of `compress.unpack`
    and `images.decode` (`unpackWith` / `decodeWith`), `archive`'s format
    name `"tgz"` (`"tar.gz"`), and `images.rgba` (an `images.Color`
    literal).
  - The trailing hyper-parameters of the `ml` fit functions
    (`logisticRegression`, `kMeans`, `decisionTree[Regressor]`,
    `randomForest[Regressor]`; the `*With` forms take them),
    `stats.multipleRegression` (`ml.linearRegression`), `decimal.toString`
    (`convert.toString`, `%v`). `convert.toInt` of a fractional float throws
    (`math.trunc` / `round` / `floor` / `ceil`); an integral float converts.
    `ml.free` is gone (a no-op: a model is a value the garbage collector frees).
  - `httpd.listenTLS` / `listenTLSWith` (`listenWith` with `certPem` /
    `keyPem`), `serveFileEtag` / `serveDirEtag` (`serveFile` / `serveDir` on
    a server opened with `etag: true`), `spi.configure` (`spi.openWith`).
  - The process-wide `gpio` chip: `gpio.chip`, `JENNIFER_GPIO_CHIP` and the
    pin-only `setup` / `read` / `write` / `release` (open the chip with
    `gpio.open(path)` and pass the `gpio.Chip` first). The bundled `gpio`
    module (sysfs) is removed; the `gpio` library replaces it, and the
    `@skiffyard/gpiosysfs` deck keeps the module's sysfs calls unchanged.
- **A task started in a module cannot change the entry program's globals**
  (M30.17). A `web` handler or a `jsonrpc` method assigning a top-level
  variable, or writing into the map or list one holds, throws `"runtime"`;
  state shared between requests goes into a `kv` store, the `session` module or
  a channel. Such tasks still read the globals, without a copy, while the main
  program changes them. A task the entry program spawned reaches it through
  `meta.callMain` or a module-called `func` value against its own snapshot,
  as the rest of the task does, and no longer changes the main program's
  globals.
- **`httpd` refuses a malformed query** (M30.34): a bad percent escape or a
  `;` separator is answered `400 bad request: query is malformed`; the pairs
  were dropped silently. `httpd.header` joins repeated header lines (`", "`,
  `Cookie` with `"; "`) instead of returning the first.
- **A child killed by a signal reports exit code 128 + the signal** (M30.34),
  as shells do, in `os.run` and `os.wait`; it was -1.

- **A source file must be UTF-8 with LF or CRLF line endings** (M30.35): invalid
  UTF-8 and a carriage return without a line feed are lex errors. Invalid
  bytes became U+FFFD (a Latin-1 file ran with changed strings, and `fmt`
  rewrote it), and a lone CR ended no line, so a comment swallowed the rest
  of the file. A version pragma's `<` with no bound after it, and version
  components with a leading zero or a sign (`>=00.1.0`), are refused.

- **`asn1.decode` refuses encodings X.690 forbids in BER as in DER**
  (M30.36): a tag or OID sub-identifier padded with `0x80`, the high-tag form
  for a tag below 31, an INTEGER with a redundant leading octet, a NULL with
  content, a stray end-of-contents. `asn1.asString` refuses PrintableString /
  IA5String content outside the character set; `asn1.oid` an arc with a
  leading zero, and `asOid` no longer returns an arc `asn1.oid` would refuse.
  Also refused: an empty INTEGER, ENUMERATED or OID, a truncated OID
  sub-identifier, a BOOLEAN that is not one octet, and a type in the wrong
  form (a constructed INTEGER, a primitive SEQUENCE); `asn1.retag` to a
  universal tag runs the same checks.
- **`xml.decode` checks the prolog** (M30.36): the XML declaration's
  pseudo-attributes, one named `DOCTYPE`. Path indices in `xml` and pointer
  indices in `asn1` refuse a sign and leading zeros, and `xml` refuses an
  index on `*` (which matched nothing).

- **`archive.unpack` refuses a member name that is not UTF-8 or that appears
  twice** (`a.txt` and `./a.txt`), and `archive.pack` refuses writing one
  twice (M30.37); an extraction loop let the last member win silently.
- **A `kv` store file opens only as its writer writes it** (M30.37): a key
  given twice, non-canonical base64 or a signed expiry is a damaged file.

- **One UTC offset range in `time`** (M30.31): a whole number of minutes
  within 23:59, for `time.zone`, `%z`, a `time.Time` literal and the encoders;
  `zone` and `%z` took up to 26 hours and any seconds, which `iso` dropped
  (naming another instant) and `fromIso` refused. `time.fromIso` takes only
  the documented shape (a one-digit hour, a comma fraction and a tenth
  fraction digit were accepted) and refuses an offset hour past 23 or minute
  past 59 (`+24:00`, `+00:60`).
- **`ml` classifiers and `confusionMatrix` refuse a fractional class
  label**; 0.4 and 0.6 were rounded into classes 0 and 1.
- **Stricter CLI arguments and output** (M30.39): `run --env=` with an empty
  profile, extra arguments to `version`, and `serve -IDIR` are refused. A
  failed write to stdout exits 2 in `fmt`, `tokens`, `ast`, `lint`,
  `profile`, `test` and `version`. `fmt -w` refuses a hard-linked file. `## lint-disable:` no
  longer suppresses anything. `fmt` now writes a binary `-` after a
  keyword-named field (`$p.len - 1`), leaves no spaces on a blank line and
  drops the CR of comments in a CRLF file, so `fmt -l` lists files the old
  output left that way.
- **Name errors in a `spawn` body are parse errors** (M30.38): an undefined
  variable, a `def` shadowing an enclosing name, writing a constant or a match
  binder. The resolver skipped spawn bodies, so they surfaced at run time, or
  not at all.

- **The `xWith` functions take one options struct** (M30.28), last, whose
  zero value is the base form; a cap or wait field is 0 = default,
  `math.MAX_INT` = none, negative throws the module's kind. Changed in place:
  - `ntp.queryWith(host, ntp.Options{port, timeoutMs})` (port 0 = 123; a `host:port` throws `"ntp"`); a 0 timeout is now the
    5000 ms default (it was no deadline).
  - `websocket.connectWith(url, websocket.Options)`; `connectOptions` is
    deprecated.
  - `snmp.clientWith(host, community, snmp.Options{port, version1, timeoutMs,
    attempts, maxWalkRows})`; zero is `client`'s v2c, 2000 ms, 2 attempts. The
    walk cap counts rows and can be lowered or lifted. `host` has no port
    (port 0 = 161); a `host:port` throws `"snmp"`. `snmp.agent` throws
    `"snmp"` for a version other than `VERSION1` / `VERSION2C`.
  - `s3.putWith` / `putBytesWith(..., s3.PutOptions{contentType, metadata})`.
    `put`, `putBytes` and an empty content type send a signed
    `Content-Type: application/octet-stream` (`putBytes` sent none).
  - `flatdb.openWith(path, flatdb.Options)`, `lockWith(dbPath, Options)`,
    `updateWith(path, transform, Options)` (options last) with
    `Options{maxBytes, waitMs}`: `maxBytes` 0 is no cap of flatdb's own (it
    threw), `waitMs` 0 the 5000 ms default (it was one try; use 1). A
    non-zero field the call does not read (`waitMs` / `skipDirSync` in
    `openWith`, `maxBytes` / `skipDirSync` in `lockWith`) throws `"flatdb"`.
  - `webdav.get(c, path)` keeps the 64 MiB cap; `getWith(c, path,
    webdav.GetOptions{maxBytes})` sets it.
  - An `mqtt.Options` literal that imports the module by path names the new
    fields `will`, `resumeSession`, `maxPending`, `maxPendingBytes`.
- **`s3` throws `"s3"` for a reply that is not UTF-8** (M30.28), an
  `S3Error` with the reply's `status`; it was kind `"http"`.
- **The `font` module refuses malformed fonts it used to read as best it
  could**, with kind `"font"` (from `parse`, or from the accessor that reaches
  the bad part): a table outside the file, listed twice or shorter than its
  fields; an `indexToLocFormat` other than 0 / 1; no Unicode `cmap` subtable
  in format 4 or 12 (a format-6-only font mapped everything to `.notdef`); a
  malformed `kern` table; an unpaired UTF-16 surrogate in the family name; a
  glyph id outside the font in `advanceGid` / `advances`, or as a composite
  component; a `loca` range outside `glyf`. A CFF charstring with the wrong
  number of arguments for an operator, drawing before its first moveto, a
  call to a missing subroutine, a reserved or arithmetic operator, `seac` or
  no `endchar` throws instead of drawing a partial or empty outline. A
  composite assembling more than 100,000 points is kind `"limit"` (a 1 KB font
  took 10 s and 800 MB). Every font installed on the development host (817,
  26,629 CFF glyphs) reads as before.

### Added

- `jennifer debug prog.j [args]` (M30.23): a terminal debugger. Breakpoints
  by line, `FILE:LINE` or function (`STEM.FUNC` in a module); `step`,
  `next`, `finish`; `print EXPR`, which never changes state; `locals`,
  `stack`, `frame`, `list`, `tasks`; `catch [KIND...]` stops where an error
  is thrown. A breakpoint pauses the task that hits it; another task waits
  its turn. Commands come from the terminal, so the program keeps stdin and
  stdout; `--commands FILE` scripts a session. Ctrl-C pauses. In
  `jennifer-tiny-dev`, not `jennifer-tiny`.
- `jennifer profile --sample [--rate MS]` (M30.22): every 10 ms by default
  (1 to 1000) the statement stack of each task is sampled; the table,
  `--by=function`, `--top`, `--focus` and pprof report shares of samples,
  waits apart. No per-statement timing, so it ranks by what an unprofiled run
  spends (about 3% overhead on the benchmark suite). Refused with `--allocs`
  or `--format=trace`, and on `jennifer-tiny-dev`. Stacks are kept as a tree,
  so memory stays linear in the recursion depth; pprof cuts a stack at 128
  frames under `...`.
- `net` Unix domain sockets (M30.15): `unix:path` and `unix:@name`
  (abstract) addresses for `connect` / `listen`, `unixgram:` addresses for
  `listenUDP` / `sendTo` / `recvFrom`, and `net.peerCred` (Linux). The
  socket file is created 0660 whatever the umask, a stale one is cleared only
  when a probe is refused, and `close` removes it. `httpd` follows the same
  rules.
- `net` file-descriptor passing over `unix:` connections: `net.Fd`, `fdOf`,
  `writeWithFds`, `readWithFds`, `fdToFile` / `fdToConn` / `fdToListener`,
  `inheritedFd` for socket activation, and `net.close` for a `net.Fd`. Received descriptors
  are close-on-exec; refused or unclaimed ones are closed.
- `plugin` library (M30.16): `plugin.load(path)` loads a `.j` module from a
  path computed at run time, resolved like an `import` from the calling file,
  run once and shared with static imports; `plugin.function`
  (a `func` value: `plugin.function($m, name)(args)`), `plugin.constant`, `plugin.has`, `plugin.exports`. A
  module that cannot load is kind `"plugin"`. Module loads are serialised, so
  a spawned task can load one; a load from a module's constant initialiser,
  or from a task it started, is refused while that module loads.
- `cbor` library (M30.12): CBOR (RFC 8949) `decode` / `decodeWith` /
  `encode` onto the shared document tree, with the `json` read, walk and
  write surface, `asBytes`, tags 0 and 1 as datetimes, and integer map keys
  (`keyKinds`, `setIntKey`). `encode` writes the core deterministic encoding.
  Malformed input is kind `"cbor"` as `cbor.CborError{kind, message,
  offset}`; depth and node caps are `"limit"`.
- `msgpack` library (M30.13): MessagePack on the same tree and surface, with
  integer keys and `asBytes`, the timestamp extension as datetime, smallest
  formats and map order kept. Malformed input is kind `"msgpack"` as
  `msgpack.MsgpackError{kind, message, offset}`.
- `xml` streaming reader (M30.11): `xml.reader(string|bytes)` /
  `xml.readerWith(src, xml.DecodeOptions)` (lower caps, namespaces at the
  root), `xml.next(r)`
  (`"start"` / `"text"` / `"end"` / `"eof"` events), `xml.nextElement(r,
  step[, ns])` (the next matching element read whole) and `xml.close(r)`,
  with the rules, names, namespaces and errors of `xml.decode`. A 10 MB GPX
  reads in 43 MB instead of 145 MB. An `xml.Reader` is an opaque value the
  garbage collector frees, with no cap on open readers; `xml.close` is an
  optional early release.
- `http.openStream` / `readStream` / `closeStream` read a response body as
  it arrives: status and headers first, then one chunk or up to 64 KiB per
  read, under the body cap and idle timeout (M30.9). A `Content-Length` over
  the cap fails on the first read, with the status already set.
  `Stream.pieceBytes` (1 to 65536, 0 = 64 KiB) lowers the bound per read;
  outside that range `readStream` throws `"http"`.
- `sse` module: server-sent events over `http.openStream` (`open`, `next`,
  `close`, `parse`, `format`, `SseError`; `Stream.lastId` for `Last-Event-ID`, `Event.retryMs` / `Stream.retryMs`), WHATWG parsing,
  16 MiB line and event cap (M30.9). A refused answer is `SseError` with the
  first 64 KiB of its body.
- `http.sendFile` / `sendParts` send a body from disk a piece
  at a time with `Content-Length`: a 200 MiB upload peaks at 35 MiB instead
  of 628 MiB (M30.10). `multipart` gains `Part.path`, `fileFrom` and
  `buildParts` for them; `build` refuses a file part.
- `protobuf` library: the Protocol Buffers binary wire format, schema-free
  by field number (M30.14). `decode` / `decodeWith`
  (`protobuf.DecodeOptions{maxFields}` lowers the field budget) / `encode` over `list of
  protobuf.Field{number, wire, value, data}`, `find` / `first`, typed readers
  (`asSint asUint64 asBool asFloat asDouble asString`, `asPacked(kind, f)`), makers per
  scalar type plus `messageField` and `packedField(kind, n, values)`, and varint and
  length-delimited framing. Malformed wire data is kind `"protobuf"` as
  `protobuf.ProtobufError{kind, message, offset}`; groups are refused; the
  per-decode field budget is kind `"limit"`. Both binaries.
- IANA time zones in `time` (M30.48): `time.inZone($t, "Europe/Vienna")`
  resolves a name with its daylight-saving rules at that instant,
  `time.parseIn(s, layout, name)` reads wall-clock text in a zone (a time in
  a gap takes the offset before it, one in an overlap the earlier instant, as
  RFC 5545 says), `time.hasZone(name)`. Zone data: `ZONEINFO`, the system's
  files, then a copy built into both binaries (+414 KB). `ical` converts a
  `DTEND` / `RDATE` / `EXDATE` in another zone or in UTC instead of refusing
  it, compares a UTC `UNTIL` on a zoned event exactly, and
  `ical.instantOf(ev, t)` gives a zoned event's instants.
- `jsonrpc.withHeader(c, name, value)` and `mcp.withHeader(c, name, value)`
  set a request header, as `rest` / `soap` / `webdav` do (mcp: before
  `initialize`; a stdio client throws `"mcp"`).
- `heap` library (M30.46): a priority queue over any element type, as a
  value. `heap.new(keyFn)` returns a `heap.Heap`; `$h = heap.push($h, x)`,
  `heap.peek($h)` and `$h = heap.pop($h)` (push and pop O(log n)); the
  smallest key leaves first (the largest with
  `heap.newWith(keyFn, heap.Options{order: "max"})`) and equal keys leave in
  push order; `size`. Persistent: a copy costs nothing. Both binaries.
- `lists.unique(xs)` and `maps.intersect(a, b)` (M30.47): `unique` drops
  repeated values, keeping each first occurrence in place (O(n) for scalars);
  `intersect` keeps `a`'s entries whose key is also in `b`. With
  `map of K to bool` as a set, `maps.md` lists union, intersection and
  difference.
- **Declared return types** (M30.21): `func parse(s as string) as Tree { ... }`.
  Every `return`, and falling off the end, is checked as a `def` is; the
  error names the function and both types at the `return`. `as null` declares
  a function that returns nothing, and a `return EXPR;` in it is a parse
  error. Optional.
- **`func` signatures** (M30.21): `guard as func(string, int) as bool` checks
  the arguments and the result of each call through the binding. A user
  function whose declared parameters or result do not fit is refused where it
  is bound (`def`, assignment, argument, element, field); a builtin, or a
  function without a declared result, is checked at each call. The signature
  belongs to the binding: a plain `func` copy no longer checks it. A wrong
  result throws the new kind `"result"`, from a signature and from a
  function's own `as T` alike.
- Lint: L111 compares a typed function's result with where it is stored;
  L118 (info) reports an exported function without a return type; L119 a
  `@return {type}` tag that disagrees with the declaration; L120 a statement
  that is only a name or a literal (`math.sqrt;` where a call was meant). `docblock` and the
  module docs take the type from the declaration.
- `flatdb.toSql(db, dialect, tables)` writes the store as an SQL dump for
  moving to a database: `CREATE TABLE` and `INSERT`s for each `SqlTable`
  (a pointer to a list or an object of rows, a table name, a key column),
  column types from the values, nested objects and lists in a JSON column.
  `"mysql"` and `"postgres"` dumps set the session so the ANSI statements
  load byte for byte; `"ansi"` has no header. A column mixing types, a bad
  name or key, a NUL character or an integer past 64 bits is kind
  `"flatdb"`. For `"mysql"`, string keys compare byte for byte
  (`COLLATE utf8mb4_bin`), and a key ending in a space or a name with a
  character above U+FFFF is refused.
- `csv.fromJson(v, header)` turns a JSON list of objects into rows, and
  `csv.toJson(rows)` rows into a list of objects of strings. An empty key or
  column name is kind `"csv"`; no objects give `[header]`.
- `csv.writeRowSafe(w, fields)`: the streaming writer with `formatSafe`'s
  formula neutralising.
- `doctree.toJson(doc) -> json.Value` and `doctree.fromJson(v as json.Value)` save and load a document
  tree as JSON with every field, which Markdown cannot carry (attributes,
  page breaks, cell spans). Reading is strict: an unknown kind or member, a
  child its parent cannot hold (`document`, `quote`, `admonition` and
  `topic` hold blocks only), a bad `level`, or a malformed attribute the
  renderers read (`align`, `colspan`, `rowspan`, `start`, `enumtype`,
  `headerRows`, `task`, `checked`) is kind `"doctree"`, naming the node by
  JSON Pointer; past 200 levels or 500,000 nodes, kind `"limit"`. `toJson`
  throws `"limit"` when `json.decode` could not read its text back; text is
  `json.encode` / `json.decode` of the value.
- `crypto.blockEncrypt` / `blockDecrypt` take `"rc4"` (weak, for legacy
  formats: PDF's standard security handler revisions 2 to 4 encrypt with it).
  A key of 1 to 256 bytes, no IV (M30.26).
- `compress` reads and writes `"lzw"` as PDF's `LZWDecode` filter and TIFF
  use it, with early change; `UnpackOptions.lateChange` reads the late-change
  variant (M30.27).
- Library and module functions are `func` values: `math.sqrt` or
  `strings.upper` without `(`, and an exported module function such as
  `semver.isValid`, can be stored, compared and passed to `lists.map`; a
  library function checks its arguments when called. `math.sin` as a value
  was the error "math.sin is a function; call it as math.sin(...)" (M30.20).
- `strings.graphemes(s)` returns the extended grapheme clusters of Unicode
  UAX #29, the characters a reader sees: "e" + U+0301, a flag, a skin-toned
  or ZWJ emoji sequence and a Hangul syllable built from jamo are one each
  (M30.19).
- Options for caps that were fixed (M30.28): `barcode.Options.maxPixels`
  (PNG raster, 0 = `barcode.MAX_PIXELS`, `math.MAX_INT` unlimited) and `mqtt.Options`
  `maxPending` / `maxPendingBytes` (0 = 1000 / 64 MiB, `math.MAX_INT` lifts; the queue stops at 262,144 messages);
  `mqtt.Options.will` and `resumeSession` take over from `connectWith`.
- `jennifer lint` reports a deprecated field of a bundled module's struct
  (L301): `http.Options.allowCrossOriginRedirect` and
  `websocket.Options.caCert` / `skipVerify`.
- `flatdb` saves on a filesystem that refuses a directory fsync, such as a
  VirtualBox shared folder: `SaveOptions.skipDirSync` for `saveWith` and the
  new `saveAsWith` (which refuses `backup: true`), `Options.skipDirSync` for
  `updateWith`. The data is still
  fsynced and the replace atomic; a crash right after a save may undo the
  rename. The zero value keeps syncing.
- `archive.Entry.stored` writes a zip member uncompressed, with no extra
  field and no data descriptor, so ODF (`.odt`, `.ods`) and EPUB, which need
  `mimetype` first and stored, can be packed with `archive.pack`; `unpack`
  reports it. Its `mtime` goes in the MS-DOS field (0, or 1980 to 2107 in
  two-second steps). Left out it is `false`, so existing entries still
  deflate. A zip member with `mtime` 0 has an all-zero MS-DOS date and no
  timestamp field, where readers using the MS-DOS date (Python's `zipfile`,
  LibreOffice, Windows) showed 2098-01-01; a pre-1980 `mtime` keeps a zero
  MS-DOS date and its exact value in the extended timestamp (M30.40).
- **Post-quantum cryptography** (M30.41-45, M30.51-52), default binary only:
  - `crypto.wrap` / `unwrap` `"hpke-mlkem768x25519"`: RFC 9180 HPKE over the
    hybrid KEM MLKEM768-X25519 (X-Wing), HKDF-SHA256, ChaCha20-Poly1305,
    empty `info` and `aad`; keys from `crypto.keypair("mlkem768x25519")`
    (32-byte seed, 1216-byte public). The box is 1136 bytes longer than the
    plaintext; any failure to open is one authentication error (M30.41).
  - `"mlkem1024"` (ML-KEM-1024) in `keypair`, `publicKey`, `encapsulate` and
    `decapsulate` (M30.42).
  - `"mldsa44"`, `"mldsa65"`, `"mldsa87"` (ML-DSA, FIPS 204) in `keypair`,
    `publicKey`, `sign` and `verify`: 32-byte seed private keys, pure ML-DSA,
    empty context, hedged signatures (M30.44).
  - TLS in `httpd` and `net` negotiates the hybrid key exchange
    `X25519MLKEM768` with peers that offer it, now documented and tested
    (M30.43).
  - `wrap` / `unwrap` `"hpke-mlkem1024p384"` (MLKEM1024-P384, HKDF-SHA384,
    AES-256-GCM: ML-KEM-1024 as CNSA 2.0 asks) and `"hpke-mlkem768p256"`
    (MLKEM768-P256, HKDF-SHA256, AES-256-GCM), keys from
    `keypair("mlkem1024p384")` / `keypair("mlkem768p256")` (M30.52).
  - `crypto.privateKeyPem` / `publicKeyPem` and `privateKeyFromPem` /
    `publicKeyFromPem`: raw Ed25519, X25519 and ML-DSA keys as PKCS#8 /
    PKIX PEM and back; `crypto.csr` takes Ed25519 and ML-DSA keys. An `httpd`
    TLS server takes the ML-DSA certificate and key and signs the handshake
    with ML-DSA: with `X25519MLKEM768`, post-quantum end to end (M30.51).
  - `httpd.Options` and `net.TLSOptions` `minVersion` (`"1.2"`, `"1.3"`) and
    `keyExchange` (`"default"`, `"hybrid"`: the ML-KEM hybrids only, TLS 1.3;
    `"classical"`: X25519, P-256, P-384). `""` is the default; any other
    value, or `"hybrid"` with `"1.2"`, throws `"runtime"` (M30.45).

### Changed

- **Build floor: Go 1.27.0 and TinyGo 0.43.0** (M30.44). `go.mod` requires Go
  1.27 (`crypto/mldsa`); Go 1.27 needs TinyGo >= 0.43.0 for `jennifer-tiny`
  (tinygo#5652). Releases and the Docker image build with TinyGo 0.45.0.
  Packagers on Go 1.26 or an older TinyGo must update.
- **`httpd` TLS 1.2 is AEAD-only** (M30.45): ECDHE with AES-GCM or
  ChaCha20-Poly1305 (Mozilla "intermediate"). Go's default also enabled the
  ECDHE AES-CBC-SHA1 suites; a client offering only those is now refused.
- **Internal: the value layer is `internal/runtime`** (M30.24). `Value`, the
  error types, task and channel state, `Builtin` and `BuiltinCtx` moved out of
  `internal/interpreter`; the Go libraries import `runtime` and reach the
  evaluator only through its `Host` and `Registry` interfaces. No change to the
  language, the libraries, output or plugins (`.j` modules).
- **`protobuf.decode` returns at most 1,048,576 fields** (131,072 on
  `jennifer-tiny`): a `Field` counts as two nodes of the decode budget. An
  input over the cap is refused before the list is built (`decodeWith` lowers
  it). `asPacked` keeps 2,097,152 values.
- `http`: a chunked body's trailer lines must be header field lines and end in
  an empty line, through `send` and `readStream`; a malformed trailer is kind
  `"http"`, as a malformed head line.
- `spi.open` / `openWith`, `i2c.open` and `gpio.open` throw `"limit"` past 256
  open handles, like `serial`.
- `websocket.Options.tlsOptions` passes a whole `net.TLSOptions` (`minVersion`,
  `keyExchange`) to `wss://`; setting it with `caCert` or `skipVerify` throws
  `"websocket"`.

### Deprecated

Removed in 0.30.0; `jennifer lint` reports each use (L301). A `With` name
takes one options struct, so the variants that take other data are named for
it (M30.28):

| Deprecated | Use instead |
|---|---|
| `csv.parseWith` / `formatWith(x, delim)` | `parseDialect` / `formatDialect(x, csv.dialect(delim))` |
| `csv.formatSafeWith` / `readerWith` / `writerWith` | `formatSafeDialect` / `readerDialect` / `writerDialect` with a `csv.Dialect` |
| `dot.nodeWith` / `edgeWith` | `attributedNode` / `attributedEdge` |
| `ical.calendarWith(prodid)` | `ical.Calendar{prodid: ...}` |
| `imap.appendWith` | `appendFlagged(session, folder, message, flags)` (message before flags) |
| `jsonrpc.clientWith` | `client` + `withHeader` |
| `mcp.connectWith` | `connect` + `withHeader` |
| `multipart.buildWith` | `buildBoundary` |
| `mqtt.connectWith(opts, will, cleanSession)` | `connect` with `Options.will` / `resumeSession` |
| `oauth.authorizeWith` / `exchangeCodeWith` | `authorizeParams` / `exchangeCodeRaw` |
| `soap.handleWith` | `handleUnderstood` |
| `webapi.failWith` | `failFields` |
| `websocket.connectOptions` | `connectWith` |
| `http.Options.allowCrossOriginRedirect` | `allowInsecureCrossOriginRedirect` (either enables it) |
| `websocket.Options.caCert` / `skipVerify` | `tlsOptions.caCert` / `tlsOptions.skipVerify` |
| `channel.len(ch)` | `channel.size(ch)`: a container counts its items with `size`, as `heap.size` and `ringbuffer.size` do (M30.49) |

Positional caps and trailing tuning arguments (M30.53): a tuning parameter
belongs in the options struct of an `xWith` form, whose zero value is the base
form. The base calls stay; only the longer shapes go:

| Deprecated shape | Use instead |
|---|---|
| `net.readAll(conn, maxBytes)` (negative = no cap) | `net.readAllWith(conn, net.ReadOptions{maxBytes})` (`math.MAX_INT` = no cap, negative throws) |
| `compress.pack(algo, b, level)` / `stream(algo, level)` | `packWith(algo, b, compress.PackOptions{level})` / `streamWith(algo, compress.PackOptions{level})` |
| `images.encode(format, img, quality)` | `encodeWith(format, img, images.EncodeOptions{quality})` |
| `images.resize` / `fit(img, w, h, filter)` | `resizeWith` / `fitWith(img, w, h, images.ResizeOptions{filter})` |
| `decimal.div(a, b, scale[, mode])` | `divRound(a, b, scale)` / `divRoundWith(a, b, scale, decimal.RoundOptions{mode})`: a division that rounds is its own function, since scale `0` is a real value |
| `decimal.round(d, scale, mode)` | `roundWith(d, scale, decimal.RoundOptions{mode})` |

### Fixed

- **Signals with SIGINT ignored** (a `&` job in a script, `nohup`): after a
  SIGINT, `run`, `serve` and the REPL no longer ignored SIGTERM (only SIGKILL
  ended them); `serve --watch` keeps an ignored SIGINT ignored instead of
  stopping (also in 0.28.0).
- **`lint` looks into every imported module.** A module whose requirement
  pragmas this binary cannot meet (a `net` module under `jennifer-tiny-dev`)
  was skipped, so `jennifer-tiny-dev lint` and `jennifer lint` reported
  different findings (an L104 on a throw of the module's error struct).
- **Bundled modules, full validation** (security and correctness):
  - `http`: a write that fails mid-body closes the session socket (the next
    request was written into the half-sent body, `Authorization` included).
  - `mime`: body text could inject parts; a display name could add a
    recipient. `label`: field data could inject ZPL commands. `pdf`: names
    could inject PDF objects. `ansi.strip` could leave a live escape.
  - `orm`: `deleteWhere` / `updateWhere` ignored LIMIT, ORDER BY, JOINs and
    the query's table; eager loading failed on Postgres for camelCase keys.
  - `redis`, `memcache`: after a timeout a later call could read an earlier
    reply. `memcache`: TTLs over 30 days expired at once (kvstore items).
  - `barcode`: QR codes from version 2 up had a malformed alignment pattern
    and did not always scan (also in 0.28.0); DataMatrix declares UTF-8.
  - `smtp`, `imap`: writes time out (30 s); IMAP sends folder names in
    modified UTF-7. `ldap`: binary filter values work. `jwt`: every
    rejection is kind `"value"`. `mqtt`: packet ids rotate.
  - `semver`: `satisfies` matches node-semver (wildcards, hyphen
    prereleases, 0.0.0 prereleases). `ical`: TZID dates are written in the
    event's zone. `log`: syslog headers follow RFC 5424; C1 escaped.
    `ipnet`: special-purpose blocks are Reserved. `mcp`: `tools/call` checks
    `inputSchema`. `oauth.save` creates its file 0600.
  - Error kinds: malformed replies or input in smtp, imap, sasl, redis,
    memcache, amqp, mqtt, zmq, mcp, tengine, websocket and flatdb throw the
    module's own kind instead of `json` / `convert` / `encoding` / `runtime`.
  - Exported functions of the bundled modules all declare return types.
- `jennifer fmt` counts a signature's return type in the line width, so `as
  T {` no longer pushes a signature past 100 columns.

- `stats.mean`, `variance`, `stddev`, `sampleVariance`, `sampleStddev`,
  `zscore` and `describe`, and `ml`'s internal mean and variance, return a
  representable result when a sum or square of the inputs overflows
  (`stats.mean([1.7e308, 1.6e308])` threw).
- `toml`: an array-of-tables index no longer runs into the next key in the
  redefinition check, which refused valid documents (`x[3]."c8:abcdefgh"`
  after `x[31].c.abcdefgh`).
- `snmp.walk` reads a `Client.maxWalkRows` of 0 or less as the default, as
  `clientWith` does; a `Client` literal without the field threw `"limit"` on
  the first row.
- `tengine`: double-quoted template strings take Go's escapes (`\n`, `\t`,
  `\uXXXX`, ...) and backquoted strings are raw; an unknown escape or an
  unterminated string is kind `"tengine"`.
- `webhook`: `stripeVerify` and hex `timestampedVerify` accept uppercase hex,
  as `verify` and `slackVerify` do.
- `webapi`: `deprecate` / `deprecatedSince` for a version with no mount throw
  `"webapi"` instead of doing nothing.
- `pop.fetchAll` closes the connection when a STAT or RETR fails.
- `webdav.withTimeout`, `soap.withTimeout` and `soap.withMaxBytes` refuse a
  negative value with the module's kind instead of using the default.
- `html.render` / `renderXhtml` of a `parse` result write the document
  without a `<#root>` wrapper.
- `orm.createTable` throws `"orm"` when `primaryKey` names none of the
  columns.
- `markdown` (and `myst`): an attribute-list `align` other than left, right,
  center or justify is kind `"markdown"`, naming the source line.
- `snmp.walk` throws `"snmp"` when the agent does not advance, instead of
  returning a truncated walk.
- `jennifer profile` counts `channel.selectTimeout`, `task.waitAllTimeout`,
  `os.wait` / `waitBytes` / `waitTimeout` / `waitBytesTimeout`, the stdin
  reads of `io` and `term.readByte` / `readByteTimeout` as WAIT, not SELF.
- The `os.spawn` handle-cap message names `os.release` as the call that frees
  a handle; `os.wait` keeps it.
- `jennifer fmt` writes unary `~` against its operand (`~$x`), as it writes
  unary `-`; code formatted as `~ $x` is reported by `fmt -l`.
- `csv.parse` reads text with bare CR line ends without the 4,194,304
  character cap (a 9 MB file was kind `"limit"`), and a stray quote there is
  kind `"csv"` with line and column.
- The `csv` streaming reader is linear in the record size (a 32 MB line took
  27 s, multi-line non-ASCII fields 14 s per 8 MB) and caps a record at
  `csv.MAX_RECORD_BYTES` (16 MiB, kind `"limit"`). With `trim`, a quote after
  the spaces that follow a closing quote ends the record at its line break
  instead of swallowing the rest of the file.
- `csv` refuses a `Dialect.comment` holding the delimiter, the quote, CR or
  LF, which made formatted records read back as comments; `formatSafe`
  refuses a quote of `=`, `+`, `-`, `@` or tab (kind `"csv"`).
- `doctree` rendering:
  - ANSI and PDF refuse a table whose grid needs more than 50,000 empty
    cells (kind `"limit"`): a 1000-column span over 200 rows took 560 MB.
  - `render`, `renderHtml` and the PDF functions enforce the 200-level and
    500,000-node caps, and refuse a heading level outside 1 to 6 (kind
    `"doctree"`; HTML wrote `<h0>`, PDF threw `"runtime"`).
  - HTML writes each attribute once and drops an `align` that is not left,
    right, center or justify (it reached `style`); XHTML replaces characters
    XML forbids with U+FFFD.
  - PDF: a table row taller than a page is kind `"limit"`; a word wider than
    the line is folded; a root that is not a document is laid out; ANSI and
    PDF tables take their width from the widest row instead of dropping
    cells.
- With a chosen hosts file (`JENNIFER_HOSTS`, or one under the build
  prefix), a listed name no longer hides its search variants: with `db` in
  the file and `corp.example` in the search list, `db.corp.example` is asked
  of the DNS instead of failing. The entry applies to the name as written,
  as in glibc and Go, at `net.lookup`, `net.connect`, `net.sendTo` and `sql`'s
  connections (M30.30).
- `doctree.layoutPdf` with `unencodable: ""` reports a word dropped whole
  under its own font and role: a character the body font has but the bold,
  italic or code font lacks was missing from `missing` when the next word was
  in the body font (M30.32).
- Tasks re-entering the entry program through a module no longer crash with
  Go's `concurrent map writes` (two handlers writing one global, or a handler
  and the main program), and a `meta.callMain` handler waiting on a task that
  also called `meta.callMain` no longer deadlocks (M30.17).
- Tasks are waited for at exit wherever they were spawned: one spawned in a
  module function was neither waited for nor reported (exit code 0), nor was
  one a task spawned after the exit-time scan began. `jennifer profile` now
  waits for running tasks and reports unwaited errors as `run` does, and
  `jennifer test` waits after each passing test for the tasks it left
  unobserved and fails that test on the first error one ended with; after a
  failing test it waits for none, so a task left blocked (a server the failed
  test never called) cannot hold the run. A task its owner waits
  for or discards while that wait is under way counts as observed.
- A value is the one its expression had when it was evaluated, also when
  code evaluated after it changes the global it read in place: the left
  operand of an operator, the value of an index, field or append write, a
  `match` subject, the target of an index or slice, and a call's result
  passed as an argument. `defer clear(); return $buf;` returns `$buf` as it
  was before the deferred call.
- A write over the task allocation budget changes nothing; the budget was
  charged after an index, field or append write had already changed the
  value in place.
- A struct of a module the program reaches only through another module
  (`outer.Wrap` holding an `inner.Thing`) takes field writes; they failed
  with an internal "definition missing" error.
- The variable of a for-each over a collection without an element type (a
  literal, a function's result) has the type of its element, and a catch
  variable bound to a thrown non-`Error` value the type of that value; both
  had no type, so no value could be assigned to them.
- The "call stack too deep" and recursion-memory `"limit"` errors raised at a
  module boundary carry a position.
- A `channel.send` racing `channel.close` either fails or delivers: a receiver
  could find the channel closed and drained just before the send's value
  landed, which was then never received.
- `net.readN` and `net.readAll` that time out put the bytes they had read
  back in front of the stream; the start of the frame was lost. A read
  deadline set by another task while a read is in flight is no longer
  replaced by the one that read started with.
- `fs.watch` takes its baseline before it returns, so a change made right
  after the call is reported. `fs.next` refuses a path that is not valid
  UTF-8 (kind `"fs"`). `fs.close` on a handle another task is blocked reading
  (a pipe) wakes that read with kind `"closed"`; it hung. `fs.exists`,
  `isFile` and `isDir` answer false for a path through a regular file
  (`f.txt/x`). `fs.Stat.mtimeNanos` outside the years 1678 to 2262 is an
  error instead of a wrapped number. `fs.readLine` keeps a `\r` that ends an
  unterminated last line.
- `httpd.header(req, "Host")` returns the requested host (it was always
  `""`); new `httpd.host(req)`. `httpd.serveFile` serves the named file when
  the request URL ends in `/index.html` instead of redirecting (M30.34).
- `fs.makeTempFile` / `makeTempDir` refuse a `*` in the prefix or suffix,
  which moved the random part and stayed in the name.
- A zero `term.State` no longer names the first raw-mode state: ids start
  at 1.
- `stats` and `ml` give a constant list its value as the mean and a variance
  of exactly 0, so the documented "constant list" errors fire and
  `ml.standardScaler` stores scale 1 for a constant column; summing 0.1 three
  times gave a variance of 1.9e-34, a `tTest` p-value of 1e-32 and a scale of
  1.4e-17. The mean takes one correction pass over the residuals.
- `linalg.norm`, `normalize` and `distance` scale by the largest component
  before squaring: components below about 1e-162 no longer give 0, and above
  about 1e154 no longer overflow when the result fits.
- A TAP report's multi-line message whose first line starts with spaces is
  valid YAML (an explicit block indentation indicator).
- `include` is a field name after `.` and before `as` or `:`; it was always
  read as the preprocessor directive. A file included through a symlink
  resolves its own includes next to the real file.
- An interpolation slot may hold a comment and a nested string with slots of
  its own; a brace or quote inside them ended the slot early.
- A struct literal parses inside `len( ... )` and inside a `spawn { ... }`
  body that sits in a `when` value.
- A pre-release build (`0.29.0-rc1`) sorts before its release: it no longer
  meets a `>=0.29.0` floor, and is below a `<0.29.0` bound.
- `toml`: quoted keys that hold a NUL byte no longer collide with dotted
  paths in the redefinition checks (a valid document was refused, a
  duplicate table accepted); a lone CR after a line-ending backslash is
  refused; a leap second is a valid offset date-time at 23:59 UTC
  (`2016-12-31T23:59:60Z`), and refused anywhere else.
- `yaml.encode` quotes a map key holding a line break or tab, which it wrote
  as a block scalar that read back as another key, and refuses a value nested
  deeper than `yaml.decode` reads. `toml.encode` and `yaml.encode` refuse a
  `time.Time` whose offset has no RFC 3339 form (beyond 24 hours, or not whole
  minutes) instead of writing text their decoders refuse.
- `encoding.fromText("ascii85", ...)` refuses a group past 2^32-1, which
  decoded to wrapped bytes.
- `time.parse` refuses a digit run that overflows its field (`%Y|pad=20`
  wrapped into a valid year).
- `crypto.jwkToPem` reads members by their exact names and refuses one given
  twice, an even exponent and an even or sub-1024-bit modulus.
- String `+` and interpolation stop at 256 MiB (32 MiB on `jennifer-tiny`)
  with kind `"limit"`, the cap `strings.replicate` has; a doubling loop ended
  in Go's uncatchable out-of-memory fatal. A for-each's copy of its
  collection and a `spawn`'s copy of what it captures count against the task
  allocation budget.
- `fs.list` and `fs.walk` stop at 4,194,304 entries (kind `"limit"`), and
  `serial` at 256 open ports. Equality of `asn1` values that share children
  is no longer exponential in their depth. Error messages of `xml` and
  `decimal` quote at most a short excerpt of the input.
- `ml.logisticRegression`, `kMeans` and `randomForest` fits stop when their
  task is cancelled (kind `"cancelled"`).
- `jennifer profile --out` is checked before the run and refuses the
  program's own source; `jennifer test --isolated --timeout=MS` fails a test
  still running after `MS` ms (refused with `--coverage` / `--profile`, which
  run in process); `jennifer lint` refuses an empty or repeated
  `--checks`.
- Parser: postfix chains (`$x.a.a...`, `f()()...`, `$x[0][0]...`) and index
  operands nested in index brackets (`$xs[$xs[...]]`) count against the
  expression nesting cap (1000, 64 on `jennifer-tiny`). A long enough chain
  crashed `run`, `lint` and `ast` with a Go stack overflow.
- Runaway recursion nested in call arguments, list / map / struct
  literals, index operands, `len`, `try` / `catch` or for-each bodies throws
  the catchable `"limit"` ("call stack too deep"). Each of these constructs
  now counts toward the call-depth cap, as operators and blocks did; about 45
  nested arguments or 60 nested `try` blocks reached the Go stack limit
  first, an uncatchable crash.
- `images.decode` and `images.info` refuse an image whose header declares a
  width or height of 0 (`"images"`); a 0x0 GIF decoded to an image that
  `resize` crashed on. `images.fit` with a huge bound on one side (the "width
  only" call) scaled by the wrong side, and on a 32-bit build a bound past
  the int range was refused as out of range; it now means "this side only"
  there too.
- The entry source (a file, or stdin for `-`) and module files are refused
  over 64 MiB (8 MiB on `jennifer-tiny`), the cap `include`d files had, in
  every subcommand; a 300 MB stdin to `jennifer tokens -` took 3.4 GB. The
  tokens of all interpolation slots of a source count against one budget of
  1,048,576 (262,144); each slot was lexed with a fresh one. `jennifer fmt`
  refuses bracket nesting past 1000 levels, whose indented output grew with
  the square of the depth.
- A module writes to the entry program's output: under `jennifer profile` an
  `io.printf` in an imported module went to stdout, into the profile (a
  corrupt `--format=pprof` stream).
- `jennifer test --isolated` runs `setUp` and `tearDown` around each test, as
  the default mode does, and refuses `-` (stdin), which its per-test processes
  could not read again.
- `jennifer test --coverage` counts the statements of `match` arms and `spawn`
  bodies that did not run; they were missing from the total and the
  uncovered list.
- `jennifer ast` writes `try`, `throw`, field assignments, struct literals,
  field access and `len` in full; they were a bare Go type name.
- `jennifer serve --watch` stops the app with SIGTERM (SIGKILL after 5 s), so
  a program that catches `term` shuts down cleanly on a reload, and on Linux
  the app ends with the watcher. `serve` takes `-I=DIR` as `run` does.
- The REPL: Ctrl-C stops a running submission (a second one ends a session
  stuck in a blocking call); SIGTERM / SIGHUP restore the
  terminal; an open `[`, string or block comment continues on the next line;
  Tab is inserted; a multi-line entry is recalled line by line; `io.eprintf`
  output no longer stair-steps.
- `jennifer test --format=tap|junit` and `--coverage=json` send the tested
  program's output to stderr, so the report on stdout parses.
- `jennifer fmt` keeps a comment inside a `for` header from sending the next
  clause to column 0, and an empty file stays empty.
- A `JENNIFER_HOSTS` or `JENNIFER_RESOLV_CONF` file with a line over 64 KiB
  is read past it; the entries after it were dropped.
- `jennifer lint` and `jennifer test` refuse a system module dir that does
  not exist (`--sysmoddir`, `JENNIFER_SYSMODDIR`), as `run` does, exit 2;
  lint checked nothing in imported modules then, and said nothing.
- `font`: a CFF `flex1` chose its end direction with its last argument in the
  sum and could end horizontally where it should end vertically; a composite
  component placed by matched points (no `ARGS_ARE_XY_VALUES`) was moved by
  the point numbers instead, and `SCALED_COMPONENT_OFFSET` and
  `USE_MY_METRICS` were ignored; a font with both format-4 and format-12
  Unicode subtables could use the format-4 one and map no character past the
  BMP; the family name decoded every record, so a Mac record that is not
  UTF-8 failed the parse, and now Mac Roman is decoded as Mac Roman and
  surrogate pairs as one character; `kern` summed cross-stream and minimum
  subtables and ignored the override bit.

### Performance

| Area | Change |
|---|---|
| Value semantics | Last-use moves into literals, writes and `return` (M30.2); a parameter's last use moves (M30.5); read-only nested collections are borrowed (M30.3); 175 builders return owned results (M30.6); `$v = lib.f(..., $v)` updates in place for `binary.set*` / `concat`, `lists.push`, `maps.delete` (M30.29); a `for` loop that writes neither source nor variable iterates in place |
| Calls | `return` values travel through the call chain (M30.4); named callbacks count in the global-write analysis (M30.8) |
| `spawn` | The snapshot copies only the locals the body reads (M30.7); the body is resolved (M30.38) |
| Strings, structs | Slices and `+` reuse their operands' rune counts; field access by index; literals without intermediate maps |
| Front end | Nested `include` chains, the ownership pass and the `match` exhaustiveness check are linear; a missing-variant list names the first 10 |
| Libraries | Linear paths in `yaml` merges, `xml` namespaces, `toml` deep headers, `csv` quoting and `fromJson`, `asn1` SETs, `intl.formatNumber`, `font.glyphIds`; `net.readBytes` reads into a pooled 64 KiB chunk (so one call returns at most 64 KiB when nothing was buffered); resolver files are reparsed only when they change |
| Callbacks, encoders | `lists.reduce` moves its accumulator into the callback, so a reduce that appends is linear; `csv.format` / `writeRow` join a row that needs no quoting once; `protobuf.decode` counts first and allocates the field list once |
| Bundled modules | Linear paths found by the module validation: markdown headings, terms, emphasis and footnotes; rst grid tables; http headers, chunks and Digest; imap responses; args parsing; snmp walks; amqp confirms; orm builders; ical RDATE / EXDATE; tengine range bodies; semver ranges; dotenv references; docblock scanning; pdf escaping and justified text |
| Tools | `lint` indexes source lines once and runs L104 in linear time; `fmt` fills long operator chains per line |
