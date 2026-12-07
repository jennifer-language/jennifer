# Jennifer - Roadmap

Where Jennifer is going: the planned releases up to 1.0.0, what 1.0.0
requires, and the work that follows it: governance and contribution policy
(M33) and the platforms (M34). What has shipped is in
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
| [M30](#m30---0290) | 0.29.0 | copy elision and in-place updates, streaming and binary formats, function signatures, grapheme clusters, the conventions survey, hosts-file, UTC-offset and PDF fixes |
| [M31](#m31---0300) | 0.30.0 | the document model: text writers, an HTML reader, metadata, maths, positions, loss reports, transforms |
| [M32](#m32---0310) | 0.31.0 | performance groundwork: allocation-free map keys, types and function values without the AST |
| [1.0.0](#requirements-for-100-stable) | 1.0.0 | the requirements for a stable release, the licence terms included |
| [M33](#m33---project-governance-licensing-and-contribution-policy-was-m32) | after 1.0.0, or before the first outside contribution | governance, CLA vs. DCO, contribution policy |
| [M34](#m34---multiplatform-promote-macos--windows-to-supported-was-m31) | after 1.0.0 | macOS and Windows promoted to supported platforms |

---

## M30 - 0.29.0

Copy elision, streaming and binary formats, function signatures (declared
return types, library and module functions as values), grapheme clusters, and
the removal of what 0.28.0 deprecated (M30.25). Entries keep their former M28
or M29 number as `(was M28.n)`.

#### M30.2 - value-semantics copy elision (return / const read) (was M28.6)

**Done.** Value semantics deep-copy a compound on every store. Measured on
`main` after M30.3, M30.5 and M30.6, three hand-off shapes still copied a
value nothing else would read again:

| Shape | Copied before |
|---|---|
| `$segs[] = Segment{points: $xs}` with `$xs` not read again | `$xs` twice: into the literal, then the literal into the list |
| `$pts[] = Pt{...}`, `$m[k] = Row{...}` | every fresh literal or owned result once (a field write already skipped it) |
| `return Cur{names: $c.names, at: $c.at + 1}`, called as `$c = step($c)` | the table, every step (`@deckyard/sheets` paid 1.2 ms a row and moved its table into `bytes`) |

- **Last-use moves** (`markLastUseMoves`): a local's last use as a literal
  element or as the whole value of a write takes its backing (`VarExpr.Move`),
  and `def x init $y` on `$y`'s last use with `x` written sets
  `DefineStmt.Move`. Conditions: bound once by a mutable `def` that does not
  borrow anyway (written, or initialised with nothing, a literal or a call);
  named once in the statement and never after it; no loop or `try` between the
  binding and the use; a `for` init variable counts as outside the loop. The
  moved name counts as written for the borrow passes. Parameters are not
  moved: the move would cost a copy at the call on paths that never reach it.
- **Private stores:** an append, index or field write stores a fresh literal,
  an owned result or a moved variable without the copy (`storeValuePrivate`).
- **Return field moves** (`markReturnFieldMoves`): a field chain off a
  parameter, as an element of a `return`'s literal, is taken without a copy
  when the call bound the parameter by copy or move (`Binding.Owned`), and
  copied when it borrowed it. One chain per parameter per `return`. A bare
  parameter there (`return Block{inlines: $inlines}`) is taken the same way
  (`VarExpr.MoveIfOwned`), and a parameter bound from a temporary (a fresh
  literal or an owned result) counts as owned even when borrowed: a builder
  like `@deckyard/docs`'s `paragraph([...])` no longer copies its list.
- **`const` reads:** `def t init TABLE` is already borrowed when `t` is not
  written; a written `t` needs its copy.
- **Guarantee, documented:** a read-only parameter is borrowed, so a `bytes`
  (or list, map, struct) argument of any size costs nothing to pass
  (`docs/user-guide/performance.md`, `types-and-values.md`).
- **Tests:** `TestAliasLastUseMove` (a later write, a loop between binding and
  use, a catch, a borrowed alias, a `for` init variable moved by its step, two
  references in one statement, a loop variable, a spawn after, and a legal
  move in a loop body), `TestAliasReturnFieldMove` / `...Borrowed`,
  `TestLastUseMoveDoesNotCopy` (293 to 109 MiB), `TestReturnFieldMoveDoesNotCopy`
  (470 MiB to under 32). Each guard was shown to fail its case when removed.
- **Measured** (`main` build, 2026-12-03): 2,000 cursor steps over 5,000
  names 0.31-0.38 s to 4 ms; 200 segments of 2,000 points 0.53-0.57 s to
  0.38-0.44 s (building the points dominates).

Not this milestone: copy-on-write in general; a field read off a parameter
outside a `return` (the frame may still read it). The allocation budget
still charges a field moved into a returned literal as a copy.

#### M30.3 - borrow nested collections (was M28.21)

**Done.** A parameter or local of a nested collection type (`list of list of
float`, `map of string to list of int`) never borrowed, because
`stampDeclaredType` stamps the inner element type into each nested element,
which would write into the caller's shared backing. A matrix helper over a
20000 x 10 matrix called 2000 times took 41 s copying; `@deckyard/
forensicgenetics` copied 2.3 GiB passing pedigree messages this way.

- **Rule:** `borrowSafeType` accepts every list and map. At run time
  `borrowable` borrows a nested value only when every inner container already
  carries its declared type (`stampedAs`, read-only, one header per inner list
  or map, never their scalars); then `stampTopLevel` writes only the binding's
  own header. Otherwise the value is copied and stamped as before. Parameters
  (`bindArg`, which now reports whether it borrowed, for the copy accounting)
  and borrowed `def`s share the check.
- **Why not stamp the header alone:** an unstamped empty inner list (from a
  literal argument `[[]]`) then stays generic and is accepted by a later
  `list of int` parameter that the copy's `list of float` stamp refuses.
  `TestAliasNestedBorrow` shows that difference with the check removed.
- **Tests:** `TestAliasNestedBorrow` (reads, a writing callee reached through a
  borrowing one, a `map of string to list of int`, the literal case), the
  parser's borrow tables.
- **Measured** (`main` build, 2026-12-02): v4 `nested read param` 572 ms to
  11 ms (`wrapped nested read` 2-3 ms); 2,000 calls over 20,000 inner lists
  6.1 s to 1.6 s, against 0.03 s wrapped in a struct: the check costs about
  38 ns per inner container per call.

#### M30.4 - statement results without a `Value` (was M28.23)

**Done.** Statement dispatch was the bulk of a tight loop: every statement
returned a `blockResult` that embedded a whole `Value` (the `return` value)
and the position of a `break` / `continue` as a file string and two ints, so
each statement copied all of it up through four levels of calls although
almost none return anything. On `main` (2026-12-03) `execStmt`, `execStmts`,
`execStmtRaw` and `execBlock` still held 25% of the flat time of the
interpreter's loop and call benchmarks.

- `blockResult` keeps the three flags and, for `break` / `continue`, the
  statement itself (its position for the misuse error): about 24 bytes.
- **The `return` value** goes on the call chain (`CallChain.ret`, set by
  `setReturn`); the four call sites and `runSpawn` take it (`takeReturn`) and
  clear the slot. Only the deferred calls of the blocks a `return` leaves run
  in between, and they return through the same chain, so `finishFrame` keeps
  the frame's value aside while they run.
- `CallChain` is padded to a whole number of 128-byte lines: with `ret`,
  jennifer-tiny's chain is 136 bytes.
- **Tests:** the flow semantics suites as they are;
  `TestDeferredCallKeepsReturnValue` (a deferred function returning its own
  value from an inner block, a loop and a spawn), which fails without the
  save in `finishFrame`.
- **Measured** (Go build, 2026-12-03, alternating runs): `primes` 4.25 s to
  2.8-3.5 s, `fib(23)` 32-37 ms to 26-30 ms; `BenchmarkBlockHeavyLoop`
  91 ms to 62 ms, `BenchmarkCallHeavyFib` 67 ms to 49 ms,
  `BenchmarkCallInLoop` 169 ms to 141 ms. jennifer-tiny builds and passes the
  golden examples; it was not timed.

#### M30.5 - move a parameter into a local on its last use (was M28.25)

**Done.** The accumulator `func merge(doc as Document, f as Feature) { def out
as Document init $doc; $out.features[] = $f; return $out; }`, called as
`$doc = merge($doc, $f)` in a loop, was O(n^2): the local `def` deep-copied the
whole accumulator on every call.

- **Analysis** (`markLastUseDefs`, run before the borrow passes): `def x init
  $p` where `$p` is a parameter, `x` is written (an unwritten `x` is a borrowed
  `def` already), and nothing that can run after it names `$p` (the rest of its
  block and every enclosing block; any node the scan does not know counts as a
  use). Not inside a loop, a `try` or a spawn body. It sets `DefineStmt.Move`.
- **Ownership:** a moved-from parameter counts as written in `writeScan`, so it
  is never borrowed (bound by copy, or by move under the caller's `MoveArg`),
  and no borrowed `def` or in-place loop aliases it. `execDefine` stores a
  moved value without the copy, as a fresh literal.
- **Lint:** L205's copy-to-local shape with a moved `def` is treated as the
  direct-mutation shape: not reported when every call moves the accumulator.
- **Tests:** `TestLastUseDefAnalysis` (last use, a later read, unwritten local,
  loop, `try`, branch, a read after the branch, an alias taken before, a later
  spawn), `TestAliasLastUseDefMove` (caller values from top level, a method
  local, an alias of the parameter, a branch), `TestLastUseDefMoveDoesNotCopy`
  (2,000 merges allocate under 16 MiB, 235 MiB without the move), L205 cases.
  Each was shown to fail without its guarantee.
- **Measured** (`main` build, 2026-12-02): 8,000 merges inside a function,
  1.89 s to 0.03 s. From top level the call still copies its argument once per
  call (a global never moves into a user function).

#### M30.6 - owned builtin results: no copy at the binding site (was M28.26)

**Done.** A binding site (`def x init ...`, `$x = ...`) deep-copied a builtin
call's result, although the Go function had just built it and nothing else held
it: `strings.chars`, `binary.readFloats`, `regex.find` and most builders paid
for their result twice, 60-80% of the copies `profile --allocs` reports in the
Deckyard decks.

- **Registration:** `RegisterNamespacedOwned` marks a builtin whose every
  result is private: no bytes array, list, map or struct in it is shared with
  an argument, with interpreter or package state, with a previous result, or
  with another place in the same result. `resolveQualifiedRefs` stamps
  `QualifiedCallExpr.OwnedResult`, and `ownedCallResult` accepts it like a
  `ReturnsOwned` function. The builtin's `internal/libsig` line starts with
  `owned`; `TestLibsigCoversInstalledBuiltins` keeps the two in step.
- **Marked:** 175 builtins in 24 libraries after a per-builtin audit: the
  builders of `binary`, `lists` (also `first` / `last` / `find`, which return
  a deep copy), `maps`, `strings`, `regex`, `encoding`, `fs`, `compress`,
  `archive`, `hash`, `crypto`, `os`, `stats`, `time`, `net`, `linalg`,
  `images`, `asn1`, `uuid`, `path`, `xml`, and the `json` / `yaml` / `toml` list
  getters. Not marked: results that are native objects (`json.Value`,
  `images.Image`, `decimal.Decimal`, ...; a binding already shares the handle)
  and handle structs. `lists.sortBy` / `sortWith` returned their argument for
  a list under two elements and now copy it.
- **Tests:** each library's `TestOwnedResults` calls every marked builtin
  directly, checks no backing overlaps an argument, a second call's result or
  another part of the same result, then overwrites the result and checks the
  arguments; the shared checker is `internal/ownedtest`. Each was shown to fail
  with an aliasing builtin. `TestOwnedBuiltinResultIsNotCopied` checks the
  `--allocs` table has no copy at the binding site.
- **Measured** (`main` build, 2026-12-02): `binary.readFloats` of 1M values
  bound with `def`, 20 calls: 0.37-0.52 s to 0.21-0.24 s; `strings.chars` of
  100,000 runes, 300 calls: 1.2-1.4 s to 0.9-1.05 s; `regex.find` bound as a
  `regex.Match`: no copy (937.5 KiB per 2,000 before), run time within noise,
  since the `Match` copy had become small.

Not this milestone: a function that returns an owned builtin's result
(`return strings.split(...)`) is not yet `ReturnsOwned`, since the ownership
pass runs before builtin calls are stamped; copy-on-write in general; the
module-boundary rebuild of deck structs (M29.14). M28.35 was merged into this
entry.

#### M30.7 - capture only the locals a `spawn` body reads (was M28.27)

**Done.** The spawn snapshot copied every local in scope, used or not: 300
spawns beside a 1,000,000-element local took 3 s. The capture analysis already
walks the body for the globals it needs; the enclosing locals it needs are the
names the body itself (or a spawn nested in it) reads, since a function it calls
cannot see them, so `snapshotForSpawn` copies only those (0.04 s). A body with a
node the walk cannot bound copies every local, as before. The walk now also
covers the arguments of module calls, func-value calls and callback builtins,
which it skipped once it knew the globals were unbounded.

#### M30.8 - borrow through named callbacks (was M28.36)

**Done.** In a program with a mutable top-level `def`, a parameter is borrowed
only in a function the M25.2 analysis stamps `GlobalSafe`, and a call to any
callback builtin (`lists.map`, `filter`, `reduce`, `find`, `any`, `all`,
`sortBy`, `sortWith`, `meta.call`, `meta.callMain`, the `testing` runners)
marked the caller unsafe, as did every function reaching it. With one unused
top-level `int`, 200 calls of a function ranking with `lists.sortBy(xs, key)`
over a 2000-element `list of P` copied 726 MiB (1.0 s), although `key` wrote
nothing. `@deckyard/forensicgenetics` and `@skiffyard/mitoleaf` carry a
workaround (`lists.sort` on plain keys).

- **Rule:** a `lists` callback builtin whose func argument (always `args[1]`)
  is a bare top-level function name is a named call of that function in
  `globalHazardScan.qualifiedCall` (`namedCallback`): the caller is
  `GlobalSafe` exactly when that function is. The name must not be a local of
  the scanned body (a local `def const KEY as func init OTHER` takes
  precedence over `func KEY`) or a library constant.
- **Still fail-closed:** `meta.call` / `callMain` and the `testing` runners
  (dispatch by string); a function held in a variable, field or parameter, a
  library or module function value; a named callback inside a `spawn` body,
  whose locals the scan does not collect. The argument-snapshot and
  spawn-capture walkers still treat every callback builtin as unknown code.
- **Not done:** the wider option, borrowing an argument rooted in the
  caller's own local whatever the callee reaches, which needs a "may alias a
  global" bit carried through borrowed bindings.
- **Tests:** `TestBorrowM252UnsafeFunctionsKeepCopy` (a named key writing a
  global, one reaching a writer, a local constant shadowing a pure function,
  a function in a parameter), `TestBorrowThroughNamedCallback` (200 calls over
  2000 structs allocate under 32 MiB, 149 MiB without the rule). Each was
  shown to fail without its guard.
- **Measured** (`main` build, 2026-12-03): v4 `sortBy callee read` 581 ms to
  15 ms.

#### M30.9 - streaming HTTP responses and server-sent events (was M28.29)

**Done.** `http` read every response whole before returning it, which blocked
server-sent events (SSE, `text/event-stream`: the LLM decks `openai`,
`anthropic`, `gemini`, Firebase listeners, MCP's streamable HTTP transport)
and any large download processed as it arrives. Two layers, both pure `.j`
over `net`:

- **`http` streaming responses.** `openStream(method, url, headers, body,
  options) -> Stream` sends the request and returns with the head read and the
  body unread (`status`, `statusText`, `headers` on the handle).
  `readStream(stream) -> StreamRead{data, done, stream}` returns one chunk
  under chunked framing, otherwise what has arrived, at most 64 KiB
  (`Stream.pieceBytes` lowers it); `done` comes with empty `data` and closes
  the connection. `closeStream` ends it early. The handle threads the
  connection, framing, bytes due, chunk phase and over-read bytes. `Options`
  gives TLS, the body cap over the whole stream and the per-read idle timeout;
  `maxRedirects` / `maxRetries` above 0 are refused (kind `"http"`), not
  ignored. Chunk lines must end in CRLF; framing is bounded as for `send`. The
  head reading of `readOneRaw` became `readHead`, shared by both paths.
- **`sse` module.** `open(method, url, headers, body, options) -> Stream`
  (sends `Accept: text/event-stream`; a status other than 200, which WHATWG
  requires, or another Content-Type throws `sse.SseError{kind: "sse", message,
  status, headers, body}`), `next(stream) -> Read{event, done, stream}`,
  `close`, `Stream.lastId`, `Event{event, data, id, retryMs}`, `parse(text)`,
  `format(event)`. The parser follows the spec (CR / LF / CRLF, BOM, comments,
  multi-line `data`, `"message"` default, `retry` all digits, last `id` kept,
  unfinished last event dropped); invalid UTF-8 is an `SseError`, not
  replaced. A line or an event's data over 16 MiB is `"limit"`. `Event.id` /
  `retry` are the stream's values at dispatch. Reconnection stays with the
  caller. The stream reads 4 KiB at a time, so the bytes it carries between
  `next` calls stay small (each call copies the handle): 200,000 small events
  in 11.5 s, 26.8 s with 64 KiB reads.

Closing a stream from another task ends a blocked read with kind `"closed"`;
`task.cancel` of the reading task also ends it (`net` supports that now).
Default binary only. Serving a stream stays an `httpd` addition of its own;
`sse.format` is ready for it. Tests (`http_test.j`, `sse_test.j`) run against
fake servers on `net.listen` writing frames with pauses: chunked, Content-Length
and close-delimited bodies, a frame split across reads, a CRLF split between
chunks, keep-alive comments, BOM, bodiless answers, non-200 before reading,
caps, malformed framing, an idle-timeout breach and a close from another task.
Shipped with `docs/modules/sse.md`, the index and `SUMMARY.md` entries,
`examples/modules/sse_demo.j` (self-contained, loopback), `modules/README.md`
and a `JENNIFER.md` bullet. The `mcp` client could now read a POST's event
stream as it arrives and open the GET stream; adding that transport and its
sessions to `mcp` is a separate step. Additive.

#### M30.10 - streaming request bodies (was M28.67)

**Done.** `http` took a request body as a whole `string` or `bytes`, so an
upload held the file in memory about three times over (`@deckyard/gemini`'s
Files API upload: 200 MB peaked at 609 MB RSS).

- `http.sendFile(method, url, headers, path, options) -> Response`:
  the file is read 1 MiB at a time and written as it goes, `Content-Length`
  from its size (no chunked encoding). The path must be a regular file
  (checked before connecting); a file that ends early or has bytes past its
  size once sent changed size, kind `"http"`.
- `http.sendParts(method, url, headers, parts, options) -> Response`
  for a `list of multipart.BodyPart{data, path}` (one of the two per piece).
  `BodyPart` lives in `multipart`, not `http`: `multipart` runs on both
  binaries and cannot import `http` (capability `net`), while `http` can
  import `multipart`. `multipart.fileFrom(name, filename, mime, path)` makes a
  `Part` whose body stays on disk (`Part` gained `path`), and
  `multipart.buildParts(parts) -> Streamed{contentType, parts}` returns the
  pieces with the Content-Type (a list alone would lose the boundary); `build`
  and `buildBoundary` refuse a `fileFrom` part.
- Redirects are not followed and nothing is retried: `maxRedirects` /
  `maxRetries` above 0 are refused (kind `"http"`).
- Measured (loopback, a drain server in another process): 200 MiB through
  `sendFile` peaks at 35 MiB RSS, `sendParts` 34 MiB, 1 GiB 36
  MiB; `sendBytes` of `fs.readBytes` 628 MiB; an empty program 19 MiB. The
  suite sends a 3.2 MB file and two 32 MiB files that grow and shrink
  mid-send; the RSS bound is not a CI test (measured by hand).

#### M30.11 - streaming `xml` decode (was M28.4)

**Done.** A pull reader for documents too large to hold as a tree (the geo
deck wrote a hand scanner to avoid `decode`; the whole XML family is long flat
lists of small records). `xml.decode` stays for small documents.

- **Surface.** `xml.reader(string|bytes) -> xml.Reader` (=
  `xml.readerWith(src, xml.DecodeOptions)` with zero options: lower depth /
  node caps, root namespaces), `xml.next(r) ->
  xml.Event` (`"start"` / `"text"` / `"end"`, then `"eof"` on every later
  call), `xml.nextElement(r, step[, ns]) -> xml.Event` (kind `"element"`, its
  `node` the next matching element read whole, the "iterparse" shape; or
  `"eof"`), `xml.close(r)` (a second close is a no-op, use after close throws
  `"closed"`). `xml.Event{kind, tag, text, depth, node}`: `node` is the start
  tag's element (attributes, no children) or the `nextElement` sub-tree, read
  with the existing accessors.
- **Local-name matching.** `nextElement`'s step is one path step: `name`,
  `*:local` (any namespace, so `*:trkpt` reads a `gpx:`-prefixed file) or
  `*`, and with a prefix map it matches by namespace, as `get` / `findAll` do.
- **Same rules as `decode`.** The reader drives the decoder's own functions
  (prolog, start tag with namespace resolution, text, CDATA, end tag) one
  step at a time instead of recursing; a test rebuilds the tree from the
  events for every input of the xml tests (valid and malformed) and requires
  decode's tree or decode's exact error, and a fuzz target does the same.
  UTF-8 and the allowed characters are checked when the reader is made.
- **Memory.** The input plus the open-element stack. A 10 MB GPX (100,000
  track points) peaks at 145 MB RSS with `decode` + `findAll` (the compact
  tree had already brought it down from ~1.5 GB) and 43 MB with
  `nextElement`. Bytes input is copied once into a string (the reader
  outlives the call, and the caller may write its bytes in place).
- **Handle** is an opaque native object (`NativeObjectVal`, a mutex in the
  payload) the garbage collector frees: no registry, no cap, not forgeable;
  copies share the cursor, and `xml.close` is an optional early release. A
  reader drops its input at `"eof"` or its first
  error, which it repeats. The depth cap is decode's; the node cap applies
  per start tag's attributes and per `nextElement` sub-tree, not to the
  stream. Hand-rolled, both binaries.

**Requires:** M20.2 (`xml` library). Follow-on: the same DOM blowup is shared by
`json` / `toml` / `yaml` (all 280-byte-`Value` trees); a streaming decode there is a
later generalization, not part of this.

#### M30.12 - `cbor` library (was M28.30)

**Done.** CBOR (RFC 8949) as a system library over the shared
`internal/lib/doctree` tree, designed like `json` / `toml` / `yaml`:
`cbor.decode(bytes)` / `decodeWith(bytes, cbor.DecodeOptions) -> cbor.Value`,
`cbor.encode(v) -> bytes`, and the whole read / walk / write surface by JSON
Pointer (`typeOf` with `"missing"`, `get` / `has` / `keys` / `length` / `as*`,
`isNull`, `isDatetime` / `asDatetime`, `map` / `list` + `set` / `insert` /
`append` / `remove` / `move`), plus `asBytes`. A core library for WebAuthn /
passkeys, COSE (RFC 9052) and CWT. Hand-rolled (`internal/lib/cbor`), no
dependency, TinyGo-clean, both binaries.

- **Integer map keys.** A tree container records a key kind per member in a
  parallel slice only CBOR and MessagePack trees allocate. An int key is
  addressed by its decimal pointer token (`"/-1"`), `keys` lists it in
  decimal, `encode` writes it as an integer. `keyKinds(v[, ptr])` reports
  `"int"` / `"string"` per member, `setIntKey(v, ptr, key, value)` upserts an
  int-keyed member, and `cbor.map` / `encode` keep the `int` keys of a
  Jennifer map. A map holding both `1` and `"1"`, or a key of another type, is
  a decode error; `set` replaces an existing int key's value and adds new keys
  as strings.
- **Strict decode:** integers outside int64, bignums (tags 2 / 3) that do not
  fit it, any tag but 0 / 1 / 2 / 3 (named; the self-describe tag 55799 is
  dropped at the start of the input), `undefined` and the other simple values, duplicate keys,
  invalid UTF-8 (per chunk) are errors. Tag 0 must hold RFC 3339 text, tag 1
  a finite number; both decode to `datetime` and encode back with their tag
  and form. Half / single / double floats decode to `float` (a non-finite one
  is a `float` `asFloat` refuses); byte strings to `bytes`; indefinite
  lengths decode.
- **`encode`** writes the core deterministic encoding (section 4.2.1):
  shortest heads, definite lengths, keys sorted by their encoded bytes, each
  float in the shortest exact width (NaN as `f97e00`). A `bytes` value is a
  byte string, a `time.Time` tag 0 text in its own offset.
- **Errors and caps:** malformed input is kind `"cbor"`, a
  `CborError{kind, message, offset}` (the shared accessors' `"cbor"` errors
  too, offset -1). Depth and node caps as `json`'s (plain `"limit"`), with
  every declared length or count checked against the remaining input and the
  node budget before allocating.
- Tested against the RFC 8949 Appendix A examples both ways (preferred,
  indefinite and wide forms), malformed and limit cases, every half float,
  and a round-trip / determinism `FuzzDecode`; `examples/cbor.j`. Additive.

#### M30.13 - `msgpack` library (was M28.31)

**Done.** MessagePack as a system library on the same tree, reusing `cbor`'s
integer keys: `msgpack.decode(bytes)` / `decodeWith -> msgpack.Value`,
`msgpack.encode(v) -> bytes`, the shared surface, `asBytes`, `keyKinds` /
`setIntKey`. For Neovim's RPC, fluentd and MessagePack-RPC. Hand-rolled
(`internal/lib/msgpack`), no dependency, TinyGo-clean, both binaries.

- A `uint 64` above int64 is an error; `float 32` / `float 64` decode to
  `float`; `bin` becomes `bytes`, `str` must be valid UTF-8; the timestamp
  extension (type -1, 32 / 64 / 96 bit, nanoseconds at most 999999999)
  becomes `datetime` (UTC), any other extension type is an error naming it;
  keys are str or integers, duplicates refused; `0xc1` is refused. A value in
  a wider format than needed decodes.
- `encode` picks the smallest format for each value (`float 32` only when
  exact, the smallest timestamp) and keeps map order. A `time.Time` becomes a
  timestamp, its offset dropped.
- Malformed input is kind `"msgpack"`, a `MsgpackError{kind, message,
  offset}`; caps as `cbor`'s. Tested against the spec's format table at each
  width boundary both ways, wider forms, malformed and limit cases and a
  round-trip `FuzzDecode`; `examples/msgpack.j`. Additive.

#### M30.14 - `protobuf` wire library (was M28.61)

**Done.** Protocol Buffers' binary wire format as a Go system library,
schema-free by field number, for the device decks (Hoymiles DTU, ESPHome
native API), Prometheus remote write, binary OTLP, Meshtastic and the
descriptor-driven `protobuf` deck idea; gRPC stays a separate question
(`horizon.md`). Hand-rolled (`internal/lib/protobuf`), no dependency,
TinyGo-clean, both binaries.

- `decode(b) -> list of Field{number, wire, value, data}`, one entry per
  occurrence in wire order; `wire` is `"varint"`, `"fixed64"`, `"bytes"` or
  `"fixed32"`, `value` a varint or the raw fixed bits as an `int`, `data` a
  length-delimited payload. `encode(fields)` writes them back (minimal
  varints), refusing a `Field` it cannot write as given; `decode(encode(f))
  == f`. `find` / `first(fields, n)`; a nested message is `decode(f.data)`.
- Readers `asSint` (zigzag on a varint, sign-extended sfixed32 / sfixed64 on
  a fixed field), `asUint64` (refuses 2^63 and up), `asBool` (0 or 1 only),
  `asFloat`, `asDouble` (NaN / infinity refused), `asString` (valid UTF-8),
  `asPacked(kind, f)` over the 14 scalar kinds (`list of int` / `float` /
  `bool`; a field of the scalar's own wire type reads as one element, so
  unpacked repeated fields read the same way). Makers `varintField`,
  `sintField`, `fixed32Field`, `fixed64Field`, `floatField`, `doubleField`,
  `boolField`, `stringField`, `bytesField`, `messageField`, `packedField(kind, n, values)` (argument order per conventions.md).
- Framing: `varintBytes`, `readVarint(b, off) -> VarintRead{value, next}`,
  `delimited`, `readDelimited(b, off) -> DelimitedRead{data, next}`.
- Strict: a varint over 10 bytes or 64 bits, field number 0 or above
  2^29 - 1, a truncated value, a length past the end (checked before
  allocating), groups (wire types 3 / 4, named) and wire types 6 / 7 are
  kind `"protobuf"`, a `ProtobufError{kind, message, offset}`. The field
  budget (`limits.MaxDecodedNodes / 2` per `decode`, lowered per call by
  `decodeWith(b, DecodeOptions{maxFields})`; `limits.MaxDecodedNodes` values
  per `asPacked`, bounded by the field's data, no option) is a plain
  `"limit"` error. Misuse, a reader on another wire type and a value
  Jennifer cannot hold are `"runtime"`.
- Tested against `protoc --encode` goldens for every scalar type, packed and
  unpacked repeated, negative int32 / int64, zigzag extremes and the limit
  cases, plus random round-trips and `FuzzDecode`; `examples/protobuf.j`.
  The encoder moved into `internal/protowire` (varints, tags, fields,
  dependency-free), and `jennifer profile` writes its pprof output with it
  instead of its own hand-written encoder: one wire encoder in the project.
  The pprof bytes are unchanged (checked byte for byte in statement,
  allocation and sampling mode). Additive.

#### M30.15 - `net` Unix domain sockets and file-descriptor passing (was M28.33)

**Done.** `net` reaches local services behind a socket file and passes open
descriptors (`SCM_RIGHTS`), in the `net` library (Go):

- **Addresses on the existing handles.** `unix:path` is a stream socket for
  `connect` / `connectWith` / `listen` (every read, write, deadline, idle
  timeout, cancel and `close` unchanged), `unix:@name` the Linux abstract
  namespace, `unixgram:path` a datagram socket for `listenUDP` and as a
  `sendTo` peer (`unixgram:` alone: an unbound sender, for `sd_notify`);
  `recvFrom`'s `peer` is `unixgram:<path>` or `""`, and `truncated` comes
  from `MSG_TRUNC`. A path is at most `sun_path` less its NUL (107 bytes on
  Linux), not empty, no NUL, not a lone `@`; relative paths resolve against
  the working directory. `net.address` returns the path (the dialled one for
  a client, `""` for an unnamed peer). TLS, `abort`, `setBroadcast` and
  `bindToDevice` refuse unix sockets. `net.peerCred($conn) -> net.Cred{pid,
  uid, gid}` reads `SO_PEERCRED` (Linux).
- **Shared listen rules** (`internal/unixsock`, which `httpd` now uses too):
  the socket file is `0660` whatever the umask, never looser (on Linux a
  `fchmod` before `bind`, so the kernel knows the socket by its real path and
  a datagram receiver can answer; elsewhere `httpd`'s private-directory link
  for streams); a file already there is cleared only when a probe connect
  gets `ECONNREFUSED` (before: any dial error); `close` removes the file only
  while it is still this socket.
- **Descriptors.** `net.Fd{id}` in its own registry (4096 cap, kind
  `"limit"`). `fdOf` duplicates the descriptor of an `fs.File` / `net.Conn` /
  `net.Listener` / `net.UDPSocket` (TLS refused); `writeWithFds(conn, b, fds)`
  sends up to 253 (`SCM_MAX_FD`, `"limit"` before sending) with at least one
  byte; `readWithFds(conn, n) -> net.FdRead{data, fds}` registers each
  received (close-on-exec) descriptor, serves earlier-buffered bytes first
  without descriptors, and closes all descriptors of a truncated, malformed,
  non-`SCM_RIGHTS` or over-cap message before throwing. `fdToFile(fd, mode)`
  (checked against `F_GETFL`), `fdToConn` (a connected stream socket) and
  `fdToListener` (a listening one) adopt a duplicate and retire the `net.Fd`
  only on success; `net.close` releases one (no separate `closeFd`); `inheritedFd(n)` adopts `3 + n`
  once, checking `LISTEN_PID` and `LISTEN_FDS`.

Linux, macOS and the BSDs; on Windows `unix:` streams work and descriptor
passing is a runtime error. `jennifer-tiny` stubs every new call. Tests:
`internal/lib/net/unix_internal_test.go` (round trip, abstract, bad
addresses, stale socket, deadlines, the caps, passing a temp file, a pipe and
a listener, unclaimed and truncated descriptors closed, malformed control
messages, unixgram, socket activation in a child, Docker's `/_ping` when the
socket is there) and `unix_prog_test.go` (the whole surface from a `.j`
program). Docs: "Unix domain sockets" and "Passing file descriptors" in
`docs/libraries/net.md`.

Out of scope, each a step of its own: `http` over a Unix socket (an
`http.Options` socket path, for the Docker API), a `dbus` module, and shared
memory (`memfd_create` plus a mapped buffer), which a Wayland client needs for
its pixel buffers on top of descriptor passing.

#### M30.16 - runtime `.j` module loader (`plugin` library) (was M28.1)

**Done.** The three loaders resolve before execution from a string literal
(`use` compiles a library in, `include` splices tokens, `import` resolves at
`Run()` start), so a plugin needed an `os.run` + stdio bridge. The `plugin`
library loads a module from a path computed at run time, through the M17
`loadModule`, and returns a handle as `fs.open` / `kv.open` do.

- **Surface.** `plugin.load(path) -> plugin.Module{name, path}`;
  `plugin.function(m, name) -> func` (a call is `plugin.function(m, name)(args)`; no `plugin.call`, one way per thing);
  `plugin.constant(m, name)`; `plugin.has(m, name)`;
  `plugin.exports(m) -> list of string` (sorted). `func` and `const` are
  keywords, so the spec's `plugin.func` / `plugin.const` became `function` /
  `constant`.
- **Dispatch.** `plugin.function` returns the M30.20 module function value
  (`FuncValIn`, running in the module), calling it checks arity,
  parameter types and the M30.21 return type are checked as for a direct call.
- **Reuse.** Resolution is `import`'s (`./` and `../` from the calling file,
  absolute, search path, `@vendor`), with the M24.20 version / capability
  gates (a `net` plugin is kind `"plugin"` on `jennifer-tiny`), run-once
  cache shared with static imports, cycle detection; no unload or reload.
- **Interpreter deltas.** `BuiltinCtx.LoadPlugin` and the export lookups
  (`internal/interpreter/plugin.go`); no alias is bound. The registry gained
  `loadMu` (an outermost load holds it across the recursion; a module's own
  imports run inside it) and `cacheMu` (`moduleByPath`, the plugin lookups).
  A load from a module's constant initialiser is refused (its chain is marked
  `moduleInit`) instead of deadlocking. `plugin.load` is
  callback builtins for the borrow analysis.
- **Handle and tasks.** A plain `plugin.Module{name, path}` keyed into the
  run's module cache, so it crosses `spawn` and module boundaries; loading
  from a spawned task is allowed, loads are serialised.
- **Type boundary.** The host cannot name a plugin's own struct types; a
  contract module both sides import declares the shared ones, whose values
  (and a thrown struct) keep their identity. No retagging was needed: module
  struct identity is `(stem, canonical path)` on both sides.
- **Errors.** A failed load is a catchable kind `"plugin"` (missing file,
  refused path, requirement header, parse error, cycle, a fault in the
  constant initialisers); generic kinds and `exit` pass through; misuse is
  `"runtime"`.
- **Trust.** Loading runs code; no sandbox (untrusted code stays `DRAFT#11`)
  and no allowlist stricter than `import`'s.
- **Tests:** `internal/lib/plugin` (under `-race`: 16 tasks loading one plugin,
  12 loading four plugins that share a dependency), `examples/plugin/`.

#### M30.17 - host re-entry from spawned tasks (was M28.20)

**Done.** A task that reached the entry program through a module
(`meta.callMain`, or a `func` value the module calls, as `web` calls its
handlers) ran against the live host globals beside the main program: two
handlers writing a global map, or a handler and the main program, ended in
Go's uncatchable `concurrent map writes`, and a `callMain` handler that waited
on a task which itself reached `callMain` deadlocked on `hostMu`.

`hostMu` is gone; the calling chain picks the frame:

| Caller | Globals |
|---|---|
| the main program | live, read and written |
| a task spawned by the entry program's code | the task's own snapshot, as for the rest of the task |
| a task spawned in a module (a `web` worker) | live, read-only: a write throws `"runtime"` |

A snapshot per module task was rejected: the snapshot is taken at spawn, when
nothing knows which globals a handler will read, so every request would
deep-copy every global. Only the main program writes the live frame; from the
run's first spawn, each such write and each read by a read-only task holds a
mutex for that one access, never across a call or a wait. A read hands out the
value without a copy and marks it shared; the main program's next in-place
write to it copies the value first. Tests under `-race`:
`TestHostTaskReentryWritesItsSnapshot`, `TestModuleTaskReadsHostReadOnly`.

**Breaking:** a `web` handler (or a `jsonrpc` method) that assigns a global of
the entry program throws; such state goes into a `kv` store or over a channel.
A task the entry program spawned no longer changes the main program's globals
through `meta.callMain`.

#### M30.19 - `strings.graphemes`: user-perceived characters

**Done.** The table (`internal/graphemes/table.go`, 1,631 ranges, about
15 KB) is generated by `go generate` from the Unicode 17.0.0 data files, the
version of Go's `unicode`; all of `GraphemeBreakTest.txt` passes. Strings index by code point, so `strings.chars("e\u0301")` is two
elements and reversing or truncating a string can split an accent from its
letter, a flag into two regional indicators, or a ZWJ emoji family into its
people. `bytes` is the finer level, not the coarser one: "é" written as `e` +
U+0301 is 3 bytes, 2 runes and 1 grapheme, and 👍🏽 is 8 bytes, 2 runes and 1
grapheme. Combining marks alone can be kept today with
`regex.findAll('\P{M}\p{M}*', s)` (Rosetta Code's `Reverse a string` does), but
that is not a grapheme cluster: it splits emoji sequences, flags and
Hangul syllables built from jamo.

- **Add** `strings.graphemes(s) -> list of string`: the extended grapheme
  clusters of Unicode UAX #29, in order. With it, `len(strings.graphemes(s))`
  is the user-perceived length, and reversing or cutting a list of clusters
  keeps each one whole.
- The break rules need the `Grapheme_Cluster_Break` and
  `Extended_Pictographic` properties, which Go's `unicode` package does not
  carry. A table generated from the Unicode data files (pinned to one Unicode
  version, regenerated by a `go generate` step) rather than a new module
  dependency. Weigh the table's size on `jennifer-tiny`.
- Tests: the Unicode `GraphemeBreakTest.txt` cases for the pinned version.
- Docs: `docs/libraries/strings.md`, JENNIFER.md's `strings` line,
  `internal/libsig/strings.go`.

Title case, capitalizing and swapping case stay out of `strings`: they change
the value by rules (small words, locale, apostrophes) rather than being
primitives, and belong with `@skiffyard/texttransform`'s transforms.

**Requires:** none.

#### M30.20 - library and module functions as values

**Done.** A misspelt name stays what it was: an error where it is evaluated,
and lint's L114 at check time. A bare user function name is a `func` value (`lists.map($xs,
double)`), but a library or module function is not: `math.sin` as a value is
"math.sin is a function; call it as math.sin(...)", and `semver.isValid` is
"module "semver" has no constant "isValid"". Both parse as a qualified
constant read. Rosetta Code's `Function composition` wraps `math.sin` and
`math.asin` in one-line functions to pass them; a deck's exported function
cannot be handed to `lists.map` or `lists.filter` without the same wrapper.

- **A qualified name not followed by `(`** that names a library builtin
  (`math.sin`) or an exported module function (`semver.isValid`,
  `texttransform.t`) is a `func` value. The resolver decides it where it now
  reports the error: a name that is a function becomes a function value, an
  unknown name stays an error.
- A module function value runs in its module, as a module-handed `func`
  value already does (`FnHome`), so its structs keep their identity.
- A builtin value checks its arguments when called, as a direct call does;
  a variadic builtin (`io.printf`) is a value too, called with any count.
- Value semantics are unchanged: a `func` is immutable, and two values of
  the same function compare equal.
- Docs: the `func` paragraph of JENNIFER.md ("a bare function name ... is
  the value"), `docs/user-guide/functions.md`, the error-message
  change in CHANGELOG.
- Tests: `math.sin` / `strings.upper` / a module function through
  `lists.map`, stored in a list and called, passed across a module
  boundary; `$f == math.sin`; a misspelt name still an error at load.

**Requires:** none (`M24.2`'s `func` values).

#### M30.21 - declared return types

**Done.** Parameters and `def`s were typed; a function's result was not, so a
wrong result was reported in the caller's file, lint's L111 skipped every
call to a user function, and the bundled modules stated 1,209 return types in
`@return` tags that nothing checked.

- **Syntax:** `func parse(s as string) as Tree { ... }` (`MethodDef.ReturnType`),
  optional. `as null` declares a function that returns nothing; a
  `return EXPR;` in it is a parse error.
- **Check:** the resolver stamps each `return` with its typed function
  (`ReturnStmt.Func`; not in a spawn body, whose `return` ends the task), and
  `checkReturn` applies a `def`'s check there; the error names the function,
  the declared and the actual type, at the `return`. Falling off the end
  (`fallOff`) returns `null`, which only `as null` accepts. The type resolves
  once at load (`resolveDeclaredTypesOnce`), so a module struct return type
  carries the module's identity.
- **Typed `func` values:** `func(string, int) as bool` (`Type.Sig`, merged
  from M29.16). Binding a value as that type stamps the signature on it
  (`funcRef.sig`; equality ignores it), and a plain `func` binding clears it;
  a call through it checks arity and argument types first and the result
  after (`callWithSig`). A user function whose declared parameters or result
  cannot fit is refused at the binding (`MatchesDeclared`, `FuncFitsSig`). A
  wrong result throws kind `"result"`, as a function's own `as T` does. `@deckyard/fsm` can drop its source-position check
  once its floor is 0.29.0.
- **Lint:** L111 types a call to a same-file or imported-module function by
  its declaration; L118 (info) reports an exported function without one;
  L119 a `@return {type}` tag that disagrees; L120 a statement that is only a
  name or a literal (`math.sqrt;`, accepted by the parser for the REPL). `fmt` keeps `) as T {` a block
  and writes `func(int)` tight. `jennifer ast` emits `returnType`.
- **Docgen:** `docblock` takes the returned type from the declaration and
  splits parameters on top-level commas only, so `gen-module-docs.j` and
  grimoire need no change.
- **Bundled modules:** 1,087 exported functions typed from their `@return`
  tags by script; every overlay, the module examples and the docblock check
  pass. `flatdb.unlock` lost a `return null;` its `as null` refuses. 122 stay
  untyped (no tag, or a result of more than one type: a struct or `null`).
- **Tests:** `TestReturnTypeChecked` (each path, bare return, fall-off,
  `as null`, a struct, a list's element type, recursion, through a func value,
  a spawn body), `TestReturnAsNullRefusesValueAtLoad`,
  `TestReturnTypeAcrossModule`, `TestFuncSignatureChecked` (parameter, list
  element, struct field, arity, argument, equality), `TestReturnTypes` (lint),
  docblock's `testDeclaredReturnType`.
- **Optional for now.** Whether a return type becomes required is decided at
  the 1.0.0 cut.

Not done: a signature on a callback builtin's argument (`lists.map` calls its
function directly, so a signature is checked only through a binding);
destructuring a call result in `match` (M29.28) can now build on it.

#### M30.22 - a sampling profiler

**Done.** The statement profile times every statement, and the timing is
part of the cost: interpreted code looks far more expensive than time spent in
Go builtins. On the registry (2026-11-21) it put routing at about 60% of a
request; removing most of that routing made the unprofiled server 2-45%
faster. A profile should rank by what the program really spends.

- **`jennifer profile --sample`** (`--rate MS`, 1 to 1000, default 10): no
  per-statement timing. A clock goroutine advances a tick counter; each task
  keeps its statements in progress on its call chain (`CallChain.samp`,
  goroutine-local, no lock) and, at the next statement start or builtin call,
  charges the ticks it has not counted to the path of the statement that ran
  last (`RecordSamples`). Ticks inside a builtin go to the calling statement,
  as waits for a `blockingBuiltins` entry. The tick counter is the only shared
  value (atomic).
- Table: `SELF`, `SELF%`, `WAIT`, `CUM`, `CUM%` in samples per statement or
  (`--by=function`) per function, `CUM` once per sample; `--top`, `--focus`,
  `--out`, the `SIGUSR1` snapshots; pprof with one sample per distinct stack,
  sample types `samples` and `wait`, period `wall`. `--sample` with `--allocs`
  or `--format=trace`, and `--rate` without `--sample`, are refused.
- There was no kept call stack to reuse (the SIGUSR1 dump prints one position,
  errors carry their own); the statement stack is new and filled only while
  sampling. Without a profiler the cost is the existing `i.prof == nil` check.
- **Overhead** (Go build, 2026-12-03, 7 alternating runs of `benchmark.j
  --suite all` on a loaded VM): +3.0% on the sum of the per-workload minima,
  +3.2% median process wall time; a loop of three small statements, the worst
  case, +3-4% in process (`TestSampleOverheadAlternating`) and 5-10% end to
  end. The statement profile on that loop: +390%.
- **Ranking**: an interpreted loop then `lists.sort` in a loop, unprofiled
  10.7% / 89.3%; sampled (`--rate 1`) 11.6% / 88.4%; statement profile
  36.3% / 63.7%.
- `jennifer-tiny-dev` refuses `--sample`: its cooperative scheduler runs the
  clock goroutine only while the program blocks.
- **Tests:** `TestSampleStacksAcrossTasks` (three workers' stacks, the main
  task's waits), `TestSampleWaitsApart`, `TestSampleAttributionMatchesMeasuredShare`
  (within 5 points), under `-race`; the table, `--by=function`, `--top` /
  `--focus` and a decoded pprof (`internal/profile/sample_test.go`); flag
  parsing and a sampled run with a module (`profile_sample_test.go`).

**Requires:** M29.31 (table and `--by`); M29.32 for waits.

#### M30.23 - `jennifer debug`: breakpoints and single-stepping

**Done.** There was no way to stop a program and look at it: `repl`,
`tokens`, `ast` and `profile --format=trace` show code or timing, not state.

- **`jennifer debug [--commands FILE] prog.j [args]`**: a terminal debugger
  that starts at a prompt before the program runs. Breakpoints by `LINE`,
  `FILE:LINE` or `FUNC`, a module's as `STEM.FUNC` or by module path
  (`<sys>/web.j:40`), pending until the module loads; a line without a
  statement moves to the next statement. `continue`, `step`, `next`,
  `finish`; `print EXPR` (the REPL's evaluator, in the frame `frame N`
  selects), `locals`, `stack`, `list`, `tasks`, `catch [KIND...]` (stops at
  the throwing statement before any frame unwinds).
- **`print` never changes state**: a statement, a call of a user or module
  function or a func value, `spawn`, and libraries outside a side-effect-free
  set are refused. A variable whose value a move took (M30.5, M30.29) shows as
  `<moved>`; a debugger read never moves anything.
- **Tasks**: a breakpoint pauses the task that hits it, the others run on; a
  second task that stops waits for its turn; steps follow the stopped task
  only. No `pause all`. Ctrl-C pauses the next task to reach a statement.
- **Input**: commands come from `/dev/tty`, so the program keeps stdin,
  stdout and stderr; `--commands FILE` scripts a session (instead of commands
  on stdin, which is the program's). No terminal and no file: refused.
- **Cost**: one more nil check per statement in `execStmt`, beside the
  profiler's. Measured unprofiled against the tree before (2026-12-03, a
  loaded VirtualBox VM): the `BlockHeavyLoop`, `CallHeavyFib`, `CallInLoop`
  benchmarks within noise (minima equal, medians -2% to 0%), the
  `benchmark.j --suite v1` total 4301 ms vs 4180 ms best of six (noise about
  15% on that host).
- **TinyGo**: the engine is in both builds; `jennifer-tiny` stubs the
  subcommand, `jennifer-tiny-dev` runs it (tasks take turns on the
  cooperative scheduler), without the Ctrl-C pause.
- Docs: [technical/cli_debug.md](technical/cli_debug.md); a section of the
  user guide's tooling page.
- Tests: scripted sessions (`cmd/jennifer/debug_test.go`) and the engine
  (`internal/interpreter/debug_test.go`, run with `-race`): breakpoints by
  line, function and in a module, a spawn body hit by two tasks, step / next
  / finish, recursion frames, print and its refusals, moved values, catch by
  kind, an uncaught error, exit status and quit.

**Requires:** none. The engine is what DRAFT#35 (Debug Adapter Protocol)
builds on.

#### M30.24 - `internal/runtime`: the value layer below the evaluator (was M29.12, M28.39)

**Done.** `internal/runtime` holds `Value` and its kinds, constructors,
equality, deep copy and display, the identity table and rune cursor
(`value.go`, `value_layout.go`, `runecursor.go`), the error types
(`errors.go`: `RuntimeError`, `ErrorSignal`, `ExitSignal`, `RaiseError`,
`KindedError`, `ClassifyError`), task / channel / waker state
(`waitset.go`), `AllocBudget` (`budget.go`), and `Builtin`, `BuiltinCtx` and
two interfaces (`ctx.go`): `Host`, the callbacks a builtin makes (`InvokeFunc`,
`CallNamed`, `CallInHost`, `MethodParams`, `HasMethod`, `HostHasMethod`,
`HostSharedState`, the four plugin calls, `SetAllocBudget`, `AllocBudget`),
and `Registry`, what a library's `Install` registers on. `*Interpreter`
implements both (`internal/interpreter/host.go`). A builtin func value is
still called directly; only a callback into the engine is an interface call.
Every `internal/lib` package imports `runtime`; `go list -deps
./internal/lib/...` no longer lists `internal/interpreter` (library tests
still use `interpreter.New()` to run programs). No aliases or shims remain.

| Stays in `internal/interpreter` | Why |
| --- | --- |
| evaluator, `Environment`, `CallChain`, modules, spawn, profiler, debugger | the tree-walker itself; `BuiltinCtx.Depth` / `Frame` carry `*CallChain` / `*Environment` as opaque `any` |
| registry storage (`NSBuiltins`, `NSStructs`, ...) and `Register*` | read by import processing and name resolution on every lookup; libraries see it through `runtime.Registry` |
| `nesting.go`, the evaluator half of `allocbudget.go` | walk AST nodes and call chains (`Value.Nest`, the nesting cache, is now an exported field for this) |

Changed from the plan, as the smaller step: the type descriptors stay in
`internal/parser` (runtime imports parser, which imports neither), `Value.Fn`
is still a `*parser.MethodDef` while `FnHome` is a `runtime.Host`, the move
went in as one commit rather than staged behind aliases, and the
allocation-free map key is not done (a separate commit, as planned). Not
changed: the language, library surface, output, the plugin API (plugins are
`.j` modules) and `Value`'s 48-byte layout. `meta.call`, `defined`,
`callMain` and `definedMain` keep resolving names in the program that
installed `meta`, also when passed as a `func` value and called from another
program's code: `Install` keeps its `Registry` as the `Host` rather than
taking the caller's from `BuiltinCtx`.

`examples/benchmark.j --suite all`, suite totals in ms (core / numeric /
copies / borrow), on a shared VirtualBox host whose run-to-run spread was up
to 2x: Go median of 3 before 8941 / 509 / 1785 / 41, after 8980 / 356 / 1001
/ 40; best of 15 before 4496 / 183 / 591 / 14, after 4736 / 192 / 515 / 13,
per-workload bests within noise (CPU time of a single-threaded `lists.sort`
loop: 0.36 s both). `jennifer-tiny`, two runs each: before 6076 / 374 / 847 /
13 and 6392 / 204 / 1029 / 14, after 5829 / 191 / 820 / 13 and 5618 / 201 /
1014 / 13.

The plan: the libraries were welded to the evaluator; the 102 files in
`internal/lib` that import `internal/interpreter` use about 40 of its
symbols (`Value`, `Null`, `BuiltinCtx` and the constructors far ahead), but
importing them pulls in the whole tree-walker. Move what they use into
`internal/runtime`, with the evaluator above it. This is step 1 of
`DRAFT#1` in [horizon.md](horizon.md): internal only, no public API.

- **Moves to `internal/runtime`:** `Value`, its kinds and constructors,
  equality, deep copy and display (most of `value.go`); errors and
  positions (`RaiseError`, `KindedError`, `ClassifyError`, `ErrorSignal`);
  the builtin registry; task / channel / waker state; `BuiltinCtx`.
- **`Host` interface:** the calls a builtin makes back into the engine
  (`Invoke`, `CallByName`, `Cancel`, `MethodParams`, the call-depth chain)
  go through an interface the evaluator implements. Only callbacks use it;
  `Value` operations stay concrete calls.
- **Types out of the parser:** `Value.ElemTyp` / `KeyTyp` / `ValTyp` are
  `*parser.Type`, and the libraries call `parser.PrimitiveType` 174 times.
  The type descriptors move to a package below both the parser and the
  runtime.
- **Opaque function values:** `Value.Fn` (`*parser.MethodDef`) and
  `Value.FnHome` (`*Interpreter`) become one function reference the engine
  fills in, so the runtime holds no AST.
- **Allocation-free map keys:** the map index is keyed by the encoded key
  as a new Go string (`"s" + key`, `"i" + FormatInt`), one or two heap
  allocations per read, write or `in` test, and every deep copy re-encodes
  all keys. Key it by a comparable struct (kind, number, string), so a
  lookup allocates nothing and a copy reuses the index. Done after the move,
  as its own commit, so the move itself stays behaviour- and layout-neutral.
- **Staged:** type aliases at the old names (`interpreter.Value =
  runtime.Value`, ...) keep every package building while the libraries
  move over, one commit per library group; remove the aliases at the end.
- **Checks:** no behaviour change, so the existing suite is the oracle:
  `go test ./...`, the module overlays, the example goldens and the TinyGo
  goldens. `examples/benchmark.j --suite all` on the reference machine shows
  no regression; a `Host` call on a hot path would show up there.
  `go list -deps ./internal/lib/...` no longer lists
  `internal/interpreter`.

Gains: library tests run without `interpreter.New()`; `DRAFT#17` (a VM) and
compile-to-Go each become another `Host` instead of a change inside the
evaluator.

Not this milestone: the public `pkg/` facade (`DRAFT#1` step 2, after
`Value` is settled), any change to `Value`'s semantics or to its layout
beyond the map index key.

**Requires:** M30.3, M30.5, M30.6, M29.14, M30.8, M28.37, which reshape
`Value` and the evaluator; land them first so the move does not conflict
with them. Moved from M29: four of them are M30 entries, so it
cannot land in 0.28.0.

#### M30.25 - remove what 0.28.0 deprecated

**Done.** Every name and call shape 0.28.0 deprecated is removed; lint
reports a leftover use as L302 with the replacement, and the removed call
shapes are refused at run time with an error naming it:

- `time.fromUnixMillis` / `unixMillis`;
- `net.connect(addr, ms)`, the trailing timeout of `connectTLS` / `startTLS`
  / `readAll` / `readN`, `net.eof`;
- the `sql` driver aliases `mariadb` / `postgresql`, `sql.setQueryTimeout`
  and its process-wide deadline;
- `http.requestWith`, `requestTls`, `requestWithTls`, `requestRawBody`,
  `requestRawBodyTls`, `requestBytes`, `requestWithBytes`, `Options.tls` and
  `http.TlsOptions`; the `tls` fields of `oauth.Config`, `soap.Client` and
  `webdav.Client` are `net.TLSOptions`;
- `crypto`'s `"rsa-sha*"` names and `string` passwords;
- the two-argument `xml.decode`, the positional caps of `compress.unpack` /
  `images.decode`, `archive`'s `"tgz"`, `images.rgba`;
- the trailing `ml` hyper-parameters, `stats.multipleRegression`,
  `convert.toInt` of a fractional float, `os.hasFlag` / `os.flag`,
  `decimal.toString`;
- `httpd.listenTLS` / `listenTLSWith` / `serveFileEtag` / `serveDirEtag`,
  `spi.configure`, `gpio.chip`, `JENNIFER_GPIO_CHIP`, the pin-only `gpio`
  forms and the bundled `gpio` module;
- `fs.watch(path, intervalMs)` and the `os.spawn` options map.

`ml.free`, a no-op since M29.39, is removed with them.

The decks and apps were swept with L301 before the removal: 18 decks moved
their public `tls` fields from `http.TlsOptions` to `net.TLSOptions`, and the
apps moved to the options forms. Academy talks pinned to an older release
keep their calls.

---

#### M30.26 - `crypto` RC4 for interop

**Done.** PDF's standard security handler revisions 2 to 4 encrypt with
RC4, and many PDFs are encrypted with an empty user password only to carry
permissions, so a PDF reader (the `pdfread` deck idea in Deckyard's `IDEAS.md`) cannot
read their text without it. `crypto` has no RC4.

- `"rc4"` in `crypto.blockEncrypt` / `blockDecrypt`, beside `"aes-ctr"`: a
  stream cipher, so both directions are the same keystream XOR. Key 1 to 256
  bytes (PDF uses 5 to 16), no IV (an `iv` argument is an error), any data
  length.
- Tagged "(weak)" in the docs and the algorithm table, like `md5` and `sha1`:
  for reading and writing legacy formats only; new encryption uses AES-GCM or
  the `sealbox` deck.
- Go's `crypto/rc4` (still in the standard library; check the TinyGo build).
- Tests: the RFC 6229 vectors (40-bit to 256-bit keys, offsets 0 and 1536),
  encrypt then decrypt round trip, key length 0 and 257 refused.

#### M30.27 - `compress` LZW as PDF and TIFF use it

**Done.** Shipped with the option spelled `UnpackOptions.lateChange` (false,
the zero value, is early change), and checked against libtiff both ways. PDF's `LZWDecode` filter (common in older files) and TIFF's LZW
compression use the variable-width MSB-first LZW with "early change": the code
width grows one code early. Go's `compress/lzw` has no early-change mode, so
it reads neither.

- `"lzw"` in `compress.unpack` / `unpackWith` / `pack`, MSB-first, 8-bit
  literals, clear code 256, end code 257, codes up to 12 bits. `pack` writes
  the early-change form.
- `earlyChange` in `compress.UnpackOptions` (`true` by default, as PDF's
  `/EarlyChange 1` and TIFF), `false` for the late-change variant.
- The output cap and `"limit"` of `unpackWith` apply; a code past the table, a
  missing end code or bytes after it are an error of kind `"compress"`.
- Implemented in Go in `internal/lib/compress` (no dependency); both builds.
- Tests: PDF 32000-1 section 7.4.4.2's example, TIFF 6.0 sample strips,
  round trips at the 9 / 10 / 11 / 12-bit boundaries with both settings, a
  table-full stream without a clear code, the cap.

#### M30.28 - the conventions survey: stance 8, checked (was M29.23)

**Done.** Moved from 0.28.0. Done in 0.27.0 (see M29.23 in
[milestones](milestones.md#m29---0280)): the catalogue, the survey tool
(`scripts/conventions-survey.j`), and the first round of findings, from 42
to 0 ([conventions-findings](technical/conventions-findings.md)). Open: the
rules the survey cannot test yet, and the checks that stay. Stance 8 ("one convention everywhere",
[conventions](technical/conventions.md)) asks that the same situation look and
behave the same in every library, module and deck. Readers notice the
exceptions first: `crypto.decrypt` throwing `"runtime"` where `totp` and
`oauth` throw their own kind, a talk loading a key file by hand that its own
checklist says to check. Inconsistencies found after 1.0 can only be fixed
with a major release, so the survey runs now. Raised by readers of the
academy talks.

- **The catalogue first.** `docs/technical/conventions.md` writes down the
  rules that were scattered over JENNIFER.md, the modules index, the deck
  template's AGENTS.md and `deckyard/CLAUDE.md`: names (`xWith`, `xBytes`,
  `is` / `has`, units in names, `allowInsecure...`), argument order, options
  structs, error kinds and structs, caps, text versus bytes, security
  defaults, documentation. Each rule says how it is checked.
- **A survey tool** that lists every deviation, mechanically where it can:
  the built-in signatures in `internal/libsig` (48 libraries), the exports of
  the bundled modules, read from their docblocks. Decks are outside the
  project and the survey (the `@jennifer` decks moved to `@deckyard`, M29.55). Per rule: name
  patterns, parameter names and order, the kinds each function throws (from
  the per-library kind tests of M29.21 and the docs), caps without `"limit"`.
  The output is a findings list, one line per deviation, kept in the
  repository so its shrinking is visible.
- **Checks that stay.** A rule the survey can test becomes a gate: a Go test
  over `internal/libsig` for the built-ins, a lint rule where a user's or a
  deck author's code can break it (so third-party decks get it too), and a
  shared check in the deck template, synced to every deck on the shared layer.
- **Fixes, spread over releases.** A rename keeps the old name `@deprecated`
  for one minor release (the path the bundled modules took to decks); a kind
  change is a breaking change, named in the CHANGELOG. M29.21 (the built-in
  libraries' kinds) and M29.22 (`fs.readSecretBytes`) are the first two slices.
  A deliberate exception is recorded in
  [design-decisions.md](technical/design-decisions.md) and named in the
  catalogue.
- **JENNIFER.md** gets the stance and the catalogue's rules in compact form
  once they are settled.
- **Everywhere the stances are counted** (was "seven"): the README, the
  website, the docs and the stances talk, which has a slide for stance 8
  (done).
- **The first round** (2026-11-20), 42 findings:
  - kept, as [recorded exceptions](technical/design-decisions.md#core-names-spelled-like-a-keyword):
    12 core names spelled like a keyword (`lists.map`, `json.map`, `fs.list`,
    `strings.repeat`, ...), `mcp` throwing `jsonrpc.RpcError` from its
    transport, and `pop`'s two kinds;
  - renamed, the old name `@deprecated` until 0.28.0 (M29.34): `orm.hasOne` /
    `hasMany` to `oneToOne` / `oneToMany`; `validate.isInt` / `isFloat` /
    `isBool` to `integer` / `number` / `boolean`, **and their rule kinds**
    (`Failure.rule` and `localize` keys change); `insecure` (rest, graphql,
    mikrotik) and `withInsecure` (soap, webdav) to `withSkipVerify`; soap and
    webdav `withCaCert` to `withCA`;
  - renamed with no old name, **breaking** for code that names the field:
    `memcache.Session.timeout`, `redis.Session.timeout` and
    `s3.Client.timeout` to `timeoutMs`; `totp.Options.period` to `periodSec`;
    `oauth.DeviceAuth.interval` to `intervalSec`. Parameters (positional, not
    breaking): `ttl` to `ttlSec` in `kvstore` and `session`, `timeout` to
    `timeoutSec` in `telegram.getUpdates` (module and deck);
  - fixed: `uri` checks percent escapes itself instead of reading the cause
    out of `encoding`'s message;
  - the `@jennifer/mikrotik` and `@jennifer/telegram` decks got the same
    changes (their next minor release);
  - academy talks pinned to 0.26.0 still use the old names (`crypto`'s
    `$o.period`, `key-value`'s `$db.timeout`); they move with the talks.
- Not yet tested mechanically: argument order, the kind of each data error
  in modules (M29.21 tests the built-ins'), caps without `"limit"`, and the
  documentation rules. The survey checks that an `xWith` takes a struct last
  since this round.
- Found by the 0.28.0 review (2026-11-26), each a rename or kind change with a
  deprecation cycle:
  - `xWith` without an options struct: `csv.parseWith` / `formatWith` /
    `formatSafeWith` / `readerWith` / `writerWith` (a delimiter),
    `dot.nodeWith` / `edgeWith`, `ical.calendarWith`, `imap.appendWith`,
    `jsonrpc.clientWith`, `mcp.connectWith`, `multipart.buildWith`,
    `ntp.queryWith`, `websocket.connectWith`, `snmp.clientWith`,
    `oauth.authorizeWith` / `exchangeCodeWith`, `s3.putWith` / `putBytesWith`,
    `soap.handleWith`, `webapi.failWith`, `jwt.verifyWithKeysWith`;
  - positional caps: `flatdb.openWith(path, maxBytes)`,
    `webdav.get(c, path, maxBytes)`, `flatdb.lockWith` / `updateWith(waitMs)`;
  - fixed caps the caller cannot lower: markdown, myst and rst source and node
    budgets, html depth, barcode `MAX_PIXELS`, mqtt pending, snmp
    `MAX_WALK`, soap `MAX_WSDL_DOCUMENTS` (an option, or a rule allowing a
    documented fixed cap);
  - `s3` throws `"http"` for a reply that is not UTF-8 (`"s3"` is its own);
  - `http.Options.allowCrossOriginRedirect` weakens security without the
    `allowInsecure...` prefix.
- **The 0.29.0 round** (2026-12-02), on the review's list plus
  `mqtt.connectWith(opts, will, cleanSession)`, which the new survey check
  found:
  - an `xWith` whose extra is data is renamed for it, the old name
    `@deprecated` until 0.30.0: `csv` `parseDialect` / `formatDialect` /
    `formatSafeDialect` / `readerDialect` / `writerDialect` (the streaming
    reader and writer now honour every `Dialect` field), `dot.attributedNode` /
    `attributedEdge`, the literal `ical.Calendar{prodid}`, `imap.appendFlagged`,
    `jsonrpc.withHeader`, `mcp.withHeader`, `multipart.buildBoundary`,
    `oauth.authorizeParams` / `exchangeCodeRaw`, `soap.handleUnderstood`,
    `webapi.failFields`; `mqtt.Options` gains `will` / `resumeSession`;
  - an `xWith` whose extra is a setting takes an options struct in place,
    **breaking**: `ntp.Options`, `websocket.Options` (`connectOptions`
    deprecated), `snmp.Options{version1, timeoutMs, attempts, maxWalkRows}`,
    `s3.PutOptions`, `flatdb.Options{maxBytes, waitMs}` (options last in
    `updateWith`), `webdav.get(c, path)` plus `getWith(..., GetOptions)`;
  - caps: a parser's safety bounds stay fixed under a new rule
    ([design decision](technical/design-decisions.md#parsers-fixed-safety-bounds)),
    with Limits tables on the markdown, myst, rst and html pages;
    `barcode.Options.maxPixels`, `mqtt.Options.maxPending` /
    `maxPendingBytes` and `snmp`'s walk cap became options;
  - `s3`'s non-UTF-8 reply is an `S3Error` of kind `"s3"`;
  - `http.Options.allowInsecureCrossOriginRedirect`, the old field deprecated;
    lint reports a deprecated field of a bundled module's struct (L301);
  - kept: `lists.sortWith` (a comparator), a
    [recorded exception](technical/design-decisions.md#listssortwith-takes-a-comparator-not-options);
    `jwt`'s `...With(..., Policy)` already take a struct last;
  - swept first: `deck-sheets` (`csv.parseDialect`), `openconnect-saml`
    (`websocket.connectOptions`, the form both 0.28.0 and 0.29.0 have); the
    academy talks pinned to older releases keep their calls.

#### M30.29 - in-place update for `$x = f($x, ...)`

**Done.** A builder that returns its argument changed copied the whole value,
because the argument might be shared, even when the caller replaced the only
reference: `$b = binary.setUint("le", $b, 4, $len, 4)` copied all of `$b` to
write 4 bytes, and a loop of `$b = binary.concat($b, $chunk)`,
`$xs = lists.push($xs, $x)` or `$m = maps.delete($m, $k)` was quadratic.

- **The shape:** `$v = lib.f(..., $v, ...)`, or the same chain of fields
  (`$s.buf = binary.setUint("le", $s.buf, ...)`), with the root named once in
  the right-hand side. `markOwnership` stamps `QualifiedCallExpr.InPlaceArg`
  when the root is an owned local of a method, or an owned top-level variable
  (`InPlaceGlobal`). A builtin reads nothing but its arguments, so unlike a
  user function's `MoveArg` this holds at top level and inside a `try`.
- **The builtins:** `RegisterNamespacedInPlace(lib, name, arg, fn)` (also
  owned, M30.6); `BuiltinCtx.Moved(i)` tells the builtin the value was handed
  over. It changes the value only once it can no longer fail, so a catch sees
  the old one. Registered: `binary.setInt` / `setUint` / `setFloat`,
  `binary.concat` (appends), `lists.push`, `maps.delete` (closes the gap, no
  element copies).
- **Why it is safe:** every store site copies, so an owned variable's backing
  is its own; every borrow analysis counts the assignment as a write of the
  root, so no borrowed parameter, borrowed `def` or in-place `for` loop aliases
  it across the statement; a `spawn` snapshot is a copy. A top-level variable
  is a live host global: not handed over while a spawned task can re-enter the
  host (`spawnReentry`), and once a spawn turned the host gate on, only under
  the gate and only if no read-only task has read it (`inPlaceHandOver`).
- **Field writes** now store a fresh literal or an owned call result without
  the leaf copy, as `def` and `$x =` do.
- **Tests:** `TestInPlaceArgAnalysis` / `TestInPlaceFieldAnalysis` (which
  calls are marked), `TestInPlaceValueSemantics` (an alias taken before, a
  spawn between, a failing call in a `try`, a caller's borrowed parameter on
  the global, a loop over the variable, fields, a method local and parameter),
  `TestInPlaceHandOver` / `...UnderHostGate` (re-entry and the gate), and
  `TestInPlaceUpdateDoesNotCopy` (200 writes into 4 MiB allocate under 64 MiB,
  808 MiB without the field form). Each was shown to fail without its
  guarantee.
- **Measured** (`main` build, 2026-12-02), top-level loops:

| Loop | Before | After |
|---|---|---|
| 1,000 x `binary.setUint` into 1 MiB / 8 MiB | 1.06 / 2.66 s | under 0.01 s |
| 20,000 x `binary.concat` of 4 bytes | 0.5 s | 0.02-0.06 s |
| 20,000 x `lists.push` | 16.5 s | 0.03 s |
| 20,000 x `maps.delete` | 44.9 s | 1.0 s |

Not this entry: `json.set` / `remove` and `xml.setAttr` / `setAttrNS`. Their
values are handles on immutable trees that other handles and yaml aliases
share without a count, so no call site can know a node is unshared; an
in-place edit there needs reference counts on the tree. A field chain with an
index (`$m["k"] = lists.push($m["k"], x)`) still copies.

#### M30.30 - a hosts-file name does not hide its search variants

**Done.** Found by the 0.28.0 review (2026-11-26). With a chosen hosts file
(`JENNIFER_HOSTS`, or one under the build prefix), the resolver stub answers
NXDOMAIN for a listed name with a search domain appended, so Go falls back to
the name as written and the file wins over the search list (M29.5). The stub
cannot tell that query from an explicit lookup of the same name: with `db` in
the file and `corp.example` in the search list, `net.lookup("db.corp.example")`,
a connect or an `sql` connection to it fails although the DNS has the record.
glibc and Go use a hosts entry only for the name as written.

- Answer a search variant from the DNS like any other name, and apply the hosts
  table before the lookup instead, for the name as written, at every entry
  point: the `net` library, and the dialers that resolve through
  `net.DefaultResolver` (`sql`'s drivers).
- **Tests:** `db` listed and `db.corp.example` in a fake DNS: `lookup("db")` is
  the file's address, `lookup("db.corp.example")` the DNS's.

**Requires:** none.

#### M30.31 - one UTC offset range in `time`

**Done.** A whole number of minutes within 23:59 for `time.zone`, `%z`, a
`time.Time` literal, `fromIso`, and the `toml` / `yaml` encoders (which refuse
an offset with no RFC 3339 form). Found by the 0.28.0 review: `%z` and zones
took offsets up to 26 hours and any seconds, the RFC 3339 parser stopped at
24, so `time.fromIso(time.iso(time.parse("+2500", "%z")))` threw, and
`time.iso` dropped an offset's seconds while printing the wall clock with them.

**Breaking:** a `%z` or zone past 23:59, or with seconds, is refused.

#### M30.32 - `doctree.layoutPdf` reports dropped characters by their font

**Done.** Found by the 0.28.0 review. With `unencodable: ""`, a word whose
characters all drop out waits as a bare string and is checked later under the
next word's font and role (or the body's), so a character the body font has
but the bold, italic or code font lacks is never listed in `missing`:
`"a **->** b"` with the body on an embedded face and bold on Helvetica-Bold
gives `missing == []`, where `unencodable: "?"` gives `bold:->`.

- Keep the font key and role with each pending word.
- **Tests:** that document under both settings lists the same `missing`.

**Requires:** none.

#### M30.33 - grimoire parses the PDF book chapter by chapter

**Retired.** Grimoire is an app, not part of the core; the per-chapter parse
of the PDF book is grimoire's own work (`apps/grimoire`, `src/pdfbook.j`).

#### M30.34 - `httpd` request text, signal exit codes

**Done.** What a request carries reached the program changed or not at all:

| Before | Now |
|---|---|
| `httpd.header(req, "Host")` was `""` (net/http keeps Host outside the header map) | the requested host; new `httpd.host(req)` |
| a repeated header gave its first line only (`X-Forwarded-For`, `Forwarded`) | the lines joined with `", "` (RFC 9110 5.3), `Cookie` with `"; "` |
| a query with a bad escape or a `;` separator lost pairs, or all of it | the engine answers `400 bad request: query is malformed` |
| `httpd.serveFile` answered a URL ending in `/index.html` with a redirect to `./` | the named file |

A child process killed by a signal reported `exitCode` -1 (`os.run`,
`os.wait`); it is 128 + the signal number, as shells report it.

**Breaking:** a malformed query is refused, not tolerated; code that compared
`exitCode` with -1 compares with 128 + the signal.

#### M30.35 - strict source text and version constraints

**Done.** A source file is UTF-8 with LF or CRLF line endings: invalid UTF-8
and a carriage return without a line feed are lex errors with their position
(`docs/technical/lexer.md`, "Source text"). A version pragma refuses a `<`
with no bound after it and components with a leading zero or a sign; a
pre-release build sorts before its release in floors and bounds.

**Breaking:** a Latin-1 or CR-only source file no longer runs (no file in the
workspace's decks, apps, academy or rosetta was affected).

#### M30.36 - canonical ASN.1 and a checked XML prolog

**Done.** `asn1.decode` accepted encodings X.690 forbids in BER as well as
DER and read them as the canonical value, so two byte strings named the same
value: padded tags and OID sub-identifiers, the high-tag form below 31,
INTEGERs with a redundant leading octet, a NULL with content, a stray
end-of-contents. They are errors of kind `"asn1"`, as are PrintableString /
IA5String content outside its character set (`asString`) and an OID arc past
what `asn1.oid` builds (`asOid`). `xml.decode` skipped the prolog unchecked:
the declaration's pseudo-attributes are now checked and a document has one
named `DOCTYPE`. Path and pointer indices are digits without sign or leading
zero; `xml` refuses an index on `*`.

**Breaking:** input that relied on the leniency is refused.

#### M30.37 - archive and kv files read as they are written

**Done.** `archive.unpack` returned a member name that is not UTF-8 as an
invalid string, and returned a name given twice (`a.txt`, `./a.txt`) twice,
so an extraction loop let the last one win; both are refused, and
`archive.pack` refuses writing a name twice. The `kv` store-file parser took
more than the writer writes: a key twice (last wins), CR or LF inside base64,
non-canonical padding, a signed expiry. A file holding any of them is a
damaged store and does not open.

**Breaking:** such archives and store files no longer open.

#### M30.38 - resolved `spawn` bodies

**Done.** The resolver skipped `spawn` bodies, so every variable in one was
found by name at run time and the int / bool fast paths were off: a loop
written inline in a spawn body ran five times slower than the same loop in a
function the body calls. A spawn body now has its own frame: its bindings and
the enclosing locals it reads take slots, the locals bound from the snapshot
when the task starts. A captured global stays name-based, because a function
the body calls reads globals from the snapshot and must see the body's writes.

**Breaking:** name errors in a spawn body are parse errors, as everywhere
else: an undefined variable (a runtime error before), a `def` shadowing an
enclosing name (a runtime error only when the name was captured), writing a
constant or a match binder.

#### M30.39 - stricter CLI arguments and output

**Done.** The CLI accepted arguments it then ignored, and wrote output it did
not check:

| Area | Change |
|---|---|
| Arguments | `run --env=` (empty), `version` / `-v` with anything but one verbose flag, `serve -IDIR` are refused; `serve` takes `-I=DIR` as `run` does |
| Output | A failed write to stdout exits 2 in `fmt`, `tokens`, `ast`, `lint`, `profile`, `test`, `version`; `test --format=tap/junit` and `--coverage=json` send the tested program's output to stderr |
| `fmt` | A `-` after a keyword-named field (`$p.len - 1`) stays binary; no spaces on a blank line; comments of a CRLF file lose their CR; an empty file stays empty; a comment in a `for` header keeps the next clause indented; `-w` refuses a hard-linked file |
| `lint` | `## lint-disable:` is an ordinary comment, as documented |
| `serve --watch` | The app is stopped with SIGTERM, then SIGKILL after 5 s; on Linux it gets SIGTERM when the watcher dies |
| `repl` | Ctrl-C stops a running submission; a terminating signal restores the terminal; `[`, open strings and block comments continue on the next line; Tab is inserted; history holds one line per entry; `io.eprintf` gets CRLF in raw mode |
| Resolver files | A `JENNIFER_HOSTS` / `JENNIFER_RESOLV_CONF` line over 64 KiB no longer ends the parse |

**Breaking:** the refused arguments; `fmt` output changes where it formatted a
binary minus as unary, left spaces on a blank line or kept a CR, so `fmt -l`
lists such files until they are formatted again.

#### M30.40 - stored zip members

**Done.** `archive.pack` deflated every zip member, so an ODF or EPUB
container, which must start with a stored `mimetype` member, could not be
written with it, and every such writer carried its own ZIP code.
`archive.Entry` has a `stored` field. A stored member is written
through Go's `CreateRaw`: method 0, sizes and CRC in the local header, no data
descriptor and no extra field, so its data starts at `30 + len(name)` and
`file(1)` reports `OpenDocument Text` / `EPUB document`. Its `mtime` goes in
the MS-DOS date and time (0 as the all-zero date, read back as 0; else 1980 to
2107, rounded down to an even second; outside throws). `unpack` sets `stored`
for a method-0 member; a tar ignores it. Member order was already kept.

A deflated member had its MS-DOS date filled by Go from any time, so `mtime`
0, the value reproducible archives use, read as 2098-01-01 in every tool that
reads that field. `mtime` 0 is now the all-zero date with no timestamp field,
any other time the extended timestamp plus an MS-DOS date that is exact from
1980 to 2107 and zero outside; `unpack` reads the all-zero date back as 0.

Tests: `internal/lib/archive/stored_test.go` (byte layout, mtime range and
rounding, UTF-8 name flag, tar, foreign stored members, the MS-DOS fields of
deflated members); the layout test fails when the member goes through
`CreateHeader`, the MS-DOS test on the old writer. Checked with `file`, `unzip -t`
and Python's `zipfile`.

#### M30.41 - HPKE hybrid wrap

**Done.** Encrypting to a public key post-quantum took a hand-built
ML-KEM + X25519 + HKDF + AEAD recipe. `crypto.wrap` / `unwrap`
`"hpke-mlkem768x25519"` is RFC 9180 HPKE over Go's `crypto/hpke`:

| Parameter | Value |
|---|---|
| KEM | MLKEM768-X25519 (`0x647a`, draft-ietf-hpke-pq, X-Wing) |
| KDF / AEAD | HKDF-SHA256 / ChaCha20-Poly1305, the suite of the draft's test vectors |
| Mode, `info`, `aad` | base, empty, empty |
| Keys | `keypair("mlkem768x25519")`: 32-byte seed private, 1216-byte public |
| Box | `enc` (1120 bytes) `\|\|` ciphertext; 1136 bytes overhead |

Every failure to open is one authentication error (kind `"crypto"`); a key of
the wrong length is misuse; an undecodable public key or a low-order X25519
half is kind `"crypto"`. Default binary only. Tests:
`internal/lib/crypto/cryptolib_pq_test.go` (round trip, tamper per region,
wrong key, both directions against `crypto/hpke`, an AES-GCM box refused, the
draft's key-expansion vector).

#### M30.42 - ML-KEM-1024

**Done.** `"mlkem1024"` in `keypair` / `publicKey` / `encapsulate` /
`decapsulate` (FIPS 203 category 5, CNSA 2.0): 64-byte seed, 1568-byte public
key and ciphertext. Tests: round trip, length and kind errors, and the
draft-ietf-hpke-pq ML-KEM-768 / -1024 vectors (key expansion, decapsulation).

#### M30.43 - post-quantum TLS by default

**Done.** Neither `httpd`'s server nor `net`'s client `tls.Config` sets
`CurvePreferences`, so both negotiate Go's default hybrid `X25519MLKEM768`.
Documented in `httpd.md` and `net.md`; `TestTLSServerNegotiatesX25519MLKEM768`
and `TestConnectTLSNegotiatesX25519MLKEM768` fail when a `CurvePreferences`
without it is added.

#### M30.44 - ML-DSA signatures; Go 1.27 / TinyGo 0.43 floor

**Done.** `"mldsa44"` / `"mldsa65"` / `"mldsa87"` in `keypair` / `publicKey` /
`sign` / `verify` over `crypto/mldsa` (new in Go 1.27): pure ML-DSA (FIPS 204),
empty context, hedged signing (Go's default). Private key: the 32-byte seed;
public 1312 / 1952 / 2592 bytes, signature 2420 / 3309 / 4627. `verify` is
false for a mismatch or a wrong-length signature; a key of the wrong length
is an error. Default binary only. Tests include Go's accumulated known-answer hash over 100 seeds
per set, run through `publicKey` and `verify`.

`go.mod` requires Go 1.27.0 (`crypto/mldsa`), which needs TinyGo >= 0.43.0
(tinygo#5652). CI tests Go 1.27 + TinyGo 0.45.0; the release workflow and the
Docker image build with TinyGo 0.45.0.

**Breaking** for packagers: Go 1.26 and TinyGo < 0.43 no longer build.

#### M30.45 - TLS version and key-exchange options

**Done.** `httpd.Options` and `net.TLSOptions` gain two string fields, parsed
in `internal/tlsconf`:

| Field | Values (`""` = the first) |
| --- | --- |
| `minVersion` | `"1.2"`, `"1.3"` |
| `keyExchange` | `"default"` (Go's list, `X25519MLKEM768` preferred), `"hybrid"` (the ML-KEM hybrids only: `X25519MLKEM768`, `SecP256r1MLKEM768`, `SecP384r1MLKEM1024`), `"classical"` (X25519, P-256, P-384) |

`"hybrid"` only exists in TLS 1.3: it raises an empty `minVersion` to
`"1.3"`, and an explicit `"1.2"` with it is an error. Any other value throws
`"runtime"` at `listenWith` / `connectTLS` / `startTLS` / `connectWith` /
`startTLSWith`, before a socket opens; on `httpd`, either field without
`certPem` / `keyPem` is an error too.

The `httpd` server's TLS 1.2 suites are now ECDHE with AES-GCM or
ChaCha20-Poly1305 only (Mozilla "intermediate"): Go 1.27's default list also
enables the four ECDHE AES-CBC-SHA1 suites. Clients keep Go's suites.

Tests: `internal/lib/httpd/tls_options_test.go` (1.3 floor refuses a 1.2
client, `"hybrid"` refuses an X25519-only and a TLS 1.2 client, `"classical"`
picks X25519 from a client offering both, a CBC-only client is refused, the
errors) and `internal/lib/net/tls_options_test.go` (the same options against
a Go server).

**Breaking:** a TLS 1.2 client offering only CBC suites no longer reaches an
`httpd` server.

#### M30.46 - `heap` library: a priority queue

**Done.** Three hand-written binary heaps existed: `CornerHeap` in
`modules/rst_tables.inc.j` (int keys), the job queue of
`apps/demo-distributed/src/queue.j` (priority, then arrival) and the
Rosetta Code "Priority queue" solution. A `.j` module cannot replace them
well: a module function is not generic over its element type (DRAFT#33).

| Call | Returns |
| --- | --- |
| `heap.new(keyFn)` | `heap.Heap`; `keyFn(x)` returns an `int`, `float`, `string` or `bool` key |
| `heap.newWith(keyFn, heap.Options{order})` | `order` `""` / `"min"` as `new`, `"max"` the largest key first (a negated key cannot reverse a string or bool key) |
| `heap.push(h, x)` | a new `heap.Heap` with `x`; O(log n), `keyFn` called once |
| `heap.peek(h)` / `heap.pop(h)` | a copy of the element with the smallest key / a new heap without it, O(log n) |
| `heap.size(h)` | `int` |

- **A value (stance 5):** `$q = heap.push($q, x)`; the heap given is left
  unchanged, copies and spawned tasks are independent, a `def const` heap
  never changes, `==` compares contents. The payload is a persistent
  leftist heap: immutable nodes, a new heap shares every node it did not
  change, so push and pop cost O(log n) and a copy costs nothing. A first
  version was a shared handle (copies and tasks reached one heap behind a
  mutex); the stance review turned it down: `rejected.md` keeps shared
  mutable values to the concurrency primitives, and `conventions.md`
  wants builders value-semantic. `pop` returns the heap without its top, read first with `peek` (as
  `ringbuffer.first` + `pop`), since no function returns two values.
- **Order:** keys compare as `lists.sortBy` compares them; equal keys leave
  in push order (a sequence number per element), in a max heap too. One key
  kind per heap, fixed by the first push and released when it is empty.
- **Cost:** a node holds its entry (key, sequence, element) by pointer, so
  the nodes a merge rebuilds are 32 bytes; the key function gets the
  element without a second copy; the `heap.Heap` identity is interned once
  (`runtime.ObjectIdentity` / `NativeObjectValOf`; `NativeObjectVal`'s
  lookup allocated per call). 100,000 pushes and pops of ints: 893 ms
  before, about 620 ms after (sorting a list once: about 220 ms; the rest is
  mostly garbage collection of the rebuilt nodes).
- **Allocation budget:** an opaque value's payload may report the bytes its
  builtin allocated (`runtime.AllocSizer`); the interpreter charged opaque
  results 0 before. `heap.push` / `pop` report theirs, so a loop cannot grow
  a heap past `task.setAllocBudget`.
- **Callbacks:** `heap.push` is in the interpreter's callback-builtin table
  (`jCallbackBuiltins`): it runs the key function `heap.new` was given, so a
  method calling it is not GlobalSafe. Nothing is locked, so a key function
  may read any heap.
- **Errors:** `"limit"` past `limits.MaxRangeElements` elements;
  `"runtime"` for an unknown `order`, an empty `peek` / `pop`, a key of
  another kind or class, and a `heap.Heap` not from `heap.new`.

Tests: `internal/lib/heap/heaplib_test.go` (order and ties, value semantics
and `const`, equality, tasks, max order on string keys, 2,000 keys, key
kinds, the cap, the errors), a `heap.push` case in
`TestBorrowM252UnsafeFunctionsKeepCopy`, and `examples/heap.j`.

#### M30.47 - set helpers: `lists.unique`, `maps.intersect`

**Done.** A `map of K to bool` is Jennifer's set (about 350 declarations in
the workspace's `.j` code): `maps.has` is O(1), `maps.merge` is the union. Two
operations had no call and were written as loops:

| Call | Returns |
| --- | --- |
| `lists.unique(xs)` | a new list without repeats: the first occurrence of each value stays, in place; equality is `==` |
| `maps.intersect(a, b)` | a new map of `a`'s entries whose key is also in `b`, with `a`'s values, in `a`'s order |

`unique` hashes scalars with `runtime.MapKeyEncode` (which mirrors `==`, so
`1` and `1.0` are one value) and compares a compound element with the
compounds kept so far. `intersect` looks each key up in `b`'s index, O(A).
A difference is `maps.without(a, maps.keys(maps.intersect(a, b)))`:
`without` refuses a missing key, so `maps.keys(b)` alone does not work.
`maps.md` has a "Sets" section. Both are owned results and pure for
`jennifer debug`'s `print`.

Tests: `internal/lib/lists/unique_test.go` (order, `==` across int and
float, structs and nested lists, 200,000 elements),
`internal/lib/maps/intersect_test.go` (values and order from `a`, the
index on the result, 100,000 keys), and both in the owned-result tests.

#### M30.48 - IANA time zones in `time` (was M32.2)

**Done.** `time` had fixed-offset zones only, so `ical` refused to convert
between named zones (`TZID=Europe/Vienna` to `America/New_York`) and asked
for one basis. Moved from 0.31.0 to 0.29.0.

| Call | Returns |
| --- | --- |
| `time.inZone($t, "Europe/Vienna")` | the same instant with the zone's offset at that instant, daylight saving included; the second argument is a `time.Zone` (as now) or an IANA name |
| `time.parseIn(s, layout, name)` | wall-clock text read in the named zone; a layout with `%z` is refused |
| `time.hasZone(name)` | whether the name resolves |

- **A `time.Time` keeps an offset, not a zone.** `inZone` with a name
  fixes the offset of that instant; `time.add` keeps it, so stepping a day
  across a daylight-saving change moves the instant by 24 hours. To step in
  a zone's wall clock, step the wall-clock text and read it with `parseIn`.
  `time.Zone` stays the fixed `{offset, name}` struct and RFC 3339
  round-trips are unchanged.
- **Gaps and overlaps follow RFC 5545 (and `java.time`), not Go.** A
  wall-clock time in a spring gap (02:30 on a day that jumps from 02:00 to
  03:00) takes the offset before the gap, so it reads as 03:30. One in an
  autumn overlap (02:30 twice) is the earlier instant. Go's `time.Date`
  agrees on the gap but takes the later instant in the overlap (measured
  with Go 1.27 for `Europe/Vienna`, 2026-10-25), so `parseIn` resolves the
  overlap itself.
- **Zone data: the system's, then an embedded copy.** Go's lookup order:
  `ZONEINFO`, the system's zone files (`/usr/share/zoneinfo`, updated with
  the OS when a country changes its rules), then `time/tzdata` built into
  both binaries, which makes names work in a `scratch` container, on a
  `jennifer-tiny` device and on Windows (M34). It costs 414 KB in each
  binary (measured: a Go build 2.53 to 2.94 MB, a TinyGo build 1.87 to
  2.28 MB); TinyGo 0.45 resolves names from both sources. `meta` reports
  nothing new: a program that must not depend on the host sets `ZONEINFO`.
- **Names:** an IANA name as `time.LoadLocation` takes it (`"UTC"`
  included). Refused with kind `"time"`: an unknown name, `""`, and
  `"Local"` (the host's zone is `time.local()`, which stays separate so a
  named zone never depends on the host); `..` and absolute paths, which Go
  also refuses.

`ical` converts a `DTEND` / `RDATE` / `EXDATE` in another zone or in UTC
into the event's basis instead of refusing it (a `TZID` that is no IANA
name is still refused when a value needs converting), compares a UTC
`UNTIL` on a zoned event through the zone, and `ical.instantOf(ev, t)`
turns a stored wall clock or an occurrence into its instant. Tests
(`internal/lib/time/named_test.go`, `modules/ical_test.j`): both
daylight-saving changes in `Europe/Vienna` and `America/New_York`, a
southern-hemisphere zone (`Australia/Sydney`), a zone with a 30-minute
offset (`Asia/Kolkata`), the refused names, the RFC 5545 overlap rule (it
fails when the overlap takes Go's later instant), and the ical conversions,
`UNTIL` and `instantOf`; checked by hand with the system zone files hidden
(the embedded copy answers), and on `jennifer-tiny-dev`.

#### M30.49 - one name per kind of count: `channel.size`

**Done.** Five functions counted the items of a library value under three
names: `length` (`json` and the other document libraries, `flatdb`), `len`
(`channel`) and `size` (`heap`, `ringbuffer`). The rule, now a
`conventions.md` row: `len(x)` counts the language's collections (string,
list, map, bytes); `LIB.length(v[, ptr])` the children of a document node;
`LIB.size(c)` the items a container holds now, with `capacity` its limit.
`len()` stays a language construct: replacing it with `strings.length`,
`lists.length`, ... would put the one structural operation of the
language's own types behind four libraries (about 13,000 calls in the
workspace).

`channel.size` is added and `channel.len` deprecated (L301; removed in
0.30.0, when it also leaves the keyword exceptions). The bundled `mqtt`,
`screen` and `snmp` modules and the `@deckyard` decks `astm`, `ngs`,
`mikrotik` and `hl7` use `channel.size`; the decks' floor is 0.29.0.

#### M30.50 - stance review of the 0.29.0 API

**Done.** A review of every API added or changed since 0.28.0 against the
eight stances and `conventions.md` (argument order is not checked by a tool,
so it was read call by call). Fixed before the release, since none had
shipped:

| Area | Change |
| --- | --- |
| argument order | `protobuf.asPacked(kind, f)`, `packedField(kind, n, values)`; `flatdb.toSql(db, dialect, tables)`; `imap.appendFlagged(s, folder, message, flags)` |
| values, not handles | `heap` a persistent value (`push` / `peek` / `pop` return or read, M30.46); `xml.Reader` an opaque value the garbage collector frees, no registry or cap |
| caps the caller lowers | `protobuf.decodeWith`, `xml.readerWith`; `mqtt.maxPending*` and `barcode.maxPixels` take `math.MAX_INT` |
| `xWith` = base with zero options | `ntp.queryWith` / `snmp.clientWith` take the same host, `Options.port` |
| one way per thing | `plugin.call` removed; `net.close` takes a `net.Fd`; `jsonrpc` / `mcp` `withHeader`; `websocket.Options.caCert` / `skipVerify` deprecated for `tlsOptions` |
| names | `tlsOptions` in `oauth` / `soap` / `webdav`; `sse` `retryMs`; `http.sendFile` / `sendParts`; `doctree.toJson` / `fromJson` on `json.Value`, as `csv.toJson`; `heap.pop` as `ringbuffer.pop` |
| strict | `http.Stream.pieceBytes` out of range throws; `flatdb.Options` refuses a field the call does not read |

`cbor` / `msgpack` `map` / `list` are recorded with the other core names
spelled like a keyword; `time.format` / `parse` / `parseIn` and
`csv.fromRecords` are recorded argument-order exceptions (design-decisions).
The `func`-signature findings are fixed in M30.21: the signature belongs to
the binding, a function that cannot fit is refused where it is bound, a wrong
result is kind `"result"` from a signature and a function's own `as T`, and
L120 reports `math.sqrt;`. The positional caps and trailing tuning
arguments are deprecated in M30.53. The six decisions that shipped without a
record are in `design-decisions.md`: optional return types, `plugin` as a
second module loader, the `func` signature belonging to the binding, the
debugger and the allocation budget seeing moves, module tasks reading the
host's globals live (the rejected per-task snapshot of M30.17), and the
fixed per-record bounds of `csv`, `sse` and `doctree.fromJson` (added to the
parsers' fixed-bounds record).

#### M30.51 - ML-DSA certificates

**Done.** An `httpd` TLS server takes an ML-DSA certificate and a seed-only
PKCS#8 key and signs the TLS 1.3 handshake with ML-DSA, so with
`X25519MLKEM768` a connection is post-quantum end to end (documented in
`httpd.md`; `TestTLSServerMLDSACertificate`). `net.connectTLS` verifies such
a chain; Go 1.27 leaves ML-DSA out of `signature_algorithms_cert`, so a server
that enforces that extension refuses the client (documented in `net.md`).

Jennifer now makes the key and the request itself:

| Part | Change |
| --- | --- |
| PEM | `crypto.privateKeyPem` / `publicKeyPem(algo, key)` write a raw `"ed25519"`, `"x25519"` or `"mldsa44"` / `65` / `87` key as a PKCS#8 `PRIVATE KEY` (ML-DSA seed-only, the form Go's TLS and OpenSSL read) or a PKIX `PUBLIC KEY`; `privateKeyFromPem` / `publicKeyFromPem(algo, pem)` read them back. RSA and EC names are refused: those keys are PEM already |
| `crypto.csr` | takes an Ed25519 or ML-DSA PEM key besides RSA and EC |

A wrong-length raw key is misuse; a PEM that does not parse, a block of the
other kind, or a key of another algorithm or parameter set is kind
`"crypto"`. Certificate issuance stays with the CA. Checked end to end: a
`crypto.csr` request signed by OpenSSL 4.1 and served by `httpd` with the key
from `privateKeyPem` negotiates `X25519MLKEM768 / id-ml-dsa-65` with curl.
Default binary only. Tests: `cryptolib_pem_test.go` (round trips through Go's
`crypto/x509`, the seed-only form, every error kind, CSRs that verify).

#### M30.52 - HPKE suites over the NIST-curve hybrids

**Done.** `crypto.wrap` / `unwrap` gain two fixed suites over the
draft-ietf-hpke-pq hybrids in Go's `crypto/hpke`, next to
`"hpke-mlkem768x25519"` (M30.41):

| Suite | KEM | KDF, AEAD | Keys (`keypair`) | Box overhead |
| --- | --- | --- | --- | --- |
| `"hpke-mlkem1024p384"` | MLKEM1024-P384 (`0x0051`), ML-KEM-1024 as CNSA 2.0 asks | HKDF-SHA384, AES-256-GCM (the draft's vector suite) | `"mlkem1024p384"`: 32-byte seed, 1665-byte public | 1681 bytes |
| `"hpke-mlkem768p256"` | MLKEM768-P256 (`0x0050`), for NIST-curve deployments | HKDF-SHA256, AES-256-GCM (256-bit, as every new symmetric key here) | `"mlkem768p256"`: 32-byte seed, 1249-byte public | 1169 bytes |

Base mode, empty `info` and `aad`, one authentication error for every failure
to open, as M30.41. The suites share one table (`hpkeSuites`). Tests:
`cryptolib_hpke_nist_test.go` (round trips, tampering per region, wrong and
cross-suite keys, an off-curve point, both directions against
`crypto/hpke`, another AEAD refused) and the draft's vectors for both KEMs
(key expansion, and the vector's ciphertext opened with a key parsed as
`unwrap` parses it).

#### M30.53 - positional caps and tuning arguments deprecated

**Done.** The catalogue puts a tuning parameter in the options struct of an
`xWith` form, whose zero value is the base form (`conventions.md`). Five
libraries still took one as a trailing positional argument; those shapes are
deprecated in 0.29.0 and removed in 0.30.0, and the base calls stay:

| Deprecated shape | Replacement |
| --- | --- |
| `net.readAll(conn, maxBytes)`, negative = no cap | `net.readAllWith(conn, net.ReadOptions{maxBytes})`: `0` the default (256 MiB), `math.MAX_INT` no cap, negative throws |
| `compress.pack(algo, b, level)`, `stream(algo, level)` | `packWith(algo, b, compress.PackOptions{level})`, `streamWith(algo, compress.PackOptions{level})` |
| `images.encode(format, img, quality)` | `encodeWith(format, img, images.EncodeOptions{quality})` |
| `images.resize` / `fit(img, w, h, filter)` | `resizeWith` / `fitWith(img, w, h, images.ResizeOptions{filter})` |
| `decimal.div(a, b, scale[, mode])` | `divRound(a, b, scale)`, `divRoundWith(a, b, scale, decimal.RoundOptions{mode})` |
| `decimal.round(d, scale, mode)` | `roundWith(d, scale, decimal.RoundOptions{mode})` |

`decimal.div`'s scale is not a tuning value: it turns an exact division into
a rounding one, and `0` is a real scale, so an options struct could not tell
it from "unset". The rounding division is its own function instead. Every
other optional argument in the libraries is structural (a path, a separator,
initial content) and stays.

- **Lint:** L301 reports each deprecated shape with its replacement
  (`internal/lint/deprecated_shapes.go`); the shapes are told apart by
  argument count.
- **Migrated:** `modules/http.j` (`readAllWith`, `math.MAX_INT` for an
  unlimited body), `http_test.j`, `pdf_test.j`, `examples/compress.j`,
  `examples/decimal.j`; the docs and the style guide's rule on optional
  arguments.
- **Tests:** `TestOptionsFormsMatchDeprecatedShapes` /
  `TestOptionsFormsRefuse` (interpreter), `TestReadAllWith` (net),
  `TestDeprecatedShapes` (lint).
- **Outside this repository** (they keep working until 0.30.0; L301 reports
  them): `@deckyard/money`, `forensicgenetics` and `statfiles` (`decimal`),
  the academy talks `numbers`, `imaging`, `release-0-26`,
  `apps/demo-distributed`, and two `skiffyard` test generators (`compress`).

## M31 - 0.30.0

The document model. `doctree` is the pivot of every document tool: markdown,
rst and myst read into it, HTML, XHTML, ANSI and PDF render from it, its JSON
form stores it, and `@deckyard/docs` maps DOCX, ODT and RTF onto it. What it
lacks for converting any supported format into any other:

| Gap | Today |
|---|---|
| Text writers | a tree renders to HTML, ANSI and PDF, but never back to Markdown, reST or MyST |
| HTML reader | `html.parse` builds its own tree, not a doctree |
| Metadata | `myst.frontMatter` and `rst.docinfo` return it beside the tree; renderers can't use it |
| Maths | myst marks it as `code` / `codespan` with class `math`; grimoire and cantrip each carry a `mathml.j` |
| Source positions | rst keeps a source line in a non-heading node's `level` |
| Loss | each renderer and the docs deck drop what they can't express without saying so |
| Transforms | every caller writes its own walk; no normal form for comparing trees |

The model stays a document model. It does not absorb the Go value tree of
`json` / `toml` / `yaml` (`internal/lib/doctree`, a different thing that
shares the name), spreadsheets (`@deckyard/sheets` keeps its cell model and
bridges tables) or slides (cantrip builds its deck from Markdown). Kinds stay
closed: a fixed kind list is what lets every renderer handle every tree.

#### M31.1 - JSON form version 2 and its versioning rule

**Planned.** M31.2, M31.3 and M31.4 change what a tree can hold, so the JSON
form gets a version rule before they land.

- `fromJson` reads every version up to the current one; `toJson` writes the
  current one. A newer version is refused with kind `"doctree"`.
- Version 2 adds the root's metadata (M31.2), node positions (M31.4) and the
  maths and underline kinds (M31.3).
- `docs/modules/doctree.md` states the rule: a new kind or field is a new
  version; a version is never changed after its release.
- **Tests:** a version 1 document reads into an equal tree under version 2; a
  version 3 document is refused.

**Requires:** none.

#### M31.2 - document metadata on the tree

**Planned.** Title, authors, date and language live beside the tree today
(`myst.frontMatter` returns the raw YAML, `rst.docinfo` a map), so a converter
has to carry them by hand and HTML or PDF output can't use them.

- A `Meta` struct on the document root: `title`, `subtitle`, `authors` (list),
  `date`, `lang`, `keywords` (list), and `extra` (map of string to string)
  for the rest.
- myst fills it from front matter, rst from the title and docinfo, markdown
  from YAML front matter behind an option.
- `renderHtml` writes `<title>`, `lang` and `<meta>` from it; `layoutPdf`
  fills the PDF Info dictionary.
- **Tests:** each reader's metadata reaches HTML `<head>` and PDF Info; the
  JSON form round-trips it.

**Requires:** M31.1.

#### M31.3 - maths and underline kinds

**Planned.** Maths is the largest content type without a kind: myst writes
`$x$` and `{math}` as code with class `math`, and grimoire and cantrip each
keep a `mathml.j` to find it again. Underline has no kind, so the docs deck
drops it.

- `math` (block) and `math_inline` (inline), `text` holding TeX source.
- `underline` as an inline kind.
- myst and rst read their maths syntax into them; markdown only behind an
  option, since `$` is ordinary text in CommonMark.
- HTML writes the TeX source escaped in `<span class="math">` /
  `<div class="math">` for a client-side renderer (the grimoire-katex
  plugin); ANSI and PDF write the source in the code face.
- **Tests:** reader output for each syntax; renderers escape TeX; grimoire and
  cantrip drop their class-matching code.

**Requires:** M31.1.

#### M31.4 - source positions

**Planned.** Error messages of tools that check a parsed document
(link checkers, linters, grimoire) can't point at a line, except in rst,
which stores the line in `level`.

- `line` and `col` fields on `Node` (0: unknown); markdown, rst and myst set
  them on block nodes.
- rst stops writing into `level`; `checkShape` refuses a non-zero `level`
  outside headings.
- **Tests:** positions of each block kind in each reader; a converted tree
  keeps them in its JSON form.

**Requires:** M31.1.

#### M31.5 - text writers: Markdown, reST, MyST, plain text

**Planned.** The step that makes doctree a conversion hub: today a DOCX or
reST document can become HTML or PDF, but not Markdown.

- `markdown.write(tree)`, `rst.write(tree)`, `myst.write(tree)` and
  `doctree.renderText(tree)`, each with an options struct (line width,
  bullet and emphasis characters, heading style).
- A construct the target can't express is refused with kind `"doctree"`
  naming the node's JSON Pointer, unless the caller accepts the loss
  (M31.6). No writer guesses.
- **Tests:** for each reader's test corpus and the docs tree,
  `parse(write(t))` equals `normalize(t)` (M31.8); every refusal has a test.

**Requires:** M31.6, M31.8.

#### M31.6 - capability tables and loss reports

**Planned.** Every target drops something: ANSI images, HTML page breaks,
Markdown admonitions, the docs deck comments and tracked changes. A
converter can't tell before writing what will go missing.

- Each writer and renderer publishes a capability table: the kinds and
  attrs it expresses (`doctree.HTML_CAPS`, `markdown.WRITE_CAPS`, ...).
- `doctree.losses(tree, caps)` lists what a tree has that a target lacks,
  as `Loss{pointer, kind, what}`, before anything is written.
- Writers take `onLoss`: `"refuse"` (the default for the M31.5 writers) or
  `"drop"` (the existing renderers' behaviour, which stays their default).
- Decks with writers publish their own tables (the docs deck for DOCX, ODT,
  RTF).
- **Tests:** a table lists exactly what its writer drops, checked by writing
  every kind.

**Requires:** none.

#### M31.7 - HTML reader

**Planned.** HTML is the most common input that can't reach the tree:
`html.parse` builds `html.Node`, so a saved web page can't become DOCX or
Markdown.

- `html.toDoctree(node)` maps the semantic elements (`h1`-`h6`, `p`, lists,
  `dl`, tables with spans, `blockquote`, `pre` / `code`, `figure`, inline
  emphasis, links, images, `br`, `hr`) and keeps `id`, `class` and `lang`.
- Scripts, styles and forms are left out; a `div` or `span` becomes
  `container` or `span`, keeping its class. A strict option refuses unknown
  elements instead.
- URLs pass `html.safeUrl`; the doctree caps apply.
- **Tests:** `renderHtml(toDoctree(parse(h)))` is stable for the renderer's
  own output; hostile input stays inside the caps.

**Requires:** none.

#### M31.8 - transforms and the normal form

**Planned.** Every caller writes its own recursive walk, and value semantics
make in-place edits of nested nodes easy to get wrong.

- `doctree.transform(tree, fn)`: post-order, `fn(Node) as Node` returns the
  replacement.
- `doctree.normalize(tree)`: adjacent text joined, empty inline nodes removed,
  whitespace in text as the readers produce it, so two trees compare with
  `==`.
- `doctree.textOf(node)`: the plain text of a subtree.
- **Tests:** transform reaches every node once; normalize is idempotent and
  makes the reader corpora compare equal after a JSON round trip.

**Requires:** none.

#### M31.9 - extension through `container`, `span` and class

**Planned.** Decks and tools that need their own constructs (a callout, a
slide note, a form field) have no documented way to carry them through the
tree, and unknown kinds are refused.

- The rule: a construct outside the kind list is a `container` (block) or
  `span` (inline) with a class `x-<owner>-<name>` and its data in `attrs`.
- Renderers write the class; text writers (M31.5) refuse it unless
  `onLoss` is `"drop"`, or a caller-supplied hook writes it.
- **Tests:** an extension node round-trips through JSON and HTML unchanged.

**Requires:** M31.5, M31.6.

#### M31.10 - measure a Go core for the tree

**Planned.** An evaluation, not a commitment. doctree is 4,700 lines of `.j`;
`fromJson` of 499,000 nodes takes 25 s, and grimoire builds the PDF manual
from 121,353 nodes.

- Profile grimoire's site and PDF builds and the reader corpora: the share
  of time in node building, walks, `toJson` / `fromJson` and layout.
- If node handling dominates, plan a Go library holding `Node`, the JSON form,
  `checkShape` and `transform`, both binaries, with the `.j` module as a thin
  layer; otherwise close the entry.

**Requires:** M31.8.

---

#### M31.11 - channel values move instead of copying

**Planned.** `channel.send` deep-copies the value in, so the receiver owns
it, and the value `channel.recv` returns is copied again where it is bound.
A one-slot channel used as a shared cell pays both on every access: `csv`'s
streaming reader keeps its `ReadState` in one so every copy of a `Reader`
shares it, and takes it out and puts it back for each record, two copies of
the whole state per row.

- **Send on last use:** apply M30.2's last-use moves (`markLastUseMoves`) to
  `channel.send`: a local's last use as the sent value moves its backing.
  Same conditions as M30.2 (bound once, named once, no loop or `try`
  between the binding and the use).
- **Receive owned:** the channel holds the only reference to a value it
  delivers, so `recv` returns it as an owned result and the binding takes
  it without a copy.

Tests: the csv reader's allocations per row, and a send followed by a read
of the variable keeping copy semantics.

#### M31.12 - `jennifer fix`: rewrite code across a breaking change (was DRAFT#31)

**Planned.** 0.30.0 removes what 0.29.0 deprecates (M30.53's tuning
arguments, the websocket and module renames), and decks, apps and talks
outside this repository still call some of it. L301 already names each
replacement (`internal/lint/deprecated_shapes.go`, the `@deprecated`
markers); `jennifer fix` turns those findings into rewrites, so its first
real use is this release and its design is proven before 1.0.

- **Rules per release:** rename a function, move arguments into an options
  struct literal, or replace a call with a snippet. A rule applies only to
  code whose floor (`# pragma-jennifer-version`, `engines.jennifer`) is below
  the release that introduced it; `fix` raises the floor afterwards, so a
  second run changes nothing.
- **Resolved through the parser, not text:** namespaces from `use`, aliases
  from `import ... as`, including what a test overlay and an `include`d file
  inherit. Calls inside strings are never touched. Moving arguments needs
  each node's end position, which the AST does not record today.
- **Beyond code:** docblock examples and `jennifer` code blocks in Markdown,
  reported separately for review.
- **Output:** `--diff` by default, `-w` to write, then `jennifer fmt` on the
  touched files. A call no rule can place (wrong arity, an ambiguous name)
  is listed with its position, never guessed.

Tests: every 0.30.0 rule on a corpus taken from the workspace's own callers,
idempotence, and the floor raise.

#### M31.13 - Debug Adapter Protocol: debugging from the editor (was DRAFT#35)

**Planned.** `jennifer debug --dap` runs M30.23's engine behind a Debug
Adapter Protocol front end (JSON over stdio), so VS Code, Zed, Helix and
Neovim get breakpoints, stepping, variables, call stacks and a debug console
without editor-specific code. The adapter is part of the interpreter: no
separate install, no version skew.

| Request | Maps to |
|---|---|
| `launch` | program, args, sysmoddir, vendor |
| `setBreakpoints`, `setFunctionBreakpoints`, `setExceptionBreakpoints` | the M30.23 breakpoints; exceptions by error kind |
| `threads`, `stackTrace` | the main program and each `spawn` |
| `scopes`, `variables` | locals and globals; a struct, list or map expands lazily |
| `evaluate` | the REPL evaluator |
| `continue`, `next`, `stepIn`, `stepOut`, `pause` | the stepping commands |

Needs beyond M30.23: a variable reference per compound value shown (stable
for one stop), source references for system modules, and launch
configuration for VS Code, Zed and Helix in `editors/`. Settle in the entry:
conditional breakpoints and logpoints, attach to a running program versus
launch only, and whether `setVariable` is offered.

**Requires:** M30.23.

#### M31.14 - linear-time Markdown inline parsing

**Planned.** The `markdown` module's inline parser is quadratic on some
inputs, so a hostile or careless document of a few dozen KiB takes seconds
to minutes. Measured in two review runs of the registry's README rendering
(2026-12-07, two harnesses, so the columns are not one series):

| Input (repeated) | 64 KiB | 262 KiB |
|---|---|---|
| `[a](` | 57 s | 16.6 s |
| `` `a `` | 3.2 s | 6.1 s |
| `*a ` | 1.4 s | 6.2 s |
| `[` | 2.4 s | 4.6 s |
| a table | 5.6 s | over `MAX_DOC_NODES` (200,000): kind `"limit"` |

The registry now renders a README at most once per text and stops a render
after 2 s, but every other caller (grimoire, cantrip, `@deckyard/docs`,
`myst` through the same inline code) is exposed.

- **Inline scanning in one pass:** link and image brackets, code spans and
  emphasis delimiters resolved with the CommonMark delimiter-stack algorithm
  (a stack of openers, each closer looked up once), not by rescanning the
  rest of the line from every `[`, backtick or `*`.
- **Unclosed openers cost nothing:** an unmatched `[` or backtick run falls
  back to text without a search past what was already scanned (a per-length
  index of backtick runs, as the spec's reference implementations keep).
- **Tables:** cells parsed once per row; the node cap stays the guard.
- **Tests:** the inputs above at 64 KiB and 1 MiB each finish within a fixed
  multiple of a plain document of the same size; the CommonMark conformance
  results do not change.

**Requires:** none. The same audit for `rst` and `myst` inline markup follows
from the measurements, as its own entry if they show the same shape.

## M32 - 0.31.0

Performance groundwork and the function model: map keys that allocate
nothing, an engine-neutral runtime (types and function values without the
AST), closures designed on that function reference, the HTTP serve loop in
Go, and single-file executables on a runtime-only build (`jennifer-rt`),
optionally compressed with UPX. M32.2 moved to 0.29.0 as M30.48.

#### M32.1 - allocation-free map keys

**Planned.** Moved from M30.24's notes. The map index is keyed by the
encoded key as a new Go string (`"s" + key`, `"i" + FormatInt`): one or two
heap allocations per read, write or `in` test, and every deep copy
re-encodes all keys. Key it by a comparable struct (kind, number, string),
so a lookup allocates nothing and a copy reuses the index. Nothing changes
for a program; `examples/benchmark.j --suite all` measures it.

#### M32.3 - types and function values without the AST

**Planned.** Moved from M30.24's notes; groundwork for any second engine
(DRAFT#17, the bytecode VM), done while the internals may still change.

- **Types out of the parser:** `Value.ElemTyp` / `KeyTyp` / `ValTyp` are
  `*parser.Type`, and the libraries call `parser.PrimitiveType` 174 times.
  The type descriptors move to a package below both the parser and the
  runtime.
- **Opaque function values:** `Value.Fn` (`*parser.MethodDef`) and
  `Value.FnHome` become one function reference the engine fills in, so the
  runtime holds no AST.

No behaviour change: the suite, the module overlays and the example and
TinyGo goldens are the oracle, as for M30.24.

#### M32.4 - anonymous functions with value capture (was DRAFT#28)

**Planned.** A `func` literal in expression position,
`func(n as int) { return $n * $factor; }`, evaluates to a `func` value whose
captured bindings are a deep-copy snapshot taken when the literal is
evaluated: what `spawn` already does to its enclosing scope. No live
references, so value semantics, borrowing and the frame pool keep their
current guarantees; reference capture stays rejected.

- **Built on M32.3:** capture needs an environment in the opaque function
  reference M32.3 introduces; designing both together avoids reworking it.
- **Reused machinery:** the capture is `snapshotForSpawn`'s copy; a closure
  body is a resolver and borrow-analysis boundary like a `spawn` body, and a
  captured closure stays out of the frame pool. Across a module boundary it
  carries its defining interpreter, as `FnHome` does.
- **Before 1.0 because of the APIs:** without closures, `web` handlers,
  `args.dispatch` and `webapi`'s guards route through function names. Moving
  them to closures after 1.0 would break those APIs; with closures in 0.31.0
  the migration can happen before the freeze (a follow-on entry per module).

Settle in the entry: the spelling (`func(params) { body }`, a named
declaration without the name), parameter types required, an optional
declared return type (`as T`, as M30.21 allows for named functions), and how
`defer` and `spawn` behave inside a closure body.

**Requires:** M32.3.

#### M32.5 - the HTTP serve loop in Go (was DRAFT#25)

**Planned.** `web` already handles each request in its own `spawn`; move the
accept loop and a bounded worker pool into an `httpd` primitive that calls
the handler per request. Routing, middleware and `web.Context` stay in `.j`.
The pool ceiling and queue depth live where the sockets are (`httpd` bounds
`maxInFlight` already), and the accept loop stops paying tree-walker
overhead per request.

Measure first: requests per second and latency percentiles of
`apps/registry` and a `web` hello-world before and after; close the entry if
the loop is not a measurable share.

#### M32.6 - `jennifer pack`: single-file executables (was DRAFT#30)

**Planned.** `jennifer pack app.j -o app` copies an interpreter binary and
appends a payload; at startup a binary that finds the trailer (magic and
length) at its end runs the payload instead of the CLI.

| Part | Rule |
|---|---|
| Payload | the entry program and every file it reaches: imports, includes, bundled modules, vendored decks. Imports resolve inside the payload only. Source text first; a pre-parsed form can replace it later |
| Pack-time checks | version and capability pragmas of every packed file against the target binary: a `net` program packed into `jennifer-tiny` fails at pack time |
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

#### M32.7 - optional UPX compression for packed programs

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

**Requires:** M32.6.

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
  ([M33](#m33---project-governance-licensing-and-contribution-policy-was-m32),
  "CLA vs. DCO"), and what loading a plugin (M30.22) asks of the plugin's
  licence. Changing any of it after 1.0.0 breaks the stability promise even
  when no code changes. The rest of the governance work is M33, after 1.0.0.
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
Nix, Flatpak, AppImage, ...) are not requirements; they live in
the [horizon idea collection](horizon.md) and ship when there's
user demand and a maintainer willing to keep one green.

---

## M33 - project governance, licensing, and contribution policy (was M32)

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
  - **`@mplx`** (`openconnect-saml`, `deck-clispinner`, MIT): personal
    repositories outside the policy; using the same check is recommended,
    since clispinner follows the deck conventions anyway.
  - **`deckyard`**: run by the project, so the same rule and the same check,
    through the shared layer. Its decks may use any OSI licence (its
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

## M34 - multiplatform: promote macOS / Windows to supported (was M31)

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
the exe-relative module directory in `M34.1`.

### M34.1 - Windows: promote to supported (was M31.1)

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

### M34.2 - macOS: promote to supported (was M31.2)

**Planned.** The parallel case: the same "already ships unsupported, promote it"
shape as `M34.1`, and simpler: the exe-relative module directory from `M34.1`
covers the tarball and Homebrew layouts, and its separators / EOL / `$HOME`
match Linux. A `macos-latest` CI test job running `go test ./...` verifies
correctness (reusing the per-OS osinfo golden strategy from `M34.1`); once green,
move darwin/amd64 + darwin/arm64 out of the `build-unsupported` matrix into the
supported set and drop the "unsupported" labelling. **Requires:** none.

---

## Long horizon

Ideas *beyond* 1.0.0 - embedding, a WASM runtime, specialised-domain
libraries, and smaller possibilities - live in the
[beyond-1.0.0 idea collection](horizon.md), so this file stays focused on the
road to 1.0.0.
