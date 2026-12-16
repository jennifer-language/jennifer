# Changelog

User-visible changes to the Jennifer interpreter, its built-in libraries and
its bundled modules in the current release. Earlier releases are described in
the release notes of each tag at
<https://github.com/jennifer-language/jennifer/releases>. Versions are the git
tags (bare semver, no `v`). Each `(Mxx.n)` reference points at the entry in
[docs/roadmap.md](docs/roadmap.md) (or [docs/milestones.md](docs/milestones.md)
once the release is tagged) that explains the change in depth.


## 0.31.0 (unreleased)

Milestone M32.

### Added

- Func literals: `func(n as int) as int { return $n * $k; }` in expression
  position is an anonymous function. It captures a copy of the enclosing
  locals its body reads when the literal is evaluated (read-only in the body);
  globals are read live. `jennifer fmt`, `lint`, the debugger and coverage
  handle literal bodies (M32.4).
- An optional last parameter of struct type: `func decode(text as string,
  opts? as Options)`. Left out, it is `Options` made without fields. A
  signature marks the slot as `func(string, Options?)`; docblocks tag it
  `@param opts? {Options}`; lint L109 accepts both arities (M32.13).
- Struct field defaults: `level as int init 6` on a struct or enum variant
  field. A literal may leave the field out and `def x as T;` takes the default;
  an explicit `0` stays 0. The default is a constant (a literal, `def const`,
  enum variant, or list, map or struct literal of those), checked at load,
  where defaults whose literals leave out a field leading back to them are
  refused. `jennifer lint` reports a left-out field only when it has no
  default (L113) and flags a default equal to the zero value (L206); hover,
  `jennifer doc --json` and `symbols.json` (a `default` member per field) show
  it (M32.12).
- `doctree.transformKinds(tree, fn, kinds)`: `transform` for the named node
  kinds only, keeping every subtree without them as it is, so a rewrite that
  touches a few nodes of a large tree is much cheaper than `transform`
  (M32.10).
- Every subcommand takes `-h` / `--help`: its usage on stdout, exit 0.
  `jennifer serve --vendor DIR` sets the vendor root as `run` does.
- Each release carries the VS Code extension as
  `jennifer-vscode-<version>.vsix` with a `.sha256`. It holds the language
  client, so `code --install-extension` installs it without npm, in VS Code,
  Code - OSS and VSCodium.
- The Windows release zip carries the bundled modules in `modules/`; point
  `JENNIFER_SYSMODDIR` at that folder.

### Changed

- One name per operation (M32.13): a function that took tuning options under
  a second name, `x(a)` and `xWith(a, Options)`, is now `x(a, Options?)`.
  `json.decode($s, json.DecodeOptions{maxDepth: 8})`, `markdown.toPdf($md,
  o)`, `flatdb.save($db, o)`. 37 builtins (`json`, `xml`, `yaml`, `toml`,
  `asn1`, `cbor`, `msgpack`, `protobuf`, `compress`, `archive`, `decimal`,
  `images`, `ml`, `net`, `httpd`, `os`, `fs`, `heap`, `spi`, `sql`) and 38
  module functions (`acme`, `amqp`, `flatdb`, `jwt`, `label`, `ldap`,
  `markdown`, `myst`, `ntp`, `rst`, `s3`, `snmp`, `soap`, `webdav`,
  `websocket`, `zmq`); `csv.parseDialect` and its family become
  `csv.parse(text, d?)` and the like, `oauth.discoverTls` /
  `discoverMetadataTls` become `discover` / `discoverMetadata`. The old names
  still work, are deprecated (lint L301) and are removed in 0.32.0; `jennifer
  fix` rewrites them. `serial.openWith` and `net.startTLSWith` keep their
  names: their options are not a trailing addition to `open` / `startTLS`.
- `httpd.listen(addr)` is checked against the memory budget like
  `httpd.listen(addr, httpd.Options{})`: a budget lowered below the defaults'
  256 x 10 MiB with `setMaxBufferBudget` or `setMaxBufferBudgetFromRAM`
  refuses it instead of leaving it unchecked.
- `csv.Dialect` declares its defaults (`delimiter ","`, `quote '"'`), so
  `csv.Dialect{}` is standard CSV instead of a "bad delimiter" error.
- `doctree.PdfOptions` declares `pdfDefaults()` as its field defaults: a
  literal or `def` that leaves a field out gets the default page size,
  margins, fonts and sizes instead of zero.
- Modules that use an optional parameter, or call a builtin with its options
  argument, require 0.31.0 (`# pragma-jennifer-version`).
- `web` routes a request with less repeated work: the root route's pattern is
  not split again per request, and a path is split without a per-segment
  loop or a regex, so each request spends less interpreter time in routing
  (M32.16).
- PDF layout through `doctree` measures text with less repeated work: a
  standard-14 font check is one lookup, a width sum one loop per font, and a
  word is measured once per paragraph. The output is byte-identical (M32.8).
- Map reads, writes and key tests allocate nothing, and copying a map no
  longer re-encodes its keys, so map-heavy code and map copies run faster
  (M32.1).
- `jennifer fmt` counts what follows an operator's last operand on the line
  (the `) {` of an `if` header, a `;`), so a condition no longer ends at 101
  or 102 columns.
- `run` and `serve` refuse an empty directory flag (`--vendor=`,
  `--sysmoddir ""`, `serve -I=`) instead of using the default.
- `jennifer lint` reports long lines (L203) in included files too, at their
  own path and line, once per run however often a file is included. A
  deck's entry file now shows the long lines of its `src/topics/` files
  (M32.15).
- VS Code extension 0.3.1 supports Restricted Mode: highlighting and the
  language server work in an untrusted workspace, with `jennifer.path` and
  the `jennifer.server.*` paths and arguments read from user settings only.
  Debugging needs a trusted workspace.
- `smtp.send` checks the envelope addresses before it connects: a bad
  address or an empty recipient list throws its `SmtpError` without opening a
  connection (`sendOn` refuses an empty list too).

### Fixed

- `jennifer fmt` measures a call or literal with the rest of its line: the
  `) {` after a call in an `if` condition and a `.field;` tail are counted,
  so such a call is no longer joined to 101 or 102 columns; a call ending a
  multiline list no longer counts the `]` on the next line, so one that fits
  in exactly 100 columns is joined. A one-statement `when` arm counts the
  spaces inside its braces and no longer stays inline at 101 or 102 columns.
- `jennifer debug --dap`: at a stop in top-level code inside a block (a
  loop, an `if`), the block's variables are listed under `Locals`. A
  top-level frame had only `Globals`, so they were shown nowhere.
- `docblock.parse` reads a struct whose declaration runs past 4 KiB after its
  doc comment whole. Its doc comment was reported as orphaned, or the fields
  past that point were missing.
- memcache: a reply announcing a value over the size cap closes the
  connection before throwing `"limit"`. The unread value was left on the
  wire, and the next command on the session read it as its reply.
