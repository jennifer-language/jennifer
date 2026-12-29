# `archive` - tar / zip containers

Enable with `use archive;`. Bundles files into a tar or zip container and
reads them back, entirely over `bytes` (no `fs` dependency). Shares the
`pack` / `unpack` verbs with [`compress`](compress.md) (byte streams there,
file bundles here); the container format is a string argument. Backed by Go's
`archive/tar` and `archive/zip`; available in both binaries.

An `archive.Entry` holds a regular file, so `unpack` refuses a symbolic link,
device or FIFO member by default; a `git archive` tarball of a repository
holding one symlink is the usual case. Pass
`archive.UnpackOptions{skipSpecial: true}` to `archive.unpack` to skip such
members and keep the rest:

```jennifer
def files as list of archive.Entry init archive.unpack("tar.gz", $tgz,
    archive.UnpackOptions{skipSpecial: true});
```

## Surface

| Call                            | Returns                 | Notes                                          |
| ------------------------------- | ----------------------- | ---------------------------------------------- |
| `archive.pack(format, entries)` | `bytes`                 | Bundle a `list of archive.Entry`.              |
| `archive.unpack(format, b, opts?)` | `list of archive.Entry` | Read a bundle back, under the default caps or those of an `archive.UnpackOptions`. |

`format` is `"tar"`, `"zip"`, or the gzip combo `"tar.gz"`. Errors are
listed [below](#errors).

`unpack` bounds untrusted input. The total decompressed payload of one call
(summed across every entry, and so also each entry) is capped at 256 MiB
(32 MiB on `jennifer-tiny`) and the member count at 65536; past either cap it
raises a catchable `Error{kind: "limit"}` instead of expanding a small "zip
bomb" into gigabytes of memory. Peak memory is a small multiple of the cap (for a zip, plus up to about 7 times
the archive's size, as its directory is read whole before the members are
counted; one with more than 2 x `maxEntries` + 1024 records, directories
included, is refused before that);
lower it with `unpack`'s options on constrained hosts.

It also rejects member names that a naive extraction loop
(`fs.writeBytes($dir + "/" + $e.name, $e.data)`) would turn into a write
outside the target directory or an overwrite of another member:

- an absolute path, or one starting with a drive letter (`C:/x`, and the
  drive-relative `C:foo`, on every platform);
- a `..` segment (a "zip-slip" name), even when the path stays inside after
  cleaning (`a/../b`): `unpack` returns each name exactly as stored, so a caller
  that keeps only part of it (stripping a wrapper directory, or taking what
  follows `src/`) is never handed a `..`;
- a name that is not valid UTF-8, or has a control character (a NUL, a line
  break, an escape);
- a name for the target directory itself (`.`, `./.`);
- a name given twice (`a.txt` and `./a.txt` are one).

`pack` refuses the same names, and one ending in `/` (a directory), so it never writes an archive `unpack` would
reject.

### Links and special members

Directories are implied by member paths and skipped. Archive-wide metadata is
consumed too, never returned as a member: a pax **global header** (the one
`git archive` and forge-generated source tarballs write first, to record the
commit id) and a GNU volume label. A tar contiguous file and a GNU
sparse file come back as ordinary entries. A tar **hard link** comes
back as a regular `Entry` carrying the content of the member it names (which
must appear earlier in the archive); its bytes count against the size caps like
a copy. A **symbolic link**, device, FIFO or socket has no content an `Entry`
can carry, so `unpack` **refuses** an archive holding one with an
`"archive"` error naming the member, rather than dropping it unnoticed. To
unpack such an archive anyway, pass `skipSpecial: true` in `unpack`'s options, which
leaves those members out (and a hard link to one of them too). Tar and zip
behave the same (a zip symlink is not returned as a file holding its target
path).

### `archive.UnpackOptions`

`archive.unpack(format, b, opts)` sets the caps per call,
for an input whose trusted size differs from the defaults:

```jennifer
def opts as archive.UnpackOptions init archive.UnpackOptions{
    maxTotalBytes: 50 * 1024 * 1024,   # 50 MiB total across all entries
    maxEntryBytes: 10 * 1024 * 1024,   # 10 MiB per entry
    maxEntries: 1000,
    skipSpecial: false                 # true: leave symlinks / devices out
};
def entries as list of archive.Entry init archive.unpack("zip", $kmz, $opts);
```

| Cap field value | Cap |
|---|---|
| `0` | the default: 256 MiB (32 MiB on `jennifer-tiny`) for `maxTotalBytes` and `maxEntryBytes`, 65536 for `maxEntries`; all three at `0` with `skipSpecial: false` is `unpack` |
| `1` and up | that value |
| `math.MAX_INT` | none (for a fully trusted archive) |
| negative | a `"runtime"` error |

Exceeding any cap raises `Error{kind: "limit"}`, as in `unpack`. Like any
library struct literal, `UnpackOptions{...}` may leave fields out; a left-out
field is `0`, the default cap.

### Errors

| Kind | Raised for |
|---|---|
| `"archive"` | a bundle `unpack` cannot read: not the format, truncated (a tar without its end-of-archive marker included), corrupt compressed data or a checksum mismatch (a tar.gz's gzip trailer included), data after the end (anything but NUL padding after a tar's end-of-archive marker, bytes after a tar.gz's gzip member that are not another one), an absolute, drive-letter, `.` or `..` member name, a control character in one, a symbolic link / device / FIFO / socket member (without `skipSpecial`), a hard link to no earlier regular file |
| `"limit"` | a reached cap: the total size, an entry's size, the member count |
| `"runtime"` | misuse: a wrong argument, an unknown format, a negative `UnpackOptions` cap, an entry `pack` refuses (an unsafe name, a `mode` outside `0` to `0o777`) |

## `archive.Entry`

A struct `{ name as string, data as bytes, mode as int init 0o644, mtime as int, stored as bool }`:

| Field   | Meaning |
| ------- | ------- |
| `name`  | The path within the archive (subdirectories with `/`). |
| `data`  | The file contents. |
| `mode`  | Unix permission bits; the default is `0o644` (a literal leaving `mode` out), and an explicit `0` is mode 0. On `unpack`, the special bits (setuid / setgid / sticky) and tar file-type bits are masked off, so an untrusted archive never yields a setuid `mode` an extraction loop would apply. `pack` refuses a `mode` outside `0` to `0o777`, so an archive it writes hands no setuid bit to another tool either. |
| `mtime` | Modification time, unix seconds. `zip` stores 0 to 4,294,967,295; `pack` refuses another value. `0` is written as no time at all (an all-zero MS-DOS date, no timestamp field) and reads back as `0`, so a reproducible archive shows no bogus date. A stored zip member keeps it in the MS-DOS field only: 0, or 1980-01-01 to 2107-12-31 rounded down to an even second. |
| `stored` | `zip` only: write the member uncompressed. Left out or `false`, it is deflated. `unpack` sets it for a member stored in the archive; `tar` ignores it and reads back `false`. |

Only regular files (and tar hard links, resolved to their content) map to an
`Entry`; see [Links and special members](#links-and-special-members).

### Stored members: ODF and EPUB

`pack` writes members in list order. An OpenDocument file (`.odt`, `.ods`)
and an EPUB must start with a `mimetype` member that is stored, with no extra
field, so that the media type sits in the clear at byte 38. A `stored: true`
member is written that way (no extra field, no data descriptor):

```jennifer
def files as list of archive.Entry init [
    archive.Entry{name: "mimetype", data: encoding.encode("utf-8", "application/epub+zip"), stored: true},
    archive.Entry{name: "META-INF/container.xml", data: $container},
    archive.Entry{name: "OEBPS/content.opf", data: $opf}
];
def book as bytes init archive.pack("zip", $files);
```

## Example

```jennifer
use encoding;
use io;
use archive;

def readme as archive.Entry init archive.Entry{
    name: "README", data: encoding.encode("utf-8", "hello"), mode: 0o644, mtime: 0
};
def blob as bytes init archive.pack("tar.gz", [$readme]);   # one call: tar, then gzip
def back as list of archive.Entry init archive.unpack("tar.gz", $blob);
io.printf("%s = %s\n", $back[0].name, encoding.decode("utf-8", $back[0].data));
```

`"tar.gz"` layers `compress`'s gzip over a tar, so a `.tar.gz` is one call.

## See also

- [compress.md](compress.md): `pack` / `unpack` for byte streams (`"gzip"` / `"zlib"` / `"deflate"`).
- [fs.md](fs.md): write the packed `bytes` to disk, or read an archive off disk to unpack.
