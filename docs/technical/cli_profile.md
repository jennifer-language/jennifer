# Profiler (`cmd/jennifer/profile.go`, `internal/profile`)

`jennifer profile <prog.j>` runs the program with the evaluator instrumented and
attributes work back to Jennifer source positions (`file:line:col`) and the
functions holding them - the gap `go tool pprof` leaves, since it profiles the
*interpreter binary*, not the `.j` program inside it. The program's own output is
redirected to **stderr** so the profile owns **stdout** cleanly, even in the
binary form; with `--out FILE` (checked before the run: created if missing, and
never the program's own source) the report goes to the file and the program keeps
its stdout:

```sh
jennifer profile prog.j                       # table to stdout, program output to stderr
jennifer profile --by=function prog.j         # one row per function
jennifer profile --top 20 --focus web prog.j  # the 20 hottest rows in web code
jennifer profile --sample server.j            # sampled shares, near the unprofiled speed
jennifer profile --allocs prog.j              # value-semantics (copy) profile
jennifer profile --format=pprof p.j > p.pb.gz # gzipped protobuf for go tool pprof / speedscope
jennifer profile --out prof.txt server.j      # report to a file; Ctrl-C writes it
```

`-h` / `--help` prints the usage, `-` profiles a program read from stdin, and
every valued flag takes `--flag=VALUE` or `--flag VALUE` (`--top 20`,
`--by function`); see [arguments every subcommand shares](cli.md#arguments-every-subcommand-shares).

## Statement profile

The default profile records, per source position, how many times a statement
ran and how long it took - **self** (this statement alone), **wait** (time it
spent blocked in a builtin that waits) and **cumulative** (this statement plus
everything it called), highest cumulative time first:

```text
$ jennifer profile --top 6 examples/profile.j
Jennifer statement profile: 1.34ms wall, 9 tasks (main + 8 spawned)
SELF excludes nested statements and waits; WAIT is time blocked in a builtin that
waits (time.sleep, channel.recv, task.wait, httpd.accept, net reads); SELF, WAIT
and CUM are summed over tasks, so with spawned tasks they can exceed the wall time.

  HITS       SELF  WAIT         CUM  FUNCTION     POSITION                 SOURCE
     1  101.232µs    0s  1.243507ms  <top level>  examples/profile.j:71:1  io.printf("eager=%d spawn=%d base=%d\n", eagerCopies(), s...
     1  205.271µs    0s   542.177µs  eagerCopies  examples/profile.j:29:5  while ($i < 200) {
     1  131.742µs    0s   329.594µs  aliasMutate  examples/profile.j:63:5  while ($i < 50) {
   200  202.484µs    0s   284.545µs  eagerCopies  examples/profile.j:31:9  $acc = $acc + sink($ys);
     1   38.181µs    0s   121.141µs  spawnCopies  examples/profile.j:50:5  for (def t in $handles) {
    50  117.061µs    0s   117.061µs  aliasMutate  examples/profile.j:64:9  def alias as list of int init $base;
  (showing 6 of 28 positions)

28 positions, 999 statement executions, 1.242817ms total self time, 43.81µs total wait (top-of-tree cum 1.243507ms)
```

The header gives the run's wall time and the number of tasks profiled (the main
one plus every `spawn`).

| Column     | Meaning                                                                          |
| ---------- | -------------------------------------------------------------------------------- |
| `HITS`     | How many times the statement at this position executed.                          |
| `SELF`     | Wall-clock spent *in this statement*, excluding nested statements it called and its `WAIT`. |
| `WAIT`     | Wall-clock this statement spent blocked in a builtin that waits (see below).     |
| `CUM`      | Cumulative wall-clock: this statement plus everything it called, waits included, counted once per stack (a recursive statement's nested activations add no `CUM` of their own). |
| `FUNCTION` | The function holding the statement, or `<top level>`.                            |
| `POSITION` | The `file:line:col` of the statement. Rows are sorted by `CUM` descending, then by `SELF`. |
| `SOURCE`   | The statement's source line, trimmed, cut at 60 characters.                      |

A path under the working directory is shown relative to it, a module from the
system module directory as `<sys>/web.j`, anything else in full.

A high `SELF` is a hot line; a high `CUM` with low `SELF` and `WAIT` is a line
that mostly waits on the work it dispatches. A high `WAIT` is a line that sat in
a blocking builtin: `time.sleep`, `channel.send` / `recv` / `recvTimeout` /
`select` / `selectTimeout`, `task.wait` / `waitAll` / `waitAny` / `waitTimeout` /
`waitAnyTimeout` / `waitAllTimeout`, `os.wait` / `waitBytes` / `waitTimeout` /
`waitBytesTimeout`, `httpd.accept`, `net.accept` / `readBytes` / `readAll` /
`readN` / `recvFrom`, `serial.read`, the stdin reads `io.readLine` /
`readBytes` / `readChars` / `readLines` and `term.readByte` /
`readByteTimeout` (the builtins that watch task cancellation while they block,
plus the two `accept`s, `os.wait` / `waitBytes` and the stdin reads). Other
builtins count as self time,
including a `meta.callMain` waiting for the host lock and the network wait inside
a module such as `http` (which shows as the self time of the module's own lines).

Below the table the statement profile also reports the **maximum call depth** -
the deepest nesting of calls, blocks and expressions the run reached, overall and
per deepest call site (top 10). One function call adds several levels:

```text
Max call depth (nested calls, blocks and expressions, as the depth limit counts them): 6
  DEPTH  FUNCTION     CALL SITE
      6  eagerCopies  examples/profile.j:31:23
      2  <top level>  examples/profile.j:71:42
      2  <top level>  examples/profile.j:71:57
      2  <top level>  examples/profile.j:71:72
```

It shares the interpreter's call-depth counter with the catchable recursion guard
(`limits.MaxCallDepth`, build-tag split - 10000 on the default binary, 400 on
`jennifer-tiny`), so a program that trips a stack-limit / deep-recursion error can
be re-run under `profile` to see which call site drove the depth. The
section is silent for a program that made no function call.

### Per function (`--by=function`)

`--by=function` rolls the statement rows up into one row per function, the view
most questions start from:

```text
  CALLS       SELF     WAIT         CUM  FUNCTION     POSITION
      1    54.97µs       0s  1.379418ms  <top level>  examples/profile.j
      1  568.658µs       0s   568.658µs  aliasMutate  examples/profile.j:60:1
      1  438.886µs       0s   530.237µs  eagerCopies  examples/profile.j:25:1
      1  206.803µs  64.26µs   225.553µs  spawnCopies  examples/profile.j:39:1
    200   91.351µs       0s    91.351µs  sink         examples/profile.j:19:1
```

`CALLS` is how often the function ran (the hits of its first statement); `SELF`
and `WAIT` sum every statement inside it, a `spawn` body included; `CUM` sums
the function's own statements (a nested statement's time is already in the
statement holding it), so it is the time spent in calls to it. A file's
top-level statements make one `<top level>` row, positioned at the file.
`POSITION` is where the function is declared.

### Fewer rows (`--top`, `--focus`)

`--top N` keeps the first `N` rows of each table; `--focus RE` keeps the rows
whose path (as shown, or in full) or function matches the regular expression
`RE` (Go syntax). A cut table ends with `(showing N of M positions)`; the totals
below it still cover the whole run. Both apply to the `--allocs` tables too, and
only to the table format: `go tool pprof` has its own `-top` and `-focus`.

## Sampling profile (`--sample`)

The statement profile times every statement, and that timing is part of what
it measures: interpreted code looks several times more expensive than time
spent inside a builtin. `--sample` times nothing. Every few milliseconds
(`--rate MS`, 1 to 1000, default 10) each task's stack of statements in
progress is sampled, and each position gets its share of the samples:

```text
$ jennifer profile --sample --top 6 sortcpu.j
Jennifer sampling profile: 853.837ms wall, 1 task (main), a sample every 10ms
...
  SELF  SELF%  WAIT  CUM   CUM%  FUNCTION     POSITION        SOURCE
    75  88.2%     0   75  88.2%  sortLoop     sortcpu.j:15:9  def ys as list of int init lists.sort($xs);
     0   0.0%     0   75  88.2%  sortLoop     sortcpu.j:14:5  while ($k < $reps) {
     0   0.0%     0   75  88.2%  <top level>  sortcpu.j:26:1  sortLoop($xs, 40);
     0   0.0%     0   10  11.8%  cpuLoop      sortcpu.j:5:5   while ($i < $n) {
     0   0.0%     0   10  11.8%  <top level>  sortcpu.j:24:1  cpuLoop(1000000);
     7   8.2%     0    7   8.2%  cpuLoop      sortcpu.j:7:9   $i = $i + 1;
  (showing 6 of 7 positions)

7 positions, 85 samples: 85 running, 0 waiting (850ms of task time)
```

| Column  | Meaning                                                                                     |
| ------- | ------------------------------------------------------------------------------------------- |
| `SELF`  | Samples taken while this statement was the innermost one running (not waiting).             |
| `SELF%` | `SELF` as a share of all samples.                                                           |
| `WAIT`  | Samples taken while this statement was blocked in a builtin that waits (the statement profile's list). |
| `CUM`   | Samples with this statement anywhere on the stack, counted once per sample (recursion included). |
| `CUM%`  | `CUM` as a share of all samples.                                                            |

`--by=function` gives one row per function (`SELF` / `WAIT`: the innermost
statement is in it; `CUM`: it is anywhere on the stack); `--top`, `--focus`,
`--out`, the `SIGUSR1` snapshots and `--format=pprof` work as for the statement
profile. Every task is sampled at each tick, so with spawned tasks the shares are
of the task time, which can exceed the wall time.

| Program        | Unprofiled    | `--sample` (cpuLoop / sortLoop) | Statement profile (cpuLoop / sortLoop) |
| -------------- | ------------- | ------------------------------- | -------------------------------------- |
| `sortcpu.j`: an interpreted loop, then `lists.sort` in a loop | 99 ms / 826 ms (10.7% / 89.3%) | 11.6% / 88.4% (`--rate 1`) | 493 ms / 864 ms (36.3% / 63.7%) |

| Use              | When                                                                                       |
| ---------------- | ------------------------------------------------------------------------------------------ |
| `--sample`       | Ranking where a program spends its time, a server under load (about 3% slower on the benchmark suite). |
| statement profile | Exact hit counts, call depth, the time of a statement that runs too briefly to be sampled. |

**How a sample is taken.** No clock is read per statement. A clock goroutine
advances a counter every interval; each task (its call chain) keeps its
statements in progress on a stack and, when a statement starts or a builtin is
called, charges the ticks it has not yet counted to the path of the statement
that ran last. A tick that comes while a statement runs is charged to it; one
that comes in the gap after a statement (a loop's condition, the rest of an
expression after a call returned) goes to the statement that ran just before.
Ticks that pass inside a builtin go to the statement calling it, as `WAIT` for
a blocking builtin. A task blocked in a builtin is charged when the builtin
returns, so the samples of a statement still running at a snapshot or at a
forced stop (the accept loop) are not in the report.

**Deep stacks.** The samples are kept as a tree of stacks that share their
outer statements, so a deep recursion sampled at every depth costs memory in
proportion to its depth, not its square. The table reads every frame, at any
depth. The tree holds up to 500,000 statements (about 100 MB), which a recursion
that branches on its data can fill. A later sample whose stack is not in the
tree counts for the statement that ran, without the statements around it: `SELF`
and `WAIT` stay exact, `CUM` of the outer statements misses it, and the last
lines of the report say how many samples that were. In pprof such a stack is one
frame under `...`.

**pprof.** One sample per distinct stack, leaf first, one location per
statement, with the sample types `samples` (running, the default) and `wait`,
period type `wall`/`nanoseconds` and the interval as the period. `go tool pprof
-top` ranks functions by running samples; `-sample_index=wait` shows the waits.
A stack deeper than 128 statements keeps its innermost 128 under a location of
the function `...`, as Go's own profiles cut theirs: pprof's `cum` of a
function only further out misses those samples (the table's `CUM` does not).

**Restrictions.** `--sample` is a profile of its own: not with `--allocs`, not
with `--format=trace` (no call timeline), and `--rate` needs `--sample`.
`jennifer-tiny-dev` refuses `--sample`: its cooperative scheduler runs the
clock goroutine only while the program blocks.

## Modes and formats

| Flag              | Effect                                                                                     |
| ----------------- | ------------------------------------------------------------------------------------------ |
| *(default)*       | Statement profile: hit counts + self / wait / cumulative time per position.                |
| `--sample`        | Sampling profile instead: each position's share of the samples of every task's stack (see above). |
| `--rate MS`       | Sampling interval in milliseconds, 1 to 1000 (default 10). Only with `--sample`.            |
| `--allocs`        | Value-semantics profile instead: where compound values are copied or rebuilt (see below).  |
| `--format=table`  | Human-readable text (default).                                                             |
| `--format=pprof`  | Gzipped protobuf, written with the project's own wire encoder (`internal/protowire`, shared with the `protobuf` library) to keep the zero-dependency stance; `go tool pprof` and speedscope.app read it. |
| `--format=trace`  | Chrome-trace JSON of the function-call timeline (open in `chrome://tracing` / Perfetto). It holds the first 2,000,000 calls; the number of later ones is printed on stderr and stands in the document's `otherData.droppedCalls`. |
| `--out FILE`      | Write the report to `FILE` instead of stdout; the program keeps its stdout. Enables `SIGUSR1` snapshots. A name ending in `.j` is refused, so the report cannot replace a source file. |
| `--by=function`   | One row per function instead of per statement (`--by=statement`, the default). Table only; not with `--allocs`. |
| `--top N`         | Keep the first `N` rows of each table. Table only.                                         |
| `--focus RE`      | Keep the rows whose path or function matches `RE`. Table only.                             |
| `--sysmoddir D`   | System module directory for bare imports (defaults to the built-in path).                  |
| `-I DIR`          | Add `DIR` to the module search path (repeatable), same as `run`.                           |
| `--vendor DIR`    | Vendor root for `@scope/package` deck imports.                                              |

Unknown `--format` or `--by`, the unsupported `--allocs --format=trace` and
`--sample --format=trace` combinations (neither has a timeline), `--sample
--allocs`, a `--rate` that is not a whole number of milliseconds from 1 to 1000
or comes without `--sample`, an `--out` ending in `.j`, and the table-only flags with another format are
rejected at argument parse, not deferred to output.

The pprof form names each location's function as the table does (`<top level>`
outside one), one location per statement, so `go tool pprof -top` lists functions
and `-lines` statements. Its sample types are `hits`, `self`, `wait` and `cum`,
with `self` the default: `go tool pprof -top` then ranks functions by the `SELF`
that `--by=function` shows. (`-sample_index=cum` sums the cumulative time of every
statement of a function, nested ones included, so per function it overstates;
read cumulative time per statement with `-lines`.) File names stay absolute so
`-list` finds the source.

## Programs that do not exit

`jennifer profile` writes its report when the program ends. A server never ends
on its own, so the profiler handles the signals that stop one (Unix):

- **SIGINT / SIGTERM** stop the program: it exits as if it ran `exit 130` /
  `exit 143` at its next loop checkpoint, so statements still running finish
  their records and deferred calls run; the report is written and the process
  exits with that code. A program that reaches no checkpoint within a second
  (its main task blocked in `httpd.accept`, say) gets the report written as it
  stands then, without the rows of the statements still running.
- **SIGHUP** ends the process without a report, the terminal restored.
- A program that **catches the signal itself** (`os.catchSignal("int")`) keeps
  it: the profiler stays out of the way and writes the report at the program's
  own exit.
- **SIGUSR1** prints the interpreter's diagnostics dump as under `run` (see
  [`os`](../libraries/os.md)) and, with `--out FILE`, writes the profile so far
  to `FILE.1`, `FILE.2`, ... while the program keeps running, so a server can be
  profiled per load phase. Each snapshot holds everything the one before it held.
  The statements still running at a snapshot (the accept loop) are not in it.
  Without `--out` there is no snapshot, since stdout may be the program's.

```sh
jennifer profile --out prof.txt server.j &
# warm up, then:
kill -USR1 %1    # prof.txt.1: the warm-up
# run the load, then:
kill -USR1 %1    # prof.txt.2: warm-up and load
kill -INT %1     # prof.txt: the whole run
```

## Programs that use modules

`profile` enables `import` exactly as `run` does, so a program that reaches for a
shipped module (`markdown`, `http`, ...) profiles normally. The module's own
statements are instrumented too and attributed to their own file positions and
functions, so a hot line inside `<sys>/markdown.j` appears in the table beside the
caller's lines. The self / cumulative split is corrected at the module-call
boundary: a call into a module counts toward the caller's *cumulative* time but
not its *self* time (the module's own lines carry that), so nothing is
double-counted. (`test --coverage` reuses the profiler but leaves module
instrumentation off, so a coverage report still measures only the entry program.)

After an error that executed nothing (a failed import, a bad path), no profile is
written - the stderr error is the whole result, and in particular
`--format=pprof` does not leave a valid-but-empty gzip behind. A run that executed
some statements before erroring still emits its partial profile.

## Allocation profile (`--allocs`)

Jennifer has value semantics, so copies are where the hidden cost lies.
`--allocs` reports two copy paths per source position:

```text
$ jennifer profile --allocs examples/profile.j
Jennifer allocation profile (value-semantics copies): 935µs wall, 9 tasks (main + 8 spawned)

Eager copies - a store that deep-copied a compound value (def, assignment, parameter,
literal element, field / index / append write, slice, throw, catch, defer argument):
  COUNT    BYTES  TYPE         FUNCTION     POSITION                 SOURCE
     50  7.0 KiB  list of int  aliasMutate  examples/profile.j:64:9  def alias as list of int init $base;
  50 copies across 1 sites, ~7.0 KiB copied (sorted by bytes; sizes are estimates)

Spawn-frame deep copies - a scope snapshot captured at spawn launch:
  COUNT     TOTAL  FUNCTION     POSITION                  SOURCE
      8  88.621µs  spawnCopies  examples/profile.j:44:22  $handles[] = spawn {
```

The eager-copy table is **sorted by bytes**, not by count: a site that copies a
one-byte buffer thousands of times costs less than one that copies a large
struct a few hundred times, and the bytes column puts the second one first.
`BYTES` is the estimated total a site copied - one value cell per list element
and struct field, two per map entry, plus every `bytes` buffer, recursively;
strings are shared by a copy, so they count nothing. `TYPE` names what was
copied (a struct name, `list of T`, `map of K to V`, `bytes`), or `mixed` when
one site copied several types. The pprof form carries both measures as the
`alloc_objects` (count) and `alloc_space` (bytes) sample types, plus a `type`
label (`go tool pprof -sample_index=alloc_space`).

| Copy path             | What it is                                                                                                       |
| --------------------- | --------------------------------------------------------------------------------------------------------------- |
| **Eager copies**      | Every store that deep-copies a compound value (`Value.Copy()`), at the position where it happens: a `def` / assignment / parameter binding; an element of a list, map, struct or enum literal (`Cur{names: $c.names}` copies the list, reported at `$c.names`); a field, index, map or append write (`$p.xs = $xs`, `$ys[0] = $xs`, `$ys[] = $xs`); a list or `bytes` slice; a thrown value, the catch binding and a `defer` argument. Where the real allocation cost lives. A fresh list / map / struct literal or slice is already private, so storing it is **not** counted again (no redundant copy); neither is a borrowed read-only parameter / local, a moved variable or an owned call result, which skip the copy too. A parameter bound by a call from another module (or through `meta.call` / `meta.callMain`, or a func value called across a module boundary) is reported at the **parameter's declaration**, since that path has no call-site position. |
| **Spawn-frame copies**| The scope snapshot taken when a `spawn` launches (`snapshotForSpawn`, the environment copy), with its time.        |

`examples/profile.j` exercises both - read it to see where value semantics turn
a store into real allocation.

## Reading a parallel profile

`spawn` bodies are profiled too (each on its own goroutine, onto the shared,
mutex-guarded collector with a per-goroutine self/cumulative accumulator):

- **Times are summed over tasks**, so total `SELF` and a statement's `CUM` can
  exceed the wall time in the header. Four workers each spending 5s at one
  position report ~20s of self time there though only ~5s of wall-clock passed -
  time-at-position summed over all tasks, like `pprof`'s CPU time exceeding wall
  time. The header's task count says how many tasks contributed.
- **Waiting is apart from working.** A worker blocked in `channel.recv`, a
  `task.waitAll` on in-flight workers, an accept loop or a `time.sleep` puts that
  time in `WAIT`, not `SELF`, so the hot lines are the ones that compute. A
  `spawn` body's statements belong to the function that holds the `spawn`.
- A statement that blocks in something not listed as waiting (a `meta.callMain`
  waiting for the host lock, a module's network read) still shows it as `SELF`.

## Instrumentation (implementation)

The interpreter carries an optional `Profiler` interface
(`internal/interpreter/profiling.go`) and three gate flags; `nil` means no
profiling, the only hot-path cost being a nil check. The concrete collector
lives in `internal/profile` and is injected only by this subcommand, so no
profiling machinery compiles into either binary's run path. Hook points:

- **`Run`** declares each function's position and its body's statement positions,
  and each top-level statement's (`DeclareFunc`), before the program starts. The
  collector maps a row to the function whose declaration is the last one at or
  before it in the same file.
- **`execStmt`** wraps `execStmtRaw`, timing each statement. An accumulator
  splits self from cumulative time (the standard nested-timing subtraction). It
  lives on the frame's **`CallChain`** (`env.depth.prof`, beside the call-depth
  counter), not on the shared `Interpreter` or a root `Environment`. The chain is
  goroutine-local and is threaded across every dispatch boundary (module call,
  func value, callback, `meta.call` / `meta.callMain`), so a module's statements
  and a host handler reached back through `meta.callMain` bubble their time into
  the calling statement exactly once, and parallel `spawn` bodies or concurrent
  `web` workers (whose handlers all re-enter the one host global) never mix
  accumulators. The chain also counts the activations of each statement in
  progress (`CallChain.active`), so a recursive statement records cumulative time
  only in its outermost activation. The collector's maps are mutex-guarded.
- **`waitCall`** times a call to one of the blocking builtins
  (`blockingBuiltins`) and adds it to `CallChain.wait`, which `execStmt` reports
  as the statement's wait and leaves out of its self time.
- **`evalCall`** times each function-call body for the trace timeline.
- **`eagerCopy`** records an eager deep copy at each value-storage site when the
  value is a compound; `recordCopy` does the same after a helper that copies on
  its own (`writeIndexedSlot`, `appendInto`, a slice).
- **`evalSpawn`** times the `snapshotForSpawn` deep copy and counts the task.
- **`loopCheckpoint`** turns a `RequestExit` (SIGINT / SIGTERM under `profile`)
  into an `exit` on the main task.
- **Sampling** (`sampling.go`, `internal/profile/sample.go`): `SetSampler`
  installs the collector and the clock's tick counter (`StartSampling`, a
  ticker goroutine). With a sampler, `execStmt` skips the timer: it pushes the
  statement on the chain's `sampleState` (`CallChain.samp`, goroutine-local like
  the rest of the chain, so no lock) and, if the tick moved, reports the path
  of the statement that ran last (`RecordSamples`). A statement's end only
  lowers the stack depth. `sampledCall` does the same around a builtin and
  classifies its ticks by `blockingBuiltins`. The tick counter is the only
  value read across goroutines (atomic); the collector adds each sample to a
  trie of stacks under its mutex (one node per new frame), and the chain
  reuses its frame buffer from sample to sample. Without a profiler none of this runs: the
  gate is the same `i.prof == nil` check.

`evalExpr` is deliberately *not* timed: a `time.Now()` around every literal read
would swamp the profile with its own overhead.

**TinyGo.** Build-tag split like the linter: `profile.go`
(`!tinygo || tinygo_devtools`) is the only importer of `internal/profile`;
`devtools_tinygo.go` stubs the subcommand in the run-only `jennifer-tiny`
binary. `jennifer-tiny-dev` (the `tinygo_devtools` build) carries it, to profile
a TinyGo-only stack or performance issue on the constrained runtime itself.

Part of the [CLI reference](cli.md).
