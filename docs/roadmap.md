# Jennifer - Roadmap

Where Jennifer is going: the planned releases up to 1.0.0, what 1.0.0
requires, and the work that follows it: governance and contribution policy
(M33) and the platforms (M34). What has shipped, up to 0.29.0 (M30), is in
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
| [M31](#m31---0300) | 0.30.0 | the document model: text writers, an HTML reader, metadata, maths, positions, loss reports, transforms |
| [M32](#m32---0310) | 0.31.0 | performance groundwork: allocation-free map keys, types and function values without the AST |
| [1.0.0](#requirements-for-100-stable) | 1.0.0 | the requirements for a stable release, the licence terms included |
| [M33](#m33---project-governance-licensing-and-contribution-policy-was-m32) | after 1.0.0, or before the first outside contribution | governance, CLA vs. DCO, contribution policy |
| [M34](#m34---multiplatform-promote-macos--windows-to-supported-was-m31) | after 1.0.0 | macOS and Windows promoted to supported platforms |

---

## M31 - 0.30.0

The document model and the developer tooling around the language.

`doctree` is the pivot of every document tool: markdown, rst and myst read
into it, HTML, XHTML, ANSI and PDF render from it, its JSON form stores it,
and `@deckyard/docs` maps DOCX, ODT and RTF onto it.

#### M31.1 - JSON form version 2 and its versioning rule

**Done.** M31.2, M31.3 and M31.4 change what a tree can hold, so the JSON
form gets a version rule before they land.

- `fromJson` reads every version up to the current one; `toJson` writes the
  oldest version that holds the tree, so a tree using nothing new still reads
  on 0.29.0. A newer version is refused with kind `"doctree"`, and so is a
  kind or member newer than the document's own version (`KIND_SINCE`,
  `MEMBER_SINCE`).
- Version 2 is what ships in 0.30.0: the root's metadata (M31.2), the maths
  and underline kinds (M31.3), node positions (M31.4) and the `toc` and `ref`
  kinds (M31.25). An entry that slips to 0.31.0 goes into version 3; since
  `toJson` writes the oldest version that holds a tree, a tree without the new
  kinds still reads on older interpreters. A kind is entered only with its
  renderers, so a tree `fromJson` accepts always renders.
- A new attribute rule (`KNOWN_ATTRS`) on an existing kind, such as M31.25's
  `number`, applies to documents of its version on (`ATTR_SINCE`): an older
  document whose attribute predates the rule still reads.
- `docs/modules/doctree.md` states the rule: a new kind or field is a new
  version; a version is never changed after its release.
- **Tests:** a version 1 document reads into an equal tree under version 2; a
  version 3 document is refused. The per-kind refusal is tested with the
  first version 2 kind.

**Requires:** none.

#### M31.2 - document metadata on the tree

**Done.** Title, authors, date and language live beside the tree today
(`myst.frontMatter` returns the raw YAML, `rst.docinfo` a map), so a converter
has to carry them by hand and HTML or PDF output can't use them.

- A `Meta` struct on the document root: `title`, `subtitle`, `authors` (list),
  `date`, `lang`, `keywords` (list), and `extra` (map of string to string)
  for the rest.
- myst fills it from front matter, rst from the title and docinfo, markdown
  from YAML front matter behind an option.
- `renderHtml` with `HtmlOptions.standalone` writes a page with `<title>`,
  `lang` and `<meta>` from it (a fragment has no head); `layoutPdf` fills the
  PDF Info fields `PdfOptions` leaves empty.
- **Tests:** each reader's metadata reaches HTML `<head>` and PDF Info; the
  JSON form round-trips it.

**Requires:** M31.1.

#### M31.3 - maths and underline kinds

**Done.** Maths is the largest content type without a kind: myst writes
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
- **Tests:** reader output for each syntax; renderers escape TeX. grimoire
  and cantrip had no class-matching code to drop: grimoire-katex reads the
  Markdown source and both `mathml.j` find `<math>` elements; grimoire-katex
  can move to the `math` nodes later.

**Requires:** M31.1.

#### M31.4 - source positions

**Done.** Error messages of tools that check a parsed document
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

**Done.** The step that makes doctree a conversion hub: a DOCX or reST
document can now become Markdown, not only HTML or PDF.

- `markdown.write(tree, opts)`, `rst.write(tree, opts)`, `myst.write(tree,
  opts)` and `doctree.renderText(tree, opts)`, each with an options struct
  (line width, bullet, emphasis or heading characters, `onLoss`; the three
  markup writers also an `extension` hook) and its own caps table
  (`WRITE_CAPS`, `TEXT_CAPS`).
- Every writer starts from `doctree.fitTo`: a construct the target can't
  express is refused with kind `"doctree"` naming the node's JSON Pointer in
  the normal form, unless the caller accepts the loss (`onLoss: "drop"`).
  Under `"refuse"` the writer reads its output back and compares it with
  `doctree.difference`, so no write returns text that reads differently.
- For trees from another format, members the target reader derives on its
  own (reST section ids, the title's metadata, a Markdown code block's
  `info`, `headerRows`) are not losses; for a reader's own trees the
  equality is exact. `rst.WriteOptions` takes `headingChars`: reST has no
  alternative emphasis characters.
- **Tests:** every reader's corpus with each option both ways, and the docs
  tree (243 pages through `markdown.write`, unwrapped and at width 40, and
  `myst.write`) give `parse(write(t)) == normalize(t)`; every refusal has a
  test; escaping fuzzed across paragraph, heading, cell, emphasis, link,
  list and code contexts. `rst.write` refuses most docs pages, for real
  reasons (code inside link text, nested inline markup).

**Requires:** M31.6, M31.8.

#### M31.6 - capability tables and loss reports

**Done.** Every target drops something: ANSI images, HTML page breaks,
Markdown admonitions, the docs deck comments and tracked changes. A
converter can't tell before writing what will go missing. The doctree
renderers have their tables; the M31.5 writers and the docs deck add theirs
when they land.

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

**Done.** HTML was the most common input that couldn't reach the tree:
`html.parse` builds `html.Node`, so a saved web page couldn't become DOCX or
Markdown.

- `doctree.fromHtml(node, HtmlReadOptions{strict})`, in doctree because
  doctree's renderer imports `html` (`html.toDoctree` would be an import
  cycle), maps the semantic elements (`h1`-`h6`, `p`, lists with `start` /
  `type` and task boxes, `dl`, tables with sections and spans,
  `blockquote`, `pre` / `code`, `figure`, inline emphasis, links, images,
  `br`, `hr`) and what `renderHtml` writes (maths, contents, notes,
  admonitions, topics, rubrics, line blocks). It keeps the attributes the
  HTML renderer writes, and a standalone page's `lang`, `<title>` and
  `<meta>` become `meta`.
- Scripts, styles, form controls and other non-content are left out; a
  `div` or sectioning element becomes a `container`, a `span` a `span`,
  keeping its class. `strict` refuses unknown or misplaced elements.
  Malformed spans, `start` and `type` values are refused in either mode.
- URLs pass `html.safeUrl`; the doctree caps apply (200 deep, 500,000
  nodes), plus 4 MiB of text and spans up to 1000, kind `"limit"`.
- **Tests:** `renderHtml(fromHtml(html.parse(h)))` is `h` for the
  renderer's output of every kind and the readers' samples (an escaped
  `html_block` reads back as a paragraph); hostile input stays inside the
  caps.

**Requires:** none.

#### M31.8 - transforms and the normal form

**Done.** Every caller writes its own recursive walk, and value semantics
make in-place edits of nested nodes easy to get wrong.

- `doctree.transform(tree, fn)`: post-order, `fn(Node) as Node` returns the
  replacement.
- `doctree.normalize(tree)`: adjacent text joined, empty inline nodes removed,
  text kept as written, so two trees compare with `==`. The markdown, reST
  and MyST readers already produce normal trees.
- `doctree.textOf(node)`: the plain text of a subtree, blocks on their own
  lines, cells tab-separated.
- **Tests:** transform reaches every node once, after its children; normalize
  is idempotent; each reader's sample documents are normal, also after a JSON
  round trip.

**Requires:** none.

#### M31.9 - extension through `container`, `span` and class

**Done.** Decks and tools that need their own constructs (a callout, a slide
note, a form field) have a documented way to carry them through the tree;
unknown kinds are still refused.

- The rule: a construct outside the kind list is a `container` (block) or
  `span` (inline) with a class `x-<owner>-<name>` and its data in `data-*`
  attributes. `doctree.extensionName(node)` finds it.
- `Caps.extensions` says what a target does with one: `""` (a loss),
  `"kind"` (written as the container or span it is: HTML, ANSI, PDF) or
  `"whole"` (a hook writes it). Text writers (M31.5) refuse it unless
  `onLoss` is `"drop"`, or, in `markdown.write`, `rst.write` and
  `myst.write`, the options' `extension` hook writes it; `renderText` has
  no hook.
- **Tests:** an extension node round-trips through JSON, and through
  `renderHtml` and `fromHtml` (M31.7), unchanged.

**Requires:** M31.5, M31.6.

#### M31.10 - measure a Go core for the tree

**Done: closed, no Go core.** Measured 2026-12-11 on the Jennifer book
(172 chapters, 2.7 MB of Markdown, 143,701 nodes without `api/` and the
coverage page), one core, sampled profiles (`jennifer profile --sample`).
Node handling does not dominate either grimoire build, so the entry closes.

| Build | Wall | Where the samples go |
|---|---|---|
| `grimoire build -j 1 --no-search` | 28 s | `markdown.parse` 57% (inline parsing 39 points, blocks 16); grimoire's own HTML walk 25%; keywords 10%; `doctree.children` and the other accessors under 3% |
| `grimoire pdf` | 35 s | layout 67% (text measurement 19%, line packing 15%, drawing 10%); `markdown.parse` 26% |

Inside `markdown.parse`, making nodes (`nodeOf`, `textNode`, `buildInline`,
closing blocks) is about a quarter; the rest is scanning text. A Go `Node`
would reach at most that quarter and the accessor calls: under 20% of the
site build and under 10% of the PDF build.

The library calls alone over the same tree, per node:

| Phase | Time | per node |
|---|---|---|
| `markdown.parse` | 11.0 s | 77 µs |
| a plain recursive walk | 0.22 s | 1.5 µs |
| `transform` (identity) / `normalize` | 3.9 s / 2.7 s | 27 / 19 µs |
| `toJson` / `fromJson` | 6.1 s / 6.6 s | 43 / 46 µs |
| `json.encode` + `json.decode` of that form | 0.1 s | |
| `renderHtml` | 4.2 s | 29 µs |
| `myst.parse` / `rst.parse` / `html.parse` + `fromHtml` | 16.2 / 18.4 / 14.8 s | 113 / 136 / 103 µs |
| `markdown.write` / `rst.write` (`onLoss: "drop"`) | 26.6 / 22.0 s | 185 / 153 µs |

`transform` and the JSON form cost 20 to 30 walks: a Go core would make
them nearly free, but no build path calls them, and their cost is spread over
the shape and cap checks (`checkShape`, `checkTree`, `jsonCost`) rather than
one hot spot. The larger costs are text work a node core does not touch:
the readers, the writers (slower than any reader) and PDF text measurement
(`isStandardFont` alone takes 6% of the PDF build). Those are cheaper to
speed up in `.j` and, if a reader or writer is ever moved, one at a time.
They are M32.8 (PDF text measurement), M32.9 (`markdown.write`) and M32.10
(`transform` for named kinds).

**Requires:** M31.8.

---

#### M31.11 - channel values move instead of copying

**Done.** `channel.send` deep-copied the value in, so the receiver owned it,
and the value `channel.recv` returned was copied again where it was bound. A
one-slot channel used as a shared cell paid both on every access: `csv`'s
streaming reader keeps its `ReadState` in one so every copy of a `Reader`
shares it, and takes it out and puts it back in `readRow` and `readerEof`,
four copies of the whole state per row.

- **Send on last use:** `markLastUseMoves` (M30.2) marks `lib.send($ch, $v)`
  as an expression statement when it is `$v`'s last use, under M30.2's
  conditions (bound once by a written or private `def`, named once, nothing
  after it, no loop or `try` between the binding and the use):
  `QualifiedCallExpr.LastUseArg`. A builtin registered with
  `RegisterNamespacedConsuming` (only `channel.send`) then gets the value
  handed over (`BuiltinCtx.Moved`) and keeps it without the copy.
- **Receive owned:** a delivered value is the channel's only reference, so
  `recv`, `recvTimeout`, `select` and `selectTimeout` are registered owned
  (M30.6) and their `libsig` lines carry `owned`.
- **Measured** (`jennifer profile --allocs`, a 2,000-row file through
  `csv.reader`): binding copies 6,007 -> 2,004, the 4,003 `ReadState` copies
  (4.6 MiB) at `recv` gone; the two copies per row inside `send`, which the
  profile does not see, are gone too.
- **Tests:** the analysis per case (fresh, received, read after, loop, `try`,
  parameter, sent twice, literal); value semantics of a write after the send,
  a receiver changing what it got, the shared cell, a top-level variable and
  a send from a loop.

#### M31.12 - `jennifer fix`: rewrite code across a breaking change (was DRAFT#31)

**Done.** `jennifer fix [--diff | -w] <file|dir>...` rewrites the uses of
deprecated APIs into their replacements, so code moves across a release that
removes them; its first use is 0.30.0's removal of what 0.29.0 deprecated
(M31.27). Reference: [technical/cli_fix.md](technical/cli_fix.md).

- **One table** (`internal/fix/rules.go`): each rule names a library or
  bundled-module function (with its argument count for a call shape) or a
  struct field, its kind, its replacement, `since` (deprecated, replacement
  available) and `removed`. L301 takes its call-shape and field findings
  from the same table; a test keeps it covering every libsig deprecation and
  every `@deprecated` function and deprecated field of the bundled modules.
- **Rule kinds:** rename a function (`dot.nodeWith`, `channel.len`); move
  the trailing argument into a field of an options literal
  (`net.readAll(c, n)` to `readAllWith(c, net.ReadOptions{maxBytes: n})`);
  replace the call with a snippet built from its arguments (`csv.parseWith`
  to `parseDialect(x, csv.dialect(d))`, `jsonrpc.clientWith` to a
  `withHeader` per entry of the header map, `mqtt.connectWith` to
  `connect` with `will` and `resumeSession` added to the options literal);
  rename or move a field in literals and typed accesses
  (`websocket.Options.caCert` to `tlsOptions.caCert`). An edit touches only
  the call's own tokens, keeps the prefix as written and every comment; a
  call nested in another's argument goes first, the outer one on the next
  pass.
- **Resolved through the parser:** sites come from lint's typed walk
  (`lint.FixSites`): `use ... as` aliases, `import` prefixes that resolve to
  the system module dir (a `./x.j` named like a bundled module is not one),
  a field access through the typer. A `_test.j` overlay is read with its
  module spliced in front; an included file with the namespaces, types and
  top-level variables of the file that includes it. Text in strings and
  comments is never a site; a call in an interpolation slot is listed.
- **Floors:** the file's `# pragma-jennifer-version` and the nearest deck
  manifest's `engines.jennifer` (`deck.toml`, `deck.yaml`, `deck.json`). A
  rule applies while the higher floor is below its `removed`; a pragma upper
  bound at or below `since` pins the file, and its sites are listed. A
  rewrite raises the pragma's floor to the highest `since` applied, keeping
  its upper bound, or inserts `>=` it into the header of a file without one
  (before its other pragmas, else after the shebang and SPDX lines); a
  manifest below it is named on stderr, never edited. The output holds no form a rule
  rewrites, so a second run changes nothing.
- **Output:** a unified diff on stdout by default (`patch -p1` applies it);
  `-w` writes atomically, then runs `fmt -w` on the file. Exit 0 nothing to
  do, 1 a rewrite pending or a site listed, 2 a failure. Strict: a file that
  does not lex, parse or resolve, or a malformed pragma or `engines.jennifer`,
  is an error and nothing is written.
- **Never guessed:** a site no rule can place is listed as
  `file:line:col: rule: reason`: a wrong arity, a swap or move that would
  change which call runs first, headers or options that are not a literal,
  a `readAll` cap of unknown sign (a negative one meant none, now
  `math.MAX_INT`), a needed `use net;` / `use math;` missing, a comment the
  edit would drop.
- **Snippets for review:** Markdown blocks whose info string starts with
  `jennifer`, and docblock `@example` sections, are rewritten in memory and
  shown on stderr as diffs marked "review only", never written. They are read
  with the rules' namespaces bound by default and without scope resolution;
  one that does not parse is listed only when it names a deprecated function
  or field.
- **Build:** a development subcommand: in `jennifer` and `jennifer-tiny-dev`,
  stubbed in the run-only `jennifer-tiny`, as `lint` is.

Tests: every rule on a corpus of the academy talks' real callers plus one
call of each rule, against `.want` files; the rewritten corpus has no lint
finding of a call's arity, argument or literal types, or members;
idempotence; the floor raise, gating and pinning; strings untouched; aliases
and a user module named like a bundled one; an included file and an overlay;
each listed case; malformed input; snippet review not written.

#### M31.13 - Debug Adapter Protocol: debugging from the editor (was DRAFT#35)

**Done.** `jennifer debug --dap` runs M30.23's engine behind a Debug Adapter
Protocol server on stdio (`Content-Length` framing, JSON), so VS Code, Zed,
Helix and Neovim get breakpoints, stepping, variables, call stacks and a debug
console without editor-specific code. The adapter is part of the default
binary: no separate install, no version skew. `jennifer-tiny-dev` keeps the
terminal debugger and refuses `--dap`.

| Request | Maps to |
|---|---|
| `launch` | `program`, `args`, `cwd`, `env`, `stopOnEntry`, `noDebug`, `sysmoddir`, `includes`, `vendor`; the program is checked and parsed by `launch`, run by `configurationDone` |
| `setBreakpoints`, `setFunctionBreakpoints` | the M30.23 breakpoints; pending ones resolve with a `breakpoint` event |
| `setExceptionBreakpoints` | filters `uncaught`, `all`, the generic kinds, and `kinds` with the kinds as its condition |
| `threads`, `stackTrace` | the main task and each `spawn`; a task that is not stopped shows its current statement |
| `scopes`, `variables` | `Locals` and `Globals`; a struct, enum, list or map expands lazily, a list paged |
| `evaluate` | `print`'s evaluator, with its refusals |
| `continue`, `next`, `stepIn`, `stepOut`, `pause` | the stepping commands and `RequestPause` |
| `exceptionInfo`, `source` | the error's kind and whether a `try` catches it; a system module's text |

- **Variable references:** one per compound value shown, the same for the
  rest of the stop (a value's children are cached on its handle), dropped when
  the task resumes; a reference from an earlier stop is refused. Requests that
  read a task run on its goroutine, as the engine requires.
- **Source references:** a frame in the system module directory carries a
  `sourceReference` (`<sys>/web.j`, `deemphasize`); `source` returns the file
  loaded, shown read-only.
- **I/O:** the program's stdin is `/dev/null`, its stdout and stderr are
  `output` events. On unix the protocol moves to private copies of
  descriptors 0 and 1, and 1 and 2 become pipes, so a library or child process
  writing to them cannot corrupt the stream.
- **Engine hooks:** `BreakFilter` (on the task's goroutine, before a
  breakpoint stop; false keeps a step in progress), `CatchFilter` and
  `Stop.Handled` (a `try` on the task's stack encloses the throw),
  `Stop.EvalValue`, `Stop.Globals`, `Var.Raw`, `ParseExpr`.
- **Editors:** `editors/vscode/` gains a debugger contribution
  (`extension.js`, 0.3.0, setting `jennifer.path`), `editors/zed/` is a
  debug adapter extension (Zed registers adapters only through one) with a
  `debug.json` example, `editors/helix/languages.toml` the Helix debugger
  entry; nvim-dap's adapter entry is in `docs/technical/cli_debug.md`.

Settled:

| Question | Decision |
|---|---|
| Conditional breakpoints, hit conditions, logpoints | Offered. A condition is evaluated by `print`'s evaluator in the innermost frame; one that fails to evaluate or is not a `bool` stops with the error (the `stopped` event's `text`, and the console), never counts as false. Hit conditions: `N`, `== N`, `> N`, `>= N`, `< N`, `<= N`, `% N`. Logpoints interpolate `{EXPR}` (`{{` `}}` literal). Each is parsed when set; a malformed one is an unverified breakpoint with the reason. |
| Attach | Launch only. The engine must be installed before the first statement and registers each module as it loads; a `jennifer run` process has neither, and keeping them in every run would cost each statement the debugger's check. `attach` is refused. |
| `setVariable` | Not offered. A debugger write would bypass the declared type, the move marks (M30.2, M30.29), a compound's nesting cache and a spawned task's snapshot; `print` stays read-only. |
| Exception breakpoints | By error kind: `uncaught` (no `try` on the throwing task's stack; on by default), `all`, `limit`, `timeout`, `closed`, `cancelled`, `value`, and `kinds` (a list as the filter's condition). `exceptionInfo` gives `breakMode` `unhandled` or `always`. |
| Protocol errors | A request out of order, unknown, or with arguments of the wrong type gets an error response. Broken framing, a body over 16 MiB, or a body that is not a JSON request ends the session (status 1, message on stderr); the program is stopped. |

- **Tests:** `cmd/jennifer/dap_test.go`, a scripted client over pipes that
  waits for events, never for time: the session (function and line
  breakpoints, stepIn / next / stepOut, stack, scopes, expansion with stable
  references and paging, evaluate), conditions, hit conditions and logpoints
  (with a step onto a logpoint, and failing conditions), threads with
  `spawn`, each exception filter and `exceptionInfo`, a system module's
  source, pause and terminate, request errors, malformed framing and JSON
  (each ends promptly), and the adapter on real stdio in a subprocess (a
  child process writing to descriptor 1). The step onto a logpoint and the
  `uncaught` filter fail without `BreakFilter` and `Stop.Handled`.

**Requires:** M30.23.

#### M31.14 - linear-time Markdown inline parsing

**Done.** The `markdown` module's inline parser looked quadratic on some
inputs in two review runs of the registry's README rendering (2026-12-07).
Measured again with the parser alone, every input but one was already linear
with a large constant; the quadratic cost was in ordinary prose. Two causes:

- **The scanner state copied per link.** `processEmphasis` ended in
  `return retireFrom($sc, $bottom)`, and a `return f($v)` does not move its
  argument as `$v = f($v)` does (M30.2), so every closed link copied the whole
  inline scanner: its characters, its tokens so far, the delimiter stack.
  A paragraph with a link per line was quadratic: 64 KiB took 7.6 s, 256 KiB
  125 s.
- **Text grown per unmatched delimiter.** `buildInline` flushed its pending
  text at every delimiter token, so each unmatched `*` appended to the last
  text node with `+`. It now flushes only when a node is added or the nesting
  changes.

The delimiter stack, the backtick-run index and the bracket handling the entry
asked for were already in place (`markdown_inline.inc.j`).

| Input (repeated), parse time | 64 KiB | 256 KiB | 1 MiB |
|---|---|---|---|
| prose with a link, code and emphasis per line | 0.8 s (was 7.6 s) | 3.8 s (was 125 s) | 14.2 s |
| `[a](` | 6.7 s | 24.2 s | 93 s |
| `` `a `` | 1.0 s | 4.0 s | over `MAX_DOC_NODES`: kind `"limit"` |
| `*a ` | 1.4 s | 6.1 s | 23.5 s |
| `[` | 2.4 s | 7.0 s | 25.9 s |
| a table | 2.2 s | 5.4 s | over `MAX_DOC_NODES`: kind `"limit"` |

The per-delimiter flush cost `*a ` 9.5 s at 256 KiB and 82 s at 1 MiB.
`[a](` stays the slowest: each `](` scans its destination up to 32 levels of
nested parentheses (cmark's cap), about 128 characters, before it fails.

- **Tests:** `testLinksInOneParagraphLinearTime` (8 times the links take at
  most 16 times as long; 64 times on the old parser) and
  `testAdversarialInlineLinearTime` for the inputs above. All 652 CommonMark
  0.31.2 examples render byte for byte as before, as does grimoire's build of
  the docs book; the cantrip, myst and rst suites pass.
- **rst and myst:** measured with the same shapes (prose, `*a `, ``` ``a ```,
  `` `a < ``, `` `a`_ ``, `|a| `), both grow linearly: rst from 64 KiB to
  256 KiB 3.1 times (prose) and 3.6 times (`*a `), myst from 16 KiB to 64 KiB
  1.8 times; no entry needed.

#### M31.15 - unknown type names in declarations

**Done.** Lint resolved a qualified type (`fastq.Read`) against its import
(L114), but not a bare one. A declared type that named no struct or enum in
scope passed lint, and the program started; it failed only when that
declaration was reached, so code no test runs kept the error.
Typing 2,317 exported functions from their `@return` tags (L118, 2026-12-08)
produced 23 such types, each a struct of an imported module written without
its alias (`Read` for `fastq.Read`); the gates caught 13.

| Position | Before |
|---|---|
| return type `func f() as Read` | at the first call: `unknown struct type "Read"` |
| parameter `func f(x as Read)` | at the first call: `argument 1 to "f" must be Read, got ...` |
| struct field `inner as Read` | when a value is built: `field "inner" of struct "Box" expects Read, got ...` |
| element type `list of Read`, `map of string to Read` | as the position it is in |

- **L121 unknown-type (warning)** (`internal/lint/unknowntype.go`): a bare
  type name in a parameter, return, field, variant field, `def`, element or
  `func` signature type that is neither `Error` nor a struct or enum of the
  file and what it `include`s. When exactly one imported module exports the
  name, the message names the qualified form (`` did you mean
  `fastq.Read`? ``); a lower-case name may get a primitive (`strng`).
- **Topic files:** linted alone, a file that a `.j` file in its directory or
  the one above `include`s resolves names through that file's types
  (`Config.UnitTypes`); an `.inc.j` fragment skips L121 with L107 / L108 /
  L112.
- **Load-time resolution:** `resolveDeclaredTypesOnce` returns the first
  unresolvable declared type in source order, at the position the type is
  written, and `Run` fails with it before the first statement. It was
  best-effort, leaving the error to execution.
- **Workspace sweep** (decks, apps, academy talks, website, rosetta,
  `examples/`, `modules/`, with their vendor and system modules): no finding;
  the 23 found while typing L118 were fixed then. Ten deck gates run green
  on the new binary.
- **Tests:** each position with and without the module hint, a name two
  modules export, own structs, enums and `Error`; a topic file alone, through
  its entry, and a fragment; load failures in uncalled functions, untaken
  branches, a never-run spawn body, fields and signatures, before any output.

**Requires:** none.

#### M31.16 - `s3` listing by prefix and delimiter

**Done.** `s3.listObjects` sent only `list-type=2`, so a caller after one
folder (`@deckyard/cloudstorage`) read and filtered the whole bucket.
`listObjectsWith(client, bucket, ListOptions{prefix, delimiter,
continuationToken})` sends ListObjectsV2's `prefix`, `delimiter` and
`continuation-token`, signed in canonical order; `commonPrefixes(xml)` reads
the `<CommonPrefixes>` groups. `listObjects` and `listObjectsFrom` are it with
the zero options and a token alone.

- **Tests:** the query each call sends (encoding included) against a loopback
  server; a filtered listing against the Go suite's SigV4-checking server;
  `commonPrefixes` on entities and whitespace.

#### M31.17 - `s3.getBytes` cap, and L104 on declared returns

**Done.** `s3.getBytes` read any object into memory. It now reads at most
64 MiB, as `webdav.get` and `http` do, and `getBytesWith(..., GetOptions{
maxBytes})` sets the cap (`0` the default, `math.MAX_INT` none, negative
`"s3"`); past it, `"limit"`. **Breaking** for objects above 64 MiB. `s3.get`
(the text form) is unchanged.

`throw s3.errorOf($r);` was L104: the check knew only local helpers whose
every `return` builds an error. A call whose declared return type
(`func f() as T`, M30.21) is an error struct now passes, for a function of the
file and an export of a loaded module.

- **Tests:** a body one byte over the cap is `"limit"`, one at it reads; a
  negative cap is `"s3"`; lint cases for a module function declared as its
  error struct, as another struct, undeclared, and a local declared one.

#### M31.18 - `protobuf` values Jennifer cannot hold, as text

**Done.** `asUint64` and `asPacked("uint64" / "fixed64", ...)` refuse 2^63
and up, and `asFloat`, `asDouble` and `asPacked("float" / "double", ...)` a
NaN or infinity: Jennifer's `int` is signed and its `float` finite, and
`binary`, `cbor` and `msgpack` refuse the same values. The typed readers keep
that rule. `asText(kind, f)` and `asPackedText(kind, f)` give every value of
every scalar kind as text in ProtoJSON's number form: decimal digits over a
kind's whole range, `"true"` / `"false"`, a float's shortest round-trip digits
at its own width (`0.1` for a float32), `"NaN"`, `"Infinity"`, `"-Infinity"`.
Malformed data stays `"protobuf"`. Found by `@deckyard/protobuf`, which read
the raw bits itself.

- **Tests:** uint64 max and 2^63, float32 0.1, NaN and -Inf, double +Inf and
  -0, packed uint64 and double; error kinds for a malformed value, a wrong wire
  type and an unknown kind.

#### M31.19 - float32 writes round as IEEE 754 does

**Done.** `binary.fromFloat(order, x, 4)` (and `fromFloats`, `setFloat`) and
`protobuf.floatField` refused any magnitude above `MaxFloat32`, though
round-to-nearest takes everything below `MaxFloat32` plus half an ulp
(2^128 - 2^103) to `MaxFloat32`. `3.4028235e38`, FLT_MAX as C and protoc print
it, was refused. Now only a value that rounds to an infinity is.

- **Tests:** `3.4028235e38`, its negative and the float64 just below the
  midpoint write `MaxFloat32`; the midpoint and 2^128 are refused; protobuf's
  `floatField` and packed float write protoc's bytes.

#### M31.20 - a scalar `json.Value`

**Done.** `json.list` and `json.map` build containers; a single scalar as a
`json.Value` took `json.get(json.list([x]), "/0")`. `scalar(x)` builds one,
in the shared document surface, so `yaml`, `toml`, `cbor` and `msgpack` have
it too; a list or map is refused.

- **Tests:** each scalar type encodes as JSON; a list, a container handle and
  a wrong argument count are refused.

#### M31.21 - symbol index and API search site

**Done.** The book had the prose and a generated module API reference, but
nothing found a symbol by name (grimoire's search indexes sections), and
libraries had no per-symbol documentation.

| Part | Modules | Libraries |
|---|---|---|
| Signatures | docblocks (`docblock` module) | `internal/libsig` |
| Summaries | docblocks | `internal/libsig`, one line per builtin (`libsig.Summary`) |
| Constants, structs, types | docblocks | registered in the interpreter (`jennifer doc --json`) |
| Deprecated / removed | `@deprecated` | the L301 / L302 tables, the `jennifer fix` rule table |

- **`jennifer doc --json`** (`!tinygo || tinygo_devtools`, like `lint`):
  every builtin's signatures and summary, the registered constants and
  structs with their types (`object` for an opaque type), the deprecated and removed names with
  replacement and release. Layout version `format: 1`.
- **Summaries in `libsig`:** `name(T...) R -- summary` on the signature
  line. `TestLibsigCoversInstalledBuiltins` refuses a builtin without one,
  and one that is not one ASCII sentence of at most 160 bytes.
- **`scripts/gen-symbols.j`** writes `symbols.json` (`make symbols` writes
  `./symbols.json`; the script's default is `docs/api/symbols.json`): format
  and interpreter version, one source per library and module (removed modules with status `removed`), one symbol per
  function, constant, struct, enum and type with source (`lib:strings`,
  `module:csv`), kind, signature, summary, doc text, status, replacement,
  release, `@since`, prose page, a module function's parameters, result,
  errors and examples, a struct's fields, and deprecated or removed call
  shapes and fields. It checks that `jennifer doc` is the running
  interpreter's version.
- **`gen-module-docs.j`** renders `docs/api/` from `symbols.json`; the output
  is byte-identical to the docblock-based generator it replaces.
- **Provided per tag:** `release.yml` writes the index on every build row
  (a host build of the stamped version), packs it into the tarballs, the
  `.deb`, the Arch packages, the images, Homebrew and the Windows installer
  beside `JENNIFER.md` (`/usr/share/doc/jennifer/symbols.json`), and attaches
  `jennifer-<tag>-symbols.json` and its `.sha256` to the release. `docs.yml`
  publishes it as `api/symbols.json` with the book and keeps the index of
  `main` as the artifact `jennifer-main-symbols` on every push.
- **The site** (`scripts/gen-api-site.j`, for `api.jennifer-lang.dev`): a
  static site from the indexes of several versions (`main=FILE` labels a
  development build). Search in the browser on the bare or qualified name
  and any part of it (`trim`, `strings.tr`), exact matches first, filtered by
  version, kind and source; one page per library and module, an anchor per
  symbol, signature, docblock text, "new in", deprecated and removed with the
  replacement, and the prose link. It refuses another format, a non-SemVer
  version, a version given twice and a non-empty output directory. Versions
  from 0.30.0 on; earlier tags have no asset. Not deployed yet.
- **Later:** third-party decks (`@deckyard`, `@skiffyard`) through the same
  format, generated by their docs tooling or the registry at publish; a
  `source` of `@scope/deck@version` keeps them apart.
- **Tests:** the dump covers every installed builtin, constant and struct;
  the index covers every installed builtin and every exported module symbol
  (found with the Go parser, independently of docblock); the site builder
  refuses an index of another format; a builtin without a summary fails
  `TestLibsigCoversInstalledBuiltins`.

**Requires:** none.

#### M31.22 - `jennifer lsp`: a language server

**Done.** `jennifer lsp` speaks the Language Server Protocol (JSON-RPC 2.0
with `Content-Length` framing over stdio) from the default binary
(`!tinygo`; the TinyGo builds print a pointer to it), so the server matches
the parser, lint and fmt it ships with. Reference:
[technical/cli_lsp.md](technical/cli_lsp.md).

| Feature | Built on |
|---|---|
| Diagnostics | every lex and parse error (M31.30's recovery), else lint's findings, through `lintText`, which `jennifer lint` now shares; `.jennifer-lint` honoured; a source error in an included file shown on its `include` |
| Formatting | `jennifer fmt`'s `formatTokens` and token self-check, one minimal edit |
| Document symbols, semantic tokens | the recovering parse; the lexer, interpolation slots classified inside strings |
| Hover, signature help | `libsig` shapes, docblocks, declarations; a builtin's summary from `librarySummary` (`libsig.Summary`) |
| Completion | variables in scope, library members (`libsig`, constants, structs), module exports, enum variants, struct fields of a typed expression, libraries after `use` |
| Go to definition | functions, structs, enums, constants, variables, parameters, fields and variants across `include` and `import` (sysmoddir, `-I`, `vendor/`); an import or include path opens its file |
| References, rename | lint's binding index (`lint.BuildIndex`: every binding and reference of the scope walk), node ranges; across a unit's include files |
| Code actions | `jennifer fix`'s rewrites: a `quickfix` per site in range, a `source.fixAll` for the file, raising the version pragma as `fix` does |

- **Hooks:** `lint.BuildIndex` / `ScopeAt` / `TypeAt` / `Fields` (the scope
  walk's frames now record the node they cover), `parser.Inspect`,
  `lexer.Keywords` / `IsKeyword`; `lintText` (from `lintComputeDiags`) and
  `fixRaiseFloor` (from `fixFile`) in `cmd/jennifer`.
- **Recovery:** a top-level declaration broken off before its end (`def
  const X as` with the type not yet typed reads on into `func f(...)`, since
  `as func` is a type) now resumes at the declaration keyword that starts a
  line inside it, so the next declaration is kept.
- **Whole-file reparse** on each change (full document sync). Imported
  modules, a deck's `vendor/`, the files lint reads beside the source and the
  unit that includes a file are cached and refreshed on save.
  `modules/markdown.j` (1,865 lines, three includes): 93 ms per change for
  reparse, lint and diagnostics on a local disk; semantic tokens 15 ms. No
  incremental parsing.
- **Positions:** UTF-16 by default, UTF-8 when the client offers it.
- **Rename refuses** an exported declaration, a library or module member, an
  enum variant, a field accessed through a value the typer cannot place, a
  name taken in scope, and an edit into another file with unsaved changes.
- **Editors:** VS Code (the extension starts the server through
  `vscode-languageclient`), Neovim, Helix, Zed (an extension) and Sublime
  Text (LSP package) in `editors/`.
- **Tests:** a scripted client over a pipe pair with the protocol's framing,
  per request; a recovery corpus of every bundled module cut at several
  points and with the rest of a line deleted (every error published at its
  position, the declarations before the break and after the declaration it
  is in kept, an answer to every change); definitions across `import`
  (local, system module dir, `vendor/`) and `include`; UTF-16 and UTF-8
  positions with non-ASCII text.
- **Deferred:** references and rename
  across modules that import the file; incremental sync and parsing; a
  tree-sitter grammar for Helix and Zed highlighting.

#### M31.23 - links in PDF output

**Done.** `doctree.renderPdf` made no link clickable: footnote references,
cross-references and a contents list were dead text in grimoire's PDF
manual.

- A `link` with a URL that passes `html.safeUrl` becomes a URI annotation
  over every line box of its text (a wrapped link gets one rectangle per
  line).
- Every node with an `id` is a named destination where its first line
  lands (`pdf.destinations`, `NamedDest`; the first of two equal ids wins).
  A `#id` link, a `ref`, `footnote_ref` / `citation_ref`, a note's back
  link and `toc` entries are GoTo links to it (`pdf.goTo`,
  `LinkAnnot.dest`).
- A `#id` with no target is laid out as plain text and listed in
  `PdfResult.unresolved` as `LinkIssue` (M31.26).
- Headings, figures and tables print their `number` (M31.25).
- Links keep the colour of the text around them; links inside headings and
  table cells stay plain text.
- **Tests:** rectangles of a wrapped link; GoTo lands on the target's page;
  footnote reference and back link resolve; an unsafe URL gets no
  annotation; untagged content streams are unchanged.

**Requires:** none.

#### M31.24 - tagged PDF (PDF/UA)

**Done**, opt-in. `renderPdf` wrote untagged PDF: a screen reader and text
extraction saw positioned glyphs, without headings, lists, tables or reading
order, and images had no alternative text.

- `PdfOptions.tagged` writes a structure tree (`StructTreeRoot`, MCIDs,
  `ParentTree`) from the doctree: `H1`-`H6`, `P`, `L` / `LI` / `Lbl` /
  `LBody`, `Table` / `TR` / `TH` / `TD` with spans, `BlockQuote`, `Code`,
  `Formula` (alt: the TeX), `Figure` with `Alt`, `Caption`, `Link` with its
  annotations, `Note` for footnotes; fills, rules, running headers and
  footers and decorative images are artifacts. `MarkInfo`, `Lang` from
  `meta.lang`, `DisplayDocTitle`, `/Tabs /S`. The pdf module's API:
  `structure`, `StructElem`, `StructKid`, `beginTag` / `beginArtifact` /
  `endTag`, `setLang`, `conformance`.
- Refused under `tagged`, naming the node: an image without alt text that
  is not `decorative="true"`, a first heading other than level 1 or a
  skipped level, a missing title or `meta.lang`, and any standard-14 font:
  PDF/UA-1 (ISO 14289-1, 7.21.4.1) requires every font embedded, so
  embedding also gives every glyph its `ToUnicode`.
- `PdfOptions.pdfa: "2b"` adds PDF/A-2b: XMP metadata from `meta`, an sRGB
  output intent (Compact ICC Profiles' `sRGB-v4.icc`, CC0-1.0), a file
  `/ID`, no encryption, no CMYK images.
- `tagged` stays off by default: the defaults are standard-14 fonts, which
  tagged output refuses. "2u" is not implemented.
- **Tests:** the structure of every kind; MCIDs claimed once per page;
  nothing left unmarked. veraPDF 1.30.4 (`ua1`, `2b`) passes the readers'
  samples, docs pages and grimoire's manual with embedded faces, run by
  hand; CI does not run it yet.

**Requires:** M31.2 (language, metadata), M31.23 (link structure).

#### M31.25 - generated contents and numbering

**Done.** grimoire and cantrip built contents and numbers themselves; a
converted document lost both.

- `doctree.number(tree, NumberOptions{firstLevel, lastLevel, perChapter})`:
  a transform setting `attrs["number"]` on headings (`1.2.3`, a skipped
  level counts as 0), captioned figures and titled tables (`3`, or `2.3`
  per chapter). Idempotent; any other `number` on those kinds is replaced.
  `firstLevel` 0 is the shallowest heading level below a document title.
- Renderers print the numbers ("1.2 Title", "Figure 3: Caption", "Table 2:
  Title"; HTML in `<span class="number">`, which `fromHtml` reads back),
  `toc` entries show them, and a `ref` without text to a numbered target
  shows "Section 1.2", "Figure 3" or "Table 2".
- Text writers: rst and myst write `toc` as their contents directive,
  markdown refuses it; markdown and myst keep a heading's number as an
  attribute, figure and table numbers are a loss in all three.
- grimoire numbers its SUMMARY outline, not headings; `doctree.number`
  gives the same numbers on five books but is no simplification there.
  cantrip numbers only slides.
- **Tests:** numbering with restarts and skipped levels; `toc` and `ref` in
  HTML, ANSI, text and PDF; HTML round trip of a numbered tree.

**Requires:** M31.1 (the new kinds), M31.8.

#### M31.26 - link and anchor checking

**Done.** A broken internal link or a duplicate `id` was found only by a
reader clicking it.

- `doctree.checkLinks(tree)` lists `LinkIssue{pointer, line, col, kind, id,
  what}`: `"missing"` (a `#id` link, `ref`, note reference or back link
  with no target), `"duplicate"` (a later node with an earlier node's
  `id`) and `"fragment"` (an `id` that is not a valid URL fragment).
  `what` is a code, never prose.
- `doctree.externalLinks(tree)` lists the link and image URLs that leave
  the document as `ExternalLink{pointer, line, col, kind, url}`; nothing is
  fetched.
- Positions from M31.4, so a tool reports `file:line:col`.
- grimoire's 262 docs pages check clean once grimoire's heading ids are set
  on the tree; grimoire switches when it can require 0.30.0.
- **Tests:** each issue kind; a clean corpus reports nothing.

**Requires:** M31.4, M31.25 (`ref`).

#### M31.27 - remove what 0.29.0 deprecated

**Done.** 0.29.0 deprecated these for removal in 0.30.0 (M30.28's
renames, M30.49, M30.53, the TLS option moves); L302 reports each use with
its replacement, and `jennifer fix` rewrites it.

| What | Removed | Use instead |
|---|---|---|
| `csv` | `parseWith`, `formatWith`, `formatSafeWith`, `readerWith`, `writerWith` | the `*Dialect` forms with `csv.dialect(delim)` |
| `dot` | `nodeWith`, `edgeWith` | `attributedNode`, `attributedEdge` |
| `ical` | `calendarWith` | the literal `ical.Calendar{prodid: ...}` |
| `imap` | `appendWith` | `appendFlagged` |
| `jsonrpc`, `mcp` | `clientWith`, `connectWith` | `client` / `connect` and `withHeader` |
| `mqtt` | `connectWith` | `connect` with `Options.will` / `Options.resumeSession` |
| `multipart` | `buildWith` | `buildBoundary` |
| `oauth` | `authorizeWith`, `exchangeCodeWith` | `authorizeParams`, `exchangeCodeRaw` |
| `soap` | `handleWith` | `handleUnderstood` |
| `webapi` | `failWith` | `failFields` |
| `websocket` | `connectOptions`; `Options.caCert`, `Options.skipVerify` | `connectWith`; `tlsOptions.caCert`, `tlsOptions.skipVerify` |
| `http` | `Options.allowCrossOriginRedirect` | `allowInsecureCrossOriginRedirect` |
| `channel` | `len` | `size` |
| call shapes (M30.53) | `net.readAll(conn, maxBytes)`, the level of `compress.pack` / `stream`, the quality of `images.encode`, the filter of `resize` / `fit`, `decimal.div` with a scale, `decimal.round` with a mode | `readAllWith`, `packWith` / `streamWith`, the `images` `*With` forms, `divRound` / `divRoundWith`, `roundWith` |

- **Removal:** the module functions and struct fields go; the builtins lose
  the deprecated arity, so the old shape is an arity error naming the
  replacement. The rules stay in the `jennifer fix` table
  (`internal/fix/rules.go`), which lint reads for both: a rule whose
  `removed` release is in `removedReleases` is L302 (the replacement and
  the release), any other L301. L113, L114, L109 and L110 leave a removed
  form to L302.
- **Callers first:** the workspace's callers were rewritten with `jennifer
  fix` (M31.12) and by hand: the academy talks `csv-sheets`, `email`,
  `imaging`, `numbers`, `queues` and `web-api` (rebased on 0.29.0), the
  skiffyard decks `genotf` and `javaser`, `deck-oauthext`'s docs and
  `scripts/conventions-survey.j`. The `release-0-26` talk keeps 0.26.0's
  API.
- **Docs:** the entries leave `JENNIFER.md`, `docs/libraries/*` and
  `docs/modules/*`; CHANGELOG lists every removal under "Breaking changes".
- **Tests:** each removed name and shape is an L302 finding with its
  replacement and a run-time error; the module tests of the replacements
  stay; `TestLibsigCoversInstalledBuiltins` passes with the shorter table.

**Requires:** M31.12 (callers rewritten with it).

#### M31.28 - `return f($v)` moves `$v`

**Done.** `$v = f($v, ...)` handed `$v` to `f` without a copy (MoveArg,
`markMoveArgs`), but `return f($v, ...)` copied it, although `$v` is dead
once the call starts. A mutate-and-return helper that tail-called another one
paid O(size of the value) per call: `processEmphasis` in `markdown_inline`
copied the scanner state on every delimiter run that way until M31.14
rewrote it as `$sc = retireFrom($sc, ...); return $sc;`.

- **The move:** `markMoveReturn` applies MoveArg's rule to `return f(...)`
  and `return lib.f(...)`: the first direct argument `$v` that is an owned
  local or a written (copied-in) parameter, named once in the returned
  value, outside a `try` body, binds by move. A builtin may change it in
  place (InPlaceArg), inside a `try` too. A deferred call took its
  arguments' values when it was scheduled, so it never sees the moved value.
- **Not moved:** a read-only parameter or `def` (borrowed, so the caller's
  value), a global, a for-each, catch or match binding, a second mention,
  a call inside a returned literal.
- **Survey:** over the workspace's `.j` files about 3,800 of 9,000
  `return f(...)` sites now move an argument (modules 982 of 2,078). The
  `$x = f($x); return $x;` pairs are as fast as before; the one in
  `markdown_inline` that existed only for this is `return retireFrom(...)`
  again.
- **Tests:** `TestReturnMoveArgAnalysis` (each case above);
  `TestReturnMoveChainDoesNotCopy`, 1,000 tail calls over a 10,000-element
  list (464 MiB before, under 40 now); `TestReturnMoveValueSemantics`: the
  caller's value, a throwing callee under the caller's `try`, a `try` around
  the return, a deferred call, an in-place builtin.

#### M31.29 - timing-dependent tests on a loaded runner

**Done.** Tests that passed locally failed on GitHub's runners: two cores,
`-covermode=atomic`, and the 386 job make every step slower and the
scheduling noisier. About 80 Go test files and 31 module tests slept, measured
elapsed time or compared durations.

- **Rule** (`docs/technical/testing.md`, "Timing"): a test waits for an event,
  never for time. A task, process or fake server kept alive blocks on a
  channel, a pipe or a cancel released at test end; "happens before" is a
  channel, a ready line, or a goroutine blocked in a named function
  (`testslow.AwaitParked`, `probe.parked` for Jennifer code); a deadline is a
  failure bound, never the thing checked.
- **`internal/testslow`:** `Scale` stretches an upper bound by
  `JENNIFER_TEST_SLOWDOWN` (a number >= 1; anything else fails); `Attempts`
  runs a statistical check (sampled shares, rates, spacing) up to three times
  and passes when one attempt is within bounds. The module tests' `timeBudget`
  reads the same variable, which replaces `JENNIFER_TEST_TIME_SCALE`.
- **CI:** `JENNIFER_TEST_SLOWDOWN=3` for the coverage job (test and release
  workflows) and the 386 job, `10` for the release workflow's QEMU rows.
- **Sweep:** 129 test files. Lower bounds stay exact and upper bounds scale;
  fake servers that stalled for seconds now hold the connection until the test
  ends; timeout tests also check the error kind is `"timeout"`; linearity
  checks compare two sizes (best of several runs) instead of an absolute time;
  sampling tests run a number of clock ticks instead of milliseconds. Sleeps
  that only split writes or can only hide a bug, never cause a false failure,
  are kept and noted.
- **Verified** under 16 busy loops on 8 cores (no `stress-ng` on the build
  host): `go test -race ./...` and `go test -cpu 1 ./...` once each, every
  module suite once; each changed package or suite also `-race -count=3` and
  `-cpu 1` on its own, and each module suite five times. Not the ten full runs
  the entry asked for: a loaded `-race` run of `cmd/jennifer` alone takes
  about an hour. That run found a data race in `TestLSPProtocolErrors` (the
  serve goroutine read a pipe variable the test reassigned; fixed), and the
  shipped module tests' wall-clock checks failing under `-race`, which runs
  the interpreter in the instrumented test binary: `TestShippedModuleOverlays`
  now multiplies the slowdown by a `raceScale` of 10.
- **Left:** the `regex` package's cap tests build cap-sized results and take
  about 12 s (several minutes under `-race` and load); a run time, not a timing
  check, and CI does not run it under `-race`.

#### M31.30 - parser foundation: end positions and error recovery

**Done.** `jennifer fix` (M31.12) moves arguments and needs where each
node ends; the language server (M31.22) needs ranges and every error of a
file being typed. The AST records only where a node starts, the lexer only
where a token starts, and the parser stops at the first error.

- **Token ends:** each token records where it ends (the position just past
  its last character, in the unit `Col` already counts), including multi-line
  strings.
- **Node ends:** every AST node answers `Start()` and `End()`, the range of
  its source text; a statement's end includes its `;`, a block's its `}`.
  `Start` is new because `Pos` points at the operator of a binary, index or
  call node, and error columns stay where they are.
- **Recovery:** `parser.ParseAll(source)` returns the program and every
  error. After an error inside a block it skips to the next `;` or the `}`
  closing the block, counting braces only (a `)` never closes a `{`, and
  counting parentheses made an unclosed `(` swallow the statements after
  it); at the top level to the next declaration (`func`, `def`, `use`,
  `import`, `include`, `export`), or back to one that starts a line inside
  the failed declaration (M31.22). The
  half-parsed statement is dropped; everything before and after is kept. At
  most 100 errors, then one "too many errors". A lexer error skips to the end
  of its line and lexing continues.
- **Unchanged:** `Parse` still returns the first error with the same message,
  so `run`, `test`, `ast`, `profile`, `debug` and `fix` refuse a broken file
  as before (`fmt` works on tokens and formats a file that does not parse).
  `jennifer lint` reports every parse error of a file instead of the first.
- **Tests:** the source text of each node kind's range, by a table over the
  grammar; recovery over a corpus of workspace files broken by truncation and
  by deleting one token (never a panic, at least one error, the declarations
  before the break kept); a fuzz target over `ParseAll`; `Parse`'s messages
  unchanged; parse time within 5% of today on the module sources.

**Requires:** none.

#### M31.31 - a re-entering `spawn` keeps parameter borrow elsewhere

**Done.** One `spawn` body that can run arbitrary code (a func-value call, a
callback builtin, `meta.callMain`) set `spawnReentry` on the host for the
whole run (`internal/interpreter/globalsafe.go`), and from then on no
method's read-only parameters were borrowed while the entry program held
mutable globals. The spawn need not run: grimoire imports a `pluginkit.work`
it never calls, and `markdown.parse` of a 250 KB chapter with footnotes
copied its `Notes` state 25,601 times (3.0 GiB).

- **Scope:** a module holds no mutable global, so a value its code holds
  aliases a host global only if it crossed the boundary by borrow or came
  back from a re-entering call. While the hazard holds (`reentryHazard`: a
  re-entering spawn and a mutable host global), `boundaryBorrowCtx` copies
  the arguments of a call into a module from another interpreter, and
  `mayCarryHostValue` copies a module call's argument built from anything
  but variables, literals and calls that cannot re-enter (a func-value call,
  a callback builtin, a `task` or `channel` result). Calls inside a module
  borrow as without the spawn. A host with no mutable global holds no
  hazard.
- **Unchanged:** the entry program's own methods keep the program-wide flag.
  Since `0cad2d52` a task spawned in a module may only read the live host
  globals (a write throws) and a host-spawned task works on its snapshot, so
  no task can write a global a borrow aliases; the flag stays as a margin
  rather than being removed with that argument.
- **Measured:** 150 KB of Markdown with 1,600 footnotes, importing a module
  with an unused re-entering spawn: 14.9 s before, 2.4 s now (2.6 s
  without the import).
- **Tests:** `TestUnusedReentrySpawnKeepsModuleBorrow` (400 read-only calls
  over a 20,000-element list allocate 375 MiB before, the same as without the
  import now); `TestReentryHazardScope` (the hazard, borrow inside the
  module, a copy at the boundary and of a func-value result, no hazard
  without a mutable host global).

#### M31.32 - the Markdown reader keeps tabs in code and raw HTML

**Done.** `markdown.parse` turned a tab into spaces wherever it stood in
a line's indentation, also where CommonMark keeps it literally. A code,
`$$` or HTML line now takes its text from the source line at the column block
structure consumed (`rawFrom`): a tab past it stays, a tab it splits leaves
its remaining columns as spaces.

| Input | Before | Now (CommonMark) |
|---|---|---|
| fenced code line `\tx` | `    x` | `\tx` |
| indented code line `    \tx` | `    x` | `\tx` |
| HTML block line `\tx` | `    x` | `\tx` |
| a list item's `  \tx` inside a fence, or `> \tx` | `  x` | `\tx` |
| `>\tx` inside a fence (the quote takes one column of the tab) | `  x` | `  x` |

- A list marker inside a quote counted its tab stops from the quote's
  content, not the line's start: `> -\t\tfoo` gave code `  foo`, now `foo`.
- `markdown.write` dropped its refusals of a tab indenting a code, TeX or HTML
  line (`mwLeadTab`); such text round-trips, in MyST too (except in a
  `{code-block}` directive, which refuses leading white space of any kind).
- **Tests:** the spec's tab examples (1-11), `testTabsStayInCodeAndHtml`, and
  `testWriteRoundTripsLeadingTabs` in `markdown_test.j` and `myst_test.j`.

**Requires:** M31.5.

## M32 - 0.31.0

Performance groundwork and the function model: map keys that allocate
nothing, an engine-neutral runtime (types and function values without the
AST), closures designed on that function reference, the HTTP serve loop in
Go, single-file executables on a runtime-only build (`jennifer-rt`),
optionally compressed with UPX, and the document speed-ups M31.10 measured
(M32.8 to M32.10). M32.2 moved to 0.29.0 as M30.48.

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

#### M32.8 - PDF text measurement without the repeated work

**Planned.** From M31.10's profile of `grimoire pdf` on the Jennifer manual
(35 s): text measurement is 19% of the build, and most of it repeats work.

| Cost | Share | Change |
|---|---|---|
| `isStandardFont`: up to 14 string comparisons, on every `measureEm` and at 8 other call sites | 6.3% self | a lookup in a constant set of the 14 names |
| `afmSum`: compares the font name again, then sums one table entry per byte in a `.j` loop | 8.3% self | pick the width table once per font; cache a word's width per font (body text repeats its words) in the layout's measuring state |
| `winAnsi`: encodes the string on every measurement | 2.5% self | encode once per word, together with its cached width |

- Nothing visible changes: the same widths, line breaks and bytes. The
  manual's PDF and `doctree_pdf_test.j`'s goldens are the oracle.
- The cache is bounded (a "limit" kind stays impossible to reach through
  it): per layout run, dropped when the run ends.
- **Measure:** `grimoire pdf` on the manual before and after, and
  `apps/grimoire/scripts/bench-md.j`'s PDF phases. Expected: 10 to 15% off
  the build.

#### M32.9 - `markdown.write` no slower than `markdown.parse`

**Planned.** M31.10 measured `markdown.write` at 185 µs per node with
`onLoss: "drop"`, against 77 µs for `markdown.parse` of the same text;
`rst.write` takes 153. On one chapter (`docs/modules/doctree.md`):

| Cost | Share of `write` | Change |
|---|---|---|
| `doctree.fitTo` (`reducedAt`, `fieldSet`): fitting the tree to the writer's caps | 38% | first a cheap pass over the kinds and fields the tree uses; fit only when it holds something the writer lacks |
| `mwText`: escapes text one character at a time, with a `match` per character | 32% | find the characters that may need a backslash with one regex pass and copy the runs between them whole; the context rules (`_` between alphanumerics, `=` pairs, a final `!`) apply only at those characters |
| `normalize` inside the write | 9% | once per write, not per subtree |

- `write` also reads its output back (`mwReread`) and compares, under
  `"drop"` too since 0.30.0: a full `parse` more, and one more write per
  loss under `"drop"`. That check stays; it gets cheaper with `parse`
  itself.
- `write` is quadratic in a paragraph's length: 400 repetitions of a prose
  sentence take 16 s. The linear-time test below covers it.
- MyST shares the writer; `rst.write` gets the same three changes where its
  code has the same shape.
- **Tests:** output byte-identical to today's over `TW_SAMPLES`, both writers'
  round-trip suites and the Jennifer book; a linear-time test (a paragraph of
  64 KiB with every escapable character) as for M31.14.
- **Measure:** the M31.10 phase benchmark: `write` at or under `parse`'s time
  per node.

#### M32.10 - `doctree.transform` for the kinds a caller names

**Planned.** `transform` rebuilds every node and calls the function on each:
27 µs per node on the Jennifer book (M31.10), 18 times a plain walk, of
which the call of an identity function is 30%. Most callers change one or two
kinds (demote headings, rewrite links, mark images decorative).

- **API:** `transformKinds(tree, fn, kinds as list of string)` calls `fn`
  only on nodes of those kinds. A subtree without one of them is kept as it
  is, not rebuilt: an index of the kinds below each node is not needed, as
  the walk returns the original child when nothing under it changed. An
  unknown kind name throws `"value"`; an empty list throws too (nothing to
  do is a caller's mistake).
- `transform` itself is unchanged; whether it becomes a thin call of the new
  walk with every kind is decided by the measurements.
- **Tests:** the same result as `transform` with a function that returns
  other kinds unchanged, over the reader corpora; the order `fn` sees nodes
  in (post-order) is kept; a function returning another kind is not called
  again on its result.
- **Measure:** demoting headings on the Jennifer book, `transform` against
  `transformKinds`: expected well under the 3.9 s of an identity
  `transform`.

A `transform` walked in Go (a builtin rebuilding any recursive struct) was
considered in M31.10 and left out: the callback still runs in `.j`, so it
would gain about three times, not the thirty a Go JSON codec would.

#### M32.11 - rst: what the reader misreads and the writer cannot write

**Planned.** `rst.write` promises that a tree `rst.parse` built writes back
as itself. A fuzz of 12,000 generated rst documents (53 fragments, nested in
lists, quotes and definitions) still has 2,777 refusals after the 0.30.0
writer fixes. None is a wrong write; each is a refusal, from one of these
causes.

| Cause | Example | Refusals | Kind |
|---|---|---|---|
| A literal block (`- a::`, `- ::`) or a directive (`- .. code:: py`, `- .. image::` with options) opened on a list item's first line is read as text plus a warning or error; docutils opens it there | `- a::\n\n      x\n` | ~1,450 | reader (as in 0.29.0) |
| No option-list form in the writer: the reader's option lists carry `class` on a codespan | `-a  all\n-b  bold\n` | ~540 | writer |
| No target before a block: `.. _t:` sets `id` on the next container, list, definition list, topic or code | `.. _t:\n\n- a\n` | ~460 | writer (needs the reader's id rules) |
| `.. class::` on a paragraph and other blocks | `.. class:: x\n\npara\n` | ~340 | writer |
| An indented `----` reads as an empty quote, or an empty body in a definition or list item | `term\n   ----\n` | ~330 | reader |
| A section title nested in a list item or definition: the underline is dropped, the paragraph wrapper kept | `- Title\n  =====\n` | ~170 | reader |
| `\` and a newline reads as an empty paragraph | `\\\n` | few | reader |
| A math block whose TeX holds a blank line and deeper indentation is split into a second, indented math node | `.. math::\n\n   x^2\n\n     y\n` | 5 | reader |

- **Reader:** a literal block or directive opens on a list item's first
  line, as in docutils (checked against `docutils` output for each form). A
  nested title is refused with an error, as docutils does, rather than half
  kept. An empty paragraph or quote is not emitted. Math keeps one node.
- **Writer:** option lists; `.. _name:` before any block whose `id` the
  reader would give it back (the same rules as the reader, shared, not
  repeated); `.. class::` where the reader takes it. Under `onLoss: "drop"`
  the output is read back too, as `markdown.write` and `myst.write` do since
  0.30.0: it must hold the tree written less what was left out, or the write
  is refused. Today a `"drop"` write is returned unchecked.
- **Tests:** each row as a fixture both ways; the fuzz (seeded, in the
  overlay) runs with no refusal outside what the capability table lists as
  not expressible in rst, under `"refuse"` and again under `"drop"`; a
  `"drop"` write whose reading differs from the fitted tree is refused (a
  test that passes today's writer an input it writes wrongly once dropped
  must fail on HEAD).
- **Measure:** the refusal count of the same 8 seeds of 1,500 inputs, from
  2,777 to the inexpressible ones only.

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
  "CLA vs. DCO"), and what loading a plugin (M30.16) asks of the plugin's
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
