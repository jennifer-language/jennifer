# REPL (`cmd/jennifer/repl.go`)

The REPL drives a read-eval-print loop on top of the standard pipeline. Each
input is lexed, preprocessed, parsed, and fed to `Interpreter.EvalInteractive`
(not `Run`). `EvalInteractive` differs from `Run` in three ways:
the global env is lazy-initialized and preserved across calls, library
imports and function definitions are idempotent / re-assignable so the user
can iterate, and the value of a trailing `ExprStmt` is returned so the loop
can print it.

One safety restriction: input that defines functions or structs, or adds
`use` / `import` statements, is rejected while a spawned task is still
running. Spawned tasks look up functions, structs and namespace prefixes
in those tables from their own goroutines, so mutating them mid-flight would be a data race (Go's fatal "concurrent map read
and map write"). Observe the task first - `task.wait($t)` or
`task.discard($t)` - or let it finish; plain statements evaluate
normally in the meantime (spawn snapshots are isolated from the live
global frame).

## Func literals

Capture is computed by the resolver (`parser.Resolve`), which `runRepl` does
not run: it would refuse every reference to a global defined by an earlier
input as undefined. A literal entered at the prompt therefore captures nothing
(`MethodDef.Captured` stays empty) and would look an enclosing name up when it
is called, not when it is made: `func h(p as int) as func() as int { return
func() as int { return $p; }; }` followed by `def p as int init 42;` would make
`h(1)`'s literal return 42. `EvalInteractive` refuses, at load, every literal
that would behave other than in a file (`checkReplFuncLits`):

| Input | REPL | File |
|---|---|---|
| a literal in a function body, a block (`if`, `while`, `for`-each, `try`, `match` body), a `for` statement, a `spawn` or another literal | refused at the literal: `a func literal at the prompt must be written at the top level of an input (outside any function or block), or in a file: ...` | captures the enclosing locals |
| a literal at the top level of an input whose parameter, `def`, `for`-each iterator or catch binding reuses the name of a global (of the session, or defined by the same input) | refused with the file's message: `name "p" is already defined in an enclosing scope` (`for-each iterator ...` / `catch binding ... shadows an enclosing binding`) | refused (`L002`) |
| a function whose parameter has the name of a global defined before it (in the session or the same input) | refused with the file's message: `parameter "p" of function "f" shares its name with a top-level variable or constant` | refused (`L002`; lint names it as `L302`) |
| a literal at the top level of an input reading its parameters, its locals and globals | works; globals are read live, when called | works |

The check runs on REPL input only, never on a file. Lifting it takes a
resolver mode seeded with the session's globals,
[DRAFT#39](../horizon.md#draft39---resolve-repl-input).

Both import kinds work at the prompt: `use LIB;` activates a library
namespace, and `import "PATH.j";` loads a module (`runRepl` calls
`EnableModules` with the current directory as the local-import base and the
system module dir as the search path, so `./mod.j` resolves against the cwd and
a bare `mod.j` through the search path). `EvalInteractive` calls
`loadModuleImports` in REPL mode, which no-ops a re-submitted `import` of the
same module under the same alias (a module is run-once / cached) while still
rejecting an alias bound to a different module. Because caching is by resolved
path, editing a module file and re-importing it in the same session serves the
cached version - restart the REPL to pick up edits.

## Echoing a value

Because `EvalInteractive` returns the trailing `ExprStmt`'s value, typing a
**bare reference followed by `;`** prints the value's `Display()` form:

```text
>>> use json;
>>> def x as int init 41;
>>> $x;
41
>>> def doc as json.Value init json.decode('{"a":[1,2]}');
>>> $doc;
{"a":[1,2]}
```

This is a REPL-only convenience: `Run` (the batch path) evaluates an
expression statement but discards its value, so a bare `$x;` in a `.j`
**script prints nothing**. To show a value from a script, format it
explicitly - `io.printf("%v\n", $x);` (or `io.sprintf("%v", $x)` /
`convert.toString($x)`). Opaque values render through their registered
displayer, so `$doc;` shows a `json.Value` as its JSON rather than
`<json.Value>`.

Multi-line input is handled by `replInput` (`repl_input.go`), which
balances `{` / `(` / `[` against their closers (using the lexer's tokens, so
string and comment contents are ignored) and requires the input to end in `;`
or `}`. Anything else triggers a `... ` continuation prompt. An open string or
block comment is only searched for its end as lines arrive, so a long one is not
lexed again per line. A submission over the source size cap (64 MiB, 8 MiB under
`jennifer-tiny`) ends the REPL with exit 1. Unbalanced *closing* delimiters fall
through to the parser for diagnosis, since no more input would fix them.

REPL input is tagged with the synthetic file label `<repl>`. The
cross-file-error snippet loader in `printErrorContext` treats `<repl>` like
`<stdin>`: no external file lookup is attempted, and the current input
buffer is used as the snippet source. Lex errors discard the buffer (since
they cannot become valid by reading more); parse and runtime errors print
and the loop continues.

`:quit` / `:exit` / EOF terminate cleanly; `:help` prints a short reminder.
Directives are only recognized at a fresh prompt so a literal `:quit` inside
a block doesn't short-circuit.

## Line editor (`cmd/jennifer/lineedit.go`, `cmd/jennifer/history.go`)

When stdin is a terminal the REPL installs raw mode via
`golang.org/x/term` and reads lines through a small built-in editor.
The editor is a single state machine over a rune buffer plus a cursor
index; each keystroke updates the state and triggers a `redraw()`.

Supported input:

| Key                          | Action                                                                       |
| ---------------------------- | ---------------------------------------------------------------------------- |
| Printable rune, Tab          | Insert at cursor (a tab is drawn as one space while editing)                 |
| Backspace, Ctrl+H            | Delete char before cursor                                                    |
| Delete (CSI `3~`)            | Delete char at cursor                                                        |
| Left / Right (CSI `D` / `C`) | Move cursor by one char                                                      |
| Home / End (CSI `H` / `F`)   | Jump to line start / end                                                     |
| Ctrl+A / Ctrl+E              | Same as Home / End                                                           |
| Ctrl+Left / Ctrl+Right       | Move by word                                                                 |
| Alt+B / Alt+F                | Same as Ctrl+Left / Ctrl+Right (macOS terminals send these for option-arrow) |
| Ctrl+W, Ctrl+Backspace       | Delete word backward                                                         |
| Ctrl+U                       | Kill from line start to cursor                                               |
| Ctrl+K                       | Kill from cursor to line end                                                 |
| Up / Down                    | History navigation                                                           |
| Ctrl+C                       | Cancel current line (fresh prompt); while a submission runs, stop it        |
| Ctrl+D on empty buffer       | EOF (exits the REPL)                                                         |
| Ctrl+D on non-empty buffer   | Forward-delete                                                               |

Word boundaries use a small punctuation and whitespace ruleset, predictable
for source code without a full Unicode word-break implementation. History is an in-memory ring (`replHistory`,
100 entries, adjacent duplicates collapsed); it is not saved to disk. A
multi-line submission is stored line by line, since the editor redraws one
row.

A submission runs with the terminal back in its original (cooked) mode, so
Ctrl+C raises SIGINT: the REPL asks the interpreter to stop at its next loop
checkpoint, prints `interrupted` and returns to the prompt. A statement
blocked in a builtin (`time.sleep`, `net.accept`) reaches no checkpoint: a
second Ctrl+C ends the session. SIGTERM, SIGHUP or a SIGINT at the prompt
restore the terminal before the process ends (unless the session caught the
signal with `os.catchSignal`). On `jennifer-tiny` and Windows a submission
runs with the terminal raw, so Ctrl+C does not stop it, and signals keep their
default dispositions.

Non-TTY stdin falls back to a plain `bufio` line reader, so
`echo ... | jennifer repl` and integration tests work without the editor.

Raw mode disables the kernel's `OPOST` flag, so `\n` written to stdout
no longer auto-translates to `\r\n`. The REPL works around this with
a `crlfWriter` wrapper that performs the translation in user
space for error/help/result prints. Cooked-mode output (the banner
printed before raw mode is entered, and anything after raw mode is
restored) goes to `os.Stderr` / `os.Stdout` directly.

The editor only handles single-line editing. Multi-line input via the
continuation prompt (`... `) is still driven by the surrounding REPL
loop's `inputComplete()` check, so unclosed `{` / `(` / `[` accumulate
across calls to `editor.readLine`, as does a string or block comment still
open at the end of the line.

### Syntax highlighting on commit (`cmd/jennifer/highlight.go`)

While you type, the line is drawn plain. On Enter, if colour is enabled,
the editor redraws the committed line one last time with syntax
highlighting (`redrawCommitted` -> `highlightLine`) before the newline,
so the source shows coloured just above its output. Highlighting only at
commit (not per keystroke) keeps the edit path cheap and sidesteps
recolouring half-typed, unlexable input.

`highlightLine` lexes the line and wraps each token's source span in an
ANSI SGR colour (keyword, type, string, number, `$var`, comment; other
tokens stay default). It slices by each token's 1-based **rune column**
rather than its lexeme, so the user's exact spacing is preserved and a
processed `TOKEN_STRING` lexeme (quotes stripped, escapes resolved)
can't desync the offsets. A span runs to the next token's start, so
trailing whitespace inherits the token's colour - invisible for
foreground-only codes. The colours are zero-width escapes, so the
editor's cursor-column arithmetic is unaffected; the commit redraw skips
the cursor-back step because a newline follows immediately. On any lex
error (e.g. an unterminated string mid-edit) `highlightLine` returns the
input unchanged, so the line always echoes verbatim.

Colour is gated by `colorEnabled()`: stdout must be a TTY and `NO_COLOR`
(https://no-color.org) must be unset or empty. The editor already requires a TTY
stdin, so the two together mean colour appears only in an
interactive session; piped or redirected output stays plain.

Part of the [CLI reference](cli.md).
