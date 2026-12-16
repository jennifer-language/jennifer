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
| [M32](#m32---0310) | 0.31.0 | performance groundwork: allocation-free map keys, types and function values without the AST |
| [M33](#m33---0320) | 0.32.0 | generic functions and typed variadics |
| [1.0.0](#requirements-for-100-stable) | 1.0.0 | the requirements for a stable release, the licence terms included |
| [M34](#m34---project-governance-licensing-and-contribution-policy-was-m33) | after 1.0.0, or before the first outside contribution | governance, CLA vs. DCO, contribution policy |
| [M35](#m35---multiplatform-promote-macos--windows-to-supported-was-m34) | after 1.0.0 | macOS and Windows promoted to supported platforms |

---

## M32 - 0.31.0

Performance groundwork and the function model: map keys that allocate
nothing, an engine-neutral runtime (types and function values without the
AST), closures designed on that function reference, single-file
executables on a runtime-only build (`jennifer-rt`), optionally compressed
with UPX, the document speed-ups M31.10 measured (M32.8 to M32.10), struct
field defaults with one name per operation (M32.12, M32.13), JENNIFER.md's
API part generated (M32.14), L203 in included files (M32.15), `web`
routing without repeated work (M32.16) and the handler-taking modules moved
to func literals (M32.17 to M32.19). M32.2 moved to 0.29.0 as M30.48;
M32.5, the HTTP serve loop in Go, was measured and retired.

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

#### M32.6 - `jennifer pack`: single-file executables (was DRAFT#30)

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

#### M32.12 - struct field defaults (was DRAFT#34)

**Done**, except the adoption by library and bundled-module structs, which
comes with M32.13: a Go library declares a default in `types.Field.Default`
(Jennifer source), and `csv.Dialect` is the first module struct to take one.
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
- **Weighed and not chosen:** keeping the rule with a `defaults()` function
  and field assignments (the literal that reads best stays refused);
  extending the exemption to structs under `vendor/` (fixes the upgrade
  break, not the options idiom); an update literal
  (`SortOptions{...defaults(), reverse: true}`), which may still come later
  and composes with defaults.
- **Spelling:** `level as int init 6`, the keyword `def` uses for an
  initial value; `jennifer fmt` keeps `init` on the field's line.
- **Lint:** `L113` reports a missing field only when it has no default
  ("missing field `x` (it has no default)"); a new info-level check, `L206`,
  flags a default equal to the zero value (`init false`, `init 0`,
  `init ""`) as redundant.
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
gained field defaults so `Opts{}` means the default. One difference stays:
`httpd.listen(addr)` skips the buffer-budget check that an explicit
`httpd.Options` argument runs, as `listen` and `listenWith` did.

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

**Planned.** JENNIFER.md, the language reference every deck carries, is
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
  JENNIFER.md about 60 KB, read in one page.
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

Settle in the entry: the index line format.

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

**Planned.** `install(a, app, guard)` takes an entry-program shim,
`func apiGuard(ctx as web.Context) { return webapi.guard($api, $ctx); }`,
whose only job is to bind the built `Api`. With M32.4 `install` builds that
guard itself, a func literal capturing `a`, and the shim goes.

| Now | After |
|---|---|
| `$app = webapi.install($api, $app, apiGuard);` plus the shim | `$app = webapi.install($api, $app);` |
| the guard reads `$api` live, so the `Api` is whatever the top-level variable holds at the request | the guard holds the `Api` as built when `install` ran |
| the module header says "no closures yet" | the header and docs show the two-argument call |

- **Open: the name.** `install` cannot change its arity in place and be
  deprecated for one release (M32.13's reasoning). Either a new name with
  `install` `@deprecated` (L301) until 0.32.0, or the arity change in 0.31.0
  with `jennifer fix` dropping the third argument. Decided before work
  starts; `webapi.guard` stays exported either way, for a program that wires
  the guard by hand.
- **`markInstalled`:** the middleware `install` adds so `guard` knows it
  runs as a route's handler. The literal can tell `guard` directly; whether
  the note is still needed for the hand-wired case is checked then.
- **Tests:** `webapi_test.j` with the new call; an `Api` changed after
  `install` does not reach the guard; a guard literal across the module
  boundary runs the entry program's route handlers in the entry program.
- **Callers:** `apps/registry`, the `webapi` examples and any deck that
  installs an API (grep `webapi.install` across the workspace).

**Requires:** M32.4.

#### M32.18 - `web`: handlers as func literals

**Planned.** `web` already takes handlers as `func` values, so no signature
changes. What changes is how a handler gets its configuration: today a
top-level `def` it reads (and may not write, from a worker task), after M32.4
a value it captures.

```jennifer
func listing(db as flatdb.DB, path as string) as func(web.Context) {
    return func(ctx as web.Context) {
        web.sendJson($ctx, 200, flatdb.get($db, $path));
    };
}
$app = web.get($app, "/decks", listing($store, "/decks"));
```

- **Check first:** a literal handler run on `web`'s worker tasks: its
  captures, the entry program's globals it reads, the `"runtime"` throw on
  assigning one, `web.before` middleware and `web.onError` given as literals.
- **Cost:** a captured value is copied once, when the literal is evaluated
  at route registration, not per request; a `json.Value` or other opaque
  value is shared, not copied. Measured with the M32.16 hello world.
- **Docs:** `docs/modules/web.md`, "Handlers" and "Sharing a large parsed
  document", show the factory form beside the top-level function; the module
  header stops saying "a top-level function".
- **Tests:** `web_test.j` routes, middleware and the not-found handler as
  literals.

**Requires:** M32.4.

#### M32.19 - `args.dispatch`: handlers as func literals

**Planned.** As M32.18 for `args`: `dispatch(r, handlers)` already takes a
map of `func` values, so the API stays. A handler that needs a setting the
program computed before dispatch (a config file, an opened store) captures it
instead of reading a top-level variable.

- **Docs:** `docs/modules/args.md` shows a handler map of literals beside the
  named-function one.
- **Tests:** `args_test.j` dispatches to a literal that reads a capture and
  returns an exit code.

**Requires:** M32.4.

---

## M33 - 0.32.0

What a built-in can do and a user function cannot: take a type parameter
(`lists.sort` over any element type) and a variable number of arguments
(`path.join`). Both change the function signature M32.3, M32.4 and M32.13
reshape in 0.31.0, so they follow it closely, before the 1.0.0 freeze. The
release also removes the `xWith` names M32.13 deprecates; that entry is
added when 0.31.0 is tagged.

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
  empty `[]`) names it: `quicksort[int]([])`. A declared return type
  (M30.21) may use `T` and is checked at each `return`.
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
`os.run`'s optional stdin, `meta.call`); a user function takes a list
instead (`sum([1, 2, 3])`). The homogeneous form fits the language as it is:

- **`...xs as list of T`, last parameter.** The remaining arguments are
  collected into a `list of T` (zero or more); in the body it is an
  ordinary list, so value semantics, borrowing and the frame pool are
  unchanged. Each argument is checked against `T` at the call site; lint
  L109 knows variadic counts from `libsig` already.
- **Spread:** `sum(...$xs)` passes an existing list.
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
