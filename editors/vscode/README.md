# Jennifer for VS Code

Syntax highlighting, the language server and debugging for the
[Jennifer](https://jennifer-lang.dev/) programming language (`.j` source files).
It contributes a `jennifer` language and a TextMate grammar (scope
`source.jennifer`), starts `jennifer lsp` for diagnostics, formatting,
navigation, completion and code actions
([docs/technical/cli_lsp.md](../../docs/technical/cli_lsp.md)), and adds a
`jennifer` debugger that runs `jennifer debug --dap`.

## Language server

The server is the `jennifer` binary itself (the default build, not
`jennifer-tiny`). The extension starts it through
[`vscode-languageclient`](https://www.npmjs.com/package/vscode-languageclient),
its one dependency, which needs VS Code 1.82 or later: run `npm install`
in this folder before copying or linking it. Without it, or with `jennifer.server.enabled` off, the extension
only highlights and debugs.

| Setting | Default | Meaning |
|---|---|---|
| `jennifer.path` | `jennifer` | the binary, for the server and the debugger |
| `jennifer.server.enabled` | `true` | start the server |
| `jennifer.server.args` | `[]` | extra arguments after `jennifer lsp` |
| `jennifer.server.sysmoddir` | `""` | the system module directory (`--sysmoddir`) |
| `jennifer.server.include` | `[]` | extra module search directories (`-I`) |
| `jennifer.server.vendor` | `""` | the vendor directory (`--vendor`) |

It highlights the whole lexical surface: `#` and nested `/* */` comments,
`/** */` docblocks with their `@tags`, `# pragma-jennifer-...:` and
`# lint-disable:` directives, raw single-quoted and cooked double-quoted strings
with escapes and `{expr}` interpolation slots, every numeric form (`0xFF`,
`0o755`, `0b1010`, `1_000`, `6.022e23`), keywords and type keywords, `$variables`,
`UPPER_CASE` constants, `CamelCase` type names, `NS.name` namespaced calls, and
operators. A keyword-spelled name after a `.` or in a field position
(`lists.map`, `$e.to`, `Written{bytes: 0}`) stays a name.

## Install

Every release has the extension as a `.vsix` among its assets
(`jennifer-vscode-<version>.vsix`, with a `.sha256`). It holds the language
client, so it needs no npm, and it installs the same way in VS Code, Code - OSS
and VSCodium:

```sh
code --install-extension jennifer-vscode-0.3.1.vsix
```

The language server and the debugger are the `jennifer` on your `PATH` (or
`jennifer.path`): install the same release's interpreter.

### From the repository

Copy (or symlink) this folder into your VS Code extensions directory, run
`npm install` in it for the language client, then reload the window. The
commands per OS:

#### Linux

```sh
cp -r editors/vscode ~/.vscode/extensions/jennifer-0.3.1
#   or, to track the repo, symlink instead:
ln -s "$(pwd)/editors/vscode" ~/.vscode/extensions/jennifer-0.3.1
```

#### macOS

Same as Linux - the extensions folder is also `~/.vscode/extensions`:

```sh
cp -R editors/vscode ~/.vscode/extensions/jennifer-0.3.1
#   or symlink:
ln -s "$(pwd)/editors/vscode" ~/.vscode/extensions/jennifer-0.3.1
```

#### Windows

The extensions folder is `%USERPROFILE%\.vscode\extensions`. In **PowerShell**:

```powershell
# copy
Copy-Item -Recurse editors\vscode "$env:USERPROFILE\.vscode\extensions\jennifer-0.3.1"

# or, to track the repo, a symlink (needs an elevated shell or Developer Mode)
New-Item -ItemType SymbolicLink `
  -Path   "$env:USERPROFILE\.vscode\extensions\jennifer-0.3.1" `
  -Target (Resolve-Path editors\vscode)
```

From **`cmd.exe`** instead:

```bat
xcopy /E /I editors\vscode "%USERPROFILE%\.vscode\extensions\jennifer-0.3.1"
:: or a symlink (run the prompt as Administrator):
mklink /D "%USERPROFILE%\.vscode\extensions\jennifer-0.3.1" "%CD%\editors\vscode"
```

On **WSL**, treat it as Linux above for the Linux-side VS Code, or use the
packaged `.vsix` below for the Windows-side VS Code.

### After installing

Restart VS Code (or run **Developer: Reload Window** from the Command Palette).
Open any `.j` file and it highlights as Jennifer; a file whose first line is a
`#!/usr/bin/env -S jennifer run` shebang is detected even without the `.j`
extension.

## Debugging

The `jennifer` debug type runs the interpreter's Debug Adapter Protocol server,
`jennifer debug --dap` (default binary, not `jennifer-tiny`). <kbd>F5</kbd> in a
`.j` file without a `launch.json` debugs that file; **Run and Debug: create a
launch.json file** writes a configuration:

```json
{
  "type": "jennifer",
  "request": "launch",
  "name": "Debug main.j",
  "program": "${workspaceFolder}/main.j",
  "args": [],
  "cwd": "${workspaceFolder}",
  "stopOnEntry": false
}
```

| Attribute | Effect |
| --- | --- |
| `program` | The `.j` file (required). |
| `args` | The program's arguments. |
| `cwd`, `env` | Its working directory and added environment variables. |
| `stopOnEntry` | Stop at its first statement. |
| `noDebug` | Run without stops (also **Run Without Debugging**). |
| `sysmoddir`, `includes`, `vendor` | Module resolution, as `--sysmoddir`, `-I`, `--vendor`. |

The setting `jennifer.path` names the interpreter (default `jennifer` on
`PATH`). Breakpoints take conditions, hit counts and log messages; the
exception filters stop at uncaught errors (on by default), every error, or the
kinds chosen. See `docs/technical/cli_debug.md` for what each request does.

## Develop / preview

Open this folder in VS Code and press <kbd>F5</kbd> to launch an Extension
Development Host with the extension loaded.

## Package a `.vsix` (optional)

`package-lock.json` pins the language client and
[`vsce`](https://github.com/microsoft/vscode-vsce), a dev dependency that stays
out of the package. The release workflow does the same. Works the same on every
OS (Node 22 or later):

```sh
cd editors/vscode
npm ci --ignore-scripts
npx vsce package -o jennifer-vscode-0.3.1.vsix
code --install-extension jennifer-vscode-0.3.1.vsix
```

The grammar is bundled in `syntaxes/` and the language client in
`node_modules/`, so the `.vsix` is self-contained. A release refuses to package
an extension that changed since the previous tag without a new `version` in
`package.json`.

## Files

- `package.json` - the extension manifest (language, grammar, settings,
  breakpoint and debugger contributions; the `vscode-languageclient`
  dependency, and `vsce` as a dev dependency).
- `package-lock.json` - the exact dependency tree `npm ci` installs.
- `.vscodeignore` - what stays out of the `.vsix`.
- `extension.js` - starts `jennifer lsp` for `jennifer` documents, runs
  `jennifer debug --dap` as the debug adapter, and fills in a configuration
  for <kbd>F5</kbd> without a `launch.json`.
- `language-configuration.json` - comments, brackets, auto-closing pairs, and
  `onEnterRules` that continue ` * ` lines inside `/** */` docblocks.
- `LICENSE.md` - the LGPL-3.0 text (`"license": "LGPL-3.0-only"` in the
  manifest), which `vsce package` expects beside it.
- `syntaxes/jennifer.tmLanguage.json` - the TextMate grammar. This is a copy of
  [`../textmate/jennifer.tmLanguage.json`](../textmate/jennifer.tmLanguage.json),
  the shared source of truth; keep the two identical (see the note in
  [`../README.md`](../README.md)).

The grammar tracks the language spec ([`JENNIFER.md`](../../JENNIFER.md),
`docs/technical/grammar.md`). Jennifer is pre-1.0, so if highlighting looks
stale, check for an updated grammar here.
