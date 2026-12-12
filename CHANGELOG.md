# Changelog

User-visible changes to the Jennifer interpreter, its built-in libraries and
its bundled modules in the current release. Earlier releases are described in
the release notes of each tag at
<https://github.com/jennifer-language/jennifer/releases>. Versions are the git
tags (bare semver, no `v`). Each `(Mxx.n)` reference points at the entry in
[docs/roadmap.md](docs/roadmap.md) (or [docs/milestones.md](docs/milestones.md)
once the release is tagged) that explains the change in depth.


## 0.30.0 (unreleased)

Milestone M31.

### Breaking changes

- What 0.29.0 deprecated is removed; lint reports each use as L302 with its
  replacement, and `jennifer fix` rewrites it: `csv.parseWith` /
  `formatWith` / `formatSafeWith` / `readerWith` / `writerWith` (the
  `*Dialect` forms with `csv.dialect`), `dot.nodeWith` / `edgeWith`
  (`attributedNode` / `attributedEdge`), `ical.calendarWith` (an
  `ical.Calendar` literal), `imap.appendWith` (`appendFlagged`),
  `jsonrpc.clientWith` / `mcp.connectWith` (`client` / `connect` and
  `withHeader`), `mqtt.connectWith` (`connect` with `Options.will` /
  `resumeSession`), `multipart.buildWith` (`buildBoundary`),
  `oauth.authorizeWith` / `exchangeCodeWith` (`authorizeParams` /
  `exchangeCodeRaw`), `soap.handleWith` (`handleUnderstood`),
  `webapi.failWith` (`failFields`), `websocket.connectOptions`
  (`connectWith`), the fields `websocket.Options.caCert` / `skipVerify`
  (`tlsOptions`) and `http.Options.allowCrossOriginRedirect`
  (`allowInsecureCrossOriginRedirect`), `channel.len` (`size`), and the
  arities `net.readAll(conn, maxBytes)` (`readAllWith`), `compress.pack` /
  `stream` with a level (`packWith` / `streamWith`), `images.encode` with a
  quality (`encodeWith`), `images.resize` / `fit` with a filter
  (`resizeWith` / `fitWith`), `decimal.div` with a scale (`divRound` /
  `divRoundWith`) and `decimal.round` with a mode (`roundWith`) (M31.27).
- `s3.getBytes` reads at most 64 MiB; a larger object throws `"limit"`.
  `s3.getBytesWith(client, bucket, key, s3.GetOptions{maxBytes})` sets the
  cap, `math.MAX_INT` lifts it (M31.17).
- A declared type that names no struct or enum is an error when the program
  loads, before its first statement, wherever it is written: a parameter,
  return or field type, a variant field, a `def`, an element or `func`
  signature type, including code that never runs. It failed only when that
  declaration was reached (M31.15).

- myst and rst read maths into the new `math` / `math_inline` kinds instead
  of `code` / `codespan` with class `math`: HTML changes from
  `<pre class="math"><code>x</code></pre>` and `<code class="math">x</code>`
  to `<div class="math">\[x\]</div>` and `<span class="math">\(x\)</span>`
  (M31.3).
- myst `{contents}` and rst `.. contents::` without `:local:` give a `toc`
  node, written as `<nav class="toc" role="doc-toc">` instead of
  `<aside class="topic contents">`; myst `{ref}` gives a `ref` node (HTML
  unchanged, ANSI without the URL) (M31.3, M31.25).
- Parsed trees carry source positions, so their doctree JSON form is version
  2, which 0.29.0 does not read. rst keeps a footnote's or citation's source
  line in `line`, no longer in `level`; a version 2 document refuses a
  `level` outside headings (M31.4).
- New fields in bundled module structs: a literal of one in a program run
  against a module copy outside the system module directory must name them
  (M31.2, M31.4, M31.6, M31.23, M31.24):

  | Struct | New fields |
  |---|---|
  | `doctree.Node` | `line`, `col`, `meta` |
  | `doctree.HtmlOptions` | `standalone`, `onLoss` |
  | `doctree.PdfOptions` | `onLoss`, `tagged`, `pdfa` |
  | `doctree.PdfResult` | `unresolved` |
  | `pdf.Document` | `dests`, `structure`, `structKids`, `lang`, `pdfua`, `pdfa` |
  | `pdf.LinkAnnot` | `dest` |

### Added

- `jennifer lsp`: a language server (LSP over stdio) in the default binary:
  diagnostics from the recovering parser and `lint`, formatting, symbols,
  semantic tokens, hover, signature help, completion, go to definition across
  `include` / `import` / `vendor/`, references, rename, and `jennifer fix`
  code actions; UTF-16 or UTF-8 positions. Setup for VS Code, Neovim, Helix,
  Zed and Sublime Text in `editors/` (M31.22).
- `s3.listObjectsWith(client, bucket, s3.ListOptions{prefix, delimiter,
  continuationToken})` lists the keys under a prefix, grouped at a delimiter,
  and `s3.commonPrefixes(xml)` reads the groups, so a folder listing no longer
  reads the whole bucket (M31.16).
- `protobuf.asText(kind, f)` and `protobuf.asPackedText(kind, f)` read any
  scalar as exact text: a `uint64` / `fixed64` of 2^63 or more, a NaN or
  infinite `float` / `double` (`"NaN"`, `"Infinity"`), and a float32's
  shortest digits, which the typed readers refuse or cannot show (M31.18).
- `json.scalar(x)` builds a `json.Value` from one scalar; also in `yaml`,
  `toml`, `cbor` and `msgpack` (M31.20).
- `doctree.transform(tree, fn)` rebuilds a tree bottom-up, `fn` replacing
  each node after its children; `doctree.normalize(tree)` joins adjacent text
  and drops empty inline nodes, so equal content compares with `==` (the
  readers' trees are already normal); `doctree.textOf(node)` is a subtree's
  plain text with blocks on their own lines (M31.8).
- doctree source positions: `Node.line` and `Node.col` (1-based, 0 unknown),
  set on block nodes by markdown, rst and myst; `normalize` clears them and
  `losses` ignores them (M31.4).
- doctree metadata: `Node.meta`, a `doctree.Meta` (title, subtitle, authors,
  date, lang, keywords, extra) on the document root, filled by myst from
  front matter, by rst from the title, subtitle and docinfo, and by markdown
  from YAML front matter with `ParseOptions.frontMatter`
  (`markdown.frontMatterMeta`). `HtmlOptions.standalone` writes a complete
  page with `<html lang>`, `<title>` and `<meta>` from it; `layoutPdf` fills
  the PDF Info fields `PdfOptions` leaves empty (M31.2).
- doctree kinds `math` and `math_inline` (TeX in `text`; HTML for KaTeX
  auto-render or MathJax, the code face in ANSI and PDF) and `underline`
  (HTML `<u>`, ANSI underline; a loss in PDF). `markdown.parseWith(md,
  markdown.ParseOptions{math: true})` reads `$x$`, `$$x$$` and `$$` blocks
  (M31.3).
- doctree kinds `toc`, a contents list of the document's headings down to
  `attrs.depth` (the document title left out, as docutils does), and `ref`,
  a cross-reference to `#id` showing its children or the target's title
  (M31.25).
- `doctree` capability tables: `HTML_CAPS` (XHTML too), `ANSI_CAPS` and
  `PDF_CAPS` say which kinds, fields and attributes each renderer writes, and
  `doctree.losses(tree, caps)` lists what a tree would lose, as
  `Loss{pointer, kind, what}`, before anything is written.
  `HtmlOptions.onLoss` and `PdfOptions.onLoss` take `"refuse"` to throw on
  the first loss; `"drop"` (the default) keeps today's output (M31.6).
- The doctree JSON form has format versions: `fromJson` reads every version
  up to 2 and refuses a newer one, and a kind or member newer than the
  document's version; `toJson` writes the oldest version that holds the tree,
  so a tree with nothing new still reads on 0.29.0 (M31.1).
- Lint L121 (warning): a bare type name in a declaration that names no struct
  or enum of the file or what it includes, with `alias.T` suggested when one
  imported module exports the name. A deck's topic file linted alone resolves
  names through the file that includes it (M31.15).
- `jennifer fix <path>...` rewrites the uses of what 0.29.0 deprecated into
  the replacements: renames, a trailing argument moved into its options
  struct, and snippets (`csv.parseWith(x, d)` to `csv.parseDialect(x,
  csv.dialect(d))`, `jsonrpc.clientWith` to `withHeader` per header, the
  websocket TLS fields to `tlsOptions`). It prints a diff, or with `-w`
  writes and formats the files and raises or adds their version pragma; a
  call no rule can place is listed with its position, and Markdown
  `jennifer` blocks and docblock examples are shown for review, never
  written (M31.12).
- `markdown.write`, `rst.write` and `myst.write` write a document tree back
  as source that the module's reader reads as the same tree. Options cover
  width, bullet, delimiters or heading characters, `onLoss` (`"refuse"` by
  default) and an `extension` hook; each has a `WRITE_CAPS` table, and the
  output is read back and compared before it is returned. `doctree.renderText`
  (`TEXT_CAPS`) writes plain text with heading underlines, lists, tables and
  wrapping. `doctree.fitTo` and `doctree.difference` are a writer's first and
  last steps, for decks with writers of their own (M31.5).
- `doctree.fromHtml(node, HtmlReadOptions{strict})` reads an `html.parse`
  tree as a document: headings, paragraphs, lists, tables with spans, code,
  figures, inline markup, links and images, and everything `renderHtml`
  writes, which reads back to the same HTML. Scripts, styles and forms are
  left out, URLs pass `html.safeUrl`, and `strict` refuses unknown elements
  (M31.7).
- doctree extensions: a `container` or `span` with class `x-<owner>-<name>`
  and its data in `data-*` attributes. `doctree.extensionName` finds one,
  `Caps.extensions` says what a target does with it, and the text writers
  refuse it unless `onLoss` is `"drop"` or, in `markdown.write`,
  `rst.write` and `myst.write`, the `extension` hook writes it (M31.9).
- `doctree.renderPdf` makes links clickable: a URL that passes
  `html.safeUrl` is a URI annotation over each line of the link, and a
  `#id` link, `ref`, note reference, note back link or contents entry is a
  GoTo to a named destination, one per node `id`. `PdfResult.unresolved`
  lists `#id` targets that land nowhere. In `pdf`: `goTo`, `destinations`,
  `NamedDest`, `DrawOp.GoTo`, `LinkAnnot.dest` (M31.23).
- `PdfOptions.tagged` writes tagged PDF claiming PDF/UA-1: a structure tree
  with headings, lists, tables, figures with alt text, formulas, notes and
  links, artifacts for decoration and running headers, and the document's
  language. `PdfOptions.pdfa: "2b"` claims PDF/A-2b (XMP metadata, sRGB
  output intent). Both need embedded fonts and refuse the standard 14;
  tagged output refuses an image without alt text (unless
  `decorative="true"`) and skipped heading levels. Off by default. In
  `pdf`: `structure`, `StructElem`, `StructKid`, `beginTag`,
  `beginArtifact`, `endTag`, `setLang`, `conformance` (M31.24).
- `doctree.number(tree, NumberOptions{firstLevel, lastLevel, perChapter})`
  numbers headings (`1.2.3`), captioned figures and titled tables in
  `attrs["number"]`. Every renderer prints the numbers ("1.2 Title",
  "Figure 3: ...", "Table 2: ..."; HTML in `<span class="number">`, which
  `fromHtml` reads back), contents entries show them, and a `ref` without
  text to a numbered target shows "Section 1.2", "Figure 3" or "Table 2"
  (M31.25).
- `doctree.checkLinks(tree)` lists `LinkIssue{pointer, line, col, kind, id,
  what}` for targets that do not exist (`"missing"`), duplicate ids
  (`"duplicate"`) and ids that are not URL fragments (`"fragment"`);
  `doctree.externalLinks(tree)` lists the URLs that leave the document,
  with positions, fetching nothing (M31.26).
- `jennifer debug --dap` serves the Debug Adapter Protocol on stdio, so VS
  Code, Zed, Helix and Neovim debug Jennifer with breakpoints (conditions,
  hit counts, logpoints), function and exception breakpoints (uncaught, all,
  by error kind), stepping, threads per task, expandable variables and
  `evaluate`; system modules open read-only through source references.
  `editors/` has the VS Code debugger contribution, a Zed extension and the
  Helix configuration. Default binary only (M31.13).
- The symbol index: `symbols.json` lists every builtin, constant, struct
  and type of the libraries and every exported symbol of the bundled modules
  with its signature, one-line summary, doc text, status (deprecated,
  removed, with the replacement and release) and prose page. The packages
  install it as `/usr/share/doc/jennifer/symbols.json`, each release attaches
  it as `jennifer-<tag>-symbols.json`, and `jennifer doc --json` dumps the
  library side. `scripts/gen-api-site.j` builds a browser-searchable API site
  from the indexes of several versions (M31.21).

### Changed

- `channel.send` of a function's local on its last use moves the value in
  instead of copying it, and `recv`, `recvTimeout`, `select` and
  `selectTimeout` results are bound without a copy. A one-slot channel used
  as a shared cell (the `csv` streaming reader) copies its state no more:
  four copies of the reader state per row are gone (M31.11).

- `jennifer lint` reports every lex and parse error of a file (L001, L002)
  in source order instead of the first; past 100 errors one "too many
  errors" ends the list. `run`, `test`, `ast`, `profile`, `debug` and `fix`
  still stop at the first error, with the same message (M31.30).
- Tokens and AST nodes record where they end, and `parser.ParseAll`
  recovers from errors, for `jennifer fix` and the language server.
  `jennifer ast` writes each node's span as `startLine`, `startCol`,
  `endLine` and `endCol`. The
  lexer sizes its token list up front: parsing the bundled modules
  allocates about 40% less memory (M31.30).
- Tests wait for events instead of sleeping, and stretch their upper time
  bounds by `JENNIFER_TEST_SLOWDOWN` (a number >= 1), which replaces
  `JENNIFER_TEST_TIME_SCALE` for the module tests: set it when running the test
  suites on a slow or emulated machine (M31.29).
- `return f(..., $v, ...)` passes an owned local `$v` to `f` by move, as
  `$v = f(..., $v, ...)` does, outside a `try`: a chain of mutate-and-return
  tail calls copies the value once, not once per call (M31.28).
- A spawn that can re-enter the host (a func-value call, a callback builtin,
  `meta.callMain`) no longer turns off read-only-parameter borrowing inside
  modules, only in the entry program and at calls into a module from it. An
  importer of such a module that never runs it parsed a 150 KB Markdown
  chapter with footnotes in 14.9 s, now 2.4 s (M31.31).

### Fixed

- rst `:math:` keeps the TeX's backslashes (`\alpha` came out as `alpha`).
- `jennifer debug`: `print` and `locals` in a spawned task see every global and
  every local around its `spawn`, as documented. A task copies only what its
  code reads (M30.7), so a global it never read printed `undefined name`;
  under the debugger a task now copies them all (M30.23).
- `jennifer debug`: `print` of a call into a library the program does not `use`
  names the missing `use`, and a function the library does not have is
  reported as such. Both were refused with a list of allowed libraries that
  named the library.
- `binary.fromFloat` / `fromFloats` / `setFloat` at size 4 and
  `protobuf.floatField` / `packedField("float", ...)` round a value just above
  the largest float32 to it, as IEEE 754 does, instead of refusing it:
  `3.4028235e38`, as C and protoc print FLT_MAX, is accepted. Only a value that
  rounds to an infinity is refused (M31.19).
- Lint L104 accepts `throw` of a call whose declared return type is an error
  struct, in the file or from an imported module: `throw s3.errorOf($r);` was
  flagged (M31.17).
- `markdown.parse` is linear in a paragraph's length: each closed link copied
  the whole inline scanner state, and each unmatched emphasis delimiter grew
  the paragraph's text with `+`. 64 KiB of prose with a link per line took
  7.6 s, now 0.8 s; 256 KiB took 125 s, now 3.8 s (M31.14).
- `markdown.parse` (and `myst.parse`) keeps a tab in a code block, a `$$`
  block or raw HTML where CommonMark does: only the columns block structure
  consumes become spaces, so a fenced line `\tx` stays `\tx`, not `    x`. A
  tab after a list marker inside a quote counts its stop from the line's start.
  `markdown.write` and `myst.write` no longer refuse such lines (M31.32).
