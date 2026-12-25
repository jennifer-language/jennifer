# Jennifer - Roadmap

Where Jennifer is going: the planned releases up to 1.0.0, what 1.0.0
requires, and the work that follows it: governance and contribution policy
(M34) and the platforms (M35). What has shipped, up to 0.30.0 (M31), is in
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
| [M32](#m32---0310) | 0.31.0 | allocation-free map keys, types and function values without the AST, func literals, an optional options struct (one name per operation), struct field defaults, document speed-ups, `webapi.attach` and handlers as literals, Unicode normalization, multi-key `kv.update`, secret `.env` files, a calibrated benchmark suite, no shadowing without exception, listing environment variables, `orm` on MySQL as on PostgreSQL |
| [M33](#m33---0320) | 0.32.0 | generic functions and typed variadics, a SQL `kvstore` backend, in-memory `web` requests for tests, streaming and WebSocket in `web`, a `diff` module, `orm` locks / expressions / composite keys, auto-escaping `tengine`, `sql` pool options, single-file executables |
| [1.0.0](#requirements-for-100-stable) | 1.0.0 | the requirements for a stable release, the licence terms included |
| [M34](#m34---project-governance-licensing-and-contribution-policy-was-m33) | after 1.0.0, or before the first outside contribution | governance, CLA vs. DCO, contribution policy |
| [M35](#m35---multiplatform-promote-macos--windows-to-supported-was-m34) | after 1.0.0 | macOS and Windows promoted to supported platforms |

---

## M32 - 0.31.0

Performance groundwork and the function model: map keys that allocate
nothing, an engine-neutral runtime (types and function values without the
AST), closures designed on that function reference, the document speed-ups
M31.10 measured (M32.8 to M32.10), struct field defaults with one name per operation (M32.12, M32.13), JENNIFER.md's
API part generated (M32.14), L203 in included files (M32.15), `web`
routing without repeated work (M32.16) and the handler-taking modules moved
to func literals (M32.17 to M32.19). The options inconsistencies M32.12's
inventory found are M32.20. Moved from 0.32.0: Unicode normalization
(M32.21), a multi-key `kv.update` on func literals (M32.22) and secret
`.env` files in `dotenv` (M32.23). The benchmark moves to `bench/` with a
calibrated suite (M32.24), the parameter exception to no-shadowing is
deprecated (M32.25), and `serial` and `net` keep one name per operation
(M32.26). From user feedback: listing environment variables (M32.27), and
`orm` schemas that run on MySQL as on PostgreSQL (M32.28). It also adds nested
subcommands in `args` (M32.29), CSRF on upload forms in `web` (M32.30),
exact text columns and column changes in `orm` (M32.31, M32.32), and Gantt
charts in `plot` (M32.33). M32.2 moved to 0.29.0 as M30.48, M32.6 and
M32.7 to 0.32.0 as M33.22 and M33.23; M32.5, the HTTP serve
loop in Go, was measured and retired.

#### M32.1 - allocation-free map keys

**Done.** Moved from M30.24's notes. The map index was keyed by the encoded
key as a new Go string (`"s" + key`, `"i" + FormatInt`): one or two heap
allocations per read, write or `in` test, and every deep copy re-encoded all
keys. `MapIndex` (`runtime/mapindex.go`) now keeps one Go map per key kind,
`map[string]int` for strings, `map[uint64]int` for ints and the floats equal
to one, `map[MapKey]int` for the rest, so each uses Go's fast hashing path;
a single struct-keyed map was measured slower than the old strings for
string keys. A deep copy clones the source's index. Nothing changes for a
program.

| Measured (Go benchmarks, 1,000 entries) | Before | After |
|---|---|---|
| lookup, string key | 69.8 ns, 1 allocation | 48.3 ns, 0 |
| lookup, int key | 74.6 ns, 2 allocations | 37.5 ns, 0 |
| deep copy | 107 µs, 1,008 allocations | 38 µs, 9 |

In a program (200,000 keys, median of five runs), writing and reading int
keys takes 16% less time and copying a map a fifth of it; string keys are
unchanged within noise, as building the key string dominates.

#### M32.3 - types and function values without the AST

**Done.** Moved from M30.24's notes; groundwork for any second engine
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

| Done | |
|---|---|
| `internal/types` | `Type`, `TypeKind`, `FuncSig`, the constructors, and `Field` (a library struct's field, which replaced `parser.StructField` in the libraries); the parser keeps the old names as aliases for its own code |
| Callers | 127 files moved from `parser.X` to `types.X`; no library imports the parser outside its tests |
| `runtime.Func` | the function a func value holds: name, parameter and result types, `ReturnsOwned`; `*parser.MethodDef` implements it, `MethodParams` returns types, `LiteralIdentity` takes the literal's memo slot |
| Result | `internal/runtime` imports no project package but `internal/types`, its tests included |

#### M32.4 - anonymous functions with value capture (was DRAFT#28)

**Done.** Captured bindings are read-only in the literal's body: assigning
one is a load error, so every call starts from the same snapshot and the
copies are bound without a copy per call. The follow-on work in the
modules that take handlers is M32.17 (`webapi`), M32.18 (`web`) and M32.19
(`args.dispatch`). A `func` literal in expression position,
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
- **Before 1.0 because of the APIs:** without closures, a handler for `web`,
  `args.dispatch` or `webapi` is a top-level function, and any state it needs
  goes through a top-level variable; `webapi.install` takes an entry-program
  shim for that reason. Changing those APIs after 1.0 would break them; with
  closures in 0.31.0 it happens before the freeze (M32.17 to M32.19).

- **Form:** `func(params) [as T] { body }`, a named declaration without the
  name. Parameter types are required; the return type is optional and
  checked at each `return` as for named functions (M30.21):
  `lists.map($xs, func(n as int) as int { return $n * $factor; })`.
- **What is captured:** the enclosing function's locals and parameters the
  body reads, deep-copied when the literal is evaluated. Globals are read
  live, from the task the closure runs in, as any named function reads them;
  called inside a `spawn`, a closure sees that task's copy. `spawn` copies
  globals as well because its body runs in parallel with the program; a
  closure runs in its caller's task.
- **The body:** `return` returns from the closure; `defer` and `errdefer` are
  scoped to its body; `spawn` behaves as anywhere else; `break` and
  `continue` do not cross it.

**Requires:** M32.3.

#### M32.5 - the HTTP serve loop in Go (was DRAFT#25)

**Retired.** The entry was to move `web`'s accept loop and a bounded worker
pool into an `httpd` primitive, measured first and closed if the loop is not
a measurable share. It is not, for an application:

| Server (`ab`, 8 cores) | Requests/s, 1 / 10 clients | Accept loop's share of statement time |
|---|---|---|
| `web` hello world | 2,003 / 9,043 | 22% |
| `apps/registry`, `/deck` lookups | 885 / 4,037 | 3% |

Routing in `web.j` took 58% of the hello world's statement time and 22% of
the registry's; M32.16 takes that up.

#### M32.8 - PDF text measurement without the repeated work

**Done.** From M31.10's profile of `grimoire pdf` on the Jennifer manual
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

| Done | Measured |
|---|---|
| `isStandardFont`: `maps.has` on `STANDARD_FONTS`, a constant set of the 14 names | 0.59 s to 0.19 s in a profile of `docs/modules` |
| `afmSum` / `afmCum`: one `for (def b in $raw)` per font instead of an indexed `while`, the table read in place | the sum loop 1.26 s to 0.85 s, same profile |
| `measureWords`: each font and text measured once per paragraph | 17% of the words are repeats in a paragraph of the manual |

The width cache stays per paragraph: the layout threads no state that a
whole-run cache could live in. On the whole manual (245 files, 1,777 pages)
`bench-md.j`'s layout phase went from 27.4 s to 24.7 s (median of three,
alternating runs), 10%; the PDF is byte-identical. The profile overstated the
share of measurement, so the build as a whole gains about 4%.

#### M32.9 - `markdown.write` no slower than `markdown.parse`

**Done.** M31.10 measured `markdown.write` at 185 µs per node with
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

Done in the writer and in `fitTo`; the output is byte-identical over
`TW_SAMPLES` (markdown, MyST and rst, every option set) and over the book's
246 files. The quadratic cost was not the escaping: `mwInline` took the whole
run and an index, and as it reaches the caller's hook a list passed to it is
copied at every call (2.5 GiB for a paragraph of 200 sentences). It now takes
the node, the text before it and whether it ends the run.

- `mwText` finds the characters that may need a backslash with one
  `regex.findAll` and copies the runs between whole; the wrap markers are two
  `regex.replace` passes. Text is split at a real U+E000 and into chunks of
  32,768 characters (under the match cap of `regex.findAll` on
  `jennifer-tiny`), each written with its neighbours. `mwEdgeOf` escapes
  a text's first two characters, not all.
- `fitTo` first walks the tree against the table (`fitsWhole`, no node
  built); a tree the target writes whole is only normalized, under either
  `onLoss`. `rst.write` gets this too.
- `normalize` already ran once per write (in `fitTo`) and once on the text
  read back; that stays.

On the book (246 files, 221,596 nodes, `onLoss: "drop"`): `markdown.write`
265 to 174 µs per node, `myst.write` 272 to 210, against 77 µs for
`markdown.parse`. A paragraph of 800 runs (64 KiB) writes in 2.7 s, 48 s
before. `write` stays above `parse`: the read-back check is a whole `parse`
of the output, 42% of the write; the writer itself is 27%, `fitTo` 15%, the
comparison and its `normalize` 11%.

`rst.write`, after M32.11: `rwText` is two `regex.replace` passes for the
wrap markers and one for the escapes, tested equal to the old character walk;
`rwEdgeOf` writes a text's first character only. Its inline walk already took
a node, so it had no quadratic copy. A paragraph of 400 sentences writes in
about 300 to 390 ms, 500 before.

#### M32.10 - `doctree.transform` for the kinds a caller names

**Done.** `transform` rebuilds every node and calls the function on each:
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

Done as two walks. A walk passing a node to a function that calls a function
value copies the node at every call (the interpreter cannot borrow it, as the
function value may come from the host), so one recursive walk calling `fn`
copied 560 MiB on the book and gained nothing. `kindHits` finds the nodes of the
kinds with no function-value call, so the tree is borrowed, and records the
paths to them; `applyKinds` then rebuilds only those paths, calling `fn` in
post-order. Demoting the book's headings (245 files) takes 1.5 to 1.8 s with
`transformKinds`, against 4.5 to 5.7 s with `transform` and 4.1 to 4.5 s for an
identity `transform`, with the same result. `transform` itself is unchanged.

A `transform` walked in Go (a builtin rebuilding any recursive struct) was
considered in M31.10 and left out: the callback still runs in `.j`, so it
would gain about three times, not the thirty a Go JSON codec would.

#### M32.11 - rst: what the reader misreads and the writer cannot write

**Done.** `rst.write` promises that a tree `rst.parse` built writes back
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
- **Reference:** each reader row is checked against docutils' output for
  the same input; the expected trees are recorded as fixtures in the
  overlay, so the suite needs no Python.
- **Tests:** each row as a fixture both ways; the fuzz (seeded, in the
  overlay) runs with no refusal outside what the capability table lists as
  not expressible in rst, under `"refuse"` and again under `"drop"`; a
  `"drop"` write whose reading differs from the fitted tree is refused (a
  test that passes today's writer an input it writes wrongly once dropped
  must fail on HEAD).
- **Measure:** the refusal count of the same 8 seeds of 1,500 inputs, from
  2,777 to the inexpressible ones only.

Done with each reader row checked against docutils 0.23.1, its trees recorded
in `rst_test.j`. A list item with text after its marker now takes docutils'
known indent (`itemBlock`): the reader dedented the lines after it by their
least indent, which is what turned `- a::` and `- .. code::` into text. A
nested title or transition is an error and leaves nothing; a paragraph or
quote of nothing is left out. Two rows differ from the entry: docutils splits
a math directive at blank lines as the reader did, so the writer writes a run
of `math` nodes as one directive instead; docutils keeps an empty paragraph
and quote, which this tree has no use for. The fuzz found three more
misreads: a bullet or other body start was read as a definition list's next
term, a substitution definition or diagnostic in a list item kept the item
loose, and notes nested on one line shared a number.

The writer writes option lists, `.. _id:` before a block whose `id`
`targetId` gives back (the reader's rule, one function for both), `.. class::`
for the classes a block's own markup does not write, a code directive's
`:class:`, an empty definition as `..` and a paragraph's edge spaces escaped,
and refuses an empty block. Under `"drop"` a loss is thrown, taken out of the
tree and the tree written again, as in markdown's writer, so the output is
read back under either `onLoss`.

The fuzz that counted 2,777 was not in the repository; it is rewritten in
`rst_test.j` to the entry (53 fragments, nested up to three deep in bullet and
enumerated items, quotes and definitions; `RST_FUZZ` sets the inputs per seed,
40 in the suite). On its 8 seeds of 1,500 inputs the 0.30.0 writer refuses
5,293 under `"refuse"`, and now none under either `onLoss` on those seeds.
That is the claim: every tree from this fuzz writes back; a tree outside it
that rst cannot write is refused (named, or as output that does not read
back), never written wrong. A later validation with another generator (3
seeds of 300) left 8 refusals of 900 under `"refuse"` (0.30.0: 140) and 5
under `"drop"` (63), none a wrong write: a lone paragraph in a list item
after an anonymous target, a section title with spaces at its ends, a
footnote's `backref`, a standalone link rst's link form does not hold.

#### M32.12 - struct field defaults (was DRAFT#34)

**Done.** A Go library declares a default in `types.Field.Default`
(Jennifer source), a module with `init`; the adoption scope below lists which
fields took one (18 library fields in 10 libraries; about 40 module fields in
21 modules, plus the fields `plot`, `barcode`, `password` and `amqp`
constructors set).
A struct literal names every field, except a literal of a
library or bundled-module struct, which may leave any out (zero value). Two
places pay for the rule: an options struct, whose caller cannot write only
the options it changes, and a deck, where every field added to an exported
struct breaks each consumer's literal at load. A field may now declare its
default, and the zero-means-default convention gets a way out:

| Today | With a declared default |
|---|---|
| `csv.Dialect{}` has `delimiter: ""`, so it cannot stand for `,` and `"` | `delimiter as string init ","`, `quote as string init "\""` |
| `0` must mean "the default", so a real zero (no compression, depth 0) cannot be asked for | `level as int init 6`; an explicit `0` is 0 |
| the default lives in the function body and is repeated in the docs | on the type, where docs, hover and `symbols.json` show it |
| an enum option defaults to its first variant | `mode as Mode init Mode.Fast` |

- **Optional, per field.** A field without `init` keeps its zero value
  (`false`, `""`, empty, the first variant, a null `func`), which is the
  right default for most fields; nothing forces a default.
- **The literal rule follows it.** A literal of a user or deck struct may
  leave out a field that has a default; a field without one must still be
  named, so a forgotten field stays a load-time error. Library and
  bundled-module structs keep their exemption.
- **One value for "made without the field".** `def x as T;`, a literal that
  leaves the field out and an omitted options argument (M32.13) all fill it
  with the declared default, else the zero value.
- **Enum variants too.** A variant's payload fields declare defaults the
  same way, `def enum Shape { Circle { r as float init 1.0 }, ... }`: a
  variant literal may leave a defaulted field out, and `def s as Shape;`
  fills the first variant's defaults.
- **Constant defaults.** `init` takes a literal, a `def const`, an enum
  variant or a struct literal of those; no calls, so a default is fixed at
  load and the same in every module that builds the value.
- **Deck upgrades.** An exported field added with a default no longer
  breaks consumers' literals, so it can ship in a minor release.
- **Built-in libraries too.** A struct a Go library registers
  (`json.DecodeOptions`, `net.TLSOptions`) declares its defaults the same
  way, so every options struct behaves alike and `jennifer doc --json` shows
  them; the Go code reads the filled-in value instead of resolving a zero.
- **Bundled modules adopt it** where a zero means "default" today, starting
  with `csv.Dialect` (which M32.13 needs). Turning such a field into a
  declared default makes an explicit `0` mean 0: a breaking change per
  field, listed in CHANGELOG.
- **Adoption scope (decided 2026-12-15, from an inventory of 58 library and
  226 module fields):** declared defaults go on fields whose zero throws today
  (a `T{}` literal fails; only a constructor such as `plot.defaults()` sets
  them) and on settings whose zero stands for a value (`heap.Options.order ""`
  = `"min"`, `serial.Options.baud 0` = 9600); an explicit zero of such a
  setting is then an invalid value, and an unknown value that today falls
  back silently (`log.Logger.level`, `ratelimit` `algorithm`) throws.
  **Caps keep `0` = the default** (sizes, depths, counts, timeouts: about 56
  fields): modules pass a caller's 0 down to the builtins (`http` to `net`),
  and a literal 0 cap would refuse everything. Fields whose zero means
  "omitted" or "off" (`CookieOptions.domain`) need nothing. The
  inconsistencies the inventory found are M32.20.
- **Weighed and not chosen:** keeping the rule with a `defaults()` function
  and field assignments (the literal that reads best stays refused);
  extending the exemption to structs under `vendor/` (fixes the upgrade
  break, not the options idiom); an update literal
  (`SortOptions{...defaults(), reverse: true}`), which may still come later
  and composes with defaults.
- **Spelling:** `level as int init 6`, the keyword `def` uses for an
  initial value; `jennifer fmt` keeps `init` on the field's line.
- **Lint:** `L113` reports a missing field only when it has no default
  ("missing field `x` (it has no default)"). A default equal to the zero
  value (`init 0`, `init ""`) is not redundant: it makes the field optional
  in a literal, so no check flags it (an `L206` that did was removed).
- **Docs:** the `@field` tag stays plain; the doc generator, hover and
  `symbols.json` (a `default` member per field) show the declared default.
  `design-decisions.md`'s section is now "Struct field defaults and the
  literal rule".

- **Tests:** a literal leaving out a defaulted field, refused leaving out
  one without; `def x as T;` and the omitted argument equal to the literal;
  a non-constant default refused at load; an enum and a nested struct
  default; a deck fixture adding a defaulted field loads its consumer's old
  literal.

**Requires:** none. Lands with M32.13.

#### M32.13 - one name per operation: an optional trailing options struct (was DRAFT#36)

**Done.** 37 builtins and 38 module functions merged, the csv `*Dialect`
and oauth `*Tls` families included; each `xWith` is an alias with an L301
rule, removed in 0.32.0. Left apart: `serial.openWith` (its options replace
`baud`, not extend `open`) and `net.startTLSWith` (`startTLS` already has an
optional `net.TLSOptions` slot, and a slot takes one struct type). The
0.30.0 call-shape rules that share an argument count with the new form
(`images.resize(img, w, h, filter)`) match only when the last argument is
certainly not the options struct. `csv.Dialect` and `doctree.PdfOptions`
gained field defaults so `Opts{}` means the default. `httpd.listen(addr)`
now runs the buffer-budget check `listenWith` ran, so it is
`listen(addr, httpd.Options{})` too.

The convention (stance 8) gives every tunable operation two
names, `x(a)` and `xWith(a, Options)`, `x` being `xWith` with zero options:
about 40 pairs in the built-in libraries and 45 in the bundled modules. That
is two spellings of one call, which stance 1 rules out. Dropping `x` and
always passing the struct was weighed and not chosen: the plain forms carry
nearly every call (`json.decode` 1,539 sites against 6 for `decodeWith`,
`httpd.listen` 167 against 8, workspace count of 2026-12-06), and changing
`x`'s arity in place cannot be deprecated gradually.

**The design:** one name, the options struct as an optional last argument.
`json.decode($s)` is unchanged, `json.decodeWith($s, o)` becomes
`json.decode($s, o)`, and the `xWith` names are deprecated, then removed.

- **A language rule.** A function, built-in or user (so modules and decks
  follow it), may declare its last parameter optional when its type is a
  struct: `func decode(text as string, opts? as DecodeOptions)`. The marker
  is on the parameter, which is what is optional; the value is never null
  or absent, so the type is unchanged (`T?` would read as "nullable"). Only
  one, only last, only a struct: no optional scalars, which M30.53 removed.
- **What the function sees.** Left out, the parameter is the struct as
  M32.12 makes it without fields: declared defaults, else zero values. The
  function cannot tell an omitted argument from an explicit `Options{}`, so
  every options struct must mean "the default" by what it holds when made
  without fields.
- **Call checking stays strict.** Arity is n or n + 1; the extra argument
  must be that struct type. Lint `L109` and `libsig` learn the slot
  (`libsig` already marks it, `net.connectTLS(string, net.TLSOptions?)`);
  `meta.call` passes it like any argument.
- **Function types** have no parameter names, so the slot is marked on its
  type there: `func(string, json.DecodeOptions?) as json.Value`, the form
  `libsig` and hover already show. A function value bound to a type with the
  slot must declare it itself: `json.decode` fits, a closure
  `func(s as string) as json.Value { ... }` is refused where it is bound,
  since a call through the binding may pass the options and they would have
  nowhere to go. A function with the slot also fits the plain shape
  `func(string) as json.Value`. The function reference of M32.3 and the
  closures of M32.4 carry the slot.
- **Docblocks** mirror the declaration, `@param opts? {DecodeOptions}`, and
  lint checks the tag and the declaration agree.
- **Migration.** Each `x` gains the optional parameter; `xWith` stays one
  release as an `@deprecated` alias (L301) and is removed in 0.32.0.
  `jennifer fix` (M31.12) rewrites `xWith(` to `x(`. Docs list one row per
  operation, and the conventions survey checks no pair is left.
- **Other families with the same shape:** `csv.parseDialect`,
  `formatDialect`, `formatSafeDialect`, `readerDialect`, `writerDialect`
  become `csv.parse(text, d)`, `format(rows, d)`, ... once `csv.Dialect`
  has declared defaults (M32.12); `oauth.discoverTls` and
  `discoverMetadataTls` become `oauth.discover(issuer, tls)` and
  `discoverMetadata(...)`.
- **What stays apart:** variants that take other data keep their names:
  `lists.sortWith` (a comparator), the 0.29.0 renames that take a map, list
  or string (`dot.attributedNode` / `attributedEdge`,
  `oauth.authorizeParams`, `imap.appendFlagged`, `multipart.buildBoundary`,
  `soap.handleUnderstood`, `webapi.failFields`), and those that do
  something else (`oauth.exchangeCodeRaw`, `rst.parseChecked`,
  `amqp.publishMandatory`). `strings.startsWith` / `endsWith` are not this
  pattern.
- **Decks follow** once they require 0.31.0; `jennifer fix` migrates their
  pairs as it does the modules' (`@deckyard/oauthext.microsoftWith`, 0.6.0,
  becomes `microsoft(..., opts)`).
- **One optional parameter, the last.** With two, a call would have to
  bind by type (ambiguous for two slots of one type) or left to right (the
  first written out to reach the second); a second struct belongs in the
  first or among the required parameters. Several trailing optionals can be
  allowed later without breaking a caller; the reverse could not.

- **Tests:** a call with and without the argument; n + 2 arguments and a
  non-struct last argument refused at load and by L109; an omitted argument
  equal to `Options{}`; `meta.call` with both arities; a function value of
  each shape; the alias and its L301 finding; `jennifer fix` on each pair.

**Requires:** M32.12, M31.12. Design together with M32.3 and M32.4.

#### M32.14 - JENNIFER.md: a generated API index and `jennifer doc <name>`

**Done.** JENNIFER.md, the language reference every deck carries, is
about 94 KB: 32 KB of hand-written language reference and 61 KB of
hand-curated library and module lists. The lists are where it grows and is
cut back, and where it goes stale, since every new function is added by hand
and a removed one lingers until someone notices. Generating them whole does
not fit: the 2,140 current functions' signatures alone are about 119 KB in
the symbol index (M31.21), with their summaries about 310 KB.

- **Language part stays hand-written:** rules, types, control flow, imports,
  concurrency, the common mistakes.
- **A generated API index** replaces the curated lists, built from
  `symbols.json` at build time: per library and per module one line of its
  function, struct and constant names, plus a short curated note where a
  library has a trap or convention to state (the `[full]` default-binary-only
  marker, its error kinds). The note lives with the code so it cannot drift
  from it: a `-- note: ...` line in `internal/libsig/<lib>.go` for a
  library, a `@note` tag in the file docblock for a module. Target:
  JENNIFER.md about 70 KB (from 97 KB); one Read page (about 53 KB at this
  file's density) would need the hand-written language part cut too, which
  was decided against.
- **The hand-written part** is a template under `docs/jennifer-md/` with an
  include marker where the generated index goes.
- **`jennifer doc <name>`** prints from the running interpreter's own index:
  `jennifer doc strings.split` the signatures, summary, parameters, errors and
  examples of one symbol; `jennifer doc csv` a library or module's surface,
  one line per symbol; `jennifer doc --json` stays. A name matches exactly,
  else by a unique prefix; otherwise the command lists the candidates and
  exits 1. An agent writing deck code
  looks a call up on demand, always matching the installed version. In the
  default binary and `jennifer-tiny-dev`, stubbed in `jennifer-tiny` as `lint`
  is.
- **Generated with the release:** `make` writes JENNIFER.md from the
  hand-written part and the index, as it writes `symbols.json`, so the
  release artifacts, the `.deb` and the images ship the matching file; CI
  fails when the committed JENNIFER.md differs from a fresh build.
- **Deck copies** keep the sync procedure; the file only gets smaller.

Settled: the index line format is one Markdown list item per library or
module, `- **`name`** `[full]` - functions; structs: ...; enums: ...;
types: ...; constants: .... note`, names only (`jennifer doc` gives the
signatures), wrapped at 80 columns, libraries then modules, sorted. Current
symbols only: deprecated and removed names are left out (lint reports their
use). `jennifer doc <name>` reads the `symbols.json` installed with the
binary (`--index FILE` for another); builtins fall back to the live table
when there is none, module symbols need it. Measured before the work: the
language part is 33.5 KB and a names-only index of the 120 libraries and
modules 25 KB, so about 64 KB with short notes. Built: JENNIFER.md is 70 KB (from 97 KB),
two Read pages, with notes on 30 of 48 libraries and 48 of 72 modules; the
`[full]` marker is declared by `-- full` in libsig for the eight wholly
stubbed libraries (a test checks each has a TinyGo-only file) and computed
for modules from their capability pragma, imports included. CI and the
release fail on a stale file; the Docker image and the git package generate
it, the others ship the committed one.

- **Tests:** the generated index covers every current export and no removed
  one; `jennifer doc` for a builtin, a module function, a struct, a constant,
  a library and an unknown name (non-zero exit, candidates listed); the CI
  freshness check fails on a stale file.

**Requires:** M31.21.

#### M32.15 - L203 in included files

**Done.** L203 (line-too-long) read the raw text of the file `jennifer lint`
is given and nothing else (`checkCtx.source`). Every other check sees
the statements an `include` splices in, but not their lines. A topics deck's
gate lints `src/<deck>.j`, which includes `src/topics/*.j`, so a long line in
a topic file passes it; it shows only when the topic file is linted alone,
where the fragment brings false findings of its own.

| Part | Change |
|---|---|
| Source | `jennifer lint` already reads each included file once, for its `# lint-disable` directives; the same texts go to the check (`Config.Included`, keyed by file tag) |
| L203 | runs over the primary file and every included one, reporting under that file's path and line |
| Repeats | a file included more than once, or by several files in one `jennifer lint` run, is reported once |
| Overlay | a `MODULE_test.j` run drops findings in `MODULE.j`'s includes, as it drops the module's own |
| Suppression | unchanged: the directives are read off the spliced token stream, which carries each comment's file |
| Docs | `cli_lint.md` row for L203; the orphaned `checkLineTooLong` doc comment in `internal/lint/checks.go` moves back above the function |

Decks with topic files see these findings for the first time; the deck gates
are run once against the change and their long lines wrapped before the
release.

- **Tests:** a long line in an included file is reported at its own path and
  line; a `# lint-disable: L203` in that file silences it; a file included
  twice reports once; an exempt comment line (a table row, an overlong URL)
  stays exempt there; a test overlay reports nothing for the module's
  includes.

#### M32.16 - `web` routing without the repeated work

**Done.** M32.5's measurement found routing, not the accept loop, the
largest share of a `web` request: 58% of a hello world's statement time, 22%
of `apps/registry`'s `/deck` lookups (`jennifer profile`).

| Cost | Change |
|---|---|
| The root route `/` has no segments, and `matchPattern` takes empty `segs` for "not split yet", so it splits the pattern again on every request | a pattern of one character (`/`) is not split again; a hand-built `Route` with empty `segs` and a longer pattern still is |
| `matchRoute` collapses `//` runs with `regex.replace` on every request | only when the path holds `//`; a request from `handleOne` never does (it answers 400) |
| `splitPath` filters the empty pieces of `strings.split` with an `if` per segment | `pathSegments`: after the collapse only the first and the last piece can be empty, so they are dropped and the rest kept as split |

- Nothing visible changes: the same matches, parameters, 404 / 405 and 400
  answers; `web_test.j` and `webapi_test.j` are the oracle.
- **Measure:** the hello world and the registry's `/deck` with `ab`
  (requests per second, p50 / p99) and `jennifer profile`, before and after.

Measured with `jennifer profile` under the same `ab` load: routing's own
statement time in the hello world went from 2.98 s to 1.67 s per 20,000
requests (`splitPath` 1.16 s to none), the hello world's total from 6.23 s to
4.74 s (-24%), and the registry's `/deck` total from 18.4 s to 15.0 s (-18%).
Requests per second on the 8-core VM moved within their run-to-run noise.

#### M32.17 - `webapi.install` without the guard shim

**Done.** `webapi.attach(app, a)` registers every route with a func literal
that holds the `Api` as built when `attach` runs and dispatches the route's
handler itself; `install(a, app, guard)` stays, unchanged, as a deprecated
wrapper (L301) until 0.32.0, and `jennifer fix` rewrites it to `attach`,
dropping the guard argument (the guard function is left unused), only where
the two provably behave alike: nothing assigns the `Api` variable after the
call, the guard only returns `webapi.guard($api, $ctx)`, and the arguments
swap safely; any other call is listed (`cli_fix.md`).

| Before | Now |
|---|---|
| `$app = webapi.install($api, $app, apiGuard);` plus the shim | `$app = webapi.attach($app, $api);` |
| the guard reads `$api` live, so the `Api` is whatever the top-level variable holds at the request | the guard holds the `Api` as built when `attach` ran |
| the module header says "no closures yet" | the header and docs show the two-argument call |

- **Name and order:** a new name rather than an arity change in place, as
  M32.13 handled its renames; the app comes first, as in every `web` call
  (`jennifer fix` swaps the arguments).
- **`markInstalled`:** only `install` adds it; `attach`'s literal tells the
  guard to dispatch directly, and `guard` wired by hand still only checks.
- **Tests:** `TestWebapiRoundTrip` runs with both wirings, and with `attach`
  an authenticator swapped in afterwards is not seen; a `jennifer fix`
  fixture; the fix rule table checks `attach` and `install`'s parameters and
  deprecation.
- **Callers:** the `webapi` demo and docs use `attach`;
  `website/content/examples/08-webapi.j` keeps `install` until the site
  runs 0.31.0.

**Requires:** M32.4.

#### M32.18 - `web`: handlers as func literals

**Done.** `web` already took handlers as `func` values, so no signature
changed. What changed is how a handler gets its configuration: a top-level
`def` it reads (and may not write, from a worker task), or now a value it
captures.

```jennifer
func listing(db as flatdb.DB, path as string) as func(web.Context) {
    return func(ctx as web.Context) {
        web.sendJson($ctx, 200, flatdb.get($db, $path));
    };
}
$app = web.get($app, "/decks", listing($store, "/decks"));
```

- **Checked on `web`'s worker tasks:** a literal serves what it captured; a
  global the main program changes after registration is read live;
  assigning one throws `"runtime"` (a 500, reported to `web.onError`);
  `web.before` middleware, `web.notFound` and `web.onError` take literals.
- **Cost:** a captured value is copied once, when the literal is evaluated at
  route registration, not per request; a `json.Value` or other opaque value
  is shared. The M32.16 hello world served by a factory's literal and by a
  top-level function runs at the same rate under `ab` (20,000 requests, 8
  concurrent: 8,300 to 8,700 per second either way, the same p50 and p99).
- **Docs:** `docs/modules/web.md`, "Handlers" and "Sharing a large parsed
  document", show the factory form beside the top-level function; the module
  header names func literals.
- **Tests:** `web_test.j` registers a route, a middleware and the not-found
  handler as literals and runs the matched one; `TestWebLiteralHandlers`
  serves them over a real server with the checks above.

**Requires:** M32.4.

#### M32.19 - `args.dispatch`: handlers as func literals

**Done.** As M32.18 for `args`: `dispatch(r, handlers)` already took a map
of `func` values, so the API stays. A handler that needs a setting the
program computed before dispatch (a parsed option, a config file, an opened
store) captures it instead of reading a top-level variable.

- **Docs:** `docs/modules/args.md` shows a handler map of literals beside the
  named-function one, and that a top-level literal's parameter cannot reuse
  a global's name (`func(cmd as args.Result)` beside `def r as
  args.Result`); the `dispatch` docblock names literals.
- **Tests:** `args_test.j` dispatches to literals that read their captures
  and return exit codes; the docs example runs across the module boundary.

**Requires:** M32.4.


#### M32.20 - options: the inconsistencies M32.12's inventory found

**Done.** M32.12's inventory of the options structs found fields that
mean different things for the same value, or accept what they should refuse:

| Finding | Where |
|---|---|
| `maxBytes` 0 is 64 MiB in a literal, 16 MiB through `connect` / `withMaxBytes(0)` | `soap.Client` |
| `onLoss ""` is "drop" in HTML / PDF options, "refuse" in text, markdown, myst and rst options | `doctree`, `markdown`, `myst`, `rst` |
| a timeout of 0 is the default in `Options` structs, "no deadline" in `Session` / `Conn` / `Client` structs | memcache, redis, ldap, websocket, snmp, kvstore, s3 |
| a negative value is taken as zero | imap `largerThan` / `smallerThan`, redis `db`, memcache `timeoutMs`, mcp `stdioTimeoutMs`, web `maxAge` / `allocBudget`, webapi `rateLimit`, `PdfOptions.imageDpi` |
| `math.MAX_INT` lifts a cap in `net`, `archive`, `compress`, `images`, `sql`, `http`; throws in the decode caps, `protobuf` and the `httpd` timeouts; has no case in `zmq` | the caps |

- **Decided per row:**
  - `soap`: `maxBytes` 0 is resolved to soap's 16 MiB where the call is made,
    so a literal and `withMaxBytes(0)` agree.
  - `onLoss`: settled by M32.12's declared defaults ("drop" for HTML / PDF,
    "refuse" for the text writers); `""` is refused everywhere, as the
    suites already test.
  - Handle timeouts: a `Session` / `Conn` / `Client` `timeoutMs` reads as its
    `Options` does (0 the default, `math.MAX_INT` none, negative throws);
    each module turns it into net's "0 = none" in one private helper at the
    net call. Breaking where a caller set 0 for "no deadline": `resque`'s
    blocking reserve and `@deckyard/discord`'s gateway reader now set
    `math.MAX_INT`, which 0.30.0 also reads as none.
  - Negatives: every listed field throws the module's kind; `imageDpi`, a
    setting with a declared default, refuses 0 too. `web`'s cookie `maxAge`
    keeps a negative (RFC 6265: expire now); the CORS `maxAge` does not.
  - `MAX_INT`: the decode and `protobuf` caps follow the written rule (they
    only lower); `zmq` gained it; `httpd`'s server timeouts refuse it by name,
    a recorded exception (design-decisions.md, "Server timeouts are always
    bounded"). conventions.md states the handle rule.
- **Tests:** each row's fixed case.

**Requires:** M32.12.
#### M32.21 - `strings.normalize`: Unicode normalization forms

**Done.** A precomposed `é` (U+00E9) and `e` + U+0301 are two different
strings to `==`, map keys and `strings.indexOf`, though they look the same.
An app that uses text as an identifier (a page or file name, a user name, a
tag) cannot make the two one without normalizing, and Jennifer has no way to:
`strings.fold` drops diacritics (combining marks included) for comparison, a
different and lossy operation, and
`strings.graphemes` splits without normalizing. Such an app can only refuse
every combining mark.

- **`strings.normalize(form, s) -> string`**, the form first as an
  algorithm name is (conventions.md, "Argument order"): `"nfc"`, `"nfd"`,
  `"nfkc"`, `"nfkd"`; an unknown form throws `"runtime"` listing the four,
  as a misused built-in does. **`strings.isNormalized(form, s) -> bool`**
  checks without building a copy.
- **Implementation:** `golang.org/x/text/unicode/norm`, already in `go.mod`
  as an indirect dependency, at the same Unicode version as the rest of the
  interpreter (`regex`'s `\p{...}`, `graphemes`), stated in the docs.
- **`jennifer-tiny`:** the default binary already links
  `golang.org/x/text/unicode/norm` (through the PostgreSQL driver), so only
  `jennifer-tiny` grows; measure it first. If the size is too much, the
  function is `[full]`, like `crypto`'s larger parts.
- **Where it pays off elsewhere:** `strings.graphemes` and `==` on
  decomposed input, `idna.toUnicode` (UTS #46 maps to NFC), and names a
  filesystem stores decomposed (macOS).

Settled: both binaries (`jennifer-tiny` grows by 285 KB, 1.4 %; the
default binary already linked the tables). `fold` stays as it is: NFKD
first would change existing keys (`ﬁ`, full-width letters, superscripts)
that programs have stored, and `fold` is documented as Latin
accent-folding, not normalization; a program wanting both writes
`fold(normalize("nfkd", s))`. Form names are lower-case, as every other
algorithm name (`"NFC"` is unknown). A result over the string cap throws
`"limit"` while it is built (NFKD makes U+FDFA eleven times longer). The
conformance file is committed gzipped (455 KB), and a test fails when Go's
`unicode.Version` moves past it.

- **Tests:** the four forms over the Unicode `NormalizationTest.txt` cases;
  idempotence; `isNormalized` against `normalize(s, f) == s`; an unknown
  form.

**Requires:** none.

#### M32.22 - `kv.update`: several keys in one step

**Done.** User feedback: "index updates need a lock (`kv` has no
transactions across keys)". `kv` is atomic per call (`incr`, `add` as
set-if-absent, a per-store mutex), but an update that reads and writes more
than one key, an index and the record it points to, can interleave with
another task's, and on an `openFile` store each call is its own flush, so a
crash or a refused write can leave half of it.

```jennifer
kv.update($store, ["index", "deck:" + $name], func(cur as map of string to string) as kv.Update {
    ...                       # read cur, return what to set and delete
});
```

- **`update(store, keys, fn)`** holds the store's lock while it reads the
  named keys, calls `fn` with the present ones (an absent or expired key is
  not in the map, so `maps.has` tells it from a stored `""`, as `kv.has`
  does), and applies the `kv.Update{set as map of string to string, delete
  as list of string}` it returns in one step. Keys `fn` leaves out are
  unchanged; a key both set and deleted throws `"runtime"`.
- **No re-entry.** `fn` gets values and returns values, but a func literal
  can capture the store handle (handles share one map): a call on the
  locked store from inside `fn` throws `"runtime"` instead of deadlocking.
  A throw from `fn` writes nothing and is rethrown.
- **One flush on `openFile`.** The whole update is one rewrite of the file
  under its write lock, so the file holds all of it or none of it. Another
  process sees it when it next opens the file; a write it makes from an
  older read is refused as a lost update, as today.
- **Not a lock API.** No `kv.lock` / `unlock`: a lock the caller holds can
  be forgotten, leaked by a throw or outlive a crashed holder (`add` is
  already documented as "not a cross-process lock").
- **Settled:** `Update.ttl` applies to every key set, as `kv.set`'s does;
  a named key holding a `setValue` value throws, as `kv.get` does; no bound
  on how long `fn` holds the lock (the docs say it blocks every other call).
  `fn` may set or delete only the keys `update` names, and `update` returns
  their values after it, since a literal's captures are copies (an
  allocated id gets out this way). A nested `kv.update` on any store is
  refused too: two tasks nesting updates of two stores in opposite orders
  would deadlock. Re-entry is told by the calling task's call chain
  (`BuiltinCtx.Depth`), so another task's call waits instead.
- **Not here:** `kvstore` and its backends (Redis `MULTI` / `EXEC`, `WATCH`
  only through `redis.command`; memcached's `gets` / `cas`): a later entry
  once this shape has users.
- **Tests:** concurrent tasks updating an index and its records keep them
  consistent; a stored `""` told from an absent key; re-entry refused; a
  throwing `fn` writes nothing; two processes on one `openFile` store.

**Requires:** M32.4.

#### M32.23 - `dotenv`: refuse a secrets file others can read

**Done.** `.env` files usually hold secrets (a database password, an API
token), but `dotenv`'s reading functions (`read`, `load`, `readCascade`,
`loadCascade`, `resolve`, `autoload`) open them with a plain read: a `.env`
that group or others can read loads silently. A careful program reads each
file with `fs.readSecretString` and passes the text to `dotenv.parse`,
re-implementing the cascade to do so. conventions.md reads secrets with
`fs.readSecretBytes` and names an option that weakens security
`allowInsecure...` (stance 8).

- **Checked by default.** Every reading function reads each file of the
  cascade with `fs.readSecretBytes`' rules (regular file, owned by the
  caller, no group / other bits; on a read-only mount such as
  `/run/secrets` only the write bits count); a file that fails them throws
  `"dotenv"` naming the file, the reason and the fix (`chmod 600 .env`),
  before any variable is set.
- **Opting out:** `Options{allowInsecureFiles: true}` (an optional last
  parameter, M32.13) reads such a file as today.
- **A breaking change, listed in CHANGELOG:** a `.env` with mode 0644 (common
  in a development checkout) and one owned by another user (root-owned in a
  container image) are refused until fixed or opted out; the error says
  which and how.
- **Lint:** no check named the other `allowInsecure...` options before, so
  L124 (info) is new: any `allowInsecure...` option or `skipVerify` set to a
  literal `true`, in a literal or by assignment. The bundled modules'
  `withSkipVerify` helpers and the three demos that talk to a loopback
  server carry `# lint-disable: L124`.
- **`*_FILE` variables:** `dotenv.resolveFiles(env, Options?)` replaces each
  `NAME_FILE` by `NAME` with the file's content (the Docker / compose secrets
  convention), under the same rules and the same opt-out; `NAME` and
  `NAME_FILE` both set throws.

Settled: `resolveFiles` drops exactly one trailing newline (`\n` or
`\r\n`), the one `echo` and editors leave; more could be data. A checked
file is read with `fs.readSecretBytes` (whose only `"fs"` error is a
refusal) and decoded, so invalid UTF-8 there is kind `"encoding"`. Found
while migrating: git stores no mode but 644 / 755, so a committed fixture
(`academy`'s alerting talk ships `.env.test`) is refused after checkout;
that talk needs `allowInsecureFiles` or a `chmod 600` step when its floor
reaches 0.31.0. The other-owner and read-only-mount rules are
`fs.readSecretBytes`' and tested there (both need root to set up).

- **Tests:** a cascade with one file mode 0644 refused, and loaded with
  `allowInsecureFiles`; a file owned by another user refused; a read-only
  mount accepted; `resolveFiles` with a file, a missing file and both names
  set.

**Requires:** M32.13.

#### M32.24 - the benchmark: its own directory and a calibrated suite

**Done** (the reference series waits for a run on the reference machine). `examples/benchmark.j` (1,569 lines, a module `tree.j` beside
it) is the interpreter's benchmark, not an example: CI runs `--suite all` on
both binaries of every push, `RELEASE.md` names it as a release check, the
Makefile's TinyGo stack sizes and `value_size_test.go` refer to it, and
`fmt_test.go` and an L203 file-wide disable treat it as the exception it is.
The optimizations of 0.27.0 to 0.30.0 also drained what its frozen suites
measure:

| Suite | Now (0.29.0 reference, `jennifer`) |
|---|---|
| v1 serial | 2,552 ms, 1,520 of it `primes`; five rows under 25 ms, one at 0 |
| v3 | 309 ms; `copy-then-write update` 1 ms |
| v4 | 11 ms; rows round to 0: the gaps it measured are closed |
| all | one run, millisecond resolution, no warm-up, no spread |

- **Its own directory, in this repository.** `bench/` holds the suite, its
  modules and a runner; CI's benchmark step, `RELEASE.md`,
  `docs/technical/benchmark.md`, `filemap.md`, the Makefile notes,
  `value_size_test.go` and horizon.md's DRAFT#17 point there. It stays here,
  not in a deck repository: it measures the binaries of the commit it is part
  of, and a deck is a library others import. Its `time` demonstration becomes
  a short `examples/` program.
- **Suite v5, calibrated.** Each workload scales its iteration count to about
  200 ms, then reports the time per operation as the median of N runs with
  the minimum and maximum, after a warm-up run, so a row stays readable as
  the interpreter gets faster. Workloads a program does, not single fast
  paths: JSON decode and encode, markdown to HTML through `doctree`, `regex`
  over text, sorting structs, map aggregation, string building, `web`
  routing, and `fib` / `primes` kept as the pure-interpreter rows DRAFT#17
  names.
- **The frozen suites stay frozen.** v1 to v4 keep their workloads and stay
  runnable (`--suite v1` ...) for their historical series; `--suite all`
  runs v5 only. What v3 and v4 guard (no copy, no rebuild at a module
  boundary) moves to Go tests that count allocations, which catch a
  regression where a timing row cannot.
- **Output:** the text table and `--format json`, with per-workload
  `ns/op`, runs, minimum and maximum, the build and the host, so two runs can
  be compared by a script.
- **Docs:** `benchmark.md` starts a new reference series at 0.31.0 on the
  reference machine, both binaries; the v1 to v4 figures stay as history.

Settled: 5 runs at about 200 ms each by default (about 13 s per binary on
the development host); CI runs the quick form, `--target-ms 20 --runs 3`,
since it only checks the suite completes with every checksum right, plus
each frozen suite once. `web` routing waits for M33.4: the matcher is
private, and v5 freezes with its first reference numbers, so routing becomes
v6's first row. The copy guards run on bytes allocated per call
(`cmd/jennifer/copyfree_test.go`): the eight non-copying patterns allocate
under 1 KB per call, the control that must copy about 480 KB. The `time`
demonstration is `examples/stopwatch.j`. Nanoseconds come from
`time.unixNanos(time.now())`, a wall clock: no monotonic clock is exposed,
which a 200 ms run tolerates. The 0.31.0 reference series is recorded from a
supplied run on the reference machine, as before. Added while doing it:
each suite in its own file (`bench/v1.inc.j` to `v5.inc.j`, the frozen
ones moved line for line), and `meta.TOOLCHAIN` / `jennifer version -v` with
the `go version` / `tinygo version` line (TinyGo's recorded at build time by
`build-tinygo.sh`, since a TinyGo binary cannot ask), which every report
prints so two builds of one version stay comparable.

- **Tests:** CI runs v5 to completion on both binaries; `--format json`
  parses and holds every workload; the allocation tests fail on a copy or
  rebuild the v3 / v4 rows used to catch.

**Requires:** none.

#### M32.25 - no shadowing: the parameter exception removed

**Done** (the 0.31.0 part). Stance 6 says a name binds once in any visible scope, with one
documented exception: a named function's parameter may share a global's name
(`func f(token as string)` beside a global `token`), and inside the function
that name is the parameter. M32.4's func literals did not get the exception,
so the two kinds of parameter disagree. Removing it makes the rule hold with
no footnote, for both, and gives a name one meaning everywhere it is in
reach, which matters more now that a literal reads globals live.

| Binder | Today | After |
|---|---|---|
| named function parameter | may share a global's name | may not |
| func literal parameter | may not | may not (unchanged) |
| any `def`, `for` variable, `catch` / `match` binding | may not | may not (unchanged) |

- **The cost, measured:** a probe of the resolver over the workspace's .j
  files (2,642 of 2,696 resolved; the rest import decks not vendored here)
  found 17 such parameters in 5 files (it saw only globals defined
  before the function); lint over the workspace finds 187 in 90 files,
  still none in a library or a deck's `src/`: jennifer's
  `scripts/genwordmark.j`, grimoire's `scripts/bench-md.j`, and three deck
  examples (`deck-fsm`, `deck-virtualbox`, `deck-download`). They are the
  pattern the exception served: a script with top-level state and helpers
  that take the same things as parameters.
- **Reach:** one program and its `include`d files. An imported module is
  resolved on its own, so an importer's globals never meet a module's
  parameters, and module functions are called qualified.
- **0.31.0, deprecated:** `jennifer lint` reports each such parameter
  (L301, "removed in 0.32.0"), and `jennifer fix` handles it; the program
  still loads.
- **0.32.0, removed:** a load error, the message every other shadowing gets
  ("name `token` is already defined in an enclosing scope"); lint reports it
  as L302.
- **REPL:** as a file: in 0.31.0 the parameter loads (the REPL runs no
  lint); 0.32.0 refuses whichever comes second, a function whose parameter
  names an existing global or a global named like a parameter of an
  existing function.
- **Docs:** `types-and-values.md` loses its "one exception" bullet;
  JENNIFER.md's "a **parameter** may shadow one" line goes; functions.md's
  scope table and REPL note follow; design-decisions.md records why the
  exception was removed (one rule for every binder, value semantics with
  live global reads, the measured cost); the workspace's files are
  renamed with `jennifer fix`.

Settled: `jennifer fix` renames to `<name>Arg` (`<name>Arg2`, ... when the
word is taken; a constant-style parameter is listed instead), and the
deprecation is L301 (L302 in 0.32.0), as for every other one. The rename
needs no newer release, so it adds no version pragma.

- **Tests:** the parameter reported in 0.31.0 and refused in 0.32.0, for a
  function before and after the global, and through an `include`; a module's
  parameter beside an importer's global of the same name not reported; the
  REPL in both orders; `jennifer fix` on the six files.

**Requires:** none.

#### M32.26 - `serial` and `net`: one name per operation, full options

**Done** (the 0.31.0 part). M32.13 merged every `x` / `xWith` pair it could append an
options argument to, and kept two pairs whose options were "not a trailing
addition". Both remain two names for one operation, and one of them tunes
with a positional argument; `net.connectTLS` is a third name for `connect`.
conventions.md wants one name per operation with every setting in an
optional options struct, and an `xWith` name only as a deprecated alias
(stances 1 and 8).

| Today | 0.31.0 | Removed in 0.32.0 |
|---|---|---|
| `serial.open(path, baud)`, `serial.openWith(path, serial.Options)` | `serial.open(path, serial.Options?)`: `open(path)` is 9600 8N1 (`baud`'s declared default, M32.12) | `openWith`; the `open(path, baud)` shape |
| `net.startTLS(conn[, net.TLSOptions])`, `net.startTLSWith(conn, net.ConnectOptions)` | `net.startTLS(conn, net.ConnectOptions?)`: `timeoutMs` and `tlsOptions` in one struct | `startTLSWith`; the `startTLS(conn, TLSOptions)` shape |
| `net.connectTLS(address[, net.TLSOptions])` beside `net.connect(address, net.ConnectOptions{tls: true})` | `connect` only | `connectTLS` |

- **Deprecation as M32.13 did it:** each old name and shape is reported by
  lint (L301, removed in 0.32.0) and rewritten by `jennifer fix`:
  `open(p, b)` to `open(p, serial.Options{baud: b})`, `openWith` to `open`,
  `startTLS(c, t)` with a `TLSOptions` to `startTLS(c,
  net.ConnectOptions{tlsOptions: t})`, `startTLSWith` to `startTLS`,
  `connectTLS(a[, t])` to `connect(a, net.ConnectOptions{tls: true[,
  tlsOptions: t]})`. The old shapes share an argument count with the new
  forms, so the rules match on the last argument's type, as
  `images.resize`'s did.
- **One struct for `startTLS`:** `ConnectOptions`, the only one with both
  `timeoutMs` and `tlsOptions`, so a caller that already has the options of
  its `connect` (`smtp`, `imap`, `pop`, `ldap`) passes them on. Its `tls`
  field, "handshake on connect", has no effect on `startTLS`, which is the
  handshake; the docs say so.
- **The positional `baud` goes:** the rate lives only in `serial.Options`,
  so there is one place to set it.
- **Callers, measured** (15 calls): `serial.open` in `examples/devices.j`
  and an academy talk; `serial.openWith` in `deckyard/deck-astm/src`;
  `startTLS` in `examples/net.j` and `modules/ldap.j`; `startTLSWith` in
  `modules/imap.j`, `pop.j` and `smtp.j`; `connectTLS` in `examples/net.j`,
  `modules/ldap.j` and an academy talk. The bundled modules and examples
  moved in this entry; the deck and the talk move when their floor reaches
  0.31.0.
- **Lint matching `startTLS`:** both of its two-argument shapes end in a
  struct, so the fix rule names the old one (`OldStruct: "TLSOptions"`) and
  matches only an argument whose static type is `net.TLSOptions`.
- **Docs:** `docs/libraries/serial.md` and `net.md`, JENNIFER.md, libsig,
  CHANGELOG, and `cli_fix.md`'s rule table. conventions.md needs no change:
  its "one name per operation" rule already covers these; they were
  deviations no one had recorded.

- **Tests:** each new form against the old one it replaces (same port
  settings, same TLS state and timeout); `open(path)` at 9600 8N1; each old
  name and shape reported by lint and rewritten by `jennifer fix` (fixture);
  a `TLSOptions` passed to `startTLS` after 0.32.0's removal refused with
  the type error.

**Requires:** M32.12 (`serial.Options`'s defaults), M32.13.

#### M32.27 - `os.listEnv`: the names of the environment variables

**Done.** User feedback: "Jennifer has no way to list environment
variables". `os` reads, sets, unsets and tests one named variable
(`getEnv`, `getEnvBytes`, `setEnv`, `unsetEnv`, `hasEnv`); nothing tells a
program which are set. A configuration read by prefix (every `APP_*`), a
diagnostic dump, and M32.23's `dotenv.resolveFiles` over the real
environment (the Docker `NAME_FILE` convention arrives in variables more
often than in `.env` files) all need the names.

- **`os.listEnv(prefix? as string) -> list of string`:** the names of the
  set variables, sorted, only those starting with `prefix` when it is given
  (as `kv.keys(store, prefix?)`). A variable set to `""` is listed.
- **The optional prefix** is a builtin's optional data argument, which the
  user-function rule (the options struct only, M32.13) does not allow a
  `.j` function; the exception for builtins, not modules, is now recorded
  in design-decisions.md.
- **Names, not a map:** values stay with `getEnv` / `getEnvBytes`, so a
  value that is not UTF-8 throws only for the variable that is read, as
  today; a name-to-value map would throw for every caller over one stray
  variable. A name that is not UTF-8 throws `"os"`, as `getEnv` does for a
  value.
- **Windows:** names are case-insensitive there; the list gives them as the
  OS stores them, and a prefix matches case-insensitively, so `listEnv("app_")`
  finds `APP_PORT` as `getEnv("app_port")` would read it. The hidden
  per-drive entries (`=C:=C:\\dir`) are left out: no program reads or sets
  them by name.
- **`jennifer-tiny`:** the same as the default binary (`os.Environ`, no
  dependency).
- **Not here:** a snapshot or diff of the environment, a name-to-value map
  (a loop over `listEnv` with `getEnv` builds one), and changing several
  variables at once.

```jennifer
use os;
use strings;
import "dotenv.j" as dotenv;

def secrets as map of string to string init {};
for (def name in os.listEnv()) {
    if (strings.endsWith($name, "_FILE")) {
        $secrets[$name] = os.getEnv($name);
    }
}
def resolved as map of string to string init dotenv.resolveFiles($secrets);
```

- **Docs:** `docs/libraries/os.md` (beside `getEnv`, and the `resolveFiles`
  recipe above in `docs/modules/dotenv.md`), libsig, `JENNIFER.md`,
  CHANGELOG.
- **Tests:** sorted names; the prefix; a variable set to `""` listed, an
  unset one not; `setEnv` / `unsetEnv` seen by the next call; a non-UTF-8
  name throws `"os"` (Unix); the Windows prefix match is a pure function
  with its own unit test, since CI runs no tests on Windows (the release
  workflow only builds there).

**Requires:** none.

#### M32.28 - `orm`: MySQL as PostgreSQL, the review's findings, the API reshaped

**Done.** `orm` promises one schema for both dialects, but a schema that
works on PostgreSQL fails on MySQL 8.4 (all checked against MySQL 8.4.13,
MariaDB 11.8 and PostgreSQL 17 in Docker): a `String` key, unique column or
index is `TEXT` (`Error 1170`); bare names a server reserves (`groups`,
`rank`, `key`, `longtext`) are syntax errors (`1064`); `TEXT` / `BLOB` hold
64 KB (`1406`); a `Bool` written `"true"` is refused (`1366`) and read back
`1` / `0`. A review of the whole module (bugs, guards, and how `apps/lore`
and the web-api talk work around it) found the rest below. Its database
tests never ran in CI; they do now, against all three servers (`test-db`),
and `TestOrmWritePath` failed on MySQL until this entry.

**MySQL as PostgreSQL**

| Change | Detail |
|---|---|
| Bounded strings | `ColumnOptions.maxLength` (below): `VARCHAR(n)` on both dialects. On MySQL a primary-key, `unique` or indexed `String` without one throws `"orm"` naming the column; a key over 3,072 bytes (`utf8mb4`: 4 per character, all its columns together) throws before any SQL. MariaDB follows the MySQL rules |
| Unbounded values | a `String` without `maxLength` is `LONGTEXT` on MySQL, `Bytes` `LONGBLOB`; PostgreSQL keeps `TEXT` / `BYTEA`. Existing tables keep their type (the CHANGELOG gives `ALTER TABLE ... MODIFY`) |
| Every identifier quoted | in DDL and queries, by the dialect (backticks, double quotes); `qi` no longer leaves a lowercase name bare |
| `Bool` per dialect | `"true"` / `"false"` in a record on both, `1` / `0` on the wire for MySQL, read back `"true"` / `"false"` (PostgreSQL's `t` / `f` too), in `where` values as well |
| Migration builders | `createIndex(s, name, columns, isUnique)` takes the Schema (dialect, kinds, the length check); `dropTable(table, dialect, opts?)`, `dropColumn(table, name, dialect)`, `renameColumn(table, from, to, dialect)` and `addForeignKey(table, name, column, refTable, refColumn, dialect, opts?)` take a dialect last, as `addColumn` and `dropIndex` do; `addColumn(table, name, kind, dialect, opts? as ColumnOptions)` renders the whole definition. Changed in place (a `.j` module has no overloads): a breaking change, lint's L109 / L110 point at every old call; `checkFolded` goes |
| Defaults on MySQL | a `String` / `Bytes` default on an unbounded column is refused by MySQL (`1101`): bounded strings take it, an unbounded one throws `"orm"`; a `Bytes` default renders `DEFAULT ('...')` |

**Bugs and guards (reproduced unless marked)**

| # | Finding | Fix |
|---|---|---|
| 1 | `offset` without `limit` is a syntax error on MySQL | `LIMIT 18446744073709551615 OFFSET n` there |
| 2 | `SUM(*)` / `AVG(*)` ... accepted, refused by the server | `*` only with `COUNT`, at build and render |
| 3 | many-to-many eager loading returns the join table's `id` as the target's | select `target.*` plus the join key under a reserved alias |
| 4 | duplicate result column names collapse (last wins): `SELECT *` over a join, `load` with a join | `all` / `first` / `load` throw `"orm"` on a duplicate name: project with `select` / `selectAs` |
| 5 | `insertReturning` on MySQL returns `"0"` when the record sets the key | the record's key when it has one; `"orm"` when `lastId` is 0 |
| 6 | `upsert`'s conflict columns are not checked, and MySQL ignores them (any unique key fires) | checked against the schema; MySQL's rule documented: the columns choose what is not updated |
| 7 | `autoIncrement` on a non-`Int` column (PostgreSQL makes it `SERIAL`), or with a default | refused |
| 8 | the placeholders of a caller's query have no cap (MySQL `1390`; PostgreSQL's 65,535 reaches the caller as `"runtime"`) | `toSql` / `updateWhere` / `deleteWhere` throw `"limit"` over `MAX_QUERY_PARAMS` |
| 9 | `page` with a huge page number overflows as a runtime error | checked, `"orm"` |
| 10 | relations on schema-qualified tables (`app.authors`) throw, though the docs allow them | `schema.table.col` references accepted |
| 11 | `find` throws `"orm"` for no row, the kind of misuse too | returns `{}`, as `first` / `findBy` do |
| 12 | `updateWhere` assignment keys are not checked against the schema | checked, as `insert` / `update` |
| 13 | `pluck` / `load` miss a qualified column (`authors.id` comes back as `id`) | matched without the qualifier |
| 14 | (suspected) names longer than the servers keep: MySQL 64, PostgreSQL truncates at 63 | refused over 63 |
| 15 | `with()` checks the relation only at `load`; `save` with an empty key updates nothing silently | checked when called; refused |
| 16 | `select(q, [])` is a silent no-op (the web-api talk relies on it) | refused |
| 17 | `exists` fetches whole rows | `SELECT 1 ... LIMIT 1` |
| 18 | a `Bytes` column holding binary data makes every read throw (`asString`) | `Bytes` values are base64 in records, both ways (breaking for text kept in `Bytes`) |
| 19 | MySQL's upsert uses `VALUES(col)`, deprecated since 8.0.20 | kept: MariaDB has no row alias, and `orm` has one MySQL dialect for both; revisited when MySQL removes it |

**The API, from how callers work around it**

| Change | Replaces |
|---|---|
| `column(s, name, kind, opts? as ColumnOptions{notNull, unique, autoIncrement, maxLength, hasDefault, default, defaultNow, references as ForeignKey{table, column, onDelete, onUpdate}})`: one call per column (M32.13); `notNull`'s zero keeps today's nullable default | the setters `notNull` / `unique` / `autoIncrement` / `withDefault` (deprecated, L301, removed in 0.32.0) and the planned `maxLength` setter |
| foreign keys in `createTable` with `onDelete` / `onUpdate` (`"cascade"`, `"set null"`, `"restrict"`) | lore's manual cascades over four tables |
| `upsert(..., opts? as UpsertOptions{keep, doNothing, nulls})`: columns left as they are on a conflict, or insert-if-absent (`affected` tells which) | lore's six update-then-insert-then-retry blocks, the talk's raw `ON CONFLICT DO NOTHING` |
| `countRows(session, q) as int`, dropping order / limit / offset | `len(pluck(...))`, the talk's separate count query; the `count(q, alias)` builder is deprecated for `aggregate(q, "COUNT", "*", alias)` |
| `WriteOptions{nulls as list of string}` last on `insert` / `update` / `save` / `insertReturning` (`upsert` and `updateWhere` carry `nulls` in their own options): those columns written NULL | lore's `""` as a second "none" |
| `insertMany` rows may differ: a column a row lacks is written `DEFAULT` | lore's one `insert` per row |
| `WhereOptions{allRows}` last on `deleteWhere`, `UpdateWhereOptions{nulls, allRows}` on `updateWhere`: no condition, every row, on request | lore's fake `whereNotNull(pk)` |
| `JoinOptions{pairs as map of string to string}` last on `join` / `leftJoin` / `rightJoin`: more column pairs in `ON`; `selectAs(q, col, alias)` | lore's N+1 loop over revisions |
| `selectLength(q, col, alias)`: a column's length in bytes (`OCTET_LENGTH` / `LENGTH`) | lore fetching every revision body to measure it |
| relations take the target `Schema` (`belongsTo(s, name, target as Schema, foreignKey)` ...), its primary key and dialect | the hard-coded `id` target key, which no lore table has; changed in place |
| `ColumnKind.Time`: `TIMESTAMP(6) WITH TIME ZONE` / `DATETIME(6)`, values ISO 8601 in UTC (`2026-12-17T10:00:00.000000Z`), `defaultNow` | `TIMESTAMPTZ DEFAULT now()` written by hand in the talk |
| `createTable(s, opts? as CreateOptions{ifNotExists})`, `dropTable(..., opts? as DropOptions{ifExists})` | lore's `catch` around `dropTable` |

**`sqlmigrate`**

| Change | Replaces |
|---|---|
| each applied migration's checksum (of its `up`) recorded; a changed one is refused | both callers' frozen copies of their schemas |
| an applied version the list does not have is refused | lore's own schema for `schema_migrations` |
| `Migration.run as func(sql.Tx)`, run after `up` in the same transaction under the lock | lore's data step between two `migrate` calls, outside the lock |

**Kept, with the reason:** `orm.transaction(tx)` wraps a transaction the
caller began (one way to make a `Session`); `find` beside `findBy` (the
key lookup every program needs); typed rows (rejected.md). **Not planned**
(no caller needs them): OR grouping, a LIKE-escaping helper, soft delete, a
default row cap on `all`, a transaction-callback helper. M33.9 keeps row
locks, column expressions in `SET` and composite keys.

- **Docs:** `docs/modules/orm.md` (a "MySQL and PostgreSQL" section, the
  options structs, the breaking changes), `docs/modules/sqlmigrate.md`,
  `JENNIFER.md`, CHANGELOG.
- **Tests:** each finding's case in `orm_test.j`; against MySQL, MariaDB and
  PostgreSQL in CI (`test-db`): a table named `groups` keyed by a bounded
  string, created, written and queried; a 100 KB string and binary `Bytes`
  round-trip; `Bool` and `Time` written and read alike; an unbounded string
  key refused before any SQL; upsert keep / do-nothing; NULL writes; the
  sqlmigrate checksum and unknown-version refusals.

**Requires:** M32.4 (`Migration.run`), M32.13. Composes with M33.9.

Settled while implementing: one options struct per function (M32.13), so
`upsert` and `updateWhere` merge theirs as above; `keep` with `doNothing`,
`allRows` with a condition, a `nulls` column the record also sets, a relation
declared twice and a target of another dialect are refused. Foreign keys are
table constraints (MySQL ignores an inline `REFERENCES`), unnamed in
`createTable`. `Time` on MySQL defaults to `UTC_TIMESTAMP(6)`, since its
`DATETIME` holds no zone. `Bytes` are bound as base64 text the server
decodes (`decode(..., 'base64')`, `FROM_BASE64`), since one `sql` parameter
list holds strings only. `selectLength` is `OCTET_LENGTH` on both dialects.
`exists` keeps an aggregate projection. `jennifer fix` folds a setter only
when its argument is a direct `orm.column(...)` call and lists every other
site. `sql.asString` now keeps a timestamp's fractional seconds, which `Time`
needs on PostgreSQL. CI runs the database tests on MySQL 8.4, MariaDB 11 and
PostgreSQL 17 (`test-db`). `sqlmigrate` checksums are SHA-256 over each `up`
statement's length and text; a tracking table from an older release takes
the checksums of the list given on its first run, and is checked after.

#### M32.29 - `args`: the path of nested subcommands

**Done.** A subcommand's parser may declare
subcommands of its own (`prog user add`), and each level's arguments land in
the one `Result`, but `Result.command` held only one word: the inner parse
set it, then the outer overwrote it with its own, so nothing told the program
that `add` was chosen. A program had to take the inner word as a positional
with `choices`.

- **`Result.commands as list of string`:** every subcommand word chosen,
  outermost first (`["user", "add"]`; `[]` for none). `command` keeps its
  meaning, the outermost word, so no caller changes.
- **`args.dispatch`** takes a handler keyed by the path, the words joined by
  spaces (`"user add"`): the longest path with a handler wins, down to
  `command` alone, so a handler map written for one level still works.
- **Tests:** a two-level parser, its arguments, `commands` with one, two and
  no words, and dispatch by path, by the outer word and for a single level.

#### M32.30 - `web.csrfCheck`: the token of a multipart form

**Done.** `csrfCheck` read the submitted token from the
`X-CSRF-Token` header, else from the `csrf` field of a urlencoded body. An
HTML upload form (`enctype="multipart/form-data"`) can send neither header
nor urlencoded body, so every such form failed the check unless the
application parsed the body and compared the token itself.

- **The `csrf` field of a multipart body** is read too: the first part of
  that name that is not a file, through `web.multipartForm` (its part caps
  apply). A file part named `csrf` is not a token.
- **A malformed multipart body** carries no token (false); the handler's own
  `web.multipartForm` reports it as a 400. A body past the part caps throws
  the `"limit"` `WebError` (413), as `multipartForm` does.
- **One parse per request:** the new `httpd.formParts(req)` parses the body
  as `multipart/form-data` once and keeps the parts (or the error) on the
  request; `web.multipartForm` reads it, so `csrfCheck` and the handler share
  that parse instead of each parsing the body. Each call hands out copies, so
  its result is owned (a test mutates it and checks the next call).
- **Tests:** a server test posting multipart bodies: the field with its
  cookie accepted, and refused as a file part, without the field, without a
  boundary and without the cookie. It fails on the module before the change.

#### M32.31 - `orm`: exact text columns

**Done.** MySQL's and MariaDB's default collations
(`utf8mb4_0900_ai_ci`, `utf8mb4_general_ci`) ignore case and accents:
`"Ada" = "ada"`, and a unique key holding one refuses the other. An
application whose names are case-sensitive had to require a whole database
in `utf8mb4_bin` and check it at start, as `orm` set no collation on a
column.

- **`ColumnOptions.exact as bool`** (and `Column.exact`): a `String`
  compared and sorted by code point on both servers, `COLLATE "C"` on
  PostgreSQL, `CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin` on MySQL (the
  character set too, as the collation needs it). `createTable`,
  `addColumn` and `alterColumn` (M32.32) render it; on another kind it is
  refused.
- **NO PAD:** `utf8mb4_bin` is PAD SPACE, so it ignored trailing spaces
  (`"ada "` matched `"ada"` and a unique key refused the second);
  `utf8mb4_0900_bin` (MySQL 8.0.17+, MariaDB 11.4.5+, tested on 8.4, 11.4 and
  11.8) does not. MariaDB 10.x has no such name and refuses the DDL; its
  `utf8mb4_nopad_bin` is unknown to MySQL, and one dialect serves both.
- **A generic option, not a collation name:** the names differ per server and
  per version, and code-point order is the one both have.
- **Tests:** the rendered DDL for both dialects and the refusal; a database
  test on all three servers in which an exact unique column holds `"Ada"`,
  `"ada"` and `"ada "` and finds only the one asked for (the CI database's
  collation is case-insensitive).

#### M32.32 - `orm.alterColumn`: change a column

**Done.** `orm` could add, drop and rename a column, but
not change one, so a migration that bounds an unbounded `String` (to key it
on MySQL, which cannot index `LONGTEXT`), makes a column `NOT NULL` or gives
it a default was hand-written SQL per dialect.

- **`orm.alterColumn(schema, name, kind, opts?) as string`:** the
  column's new definition from `ColumnOptions`, as `addColumn` takes it, in
  one statement; `schema` is the table as it is before the change, which
  gives the dialect, the column's old kind and whether it auto-increments.
  PostgreSQL: `DROP DEFAULT` first (an `INTEGER` default cannot be cast to
  `BOOLEAN`), `ALTER COLUMN ... TYPE t [COLLATE "C"] USING name::t`, `SET` /
  `DROP NOT NULL`, the new `SET DEFAULT`; MySQL: `MODIFY COLUMN` with the
  whole definition.
- **Bytes and String:** MySQL's `MODIFY` keeps the bytes as UTF-8 text and
  back; a PostgreSQL cast would write `\x6869` for `hi`, so `USING
  convert_from(c, 'UTF8')` / `convert_to(c, 'UTF8')` gives the same data.
- **Auto-increment:** the whole definition replaces the old one, so an
  auto-increment column needs `autoIncrement: true` (`AUTO_INCREMENT` on
  MySQL; PostgreSQL's sequence default is left alone); leaving it out, or
  adding it to a column without, throws `"orm"` instead of dropping it.
- **Constraints are refused:** `unique` and `references` are not a column
  change (`createIndex`, `addForeignKey`); the server refuses values the new
  definition cannot hold.
- **Tests:** the rendered DDL for both dialects, the refusals; a database
  test on all three servers that bounds an unbounded nullable column, makes
  it exact and `NOT NULL`, puts a unique index on it (refused by MySQL
  before), sees a NULL refused, gives it a default, changes an `Int` with a
  default to `Bool`, `Bytes` to `String` (the same text everywhere), and
  keeps an auto-increment key.

#### M32.33 - `plot.gantt`: a schedule as a chart

**Done.** `plot` draws lines, points, areas and bars over
numbers or dates, but not a schedule: tasks as bars along a date axis, one
row each, grouped by section, with what each waits for. A program that
reports a plan (a release, a build, a project's phases) drew the SVG by hand
or ran Mermaid, an outside program.

- **`plot.Task`:** `id`, `name`, `section`, `start` and `end` (Unix seconds,
  as `xDate` takes them), `done` (the part finished, 0.0 to 1.0, drawn as a
  darker part of the bar), `milestone` (a diamond at `start`; `end` is
  ignored), `after` (the ids it waits for) and `color` (`""` from the
  palette, one colour per section).
- **`plot.gantt(tasks as list of Task, opts? as Options) as string`:** one row
  per task in the given order, the section names in a column on the left, and
  a date axis chosen as for `xDate` (`dateFormat` applies). Each `after` link
  is an arrow from the end of the task it names to the start of the task that
  waits. `refLines` with axis `"x"` mark a date (today, a deadline), and
  `hover` puts each task's dates and progress in its tooltip. With
  `opts.height` left at its default, the height follows the number of rows.
- **Refused (`"value"`):** an empty list, a duplicate or empty `id`, an
  `end` before its `start`, `done` outside 0.0 to 1.0, an `after` naming no
  task, and a cycle of `after` links. The links move no dates: a task that
  starts before the one it waits for ends is drawn where its dates say.
- **Pure Jennifer** over the module's axes and palette, as the other charts;
  both binaries. `docs/modules/plot.md` gets a section and an example.
- **Tests:** the SVG of a small schedule (sections, a milestone, progress, an
  arrow, a reference line) compared with a golden file; rows in the order
  given; the height for many rows; each refusal; and the same output twice.

Done as `gantt` with `Task` in `modules/plot.j`. The ids are checked in one
pass and the links by Kahn's algorithm; a cycle's error names a task on it.
Rows of one section form a band, shaded in turn, the section name at the
first row; the left margin, at its default, widens to the longest section
name. A bar is the task's colour at 45% opacity with the done part opaque
over it. An arrow leaves the bottom (or top) of the bar's end and enters
the waiting task's start from the left, around through the row's edge when
the start lies less than 8 px right of the end. The axis margin on the
right grows, up to half the span, until each label fits right of its mark;
labels carry a halo in the background colour and are drawn after the
arrows and reference lines. A reference line widens the axis to its date;
one on the y axis is refused (`"plot"`). The options a gantt draws nothing
with (`color`, `xLog`, `yLog`, `xDate`, `legend`, `legendPos`, `barMode`,
`barLabels`) are refused (`"plot"`, naming the option) when set to other than
their default. Fifteen tests in `plot_test.j`,
the golden in `modules/testdata/plot_gantt.svg` (`PLOT_UPDATE_GOLDEN=1`
rewrites it).

#### M32.34 - `os.spawn`: a child's standard input

**Done.** A spawned child's stdin is the null device, and `os.run(argv,
stdin)` feeds a buffer but has no deadline. A program that hands a child
input and bounds how long it runs (`ssh` with a script on stdin, `sbatch`
reading a job script, a filter over a large file) writes the input to a
file and starts the child as `sh -c 'exec "$@" <"$0"' FILE ...`:
`@deckyard/ssh` does that for every call with stdin.

- **`os.SpawnOptions.stdin as string init "null"`:** `"null"` (today's
  behaviour), `"inherit"` (the parent's own stdin), or a path containing
  `/`, opened for reading (a missing or unreadable file throws `"runtime"`
  before anything starts). Any other value, `""` included, is refused, as
  for `stdout` / `stderr`.
- **`os.SpawnOptions.input as bytes`:** fed to the child's stdin, which is
  then closed, as `os.run`'s `stdin` does; written from a goroutine, so a
  child that fills its stdout before reading all of its input does not
  deadlock. Setting `input` with a `stdin` other than `"null"` is refused.
  A child that exits before reading it all ends the write without an
  error. `os.waitTimeout`, `os.kill` and `group` apply unchanged, so input
  and a deadline combine.
- **M33.16:** `stdio: "conn"` with `stdin` or `input` set is refused.
- **Docs:** `docs/libraries/os.md` ("Spawned child stdio" gains a stdin
  row and an example with `input` and `waitTimeout`), libsig, `JENNIFER.md`,
  CHANGELOG.
- **Tests:** `cat` echoing `input` of several MiB while its output is
  captured; `input` with `waitTimeout` on a child that never reads,
  throwing `"timeout"` and killable; a file as `stdin`; `"inherit"`; a
  missing file and a bad value refused; `input` with a `stdin` path
  refused; a child exiting before reading its input.

**Requires:** none. `@deckyard/ssh` drops its stdin file once its floor
reaches 0.31.0.

Done as specified. A non-empty `input` is `exec.Cmd.Stdin`, so exec's own
goroutine writes it into a pipe and closes it, drops the EPIPE of a child that
exits or closes stdin early (also `ERROR_BROKEN_PIPE` on Windows), and
`cmd.Wait` in the reaper waits for it, bounded by the 500 ms `WaitDelay` when a
descendant keeps the pipe open: no goroutine outlives `os.wait`, and
`os.waitTimeout` / `os.kill` never wait on the writer. An empty `input` (the
field's zero value) is unset, so a literal naming neither field keeps the null
device. A directory as `stdin` is refused with a missing file, and the stdin
file is opened before any output file is created. The new fields follow
`group` in the struct. M33.16 is not implemented, so there is no `stdio` field
to refuse yet; the rule applies when it lands. Tests in
`internal/lib/os/spawn_stdin_test.go`.

#### M32.35 - an optional callback: `init null` for func fields

**Done.** A `func` field's zero value is null (`def x as T;` leaves it
null, and `sqlmigrate` tests `$m.run != null`), but null cannot be written:
`cb as func(int) init null` is refused (`default of field "cb" expects
func(int), got null`), so is `T{cb: null}`, and a field with no `init` must
be named in every literal of a user or deck struct (M32.12). The only way to
make a callback optional is a dummy function as its default: `sqlmigrate`'s
`run as func(sql.Tx) init noRun` with an empty `noRun`, which leaves its own
null check unreachable from a literal. A dummy cannot even be written
honestly for a callback that returns `as T`.

- **`init null` and `field: null` for func-typed fields only**: a struct
  field `cb as func(...) [as T] init null`, a literal `T{cb: null}`, an
  assignment `$x.cb = null`, and an argument `null` to a parameter typed
  `func(...)`. Struct, list, map, string and the other field types stay
  non-nullable. `jennifer doc`, hover and `symbols.json` show `init null`.
- **A call through a null func** throws `"runtime"`: `cb is null` (the
  field or variable named), before any argument is evaluated. Comparing with
  `null` (`== null`, `!= null`) keeps working.
- **Named-function defaults stay** for a default that is a real behaviour (a
  comparator, a formatter): `init byName` is unchanged. `noRun`-style
  placeholders go: `sqlmigrate.Migration.run` becomes `init null` and
  `noRun` is removed (not exported, so nothing breaks).
- **Lint `L125` (warning): a call through a func that may be null.** A call
  `$x.cb(...)` or `$f(...)` on a func field declared `init null` or set to
  `null` in the file, or a func variable with no or a `null` `init` or
  assigned `null` (a field with no `init` is not reported), that is not
  guarded on that path (`if ($x.cb != null)`, an early `return` /
  `throw` when it is null, or a copy into a local inside such a guard).
  Flow-sensitive within one function, as L101's reads are; a guard in
  another function is not seen, so `# lint-disable: L125` with a reason
  covers that. A func with a non-null `init` and never assigned `null` is
  not reported.
- **Docs:** the language reference's struct section (field defaults: `init
  null` for func fields), `docs/technical/cli_lint.md` (`L125`),
  `docs/modules/sqlmigrate.md`, `JENNIFER.md` (the struct-defaults note),
  CHANGELOG.
- **Tests:** `init null` accepted on a func field and refused on every other
  field type with today's message; `T{cb: null}`, assignment and argument
  forms; a literal leaving out an `init null` field gets null; a call
  through null throws `"runtime"` naming it, with no argument evaluated
  (a side effect in an argument does not happen); `sqlmigrate` with `run`
  left out and set, on SQLite; `L125` reported for an unguarded call,
  silent for each guard form, for a named-default field and for a
  `lint-disable`; both binaries.

**Requires:** M32.12 (field defaults), Done.

Done in the interpreter by one conversion, `nullToFunc`, at each binding
that checks a func type: a field default, a struct or variant literal, a
field write, a `def`, a variable assignment, and the parameters of a user
function, a module function and a call through a `func(...)` signature. The
null becomes the null func the zero value already was, so `== null` and the
call check are unchanged. A function's result, a list or map element and a
library builtin's callback still refuse null. The call error names the
callee path (`` `$x.cb` is null: no function was assigned ``; `$fs[0]` or
`$ts[$i].cb` for an element); arguments were
already evaluated after the check. L110 / L111 accept the same bindings.
L125 follows each function on its own (`internal/lint/nullcall.go`); a
func field without `init` is not reported, since every literal of a user
struct names it and the modules that keep such a field (`web`, `webapi`,
`mcp`, `markdown`) guard it with a flag or in the caller: counting them
gave 13 findings over `modules/`, none a bug, and the rule as shipped gives
none. The `sqlmigrate` runner tests run on PostgreSQL, as the `sql` library
has no SQLite driver.

#### M32.36 - `orm` and `sqlmigrate`: the validation's findings

**Done.** A validation on MySQL 8.4, MariaDB 11 and PostgreSQL 17 found
results that differed between the servers or were silently wrong.

- **`sqlmigrate` on MySQL / MariaDB:** DDL in `up` commits implicitly, and the
  session's autocommit then committed the `run` writes one by one, so a
  failing `run` kept them. The step's transaction now runs with autocommit
  off (restored when it ends): what follows the last DDL statement (later
  statements, `run`, the tracking row) commits or rolls back together.
- **Result kinds from the projection:** a result column was looked up by its
  bare name in the base schema, so a joined table's `flag` took the base
  table's `Bool` kind. Now a projected column takes the kind of the column it
  names (the query's own or a joined schema's, also under an alias and
  through `MIN` / `MAX`), any other is text.
- **`JoinOptions.schema` and joined `where` values:** a `where` value on a
  joined table's column was bound as text (`"true"` matched nothing on
  MySQL). A join may carry the table's schema (`joinRelation` does), whose
  kinds then apply; without one a `where` value on its column throws
  `"orm"`.
- **Int and Float values** are checked like `Bool` / `Time` / `Bytes` (MySQL
  read `"1abc"` as 1); a page size over the cap throws `"limit"`; a `Bool`
  default is `"true"` / `"false"` only.
- **`countRows`** of a distinct or grouped query over a join without a
  projection throws `"orm"` (MySQL refused the derived table's repeated
  column names).
- **Docs:** `sqlmigrate`'s per-dialect atomicity, `upsert`'s `affected` per
  server.
- **Tests:** a module test per fix and the database tests on all three
  servers, each failing without its fix.

#### M32.37 - `for` over a channel: receive until it is closed

**Done.** A consumer that reads a channel to its end writes a `while`
loop around `channel.recv` in a `try` that catches `"closed"` and rethrows
anything else (`docs/libraries/channel.md`, "Closing and draining"): 14 lines
in Rosetta's Synchronous concurrency, and 10 of the 44 workspace programs
that use channels repeat it. The idiom has a trap: its `try` also wraps the
loop body, so a `"closed"` thrown by the body (a socket the body reads) is
taken for the end of the stream.

- **`for (def x in $c)`** on a `channel of T`: each pass receives one value
  (`x` is a `T`); the loop ends when the channel is closed and drained, and
  only then. A `"closed"` thrown inside the body propagates as any error
  does. `break` leaves the loop with the channel still open; `continue`
  receives the next value. A nil or non-channel value keeps today's error,
  which now names channel among the sources ("for-each requires a list,
  map, bytes or channel, got null").
- **Cancellation:** the receive is a cancellation point, as `channel.recv`
  is; a cancelled task throws `"cancelled"` there.
- **Not added:** a `for` over several channels (use `channel.select`), or a
  timeout (use `channel.recvTimeout` in a `while`).
- **Lint and checker:** L110 / L111 type the loop variable from the
  channel's element type; the for-each rules (no assignment to the loop
  variable) apply unchanged.
- **Docs:** `docs/libraries/channel.md` (the loop replaces the try/catch
  idiom), the control-flow guide's for-each section, `JENNIFER.md`,
  CHANGELOG; Rosetta's Synchronous concurrency is rewritten with it when its
  `JENNIFER_VERSION` reaches the release.
- **Tests:** values received in order until close; a value sent before the
  close still received; `break` keeps the channel usable; a `"closed"` from
  the body propagates; cancellation inside a parked receive; Go and TinyGo
  alike.

**Requires:** none.

#### M32.38 - a top-level `$v = f($v)` moves the value

**Done.** A call `$v = f(..., $v, ...)` hands `$v` to `f` without a copy
when `$v` is a function local (`MoveArg`, M30.5); at top level it copies the
value on every call. A script written at top level, as Rosetta solutions
and most small programs are, turns an in-place algorithm quadratic: 20,000
appends through `$xs = add($xs, $i)` take 11.7 s at top level and 0.02 s in
a function (40,000: 38.3 s and 0.03 s). L205 reports exactly these calls,
so Bubble sort, Insertion sort and Stack carry `# lint-disable: L205`.

- **The move at top level:** a top-level `$v = f(..., $v, ...)` moves `$v`
  when `f` is a user function of the same file or an imported module that
  does not read or write the global `$v`, directly or through the functions
  it calls. Names never shadow, so this is decided statically, by the
  analysis the builtins' `InPlaceArg` already uses for top-level variables
  (M30.29).
  Inside a `try`, a spawn, or when `f` is reached through a func value, the
  call copies as today. So does every call in a program with a top-level
  `defer` (a deferred function could read `$v` after the call threw) or a
  spawn that re-enters, and a call whose other arguments reach `$v`.
- **Lint L205** stops reporting a function whose every call is such a move,
  at top level as in functions; its message says "function" (it says
  "method" today, and Jennifer has none).
- **Docs:** `docs/user-guide/performance.md` (the move rules gain the
  top-level case), `docs/technical/cli_lint.md` (L205), CHANGELOG.
- **Tests:** the append benchmark linear at top level; a callee that reads
  the global gets a copy (its read sees the old value); `try`, spawn and
  func-value calls still copy; L205 silent for the three Rosetta shapes and
  still reporting a copying call.

**Requires:** none.

#### M32.39 - `maps.get`: a value or the caller's fallback

**Done.** Reading a key that may be missing takes `if (not
maps.has($m, $k)) { ... }` first: 411 such sites in the workspace, at least
102 followed directly by a default assignment, mostly counters and sets
(Rosetta's Topological sort writes it twice). Python's `d.get(k, d)`,
Ruby's `fetch(k, d)` and Go's zero value make it one expression.

- **`maps.get(m as map of K to V, key as K, fallback as V) as V`**: the
  value under `key`, else `fallback`. The fallback is required and must be
  a `V` (L110 checks it); `$m[$k]` on a missing key keeps throwing. Counting
  reads `$c[$w] = maps.get($c, $w, 0) + 1;`.
- **Both binaries.** libsig, `docs/libraries/maps.md`, `JENNIFER.md`,
  CHANGELOG.
- **Tests:** present and missing keys for each value type, including a
  stored value equal to the fallback; a wrong-typed fallback refused by the
  checker and at run time; the result is a copy for list and map values.

**Requires:** none.

Done in `internal/lib/maps`, an owned builtin: the result is a copy of the
stored value or of the fallback. The fallback is checked against the map's
recorded value type whether or not the key is present; a map with none (a
literal not yet bound, a decoder result) takes any. libsig has no type
variables, so the relation is spelled out in `internal/lint/mapsget.go`: L110
checks the fallback against the map's `V` and the typer gives the call the
type `V`, so L111 also sees `def s as string init maps.get($ints, k, 0)`.

#### M32.40 - `lists.runs`: runs of equal neighbours

**Done.** Run-length encoding and Look-and-say both hand-roll an index
loop to group equal adjacent elements; Python has `itertools.groupby`, Ruby
`chunk` and a back-reference regex (RE2 has none, by design).

- **`lists.runs(xs as list of T) as list of list of T`**: the list cut into
  maximal runs of equal adjacent elements (`==`, as `lists.unique`), in
  order; `[]` gives `[]`. Run-length encoding reads `for (def r in
  lists.runs(strings.chars($s))) { $out = $out + "{len($r)}" + $r[0]; }`.
- **Both binaries.** libsig, `docs/libraries/lists.md`, `JENNIFER.md`,
  CHANGELOG.
- **Tests:** empty, one element, all equal, alternating, struct and string
  elements; total length preserved; linear time on a million elements.

Done in one pass with one `Equal` per neighbour pair, so `1` and `1.0` share a
run and each NaN is a run of its own. The element copies share one backing
slice, each run capped at its own length, so an append to one run reallocates
instead of writing into the next. Registered owned; the runs are `list of T`
and the result `list of list of T` (generic when the input is). A million
elements take 0.06 s. `print` may call it.

**Requires:** none.

#### M32.41 - `math.powInt`: exact integer powers

**Done.** `math.pow` works in floats, so `math.pow(3, 40)` is inexact
past 2^53 and a program that wants an `int` power multiplies in a loop
(Rosetta's Generator/Exponential and Arbitrary-precision integers).

- **`math.powInt(base as int, exp as int) as int`**: exact, by squaring.
  `exp < 0` throws `"value"`; a result past `int` throws `"runtime"`
  (`integer overflow`), as `*` does. `powInt(0, 0)` is 1.
  `decimal.pow` stays the way to big results.
- **Both binaries.** libsig, `docs/libraries/math.md`, `JENNIFER.md`,
  CHANGELOG.
- **Tests:** small powers against repeated multiplication; `2^62` and the
  first overflow; negative bases; `exp` 0 and 1; a negative `exp` refused.

Done as square-and-multiply over int64, at most 63 rounds, each product
checked as `*` checks it; a square that overflows with exponent bits left
means the result does. `(-2)^63` is `math.MIN_INT`, exact; the overflow
message is `integer overflow: math.powInt(2, 63)`. A float argument throws
`"runtime"`, as the rest of `math`. Go tests in `internal/lib/math`, also
under `GOARCH=386`.

**Requires:** none.

---

## M33 - 0.32.0

What a built-in can do and a user function cannot: take a type parameter
(`lists.sort` over any element type) and a variable number of arguments
(`path.join`). Both change the function signature M32.3, M32.4 and M32.13
reshape in 0.31.0, so they follow it closely, before the 1.0.0 freeze. The
release also removes what 0.31.0 deprecates (M33.21). A SQL backend for `kvstore` (M33.3) builds on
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
compressed with UPX (M33.23).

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

**Planned.** `sql.open` returns a pool (Go's `database/sql`): connections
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
| `maxIdle` | 2 | Idle connections kept for reuse; more are closed when returned. Above `maxOpen` throws `"runtime"` (Go would lower it silently). |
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

Settle in the entry: the default `maxOpen` (20 lets several processes share
PostgreSQL's 100; measure a `web` app under load); whether `stats` belongs
here or in a later metrics entry; whether `maxIdle` 0 should mean "none
kept" instead of the default (it cannot, under the zero rule, without a
separate flag).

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

**Planned.** **Breaking.** Every form 0.31.0 marks deprecated goes, as M31.27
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
