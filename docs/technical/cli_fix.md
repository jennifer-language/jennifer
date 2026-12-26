# Fixer (`cmd/jennifer/fix.go`, `internal/fix`)

`jennifer fix <path>...` rewrites the uses of deprecated or removed APIs
into their replacements, so code moves across a release that removes them
(M31.12). The rules live in `internal/fix`; lint reads the same table, and
`internal/lint/fixsites.go` finds the sites with lint's name resolution. A
path is a file or a directory: its `.j` and `.md` files and the scripts whose
`#!` line runs `jennifer` or `jennifer-tiny`, outside `vendor/` and hidden
directories. `-h` / `--help` prints the usage with the rule table.

```text
jennifer fix [--diff | -w] [--sysmoddir DIR] [-I DIR]... [--vendor DIR] <file|dir>...
```

| Flag | Effect |
|---|---|
| `--diff`, `-d` | The default: print a unified diff of the rewrites on stdout, write nothing. |
| `-w`, `--write` | Write each rewritten file (atomically, keeping its mode; a read-only or hard-linked file is refused), then run `jennifer fmt -w` on it. |
| `--sysmoddir`, `-I`, `--vendor` | Resolve `import`s as `run` does, so a prefix is known to name a bundled module. |

stdout carries only the diff, so `jennifer fix dir | patch -p1` applies it;
the listed sites, the review hunks and the manifest notes go to stderr.

| Exit | Meaning |
|---|---|
| 0 | Nothing to rewrite, nothing listed. |
| 1 | A rewrite is pending (`--diff`), or a site, a snippet or a manifest was listed for the reader. |
| 2 | Bad flags, an unreadable file, a file that does not lex, parse or resolve, a malformed version pragma or `engines.jennifer`. |

## Rules

Each rule carries the release that deprecated the old form and added the
replacement (`since`) and the release that removes the old form
(`removed`). `jennifer fix -h` lists them. A rule stays in the table after
the removal, so code written for an older release still moves:

| State | Lint | Marked by |
|---|---|---|
| deprecated | L301 (info) | `removed` is a later release |
| removed | L302 (warning), naming the replacement and `jennifer fix` | `removed` is in `removedReleases` (`internal/fix/rules.go`), the releases whose removals this interpreter has made |

| Kind | Rewrite | Rules (0.29.0, removed in 0.30.0) |
|---|---|---|
| rename | the function's name; the arguments stay | `dot.nodeWith` / `edgeWith` -> `attributedNode` / `attributedEdge`, `multipart.buildWith` -> `buildBoundary`, `oauth.authorizeWith` / `exchangeCodeWith` -> `authorizeParams` / `exchangeCodeRaw`, `soap.handleWith` -> `handleUnderstood`, `webapi.failWith` -> `failFields`, `websocket.connectOptions` -> `connectWith`, `channel.len` -> `size`, `decimal.div(a, b, scale)` -> `divRound` |
| options | the trailing argument into a field of an options literal, and the name where it changes | `net.readAll(c, n)` -> `readAll(c, net.ReadOptions{maxBytes: n})`, `compress.pack` / `stream` level -> `PackOptions{level}`, `images.encode` quality -> `EncodeOptions{quality}`, `images.resize` / `fit` filter -> `ResizeOptions{filter}`, `decimal.round` mode -> `RoundOptions{mode}`, `decimal.div` with a mode -> `divRound` with `RoundOptions{mode}` |
| snippet | the call replaced by code built from its arguments | `csv.parseWith(x, d)` (and `formatWith`, `formatSafeWith`, `readerWith`, `writerWith`) -> `csv.parseDialect(x, csv.dialect(d))`; `ical.calendarWith(p)` -> `ical.Calendar{prodid: p}`; `imap.appendWith(s, f, flags, msg)` -> `appendFlagged(s, f, msg, flags)`; `jsonrpc.clientWith(e, {...})` / `mcp.connectWith` -> `withHeader(client(e), name, value)` per header; `mqtt.connectWith(o, w, clean)` -> `connect(o)` with `will: w, resumeSession: not clean` added to the literal `o` |
| field | a field of a bundled module's struct, in literals and accesses | `http.Options.allowCrossOriginRedirect` -> `allowInsecureCrossOriginRedirect`; `websocket.Options.caCert` / `skipVerify` -> `tlsOptions: net.TLSOptions{...}` in a literal, `.tlsOptions.caCert` in an access |

| Kind | Rewrite | Rules (deprecated in 0.31.0, removed in 0.32.0) |
|---|---|---|
| rename | `lib.xWith(` -> `lib.x(`: the options struct becomes the optional last argument of `x` (M32.13) | `archive.unpackWith`; `asn1`, `cbor`, `json`, `msgpack`, `protobuf`, `toml`, `xml`, `yaml` `.decodeWith`; `json.encodeWith`; `xml.readerWith`; `compress.packWith` / `unpackWith` / `streamWith`; `decimal.roundWith` / `divRoundWith`; `fs.watchWith`; `heap.newWith`; `httpd.listenWith`; `images.decodeWith` / `encodeWith` / `resizeWith` / `fitWith`; `ml.logisticRegressionWith` / `kMeansWith` / `decisionTreeWith` / `decisionTreeRegressorWith` / `randomForestWith` / `randomForestRegressorWith`; `net.connectWith` / `readAllWith` / `startTLSWith` / `lookupWith` / `reverseLookupWith`; `os.spawnWith`; `serial.openWith`; `spi.openWith`; `sql.openWith` |
| rename | `mod.xWith(` -> `mod.x(` in the bundled modules, the same change | `acme.connectWith`; `amqp.publishWith`; `flatdb.openWith` / `saveWith` / `saveAsWith` / `lockWith` / `updateWith`; `jwt.verifyWith` / `verifyWithKeysWith` / `verifyJwksWith`; `label.cabWith`; `ldap.connectWith` / `startTlsWith`; `markdown.parseWith` / `toHtmlWith` / `toPdfWith`; `myst` and `rst` `.parseWith` / `toHtmlWith`; `ntp.queryWith`; `s3.getBytesWith` / `putWith` / `putBytesWith` / `listObjectsWith`; `snmp.clientWith`; `soap.parseWsdlWith`; `webdav.getWith` / `putWith`; `websocket.connectWith`; `zmq.connectWith` / `listenWith`; `csv.parseDialect` (and `formatDialect`, `formatSafeDialect`, `readerDialect`, `writerDialect`) -> `parse`; `oauth.discoverTls` / `discoverMetadataTls` -> `discover` / `discoverMetadata` |
| snippet | the call rewritten to its replacement: the app first, without the guard, only where the two provably behave alike (below); any other call is listed | `webapi.install(api, app, guard)` -> `webapi.attach(app, api)` (M32.17; the guard function is left unused) |
| snippet | a constructor without arguments to its struct's empty literal, which the declared field defaults make the default (M32.12) | `barcode.defaults()` / `plot.defaults()` -> `Options{}`, `ical.calendar()` -> `ical.Calendar{}`, `password.schema()` -> `password.Schema{}` |
| rename | a function parameter that shares a global's name (M32.25): the parameter, its docblock `@param`, and each `$name` in the body, read or written (`$name = ...` included), interpolation slots and func literals too, to `<name>Arg` (`<name>Arg2`, ... when the word is taken); a constant-style parameter is listed for a person. Needs no newer release, so no pragma is added | `func f(token as string)` -> `func f(tokenArg as string)` |
| options | a positional setting or a second options struct moved into the one options struct (M32.26) | `serial.open(path, baud)` -> `serial.open(path, serial.Options{baud: ...})`; `net.startTLS(conn, tls)` with a `net.TLSOptions` -> `net.startTLS(conn, net.ConnectOptions{tlsOptions: tls})` |
| snippet | `net.connectTLS` to `connect` with TLS on (M32.26) | `net.connectTLS(a[, t])` -> `net.connect(a, net.ConnectOptions{tls: true[, tlsOptions: t]})` |
| snippet | an `orm` column setter folded into the `orm.ColumnOptions` of the `orm.column` call it wraps (a new literal, or a field added to the one the call passes) (M32.28) | `orm.notNull(orm.column(s, n, k))` -> `orm.column(s, n, k, orm.ColumnOptions{notNull: true})`; `unique`, `autoIncrement` likewise; `orm.withDefault(orm.column(...), v)` -> `hasDefault: true, default: v` |
| snippet | a bundled function to its replacement with the arguments in the catalogue's order; listed when two arguments that change sides both run code | `webhook.stripeSign` / `stripeVerify` / `slackSign` / `slackVerify` / `timestampedSign` / `timestampedVerify` -> `signStripe` / `verifyStripe` / `signSlack` / `verifySlack` / `signTimestamped` / `verifyTimestamped` (body, signature, secret); `http.sendDigest` -> `sendDigestAuth` (options last); `label.text` / `barcode` -> `textAt` / `barcodeAt` (content before position); `mime.multipart(s, b, parts)` -> `multipartOf(s, parts, b)`; `orm.dropIndex(name, table, d)` -> `dropIndexOn(table, name, d)`; `plot.save(svg, path)` -> `writeFile(path, svg)`; `screen.newScreen(rows, cols)` -> `buffer(cols, rows)`; `totp.uri(issuer, account, secret)` -> `keyUri(secret, issuer, account)` |
| options | trailing settings of a bundled function into its options struct | `acme.pollAuthorization` / `finalize` with `intervalMs, maxTries` -> `waitAuthorization` / `finalizeOrder` with `PollOptions{...}`; `jwt.verifyLeeway(a, t, k, n)` -> `verify(a, t, k, jwt.Policy{leewaySec: n})`; `mqtt.publishRetain` / `publishBytesRetain` -> `publish` / `publishBytes` with `PublishOptions{retain: r}`, `publishQos1` -> `publishBytes` with `PublishOptions{qos: 1, retain: r}` |
| rename | a second name of the same function | `bloom.merge` -> `union` |
| field | a duration field whose name lacks its unit; a literal that sets both names is listed | `acme.AcmeError.retryAfter` -> `retryAfterSec`; `mqtt.Options.keepalive` -> `keepaliveSec`; `jwt.Policy.leeway` -> `leewaySec`; `ratelimit.Limiter.window` -> `windowSec`, `ratelimit.Result.retryAfter` / `resetSeconds` -> `retryAfterSec` / `resetSec`; `web.CookieOptions.maxAge` / `web.CorsOptions.maxAge` -> `maxAgeSec` |
| snippet | `orm.count` to `aggregate` (M32.28) | `orm.count(q, alias)` -> `orm.aggregate(q, "COUNT", "*", alias)` |

`install`'s guard reads the Api variable on every request, `attach` copies
the Api when it is called. fix rewrites an `install` call only when nothing
can tell them apart, and lists it otherwise:

| Condition | Listed when |
|---|---|
| the Api argument is a variable, and swapping it with the app keeps the order their calls run in | an expression, or the app runs code that may change the variable |
| the guard argument names a function whose whole body is `return webapi.guard($api, $ctx);` over that variable | a call or a func literal, or a guard that does more or reads another Api |
| the guard is used only as an `install` guard | it is also a middleware or a value elsewhere (the request marking `install` added goes) |
| the call is a top-level statement outside any loop | inside a function, a literal or a loop |
| nothing assigns the variable (or a field or element of it) once the call ran | a later top-level statement, or any function, func literal or spawn body, assigns it |

A 0.29.0 rule whose target 0.32.0 removed is followed through: `csv.parseWith(x, d)` ends at `csv.parse(x, csv.dialect(d))`, `websocket.connectOptions` at `connect`.

A shape rule whose count the options form shares (`images.resize(img, w, h,
x)`) matches only when the last argument's static type is certainly not the
options struct; an argument of unknown type is left alone. `net.startTLS`,
whose deprecated last argument is itself a struct (`net.TLSOptions`),
matches only when that argument certainly is one.

A rewrite keeps the prefix the call is written with (`dec.round` stays
`dec.`), edits only the call's own tokens, and keeps everything else,
comments included, byte for byte. A deprecated call nested in another's
argument is rewritten first; the outer one on the next pass.

## Resolution

Sites come from the parsed program, resolved as lint resolves them:

| Name | Resolved through |
|---|---|
| a library prefix | `use NAME;` / `use NAME as ALIAS;` |
| a module prefix | `import "x.j" [as ALIAS];` that resolves to the system module dir (a `./x.j` of the user's own, or another file named like a bundled module, is not one) |
| a field access | the typer (`$o.caCert` where `$o` is certainly a `websocket.Options`) |
| a test overlay `x_test.j` | the module `x.j` spliced in front, as `jennifer test` runs it; sites in `x.j` are left to fixing `x.j` |
| an included file | its own `use` / `import`s plus those, and the types and top-level variables, of the file that `include`s it (in its directory or up to two above; a `_test.j` includer with its module spliced) |

A call written in a string, a raw string or a comment is never a site. A
call inside an interpolation slot (`"{csv.parseWith(...)}"`) is listed.
Only qualified names are sites: a module calling its own deprecated
function bare is left to the removal. A function named as a value
(`def f as func init json.decodeWith;`) is a site of the rules for its name
(not of a call shape, which needs the arguments): a rename applies, any
other rule lists it. A struct literal written into a `when` value goes in
parentheses.

## Floors

| Floor | Read from |
|---|---|
| the file's | `# pragma-jennifer-version: >=X.Y.Z [<A.B.C]` |
| the deck's | `engines.jennifer` of the nearest `deck.toml`, `deck.yaml` or `deck.json` above the file |

A rule applies while the higher of the two floors is below its `removed`
release (code that needs that release cannot be using the old form). A
pragma whose upper bound is at or below the rule's `since` pins the file
below the replacement: its sites are listed, not rewritten. After a
rewrite the pragma's floor is raised to the highest `since` of the rules
applied (its upper bound kept); a file without a pragma gets
`# pragma-jennifer-version: >=` that release in its header:

| Header | The pragma goes |
|---|---|
| has other `# pragma-jennifer-` lines | before the first of them |
| starts with a shebang or `# SPDX-` lines | after them, then a blank line |
| neither | on the first line, then a blank line |

A manifest below that floor is named on stderr and never edited.
Markdown blocks are reviewed under every rule. A rule without a `since` (the
parameter rename) needs no release, so an upper bound never pins it.

The output of a run contains no deprecated form a rule rewrites, so a
second run changes nothing.

## Listed sites

A site no rule can place is listed as `file:line:col: rule: reason`, never
guessed:

| Case | Why |
|---|---|
| wrong argument count | the call is broken already |
| `imap.appendWith` whose flags and message both run code | swapping them changes which runs first |
| `clientWith` / `connectWith` headers not a map literal, or two names equal but for letter case | there is no header list to unroll; `withHeader` would merge the pair |
| `mqtt.connectWith` options not an `Options{...}` literal, or one already setting `will` / `resumeSession` | there is no literal to add the fields to |
| `net.readAll` cap neither an integer literal nor a top-level integer constant; a negative one without `use math;` | a negative cap meant none, which `ReadOptions` spells `math.MAX_INT` |
| `websocket.Options` literal without `use net;`, or also setting `tlsOptions` | `tlsOptions` is a `net.TLSOptions`; the two would have to be merged |
| an `orm` setter whose argument is not an `orm.column(s, name, kind[, opts])` call (a variable, another function's result), whose `opts` is not an `orm.ColumnOptions{...}` literal, or whose literal already sets the field | the column the setter decorates is not in the call, or its options cannot take the field; a person sets it on that column's `orm.column` call |
| a comment inside the source a rewrite drops or moves | it would be lost |
| inside an interpolation slot | the rewrite would put quotes and braces inside a string |
| a function named as a value whose replacement is called differently (`def f as func init plot.defaults;`) | there is no call to rewrite |
| a parameter whose new name passes 64 characters | the lexer reads no longer identifier |

## Snippets

Code `fix` cannot run as a file is reviewed: the rules run over it and the
result is printed on stderr as a diff labelled `(... review only)`; it is
never written, `-w` included.

| Snippet | Found as |
|---|---|
| Markdown block | a fenced block (```` ``` ```` or `~~~`) whose info string starts with `jennifer` |
| docblock example | the lines after an `@example` tag of a `/** */` comment, to the next tag, without the ` * ` margin |

A snippet is read with the namespaces the rules name (`csv`, `net`,
`decimal`, ...) bound under their own names unless it declares them, and
without scope resolution (it may use variables of the text around it). A
snippet that does not parse is skipped, and listed when it names a
deprecated function or field.
