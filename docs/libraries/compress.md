# `compress` - byte-stream compression

Enable with `use compress;`. gzip, zlib, raw DEFLATE and the LZW of PDF and
TIFF (`bytes` in, `bytes` out), plus a streaming compressor for large data; and,
for reading only, two more formats of PDF and TIFF: CCITT Group 4 and byte runs. The
algorithm string comes first, as in [`hash`](hash.md)`.compute("sha256", b)` and
[`crc`](crc.md)`.compute("crc32", b)`; `pack` / `unpack` mirror
[`archive`](archive.md)'s (byte streams here, file bundles there).
[`encoding`](encoding.md) changes the representation (hex / base64) without
reducing size; `compress` reduces it. Available in both binaries.

## Surface

| Call                              | Returns           | Notes                                                          |
| --------------------------------- | ----------------- | -------------------------------------------------------------- |
| `compress.pack(algo, b, opts?)`   | `bytes`           | Compress; `algo` is `"gzip"` / `"zlib"` / `"deflate"` / `"lzw"`. `opts` is a `compress.PackOptions{level}` (`"lzw"` takes only `"default"`). |
| `compress.unpack(algo, b, opts?)` | `bytes`           | Decompress; `algo` as for `pack`, or `"ccittg4"` / `"packbits"` / `"runlength"`. Output is capped at 256 MiB (32 MiB on `jennifer-tiny`); `opts` is a `compress.UnpackOptions{maxBytes, lateChange, columns, rows, blackIs1, byteAlign}` (see below). |
| `compress.stream(algo, opts?)`    | `compress.Stream` | Start a streaming compressor (not `"lzw"`); `opts` is a `compress.PackOptions{level}`. |
| `compress.update(stream, b)`      | `null`            | Feed one chunk of input.                                       |
| `compress.finalize(stream)`       | `bytes`           | Close and return the full compressed output.                   |
| `compress.discard(stream)`        | `null`            | Drop a stream without flushing/returning output, releasing its state. On a finalized or discarded stream it does nothing, so `defer compress.discard($s);` is safe. |

`PackOptions.level` is `"fast"`, `"default"` (the default) or `"best"`; `""`
is an unknown level. `"lzw"` has only `"default"`.

**Output cap.** A few hundred kilobytes of compressed input can expand to
gigabytes, so `unpack` stops as soon as the output passes a cap and raises a
catchable `Error{kind: "limit"}` naming it (the same kind
[`archive`](archive.md) uses). The default cap is 256 MiB (268435456 bytes;
32 MiB on `jennifer-tiny`). Reaching it can cost two to three times that in peak
memory: `gzip` sizes its output from the stream's size trailer, `zlib` and
`deflate` grow the buffer as data arrives, and binding the result copies it.
`compress.unpack`'s options set the cap per call: the size the data declares, or a
fixed maximum, when the input is untrusted (a compressed frame from a file, an
HTTP body with `Content-Encoding: gzip`):

| `UnpackOptions.maxBytes` | Cap |
|---|---|
| `0` | the default (256 MiB; 32 MiB on `jennifer-tiny`) |
| `1` and up | that many bytes, also above the default for trusted input |
| `math.MAX_INT` | none: reads the whole stream |
| negative | a `"runtime"` error |

```jennifer
try {
    def body as bytes init compress.unpack("gzip", $raw, compress.UnpackOptions{maxBytes: 16777216});   # 16 MiB
} catch (e) {
    # e.kind == "limit": the body expands past 16 MiB
}
```

**After the stream.** `"zlib"` and `"deflate"` data is one stream: any byte
after its end (junk, padding, a second stream) is kind `"compress"`.
`"gzip"` data may hold several members (RFC 1952; `gzip -d` reads them, and
`cat a.gz b.gz` makes one): `unpack` returns the members' output joined, and
bytes after the last member that are not another member (zero padding
included) are kind `"compress"`.

| `algo` | Format | Use |
| ------ | ------ | --- |
| `"gzip"` | RFC 1952: magic + CRC-32 + size | `gzip(1)`-compatible; the reliable HTTP `Content-Encoding: gzip`. Standalone files. |
| `"zlib"` | RFC 1950: a compact DEFLATE + Adler-32 wrapper | What HTTP `Content-Encoding: deflate` officially means (and the wrapper inside PNG, zip entries, etc.), but that coding is inconsistently implemented in the wild, so prefer `"gzip"` for HTTP. |
| `"deflate"` | RFC 1951: raw DEFLATE, no framing | Smallest, when you supply your own framing. **Not** the HTTP `deflate` content-coding despite the name (that one is `"zlib"`). |
| `"lzw"` | LZW as PDF's `LZWDecode` and TIFF use it: MSB-first codes of 9 to 12 bits, clear code 256, end code 257, "early change" | Reading and writing those formats. `pack` writes the early-change form (a clear code first and when the table reaches 4094 entries); `UnpackOptions.lateChange` reads the late-change variant (PDF's `/EarlyChange 0`). |
| `"ccittg4"` | CCITT Group 4 (ITU-T T.6): PDF's `CCITTFaxDecode` with a negative `/K`, TIFF's compression 4 | Black and white scans and faxes. `unpack` only; see [below](#ccitt-group-4). |
| `"packbits"` | Byte runs: TIFF's compression 32773. The length byte 128 does nothing | Older TIFF files. `unpack` only. |
| `"runlength"` | The same byte runs as PDF's `RunLengthDecode`. The length byte 128 ends the data | PDF streams. `unpack` only. |

### Errors

| Kind | Raised for |
|---|---|
| `"compress"` | input `unpack` cannot decompress: a bad header, corrupt data, a CRC-32 / Adler-32 mismatch, a stream that ends early, any byte after a zlib or deflate stream, bytes after a gzip member that are not another member; for `"lzw"` a code past the table, a missing end code, or bytes after it; for `"ccittg4"` see [below](#ccitt-group-4); for `"packbits"` and `"runlength"` a run past the end of the data, for `"runlength"` also a missing end byte, or bytes after it |
| `"limit"` | output past the cap, more than the open-stream cap |
| `"closed"` | `update` / `finalize` on a finalized or discarded stream (`compress.update: stream 3 has already been finalized or discarded, or never existed`) |
| `"runtime"` | misuse: a wrong argument, an unknown `algo` or `level`, a negative `maxBytes`, a `level` other than `"default"` or a stream for `"lzw"`, `lateChange` for another `algo` than `"lzw"`, `columns` / `rows` / `blackIs1` / `byteAlign` for another than `"ccittg4"`, `"ccittg4"` without `columns`, `pack` or `stream` for an `algo` that is only read |

## One-shot

```jennifer
use encoding;
use io;
use compress;

def raw as bytes init encoding.encode("utf-8", "hello hello hello world");
def packed as bytes init compress.pack("gzip", $raw, compress.PackOptions{level: "best"});
def back as bytes init compress.unpack("gzip", $packed);
io.printf("%t\n", encoding.decode("utf-8", $back) == "hello hello hello world");
```

## CCITT Group 4

The data does not say how wide a row is, so `columns` is required. The result
is the page's rows, 8 pixels to a byte, the first pixel in the highest bit. Each
row starts on a byte; the bits after its last pixel are 0.

| `UnpackOptions` field | Meaning | PDF `/DecodeParms` |
|---|---|---|
| `columns` | pixels per row, 1 to 16777216 | `/Columns` |
| `rows` | rows to read; `0` (the default) reads to the end-of-block code | `/Rows` |
| `blackIs1` | black pixels are 1 bits; by default they are 0 | `/BlackIs1` |
| `byteAlign` | every coded row starts on a byte | `/EncodedByteAlign` |

```jennifer
def page as bytes init compress.unpack("ccittg4", $strip, compress.UnpackOptions{
    columns: 1728,
    rows: 2200,
    blackIs1: true
});
def rowBytes as int init (1728 + 7) // 8;
def third as bytes init $page[2 * $rowBytes..3 * $rowBytes];
```

- A damaged page is kind `"compress"`, never part of one: an unknown code, a
  change left of the one before it, a run past the row, fill bits other than 0
  under `byteAlign`, data that ends before `rows`, or, without `rows`, without
  the end-of-block code.
- With `rows`, the end-of-block code after the last row may be missing. Any byte
  after the end is kind `"compress"`.
- The output cap counts the packed rows: a blank row is a single bit of input. A
  row that would pass it is refused before it is read, so `maxBytes` bounds the
  working memory too.
- Data coded lowest bit first (TIFF's `FillOrder` 2) goes through
  [`binary.reverseBits`](binary.md) first.
- A TIFF file codes each strip on its own; unpack them one by one.
- Group 3 (`/K` 0 or above, TIFF's compression 2 and 3) is not read.

## Streaming

Feed input in chunks without holding it all at once; the full compressed
result comes back at `finalize`:

```jennifer
def s as compress.Stream init compress.stream("gzip");
compress.update($s, $chunkOne);
compress.update($s, $chunkTwo);
def packed as bytes init compress.finalize($s);   # equals compress.pack of the concatenation
```

`compress.Stream` is a handle (like `hash.Stream`): copies share the
underlying state, and `finalize` consumes it: a second `finalize` or
`update` on the same handle throws kind `"closed"`, a `discard` does nothing. Each open stream holds a compressor of up to
about 1 MiB, so at most 256 streams (32 on `jennifer-tiny`) are open at once;
`compress.stream` past that raises a catchable `Error{kind: "limit"}`.

## See also

- [encoding.md](encoding.md): hex / base64 (representation, not compression).
- [hash.md](hash.md): the same algo-string + streaming-handle shape.
- [archive.md](archive.md): `pack` / `unpack` for file bundles (`"tar"` / `"zip"`).

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Jennifer facing hostile input](https://academy.jennifer-lang.dev/talks/mplx/security/) | a zip bomb stopped by a decompression size cap |
