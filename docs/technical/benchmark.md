# Benchmarks

Single-binary throughput for the two builds - `jennifer` (standard Go, the
default) and `jennifer-tiny` (TinyGo, the constrained variant) - measured with
`examples/benchmark.j`.

Reference numbers are from `examples/benchmark.j` on an **AMD Ryzen 5
7600X3D** (6 cores, 12 threads; bare metal, desktop idle) - the machine the
suite prints in its own header, from `os.NCPU` plus a `/proc/cpuinfo` read done
in Jennifer. The numbers are machine-specific; the **ratios and the shape** of
the comparison are the stable part. Every figure below comes from one
`--suite all` run of each binary at version `0.29.0-dev+1.09227d4d` (v1 to v4 in
one process, under GNU `time`), so the cross-build comparisons are
like for like, and so is the memory / wall-clock table. Both binaries were built
on the reference machine with **Go 1.27.4** (`jennifer`) and **TinyGo 0.45.0** on
Go 1.27.4 and LLVM 22.1.4 (`jennifer-tiny`); the toolchain is part of what is
measured.

The suite is **versioned** (`--suite v1` / `v2` / `v3` / `v4` / `all`) so its
reference series stays comparable over time. **v1** is the interpreter-throughput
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
> change (`jennifer run examples/benchmark.j --suite all`); do not run the suite
> on other hardware for documentation numbers, and do not run it under
> `jennifer profile`, whose instrumentation is part of what it would measure.

## Suite v1 - `jennifer` (standard-Go binary, default)

```
=== Jennifer benchmark suite ===
build:    go
version:  0.29.0-dev+1.09227d4d
cpu:      AMD Ryzen 5 7600X3D 6-Core Processor (12 cores)
platform: linux/amd64
host:     bare metal (no VM / container hints)

----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
fib(N) recursive                         23            1           17
primes up to LIMIT                   100000            1         1531
newton sqrt batch                     10000        10000           80
monte carlo pi                       500000       500000          303
list sort/reverse/slice               10000          500          186
struct list build+read                10000        10000           13
string join                           10000        10000            4
map insert+read                       10000        10000           21
byte scan naive (per-byte)           500000           10          407
byte scan binary.indexOf (Go)        500000           10            0
----------------------------------------------------------------------
total                                                            2562

----------------------------------------------------------------------
Parallel comparison (workers = 4, scheduler = go)
----------------------------------------------------------------------
Workload                          serial_ms       par_ms      speedup
----------------------------------------------------------------------
primes up to LIMIT                     1531          538         2.85
newton sqrt batch                        80           21         3.81
monte carlo pi                          303          129         2.35
fib(N) x workers                         68           19         3.58
----------------------------------------------------------------------
```

Go runs the serial section single-threaded while its concurrent GC works on other
cores, then reaches multi-core throughput in the parallel section (four
`spawn` workers on separate OS threads).

## Suite v1 - `jennifer-tiny` (TinyGo binary)

```
=== Jennifer benchmark suite ===
build:    tinygo
version:  0.29.0-dev+1.09227d4d
cpu:      AMD Ryzen 5 7600X3D 6-Core Processor (1 cores)
platform: linux/amd64
host:     bare metal (no VM / container hints)

----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
fib(N) recursive                         23            1           16
primes up to LIMIT                   100000            1         1671
newton sqrt batch                     10000        10000           63
monte carlo pi                       500000       500000          259
list sort/reverse/slice               10000          500          261
struct list build+read                10000        10000           13
string join                           10000        10000            3
map insert+read                       10000        10000           18
byte scan naive (per-byte)           500000           10          469
byte scan binary.indexOf (Go)        500000           10            1
----------------------------------------------------------------------
total                                                            2774

----------------------------------------------------------------------
Parallel comparison (workers = 4, scheduler = tinygo)
----------------------------------------------------------------------
Workload                          serial_ms       par_ms      speedup
----------------------------------------------------------------------
primes up to LIMIT                     1671         1697         0.98
newton sqrt batch                        63           72         0.88
monte carlo pi                          259          243         1.07
fib(N) x workers                         64           71         0.90
----------------------------------------------------------------------
```

`os.NCPU` reports `1` here: the usable parallelism of the cooperative
`-scheduler=tasks` build, not the machine's 12 threads. Every goroutine
runs on one OS thread, so the parallel column hovers at ~1.0 by design, dipping
slightly below on rows where spawn setup has no parallel payoff to offset it.

## v1 per-workload comparison (serial section)

Ratios are `tiny_ms / go_ms`; > 1.0 means `jennifer-tiny` is slower, < 1.0
(shown in *italics*) means it is faster.

| Workload                       | tiny (ms) | go (ms) | Ratio  | Where the time goes                                                            |
| ------------------------------ | --------- | ------- | ------ | ------------------------------------------------------------------------------ |
| `fib(N) recursive`             |        16 |      17 | *0.9x* | Call-heavy dispatch; both effectively free.                                    |
| `primes up to LIMIT`           |      1671 |    1531 | 1.1x   | The long integer loop, the single biggest row. Go now leads it by ~0.14 s.     |
| `newton sqrt batch`            |        63 |      80 | *0.8x* | Float arithmetic + dispatch.                                                   |
| `monte carlo pi`               |       259 |     303 | *0.9x* | Float arithmetic + RNG calls.                                                  |
| `list sort/reverse/slice`      |       261 |     186 | 1.4x   | Allocation-heavy: Go's concurrent GC absorbs the sort/reverse/slice churn better. |
| `struct list build+read`       |        13 |      13 | 1.0x   | Append hot loop is O(1); both effectively free.                                |
| `string join`                  |         3 |       4 | *0.8x* | Build-up-a-string pattern is O(1); both free.                                  |
| `map insert+read`              |        18 |      21 | *0.9x* | The advisory map hash index keeps keyed insert+read O(1).                      |
| `byte scan naive (per-byte)`   |       469 |     407 | 1.2x   | A per-byte tree-walker scan of ~500 KB x 10 - the cost the `binary` library exists to remove. |
| `byte scan binary.indexOf (Go)`|         1 |       0 | -      | The same scan through one `binary.indexOf` call (Go `bytes.Index`, SIMD). Both effectively **0 ms** - see below. |
| **total**                      |      2774 |    2562 | 1.1x   | Go posts the lower serial total (~8%).                                         |

The serial section has turned: Go now takes it (2.56 s vs 2.77 s) on the two
longest rows, the integer loop of `primes` and the per-byte scan, plus the
allocation-heavy `list` row. TinyGo still leads the float and small-dispatch
rows (`newton`, `monte carlo`, `string join`, `map`) by 10-25%. **Without the
two byte-scan rows the totals are 2155 ms (Go) vs 2304 ms (TinyGo)**, so Go's
lead is not the byte scan alone. (The milliseconds shift run to run; what holds
is that the builds trade wins by workload shape.)

## The bulk-byte rows

The two `byte scan` rows are the `binary` library's throughput demonstration:
the same search for a 6-byte needle at the **end** of a ~500 KB buffer, 10 times
(so every scan traverses the whole buffer).

- **Naive, per byte** (a `.j` loop comparing bytes one at a time): 407 ms (Go) /
  469 ms (TinyGo). This is the per-byte tree-walker cost byte-oriented code pays.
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
| `primes up to LIMIT` |           1531 |         538 |   **2.85** |               1671 |            1697 |      0.98      |
| `newton sqrt batch`  |             80 |          21 |   **3.81** |                 63 |              72 |      0.88      |
| `monte carlo pi`     |            303 |         129 |   **2.35** |                259 |             243 |      1.07      |
| `fib(N) x workers`   |             68 |          19 |   **3.58** |                 64 |              71 |      0.90      |

Go reaches 2.4x-3.8x on four workers. `primes` now meets its ceiling: trial
division costs about `sqrt(n)` per number, so the worker holding the top
quarter of the range (75 001-100 000) does ~35% of the work and caps the
speedup near 2.85x, which is the measured figure; spawn and scheduling overhead
no longer show. `monte carlo` (2.35x) scales worst: it has the most
per-iteration builtin calls and so the most GC and allocation contention
between workers. `jennifer-tiny` pins the cooperative scheduler, so `spawn`
there is concurrency without multi-core throughput: its column sits at ~1.0.
Use the default binary when parallel throughput matters.

**The parallel section widens the end-to-end gap.** Go crunches it in
**~0.7 s** (538 + 21 + 129 + 19) where TinyGo takes **~2.1 s** (no
parallelism). On the wall clock the full `--suite all` run finished in
**3.79 s on Go vs 5.58 s on TinyGo** (see the memory table below).

## Suite v2 - numeric libraries (`stats` / `linalg` / `math` / `ml`)

The v2 workloads exercise the numeric stack: the Go-side compute plus the
Jennifer <-> Go marshaling of scalars and matrices. Both builds run it serially
(no parallel section). These blocks are from the `--suite all` run, so v2 runs
after v1 in the same process.

```
=== Jennifer benchmark suite (v2 within --suite all, jennifer) ===
----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
stats normal cdf                      50000        50000           38
math regGammaP                        50000        50000           54
linalg matmul NxN                        30          300            9
linalg solve NxN                         30          300            8
ml linreg fit+predict                   500          200           13
ml kMeans cluster                       500           40            5
----------------------------------------------------------------------
total                                                             127
```

```
=== Jennifer benchmark suite (v2 within --suite all, jennifer-tiny) ===
----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
stats normal cdf                      50000        50000           33
math regGammaP                        50000        50000           63
linalg matmul NxN                        30          300            9
linalg solve NxN                         30          300            7
ml linreg fit+predict                   500          200           14
ml kMeans cluster                       500           40            5
----------------------------------------------------------------------
total                                                             131
```

The two builds tie on v2 (127 ms vs 131 ms); no row differs by more than
9 ms. The distribution rows (`stats normal cdf`, `math regGammaP`) dominate
the total (92 of 127 ms on Go, 96 of 131 ms on TinyGo) because they are the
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
`examples/benchmark.j --suite v3`.

```
=== Jennifer benchmark suite (v3 within --suite all, jennifer) ===
----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
owned update g = f(g)                 10000        20000           20
copy-then-write update                10000         2000            2
snapshot + write (detach)             10000         2000          180
borrowed read param                   10000        20000           12
list append helper                    10000        10000            7
nested field write                     1000           50           76
spawn capture                         10000          200           20
----------------------------------------------------------------------
total                                                             317
```

```
=== Jennifer benchmark suite (v3 within --suite all, jennifer-tiny) ===
----------------------------------------------------------------------
Workload                               base        iters      time_ms
----------------------------------------------------------------------
owned update g = f(g)                 10000        20000           15
copy-then-write update                10000         2000            1
snapshot + write (detach)             10000         2000          234
borrowed read param                   10000        20000            8
list append helper                    10000        10000            5
nested field write                     1000           50           65
spawn capture                         10000          200          167
----------------------------------------------------------------------
total                                                             495
```

Per operation on the reference machine (Go / TinyGo), and the cross-build ratio
`tiny_ms / go_ms` as in the v1 table:

| Workload                    | per operation         | Ratio  | What it shows                                                     |
| --------------------------- | --------------------- | ------ | ----------------------------------------------------------------- |
| `owned update g = f(g)`     | 1.0 / 0.8 us a call   | *0.8x* | Runs in place: about **90x cheaper than one copy** of the grid on Go, ~150x on TinyGo. |
| `copy-then-write update`    | 1.0 / 0.5 us a call   | *0.5x* | Runs in place too (M30.29): the defensive local copy no longer costs a copy, ~90x below the snapshot row. |
| `snapshot + write (detach)` | 0.09 / 0.12 ms a copy | 1.3x   | The price of one full copy of a 10 000-cell grid: the baseline.   |
| `borrowed read param`       | 0.6 / 0.4 us a call   | *0.7x* | No copy: a read-only parameter is borrowed.                       |
| `list append helper`        | 0.7 / 0.5 us a call   | *0.7x* | Runs in place: the L205 accumulator is linear when called as `$xs = appendTo($xs, v)`. |
| `nested field write`        | 1.5 / 1.3 us a step   | *0.9x* | Two deep path writes per step (50 passes over 1 000 units), no copy of the list. |
| `spawn capture`             | 0.10 / 0.84 ms a task | 8.4x   | On Go, about one grid copy per task: the snapshot is a full copy. TinyGo adds roughly 0.7 ms of per-task overhead on top. |
| **total**                   |                       | 1.6x   |                                                                   |

The value model behaves as designed on both builds: every path that may avoid a
copy does (owned update, the defensive local copy, borrowed read, append helper,
nested write), and the two paths that must copy cost exactly one copy each. A
full copy of the grid costs about 0.09 ms on Go and 0.12 ms on TinyGo. The
remaining gap is task start-up: each `spawn` costs more under TinyGo's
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
| `module handle call`   | a 10 000-node tree struct declared in `examples/benchmark/tree.j`, passed to that module's one-lookup `has`, 200 calls: a module call with a large argument, which since M29.14 crosses without a rebuild. |

Read `nested read param` against `wrapped nested read`: the same work, and the
ratio is the cost of the copy. The `sortBy` row reads against v3's
`borrowed read param` the same way. `jennifer profile --allocs
examples/benchmark.j --suite v4` shows any copies (eager copies) by call site.

```
=== Jennifer benchmark suite (v4 within --suite all, jennifer) ===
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

```
=== Jennifer benchmark suite (v4 within --suite all, jennifer-tiny) ===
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
| `nested read param`    | 2 / 2 us               | 1.0x   | Borrowed (M30.3): ~50x below one copy of the matrix (0.10 ms on Go before), within a couple of microseconds of the wrapped control. |
| `wrapped nested read`  | 0.5 / 0.5 us           | 1.0x   | Borrowed: the same read through a struct parameter. |
| `sortBy callee read`   | 2.5 / 2.5 us           | 1.0x   | Borrowed (M30.8): the named key no longer turns the borrow off; the cost is the three-element `sortBy` itself. |
| `module handle call`   | <2.5 / <2.5 us         | -      | A module call with a 10 000-node tree argument: no rebuild at the boundary (M29.14), so the 200 calls round to 0 ms on both builds. |
| **total**              |                        | 1.0x   | |

All four gaps are closed: every row sits at its control's level on both builds,
and the whole suite takes 10 ms where it took 393 ms (Go) and 549 ms (TinyGo)
in the previous figures.

## Memory, page faults, and wall clock

GNU `time` on the `--suite all` run (v1 + v2 + v3 + v4) on the reference
machine, version `0.29.0-dev+1.09227d4d`:

| Metric                | `jennifer` (Go)  | `jennifer-tiny` (TinyGo) |
| --------------------- | ---------------- | ------------------------ |
| wall clock (real)     | 3.79 s           | 5.58 s                   |
| user / system         | 5.87 s / 0.11 s  | 5.54 s / 0.02 s          |
| CPU                   | 158%             | 99%                      |
| peak resident (RSS)   | ~30 MB           | ~80 MB                   |
| minor page faults     | ~35,300          | ~18,700                  |
| major page faults     | 0                | 0                        |

- **Go finishes clearly faster end-to-end** (3.79 s vs 5.58 s) while spending
  about the same CPU-seconds (5.9 s user at 158% CPU). The gap between `user`
  and `real` is the concurrent GC on other cores plus the four `spawn` workers
  running in parallel during the parallel section. TinyGo's `user ~= real` at
  99% CPU shows single-thread execution: the cooperative scheduler runs every
  goroutine on one OS thread.
- **TinyGo uses ~2.7x the peak RSS** (~80 MB vs ~30 MB). Its cooperative
  scheduler reserves each goroutine's full `-stack-size` (4 MB, sized above the
  catchable call-depth cap) up front, so spawned workers hold reserved stack
  while they are alive, and its simpler collector lets the heap grow further
  between collections. Go grows goroutine stacks on demand from ~8 KB, so its
  footprint stays small and flat.
- **Go takes ~1.9x the minor page faults** (~35k vs ~19k): Go keeps a small
  heap and hands pages back between collections, so it touches fresh pages
  again, where TinyGo holds on to the larger heap it already touched. With far
  fewer copies, Go's count fell to a fifth of the previous figure. Neither
  build takes any major faults.

### Against earlier figures

The same `--suite all` run on the same machine: the 0.27.0 release binaries
(their own `examples/benchmark.j`; the v1 to v4 workloads are frozen, so the
rows are the same work), the previous reference figures
(`0.27.0-dev+60.8fbf5a01`, built with TinyGo 0.44.0), and now:

| Suite / metric | Go 0.27.0 | Go 0.27.0-dev+60 | Go now | TinyGo 0.27.0 | TinyGo 0.27.0-dev+60 | TinyGo now |
| --- | --- | --- | --- | --- | --- | --- |
| v1 serial total | 6374 ms | 3857 ms | 2562 ms | 6565 ms | 3001 ms | 2774 ms |
| v1 parallel section | 1665 ms | 1155 ms | 707 ms | 3800 ms | 2072 ms | 2083 ms |
| v2 total | 253 ms | 138 ms | 127 ms | 284 ms | 136 ms | 131 ms |
| v3 total | 1195 ms | 519 ms | 317 ms | 4052 ms | 711 ms | 495 ms |
| v4 total | 1916 ms | 393 ms | 10 ms | 5619 ms | 549 ms | 10 ms |
| wall clock | 11.54 s | 6.13 s | 3.79 s | 20.53 s | 6.55 s | 5.58 s |
| user CPU | 22.16 s | 10.20 s | 5.87 s | 20.17 s | 6.48 s | 5.54 s |
| peak RSS | ~79 MB | ~28 MB | ~30 MB | ~263 MB | ~104 MB | ~80 MB |
| minor page faults | ~285,900 | ~171,400 | ~35,300 | ~93,300 | ~24,700 | ~18,700 |

From 0.27.0 to the previous figures, the 48-byte value (M29.11) did most of the
work: smaller copies, less allocation and GC work, about a third of the
memory; the one identity per module struct (M29.14) took the v4
`module handle call` row to zero. Since then, the 0.29.0 copy and dispatch work
(last-use moves and copy elision, M30.2 / M30.5 / M30.6; borrowed nested
collections and named callbacks, M30.3 / M30.8; statement results without a
`Value`, M30.4; in-place `$x = f($x, ...)`, M30.29) took Go's v1 serial section
another third down (`primes` 2387 to 1531 ms, the per-byte scan 628 to 407 ms,
`list` 316 to 186 ms), closed the v4 gaps on both builds (393 / 549 ms to
10 ms), and removed the copy from v3's `copy-then-write update` (194 / 218 ms to
2 / 1 ms). Go now runs the whole suite 3.0x faster than 0.27.0 and TinyGo 3.7x.

## Picking a binary

- **Single-thread compute:** the builds trade rows. `jennifer-tiny` leads the
  float and small-dispatch rows of v1 (~0.8x-0.9x the time); Go leads the long
  integer loop (`primes`, 1.1x), the per-byte scan (1.2x) and the
  allocation-heavy `list` row (1.4x), and posts the lower serial total.
- **End-to-end wall clock / any `spawn` parallelism:** the default **`jennifer`**,
  the only build with multi-core throughput (2.4x-3.8x here); it finishes the
  whole suite in two thirds of TinyGo's time.
- **Footprint:** `jennifer` for a small, on-demand memory profile (~30 MB peak);
  `jennifer-tiny` trades ~2.7x the RSS for its smaller *binary* and
  embeddability, not for a smaller runtime footprint.
- **Value-heavy work:** a full copy costs ~1.3x more on `jennifer-tiny`, a
  `spawn` snapshot ~8x; the copy-avoiding paths (owned update, the defensive
  local copy, borrowed reads, append helper) cost the same or less.
- **Byte-oriented work:** reach for the `binary` library (and `net.readAll` /
  `readN`) on either build - the `binary.indexOf` row shows a per-byte loop
  collapsing to effectively free.
- **Numeric work:** `stats` / `linalg` / `math` / `ml` cost the same on both
  builds (127 ms vs 131 ms); the per-call dispatch loop dominates, not the
  Go-side math.
