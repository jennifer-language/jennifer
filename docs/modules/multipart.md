# `multipart` - multipart/form-data build and parse

Import with `import "multipart.j" as multipart;`. Build and parse
`multipart/form-data` bodies (RFC 7578) - the file-upload counterpart to
[`mime`](mime.md)'s email multipart. `build` turns a list of `Part`s (form
fields and files) into a `(contentType, body)` pair ready to POST; `parse` turns
a `Content-Type` header and a body back into parts. Bodies are `bytes`, so
binary file content round-trips intact. Pure `.j` over `strings` + `bytes`; runs
on both binaries.

```jennifer
import "multipart.j" as multipart;
use encoding;

def parts as list of multipart.Part init [
    multipart.field("title", "hello"),
    multipart.file("doc", "a.txt", "text/plain", encoding.encode("utf-8", "hi"))
];
def form as multipart.Built init multipart.build($parts);
# POST $form.body with header Content-Type: $form.contentType
def back as list of multipart.Part init multipart.parse($form.contentType, $form.body);
```

Runnable: [`examples/modules/multipart_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/multipart_demo.j).

## Parts

```jennifer
def struct Part { # multipart.Part
    name as string,         # the field name
    filename as string,     # the file name ("" for a plain field)
    contentType as string,  # the part Content-Type ("" for a plain field)
    data as bytes,          # the part body
    path as string          # a file holding the body, sent by buildParts ("" for none)
};
```

| Call | Returns | |
| ---- | ------- | - |
| `multipart.field(name, value)` | `Part` | a plain text field |
| `multipart.file(name, filename, contentType, data)` | `Part` | a file part (body is `bytes`) |
| `multipart.fileFrom(name, filename, mime, path)` | `Part` | a file part whose body stays on disk, for `buildParts` |
| `multipart.text(p)` | `string` | decode a part's body as UTF-8 (for field values) |
| `multipart.isFile(p)` | `bool` | whether the part carries a filename |

## Building

| Call | Returns | |
| ---- | ------- | - |
| `multipart.build(parts)` | `Built` | encode with a fresh random boundary |
| `multipart.buildBoundary(parts, boundary)` | `Built` | encode with an explicit boundary (deterministic) |
| `multipart.buildParts(parts)` | `Streamed` | the body as pieces for `http.requestFromParts`, files left on disk (fresh random boundary) |

`Built{ contentType, body }` pairs the ready-to-send `Content-Type` header
(carrying the boundary) with the encoded `body`. Use `build` normally;
`buildBoundary` when you need a fixed boundary (tests, reproducibility). Its boundary
must follow RFC 2046 (1-70 of `0-9 A-Z a-z '()+_,-./:=?` and space, not ending in
a space) and must not occur inside any part's data; either fault is an
`Error{kind: "multipart"}`. A boundary that is not an RFC 2045 token (a space
or one of `(),/:=?`) is quoted in `contentType`. The random boundary from
`build` does not collide in practice. `build` and `buildBoundary` read no
files: a `fileFrom` part is an `Error{kind: "multipart"}` there.

`buildParts` is the upload path for large files. It returns `Streamed{
contentType, parts }`, `parts` a `list of BodyPart{data, path}`: the part
headers and in-memory parts as data pieces (adjacent ones merged), each
`fileFrom` part as a file piece. [`http.requestFromParts`](http.md#streaming-request-bodies)
sends them with `Content-Length` set to the total size and reads each file a
piece at a time. A file's content is not searched for the boundary (that would
read it twice); the random 96-bit boundary makes a match negligible.
In-memory data that holds the boundary, or a part with both `data` and
`path`, is an `Error{kind: "multipart"}`.

```jennifer
import "http.j" as http;
import "multipart.j" as multipart;
def form as multipart.Streamed init multipart.buildParts([
    multipart.field("title", "scan"),
    multipart.fileFrom("doc", "scan.pdf", "application/pdf", "/tmp/scan.pdf")
]);
def r as http.Response init http.requestFromParts("POST", "https://example.com/upload",
    {"Content-Type": $form.contentType}, $form.parts, http.defaultOptions());
```

## Parsing

`multipart.parse(contentType, body)` reads the boundary from the `Content-Type`
header (the `boundary` parameter, matched as a whole name) and splits the body
into `Part`s. It matches the delimiter only at `CRLF--boundary` (normalising a
leading boundary), so the boundary token appearing *inside* a line of a file
body does not split it. A delimiter line may carry trailing spaces / tabs
before its CRLF; the preamble and the epilogue after `--boundary--` are
dropped.

| Input | Throws |
| ----- | ------ |
| no `boundary` parameter, or no closing `--boundary--` (a truncated body) | `Error{kind: "multipart"}` |
| a line that starts with `--boundary` and goes on with other text (RFC 2046 forbids the boundary at the start of any body line, so it is neither delimiter nor data) | `Error{kind: "multipart"}` |
| a part without a header terminator, a header line without a colon, a header that is not valid UTF-8, or an unterminated quoted parameter | `Error{kind: "multipart"}` |
| a part without `Content-Disposition: form-data` carrying a `name` parameter (RFC 7578 4.2; an empty `name=""` is accepted) | `Error{kind: "multipart"}` |
| more than 1000 parts, a part header over 16 KiB, or a `name` / `filename` over 1 KiB | `Error{kind: "limit"}` |

The parse runs in Go (`encoding.parseMultipart`), so memory stays a small
multiple of the body.

```jennifer
use io;
import "multipart.j" as multipart;

func show(contentType as string, body as bytes) {
    def items as list of multipart.Part init multipart.parse($contentType, $body);
    for (def p in $items) {
        if (multipart.isFile($p)) {
            io.printf("file %s: %s, %d bytes\n", $p.name, $p.filename, len($p.data));
        } else {
            io.printf("field %s = %s\n", $p.name, multipart.text($p));
        }
    }
}
```

## Scope

- **`form-data` only.** The generic `multipart/*` (mixed, alternative, related)
  used in email is [`mime`](mime.md)'s job; this is the browser/HTTP upload
  shape.
- **`Content-Disposition` / `Content-Type` headers only.** Other per-part
  headers and RFC 2231 extended (`name*=`) parameter encoding are not parsed;
  `name` / `filename` are read from the `Content-Disposition` parameters only
  (never from `Content-Type` or another header), and `filename` is the
  sender's string: take its last path element before using it as a path.
- **Streaming on the build side only.** `build` and `parse` hold the whole
  body in memory; `buildParts` leaves files on disk for `http.requestFromParts`.
- **Names / filenames are escaped, not percent-encoded.** `build` strips CR / LF
  and backslash-escapes `\` and `"` inside the quoted parameter (and `parse`
  undoes `\"` / `\\`); RFC 7578 percent-encoding is not supported.

## Deprecated

Still working; `jennifer lint` reports a call (L301).

| Call | Use instead | Removed in |
| ---- | ----------- | ---------- |
| `multipart.buildWith(parts, boundary)` | `multipart.buildBoundary` | 0.30.0 |

## See also

- [mime.md](mime.md) - email-style multipart and header encoding.
- [http.md](http.md) / [web.md](web.md) - send an upload, or handle one.
- [modules/index.md](index.md) - the module catalog and import rules.

## API reference

Every exported function, struct and constant of `multipart`, with its signature, generated
from the module's doc comments: [the `multipart` API reference](../api/multipart.md).
