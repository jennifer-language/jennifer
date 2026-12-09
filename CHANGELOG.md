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

- `s3.getBytes` reads at most 64 MiB; a larger object throws `"limit"`.
  `s3.getBytesWith(client, bucket, key, s3.GetOptions{maxBytes})` sets the
  cap, `math.MAX_INT` lifts it (M31.17).
- A declared type that names no struct or enum is an error when the program
  loads, before its first statement, wherever it is written: a parameter,
  return or field type, a variant field, a `def`, an element or `func`
  signature type, including code that never runs. It failed only when that
  declaration was reached (M31.15).

### Added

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

### Changed

- `channel.send` of a function's local on its last use moves the value in
  instead of copying it, and `recv`, `recvTimeout`, `select` and
  `selectTimeout` results are bound without a copy. A one-slot channel used
  as a shared cell (the `csv` streaming reader) copies its state no more:
  four copies of the reader state per row are gone (M31.11).

### Fixed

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
