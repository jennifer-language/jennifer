# Benchmarks

Single-binary throughput for the two builds - `jennifer` (standard Go, the
default) and `jennifer-tiny` (TinyGo, the constrained variant) - measured with
the two programs in `bench/`: `v5.j`, the current suite, and `benchmark.j`, the
frozen suites v1 to v4.

Reference numbers are from an **AMD Ryzen 5
7600X3D** (6 cores, 12 threads; bare metal, desktop idle) - the machine the
suite prints in its own header, from `os.NCPU` plus a `/proc/cpuinfo` read done
in Jennifer. The numbers are machine-specific; the **ratios and the shape** of
the comparison are the stable part. Every figure below is from the **0.31.1**
release binaries (the AUR package `jennifer-bin`), one process per suite, each
under GNU `time`. The release workflow built them: `jennifer` with **Go 1.27.0**,
`jennifer-tiny` with **TinyGo 0.45.0**; the toolchain is part of what is measured.

The suite is **versioned** (`bench/v5.j`, then the frozen `bench/benchmark.j
--suite v1` to `v4`) so its reference series stays comparable over time. **v5** is
the calibrated suite of 0.31.0 ([below](#suite-v5---calibrated)). The sections
after it are the frozen suites; their earlier figures are
[at the end](#against-earlier-figures). The 0.31.1 figures were taken when all five
suites were one program. **v1** is the interpreter-throughput
workload; **v2** is the numeric-library workload (`stats` / `linalg` / `math` /
`ml`); **v3** is the value-semantics workload (copies, in-place updates, borrowed
reads, spawn snapshots); **v4** is the borrow-gap workload (the read-only
arguments the borrow used to copy). v2, v3 and v4 are reported in their own
sections below. Each version's workloads are frozen once they have published
reference numbers.

The v1 suite has two sections. The **serial** section is single-threaded by
design; the **parallel** section fans out to `PARALLEL_WORKERS = 4` spawn tasks
per workload. The measured interpreter has value semantics with eager copies,
lexical slot resolution, parse-time constant folding, the advisory map hash
index, per-frame allocation elimination (slot-backed bindings), read-only
borrow (nested collections and named callbacks included), last-use moves,
in-place updates for `$x = f($x, ...)`, the in-place int / bool fast path, and
the `binary` bulk-byte primitives, so append-in-a-loop is amortised O(N) with
in-place growth, keyed map access is O(1), a call frame allocates nothing per
binding, integer loops move no `Value`s, and a byte scan can drop into a single
Go call.

> These are reference-machine figures, recorded from a supplied run, **not**
> produced in CI - benchmark timings are too machine- and load-sensitive to pin
> in a test. Regenerate them on the reference machine after a perf-relevant
> change: `bench/record.sh` runs all five suites under both installed binaries and
> writes one Markdown file with the reports, GNU `time` and the toolchain
> versions. Do not run the suite
> on other hardware for documentation numbers, and do not run it under
> `jennifer profile`, whose instrumentation is part of what it would measure.

## Suite v5 - calibrated

The optimizations of 0.27.0 to 0.30.0 drained what v1 to v4 measure: most of
their rows round to a few milliseconds, one to 0, with no warm-up and no
spread. v5 (M32.24, `bench/v5.inc.j`) measures workloads a program does and
keeps each row readable as the interpreter gets faster:

| Step | Detail |
| --- | --- |
| Calibrate | double the operation count until one run takes `--target-ms` (default 200); these runs are the warm-up |
| Measure | `--runs` runs at that count (default 5); each gives nanoseconds per operation |
| Report | the median per operation, with the minimum and maximum; `--format json` adds the build, the toolchain (`meta.TOOLCHAIN`: `go version` / `tinygo version` with LLVM) and the host (schema `jennifer-benchmark/v5`) |
| Check | each workload returns a checksum that must match, so a build that gets faster by computing a wrong answer fails instead of posting a number |

| Workload | One operation |
| --- | --- |
| `fib(15), recursive` | a recursive `fib(15)`: interpreter calls |
| `primes below 2000` | trial division up to 2000: interpreter loops and arithmetic |
| `json decode, 7 KB` | `json.decode` of a 100-record array |
| `json encode, 7 KB` | `json.encode` of the same document |
| `markdown to HTML, 20 sections` | `markdown.parse` and `doctree.renderHtml` |
| `regex findAll, 6 KB` | every number in a text, `regex.findAll` |
| `sortBy, 1000 structs` | `lists.sortBy` with a key function |
| `word count in a map, 6 KB` | `strings.split` and a `map of string to int` |
| `join 1000 parts` | building 1000 strings and `strings.join` |

Each suite is one file, `bench/v1.inc.j` to `v5.inc.j`. v5 is a program of its
own, so the modules it loads do not add to the memory and the garbage collection
of the frozen suites, which `bench/benchmark.j` runs. A frozen suite's file does not change. Every report, v1 to v4
included, names the toolchain, so two builds of one Jennifer version stay
comparable.

`web` routing is not in v5: `web`'s matcher is private until M33.4's
in-memory requests; it arrives as the first row of v6, since a published
suite never gains a row.

CI runs v5 on every push in its quick form (`--target-ms 20 --runs 3`) and
each frozen suite once: a hang, a crash or a wrong checksum fails the build,
the times are not read. What v3 and v4 guarded (no copy of a large value
through an owned update, a borrowed read, a nested write, a module call)
is checked by allocation, not time, in `cmd/jennifer/copyfree_test.go`: a
copy of their 10,000-cell value is hundreds of KB per call, a call that does
not copy under 1 KB.

### Reference series, 0.31.1

Five runs per workload of about 200 ms each. Nanoseconds per operation, the
median with the fastest and slowest run:

```
=== Jennifer benchmark suite v5 ===
build:    go 0.31.1
compiler: go version go1.27.0 linux/amd64
cpu:      AMD Ryzen 5 7600X3D 6-Core Processor (12 cores)
platform: linux/amd64
host:     bare metal (no VM / container hints)
runs:     5 per workload, about 200 ms each

Workload                                ns/op          min          max
fib(15), recursive                     437402       434402       438381
primes below 2000                     1357911      1354196      1362146
json decode, 7 KB                       42472        42013        43522
json encode, 7 KB                       20123        19885        20214
markdown to HTML, 20 sections        22241188     22192256     22480165
regex findAll, 6 KB                     95948        95573        98283
sortBy, 1000 structs                   456946       452436       458562
word count in a map, 6 KB              853053       846847       863872
join 1000 parts                        390125       388719       390827
```

```
=== Jennifer benchmark suite v5 ===
build:    tinygo 0.31.1
compiler: tinygo (version not recorded) using go version 0.45.0
cpu:      AMD Ryzen 5 7600X3D 6-Core Processor (1 cores)
platform: linux/amd64
host:     bare metal (no VM / container hints)
runs:     5 per workload, about 200 ms each

Workload                                ns/op          min          max
fib(15), recursive                     383550       382290       387504
primes below 2000                     1623997      1609705      1635836
json decode, 7 KB                       62319        60442        62967
json encode, 7 KB                      117538       114184       120979
markdown to HTML, 20 sections        26149113     25309483     26242476
regex findAll, 6 KB                    216379       212297       225387
sortBy, 1000 structs                   694475       684461       699347
word count in a map, 6 KB              815477       813877       823468
join 1000 parts                        533656       524336       547234
```

In the TinyGo header `0.45.0` is the TinyGo version; the release build does not
record the full toolchain line.

| Workload | Go | TinyGo | Ratio |
| --- | --- | --- | --- |
| `fib(15), recursive` | 0.437 ms | 0.384 ms | *0.9x* |
| `primes below 2000` | 1.36 ms | 1.62 ms | 1.2x |
| `json decode, 7 KB` | 42.5 us | 62.3 us | 1.5x |
| `json encode, 7 KB` | 20.1 us | 117.5 us | 5.8x |
| `markdown to HTML, 20 sections` | 22.2 ms | 26.1 ms | 1.2x |
| `regex findAll, 6 KB` | 95.9 us | 216.4 us | 2.3x |
| `sortBy, 1000 structs` | 0.457 ms | 0.694 ms | 1.5x |
| `word count in a map, 6 KB` | 0.853 ms | 0.815 ms | 1.0x |
| `join 1000 parts` | 0.390 ms | 0.534 ms | 1.4x |

The ratio is TinyGo's time over Go's, as in the tables below. The slowest and the
fastest run of a row are within 4% of its median on Go and within 7% on TinyGo, so
a change of 10% shows. The builds are close where the interpreter does the
work (`fib`, `primes`, `markdown`, the word count) and apart where one library
call does (`json`, `regex`): `json encode` is TinyGo's weakest row.

## Suite v1 - `jennifer` (standard-Go binary, default)

```
=== Jennifer benchmark suite ===
build:    go
version:  0.31.1
compiler: go version go1.27.0 linux/amd64
cpu:      AMD Ryzen 5 7600X3D 6-Core Processor (12 cores)
platform: linux/amd64
host:     bare metal (no VM / container hints)

----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
fib(N) recursive                         23            1           20
primes up to LIMIT                   100000            1         1531
newton sqrt batch                     10000        10000           88
monte carlo pi                       500000       500000          342
list sort/reverse/slice               10000          500          159
struct list build+read                10000        10000           13
string join                           10000        10000            3
map insert+read                       10000        10000           19
byte scan naive (per-byte)           500000           10          413
byte scan binary.indexOf (Go)        500000           10            0
----------------------------------------------------------------------
total                                                            2588

----------------------------------------------------------------------
Parallel comparison (workers = 4, scheduler = go)
----------------------------------------------------------------------
Workload                          serial_ms       par_ms      speedup
----------------------------------------------------------------------
primes up to LIMIT                     1531          538         2.85
newton sqrt batch                        88           21         4.19
monte carlo pi                          342          119         2.87
fib(N) x workers                         80           21         3.81
----------------------------------------------------------------------
```

Go runs the serial section single-threaded while its concurrent GC works on other
cores, then reaches multi-core throughput in the parallel section (four
`spawn` workers on separate OS threads).

## Suite v1 - `jennifer-tiny` (TinyGo binary)

```
=== Jennifer benchmark suite ===
build:    tinygo
version:  0.31.1
compiler: tinygo (version not recorded) using go version 0.45.0
cpu:      AMD Ryzen 5 7600X3D 6-Core Processor (1 cores)
platform: linux/amd64
host:     bare metal (no VM / container hints)

----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
fib(N) recursive                         23            1           17
primes up to LIMIT                   100000            1         1691
newton sqrt batch                     10000        10000           69
monte carlo pi                       500000       500000          269
list sort/reverse/slice               10000          500          334
struct list build+read                10000        10000           12
string join                           10000        10000            4
map insert+read                       10000        10000           24
byte scan naive (per-byte)           500000           10          490
byte scan binary.indexOf (Go)        500000           10            1
----------------------------------------------------------------------
total                                                            2911

----------------------------------------------------------------------
Parallel comparison (workers = 4, scheduler = tinygo)
----------------------------------------------------------------------
Workload                          serial_ms       par_ms      speedup
----------------------------------------------------------------------
primes up to LIMIT                     1691         1692         1.00
newton sqrt batch                        69           80         0.86
monte carlo pi                          269          264         1.02
fib(N) x workers                         68           68         1.00
----------------------------------------------------------------------
```

`os.NCPU` reports `1` here: the usable parallelism of the cooperative
`-scheduler=tasks` build, not the machine's 12 threads. Every goroutine
runs on one OS thread, so the parallel column hovers at ~1.0 by design, dipping
slightly below where spawn setup has no parallel payoff to offset it.

## v1 per-workload comparison (serial section)

Ratios are `tiny_ms / go_ms`; > 1.0 means `jennifer-tiny` is slower, < 1.0
(shown in *italics*) means it is faster.

| Workload                       | tiny (ms) | go (ms) | Ratio  | Where the time goes                                                            |
| ------------------------------ | --------- | ------- | ------ | ------------------------------------------------------------------------------ |
| `fib(N) recursive`             |        17 |      20 | *0.9x* | Call-heavy dispatch; both effectively free.                                    |
| `primes up to LIMIT`           |      1691 |    1531 | 1.1x   | The long integer loop, the single biggest row. Go leads it by ~0.16 s.         |
| `newton sqrt batch`            |        69 |      88 | *0.8x* | Float arithmetic + dispatch.                                                   |
| `monte carlo pi`               |       269 |     342 | *0.8x* | Float arithmetic + RNG calls.                                                  |
| `list sort/reverse/slice`      |       334 |     159 | 2.1x   | Allocation-heavy: Go's concurrent GC absorbs the sort/reverse/slice churn better. |
| `struct list build+read`       |        12 |      13 | *0.9x* | Append hot loop is O(1); both effectively free.                                |
| `string join`                  |         4 |       3 | 1.3x   | Build-up-a-string pattern is O(1); both free, 1 ms apart.                      |
| `map insert+read`              |        24 |      19 | 1.3x   | The advisory map hash index keeps keyed insert+read O(1).                      |
| `byte scan naive (per-byte)`   |       490 |     413 | 1.2x   | A per-byte tree-walker scan of ~500 KB x 10 - the cost the `binary` library exists to remove. |
| `byte scan binary.indexOf (Go)`|         1 |       0 | -      | The same scan through one `binary.indexOf` call (Go `bytes.Index`, SIMD). Both effectively **0 ms** - see below. |
| **total**                      |      2911 |    2588 | 1.1x   | Go posts the lower serial total (~11%).                                        |

Go takes the serial section (2.59 s vs 2.91 s) on the two
longest rows, the integer loop of `primes` and the per-byte scan, plus the
allocation-heavy `list` row, where it needs half of TinyGo's time. TinyGo leads
the call and float rows (`fib`, `newton`, `monte carlo`) by 15-22%. **Without the
two byte-scan rows the totals are 2175 ms (Go) vs 2420 ms (TinyGo)**, so Go's
lead is not the byte scan alone. (The milliseconds shift run to run; what holds
is that the builds trade wins by workload shape.)

## The bulk-byte rows

The two `byte scan` rows are the `binary` library's throughput demonstration:
the same search for a 6-byte needle at the **end** of a ~500 KB buffer, 10 times
(so every scan traverses the whole buffer).

- **Naive, per byte** (a `.j` loop comparing bytes one at a time): 413 ms (Go) /
  490 ms (TinyGo). This is the per-byte tree-walker cost byte-oriented code pays.
- **`binary.indexOf`** (one call into Go's assembly/SIMD `bytes.Index`): **0 ms**
  (Go) / 1 ms (TinyGo).

The Go row reads `0` because it is sub-millisecond: ~500 KB x 10 = ~5 MB
scanned at ~20 GB/s takes a couple hundred microseconds, and the suite reports
whole milliseconds (TinyGo's `1` is the same work at its rounding line).
Pushing the per-byte loop into one Go call is a ~1,500x speedup on this
workload.

## v1 parallel section

Speedup is `serial_ms / par_ms`; > 1.0 means the four-worker version beat serial.
Go gets real multi-core speedup; TinyGo's cooperative scheduler stays at ~1.0 by
design.

| Workload             | Go serial (ms) | Go par (ms) | Go speedup | TinyGo serial (ms) | TinyGo par (ms) | TinyGo speedup |
| -------------------- | -------------- | ----------- | ---------- | ------------------ | --------------- | -------------- |
| `primes up to LIMIT` |           1531 |         538 |   **2.85** |               1691 |            1692 |      1.00      |
| `newton sqrt batch`  |             88 |          21 |   **4.19** |                 69 |              80 |      0.86      |
| `monte carlo pi`     |            342 |         119 |   **2.87** |                269 |             264 |      1.02      |
| `fib(N) x workers`   |             80 |          21 |   **3.81** |                 68 |              68 |      1.00      |

Go reaches 2.9x-4.2x on four workers (above 4 is rounding: the rows are a few
milliseconds long). `primes` meets its ceiling: trial
division costs about `sqrt(n)` per number, so the worker holding the top
quarter of the range (75 001-100 000) does ~35% of the work and caps the
speedup near 2.85x, which is the measured figure; spawn and scheduling overhead
no longer show. `monte carlo` (2.87x) scales below `newton` and `fib`: it has the
most per-iteration builtin calls and so the most GC and allocation contention
between workers. `jennifer-tiny` pins the cooperative scheduler, so `spawn`
there is concurrency without multi-core throughput: its column sits at ~1.0.
Use the default binary when parallel throughput matters.

**The parallel section widens the end-to-end gap.** Go crunches it in
**~0.7 s** (538 + 21 + 119 + 21) where TinyGo takes **~2.1 s** (no
parallelism). On the wall clock the v1 run finished in
**3.37 s on Go vs 5.19 s on TinyGo** (see the memory table below).

## Suite v2 - numeric libraries (`stats` / `linalg` / `math` / `ml`)

The v2 workloads exercise the numeric stack: the Go-side compute plus the
Jennifer <-> Go marshaling of scalars and matrices. Both builds run it serially
(no parallel section).

```
=== Jennifer benchmark suite (v2, jennifer) ===
----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
stats normal cdf                      50000        50000           36
math regGammaP                        50000        50000           56
linalg matmul NxN                        30          300            7
linalg solve NxN                         30          300            6
ml linreg fit+predict                   500          200           10
ml kMeans cluster                       500           40            5
----------------------------------------------------------------------
total                                                             120
```

```
=== Jennifer benchmark suite (v2, jennifer-tiny) ===
----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
stats normal cdf                      50000        50000           43
math regGammaP                        50000        50000           57
linalg matmul NxN                        30          300           16
linalg solve NxN                         30          300            4
ml linreg fit+predict                   500          200           18
ml kMeans cluster                       500           40            5
----------------------------------------------------------------------
total                                                             143
```

The two builds are close on v2 (120 ms vs 143 ms); no row differs by more than
9 ms. The distribution rows (`stats normal cdf`, `math regGammaP`) dominate
the total (92 of 120 ms on Go, 100 of 143 ms on TinyGo) because they are the
interpreter-heavy ones: 50 000 tree-walked iterations each, one Go call per
iteration. The `linalg` / `ml` rows are cheap despite doing matrix work: the
compute is one Go call over a matrix built once outside the timed loop, so the
per-iteration cost is mostly list marshaling, and the Go-side algorithms
(matmul, Gaussian solve, normal-equations fit) are far below the dispatch cost.
The tree-walker overhead is in the per-call loop around the numeric libraries,
not the math.

## Suite v3 - value semantics

v1 and v2 are dominated by dispatch loops and Go-side compute, so they barely
register what the value model costs. v3 measures that cost directly. Every row
moves a `Grid` - a struct
whose 10 000-element list is the expensive part to copy (`VS_CELLS`, a 100x100
grid, between an 80x24 and a 244x110 terminal) - or a list of small nested
structs, through one path of the value model:

| Workload                    | What it isolates                                                                  |
| --------------------------- | --------------------------------------------------------------------------------- |
| `owned update g = f(g)`     | `$g = gridSet($g, ...)` in a function: the argument is dead after the call, so the update may run in place. 20 000 calls. |
| `copy-then-write update`    | the defensive idiom `def out as Grid init $g; $out.cells[i] = v; return $out;`, 2 000 calls: what the interpreter makes of the local copy. |
| `snapshot + write (detach)` | the old value is kept alive across a write, so every one of 2 000 iterations must copy: the price of one full detach, the baseline for the rows above. |
| `borrowed read param`       | a `Grid` passed to a function that only reads it, 20 000 calls: the read-only borrow. |
| `list append helper`        | `$xs = appendTo($xs, v)`, the accumulator helper lint L205 names, growing a list to 10 000. |
| `nested field write`        | `$units[$j].pos.x = ...` and `$units[$j].hp = ...` over 1 000 structs, 50 passes: deep path writes into a list of structs. |
| `spawn capture`             | 200 tasks, each spawned and waited on in turn, that read one cell of a `Grid` in the enclosing scope: the cost of the scope snapshot `spawn` takes. One task at a time, because hundreds alive at once make `jennifer-tiny`'s per-task stack reservation the whole cost. |

Read the rows against each other rather than alone. The owned-update and
borrowed-read rows should cost a small fraction of the snapshot row; when one
of them climbs toward it, the interpreter is copying where it does not need to.
(`benchmark.j` itself spawns workers and holds mutable globals, so the
`borrowed read param` row is also the canary for anything that turns the
read-only borrow off run-wide. It passes a struct; v4 covers the shapes the
borrow used to skip.)

Two properties keep the series honest. **Every row checks its result** (the
final checksum, and for the snapshot row that each snapshot still holds its
pre-write value) and stops the run when it is wrong, so a build that got faster
by breaking copy semantics fails instead of posting a better number. **The
workloads use only long-standing language features** (full `Error` literals,
complete struct literals), so every interpreter in the series can run the same
`bench/benchmark.j --suite v3`.

```
=== Jennifer benchmark suite (v3, jennifer) ===
----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
owned update g = f(g)                 10000        20000           23
copy-then-write update                10000         2000            2
snapshot + write (detach)             10000         2000          135
borrowed read param                   10000        20000           12
list append helper                    10000        10000            8
nested field write                     1000           50           64
spawn capture                         10000          200           16
----------------------------------------------------------------------
total                                                             260
```

```
=== Jennifer benchmark suite (v3, jennifer-tiny) ===
----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
owned update g = f(g)                 10000        20000           26
copy-then-write update                10000         2000            1
snapshot + write (detach)             10000         2000          327
borrowed read param                   10000        20000            9
list append helper                    10000        10000            5
nested field write                     1000           50           83
spawn capture                         10000          200          237
----------------------------------------------------------------------
total                                                             688
```

Per operation on the reference machine (Go / TinyGo), and the cross-build ratio
`tiny_ms / go_ms` as in the v1 table:

| Workload                    | per operation         | Ratio  | What it shows                                                     |
| --------------------------- | --------------------- | ------ | ----------------------------------------------------------------- |
| `owned update g = f(g)`     | 1.2 / 1.3 us a call   | 1.1x   | Runs in place: about **60x cheaper than one copy** of the grid on Go, ~125x on TinyGo. |
| `copy-then-write update`    | 1.0 / 0.5 us a call   | -      | Runs in place too (M30.29): the defensive local copy no longer costs a copy. At 2 and 1 ms the row is too short for a ratio. |
| `snapshot + write (detach)` | 0.07 / 0.16 ms a copy | 2.4x   | The price of one full copy of a 10 000-cell grid: the baseline.   |
| `borrowed read param`       | 0.6 / 0.5 us a call   | *0.8x* | No copy: a read-only parameter is borrowed.                       |
| `list append helper`        | 0.8 / 0.5 us a call   | *0.6x* | Runs in place: the L205 accumulator is linear when called as `$xs = appendTo($xs, v)`. |
| `nested field write`        | 1.3 / 1.7 us a step   | 1.3x   | Two deep path writes per step (50 passes over 1 000 units), no copy of the list. |
| `spawn capture`             | 0.08 / 1.2 ms a task  | 15x    | On Go, about one grid copy per task: the snapshot is a full copy. TinyGo adds roughly 1 ms of per-task overhead on top of its copy. |
| **total**                   |                       | 2.6x   |                                                                   |

The value model behaves as designed on both builds: every path that may avoid a
copy does (owned update, the defensive local copy, borrowed read, append helper,
nested write), and only the two paths that must copy pay for one. A full copy
of the grid costs about 0.07 ms on Go and 0.16 ms on TinyGo. The largest gap is
task start-up: each `spawn` costs more under TinyGo's
cooperative scheduler with a fixed 4 MB stack per task (see
[tinygo.md](tinygo.md), which also covers the cost of many tasks alive at once).

## Suite v4 - borrow gaps

v3's `borrowed read param` row passes a struct, the shape the read-only borrow
always handled. v4 covers three shapes it used to copy, each a function that
only reads one cell of a large argument, so a build that borrows runs the row in
microseconds and a build that copies pays one full copy per call:

| Workload               | What it isolates |
| ---------------------- | ---------------- |
| `nested read param`    | a 100 x 100 `list of list of int` passed to a function that reads one cell, 2 000 calls: a nested-collection parameter, borrowed since M30.3. |
| `wrapped nested read`  | the same matrix inside a struct, 2 000 calls: the control - a struct parameter is borrowed. |
| `sortBy callee read`   | a v3 `Grid` passed to a function that reads one cell and also calls `lists.sortBy` with a named key, 2 000 calls: in a program with mutable globals, a callback builtin below a function turned its borrow off until M30.8 counted a named key as a call of that function. |
| `module handle call`   | a 10 000-node tree struct declared in `bench/tree.j`, passed to that module's one-lookup `has`, 200 calls: a module call with a large argument, which since M29.14 crosses without a rebuild. |

Read `nested read param` against `wrapped nested read`: the same work, and the
ratio is the cost of the copy. The `sortBy` row reads against v3's
`borrowed read param` the same way. `jennifer profile --allocs
bench/benchmark.j --suite v4` shows any copies (eager copies) by call site.

```
=== Jennifer benchmark suite (v4, jennifer) ===
----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
nested read param                     10000         2000            5
wrapped nested read                   10000         2000            1
sortBy callee read                    10000         2000            5
module handle call                    10000          200            0
----------------------------------------------------------------------
total                                                              11
```

```
=== Jennifer benchmark suite (v4, jennifer-tiny) ===
----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
nested read param                     10000         2000            4
wrapped nested read                   10000         2000            1
sortBy callee read                    10000         2000            5
module handle call                    10000          200            0
----------------------------------------------------------------------
total                                                              10
```

| Workload               | per call (Go / TinyGo) | Ratio  | What it shows |
| ---------------------- | ---------------------- | ------ | ------------- |
| `nested read param`    | 2.5 / 2.0 us           | *0.8x* | Borrowed (M30.3): ~40x below one copy of the matrix (0.10 ms on Go before), within a couple of microseconds of the wrapped control. |
| `wrapped nested read`  | 0.5 / 0.5 us           | 1.0x   | Borrowed: the same read through a struct parameter. |
| `sortBy callee read`   | 2.5 / 2.5 us           | 1.0x   | Borrowed (M30.8): the named key no longer turns the borrow off; the cost is the three-element `sortBy` itself. |
| `module handle call`   | <2.5 / <2.5 us         | -      | A module call with a 10 000-node tree argument: no rebuild at the boundary (M29.14), so the 200 calls round to 0 ms on both builds. |
| **total**              |                        | *0.9x* | |

All four gaps are closed: every row sits at its control's level on both builds,
and the whole suite takes 11 ms (Go) and 10 ms (TinyGo) where it took 393 ms
and 549 ms in the 0.27.0-dev+60 figures.

## Memory, page faults, and wall clock

GNU `time`, one process per suite:

| Suite | Build | Wall | User / system | CPU | Peak RSS | Minor faults |
| --- | --- | --- | --- | --- | --- | --- |
| v1 | Go | 3.37 s | 5.27 s / 0.02 s | 156% | 66 MB | 8,572 |
| v1 | TinyGo | 5.19 s | 5.11 s / 0.03 s | 99% | 106 MB | 21,419 |
| v2 | Go | 0.21 s | 0.31 s / 0.02 s | 158% | 67 MB | 5,041 |
| v2 | TinyGo | 0.30 s | 0.26 s / 0.03 s | 99% | 117 MB | 21,256 |
| v3 | Go | 0.35 s | 1.03 s / 0.04 s | 306% | 67 MB | 8,194 |
| v3 | TinyGo | 0.86 s | 0.82 s / 0.03 s | 98% | 107 MB | 24,031 |
| v4 | Go | 0.11 s | 0.18 s / 0.02 s | 182% | 62 MB | 4,858 |
| v4 | TinyGo | 0.21 s | 0.16 s / 0.03 s | 93% | 109 MB | 19,646 |
| v5 | Go | 18.68 s | 29.28 s / 0.27 s | 158% | 62 MB | 12,687 |
| v5 | TinyGo | 16.71 s | 16.62 s / 0.03 s | 99% | 107 MB | 18,641 |

- **Go finishes the frozen suites first** (v1 in 3.37 s vs 5.19 s) for about the
  same CPU time. The gap between `user` and `real` is the concurrent GC on other
  cores plus, in v1, the four `spawn` workers. TinyGo's `user ~= real` shows
  single-thread execution: the cooperative scheduler runs every goroutine on one
  OS thread. The wall clock of v5 says nothing: it runs each row for a set
  time, not a set amount of work.
- **The peak hardly depends on the suite**: 62 to 67 MB on Go, 106 to 117 MB on
  TinyGo, for a run of 0.1 s as for one of 18 s. Most of it is the benchmark
  program itself with the modules it imports, not the workloads.
- **TinyGo uses ~1.7x the peak RSS.** Its cooperative
  scheduler reserves each goroutine's full `-stack-size` (4 MB, sized above the
  catchable call-depth cap) up front, so spawned workers hold reserved stack
  while they are alive, and its simpler collector lets the heap grow further
  between collections. Go grows goroutine stacks on demand from ~8 KB.
- **Page faults** follow the memory: TinyGo takes 1.5 to 4 times Go's. The only
  major faults are 7 in TinyGo's v1 run, the first of that binary, which was read
  from disk.

### Against earlier figures

The same machine and frozen workloads. The columns up to `0.29.0-dev+57`
(`48f4dc96`, Go 1.27.4) are one `--suite all` process each; 0.31.1 is one process
per suite, its times the sum of the four and its peak the highest of them.

`jennifer`:

| Suite / metric | 0.27.0 | 0.27.0-dev+60 | 0.29.0-dev+57 | 0.31.1 |
| --- | --- | --- | --- | --- |
| v1 serial total | 6374 ms | 3857 ms | 2552 ms | 2588 ms |
| v1 parallel section | 1665 ms | 1155 ms | 697 ms | 699 ms |
| v2 total | 253 ms | 138 ms | 130 ms | 120 ms |
| v3 total | 1195 ms | 519 ms | 309 ms | 260 ms |
| v4 total | 1916 ms | 393 ms | 11 ms | 11 ms |
| wall clock | 11.54 s | 6.13 s | 3.76 s | 4.04 s |
| user CPU | 22.16 s | 10.20 s | 5.80 s | 6.79 s |
| peak RSS | ~79 MB | ~28 MB | ~30 MB | ~67 MB |

`jennifer-tiny`:

| Suite / metric | 0.27.0 | 0.27.0-dev+60 | 0.29.0-dev+57 | 0.31.1 |
| --- | --- | --- | --- | --- |
| v1 serial total | 6565 ms | 3001 ms | 2754 ms | 2911 ms |
| v1 parallel section | 3800 ms | 2072 ms | 2022 ms | 2104 ms |
| v2 total | 284 ms | 136 ms | 134 ms | 143 ms |
| v3 total | 4052 ms | 711 ms | 405 ms | 688 ms |
| v4 total | 5619 ms | 549 ms | 9 ms | 10 ms |
| wall clock | 20.53 s | 6.55 s | 5.49 s | 6.56 s |
| user CPU | 20.17 s | 6.48 s | 5.35 s | 6.35 s |
| peak RSS | ~263 MB | ~104 MB | ~90 MB | ~117 MB |

- **0.27.0 to 0.27.0-dev+60**: the 48-byte value (M29.11) did most of the work:
  smaller copies, less allocation and GC work, about a third of the memory. The
  one identity per module struct (M29.14) took the v4 `module handle call` row to
  zero.
- **To 0.29.0-dev+57**: last-use moves and copy elision (M30.2, M30.5, M30.6),
  borrowed nested collections and named callbacks (M30.3, M30.8), statement results
  without a `Value` (M30.4) and in-place `$x = f($x, ...)` (M30.29) took a third off
  Go's v1 serial section, closed the v4 gaps and removed the copy from
  v3's `copy-then-write update`.
- **To 0.31.1**: Go is level on v1 and v4 and a little faster on v2 and v3.
- **Memory, and three TinyGo rows**: in 0.31.0 and 0.31.1 `bench/benchmark.j` also
  held v5 and imported `markdown` and `doctree` for it, whichever suite ran.
  That is most of the higher peak on both builds, not the interpreter. TinyGo's collector
  scans everything loaded on each pass, so its rows that allocate most got slower:
  `list sort/reverse/slice` (249 to 334 ms), `snapshot + write` (176 to 327 ms) and
  `spawn capture` (130 to 237 ms). On Go a larger heap means fewer collections. v5
  has its own program since 0.32.0, so the next figures compare with 0.29.0-dev+57,
  not with the 0.31.1 column.

## Picking a binary

- **Single-thread compute:** the builds trade rows. `jennifer-tiny` leads the
  call and float rows of v1 (~0.8x-0.9x the time); Go leads the long
  integer loop (`primes`, 1.1x), the per-byte scan (1.2x) and the
  allocation-heavy `list` row (2.1x), and posts the lower serial total.
- **End-to-end wall clock / any `spawn` parallelism:** the default **`jennifer`**,
  the only build with multi-core throughput (2.9x-4.2x here); it finishes v1 in
  two thirds of TinyGo's time.
- **JSON, regular expressions, sorting:** `jennifer` (v5: 1.5x to 5.8x).
- **Footprint:** `jennifer` peaks lower (62-67 MB here against 106-117 MB);
  `jennifer-tiny` is for its smaller *binary* and embeddability, not for a smaller
  runtime footprint.
- **Value-heavy work:** a full copy costs 2.4x more on `jennifer-tiny` and a
  `spawn` snapshot ~15x; the copy-avoiding paths (owned update, the defensive
  local copy, borrowed reads, append helper) cost about the same.
- **Byte-oriented work:** reach for the `binary` library (and `net.readAll` /
  `readN`) on either build - the `binary.indexOf` row shows a per-byte loop
  collapsing to effectively free.
- **Numeric work:** `stats` / `linalg` / `math` / `ml` cost about the same on
  both builds (120 ms vs 143 ms); the per-call dispatch loop dominates, not the
  Go-side math.
