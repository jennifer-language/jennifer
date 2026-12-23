# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: sql

/**
 * A version-tracked schema-migration runner over the [`sql`](../libraries/sql.md)
 * library. It applies ordered, reversible DDL migrations and records what ran in
 * a `schema_migrations` tracking table, so each migration runs **exactly once**
 * and can be rolled back.
 *
 * It is deliberately **decoupled from the [`orm`](orm.md) mapper**: a migration's
 * `up` / `down` are plain `list of string` DDL statements, so you build them with
 * `orm`'s DDL helpers (`orm.createTable` / `orm.dropTable` / `orm.addColumn` /
 * ...) **or** hand-written SQL - the runner never touches a `Schema` or a
 * `Query`. That keeps it usable for any `sql` program, ORM or not.
 *
 * The runner owns transaction control: each migration's `up` (or `down`)
 * statements, its `run` and its tracking-table write run inside **one** `sql`
 * transaction. On PostgreSQL (transactional DDL) a failure rolls the whole step
 * back. On MySQL / MariaDB every DDL statement commits implicitly, and what
 * precedes it with it; the runner keeps autocommit off for the step, so a
 * failure rolls back everything after the last DDL statement that ran (later
 * statements, the `run` writes, the tracking row) and keeps that DDL, the step
 * unrecorded: keep one DDL statement per migration there. It takes a raw
 * `sql.Connection` (not an `orm.Session`) for that reason.
 *
 * `migrate` and `rollbackMigrations` hold a database-wide advisory lock for the
 * whole run (`pg_try_advisory_xact_lock` / `GET_LOCK`), so two instances
 * starting at once apply each migration once; a run that cannot get the lock
 * within 60 seconds throws kind `timeout`.
 *
 * Migrations are ordered by `version` **lexically**, so zero-pad numeric
 * versions (`"001"`, `"002"`, ...) or use a sortable timestamp
 * (`"20260101120000"`). The tracking table (`version VARCHAR(255) PRIMARY KEY,
 * description TEXT, checksum VARCHAR(64)`) is accepted verbatim by both MySQL
 * and PostgreSQL.
 *
 * Each applied migration's checksum (SHA-256 of its `up`) is recorded, and the
 * list a run is given must match what was applied: `migrate` and
 * `rollbackMigrations` throw kind `sqlmigrate`, naming the version, before
 * running anything when an applied migration's `up` changed or an applied
 * version is missing from the list. A table from an older `sqlmigrate`
 * gets the `checksum` column on the first run, and its applied versions take
 * the checksum of the `up` they have in that run's list.
 *
 * A migration's optional `run` gets the transaction after its `up`, for a
 * data step (backfilling a new column, say) under the same lock; a `run` that
 * throws rolls the migration back (on MySQL / MariaDB all but the DDL).
 *
 * Needs `sql`, so the default `jennifer` binary.
 * @module sqlmigrate
 * @note Versions sort lexically (zero-pad). An applied migration whose `up`
 *   changed, or one missing from the list, throws before anything runs. On
 *   MySQL keep one DDL statement per migration.
 * @example
 * use sql;
 * import "sqlmigrate.j" as mig;
 * def conn as sql.Connection init sql.open("postgres", "postgres://app:secret@localhost/app");
 * def m1 as mig.Migration init mig.Migration{
 *     version: "001",
 *     description: "create users",
 *     up: ["CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)"],
 *     down: ["DROP TABLE users"]
 * };
 * def applied as int init mig.migrate($conn, [$m1]);   # 1 the first run, 0 after
 */
use encoding;
use sql;
use maps;
use strings;
use regex;
use lists;
use time;
use hash;

# The tracking table: dialect-agnostic (VARCHAR PK + TEXT are accepted by both
# MySQL and PostgreSQL), so the runner never needs a dialect.
def const TABLE as string init "schema_migrations";

# The migration lock is polled (a non-blocking try every LOCK_POLL_MS) so a wait
# never runs into the sql query timeout; LOCK_TRIES * LOCK_POLL_MS is the 60 s
# limit before a run gives up with kind "timeout".
def const LOCK_POLL_MS as int init 100;
def const LOCK_TRIES as int init 600;

# The tracking table's checksum column: a SHA-256 in hex.
def const CHECKSUM_LEN as int init 64;

# The lock keys: per database, so runs against different databases on one
# server never wait for each other. MySQL lock names are capped at 64
# characters, hence the SHA1.
def const PG_LOCK_KEY as string init "hashtext(current_database() || '.sqlmigrate')";
def const MYSQL_LOCK_NAME as string init "SHA1(CONCAT('sqlmigrate.', COALESCE(DATABASE(), '')))";

/**
 * One schema migration: an ordered `up` and reverse `down` list of DDL
 * statements (build them with `orm`'s DDL helpers or hand-written SQL),
 * identified by `version`. Runs are ordered by `version` **lexically**, so
 * zero-pad numeric versions (`"001"`, `"002"`, ...) or use a sortable timestamp.
 * @field version {string} the ordering key ([A-Za-z0-9._-])
 * @field description {string} a human-readable label (recorded in the tracking table)
 * @field up {list of string} the forward DDL statements
 * @field down {list of string} the reverse DDL statements
 * @field run {func(sql.Tx)} a data step run after `up` in the same
 *   transaction, under the migration lock; a throw rolls the migration back
 *   (on MySQL / MariaDB all but its DDL). Left out or null, there is none
 */
export def struct Migration {
    version as string,
    description as string,
    up as list of string,
    down as list of string,
    run as func(sql.Tx) init null
};

/**
 * The applied / pending state of one migration, from `sqlmigrate.migrationStatus`.
 * @field version {string} the migration version
 * @field description {string} its description
 * @field applied {bool} whether it has been applied
 */
export def struct MigrationStatus {
    version as string,
    description as string,
    applied as bool
};

func fail(message as string) {
    throw Error{kind: "sqlmigrate", message: "sqlmigrate: " + $message};
}

# validVersion allowlists a migration version ([A-Za-z0-9._-], 1 to 255
# characters); the version is interpolated into the tracking-table SQL, so it
# must be a safe token, and it must fit the table's VARCHAR(255) column: a longer
# one would fail only at the tracking INSERT, after `up` ran (MySQL keeps DDL
# even when the transaction rolls back). One RE2 match does the whole check.
func validVersion(s as string) as bool {
    return regex.matches('^[A-Za-z0-9._-]{1,255}$', $s);
}

# escapeLiteral renders s as the body of a single-quoted SQL literal (each `'`
# doubled). A backslash or control character is rejected, so the description can
# never break out of its quotes in either dialect (MySQL backslash-escapes,
# Postgres does not).
func escapeLiteral(s as string) {
    def raw as bytes init encoding.encode("utf-8", $s);
    for (def i in 0..len($raw)) {
        if ($raw[$i] == 92) {
            fail("a migration description may not contain a backslash");
        }
        if ($raw[$i] < 32) {
            fail("a migration description may not contain a control character");
        }
    }
    return strings.replace($s, "'", "''");
}

# checkSteps refuses a negative rollback count before anything runs.
func checkSteps(steps as int) {
    if ($steps < 0) {
        fail("rollback steps must be >= 0, got: {$steps}");
    }
}

# versionKey extracts a migration's sort key for `lists.sortBy`.
func versionKey(m as Migration) {
    return $m.version;
}

# sortMigrations checks every version, then returns the migrations ordered by
# version ascending (lexical, so "10" sorts after "9" - zero-pad numeric
# versions). Checking the whole list first means a bad or duplicate version
# fails before any migration runs, not halfway through.
func sortMigrations(migrations as list of Migration) {
    def seen as map of string to bool init {};
    for (def m in $migrations) {
        if (not validVersion($m.version)) {
            fail("migration version must be 1 to 255 of [A-Za-z0-9._-], got: " + $m.version);
        }
        if (maps.has($seen, $m.version)) {
            fail("duplicate migration version: " + $m.version);
        }
        $seen[$m.version] = true;
        escapeLiteral($m.description);
    }
    return lists.sortBy($migrations, versionKey);
}

# checksum is the hex SHA-256 of a migration's `up`: each statement as its
# UTF-8 byte length, ":" and the statement, so no two lists of statements
# share an input (["a;", "b"] and ["a", ";b"] differ).
func checksum(m as Migration) as string {
    def text as string init "";
    for (def stmt in $m.up) {
        def n as int init encoding.lenBytes($stmt);
        $text = $text + "{$n}:" + $stmt;
    }
    return encoding.toText("hex", hash.compute("sha256", encoding.encode("utf-8", $text)));
}

# isPostgres tells the two supported servers apart (version() exists in both;
# only PostgreSQL's starts with "PostgreSQL").
func isPostgres(conn as sql.Connection) {
    def noParams as list of string init [];
    def rows as sql.Rows init sql.query($conn, "SELECT version() AS v", $noParams);
    defer sql.closeRows($rows);
    sql.next($rows);
    return strings.startsWith(sql.asString($rows, "v"), "PostgreSQL");
}

# tryLock makes one non-blocking attempt at the migration lock on lock's
# connection and reports whether it got it.
func tryLock(lock as sql.Tx, postgres as bool) {
    def noParams as list of string init [];
    def stmt as string init "SELECT GET_LOCK(" + MYSQL_LOCK_NAME + ", 0) AS got";
    if ($postgres) {
        $stmt = "SELECT CASE WHEN pg_try_advisory_xact_lock(" + PG_LOCK_KEY +
            ") THEN 1 ELSE 0 END AS got";
    }
    def rows as sql.Rows init sql.query($lock, $stmt, $noParams);
    defer sql.closeRows($rows);
    if (not sql.next($rows) or sql.isNull($rows, "got")) {
        fail("could not take the migration lock");
    }
    return sql.asInt($rows, "got") == 1;
}

# acquireLock takes the migration lock and returns the transaction that pins
# its connection (the pool would otherwise hand later statements to another
# session). Postgres releases the transaction-level lock at rollback; MySQL's
# GET_LOCK outlives transactions, so releaseLock frees it explicitly. Waits up
# to LOCK_TRIES polls, then throws kind "timeout".
func acquireLock(conn as sql.Connection, postgres as bool) {
    def lock as sql.Tx init sql.begin($conn);
    errdefer sql.rollback($lock);
    for (def i in 0..LOCK_TRIES) {
        if (tryLock($lock, $postgres)) {
            return $lock;
        }
        time.sleep(time.fromMilliseconds(LOCK_POLL_MS));
    }
    throw Error{
        kind: "timeout",
        message: "sqlmigrate: another migration run held the lock for over 60 seconds"
    };
}

# releaseLock frees the migration lock and the connection pinned for it.
func releaseLock(lock as sql.Tx, postgres as bool) {
    defer sql.rollback($lock);
    if (not $postgres) {
        def noParams as list of string init [];
        sql.exec($lock, "DO RELEASE_LOCK(" + MYSQL_LOCK_NAME + ")", $noParams);
    }
}

# ensureTable creates the tracking table if absent.
func ensureTable(conn as sql.Connection) {
    def noParams as list of string init [];
    sql.exec(
        $conn,
        "CREATE TABLE IF NOT EXISTS " + TABLE +
            " (version VARCHAR(255) PRIMARY KEY, description TEXT, checksum VARCHAR(" +
            "{CHECKSUM_LEN}))",
        $noParams);
}

# ensureChecksumColumn adds the checksum column to a tracking table an older
# sqlmigrate created without it. Run under the migration lock, so two runs
# never both add it. The table is the one an unqualified name resolves to: in
# the current schema (PostgreSQL) or database (MySQL).
func ensureChecksumColumn(conn as sql.Connection, postgres as bool) {
    def noParams as list of string init [];
    def owner as string init "DATABASE()";
    if ($postgres) {
        $owner = "current_schema()";
    }
    def rows as sql.Rows init sql.query(
        $conn,
        "SELECT COUNT(*) AS n FROM information_schema.columns WHERE table_schema = " + $owner +
            " AND table_name = '" + TABLE + "' AND column_name = 'checksum'",
        $noParams);
    defer sql.closeRows($rows);
    if (not sql.next($rows)) {
        fail("could not read the columns of " + TABLE);
    }
    if (sql.asInt($rows, "n") > 0) {
        return;
    }
    sql.exec(
        $conn,
        "ALTER TABLE " + TABLE + " ADD COLUMN checksum VARCHAR({CHECKSUM_LEN})",
        $noParams);
}

# appliedVersions reads the set of already-applied versions (value is a marker).
func appliedVersions(conn as sql.Connection) {
    def out as map of string to string init {};
    def noParams as list of string init [];
    def rows as sql.Rows init sql.query($conn, "SELECT version FROM " + TABLE, $noParams);
    defer sql.closeRows($rows);
    repeat {
        if (not sql.next($rows)) {
            break;
        }
        $out[sql.asString($rows, "version")] = "1";
    } until (false);
    return $out;
}

# appliedChecksums reads every applied version with its recorded checksum (""
# for a row an older sqlmigrate wrote, which has none).
func appliedChecksums(conn as sql.Connection) {
    def out as map of string to string init {};
    def noParams as list of string init [];
    def rows as sql.Rows init sql.query($conn, "SELECT version, checksum FROM " + TABLE, $noParams);
    defer sql.closeRows($rows);
    repeat {
        if (not sql.next($rows)) {
            break;
        }
        def sum as string init "";
        if (not sql.isNull($rows, "checksum")) {
            $sum = sql.asString($rows, "checksum");
        }
        $out[sql.asString($rows, "version")] = $sum;
    } until (false);
    return $out;
}

# verifyApplied checks what the tracking table records against the migration
# list before anything runs: every applied version must be in the list, with
# the checksum of its `up`. It then records the checksum of each applied row
# that has none (written by an older sqlmigrate), so the next run checks it.
# Returns the applied versions.
func verifyApplied(conn as sql.Connection, postgres as bool, sorted as list of Migration) {
    ensureTable($conn);
    ensureChecksumColumn($conn, $postgres);
    def applied as map of string to string init appliedChecksums($conn);
    def byVersion as map of string to Migration init {};
    for (def m in $sorted) {
        $byVersion[$m.version] = $m;
    }
    def unrecorded as list of Migration init [];
    for (def version in lists.sort(maps.keys($applied))) {
        if (not maps.has($byVersion, $version)) {
            fail("applied migration " + $version + " is not in the migration list");
        }
        def m as Migration init $byVersion[$version];
        def recorded as string init $applied[$version];
        if ($recorded == "") {
            $unrecorded[] = $m;
        } elseif ($recorded != checksum($m)) {
            fail("migration " + $version + " changed after it was applied (its up has another " +
                "checksum)");
        }
    }
    def noParams as list of string init [];
    for (def m in $unrecorded) {
        sql.exec(
            $conn,
            "UPDATE " + TABLE + " SET checksum = '" + checksum($m) + "' WHERE version = '" +
                $m.version + "' AND checksum IS NULL",
            $noParams);
    }
    return $applied;
}

# applyMigration runs one migration's `up` statements, then its `run`, and
# records it with its checksum, all inside a single transaction (rolled back
# on any error). On MySQL the transaction runs with autocommit off (holdTx),
# so the statements after an implicitly committing DDL statement still form
# one transaction instead of committing one by one.
func applyMigration(conn as sql.Connection, m as Migration, postgres as bool) {
    def noParams as list of string init [];
    def tx as sql.Tx init sql.begin($conn);
    errdefer abortTx($tx, $postgres);
    holdTx($tx, $postgres);
    for (def stmt in $m.up) {
        sql.exec($tx, $stmt, $noParams);
    }
    if ($m.run != null) {
        def step as func(sql.Tx) init $m.run;
        $step($tx);
    }
    sql.exec(
        $tx,
        "INSERT INTO " + TABLE + " (version, description, checksum) VALUES ('" + $m.version +
            "', '" + escapeLiteral($m.description) + "', '" + checksum($m) + "')",
        $noParams);
    commitTx($tx, $postgres);
}

# rollbackOne runs one migration's `down` statements and un-records it, in a
# single transaction (on MySQL as applyMigration does).
func rollbackOne(conn as sql.Connection, m as Migration, postgres as bool) {
    def noParams as list of string init [];
    def tx as sql.Tx init sql.begin($conn);
    errdefer abortTx($tx, $postgres);
    holdTx($tx, $postgres);
    for (def stmt in $m.down) {
        sql.exec($tx, $stmt, $noParams);
    }
    sql.exec($tx, "DELETE FROM " + TABLE + " WHERE version = '" + $m.version + "'", $noParams);
    commitTx($tx, $postgres);
}

# holdTx turns autocommit off on a MySQL transaction's connection. A DDL
# statement commits implicitly there; with autocommit on (the session default)
# every statement after it would then commit on its own, so a failing `run`
# would keep its writes. With autocommit off the server opens a new
# transaction after the DDL, which the step's commit or rollback ends.
# PostgreSQL's DDL is transactional and needs nothing.
func holdTx(tx as sql.Tx, postgres as bool) {
    if (not $postgres) {
        def noParams as list of string init [];
        sql.exec($tx, "SET autocommit = 0", $noParams);
    }
}

# commitTx commits a step's transaction. On MySQL, turning autocommit back on
# commits the open transaction (the one after the last DDL statement) and
# leaves the pooled connection in its default state.
func commitTx(tx as sql.Tx, postgres as bool) {
    if (not $postgres) {
        def noParams as list of string init [];
        sql.exec($tx, "SET autocommit = 1", $noParams);
    }
    sql.commit($tx);
}

# abortTx rolls a failed step back. On MySQL the rollback goes first, then
# autocommit back on (which would otherwise commit what the rollback undoes);
# an error there is the connection's, and the step's own error is the one
# passed on.
func abortTx(tx as sql.Tx, postgres as bool) {
    if (not $postgres) {
        def noParams as list of string init [];
        try {
            sql.exec($tx, "ROLLBACK", $noParams);
            sql.exec($tx, "SET autocommit = 1", $noParams);
        } catch (e) { # lint-disable: L103
            # the connection failed; the step's own error is the one passed on
        }
    }
    sql.rollback($tx);
}

/**
 * Apply every pending migration in `version` order, each inside its own
 * transaction, recording it and the checksum of its `up` in the
 * `schema_migrations` tracking table (created if absent). A migration's `run`
 * follows its `up` in that transaction. Idempotent: already-applied versions
 * are skipped. Throws kind `sqlmigrate` before running anything when an
 * applied migration's `up` changed or an applied version is not in
 * `migrations`. Holds the migration lock for the whole run, so concurrent runs
 * apply each migration once; throws kind `timeout` when another run holds it
 * for over 60 seconds.
 * @param conn {sql.Connection} the open connection
 * @param migrations {list of Migration} the full migration set (any order)
 * @return {int} the number of migrations applied this run
 */
export func migrate(conn as sql.Connection, migrations as list of Migration) as int {
    def sorted as list of Migration init sortMigrations($migrations);
    def postgres as bool init isPostgres($conn);
    def lock as sql.Tx init acquireLock($conn, $postgres);
    defer releaseLock($lock, $postgres);
    def applied as map of string to string init verifyApplied($conn, $postgres, $sorted);
    def count as int init 0;
    for (def m in $sorted) {
        if (maps.has($applied, $m.version)) {
            continue;
        }
        applyMigration($conn, $m, $postgres);
        $count = $count + 1;
    }
    return $count;
}

/**
 * Roll back the `steps` most-recently-applied migrations (by version order),
 * running each one's `down` statements newest-first inside its own transaction
 * and removing its tracking-table row. Holds the migration lock and refuses a
 * changed or unknown applied migration like `migrate`.
 * @param conn {sql.Connection} the open connection
 * @param migrations {list of Migration} the full migration set
 * @param steps {int} how many applied migrations to reverse (>= 0; a negative count throws
 *   `"sqlmigrate"`)
 * @return {int} the number of migrations rolled back
 */
export func rollbackMigrations(
    conn as sql.Connection,
    migrations as list of Migration,
    steps as int) as int {
    checkSteps($steps);
    def sorted as list of Migration init sortMigrations($migrations);
    def postgres as bool init isPostgres($conn);
    def lock as sql.Tx init acquireLock($conn, $postgres);
    defer releaseLock($lock, $postgres);
    def applied as map of string to string init verifyApplied($conn, $postgres, $sorted);
    def count as int init 0;
    for (def i as int init len($sorted) - 1; $i >= 0; $i = $i - 1) {
        if ($count >= $steps) {
            break;
        }
        def m as Migration init $sorted[$i];
        if (maps.has($applied, $m.version)) {
            rollbackOne($conn, $m, $postgres);
            $count = $count + 1;
        }
    }
    return $count;
}

/**
 * The applied / pending state of every migration, in `version` order.
 * @param conn {sql.Connection} the open connection
 * @param migrations {list of Migration} the full migration set
 * @return {list of MigrationStatus} one entry per migration, in version order
 */
export func migrationStatus(
    conn as sql.Connection,
    migrations as list of Migration) as list of MigrationStatus {
    ensureTable($conn);
    def applied as map of string to string init appliedVersions($conn);
    def sorted as list of Migration init sortMigrations($migrations);
    def out as list of MigrationStatus init [];
    for (def m in $sorted) {
        $out[] = MigrationStatus{
            version: $m.version,
            description: $m.description,
            applied: maps.has($applied, $m.version)
        };
    }
    return $out;
}
