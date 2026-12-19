# Symbol index (`cmd/jennifer/doc.go`, `scripts/gen-symbols.j`)

Every symbol a program can call or name, from the libraries and the bundled
modules, in one JSON file per interpreter version: `symbols.json` (M31.21).
The module API reference in this book, the API search site and local tools
(an editor, an LSP) read it.

| Piece | What it does |
|---|---|
| `jennifer doc --json` | Dumps the library side: every library with its note and `[full]` marker, every builtin with its signatures and summary, the registered constants and structs with their types, the deprecated and removed names. Default binary and `jennifer-tiny-dev` (`!tinygo \|\| tinygo_devtools`). |
| `jennifer doc NAME` | Prints one symbol, or a library's or module's surface, from the installed `symbols.json` (below). Same builds. |
| `internal/libsig` | The signatures and one-line summaries (`name(T...) R -- summary`); `libsig.Summary(lib, name)` returns a builtin's summary. A library's `-- note: <text>` and `-- full` lines are `libsig.Note` and `libsig.Full`. |
| `scripts/gen-symbols.j` | Runs `jennifer doc --json`, adds the bundled modules through `docblock.parse`, writes `symbols.json`. |
| `scripts/gen-jennifer-md.j` | Writes `JENNIFER.md` from `docs/jennifer-md/JENNIFER.template.md` and `symbols.json` (`make jennifer-md`, below). |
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
| `libraries` | `{name, full, note}`: `full` is the library's libsig `-- full` (only the default binary provides it), `note` its `-- note:` lines joined, `""` for none |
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
| `sources` | one per library and module: `{source, kind, name, summary, doc, status, instead, release, prose, api, full, note}`; `full` for a library is its `-- full`, for a module whether it or a bundled module it imports declares a `# pragma-jennifer-capability:` (jennifer-tiny refuses to load it); `note` is a library's `-- note:` or a module's `@note` |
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

## `jennifer doc NAME`

```text
jennifer doc [--index FILE] NAME
```

| Name | Prints |
|---|---|
| a library or module (`csv`, `strings`) | its kind, `default binary only` for a `full` one, summary and note; then one line per symbol (a function's every call shape, `def struct X`, `type X`, a constant's `X as T`) with its summary; then its deprecated and removed names |
| a symbol (`strings.split`, `csv.Dialect`, `math.PI`) | its signatures, status, summary, docblock text, parameters, result, errors, fields, deprecated shapes and fields, examples and `@since` |

A name matches exactly; else a unique prefix at the same level (a bare name
among the libraries and modules, a qualified one among the symbols), leaving
removed names out. More than one match lists the candidates on stderr and
exits 1; a bare name that is no library or module lists the symbols of that
name (`split` -> `strings.split`); an unknown name exits 1. An exact name
that is both a current and a removed entry (the `gpio` library, the removed
`gpio` module) prints the current one.

The index is `--index FILE`, else `symbols.json` beside the binary (the
Windows installer's layout, and `make build-go symbols` in a checkout), else
`<PREFIX>/share/doc/jennifer/symbols.json` where the packages install it. An
index of another version is read with a warning on stderr; one of another
`format`, or a named `--index` that cannot be read, exits 2. With no index
found, the library side comes from the interpreter's own table (said on
stderr) and a module name exits 1, naming the paths looked at and `--index`.

## JENNIFER.md

```text
make jennifer-md                               # runs make symbols first
jennifer run scripts/gen-jennifer-md.j [--check] [SYMBOLS [OUT]]
```

`JENNIFER.md` is `docs/jennifer-md/JENNIFER.template.md` (the hand-written
language reference and each section's conventions) with its two marker lines,
`<!-- jennifer-md: library-index -->` and `<!-- jennifer-md: module-index -->`,
replaced by one Markdown list item per current library or module, sorted by
name:

```text
- **`httpd`** `[full]` - accept address ... timedOut; structs: Options Request
  Server. A pull loop: `accept` a Request, `respond` to it; ...
```

| Part | From |
|---|---|
| `[full]` | the source's `full` |
| names | the current functions, then `structs:`, `enums:`, `types:`, `constants:`, each sorted; deprecated and removed names are left out |
| note | a library's `-- note: <text>` lines in `internal/libsig/<lib>.go` (a note with backticks is its own `add(lib, "...")` block in a double-quoted string, as a raw string cannot hold them); a module's `@note <text>` in the docblock that carries `@module` |

Items wrap at 80 columns with two-space continuation lines, never breaking
before a word that would open a Markdown block. The output records no version,
so every build of a commit writes the same bytes. The file is committed: CI
(`test.yml`) runs `make jennifer-md` and fails when `git diff` shows a
change, the release regenerates it beside `symbols.json` and fails a tag whose
committed copy differs, and the images write it from the index they ship.
`--check` writes nothing and exits 1 when `OUT` is stale.
