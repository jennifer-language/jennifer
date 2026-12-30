# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# flatdb_test.j - white-box tests for flatdb.j. Run with:
#
#     jennifer test modules/flatdb_test.j
#
# The overlay splices flatdb.j in first, so these tests reach its exported
# surface by bare identifier. flatdb.j already `use`s json / fs, so the overlay
# adds testing (for assertions) and os (for a temp path).
use testing;
use os;
use task;

# tmpPath returns a scratch file path under the OS temp dir.
func tmpPath() {
    return os.tempDir() + "/flatdb_overlay_scratch.json";
}

func testOpenMissingIsEmpty() {
    def db as DB init open("/no/such/flatdb/path/missing.json");
    testing.assertEqual(length($db, ""), 0);
}

func testSetGetRoundTrip() {
    def db as DB init open("/no/such/flatdb/path/missing.json");
    $db = set($db, "/name", json.decode("\"ada\""));
    def v as json.Value init get($db, "/name");
    testing.assertEqual(json.asString($v), "ada");
    testing.assertTrue(has($db, "/name"));
}

func testRemove() {
    def db as DB init open("/no/such/flatdb/path/missing.json");
    $db = set($db, "/gone", json.decode("1"));
    $db = remove($db, "/gone");
    testing.assertFalse(has($db, "/gone"));
}

func testAppend() {
    def db as DB init open("/no/such/flatdb/path/missing.json");
    $db = set($db, "/runs", json.list());
    $db = append($db, "/runs", json.decode('{"n":1}'));
    $db = append($db, "/runs", json.decode('{"n":2}'));
    testing.assertEqual(length($db, "/runs"), 2);
    testing.assertEqual(json.asInt(get($db, "/runs/1/n")), 2);
}

func testSaveThenReopen() {
    def path as string init tmpPath();
    def db as DB init open($path);
    $db = set($db, "/count", json.decode("42"));
    save($db);
    def reloaded as DB init open($path);
    testing.assertEqual(json.asInt(get($reloaded, "/count")), 42);
    fs.remove($path);
}

# A whitespace-only / zero-byte file (e.g. `touch state.json` before the first
# save) opens like a missing file rather than throwing a JSON parse error.
func testOpenEmptyFileIsEmpty() {
    def path as string init tmpPath();
    fs.writeString($path, "");
    def db as DB init open($path);
    testing.assertFalse(has($db, "/anything"));
    fs.writeString($path, "  \n\t ");
    def dbBlank as DB init open($path);
    testing.assertFalse(has($dbBlank, "/anything"));
    fs.remove($path);
}

func testWritersAreImmutable() {
    def db as DB init open("/no/such/flatdb/path/missing.json");
    def grown as DB init set($db, "/x", json.decode("1"));
    testing.assertFalse(has($db, "/x")); # original untouched
    testing.assertTrue(has($grown, "/x"));
}

func testOpenStringReadsInMemory() {
    def db as DB init openString('{"count": 2, "users": {"1": {"name": "ada"}}}');
    testing.assertEqual(json.asInt(get($db, "/count")), 2);
    testing.assertEqual(json.asString(get($db, "/users/1/name")), "ada");
    testing.assertEqual(length($db, "/users"), 1);
    # whitespace-only text is an empty document, like open() on a missing file
    testing.assertEqual(length(openString("   "), ""), 0);
}

func testOpenStringIsValueSemantic() {
    def db as DB init openString('{"count": 2}');
    def db2 as DB init set($db, "/count", json.decode("5"));
    testing.assertEqual(json.asInt(get($db2, "/count")), 5);
    testing.assertEqual(json.asInt(get($db, "/count")), 2); # original unchanged
}

# saveReadOnly is a helper for testReadOnlySaveThrows (not a test itself).
func saveReadOnly() {
    save(openString('{}'));
}
func testReadOnlySaveThrows() {
    testing.assertThrows("saveReadOnly", "flatdb");
}

func testSaveAsPromotesReadOnlyToWritable() {
    def p as string init os.tempDir() + "/flatdb_saveas_" + uuid.v4() + ".json";
    def ro as DB init openString('{"n": 1}');
    def w as DB init saveAs($ro, $p);
    testing.assertTrue(fs.exists($p));
    testing.assertEqual($w.path, $p); # returned handle bound to the new path
    testing.assertEqual(length($ro, ""), 1); # original untouched (value semantics)
    def w2 as DB init set($w, "/n", json.decode("2"));
    save($w2); # writable now (has a path)
    testing.assertEqual(json.asInt(get(open($p), "/n")), 2);
    fs.remove($p);
}

func testSaveAsForksIndependently() {
    def pa as string init os.tempDir() + "/flatdb_a_" + uuid.v4() + ".json";
    def pb as string init os.tempDir() + "/flatdb_b_" + uuid.v4() + ".json";
    def a as DB init set(open($pa), "/who", json.decode("\"a\""));
    save($a);
    def b as DB init saveAs($a, $pb); # copy to a new file
    save(set($b, "/who", json.decode("\"b\"")));
    testing.assertEqual(json.asString(get(open($pa), "/who")), "a"); # original file unchanged
    testing.assertEqual(json.asString(get(open($pb), "/who")), "b");
    fs.remove($pa);
    fs.remove($pb);
}

# saveAsEmpty is a helper for testSaveAsEmptyPathThrows (not a test itself).
func saveAsEmpty() {
    saveAs(openString('{}'), "");
}
func testSaveAsEmptyPathThrows() {
    testing.assertThrows("saveAsEmpty", "flatdb");
}

# save must not silently widen a tightened store's permissions, and a
# brand-new file defaults to 0600 (not fs.writeString's 0644).
func testSavePreservesMode() {
    def path as string init os.tempDir() + "/flatdb_mode_scratch.json";
    def db as DB init open($path);
    $db = set($db, "/k", json.decode("1"));
    $db = save($db); # first write of a new file; thread the rebound DB for the next save
    def st1 as fs.Stat init fs.stat($path);
    testing.assertEqual($st1.mode, 0o600);
    # A later save preserves the operator's chosen mode instead of resetting to 0644.
    fs.chmod($path, 0o640);
    $db = set($db, "/k", json.decode("2"));
    $db = save($db);
    def st2 as fs.Stat init fs.stat($path);
    testing.assertEqual($st2.mode, 0o640);
    fs.remove($path);
}

# --- concurrency: version-conflict + locked update -------------------------

# testSaveConflictThrows: two writers open the same file at the same version; the
# first save commits, the second must fail loudly instead of silently clobbering.
func testSaveConflictThrows() {
    def path as string init os.tempDir() + "/flatdb_conflict_" + uuid.v4() + ".json";
    save(set(open($path), "/n", json.decode("0")));
    def w1 as DB init set(open($path), "/a", json.decode("1"));
    def w2 as DB init set(open($path), "/b", json.decode("2"));
    save($w1);
    def threw as bool init false;
    try {
        save($w2);
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "flatdb");
    }
    testing.assertTrue($threw);
    fs.remove($path);
}

# incrementCount is the transform for the concurrency test: read the counter (0 if
# absent) and write it back +1. Under `update` this whole read-modify-write is
# locked, so concurrent runs cannot lose an increment.
func incrementCount(db as DB) {
    def n as int init 0;
    if (has($db, "/count")) {
        $n = json.asInt(get($db, "/count"));
    }
    return set($db, "/count", json.decode(convert.toString($n + 1)));
}

# testUpdateSerializesConcurrentWriters: 10 spawned workers each run a locked
# read-modify-write increment of one counter. Without the lock this loses writes
# (last save wins); with `update` every increment survives -> exactly 10.
func testUpdateSerializesConcurrentWriters() {
    def path as string init os.tempDir() + "/flatdb_update_" + uuid.v4() + ".json";
    save(set(open($path), "/count", json.decode("0")));
    def ts as list of task of null init [];
    def i as int init 0;
    while ($i < 10) {
        $ts[] = spawn {
            update($path, incrementCount);
            return;
        };
        $i = $i + 1;
    }
    for (def t in $ts) {
        task.wait($t);
    }
    testing.assertEqual(json.asInt(get(open($path), "/count")), 10);
    fs.remove($path);
    try {
        fs.remove($path + ".lock");
    } catch (e) { # lint-disable: L103
    }
}

# testLockUnlockRoundTrip: lock is exclusive while held (a second writeNew on the
# lock path fails) and free again after unlock.
func testLockUnlockRoundTrip() {
    def path as string init os.tempDir() + "/flatdb_lock_" + uuid.v4() + ".json";
    def lk as Lock init lock($path);
    def stillHeld as bool init false;
    try {
        fs.writeNew($path + ".lock", "intruder");
    } catch (e) {
        $stillHeld = true; # the lock file exists, so the intruder create failed
    }
    testing.assertTrue($stillHeld);
    unlock($lk);
    testing.assertFalse(fs.exists($path + ".lock")); # released
}

# A lock file that cannot be created at all (here: its directory does not exist,
# or a path component is a file) has no holder to wait for, so lock fails at
# once with the create's own error rather than after LOCK_WAIT_MS as contention.
func testUncreatableLockFailsFast() {
    def plainFile as string init os.tempDir() + "/flatdb_notadir_" + uuid.v4();
    fs.writeString($plainFile, "x");
    for (def path in ["/no/such/flatdb/dir/db.json", $plainFile + "/db.json"]) {
        def t0 as time.Time init time.now();
        def msg as string init "";
        try {
            lock($path);
        } catch (e) {
            $msg = $e.message;
        }
        testing.assertTrue(strings.contains($msg, "cannot create the lock file"));
        testing.assertFalse(strings.contains($msg, "holder: unknown"));
        testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < LOCK_WAIT_MS);
    }
    fs.remove($plainFile);
}

# lock bounds the wait by the caller's waitMs: a held lock fails after about
# that long (not LOCK_WAIT_MS), naming the bound, and a negative bound is refused.
func testLockWithUsesCallerBound() {
    def path as string init lockScratch();
    def lk as Lock init lock($path);
    def t0 as time.Time init time.now();
    def msg as string init "";
    try {
        lock($path, Options{maxBytes: 0, waitMs: 60, skipDirSync: false});
    } catch (e) {
        $msg = $e.message;
    }
    def took as int init time.milliseconds(time.sub(time.now(), $t0));
    testing.assertTrue(strings.contains($msg, "within 60ms"));
    testing.assertTrue($took >= 60 and $took < LOCK_WAIT_MS);
    $msg = "";
    try {
        # held: fails almost at once
        lock($path, Options{maxBytes: 0, waitMs: 1, skipDirSync: false});
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertTrue(strings.contains($msg, "within 1ms"));
    unlock($lk);
    # free: taken on the first try
    unlock(lock($path, Options{maxBytes: 0, waitMs: 1, skipDirSync: false}));
    testing.assertThrowsArgs(
        "lock",
        [$path, Options{maxBytes: 0, waitMs: -1, skipDirSync: false}],
        "flatdb");
    testing.assertThrowsArgs(
        "lock",
        [$path, Options{maxBytes: -1, waitMs: 0, skipDirSync: false}],
        "flatdb");
}

func testDanglingSymlinkLockPathIsNamed() {
    def path as string init lockScratch();
    fs.symlink("/no/such/flatdb/target", $path + ".lock");
    def msg as string init "";
    try {
        lock($path);
    } catch (e) {
        $msg = $e.message;
    }
    fs.remove($path + ".lock");
    testing.assertTrue(strings.contains($msg, "dangling symbolic link"));
}

# lockScratch returns a fresh store path whose lock files start absent.
func lockScratch() {
    return os.tempDir() + "/flatdb_break_" + uuid.v4() + ".json";
}

# holderAged builds a holder id stamped `age` seconds in the past.
func holderAged(age as int) {
    return uuid.v4() + " " + convert.toString(time.unix(time.now()) - $age);
}

func testStaleLockIsBroken() {
    def path as string init lockScratch();
    fs.writeNew($path + ".lock", holderAged(LOCK_STALE_SECONDS + 60));
    breakIfStale($path + ".lock", LOCK_STALE_SECONDS);
    testing.assertFalse(fs.exists($path + ".lock"));
    testing.assertFalse(fs.exists($path + ".lock.break")); # the break lock is released
    unlock(lock($path)); # and the store can be locked again
}

func testFreshLockIsNotBroken() {
    def path as string init lockScratch();
    def holder as string init holderAged(0);
    fs.writeNew($path + ".lock", $holder);
    breakIfStale($path + ".lock", LOCK_STALE_SECONDS);
    testing.assertEqual(fs.readString($path + ".lock"), $holder);
    fs.remove($path + ".lock");
}

# The race from the report, made deterministic: waiter A judged holder H0 stale,
# but before A breaks, waiter B broke H0 and took the lock as H1. A must not
# remove H1.
func testBreakRefusesAHolderThatReplacedTheJudgedOne() {
    def path as string init lockScratch();
    def stale as string init holderAged(LOCK_STALE_SECONDS + 60);
    def live as string init holderAged(0);
    fs.writeNew($path + ".lock", $live);
    testing.assertFalse(breakHolder($path + ".lock", $stale));
    testing.assertEqual(fs.readString($path + ".lock"), $live);
    fs.remove($path + ".lock");
}

# While another breaker holds `.break`, a second breaker leaves the lock alone.
func testActiveBreakerExcludesOthers() {
    def path as string init lockScratch();
    def stale as string init holderAged(LOCK_STALE_SECONDS + 60);
    fs.writeNew($path + ".lock", $stale);
    fs.writeNew($path + ".lock.break", holderAged(0));
    testing.assertFalse(breakHolder($path + ".lock", $stale));
    testing.assertEqual(fs.readString($path + ".lock"), $stale);
    fs.remove($path + ".lock");
    fs.remove($path + ".lock.break");
}

# A `.break` abandoned by a crashed breaker is cleared, so breaking resumes.
func testAbandonedBreakIsCleared() {
    def path as string init lockScratch();
    def stale as string init holderAged(LOCK_STALE_SECONDS + 60);
    fs.writeNew($path + ".lock", $stale);
    fs.writeNew($path + ".lock.break", holderAged(BREAK_STALE_SECONDS + 60));
    testing.assertFalse(breakHolder($path + ".lock", $stale)); # clears the old .break
    testing.assertFalse(fs.exists($path + ".lock.break"));
    testing.assertTrue(breakHolder($path + ".lock", $stale)); # then breaks the lock
    testing.assertFalse(fs.exists($path + ".lock"));
}

# removeIfHolder never deletes a different holder: it puts the file back.
func testRemoveIfHolderRestoresAMismatch() {
    def path as string init lockScratch();
    fs.writeNew($path, "B");
    testing.assertFalse(removeIfHolder($path, "A"));
    testing.assertEqual(fs.readString($path), "B");
    testing.assertTrue(removeIfHolder($path, "B"));
    testing.assertFalse(fs.exists($path));
}

# A second write of the same length, landing in the same mtime tick, slips past
# an mtime+size token; the content token catches it.
func testSaveConflictSeesASameSizeRewrite() {
    def path as string init os.tempDir() + "/flatdb_samesize_" + uuid.v4() + ".json";
    fs.writeString($path, '{"n":1}');
    def db as DB init open($path);
    fs.writeString($path, '{"n":2}');
    def threw as bool init false;
    try {
        save(set($db, "/m", json.decode("3")));
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "flatdb");
    }
    testing.assertTrue($threw);
    testing.assertEqual(fs.readString($path), '{"n":2}');
    fs.remove($path);
}

# A rewrite with identical content loses nothing, so it is not a conflict.
func testIdenticalRewriteIsNoConflict() {
    def path as string init os.tempDir() + "/flatdb_same_" + uuid.v4() + ".json";
    fs.writeString($path, '{"n":1}');
    def db as DB init open($path);
    fs.writeString($path, '{"n":1}');
    $db = save(set($db, "/n", json.decode("2")));
    # and the returned handle saves again without re-opening
    save(set($db, "/n", json.decode("3")));
    testing.assertEqual(json.asInt(get(open($path), "/n")), 3);
    fs.remove($path);
}

# A writer that crashed between creating its lock and writing its id leaves an
# empty lock file; it ages by mtime instead of wedging the store forever.
func testEmptyLockAgesByMtime() {
    def path as string init lockScratch();
    def lockPath as string init $path + ".lock";
    fs.writeNew($lockPath, "");
    breakIfStale($lockPath, LOCK_STALE_SECONDS);
    testing.assertTrue(fs.exists($lockPath)); # fresh: left alone
    def old as int init time.unix(time.now()) - LOCK_STALE_SECONDS - 60;
    def r as os.Result init os.run(["touch", "-d", "@" + convert.toString($old), $lockPath]);
    testing.assertEqual($r.exitCode, 0);
    breakIfStale($lockPath, LOCK_STALE_SECONDS);
    testing.assertFalse(fs.exists($lockPath));
    unlock(lock($path));
}

# unlock removes only its own lock, even when another holder replaced it.
func testUnlockLeavesAnotherHoldersLock() {
    def path as string init lockScratch();
    def lk as Lock init lock($path);
    fs.remove($lk.path);
    def other as string init holderAged(0);
    fs.writeNew($lk.path, $other);
    unlock($lk);
    testing.assertEqual(fs.readString($lk.path), $other);
    fs.remove($lk.path);
}

# leakPath is a transform that hands back a DB bound to another file.
func leakPath(db as DB) {
    return DB{path: $db.path + ".elsewhere", data: $db.data, version: ""};
}

func testUpdateRefusesADBForAnotherFile() {
    def path as string init os.tempDir() + "/flatdb_leak_" + uuid.v4() + ".json";
    def threw as bool init false;
    try {
        update($path, leakPath);
    } catch (e) {
        $threw = true;
        testing.assertContains($e.message, "bound to");
    }
    testing.assertTrue($threw);
    testing.assertFalse(fs.exists($path + ".elsewhere"));
    testing.assertFalse(fs.exists($path + ".lock")); # released on the error path
}

func testUpdateWithTakesTheCallerBound() {
    def path as string init os.tempDir() + "/flatdb_uw_" + uuid.v4() + ".json";
    def lk as Lock init lock($path);
    def threw as bool init false;
    try {
        update($path, incrementCount, Options{maxBytes: 0, waitMs: 1, skipDirSync: false});
    } catch (e) {
        $threw = true;
        testing.assertContains($e.message, "within 1ms");
    }
    testing.assertTrue($threw);
    unlock($lk);
    update($path, incrementCount, Options{maxBytes: 0, waitMs: 1, skipDirSync: false});
    testing.assertEqual(json.asInt(get(open($path), "/count")), 1);
    # the cap applies to the store opened under the lock
    def capped as bool init false;
    try {
        update($path, incrementCount, Options{maxBytes: 2, waitMs: 0, skipDirSync: false});
    } catch (e) {
        $capped = true;
        testing.assertEqual($e.kind, "limit");
    }
    testing.assertTrue($capped);
    testing.assertFalse(fs.exists($path + ".lock")); # released on the error path
    fs.remove($path);
}

# --- save / getOr / open ------------------------------------------------

func scratchStore(label as string) {
    return os.tempDir() + "/flatdb_" + $label + "_" + uuid.v4() + ".json";
}

func testSaveWithPrettyIndents() {
    def path as string init scratchStore("pretty");
    def opts as SaveOptions init saveDefaults();
    $opts.pretty = true;
    def db as DB init save(set(open($path), "/n", json.decode("1")), $opts);
    testing.assertTrue(strings.contains(fs.readString($path), "\n"));
    # the returned handle saves again (its version matches the indented text)
    save(set($db, "/n", json.decode("2")));
    testing.assertEqual(fs.readString($path), '{"n":2}');
    fs.remove($path);
}

func testSaveWithBackupKeepsThePreviousContent() {
    def path as string init scratchStore("bak");
    def opts as SaveOptions init saveDefaults();
    $opts.backup = true;
    # a first save has nothing to back up
    def db as DB init save(set(open($path), "/n", json.decode("1")), $opts);
    testing.assertFalse(fs.exists($path + ".bak"));
    $db = save(set($db, "/n", json.decode("2")), $opts);
    testing.assertEqual(fs.readString($path + ".bak"), '{"n":1}');
    save(set($db, "/n", json.decode("3")), $opts);
    testing.assertEqual(fs.readString($path + ".bak"), '{"n":2}');
    testing.assertEqual(fs.readString($path), '{"n":3}');
    fs.remove($path);
    fs.remove($path + ".bak");
}

# the backup takes the store's mode, not an older backup's wider one
func testBackupTakesTheStoresMode() {
    def path as string init scratchStore("bakmode");
    save(set(open($path), "/n", json.decode("1")));
    fs.chmod($path, 0o600);
    fs.writeString($path + ".bak", "old");
    fs.chmod($path + ".bak", 0o644);
    def opts as SaveOptions init saveDefaults();
    $opts.backup = true;
    save(set(open($path), "/n", json.decode("2")), $opts);
    testing.assertEqual(fs.stat($path + ".bak").mode, 0o600);
    fs.remove($path);
    fs.remove($path + ".bak");
}

# a conflicting save writes no backup either
func testConflictWritesNoBackup() {
    def path as string init scratchStore("bakconflict");
    save(set(open($path), "/n", json.decode("1")));
    def db as DB init open($path);
    fs.writeString($path, '{"n":9}');
    def opts as SaveOptions init saveDefaults();
    $opts.backup = true;
    def threw as bool init false;
    try {
        save(set($db, "/n", json.decode("2")), $opts);
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
    testing.assertFalse(fs.exists($path + ".bak"));
    fs.remove($path);
}

func testGetOrFallsBackOnlyWhenMissing() {
    def db as DB init openString('{"a":{"b":1}}');
    testing.assertEqual(json.asInt(getOr($db, "/a/b", json.decode("0"))), 1);
    testing.assertEqual(json.asInt(getOr($db, "/a/c", json.decode("7"))), 7);
    testing.assertEqual(json.asInt(getOr($db, "/x/y/z", json.decode("8"))), 8);
    def threw as bool init false;
    try {
        getOr($db, "a", json.decode("0"));
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

func testOpenWithEnforcesTheCap() {
    def path as string init scratchStore("cap");
    fs.writeString($path, '{"n":12345}');
    def capped as Options init Options{maxBytes: 11, waitMs: 0, skipDirSync: false};
    testing.assertEqual(json.asInt(get(open($path, $capped), "/n")), 12345);
    def threw as bool init false;
    try {
        open($path, Options{maxBytes: 10, waitMs: 0, skipDirSync: false});
    } catch (e) {
        $threw = true;
        # a reached cap is the generic kind "limit", not "flatdb"
        testing.assertEqual($e.kind, "limit");
        testing.assertContains($e.message, "larger than 10 bytes");
    }
    testing.assertTrue($threw);
    # the version matches open's, so the store saves normally
    save(set(
        open($path, Options{maxBytes: 100, waitMs: 0, skipDirSync: false}),
        "/m",
        json.decode("1")));
    testing.assertEqual(json.asInt(get(open($path), "/m")), 1);
    testing.assertEqual(
        length(
            open(scratchStore("capmissing"), Options{maxBytes: 1, waitMs: 0, skipDirSync: false}),
            ""),
        0);
    fs.remove($path);
}

func testOpenWithRefusesANegativeCap() {
    def threw as bool init false;
    try {
        open(scratchStore("capneg"), Options{maxBytes: -1, waitMs: 0, skipDirSync: false});
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "flatdb");
        testing.assertContains($e.message, "must be >= 0");
    }
    testing.assertTrue($threw);
}

# A set Options field the call does not use is refused, not ignored: open
# takes only maxBytes, lock only waitMs.
func testOptionsRefusesAFieldTheCallDoesNotUse() {
    def path as string init scratchStore("unused");
    testing.assertThrowsArgs(
        "open",
        [$path, Options{maxBytes: 0, waitMs: 10, skipDirSync: false}],
        "flatdb");
    testing.assertThrowsArgs(
        "open",
        [$path, Options{maxBytes: 0, waitMs: 0, skipDirSync: true}],
        "flatdb");
    testing.assertThrowsArgs(
        "lock",
        [$path, Options{maxBytes: 10, waitMs: 0, skipDirSync: false}],
        "flatdb");
    testing.assertThrowsArgs(
        "lock",
        [$path, Options{maxBytes: 0, waitMs: 0, skipDirSync: true}],
        "flatdb");
    testing.assertFalse(fs.exists($path + ".lock")); # refused before locking
    def msg as string init "";
    try {
        open($path, Options{maxBytes: 0, waitMs: 10, skipDirSync: false});
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "flatdb.open: Options.waitMs is not used here");
    # update uses all three
    update($path, incrementCount, Options{maxBytes: 100, waitMs: 10, skipDirSync: true});
    testing.assertEqual(json.asInt(get(open($path), "/count")), 1);
    fs.remove($path);
}

# The zero Options (and math.MAX_INT) is open's: no cap of the store's own.
func testOpenWithZeroOptionsIsOpen() {
    def path as string init scratchStore("capzero");
    fs.writeString($path, '{"n":12345}');
    def o as Options;
    def a as DB init open($path, $o);
    def b as DB init open($path);
    testing.assertEqual(json.asInt(get($a, "/n")), 12345);
    testing.assertEqual($a.version, $b.version);
    $o.maxBytes = math.MAX_INT;
    testing.assertEqual(json.asInt(get(open($path, $o), "/n")), 12345);
    fs.remove($path);
}

# --- the save lock ---------------------------------------------------------

# A save takes the save lock only for its final check and rename, and leaves
# neither the lock nor a staged temp file behind.
func testSaveReleasesTheSaveLock() {
    def path as string init scratchStore("savelock");
    def db as DB init save(set(open($path), "/n", json.decode("1")));
    $db = save(
        set($db, "/n", json.decode("2")),
        SaveOptions{pretty: false, backup: true, skipDirSync: false});
    testing.assertFalse(fs.exists($path + ".savelock"));
    def dir as string init os.tempDir();
    def base as string init $path[len($dir) + 1..];
    for (def name in fs.list($dir)) {
        testing.assertFalse(strings.startsWith($name, $base + ".tmp."));
        testing.assertFalse(strings.startsWith($name, $base + ".bak.tmp."));
    }
    fs.remove($path);
    fs.remove($path + ".bak");
}

# A save lock left by a save that crashed is broken after SAVE_STALE_SECONDS, so
# the next save goes through instead of failing.
func testStaleSaveLockIsBroken() {
    def path as string init scratchStore("stalesave");
    def db as DB init open($path);
    fs.writeNew($path + ".savelock", holderAged(SAVE_STALE_SECONDS + 5));
    save(set($db, "/n", json.decode("1")));
    testing.assertFalse(fs.exists($path + ".savelock"));
    testing.assertEqual(json.asInt(get(open($path), "/n")), 1);
    fs.remove($path);
}

# saveWorker opens, increments and saves `n` times, and counts the conflicts.
func saveWorker(path as string, n as int) {
    def conflicts as int init 0;
    for (def i in 0..$n) {
        try {
            def db as DB init open($path);
            def v as int init json.asInt(getOr($db, "/n", json.decode("0")));
            save(set($db, "/n", json.decode(convert.toString($v + 1))));
        } catch (e) {
            $conflicts = $conflicts + 1;
        }
    }
    return $conflicts;
}

# Plain saves racing on one store never lose an update silently: every
# increment either lands in the file or comes back as a conflict.
func testRacingSavesLoseNothingSilently() {
    def path as string init scratchStore("race");
    def tasks as list of task of int init [];
    for (def w in 0..4) {
        $tasks[] = spawn {
            return saveWorker($path, 15);
        };
    }
    def conflicts as int init 0;
    for (def t in $tasks) {
        $conflicts = $conflicts + task.wait($t);
    }
    testing.assertEqual(json.asInt(get(open($path), "/n")) + $conflicts, 60);
    fs.remove($path);
}

# --- skipDirSync -----------------------------------------------------------

# noDirSyncDir makes a scratch directory whose fsync fails as on a VirtualBox
# shared folder: mode 0300 lets files be created and renamed in it, but not the
# directory be opened to sync it. Remove it with dropDir.
func noDirSyncDir() {
    def dir as string init os.tempDir() + "/flatdb_vboxsf_" + uuid.v4();
    fs.mkdir($dir);
    fs.chmod($dir, 0o300);
    return $dir;
}

func dropDir(dir as string) {
    fs.chmod($dir, 0o700);
    fs.removeAll($dir);
    return null;
}

# syncFails reports whether a save with the default options throws on the
# directory fsync, naming fs.syncDir.
func syncFails(path as string) {
    def msg as string init "";
    try {
        save(set(open($path), "/n", json.decode("1")));
    } catch (e) {
        $msg = $e.message;
    }
    return strings.contains($msg, "fs.syncDir");
}

# By default a save syncs the directory and throws where that is refused;
# SaveOptions.skipDirSync saves there, still atomically and conflict-checked.
func testSaveWithSkipDirSync() {
    def dir as string init noDirSyncDir();
    def path as string init $dir + "/db.json";
    testing.assertTrue(syncFails($path));
    def so as SaveOptions init saveDefaults();
    testing.assertFalse($so.skipDirSync);
    $so.skipDirSync = true;
    $so.backup = true;
    def db as DB init save(set(open($path), "/n", json.decode("2")), $so);
    $db = save(set($db, "/n", json.decode("3")), $so);
    testing.assertEqual(json.asInt(get(open($path), "/n")), 3);
    testing.assertEqual(json.asInt(get(open($path + ".bak"), "/n")), 2);
    dropDir($dir);
}

# Options.skipDirSync carries to update's save.
func testUpdateWithSkipDirSync() {
    def dir as string init noDirSyncDir();
    def path as string init $dir + "/db.json";
    def o as Options;
    $o.skipDirSync = true;
    for (def k in 0..3) {
        update($path, bump, $o);
    }
    testing.assertEqual(json.asInt(get(open($path), "/n")), 3);
    dropDir($dir);
}

func bump(db as DB) {
    def n as int init 0;
    if (has($db, "/n")) {
        $n = json.asInt(get($db, "/n"));
    }
    return set($db, "/n", json.decode("{$n + 1}"));
}

# saveAs honours skipDirSync and pretty; saveAs is saveAs with the
# defaults, so it syncs.
func testSaveAsWithSkipDirSync() {
    def dir as string init noDirSyncDir();
    def db as DB init set(openString('{}'), "/n", json.decode("7"));
    def msg as string init "";
    try {
        saveAs($db, $dir + "/a.json");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertTrue(strings.contains($msg, "fs.syncDir"));
    def so as SaveOptions init saveDefaults();
    $so.skipDirSync = true;
    $so.pretty = true;
    def b as DB init saveAs($db, $dir + "/b.json", $so);
    testing.assertEqual($b.path, $dir + "/b.json");
    testing.assertTrue(strings.contains(fs.readString($dir + "/b.json"), "\n"));
    testing.assertEqual(json.asInt(get(open($dir + "/b.json"), "/n")), 7);
    dropDir($dir);
}

# saveAs refuses backup: true (a new copy has no previous version), and
# writes nothing.
func testSaveAsWithRefusesBackup() {
    def path as string init scratchStore("asbackup");
    def so as SaveOptions init saveDefaults();
    $so.backup = true;
    testing.assertThrowsArgs("saveAs", [openString('{}'), $path, $so], "flatdb");
    testing.assertFalse(fs.exists($path));
}

# --- toSql ---------------------------------------------------------------

func sqlStore(text as string) as DB {
    return openString($text);
}

func testToSqlDump() {
    def db as DB init sqlStore(
        '{"users": {"ada": {"age": 36, "admin": true, "tags": ["x"], "note": "it' + "'" +
            's C:\\new \\"}, "bob": {"age": 7, "admin": false, "score": 2}}}');
    def t as SqlTable init SqlTable{pointer: "/users", name: "users", key: "name"};
    testing.assertEqual(
        toSql($db, "mysql", [$t]),
        "-- flatdb.toSql, dialect mysql\n" +
            "SET NAMES utf8mb4;\n" +
            "SET sql_mode = CONCAT(@@sql_mode, ',ANSI_QUOTES,NO_BACKSLASH_ESCAPES');\n" +
            "BEGIN;\n" +
            "CREATE TABLE \"users\" (\n" +
            "  \"name\" VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,\n" +
            "  \"age\" BIGINT NOT NULL,\n" +
            "  \"admin\" BOOLEAN NOT NULL,\n" +
            "  \"tags\" JSON,\n" +
            "  \"note\" TEXT,\n" +
            "  \"score\" BIGINT,\n" +
            "  PRIMARY KEY (\"name\")\n" +
            ");\n" +
            "INSERT INTO \"users\" (\"name\", \"age\", \"admin\", \"tags\", \"note\"," +
            " \"score\") VALUES\n" +
            "  ('ada', 36, TRUE, '[\"x\"]', 'it''s C:\\new \\', NULL),\n" +
            "  ('bob', 7, FALSE, NULL, NULL, 2);\n" +
            "COMMIT;\n");
    def pg as string init toSql($db, "postgres", [$t]);
    testing.assertContains($pg, "SET standard_conforming_strings = on;\n");
    testing.assertContains($pg, "\"tags\" JSONB,");
    def ansi as string init toSql($db, "ansi", [$t]);
    testing.assertEqual(strings.split($ansi, "\n")[1], "BEGIN;");
    testing.assertContains($ansi, "\"tags\" TEXT,");
    testing.assertContains($ansi, "('ada', 36, TRUE, '[\"x\"]', ");
}

# A list of rows, with or without a key; a column some rows lack is nullable;
# integers with numbers make DOUBLE PRECISION; long tables split into INSERTs
# of SQL_ROWS_PER_INSERT rows.
func testToSqlListRows() {
    def db as DB init sqlStore('{"ev": [{"id": 2, "v": 1}, {"id": 1, "v": 1.5, "s": "x\"y"}]}');
    def sql as string init toSql($db, "ansi", [SqlTable{pointer: "/ev", name: "ev", key: "id"}]);
    testing.assertContains(
        $sql,
        "  \"id\" BIGINT NOT NULL,\n  \"v\" DOUBLE PRECISION NOT NULL,\n  \"s\" TEXT,\n");
    testing.assertContains($sql, "  (2, 1, NULL),\n  (1, 1.5, 'x\"y');");
    testing.assertFalse(strings.contains(
        toSql($db, "ansi", [SqlTable{pointer: "/ev", name: "ev", key: ""}]),
        "PRIMARY KEY"));
    def many as list of json.Value init [];
    for (def i in 0..SQL_ROWS_PER_INSERT + 1) {
        $many[] = json.map({"n": $i});
    }
    $db = set($db, "/many", json.list($many));
    def big as string init toSql($db, "ansi", [SqlTable{pointer: "/many", name: "m", key: "n"}]);
    testing.assertEqual(len(strings.split($big, "INSERT INTO")), 3);
    testing.assertContains($big, "  (99);\nINSERT INTO \"m\" (\"n\") VALUES\n  (100);\n");
}

func sqlError(text as string, t as SqlTable, dialect as string) as string {
    try {
        toSql(sqlStore($text), $dialect, [$t]);
    } catch (e) {
        return $e.kind + ": " + $e.message;
    }
    return "";
}

func testToSqlRefuses() {
    def long as string init strings.replicate("x", 64);
    def cases as list of list of string init [
        ['{"t": []}', "/t", "t", "", "mssql", "unknown dialect \"mssql\""],
        ['{"t": []}', "/u", "t", "", "ansi", "table \"t\": nothing at /u"],
        ['{"t": 1}', "/t", "t", "", "ansi", "must be a list or an object of rows, got int"],
        ['{"t": {"a": {}}}', "/t", "t", "", "ansi", "needs a key column"],
        ['{"t": [1]}', "/t", "t", "", "ansi", "/t/0: a row must be an object, got int"],
        ['{"t": []}', "/t", "t", "", "ansi", "no row has a field"],
        ['{"t": [{}]}', "/t", "t", "", "ansi", "no row has a field"],
        [
            '{"t": [{"a": 1}, {"a": "x"}]}',
            "/t",
            "t",
            "",
            "ansi",
            "column \"a\" mixes int, string values"
        ],
        [
            '{"t": [{"a": 1}, {"a": [1]}]}',
            "/t",
            "t",
            "",
            "ansi",
            "column \"a\" mixes int, list values"
        ],
        [
            '{"t": [{"a": 1, "A": 2}]}',
            "/t",
            "t",
            "",
            "ansi",
            "columns \"a\" and \"A\" differ only in case"
        ],
        ['{"t": [{"": 1}]}', "/t", "t", "", "ansi", "has an empty name"],
        ['{"t": [{"a ": 1}]}', "/t", "t", "", "ansi", "has a name ending in a space"],
        ['{"t": [{"' + $long + '": 1}]}', "/t", "t", "", "ansi", "has a name over 63 bytes"],
        [
            '{"t": [{"a\ud83d\ude00": 1}]}',
            "/t",
            "t",
            "",
            "mysql",
            "a column of \"t\" \"a\U0001F600\" has a character above U+FFFF"
        ],
        [
            '{"t": [{"a": 1}]}',
            "/t",
            "t\U0001F600",
            "",
            "mysql",
            "a table \"t\U0001F600\" has a character above U+FFFF"
        ],
        [
            '{"t": {"a": {"v": 1}}}',
            "/t",
            "t",
            "k\U0001F600",
            "mysql",
            "a column of \"t\" \"k\U0001F600\" has a character above U+FFFF"
        ],
        ['{"t": [{"a": 1}]}', "/t", "", "", "ansi", "a table has an empty name"],
        [
            '{"t": [{"a": "x\u0000"}]}',
            "/t",
            "t",
            "",
            "ansi",
            "/t/0/a: a string with a NUL character"
        ],
        [
            '{"t": [{"a": {"b": ["\u0000"]}}]}',
            "/t",
            "t",
            "",
            "mysql",
            "/t/0/a/b/0: a string with a NUL character"
        ],
        [
            '{"t": [{"a": {"\u0000": 1}}]}',
            "/t",
            "t",
            "",
            "postgres",
            "/t/0/a: a key with a NUL character"
        ],
        ['{"t": {"a\u0000": {"v": 1}}}', "/t", "t", "k", "ansi", "a string with a NUL character"],
        [
            '{"t": [{"a": 9223372036854775808}]}',
            "/t",
            "t",
            "",
            "ansi",
            "/t/0/a: an integer outside 64 bits"
        ],
        [
            '{"t": [{"id": 1}, {"v": 2}]}',
            "/t",
            "t",
            "id",
            "ansi",
            "the key \"id\" is missing or null"
        ],
        [
            '{"t": [{"id": 1}, {"id": null}]}',
            "/t",
            "t",
            "id",
            "ansi",
            "the key \"id\" is missing or null"
        ],
        ['{"t": [{"v": 1}]}', "/t", "t", "id", "ansi", "no row has the key field \"id\""],
        [
            '{"t": [{"id": 1}, {"id": 1}]}',
            "/t",
            "t",
            "id",
            "ansi",
            "/t/1: the key \"1\" again (first at /t/0)"
        ],
        [
            '{"t": [{"id": 1.5}]}',
            "/t",
            "t",
            "id",
            "ansi",
            "must hold only integers or only strings"
        ],
        [
            '{"t": [{"id": true}]}',
            "/t",
            "t",
            "id",
            "ansi",
            "must hold only integers or only strings"
        ],
        [
            '{"t": [{"id": "' + strings.replicate("k", 256) + '"}]}',
            "/t",
            "t",
            "id",
            "ansi",
            "a key over 255 characters"
        ],
        [
            '{"t": {"a": {"k": 1}}}',
            "/t",
            "t",
            "k",
            "ansi",
            "/t/a: the field \"k\" has the key column's name"
        ],
        ['{"t": {"a": 1}}', "/t", "t", "k", "ansi", "/t/a: a row must be an object, got int"]
    ];
    for (def c in $cases) {
        def got as string init sqlError(
            $c[0],
            SqlTable{pointer: $c[1], name: $c[2], key: $c[3]},
            $c[4]);
        testing.assertContains($got, $c[5]);
        testing.assertEqual($got[0..8], "flatdb: ");
    }
}

# MySQL keeps identifiers in utf8mb3: a name with a code point above U+FFFF is
# refused there, while the other dialects take it, and the BMP is fine on all.
func testToSqlMysqlNamesBmp() {
    def db as DB init sqlStore('{"t": [{"a\ud83d\ude00": 1, "\uffff\u00e9": 2}]}');
    def t as SqlTable init SqlTable{pointer: "/t", name: "t", key: ""};
    testing.assertContains(toSql($db, "postgres", [$t]), "  \"a\U0001F600\" BIGINT NOT NULL,\n");
    testing.assertContains(toSql($db, "ansi", [$t]), "  \"a\U0001F600\" BIGINT NOT NULL,\n");
    $db = sqlStore('{"t": [{"\uffff\u00e9": 2}]}');
    testing.assertContains(toSql($db, "mysql", [$t]), "  \"\uFFFF\u00e9\" BIGINT NOT NULL\n");
}

# MySQL's and MariaDB's default collations fold case and accents and ignore
# trailing spaces, so string keys unique byte for byte would collide there
# (ERROR 1062): for "mysql" the key column is utf8mb4_bin, and a key ending in
# a space (which that collation still pads away) is refused. Postgres and
# "ansi" keep a plain VARCHAR and take it.
func testToSqlMysqlKeyCollation() {
    def db as DB init sqlStore(
        '{"u": {"Ada": {"n": 1}, "ada": {"n": 2}, "e": {"n": 3}, "\u00e9": {"n": 4}}, ' +
            '"l": [{"id": "x", "n": 1}, {"id": "X", "n": 2}], ' +
            '"sp": [{"id": "x", "n": 1}, {"id": "x ", "n": 2}], "sk": {"x ": {"n": 1}}}');
    def u as SqlTable init SqlTable{pointer: "/u", name: "u", key: "name"};
    def l as SqlTable init SqlTable{pointer: "/l", name: "l", key: "id"};
    testing.assertContains(
        toSql($db, "mysql", [$u]),
        "  \"name\" VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,\n");
    testing.assertContains(
        toSql($db, "mysql", [$l]),
        "  \"id\" VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,\n");
    testing.assertContains(toSql($db, "postgres", [$u]), "  \"name\" VARCHAR(255) NOT NULL,\n");
    testing.assertContains(toSql($db, "ansi", [$u]), "  \"name\" VARCHAR(255) NOT NULL,\n");
    def sp as SqlTable init SqlTable{pointer: "/sp", name: "sp", key: "id"};
    testing.assertEqual(
        sqlError('{"sp": [{"id": "x", "n": 1}, {"id": "x ", "n": 2}]}', $sp, "mysql"),
        "flatdb: flatdb.toSql: /sp/1: the key \"x \" ends in a space, " +
            "which MySQL ignores in comparing keys");
    def sk as SqlTable init SqlTable{pointer: "/sk", name: "sk", key: "name"};
    testing.assertContains(
        sqlError('{"sk": {"x ": {"n": 1}}}', $sk, "mysql"),
        "/sk/x : the key \"x \" ends in a space");
    testing.assertContains(toSql($db, "postgres", [$sp]), "  ('x ', 2);");
    testing.assertContains(toSql($db, "ansi", [$sk]), "  ('x ', 1);");
}

# A string key of a list of rows is written as the string, not as its JSON.
func testToSqlListStringKey() {
    def db as DB init sqlStore('{"l": [{"id": "x", "n": 1}, {"id": "it' + "'" + 's", "n": 2}]}');
    def l as SqlTable init SqlTable{pointer: "/l", name: "l", key: "id"};
    for (def d in ["mysql", "postgres", "ansi"]) {
        testing.assertContains(toSql($db, $d, [$l]), "VALUES\n  ('x', 1),\n  ('it''s', 2);");
    }
}

func toSqlTableTwice() {
    def t as SqlTable init SqlTable{pointer: "/t", name: "t", key: ""};
    def u as SqlTable init SqlTable{pointer: "/t", name: "T", key: ""};
    toSql(sqlStore('{"t": [{"a": 1}]}'), "ansi", [$t, $u]);
}
func testToSqlTableTwice() {
    testing.assertThrows("toSqlTableTwice", "flatdb");
}

# Names are quoted identifiers: an embedded quote is doubled, so a key cannot
# end the name early.
func testToSqlQuotesNames() {
    def sql as string init toSql(
        sqlStore('{"t": [{"a\"b": 1}]}'),
        "ansi",
        [SqlTable{pointer: "/t", name: "x\"; DROP TABLE y; --", key: ""}]);
    testing.assertContains(
        $sql,
        "CREATE TABLE \"x\"\"; DROP TABLE y; --\" (\n  \"a\"\"b\" BIGINT NOT NULL\n);");
}

# A failed write is kind "flatdb", as documented, not the "runtime" of the
# underlying fs call.
func saveAsMissingDir() {
    saveAs(openString('{}'), "/no/such/flatdb/dir/x.json");
}
func saveMissingDir() {
    save(DB{path: "/no/such/flatdb/dir/y.json", data: json.map(), version: ""});
}
func testWriteFailureIsFlatdb() {
    testing.assertThrows("saveAsMissingDir", "flatdb");
    testing.assertThrows("saveMissingDir", "flatdb");
}

# Invalid UTF-8 is kind "fs" whether or not a size cap bounds the read.
func openBadUtf8Capped() {
    def o as Options;
    $o.maxBytes = 100;
    open(os.tempDir() + "/flatdb_badutf8_overlay.json", $o);
}
func openBadUtf8Whole() {
    open(os.tempDir() + "/flatdb_badutf8_overlay.json");
}
func testInvalidUtf8KindIndependentOfCap() {
    def p as string init os.tempDir() + "/flatdb_badutf8_overlay.json";
    def b as bytes init encoding.encode("utf-8", "\{\"a\": \"x\"\}");
    $b[7] = 255;
    def f as fs.File init fs.open($p, "write");
    fs.writeBytes($f, $b);
    fs.close($f);
    testing.assertThrows("openBadUtf8Capped", "fs");
    testing.assertThrows("openBadUtf8Whole", "fs");
    fs.remove($p);
}

# Only JSON whitespace counts as an empty store: a text of U+00A0 is not JSON.
func openNbsp() {
    openString("  ");
}
func testNonJsonWhitespaceIsNotEmpty() {
    testing.assertThrows("openNbsp", "json");
    testing.assertEqual(length(openString(" \t\r\n"), ""), 0);
}

# toSqlCols times a dump of one row of n columns, in milliseconds.
func toSqlCols(n as int) as int {
    def parts as list of string init [];
    for (def i in 0..$n) {
        $parts[] = "\"c{$i}\": {$i}";
    }
    def db as DB init openString("\{\"t\": [\{" + strings.join($parts, ",") + "\}]\}");
    def t0 as time.Time init time.now();
    toSql($db, "ansi", [SqlTable{pointer: "/t", name: "t", key: ""}]);
    return time.milliseconds(time.sub(time.now(), $t0));
}

# The column case-collision check is one lookup per column: ten times the
# columns cost about ten times the time, not a hundred.
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testToSqlManyColumnsLinear() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init toSqlCols(500);
        def big as int init toSqlCols(5000);
        if ($big < 40 * ($small + 5)) {
            break;
        }
        $tries[] = "500 in {$small} ms, 5000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# Options / SaveOptions made without fields are the omitted argument.
func testOptionsWithoutFields() {
    def path as string init scratchStore("emptyoptions");
    def o as Options;
    def so as SaveOptions;
    testing.assertEqual($so, saveDefaults());
    def db as DB init save(set(open($path, $o), "/n", json.decode("1")), $so);
    testing.assertEqual(fs.readString($path), '{"n":1}');
    $db = save(set($db, "/n", json.decode("2")), $so);
    testing.assertEqual(fs.readString($path), '{"n":2}');
    def copy as string init scratchStore("emptyoptionscopy");
    saveAs($db, $copy, $so);
    testing.assertEqual(fs.readString($copy), '{"n":2}');
    unlock(lock($path, $o));
    update($path, incrementCount, $o);
    update($path, incrementCount, $o);
    testing.assertEqual(json.asInt(get(open($path, $o), "/count")), 2);
    fs.remove($path);
    fs.remove($copy);
}

# A store opened through a symbolic link (relative, a chain, or dangling at the
# first save) writes the file the link leads to and keeps the link; the lock is
# named after that file, so the link and the file's own name exclude each other.
func testSaveWritesThroughASymlink() {
    def real as string init lockScratch();
    def link as string init lockScratch();
    def chain as string init lockScratch();
    fs.symlink(path.base($real), $link);
    fs.symlink($link, $chain);
    def db as DB init save(set(open($chain), "/n", json.decode("1"))); # the link dangles
    testing.assertEqual(fs.readString($real), '{"n":1}');
    $db = save(
        set($db, "/n", json.decode("2")),
        SaveOptions{pretty: false, backup: true, skipDirSync: false});
    testing.assertEqual(fs.readString($real), '{"n":2}');
    testing.assertEqual(fs.readString($real + ".bak"), '{"n":1}');
    saveAs($db, $link);
    update($link, func(d as DB) as DB {
        return set($d, "/n", json.decode("3"));
    });
    testing.assertEqual(fs.readString($real), '{"n":3}');
    testing.assertEqual(fs.readlink($link), path.base($real));
    testing.assertEqual(fs.readlink($chain), $link);
    def held as Lock init lock($link);
    testing.assertThrowsArgs(
        "lock",
        [$real, Options{waitMs: 1, maxBytes: 0, skipDirSync: false}],
        "flatdb");
    unlock($held);
    for (def p in [$chain, $link, $real, $real + ".bak"]) {
        fs.remove($p);
    }
}

# A symbolic link that leads back to itself is refused.
func testASymlinkLoopIsRefused() {
    def link as string init lockScratch();
    fs.symlink(path.base($link), $link);
    testing.assertThrowsArgs("lock", [$link], "flatdb");
    fs.remove($link);
}

# unlock of a lock no longer held never moves the current holder's lock file: a
# put-back would be a new file, and a waiter could take the lock in the gap. The
# holder's file is a symbolic link here, which a put-back would not restore.
func testUnlockLeavesAnothersLockInPlace() {
    def path as string init lockScratch();
    def old as Lock init lock($path);
    unlock($old);
    fs.writeString($path + ".holder", holderAged(0));
    fs.symlink($path + ".holder", $old.path);
    unlock($old);
    testing.assertEqual(fs.readlink($old.path), $path + ".holder");
    fs.remove($old.path);
    fs.remove($path + ".holder");
}

# A save that lost its lock to another writer does not replace what that one
# wrote.
func publishLost(held as Lock, file as string, tmp as string) {
    publish($held, $file, $tmp, "");
}
func testALostSaveLockIsNoticed() {
    def path as string init lockScratch();
    defer fs.remove($path);
    fs.writeString($path, '{"by":"other"}');
    def tmp as string init stageAtomic($path, '{"by":"me"}', 0o600);
    def held as Lock init Lock{path: $path + ".savelock", holder: holderAged(20)};
    # taken over by another writer, or broken and released again
    fs.writeNew($held.path, holderAged(0));
    testing.assertThrowsArgs("publishLost", [$held, $path, $tmp], "flatdb");
    fs.remove($held.path);
    testing.assertThrowsArgs("publishLost", [$held, $path, $tmp], "flatdb");
    testing.assertEqual(fs.readString($path), '{"by":"other"}');
    fs.writeNew($held.path, $held.holder);
    publish($held, $path, $tmp, "");
    testing.assertEqual(fs.readString($path), '{"by":"me"}');
    fs.remove($held.path);
}
