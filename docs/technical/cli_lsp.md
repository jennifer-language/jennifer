# Language server (`cmd/jennifer/lsp*.go`)

`jennifer lsp` speaks the Language Server Protocol (3.17) on stdin / stdout:
JSON-RPC 2.0 messages with `Content-Length` framing (M31.22). An editor
starts it; it is part of the default binary (not `jennifer-tiny`, which
prints a pointer to the default binary), so the server always matches the
interpreter, the linter and the formatter it ships with.

```text
jennifer lsp [--stdio] [--sysmoddir DIR] [-I DIR]... [--vendor DIR]
```

| Flag | Effect |
|---|---|
| `--stdio` | Accepted and ignored: stdio is the only transport. |
| `--sysmoddir`, `-I`, `--vendor` | Resolve `import`s as `run` and `lint` do. |

The same three settings can come from the client's `initializationOptions`:
`{"sysmoddir": "DIR", "include": ["DIR", ...], "vendor": "DIR"}` (a
`sysmoddir` that is not a directory fails `initialize`). Exit status: 0
after `shutdown` then `exit`, 1 on `exit` without `shutdown`, at the end of
input, or on a framing error (a header line without CRLF, no or a repeated
`Content-Length`, a body over 64 MiB).

## Features

| Request | Answer | Built on |
|---|---|---|
| diagnostics (published) | every lex and parse error of the file (recovering parse), else `jennifer lint`'s findings with `.jennifer-lint` honoured; L101 / L102 / L106 tagged unnecessary, L301 deprecated | `lintText` (shared with `jennifer lint`) |
| `textDocument/formatting` | `jennifer fmt` of the buffer as one minimal edit; a buffer that does not lex is refused | `formatTokens`, its token self-check |
| `textDocument/documentSymbol` | functions (with signature), structs (fields), enums (variants), top-level `def`s, `use` and `import` | the recovering parse: a file being typed keeps its outline |
| `textDocument/semanticTokens/full` | namespace, type, struct, enum, enumMember, function, variable, parameter, property, keyword, comment, string, number, operator; modifiers declaration, readonly, defaultLibrary, documentation (`/** */`); interpolation slots are classified inside strings | the lexer, the parse for names |
| `textDocument/hover` | the declaration (signature, struct fields, enum variants, a variable's type) and its docblock; a library builtin's `libsig` shapes and summary | `libsig`, docblocks, lint's typer |
| `textDocument/signatureHelp` | the called function's parameters with the active one; one signature per `libsig` shape, the first that takes the argument count active | `libsig`, the method's declaration |
| `textDocument/completion` | after `$`: the variables in scope; after `lib.` / `module.` / `Enum.` / `alias.Enum.`: its members; after an expression `$x.a.`: the fields of its struct type; after `use `: the libraries; otherwise functions, types, constants, namespaces and keywords. Nothing inside a comment or string | `libsig`, module exports, lint's scope walk and typer |
| `textDocument/definition` | functions, structs, enums, constants, variables, parameters, fields and variants, across `include`, `import` (local, system module dir, `-I`, `vendor/`); an import or include path opens its file | the parse of the unit and of each module |
| `textDocument/references` | every occurrence in the unit (the file, what it includes, a `_test.j` overlay's module): variables by binding, functions by call and function value, fields by typed access and literal, types and variants by name; a library or module member in the file | lint's binding index (`lint.BuildIndex`), node ranges |
| `textDocument/prepareRename`, `textDocument/rename` | renames a variable, parameter, constant, function, struct, enum or struct field of the unit, across its include files, and in the files around it: a module's `_test.j` overlay, a file that includes this one, and theirs. Uses inside interpolation slots are renamed too | the references above |
| `textDocument/codeAction` | `quickfix`: each `jennifer fix` rewrite in the range, raising the version pragma as `fix` does; `source.fixAll`: every rewrite of the file | `jennifer fix` (`fix.Plan`, `fix.Rewrite`) |

Rename refuses, with the reason: a name the language does not accept for the
target (a keyword, a non-constant name for a constant), a name already bound
where the target is visible, an exported declaration (importers are not
renamed), a library or module member, an enum variant, a field accessed
somewhere through a value whose struct the typer cannot tell, an edit
into another file open with unsaved changes, and a file around this one (its
overlay, an including file) that has errors.

## Behaviour

| Topic | Rule |
|---|---|
| Sync | Whole documents (`TextDocumentSyncKind.Full`); every change is a whole-file lex, preprocess, parse and lint, made when a request or the diagnostics need it. Diagnostics are published once no further message is waiting. |
| Caches | Imported modules (system module dir, `-I`, `vendor/`), the files lint reads beside the source, and the unit that includes a file are read once and kept until a document is saved (`didSave`, `workspace/didChangeWatchedFiles`); then every open document is checked again. |
| Includes | An include is read from disk. A source error in an included file shows on the `include` directive; its other findings show when that file is opened. When the preprocessor refuses the file (a missing include), the file is parsed alone for its outline and navigation. |
| Positions | UTF-16 code units (the protocol's default); UTF-8 bytes when the client lists `utf-8` in `general.positionEncodings`. A position inside a character counts as its start, one past a line's end as its end. A leading BOM is not part of line 1. |
| Errors | A request for a document that is not open, or one that cannot be answered (formatting a text that does not lex), fails with `RequestFailed` and its reason; an unknown request with `MethodNotFound`; a request before `initialize` with `ServerNotInitialized`. A panic in a handler fails that request only; one while a document is checked is logged and leaves its last diagnostics. A header line over 64 KiB ends the session. |
| Library summaries | Hover, signature help and completion show a library builtin's one-line summary from `librarySummary` (`libsig.Summary`, the summaries `jennifer doc --json` dumps). |

## Editor setup

The files are in [`editors/`](https://github.com/jennifer-language/jennifer/tree/main/editors). Each starts `jennifer lsp`
from the `PATH`; point it at another binary where the editor allows.

| Editor | File | Setup |
|---|---|---|
| VS Code | `editors/vscode/` | `npm install` in the folder, then copy or link it into the extensions directory ([README](https://github.com/jennifer-language/jennifer/blob/main/editors/vscode/README.md)). Settings `jennifer.path` and `jennifer.server.*` (args, sysmoddir, include, vendor, enabled). In Restricted Mode highlighting and the server still work, but `jennifer.path` and the server paths and arguments come from user settings only. |
| Neovim | `editors/neovim/jennifer.lua` | Copy to `~/.config/nvim/after/plugin/`; uses `vim.lsp.config` / `vim.lsp.enable` on 0.11+, `vim.lsp.start` before. Highlighting from `editors/vim/`. |
| Helix | `editors/helix/languages.toml` | Append to `~/.config/helix/languages.toml`. No tree-sitter grammar yet: the server's features without highlighting. |
| Zed | `editors/zed/` | **Extensions > Install Dev Extension** on the folder (needs Rust for the WebAssembly build). No tree-sitter grammar yet: plain text plus the server's features. |
| Sublime Text | `editors/sublime/LSP-jennifer.sublime-settings` | With the LSP package, merge its `clients` entry into the LSP settings; highlighting from `jennifer.sublime-syntax`. |

Any other client: command `jennifer lsp`, language id `jennifer`, file
extension `.j`.

## Tests

`cmd/jennifer/lsp_test.go`, `lsp_features_test.go` and
`lsp_recover_test.go` drive the server through a scripted client over a
pipe pair with the protocol's framing, one test per request: initialize,
encodings and shutdown; protocol errors; diagnostics, `.jennifer-lint`, close;
formatting; symbols; semantic tokens; hover; signature help; completion;
definitions across `import` (local, system module dir, `vendor/`) and
`include`; references and rename (across an include); code actions; UTF-16
and UTF-8 positions with non-ASCII text. The recovery corpus cuts every
bundled module at several points and deletes the rest of a line there: every
error the recovering parser finds is published at its position, the
declarations before the break (and after the declaration it is in) stay in
the outline, and the server answers every change.
`BenchmarkLSPReparse` times one change to `modules/markdown.j`.
