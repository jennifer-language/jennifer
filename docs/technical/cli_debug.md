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
itself (`os.catchSignal("int")`) keeps it. SIGTERM and SIGHUP end the session,
the terminal restored first.

**Exit status.** The program's, when it ran to its end (as under `run`,
including an uncaught error, 1, and the unwaited-task scan). `quit` or the end
of the commands while the program runs ends both with status 1; `quit` before
it starts, 0. When the program ends while a task is stopped, that task's turn
ends first; tasks still running stop at their next statement for good.

`jennifer debug -` (a program on stdin) is refused: the debugger shows source
lines from the file.

## Editors: `jennifer debug --dap` (`cmd/jennifer/dap.go`)

`jennifer debug --dap` serves the Debug Adapter Protocol on stdin and stdout
(`Content-Length` framing, JSON), so an editor's debugger UI drives the same
engine: breakpoints, stepping, the stack, variables and a debug console. It
takes no other arguments; the editor's `launch` request names the program.
Default binary only: `jennifer-tiny-dev` has the terminal debugger and refuses
`--dap`.

### Editor setup

| Editor | Setup |
| --- | --- |
| VS Code | The extension in `editors/vscode/` contributes the `jennifer` debug type; <kbd>F5</kbd> in a `.j` file debugs it. The setting `jennifer.path` names the interpreter. |
| Zed | Install `editors/zed/` as a dev extension (**zed: install dev extension**; Zed registers a debug adapter only through an extension). Copy `editors/zed/debug.json` to `.zed/debug.json`. `dap.Jennifer.binary` in `settings.json` overrides `jennifer` on `PATH`. |
| Helix | Append `editors/helix/languages.toml` to `~/.config/helix/languages.toml`; `:debug-start launch main.j`. |
| Neovim (nvim-dap) | The adapter and a configuration, below. |

```lua
local dap = require("dap")
dap.adapters.jennifer = { type = "executable", command = "jennifer", args = { "debug", "--dap" } }
dap.configurations.jennifer = {
  { type = "jennifer", request = "launch", name = "Debug file", program = "${file}" },
}
```

### Launch arguments

| Argument | Effect |
| --- | --- |
| `program` | The `.j` file (required). Checked, parsed and loaded by `launch`: an error is the `launch` response's message, with the source line and caret. |
| `args` | The program's arguments (`os.ARGS` after the file). |
| `cwd`, `env` | The working directory and added environment variables, applied to the adapter process before the program loads. |
| `stopOnEntry` | Stop at the entry program's first statement (stop reason `entry`). |
| `noDebug` | Run without the debugger installed: no stops; breakpoints answer unverified. |
| `sysmoddir`, `includes`, `vendor` | Module resolution, as `--sysmoddir`, `-I` and `--vendor`. |

The session order is the protocol's: `initialize`, `launch` (the response,
then the `initialized` event), the breakpoint requests, `configurationDone`
(the program starts), and at its end `exited` (the exit status, as under
`run`) and `terminated`. `terminate` and `disconnect` end the program: every
task stops for good at its next statement, a stopped one at once.

### Requests

| Request | Maps to |
| --- | --- |
| `setBreakpoints` | `Break` per line, replacing the file's breakpoints. A line with no statement moves to the next one (the response's `line`); one past the last statement is unverified with the reason. A file not loaded yet is pending (unverified), and a `breakpoint` event reports it once its module loads. |
| `setFunctionBreakpoints` | `Break` by `FUNC` or `MODULE.FUNC`; a module function is pending until its module loads. |
| `setExceptionBreakpoints` | The catch, by filter (below). |
| `threads` | `Tasks`: `main` (thread 1) and `task N (spawned at FILE:LINE)`. |
| `stackTrace` | The stopped task's frames. For a task that is not stopped, one frame: the statement it runs (or ran last), with no scopes. |
| `scopes` | `Locals` and `Globals` (the frame's program or module, a spawned task's own copy); a top-level frame has `Locals` only inside a block (a loop, an `if`) that declared variables, and lists just those there. |
| `variables` | A frame's variables, or a compound value's parts: list items (`indexedVariables`), map entries, struct and enum fields. `start` / `count` page each of them. Each compound value gets a `variablesReference` when listed, the same one for the rest of the stop, expanded only when asked. A moved variable shows `<moved>`. `evaluateName` is set (`$p.x`, `$xs[1]`, `$m["k"]`), so **Add to Watch** works. |
| `evaluate` | `print`'s evaluator in the given frame (the innermost without `frameId`), with its refusals; a compound result is expandable. Needs a stopped task. |
| `continue`, `next`, `stepIn`, `stepOut` | `continue`, `next`, `step`, `finish`, for the stopped task only; `stepOut` in the outermost frame is refused. |
| `pause` | `RequestPause`: the next task to reach a statement stops (the `stopped` event names it), whichever thread was asked. |
| `exceptionInfo` | The error's kind (`exceptionId`), message, and `breakMode`: `unhandled` when no `try` on the task's stack catches it, else `always`. |
| `source` | The text of a system module (below). |
| `terminate`, `disconnect` | End the program; `disconnect` also ends the adapter (status 0). |

Not offered: `attach` (refused), `setVariable`, `restart`, `stepBack`,
`goto`, data breakpoints.

**Stops.** One task stops at a time, as in the terminal (`allThreadsStopped`
false); the others run on, and a second task that stops waits for the first to
resume, then reports its own `stopped` event. Requests that read a task
(`stackTrace`, `scopes`, `variables`, `evaluate`, `exceptionInfo`) and the
step requests run on the stopped task's goroutine; frame ids and variable
references are valid for that stop only, and a reference from an earlier stop
is refused.

**Conditions, hit counts and logpoints.** The adapter checks them each time a
task reaches the breakpoint's statement, before anything is reported:

| Field | Meaning |
| --- | --- |
| `condition` | An expression, evaluated as `evaluate` does in the innermost frame; the task stops when it is `true`. It is parsed when set (a syntax error, or a statement, leaves the breakpoint unverified with the reason). One that fails to evaluate (an unknown variable, a refused call) or is not a `bool` **stops** the task, with the error as the `stopped` event's `text` and on the console; it is never taken as false. |
| `hitCondition` | `N` (the Nth hit), `== N`, `> N`, `>= N`, `< N`, `<= N`, `% N` (every Nth), N from 1. Hits count the times the condition held. Anything else is unverified. |
| `logMessage` | A logpoint: the message is printed as an `output` event (category `console`) and the task goes on. `{EXPR}` is replaced by the value (a string unquoted), `{{` and `}}` are literal braces; every expression is parsed when set. A failing expression stops, as a condition does. |

A step that ends on a breakpoint whose condition is false (or on a logpoint)
still stops there, as a step.

**Exception filters.** Each stops a task where an error is thrown, before any
frame unwinds, by `ClassifyError`'s kind:

| Filter | Stops at |
| --- | --- |
| `uncaught` (on by default in VS Code) | An error no `try` on the throwing task's stack encloses. An error a spawned task does not catch counts as uncaught there, though `task.wait` rethrows it; one a library catches after it called back into Jennifer code (`web.onError`) is not seen as caught. |
| `all` | Every error. |
| `limit`, `timeout`, `closed`, `cancelled`, `value` | The generic kinds. |
| `kinds` | The kinds listed in its condition (`http, sql`); without a condition it is refused. |

**System modules.** A frame in the system module directory carries a
`sourceReference` (name `<sys>/web.j`, hint `deemphasize`), and `source`
returns the file the interpreter loaded, so the editor shows it read-only
instead of opening the installed copy as an editable file.

**Input and output.** stdin and stdout carry the protocol, so the program's
stdin is `/dev/null`, and its stdout and stderr go out as `output` events
(`stdout`, `stderr`; a split UTF-8 sequence is held until complete). On unix the
adapter moves the protocol to private copies of descriptors 0 and 1 and points
1 and 2 at pipes it reads, so a library or a child process (`os.spawn`
with `"inherit"`) writing to the real descriptors cannot corrupt the protocol
stream. The adapter's own diagnostics go to the original stderr, which editors
keep in their adapter log.

**Protocol errors.** A request out of order (before `initialize`, a second
`launch`, `configurationDone` before `launch`), an unknown command, or
arguments of the wrong type get an error response, and the session goes on.
Broken framing (no `Content-Length`, a header without `:` or not ending in CR
LF, a body over 16 MiB, the stream ending inside a message) or a body that is
not a JSON request (no positive `seq`, no `command`, a `response` or an
`event`: the adapter sends no reverse requests) ends the session with status 1
and a message on stderr; the end of input between messages ends it with
status 0. Either way the program is stopped.

**Why launch only.** The engine is installed before the program's first
statement (`SetDebugger`, statement registration as each module loads); a
process started by `jennifer run` has neither, and keeping them in every run
would cost every statement the debugger's check, so there is nothing to
attach to.

**Why no `setVariable`.** A write from the debugger would bypass what an
assignment checks and records: the declared type, the move marks of M30.2 and
M30.29 (a moved variable's value belongs to another owner), the nesting cache
of a compound and a spawned task's snapshot of the globals. `print` is
read-only by design; writing is not a small addition to it.

## Engine (`internal/interpreter/debug.go`)

The front ends (the terminal and the DAP server above) drive a `Debugger`:
`NewDebugger`, `AddProgram` (registers the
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
`Stop.Handled` says whether a `try` on the chain's stack encloses the throwing
statement (the statement above the `try` on the stack is in its body, not its
catch block); `CatchFilter`, when set, decides from the kind and that whether
the task stops.

**Front-end hooks** (for the DAP server): `BreakFilter` runs on the task's
goroutine, with the turn held, when it reaches a breakpoint; false lets the
statement run as if there were no breakpoint, so a step in progress still
stops there. `Stop.EvalValue`, `Stop.Globals`, `Var.Raw` and `ShowValue` give
the values themselves for expansion, and `ParseExpr` checks an expression
without evaluating it.

**TinyGo.** The engine is in both builds (it costs `jennifer-tiny` the one nil
check). The `debug` subcommand is built like the other development tools
(`!tinygo || tinygo_devtools`): `jennifer-tiny` stubs it, `jennifer-tiny-dev`
has it, without the Ctrl-C pause (signals keep their default dispositions
there, as in the REPL). The DAP server (`dap*.go`, `!tinygo`) is in the
default binary only; `jennifer-tiny-dev` answers `--dap` with a pointer to it.

Part of the [CLI reference](cli.md).
