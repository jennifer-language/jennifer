# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

# sqlmigrate_demo.j - build a version-tracked migration plan whose up/down steps
# are plain DDL strings (from orm's DDL helpers or hand-written), print it, and
# define runMigrations for you to run against your own database. Run it:
#
#     jennifer run examples/modules/sqlmigrate_demo.j

use io;
import "../../modules/orm.j" as orm;
import "../../modules/sqlmigrate.j" as mig;
use sql;

# Migration 001 builds its DDL with orm's schema + DDL helpers.
def idOpts as orm.ColumnOptions;
$idOpts.autoIncrement = true;
def nameOpts as orm.ColumnOptions;
$nameOpts.notNull = true;
def users as orm.Schema init orm.schema("users", "id", orm.Dialect.Postgres);
$users = orm.column($users, "id", orm.ColumnKind.Int, $idOpts);
$users = orm.column($users, "name", orm.ColumnKind.String, $nameOpts);
def m1 as mig.Migration init mig.Migration{
    version: "001",
    description: "create users",
    up: [orm.createTable($users)],
    down: [orm.dropTable("users", orm.Dialect.Postgres)]
};

# Migration 002 mixes DDL helpers - the runner just executes the strings, so a
# hand-written statement works exactly the same. createIndex takes the schema as
# it is after the migration: a bounded email, so the index works on MySQL too.
def emailOpts as orm.ColumnOptions;
$emailOpts.maxLength = 254;
def usersV2 as orm.Schema init orm.column($users, "email", orm.ColumnKind.String, $emailOpts);
def m2 as mig.Migration init mig.Migration{
    version: "002",
    description: "add unique email",
    up: [
        orm.addColumn("users", "email", orm.ColumnKind.String, orm.Dialect.Postgres, $emailOpts),
        orm.createIndex($usersV2, "idxUsersEmail", ["email"], true)
    ],
    down: [
        orm.dropIndexOn("users", "idxUsersEmail", orm.Dialect.Postgres),
        orm.dropColumn("users", "email", orm.Dialect.Postgres)
    ]
};

# Migration 003 adds a column and fills it: `run` gets the migration's
# transaction after `up`, so the data step commits (or rolls back) with it.
def m3 as mig.Migration init mig.Migration{
    version: "003",
    description: "add display name",
    up: [orm.addColumn("users", "displayname", orm.ColumnKind.String, orm.Dialect.Postgres)],
    down: [orm.dropColumn("users", "displayname", orm.Dialect.Postgres)],
    run: func(tx as sql.Tx) {
        sql.exec($tx, "UPDATE users SET displayname = name WHERE displayname IS NULL");
    }
};

def plan as list of mig.Migration init [$m1, $m2, $m3];

io.printf("migration plan (%d):\n", len($plan));
for (def m in $plan) {
    io.printf("  [%s] %s\n", $m.version, $m.description);
    for (def stmt in $m.up) {
        io.printf("      up:   %s\n", $stmt);
    }
    for (def stmt in $m.down) {
        io.printf("      down: %s\n", $stmt);
    }
}

# runMigrations applies the plan against a live connection. migrate is idempotent
# and records each version with the checksum of its `up` in schema_migrations,
# so re-running applies only what is new and refuses an applied migration that
# changed; rollbackMigrations reverses the newest N steps.
func runMigrations(conn as sql.Connection) {
    io.printf("applied %d migration(s)\n", mig.migrate($conn, $plan));
    for (def st in mig.migrationStatus($conn, $plan)) {
        io.printf("  %s applied=%t\n", $st.version, $st.applied);
    }
    # undo the most recent step
    mig.rollbackMigrations($conn, $plan, 1);
}

io.printf("\n(runMigrations is defined; call it with a live sql.Connection)\n");
