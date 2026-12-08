# Debugger (`cmd/jennifer/debug.go`, `internal/interpreter/debug.go`)

`jennifer debug <prog.j> [args...]` runs a program under a terminal debugger:
breakpoints by line or by function, stepping, and a look at a stopped task's
stack, variables and expressions. The session starts at a prompt before the
program runs, so breakpoints can be set first:

```text
$ jennifer debug app.j
jennifer debug: app.j (type help for the commands; continue runs it, step stops at its first statement)
(debug) break inner
breakpoint 1 at inner, app.j:11:5
(debug) continue
[task 1] breakpoint 1: inner at app.j:11:5
   11 |     def doubled as int init $n * 2;
(debug) stack
*#0  inner at app.j:11:5
 #1  outer at app.j:16:5
 #2  <top level> at app.j:22:1
(debug) print $n * 10
30
(debug) finish
[task 1] outer at app.j:17:5
   17 |     def b as int init inner($p.y);
```

## Commands

| Command | Short | Effect |
| --- | --- | --- |
| `break LOC` | `b` | Stop at `LOC`: `LINE` (in the program's file), `FILE:LINE`, `FUNC`, or `STEM.FUNC` for a module function (`web.run`, `util.shout`). |
| `delete N` / `delete all` | `d` | Remove a breakpoint, or all of them. |
| `breakpoints` | `info` | List the breakpoints and the catch setting (its kinds sorted). |
| `catch [KIND...]` / `catch off` | | Stop where an error is thrown: any kind, or the kinds given (`catch value limit`). |
| `continue` | `c` | Run until a breakpoint, a catch or Ctrl-C. Before the program starts, also `run` / `r`. |
| `step` | `s` | Run to the next statement of the task, into a called function. Before the program starts, stop at its first statement. |
| `next` | `n` | Run to the next statement of the task in the current function or a caller; calls run through (a breakpoint inside one still stops). Before the program starts, the same as `step`. |
| `finish` | | Run until the current function has returned: the next statement in a caller. Refused in the outermost frame. |
| `print EXPR` | `p` | Evaluate an expression in the selected frame. |
| `locals` | | The selected frame's variables, with declared types. |
| `stack` | `bt` | The stopped task's frames, innermost first; `*` marks the selected one. |
| `frame N` | | Select frame `N` for `print`, `locals` and `list`. |
| `list` | `l` | Eleven source lines around the selected frame's statement. |
| `tasks` | | The main task and the spawned tasks still running: state, position, where each was spawned. |
| `help` | `h` | The command list. |
| `quit` | `q` | End the session and the program. |

A line starting with `#` is a comment. `print`, `locals`, `stack`, `frame`,
`list`, `tasks` and `finish` need a stopped task; before the program starts
they say so.

**Locations.** A file is matched as given, as an absolute path, or by its
trailing path components (`util.j`, `lib/util.j`, `<sys>/web.j` for a system
module). A line with no statement of its own (a blank line, a comment, a
`func` header, a closing brace) moves the breakpoint to the next statement in
the file, and the session says so (`breakpoint 2 at app.j:11:5 (line 9 has no
statement)`); a line past the file's last statement is refused. A breakpoint
on a `for` header line stops at the loop statement, not at its `init` or
`step`. A function breakpoint stops at the function's first statement, at
every call. A breakpoint in a module that has not loaded yet (`break
util.shout`, `break util.j:5`) is *pending* and resolves when the module
loads; an unknown function of the entry program is refused at once.

**Where a task stops.** Every stop is at the start of a statement, before it
runs, except a catch stop, which is at the statement that threw, after the
error arose and before any frame unwinds (its locals are still there). A
breakpoint stops each time its statement runs (each loop iteration).

**Positions** show like the profiler's: relative to the working directory when
under it, `<sys>/web.j` for a system module, else in full.

## `print`

`print` evaluates an expression the way the REPL does, in the selected frame:
its parameters and locals, then the globals. A spawned task sees its own copy
of every global and of the locals around its `spawn`, taken when it started,
also those its code never reads: under the debugger a task copies them all,
where a run without it copies only what the task reads. Strings are shown quoted, compound values in their literal form, and
a value longer than 4096 bytes is cut with a note.

`print` never changes the program's state, so it refuses what could:

| Refused | Why |
| --- | --- |
| A statement (`$x = 1`) | No assignment from the debugger. |
| A call of a user or module function, or of a `func` value | It can write globals or do I/O. |
| A call of a library the program does not `use`, or of a function the library does not have | The program's `use` lines decide which libraries `print` reaches; the error names the missing `use`. |
| A library call outside `binary`, `convert`, `crc`, `decimal`, `encoding`, `hash`, `json`, `lists`, `maps`, `math`, `path`, `regex`, `stats`, `strings`, `toml`, `yaml` | Those compute from their arguments; the rest (`io`, `fs`, `channel`, `task`, ...) act. Within these libraries `print` calls only the functions on its list, so a new one is refused until it is added. |
| `hash.stream`, `update`, `finalize`, `discard`, and the same in `crc` | They create or change a stream handle. |
| `math.rand`, `randInt`, `randSeed`, `lists.shuffle`, `stats.normalSample` | They advance or reseed the shared random source. |
| `lists.map` and the other callback builtins | They run user code. |
| `spawn` | It starts a task. |
| A moved variable (below) | Its value is no longer its own. |

An expression that fails (an index out of bounds, an unknown variable) prints
`error: ...` and the session goes on. The evaluation runs on a call chain of
its own, so it is charged to neither the task's allocation budget nor its
recursion memory.

**Moved values.** A variable whose value was taken without a copy (the last use
of a parameter, `def out as Doc init $doc;`, M30.5; `$v = f($v)` while `f`
runs; the in-place builtins of M30.29) still holds a value, but it is the new
owner's, which may since have changed it. `locals` shows such a variable as
`<moved>` and `print` refuses it. The mark is per function activation: set
when the moving statement runs, cleared when a statement binds the variable
again (a `def`, an assignment, the next pass of a `for` loop over it). A
debugger read never moves a value: `print` parses its expression without the
resolver, so no move or in-place mark applies to it.

## Tasks

A breakpoint pauses the task that hits it; the other tasks keep running. A
second task that stops while one is stopped waits for its turn and stops when
the first resumes, so at most one task is stopped at the prompt. Commands
apply to the stopped task, and `step` / `next` / `finish` follow only it: a
`spawn` it runs is not stepped into (a breakpoint in the spawn body stops the
new task). `tasks` lists them:

```text
(debug) tasks
  task 1  running  app.j:14:1  (main)
* task 2  paused   app.j:6:5  (spawned at app.j:11:27)
  task 3  waiting  app.j:6:5  (spawned at app.j:15:27)
```

`running` tasks show the statement they run, or the one they ran last when
blocked in a builtin (`task.wait`, a channel). A task's stack starts at its
spawn body (`<spawn>`, or `<spawn in f>` inside function `f`). Task numbers
count in spawn order; tasks that finished are left out.

There is no `pause all`: stopping every task would leave the ones blocked in
a builtin running anyway, and one paused task already shows its own state.

## Input, output and Ctrl-C

The program keeps its stdin, stdout and stderr: `io.readLine` reads what it
would under `run`. The debugger reads its commands from the terminal itself,
`/dev/tty`, with the REPL's line editor and history, and writes the session
there. Without a terminal (CI, a pipe, Windows) it refuses to start, unless
the commands come from a file:

| Flag | Effect |
| --- | --- |
| `--commands FILE` | Read the commands from `FILE`, one per line, echo each after the prompt, and write the session to stderr. The end of the file is `quit`. |
| `--sysmoddir D`, `-I DIR`, `--vendor DIR` | Module resolution, as for `run`. |
| `-h`, `--help` | Print the usage and exit 0. |

Every valued flag also takes the `--flag=VALUE` form (`--commands=FILE`); see
[arguments every subcommand shares](cli.md#arguments-every-subcommand-shares).

Ctrl-C while the program runs asks the next statement any task reaches to stop
(`[task 1] interrupted: ...`). A second Ctrl-C before any task stopped (all of
them blocked in builtins) ends the process. A program that catches SIGINT
itself (`os.catchSignal("int")`) keeps it.

**Exit status.** The program's, when it ran to its end (as under `run`,
including an uncaught error, 1, and the unwaited-task scan). `quit` or the end
of the commands while the program runs ends both with status 1; `quit` before
it starts, 0. When the program ends while a task is stopped, that task's turn
ends first; tasks still running stop at their next statement for good.

`jennifer debug -` (a program on stdin) is refused: the debugger shows source
lines from the file.

## Engine (`internal/interpreter/debug.go`)

The front end (the terminal here; a Debug Adapter Protocol server for editors
is DRAFT#35) drives a `Debugger`: `NewDebugger`, `AddProgram` (registers the
entry program before it runs), `Interpreter.SetDebugger`, `Break` / `Delete` /
`SetCatch`, `RequestPause`, `StepIntoEntry`, `Tasks`, `End` / `Kill`. Every stop
calls `OnStop` on the goroutine of the task that stopped, and its return value
(`ResumeContinue`, `ResumeStep`, `ResumeNext`, `ResumeFinish`, `ResumeKill`)
resumes the task. The `Stop` it gets reads that task's state (`Frames`,
`Locals`, `Eval`) while the task waits in `OnStop`, on the task's own
goroutine, so nothing is read across goroutines.

**The hook.** `execStmt` already had one gate, `i.prof == nil`, for the
profiler. Under it, a second nil check sends each statement to `debugStmt` when
a debugger is installed; an undebugged run pays that one check per statement.
`debugStmt` pushes the statement on the call chain's stack (`CallChain.dbg`,
goroutine-local like the sampler's stack, so no lock), checks one atomic flag
(`armed`: any breakpoint, catch, pause request, step into the program, or the
session's end) or the chain's own step mode, runs the statement, and on an
error checks the catch. Breakpoints are a statement-keyed map, replaced (not
changed) on each edit, so a running task reads it without a lock.

**Frames.** The stack holds statements, each with its environment and
interpreter (a module's own, for its functions). Registration (`AddProgram`,
and `Run` for each module) walks the AST once and records, per statement, its
function and whether it is a direct statement of a function body, the top
level or a spawn body. Such a statement starts a frame one deeper than the
statement below it, the caller's; any other statement is in the frame of the
one below. So a frame is found without a hook on calls, recursion included.
`locals` walks the frame's environments from its statement's up to (not into)
the globals, the slot-backed bindings by their names; a spawn body's frame
includes its captured locals.

**Steps** compare frame depths: `step` stops at the chain's next statement,
`next` at the next one at the same depth or shallower, `finish` at the next one
shallower. A chain is one task's (a module call or a callback keeps the
caller's chain); `step` therefore does not follow into another task.

**Turns.** A stop takes the debugger's turn mutex for the whole `OnStop`; a
second task blocks on it in the `waiting` state. `Kill` (and `ResumeKill`) park
every task that reaches another statement, and close `Done`.

**Catch** checks an error when the statement that returned it is the first on
the chain to see it (an error already reported is remembered, so it does not
stop again as it propagates), classified by `ClassifyError`'s kind.

**TinyGo.** The engine is in both builds (it costs `jennifer-tiny` the one nil
check). The `debug` subcommand is built like the other development tools
(`!tinygo || tinygo_devtools`): `jennifer-tiny` stubs it, `jennifer-tiny-dev`
has it, without the Ctrl-C pause (signals keep their default dispositions
there, as in the REPL).

Part of the [CLI reference](cli.md).
