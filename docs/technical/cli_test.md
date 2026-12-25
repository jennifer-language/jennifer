# Test runner (`cmd/jennifer/test.go`, `internal/lib/testing`)

`jennifer test <file.j>` discovers a file's `test*` functions, runs each with
optional `setUp` / `tearDown` hooks, and reports pass / fail. It is the
`testing` library's assertions and runner primitives wired into a subcommand,
the same shape as `fmt` / `lint` / `profile`. `-h` / `--help` prints the
usage. Valued flags take `--flag=VALUE` or `--flag VALUE` (`--filter Greeting`);
`--coverage` takes its optional format only as `--coverage=json`
([arguments every subcommand shares](cli.md#arguments-every-subcommand-shares)).

## A test file

```jennifer
use testing;

def state as int init 0;

func setUp() {              # runs before every test*
    $state = 10;
}

func testAddsUp() {
    testing.assertEqual(2 + 3, 5);
    testing.assertEqual($state, 10);
}

func testGreeting() {
    testing.assertContains("hello world", "world");
    testing.assertTrue(len("abc") == 3);
}

func testDeliberateFail() {
    testing.assertEqual(2 + 2, 5);      # oops
}
```

Running it prints one line per test and a summary; a failure names the
error kind, the source position (absolute path) and the mismatch:

```text
$ jennifer test mathtest.j
PASS testAddsUp (0 ms)
FAIL testDeliberateFail (0 ms)
     [assertion] .../mathtest.j:20:5 assertEqual: 4 != 5
PASS testGreeting (0 ms)

2 passed, 1 failed, 3 total
```

## Discovery and hooks

- A **test** is any top-level `func` whose name begins with `test`
  (`testAddsUp`, `testGreeting`, ...). The file's top level runs once first, so
  `def`s and `use` / `import` are in place before any test.
- **`setUp`** (if defined) runs before each test; **`tearDown`** after each.
  Both are optional, looked up by name, and absent by default - the shape of an
  xUnit fixture without the class.
- **Tasks** a test spawned and left unobserved (never `task.wait`ed or
  `discard`ed): after a passing test the runner waits for them, as a program's
  end does, and fails the test on the first error one ended with. After a
  failing test it waits for none, so a task left blocked (a fake server the
  test never called) cannot hold the run.

- The file's **requirement header** (`# pragma-jennifer-*`), and that of the
  module a `_test.j` overlay tests, is checked as `run` and `import` check it:
  one this build does not meet exits `2`.
- The terminal is restored when the run ends, as under `run`, if a test left it
  in raw mode.

## Flags

| Flag              | Effect                                                                                       |
| ----------------- | -------------------------------------------------------------------------------------------- |
| `--filter=REGEX`  | Run only the `test*` functions whose name matches `REGEX` (e.g. `--filter=Greeting`); other functions never run. |
| `--format=text`   | Human-readable, one line per test (default).                                                 |
| `--format=tap`    | TAP version 14 - CI-friendly, with a YAML diagnostic block per failure. The tested program's own output goes to stderr, so stdout parses. |
| `--format=junit`  | JUnit XML - for CI dashboards that consume it. The tested program's own output goes to stderr. |
| `--isolated`      | Run each test in a fresh interpreter subprocess: clean state per test, coarser reporting (a pass/fail line, no in-process kind / position). `setUp` / `tearDown` run in the subprocess. A failure shows the first and last 64 KiB of the test's output. A signal that ends the runner ends the running test too. Needs a file, not `-`. |
| `--timeout=MS`    | With `--isolated`: a test still running after `MS` milliseconds is stopped and fails with kind `timeout`. Refused without `--isolated`, and with `--coverage` / `--profile` (which run in process), since a test in the shared interpreter cannot be stopped. |
| `--allow-empty`   | Exit `0` when no test function is found (none by the `test*` convention, or none matching `--filter`). Without it an empty suite exits `2`. |
| `--coverage[=FMT]`| Also report statement coverage: which executable positions in the tested file(s) ran. `text` (default) prints a per-file and total percentage plus the never-executed positions; `json` emits a machine-readable form (the tested program's own output then goes to stderr). Runs in-process (so it overrides `--isolated`). |
| `--profile`       | Also write the statement profile - hits, self, wait and cumulative wall-clock time per source position with its function and source line, the [`jennifer profile`](cli_profile.md) table - to **stderr**, so the test report (and a `--coverage=json` report) keep stdout. The way to profile a module through its `_test.j` overlay, which `jennifer profile` cannot run. Runs in-process (overrides `--isolated`). |

## Coverage

`--coverage` reuses the [profiler](cli_profile.md)'s per-position hit data (no
second counting path): the tests run with statement profiling live, and the
report intersects the recorded hits with every executable statement position
statically walked from the AST. Coverage is scoped to the tested program's
files, so an imported module that merely ran does not skew it. A module overlay
(`MODULE_test.j`) reports the module file and the test file separately.

```text
$ jennifer test --coverage mathlib_test.j
... test report ...

Coverage (statements):
  .../mathlib.j       12/14  (85.7%)
    uncovered: 33:5, 41:9
  .../mathlib_test.j  8/8  (100.0%)
  total: 20/22 (90.9%)
```

`--coverage=json` puts the machine-readable report on **stdout** (files, per-file
`covered` / `total` / `percent` / `uncovered` positions, and the grand total);
the human test report moves to **stderr** so a tool can parse stdout directly -
the same "machine format owns stdout" rule `jennifer profile --format=pprof`
uses.

The same run in TAP:

```text
$ jennifer test --format=tap mathtest.j
TAP version 14
1..3
ok 1 - testAddsUp
not ok 2 - testDeliberateFail
  ---
  kind: assertion
  message: "assertEqual: 4 != 5"
  file: .../mathtest.j
  line: 20
  col: 5
  ...
ok 3 - testGreeting
```

## Exit codes

| Code | Meaning                                       |
| ---- | --------------------------------------------- |
| `0`  | All tests passed.                             |
| `1`  | At least one test failed.                     |
| `2`  | Runner error (parse / lex / IO), or no test functions found - no tests ran. |

The `0` / `1` / `2` split matches `jennifer lint`, so a CI step can treat
"failures" and "the tool broke" differently. An empty suite counts as a runner
error, so a gate that only checks the exit status cannot pass an overlay with
nothing in it; `--allow-empty` accepts one that is empty on purpose.

## Assertions

Seven builtins from the `testing` library (`internal/lib/testing/assertions.go`,
built into **both** binaries). On failure each throws the canonical
`Error{kind: "assertion"}` positioned at the call site, which the runner catches
and classifies exactly like a user `throw`:

| Assertion                              | Passes when                                              |
| -------------------------------------- | -------------------------------------------------------- |
| `testing.assertEqual(a, b)`            | `a` equals `b` (value **and** kind).                     |
| `testing.assertNotEqual(a, b)`         | `a` differs from `b`.                                    |
| `testing.assertTrue(cond)`             | `cond` (a `bool`) is `true`.                             |
| `testing.assertFalse(cond)`            | `cond` is `false`.                                       |
| `testing.assertContains(container, x)` | `x` occurs in the string / list `container`, or is a key of the map `container`. |
| `testing.assertThrows(name, kind)`     | calling the zero-arg function `name` throws an `Error` or error struct of that `kind`. |
| `testing.assertThrowsArgs(name, args, kind)` | calling function `name` with the `args` list bound to its parameters throws an `Error` or error struct of that `kind`. |

`assertThrows` takes the function **name** as a string (not a `func` value), and
the interpreter's `CallByName` invokes it. `testing.assertThrowsArgs(name, args,
kind)` and `testing.runArgs(name, args)` bind arguments through
`CallByNameWith`; the zero-arg `CallByName` is the entry point the runner itself
uses.

## Flow (implementation)

The subcommand parses, preprocesses, and runs the file (functions hoist, top level
executes for setup), then:

- **Module overlay** - for `MODULE_test.j` with a sibling `MODULE.j`, the
  module's tokens are spliced in front of the test file and the pair runs as one
  program in module context, so tests reach private names by bare identifier.
  Because the splice also puts the test file's `use` / `import`s in scope for the
  module's code, the module is first checked **on its own** for a namespace it
  references but never declares (lint's `L112`, `moduleDeclaresItsNamespaces`):
  a module that forgot a `use` / `import` would otherwise pass its suite and fail
  the first time it is imported. A finding fails the run (exit 2) before
  any test executes. Both files may import the same module under the same alias
  (a no-op re-import).
- **Discovery** - `Interpreter.MethodNames()` filtered to `test*`, narrowed
  by `--filter` (which never adds a function outside the prefix).
- **Per test** - `setUp` if present, run the test through `CallByName` (timing +
  `ClassifyError` into a record), `tearDown` if present.
- **Report** - `--format=text|tap|junit` via `testinglib.RenderReport`; the
  exit-code split above.
- **`--isolated`** - `os.Executable()` re-invokes the binary as
  `jennifer test --testing-single=METHOD FILE.j` (runs exactly one function
  between `setUp` and `tearDown`, prints a one-line result); the parent records
  the child's exit code and line. Each child reads the file again, so `-`
  (stdin) is refused with `--isolated`.

**Catchable builtin errors.** A Go builtin can raise a *catchable* Jennifer
error with a custom `kind`: `builtinError` passes an `*ErrorSignal` /
`*ExitSignal` through unwrapped (and keeps an already-positioned `runtimeError`
with its `kind`) instead of flattening it into a fresh `runtimeError`, so
`interpreter.RaiseError(kind, msg, ...)` throws a real Jennifer error, and
`BuiltinCtx` carries the call-site `file/line/col` so it anchors at the call.

**TinyGo.** The subcommand is build-tag split like the other dev tools:
`test.go` (`!tinygo || tinygo_devtools`) has it, `devtools_tinygo.go` stubs it
in `jennifer-tiny`. `jennifer-tiny-dev` (the `tinygo_devtools` build, in the
container images) runs it on the constrained runtime, which is how deck CI
checks a `jennifer-tiny` claim; `--isolated` is refused there (no `os/exec`). The assertion
vocabulary and runner primitives live in the always-built `testing` library, so
a hand-written TinyGo suite can still call `testing.assertEqual` /
`testing.run` directly.

Part of the [CLI reference](cli.md).
