# Editor support and AI-assisted coding

## Editor syntax highlighting

Highlighting definitions live in
[`editors/`](https://github.com/jennifer-language/jennifer/tree/main/editors). The
lexical rules are regular, so highlighting is exact: `$x` is always a variable,
`UPPER_CASE` a constant, `NS.name` a namespaced call, `#` and `/* */` comments.

- **Vim / Neovim**: copy
  [`editors/vim/syntax/jennifer.vim`](https://github.com/jennifer-language/jennifer/blob/main/editors/vim/syntax/jennifer.vim)
  and
  [`editors/vim/ftdetect/jennifer.vim`](https://github.com/jennifer-language/jennifer/blob/main/editors/vim/ftdetect/jennifer.vim)
  into `~/.vim/` (or `~/.config/nvim/`); `.j` files are detected automatically.
- **VS Code**: the extension in
  [`editors/vscode/`](https://github.com/jennifer-language/jennifer/tree/main/editors/vscode); run `npm install` in the folder
  (it fetches `vscode-languageclient`, which starts the language server;
  without it the extension only highlights and debugs), then copy or
  symlink the folder into the extensions directory, or package it as a
  `.vsix`.
- **JetBrains IDEs and other TextMate editors**: the TextMate grammar
  [`editors/textmate/jennifer.tmLanguage.json`](https://github.com/jennifer-language/jennifer/blob/main/editors/textmate/jennifer.tmLanguage.json)
  (scope `source.jennifer`). Zed and Helix read tree-sitter grammars only, so
  they have no Jennifer highlighting yet.
- **`bat` / Sublime Text**: the native
  [`editors/sublime/jennifer.sublime-syntax`](https://github.com/jennifer-language/jennifer/blob/main/editors/sublime/jennifer.sublime-syntax).
  For `bat`, copy it into `$(bat --config-dir)/syntaxes/` and run
  `bat cache --build` (it caches syntaxes per user, so a system path can't
  auto-activate it).
- **Static sites / blogs**: the
  [highlight.js definition](https://github.com/jennifer-language/jennifer/blob/main/editors/highlightjs/jennifer.js)
  registers a `jennifer` language.
- **Forgejo, Gitea, Hugo**: the [Chroma lexer](https://github.com/jennifer-language/jennifer/blob/main/editors/chroma/jennifer.xml), a
  draft for upstream Chroma; a server highlights Jennifer once its Chroma
  release carries it.
- **Sphinx, MkDocs, `pygmentize`**: the [Pygments lexer](https://github.com/jennifer-language/jennifer/blob/main/editors/pygments/jennifer_lexer.py),
  packaged as
  [`pygments-jennifer`](https://github.com/jennifer-language/pygments-jennifer).

Per-editor install steps are in
[`editors/README.md`](https://github.com/jennifer-language/jennifer/blob/main/editors/README.md).

GitHub's Linguist assigns the `.j` extension to Objective-J, so GitHub's web UI
does not highlight Jennifer source as Jennifer; local editors and self-hosted
sites are unaffected.

## Language server and fixer

| Command | What it does |
|---|---|
| `jennifer lsp` | Language server on stdin / stdout, started by the editor: lint diagnostics, formatting, hover, completion, go to definition, references, rename, and `jennifer fix` code actions. Setup files for VS Code, Neovim, Helix, Zed and Sublime Text are in `editors/` ([Language server](../technical/cli_lsp.md#editor-setup)). Default binary only. |
| `jennifer debug --dap` | The debugger as a Debug Adapter Protocol server, for an editor's debug view ([Debugger](../technical/cli_debug.md)). |
| `jennifer fix <path>...` | Rewrites uses of deprecated or removed APIs into their replacements; prints a diff, `-w` writes and formats. Lint's L301 / L302 name the sites ([Fixer](../technical/cli_fix.md)). |

## Jennifer as a shell filter

A Jennifer program works as a filter in a pipe. This `json-pretty` reformats
the JSON flowing through it; save it to a file (say
`~/.local/share/jennifer/json-pretty.j`):

```jennifer
use io;
use json;
use strings;

def src as string init strings.join(io.readLines(), "\n");
io.printf("%s\n", json.encodePretty(json.decode($src)));
```

then alias it:

```sh
alias json-pretty='jennifer run ~/.local/share/jennifer/json-pretty.j'

echo '{"b":2,"a":1}' | json-pretty
curl -s https://api.example.com/thing | json-pretty
```

Swap `json` for another decode / re-encode pair to get, for example, a
`pretty-xml`. A no-file variant that pipes the program itself through
`jennifer run -` (which reads a program from stdin) is in the
[CLI reference](../technical/cli.md#shell-pipelines-and-aliases).

## Run profiles (`--env`)

`jennifer run --env=<profile> app.j` selects a **run profile** for a program:
`prod`, `dev`, `staging`, or whatever names you use. The flag only sets the
`JENNIFER_ENV` environment variable before the program runs, so

```sh
jennifer run --env=prod app.j
```

is identical to

```sh
JENNIFER_ENV=prod jennifer run app.j
```

The main consumer is the [`dotenv`](../modules/dotenv.md) module, whose
`autoload` / cascade loaders layer the `.env.<profile>` file on top of `.env`:
`--env=prod` loads `.env.prod`, and no profile loads only the base files.

The profile label must match `[A-Za-z0-9_-]`, 1 to 64 characters, so a hostile
value cannot point `.env.<profile>` at another path.
The flag goes **before** the script file (like `-I` and `--sysmoddir`); anything
after the file is passed to the program as its own arguments. An explicit
`--env=X` overrides any `JENNIFER_ENV` already in the environment.

## Debugging (`jennifer debug`)

`jennifer debug app.j [args...]` runs a program under a terminal debugger. The
session starts at a `(debug)` prompt before the program runs:

```text
(debug) break parse
breakpoint 1 at parse, app.j:12:5
(debug) continue
[task 1] breakpoint 1: parse at app.j:12:5
   12 |     def fields as list of string init strings.split($line, ",");
(debug) print $line
"a,b,c"
(debug) next
```

A breakpoint names a function or a line (`break 42`, `break util.j:17`).
`step`, `next` and `finish` move through the code, `locals`, `stack` and
`print EXPR` show the state (`print` never changes it), `catch` stops where an
error is thrown, and `tasks` lists the spawned tasks; a breakpoint in a spawn
body pauses only that task. The program keeps its stdin and stdout; the
debugger talks to the terminal. For a scripted session, put the commands in a
file: `jennifer debug --commands cmds.txt app.j`. The full command list is in
the [debugger reference](../technical/cli_debug.md).

Editors debug through `jennifer debug --dap`, a Debug Adapter Protocol server
on the same engine: breakpoints (with conditions, hit counts and logpoints),
stepping, the stack, expandable variables and a debug console. `editors/` has
the setup for VS Code, Zed and Helix; see
[editor setup](../technical/cli_debug.md#editor-setup).

## AI-assisted coding with `JENNIFER.md`

A general-purpose AI assistant has no built-in knowledge of Jennifer and
guesses (usually Python with dollar signs).
[`JENNIFER.md`](https://github.com/jennifer-language/jennifer/blob/main/JENNIFER.md) is a
self-contained language reference for it: drop it into your project and point
your assistant at it.

```text
We're coding in Jennifer, a batteries-included interpreted language. Read
JENNIFER.md for the syntax and standard library, then let's build ...
```

It covers the lexical rules (the `$` sigil, letters-only identifiers,
`UPPER_CASE` constants), types, operators (including `/` being float division),
control flow, functions, concurrency, imports, the namespaced standard library,
and a checklist of the mistakes an assistant most often makes. It describes the
*language*, not the interpreter internals. Its first lines tell the assistant how
to keep the copy in sync with the installed `jennifer version`.

The library and module lists name every current function, struct and
constant; `jennifer doc NAME` prints the rest from the installed interpreter:
`jennifer doc csv` a module's surface, `jennifer doc strings.split` one
function's signatures, parameters and errors.

It doubles as a quick reference for people. For per-function detail, see the
[library reference](../libraries/index.md) and
[cheatsheet](../libraries/cheatsheet.md).
