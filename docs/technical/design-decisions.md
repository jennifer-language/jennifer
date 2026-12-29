# Design decisions

Decisions that ship in the language but look, at first glance, like
they conflict with one of Jennifer's eight design stances. Each entry
explains why the feature is *not* the kind of thing the stance was
written to reject. The negative counterpart is
[Rejected features](rejected.md): proposals that *were* turned down
because they did clash with a stance.

When in doubt, the stances table in
[../design-stances.md](../design-stances.md) is authoritative; this file
is the reasoning record for maintainers.

## The `$xs[] = item;` append form

Stance #1 ("one way per thing") normally rejects sugar that creates a
parallel API. `$xs[] = item;` and `$xs = lists.push($xs, item);` do
compile to the same operation, so the form looks suspect under that
rule. It ships anyway because the three properties below set it apart
from the rejected `$i++` / `+=` family.

1. **`$xs[]` re-uses an existing operator slot; it is not a new
   operator.** `$xs[i] = item;` already targets a list position via
   the `[...]` index-write syntax. `$xs[] = item;` extends that same
   operator to one position the existing syntax didn't cover -
   "just past the end" - by passing an empty index. No new token is
   introduced. Compare `$i++`: that proposed a *new* operator (`++`)
   competing with the canonical `$i = $i + 1;`. The bracket form has
   no new token to learn, no precedence to memorize, and no parse
   rule that wouldn't exist anyway.
2. **Index-write semantics, not function-call semantics.**
   `$xs[i] = item;` mutates the binding's list in place.
   `$xs[] = item;` extends that in-place behaviour to the append
   position, where the function-call form
   (`$xs = lists.push($xs, item);`) needs an explicit reassignment to
   commit the new list back into the binding. So the bracket form
   isn't a "shortcut for `lists.push`" so much as the index-write
   syntax growing one more legal position. The two forms have
   different shapes: one is a write statement that mutates a binding,
   the other is an expression that returns a new list.
3. **Write-only; no expression-context footgun.** `$xs[]` cannot
   appear on the right-hand side of any expression - reading "the
   element just past the end" has no meaning and is rejected at
   parse time. `$i++`'s real problem was that pre/post forms differ
   only in expression context, which is where the bugs hid. `$xs[]`
   has no expression context to hide in, so the analogous footgun
   cannot exist.

What this means for `lists.push`: it stays in the language and is
canonical for any context that needs the post-append list as an
expression value (passing it into another call, chaining
transformations). The two spellings are not parallel APIs that do the
same thing in the same context; they fit different syntactic
positions - the bracket form for the in-place write statement, the
function form for the expression value. The same split holds for
`bytes`: `$b[] = byte;` appends in place, and code that needs the
appended value as an expression uses a function (`binary.concat`).

## XOR (`^`) as its own operator

Stance #1 ("one way per thing") would normally argue against shipping
an operator that's algebraically derivable from existing operators -
XOR is `(a | b) & ~(a & b)` in terms of the other bitwise
primitives. It ships anyway because XOR is a CPU primitive with
unique algebraic properties that show up at every use site:

- **Self-inverse**: `$a ^ $a == 0`.
- **Round-trip**: `($a ^ $b) ^ $b == $a` - the canonical reversible
  transform (cheap obfuscation, parity bits, the classic in-place
  swap trick).
- **Bit-toggle**: `$flags ^ $mask` flips exactly the bits set in the
  mask, leaving the rest alone.

Forcing every XOR use site to write the three-operator composition
would be the `a - b` ≡ `a + (-b)` argument: `-` still ships because
the composed form obscures the intent at every call site.

## `len` is a language built-in, not a library

`len(EXPR)` is a reserved keyword and a primary expression in the
grammar, not a function in any library. Stance #2 ("explicit over
implicit") would normally argue that every name should be
explicitly imported - which is exactly what every library obeys
(`use io;`, `use math;`, etc.). The pre-M15.4 design had the
`core` library auto-loaded as the one exception to this rule, so
that `len` could be called without ceremony. M15.4 chose a
different answer: promote `len` to a language built-in so the
exception disappears, instead of preserving the auto-loaded
library.

The case for keeping `core` auto-loaded (not taken):

- Minimal language surface area (one stronger reserved word avoided).
- The auto-loaded library was already justified once; doubling down
  is cheaper than redesigning.
- A future library that wants the same exception ("polymorphic
  structural primitive every program needs") could be added the
  same way.

The case for the built-in (shipped):

- **Stance #2 alignment is now uniform.** Every name a Jennifer
  program reaches for either lives in the language (operators,
  keywords, `len`) or behind an explicit `use lib;`. There is no
  third category. A reader can audit a `.j` file's imports and
  know every external name in scope.
- **No special-case library machinery.** `RegisterGlobal`,
  `globalFnsByLib`, the alias-meaningless-for-globals-only-lib
  rule, the "library 'core' is automatically available" rejection,
  the "skip core from the available-libs error message" filter -
  all of that infrastructure existed to support one auto-loaded
  library. With `len` promoted to a built-in, none of it is
  required.
- **Future polymorphic primitives have a clear home.** If `len`-like
  behaviour ever needs a sibling (e.g. a future `empty(v)`), the
  decision is the same: language built-in or topic library, not
  "expand the auto-loaded list."
- **No `core` to keep tightening.** M15.1 moved `JENNIFER_VERSION`
  out of `core` into `meta`; the charter discussion ("what
  qualifies for `core`?") had already started chipping at the
  exception. Removing `core` entirely closes the question instead
  of arguing it indefinitely.

Tradeoffs accepted:

- **Another reserved word.** `len` is now a keyword - users can't
  define `func len() {}`. The same restriction existed under the
  old model (the M5-era "shadows builtin" runtime check), enforced
  one phase later.
- **Migration churn for any out-of-tree code.** Source that wrote
  `use core;` errored with a friendly migration hint (since dropped:
  it is now the ordinary "unknown library" error); sources that
  defined `func len()` get a parse error pointing at the keyword
  rename. Pre-1.0 covers both.

`RegisterGlobal` / `RegisterGlobalConst` remain on the interpreter
as exported API for compatibility, but no shipping library calls
them; the in-tree consumer is gone. A later cleanup pass removes
the infrastructure once the M10 collision-rule tests that exercise
it migrate.

## Half-open ranges

A range `start..end` (and the stepped `lists.range(start, end, step)`) is
half-open: `1..100` yields `[1, 2, ..., 99]` (99 elements; 100 excluded). The English-reading
stance Jennifer has applied to syntax (`repeat ... until`, word
operators, `as` / `init` / `in`) would argue for the closed form -
"from 1 to 100" in English includes 100. That stance is deliberately
not extended to value-generating runtime operations.

The English-reading argument applies cleanly to *syntax*, which is
read once when learning the language. A range's *value* is what
matters at every use site, and the cost
of getting it wrong is paid every time the user composes ranges,
partitions an iteration, or aligns a range with indexing. The
half-open form makes those operations easier; the closed form makes
the range read more naturally in isolation. Jennifer picks the
operation-friendly form.

The case for half-open:

- **Index alignment.** `0..len($xs)` yields exactly the
  valid 0-based indices for a `len($xs)`-element list. Closed
  would force `0..len($xs) - 1` - the off-by-one trap
  the half-open form was invented to eliminate.
- **Composability.** `lists.concat(a..b, b..c)` is exactly `a..c`. Partitioning a range at any point
  composes cleanly with no duplication and no `+1` adjustment.
  Closed would either duplicate `b` or require
  `b + 1..c` on every partition.
- **Stepping uniformity.** Half-open stepping is always "emit while
  inside the open end" with no "did the step land?" question. The
  user never has to reason about whether `end - start` divides
  evenly by `step`.
- **Consistency with slicing.** Slices (`$xs[a..b]`) and 0-based
  indexing are half-open. A closed range would be the only exception,
  a special case every user has to remember.
- **CS-tradition languages all picked half-open.** Python `range`,
  Go slice indexing, Rust `..`, C++ STL iterators `[begin, end)`,
  JavaScript libraries. The "natural-syntax languages picked
  closed" framing is misleading: Ruby ships *both* (`..` closed,
  `...` half-open), Swift ships *both* (`...`, `..<`), Kotlin
  ships *both* (`..`, `until`). When you can ship only one because
  of stance #1, half-open is the more general choice - closed is
  recoverable as `start..end + 1`, but the composition
  and index-alignment properties of half-open are not recoverable
  from closed.

The English-reading stance still wins for syntax (it costs nothing
at runtime), but it's the wrong tie-breaker for a value-generating
operation that's about behaviour, not prose. This entry exists to
record the call for future tie-breakers: when an operation's
semantics matter at every use site, the operation-friendly form
beats the prose-friendly form.

There is deliberately no closed variant (`lists.rangeInclusive`
or similar): stance #1 rejects parallel APIs, and the closed form
is recoverable as `start..end + 1` when the user wants
"count 1 to N inclusive." A single-bound form with a default start
(`lists.range(end)`) is also not shipped (stance #2: explicit over
implicit).

## The `sql` library's heavyweight driver dependencies

Jennifer states a dependency-free discipline for the library layer: every
standard library is pure-stdlib, the carve-outs being `gopkg.in/yaml.v3`
(a parser too big to hand-roll), the CLI-scoped `golang.org/x/term`, and the
Go project's own `golang.org/x/crypto` and `golang.org/x/sys`. The
`sql` library breaks further: it takes two **real dependency trees** -
`go-sql-driver/mysql` and `jackc/pgx` - which looks like a clear violation.

It ships anyway, for these reasons:

- **Both drivers are pure-Go.** No cgo, so static builds, cross-compilation, and
  the best-effort macOS / Windows artifacts stay clean. The one *embedded* engine
  that would need a multi-MB, TinyGo-hostile dependency - SQLite - is excluded and
  parked in [horizon](../horizon.md) behind a build tag, precisely to keep this
  line from being crossed casually.
- **The deciding factor is correctness maturity, not convenience.** MySQL and
  Postgres are open TCP wire protocols, so a client *is* writable in pure Jennifer
  (the same shape as `redis` / `imap`). But the mature drivers have absorbed a
  decade of protocol long-tail - every auth plugin (`caching_sha2_password` /
  the RSA path, SCRAM-SHA-256), charset handling, NULL semantics, multi-result
  sets, server-version quirks - that a hand-rolled `.j` client would re-derive one
  edge case at a time. For databases users depend on daily, that maturity is worth
  the dependency; the auth crypto becomes the driver's problem, not the language's.
- **It is not a performance concession.** A database client is latency-bound
  (network round-trip + server execution dominate); client-side decode is the cost
  center only when streaming 10^5+ rows, a bulk workload Jennifer is the wrong tool
  for regardless of driver. So this is not "reach for a fast Go library" - it is
  "reach for a *correct* one".
- **It is TinyGo-clean by construction.** The build-tag split (`sqllib_std.go`
  imports the drivers, `sqllib_tiny.go` stubs them) means `jennifer-tiny` never
  compiles the trees; the language stays TinyGo-clean and the interpreter core is
  untouched.

The precedent (`yaml`) took one pure-Go dependency for a parser too big to
hand-roll; `sql` extends the same judgment to a client too intricate to hand-roll
*correctly* for engines people trust with production data. The bar stays high: a
new heavyweight dependency needs this same "correctness maturity that a hand-roll
would re-derive slowly and get subtly wrong" justification, not mere convenience.

## Per-goroutine call-depth counter (concurrent `web` dispatch)

Turning the `web` framework from serial to concurrent request handling looked
like a one-line change: wrap each request in a `spawn`. The naive version worked
- a fast request issued mid-way through a slow handler dropped from ~1700 ms to
~3 ms - but `go test -race` reported a data race on the call-depth counter.

The call-depth guard (the `RecursionError` analogue that raises a catchable
error before the Go goroutine stack overflows fatally) counts nested function
calls. It originally lived as a plain `int` on the per-goroutine **root env**
(`i.global` in serial code, a `spawn` snapshot's globals frame inside a spawn),
which is correct for ordinary spawn bodies: each snapshot is a distinct root, so
parallel spawns never share the counter.

Handler dispatch breaks that assumption. A handler is dispatched through
`meta.callMain` into the **entry program's** interpreter, and `CallMethodWith`
re-roots the handler frame at that interpreter's *shared* `host.global`. So the
counter a handler's nested calls bump is `host.global`'s single field - and
several `spawn`ed workers dispatching handlers into the one shared host all
increment it at once. The value-semantics guarantee that makes ordinary spawns
race-free ("each spawn deep-copies its scope") does **not** extend across the
`meta.callMain` boundary, because the whole point of that boundary is to reach
the *shared* entry program, not a copy.

The fix makes the counter a `*int` **threaded down the logical call chain**
rather than read off whatever root a frame happens to sit on. (It is now a
field of the goroutine's `CallChain`, which also carries the profiler's
accumulator and the allocation budget.) `evalCall` stamps
the caller frame's counter onto the callee frame (`callFrame.depth = env.depth`)
instead of reading `effectiveGlobal`'s shared one, so a chain shares one counter
while concurrent chains stay isolated.

The first cut of this minted a *fresh* counter at each cross-interpreter dispatch
entry (`CallMethodWith`) - which is race-free, but wrong in a subtler way that an
adversarial review caught: it **reset the depth at every boundary crossing**, so
recursion that bounces through a dispatch builtin (`meta.call` self-recursion, a
handler that re-dispatches itself via `meta.callMain`, a module function that calls
back into the host) never accumulated past a single crossing and grew the Go
stack unbounded - converting a **catchable** "call stack too deep" error into a
**fatal, unrecoverable** Go stack overflow (a whole-process crash, e.g. a web
handler taking down the entire server). A fresh counter per crossing is the wrong
knob precisely because the milestone's own step-2 note warned "must NOT reset
depth in a way that breaks meta.call recursion detection."

So the counter is instead **threaded across the dispatch boundary too**, not
reset. `dispatchModuleMethod` passes the consumer's `env.depth` into the module
interpreter's `callMethodWithDepth`; the `meta.call` / `meta.callMain` builtins
carry the caller's counter through `BuiltinCtx.Depth` into
`CallByNameWithDepth` / `CallHostWithDepth`; and those dispatch entries increment
it (a crossing adds Go frames like any call). Only a genuine root entry with no
caller chain - the CLI invoking the entry program, a `testing` harness - mints a
fresh counter. The caller's counter is always goroutine-local (a spawn worker's
own, or `i.global`'s for the main goroutine), so threading it keeps concurrent
chains isolated *and* lets a single logical chain accumulate across every
boundary. The result is strictly better than the pre-change reach: recursion that
bounces purely through `meta.call` (never guarded before, because those builtins
bypassed `evalCall`'s increment) is now catchable too.

Two consequences. First, the audit that gated the change (run
under `-race`): the *other* shared interpreter state a concurrently-dispatched
handler can reach is safe - the map hash-index is built only on an indexed
*write* (a read never mutates the shared value), the resolver's
`CallExpr.Method` / `Fn` caches are stamped single-threaded before any spawn and
only read afterwards, the profiler's collector is mutex-guarded (and off the
serve path anyway), and `diagReq` is atomic. Second, handler workers run against the live host
globals (no per-goroutine snapshot across `meta.callMain`), so a handler that
**writes** a top-level variable of the entry program would race another. A task
started inside a module may therefore only read the host globals: a write
throws ("a task started in a module cannot change the main program's global"),
and per-request mutable state belongs in the request/response, a `kv` store or
a channel (see [re-entering the entry program from a
task](interpreter.md#re-entering-the-entry-program-from-a-task)).

## The `orm` module maps rows as `map of string to string`, relations via a side `Result`

The `orm` module is a **Data Mapper**: a row is a `map of string to string` keyed
by column name, not a user struct, and `orm.load` returns eager-loaded relations
in a separate `Result` holder rather than nesting them into the row map. Both look,
at first glance, like they fight stance #4 (rich, honest types) - why hand back
stringly-typed maps instead of typed records?

Because the language has **no struct reflection**. A generic mapper cannot
populate an arbitrary user struct field-by-field at runtime (there is no way to
enumerate a struct's fields or set one by name), so a typed-row API would have to
be hand-written per table by the caller - which is exactly what the caller does
today by reading `row["name"]` and rebuilding a typed value explicitly. The map is
the honest shape for "a row of unknown-at-compile-time columns": the database
coerces the string values to column types, and values bind only through
placeholders, so the safety story is intact. A typed-struct row form is recorded
as [rejected](rejected.md) (it needs the missing reflection), to revisit if the
language ever grows field reflection.

The **side `Result`** falls out of the same constraint. A `map of string to
string` is homogeneous - it cannot hold both scalar columns *and* child-row lists
without becoming a heterogeneous `map of string to any`, and Jennifer has no `any`
(that is the [json.Value](../libraries/json.md) opaque-tree decision restated). So
eager-loaded associations live in an identity-map-style `Result` read through
`orm.related` / `relatedOne`, keeping the row map a clean scalar record. It is the
same "no language-level top type; walk heterogeneous data with explicit
accessors" stance the `json` / `toml` / `yaml` libraries take.

## Scientific-notation float literals

Stance #1 ("one way per thing") normally rejects a second spelling for a value
that already has a canonical form, and `1.5e3` / `1500.0` are, on their face,
exactly that. Scientific notation ships anyway, for the same three reasons the
hex / octal / binary integer literals do (which stance #1 also let through):

1. **A notation that carries domain intent is not a parallel API.** `0o755` says
   "permission bits", `0xDEAD_BEEF` says "bit pattern", and `6.022e23` says
   "physical magnitude" - each communicates something the plain-decimal form
   does not. Stance #1 rejects parallel APIs for the *same job* (`$i++` vs
   `$i = $i + 1`), not multiple notations that each read as a different kind of
   quantity. If hex-for-ints passes, exponent-for-floats passes by the identical
   argument.
2. **For a whole class of values there is no other practical form.** `1e-300`
   cannot be written with a decimal point (300 zeros), and tiny p-values /
   physical constants are everyday values for the `math` special functions and
   the `stats` distribution / inference layer. So the notation is
   *enabling*, not merely convenient - the redundant-looking mid-range
   (`1.5e3`) is the minority case.
3. **It closes a round-trip gap rather than opening one.** The interpreter
   already *prints* exponent form for extreme magnitudes (`math.pow(10, 21)`
   displays as `1e+21`, `1e-08`, `...e-301`) but, before this, could not parse
   that spelling back - a literal it emits was a syntax error on input. Adding
   the literal makes output readable back as source, which serves the
   "strict / no surprises at boundaries" stance (#4), not undermines it.

Mechanically it is a lexer-only change (`readNumber` scans an optional
`[eE][+-]?digits` suffix; the exponent alone makes the token a `FLOAT`), additive
and non-breaking (`1e10` was a juxtaposition parse error before), and strict at
the edge: an overflowing exponent (`1e400`) is a positioned parse error via the
parser's existing `strconv.ParseFloat`, never an `Infinity`.

The magnitude boundaries are deliberately **asymmetric**, and this is not an
oversight in the strictness. Overflow (`1e400`) errors because it produces
`Infinity`, a non-finite value stance #4 bans outright (the same reason
`math.pow` rejects an infinite result). Underflow (`1e-400`, below the smallest
denormal ~`5e-324`) rounds to `0.0` with no error, because `0.0` is a *finite,
correctly-rounded* value - a real number that behaves normally downstream, not
the "NaN / silent garbage" the stance is written against. Erroring on it would
misapply the stance (a finite zero is not non-finite), diverge from every
IEEE-754 language (Python / C / Go / JS all yield `0.0` there, none error), and
buy nothing: a program that then divides by the underflowed `0.0` hits the
existing division-by-zero error anyway. So the rule is precisely "reject the
non-finite (`Inf` / `NaN`), accept a finite result" - applied consistently, the
tiny side stays a value and the huge side is the error.

## String interpolation owns `{}`; the template libraries move to `%name%`

String interpolation (M24.19) makes an unescaped `{expr}` inside a cooked `"..."`
string an evaluation slot. That reserves `{}` for the language, and it *appears* to
violate stance #1 (one obvious way) twice - once by adding a second way to build a
string beside `+` concatenation, and once by colliding with the `{name}`
placeholder markers `intl` and `validate` used. Both are reasoned below.

**Why interpolation despite `+` already existing.** Concatenation and
interpolation are not the same job. `+` joins two *strings* and requires an
explicit `convert.toString` on every non-string operand; interpolation places a
*value beside its label* and stringifies in place. The recurring real-world shape -
`"user " + convert.toString($name) + " has " + convert.toString($count) + " items"`
- is exactly what interpolation removes: `"user {$name} has {$count} items"`. It is
sugar (it lowers to concat + `convert.toString`), so it adds no new semantics, and
the toolchain still sees each slot as ordinary code (the resolver, `lint`, and
`profile` all descend into it). The `f"..."` opt-in prefix was rejected
(`rejected.md`): the cooked / raw delimiter split already is the opt-in, so a raw
`'...'` string is the "no interpolation" form.

**Why the template libraries move off `{}` to `%name%`.** Two libraries used a
`{name}` placeholder for named substitution - `intl.tr` and the `validate` module's
`localize`. Once a cooked `"..."` interpolates, a template written as a cooked
string (`"Hello, {name}"`) would try to evaluate `{name}` as an expression (and
error on the undefined `name`). The fix keeps the language feature primary and
moves the two *secondary* libraries to a brace-free **`%name%`** marker (with `%%`
escaping a literal `%`), fully decoupled from interpolation and its `\{` escape - a
`%name%` template then reads the same in a cooked or a raw string. A sweep
confirmed these were the only two `{name}`-placeholder consumers (JSON / TOML / YAML
braces are serialization, `io`'s `%a` braces are output delimiters). This is a
pre-1.0 break to shipped libraries, taken because the language owning `{}` is worth
more than a shipped library's marker syntax; see the M24.19 milestone.

## `markdown.toPdf` is folded into `markdown`, not a separate module

M24.21 added Markdown -> PDF layout. The question was where it lives: a separate
`mdpdf` module over `markdown` + `pdf`, or folded into one of them. It is **folded
into `markdown`** as `toPdf` / `renderPdf`, beside the existing
`toHtml` / `toAnsi`.

The argument *against* folding is real and was measured. `markdown` gains
`import "./pdf.j"`, which pulls in `pdf` plus the `font` TrueType parser, so
**every** `markdown` import - even a `toHtml`-only program - now loads ~2,700 extra
lines of `.j`. Indicative cost on one machine: import time roughly doubles
(~24 ms -> ~48 ms) and peak RSS grows ~6 MB (+37%). It is a one-time, per-process
**import** cost, not a per-render one (`toHtml` runs at the same speed either way) -
but it is a permanent tax the common case pays for a feature the rare case uses.

Folding into `pdf` instead was rejected outright: it inverts the layering (a
low-level PDF writer would embed a markup parser) and would tax every `pdf` user
with `markdown` + `html` + `ansi`.

`markdown` was chosen anyway because it is **already a multi-format renderer** -
`toHtml` and `toAnsi` set the precedent, and `toPdf` is the third output, so
one import and one namespace give a caller every rendering path
(`markdown.toHtml` / `toAnsi` / `toPdf`). The unified, discoverable surface was
judged worth the import tax; a program that needs `markdown` without PDF and cares
about the few-ms / few-MB cost can take the single `.j` file and strip the `pdf`
import. See the M24.21 milestone.

## Library signatures are a side table, not part of registration

M28.9 needed a static signature (arity, argument types, return type) for every
library builtin so `jennifer lint` can check a library call the way it checks a
user function call. The obvious home is the registration call itself
(`RegisterNamespaced(lib, name, fn, sig)`), which keeps a signature beside its
implementation and can never name a builtin that does not exist.

It lives instead in **`internal/libsig`**: one file per library, a text block of
`name(T1, T2?, T3...) R` lines in Jennifer's own type syntax. The reasons:

- **The binaries do not pay for it.** Only `lint` reads signatures, and `lint`
  is not in `jennifer-tiny`. A signature argument on `RegisterNamespaced` would
  be parsed or stored by every `Install` in every interpreter (every module
  sub-interpreter included) of every run, for a tool most runs never invoke.
- **Registration stays a name and a function.** Some 600 call sites keep one
  shape, and a builtin's own runtime checks remain the authority on what it
  accepts. The table states what lint may assume, a deliberately looser claim:
  a signature is never stricter than its builtin (`any` where a shape is
  uncertain), because an over-narrow line would turn a working call into a false
  finding.
- **Drift is a test failure, not a silent gap.**
  `TestLibsigCoversInstalledBuiltins` compares the table with what `InstallAll`
  registers - every builtin has a line, every line a builtin, every line parses,
  every library type it names is registered - which gives the side table the
  "cannot name a missing builtin" property the registration form would have had.
- **It reads as documentation.** A block of one-line signatures per library is
  the shape editor tooling and generated reference pages want, without
  reflecting over Go code.

The cost is one more file to touch when a builtin is added or its arity changes;
the coverage test names the missing line.

## Struct field defaults and the literal rule

A struct literal names every field that has no declared default, so a
forgotten field is a load-time error, not a silent zero. A field may declare
one, `level as int init 6`, and a literal may then leave it out:

| Rule | Why |
|---|---|
| A default is per field and optional | the zero value (`false`, `""`, empty, the first variant) is the right default for most fields |
| `init` with the zero value is not redundant | it makes the field optional in a literal, where a field without `init` must be named: `level as int init 0` says the zero is the intended default. A lint check that flagged it as redundant (`L206`), with a `jennifer fix` rewrite dropping it, was removed before release, since dropping it turns a literal that leaves the field out into a load error |
| It is a constant: a literal, a `def const` or a field of one, an enum variant, or a list, map or struct literal of those, checked at load | it is fixed before the program runs and the same in every module that builds the value; a call or variable would run at an unknown time, in an unknown scope |
| `def x as T;`, a literal leaving the field out, and an omitted options argument all use it | one value for "made without the field" |
| It is evaluated in the module that declares the type | a `def const` it names means what its author wrote, whatever the importer defines |
| An explicit value, `0` included, is kept | a real zero (no compression, depth 0) can be asked for; a zero that means "the default" cannot |
| A field added with a default does not break a literal written before it | a deck can add an exported field in a minor release |

The literal rule assumes the author controls both the type and its literals. For
a **library** struct (`net.Datagram`, `os.Result`, `archive.UnpackOptions`) the
author does not: the library adds fields as it grows, and each addition broke
every literal of the type in user code. Adding `truncated` to `net.Datagram`
did exactly that to a downstream test that built a fake datagram, at load, for a
change that was no break at all for code reading the struct.

So a library struct literal may leave any field out, and the field takes its
declared default, else its zero value - the value `def d as net.Datagram;`
gives it. Reasons this does not give up what the rule protects:

- **It adds no new behaviour.** Zero-declaring the type and assigning fields
  was always legal and yields the same value; the literal is the shorter
  spelling of it.
- **The typo check stays.** An unknown field is still an error at load, so
  `os.Result{exitCod: 1}` is caught exactly as before.
- **User and module structs keep the full rule** for fields without a
  default. There the author owns both sides, and "forgot a field" is the bug
  worth catching. A module is code the
  importer vendors or pins and can update its literals with; a library ships
  inside the interpreter and changes under the program on upgrade.
- **Except a module in the system module directory.** A bundled module (the
  `modules/` that ship with Jennifer) ships with the interpreter exactly as a
  library does and changes under the program on upgrade, so its structs get the
  library exemption. Adding `leeway` to `jwt.Policy` showed why: every
  three-field literal failed on the new build and the four-field one on the
  old, so a project tested against both had no literal it could write. The test
  is where the file lives (its canonical path is inside the system module
  directory), not how it was imported, so a local, `-I` or vendored module stays
  strict, and so does a bundled module's literal of its own struct. `jennifer
  lint` follows suit: `L113` reports only an unknown field in such a literal,
and elsewhere a left-out field only when it has no default.

The precedent is `Error`, whose literal could already leave out its location
fields. The alternatives were weaker: a documentation note that library structs
may grow (true, but still breaks the code), and a lint nudging authors towards
zero-declare plus assignment (a workaround the language should not need).

## Core names spelled like a keyword

Stance 8's catalogue says no library function is spelled like a keyword
(`bitAnd`, not `and`). Fourteen core names are: `lists.map`, `json.map` /
`json.list`, `toml.map` / `toml.list`, `yaml.map` / `yaml.list`, `cbor.map` /
`cbor.list`, `msgpack.map` / `msgpack.list`, `fs.list`, `os.spawn` and
`asn1.null`. They stay. `channel.len` was one: it became `channel.size` in
0.29.0 (a container counts its items with `size`) and was removed in 0.30.0.
`strings.repeat` was another: when `lists` needed the same operation (0.27.0), the pair was named
`replicate` in both libraries instead, and `strings.repeat` was removed in
0.28.0.

They are the most used names in the library: renaming them would touch nearly
every program and every deck for a gain no reader has asked for. The parser
reads a keyword after `.` as a name, so they are never ambiguous, and each one
names exactly what its keyword means (`json.map` makes a map, `fs.list`
lists a directory). The rule holds for every new name: the conventions survey lists
these fifteen as recorded exceptions, and anything else spelled like a keyword
is a finding.

`cbor` and `msgpack` (0.29.0) joined the list with the `json` API they share,
name for name, through the one document tree all five decoders build: a
program moves between formats by changing the library name, and their `map` /
`list` build a map and a list as `json`'s do. Naming only these two
differently would break that promise to keep a rule whose reason, a new name
that reads like a keyword, does not apply.

## Error kinds outside a module's own

The catalogue asks a module to throw its own kind or a generic one. Three
modules throw another, on purpose:

- **`mcp`** throws `jsonrpc.RpcError` (kind `"jsonrpc"`) from its HTTP
  transport. MCP is JSON-RPC: a caller already handles `RpcError` for every
  error the server returns, so a failed HTTP exchange arrives as the same type
  (`reason` says which) instead of a second one to catch.
- **`pop`** throws `"pop3"` for the server's refusals and `"pop"` for its own
  guards, both as one `pop.PopError`. The protocol's name and the module's
  differ; both kinds were released, and a kind keeps its name.
- **`s3presign`** throws `"s3"`, as its own `s3presign.S3Error`. It is the
  local half of `s3` (M29.17): the same client and the same checks, so a
  caller that moves a presign from `s3` to `s3presign` keeps its catch.

## `lists.sortWith` takes a comparator, not options

The catalogue's `xWith` takes one options struct. `lists.sortWith(xs, cmp)`
takes a comparator function: "sort with this order" is the name every
language uses for it, and the only thing a sort is ever tuned with is its
order. An options struct holding one `func` field would add a literal to
every call and a type to learn, for no second field. The conventions survey
lists it as a recorded exception.

## Parsers' fixed safety bounds

The catalogue lets a caller lower every cap on outside data. A parser's
safety bounds are the exception: the source size, nesting depth and node or
cell count of `markdown`, `myst`, `rst` and `html` are fixed. They exist so a
hostile document cannot exhaust the stack or memory, are set far above any
real document, and lowering them buys a caller nothing a size check on the
input does not. Each is a constant listed with its value on the module's
page, and reaching it throws `"limit"` like any cap. A bound on what a
caller asks for (rows walked, pixels rendered, messages queued) is not a
parser's safety bound and stays an option.

The same holds for the per-record bounds of three modules, each a constant
far above real data while the whole input keeps a cap the caller sets:

| Bound | Value | The caller's cap on the whole |
| --- | --- | --- |
| `csv.MAX_RECORD_BYTES`: one record | 16 MiB | the input the caller reads |
| `sse`: one line, or one event's data | 16 MiB | `Options.maxBytes` of the stream (64 MiB) |
| `doctree.fromJson`: nesting depth, nodes | 200, 500,000 | `json.decode`'s option caps, applied when the JSON was read |

A bound that only a malformed document reaches is not a cap either: `rst`
follows a substitution through at most 8 levels and an indirect target
through at most 20, and only a cycle goes further. Reaching one reports the
cycle as the parser's own diagnostic (kind `"rst"` under `strict`), with
both values listed on the module's page.

## Weak algorithms by name, never by default

A security library could drop every broken or outdated algorithm. Some
stay in `crypto` and `hash`, because a protocol or format Jennifer has to speak fixes them:
SCRAM-SHA-1 derives with PBKDF2-HMAC-SHA1, older formats wrap keys with
RSA-OAEP-SHA1 or encrypt with AES-ECB, Git and ETags name objects by SHA-1.
Refusing them would not make those peers safer, only unreachable. The rule
that keeps them from being picked by accident:

| Rule | How it holds |
| --- | --- |
| Offered by name only | The algorithm is always the caller's first argument (`crypto.deriveKey("pbkdf2-sha1", ...)`); there is no default to fall back to. |
| Never a default | No function, option or module picks a weak algorithm for the caller; a bundled module uses one only where its protocol requires it. |
| Tagged where names are listed | Every unknown-name list writes `(weak)` after it (`"rsa-oaep-sha1" (weak)`); `hash` writes `(non-cryptographic)` after `md5` / `sha1`, which it offers for checksums. |
| Documented with what requires it | The library's page lists each weak name and the protocols that need it. |
| Dropped where nothing needs it | `md5` is a `hash` name but not a key-derivation hash: no protocol derives a key with it. |

A weak name stays until the protocols that need it are gone; it is not
deprecated for being weak.

## `encoding` carries registered character sets only

`encoding.encode` / `decode` take a codec name, so any byte-to-text variant
could be added as one more name. Each would be small; together they would
turn the library into a catalogue of private formats. The line:

| Rule | How it holds |
| --- | --- |
| Registered sets only | A codec is a character set registered with IANA or specified by WHATWG or an RFC (UTF-8 / 16 / 32, ISO-8859-*, Windows-125x, Mac OS Roman, EBCDIC code pages). |
| No format-private variants | An encoding that exists only inside one file or wire format (Java's Modified UTF-8 in `writeUTF` streams and class files, CESU-8, WTF-8) is decoded by the code that reads that format, usually its deck: the variant comes with the format's own framing anyway (Java's 2-byte length prefix). |
| Strict codecs stay strict | A variant is never accepted by loosening a registered codec: `"utf-8"` keeps refusing overlong forms and encoded surrogates. |

Such a decoder is a short loop over `bytes` that rewrites the variant's
special forms and hands the rest to `"utf-8"`.

## Return types are optional

A function may declare what it returns, `func parse(s as string) as Tree`
(M30.21); one that does not returns what it returns, and the use site
(`def t as Tree init parse(s);`) checks the value.

| Why optional | |
| --- | --- |
| Existing code | Every program and deck written before 0.29.0 runs unchanged. |
| Where it pays | The public surface: lint L118 (info) reports an exported function without one, and the bundled modules declare theirs. A script's helper gains little. |
| No inference | An undeclared result is not inferred: the declaration is the contract a caller reads, and lint (L111) and `docblock` take the type from it. |

Whether a return type becomes required is decided at the 1.0.0 cut.

## `plugin` is a second module loader

`import` takes a string literal and loads before the program runs, so the
set of modules is known before it starts, and lint checks calls into
them. A program that loads plugins named in a config file or found in a
directory needs a path computed at run time. That is `plugin.load(path)`, a
library, not a dynamic form of `import`:

| Rule | How it holds |
| --- | --- |
| `import` stays static | Its argument is a literal, so every module a program imports is known before it runs. |
| Dynamic loading is visible | Only a program with `use plugin;` loads code at run time. |
| An ordinary module | The same resolution, requirement header check and run-once cache as an `import`; loading a file twice returns the same module. |
| Reached by name | `plugin.function(m, name)` returns the export as a `func` value, typed by the binding it is stored in (`def f as func(string) as string init ...`); `plugin.constant` returns a constant. There is no `plugin.call`: an export is called as any `func` value is. |

## A `func` signature belongs to the binding

`guard as func(string) as bool` checks a function where it is bound and each
call through that binding:

| Rule | Why |
| --- | --- |
| A user function that cannot fit is refused where it is bound (`def`, assignment, argument, element, field) | A mismatch is found at the line that makes it, not at the first call, which may be far away or never come. |
| A builtin, or a function without a declared result, is checked at each call | Its types are not known to the binding. |
| Storing the value in a plain `func` drops the check | The check is the binding's type, as for any other declared type; a value does not carry the type of a variable it was once in. |
| A wrong result is kind `"result"`, from a signature and from a function's own `as T` alike | The function broke its contract however it was called, so a caller (a module running a callback) catches one kind. |

## The debugger and the allocation budget see moves

Copy elision (M30.2, M30.5, M30.29) changes no result: a value is taken
without a copy only where nothing reads the old binding again. Two tools look
below the program's results and see the difference:

| Tool | What it shows | Rejected alternative |
| --- | --- | --- |
| Debugger | A variable whose value was taken is `<moved>`, and `print` refuses it. | Showing the value: it is the new owner's, which may since have changed it, so the debugger would show a value the program never had there. |
| `task.setAllocBudget` | Counts the copies the interpreter makes; an elided copy is not counted. | Charging a move as a copy: the budget would stop a task for memory it never allocated. |

So a budget's count can fall when a release elides more copies; it is an
estimate of what was built, not a figure to pin a test to. One gap is known:
a field moved into a returned literal is still counted as a copy.

## Module tasks read the host's globals live (M30.17)

A task that reaches the entry program through a module (a `web` handler, a
`jsonrpc` method, `meta.callMain`) reads the host's globals live and cannot
write them; a write throws `"runtime"`. A snapshot per module task, like the
one a task spawned by the entry program gets, was rejected: the snapshot is
taken at spawn, when nothing knows which globals a handler will read, so
every request would deep-copy every global. State a handler changes goes into
a `kv` store or over a channel.

## A func literal copies its locals and reads globals live (M32.4)

A func literal copies the enclosing locals and parameters its body reads
when the literal is evaluated, read-only in the body, and reads top-level
globals live, as a named function does. The same `$x` is therefore a
snapshot when `x` is a local and a live read when it is a global.

| Why | |
| --- | --- |
| Locals are copied | Value semantics: no binding is shared between two scopes. A live capture of a local is the reference-capturing closure [rejected.md](rejected.md#reference-capturing-mutable-capture-closures) refuses. |
| Globals are read live | They are the program's shared state, read live by every function; a literal handed to `web` or `args.dispatch` sees the configuration the program set, as a named handler does. |
| Not a snapshot of globals too | One model for both kinds of name, but a literal would then differ from a named function reading the same global, and a long-lived handler would keep a stale configuration. |
| Not refused | Reading a `def` global from a literal is the common case for handlers; refusing it would push every such handler back to a named function. |

A literal writes neither: a captured name is read-only, and a module task
cannot change the entry program's globals (M30.17).

## The optional last parameter is one struct (M32.13)

A function may end in `opts? as T`: left out, the parameter is `T` made
without fields, its declared defaults else zero values, the same value as
`def o as T;`. The slot is the one place optional arguments are allowed.

| Why | |
| --- | --- |
| A struct only | Left out, it has one meaning (the struct made without fields); an optional `int` or `string` would need a sentinel and turn tuning back into positional arguments, which conventions.md moves into the options struct. |
| Last, and one | The call's argument count then says which form it is; two optional slots, or one before a required parameter, would make a call ambiguous. |
| Not named parameters | One more call syntax ([rejected](rejected.md#named-parameters-fa-maxdepth-10)); a struct literal already names each setting at the call site, and a struct can be kept and passed on. |
| Replaces `xWith` | One name per operation: `x(a)` and `x(a, T{})` are one function, and the old `xWith` names are gone (M33.21). |

## A variadic parameter collects, or takes a list, not both (M33.2)

`func f(a as int, ...xs as list of int)` collects the arguments after `a`;
`f(1, ...$list)` passes a list in their place.

| Why | |
| --- | --- |
| The declared type is the list | The body sees an ordinary `list of T`; nothing in value semantics, borrowing or lint needs a second kind of parameter. |
| No `f(1, 2, ...$rest)` past the first | A spread is one argument for one parameter, so it is borrowed or copied like any list, and a wrong type is reported as one. Mixing would build a new list the call site can build visibly. |
| Not next to an optional parameter | Either one makes the last arguments positional by count; with both, a call cannot say which it filled. |
| A variadic function fits fixed signatures | `func(int, int) as int` promises calls with two ints, which `sum` takes. A variadic signature may be called with any count and with a spread, so it needs a function that is variadic in the same place. |
| Library functions take no spread | A Go builtin declares no element type a list could be checked against, and several (`io.printf`, `sql.exec`) take values of mixed types, which no list holds. |

## A builtin may end in one optional data argument (M32.27)

A built-in library function (Go, `internal/libsig`) may end in one optional
argument that is data, not tuning: a prefix, a path, an offset, a fill
byte. Left out, it takes a neutral value under which the call means what it
says without it: `kv.keys(store)` and `os.listEnv()` list everything (an
empty prefix), `asn1.get(v)` is the node itself (an empty path), `binary.indexOf(b,
sub)` searches all of `b`. A bundled or deck module is `.j` and follows the
user-function rule: its only optional parameter is the options struct.

| Why | |
| --- | --- |
| Data, not tuning | Tuning (a cap, a mode, a timeout) still goes in the options struct (conventions.md); what the call works on stays an argument, as the subject does. |
| A neutral value, not a sentinel | An empty prefix or path, or the end of the input, is the value the call already means; nothing reads "not given" as a special case. A setting with no such value belongs in the options struct. |
| Builtins only | User functions get the struct slot alone ([above](#the-optional-last-parameter-is-one-struct-m3213)): a general optional `int` or `string` would need a sentinel. The gap between the two is recorded here rather than closed: closing it from the builtin side would turn about 80 signatures into options structs for no caller's benefit. |
| Where it already was | About 80 builtin signatures used it before it was written down (`asn1`, `cbor`, `binary`, `kv`, ...); `binary.indexOf` ends in two, from before this record, and a new one takes one. |

## What an explicit zero means (M32.12)

A field's zero (`0`, `""`, `false`, empty) means one of three things, and
the struct says which:

| Field | Explicit zero | How the struct shows it |
| --- | --- | --- |
| A setting with a declared default (`heap.Options.order` `"min"`, `serial.Options.baud` 9600) | refused: an invalid value | `init` on the field (hover, `jennifer doc`, `symbols.json`) |
| A cap or deadline (`maxBytes`, `timeoutMs`) | the default; `math.MAX_INT` lifts it, a negative throws | no `init`; its docs give the default |
| A value whose zero is meaningful or means "omitted" (`archive.Entry.mode` 0, `CookieOptions.domain` `""`) | itself | no `init` |

Caps keep "0 is the default" because modules pass a caller's 0 down to the
built-ins (`http` to `net`) and because a cap's default can differ between
the binaries (`jennifer-tiny` caps lower); a literal 0 cap would refuse
everything. The rule is in [conventions.md](conventions.md#arguments-and-values).

## Server timeouts are always bounded (M32.20)

`math.MAX_INT` lifts a cap and means "no deadline" for a timeout everywhere
(conventions.md), except `httpd.Options`' `respondTimeoutMs`,
`bodyTimeoutMs` and `writeTimeoutMs`, which refuse it by name.

| Why | |
| --- | --- |
| A server cannot wait forever | Each is a wait on a client: one that stalls would hold a goroutine, a connection and an in-flight slot for as long as it likes, which is the attack these timeouts exist to stop. |
| A client can | `net`, `http` and the protocol modules wait on a server the program chose to talk to; there "none" is the caller's decision. |
| A stream is the program's | `httpd.setIdleTimeout` and `setWriteDeadline` take "none" on one `httpd.Stream`: it starts bounded by `writeTimeoutMs`, holds no in-flight slot and counts against `maxStreams`, so lifting its limit cannot stall the server. |
| Refused, not clamped | An explicit `math.MAX_INT` asks for something the server will not do; clamping it to a large bound would hide that. |

## A server's queue and connections are bounded

A request that finds every in-flight slot busy waits; `maxQueued` caps how many
do, and `maxConnections` the open connections.

| Choice | Why |
| --- | --- |
| A full queue answers `503` with `Retry-After` at once | The wait has no deadline of its own, so an unbounded queue of a stalled program grows until descriptors or memory run out, and the last client waits for minutes. |
| No timeout on the wait | With the queue bounded, the slots and the respond timeout bound it: at most `maxQueued / maxInFlight` rounds. |
| `maxQueued` is at least 1024 by default | One page of a browser is a burst of dozens of requests; a server with `maxInFlight: 1` must still serve it. |
| At `maxConnections` the server stops accepting | The client waits in the system's queue and is served once a connection closes (an idle one after 2 minutes). Accepting it only to close it would turn a burst into errors. |
| The default is high, 10000 | Idle keep-alive connections of ordinary visitors count; the cap is there against exhaustion, not as a policy. |
| Both can be lifted (`math.MAX_INT`) | They are caps, not server timeouts. |

## A request with two body lengths is refused

`net/http` reads a request with both `Transfer-Encoding` and `Content-Length` as
chunked, drops the evidence and goes on with the connection. A front proxy that
took the other length sees the rest as a request of its own (request smuggling),
so the engine scans each HTTP/1 request head on its way to `net/http` and
answers `400`.

| Option not taken | Why |
| --- | --- |
| Closing the connection after every chunked request, nothing more | RFC 9112 6.1 allows it, but the request itself would be processed, whichever length was meant. The engine does close, so that its scan need not follow chunk framing. |
| Leaving it to the front end | An app may be exposed without one, and the front end is the party being deceived. |

## No shadowing, without exception (M32.25)

Stance 6 had one exception: a named function's parameter could share a
global's name. Since 0.32.0 it is the load error every other shadowing gets
(lint L302; `jennifer fix` renames the parameter to `<name>Arg`).

| Why | |
| --- | --- |
| One rule | "A name binds once in any visible scope" holds with no footnote, for every binder; M32.4's literal parameters, which never had the exception, no longer disagree with named functions'. |
| Value semantics with live reads | A literal reads globals live; inside any body, `$app` can only be the global or the parameter, never both in reach. |
| The cost was measured | Lint over the workspace (2026-12-16) found 187 such parameters in 90 files, none in a library or a deck's `src/`: scripts, examples, demos, talks and Rosetta solutions with top-level state, often a global defined below the function. `jennifer fix` renames them mechanically. |
| The argument for the exception was weak | It protected a parameter from a global added later, but a function's own `def` of that name breaks the same way, and the reach is one program and its `include`s: an imported module is resolved on its own. |

## A call binds a type parameter from its arguments (M33.1)

`maxOf(1, 2)` calls `func maxOf[T ordered](a as T, b as T) as T` without
writing `int`. That is inference, in a language that prefers the explicit
(stance 2).

| Why | |
| --- | --- |
| Nothing is guessed | `T` is the type of a value the call writes down, fixed by the first argument that has one, and every other argument must have exactly that type. There is no promotion, no search and no fallback type. |
| One spelling | Types are named, `quicksort[int]([])`, only where no argument gives them; naming them elsewhere is a load error. |
| Not an `any` | A type parameter is one concrete type per call, so a `list of T` stays homogeneous; the rejected top type lets one variable change its type. |
| Constraints are a closed set | `ordered` and `number` are what the operators need. There are no methods, so there is nothing for a user-defined constraint to name. |
| Checked at load, not at the call | A body that uses `<` on an unconstrained `T` would otherwise work until the first caller with a struct. The declaration states what callers must bring. |
| `==` and map keys need no constraint | Every kind of value compares, and any type is accepted as a key. |
| A func value stays generic | `def f as func init maxOf;` binds at each call through `$f`; fixing it at the `def` would need a second way to write type arguments. |

Whether a redundant type argument is refused depends on declared types only,
never on the values of a run: `quicksort[int]($xs)` for an untyped `$xs` is
accepted however full the list is.

## Kept as they are: the 2026-11-21 stance review

A review of every built-in library against the stances found these
apparent breaks. Each stays, for the reason given; what had no reason was
changed in 0.28.0 instead ([M29.35 to M29.52](../milestones.md#m29---0280)).
Four were settled at once by changing them (0.27.0): one cap (256 MiB) for
every result a call builds, strings included; `strings.join`'s separator
optional like `binary.join`'s;
`testing.runArgs` / `assertThrowsArgs` for the argument-list forms; and
`fs.readSecretBytes` beside `readSecretString`.

**Two ways, each with its own job**

- **`sort` / `sortBy` / `sortWith`.** `sort` orders numbers, strings and
  bools with no call into Jennifer; `sortBy` computes each key once and sorts
  in Go; `sortWith` calls a comparator O(n log n) times for an order no single
  key expresses. The cheaper form is the one to reach for, so all three stay.
- **`maps.delete` / `maps.without`.** Both copy the map (value semantics);
  `without` removes many keys with one copy where k `delete` calls make k.
- **`lists.first` / `last` beside `$xs[0]`.** `last` saves the `len`
  arithmetic of `$xs[len($xs) - 1]`, and the pair reads as a pair. Unlike
  `head` / `tail` (removed in 0.28.0), they return an element, which no slice
  does.
- **`io.readLine(prompt)`.** The prompt and the read are one step: the prompt
  is written whether stdin is a terminal or a pipe, so a scripted run's output
  shows the same questions an interactive one does.
- **`meta.CAPABILITIES` / `hasCapability`.** The list for display, the
  predicate for a check.
- **`term.readByte`** is the untimed half of `readByteTimeout`; `io.readBytes`
  reads the same buffer for line-oriented programs.
- **`json.append(v, ptr, val)` beside `json.insert(v, ptr + "/-", val)`.**
  The `-` end marker is RFC 6901's, and `insert` takes every pointer the RFC
  allows; refusing one valid pointer to keep `append` the only way would make
  `insert` an exception. `append` names the common case without building a
  pointer string.
- **`"tar.gz"` in `archive` beside `compress.pack("gzip", archive.pack(...))`.**
  One streaming pass and one cap; the two-step form holds the whole tar in
  memory first.
- **`json` / `toml` / `yaml` `encodePretty`** beside `encodeWith(v, {indent:
  2})`: the readable form every format has, by one name; only json has
  options worth a struct.
- **`isNull` / `isDatetime`** beside `typeOf(v, p) == "null"`: a predicate is
  the shape of every other test (`has`, `maps.has`), and these are the ones
  read in conditions.

**Choices that look inconsistent and are not**

- **`printf`'s `max` truncates the value.** Stance 3 keeps transformations out
  of format strings; `max` is the exception because a column needs a width
  limit, not a substring: it counts runes and never changes what is printed
  when the value fits.
- **Argument order in `regex`.** The pattern comes first
  (`regex.replace(pattern, s, with)`) where `strings.replace(s, old, new)`
  takes the subject first. A pattern is a format, and the catalogue puts a
  format before the subject, as `printf` does with its format string.
- **Argument order in `time`: the layout comes last.** `time.format($t,
  layout)`, `time.parse(s, layout)` and `time.parseIn(s, layout, name)` take
  the subject first, against the catalogue's "format before the subject".
  `format` and `parse` were released that way and are among the most used
  calls; reordering them breaks every program that formats a date, and
  `parseIn` matches `parse` so the pair reads alike. A new `time` function
  with a layout follows the same order.
- **`csv.fromRecords(header, records)` takes the header first.** Released
  in 0.18.0; its sibling `csv.fromJson(v, header)` (0.29.0) follows the
  catalogue and takes the data first. `fromRecords` stays until a rename can
  go through a deprecation; no new `csv` function puts the header first.
- **Argument order in `http.post` / `put` / `patch`: the headers come last.**
  `(url, contentType, body, headers)` is the catalogue's order: the content type
  is the body's format, the headers refine the call. `http.request` and `send`
  take the message as it is written, method, URL, headers, body.
- **Argument order in `orm`'s statement builders: the dialect comes last**
  (`orm.dropColumn(table, name, dialect)`), before an options struct. It selects
  a spelling of the statement as a format would, but the calls of one migration
  read by what they change; every builder that takes a dialect does so.
- **Argument order in `ansi`: the text comes first, then the colour or style**
  (`ansi.color(s, "red")`, `ansi.rgb(s, r, g, b)`). The name says how the text
  is shown, like the channels of `rgb`; the whole family reads alike.
- **`smtp.send(opts, ...)` and the mail fetch calls take the options first.**
  Their `Options` names the server and the login: it stands for the connection
  and is the handle, not tuning.
- **`math.round` rounds half away from zero, `decimal.round` half to even.**
  Floats are measurements, where schoolbook rounding is expected; decimals are
  money, where banker's rounding avoids a bias over many sums.
  `decimal.round` takes a mode in its options for the other.
- **`decimal` accepts a decimal string as an operand** (`decimal.add($a,
  "0.05")`): a literal is the common case and is exact, where a float literal
  would not be; a float is still refused.
- **`xml` paths are 1-based** (`name[k]`), as XPath is, which every xml tool a
  reader knows uses; json, toml and yaml use JSON Pointer, 0-based.
- **Same names in different topics**: `stats.range` (the spread) and
  `lists.range` (a sequence), `asn1.set` (a SET) and the documents' `set`
  (upsert), `decimal.scale` / `normalize` and `linalg.scale` / `normalize`.
  Each is the field's own word; the library prefix always says which.
- **Percent and fraction.** `stats.percentile(xs, p)` takes p in 0 to 100,
  confidence levels and split fractions take 0 to 1, as statistics texts and
  NumPy write them.
- **One random source for `math`, `lists.shuffle`, `stats` and `ml`.**
  `math.randSeed` makes a whole analysis repeatable with one call, which a
  source per library would not; the crypto source is separate and unseedable.
- **`sql.exec` / `query` spread a single list argument** into the parameters:
  library functions take no spread (`f(...$xs)`), so a parameter list built at
  run time could not be passed otherwise.
- **`httpd.setMaxBufferBudget` is process-wide**: the budget is the host's
  memory, which every server in the process shares; per-server budgets would
  add up past it.

**Crypto and media**

- **Weak algorithms by name** (`md5`, `sha1`, `rsa-oaep-sha1`, AES-ECB): needed
  for interop (SCRAM-SHA-1, Git, legacy ETags and formats); the rule is
  [its own section](#weak-algorithms-by-name-never-by-default).
- **`mtweiKeygen` / `mtweiId` / `mtweiClientKey` in `crypto`**: MikroTik's
  EC-SRP needs curve arithmetic that only Go does at an acceptable speed; the
  `@deckyard/mactelnet` deck calls them (the bundled module did until 0.28.0).
- **`uuid.v4()` / `v7()`**, a function per version: two fixed versions, chosen
  when the code is written, never at run time.
- **`images.decode` detects the format**: PNG, JPEG and GIF identify themselves
  by their first bytes and `info` reports which. `compress` and `archive` need
  the name, as a deflate stream has no signature.
- **PNG, JPEG and tar accept data after their end marker**: the decoders stop
  there, nothing is lost, and writers append metadata; zip accepts data in
  front, which is how self-extracting archives work. zlib and deflate are the
  exception, as they drop a second stream (M29.41).
