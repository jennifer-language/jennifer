# `fs` - filesystem I/O

Enable with `use fs;`. Blocking whole-file reads and writes,
filesystem metadata, directory operations, and buffered file
handles. For non-blocking use, combine with
[`spawn`](../user-guide/concurrency.md); there is no `*Async` surface.

```jennifer
use io;
use fs;

fs.writeString("hello.txt", "hi, world\n");
def content as string init fs.readString("hello.txt");
io.printf("%s", $content);
```

## One-shot operations

| Call                                  | Returns  | Notes                                                                       |
| ------------------------------------- | -------- | --------------------------------------------------------------------------- |
| `fs.readString(path)`                 | `string` | Whole file as UTF-8. Invalid UTF-8 is an error with the byte offset; use `fs.readBytes` for binary files. A file over 256 MiB (32 MiB on `jennifer-tiny`) is an error; read it in chunks with the handle form. |
| `fs.readBytes(path)`                  | `bytes`  | Whole file as raw bytes; same 256 MiB limit as `readString`. See below for the handle form. |
| `fs.writeString(path, content)`       | `null`   | Overwrites. Creates the file if missing. See below for the handle form.     |
| `fs.writeBytes(path, content)`        | `null`   | Overwrites. Creates the file if missing. See below for the handle form.     |
| `fs.appendString(path, content)`      | `null`   | Appends. Creates the file if missing.                                       |
| `fs.writeNew(path, content)`          | `null`   | Create `path` with `content` (a string or bytes), **failing (catchable) if it already exists** (`O_EXCL`; a symbolic link at `path` counts as existing and is not followed). If writing fails after the create (disk full, a file size limit), the file is removed again, so no truncated file is left behind. An atomic test-and-set: the primitive for a file-based advisory lock (the winner creates the file; every other creator errors). Unlike a symlink lock the result is a normal file, so `fs.exists` / `fs.readString` see it directly. |
| `fs.appendBytes(path, content)`       | `null`   | Appends. Creates the file if missing.                                       |

Reading a file that does not exist is a positioned runtime error; check
`fs.exists(path)` first when a missing file is normal.

## Metadata

| Call                | Returns   | Notes                                                                        |
| ------------------- | --------- | ---------------------------------------------------------------------------- |
| `fs.exists(path)`   | `bool`    | True if the path resolves. Permission errors still surface.                  |
| `fs.isFile(path)`   | `bool`    | True iff the path exists and is a regular file. False for missing.           |
| `fs.isDir(path)`    | `bool`    | True iff the path exists and is a directory. False for missing.              |
| `fs.stat(path)`     | `fs.Stat` | Missing path errors. Pair with `fs.exists` when tolerating absent files.     |
| `fs.realpath(path)` | `string`  | Absolute, symlink-resolved canonical path of the file the other functions open for `path`. A missing / unresolvable path errors; a result that is not valid UTF-8 throws kind `"fs"`. |
| `fs.readlink(path)` | `string`  | The target a symlink points to, **verbatim** (the stored link text, not resolved; use `fs.realpath` to fully resolve). A non-symlink or missing path errors; a target that is not valid UTF-8 throws kind `"fs"`. |
| `fs.symlink(target, linkPath)` | `null` | Create a symlink at `linkPath` pointing to `target` (argument order mirrors `ln -s TARGET LINK`). An already-existing `linkPath` errors; `fs.remove` it first to re-point. |
| `fs.mkfifo(path[, mode])` | `null` | Create a named pipe (FIFO) at `path`, owner-only `0o600` unless `mode` (in `[0, 0o777]`, less the umask) says otherwise. An existing `path` errors. Unix only; elsewhere a catchable error. |

`fs.realpath` follows every symlink in the chain and makes the result absolute,
like the interpreter's own entry-script resolution for module imports. A tool
installed by symlinking its entry point onto `PATH` gets the symlink in
`os.ARGS[0]`; to load data files beside its real source, resolve it:

```jennifer
use os; use path; use fs;
def self as string init fs.realpath(os.ARGS[0]);   # the real file, symlinks followed
def assets as string init path.join(path.dir($self), "assets");
```

A `..` after a symlink is the parent of the link's target, as for the OS:
`fs.realpath("link/../x")` names the file `fs.readString("link/../x")` reads.
`path.clean` and `path.join` drop `link/..` as text and may name another one.

`fs.mkfifo` lets a child process stream into the program without a temporary
file: the child writes the pipe while the program reads it with `fs.open` /
`fs.readLine`. Opening either end blocks until the other end is opened too, so
start the writer (`os.spawn`) before opening the read end.

```jennifer
use fs; use os; use path;
def pipe as string init path.join(fs.makeTempDir(), "reads");
fs.mkfifo($pipe);
def p as os.Process init os.spawn(["sh", "-c", "gzip -dc reads.fq.gz > " + $pipe]);
def f as fs.File init fs.open($pipe, "read");
```

### `fs.Stat`

```text
def struct fs.Stat {
    path as string,        # the path as passed to fs.stat / fs.walk
    size as int,           # bytes; -1 for directories
    isDir as bool,
    mtimeNanos as int,     # Unix nanoseconds
    mode as int            # POSIX permission bits (e.g. 0o644, 0o755)
};
```

`fs.StatBytes` (from `fs.walkBytes`) has the same fields with `path as bytes`.

`mtimeNanos` is an `int`, not a `time.Time`, which keeps `fs`
independent of the `time` library. It holds the years 1678 to 2262; a file
time outside them is an error of kind `"fs"`. To convert:

```jennifer
use fs;
use io;
use time;

def stat as fs.Stat init fs.stat("hello.txt");
def modified as time.Time init time.fromUnixNanos($stat.mtimeNanos);
io.printf("modified: %s\n", time.iso($modified));
```

`size` is `-1` for directories so it cannot be mistaken for an empty
directory.

### Permissions

The write verbs create files at a fixed `0644`; `fs.chmod` tightens (or
loosens) a file after the fact, e.g. to `0600` for a secret / token store
that must not be world-readable. `fs.chown` sets owner and group.

| Call                     | Returns | Notes                                                                                         |
| ------------------------ | ------- | --------------------------------------------------------------------------------------------- |
| `fs.chmod(path, mode)`   | `null`  | Sets the permission bits; `mode` is the low 12 bits (e.g. `0o600`, `0o755`), rejected outside `[0, 0o7777]`. The setuid / setgid / sticky bits (`0o4000` / `0o2000` / `0o1000`) are applied, and `fs.stat(...).mode` reports them back. |
| `fs.chown(path, uid, gid)` | `null` | Sets owner / group; `-1` leaves that id unchanged. An id outside `-1`..`4294967295` (`2147483647` on 32-bit builds) is an error. Usually needs privilege. |

```jennifer
use fs;
fs.writeString("token.json", $tokenJson);
fs.chmod("token.json", 0o600);   # owner-only, like a gh / aws token store
```

Both are **Linux/Unix semantics** and match the platform target. On Windows
`fs.chmod` honours only the read-only bit and `fs.chown` always fails; the
error is catchable like any other `fs` failure.

### Reading a secret

A key, token or password file is read with `fs.readSecretBytes`, which refuses a
file others could have read or replaced, the way OpenSSH refuses a private
key with loose permissions.

| Call                          | Returns  | Notes |
| ----------------------------- | -------- | ----- |
| `fs.readSecretBytes(path)`         | `bytes`  | The whole file, once it passes the checks below. |
| `fs.readSecretString(path)`   | `string` | The same, as UTF-8 text (invalid UTF-8 is an error). |

The checks run on the opened file, not on the path, so the file read is the
file checked. Each refusal is kind `"fs"`, with a message naming the path.
Anything but a regular file once symbolic links are followed (a directory, a
FIFO, a device) is refused; a FIFO without waiting for a writer. The rest
depends on where the file lives:

| The file is on | Refused when |
| --- | --- |
| a writable filesystem | any group or other permission bit (`mode & 0o077`; the message gives the mode and the fix, `run chmod 600 PATH`), or an owner other than the effective user or root |
| a read-only mount | group or others could write it (`mode & 0o022`) |

A read-only mount is how container runtimes hand secrets in: Docker and
Compose `/run/secrets`, Kubernetes secret volumes. Nothing in the container can
replace such a file, and whoever made the mount chose who reads it, so a
Swarm secret (`0444`, owned by root), a Kubernetes one (`0644`) or a Compose
file owned by the host user all read. The mount is asked of the open file
(`fstatfs`), on Linux; elsewhere every file gets the writable-filesystem
check.

A file over 1 MiB is kind `"limit"`; a secret is small. A missing or
unreadable file is the same error as for `fs.readBytes`. On a platform without
POSIX permission bits every call is refused (kind `"fs"`) rather than read
unchecked.

```jennifer
use fs;
use os;

# JWT_KEY_FILE names a file written with fs.chmod(path, 0o600) or chmod 600
def key as bytes init fs.readSecretBytes(os.getEnv("JWT_KEY_FILE"));
```

## Directory operations

Create and delete have **two verbs each** (`mkdir` / `mkdirAll`,
`remove` / `removeAll`). The non-recursive form keeps the short name; the
recursive form has its own name, so a review can grep for it (a `bool`
parameter would hide the recursion at the call site).

| Call                    | Returns           | Notes                                                          |
| ----------------------- | ----------------- | -------------------------------------------------------------- |
| `fs.mkdir(path)`        | `null`            | Errors if any parent is missing (matches POSIX `mkdir`).       |
| `fs.mkdirAll(path)`     | `null`            | Creates every missing parent (matches POSIX `mkdir -p`).       |
| `fs.remove(path)`       | `null`            | Removes one file or one empty directory. Non-empty dir errors. |
| `fs.removeAll(path)`    | `null`            | Recursive delete. Explicit second verb.                        |
| `fs.rename(old, new)`   | `null`            | Same-filesystem rename; cross-fs is a boundary error. An existing **file** at `new` is replaced, atomically on Linux / macOS (POSIX `rename(2)`): the write-temp-then-rename way to save a config or certificate with no window where the file is missing. Replacing a directory errors. |
| `fs.syncDir(path)`      | `null`            | Flush the directory's entries to the storage device (open read-only, `fsync`), so a file created, renamed or removed in it survives a crash. A path that is not a directory errors. A no-op on Windows (no directory flush). See [Durable replace](#durable-replace). |
| `fs.list(path)`         | `list of string`  | Sorted entry names. Non-recursive. A name that is not valid UTF-8 throws kind `"fs"`. More than 4,194,304 entries (262,144 on `jennifer-tiny`) throws kind `"limit"`, as for `fs.walk`. |
| `fs.listBytes(path)`    | `list of bytes`   | `fs.list` with each name as `bytes`, whatever the filesystem holds. |
| `fs.walk(path)`         | `list of fs.Stat` | Depth-first, sorted, includes `path` itself as the first entry, as given; the paths below it are cleaned (`fs.walk("./src")` reports `src/a.j`). Skips symlinks below the root (a symlinked root is followed; its entries keep `path` as their prefix). An unreadable directory below the root is listed but not descended into; an unreadable root is an error. A path that is not valid UTF-8 throws kind `"fs"`. More than 4,194,304 entries (262,144 on `jennifer-tiny`) throws kind `"limit"`. |
| `fs.walkBytes(path)`    | `list of fs.StatBytes` | `fs.walk` with each path as `bytes`: `fs.StatBytes` is `fs.Stat` with `path as bytes`. |

Linux filesystems store any byte but `/` and NUL in a name. `list`, `walk`,
`readlink` and `realpath` return names as `string`, so they refuse one that is
not valid UTF-8 (`fs.list: /srv/in: entry "a\xffb" is not valid UTF-8 at byte 1;
fs.listBytes returns names as bytes`); a program that must handle any name uses
`listBytes` / `walkBytes`.

```jennifer
use fs;

# fs.mkdir("build/output/cache") fails while build/output is missing.
fs.mkdirAll("build/output/cache");        # creates the parents too

# fs.remove("build") fails: the directory is not empty.
fs.removeAll("build");                    # recursive
```

## Temporary files and directories

`fs.makeTempFile` and `fs.makeTempDir` create a fresh, uniquely-named entry and
return its **path** (not an open handle), for use with the ordinary path-based
verbs. Creation is atomic (the OS reserves the name, so two concurrent callers
never collide) and restrictive (`0600` for a file, `0700` for a directory), so
scratch data holding secrets is not world-readable. `prefix` and `suffix` may
not contain a path separator, NUL or `*`.

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `fs.makeTempFile([dir[, prefix[, suffix]]])` | `string` | Create an empty unique file; returns its path. |
| `fs.makeTempDir([dir[, prefix]])` | `string` | Create a unique directory; returns its path. |

Arguments are positional and trailing-optional, `""` meaning the default:

| Argument | Meaning |
| -------- | ------- |
| `dir` | Where to create it. `""` (or omitted) uses the system temp directory (`os.tempDir()`: `$TMPDIR`, else `/tmp` on Linux). An explicit `dir` **must already exist**: only the final unique component is created (like `fs.mkdir`, not `fs.mkdirAll`). |
| `prefix` / `suffix` | Name the entry around the random component; `suffix` gives a file a real extension. A path separator or NUL (it would escape the target directory) or a `*` (it would move the random part) in either is a positioned error. |

```jennifer
use fs;

# A scratch file in the system temp dir, cleaned up when done.
def report as string init fs.makeTempFile("", "report-", ".json");
defer fs.remove($report);              # cleanup runs however the block exits
fs.writeString($report, $payload);
# ... use it ...

# A scratch directory under an existing build tree (create the parent first).
fs.mkdirAll("build");
def work as string init fs.makeTempDir("build", "job-");
defer fs.removeAll($work);
# ... write files under $work ...
```

Both are **strict**: any OS failure (a read-only filesystem, no permission, a
missing parent directory, or a name the filesystem cannot hold) is a catchable
error, never a fabricated directory tree or a name mangled to fit. Nothing is
cleaned up automatically: pair every `makeTemp*` with an `fs.remove` /
`fs.removeAll`, ideally as a `defer` right after the create (as above) so the
cleanup also runs when an error unwinds through the block
([control-flow > `defer`](../user-guide/control-flow.md#defer-deterministic-cleanup);
see the concurrency and error notes below).

## File handles

For line-oriented reads and files too large to read whole, `fs.open`
returns an `fs.File` handle (an integer id into a registry, like
`hash.Stream` and `crc.Stream`). At most 4096 handles are open at once; one
more is kind `"limit"`.

```text
def struct fs.File { id as int };
```

Modes:

| Mode        | Semantics                                                          |
| ----------- | ------------------------------------------------------------------ |
| `"read"`    | Read-only. `fs.readLine`, `fs.readChars`, `fs.readBytes` allowed. |
| `"write"`   | Write, create+truncate. `fs.writeString`, `fs.writeBytes` allowed. |
| `"append"`  | Write, create+append. Same write ops as `"write"`.                 |

Unknown mode strings error with the known set listed.

### Handle surface

| Call                       | Returns    | Notes                                                                     |
| -------------------------- | ---------- | ------------------------------------------------------------------------- |
| `fs.open(path, mode)`      | `fs.File`  | Opens per the mode string.                                                |
| `fs.close($f)`             | `null`     | Removes the handle from the registry; later ops on the id throw kind `"closed"`. A second `close` does nothing. A read another task is blocked in (a pipe with no data) ends with kind `"closed"`. |
| `fs.readLine($f)`          | `string`   | One line; `\r\n` / `\n` stripped (a `\r` ending an unterminated last line is data and stays). Errors on EOF; check `fs.eof` first. A line over 256 MiB (32 MiB on `jennifer-tiny`) is an error. An invalid UTF-8 line is consumed and is an error with the offset in the line; use `fs.readBytes($f, n)` for binary data. |
| `fs.readChars($f, n)`      | `string`   | Up to `n` runes, UTF-8 decoded. Partial result on EOF, sticky-EOF flip. `n` above 64 Mi (8 Mi on `jennifer-tiny`) is an error. An invalid byte is an error with its offset in this call's read (bytes before it consumed); use `fs.readBytes($f, n)` for binary data. |
| `fs.readBytes($f, n)`      | `bytes`    | Up to `n` bytes, `n` <= 256 MiB (32 MiB on `jennifer-tiny`); the buffer grows with the data read. Partial result on EOF, sticky-EOF flip. |
| `fs.writeString($f, s)`    | `null`     | Read-mode handle errors.                                                  |
| `fs.writeBytes($f, b)`     | `null`     | Read-mode handle errors.                                                  |
| `fs.sync($f)`              | `null`     | Flush written data to the storage device (fsync); handle stays open. Read-mode handle errors. |
| `fs.eof($f)`               | `bool`     | Looks ahead: true iff the next read would find the end of input. An error of the read ahead is thrown, not reported as an end. |
| `fs.seek($f, offset)`      | `null`     | Move to `offset` bytes from the start. Negative `offset` errors. Read handle: the read buffer and EOF flag are dropped; past the end the next read is end of input. Write handle: the next write goes at `offset` (a gap past the end reads as zero bytes). Append handle errors (writes always go to the end). A handle that cannot seek (FIFO, terminal) errors. |
| `fs.tell($f)`              | `int`      | Current position in bytes from the start: after a `readLine` the start of the next line, not the OS offset of the read buffer. Append handle: the end of the file. A handle that cannot seek errors. |

The read loop:

```jennifer
use io;
use fs;

def f as fs.File init fs.open("input.txt", "read");
while (not fs.eof($f)) {
    def line as string init fs.readLine($f);
    io.printf("[%s]\n", $line);
}
fs.close($f);
```

`fs.readLine` on a handle whose next read is EOF errors with
`end of input`, hence the `fs.eof($f)` guard. `fs.eof` looks one
byte ahead (through the buffered reader) so a file ending cleanly
with `\n` still trips the guard after the last line comes out.

**Durability: `sync` vs `close`.** `fs.close` guarantees the bytes reach the
*operating system*, not the *disk*: the OS may still hold them in its cache
after close returns. `fs.sync($f)` forces the file's written data all the way to
the storage device (an `fsync`) and leaves the handle open. This is the "safe to
remove the USB stick" step: a failed write surfaces at the sync, before the
program reports success:

```jennifer
use fs;
use io;

def f as fs.File init fs.open("/media/usb/report.csv", "write");
fs.writeString($f, $payload);
fs.sync($f);                           # push it to the device; errors if the write failed
io.printf("safe to remove the stick\n");
fs.close($f);
```

`fs.sync` requires a write- or append-mode handle (a read handle has nothing to
flush). `fsync` covers the OS side; a removable device's own internal cache
is the job of the OS eject / unmount.

### Durable replace

`fs.sync` makes a file's data durable, not its name: the name lives in the
directory. A write-temp-then-rename save survives a crash once the temp file
is synced before the rename and the directory after it:

```jennifer
use fs;

def f as fs.File init fs.open("data/state.json.tmp", "write");
fs.writeString($f, $json);
fs.sync($f);                               # the data
fs.close($f);
fs.rename("data/state.json.tmp", "data/state.json");
fs.syncDir("data");                        # the new name
```

On Linux and macOS `fs.syncDir` opens the directory read-only and `fsync`s it.
On Windows, which has no flush for a directory, it only checks that `path` is
a directory.

### Reading at an offset

`fs.seek` jumps to a byte offset without reading what comes before it, so a
reader that resumes from a saved position costs the same at any offset:

```jennifer
use fs;

def f as fs.File init fs.open("data.log", "read");
fs.seek($f, 1048576);                  # 1 MiB in
def chunk as bytes init fs.readBytes($f, 4096);
def next as int init fs.tell($f);      # where to resume
fs.close($f);
```

The offset counts bytes; seeking into the middle of a UTF-8 sequence makes the
next `fs.readLine` / `fs.readChars` throw kind `"fs"`.

### Polymorphic verbs (path vs handle)

Three verbs are polymorphic on the first argument's kind:

| Verb              | 1-arg form        | 2-arg form                    |
| ----------------- | ----------------- | ----------------------------- |
| `fs.readBytes`    | `(path)` -> whole | `($f, n)` -> partial handle read |
| `fs.writeString`  | -                 | `(path, content)` or `($f, s)` |
| `fs.writeBytes`   | -                 | `(path, content)` or `($f, b)` |

A `string` first argument selects the path form, an `fs.File` the handle
form; any other kind is a positioned error.

### Handles share state between copies

Copies of an `fs.File` share the open file through its id, an exception to
value semantics like `task of T`:

```jennifer
def a as fs.File init fs.open("x.txt", "read");
def b as fs.File init $a;              # `b` and `a` reference the same file
fs.close($a);                          # closes for both
def s as string init fs.readLine($b);  # throws kind "closed": id is not open
```

## Watching for changes

`fs.watch` starts a background watch over a file or directory and returns an
`fs.Watcher` handle; a pull loop drains change events (the same shape as an
`httpd` server), so a `spawn`ed loop reacts to changes while the program does
other work (a dev server rebuilding on save, a live reloader).

| Call                     | Returns      | Notes                                                                        |
| ------------------------ | ------------ | ---------------------------------------------------------------------------- |
| `fs.watch(path, opts?)`  | `fs.Watcher` | Watch a file, or a directory recursively (a symlinked `path` is followed, symlinks below it are not), polling every `fs.WatchOptions.intervalMs` (default 300, also without options): at least 20 and small enough to fit a duration (a smaller value, `0` and negative included, or a larger one is a catchable error). |
| `fs.next($w)`            | `fs.Event`   | Block until the next change; throws kind `"closed"` if the watcher is closed (which is how a blocked loop is released), `"cancelled"` on `task.cancel`. A changed path that is not valid UTF-8 throws kind `"fs"` (the event is consumed). The baseline the changes are measured against is taken before `fs.watch` returns. |
| `fs.hasEvent($w)`        | `bool`       | Whether an event, or the error of a watch that ended, is waiting (non-blocking peek). |
| `fs.close($w)`           | `null`       | Stop the watcher. `fs.close` is polymorphic over `fs.File` and `fs.Watcher`. |

At most 1024 watchers are open at once; one more is kind `"limit"`. So is a
tree of more than 4,194,304 entries (262,144 on `jennifer-tiny`), as for
`fs.walk`: `fs.watch` throws it, or `fs.next` when the tree grows past it later,
after the events seen before; the watch then ends. A part of the tree that
cannot be read for a while (permissions, no free descriptor) reports nothing
until it is readable again.

An `fs.Event` is `{ path as string, kind as string, isDir as bool }`, where
`kind` is `"created"`, `"modified"`, or `"deleted"`.

```jennifer
use fs; use io;
def w as fs.Watcher init fs.watch("content", fs.WatchOptions{intervalMs: 200});
def worker as task of null init spawn {
    try {
        while (true) {
            def e as fs.Event init fs.next($w);   # blocks until something changes
            if (not $e.isDir) {                    # ignore bare directory-mtime bumps
                io.printf("rebuild: %s %s\n", $e.kind, $e.path);
            }
        }
    } catch (stop) {
        # fs.next errors when fs.close releases the watcher: a clean shutdown.
    }
};
# ... serve here; `fs.close($w)` ends the loop, then `task.wait($worker)`.
```

The watch is **mtime polling** (a background goroutine re-scans the tree
each interval and diffs a snapshot), not inotify, so it works on both
binaries, as `jennifer serve --watch` does. Two consequences:

- **Bursts coalesce.** An editor's save (write / rename / chmod) within one poll
  interval collapses into one event per path: a save is one `"modified"`, not
  three. Very short-lived transients (a file created and deleted between two
  polls) may not be reported; the watch reflects the *net* change.
- **Directory mtimes fire.** Adding or removing a file bumps its directory's
  mtime, so you get a `"modified"` event for the directory alongside the child's
  `"created"` / `"deleted"`. Filter on `$e.isDir` to see files only.

For a huge tree (100k+ files) polling gets expensive; the target is dev
tooling watching hundreds to low thousands of files.

## Concurrency composition

`fs` is blocking; run a call in a `spawn` to overlap it with other work:

```jennifer
use fs;
use task;

def t as task of string init spawn {
    return fs.readString("/etc/hosts");
};
def content as string init task.wait($t);
```

Multiple files in parallel:

```jennifer
use fs;
use task;

func loadOne(path as string) {
    return fs.readString($path);
}

def paths as list of string init ["a.txt", "b.txt", "c.txt"];
def tasks as list of task of string init [];
for (def p in $paths) {
    $tasks[] = spawn { return loadOne($p); };
}
def contents as list of string init task.waitAll($tasks);
```

Under the default `jennifer` binary this parallelises across cores; under
`jennifer-tiny` (TinyGo, cooperative single-threaded scheduler) the composition
is correct but sequential. See
[../technical/tinygo.md](../technical/tinygo.md).

## Errors and messages

### Errors

| Kind | Raised for |
|---|---|
| `"fs"` | text that is not valid UTF-8 in `readString`, `readLine`, `readChars` and `readSecretString`, and a name that is not in `list`, `walk`, `readlink`, `realpath`, `makeTempFile` and `makeTempDir` (a temporary directory with such a name; nothing is left behind); a secret file refused by `readSecretBytes` / `readSecretString` ([Reading a secret](#reading-a-secret)) |
| `"limit"` | a size cap, the open-handle or watcher count, too many entries in a directory or tree (`list`, `walk`, `watch`, `next`) |
| `"cancelled"` | `task.cancel` of a task blocked in `fs.next` |
| `"closed"` | any call but `close` on a closed `fs.File` or `fs.Watcher`, and an `fs.next` the watcher's close wakes |
| `"runtime"` | an operating-system failure (a missing file, a permission denied, ...) and misuse: a wrong argument, an unknown mode, a handle used in the wrong mode |

### Messages

Every error is positioned at the Jennifer call site with the
path or handle id in the message. An operating-system failure reads
`fs.FUNC: PATH: CAUSE` (`fs.rename` and `fs.symlink`:
`fs.FUNC: PATH -> PATH: CAUSE`), naming each path once.

| Cause | Example message |
| ----- | --------------- |
| Missing file (`fs.readString` / `fs.readBytes` / `fs.stat`) | `fs.readString: PATH: no such file or directory` |
| Non-empty directory given to `fs.remove` (use `fs.removeAll`) | `fs.remove: PATH: directory not empty` |
| Missing parent given to `fs.mkdir` (use `fs.mkdirAll`) | `fs.mkdir: PATH: no such file or directory` |
| Wrong mode for the operation (same shape in reverse for a read handle given a write) | `fs.readLine: fs.File "x.txt" was opened in mode "write"; open with mode "read" to read` |
| Unknown mode string | `fs.open: unknown mode "rw"; known: "read", "write", "append"` |
| Use after close, kind `"closed"` | `fs.readLine: fs.File id 3 is not open (already closed, or never opened)` |
| Negative count | `fs.readChars: n must be non-negative, got -1` |
| Size limits, kind `"limit"` (as is reaching the open-handle or watcher count) | `fs.readBytes: PATH exceeds the 268435456-byte limit; read it in chunks with fs.open and fs.readBytes($f, n)` (also `readString`), `fs.readLine: PATH: line exceeds the 268435456-byte limit`, `fs.readChars: N exceeds the 67108864-character per-call limit` |
| Secrets, kind `"fs"` (see [Reading a secret](#reading-a-secret)) | `fs.readSecretBytes: PATH has group or other permissions (mode 0644); run chmod 600 PATH` |
| Invalid UTF-8 in a text read, kind `"fs"` (also `fs.readLine`, `fs.readChars` and `fs.readSecretString`; the offset is within the returned text; the `bytes` reads accept any content) | `fs.readString: PATH: invalid UTF-8 at byte 5` |
| A name that is not UTF-8, kind `"fs"` (the offset is within the name; `walk` names the whole path) | `fs.list: PATH: entry "a\xffb" is not valid UTF-8 at byte 1; fs.listBytes returns names as bytes`, `fs.readlink: PATH: link target "t\xff" is not valid UTF-8 at byte 1` |

Every error is catchable with `try` / `catch`:

```jennifer
use fs;
use io;

try {
    def s as string init fs.readString("optional-config.toml");
} catch (e) {
    io.printf("no config, using defaults: %s\n", $e.message);
}
```

## What's left out

| Not provided | Instead |
| ------------ | ------- |
| Streaming line iterator (`for (def line in fs.lines(path))`) | `fs.open` + `while (not fs.eof($f))`. |
| `fs.copy(src, dst)` | Read and write the bytes, then `fs.chmod` if the mode matters. |
| `fs.stat($f)` on an open handle | The path-based `fs.stat`. |
| Event-driven watch (inotify / kqueue / FSEvents) | `fs.watch` polls modification times, which keeps it working on both binaries. |
| Following symlinks in `fs.walk` | Not done, to avoid symlink loops; resolve a link with `fs.realpath` and walk that. |

## See also

- [../user-guide/concurrency.md](../user-guide/concurrency.md) -
  the `spawn`-and-compose story `fs` builds on.
- [`task`](task.md) - observe handles produced by `spawn`.
- [`time`](time.md) - `time.fromUnixNanos` converts
  `fs.Stat.mtimeNanos` into a `time.Time`.
- [`os`](os.md) - process-level operations that pair with `fs`:
  env vars, argv, external commands.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Jennifer 0.27: what's new, what's deprecated, what breaks](https://academy.jennifer-lang.dev/talks/mplx/release-0-27/) | reading secret files with permission checks |
| [Your first command-line tool](https://academy.jennifer-lang.dev/talks/mplx/cli-tool/) | renaming files with existence checks and a dry run |
| [Your own small blog with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/blog/) | reading posts and writing the generated site to disk |
