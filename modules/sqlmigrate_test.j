# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# sqlmigrate_test.j - white-box tests for sqlmigrate.j. Run with:
#
#     jennifer test modules/sqlmigrate_test.j
#
# Covers the pure helpers (version validation, lexical ordering, sorting,
# literal escaping) offline. The live runner (migrate / rollbackMigrations /
# migrationStatus) is a separate, DB-gated integration test
# (cmd/jennifer/sqlmigrate_test.go), not the unit overlay.
use testing;
use strings;
use encoding;
use hash;
use sql;

func testValidVersion() {
    testing.assertEqual(validVersion("001"), true);
    testing.assertEqual(validVersion("2026.01.01-init"), true);
    testing.assertEqual(validVersion("v1_2_3"), true);
    testing.assertEqual(validVersion(""), false);
    testing.assertEqual(validVersion("bad;drop"), false);
    testing.assertEqual(validVersion("has space"), false);
    testing.assertEqual(validVersion("quote'd"), false);
    # the tracking column is VARCHAR(255): a longer version is refused up front,
    # not at the tracking INSERT after `up` ran.
    testing.assertEqual(validVersion(strings.replicate("9", 255)), true);
    testing.assertEqual(validVersion(strings.replicate("9", 256)), false);
}

func longVersion() {
    return sortMigrations([
        Migration{version: strings.replicate("1", 256), description: "a", up: [], down: []}
    ]);
}
func negativeSteps() {
    checkSteps(-1);
}
func testLongVersionAndNegativeSteps() {
    testing.assertThrows("longVersion", "sqlmigrate");
    testing.assertThrows("negativeSteps", "sqlmigrate");
    checkSteps(0);
}

func testSortMigrations() {
    def a as Migration init Migration{version: "002", description: "b", up: [], down: []};
    def b as Migration init Migration{version: "001", description: "a", up: [], down: []};
    def c as Migration init Migration{version: "010", description: "c", up: [], down: []};
    def d as Migration init Migration{version: "9", description: "d", up: [], down: []};
    def sorted as list of Migration init sortMigrations([$a, $b, $c, $d]);
    # lexical, not numeric: "10" sorts before "9" (documented - zero-pad versions)
    testing.assertEqual($sorted[0].version, "001");
    testing.assertEqual($sorted[1].version, "002");
    testing.assertEqual($sorted[2].version, "010");
    testing.assertEqual($sorted[3].version, "9");
    # sorting is stable / non-mutating: the input is untouched.
    testing.assertEqual($a.version, "002");
}

func testEscapeLiteral() {
    testing.assertEqual(escapeLiteral("plain"), "plain");
    testing.assertEqual(escapeLiteral("it's ok"), "it''s ok");
    testing.assertEqual(escapeLiteral("a''b"), "a''''b");
}

func escapeBackslash() {
    escapeLiteral("a\\b");
}
func escapeControl() {
    escapeLiteral("a\nb");
}
func testEscapeLiteralRejectsUnsafe() {
    testing.assertThrows("escapeBackslash", "sqlmigrate");
    testing.assertThrows("escapeControl", "sqlmigrate");
}

func testMigrationStatusShape() {
    def st as MigrationStatus init MigrationStatus{version: "001", description: "x", applied: true};
    testing.assertEqual($st.applied, true);
    testing.assertEqual($st.version, "001");
}

func dupVersions() {
    return sortMigrations([
        Migration{version: "001", description: "a", up: [], down: []},
        Migration{version: "001", description: "b", up: [], down: []}
    ]);
}
func lateBadVersion() {
    return sortMigrations([
        Migration{version: "001", description: "a", up: [], down: []},
        Migration{version: "002; DROP", description: "b", up: [], down: []}
    ]);
}
# Every version (and description) is checked before any migration runs.
func testListCheckedUpFront() {
    testing.assertThrows("dupVersions", "sqlmigrate");
    testing.assertThrows("lateBadVersion", "sqlmigrate");
}

func mig(version as string, up as list of string) as Migration {
    return Migration{version: $version, description: "d", up: $up, down: []};
}

# The checksum is the hex SHA-256 of each `up` statement as its UTF-8 byte
# length, ":" and the statement: pinned here, since a changed algorithm would
# refuse every database migrated before.
func testChecksum() {
    def m as Migration init mig("001", ["CREATE TABLE t (id INTEGER)", "ü"]);
    def want as string init encoding.toText(
        "hex",
        hash.compute("sha256", encoding.encode("utf-8", "27:CREATE TABLE t (id INTEGER)2:ü")));
    testing.assertEqual(checksum($m), $want);
    testing.assertEqual(len(checksum($m)), CHECKSUM_LEN);
    # no separator to confuse: statements split differently hash differently
    testing.assertNotEqual(checksum(mig("1", ["a;", "b"])), checksum(mig("1", ["a", ";b"])));
    testing.assertNotEqual(checksum(mig("1", ["ab"])), checksum(mig("1", ["a", "b"])));
    testing.assertNotEqual(checksum(mig("1", [])), checksum(mig("1", [""])));
    # only `up` counts: the version, description and down may change
    def other as Migration init Migration{
        version: "002",
        description: "renamed",
        up: ["CREATE TABLE t (id INTEGER)", "ü"],
        down: ["DROP TABLE t"]
    };
    testing.assertEqual(checksum($other), $want);
}

func seed(tx as sql.Tx) {
}

# `run` is optional: a literal may leave it out or set it to null (no data
# step), or name one.
func testRunOptional() {
    def plain as Migration init mig("001", []);
    testing.assertTrue($plain.run == null);
    def zero as Migration;
    testing.assertTrue($zero.run == null);
    def none as Migration init Migration{
        version: "003",
        description: "none",
        up: [],
        down: [],
        run: null
    };
    testing.assertTrue($none.run == null);
    def withRun as Migration init Migration{
        version: "002",
        description: "seed",
        up: [],
        down: [],
        run: seed
    };
    testing.assertTrue($withRun.run != null);
}
