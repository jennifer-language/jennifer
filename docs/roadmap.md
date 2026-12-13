# Jennifer - Roadmap

Where Jennifer is going: the planned releases up to 1.0.0, what 1.0.0
requires, and the work that follows it: governance and contribution policy
(M33) and the platforms (M34). What has shipped, up to 0.30.0 (M31), is in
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
| [1.0.0](#requirements-for-100-stable) | 1.0.0 | the requirements for a stable release, the licence terms included |
| [M33](#m33---project-governance-licensing-and-contribution-policy-was-m32) | after 1.0.0, or before the first outside contribution | governance, CLA vs. DCO, contribution policy |
| [M34](#m34---multiplatform-promote-macos--windows-to-supported-was-m31) | after 1.0.0 | macOS and Windows promoted to supported platforms |

---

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
