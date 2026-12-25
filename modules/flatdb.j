# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

/**
 * A file-backed JSON document store. Load a JSON file once into a
 * value-semantic handle, query and edit it in memory through JSON Pointer, and
 * write it back with a crash-atomic whole-file replace (temp file + rename). It
 * is deliberately NOT a database engine: crash-atomic snapshotting of small
 * data. Atomicity is whole-file (temp + rename); the data is fsynced before the
 * rename and the directory after it, so a completed save survives a crash (a
 * filesystem that refuses a directory fsync, such as a VirtualBox shared folder,
 * needs `skipDirSync`, which gives that up for the rename). For a
 * real database, use a client over `net` (e.g. `redis`), not this. It is a thin
 * file-lifecycle + ergonomics layer over the `json` write surface, not a
 * re-implementation of it. Runs on both binaries (`json`, `fs` and `path`, no
 * network).
 *
 * CONCURRENT WRITERS: crash-atomic is not the same as write-safe. Two writers
 * that each `open`, edit different parts, and `save` would otherwise silently
 * lose one update (last rename wins). Two guards address that: `save` **fails
 * loudly** (a catchable `flatdb` error) if the file changed since it was opened,
 * so a lost update is never silent (the final check and the rename run under a
 * short save lock); and `update(path, transform)` brackets
 * the whole read-modify-write in a cross-process advisory lock, so concurrent
 * writers serialize and no update is lost. Prefer `update` when more than one
 * writer (separate processes, or `spawn`ed tasks) can touch one store.
 * @module flatdb
 * @note Thread `$db = flatdb.save($db)`; a conflicting writer makes `save`
 *   throw: several writers use `update`.
 * @example
 * use json;
 * import "flatdb.j" as flatdb;
 * def db as flatdb.DB init flatdb.open("state.json");
 * $db = flatdb.set($db, "/count", json.decode("1"));
 * flatdb.save($db);
 */
use json;
use fs;
use strings;
use uuid;
use time;
use convert;
use hash;
use encoding;
use path;
use math;
use lists;
use maps;

# Advisory-lock tuning for `lock` / `update`: how long to wait for a contended
# lock, how often to retry while waiting, and when a lock left by a crashed
# writer is considered stale and broken.
def const LOCK_WAIT_MS as int init 5000;
def const LOCK_RETRY_MS as int init 25;
def const LOCK_STALE_SECONDS as int init 120;
# BREAK_STALE_SECONDS ages out a `.break` file left by a breaker that crashed
# mid-break. A break takes milliseconds, so anything this old is abandoned.
def const BREAK_STALE_SECONDS as int init 30;
# The save lock (`<path>.savelock`) covers only the final conflict check and the
# rename inside `save`, which take milliseconds; a holder older than
# SAVE_STALE_SECONDS crashed there. A waiter outlasts that, so a crashed save
# delays the next one instead of failing it.
def const SAVE_LOCK_WAIT_MS as int init 15000;
def const SAVE_STALE_SECONDS as int init 10;

/**
 * A held advisory lock, returned by `lock` and passed to `unlock`. Carries the
 * lock file path and this holder's unique id, so `unlock` removes only a lock
 * this holder still owns (never one a stale-break has handed to another writer).
 * @field path {string} the lock file path
 * @field holder {string} this holder's unique id ("<uuid> <unix-seconds>")
 */
export def struct Lock {
    path as string,
    holder as string
};

/**
 * The value the caller holds: the file path plus the decoded document. A module
 * holds no mutable state and `spawn` deep-copies scope, so a store cannot be a
 * shared open connection - it is a value. Mutating verbs return a fresh DB;
 * `save` is the only side effect.
 * @field path {string} the backing file path (empty for a read-only DB from openString)
 * @field data {json.Value} the decoded in-memory document
 * @field version {string} an opaque token of the file's content at open (a SHA-256
 *   of the text), so `save` can detect a concurrent write (empty when there was
 *   no backing file)
 */
export def struct DB {
    path as string,
    data as json.Value,
    version as string
};

/**
 * How `save` and `saveAs` write. `SaveOptions{}` (or `saveDefaults()`) is
 * what they do when it is left out: compact JSON, no backup, the directory
 * fsynced.
 * @field pretty {bool} indent the JSON (`json.encodePretty`) for a file people
 *   read or edit by hand; false writes it compact
 * @field backup {bool} before replacing the file, keep its previous content as
 *   `<path>.bak`, itself written crash-atomically with the store's permissions
 * @field skipDirSync {bool} do not fsync the directory after the rename, for a
 *   filesystem that refuses it (a VirtualBox shared folder, `vboxsf`). The data
 *   is still fsynced and the replace still atomic, but a crash right after a save
 *   may undo the rename, leaving the previous version
 */
export def struct SaveOptions {
    pretty as bool,
    backup as bool,
    skipDirSync as bool
};

/**
 * How `open`, `lock` and `update` read, lock and save a store. The zero value
 * is what they do when it is left out. `open` reads only `maxBytes`, `lock`
 * only `waitMs`, `update` all three (its open is under the lock, then it
 * saves). A negative field, or a non-zero one the call does not use, throws
 * "flatdb": refused, not ignored.
 * @field maxBytes {int} the largest file accepted, in bytes (0 = no cap of the store's own, only
 *   `fs`'s whole-file limit as for `open`; `math.MAX_INT` the same)
 * @field waitMs {int} how long to wait for a held lock, in milliseconds (0 = the 5000 default;
 *   `math.MAX_INT` = wait as long as it takes)
 * @field skipDirSync {bool} `update`'s save skips the directory fsync, as
 *   `SaveOptions.skipDirSync`
 * @example
 * def db as flatdb.DB init flatdb.open(
 *     "upload.json", flatdb.Options{maxBytes: 1048576, waitMs: 0});
 */
export def struct Options {
    maxBytes as int,
    waitMs as int,
    skipDirSync as bool
};

# checkOptions refuses a negative Options field, and a set field the function
# does not use (`usesWait` false: waitMs and skipDirSync are lock's and
# update's; `usesCap` false: maxBytes is open's and update's), naming the
# function.
func checkOptions(fn as string, o as Options, usesCap as bool, usesWait as bool) {
    if (not $usesCap and $o.maxBytes != 0) {
        throw Error{
            kind: "flatdb",
            message: "flatdb.{$fn}: Options.maxBytes is not used here " +
                "(open and update take it); leave it 0, got {$o.maxBytes}"
        };
    }
    if (not $usesWait and $o.waitMs != 0) {
        throw Error{
            kind: "flatdb",
            message: "flatdb.{$fn}: Options.waitMs is not used here " +
                "(lock and update take it); leave it 0, got {$o.waitMs}"
        };
    }
    if (not ($usesCap and $usesWait) and $o.skipDirSync) {
        throw Error{
            kind: "flatdb",
            message: "flatdb.{$fn}: Options.skipDirSync is not used here " +
                "(update takes it, save SaveOptions.skipDirSync); leave it false"
        };
    }
    if ($o.maxBytes < 0) {
        throw Error{
            kind: "flatdb",
            message: "flatdb.{$fn}: Options.maxBytes must be >= 0 " +
                "(0 = no cap of its own, math.MAX_INT the same), got {$o.maxBytes}"
        };
    }
    if ($o.waitMs < 0) {
        throw Error{
            kind: "flatdb",
            message: "flatdb.{$fn}: Options.waitMs must be >= 0 " +
                "(0 = the 5000 default, math.MAX_INT = no bound), got {$o.waitMs}"
        };
    }
}

# waitOf resolves Options.waitMs: 0 is the default.
func waitOf(o as Options) {
    if ($o.waitMs == 0) {
        return LOCK_WAIT_MS;
    }
    return $o.waitMs;
}

/**
 * The options `save` uses: compact JSON, no backup.
 * @return {SaveOptions} the defaults
 */
export func saveDefaults() as SaveOptions {
    return SaveOptions{pretty: false, backup: false, skipDirSync: false};
}

/**
 * Load the JSON document at path into a DB. A missing file yields an empty
 * document (an empty object), so open never fails on a first run.
 * `Options.maxBytes` caps the size: a file larger than the cap is refused
 * before it is decoded, for a store whose size another party controls (an
 * upload directory, a shared volume). At most `maxBytes + 1` bytes are ever
 * read, however large the file is or grows while being read.
 * `Options.waitMs` and `skipDirSync` are not used: set, they throw.
 * @param path {string} the backing file path
 * @param o? {Options} the cap; left out, the whole file as `fs` caps it
 * @return {DB} the loaded store
 * @throws {Error} kind "limit" if the file is larger than `maxBytes`; kind
 *   "flatdb" for a negative field or a set `waitMs` / `skipDirSync`; the `fs`
 *   / `json` errors of reading and decoding the file
 */
export func open(path as string, o? as Options) as DB {
    checkOptions("open", $o, true, false);
    return openCapped($path, $o.maxBytes);
}

/**
 * `open` with a size cap.
 * @param path {string} the backing file path
 * @param o {Options} the cap
 * @return {DB} the loaded store
 * @throws {Error} as `open`
 * @deprecated use `flatdb.open`; removed in 0.32.0
 */
export func openWith(path as string, o as Options) as DB {
    return open($path, $o);
}

# openWhole reads the whole file, as `fs.readString` caps it.
func openWhole(path as string) {
    def text as string init "";
    def found as bool init fs.exists($path);
    if ($found) {
        $text = fs.readString($path);
    }
    return loaded($path, $found, $text);
}

# openCapped is open after its Options check: maxBytes 0 or math.MAX_INT
# reads the whole file.
func openCapped(path as string, maxBytes as int) as DB {
    if ($maxBytes == 0 or $maxBytes == math.MAX_INT) {
        return openWhole($path);
    }
    if (not fs.exists($path)) {
        return loaded($path, false, "");
    }
    # One bounded read rather than a stat followed by a whole-file read: the
    # file may grow between the two.
    def f as fs.File init fs.open($path, "read");
    defer fs.close($f);
    def data as bytes init fs.readBytes($f, $maxBytes + 1);
    if (len($data) > $maxBytes) {
        # A reached cap is the generic kind "limit": the file may be valid, just
        # larger than this caller accepts.
        throw Error{
            kind: "limit",
            message: "flatdb.open: " + $path + " is larger than {$maxBytes} bytes"
        };
    }
    return loaded($path, true, decodeUtf8($path, $data));
}

# decodeUtf8 decodes a bounded read the way `fs.readString` reads a whole file:
# invalid UTF-8 is kind "fs" on both paths, whatever `maxBytes` is.
func decodeUtf8(path as string, data as bytes) as string {
    try {
        return encoding.decode("utf-8", $data);
    } catch (e) {
        throw Error{kind: "fs", message: "flatdb.open: " + $path + ": " + $e.message};
    }
}

# isBlank reports whether a document's text is empty or JSON whitespace only
# (RFC 8259: space, tab, CR, LF). Another space (U+00A0) is not JSON whitespace,
# so such a file fails to decode instead of opening as an empty store.
func isBlank(text as string) as bool {
    return len(strings.trimSet($text, " \t\r\n")) == 0;
}

# loaded builds the DB for a file's text (`found` false: no file, an empty store
# with no version).
func loaded(path as string, found as bool, text as string) {
    def doc as json.Value init json.map();
    def version as string init "";
    if ($found) {
        # The token is taken from the very text decoded, never from a second
        # look at the file: one taken after the read would vouch for a write
        # that landed in between, and `save` would then overwrite it silently.
        $version = tokenOf($text);
        # A whitespace-only (or zero-byte) file - e.g. `touch state.json` before
        # the first save - is treated like a missing file, so open never fails
        # on a first run.
        if (not isBlank($text)) {
            $doc = json.decode($text);
        }
    }
    return DB{path: $path, data: $doc, version: $version};
}

/**
 * Load a DB from an in-memory JSON string instead of a file - for a database
 * fetched over the network (`http.get(url, {}).body`), embedded in the program,
 * or built elsewhere. The returned DB has **no backing path, so it is read-only**:
 * every reader verb works and the mutating verbs still return a fresh in-memory
 * DB, but `save` throws (there is nowhere to write). Whitespace-only text yields
 * an empty document, matching `open` on a missing file. This keeps flatdb
 * transport-agnostic: it never imports `http` / `net`, so it stays `fs`-only and
 * builds on both binaries; the caller brings the bytes.
 * @param text {string} the JSON document
 * @return {DB} a read-only store
 */
export func openString(text as string) as DB {
    def doc as json.Value init json.map();
    if (not isBlank($text)) {
        $doc = json.decode($text);
    }
    return DB{path: "", data: $doc, version: ""};
}

# --- readers (do not change the DB) ----------------------------------------

/**
 * Return the sub-document at pointer (the whole document for "").
 * @param db {DB} the store to read
 * @param pointer {string} the JSON Pointer
 * @return {json.Value} the node at pointer
 * @throws {Error} when pointer does not resolve
 */
export func get(db as DB, pointer as string) as json.Value {
    return json.get($db.data, $pointer);
}

/**
 * Return the sub-document at pointer, or `fallback` when the pointer does not
 * resolve - the `has` + `get` pair in one call. Only a missing node falls back:
 * a malformed pointer (one not starting with `/`) still throws.
 * @param db {DB} the store to read
 * @param pointer {string} the JSON Pointer
 * @param fallback {json.Value} what to return when nothing is at pointer
 * @return {json.Value} the node at pointer, or fallback
 * @throws {Error} when pointer is malformed
 */
export func getOr(db as DB, pointer as string, fallback as json.Value) as json.Value {
    if (not json.has($db.data, $pointer)) {
        return $fallback;
    }
    return json.get($db.data, $pointer);
}

/**
 * Report whether pointer resolves to an existing node.
 * @param db {DB} the store to read
 * @param pointer {string} the JSON Pointer
 * @return {bool} true when the node exists
 */
export func has(db as DB, pointer as string) as bool {
    return json.has($db.data, $pointer);
}

/**
 * List the keys of the object at pointer, in document order.
 * @param db {DB} the store to read
 * @param pointer {string} the JSON Pointer to an object
 * @return {list of string} the object's keys
 * @throws {Error} when pointer does not resolve to an object
 */
export func keys(db as DB, pointer as string) as list of string {
    return json.keys($db.data, $pointer);
}

/**
 * Return the element count of a list, or entry count of an object, at pointer.
 * @param db {DB} the store to read
 * @param pointer {string} the JSON Pointer to a list or object
 * @return {int} the element or entry count
 * @throws {Error} when pointer does not resolve to a list or object
 */
export func length(db as DB, pointer as string) as int {
    return json.length($db.data, $pointer);
}

# --- writers (return a fresh DB; call save to persist) ---------------------

/**
 * Write value at pointer (upsert an object key / replace a list index),
 * returning a new DB. Strict: intermediate containers must already exist.
 * @param db {DB} the store to edit
 * @param pointer {string} the JSON Pointer to write
 * @param value {json.Value} the value to write (build scalars with `json.decode`,
 *   objects and lists with `json.map` / `json.list`)
 * @return {DB} a new store with the write applied
 * @throws {Error} when an intermediate container does not exist
 */
export func set(db as DB, pointer as string, value as json.Value) as DB {
    return DB{path: $db.path, data: json.set($db.data, $pointer, $value), version: $db.version};
}

/**
 * Push value onto the list addressed by pointer, returning a new DB. The list
 * must already exist (create it first with `set($db, ptr, json.list())`).
 * @param db {DB} the store to edit
 * @param pointer {string} the JSON Pointer to a list
 * @param value {json.Value} the value to append
 * @return {DB} a new store with the element appended
 * @throws {Error} when pointer does not resolve to an existing list
 */
export func append(db as DB, pointer as string, value as json.Value) as DB {
    return DB{path: $db.path, data: json.append($db.data, $pointer, $value), version: $db.version};
}

/**
 * Drop the key or element at pointer, returning a new DB.
 * @param db {DB} the store to edit
 * @param pointer {string} the JSON Pointer to remove
 * @return {DB} a new store with the node removed
 * @throws {Error} when pointer does not resolve
 */
export func remove(db as DB, pointer as string) as DB {
    return DB{path: $db.path, data: json.remove($db.data, $pointer), version: $db.version};
}

# --- persistence -----------------------------------------------------------

# tokenOf is the version token of a document's text: its SHA-256, in hex.
func tokenOf(text as string) {
    return encoding.toText("hex", hash.compute("sha256", encoding.encode("utf-8", $text)));
}

# isRegular reports whether path exists and is a regular file.
func isRegular(path as string) {
    return fs.exists($path) and fs.isFile($path);
}

# modeFor is the permission a store file is written with: the existing file's,
# else 0600.
func modeFor(path as string) {
    if (isRegular($path)) {
        return fs.stat($path).mode;
    }
    return 0o600;
}

# encodeFor renders the document as `save` writes it.
func encodeFor(data as json.Value, opts as SaveOptions) {
    if ($opts.pretty) {
        return json.encodePretty($data);
    }
    return json.encode($data);
}

# LINK_HOPS is the longest chain of symbolic links storeFile follows.
def const LINK_HOPS as int init 40;

# storeFile is the file behind `path`: `path` itself, or what it leads to when
# it is a symbolic link (also a dangling one). A save renames over that file, so
# the link stays, and the lock files are named after it, so writers using the
# link and the file's own name exclude each other.
func storeFile(path as string) as string {
    def file as string init $path;
    for (def hop in 0..LINK_HOPS) {
        def target as string init "";
        try {
            $target = fs.readlink($file);
        } catch (e) { # lint-disable: L103
            return $file; # no link
        }
        if (path.isAbs($target)) {
            $file = $target;
        } else {
            $file = path.join(path.dir($file), $target);
        }
    }
    throw Error{
        kind: "flatdb",
        message: "flatdb: " + $path + " leads through over {LINK_HOPS} symbolic links"
    };
}

# writeAtomic writes `text` and replaces `path` crash-atomically: it stages a
# sibling temp file (stageAtomic) and renames it over the target, so a reader ever
# sees the whole old file or the whole new one, never a torn write; an interrupted
# write leaves any existing target intact. Syncing the directory afterwards
# makes the rename itself durable (unless `skipDirSync`).
func writeAtomic(path as string, text as string, mode as int, skipDirSync as bool) {
    def tmp as string init stageAtomic($path, $text, $mode);
    errdefer removeQuietly($tmp);
    fs.rename($tmp, $path);
    syncDirOf($path, $skipDirSync);
    return null;
}

# syncDirOf fsyncs the directory holding `file`, which makes a rename into it
# durable, unless the caller opted out (SaveOptions.skipDirSync).
func syncDirOf(file as string, skip as bool) {
    if (not $skip) {
        fs.syncDir(path.dir($file));
    }
    return null;
}

# stageAtomic writes `text` to a new sibling temp file of `path`, synced to disk,
# and returns its path; renaming it over `path` publishes it. The temp name is
# uniquified - a fixed `.tmp` sibling would let two concurrent writes share one
# path, so one could rename while the other is mid-write and publish a torn
# file, defeating the guarantee. On a failure the temp is removed.
func stageAtomic(path as string, text as string, mode as int) {
    def tmp as string init $path + ".tmp." + uuid.v4();
    # The temp is created empty and chmod-ed before any data is written, so a
    # store tightened to 0600 (tokens, credentials) is never readable under a
    # wider mode, not even briefly.
    fs.writeNew($tmp, "");
    # On any failure below (a full disk), remove the temp so no stray copy of
    # the document stays behind; the failure propagates.
    errdefer removeQuietly($tmp);
    fs.chmod($tmp, $mode);
    def f as fs.File init fs.open($tmp, "write");
    fs.writeString($f, $text);
    # Flush the data before the rename: otherwise a crash can leave the renamed
    # file empty on filesystems that reorder metadata and data writes.
    fs.sync($f);
    fs.close($f);
    return $tmp;
}

# removeQuietly is a best-effort remove for error-path cleanup: it never throws,
# so the failure that triggered the cleanup is the one that propagates.
func removeQuietly(path as string) {
    try {
        fs.remove($path);
    } catch (err) { # lint-disable: L103
        # best-effort cleanup; the original failure is what matters
    }
    return null;
}

/**
 * Write the document back to its own backing file, crash-atomically (temp +
 * rename), and return a fresh DB rebound to the just-written file. A read-only DB
 * (from `openString`, no backing file) has nowhere to write - use `saveAs`.
 *
 * **Conflict check:** if the file changed since this DB was opened (a concurrent
 * writer got there first), `save` throws a `flatdb` error instead of silently
 * clobbering their write. The check runs again after the new file is written and
 * synced, under the save lock (`<path>.savelock`, held only for that check and
 * the rename), so no other `save` can slip in between. Re-open and retry, or - to
 * serialize writers so no update is lost - use `update`. Because `save`
 * returns the rebound DB, a program that saves the same handle repeatedly should
 * thread it through (`$db = flatdb.save($db);`) so the next save checks against
 * the file it wrote.
 *
 * `SaveOptions` asks for indented JSON (`pretty`), a backup of the previous
 * content (`backup`, kept as `<path>.bak`) and no directory fsync
 * (`skipDirSync`, for a VirtualBox shared folder). The backup is exactly the
 * content the conflict check saw, written before the store is replaced; a
 * first save, with no previous file, writes none.
 *
 * A path that is a symbolic link is written through: the file it leads to is
 * replaced and the link stays, with the backup and the lock files beside that
 * file.
 * @param db {DB} the store to persist
 * @param opts? {SaveOptions} how to write; left out, compact JSON, no backup
 * @return {DB} a fresh DB bound to the written file (its version is the new file's)
 * @throws {Error} kind "flatdb" if the DB is read-only, if the document changed
 *   since it was opened, if the save lock stays held past SAVE_LOCK_WAIT_MS, or
 *   on a filesystem write / rename failure
 */
export func save(db as DB, opts? as SaveOptions) as DB {
    try {
        return saveChecked($db, $opts);
    } catch (e) {
        throw asFlatdb("flatdb.save", $e);
    }
}

/**
 * `save` with options.
 * @param db {DB} the store to persist
 * @param opts {SaveOptions} how to write
 * @return {DB} a fresh DB bound to the written file
 * @throws {Error} kind "flatdb" as `save`
 * @deprecated use `flatdb.save`; removed in 0.32.0
 */
export func saveWith(db as DB, opts as SaveOptions) as DB {
    return save($db, $opts);
}

# asFlatdb turns a filesystem failure (kind "fs", or "runtime" from a write)
# into the documented kind "flatdb"; every other kind ("flatdb", the generic
# "limit" / "timeout" / ...) passes through as it is.
func asFlatdb(fn as string, e as Error) as Error {
    if ($e.kind == "fs" or $e.kind == "runtime") {
        return Error{kind: "flatdb", message: $fn + ": " + $e.message};
    }
    return $e;
}

func saveChecked(db as DB, opts as SaveOptions) as DB {
    if (len($db.path) == 0) {
        throw Error{
            kind: "flatdb",
            message: "flatdb.save: this DB is read-only (loaded with openString and has " +
                "no backing file); use flatdb.saveAs(db, path)"
        };
    }
    # Read once: the same text is both what the conflict check vouches for and
    # what the backup keeps.
    def file as string init storeFile($db.path);
    def exists as bool init isRegular($file);
    def previous as string init "";
    if ($exists) {
        $previous = fs.readString($file);
    }
    checkUnchanged($db, $exists, $previous);
    def mode as int init modeFor($file);
    # The slow part (encoding, writing, fsync) happens before the save lock is
    # taken, so the lock is held only for a read, a hash and the renames.
    def bak as string init "";
    if ($opts.backup and $exists) {
        # The store's mode, not an older backup's: a store tightened to 0600
        # must not leave its previous content readable under a wider one.
        $bak = stageAtomic($file + ".bak", $previous, $mode);
    }
    errdefer removeStaged($bak);
    def text as string init encodeFor($db.data, $opts);
    def tmp as string init stageAtomic($file, $text, $mode);
    errdefer removeStaged($tmp);
    # Checked again now that the write is ready, under the save lock: no other
    # save can replace the file between this check and the rename, so a writer
    # that got there first is always caught, never overwritten.
    def held as Lock init acquire(
        $file + ".savelock",
        SAVE_LOCK_WAIT_MS,
        SAVE_STALE_SECONDS,
        "flatdb.save");
    defer unlock($held);
    def nowExists as bool init isRegular($file);
    def now as string init "";
    if ($nowExists) {
        $now = fs.readString($file);
    }
    checkUnchanged($db, $nowExists, $now);
    if (len($bak) > 0) {
        fs.rename($bak, $file + ".bak");
    }
    fs.rename($tmp, $file);
    # The renames are durable once the directory holding the names is synced.
    syncDirOf($file, $opts.skipDirSync);
    return DB{path: $db.path, data: $db.data, version: tokenOf($text)};
}

# checkUnchanged throws the conflict error unless the store's text (`text`, read
# when `exists`) is still the version `db` was opened at.
func checkUnchanged(db as DB, exists as bool, text as string) {
    def current as string init "";
    if ($exists) {
        $current = tokenOf($text);
    }
    if (not ($current == $db.version)) {
        throw Error{
            kind: "flatdb",
            message: "flatdb.save: the document at " + $db.path +
                " changed since it was opened. If you are saving this handle again, thread " +
                "the returned DB (`$db = flatdb.save($db);`); if a concurrent writer got " +
                "there first, re-open and retry, or use flatdb.update for a locked " +
                "read-modify-write"
        };
    }
    return null;
}

# removeStaged removes a staged temp file after a failed save, quietly; "" (no
# backup staged) and a temp already renamed into place are left alone.
func removeStaged(path as string) {
    if (len($path) > 0 and fs.exists($path)) {
        removeQuietly($path);
    }
    return null;
}

/**
 * Write the document to `path` (not necessarily its own) and return a **fresh DB
 * bound to that path** - the passed-in `db` is unchanged (value semantics, like
 * `set` / `append` / `remove`). Two uses: the first dump to disk of a read-only
 * `openString` DB, and copying / forking an on-disk store to a new file (a
 * snapshot or a new version). Which store is "current" for the next `save` is
 * whichever handle you keep - reassign (`$db = flatdb.saveAs($db, path);`) to
 * make the new file current, or hold both to keep the original too. Same
 * crash-atomic temp+rename as `save`, through a symbolic link too.
 * `SaveOptions` asks for indented JSON (`pretty`) and no directory fsync
 * (`skipDirSync`). `backup` is not used: `saveAs` writes a new copy, not the
 * store's next version, so `backup: true` throws.
 * @param db {DB} the store whose data to write
 * @param path {string} the destination file path
 * @param opts? {SaveOptions} how to write; left out, compact JSON
 * @return {DB} a new DB bound to `path` (its data equals `db`'s)
 * @throws {Error} kind "flatdb" if `path` is empty, for `backup: true`, or on a
 *   filesystem failure
 */
export func saveAs(db as DB, path as string, opts? as SaveOptions) as DB {
    if (len($path) == 0) {
        throw Error{kind: "flatdb", message: "flatdb.saveAs: path must not be empty"};
    }
    if ($opts.backup) {
        throw Error{
            kind: "flatdb",
            message: "flatdb.saveAs: SaveOptions.backup is not used here " +
                "(saveAs writes a new copy; save takes it); leave it false"
        };
    }
    def text as string init encodeFor($db.data, $opts);
    try {
        def file as string init storeFile($path);
        writeAtomic($file, $text, modeFor($file), $opts.skipDirSync);
    } catch (e) {
        throw asFlatdb("flatdb.saveAs", $e);
    }
    return DB{path: $path, data: $db.data, version: tokenOf($text)};
}

/**
 * `saveAs` with options.
 * @param db {DB} the store whose data to write
 * @param path {string} the destination file path
 * @param opts {SaveOptions} how to write
 * @return {DB} a new DB bound to `path` (its data equals `db`'s)
 * @throws {Error} kind "flatdb" as `saveAs`
 * @deprecated use `flatdb.saveAs`; removed in 0.32.0
 */
export func saveAsWith(db as DB, path as string, opts as SaveOptions) as DB {
    return saveAs($db, $path, $opts);
}

# --- advisory locking ------------------------------------------------------

# holderStamp extracts the unix-seconds a holder id was stamped with
# ("<uuid> <seconds>"), or 0 when it cannot be parsed.
func holderStamp(holder as string) {
    def sp as int init strings.indexOf($holder, " ");
    if ($sp < 0) {
        return 0;
    }
    def tail as string init strings.trim($holder[$sp + 1..]);
    def n as int init 0;
    try {
        $n = convert.toInt($tail);
    } catch (err) { # lint-disable: L103
        $n = 0;
    }
    return $n;
}

# peekHolder reads the current lock holder for a diagnostic, or "unknown".
func peekHolder(lockPath as string) {
    try {
        return fs.readString($lockPath);
    } catch (err) { # lint-disable: L103
        return "unknown";
    }
}

# isStale reports whether the holder id ("<uuid> <seconds>") read from the file
# at `path` is older than maxAge seconds. A holder with no readable stamp ages by
# the file's mtime instead: a writer that crashed between creating its lock and
# writing its id leaves an empty file, and if that were never stale it would wedge
# the store for good.
func isStale(path as string, holder as string, maxAge as int) {
    def stamp as int init holderStamp($holder);
    if ($stamp == 0) {
        try {
            $stamp = fs.stat($path).mtimeNanos // 1000000000;
        } catch (err) { # lint-disable: L103
            return false; # gone already: nothing to break
        }
    }
    return time.unix(time.now()) - $stamp > $maxAge;
}

# removeIfHolder removes the file at path only if it still holds `expected`. One
# that holds something else is not touched: moving it aside, even for a moment,
# would let a waiter take a lock that is held. The file is then renamed to a
# unique scratch name (so two removers can never both act on one file) and the
# moved content checked again: if a different holder had replaced it since the
# read, it is put back with an exclusive create rather than deleted. Returns
# whether the expected holder was removed.
func removeIfHolder(path as string, expected as string) {
    try {
        if (fs.readString($path) != $expected) {
            return false;
        }
    } catch (err) { # lint-disable: L103
        return false; # already gone
    }
    def scratch as string init $path + ".stale." + uuid.v4();
    try {
        fs.rename($path, $scratch);
    } catch (err) { # lint-disable: L103
        return false; # already gone, or another remover won the rename
    }
    def moved as string init "";
    try {
        $moved = fs.readString($scratch);
    } catch (err) { # lint-disable: L103
        $moved = "";
    }
    if ($moved != $expected) {
        try {
            fs.writeNew($path, $moved);
        } catch (err) { # lint-disable: L103
            # the path was taken again meanwhile; the moved holder cannot be restored
        }
        fs.remove($scratch);
        return false;
    }
    fs.remove($scratch);
    return true;
}

# releaseBreak removes this breaker's `.break` file, and only if it still holds
# this breaker's id (a leaked-break cleanup may have replaced it).
func releaseBreak(breakPath as string, me as string) {
    try {
        if (fs.readString($breakPath) == $me) {
            fs.remove($breakPath);
        }
    } catch (err) { # lint-disable: L103
        # already gone
    }
    return null;
}

# breakIfStale removes a lock whose holder timestamp is older than maxAge
# seconds, so a lock leaked by a crashed writer does not wedge the store forever.
# The unlocked staleness read here is only a cheap pre-check; the break itself
# happens in breakHolder, under the exclusive `.break` file.
func breakIfStale(lockPath as string, maxAge as int) {
    def holder as string init "";
    try {
        $holder = fs.readString($lockPath);
    } catch (err) { # lint-disable: L103
        return null;
    }
    if (isStale($lockPath, $holder, $maxAge)) {
        breakHolder($lockPath, $holder);
    }
    return null;
}

# breakHolder removes the lock at lockPath if - and only if - it is still held by
# `judged`, the holder a waiter found stale. Waiters that judged the same stale
# holder must not each remove "whatever is at lockPath now": the first one's
# removal lets a writer take a fresh lock, which a second breaker would then
# delete, leaving two writers. So breakers serialize on an exclusive `.break`
# file (fs.writeNew) and, holding it, re-read the lock and remove it only while it
# still holds the judged holder. A waiter that finds `.break` taken leaves the
# break to its holder (clearing a `.break` abandoned by a crashed breaker) and
# simply polls again. Returns whether the judged holder was removed.
func breakHolder(lockPath as string, judged as string) {
    def breakPath as string init $lockPath + ".break";
    def me as string init uuid.v4() + " " + convert.toString(time.unix(time.now()));
    try {
        fs.writeNew($breakPath, $me);
    } catch (err) { # lint-disable: L103
        def other as string init "";
        try {
            $other = fs.readString($breakPath);
        } catch (err2) { # lint-disable: L103
            return false;
        }
        if (isStale($breakPath, $other, BREAK_STALE_SECONDS)) {
            removeIfHolder($breakPath, $other);
        }
        return false;
    }
    defer releaseBreak($breakPath, $me);
    def current as string init "";
    try {
        $current = fs.readString($lockPath);
    } catch (err) { # lint-disable: L103
        return false; # already released or broken
    }
    if ($current != $judged) {
        return false; # replaced since it was judged: the new holder is not stale
    }
    return removeIfHolder($lockPath, $judged);
}

# lockFileExists reports whether a lock file is visibly present. A path that
# cannot even be checked (a directory the process may not search) counts as
# absent: there is no holder to wait for there either.
func lockFileExists(lockPath as string) {
    try {
        return fs.exists($lockPath);
    } catch (err) {
        return false;
    }
}

# isSymlink reports whether path is a symbolic link (dangling or not).
func isSymlink(path as string) {
    try {
        fs.readlink($path);
        return true;
    } catch (err) {
        return false;
    }
}

# createWithoutHolder handles an exclusive create that failed. If a lock file is
# present, someone holds the lock: return false and let the caller wait. If none
# is, the create failed for another reason (a missing directory, a read-only
# mount, a directory owned by another user), and waiting cannot help - so retry
# once at once (a holder may have released between the create and the check),
# and if that fails with still no holder, throw the create's own error, which
# names the real cause, instead of reporting contention after the full wait.
func createWithoutHolder(lockPath as string, holder as string, who as string) {
    if (lockFileExists($lockPath)) {
        return false;
    }
    try {
        fs.writeNew($lockPath, $holder);
        return true;
    } catch (again) {
        if (lockFileExists($lockPath)) {
            return false; # taken by another writer in between: ordinary contention
        }
        # A dangling symlink is not a holder: fs.exists follows it (false) while
        # the exclusive create refuses the name. Say so rather than "file exists".
        def why as string init $again.message;
        if (isSymlink($lockPath)) {
            $why = "the path is a dangling symbolic link (a lock file is never a symlink); " +
                "remove it";
        }
        throw Error{
            kind: "flatdb",
            message: $who + ": cannot create the lock file " + $lockPath + ": " + $why
        };
    }
}

/**
 * Take the advisory write lock for the store backed by `dbPath`, blocking (with a
 * short poll) until it is free or `LOCK_WAIT_MS` elapses. Built on `fs.writeNew`
 * (an atomic exclusive create), so it coordinates **across processes**, not just
 * `spawn`ed tasks. A lock leaked by a crashed writer is broken after
 * `LOCK_STALE_SECONDS`. Pair with `unlock` - or, better, use `update`, which
 * brackets the whole read-modify-write and releases on every path.
 * `LOCK_WAIT_MS` is 5000 (5 s). `Options.waitMs` sets the caller's own bound
 * in milliseconds (0 = the 5000 default, `math.MAX_INT` = until it is free):
 * `1` tries about once and fails almost at once if the lock is held; a long
 * bound lets a writer queue behind a slow one. `Options.maxBytes` and
 * `skipDirSync` are not used: set, they throw.
 * @param dbPath {string} the store's backing file path
 * @param o? {Options} the wait bound; left out, LOCK_WAIT_MS
 * @return {Lock} the held lock (pass to unlock)
 * @throws {Error} kind "flatdb" for a negative field or a set `maxBytes` /
 *   `skipDirSync`, if the lock cannot be taken within the bound, or at once if
 *   the lock file cannot be created at all (no holder exists: a missing
 *   directory, a read-only mount, no write permission)
 */
export func lock(dbPath as string, o? as Options) as Lock {
    checkOptions("lock", $o, false, true);
    return acquire(storeFile($dbPath) + ".lock", waitOf($o), LOCK_STALE_SECONDS, "flatdb.lock");
}

/**
 * `lock` with the caller's own wait bound.
 * @param dbPath {string} the store's backing file path
 * @param o {Options} the wait bound
 * @return {Lock} the held lock (pass to unlock)
 * @throws {Error} as `lock`
 * @deprecated use `flatdb.lock`; removed in 0.32.0
 */
export func lockWith(dbPath as string, o as Options) as Lock {
    return lock($dbPath, $o);
}

# acquire takes the lock file at lockPath, polling for at most waitMs, and breaks
# a holder older than staleSeconds. `who` names the caller in its errors. It is
# both the store's write lock (`lock`) and the save lock (`save`).
func acquire(lockPath as string, waitMs as int, staleSeconds as int, who as string) {
    def id as string init uuid.v4();
    def holder as string init "";
    # A deadline on the clock, not a sum of sleeps: the time spent creating,
    # reading and breaking lock files counts against the caller's bound too.
    # Elapsed time is a duration truncated to whole ms, so the wait is never
    # cut short (whole-ms wall-clock stamps could end it up to 1ms early).
    def start as time.Time init time.now();
    while (true) {
        # Stamped at each attempt, not once up front: a holder that waited out a
        # long bound would otherwise take the lock with a stamp already near
        # LOCK_STALE_SECONDS, and lose it to a stale-break while still working.
        $holder = $id + " " + convert.toString(time.unix(time.now()));
        def took as bool init false;
        try {
            fs.writeNew($lockPath, $holder);
            $took = true;
        } catch (err) {
            $took = createWithoutHolder($lockPath, $holder, $who);
            if (not $took) {
                breakIfStale($lockPath, $staleSeconds);
            }
        }
        if ($took) {
            return Lock{path: $lockPath, holder: $holder};
        }
        def left as int init $waitMs - time.milliseconds(time.sub(time.now(), $start));
        if ($left <= 0) {
            break;
        }
        def step as int init LOCK_RETRY_MS;
        if ($left < $step) {
            $step = $left;
        }
        time.sleep(time.fromMilliseconds($step));
    }
    throw Error{
        kind: "flatdb",
        message: $who + ": could not acquire the lock at " + $lockPath +
            " within {$waitMs}ms (holder: " + peekHolder($lockPath) + ")"
    };
}

/**
 * Release a lock taken by `lock`, but only if this holder still owns it: if a
 * stale-break already handed the lock to another writer, `unlock` does nothing (it
 * never removes a lock it no longer holds).
 * @param lk {Lock} the lock returned by lock
 * @return {null}
 */
export func unlock(lk as Lock) as null {
    # Check, then remove in one step (rename aside, compare again): a read
    # followed by a remove would delete a lock that a stale-break handed to
    # another writer in between.
    removeIfHolder($lk.path, $lk.holder);
}

/**
 * Run a locked read-modify-write against the store at `path`: take the write lock,
 * open the **current** document under it, apply `transform`, save, and release the
 * lock - on every exit path (via `defer`). This is the safe way to update a store
 * that concurrent writers (separate processes, or `spawn`ed tasks) may also write:
 * because the read and the write are one locked span, no update is lost and `save`
 * cannot conflict. `transform` is a `func` value `func(db as DB) -> DB` - edit the
 * DB it receives with `set` / `append` / `remove` and return the result.
 *
 * The lock is advisory and has no lease renewal: a lock older than
 * `LOCK_STALE_SECONDS` (120 s) is taken for a crashed writer's and broken, so
 * `transform` must finish well inside that, and should not do slow I/O.
 *
 * `Options` sets the lock wait bound (`waitMs`, as `lock` takes it), the size
 * cap on the store opened under the lock (`maxBytes`, as `open` takes it) and
 * the directory fsync opt-out for the save (`skipDirSync`, as
 * `SaveOptions.skipDirSync`).
 * @param path {string} the store's backing file path
 * @param transform {func} func(db as DB) -> DB, the edit to apply under the lock
 * @param o? {Options} the wait bound, size cap and fsync opt-out; left out, the defaults
 * @return {DB} the saved DB (its version is the freshly-written file's)
 * @throws {Error} kind "flatdb" if the lock cannot be taken, if `transform`
 *   returns a DB bound to another file, for a negative field, or on a write
 *   failure; kind "limit" for a store over `maxBytes`
 */
export func update(path as string, transform as func, o? as Options) as DB {
    checkOptions("update", $o, true, true);
    def lk as Lock init acquire(
        storeFile($path) + ".lock",
        waitOf($o),
        LOCK_STALE_SECONDS,
        "flatdb.lock");
    defer unlock($lk);
    def db as DB init openCapped($path, $o.maxBytes);
    def edited as DB init $transform($db);
    # The lock covers `path` only. A transform that returned a DB from `saveAs`
    # or `openString` would have it write another file unlocked, or none.
    if ($edited.path != $path) {
        throw Error{
            kind: "flatdb",
            message: "flatdb.update: the transform returned a DB bound to \"" + $edited.path +
                "\", not \"" + $path + "\"; return the DB it was given, edited"
        };
    }
    def so as SaveOptions init saveDefaults();
    $so.skipDirSync = $o.skipDirSync;
    return save($edited, $so);
}

/**
 * `update` with options.
 * @param path {string} the store's backing file path
 * @param transform {func} func(db as DB) -> DB, the edit to apply under the lock
 * @param o {Options} the wait bound, size cap and fsync opt-out
 * @return {DB} the saved DB (its version is the freshly-written file's)
 * @throws {Error} as `update`
 * @deprecated use `flatdb.update`; removed in 0.32.0
 */
export func updateWith(path as string, transform as func, o as Options) as DB {
    return update($path, $transform, $o);
}

# --- SQL dump (toSql) -------------------------------------------------

/**
 * One table of a `toSql` dump: the part of the store that becomes it.
 * @field pointer {string} a JSON Pointer to either a list of objects (each a
 *   row) or an object of objects (each member a row, its name in `key`)
 * @field name {string} the table name
 * @field key {string} the primary-key column. For an object of objects it is
 *   required, and holds each member's name; for a list of objects it names a
 *   field every row has, unique and an integer or string ("" for no key)
 */
export def struct SqlTable {
    pointer as string,
    name as string,
    key as string
};

# Rows per INSERT statement, so no statement outgrows a server's packet limit.
def const SQL_ROWS_PER_INSERT as int init 100;
# The longest table or column name, in UTF-8 bytes (Postgres keeps 63).
def const SQL_MAX_NAME_BYTES as int init 63;
# The longest string key, in characters: a key column is VARCHAR(255).
def const SQL_MAX_KEY_CHARS as int init 255;
# A string key column's collation for "mysql": MySQL's and MariaDB's defaults
# fold case and accents (`Ada` = `ada`, `e` = `é`), so a key unique byte for
# byte would collide. utf8mb4_bin compares code points, but pads with spaces,
# so a key ending in a space is refused for "mysql".
def const SQL_MYSQL_KEY_COLLATION as string init "CHARACTER SET utf8mb4 COLLATE utf8mb4_bin";

func sqlFail(msg as string) {
    throw Error{kind: "flatdb", message: "flatdb.toSql: " + $msg};
}

# sqlPtr escapes a member name for a JSON Pointer (RFC 6901).
func sqlPtr(name as string) as string {
    return "/" + strings.replace(strings.replace($name, "~", "~0"), "/", "~1");
}

# sqlName checks a table or column name and returns it quoted as an SQL
# identifier ("..." with `"` doubled). MySQL and MariaDB keep identifiers in
# utf8mb3, so for "mysql" a code point above U+FFFF (an emoji) is refused too.
func sqlName(name as string, what as string, dialect as string) as string {
    if ($name == "") {
        sqlFail($what + " has an empty name");
    }
    if (strings.contains($name, "\0")) {
        sqlFail($what + " \"" + $name + "\" has a NUL character in its name");
    }
    if (len(encoding.encode("utf-8", $name)) > SQL_MAX_NAME_BYTES) {
        sqlFail($what + " \"" + $name + "\" has a name over {SQL_MAX_NAME_BYTES} bytes");
    }
    if (strings.endsWith($name, " ")) {
        sqlFail($what + " \"" + $name + "\" has a name ending in a space");
    }
    if ($dialect == "mysql") {
        for (def ch in strings.chars($name)) {
            if (len(encoding.encode("utf-8", $ch)) > 3) {
                sqlFail($what + " \"" + $name +
                    "\" has a character above U+FFFF in its name, which MySQL refuses");
            }
        }
    }
    return "\"" + strings.replace($name, "\"", "\"\"") + "\"";
}

func sqlString(s as string, where as string) as string {
    if (strings.contains($s, "\0")) {
        sqlFail($where + ": a string with a NUL character");
    }
    return "'" + strings.replace($s, "'", "''") + "'";
}

# sqlNoNul refuses a NUL character anywhere in a nested value, keys included.
func sqlNoNul(v as json.Value, where as string) {
    match (json.typeOf($v)) {
        when "string" {
            if (strings.contains(json.asString($v), "\0")) {
                sqlFail($where + ": a string with a NUL character");
            }
        }
        when "map" {
            for (def k in json.keys($v)) {
                if (strings.contains($k, "\0")) {
                    sqlFail($where + ": a key with a NUL character");
                }
                sqlNoNul(json.get($v, sqlPtr($k)), $where + sqlPtr($k));
            }
        }
        when "list" {
            def n as int init json.length($v);
            for (def i as int init 0; $i < $n; $i = $i + 1) {
                sqlNoNul(json.get($v, "/{$i}"), $where + "/{$i}");
            }
        }
        else {
        }
    }
}

# The rows of one table: each row object with the label messages use (its
# JSON Pointer) and, for an object of objects, its member name.
def struct SqlRows {
    rows as list of json.Value,
    where as list of string,
    names as list of string,
    keyed as bool
};

func sqlRowsOf(data as json.Value, t as SqlTable) as SqlRows {
    if (not json.has($data, $t.pointer)) {
        sqlFail("table \"" + $t.name + "\": nothing at " + $t.pointer);
    }
    def v as json.Value init json.get($data, $t.pointer);
    def out as SqlRows;
    match (json.typeOf($v)) {
        when "list" {
            def n as int init json.length($v);
            for (def i as int init 0; $i < $n; $i = $i + 1) {
                $out.rows[] = json.get($v, "/{$i}");
                $out.where[] = $t.pointer + "/{$i}";
            }
        }
        when "map" {
            if ($t.key == "") {
                sqlFail("table \"" + $t.name + "\": " + $t.pointer +
                    " is an object of rows, which needs a key column for the member names");
            }
            $out.keyed = true;
            for (def name in json.keys($v)) {
                $out.rows[] = json.get($v, sqlPtr($name));
                $out.where[] = $t.pointer + sqlPtr($name);
                $out.names[] = $name;
            }
        }
        else {
            sqlFail("table \"" + $t.name + "\": " + $t.pointer +
                " must be a list or an object of rows, got " + json.typeOf($v));
        }
    }
    for (def i in 0..len($out.rows)) {
        if (json.typeOf($out.rows[$i]) != "map") {
            def got as string init json.typeOf($out.rows[$i]);
            sqlFail($out.where[$i] + ": a row must be an object, got " + $got);
        }
    }
    return $out;
}

# The columns of one table, in first-seen order: each one's JSON types (null
# left out) and how many rows give it a value.
def struct SqlCols {
    names as list of string,
    index as map of string to int,
    types as list of map of string to bool,
    filled as list of int,
    folded as map of string to string
};

func sqlAddColumn(c as SqlCols, name as string, table as string, dialect as string) as SqlCols {
    # One map lookup per column, not a scan of the columns seen so far: a
    # table of thousands of columns stays linear.
    def folded as string init strings.lower($name);
    if (maps.has($c.folded, $folded)) {
        sqlFail("table \"" + $table + "\": columns \"" + $c.folded[$folded] + "\" and \"" + $name +
            "\" differ only in case (MySQL takes them for one)");
    }
    sqlName($name, "a column of \"" + $table + "\"", $dialect);
    $c.folded[$folded] = $name;
    $c.index[$name] = len($c.names);
    $c.names[] = $name;
    $c.types[] = {};
    $c.filled[] = 0;
    return $c;
}

func sqlColumns(r as SqlRows, t as SqlTable, dialect as string) as SqlCols {
    def c as SqlCols;
    if ($r.keyed) {
        $c = sqlAddColumn($c, $t.key, $t.name, $dialect);
        $c.types[0]["string"] = true;
        $c.filled[0] = len($r.rows);
    }
    for (def i in 0..len($r.rows)) {
        for (def name in json.keys($r.rows[$i])) {
            if ($r.keyed and $name == $t.key) {
                sqlFail($r.where[$i] + ": the field \"" + $name + "\" has the key column's name");
            }
            if (not maps.has($c.index, $name)) {
                $c = sqlAddColumn($c, $name, $t.name, $dialect);
            }
            def k as int init $c.index[$name];
            def ty as string init json.typeOf($r.rows[$i], sqlPtr($name));
            if ($ty != "null") {
                $c.types[$k][$ty] = true;
                $c.filled[$k] = $c.filled[$k] + 1;
            }
        }
    }
    return $c;
}

# sqlType picks a column's SQL type from the JSON types its values have.
# `label` names the column in a message.
func sqlType(types as map of string to bool, dialect as string, label as string) as string {
    def has as list of string init lists.sort(maps.keys($types));
    def joined as string init strings.join($has, " ");
    match ($joined) {
        when "" { return "TEXT"; }
        when "int" { return "BIGINT"; }
        when "float", "float int" { return "DOUBLE PRECISION"; }
        when "bool" { return "BOOLEAN"; }
        when "string" { return "TEXT"; }
        when "list", "map", "list map" {
            match ($dialect) {
                when "mysql" { return "JSON"; }
                when "postgres" { return "JSONB"; }
                else { return "TEXT"; }
            }
        }
        else { sqlFail($label + " mixes " + strings.join($has, ", ") + " values"); }
    }
    return "";
}

# sqlValue writes one cell as an SQL literal for a column of `sqlType`.
func sqlValue(row as json.Value, col as string, colType as string, where as string) as string {
    def p as string init sqlPtr($col);
    def ty as string init json.typeOf($row, $p);
    if ($ty == "missing" or $ty == "null") {
        return "NULL";
    }
    def at as string init $where + $p;
    if ($ty == "string") {
        # TEXT, or a string key's VARCHAR: no other column type holds strings.
        return sqlString(json.asString($row, $p), $at);
    }
    match ($colType) {
        when "BIGINT" {
            def n as int init 0;
            try {
                $n = json.asInt($row, $p);
            } catch (e) {
                sqlFail($at + ": an integer outside 64 bits");
            }
            return "{$n}";
        }
        when "DOUBLE PRECISION" { return json.encode(json.get($row, $p)); }
        when "BOOLEAN" { if (json.asBool($row, $p)) {
            return "TRUE";
        }
        return "FALSE"; }
        else {
        }
    }
    # A JSON column (or "ansi" TEXT holding an object or list: a column holds
    # only strings or only those, see sqlType).
    def v as json.Value init json.get($row, $p);
    sqlNoNul($v, $at);
    return sqlString(json.encode($v), $at);
}

# sqlKeyCheck checks a primary key: every row has one, of one type (integer or
# string), unique, a string at most SQL_MAX_KEY_CHARS long (and for "mysql" not
# ending in a space). It returns the column's type.
func sqlKeyCheck(r as SqlRows, c as SqlCols, t as SqlTable, dialect as string) as string {
    if (not maps.has($c.index, $t.key)) {
        sqlFail("table \"" + $t.name + "\": no row has the key field \"" + $t.key + "\"");
    }
    def k as int init $c.index[$t.key];
    if ($c.filled[$k] != len($r.rows)) {
        sqlFail("table \"" + $t.name + "\": the key \"" + $t.key +
            "\" is missing or null in a row");
    }
    def ty as string init strings.join(maps.keys($c.types[$k]), " ");
    if ($ty != "int" and $ty != "string") {
        sqlFail("table \"" + $t.name + "\": the key \"" + $t.key +
            "\" must hold only integers or only strings");
    }
    def seen as map of string to string init {};
    for (def i in 0..len($r.rows)) {
        def v as string init "";
        if ($r.keyed) {
            $v = $r.names[$i];
        } elseif ($ty == "int") {
            $v = sqlValue($r.rows[$i], $t.key, "BIGINT", $r.where[$i]);
        } else {
            $v = json.asString($r.rows[$i], sqlPtr($t.key));
        }
        if ($ty == "string" and len($v) > SQL_MAX_KEY_CHARS) {
            sqlFail($r.where[$i] + ": a key over {SQL_MAX_KEY_CHARS} characters");
        }
        if ($ty == "string" and $dialect == "mysql" and strings.endsWith($v, " ")) {
            sqlFail($r.where[$i] + ": the key \"" + $v +
                "\" ends in a space, which MySQL ignores in comparing keys");
        }
        if (maps.has($seen, $v)) {
            sqlFail($r.where[$i] + ": the key \"" + $v + "\" again (first at " + $seen[$v] + ")");
        }
        $seen[$v] = $r.where[$i];
    }
    if ($ty == "int") {
        return "BIGINT";
    }
    if ($dialect == "mysql") {
        return "VARCHAR({SQL_MAX_KEY_CHARS}) " + SQL_MYSQL_KEY_COLLATION;
    }
    return "VARCHAR({SQL_MAX_KEY_CHARS})";
}

# sqlTable writes one table's CREATE TABLE and INSERT statements.
func sqlTable(data as json.Value, t as SqlTable, dialect as string) as list of string {
    def tname as string init sqlName($t.name, "a table", $dialect);
    def r as SqlRows init sqlRowsOf($data, $t);
    def c as SqlCols init sqlColumns($r, $t, $dialect);
    if (len($c.names) == 0) {
        sqlFail("table \"" + $t.name + "\": no row has a field to make a column of");
    }
    def types as list of string init [];
    for (def k in 0..len($c.names)) {
        def label as string init "table \"" + $t.name + "\": column \"" + $c.names[$k] + "\"";
        $types[] = sqlType($c.types[$k], $dialect, $label);
    }
    if ($t.key != "") {
        $types[$c.index[$t.key]] = sqlKeyCheck($r, $c, $t, $dialect);
    }
    def defs as list of string init [];
    def quoted as list of string init [];
    for (def k in 0..len($c.names)) {
        def q as string init sqlName($c.names[$k], "a column", $dialect);
        $quoted[] = $q;
        def d as string init "  " + $q + " " + $types[$k];
        if ($c.filled[$k] == len($r.rows) and len($r.rows) > 0) {
            $d = $d + " NOT NULL";
        }
        $defs[] = $d;
    }
    if ($t.key != "") {
        $defs[] = "  PRIMARY KEY (" + sqlName($t.key, "a column", $dialect) + ")";
    }
    def out as list of string init [
        "CREATE TABLE " + $tname + " (\n" + strings.join($defs, ",\n") + "\n);"
    ];
    def head as string init "INSERT INTO " + $tname + " (" + strings.join($quoted, ", ") +
        ") VALUES\n";
    def batch as list of string init [];
    for (def i in 0..len($r.rows)) {
        def cells as list of string init [];
        for (def k in 0..len($c.names)) {
            if ($r.keyed and $k == 0) {
                $cells[] = sqlString($r.names[$i], $r.where[$i]);
            } else {
                $cells[] = sqlValue($r.rows[$i], $c.names[$k], $types[$k], $r.where[$i]);
            }
        }
        $batch[] = "  (" + strings.join($cells, ", ") + ")";
        if (len($batch) == SQL_ROWS_PER_INSERT) {
            $out[] = $head + strings.join($batch, ",\n") + ";";
            $batch = [];
        }
    }
    if (len($batch) > 0) {
        $out[] = $head + strings.join($batch, ",\n") + ";";
    }
    return $out;
}

/**
 * The store's data as an SQL dump: for each table, a `CREATE TABLE` and
 * `INSERT`s, in one transaction, for loading into a database (`mariadb app <
 * dump.sql`, `psql -f dump.sql`). The statements are ANSI SQL; a header
 * for the dialect sets the session so the server reads them that way, so a
 * string's backslash is a backslash on MySQL too. Column types come from the
 * values: integers `BIGINT`, numbers `DOUBLE PRECISION`, booleans `BOOLEAN`,
 * strings `TEXT`, objects and lists JSON (`JSON` on MySQL, `JSONB` on
 * Postgres, `TEXT` holding the JSON for "ansi"). A string key is
 * `VARCHAR(255)`, on MySQL with collation `utf8mb4_bin` so that keys compare
 * byte for byte (the default collation takes `Ada` and `ada` for one key). A
 * column is `NOT NULL` when every row has a value. Nothing is written to a
 * file.
 * @param db {DB} the store
 * @param dialect {string} "mysql" (MySQL, MariaDB, Galera, as `sql.open`
 *   names it), "postgres", or "ansi" (no header, for another server)
 * @param tables {list of SqlTable} the tables to write, in order
 * @return {string} the dump
 * @throws {Error} kind "flatdb": an unknown dialect, a pointer to anything but a list or an
 *   object of rows, a row that is not an object, a column mixing types (other
 *   than integers with numbers), a bad or duplicate table or column name (empty,
 *   over 63 bytes, ending in a space, for "mysql" holding a character above
 *   U+FFFF, or two columns differing only in case), a
 *   bad key (missing, null, repeated, mixed, a string over 255 characters, or
 *   for "mysql" a string ending in a space), a
 *   NUL character, or an integer outside 64 bits
 * @example
 * def users as flatdb.SqlTable init flatdb.SqlTable{pointer: "/users", name: "users", key: "id"};
 * fs.writeString("dump.sql", flatdb.toSql(flatdb.open("app.json"), "mysql", [$users]));
 */
export func toSql(db as DB, dialect as string, tables as list of SqlTable) as string {
    def out as list of string init ["-- flatdb.toSql, dialect " + $dialect];
    match ($dialect) {
        when "mysql" {
            $out[] = "SET NAMES utf8mb4;";
            $out[] = "SET sql_mode = CONCAT(@@sql_mode, ',ANSI_QUOTES,NO_BACKSLASH_ESCAPES');";
        }
        when "postgres" {
            $out[] = "SET client_encoding = 'UTF8';";
            $out[] = "SET standard_conforming_strings = on;";
        }
        when "ansi" {
        }
        else {
            sqlFail("unknown dialect \"" + $dialect +
                "\" (want \"mysql\", \"postgres\" or \"ansi\")");
        }
    }
    $out[] = "BEGIN;";
    def seen as map of string to bool init {};
    for (def t in $tables) {
        if (maps.has($seen, strings.lower($t.name))) {
            sqlFail("table \"" + $t.name + "\" twice");
        }
        $seen[strings.lower($t.name)] = true;
        for (def s in sqlTable($db.data, $t, $dialect)) {
            $out[] = $s;
        }
    }
    $out[] = "COMMIT;";
    return strings.join($out, "\n") + "\n";
}
