// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestSqlmigrateRunner drives the sqlmigrate module's live runner against a real
// database. Like TestOrmCRUD it is DB-service-gated: it runs only when
// ORM_TEST_DRIVER (`postgres` / `mysql`) and ORM_TEST_DSN are set (the same
// throwaway database), and skips otherwise, so CI without a database still
// passes (the pure helpers are covered by modules/sqlmigrate_test.j). To run it:
//
//	ORM_TEST_DRIVER=postgres \
//	ORM_TEST_DSN='postgres://user:pass@localhost:5432/test?sslmode=disable' \
//	go test ./cmd/jennifer/ -run TestSqlmigrateRunner
func TestSqlmigrateRunner(t *testing.T) {
	driver := os.Getenv("ORM_TEST_DRIVER")
	dsn := os.Getenv("ORM_TEST_DSN")
	if driver == "" || dsn == "" {
		t.Skip("set ORM_TEST_DRIVER and ORM_TEST_DSN to run the sqlmigrate integration test")
	}

	migMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "sqlmigrate.j"))
	if err != nil {
		t.Fatal(err)
	}
	prog := fmt.Sprintf(`use testing;
use sql;
import %q as mig;

def conn as sql.Connection init sql.open(%q, %q);
defer sql.close($conn);

# Fresh slate (drop first so the test is repeatable).
sql.exec($conn, "DROP TABLE IF EXISTS mig_widgets");
sql.exec($conn, "DROP TABLE IF EXISTS schema_migrations");

def m1 as mig.Migration init mig.Migration{
    version: "001",
    description: "create widgets",
    up: ["CREATE TABLE mig_widgets (id INTEGER PRIMARY KEY, name TEXT)"],
    down: ["DROP TABLE mig_widgets"]
};
def m2 as mig.Migration init mig.Migration{
    version: "002",
    description: "add color",
    up: ["ALTER TABLE mig_widgets ADD COLUMN color TEXT"],
    down: ["ALTER TABLE mig_widgets DROP COLUMN color"]
};

# Unsorted input is applied in version order; the second run is idempotent.
testing.assertEqual(mig.migrate($conn, [$m2, $m1]), 2);
testing.assertEqual(mig.migrate($conn, [$m1, $m2]), 0);

# Both show applied, in version order.
def st as list of mig.MigrationStatus init mig.migrationStatus($conn, [$m1, $m2]);
testing.assertEqual(len($st), 2);
testing.assertEqual($st[0].version, "001");
testing.assertEqual($st[0].applied, true);
testing.assertEqual($st[1].applied, true);

# The 002 up added the color column, so an insert using it succeeds.
sql.exec($conn, "INSERT INTO mig_widgets (id, name, color) VALUES (1, 'a', 'red')");
def rows as sql.Rows init sql.query($conn, "SELECT color FROM mig_widgets WHERE id = 1");
testing.assertEqual(sql.next($rows), true);
testing.assertEqual(sql.asString($rows, "color"), "red");
sql.closeRows($rows);

# Roll back one step (002) -> only 001 remains applied.
testing.assertEqual(mig.rollbackMigrations($conn, [$m1, $m2], 1), 1);
def st2 as list of mig.MigrationStatus init mig.migrationStatus($conn, [$m1, $m2]);
testing.assertEqual($st2[0].applied, true);
testing.assertEqual($st2[1].applied, false);

# Re-apply the one pending migration, then roll everything back.
testing.assertEqual(mig.migrate($conn, [$m1, $m2]), 1);
testing.assertEqual(mig.rollbackMigrations($conn, [$m1, $m2], 2), 2);
testing.assertEqual(mig.migrationStatus($conn, [$m1, $m2])[0].applied, false);

sql.exec($conn, "DROP TABLE IF EXISTS mig_widgets");
sql.exec($conn, "DROP TABLE IF EXISTS schema_migrations");`, migMod, driver, dsn)

	dir := t.TempDir()
	progPath := filepath.Join(dir, "mig.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("sqlmigrate program failed with code %d", code)
	}
}

// TestSqlmigrateConcurrentRuns starts two migrate runs at once on separate
// connections. The migration lock makes the second wait and then skip the
// already-applied step; without it both create the table and one fails. Gated
// like TestSqlmigrateRunner.
func TestSqlmigrateConcurrentRuns(t *testing.T) {
	driver := os.Getenv("ORM_TEST_DRIVER")
	dsn := os.Getenv("ORM_TEST_DSN")
	if driver == "" || dsn == "" {
		t.Skip("set ORM_TEST_DRIVER and ORM_TEST_DSN to run the sqlmigrate integration test")
	}
	// A slow step widens the race window.
	pause := "DO SLEEP(1)"
	if driver == "postgres" {
		pause = "SELECT pg_sleep(1)"
	}

	migMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "sqlmigrate.j"))
	if err != nil {
		t.Fatal(err)
	}
	prog := fmt.Sprintf(`use testing;
use sql;
use task;
import %q as mig;

def driver as string init %q;
def dsn as string init %q;
def conn as sql.Connection init sql.open($driver, $dsn);
defer sql.close($conn);
sql.exec($conn, "DROP TABLE IF EXISTS mig_race");
sql.exec($conn, "DROP TABLE IF EXISTS schema_migrations");

func runOnce(driver as string, dsn as string) {
    def c as sql.Connection init sql.open($driver, $dsn);
    defer sql.close($c);
    def m as mig.Migration init mig.Migration{
        version: "001",
        description: "race",
        up: ["CREATE TABLE mig_race (id INTEGER)", %q],
        down: ["DROP TABLE mig_race"]
    };
    return mig.migrate($c, [$m]);
}

def a as task of int init spawn { return runOnce($driver, $dsn); };
def b as task of int init spawn { return runOnce($driver, $dsn); };
testing.assertEqual(task.wait($a) + task.wait($b), 1);

sql.exec($conn, "DROP TABLE IF EXISTS mig_race");
sql.exec($conn, "DROP TABLE IF EXISTS schema_migrations");`, migMod, driver, dsn, pause)

	dir := t.TempDir()
	progPath := filepath.Join(dir, "race.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("concurrent sqlmigrate program failed with code %d", code)
	}
}

// sqlmigrateLive returns the driver, the DSN and the module's absolute path,
// skipping the test unless ORM_TEST_DRIVER and ORM_TEST_DSN are set.
func sqlmigrateLive(t *testing.T) (string, string, string) {
	t.Helper()
	driver := os.Getenv("ORM_TEST_DRIVER")
	dsn := os.Getenv("ORM_TEST_DSN")
	if driver == "" || dsn == "" {
		t.Skip("set ORM_TEST_DRIVER and ORM_TEST_DSN to run the sqlmigrate integration test")
	}
	migMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "sqlmigrate.j"))
	if err != nil {
		t.Fatal(err)
	}
	return driver, dsn, migMod
}

// runSqlmigrateProg writes prog to a temporary file and runs it, failing the
// test unless every assertion in it passes.
func runSqlmigrateProg(t *testing.T, prog string) {
	t.Helper()
	progPath := filepath.Join(t.TempDir(), "mig.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("sqlmigrate program failed with code %d", code)
	}
}

// sqlmigrateCatch is a Jennifer helper the programs below share: it runs
// migrate or rollbackMigrations and returns "kind: message" of what it threw,
// "" when it did not.
const sqlmigrateCatch = `
func caught(conn as sql.Connection, ms as list of mig.Migration, back as bool) as string {
    try {
        if ($back) {
            mig.rollbackMigrations($conn, $ms, 1);
        } else {
            mig.migrate($conn, $ms);
        }
    } catch (e) {
        return $e.kind + ": " + $e.message;
    }
    return "";
}

func checksumOf(conn as sql.Connection, version as string) as string {
    def rows as sql.Rows init sql.query(
        $conn,
        "SELECT checksum FROM schema_migrations WHERE version = '" + $version + "'");
    defer sql.closeRows($rows);
    testing.assertTrue(sql.next($rows));
    testing.assertFalse(sql.isNull($rows, "checksum"));
    return sql.asString($rows, "checksum");
}

# sha is the checksum sqlmigrate documents: SHA-256 over each up statement as
# its UTF-8 byte length, ":" and the statement.
func sha(up as list of string) as string {
    def text as string init "";
    for (def s in $up) {
        def n as int init encoding.lenBytes($s);
        $text = $text + "{$n}:" + $s;
    }
    return encoding.toText("hex", hash.compute("sha256", encoding.encode("utf-8", $text)));
}
`

// TestSqlmigrateChecksums checks that each applied migration's checksum is
// recorded, and that migrate and rollbackMigrations refuse, before running
// anything, a changed applied migration and an applied version the list does
// not have.
func TestSqlmigrateChecksums(t *testing.T) {
	driver, dsn, migMod := sqlmigrateLive(t)
	runSqlmigrateProg(t, fmt.Sprintf(`use testing;
use sql;
use strings;
use encoding;
use hash;
import %q as mig;
%s
def conn as sql.Connection init sql.open(%q, %q);
defer sql.close($conn);
sql.exec($conn, "DROP TABLE IF EXISTS mig_sum_a");
sql.exec($conn, "DROP TABLE IF EXISTS mig_sum_b");
sql.exec($conn, "DROP TABLE IF EXISTS schema_migrations");

def m1 as mig.Migration init mig.Migration{
    version: "001",
    description: "a",
    up: ["CREATE TABLE mig_sum_a (id INTEGER)"],
    down: ["DROP TABLE mig_sum_a"]
};
def m2 as mig.Migration init mig.Migration{
    version: "002",
    description: "b",
    up: ["CREATE TABLE mig_sum_b (id INTEGER)"],
    down: ["DROP TABLE mig_sum_b"]
};

# The checksum of up is recorded.
testing.assertEqual(mig.migrate($conn, [$m1]), 1);
testing.assertEqual(checksumOf($conn, "001"), sha($m1.up));

# A changed up is refused, naming the version, before the pending 002 runs.
def changed as mig.Migration init $m1;
$changed.up = ["CREATE TABLE mig_sum_a (id INTEGER, extra TEXT)"];
def err as string init caught($conn, [$changed, $m2], false);
testing.assertTrue(strings.startsWith($err, "sqlmigrate: "));
testing.assertTrue(strings.contains($err, "001"));
testing.assertEqual(mig.migrationStatus($conn, [$m1, $m2])[1].applied, false);
# rollbackMigrations refuses it too, and leaves 001 applied.
testing.assertTrue(strings.contains(caught($conn, [$changed], true), "001"));
testing.assertEqual(mig.migrationStatus($conn, [$m1])[0].applied, true);

# Only up counts: a new description or down is accepted.
def relabelled as mig.Migration init $m1;
$relabelled.description = "renamed";
$relabelled.down = ["DROP TABLE IF EXISTS mig_sum_a"];
testing.assertEqual(mig.migrate($conn, [$relabelled]), 0);

# An applied version missing from the list is refused, naming it, before 002
# runs; rollbackMigrations would otherwise reverse the wrong step.
$err = caught($conn, [$m2], false);
testing.assertTrue(strings.startsWith($err, "sqlmigrate: "));
testing.assertTrue(strings.contains($err, "001"));
testing.assertEqual(mig.migrationStatus($conn, [$m2])[0].applied, false);
testing.assertTrue(strings.contains(caught($conn, [$m2], true), "001"));
testing.assertEqual(mig.migrationStatus($conn, [$m1])[0].applied, true);

# The full list still works.
testing.assertEqual(mig.migrate($conn, [$m1, $m2]), 1);
testing.assertEqual(mig.rollbackMigrations($conn, [$m1, $m2], 2), 2);

sql.exec($conn, "DROP TABLE IF EXISTS mig_sum_a");
sql.exec($conn, "DROP TABLE IF EXISTS mig_sum_b");
sql.exec($conn, "DROP TABLE IF EXISTS schema_migrations");`, migMod, sqlmigrateCatch, driver, dsn))
}

// TestSqlmigrateLegacyTable migrates a database whose schema_migrations an
// older sqlmigrate created without the checksum column: the first run adds it
// and records the checksum of each applied version's up, which later runs check.
func TestSqlmigrateLegacyTable(t *testing.T) {
	driver, dsn, migMod := sqlmigrateLive(t)
	runSqlmigrateProg(t, fmt.Sprintf(`use testing;
use sql;
use strings;
use encoding;
use hash;
import %q as mig;
%s
def conn as sql.Connection init sql.open(%q, %q);
defer sql.close($conn);
sql.exec($conn, "DROP TABLE IF EXISTS mig_old_a");
sql.exec($conn, "DROP TABLE IF EXISTS mig_old_b");
sql.exec($conn, "DROP TABLE IF EXISTS schema_migrations");

# The state an older sqlmigrate left: 001 applied, no checksum column.
sql.exec($conn, "CREATE TABLE schema_migrations (version VARCHAR(255) PRIMARY KEY, description TEXT)");
sql.exec($conn, "CREATE TABLE mig_old_a (id INTEGER)");
sql.exec($conn, "INSERT INTO schema_migrations (version, description) VALUES ('001', 'a')");

def m1 as mig.Migration init mig.Migration{
    version: "001",
    description: "a",
    up: ["CREATE TABLE mig_old_a (id INTEGER)"],
    down: ["DROP TABLE mig_old_a"]
};
def m2 as mig.Migration init mig.Migration{
    version: "002",
    description: "b",
    up: ["CREATE TABLE mig_old_b (id INTEGER)"],
    down: ["DROP TABLE mig_old_b"]
};

# Status reads the old table as it is.
testing.assertEqual(mig.migrationStatus($conn, [$m1, $m2])[0].applied, true);

# The first run adds the column, applies only 002 and records both checksums.
testing.assertEqual(mig.migrate($conn, [$m1, $m2]), 1);
testing.assertEqual(checksumOf($conn, "001"), sha($m1.up));
testing.assertEqual(checksumOf($conn, "002"), sha($m2.up));

# From then on 001 is checked like any other.
def changed as mig.Migration init $m1;
$changed.up = ["CREATE TABLE mig_old_a (id BIGINT)"];
testing.assertTrue(strings.contains(caught($conn, [$changed, $m2], false), "001"));
testing.assertEqual(mig.migrate($conn, [$m1, $m2]), 0);

sql.exec($conn, "DROP TABLE IF EXISTS mig_old_a");
sql.exec($conn, "DROP TABLE IF EXISTS mig_old_b");
sql.exec($conn, "DROP TABLE IF EXISTS schema_migrations");`, migMod, sqlmigrateCatch, driver, dsn))
}

// TestSqlmigrateRun checks Migration.run: it gets the migration's transaction
// after up (it sees up's uncommitted rows), its writes commit with the
// migration, a run left out or null is skipped, and a run that throws rolls
// the whole migration back, its error passed on; after DDL in up (which MySQL
// commits implicitly) the run's writes and the tracking row still roll back.
func TestSqlmigrateRun(t *testing.T) {
	driver, dsn, migMod := sqlmigrateLive(t)
	runSqlmigrateProg(t, fmt.Sprintf(`use testing;
use sql;
use strings;
use encoding;
use hash;
import %q as mig;
%s
def conn as sql.Connection init sql.open(%q, %q);
defer sql.close($conn);
sql.exec($conn, "DROP TABLE IF EXISTS mig_run_ddl");
sql.exec($conn, "DROP TABLE IF EXISTS mig_run");
sql.exec($conn, "DROP TABLE IF EXISTS schema_migrations");

func countIds(q as sql.Tx, where as string) as int {
    def rows as sql.Rows init sql.query($q, "SELECT COUNT(*) AS n FROM mig_run WHERE " + $where);
    defer sql.closeRows($rows);
    sql.next($rows);
    return sql.asInt($rows, "n");
}

func ids(conn as sql.Connection) as string {
    def rows as sql.Rows init sql.query($conn, "SELECT id FROM mig_run ORDER BY id");
    defer sql.closeRows($rows);
    def out as list of string init [];
    repeat {
        if (not sql.next($rows)) {
            break;
        }
        $out[] = sql.asString($rows, "id");
    } until (false);
    return strings.join($out, ",");
}

def m1 as mig.Migration init mig.Migration{
    version: "001",
    description: "create and seed",
    up: ["CREATE TABLE mig_run (id INTEGER, name TEXT)"],
    down: ["DROP TABLE mig_run"],
    run: func(tx as sql.Tx) {
        sql.exec($tx, "INSERT INTO mig_run (id, name) VALUES (1, 'seeded')");
    }
};
def m2 as mig.Migration init mig.Migration{
    version: "002",
    description: "copy",
    up: ["INSERT INTO mig_run (id, name) VALUES (2, 'up')"],
    down: ["DELETE FROM mig_run WHERE id IN (2, 3)"],
    run: func(tx as sql.Tx) {
        # up's row, not yet committed, is visible: the same transaction
        if (countIds($tx, "id = 2") != 1) {
            throw Error{kind: "test", message: "run does not see up's row"};
        }
        sql.exec($tx, "INSERT INTO mig_run (id, name) VALUES (3, 'run')");
    }
};
def m3 as mig.Migration init mig.Migration{
    version: "003",
    description: "fails",
    up: ["INSERT INTO mig_run (id, name) VALUES (4, 'up')"],
    down: [],
    run: func(tx as sql.Tx) {
        sql.exec($tx, "INSERT INTO mig_run (id, name) VALUES (5, 'run')");
        throw Error{kind: "seed", message: "bad data"};
    }
};

testing.assertEqual(mig.migrate($conn, [$m1, $m2]), 2);
testing.assertEqual(ids($conn), "1,2,3");

# run left out, or set to null: no data step (M32.35).
def m4 as mig.Migration init mig.Migration{
    version: "004",
    description: "no run",
    up: ["INSERT INTO mig_run (id, name) VALUES (6, 'up')"],
    down: ["DELETE FROM mig_run WHERE id = 6"]
};
def m5 as mig.Migration init mig.Migration{
    version: "005",
    description: "null run",
    up: ["INSERT INTO mig_run (id, name) VALUES (7, 'up')"],
    down: ["DELETE FROM mig_run WHERE id = 7"],
    run: null
};
testing.assertEqual(mig.migrate($conn, [$m1, $m2, $m4, $m5]), 2);
testing.assertEqual(ids($conn), "1,2,3,6,7");
testing.assertEqual(mig.rollbackMigrations($conn, [$m1, $m2, $m4, $m5], 2), 2);
testing.assertEqual(ids($conn), "1,2,3");

# A throwing run rolls back up's row, its own and the tracking row; its error
# reaches the caller as it was thrown.
testing.assertEqual(caught($conn, [$m1, $m2, $m3], false), "seed: bad data");
testing.assertEqual(ids($conn), "1,2,3");
testing.assertEqual(mig.migrationStatus($conn, [$m1, $m2, $m3])[2].applied, false);

# DDL in up, then a throwing run: on MySQL / MariaDB the DDL has committed
# implicitly, but the run's writes and the tracking row still roll back.
def m6 as mig.Migration init mig.Migration{
    version: "006",
    description: "ddl then failing run",
    up: ["CREATE TABLE mig_run_ddl (id INTEGER)"],
    down: ["DROP TABLE mig_run_ddl"],
    run: func(tx as sql.Tx) {
        sql.exec($tx, "INSERT INTO mig_run (id, name) VALUES (8, 'run')");
        sql.exec($tx, "INSERT INTO mig_run_ddl (id) VALUES (1)");
        throw Error{kind: "seed", message: "bad data"};
    }
};
testing.assertEqual(caught($conn, [$m1, $m2, $m6], false), "seed: bad data");
testing.assertEqual(ids($conn), "1,2,3");
testing.assertEqual(mig.migrationStatus($conn, [$m1, $m2, $m6])[2].applied, false);

# The pooled connection is back in autocommit: a plain write is visible from
# another connection.
sql.exec($conn, "INSERT INTO mig_run (id, name) VALUES (9, 'plain')");
def other as sql.Connection init sql.open(%[3]q, %[4]q);
def seen as sql.Rows init sql.query($other, "SELECT COUNT(*) AS n FROM mig_run WHERE id = 9");
testing.assertTrue(sql.next($seen));
testing.assertEqual(sql.asInt($seen, "n"), 1);
sql.closeRows($seen);
sql.close($other);

sql.exec($conn, "DROP TABLE IF EXISTS mig_run_ddl");
sql.exec($conn, "DROP TABLE IF EXISTS mig_run");
sql.exec($conn, "DROP TABLE IF EXISTS schema_migrations");`, migMod, sqlmigrateCatch, driver, dsn))
}
