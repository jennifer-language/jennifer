# Symbol index (`cmd/jennifer/doc.go`, `scripts/gen-symbols.j`)

Every symbol a program can call or name, from the libraries and the bundled
modules, in one JSON file per interpreter version: `symbols.json` (M31.21).
The module API reference in this book, the API search site and local tools
(an editor, an LSP) read it.

| Piece | What it does |
|---|---|
| `jennifer doc --json` | Dumps the library side: every builtin with its signatures and summary, the registered constants and structs with their types, the deprecated and removed names. Default binary and `jennifer-tiny-dev` (`!tinygo \|\| tinygo_devtools`). |
| `internal/libsig` | The signatures and one-line summaries (`name(T...) R -- summary`); `libsig.Summary(lib, name)` returns a builtin's summary. |
| `scripts/gen-symbols.j` | Runs `jennifer doc --json`, adds the bundled modules through `docblock.parse`, writes `symbols.json`. |
| `scripts/gen-module-docs.j` | Renders `docs/api/` (the module API reference) from `symbols.json`. |
| `scripts/gen-api-site.j` | Builds the static API search site from the `symbols.json` of several versions. |

## `jennifer doc --json`

```text
jennifer doc --json
```

Any other argument is a usage error (exit 2). The output is one JSON object,
every list sorted by library, then name:

| Field | Content |
|---|---|
| `format` | `1`, the layout version; `gen-symbols.j` refuses another |
| `version` | the interpreter version (`jennifer version`) |
| `builtins` | `{lib, name, signatures, summary}`; `signatures` holds one line per call shape, `strings.indexOf(string, string, int?) int` |
| `constants` | `{lib, name, type}`; the value is not dumped (`os.PLATFORM` depends on the host) |
| `structs` | `{lib, name, object, fields: [{name, type}]}`; `object` marks an opaque type (`json.Value`) |
| `deprecated`, `removed` | `{source, name, kind, instead, release}` from the L301 / L302 tables and the `jennifer fix` rule table; `kind` is `function`, `module`, `field` or `shape`, `release` the release that removes (removed) it |

A builtin without a signature or summary is an error, not an entry: the
coverage test `TestLibsigCoversInstalledBuiltins` keeps `internal/libsig` and
`InstallAll` in step, and refuses a summary that does not start with an
upper-case letter, end with a full stop, stay within 160 bytes of plain ASCII.

## `symbols.json`

```text
jennifer run --sysmoddir=modules scripts/gen-symbols.j [OUT]
make symbols                                   # ./symbols.json from ./jennifer
```

`OUT` defaults to `docs/api/symbols.json`. `JENNIFER` names the interpreter
whose `doc --json` is read (default `jennifer` on `PATH`); its version must be
the running interpreter's.

| Field | Content |
|---|---|
| `format` | `1`; readers check it and refuse another |
| `version` | the interpreter version |
| `sources` | one per library and module: `{source, kind, name, summary, doc, status, instead, release, prose, api}` |
| `symbols` | one per function, constant, struct, enum and type (below) |

| Symbol field | Content |
|---|---|
| `source` | `lib:strings`, `module:csv` |
| `name`, `qualified` | `trim`, `strings.trim` |
| `kind` | `function`, `constant`, `struct`, `enum` (modules) or `type` (an opaque library type) |
| `signature` | list of lines as written: `strings.trim(string) string`, `csv.parse(text as string) as list of list of string`, `def struct ...`, `math.PI as float` |
| `summary`, `doc` | the one-line summary; the rest of a docblock (modules) |
| `status`, `instead`, `release` | `current`, `deprecated` (`instead` is the `@deprecated` text or the replacement) or `removed` (with the release) |
| `since` | the docblock's `@since` |
| `prose` | the prose page, `docs/libraries/<lib>.md` or `docs/modules/<mod>.md`, `""` if none |
| `params`, `returns`, `throws`, `examples` | a module function's docblock parts |
| `fields` | a struct's fields `{name, type, description, default}`; `default` is the declared default as source (`","`, `Mode.Fast`): `""` for none in a module struct, left out in a library struct (which has no `description`) |
| `changes` | deprecated or removed parts of the symbol: a call shape (`net.readAll/2`) or a field (`websocket.Options.caCert`) |

A removed module is a source with status `removed`; a removed function is a
symbol with status `removed` and no signature.

| Where | Who writes it |
|---|---|
| `/usr/share/doc/jennifer/symbols.json` | the `.deb`, the Arch packages, the container images (`symbols.json` beside `JENNIFER.md`; Homebrew in its `doc` directory, the Windows installer in the install directory) |
| `jennifer-<tag>-symbols.json` (+ `.sha256`) | `release.yml`, a release asset beside the manual and API PDFs |
| the `jennifer-main-symbols` artifact | `docs.yml`, on every push to `main` |
| `api/symbols.json` on the documentation site | `docs.yml`, with the module API reference |

## The API search site

```text
jennifer run scripts/gen-api-site.j [--docs=URL] OUTDIR [LABEL=]FILE...
```

Builds a static site from the `symbols.json` of each version given (the
release assets from 0.30.0 on, and `main=jennifer-main-symbols.json`).
`LABEL` names a version in the site (default: the version the file records).
Refused: a file of another `format`, a version that is not SemVer, a version
or label given twice, a non-empty `OUTDIR`. `--docs` is the documentation
site the prose links point into (default `https://jennifer-lang.dev/`).

| Path | Content |
|---|---|
| `index.html` | the search: bare or qualified name or any part of it (`trim`, `strings.tr`), exact matches first, filtered by kind and source (one library or module, all libraries, all modules) and version; state in the query string (`?q=trim&v=0.30.0`) |
| `data/<label>.js` | a version's search entries, loaded on demand |
| `<label>/index.html` | the version's libraries and modules |
| `<label>/lib-<lib>.html`, `<label>/module-<mod>.html` | one page per library and module: signature, status, summary, docblock text, parameters, fields, an anchor per symbol (`#function-trim`, `#struct-Options`), the prose link |

A symbol absent from an older indexed version is marked "new in" the first
version that has it; the oldest version marks none.
