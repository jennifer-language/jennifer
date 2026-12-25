# `sqlmigrate` - version-tracked schema migrations over `sql`

Import with `import "sqlmigrate.j" as mig;`. A version-tracked schema-migration
runner over the [`sql`](../libraries/sql.md) library: it applies ordered,
reversible DDL migrations and records what ran in a `schema_migrations` tracking
table, so each migration runs **exactly once** and can be rolled back.

It is **decoupled from the [`orm`](orm.md) mapper**. A migration's
`up` / `down` are plain `list of string` DDL statements, so you build them with
`orm`'s DDL helpers (`orm.createTable` / `orm.dropTable` / `orm.addColumn` / ...)
**or** write them by hand. The runner never touches a `Schema` or a `Query`, so
it serves any `sql` program, ORM or not. It supports the two `sql` servers,
PostgreSQL and MySQL / MariaDB.

```jennifer
use sql;
import "sqlmigrate.j" as mig;

def conn as sql.Connection init sql.open("postgres", "postgres://app:secret@localhost/app");
defer sql.close($conn);
def m1 as mig.Migration init mig.Migration{
    version: "001",
    description: "create users",
    up: ["CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)"],
    down: ["DROP TABLE users"]
};
def applied as int init mig.migrate($conn, [$m1]);   # 1 the first run, 0 after
```

Runnable: [`examples/modules/sqlmigrate_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/sqlmigrate_demo.j).

## The `Migration` struct

| Field | Type | Meaning |
| ----- | ---- | ------- |
| `version` | `string` | The ordering key (`[A-Za-z0-9._-]`, 1 to 255 characters: the tracking column is `VARCHAR(255)`). |
| `description` | `string` | A human-readable label, recorded in the tracking table. |
| `up` | `list of string` | The forward DDL statements. |
| `down` | `list of string` | The reverse DDL statements. |
| `run` | `func(sql.Tx)`, `init null` | Optional data step, given the migration's transaction after `up` (see [Data steps](#data-steps)). Left out or `null`, there is none. |

Migrations are ordered by `version` **lexically**, so zero-pad numeric versions
(`"001"`, `"002"`, ...) or use a sortable timestamp (`"20260101120000"`).

## The runner

Each function takes a raw `sql.Connection` (not an `orm.Session`) because the
runner owns transaction control: each migration's `up` (or `down`) statements
**plus** its tracking-table write run inside **one** `sql` transaction. How much
that transaction covers depends on the server (see
[Transactions and DDL](#transactions-and-ddl)). The whole list is checked
before anything runs: an invalid or duplicate
version, or a description with a backslash or control character, throws kind
`sqlmigrate` with no migration applied. So does a list that does not match
what was applied (see [Checksums](#checksums)).

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `mig.migrate(conn, migrations)` | `int` | Apply every pending migration in version order; returns how many ran. Idempotent - applied versions are skipped. |
| `mig.rollbackMigrations(conn, migrations, steps)` | `int` | Reverse the `steps` highest-versioned applied migrations (highest first); returns how many ran. A negative `steps` throws `"sqlmigrate"`. |
| `mig.migrationStatus(conn, migrations)` | `list of MigrationStatus` | The applied / pending state of every migration, in version order. |

`MigrationStatus` is `{version as string, description as string, applied as
bool}`. The tracking table (`version VARCHAR(255) PRIMARY KEY, description TEXT,
checksum VARCHAR(64)`) is created on first use and is accepted verbatim by both
MySQL and PostgreSQL.

```jennifer
import "orm.j" as orm;

# Build the DDL with orm's helpers, or hand-write it - the runner runs strings.
# $users is the table's orm.Schema; createIndex reads the column's kind from it.
def email as orm.ColumnOptions init orm.ColumnOptions{maxLength: 254};
def m2 as mig.Migration init mig.Migration{
    version: "002",
    description: "add unique email",
    up: [
        orm.addColumn("users", "email", orm.ColumnKind.String, orm.Dialect.Postgres, $email),
        orm.createIndex(orm.column($users, "email", orm.ColumnKind.String, $email),
            "idxUsersEmail", ["email"], true)
    ],
    down: [
        orm.dropIndexOn("users", "idxUsersEmail", orm.Dialect.Postgres),
        orm.dropColumn("users", "email", orm.Dialect.Postgres)
    ]
};
def plan as list of mig.Migration init [$m1, $m2];
mig.migrate($conn, $plan);                  # applies 001 then 002
mig.rollbackMigrations($conn, $plan, 1);    # reverses 002
```

## Checksums

Each applied migration's row records the checksum of its `up`: the hex SHA-256
of every statement written as its UTF-8 byte length, `:` and the statement
(`["a;", "b"]` and `["a", ";b"]` differ). `description` and `down` are not part
of it and may change. Under the lock, before applying or reversing anything,
`migrate` and `rollbackMigrations` throw kind `sqlmigrate`, naming the version,
when:

| Case | Message |
| ---- | ------- |
| an applied migration's `up` differs from the one recorded | `sqlmigrate: migration 001 changed after it was applied (...)` |
| an applied version is not in `migrations` | `sqlmigrate: applied migration 001 is not in the migration list` |

A schema change goes into a new migration, never into an applied one, and the
list keeps every migration ever applied. `migrationStatus` does not check.

A tracking table from an `sqlmigrate` before 0.31.0 has no `checksum` column.
The first `migrate` or `rollbackMigrations` adds it (under the lock) and
records, for each applied row without a checksum, the checksum of the `up` that
version has in the list of that run: what ran then cannot be recovered, so the
list in hand is taken as the record once, and every later run checks it.

## Data steps

`run` is called with the migration's transaction after its `up` statements and
before the tracking row is written, under the migration lock, so a data step
(filling a new column, moving rows) runs exactly once with its schema change.
A `run` that throws rolls the migration back (on MySQL / MariaDB all but its
DDL, below) and its error reaches the caller as thrown; the migration stays
pending.

```jennifer
def m3 as mig.Migration init mig.Migration{
    version: "003",
    description: "add display name",
    up: ["ALTER TABLE users ADD COLUMN displayname TEXT"],
    down: ["ALTER TABLE users DROP COLUMN displayname"],
    run: func(tx as sql.Tx) {
        sql.exec($tx, "UPDATE users SET displayname = name WHERE displayname IS NULL");
    }
};
```

On MySQL / MariaDB the DDL in `up` has committed by the time `run` starts (see
below), so a failing `run` undoes its own writes, the tracking row and any
`up` statement after the last DDL one, but not the DDL.
`rollbackMigrations` runs `down` only; there is no reverse data step.

## Transactions and DDL

What one step's rollback undoes when a statement of it, its `run` or its
tracking-row write fails:

| Server | Undone | Kept |
| ------ | ------ | ---- |
| PostgreSQL | the whole step: every `up` (or `down`) statement, DDL included, the `run` writes, the tracking row | nothing |
| MySQL / MariaDB | everything after the step's last DDL statement that ran: later `up` / `down` statements, the `run` writes, the tracking row | each DDL statement that ran, and every statement before it |

- **PostgreSQL** has transactional DDL: a statement that fails rolls the whole
  step back, its earlier DDL included, and nothing is recorded.
- **MySQL / MariaDB** commit implicitly before and after every DDL statement
  (`CREATE`, `ALTER`, `DROP`, `RENAME`, ...), so the transaction cannot undo
  them. The runner turns `autocommit` off for the step's transaction (and back
  on when it ends), so the statements after a DDL statement still form one
  transaction: a step without DDL is atomic, and with one leading DDL
  statement its `run` and tracking row commit together or not at all. A step
  that fails after some of its DDL ran **keeps that DDL** and stays
  unrecorded as pending, and the next `migrate` runs the step again from its
  first statement (which then fails, e.g. `Table 'x' already exists`) until the
  schema is repaired by hand. Keep **one DDL statement per migration** there, or
  write each step so it can be re-run (`CREATE TABLE IF NOT EXISTS`, `DROP ...
  IF EXISTS`).

## Concurrent runs

`migrate` and `rollbackMigrations` hold an advisory lock for the whole run, so
two instances starting at once (several replicas of a service, a deploy hook
racing a manual run) apply each migration once: the second waits, then sees the
steps the first recorded and skips them. The lock is per database:
`pg_try_advisory_xact_lock` on PostgreSQL (keyed on
`hashtext(current_database() || '.sqlmigrate')`), `GET_LOCK` on MySQL / MariaDB
(named `SHA1(CONCAT('sqlmigrate.', COALESCE(DATABASE(), '')))`). It is held on a connection
of its own, taken from the pool for the run and freed when the run ends,
successfully or not; a process that dies loses its session and with it the
lock. A run that cannot get the lock within **60 seconds** throws
`Error{kind: "timeout"}` with nothing applied. `migrationStatus` does not take
the lock; besides creating the tracking table when it is absent, it only reads.

## Safety

- **Version and description are injection-safe.** The `version` is allowlisted
  (`[A-Za-z0-9._-]`) and the `description` is escaped as a quoted SQL literal
  (backslash / control characters rejected), both before reaching the
  tracking-table SQL. The `up` / `down` DDL strings are the caller's own (built by
  `orm`'s allowlist-checked helpers or hand-written); the runner executes them
  verbatim.
- **Atomic per migration on PostgreSQL.** A migration that fails partway (its
  `run` included) leaves nothing recorded and nothing half-applied. On MySQL /
  MariaDB the statements after the last DDL one, the `run` and the tracking-table
  write are atomic; DDL that already ran stays (see above).

Needs `sql`, so the **default `jennifer`** binary.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [A production web API in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/web-api/) | migrations run once at deploy under a lock |
| [A web app in Jennifer from scratch](https://academy.jennifer-lang.dev/talks/mplx/web-app/) | database migrations on start-up |

## API reference

Every exported function, struct and constant of `sqlmigrate`, with its signature, generated
from the module's doc comments: [the `sqlmigrate` API reference](../api/sqlmigrate.md).
