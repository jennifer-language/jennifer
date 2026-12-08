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

#### M31.15 - unknown type names in declarations

**Planned.** Lint resolves a qualified type (`fastq.Read`) against its import
(L114), but not a bare one. A declared type that names no struct or enum in
scope passes lint, and the program starts; it fails only when that
declaration is reached, so code no test runs keeps the error.
Typing 2,317 exported functions from their `@return` tags (L118, 2026-12-08)
produced 23 such types, each a struct of an imported module written without
its alias (`Read` for `fastq.Read`); the gates caught 13.

| Position | Today |
|---|---|
| return type `func f() as Read` | at the first call: `unknown struct type "Read"` |
| parameter `func f(x as Read)` | at the first call: `argument 1 to "f" must be Read, got ...` |
| struct field `inner as Read` | when a value is built: `field "inner" of struct "Box" expects Read, got ...` |
| element type `list of Read`, `map of string to Read` | as the position it is in |

- **L121 unknown-type (warning):** a bare type name that is neither a builtin
  nor a struct or enum of the unit: the file, what it `include`s, and for a
  file that is only included (a deck's `src/topics/`), the file that includes
  it. When exactly one imported module exports the name, the message names
  the qualified form (`` did you mean `fastq.Read`? ``).
- **The interpreter resolves declared types at load:** every type name in a
  signature, struct or `def` is resolved before the first statement runs; an
  unknown one is a load error naming the type and its position, as a
  syntax error is.
- **Tests:** each position above with an unknown bare name reports L121 and
  refuses to load; a topic file's names resolve through the file that
  includes it; a qualified name keeps L114; a program whose only bad type is
  in a function it never calls fails before printing anything.

**Requires:** none.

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
