# `orm` - a relational mapper over `sql`

Import with `import "orm.j" as orm;`. A minimal relational mapper over the
[`sql`](../libraries/sql.md) library. It is **Data Mapper, not Active Record**:
Jennifer structs are value-semantic and carry no methods, and a module holds no
state, so a row cannot `save()` itself. You pass a record and a `Schema` to
repository functions - `orm.insert` / `find` / `update` / `delete`, and
`orm.all` over a query.

There is no reflection, so you declare the table mapping once as an `orm.Schema`,
which also carries the SQL **dialect** (`orm.Dialect.Mysql` or
`orm.Dialect.Postgres`) - a backend selector on one module, not parallel modules.
The dialect and each column's kind are closed **enums** (`orm.Dialect`,
`orm.ColumnKind`), so an invalid value is a compile-time error, not a runtime one.

Every persistence / query-executing function takes an `orm.Session` (from
`orm.session(conn)` or `orm.transaction(tx)`) as its first argument, so the same
call runs standalone or inside a transaction.

```jennifer
use sql;
import "orm.j" as orm;

def users as orm.Schema init orm.column(orm.column(
    orm.schema("users", "id", orm.Dialect.Postgres), "id", orm.ColumnKind.Int),
    "name", orm.ColumnKind.String, orm.ColumnOptions{notNull: true, maxLength: 100});

def conn as sql.Connection init sql.open("postgres", "postgres://app:secret@localhost/app");
defer sql.close($conn);
def sess as orm.Session init orm.session($conn);       # auto-committing session
def ada as map of string to string init {};
$ada["id"] = "1";
$ada["name"] = "ada";
orm.insert($sess, $users, $ada);                       # INSERT INTO "users" ...
def row as map of string to string init orm.find($sess, $users, "1");
```

Runnable: [`examples/modules/orm_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/orm_demo.j).
Schema migrations live in the separate
[`sqlmigrate`](sqlmigrate.md) module (its `up` / `down` are DDL strings built by
the DDL helpers below).

## Records are `map of string to string`

Both the input to `insert` / `update` and the result of `find` / `all` are a
`map of string to string` keyed by column name. This is the row form that needs
no map-to-struct conversion; a typed-struct form waits on that language feature.
The database coerces the string values to the column types, and only the columns
**present** in the record are written (omit an auto-generated key).

| Rule | Effect |
| ---- | ------ |
| A record key that is not a schema column | `insert` / `update` / `upsert` / `save` / `insertMany` / `updateWhere` throw `"orm"` (a misspelt key is never dropped silently) |
| A record with no column to write | `insert` throws `"orm"`; so does an `update` / `save` whose record carries only the primary key and no `nulls` |
| A `NULL` column in a row read back | **absent** from the row map: `maps.has(row, col)` tells `NULL` from `""` |
| A column to write `NULL` | named in the options' `nulls` (`orm.WriteOptions{nulls: ["note"]}`), never set in the record as well |

Because a `NULL` column is absent, `orm.save($sess, $s, orm.findBy(...))` writes
only the columns that hold a value and leaves the `NULL` ones `NULL`; it never
turns `NULL` into `''`. Read a nullable column with `maps.has` first, and clear
one with `nulls`.

Every value written (records, `where` values, `updateWhere` assignments,
primary-key lookups) is checked against its column's kind, and three kinds have
one record form on both servers, converted on every write and every read of a
column a schema of the query declares:

| Kind | Record value | Written as | Read from |
| ---- | ------------ | ---------- | --------- |
| `Int` | decimal digits, an optional sign (anything else throws `"orm"`: MySQL would read `"1abc"` as 1) | the text | the text |
| `Float` | a decimal number, an optional exponent (`1.5`, `-2`, `1e-3`; anything else, `NaN` too, throws `"orm"`) | the text | the text |
| `Bool` | `"true"` / `"false"` (anything else throws `"orm"`) | `1` / `0` on MySQL | `1` / `0`, PostgreSQL's `t` / `f` |
| `Time` | ISO 8601 in UTC, up to six fraction digits (`2026-12-17T10:00:00.5Z`); read back with six (`...00.500000Z`) | `YYYY-MM-DD HH:MM:SS.ffffff` on MySQL | any RFC 3339 offset, converted to UTC |
| `Bytes` | base64 (canonical; anything else throws `"orm"`) | text the server decodes: `decode($n, 'base64')` / `FROM_BASE64(?)` | the column's bytes, encoded |

A result column takes its kind from the projection: a column of the query's
own table, or of a table joined with its schema (`JoinOptions.schema`,
`joinRelation`), in that table's kind, also under a `selectAs` alias and through
`MIN` / `MAX`; a `selectLength` is an `Int`. Any other result column (a
`COUNT` / `SUM` / `AVG`, a column of a table joined without a schema) is read
as the server's text, which differs between them for a `Bool` or `Time`. An
eager-loaded relation's rows are read by the target schema's kinds.

A `where` value on a column of a table joined without a schema throws `"orm"`:
its kind, and so its wire form, is unknown (a `Bool` sent as `"true"` matches
nothing on MySQL). Join the table with its schema:

```jennifer
def q as orm.Query init orm.join(orm.from($posts), "authors", "authors.id", "posts.authorId",
    orm.JoinOptions{schema: $authors});
$q = orm.where($q, "authors.active", "=", "true");   # bound as 1 on MySQL
```

## MySQL and PostgreSQL

One schema renders for either dialect, and the differences between the servers
are checked before any SQL is sent (MariaDB follows the MySQL rules):

| Topic | PostgreSQL | MySQL / MariaDB |
| ----- | ---------- | --------------- |
| Identifiers | every one quoted, `"name"` | every one quoted, `` `name` ``, so `groups`, `rank` or `key` work as names |
| A `String` | `TEXT`; `VARCHAR(n)` with `maxLength` | `LONGTEXT`; `VARCHAR(n)` with `maxLength` |
| `Bytes` | `BYTEA` | `LONGBLOB` |
| `Time` | `TIMESTAMP(6) WITH TIME ZONE` | `DATETIME(6)`, holding UTC |
| A key: the primary key, a `unique` column, a foreign-key column, an index | any column | a `String` needs `maxLength`, `Bytes` is refused, and the columns of one key together stay within 3,072 bytes (`utf8mb4`: 4 per character; `Int` 4, `Float` 8, `Bool` 1, `Time` 8) |
| A `DEFAULT` on a `String` | any | only with `maxLength` (MySQL refuses one on `LONGTEXT`) |
| Comparing text | the database's collation: `=` and keys are exact, the sort order the locale's | the database's collation, by default case- and accent-insensitive (`utf8mb4_0900_ai_ci`): `"Ada" = "ada"`, and a unique key refuses the second; `exact` makes a column compare by code point |
| `upsert`'s `affected` | 1 for an insert, 1 for an update, 1 for a conflict that changes nothing; 0 with `doNothing` on a conflict | 1 for an insert, 2 for an update, 0 for a conflict that changes nothing (the row already holds the values) or with `doNothing` |
| `defaultNow` | `DEFAULT CURRENT_TIMESTAMP` | `DEFAULT (UTC_TIMESTAMP(6))` |
| `offset` without `limit` | `OFFSET n` | `LIMIT 18446744073709551615 OFFSET n` (MySQL has no `OFFSET` alone) |
| `upsert` | `ON CONFLICT (conflictCols) DO UPDATE` | `ON DUPLICATE KEY UPDATE`: **any** unique key fires it, whichever columns are named; the conflict columns only choose what is not updated |
| `upsert`'s new values | `EXCLUDED.col` | `VALUES(col)`, deprecated since MySQL 8.0.20 for a row alias that MariaDB lacks; kept while one dialect serves both |

A refused key or default throws `"orm"` naming the column. A table created by an
earlier `orm` keeps its types: on MySQL, change a column to the new spelling
with `ALTER TABLE t MODIFY c LONGTEXT` (or `LONGBLOB`, or `VARCHAR(n)` for a key).

## Identifiers and quoting

Every identifier is quoted for the dialect, `"authorId"` on PostgreSQL and
`` `authorId` `` on MySQL, so PostgreSQL keeps a mixed-case name's case instead
of folding it to `authorid`, and the row maps carry the name as the schema
spells it. A `table.col` reference quotes each part.

| Name | Rule |
| ---- | ---- |
| Table | letters, digits, `_`; may be schema-qualified (`app.users`) |
| A column in a query (`where`, `join`, `select`, ...) | bare, `table.col`, or `schema.table.col` for a schema-qualified table; a result column carries its last part (`authors.id` comes back as `id`) |
| Column, primary key, relation key, alias, conflict column | bare: no `.` (`users.id` as a column name throws `"orm"`) |
| Index and constraint names | bare; quoted like the rest, so `createIndex` and `dropIndexOn` agree |
| Every name, each part of a qualified one | at most 63 characters (PostgreSQL truncates a longer name, MySQL keeps 64) |

A Postgres table created by an earlier `orm.createTable` from a mixed-case
schema has lowercase columns (the name was folded); name those columns in
lowercase in the schema, or rename them.

## The schema

Declared once with `orm.schema` + `orm.column` (value-semantic - each `column`
returns a fresh schema):

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `orm.schema(table, primaryKey, dialect)` | `Schema` | Start a schema; `dialect` is `orm.Dialect.Mysql` or `orm.Dialect.Postgres`. |
| `orm.column(schema, name, kind, opts?)` | `Schema` | Append a column; `kind` is `orm.ColumnKind.Int` / `String` / `Float` / `Bool` / `Bytes` / `Time`, `opts` an `orm.ColumnOptions`. |
| `orm.createTable(schema, opts?)` | `string` | The `CREATE TABLE` DDL for the dialect: each column's attributes, the primary key, the foreign keys. `opts` is `orm.CreateOptions{ifNotExists}`. A `primaryKey` that names none of the columns throws `"orm"`. |

### Column options

`orm.ColumnOptions`, the last argument of `orm.column` and `orm.addColumn`.
Left out, a column is nullable (SQL's own default), unbounded, without a
default or constraint.

| Field | Effect | Refused (`"orm"`) |
| ----- | ------ | ----------------- |
| `notNull` | `NOT NULL` | |
| `unique` | `UNIQUE` | on MySQL, an unbounded `String` or `Bytes` |
| `autoIncrement` | `SERIAL` (Postgres) / `AUTO_INCREMENT` (MySQL) | on a kind other than `Int`; with a default |
| `maxLength` | `VARCHAR(n)`, `n` characters; 0 is unbounded | on a kind other than `String`; negative |
| `hasDefault` + `default` | `DEFAULT value`, the value in the record form of the kind | a value the kind does not take; a `default` without `hasDefault` |
| `defaultNow` | a `Time` column defaulting to the current time (UTC) | on a kind other than `Time`; with `hasDefault` |
| `references` | an `orm.ForeignKey{table, column, onDelete, onUpdate}`: `FOREIGN KEY (col) REFERENCES table (column)` | a `table` without a `column`; actions without a `table`; `"set null"` on a `notNull` column |
| `exact` | the text compared and sorted by code point on either server, trailing spaces included (`"ada "` is not `"ada"`): `COLLATE "C"` (PostgreSQL), `CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin` (MySQL 8.0.17+, MariaDB 11.4.5+; a NO PAD collation, where `utf8mb4_bin` ignores trailing spaces); an older MariaDB has no `utf8mb4_0900_bin` and refuses the statement | on a kind other than `String` |

A foreign key's `onDelete` / `onUpdate` is `""` (the server's default), `"cascade"`,
`"set null"` or `"restrict"`. `createTable` renders it as a table constraint
(MySQL ignores an inline `REFERENCES`), unnamed: the server names it
(PostgreSQL `<table>_<column>_fkey`, MySQL `<table>_ibfk_<n>`); use
`addForeignKey` for a constraint `dropForeignKey` can name.

A `DEFAULT` value can never inject DDL: an `Int` / `Float` default is validated
numeric; a `Bool` default is
`"true"` or `"false"`; a `String` default is a
quoted, escaped SQL literal (a backslash or control character is rejected); a
`Time` default is an ISO 8601 UTC value; a `Bytes` default is base64, rendered as
a hex literal.

```jennifer
def key as orm.ColumnOptions init orm.ColumnOptions{autoIncrement: true};
def email as orm.ColumnOptions init orm.ColumnOptions{notNull: true, unique: true, maxLength: 254};
def accounts as orm.Schema init orm.schema("accounts", "id", orm.Dialect.Postgres);
$accounts = orm.column($accounts, "id", orm.ColumnKind.Int, $key);
$accounts = orm.column($accounts, "email", orm.ColumnKind.String, $email);
$accounts = orm.column($accounts, "active", orm.ColumnKind.Bool,
    orm.ColumnOptions{hasDefault: true, default: "true"});
# CREATE TABLE "accounts" ("id" SERIAL, "email" VARCHAR(254) NOT NULL UNIQUE,
#   "active" BOOLEAN DEFAULT TRUE, PRIMARY KEY ("id"))
```

The setters `orm.notNull(schema)`, `orm.unique(schema)`,
`orm.autoIncrement(schema)` and `orm.withDefault(schema, value)`, which decorate
the most-recently-added column, are deprecated (lint L301) and removed in
0.32.0.

### DDL builders

Standalone DDL emitters, each returning one statement string. Feed them to the
[`sqlmigrate`](sqlmigrate.md) runner's `up` / `down`, or run them directly.
Identifiers are allowlist-checked like the query builder and quoted for the
dialect.

| Call | Statement |
| ---- | --------- |
| `orm.dropTable(table, dialect, opts?)` | `DROP TABLE [IF EXISTS] table`; `opts` is `orm.DropOptions{ifExists}` |
| `orm.addColumn(table, name, kind, dialect, opts?)` | `ALTER TABLE ... ADD COLUMN` with the whole definition from `orm.ColumnOptions` (a foreign key as a second `ADD FOREIGN KEY` action); the MySQL key rules apply to a `unique` or foreign-key column |
| `orm.alterColumn(schema, name, kind, opts?)` | changes a column of `schema` (the table as it is before the change) to a new definition (kind, `maxLength`, `exact`, `notNull`, the default) in one statement: `DROP DEFAULT`, `TYPE ... USING name::type`, `SET` / `DROP NOT NULL`, then the new `SET DEFAULT` (PostgreSQL, so an old default of another kind never blocks the cast), `MODIFY COLUMN` with the whole definition (MySQL). `Bytes` to `String` and back keep the bytes as UTF-8 text on both servers (`convert_from` / `convert_to` on PostgreSQL). An auto-increment column needs `autoIncrement: true` (kept: `AUTO_INCREMENT` on MySQL, the sequence default untouched on PostgreSQL); leaving it out, adding it, a column `schema` lacks, `unique` and `references` (`createIndex`, `addForeignKey`) throw `"orm"` |
| `orm.dropColumn(table, name, dialect)` | `ALTER TABLE ... DROP COLUMN name` |
| `orm.renameColumn(table, fromName, toName, dialect)` | `ALTER TABLE ... RENAME COLUMN fromName TO toName` |
| `orm.createIndex(schema, name, columns, isUnique)` | `CREATE [UNIQUE] INDEX name ON table (...)`; each column must be the schema's, and on MySQL they form one key (the rules above) |
| `orm.dropIndexOn(table, name, dialect)` | `DROP INDEX name [ON table]` (dialect-spelled). `orm.dropIndex(name, table, dialect)` is deprecated, removed in 0.32.0 |
| `orm.addForeignKey(table, name, column, refTable, refColumn, dialect, opts?)` | `ALTER TABLE ... ADD CONSTRAINT name FOREIGN KEY ... REFERENCES ...`; `opts` is `orm.ForeignKeyOptions{onDelete, onUpdate}` |
| `orm.dropForeignKey(table, name, dialect)` | `ALTER TABLE ... DROP CONSTRAINT/FOREIGN KEY name` |

### Upgrading from 0.30.0

| Was | Now |
| --- | --- |
| an all-lowercase name rendered bare | every name quoted (the same name on PostgreSQL; on MySQL a reserved word now works) |
| `String` `TEXT`, `Bytes` `BLOB` on MySQL | `LONGTEXT` / `LONGBLOB`; `ALTER TABLE ... MODIFY` an existing column |
| a `String` key, unique column or index on MySQL failed at the server (`1170`) | refused before any SQL; give it `maxLength` |
| `Bool` written as given, read back `1` / `0` on MySQL | `"true"` / `"false"` both ways, anything else refused |
| `Bytes` values as text | base64 in records, both ways |
| `dropTable(table)`, `dropColumn(table, name)`, `renameColumn(table, a, b)`, `addForeignKey(table, name, col, refTable, refCol)` | a `dialect` argument last (then `opts?`) |
| `createIndex(name, table, columns, isUnique)` | `createIndex(schema, name, columns, isUnique)` |
| `addColumn(table, name, kind, dialect)` rendered name and type only | `opts?` renders the whole definition |
| `autoIncrement` on any kind, with a default | `Int` only, no default |
| names of any length | at most 63 characters |
| `belongsTo` / `oneToOne` / `oneToMany` / `manyToMany` took the target table's name, and `belongsTo` / `manyToMany` assumed its key is `id` | they take the target's `Schema` (its primary key, dialect and kinds); each foreign key must be a column |
| `find` threw `"orm"` for no row | returns `{}`, as `first` / `findBy` |
| `insertMany` refused records with different columns | a column a record lacks is written `DEFAULT` |
| a many-to-many related row carried the join table's columns (its `id` replacing the target's) | the target's columns only |
| a join's `SELECT *` kept the last of two equal column names | `all` / `first` / `load` / `pluck` throw `"orm"` |
| `select(q, [])` was a no-op | throws `"orm"`; leave `select` out to project every column |
| `SUM(*)` / `AVG(*)` / ... reached the server | `"*"` with `COUNT` only |
| `upsert` took any conflict columns | each a schema column the record sets |
| `with` checked its relation only at `load` | checked at `with` |
| `save` with an empty key updated no row | throws `"orm"` |
| `updateWhere` bound an unknown assignment key | throws `"orm"` |
| a query's values were not counted | over 60,000 throws `"limit"` |
| `exists` fetched whole rows | `SELECT 1 ... LIMIT 1` |
| `count(q, alias)` | deprecated: `aggregate(q, "COUNT", "*", alias)` or `countRows(session, q)` |
| `notNull` / `unique` / `autoIncrement` / `withDefault` setters | deprecated: `orm.ColumnOptions`; `jennifer fix` folds a setter into the `orm.column` call it wraps and lists the rest |

## The query builder (functional, pure)

Like the [`json`](../libraries/json.md) write surface, each step returns a fresh
`orm.Query` - no method chaining (values have no methods):

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `orm.from(schema)` | `Query` | Select all rows of the schema's table. |
| `orm.select(query, cols)` | `Query` | Project only `cols` (a non-empty `list of string`) instead of `SELECT *`; `table.*` projects every column of one table. `[]` throws `"orm"`. |
| `orm.selectAs(query, col, alias)` | `Query` | Project `col AS alias`, so two tables' `id` columns stay apart. |
| `orm.selectLength(query, col, alias)` | `Query` | Project `OCTET_LENGTH(col) AS alias`: the value's length in bytes, without the value. |
| `orm.aggregate(query, fn, col, alias)` | `Query` | Add `fn(col) AS alias`; `fn` is `COUNT` / `SUM` / `AVG` / `MIN` / `MAX`; `col` `"*"` with `COUNT` only. |
| `orm.count(query, alias)` | `Query` | Deprecated (L301, removed in 0.32.0): `aggregate(query, "COUNT", "*", alias)`, or `countRows` for a number. |
| `orm.where(query, col, op, value)` | `Query` | A `col op value` condition, AND-joined; `value` binds as a parameter. |
| `orm.orWhere(query, col, op, value)` | `Query` | Like `where`, but OR-joined to the previous condition. |
| `orm.whereIn(query, col, values)` / `orm.orWhereIn` / `orm.whereNotIn` | `Query` | `col IN (...)` / `NOT IN`, one placeholder bound per value (non-empty). |
| `orm.whereNull(query, col)` / `orm.whereNotNull(query, col)` | `Query` | `col IS NULL` / `IS NOT NULL` (no bound value). |
| `orm.whereBetween(query, col, lo, hi)` | `Query` | `col BETWEEN lo AND hi` (both bounds bound). |
| `orm.distinct(query)` | `Query` | Render `SELECT DISTINCT`. |
| `orm.page(query, pageNum, pageSize)` | `Query` | 1-based `LIMIT` / `OFFSET` sugar (page 1 starts at offset 0); `pageSize` 1 to 10000 (over it throws `"limit"`); a page whose offset passes the largest `int` throws `"orm"`. |
| `orm.join` / `orm.leftJoin` / `orm.rightJoin` `(query, table, leftCol, rightCol, opts?)` | `Query` | An `INNER` / `LEFT` / `RIGHT JOIN` on `leftCol = rightCol`; `orm.JoinOptions{pairs}` adds more `left = right` pairs, AND-joined, and `schema` the joined table's schema, whose kinds convert `where` values on its columns and read its result columns (another table's or dialect's throws `"orm"`). |
| `orm.groupBy(query, cols)` | `Query` | Add a `GROUP BY`. |
| `orm.having(query, fn, col, op, value)` / `orm.orHaving` | `Query` | A `HAVING fn(col) op value` condition over an aggregate. The value of `COUNT` / `SUM` / `AVG` is a number, that of `MIN` / `MAX` takes its column's kind, as in `where`; anything else throws `"orm"` when the query is rendered. A column of a table joined without a schema binds as given. |
| `orm.orderBy(query, col, dir)` | `Query` | Add an `ORDER BY` term (`"asc"` / `"desc"`). |
| `orm.limit(query, n)` / `orm.offset(query, n)` | `Query` | Add `LIMIT` / `OFFSET`; a negative `n` throws kind `orm`. |
| `orm.toSql(query)` | `Rendered` | Render to parameterized SQL: `Rendered{sql, params}`. Over 60,000 bound values throws `"limit"`. |

`toSql` spells placeholders per dialect - `?` for MySQL, `$1` / `$2` ... for
Postgres - and **values only ever reach the query through those placeholders**
(each `where` value in the form its column's kind takes, above),
so the injection safety is inherited from `sql`. The builder is pure, so it is
testable without a database.

`orWhere` follows SQL precedence: `AND` binds tighter than `OR`, so
`where(...)` then `orWhere(...)` reads `a AND b OR c` as `(a AND b) OR c`.

```jennifer
# projection + aggregate + GROUP BY + HAVING
def q as orm.Query init orm.having(
    orm.groupBy(orm.aggregate(orm.select(orm.from($users), ["age"]), "COUNT", "*", "n"), ["age"]),
    "COUNT", "*", ">", "5");
def r as orm.Rendered init orm.toSql($q);
# r.sql    = SELECT "age", COUNT(*) AS "n" FROM "users" GROUP BY "age" HAVING COUNT(*) > $1
# r.params = ["5"]

# OR + IN
def q2 as orm.Query init orm.whereIn(
    orm.orWhere(orm.where(orm.from($users), "age", ">=", "18"), "name", "=", "ada"),
    "id", ["1", "2", "3"]);
# SELECT * FROM "users" WHERE "age" >= $1 OR "name" = $2 AND "id" IN ($3, $4, $5)

# a join on two columns, each table's id under its own name
def q3 as orm.Query init orm.join(orm.from($pages), "revs", "pages.name", "revs.page",
    orm.JoinOptions{pairs: {"pages.rev": "revs.rev"}});
$q3 = orm.selectLength(orm.selectAs(orm.select($q3, ["pages.*"]), "revs.id", "revId"),
    "revs.body", "size");
# SELECT "pages".*, "revs"."id" AS "revId", OCTET_LENGTH("revs"."body") AS "size"
#   FROM "pages" INNER JOIN "revs" ON "pages"."name" = "revs"."page" AND "pages"."rev" = "revs"."rev"
```

A `Query` keeps its parts as structs the builders make: `orm.SelectItem`
(`select` / `selectAs` / `selectLength` / `aggregate`), `orm.Condition` (`where` / `orWhere` /
`whereIn`, the values in the query's `params`), `orm.Join` (`join` /
`leftJoin` / `rightJoin`), `orm.Having` (`having`) and `orm.Order` (`orderBy`).
Build them through those calls; a literal is re-checked at render (below).

### Render-time validation

Identifiers, operators, aggregate functions, join kinds, sort directions, WHERE /
HAVING connectors (`AND` / `OR` only) and `LIMIT` / `OFFSET` values (>= 0) are
validated against fixed allowlists **twice**: once in the builder (an early,
friendly error) and again inside `toSql` / `createTable` / the CRUD builders. So
even a hand-built `orm.Query{...}` or `orm.Schema{...}` struct literal that
skipped the builder is re-checked before it renders - an injected column name
throws `Error{kind: "orm"}` at render time rather than reaching the database.
A hand-built query must also be consistent: each operator spelt as the builders
store it (`IN`, not `in`), each condition's `valueCount` matching its operator
(1, 2 for `BETWEEN`, 0 for `IS NULL`, at least 1 for `IN`) and adding up to
`params`, HAVING only with a single-value operator and one `havingParams` entry
each. Anything else throws `"orm"`.

Each builder appends to the query it is given and returns it, so
`$q = orm.where($q, ...)` inside a function updates the query in place and a
chain of N conditions costs O(N). Top-level code copies the query once per call
(its variables are globals), so build a large query inside a function.

## Relations

Declare associations once on the schema; they are metadata (a `list of Relation`
on the `Schema`, each with an `orm.RelationKind`: `BelongsTo`, `HasOne`,
`HasMany` or `ManyToMany`) that `joinRelation` turns into the right `JOIN`. Each builder
returns a fresh schema, so they chain like `column`. `target` is the target
table's `Schema`: its primary key is the key the relation references, its
dialect must be the schema's, and its column kinds read the eager-loaded rows
and, through `joinRelation`, the joined target's `where` values and result
columns (a many-to-many's join table has no schema).

| Call | Kind | Foreign key is on ... |
| ---- | ---- | --------------------- |
| `orm.belongsTo(schema, name, target, foreignKey)` | belongs-to | **this** table (references the target's primary key) |
| `orm.oneToOne(schema, name, target, foreignKey)` | one-to-one (has-one) | the **target** table (references this PK) |
| `orm.oneToMany(schema, name, target, foreignKey)` | one-to-many (has-many) | the **target** table (references this PK) |
| `orm.manyToMany(schema, name, target, joinTable, localFk, targetFk)` | many-to-many | a **join table** linking the two primary keys |

A foreign key that is no column of its table (this one for `belongsTo`, the
target for the others), a target of another dialect, and a relation name
declared twice throw `"orm"`.

`orm.joinRelation(query, schema, relationName)` emits the `INNER JOIN` a relation
implies (two joins for a many-to-many, through its join table), built over the
`join` primitive - so the key columns are always correct and identifier-checked:

```jennifer
def posts as orm.Schema init orm.column(orm.column(
    orm.schema("posts", "id", orm.Dialect.Postgres), "id", orm.ColumnKind.Int),
    "authorId", orm.ColumnKind.Int);
def authors as orm.Schema init orm.oneToMany(
    orm.schema("authors", "id", orm.Dialect.Postgres), "posts", $posts, "authorId");
orm.toSql(orm.joinRelation(orm.from($authors), $authors, "posts")).sql;
# SELECT * FROM "authors" INNER JOIN "posts" ON "posts"."authorId" = "authors"."id"
```

On schema-qualified tables (`app.posts`) the join columns are qualified the
same way (`"app"."posts"."authorId"`).

## Eager loading (N+1 elimination)

Mark a declared relation with `orm.with`, then `orm.load` fetches the base rows
and their relations in a **fixed 1 + R queries** (R = relations requested): the
base query once, then **one** batched `WHERE fk IN (...)` per relation - never one
query per row.

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `orm.with(query, relationName)` | `Query` | Mark a relation to eager-load (ignored by `toSql`; consumed by `load`). A relation the query's schema does not declare (when `from` ran), or one marked twice, throws `"orm"` here. |
| `orm.load(session, schema, query)` | `Result` | Run the base query + one batched query per marked relation. A projection without a marked relation's key column, two result columns of one name, or a related row whose key equals a base row's only by the database's collation (`"ABC"` and `"abc"` on MySQL; make string keys `exact`), throws `"orm"`. |
| `orm.rows(result)` | `list of map of string to string` | The base rows. |
| `orm.related(result, row, name)` | `list of map of string to string` | A row's children for a has-many / many-to-many (empty list if none, or if the row's key is `NULL`). |
| `orm.relatedOne(result, row, name)` | `map of string to string` | A row's single related row for a belongs-to / has-one, or `{}` if none. |

A `Result` holds each loaded relation as an `orm.RelationData` (a parent-key to
child-rows lookup); read it through `related` / `relatedOne`.

```jennifer
def r as orm.Result init orm.load($sess, $authors, orm.with(orm.from($authors), "posts"));
for (def author in orm.rows($r)) {
    def posts as list of map of string to string init orm.related($r, $author, "posts");
    # 2 queries total (authors + posts WHERE authorId IN (...)), regardless of author count
}
```

`related`/`relatedOne` are pure lookups into the `Result` (no query). One level of
nesting is supported; relations-of-relations are not. Eager loading needs
the relation's key column present in the base projection (the default `SELECT *`
includes it). A very large parent set splits each relation's `WHERE fk IN (...)`
batch so no statement exceeds the per-statement placeholder limit (60000); only
then does the query count grow past `1 + R`. A related row holds the target
table's columns only, read by the target schema's kinds: a many-to-many child
query selects `target.*` and the join table's key under the reserved alias
`_orm_parent`, which the row loses again, so a join-table `id` never replaces
the target's (the join table's other columns are not returned; a target column
named `_orm_parent` throws `"orm"`).

## Sessions and CRUD

CRUD runs through an `orm.Session`, the unit of work that wraps either a
connection (auto-committing) or a transaction:

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `orm.session(conn)` | `Session` | An auto-committing session over a `sql.Connection`. |
| `orm.transaction(tx)` | `Session` | A session over a `sql.Tx`, so CRUD runs inside a caller's transaction. |

Each repository function takes a `Session` first, then the schema and a record or
key:

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `orm.insert(session, schema, record, opts?)` | `sql.Result` | Insert the record's present columns, and `NULL` for `opts.nulls` (`orm.WriteOptions`). |
| `orm.find(session, schema, id)` | `map of string to string` | The row with that primary-key value, or `{}` if none. |
| `orm.update(session, schema, record, opts?)` | `sql.Result` | Update the non-key columns, matched by the record's primary key; `opts.nulls` set `NULL`. |
| `orm.delete(session, schema, id)` | `sql.Result` | Delete by primary-key value. |
| `orm.all(session, query)` | `list of map of string to string` | Every row matching a built query. Two result columns of one name (a join's `SELECT *` over two `id`s) throw `"orm"`: project with `select` / `selectAs`. |

Transactions come straight from `sql` - `sql.begin` / `commit` / `rollback` - and
`orm.transaction` bridges the `Tx` into a `Session`, so the same CRUD calls run
inside the transaction:

```jennifer
def sess as orm.Session init orm.session($conn);   # auto-commit
orm.insert($sess, $users, $ada);

def tx as sql.Tx init sql.begin($conn);            # or a transaction
errdefer sql.rollback($tx);
def txn as orm.Session init orm.transaction($tx);
orm.insert($txn, $users, $bob);
sql.commit($tx);
```

## Bulk and conditional writes

Beyond single-row CRUD, the write path covers upsert, batch insert, generated
keys, and bulk conditional mutations - all through a `Session`:

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `orm.upsert(session, schema, record, conflictCols, opts?)` | `sql.Result` | Insert, or on a unique/PK conflict update every written column but the conflict columns and `opts.keep` (Postgres `ON CONFLICT`, MySQL `ON DUPLICATE KEY`). Each conflict column must be a schema column the record sets. |
| `orm.insertMany(session, schema, records)` | `int` | Multi-row `INSERT`s; a column one record sets and another does not is written `DEFAULT` in the other's row. Returns the count inserted. |
| `orm.insertReturning(session, schema, record, opts?)` | `string` | Insert and return the primary-key value: the generated one, or the record's own when it sets the key. On MySQL a record without a key on a table that generated none throws `"orm"`. |
| `orm.updateWhere(session, schema, assignments, query, opts?)` | `sql.Result` | Bulk-update the rows matching the query's `WHERE`; `orm.UpdateWhereOptions{nulls, allRows}`. |
| `orm.deleteWhere(session, schema, query, opts?)` | `sql.Result` | Bulk-delete the rows matching the query's `WHERE`; `orm.WhereOptions{allRows}`. |
| `orm.save(session, schema, record, opts?)` | `sql.Result` | Insert when the record has no primary key, else update; an empty key throws `"orm"` (it would update no row). |

`orm.UpsertOptions`:

| Field | Effect |
| ----- | ------ |
| `keep` | columns a conflict leaves as they are |
| `doNothing` | insert only when no row conflicts; a conflict changes nothing and `affected` is 0 (`DO NOTHING`; on MySQL a no-op `ON DUPLICATE KEY UPDATE k = k`). With `keep` throws `"orm"` |
| `nulls` | columns written `NULL`, on insert and on the update |

`updateWhere` and `deleteWhere` **refuse a query with no `WHERE`** unless the
options set `allRows: true` (then every row; `allRows` beside a `WHERE` throws
`"orm"`), so a missing condition cannot update or delete every row by
accident. They render only the query's `WHERE`, so they also throw `"orm"`
for a query built for another table or dialect than the schema, or one that sets
anything else (`select` / `count` / `aggregate`, `distinct`, a join, `groupBy`,
`having`, `orderBy`, `limit`, `offset`, `with`): running it would change rows the
query never selected. `insertMany` never silently caps: a batch whose placeholder count
would exceed the per-statement limit (60000) is split across several `INSERT`s -
wrap it in `orm.transaction` for all-or-nothing. Every value binds through a
placeholder, and a statement of any other call binding more than 60,000 values
throws `"limit"` before it is sent (MySQL refuses 65,536, PostgreSQL's driver
fails past 65,535).

```jennifer
orm.upsert($sess, $users, $ada, ["email"]);          # insert, or update on an email conflict
def once as orm.UpsertOptions;
$once.doNothing = true;
if (orm.upsert($sess, $users, $ada, ["email"], $once).affected == 0) {
    # the email was taken; nothing changed
}
def id as string init orm.insertReturning($sess, $users, $bob);
def bump as map of string to string init {};
$bump["active"] = "false";
orm.updateWhere($sess, $users, $bump, orm.where(orm.from($users), "age", "<", "13"));
```

## Finders

Everyday read helpers over a `Session` and a query:

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `orm.first(session, query)` | `map of string to string` | The first matching row (adds `LIMIT 1`; a `limit` of 0 stays), or `{}` if none. |
| `orm.exists(session, query)` | `bool` | Whether any row matches: `SELECT 1 ... LIMIT 1`, fetching no column (a projection with an aggregate, or a `distinct` one with an `offset` or `orderBy`, is kept). `offset` counts; a `limit` of 0 matches no row. |
| `orm.countRows(session, query)` | `int` | The rows the query matches: `SELECT COUNT(*)` without its `orderBy` / `limit` / `offset`; a grouped or distinct query counts its groups or distinct rows (as a derived table); one over a join needs a projection (`select` / `selectAs`), its `SELECT *` throws `"orm"` (MySQL refuses the derived table's repeated column names). |
| `orm.findBy(session, schema, col, value)` | `map of string to string` | The first row where `col = value`, or `{}`. |
| `orm.pluck(session, query, col)` | `list of string` | One column's value for each matching row; a qualified `col` (`authors.id`) matches the result column `id`. A `NULL` in that column throws `"orm"` (filter with `whereNotNull`). |

```jennifer
def ada as map of string to string init orm.findBy($sess, $users, "name", "ada");
def anyAdmins as bool init orm.exists($sess, orm.where(orm.from($users), "role", "=", "admin"));
def names as list of string init orm.pluck($sess, orm.from($users), "name");
def total as int init orm.countRows($sess, orm.page(orm.from($users), 3, 20)); # every row, not 20
```

There is no raw-SQL `whereRaw` escape hatch: an arbitrary SQL fragment cannot
be allowlist-checked, so it would break the "no injection even from a
hand-built query" guarantee. Bespoke SQL belongs in the
[`sql`](../libraries/sql.md) library. See
[rejected.md](../technical/rejected.md#orm-typed-struct-row-mapping-active-record-and-whereraw).

## Scope

The repository CRUD, the write path, finders, the query builder, relations
(`belongsTo` / `oneToOne` / `oneToMany` / `manyToMany` + `joinRelation`), one-level
eager loading (`with` / `load` / `related`), column-attribute DDL with foreign
keys, and the standalone DDL builders above. Schema migrations are a separate concern in the
[`sqlmigrate`](sqlmigrate.md) module (which consumes the DDL builders' strings).
**Out of scope here**: nested eager loading (relations-of-relations) and a
typed-struct row form (gated on map-to-struct conversion). Needs `sql`, so the
**default `jennifer`** binary.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [A production web API in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/web-api/) | queries built from values, never concatenated |

## API reference

Every exported function, struct and constant of `orm`, with its signature, generated
from the module's doc comments: [the `orm` API reference](../api/orm.md).
