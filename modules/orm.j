# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: sql

/**
 * A minimal relational mapper over the [`sql`](../libraries/sql.md) library. It
 * is **Data Mapper, not Active Record** - Jennifer structs are value-semantic
 * and carry no methods, and a module holds no state, so a row cannot `save()`
 * itself. Instead you pass a record and a `Schema` to repository functions:
 * `orm.insert` / `find` / `update` / `delete`, and `orm.all` over a query.
 *
 * There is no reflection, so you declare the table mapping once as an
 * `orm.Schema` (built with `orm.schema` + `orm.column`), which also carries the
 * SQL **dialect** (`orm.Dialect.Mysql` or `orm.Dialect.Postgres`) - a backend
 * selector on one module, not parallel modules. The query builder is functional
 * (like the `json` write surface): each step returns a fresh `orm.Query`,
 * rendered to **parameterized** SQL by `orm.toSql`. The surface covers ordinary
 * queries: column projection (`select` / `selectAs` / `selectLength`) and
 * aggregates (`aggregate`), `where` / `orWhere` / `whereIn` (AND / OR / IN
 * conditions), `join` / `leftJoin` / `rightJoin`, `groupBy` + `having`, `orderBy`
 * / `limit` / `offset`; `countRows` counts what a query matches.
 *
 * Values bind only through placeholders (injection safety inherited from `sql`);
 * the tokens that cannot be parameterized - table / column identifiers,
 * comparison operators, aggregate functions, join kinds, sort directions - are
 * validated against fixed allowlists (identifiers must be bare SQL names). They
 * are checked both at **build** time (for an early, friendly error) and again at
 * **render** time inside `toSql` / `createTable` / the CRUD builders, so even a
 * hand-built `orm.Query` / `orm.Schema` struct literal that skipped the builder
 * cannot inject SQL.
 *
 * A record - both the input to `insert` / `update` and the result of `find` /
 * `all` - is a `map of string to string` keyed by column name (the row form that
 * needs no map-to-struct conversion; a typed-struct form waits on that language
 * feature). The database coerces the string values to the column types; the
 * kinds whose wire form differs between the servers have one record form on
 * both: a `Bool` is `"true"` / `"false"`, a `Time` ISO 8601 in UTC with
 * microseconds (`2026-12-17T10:00:00.000000Z`) and a `Bytes` value base64; an
 * `Int` or `Float` value is checked to be a number. Result columns take the kind
 * of the column they project (the query's own, or a joined table's when the
 * join carries its schema, `JoinOptions.schema`); any other is text. A
 * record key that is not a schema column throws `"orm"`, and a NULL column read
 * back is absent from the row map (`maps.has` tells NULL from ""), so saving a
 * row read back leaves its NULL columns NULL.
 *
 * Every identifier is quoted for the dialect (`"x"` on PostgreSQL, backticks on
 * MySQL), so a name either server reserves (`groups`, `key`) and a mixed-case
 * one work alike. One schema runs on both: a key, unique or indexed `String`
 * needs `ColumnOptions.maxLength` (MySQL cannot index `LONGTEXT`), which is
 * checked before any SQL.
 *
 * Needs `sql`, so the default `jennifer` binary.
 * @module orm
 * @note Records are `map of string to string` (Bool `"true"` / `"false"`, Time
 *   ISO 8601 UTC, Bytes base64); a NULL column is absent, an unknown key
 *   throws. On MySQL a key `String` needs `maxLength`.
 * @example
 * import "orm.j" as orm;
 * def s as orm.Schema init orm.column(orm.column(
 *     orm.schema("users", "id", orm.Dialect.Postgres), "id", orm.ColumnKind.Int),
 *     "name", orm.ColumnKind.String, orm.ColumnOptions{notNull: true, maxLength: 100});
 * def q as orm.Query init orm.limit(orm.where(orm.from($s), "name", "=", "ada"), 10);
 * def sql as orm.Rendered init orm.toSql($q);
 * # SELECT * FROM "users" WHERE "name" = $1 LIMIT 10
 */
# The query builders take a Query, append to it and return it: the update shape
# (`$q = orm.where($q, ...)`), which the interpreter runs in place.
# lint-disable-file: L205
use encoding;
use sql;
use strings;
use convert;
use maps;
use regex;
use lists;
use time;
use math;

# The per-statement placeholder ceiling. PostgreSQL caps a statement at 65535
# parameters; 60000 stays safely under it for both dialects. `insertMany` splits a
# larger multi-row INSERT across statements, and eager loading splits a larger
# `WHERE fk IN (...)` batch the same way - so neither is ever silently capped.
def const MAX_QUERY_PARAMS as int init 60000;

# PARENT_KEY is the alias many-to-many eager loading selects the join table's
# key under, beside the target's own columns (so a join-table `id` never
# replaces the target's).
def const PARENT_KEY as string init "_orm_parent";

# MYSQL_NO_LIMIT is the LIMIT MySQL needs before an OFFSET (it has no OFFSET
# alone): the largest row count it takes, as its manual gives it.
def const MYSQL_NO_LIMIT as string init "18446744073709551615";

# MAX_PAGE_SIZE caps a page's row limit so an attacker-controlled page size cannot
# turn a paged query into an unbounded full-table SELECT.
def const MAX_PAGE_SIZE as int init 10000;

# MAX_NAME_LENGTH is the longest identifier (each part of `table.col`) the
# builders accept: PostgreSQL truncates a longer name to 63 bytes and MySQL keeps
# 64, so the same schema could name different objects on the two.
def const MAX_NAME_LENGTH as int init 63;

# MAX_KEY_BYTES is InnoDB's index key limit (MySQL and MariaDB): the columns of
# one primary key, unique column, index or foreign key together, a `String`
# counted at 4 bytes per character (`utf8mb4`).
def const MAX_KEY_BYTES as int init 3072;

# A Time value as a record holds it (UTC, up to six fraction digits), and a
# MySQL DATETIME as the server returns it.
def const TIME_UTC_RE as string init
    '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6})?Z$';
def const DATETIME_RE as string init
    '^[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?$';

# An Int value, and a Float value as both servers write and read one (a
# decimal, optionally with an exponent; no NaN or infinity, which MySQL lacks).
def const INT_RE as string init '^[+-]?[0-9]+$';
def const FLOAT_RE as string init '^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$';

# ---- schema ----

/**
 * The SQL dialect: the backend selector that governs placeholder syntax and DDL
 * spelling. `orm.Dialect.Mysql` or `orm.Dialect.Postgres`.
 */
export def enum Dialect {
    Mysql,
    Postgres
};

/**
 * A column's value kind: the SQL type family `createTable` renders. One of
 * `orm.ColumnKind.Int` / `String` / `Float` / `Bool` / `Bytes` / `Time`.
 *
 * | Kind | PostgreSQL | MySQL / MariaDB | Record value |
 * |---|---|---|---|
 * | `Int` | `INTEGER` | `INTEGER` | decimal digits |
 * | `String` | `TEXT`, `VARCHAR(n)` with `maxLength` | `LONGTEXT`, `VARCHAR(n)` | the text |
 * | `Float` | `DOUBLE PRECISION` | `DOUBLE` | a decimal number |
 * | `Bool` | `BOOLEAN` | `BOOLEAN` (`TINYINT(1)`) | `"true"` / `"false"` |
 * | `Bytes` | `BYTEA` | `LONGBLOB` | base64 |
 * | `Time` | `TIMESTAMP(6) WITH TIME ZONE` | `DATETIME(6)` | `2026-12-17T10:00:00.000000Z` (UTC) |
 */
export def enum ColumnKind {
    Int,
    String,
    Float,
    Bool,
    Bytes,
    Time
};

/**
 * A foreign key a column carries (`ColumnOptions.references`): `createTable`
 * renders it as `FOREIGN KEY (col) REFERENCES table (column)` with the actions.
 * A zero `table` means no foreign key.
 * @field table {string} the referenced table
 * @field column {string} the referenced column
 * @field onDelete {string} `""` (the server's default), `"cascade"`, `"set null"` or `"restrict"`
 * @field onUpdate {string} as `onDelete`
 */
export def struct ForeignKey {
    table as string,
    column as string,
    onDelete as string,
    onUpdate as string
};

/**
 * The attributes of a column, the optional last argument of `orm.column` and
 * `orm.addColumn`. Left out, the column is nullable, without a default or
 * constraint, and an unbounded `String`.
 * @field notNull {bool} `NOT NULL`
 * @field unique {bool} a `UNIQUE` constraint (a `String` needs `maxLength` on MySQL)
 * @field autoIncrement {bool} `SERIAL` / `AUTO_INCREMENT`; an `Int` column without a default only
 * @field maxLength {int} a `String`'s length in characters, `VARCHAR(n)`; 0 is unbounded
 * @field hasDefault {bool} whether `default` is set
 * @field default {string} the `DEFAULT` value, in the record form of the column's kind
 * @field defaultNow {bool} a `Time` column defaulting to the current time
 * @field references {ForeignKey} the foreign key this column carries, if any
 * @field exact {bool} a `String` compared and sorted by code point, trailing
 *   spaces included, as on any server: `COLLATE "C"` on PostgreSQL, `CHARACTER
 *   SET utf8mb4 COLLATE utf8mb4_0900_bin` (NO PAD) on MySQL 8.0.17+ / MariaDB
 *   11.4.5+, whose default collation ignores case and accents
 */
export def struct ColumnOptions {
    notNull as bool,
    unique as bool,
    autoIncrement as bool,
    maxLength as int,
    hasDefault as bool,
    default as string,
    defaultNow as bool,
    references as ForeignKey,
    exact as bool
};

/**
 * One column in a schema: its name, value kind, and DDL attributes, which drive
 * `createTable`. Built by `orm.column` from its `ColumnOptions`. A column is
 * **nullable by default** (SQL's own default).
 * @field name {string} the column name
 * @field kind {ColumnKind} the value kind
 * @field nullable {bool} whether the column allows NULL (true = no NOT NULL clause)
 * @field unique {bool} whether the column carries a UNIQUE constraint
 * @field hasDefault {bool} whether a DEFAULT is set (guards `default`)
 * @field default {string} the DEFAULT value, in the record form of the kind
 * @field autoIncrement {bool} whether the column auto-increments (`SERIAL` / `AUTO_INCREMENT`)
 * @field maxLength {int} a `String`'s length in characters (`VARCHAR(n)`), 0 for unbounded
 * @field defaultNow {bool} whether a `Time` column defaults to the current time
 * @field references {ForeignKey} the foreign key (a zero `table` for none)
 * @field exact {bool} whether a `String` compares by code point (`ColumnOptions.exact`)
 */
export def struct Column {
    name as string,
    kind as ColumnKind,
    nullable as bool,
    unique as bool,
    hasDefault as bool,
    default as string,
    autoIncrement as bool,
    maxLength as int,
    defaultNow as bool,
    references as ForeignKey,
    exact as bool
};

/**
 * The options of `orm.createTable`.
 * @field ifNotExists {bool} render `CREATE TABLE IF NOT EXISTS`
 */
export def struct CreateOptions {
    ifNotExists as bool
};

/**
 * The options of `orm.dropTable`.
 * @field ifExists {bool} render `DROP TABLE IF EXISTS`
 */
export def struct DropOptions {
    ifExists as bool
};

/**
 * The options of `orm.addForeignKey`.
 * @field onDelete {string} `""` (the server's default), `"cascade"`, `"set null"` or `"restrict"`
 * @field onUpdate {string} as `onDelete`
 */
export def struct ForeignKeyOptions {
    onDelete as string,
    onUpdate as string
};

/**
 * The kind of an association between two tables: `orm.RelationKind.BelongsTo`
 * (this table holds the foreign key), `HasOne` / `HasMany` (the target table
 * holds it), or `ManyToMany` (a join table links the two).
 */
export def enum RelationKind {
    BelongsTo,
    HasOne,
    HasMany,
    ManyToMany
};

/**
 * A declared association from a schema to another table. Metadata only - built
 * by `orm.belongsTo` / `oneToOne` / `oneToMany` / `manyToMany`, read by
 * `orm.joinRelation` and eager loading (`orm.with` / `orm.load`). For a `BelongsTo`, `foreignKey`
 * is on **this** table and `localKey` is the target's key; for `HasOne` /
 * `HasMany`, `foreignKey` is on the **target** table and `localKey` is this
 * table's key. `ManyToMany` links through `through` (a join table) via its two
 * keys.
 * @field name {string} the relation's name (the lookup key for joinRelation / eager loading)
 * @field kind {RelationKind} the association kind
 * @field target {string} the target table
 * @field foreignKey {string} the foreign-key column (side depends on kind)
 * @field localKey {string} the referenced key column (the "one" side's key)
 * @field through {string} the join table for ManyToMany (else "")
 * @field throughLocalKey {string} the join-table column referencing this table (else "")
 * @field throughTargetKey {string} the join-table column referencing the target (else "")
 * @field targetColumns {list of Column} the target schema's columns: eager loading reads each
 *   related row's values by their kinds
 */
export def struct Relation {
    name as string,
    kind as RelationKind,
    target as string,
    foreignKey as string,
    localKey as string,
    through as string,
    throughLocalKey as string,
    throughTargetKey as string,
    targetColumns as list of Column
};

/**
 * A table mapping: the table name, its columns, the primary-key column, the SQL
 * dialect, and any declared relations. Value-semantic; `column` returns a fresh
 * schema.
 * @field table {string} the table name
 * @field columns {list of Column} the columns
 * @field primaryKey {string} the primary-key column name
 * @field dialect {Dialect} the SQL dialect (placeholder + DDL spelling)
 * @field relations {list of Relation} the declared associations
 */
export def struct Schema {
    table as string,
    columns as list of Column,
    primaryKey as string,
    dialect as Dialect,
    relations as list of Relation
};

/**
 * A rendered, parameterized statement: the SQL text and the ordered bind values.
 * @field sql {string} the SQL with dialect placeholders
 * @field params {list of string} the bind values, in placeholder order
 */
export def struct Rendered {
    sql as string,
    params as list of string
};

/**
 * The options of `orm.insert`, `orm.update`, `orm.save` and `orm.insertReturning`.
 * @field nulls {list of string} columns written `NULL` (each a schema column the record does not
 *   set; never the primary key of an update)
 */
export def struct WriteOptions {
    nulls as list of string
};

/**
 * The options of `orm.upsert`.
 * @field keep {list of string} columns a conflict leaves as they are (not updated)
 * @field doNothing {bool} insert only when no row conflicts; a conflict changes nothing
 *   (`affected` is 0)
 * @field nulls {list of string} columns written `NULL`, on insert and on a conflict's update
 */
export def struct UpsertOptions {
    keep as list of string,
    doNothing as bool,
    nulls as list of string
};

/**
 * The options of `orm.deleteWhere`.
 * @field allRows {bool} the query has no `WHERE` and every row is meant
 */
export def struct WhereOptions {
    allRows as bool
};

/**
 * The options of `orm.updateWhere`.
 * @field nulls {list of string} columns set `NULL` (each a schema column the assignments do not
 *   set)
 * @field allRows {bool} the query has no `WHERE` and every row is meant
 */
export def struct UpdateWhereOptions {
    nulls as list of string,
    allRows as bool
};

/**
 * The options of `orm.join`, `orm.leftJoin` and `orm.rightJoin`.
 * @field pairs {map of string to string} more `left = right` column pairs, AND-joined to the
 *   first in `ON`
 * @field schema {Schema} the joined table's schema (its `table` the joined table, its dialect
 *   the query's): its column kinds convert `where` values on that table and read its result
 *   columns. Left out (a zero `table`), the join knows no kinds: its columns read back as text
 *   and a `where` value on one throws `"orm"`
 */
export def struct JoinOptions {
    pairs as map of string to string init {},
    schema as Schema init Schema{
        table: "",
        columns: [],
        primaryKey: "",
        dialect: Dialect.Postgres,
        relations: []
    }
};

# ---- session (unit of work) ----

/**
 * A unit of work wrapping either a `sql.Connection` (auto-committing) or a
 * `sql.Tx` (inside a caller's transaction). Every persistence / query-executing
 * function takes a `Session` as its first argument, so the same call runs
 * standalone or inside a transaction. Value-semantic; build it with
 * `orm.session` or `orm.transaction`, not directly (only the handle selected by
 * `inTx` is ever touched).
 * @field conn {sql.Connection} the connection (used when `inTx` is false)
 * @field tx {sql.Tx} the transaction (used when `inTx` is true)
 * @field inTx {bool} which handle is live
 */
export def struct Session {
    conn as sql.Connection,
    tx as sql.Tx,
    inTx as bool
};

/**
 * A session that runs each statement directly on a connection (auto-commit).
 * @param conn {sql.Connection} the open connection
 * @return {Session} an auto-committing session
 */
export func session(conn as sql.Connection) as Session {
    def s as Session;
    $s.conn = $conn;
    $s.inTx = false;
    return $s;
}

/**
 * A session that runs its statements inside a caller-managed transaction. The
 * caller owns `sql.begin` / `commit` / `rollback`; orm just executes through the
 * `Tx`. The idiom is `sql.begin` + `errdefer sql.rollback` + `orm.transaction` +
 * `sql.commit`.
 * @param tx {sql.Tx} the open transaction
 * @return {Session} a transaction-bound session
 */
export func transaction(tx as sql.Tx) as Session {
    def s as Session;
    $s.tx = $tx;
    $s.inTx = true;
    return $s;
}

# sessExec / sessQuery dispatch one statement to the session's live handle. sql's
# query / exec accept a Connection or a Tx uniformly, but Jennifer's object types
# are strict (a Tx does not satisfy an `as sql.Connection` slot), so the branch
# lives here rather than in a single polymorphic call.
func sessExec(session as Session, stmt as string, params as list of string) {
    if ($session.inTx) {
        return sql.exec($session.tx, $stmt, $params);
    }
    return sql.exec($session.conn, $stmt, $params);
}

func sessQuery(session as Session, stmt as string, params as list of string) {
    if ($session.inTx) {
        return sql.query($session.tx, $stmt, $params);
    }
    return sql.query($session.conn, $stmt, $params);
}

/**
 * One item in a SELECT projection: a plain column (`func` ""), its byte length
 * (`func` `OCTET_LENGTH`) or an aggregate (`func` one of COUNT / SUM / AVG / MIN
 * / MAX), rendered `func(column) AS alias`. Built by `orm.select` /
 * `orm.selectAs` / `orm.selectLength` / `orm.aggregate`, not directly.
 * @field func {string} the function, or "" for a plain column
 * @field column {string} the column (`"*"` for COUNT(*), `table.*` for a plain item)
 * @field alias {string} the `AS` alias; "" for a plain column without one
 */
export def struct SelectItem {
    func as string,
    column as string,
    alias as string
};

/**
 * One ORDER BY term. Built by `orm.orderBy`, not directly.
 * @field column {string} the column
 * @field dir {string} `"ASC"` or `"DESC"`
 */
export def struct Order {
    column as string,
    dir as string
};

/**
 * One JOIN clause: its kind and the `left = right` equalities. Built by
 * `orm.join` / `orm.leftJoin` / `orm.rightJoin`, not directly.
 * @field kind {string} `"INNER"`, `"LEFT"`, or `"RIGHT"`
 * @field table {string} the joined table
 * @field leftCol {string} the left join column (`table.col`)
 * @field rightCol {string} the right join column
 * @field pairs {map of string to string} more `left = right` pairs (`JoinOptions.pairs`)
 * @field columns {list of Column} the joined table's columns (`JoinOptions.schema`, or the
 *   relation's target for `joinRelation`); empty when the join knows none
 */
export def struct Join {
    kind as string,
    table as string,
    leftCol as string,
    rightCol as string,
    pairs as map of string to string,
    columns as list of Column
};

/**
 * A single WHERE condition within a `Query`; its bound value(s) live in the
 * query's `params` list (positionally). Built by `orm.where` / `orWhere` /
 * `whereIn`, not directly.
 * @field column {string} the column
 * @field op {string} the comparison operator (or `IN` / `NOT IN`)
 * @field connector {string} `"AND"` or `"OR"` - how this joins the previous condition
 * @field valueCount {int} the number of placeholders this condition consumes (1, or N for `IN`)
 */
export def struct Condition {
    column as string,
    op as string,
    connector as string,
    valueCount as int
};

/**
 * A single HAVING condition over an aggregate, its value in `havingParams`.
 * Built by `orm.having`, not directly.
 * @field func {string} the aggregate function (COUNT / SUM / AVG / MIN / MAX)
 * @field column {string} the aggregated column (or "*" for COUNT(*))
 * @field op {string} the comparison operator
 * @field connector {string} `"AND"` or `"OR"` - how this joins the previous HAVING condition
 */
export def struct Having {
    func as string,
    column as string,
    op as string,
    connector as string
};

/**
 * A composable, non-mutating SELECT query. Build it with `from` / `select` /
 * `selectAs` / `aggregate` / `where` / `orWhere` / `whereIn` / `join` / `leftJoin` /
 * `groupBy` / `having` / `orderBy` / `limit` / `offset`, then render with
 * `toSql`. Every identifier is re-validated at render time, so a hand-built
 * `Query` literal cannot bypass the injection guards.
 * @field table {string} the base table
 * @field dialect {Dialect} the SQL dialect
 * @field selects {list of SelectItem} the projection (empty = `SELECT *`)
 * @field wheres {list of Condition} the WHERE conditions
 * @field params {list of string} the bind values for the WHERE conditions
 * @field joins {list of Join} the JOIN clauses
 * @field groups {list of string} the GROUP BY columns
 * @field havings {list of Having} the HAVING conditions
 * @field havingParams {list of string} the bind values for the HAVING conditions
 * @field orders {list of Order} the ORDER BY terms
 * @field hasLimit {bool} whether a LIMIT is set
 * @field limitN {int} the LIMIT value
 * @field hasOffset {bool} whether an OFFSET is set
 * @field offsetN {int} the OFFSET value
 * @field withRelations {list of string} relation names to eager-load (consumed by `load`, ignored
 *   by `toSql`)
 * @field distinctSelect {bool} whether to render `SELECT DISTINCT`
 * @field columns {list of Column} the schema's columns (`from` copies them): their kinds pick each
 *   value's wire form in `WHERE` and each result column's record form
 * @field relationNames {list of string} the schema's relation names (`from` copies them), which
 *   `with` checks
 */
export def struct Query {
    table as string,
    dialect as Dialect,
    selects as list of SelectItem,
    wheres as list of Condition,
    params as list of string,
    joins as list of Join,
    groups as list of string,
    havings as list of Having,
    havingParams as list of string,
    orders as list of Order,
    hasLimit as bool,
    limitN as int,
    hasOffset as bool,
    offsetN as int,
    withRelations as list of string,
    distinctSelect as bool,
    columns as list of Column,
    relationNames as list of string
};

func fail(message as string) {
    throw Error{kind: "orm", message: "orm: " + $message};
}

# checkParams refuses a statement binding more values than MAX_QUERY_PARAMS:
# MySQL refuses more than 65,535 (`1390`) and PostgreSQL's limit reaches the
# caller as a driver error, so the cap is checked before any SQL is sent.
func checkParams(n as int, what as string) {
    if ($n > MAX_QUERY_PARAMS) {
        throw Error{
            kind: "limit",
            message: "orm: " + $what + " binds {$n} values, over the {MAX_QUERY_PARAMS} one " +
                "statement may (split the work, as insertMany and eager loading do)"
        };
    }
}

# checkIdent validates a column reference: bare, `table.col` or, for a
# schema-qualified table, `schema.table.col`; it throws otherwise.
# Identifiers reach the SQL text unparameterized - only `value`s bind through
# placeholders - so this is the injection guard for every non-value token.
func checkIdent(name as string, what as string) {
    if (not regex.matches('^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*){0,2}$', $name)) {
        fail($what + " must be a bare, `table.col` or `schema.table.col` identifier, got: " +
            $name);
    }
    checkParts($name, $what);
}

# checkTable validates a table name, bare or schema-qualified (`app.users`).
func checkTable(name as string, what as string) {
    if (not regex.matches('^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$', $name)) {
        fail($what + " must be a bare or `schema.table` identifier, got: " + $name);
    }
    checkParts($name, $what);
}

# checkParts applies the length limit to each part of a qualified name.
func checkParts(name as string, what as string) {
    for (def part in strings.split($name, ".")) {
        checkNameLength($part, $what);
    }
}

# checkSelectCol validates a projected column: a column reference, or every
# column of one table, `table.*` (`schema.table.*`).
func checkSelectCol(name as string, what as string) {
    if (regex.matches('^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?\.\*$', $name)) {
        checkParts(strings.trimSuffix($name, ".*"), $what);
        return;
    }
    checkIdent($name, $what);
}

# resultName is the name a result column carries for a column reference: its
# last part (`authors.id` comes back as `id`).
func resultName(ref as string) as string {
    def parts as list of string init strings.split($ref, ".");
    return $parts[len($parts) - 1];
}

# checkBare validates a bare (unqualified) identifier: a column name in DDL, a
# primary key, a relation key, an alias, an index or constraint name. A dot
# would render `CREATE TABLE users (users.id ...)` or `posts.users.id`.
func checkBare(name as string, what as string) {
    if (not regex.matches('^[A-Za-z_][A-Za-z0-9_]*$', $name)) {
        fail($what + " must be a bare identifier (letters, digits, `_`; no `.`), got: " + $name);
    }
    checkNameLength($name, $what);
}

# checkNameLength refuses a name longer than both servers keep (an identifier
# is ASCII here, so its length is its byte count).
func checkNameLength(name as string, what as string) {
    if (len($name) > MAX_NAME_LENGTH) {
        fail($what + " is {len($name)} characters, over the {MAX_NAME_LENGTH} both servers keep: " +
            $name);
    }
}

# qi renders a checked identifier for the dialect, always quoted: `"x"` on
# PostgreSQL, backticks on MySQL. Quoted, a name either server reserves
# (`groups`, `rank`, `key`) is no syntax error and PostgreSQL keeps a mixed-case
# name's case (unquoted it would create and return `authorid` for `authorId`).
# A `table.col` reference quotes each part; `*` (alone or as `table.*`) stays
# bare. checkIdent has already limited the name to letters, digits, `_` and one
# dot, so no quote character can occur.
func qi(name as string, dialect as Dialect) as string {
    if ($name == "*") {
        return $name;
    }
    def q as string init "\"";
    match ($dialect) {
        when Postgres { $q = "\""; }
        when Mysql { $q = "`"; }
    }
    def parts as list of string init [];
    for (def part in strings.split($name, ".")) {
        if ($part == "*") {
            $parts[] = $part;
        } else {
            $parts[] = $q + $part + $q;
        }
    }
    return strings.join($parts, ".");
}

# checkOp maps a comparison operator through an allowlist to its canonical form,
# throwing on anything else - the operator is interpolated raw, so it must be a
# known operator, not caller-controlled free text. IN / IS are omitted
# because they do not fit the module's single-bound-value-per-condition shape.
func checkOp(op as string) {
    def norm as string init strings.upper(strings.trim($op));
    match ($norm) {
        when "=", "!=", "<>", "<", ">", "<=", ">=", "LIKE", "NOT LIKE" { return $norm; }
        when "IN", "NOT IN" {
            fail("use orm.whereIn for an IN condition, " +
                "not a single-value where");
        }
        else {
            fail("operator not allowed: \"" + $op +
                "\" (use = != <> < > <= >= LIKE or \"NOT LIKE\")");
        }
    }
}

# checkRenderedOp is the render-time operator allowlist: the single-value set plus
# IN / NOT IN (`whereIn`), IS NULL / IS NOT NULL (`whereNull` / `whereNotNull`), and
# BETWEEN (`whereBetween`). Used by validateQuery so a hand-built Condition literal
# is still checked.
func checkRenderedOp(op as string) {
    def norm as string init strings.upper(strings.trim($op));
    match ($norm) {
        when "=", "!=", "<>", "<", ">", "<=", ">=", "LIKE", "NOT LIKE", "IN", "NOT IN", "IS NULL",
             "IS NOT NULL",
             "BETWEEN" { return $norm; }
        else { fail("operator not allowed: \"" + $op + "\""); }
    }
}

# checkColRef validates a column reference that may be the aggregate wildcard "*"
# (COUNT(*)) or an ordinary bare / `table.col` identifier.
func checkColRef(name as string, what as string) {
    if ($name == "*") {
        return;
    }
    checkIdent($name, $what);
}

# checkStar refuses `*` with any aggregate but COUNT (`SUM(*)` is a syntax
# error on both servers); fn is the canonical function.
func checkStar(fn as string, col as string) {
    if ($col == "*" and $fn != "COUNT") {
        fail("only COUNT takes \"*\"; " + $fn + " needs a column");
    }
}

# checkAggFunc maps an aggregate function through its allowlist to canonical form.
# The function name reaches the SQL unparameterized, so it must be a known token.
func checkAggFunc(fn as string) {
    def u as string init strings.upper(strings.trim($fn));
    match ($u) {
        when "COUNT", "SUM", "AVG", "MIN", "MAX" { return $u; }
        else {
            fail("aggregate function not allowed: \"" + $fn + "\" (use COUNT SUM AVG MIN or MAX)");
        }
    }
}

# checkDir validates and canonicalizes an ORDER BY direction.
func checkDir(dir as string) {
    def u as string init strings.upper(strings.trim($dir));
    if ($u == "ASC" or $u == "DESC") {
        return $u;
    }
    fail("order direction must be ASC or DESC, got: " + $dir);
}

# checkConnector validates a WHERE / HAVING connector. The constructors only ever
# set "AND" / "OR", but a hand-built Condition / Having reaches the SQL text
# verbatim, so anything else (`OR 1=1 OR`) is refused.
func checkConnector(connector as string) {
    if (not ($connector == "AND" or $connector == "OR")) {
        fail("condition connector must be AND or OR, got: " + $connector);
    }
}

# checkCount validates a LIMIT / OFFSET value (rendered into the SQL text).
func checkCount(n as int, what as string) {
    if ($n < 0) {
        fail($what + " must be >= 0, got: {$n}");
    }
}

# checkJoinKind validates and canonicalizes a JOIN kind.
func checkJoinKind(kind as string) {
    def u as string init strings.upper(strings.trim($kind));
    match ($u) {
        when "INNER", "LEFT", "RIGHT" { return $u; }
        else { fail("join kind must be INNER LEFT or RIGHT, got: " + $kind); }
    }
}

# validateQuery re-checks every identifier / operator a Query renders. The
# constructors already validate, but a caller can hand-build a `Query{...}` /
# `Condition{...}` literal and skip them; these tokens reach the SQL text
# unparameterized, so toSql re-validates them here as the injection backstop.
func validateQuery(q as Query) {
    checkTable($q.table, "table");
    for (def si in $q.selects) {
        checkSelectItem($si);
    }
    for (def j in $q.joins) {
        checkCanonical(checkJoinKind($j.kind), $j.kind, "join kind");
        checkTable($j.table, "join table");
        checkIdent($j.leftCol, "join column");
        checkIdent($j.rightCol, "join column");
        for (def k in maps.keys($j.pairs)) {
            checkIdent($k, "join column");
            checkIdent($j.pairs[$k], "join column");
        }
    }
    validateWheres($q);
    for (def g in $q.groups) {
        checkIdent($g, "group-by column");
    }
    for (def h in $q.havings) {
        checkCanonical(checkAggFunc($h.func), $h.func, "aggregate function");
        checkColRef($h.column, "having column");
        checkStar($h.func, $h.column);
        # a HAVING condition binds exactly one value, so only the single-value
        # operators fit (IN / IS NULL / BETWEEN would render broken SQL).
        checkCanonical(checkOp($h.op), $h.op, "having operator");
        checkConnector($h.connector);
    }
    if (len($q.havings) != len($q.havingParams)) {
        fail("the query has {len($q.havings)} HAVING conditions but " +
            "{len($q.havingParams)} HAVING values");
    }
    if ($q.hasLimit) {
        checkCount($q.limitN, "limit");
    }
    if ($q.hasOffset) {
        checkCount($q.offsetN, "offset");
    }
    for (def o in $q.orders) {
        checkIdent($o.column, "order-by column");
        checkCanonical(checkDir($o.dir), $o.dir, "order direction");
    }
}

# checkSelectItem re-checks one projection item: a column (`table.*` takes no
# alias), a byte length, or an aggregate.
func checkSelectItem(si as SelectItem) {
    if ($si.func == "") {
        checkSelectCol($si.column, "select column");
        if ($si.alias != "" and strings.endsWith($si.column, "*")) {
            fail("select column " + $si.column + " cannot take an alias");
        }
        if ($si.alias != "") {
            checkBare($si.alias, "select alias");
        }
        return;
    }
    if ($si.func == "OCTET_LENGTH") {
        checkIdent($si.column, "length column");
        checkBare($si.alias, "length alias");
        return;
    }
    checkCanonical(checkAggFunc($si.func), $si.func, "aggregate function");
    checkColRef($si.column, "aggregate column");
    checkStar($si.func, $si.column);
    checkBare($si.alias, "aggregate alias");
}

# checkCanonical refuses a token a hand-built Query spells differently from the
# canonical form the builders store (`in` for `IN`): the renderer compares the
# exact spelling, so a variant would render broken SQL.
func checkCanonical(canonical as string, given as string, what as string) {
    if ($canonical != $given) {
        fail($what + " must be written \"" + $canonical + "\", got: \"" + $given + "\"");
    }
}

# validateWheres checks each WHERE condition (identifier, canonical operator,
# connector) and that its valueCount fits the operator, and that the counts add
# up to the params list: the renderer numbers placeholders by valueCount, so a
# mismatch would bind values to the wrong placeholders.
func validateWheres(q as Query) {
    def total as int init 0;
    for (def c in $q.wheres) {
        checkIdent($c.column, "where column");
        def op as string init checkRenderedOp($c.op);
        checkCanonical($op, $c.op, "where operator");
        checkConnector($c.connector);
        def want as int init 1;
        if ($op == "IN" or $op == "NOT IN") {
            if ($c.valueCount < 1) {
                fail("an " + $op + " condition on " + $c.column + " needs at least one value");
            }
            $want = $c.valueCount;
        } elseif ($op == "IS NULL" or $op == "IS NOT NULL") {
            $want = 0;
        } elseif ($op == "BETWEEN") {
            $want = 2;
        }
        if ($c.valueCount != $want) {
            fail("a " + $op + " condition on " + $c.column +
                " takes {$want} values, its valueCount is {$c.valueCount}");
        }
        $total = $total + $want;
    }
    if ($total != len($q.params)) {
        fail("the WHERE conditions take {$total} values but the query has {len($q.params)} params");
    }
}

# validateSchema re-checks a Schema's identifiers, so a raw `Schema{...}` literal
# cannot inject through createTable / insert / update / find / delete.
func validateSchema(s as Schema) {
    checkTable($s.table, "table");
    checkBare($s.primaryKey, "primary-key column");
    for (def c in $s.columns) {
        checkBare($c.name, "column");
    }
}

/**
 * Start a schema for a table with its primary-key column and dialect. Add
 * columns with `orm.column`.
 * @param table {string} the table name
 * @param primaryKey {string} the primary-key column
 * @param dialect {Dialect} `orm.Dialect.Mysql` or `orm.Dialect.Postgres`
 * @return {Schema} the schema (no columns yet)
 */
export func schema(table as string, primaryKey as string, dialect as Dialect) as Schema {
    checkTable($table, "table name");
    checkBare($primaryKey, "primary-key column");
    return Schema{
        table: $table,
        columns: [],
        primaryKey: $primaryKey,
        dialect: $dialect,
        relations: []
    };
}

/**
 * A copy of `s` with a column appended, its attributes from `opts`. The options
 * are checked here (and again by `createTable`): `autoIncrement` only on an
 * `Int` without a default, `maxLength` only on a `String`, `defaultNow` only on
 * a `Time`, a default valid for the kind, a foreign key's names and actions.
 * @param s {Schema} the source schema
 * @param name {string} the column name
 * @param kind {ColumnKind} the value kind (`orm.ColumnKind.Int` / `String` / `Float` / `Bool` /
 *   `Bytes` / `Time`)
 * @param opts? {ColumnOptions} the column's attributes; left out, a nullable column without any
 * @return {Schema} the extended schema
 * @throws {Error} kind "orm" for a bad name or an option the kind does not take
 */
export func column(
    s as Schema,
    name as string,
    kind as ColumnKind,
    opts? as ColumnOptions) as Schema {
    def c as Column init columnFrom($name, $kind, $opts);
    checkColumn($c);
    $s.columns[] = $c;
    return $s;
}

# columnFrom builds a Column from its options (no checks).
func columnFrom(name as string, kind as ColumnKind, opts as ColumnOptions) as Column {
    return Column{
        name: $name,
        kind: $kind,
        nullable: not $opts.notNull,
        unique: $opts.unique,
        hasDefault: $opts.hasDefault,
        default: $opts.default,
        autoIncrement: $opts.autoIncrement,
        maxLength: $opts.maxLength,
        defaultNow: $opts.defaultNow,
        references: $opts.references,
        exact: $opts.exact
    };
}

# checkColumn refuses a column whose attributes contradict its kind or each
# other, or whose default is no valid value of the kind. It needs no dialect:
# the MySQL rules (key lengths, defaults on unbounded columns) are checked where
# the DDL is rendered.
func checkColumn(c as Column) {
    checkBare($c.name, "column name");
    def col as string init "column " + $c.name;
    if ($c.maxLength < 0) {
        fail($col + ": maxLength must be >= 0 (0 is unbounded), got {$c.maxLength}");
    }
    if ($c.maxLength > 0 and $c.kind != ColumnKind.String) {
        fail($col + ": maxLength applies to a String column only");
    }
    if ($c.exact and $c.kind != ColumnKind.String) {
        fail($col + ": exact applies to a String column only");
    }
    if ($c.autoIncrement and $c.kind != ColumnKind.Int) {
        fail($col + ": autoIncrement applies to an Int column only");
    }
    if ($c.autoIncrement and ($c.hasDefault or $c.defaultNow)) {
        fail($col + ": an autoIncrement column takes no default");
    }
    if ($c.defaultNow and $c.kind != ColumnKind.Time) {
        fail($col + ": defaultNow applies to a Time column only");
    }
    if ($c.defaultNow and $c.hasDefault) {
        fail($col + ": set either defaultNow or a default, not both");
    }
    if (not $c.hasDefault and $c.default != "") {
        fail($col + ": a default needs hasDefault: true");
    }
    if ($c.hasDefault) {
        # validated for both dialects; the rendering itself is per dialect
        renderDefault($c, Dialect.Postgres);
    }
    checkForeignKey($c);
}

# checkForeignKey validates a column's `references`: both names when a table is
# given, no actions without one, the actions from their allowlist, and no
# `"set null"` on a NOT NULL column (the server would refuse the delete).
func checkForeignKey(c as Column) {
    def fk as ForeignKey init $c.references;
    if ($fk.table == "") {
        if ($fk.column != "" or $fk.onDelete != "" or $fk.onUpdate != "") {
            fail("column " + $c.name + ": a foreign key needs references.table");
        }
        return;
    }
    checkTable($fk.table, "referenced table");
    if ($fk.column == "") {
        fail("column " + $c.name + ": a foreign key needs references.column");
    }
    checkBare($fk.column, "referenced column");
    fkAction($fk.onDelete, "onDelete");
    fkAction($fk.onUpdate, "onUpdate");
    if (not $c.nullable and ($fk.onDelete == "set null" or $fk.onUpdate == "set null")) {
        fail("column " + $c.name + " is notNull, so its foreign key cannot \"set null\"");
    }
}

# fkAction maps a foreign-key action through its allowlist to its SQL spelling
# ("" for none: the server's default, NO ACTION).
func fkAction(action as string, what as string) as string {
    match ($action) {
        when "" { return ""; }
        when "cascade" { return "CASCADE"; }
        when "set null" { return "SET NULL"; }
        when "restrict" { return "RESTRICT"; }
        else {
            fail($what + " must be \"cascade\", \"set null\" or \"restrict\", got: \"" + $action +
                "\"");
        }
    }
    return "";
}

# fkClause renders `REFERENCES "t" ("c") [ON DELETE x] [ON UPDATE y]`.
func fkClause(
    refTable as string,
    refColumn as string,
    onDelete as string,
    onUpdate as string,
    dialect as Dialect) as string {
    def out as string init "REFERENCES " + qi($refTable, $dialect) + " (" +
        qi($refColumn, $dialect) +
        ")";
    def del as string init fkAction($onDelete, "onDelete");
    def upd as string init fkAction($onUpdate, "onUpdate");
    if ($del != "") {
        $out = $out + " ON DELETE " + $del;
    }
    if ($upd != "") {
        $out = $out + " ON UPDATE " + $upd;
    }
    return $out;
}

# lastColumnIndex returns the index of the most-recently-added column, throwing
# if the schema has none (a fluent setter was called before any `column`).
func lastColumnIndex(s as Schema) {
    if (len($s.columns) == 0) {
        fail("no column to decorate; call orm.column first");
    }
    return len($s.columns) - 1;
}

/**
 * A copy of `s` marking its most-recently-added column `NOT NULL`.
 * @param s {Schema} the source schema
 * @return {Schema} the schema with the last column made non-nullable
 * @deprecated use orm.column(s, name, kind, orm.ColumnOptions{...}); removed in 0.32.0
 */
export func notNull(s as Schema) as Schema {
    def out as Schema init $s;
    def idx as int init lastColumnIndex($out);
    def c as Column init $out.columns[$idx];
    $c.nullable = false;
    $out.columns[$idx] = $c;
    return $out;
}

/**
 * A copy of `s` adding a `UNIQUE` constraint to its most-recently-added column.
 * @param s {Schema} the source schema
 * @return {Schema} the schema with the last column made unique
 * @deprecated use orm.column(s, name, kind, orm.ColumnOptions{...}); removed in 0.32.0
 */
export func unique(s as Schema) as Schema {
    def out as Schema init $s;
    def idx as int init lastColumnIndex($out);
    def c as Column init $out.columns[$idx];
    $c.unique = true;
    $out.columns[$idx] = $c;
    return $out;
}

/**
 * A copy of `s` marking its most-recently-added column auto-incrementing
 * (`SERIAL` on Postgres, `AUTO_INCREMENT` on MySQL).
 * @param s {Schema} the source schema
 * @return {Schema} the schema with the last column auto-incrementing
 * @throws {Error} kind "orm" when the column is no `Int` or has a default
 * @deprecated use orm.column(s, name, kind, orm.ColumnOptions{...}); removed in 0.32.0
 */
export func autoIncrement(s as Schema) as Schema {
    def out as Schema init $s;
    def idx as int init lastColumnIndex($out);
    def c as Column init $out.columns[$idx];
    $c.autoIncrement = true;
    checkColumn($c);
    $out.columns[$idx] = $c;
    return $out;
}

/**
 * A copy of `s` giving its most-recently-added column a `DEFAULT`, in the record
 * form of its kind (see `ColumnOptions.default`).
 * @param s {Schema} the source schema
 * @param value {string} the default value (interpreted per the column kind)
 * @return {Schema} the schema with the last column defaulted
 * @throws {Error} kind "orm" for a value the kind does not take
 * @deprecated use orm.column(s, name, kind, orm.ColumnOptions{...}); removed in 0.32.0
 */
export func withDefault(s as Schema, value as string) as Schema {
    def out as Schema init $s;
    def idx as int init lastColumnIndex($out);
    def c as Column init $out.columns[$idx];
    $c.hasDefault = true;
    $c.default = $value;
    checkColumn($c);
    $out.columns[$idx] = $c;
    return $out;
}

# ---- placeholder / dialect helpers ----

# ph renders the n-th placeholder for the dialect: `?` (mysql) or `$n` (postgres).
func ph(dialect as Dialect, n as int) {
    match ($dialect) {
        when Postgres { return "${$n}"; }
        when Mysql { return "?"; }
    }
}

# sqlType maps a column to a dialect SQL type for createTable / addColumn. Both
# the kind and the dialect are enums, so each `match` is exhaustiveness-checked:
# a new ColumnKind or Dialect must be handled here before it compiles. MySQL's
# TEXT and BLOB hold 64 KB, so an unbounded value is LONGTEXT / LONGBLOB there.
func sqlType(c as Column, dialect as Dialect) as string {
    match ($c.kind) {
        when Int { return "INTEGER"; }
        when Bool { return "BOOLEAN"; }
        when String {
            if ($c.maxLength > 0) {
                return "VARCHAR({$c.maxLength})";
            }
            match ($dialect) {
                when Postgres { return "TEXT"; }
                when Mysql { return "LONGTEXT"; }
            }
        }
        when Float {
            match ($dialect) {
                when Postgres { return "DOUBLE PRECISION"; }
                when Mysql { return "DOUBLE"; }
            }
        }
        when Bytes {
            match ($dialect) {
                when Postgres { return "BYTEA"; }
                when Mysql { return "LONGBLOB"; }
            }
        }
        when Time {
            match ($dialect) {
                when Postgres { return "TIMESTAMP(6) WITH TIME ZONE"; }
                when Mysql { return "DATETIME(6)"; }
            }
        }
    }
    return "";
}

# keyBytes is a column's share of an InnoDB key, or a refusal for a column
# MySQL cannot index (an unbounded String is LONGTEXT, Bytes LONGBLOB).
func keyBytes(c as Column, what as string) as int {
    match ($c.kind) {
        when Int { return 4; }
        when Float { return 8; }
        when Bool { return 1; }
        when Time { return 8; }
        when Bytes {
            fail($what + ": column " + $c.name + " is Bytes (LONGBLOB on MySQL), which MySQL " +
                "cannot index");
        }
        when String {
            if ($c.maxLength == 0) {
                fail($what + ": column " + $c.name + " is an unbounded String (LONGTEXT on " +
                    "MySQL), which MySQL cannot index; give it ColumnOptions.maxLength");
            }
            return 4 * $c.maxLength;
        }
    }
    return 0;
}

# checkKey applies the MySQL key rules to the columns of one key: each one
# indexable, all of them together within MAX_KEY_BYTES. PostgreSQL has no such
# limit on the declared types, so it passes.
func checkKey(cols as list of Column, dialect as Dialect, what as string) {
    if ($dialect != Dialect.Mysql) {
        return;
    }
    def total as int init 0;
    for (def c in $cols) {
        $total = $total + keyBytes($c, $what);
    }
    if ($total > MAX_KEY_BYTES) {
        fail($what + " is {$total} bytes on MySQL (utf8mb4: 4 per character), over its " +
            "{MAX_KEY_BYTES}-byte key limit");
    }
}

# ---- values per kind ----

# A record holds every value as a string, in one form on both servers; the kinds
# whose wire form differs are converted here, on the way out (bindValue, for
# every value a statement binds) and on the way in (readValue, for every result
# column the schema knows).

# Bound is one bound value: its placeholder text and its wire value.
def struct Bound {
    ph as string,
    value as string
};

# kindOf is the kind of a schema column, `String` (passed through as text) for a
# name the schema does not have (an alias, another table's column).
func kindOf(cols as list of Column, name as string) as ColumnKind {
    for (def c in $cols) {
        if ($c.name == $name) {
            return $c.kind;
        }
    }
    return ColumnKind.String;
}

# RefKind is the kind of a column a query names, and whether orm knows it: a
# column of a table joined without a schema has none.
def struct RefKind {
    known as bool,
    kind as ColumnKind
};

# findKind looks a column name up in a column list.
func findKind(cols as list of Column, name as string) as RefKind {
    for (def c in $cols) {
        if ($c.name == $name) {
            return RefKind{known: true, kind: $c.kind};
        }
    }
    return RefKind{known: false, kind: ColumnKind.String};
}

# namesTable reports whether a reference's qualifier names a table: in full
# (`app.posts`) or by its last part (`posts`).
func namesTable(qual as string, table as string) as bool {
    if ($qual == $table) {
        return true;
    }
    def parts as list of string init strings.split($table, ".");
    return $qual == $parts[len($parts) - 1];
}

# refKind is the kind of a column a query names. A bare name is the query's own
# column, else a joined schema's; a qualified one (`posts.id`, `app.posts.id`)
# the column of the table it names, the query's own or a joined one. A name
# orm has no schema for (an alias, a column the schema lacks) is text, known;
# a column of a table joined without a schema is unknown, and so is a bare
# name none of the schemas has while such a join is present.
func refKind(q as Query, ref as string) as RefKind {
    def text as RefKind init RefKind{known: true, kind: ColumnKind.String};
    if (not strings.contains($ref, ".")) {
        def own as RefKind init findKind($q.columns, $ref);
        if ($own.known) {
            return $own;
        }
        def blind as bool init false;
        for (def j in $q.joins) {
            if (len($j.columns) == 0) {
                $blind = true;
            }
            def k as RefKind init findKind($j.columns, $ref);
            if ($k.known) {
                return $k;
            }
        }
        if ($blind) {
            return RefKind{known: false, kind: ColumnKind.String};
        }
        return $text;
    }
    def parts as list of string init strings.split($ref, ".");
    def qual as string init strings.join($parts[0..len($parts) - 1], ".");
    def name as string init $parts[len($parts) - 1];
    if (namesTable($qual, $q.table)) {
        return RefKind{known: true, kind: kindOf($q.columns, $name)};
    }
    for (def j in $q.joins) {
        if (namesTable($qual, $j.table)) {
            if (len($j.columns) == 0) {
                return RefKind{known: false, kind: ColumnKind.String};
            }
            return RefKind{known: true, kind: kindOf($j.columns, $name)};
        }
    }
    return $text;
}

# tableColumns is the columns orm knows of a table a query reads, its own or a
# joined one (`table.*`); empty for one joined without a schema.
func tableColumns(q as Query, table as string) as list of Column {
    if (namesTable($table, $q.table)) {
        return $q.columns;
    }
    for (def j in $q.joins) {
        if (namesTable($table, $j.table)) {
            return $j.columns;
        }
    }
    def none as list of Column init [];
    return $none;
}

# resultKinds is the kind of each result column of a query, from its
# projection: a projected column (under its alias too) and a MIN / MAX of one
# take that column's kind, a byte length is an Int, any other aggregate and a
# column orm has no schema for are text. `SELECT *` reads the query's own
# columns and each joined schema's.
func resultKinds(q as Query, cols as list of string) as list of ColumnKind {
    def byName as map of string to ColumnKind init {};
    if (len($q.selects) == 0) {
        for (def c in $q.columns) {
            $byName[$c.name] = $c.kind;
        }
        # a name two tables share is refused before any row is read
        for (def j in $q.joins) {
            for (def c in $j.columns) {
                $byName[$c.name] = $c.kind;
            }
        }
    }
    for (def si in $q.selects) {
        if ($si.func == "" and strings.endsWith($si.column, ".*")) {
            for (def c in tableColumns($q, strings.trimSuffix($si.column, ".*"))) {
                $byName[$c.name] = $c.kind;
            }
        } elseif ($si.func == "") {
            def name as string init $si.alias;
            if ($name == "") {
                $name = resultName($si.column);
            }
            $byName[$name] = refKind($q, $si.column).kind;
        } elseif ($si.func == "OCTET_LENGTH") {
            $byName[$si.alias] = ColumnKind.Int;
        } elseif ($si.func == "MIN" or $si.func == "MAX") {
            $byName[$si.alias] = refKind($q, $si.column).kind;
        } else {
            $byName[$si.alias] = ColumnKind.String;
        }
    }
    def out as list of ColumnKind init [];
    for (def c in $cols) {
        if (maps.has($byName, $c)) {
            $out[] = $byName[$c];
        } else {
            $out[] = ColumnKind.String;
        }
    }
    return $out;
}

# bindValue renders the n-th placeholder for a value of a kind and converts the
# value to its wire form: a Bytes value is decoded by the server from its
# base64 (bound as text, as every value is).
func bindValue(
    kind as ColumnKind,
    dialect as Dialect,
    n as int,
    value as string,
    col as string) as Bound {
    def p as string init ph($dialect, $n);
    if ($kind == ColumnKind.Bytes) {
        checkBase64($value, $col);
        match ($dialect) {
            when Postgres { $p = "decode(" + $p + ", 'base64')"; }
            when Mysql { $p = "FROM_BASE64(" + $p + ")"; }
        }
        return Bound{ph: $p, value: $value};
    }
    return Bound{ph: $p, value: wireValue($kind, $dialect, $value, $col)};
}

# wireValue is a record value as the dialect takes it: a Bool `1` / `0` on
# MySQL, a Time without its zone on MySQL (DATETIME holds none; orm writes UTC).
# An Int or Float value is checked first: MySQL would otherwise read `1abc` as
# 1 and match the wrong row.
func wireValue(kind as ColumnKind, dialect as Dialect, value as string, col as string) as string {
    match ($kind) {
        when Bool {
            if ($value != "true" and $value != "false") {
                fail("column " + $col + " is Bool: its value is \"true\" or \"false\", got: \"" +
                    $value + "\"");
            }
            if ($dialect == Dialect.Mysql) {
                if ($value == "true") {
                    return "1";
                }
                return "0";
            }
            return $value;
        }
        when Time {
            def t as string init checkTime($value, $col);
            if ($dialect == Dialect.Mysql) {
                return $t[0..10] + " " + $t[11..26];
            }
            return $t;
        }
        when Int {
            if (not regex.matches(INT_RE, $value)) {
                fail("column " + $col + " is Int: its value is an integer (decimal digits, an " +
                    "optional sign), got: \"" + $value + "\"");
            }
            return $value;
        }
        when Float {
            if (not regex.matches(FLOAT_RE, $value)) {
                fail("column " + $col + " is Float: its value is a decimal number (1.5, -2, " +
                    "1e-3), got: \"" + $value + "\"");
            }
            return $value;
        }
        when String { return $value; }
        when Bytes { return $value; }
    }
    return $value;
}

# checkTime accepts a Time value as orm writes and reads it, ISO 8601 in UTC
# (`Z`) with up to six fraction digits, and returns it with all six.
func checkTime(value as string, col as string) as string {
    if (not regex.matches(TIME_UTC_RE, $value)) {
        fail("column " + $col + " is Time: its value is ISO 8601 in UTC " +
            "(2026-12-17T10:00:00.000000Z), got: \"" + $value + "\"");
    }
    return normTime($value, $col);
}

# checkBase64 refuses a Bytes value that is not canonical base64.
func checkBase64(value as string, col as string) {
    try {
        encoding.fromText("base64", $value);
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
        fail("column " + $col + " is Bytes: its value is base64, got text that is not (" +
            $e.message + ")");
    }
}

# normTime renders a time the server returned (RFC 3339 with any offset, or
# MySQL's `YYYY-MM-DD HH:MM:SS.ffffff`, which orm writes in UTC) as the record
# form: UTC with six fraction digits.
func normTime(value as string, col as string) as string {
    def iso as string init $value;
    if (regex.matches(DATETIME_RE, $iso)) {
        $iso = strings.replace($iso, " ", "T") + "Z";
    }
    try {
        return utcText(time.fromIso($iso));
    } catch (e) {
        if ($e.kind != "time") {
            throw $e;
        }
        fail("column " + $col + " holds no valid time: \"" + $value + "\" (" + $e.message + ")");
    }
    return "";
}

# utcText is a time in UTC as `YYYY-MM-DDTHH:MM:SS.ffffffZ`.
func utcText(t as time.Time) as string {
    def u as time.Time init time.inZone($t, time.UTC);
    def us as int init time.nanosecond($u) // 1000;
    def micro as string init "{$us}";
    while (len($micro) < 6) {
        $micro = "0" + $micro;
    }
    return time.format($u, "%Y-%m-%dT%H:%M:%S") + "." + $micro + "Z";
}

# readValue reads a non-NULL result column in the record form of its kind.
func readValue(rows as sql.Rows, i as int, kind as ColumnKind, col as string) as string {
    match ($kind) {
        when Bytes { return encoding.toText("base64", sql.asBytes($rows, $i)); }
        when Bool {
            def b as string init sql.asString($rows, $i);
            match ($b) {
                when "true", "t", "1" { return "true"; }
                when "false", "f", "0" { return "false"; }
                else { fail("column " + $col + " is Bool but holds \"" + $b + "\""); }
            }
        }
        when Time { return normTime(sql.asString($rows, $i), $col); }
        when Int { return sql.asString($rows, $i); }
        when Float { return sql.asString($rows, $i); }
        when String { return sql.asString($rows, $i); }
    }
    return "";
}

# rowKinds is the kind of each result column, from the schema's columns.
func rowKinds(cols as list of string, schemaCols as list of Column) as list of ColumnKind {
    def out as list of ColumnKind init [];
    for (def c in $cols) {
        $out[] = kindOf($schemaCols, $c);
    }
    return $out;
}

# ---- query builder (pure) ----

/**
 * A base query selecting all rows of the schema's table.
 * @param s {Schema} the schema
 * @return {Query} the base query
 */
export func from(s as Schema) as Query {
    def names as list of string init [];
    for (def r in $s.relations) {
        $names[] = $r.name;
    }
    return Query{
        table: $s.table,
        dialect: $s.dialect,
        selects: [],
        wheres: [],
        params: [],
        joins: [],
        groups: [],
        havings: [],
        havingParams: [],
        orders: [],
        hasLimit: false,
        limitN: 0,
        hasOffset: false,
        offsetN: 0,
        withRelations: [],
        distinctSelect: false,
        columns: $s.columns,
        relationNames: $names
    };
}

# ---- projection ----

/**
 * A copy of `q` projecting only the named columns (instead of `SELECT *`).
 * Additive: call again, or combine with `selectAs` / `aggregate`. A column may
 * be qualified (`posts.title`; it comes back under its own name, `title`), and
 * `table.*` projects every column of one table of a join.
 * @param q {Query} the source query
 * @param cols {list of string} the columns to project (non-empty)
 * @return {Query} the extended query
 * @throws {Error} kind "orm" for an empty list or a bad name
 */
export func select(q as Query, cols as list of string) as Query {
    if (len($cols) == 0) {
        fail("select needs at least one column (a query without select projects every column)");
    }
    for (def c in $cols) {
        checkSelectCol($c, "select column");
        $q.selects[] = SelectItem{func: "", column: $c, alias: ""};
    }
    return $q;
}

/**
 * A copy of `q` projecting `col AS alias`: a joined table's column under a
 * name of its own, so two tables' `id` columns stay apart in the row map.
 * @param q {Query} the source query
 * @param col {string} the column (bare or qualified)
 * @param alias {string} the result-column name
 * @return {Query} the extended query
 */
export func selectAs(q as Query, col as string, alias as string) as Query {
    checkIdent($col, "select column");
    checkBare($alias, "select alias");
    $q.selects[] = SelectItem{func: "", column: $col, alias: $alias};
    return $q;
}

/**
 * A copy of `q` projecting a column's length in bytes, `OCTET_LENGTH(col) AS
 * alias` (on both servers; a `String`'s UTF-8 bytes, a `Bytes` column's bytes),
 * without fetching the value itself.
 * @param q {Query} the source query
 * @param col {string} the column (bare or qualified)
 * @param alias {string} the result-column name
 * @return {Query} the extended query
 */
export func selectLength(q as Query, col as string, alias as string) as Query {
    checkIdent($col, "length column");
    checkBare($alias, "length alias");
    $q.selects[] = SelectItem{func: "OCTET_LENGTH", column: $col, alias: $alias};
    return $q;
}

/**
 * A copy of `q` adding `COUNT(*) AS alias` to the projection.
 * @param q {Query} the source query
 * @param alias {string} the result-column alias
 * @return {Query} the extended query
 * @deprecated use `orm.aggregate(q, "COUNT", "*", alias)`, or `orm.countRows` for a row count;
 *   removed in 0.32.0
 */
export func count(q as Query, alias as string) as Query {
    $q.selects[] = aggItem("COUNT", "*", $alias);
    return $q;
}

/**
 * A copy of `q` adding `func(col) AS alias` to the projection. `func` is one of
 * `COUNT` / `SUM` / `AVG` / `MIN` / `MAX`; `col` may be `"*"` for COUNT only.
 * @param q {Query} the source query
 * @param fn {string} the aggregate function
 * @param col {string} the column (or `"*"`)
 * @param alias {string} the result-column alias
 * @return {Query} the extended query
 */
export func aggregate(q as Query, fn as string, col as string, alias as string) as Query {
    $q.selects[] = aggItem($fn, $col, $alias);
    return $q;
}

# aggItem validates and builds one aggregate projection item.
func aggItem(fn as string, col as string, alias as string) as SelectItem {
    def f as string init checkAggFunc($fn);
    checkColRef($col, "aggregate column");
    checkStar($f, $col);
    checkBare($alias, "aggregate alias");
    return SelectItem{func: $f, column: $col, alias: $alias};
}

# ---- WHERE (AND / OR / IN) ----

# whereCond validates and builds one single-value condition. Each exported
# builder appends to its own parameter's lists and returns it (the update shape),
# so `$q = orm.where($q, ...)` inside a function changes the query in place and a
# chain of N conditions costs O(N), not a copy of the params list per step.
func whereCond(col as string, op as string, connector as string) as Condition {
    checkIdent($col, "column");
    return Condition{column: $col, op: checkOp($op), connector: $connector, valueCount: 1};
}

# inCond validates and builds one IN / NOT IN condition over `values`; the
# caller appends the values to its params.
func inCond(col as string, op as string, values as list of string, conn as string) as Condition {
    checkIdent($col, "column");
    if (len($values) == 0) {
        fail("an empty value list renders `IN ()`, which is invalid SQL");
    }
    return Condition{column: $col, op: $op, connector: $conn, valueCount: len($values)};
}

/**
 * A copy of `q` with a `column op value` condition AND-joined to the rest. The
 * value binds as a parameter.
 * @param q {Query} the source query
 * @param col {string} the column
 * @param op {string} the operator (`=`, `>`, `<`, `>=`, `<=`, `!=`, `<>`, `LIKE`, `NOT LIKE`)
 * @param value {string} the value to bind
 * @return {Query} the extended query
 */
export func where(q as Query, col as string, op as string, value as string) as Query {
    $q.wheres[] = whereCond($col, $op, "AND");
    $q.params[] = $value;
    return $q;
}

/**
 * Like `where`, but OR-joined to the previous condition. SQL binds `AND` tighter
 * than `OR`, so `where(...).orWhere(...)` reads `a AND b OR c` = `(a AND b) OR c`.
 * @param q {Query} the source query
 * @param col {string} the column
 * @param op {string} the operator
 * @param value {string} the value to bind
 * @return {Query} the extended query
 */
export func orWhere(q as Query, col as string, op as string, value as string) as Query {
    $q.wheres[] = whereCond($col, $op, "OR");
    $q.params[] = $value;
    return $q;
}

/**
 * A copy of `q` with a `column IN (...)` condition AND-joined, one placeholder
 * bound per value.
 * @param q {Query} the source query
 * @param col {string} the column
 * @param values {list of string} the values (must be non-empty)
 * @return {Query} the extended query
 */
export func whereIn(q as Query, col as string, values as list of string) as Query {
    $q.wheres[] = inCond($col, "IN", $values, "AND");
    for (def v in $values) {
        $q.params[] = $v;
    }
    return $q;
}

/**
 * Like `whereIn`, but OR-joined to the previous condition.
 * @param q {Query} the source query
 * @param col {string} the column
 * @param values {list of string} the values (must be non-empty)
 * @return {Query} the extended query
 */
export func orWhereIn(q as Query, col as string, values as list of string) as Query {
    $q.wheres[] = inCond($col, "IN", $values, "OR");
    for (def v in $values) {
        $q.params[] = $v;
    }
    return $q;
}

/**
 * A copy of `q` with a `column NOT IN (...)` condition AND-joined.
 * @param q {Query} the source query
 * @param col {string} the column
 * @param values {list of string} the values (must be non-empty)
 * @return {Query} the extended query
 */
export func whereNotIn(q as Query, col as string, values as list of string) as Query {
    $q.wheres[] = inCond($col, "NOT IN", $values, "AND");
    for (def v in $values) {
        $q.params[] = $v;
    }
    return $q;
}

# nullCond validates and builds an `IS NULL` / `IS NOT NULL` condition (no bound
# value).
func nullCond(col as string, op as string) as Condition {
    checkIdent($col, "column");
    return Condition{column: $col, op: $op, connector: "AND", valueCount: 0};
}

/**
 * A copy of `q` with a `column IS NULL` condition, AND-joined.
 * @param q {Query} the source query
 * @param col {string} the column
 * @return {Query} the extended query
 */
export func whereNull(q as Query, col as string) as Query {
    $q.wheres[] = nullCond($col, "IS NULL");
    return $q;
}

/**
 * A copy of `q` with a `column IS NOT NULL` condition, AND-joined.
 * @param q {Query} the source query
 * @param col {string} the column
 * @return {Query} the extended query
 */
export func whereNotNull(q as Query, col as string) as Query {
    $q.wheres[] = nullCond($col, "IS NOT NULL");
    return $q;
}

/**
 * A copy of `q` with a `column BETWEEN lo AND hi` condition, AND-joined. Both
 * bounds bind as parameters.
 * @param q {Query} the source query
 * @param col {string} the column
 * @param lo {string} the lower bound (inclusive)
 * @param hi {string} the upper bound (inclusive)
 * @return {Query} the extended query
 */
export func whereBetween(q as Query, col as string, lo as string, hi as string) as Query {
    checkIdent($col, "column");
    $q.wheres[] = Condition{column: $col, op: "BETWEEN", connector: "AND", valueCount: 2};
    $q.params[] = $lo;
    $q.params[] = $hi;
    return $q;
}

# ---- GROUP BY / HAVING ----

/**
 * A copy of `q` grouping by the named columns.
 * @param q {Query} the source query
 * @param cols {list of string} the GROUP BY columns
 * @return {Query} the extended query
 */
export func groupBy(q as Query, cols as list of string) as Query {
    for (def c in $cols) {
        checkIdent($c, "group-by column");
        $q.groups[] = $c;
    }
    return $q;
}

# havingCond validates and builds one HAVING condition over an aggregate.
func havingCond(fn as string, col as string, op as string, connector as string) as Having {
    def f as string init checkAggFunc($fn);
    checkColRef($col, "having column");
    checkStar($f, $col);
    return Having{func: $f, column: $col, op: checkOp($op), connector: $connector};
}

/**
 * A copy of `q` with a HAVING condition over an aggregate (`func(col) op value`),
 * AND-joined. HAVING filters groups, so it is used with `groupBy` / `aggregate`.
 * @param q {Query} the source query
 * @param fn {string} the aggregate function (COUNT / SUM / AVG / MIN / MAX)
 * @param col {string} the aggregated column (or `"*"`)
 * @param op {string} the operator
 * @param value {string} the value: a number for COUNT / SUM / AVG, one of the
 *     column's kind for MIN / MAX (checked when the query is rendered)
 * @return {Query} the extended query
 */
export func having(
    q as Query,
    fn as string,
    col as string,
    op as string,
    value as string) as Query {
    $q.havings[] = havingCond($fn, $col, $op, "AND");
    $q.havingParams[] = $value;
    return $q;
}

/**
 * Like `having`, but OR-joined to the previous HAVING condition.
 * @param q {Query} the source query
 * @param fn {string} the aggregate function
 * @param col {string} the aggregated column (or `"*"`)
 * @param op {string} the operator
 * @param value {string} the value: a number for COUNT / SUM / AVG, one of the
 *     column's kind for MIN / MAX (checked when the query is rendered)
 * @return {Query} the extended query
 */
export func orHaving(
    q as Query,
    fn as string,
    col as string,
    op as string,
    value as string) as Query {
    $q.havings[] = havingCond($fn, $col, $op, "OR");
    $q.havingParams[] = $value;
    return $q;
}

# ---- ORDER / LIMIT / OFFSET ----

/**
 * A copy of `q` with an ORDER BY term added.
 * @param q {Query} the source query
 * @param col {string} the column
 * @param dir {string} `"asc"` or `"desc"`
 * @return {Query} the extended query
 */
export func orderBy(q as Query, col as string, dir as string) as Query {
    checkIdent($col, "order-by column");
    $q.orders[] = Order{column: $col, dir: checkDir($dir)};
    return $q;
}

/**
 * A copy of `q` with a LIMIT.
 * @param q {Query} the source query
 * @param n {int} the row limit (>= 0; negative throws kind `orm`)
 * @return {Query} the extended query
 */
export func limit(q as Query, n as int) as Query {
    checkCount($n, "limit");
    def out as Query init $q;
    $out.hasLimit = true;
    $out.limitN = $n;
    return $out;
}

/**
 * A copy of `q` with an OFFSET.
 * @param q {Query} the source query
 * @param n {int} the row offset (>= 0; negative throws kind `orm`)
 * @return {Query} the extended query
 */
export func offset(q as Query, n as int) as Query {
    checkCount($n, "offset");
    def out as Query init $q;
    $out.hasOffset = true;
    $out.offsetN = $n;
    return $out;
}

/**
 * A copy of `q` rendered as `SELECT DISTINCT ...`.
 * @param q {Query} the source query
 * @return {Query} the query with DISTINCT set
 */
export func distinct(q as Query) as Query {
    def out as Query init $q;
    $out.distinctSelect = true;
    return $out;
}

/**
 * A copy of `q` with `LIMIT` / `OFFSET` set for a 1-based page: page `pageNum` of
 * `pageSize` rows (page 1 starts at offset 0).
 * @param q {Query} the source query
 * @param pageNum {int} the 1-based page number
 * @param pageSize {int} the rows per page
 * @return {Query} the paginated query
 */
export func page(q as Query, pageNum as int, pageSize as int) as Query {
    if ($pageNum < 1) {
        fail("page number must be >= 1");
    }
    if ($pageSize < 1) {
        fail("page size must be >= 1");
    }
    if ($pageSize > MAX_PAGE_SIZE) {
        throw Error{
            kind: "limit",
            message: "orm: page size {$pageSize} exceeds the maximum of {MAX_PAGE_SIZE}"
        };
    }
    if ($pageNum - 1 > math.MAX_INT // $pageSize) {
        fail("page {$pageNum} of {$pageSize} rows starts past the largest offset");
    }
    return limit(offset($q, ($pageNum - 1) * $pageSize), $pageSize);
}

# ---- JOIN ----

# joinItem validates and builds a typed join clause.
func joinItem(
    q as Query,
    kind as string,
    table as string,
    leftCol as string,
    rightCol as string,
    opts as JoinOptions) as Join {
    checkTable($table, "join table");
    checkIdent($leftCol, "join column");
    checkIdent($rightCol, "join column");
    for (def k in maps.keys($opts.pairs)) {
        checkIdent($k, "join column");
        checkIdent($opts.pairs[$k], "join column");
    }
    def cols as list of Column init [];
    if ($opts.schema.table != "") {
        validateSchema($opts.schema);
        if ($opts.schema.table != $table) {
            fail("join of " + $table + ": JoinOptions.schema is the schema of " +
                $opts.schema.table);
        }
        if ($opts.schema.dialect != $q.dialect) {
            fail("join of " + $table + ": JoinOptions.schema has another dialect than the query");
        }
        $cols = $opts.schema.columns;
    }
    return Join{
        kind: $kind,
        table: $table,
        leftCol: $leftCol,
        rightCol: $rightCol,
        pairs: $opts.pairs,
        columns: $cols
    };
}

/**
 * A copy of `q` with an INNER JOIN on `leftCol = rightCol` (and each pair of
 * `opts.pairs`, AND-joined). With `opts.schema` the joined table's column kinds
 * apply to its `where` values and result columns; without it a `where` value on
 * one of its columns throws `"orm"` (its kind is unknown) and its columns read
 * back as text.
 * @param q {Query} the source query
 * @param table {string} the table to join
 * @param leftCol {string} the left join column (`table.col`)
 * @param rightCol {string} the right join column
 * @param opts? {JoinOptions} more column pairs for `ON`, the joined table's schema; left out,
 *   the one pair and no schema
 * @return {Query} the extended query
 */
export func join(
    q as Query,
    table as string,
    leftCol as string,
    rightCol as string,
    opts? as JoinOptions) as Query {
    $q.joins[] = joinItem($q, "INNER", $table, $leftCol, $rightCol, $opts);
    return $q;
}

/**
 * A copy of `q` with a LEFT JOIN, as `join`.
 * @param q {Query} the source query
 * @param table {string} the table to join
 * @param leftCol {string} the left join column (`table.col`)
 * @param rightCol {string} the right join column
 * @param opts? {JoinOptions} more column pairs for `ON`, the joined table's schema; left out,
 *   the one pair and no schema
 * @return {Query} the extended query
 */
export func leftJoin(
    q as Query,
    table as string,
    leftCol as string,
    rightCol as string,
    opts? as JoinOptions) as Query {
    $q.joins[] = joinItem($q, "LEFT", $table, $leftCol, $rightCol, $opts);
    return $q;
}

/**
 * A copy of `q` with a RIGHT JOIN, as `join`.
 * @param q {Query} the source query
 * @param table {string} the table to join
 * @param leftCol {string} the left join column (`table.col`)
 * @param rightCol {string} the right join column
 * @param opts? {JoinOptions} more column pairs for `ON`, the joined table's schema; left out,
 *   the one pair and no schema
 * @return {Query} the extended query
 */
export func rightJoin(
    q as Query,
    table as string,
    leftCol as string,
    rightCol as string,
    opts? as JoinOptions) as Query {
    $q.joins[] = joinItem($q, "RIGHT", $table, $leftCol, $rightCol, $opts);
    return $q;
}

# ---- relations (associations) ----

# hasColumn reports whether the schema declares a column of that name.
func hasColumn(s as Schema, name as string) as bool {
    for (def c in $s.columns) {
        if ($c.name == $name) {
            return true;
        }
    }
    return false;
}

# addRelation appends one relation to a copy of the schema, validating the
# identifiers that will reach SQL (via joinRelation / eager loading) and that
# the target shares the schema's dialect.
func addRelation(s as Schema, target as Schema, rel as Relation) {
    validateSchema($target);
    if ($target.dialect != $s.dialect) {
        fail("relation \"" + $rel.name + "\": " + $target.table + " has another dialect than " +
            $s.table);
    }
    checkIdent($rel.name, "relation name");
    checkTable($rel.target, "relation target table");
    checkBare($rel.foreignKey, "relation foreign key");
    checkBare($rel.localKey, "relation local key");
    if (not ($rel.through == "")) {
        checkTable($rel.through, "relation join table");
        checkBare($rel.throughLocalKey, "relation join-table local key");
        checkBare($rel.throughTargetKey, "relation join-table target key");
    }
    for (def r in $s.relations) {
        if ($r.name == $rel.name) {
            fail("relation \"" + $rel.name + "\" is declared twice on " + $s.table);
        }
    }
    def out as Schema init $s;
    def rels as list of Relation init $out.relations;
    $rels[] = $rel;
    $out.relations = $rels;
    return $out;
}

# needColumn refuses a relation key that is no column of its table.
func needColumn(s as Schema, name as string, what as string) {
    if (not hasColumn($s, $name)) {
        fail($what + " \"" + $name + "\" is not a column of " + $s.table);
    }
}

/**
 * Declare a **belongs-to** relation: **this** table holds `foreignKey`, which
 * references the target's primary key. E.g. a post belongs to an author via
 * `posts.authorId -> authors.id`.
 * @param s {Schema} the source schema
 * @param name {string} the relation name
 * @param target {Schema} the target table's schema (its primary key, dialect and column kinds)
 * @param foreignKey {string} the foreign-key column on this table
 * @return {Schema} the schema with the relation added
 * @throws {Error} kind "orm" for a key that is no column, another dialect, or a name declared twice
 */
export func belongsTo(
    s as Schema,
    name as string,
    target as Schema,
    foreignKey as string) as Schema {
    needColumn($s, $foreignKey, "relation foreign key");
    return addRelation(
        $s,
        $target,
        Relation{
            name: $name,
            kind: RelationKind.BelongsTo,
            target: $target.table,
            foreignKey: $foreignKey,
            localKey: $target.primaryKey,
            through: "",
            throughLocalKey: "",
            throughTargetKey: "",
            targetColumns: $target.columns
        });
}

/**
 * Declare a **one-to-one** (has-one) relation: the **target** table holds `foreignKey`, which
 * references this table's primary key. E.g. a user has one profile via
 * `profiles.userId -> users.id`.
 * @param s {Schema} the source schema
 * @param name {string} the relation name
 * @param target {Schema} the target table's schema
 * @param foreignKey {string} the foreign-key column on the target table
 * @return {Schema} the schema with the relation added
 * @throws {Error} kind "orm" for a key that is no column, another dialect, or a name declared twice
 */
export func oneToOne(
    s as Schema,
    name as string,
    target as Schema,
    foreignKey as string) as Schema {
    return childRelation($s, $name, RelationKind.HasOne, $target, $foreignKey);
}

/**
 * Declare a **one-to-many** (has-many) relation: the **target** table holds `foreignKey`, which
 * references this table's primary key. E.g. an author has many posts via
 * `posts.authorId -> authors.id`.
 * @param s {Schema} the source schema
 * @param name {string} the relation name
 * @param target {Schema} the target table's schema
 * @param foreignKey {string} the foreign-key column on the target table
 * @return {Schema} the schema with the relation added
 * @throws {Error} kind "orm" for a key that is no column, another dialect, or a name declared twice
 */
export func oneToMany(
    s as Schema,
    name as string,
    target as Schema,
    foreignKey as string) as Schema {
    return childRelation($s, $name, RelationKind.HasMany, $target, $foreignKey);
}

# childRelation declares a has-one / has-many relation (the key on the target).
func childRelation(
    s as Schema,
    name as string,
    kind as RelationKind,
    target as Schema,
    foreignKey as string) as Schema {
    needColumn($target, $foreignKey, "relation foreign key");
    return addRelation(
        $s,
        $target,
        Relation{
            name: $name,
            kind: $kind,
            target: $target.table,
            foreignKey: $foreignKey,
            localKey: $s.primaryKey,
            through: "",
            throughLocalKey: "",
            throughTargetKey: "",
            targetColumns: $target.columns
        });
}

/**
 * Declare a **many-to-many** relation through a join table. E.g. a post has many
 * tags via `post_tags(postId, tagId)`: `manyToMany(s, "tags", tags,
 * "post_tags", "postId", "tagId")`. The join table's columns reference this
 * table's primary key and the target's.
 * @param s {Schema} the source schema
 * @param name {string} the relation name
 * @param target {Schema} the target table's schema
 * @param joinTable {string} the join (through) table
 * @param localFk {string} the join-table column referencing this table
 * @param targetFk {string} the join-table column referencing the target
 * @return {Schema} the schema with the relation added
 * @throws {Error} kind "orm" for a bad name, another dialect, or a name declared twice
 */
export func manyToMany(
    s as Schema,
    name as string,
    target as Schema,
    joinTable as string,
    localFk as string,
    targetFk as string) as Schema {
    return addRelation(
        $s,
        $target,
        Relation{
            name: $name,
            kind: RelationKind.ManyToMany,
            target: $target.table,
            foreignKey: $target.primaryKey,
            localKey: $s.primaryKey,
            through: $joinTable,
            throughLocalKey: $localFk,
            throughTargetKey: $targetFk,
            targetColumns: $target.columns
        });
}

# findRelation returns the named relation on the schema, throwing if absent.
func findRelation(s as Schema, name as string) {
    for (def r in $s.relations) {
        if ($r.name == $name) {
            return $r;
        }
    }
    fail("no relation named \"" + $name + "\" on " + $s.table);
    return $s.relations[0];
}

/**
 * A copy of `q` with the `JOIN`(s) that a declared relation implies - an
 * `INNER JOIN` on the correct key columns (two joins for a many-to-many, through
 * its join table). Built over the `join` primitive; the target's join carries
 * the target schema's column kinds (a many-to-many's join table has none).
 * @param q {Query} the source query
 * @param s {Schema} the schema declaring the relation
 * @param relationName {string} the relation to join
 * @return {Query} the extended query
 */
export func joinRelation(q as Query, s as Schema, relationName as string) as Query {
    def rel as Relation init findRelation($s, $relationName);
    match ($rel.kind) {
        when BelongsTo {
            return join(
                $q,
                $rel.target,
                $s.table + "." + $rel.foreignKey,
                $rel.target + "." + $rel.localKey,
                JoinOptions{schema: targetSchema($rel, $rel.localKey, $s.dialect)});
        }
        when HasOne { return joinChild($q, $s, $rel); }
        when HasMany { return joinChild($q, $s, $rel); }
        when ManyToMany {
            def q2 as Query init join(
                $q,
                $rel.through,
                $rel.through + "." + $rel.throughLocalKey,
                $s.table + "." + $rel.localKey);
            return join(
                $q2,
                $rel.target,
                $rel.through + "." + $rel.throughTargetKey,
                $rel.target + "." + $rel.foreignKey,
                JoinOptions{schema: targetSchema($rel, $rel.foreignKey, $s.dialect)});
        }
    }
}

# joinChild joins a has-one / has-many target (FK on the target references this
# table's local key).
func joinChild(q as Query, s as Schema, rel as Relation) {
    return join(
        $q,
        $rel.target,
        $rel.target + "." + $rel.foreignKey,
        $s.table + "." + $rel.localKey,
        JoinOptions{schema: targetSchema($rel, $rel.foreignKey, $s.dialect)});
}

/**
 * A copy of `q` marking a declared relation to **eager-load** with `orm.load`.
 * Additive: call again for more relations. Does not change the base SQL (`toSql`
 * ignores it); `load` runs one extra batched query per marked relation.
 * @param q {Query} the source query
 * @param relationName {string} the relation to eager-load, declared on the schema `q` is from
 * @return {Query} the extended query
 * @throws {Error} kind "orm" for a relation the query's schema does not declare, or one marked
 *   twice
 */
export func with(q as Query, relationName as string) as Query {
    if (not lists.contains($q.relationNames, $relationName)) {
        fail("no relation named \"" + $relationName + "\" on " + $q.table +
            " (declare it on the schema before orm.from)");
    }
    if (lists.contains($q.withRelations, $relationName)) {
        fail("relation \"" + $relationName + "\" is marked twice");
    }
    $q.withRelations[] = $relationName;
    return $q;
}

# ---- render ----

# renderSelects renders the projection list ("*" when the query projects nothing
# explicitly).
func renderSelects(q as Query) as string {
    if (len($q.selects) == 0) {
        return "*";
    }
    def items as list of string init [];
    for (def si in $q.selects) {
        if ($si.func == "") {
            def item as string init qi($si.column, $q.dialect);
            if ($si.alias != "") {
                $item = $item + " AS " + qi($si.alias, $q.dialect);
            }
            $items[] = $item;
        } else {
            $items[] = $si.func + "(" + qi($si.column, $q.dialect) + ") AS " +
                qi($si.alias, $q.dialect);
        }
    }
    return strings.join($items, ", ");
}

/**
 * Render a query to parameterized SQL for its dialect. Pure - the whole
 * query-builder surface is testable without a database. Every identifier and
 * operator is re-validated here (`validateQuery`), so a hand-built `Query`
 * literal that skipped the builder guards still cannot inject. On MySQL an
 * `offset` without a `limit` renders `LIMIT 18446744073709551615` before it
 * (MySQL has no `OFFSET` alone).
 * @param q {Query} the query
 * @return {Rendered} the SQL text and ordered bind values
 * @throws {Error} kind "orm" for a bad query; kind "limit" when it binds more than 60,000 values
 */
export func toSql(q as Query) as Rendered {
    validateQuery($q);
    return renderQuery($q, renderSelects($q), true);
}

# renderQuery renders a validated query with the given projection text, and
# its ORDER BY / LIMIT / OFFSET when tail is set (countRows leaves them out).
func renderQuery(q as Query, projection as string, tail as bool) as Rendered {
    checkParams(len($q.params) + len($q.havingParams), "the query");
    def prefix as string init "SELECT ";
    if ($q.distinctSelect) {
        $prefix = "SELECT DISTINCT ";
    }
    def d as Dialect init $q.dialect;
    def stmt as string init $prefix + $projection + " FROM " + qi($q.table, $d);
    def jparts as list of string init [];
    for (def j in $q.joins) {
        def on as list of string init [qi($j.leftCol, $d) + " = " + qi($j.rightCol, $d)];
        for (def k in maps.keys($j.pairs)) {
            $on[] = qi($k, $d) + " = " + qi($j.pairs[$k], $d);
        }
        $jparts[] = " " + $j.kind + " JOIN " + qi($j.table, $d) + " ON " +
            strings.join($on, " AND ");
    }
    def wh as Rendered init renderWhereClause($q, 1);
    $stmt = $stmt + strings.join($jparts, "") + $wh.sql;
    if (len($q.groups) > 0) {
        def gs as list of string init [];
        for (def g in $q.groups) {
            $gs[] = qi($g, $d);
        }
        $stmt = $stmt + " GROUP BY " + strings.join($gs, ", ");
    }
    def allParams as list of string init $wh.params;
    if (len($q.havings) > 0) {
        # HAVING placeholders continue after the WHERE ones.
        def n as int init 1 + len($q.params);
        def hparts as list of string init [];
        for (def i in 0..len($q.havings)) {
            def h as Having init $q.havings[$i];
            if ($i > 0) {
                $hparts[] = " " + $h.connector + " ";
            }
            def b as Bound init bindHaving($q, $h, $n, $q.havingParams[$i]);
            $hparts[] = $h.func + "(" + qi($h.column, $d) + ") " + $h.op + " " + $b.ph;
            $allParams[] = $b.value;
            $n = $n + 1;
        }
        $stmt = $stmt + " HAVING " + strings.join($hparts, "");
    }
    if ($tail) {
        if (len($q.orders) > 0) {
            def terms as list of string init [];
            for (def o in $q.orders) {
                $terms[] = qi($o.column, $d) + " " + $o.dir;
            }
            $stmt = $stmt + " ORDER BY " + strings.join($terms, ", ");
        }
        if ($q.hasLimit) {
            $stmt = $stmt + " LIMIT {$q.limitN}";
        } elseif ($q.hasOffset and $d == Dialect.Mysql) {
            $stmt = $stmt + " LIMIT " + MYSQL_NO_LIMIT;
        }
        if ($q.hasOffset) {
            $stmt = $stmt + " OFFSET {$q.offsetN}";
        }
    }
    return Rendered{sql: $stmt, params: $allParams};
}

# bindHaving is bindValue for a HAVING condition's value: MIN / MAX compare in
# their column's kind, COUNT / SUM / AVG with a number. A column of a table joined
# without a schema has no known kind; its value is bound as given.
func bindHaving(q as Query, h as Having, n as int, value as string) as Bound {
    if ($h.func == "MIN" or $h.func == "MAX") {
        return bindValue(refKind($q, $h.column).kind, $q.dialect, $n, $value, $h.column);
    }
    if (not regex.matches(FLOAT_RE, $value)) {
        fail("having " + $h.func + "(" + $h.column + "): its value is a number, got: \"" + $value +
            "\"");
    }
    return Bound{ph: ph($q.dialect, $n), value: $value};
}

# hasAggregate reports whether the projection holds an aggregate (whose query
# returns a row even when nothing matches, without GROUP BY).
func hasAggregate(q as Query) as bool {
    for (def si in $q.selects) {
        if ($si.func != "" and $si.func != "OCTET_LENGTH") {
            return true;
        }
    }
    return false;
}

# limitOne is q with its limit lowered to one row; a `limit(q, 0)` stays 0.
func limitOne(q as Query) as Query {
    if ($q.hasLimit and $q.limitN < 1) {
        return $q;
    }
    return limit($q, 1);
}

# ordersByAlias reports whether an ORDER BY term names a projection's alias.
func ordersByAlias(q as Query) as bool {
    for (def o in $q.orders) {
        for (def si in $q.selects) {
            if ($si.alias != "" and $si.alias == $o.column) {
                return true;
            }
        }
    }
    return false;
}

# existsSql is `exists`' statement: `SELECT 1 ... LIMIT 1`, which fetches no
# column. A projection with an aggregate is kept, since replacing it would change
# whether a row comes back, and so is a DISTINCT one with an OFFSET (which counts
# its rows) or an ORDER BY (which must be in it). Where it is replaced, an ORDER
# BY on one of its aliases goes too.
func existsSql(q as Query) as Rendered {
    def one as Query init limitOne($q);
    validateQuery($one);
    if (hasAggregate($one) or
        ($one.distinctSelect and ($one.hasOffset or len($one.orders) > 0))) {
        return renderQuery($one, renderSelects($one), true);
    }
    if (ordersByAlias($one)) {
        $one.orders = [];
    }
    return renderQuery($one, "1", true);
}

# countSql is `countRows`' statement: `SELECT COUNT(*)` over the query's FROM /
# JOIN / WHERE, without its ORDER BY / LIMIT / OFFSET. A query whose rows are
# groups or distinct values, or that aggregates, is counted as a derived table.
func countSql(q as Query) as Rendered {
    validateQuery($q);
    def d as Dialect init $q.dialect;
    if (len($q.groups) == 0 and len($q.havings) == 0 and not $q.distinctSelect and
        not hasAggregate($q)) {
        return renderQuery($q, "COUNT(*)", false);
    }
    if (len($q.selects) == 0 and len($q.joins) > 0) {
        fail("countRows: a distinct or grouped query over a join needs a projection " +
            "(orm.select / orm.selectAs): its `SELECT *` repeats the joined tables' shared " +
            "column names, which MySQL refuses in the counted derived table");
    }
    def inner as Rendered init renderQuery($q, renderSelects($q), false);
    return Rendered{
        sql: "SELECT COUNT(*) FROM (" + $inner.sql + ") AS " + qi("ormCount", $d),
        params: $inner.params
    };
}

# ---- DDL rendering helpers ----

# isIntLiteral reports whether s is an optionally-signed integer literal (the
# guard for an Int-column DEFAULT, which reaches DDL text unparameterized).
func isIntLiteral(s as string) {
    def raw as bytes init encoding.encode("utf-8", $s);
    if (len($raw) == 0) {
        return false;
    }
    def start as int init 0;
    if ($raw[0] == 43 or $raw[0] == 45) {
        $start = 1;
    }
    if ($start >= len($raw)) {
        return false;
    }
    for (def i in $start..len($raw)) {
        if ($raw[$i] < 48 or $raw[$i] > 57) {
            return false;
        }
    }
    return true;
}

# isFloatLiteral reports whether s is an optionally-signed decimal number with at
# most one dot and at least one digit (the guard for a Float-column DEFAULT).
func isFloatLiteral(s as string) {
    def raw as bytes init encoding.encode("utf-8", $s);
    if (len($raw) == 0) {
        return false;
    }
    def i as int init 0;
    if ($raw[0] == 43 or $raw[0] == 45) {
        $i = 1;
    }
    def digits as int init 0;
    def dots as int init 0;
    while ($i < len($raw)) {
        def b as int init $raw[$i];
        if ($b >= 48 and $b <= 57) {
            $digits = $digits + 1;
        } elseif ($b == 46) {
            $dots = $dots + 1;
            if ($dots > 1) {
                return false;
            }
        } else {
            return false;
        }
        $i = $i + 1;
    }
    return $digits > 0;
}

# escapeStringLiteral renders s as the body of a single-quoted SQL literal: each
# `'` is doubled. A backslash or control character is rejected, so the result is
# a safe literal in both dialects (MySQL backslash-escapes, Postgres does not) -
# a string DEFAULT can never break out of its quotes.
func escapeStringLiteral(s as string) {
    def raw as bytes init encoding.encode("utf-8", $s);
    for (def i in 0..len($raw)) {
        if ($raw[$i] == 92) {
            fail("a string DEFAULT may not contain a backslash");
        }
        if ($raw[$i] < 32) {
            fail("a string DEFAULT may not contain a control character");
        }
    }
    return strings.replace($s, "'", "''");
}

# renderDefault renders a column's DEFAULT value by kind and dialect: numeric
# literals bare (validated), booleans as TRUE / FALSE, strings as an escaped
# quoted literal, a Time as its UTC literal, Bytes (base64 in the schema, as in a
# record) as a hex literal the server decodes. Each path validates or escapes,
# so no default injects DDL. MySQL refuses a literal default on LONGTEXT
# (`1101`), so an unbounded String's default is refused there; a LONGBLOB takes
# one only as an expression, `DEFAULT (X'..')`.
func renderDefault(c as Column, dialect as Dialect) as string {
    def value as string init $c.default;
    match ($c.kind) {
        when Int {
            if (not isIntLiteral($value)) {
                fail("integer DEFAULT must be an integer literal, got: " + $value);
            }
            return $value;
        }
        when Float {
            if (not isFloatLiteral($value)) {
                fail("float DEFAULT must be a numeric literal, got: " + $value);
            }
            return $value;
        }
        when Bool {
            match ($value) {
                when "true" { return "TRUE"; }
                when "false" { return "FALSE"; }
                else {
                    fail("column " + $c.name + ": a Bool DEFAULT is \"true\" or \"false\", " +
                        "got: \"" + $value + "\"");
                }
            }
        }
        when String {
            def lit as string init "'" + escapeStringLiteral($value) + "'";
            if ($dialect == Dialect.Mysql and $c.maxLength == 0) {
                fail("column " + $c.name + ": MySQL refuses a DEFAULT on an unbounded String " +
                    "(LONGTEXT); give it ColumnOptions.maxLength");
            }
            return $lit;
        }
        when Bytes {
            checkBase64($value, $c.name);
            def hex as string init encoding.toText("hex", encoding.fromText("base64", $value));
            match ($dialect) {
                when Postgres { return "decode('" + $hex + "', 'hex')"; }
                when Mysql { return "(X'" + $hex + "')"; }
            }
        }
        when Time { return "'" + wireValue(ColumnKind.Time, $dialect, $value, $c.name) + "'"; }
    }
    return "";
}

# collateClause is an exact String's collation after its type: byte order on
# PostgreSQL ("C"), utf8mb4_0900_bin on MySQL (with its character set, which a
# database whose default is another would otherwise mismatch); "" otherwise.
# utf8mb4_0900_bin is NO PAD (MySQL 8.0.17+, MariaDB 11.4.5+): utf8mb4_bin
# would ignore trailing spaces, so `ada ` would equal `ada`. An older MariaDB
# has no such collation and refuses the statement.
func collateClause(c as Column, dialect as Dialect) as string {
    if (not $c.exact) {
        return "";
    }
    match ($dialect) {
        when Postgres { return " COLLATE \"C\""; }
        when Mysql { return " CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin"; }
    }
    return "";
}

# renderColumnDef renders one column's DDL fragment: `name TYPE [NOT NULL]
# [DEFAULT x] [UNIQUE]`, with auto-increment spelled per dialect (SERIAL replaces
# the type on Postgres; AUTO_INCREMENT follows it on MySQL). The column's foreign
# key is a separate table constraint (fkClause): MySQL ignores an inline
# REFERENCES.
func renderColumnDef(c as Column, dialect as Dialect) as string {
    checkColumn($c);
    def out as string init qi($c.name, $dialect);
    if ($c.autoIncrement) {
        match ($dialect) {
            when Postgres { $out = $out + " SERIAL"; }
            when Mysql { $out = $out + " " + sqlType($c, $dialect) + " AUTO_INCREMENT"; }
        }
    } else {
        $out = $out + " " + sqlType($c, $dialect) + collateClause($c, $dialect);
    }
    if (not $c.nullable) {
        $out = $out + " NOT NULL";
    }
    if ($c.hasDefault) {
        $out = $out + " DEFAULT " + renderDefault($c, $dialect);
    }
    if ($c.defaultNow) {
        # MySQL's CURRENT_TIMESTAMP is the session's local time, and DATETIME
        # keeps no zone; orm writes UTC, so the default is UTC too.
        match ($dialect) {
            when Postgres { $out = $out + " DEFAULT CURRENT_TIMESTAMP"; }
            when Mysql { $out = $out + " DEFAULT (UTC_TIMESTAMP(6))"; }
        }
    }
    if ($c.unique) {
        checkKey([$c], $dialect, "the unique column " + $c.name);
        $out = $out + " UNIQUE";
    }
    if ($c.references.table != "") {
        # InnoDB indexes a foreign-key column.
        checkKey([$c], $dialect, "the foreign key on " + $c.name);
    }
    return $out;
}

/**
 * The CREATE TABLE DDL for a schema, in its dialect - including each column's
 * `NOT NULL` / `DEFAULT` / `UNIQUE` / auto-increment attributes, the primary
 * key, and each column's foreign key (`FOREIGN KEY (col) REFERENCES t (c)` with
 * its `ON DELETE` / `ON UPDATE`). On MySQL every key (the primary key, a unique
 * column, a foreign-key column) must be indexable: a `String` with `maxLength`,
 * within 3,072 bytes. Run it directly or from a `sqlmigrate` migration.
 * @param s {Schema} the schema
 * @param opts? {CreateOptions} `ifNotExists`; left out, a plain `CREATE TABLE`
 * @return {string} the CREATE TABLE statement
 * @throws {Error} kind "orm" for a bad identifier or column, a `primaryKey` that
 *   names none of the columns, or a key MySQL cannot hold
 */
export func createTable(s as Schema, opts? as CreateOptions) as string {
    validateSchema($s);
    def d as Dialect init $s.dialect;
    def colDefs as list of string init [];
    def fks as list of string init [];
    def keyCols as list of Column init [];
    for (def c in $s.columns) {
        $colDefs[] = renderColumnDef($c, $d);
        if ($c.name == $s.primaryKey) {
            $keyCols[] = $c;
        }
        def fk as ForeignKey init $c.references;
        if ($fk.table != "") {
            $fks[] = "FOREIGN KEY (" + qi($c.name, $d) + ") " +
                fkClause($fk.table, $fk.column, $fk.onDelete, $fk.onUpdate, $d);
        }
    }
    if (len($keyCols) == 0) {
        fail("createTable: primary key " + $s.primaryKey + " is not a column of " + $s.table);
    }
    checkKey($keyCols, $d, "the primary key " + $s.primaryKey);
    def head as string init "CREATE TABLE ";
    if ($opts.ifNotExists) {
        $head = "CREATE TABLE IF NOT EXISTS ";
    }
    def parts as list of string init $colDefs;
    $parts[] = "PRIMARY KEY (" + qi($s.primaryKey, $d) + ")";
    for (def f in $fks) {
        $parts[] = $f;
    }
    return $head + qi($s.table, $d) + " (" + strings.join($parts, ", ") + ")";
}

# ---- standalone DDL builders (for migrations) ----

/**
 * The `DROP TABLE` DDL for a table.
 * @param table {string} the table name
 * @param dialect {Dialect} the SQL dialect (for the quoting)
 * @param opts? {DropOptions} `ifExists`; left out, a plain `DROP TABLE`
 * @return {string} the DROP TABLE statement
 */
export func dropTable(table as string, dialect as Dialect, opts? as DropOptions) as string {
    checkTable($table, "table name");
    if ($opts.ifExists) {
        return "DROP TABLE IF EXISTS " + qi($table, $dialect);
    }
    return "DROP TABLE " + qi($table, $dialect);
}

/**
 * The `ALTER TABLE ... ADD COLUMN` DDL for a new column, its whole definition
 * from `opts` as `orm.column` takes it (a foreign key as a second `ADD FOREIGN
 * KEY` action of the same statement). The MySQL key rules apply to a unique or
 * foreign-key column.
 * @param table {string} the table name
 * @param name {string} the new column name
 * @param kind {ColumnKind} the column value kind
 * @param dialect {Dialect} the SQL dialect
 * @param opts? {ColumnOptions} the column's attributes; left out, a nullable column without any
 * @return {string} the ALTER TABLE ADD COLUMN statement
 * @throws {Error} kind "orm" for a bad name or option, or a key MySQL cannot hold
 */
export func addColumn(
    table as string,
    name as string,
    kind as ColumnKind,
    dialect as Dialect,
    opts? as ColumnOptions) as string {
    checkTable($table, "table name");
    def c as Column init columnFrom($name, $kind, $opts);
    def out as string init "ALTER TABLE " + qi($table, $dialect) + " ADD COLUMN " +
        renderColumnDef($c, $dialect);
    def fk as ForeignKey init $c.references;
    if ($fk.table != "") {
        $out = $out + ", ADD FOREIGN KEY (" + qi($name, $dialect) + ") " +
            fkClause($fk.table, $fk.column, $fk.onDelete, $fk.onUpdate, $dialect);
    }
    return $out;
}

/**
 * The `ALTER TABLE ... DROP COLUMN` DDL.
 * @param table {string} the table name
 * @param name {string} the column to drop
 * @param dialect {Dialect} the SQL dialect (for the quoting)
 * @return {string} the ALTER TABLE DROP COLUMN statement
 */
export func dropColumn(table as string, name as string, dialect as Dialect) as string {
    checkTable($table, "table name");
    checkBare($name, "column name");
    return "ALTER TABLE " + qi($table, $dialect) + " DROP COLUMN " + qi($name, $dialect);
}

/**
 * The DDL that changes an existing column to a new definition: its kind, its
 * length, its collation (`exact`), `NOT NULL` and its default, from `opts` as
 * `orm.addColumn` takes them (left out, a nullable column without a default).
 * `s` is the table's schema as it is before the change: it gives the table, the
 * dialect and the column's current kind and auto-increment. PostgreSQL gets
 * `ALTER COLUMN` actions (`DROP DEFAULT` first, so a default of the old kind
 * never blocks the cast; the type with a `USING` conversion of the old values;
 * `SET` / `DROP NOT NULL`; the new `SET DEFAULT`), MySQL a `MODIFY COLUMN` with
 * the whole definition; either is one statement. A `Bytes` column changed to
 * `String` (or back) keeps the same bytes as UTF-8 text on both servers
 * (`convert_from` / `convert_to` on PostgreSQL), so invalid UTF-8 is refused by
 * the server. An auto-increment column keeps auto-incrementing only with
 * `autoIncrement: true` (`AUTO_INCREMENT` on MySQL; PostgreSQL's sequence default
 * is left alone), so leaving it out throws, as does adding it to a column that
 * has none. A constraint is not a column change: `unique` and `references` are
 * refused (`createIndex`, `addForeignKey`). The server refuses values the new
 * definition cannot hold (a longer text, a NULL).
 * @param s {Schema} the table's current schema (its column `name`, kind and auto-increment)
 * @param name {string} the column to change
 * @param kind {ColumnKind} its new value kind
 * @param opts? {ColumnOptions} its new attributes
 * @return {string} the ALTER TABLE statement
 * @throws {Error} kind "orm" for a bad name or option, a column the schema lacks, a constraint
 *   among the options, or an auto-increment dropped or added
 * @example
 *   orm.alterColumn($tokens, "user_name", orm.ColumnKind.String,
 *       orm.ColumnOptions{notNull: true, maxLength: 255, exact: true});
 *   # MySQL: ALTER TABLE `tokens` MODIFY COLUMN `user_name` VARCHAR(255) CHARACTER SET
 *   #   utf8mb4 COLLATE utf8mb4_0900_bin NOT NULL
 */
export func alterColumn(
    s as Schema,
    name as string,
    kind as ColumnKind,
    opts? as ColumnOptions) as string {
    validateSchema($s);
    checkBare($name, "column name");
    if (not hasColumn($s, $name)) {
        fail("alterColumn: \"" + $name + "\" is not a column of " + $s.table);
    }
    def old as Column;
    for (def oc in $s.columns) {
        if ($oc.name == $name) {
            $old = $oc;
        }
    }
    def c as Column init columnFrom($name, $kind, $opts);
    checkColumn($c);
    if ($c.unique or $c.references.table != "") {
        fail("alterColumn: column " + $name + ": unique and references are constraints, not a " +
            "column change (orm.createIndex, orm.addForeignKey)");
    }
    if ($old.autoIncrement and not $c.autoIncrement) {
        fail("alterColumn: column " + $name + " auto-increments; keep autoIncrement: true " +
            "(the new definition would drop it)");
    }
    if ($c.autoIncrement and not $old.autoIncrement) {
        fail("alterColumn: column " + $name + " does not auto-increment; alterColumn adds no " +
            "auto-increment to an existing column");
    }
    def dialect as Dialect init $s.dialect;
    def head as string init "ALTER TABLE " + qi($s.table, $dialect);
    if ($dialect == Dialect.Mysql) {
        return $head + " MODIFY COLUMN " + renderColumnDef($c, $dialect);
    }
    def col as string init " ALTER COLUMN " + qi($name, $dialect);
    def typ as string init sqlType($c, $dialect);
    def actions as list of string init [];
    if (not $c.autoIncrement) {
        $actions[] = $col + " DROP DEFAULT";
    }
    $actions[] = $col + " TYPE " + $typ + collateClause($c, $dialect) + " USING " +
        usingCast($old.kind, $c.kind, qi($name, $dialect), $typ);
    if ($c.nullable) {
        $actions[] = $col + " DROP NOT NULL";
    } else {
        $actions[] = $col + " SET NOT NULL";
    }
    if ($c.hasDefault) {
        $actions[] = $col + " SET DEFAULT " + renderDefault($c, $dialect);
    } elseif ($c.defaultNow) {
        $actions[] = $col + " SET DEFAULT CURRENT_TIMESTAMP";
    }
    return $head + strings.join($actions, ",");
}

# usingCast is PostgreSQL's conversion of a column's old values to its new
# type: a plain cast, but text and bytes convert as UTF-8, as MySQL's MODIFY
# does (a cast would write `\x6869` for the bytes of `hi`, and read `\x..` text
# back as hex).
func usingCast(
    oldKind as ColumnKind,
    newKind as ColumnKind,
    col as string,
    typ as string) as string {
    if ($oldKind == ColumnKind.Bytes and $newKind == ColumnKind.String) {
        return "convert_from(" + $col + ", 'UTF8')::" + $typ;
    }
    if ($oldKind == ColumnKind.String and $newKind == ColumnKind.Bytes) {
        return "convert_to(" + $col + ", 'UTF8')";
    }
    return $col + "::" + $typ;
}

/**
 * The `ALTER TABLE ... RENAME COLUMN` DDL (MySQL 8+ / MariaDB 10.5+ / Postgres
 * syntax).
 * @param table {string} the table name
 * @param fromName {string} the current column name
 * @param toName {string} the new column name
 * @param dialect {Dialect} the SQL dialect (for the quoting)
 * @return {string} the ALTER TABLE RENAME COLUMN statement
 */
export func renameColumn(
    table as string,
    fromName as string,
    toName as string,
    dialect as Dialect) as string {
    checkTable($table, "table name");
    checkBare($fromName, "column name");
    checkBare($toName, "column name");
    return "ALTER TABLE " + qi($table, $dialect) + " RENAME COLUMN " + qi($fromName, $dialect) +
        " TO " + qi($toName, $dialect);
}

/**
 * The `CREATE [UNIQUE] INDEX` DDL over one or more columns of a schema's table.
 * The schema gives the dialect and each column's kind: on MySQL the columns
 * together must be indexable within 3,072 bytes (a `String` needs `maxLength`).
 * @param s {Schema} the schema of the indexed table
 * @param name {string} the index name
 * @param columns {list of string} the indexed columns (non-empty, each a schema column)
 * @param isUnique {bool} whether the index is UNIQUE
 * @return {string} the CREATE INDEX statement
 * @throws {Error} kind "orm" for a bad name, a column the schema lacks, or a key MySQL cannot hold
 */
export func createIndex(
    s as Schema,
    name as string,
    columns as list of string,
    isUnique as bool) as string {
    validateSchema($s);
    checkBare($name, "index name");
    if (len($columns) == 0) {
        fail("createIndex needs at least one column");
    }
    def d as Dialect init $s.dialect;
    def cols as list of string init [];
    def keyCols as list of Column init [];
    for (def colName in $columns) {
        checkBare($colName, "index column");
        def found as bool init false;
        for (def c in $s.columns) {
            if ($c.name == $colName) {
                $keyCols[] = $c;
                $found = true;
            }
        }
        if (not $found) {
            fail("createIndex: \"" + $colName + "\" is not a column of " + $s.table);
        }
        $cols[] = qi($colName, $d);
    }
    checkKey($keyCols, $d, "the index " + $name);
    def kw as string init "CREATE INDEX ";
    if ($isUnique) {
        $kw = "CREATE UNIQUE INDEX ";
    }
    return $kw + qi($name, $d) + " ON " + qi($s.table, $d) + " (" + strings.join($cols, ", ") + ")";
}

/**
 * The `DROP INDEX` DDL (Postgres drops by index name; MySQL needs the table).
 * @param table {string} the table the index is on
 * @param name {string} the index name
 * @param dialect {Dialect} the SQL dialect
 * @return {string} the DROP INDEX statement
 */
export func dropIndexOn(table as string, name as string, dialect as Dialect) as string {
    checkBare($name, "index name");
    checkTable($table, "table name");
    match ($dialect) {
        when Postgres { return "DROP INDEX " + qi($name, $dialect); }
        when Mysql { return "DROP INDEX " + qi($name, $dialect) + " ON " + qi($table, $dialect); }
    }
}

/**
 * `dropIndexOn` with the index name first.
 * @param name {string} the index name
 * @param table {string} the table the index is on
 * @param dialect {Dialect} the SQL dialect
 * @return {string} the DROP INDEX statement
 * @deprecated use `orm.dropIndexOn`; removed in 0.32.0
 */
export func dropIndex(name as string, table as string, dialect as Dialect) as string {
    return dropIndexOn($table, $name, $dialect);
}

/**
 * The `ALTER TABLE ... ADD CONSTRAINT ... FOREIGN KEY` DDL.
 * @param table {string} the table carrying the foreign key
 * @param name {string} the constraint name
 * @param column {string} the local foreign-key column
 * @param refTable {string} the referenced table
 * @param refColumn {string} the referenced column
 * @param dialect {Dialect} the SQL dialect (for the quoting)
 * @param opts? {ForeignKeyOptions} `onDelete` / `onUpdate`; left out, the server's default
 * @return {string} the ALTER TABLE ADD CONSTRAINT statement
 * @throws {Error} kind "orm" for a bad name or an action other than cascade / set null / restrict
 */
export func addForeignKey(
    table as string,
    name as string,
    column as string,
    refTable as string,
    refColumn as string,
    dialect as Dialect,
    opts? as ForeignKeyOptions) as string {
    checkTable($table, "table name");
    checkBare($name, "constraint name");
    checkBare($column, "foreign-key column");
    checkTable($refTable, "referenced table");
    checkBare($refColumn, "referenced column");
    return "ALTER TABLE " + qi($table, $dialect) + " ADD CONSTRAINT " + qi($name, $dialect) +
        " FOREIGN KEY (" + qi($column, $dialect) + ") " +
        fkClause($refTable, $refColumn, $opts.onDelete, $opts.onUpdate, $dialect);
}

/**
 * The `ALTER TABLE ... DROP` foreign-key DDL (Postgres `DROP CONSTRAINT`; MySQL
 * `DROP FOREIGN KEY`).
 * @param table {string} the table name
 * @param name {string} the constraint name
 * @param dialect {Dialect} the SQL dialect
 * @return {string} the ALTER TABLE DROP statement
 */
export func dropForeignKey(table as string, name as string, dialect as Dialect) as string {
    checkTable($table, "table name");
    checkBare($name, "constraint name");
    def head as string init "ALTER TABLE " + qi($table, $dialect);
    match ($dialect) {
        when Postgres { return $head + " DROP CONSTRAINT " + qi($name, $dialect); }
        when Mysql { return $head + " DROP FOREIGN KEY " + qi($name, $dialect); }
    }
}

# ---- statement builders (pure, for CRUD) ----

# checkRecordKeys refuses a record key that names no schema column: the write
# would otherwise drop it silently (a misspelt column never reaching the table).
func checkRecordKeys(s as Schema, record as map of string to string, verb as string) {
    def known as map of string to bool init {};
    for (def c in $s.columns) {
        $known[$c.name] = true;
    }
    for (def k in maps.keys($record)) {
        if (not maps.has($known, $k)) {
            fail($verb + ": \"" + $k + "\" is not a column of " + $s.table);
        }
    }
}

# checkNulls refuses a `nulls` entry that is no schema column, that the record
# sets as well, or that is named twice.
func checkNulls(
    s as Schema,
    record as map of string to string,
    nulls as list of string,
    verb as string) {
    def seen as map of string to bool init {};
    for (def n in $nulls) {
        checkBare($n, "nulls column");
        if (not hasColumn($s, $n)) {
            fail($verb + ": nulls names \"" + $n + "\", which is not a column of " + $s.table);
        }
        if (maps.has($record, $n)) {
            fail($verb + ": \"" + $n + "\" is both set and in nulls");
        }
        if (maps.has($seen, $n)) {
            fail($verb + ": nulls names \"" + $n + "\" twice");
        }
        $seen[$n] = true;
    }
}

# buildInsert renders an INSERT for the columns present in the record, and
# NULL for those in nulls. Every key must be a schema column, and at least one
# column written.
func buildInsert(
    s as Schema,
    record as map of string to string,
    nulls as list of string) as Rendered {
    validateSchema($s);
    checkRecordKeys($s, $record, "insert");
    checkNulls($s, $record, $nulls, "insert");
    def colNames as list of string init [];
    def phList as list of string init [];
    def params as list of string init [];
    def n as int init 1;
    for (def c in $s.columns) {
        if (maps.has($record, $c.name)) {
            def b as Bound init bindValue($c.kind, $s.dialect, $n, $record[$c.name], $c.name);
            $colNames[] = qi($c.name, $s.dialect);
            $phList[] = $b.ph;
            $n = $n + 1;
            $params[] = $b.value;
        } elseif (lists.contains($nulls, $c.name)) {
            $colNames[] = qi($c.name, $s.dialect);
            $phList[] = "NULL";
        }
    }
    if (len($colNames) == 0) {
        fail("insert: the record has no columns to insert");
    }
    checkParams(len($params), "insert");
    return Rendered{
        sql: "INSERT INTO " + qi($s.table, $s.dialect) + " (" + strings.join($colNames, ", ") +
            ") VALUES (" + strings.join($phList, ", ") + ")",
        params: $params
    };
}

# buildUpdate renders an UPDATE of every non-key present column (and NULL for
# those in nulls), matched by key. Every key must be a schema column, and at
# least one besides the key written.
func buildUpdate(
    s as Schema,
    record as map of string to string,
    nulls as list of string) as Rendered {
    validateSchema($s);
    if (not maps.has($record, $s.primaryKey)) {
        fail("update: the record has no primary key (" + $s.primaryKey + ")");
    }
    checkRecordKeys($s, $record, "update");
    checkNulls($s, $record, $nulls, "update");
    def sets as list of string init [];
    def params as list of string init [];
    def n as int init 1;
    for (def c in $s.columns) {
        if ($c.name != $s.primaryKey and maps.has($record, $c.name)) {
            def b as Bound init bindValue($c.kind, $s.dialect, $n, $record[$c.name], $c.name);
            $sets[] = qi($c.name, $s.dialect) + " = " + $b.ph;
            $n = $n + 1;
            $params[] = $b.value;
        } elseif (lists.contains($nulls, $c.name)) {
            $sets[] = qi($c.name, $s.dialect) + " = NULL";
        }
    }
    if (len($sets) == 0) {
        fail("update: the record sets no column besides the primary key (" + $s.primaryKey + ")");
    }
    def key as Bound init bindValue(
        kindOf($s.columns, $s.primaryKey),
        $s.dialect,
        $n,
        $record[$s.primaryKey],
        $s.primaryKey);
    def stmt as string init "UPDATE " + qi($s.table, $s.dialect) + " SET " +
        strings.join($sets, ", ") +
        " WHERE " + qi($s.primaryKey, $s.dialect) + " = " + $key.ph;
    $params[] = $key.value;
    checkParams(len($params), "update");
    return Rendered{sql: $stmt, params: $params};
}

# buildByKey renders a `verb ... WHERE pk = ph` for find (SELECT) / delete.
func buildByKey(verb as string, s as Schema, id as string) as Rendered {
    validateSchema($s);
    def key as Bound init bindValue(
        kindOf($s.columns, $s.primaryKey),
        $s.dialect,
        1,
        $id,
        $s.primaryKey);
    def stmt as string init $verb + " FROM " + qi($s.table, $s.dialect) + " WHERE " +
        qi($s.primaryKey, $s.dialect) + " = " + $key.ph;
    return Rendered{sql: $stmt, params: [$key.value]};
}

# quoteAll renders each identifier in names for the dialect.
func quoteAll(names as list of string, dialect as Dialect) as list of string {
    def out as list of string init [];
    for (def n in $names) {
        $out[] = qi($n, $dialect);
    }
    return $out;
}

# buildUpsert renders an insert-or-update: Postgres `ON CONFLICT (...) DO UPDATE`,
# MySQL `ON DUPLICATE KEY UPDATE`. The columns written that are neither a
# conflict column nor kept are updated (DO NOTHING / a no-op when none is, or
# with doNothing). The conflict columns must be schema columns the record sets.
func buildUpsert(
    s as Schema,
    rec as map of string to string,
    keys as list of string,
    opts as UpsertOptions) as Rendered {
    validateSchema($s);
    if (len($keys) == 0) {
        fail("upsert needs at least one conflict column (the unique / primary key)");
    }
    checkRecordKeys($s, $rec, "upsert");
    checkNulls($s, $rec, $opts.nulls, "upsert");
    def keysSet as map of string to string init {};
    for (def c in $keys) {
        checkBare($c, "conflict column");
        if (not hasColumn($s, $c)) {
            fail("upsert: conflict column \"" + $c + "\" is not a column of " + $s.table);
        }
        if (not maps.has($rec, $c)) {
            fail("upsert: the record does not set the conflict column \"" + $c + "\"");
        }
        if (maps.has($keysSet, $c)) {
            fail("upsert: conflict column \"" + $c + "\" is named twice");
        }
        $keysSet[$c] = "1";
    }
    if ($opts.doNothing and len($opts.keep) > 0) {
        fail("upsert: set either keep or doNothing, not both");
    }
    for (def k in $opts.keep) {
        checkBare($k, "keep column");
        if (not hasColumn($s, $k)) {
            fail("upsert: keep names \"" + $k + "\", which is not a column of " + $s.table);
        }
    }
    def d as Dialect init $s.dialect;
    def cols as list of string init [];
    def phs as list of string init [];
    def params as list of string init [];
    def n as int init 1;
    for (def c in $s.columns) {
        if (maps.has($rec, $c.name)) {
            def b as Bound init bindValue($c.kind, $d, $n, $rec[$c.name], $c.name);
            $cols[] = $c.name;
            $phs[] = $b.ph;
            $n = $n + 1;
            $params[] = $b.value;
        } elseif (lists.contains($opts.nulls, $c.name)) {
            $cols[] = $c.name;
            $phs[] = "NULL";
        }
    }
    def sets as list of string init [];
    for (def c in $cols) {
        if (not $opts.doNothing and not maps.has($keysSet, $c) and
            not lists.contains($opts.keep, $c)) {
            $sets[] = upsertSet($c, $d);
        }
    }
    checkParams(len($params), "upsert");
    def head as string init "INSERT INTO " + qi($s.table, $d) + " (" +
        strings.join(quoteAll($cols, $d), ", ") + ") VALUES (" + strings.join($phs, ", ") + ")";
    def stmt as string init "";
    match ($d) {
        when Postgres {
            def onConflict as string init " ON CONFLICT (" +
                strings.join(quoteAll($keys, $d), ", ") +
                ")";
            if (len($sets) == 0) {
                $stmt = $head + $onConflict + " DO NOTHING";
            } else {
                $stmt = $head + $onConflict + " DO UPDATE SET " + strings.join($sets, ", ");
            }
        }
        when Mysql {
            # MySQL's VALUES(col) is deprecated since 8.0.20 for a row alias,
            # which MariaDB lacks; orm's one MySQL dialect serves both.
            if (len($sets) == 0) {
                # nothing to update: a no-op assignment, so a conflict changes
                # no row (affected 0).
                def first as string init qi($keys[0], $d);
                $stmt = $head + " ON DUPLICATE KEY UPDATE " + $first + " = " + $first;
            } else {
                $stmt = $head + " ON DUPLICATE KEY UPDATE " + strings.join($sets, ", ");
            }
        }
    }
    return Rendered{sql: $stmt, params: $params};
}

# upsertSet is one column's update from the inserted row on a conflict.
func upsertSet(c as string, d as Dialect) as string {
    match ($d) {
        when Postgres { return qi($c, $d) + " = EXCLUDED." + qi($c, $d); }
        when Mysql { return qi($c, $d) + " = VALUES(" + qi($c, $d) + ")"; }
    }
    return "";
}

# renderWhereClause renders a query's WHERE conditions as a ` WHERE ...` fragment
# and its bound values, numbering placeholders from startN ("" and no values
# when there are no conditions). Shared by toSql and updateWhere / deleteWhere;
# each value is bound for its column's kind (bindValue).
func renderWhereClause(q as Query, startN as int) as Rendered {
    def params as list of string init [];
    if (len($q.wheres) == 0) {
        return Rendered{sql: "", params: $params};
    }
    # Collect the fragments into one list and join once: growing a string per
    # condition (or per IN value) is O(n^2) for a long orWhere chain or a large
    # whereIn / batch-key set.
    def d as Dialect init $q.dialect;
    def parts as list of string init [" WHERE "];
    def n as int init $startN;
    def at as int init 0;
    for (def i in 0..len($q.wheres)) {
        def c as Condition init $q.wheres[$i];
        if ($i > 0) {
            $parts[] = " " + $c.connector + " ";
        }
        def col as string init qi($c.column, $d);
        def rk as RefKind init refKind($q, $c.column);
        if ($c.valueCount > 0 and not $rk.known) {
            fail("where on " + $c.column + ": its table is joined without a schema, so the " +
                "value's kind is unknown; pass the table's schema as JoinOptions.schema");
        }
        def kind as ColumnKind init $rk.kind;
        def phs as list of string init [];
        for (def k in 0..$c.valueCount) {
            def b as Bound init bindValue($kind, $d, $n + $k, $q.params[$at + $k], $c.column);
            $phs[] = $b.ph;
            $params[] = $b.value;
        }
        $n = $n + $c.valueCount;
        $at = $at + $c.valueCount;
        if ($c.op == "IN" or $c.op == "NOT IN") {
            $parts[] = $col + " " + $c.op + " (" + strings.join($phs, ", ") + ")";
        } elseif ($c.op == "IS NULL" or $c.op == "IS NOT NULL") {
            $parts[] = $col + " " + $c.op; # no placeholder
        } elseif ($c.op == "BETWEEN") {
            $parts[] = $col + " BETWEEN " + $phs[0] + " AND " + $phs[1];
        } else {
            $parts[] = $col + " " + $c.op + " " + $phs[0];
        }
    }
    return Rendered{sql: strings.join($parts, ""), params: $params};
}

# checkWhereOnly guards updateWhere / deleteWhere, which render only the query's
# WHERE against the schema's table. A query built for another table, or one that
# also sets a clause these statements cannot honour (a LIMIT, ORDER BY, JOIN,
# ...), is refused: running it would change rows the query never selected.
func checkWhereOnly(s as Schema, q as Query, verb as string, allRows as bool) {
    validateSchema($s);
    validateQuery($q);
    if ($q.table != $s.table) {
        fail($verb + ": the query is for table " + $q.table + ", the schema for " + $s.table);
    }
    if ($q.dialect != $s.dialect) {
        fail($verb + ": the query and the schema have different dialects");
    }
    def extra as list of string init [];
    if (len($q.selects) > 0) {
        $extra[] = "a projection (select / selectAs / aggregate)";
    }
    if ($q.distinctSelect) {
        $extra[] = "distinct";
    }
    if (len($q.joins) > 0) {
        $extra[] = "a join";
    }
    if (len($q.groups) > 0) {
        $extra[] = "groupBy";
    }
    if (len($q.havings) > 0) {
        $extra[] = "having";
    }
    if (len($q.orders) > 0) {
        $extra[] = "orderBy";
    }
    if ($q.hasLimit) {
        $extra[] = "limit";
    }
    if ($q.hasOffset) {
        $extra[] = "offset";
    }
    if (len($q.withRelations) > 0) {
        $extra[] = "with";
    }
    if (len($extra) > 0) {
        fail($verb + " applies only the query's WHERE; refusing a query that also sets " +
            strings.join($extra, ", "));
    }
    if (len($q.wheres) == 0 and not $allRows) {
        fail($verb + " needs a WHERE (refusing to change every row); add a condition to the " +
            "query, or set allRows for every row");
    }
    if (len($q.wheres) > 0 and $allRows) {
        fail($verb + ": allRows takes a query without WHERE");
    }
}

# buildUpdateWhere renders a bulk `UPDATE t SET ... WHERE ...` from an assignments
# map (and NULL for opts.nulls) and a query's WHERE (SET placeholders first,
# then WHERE placeholders).
func buildUpdateWhere(
    s as Schema,
    assignments as map of string to string,
    q as Query,
    opts as UpdateWhereOptions) as Rendered {
    checkWhereOnly($s, $q, "updateWhere", $opts.allRows);
    checkRecordKeys($s, $assignments, "updateWhere");
    checkNulls($s, $assignments, $opts.nulls, "updateWhere");
    def keys as list of string init maps.keys($assignments);
    if (len($keys) == 0 and len($opts.nulls) == 0) {
        fail("updateWhere: no assignments");
    }
    def sets as list of string init [];
    def params as list of string init [];
    def n as int init 1;
    for (def k in $keys) {
        def b as Bound init bindValue(kindOf($s.columns, $k), $s.dialect, $n, $assignments[$k], $k);
        $sets[] = qi($k, $s.dialect) + " = " + $b.ph;
        $n = $n + 1;
        $params[] = $b.value;
    }
    for (def k in $opts.nulls) {
        $sets[] = qi($k, $s.dialect) + " = NULL";
    }
    checkParams(len($params) + len($q.params), "updateWhere");
    def wh as Rendered init renderWhereClause($q, $n);
    def stmt as string init "UPDATE " + qi($s.table, $s.dialect) + " SET " +
        strings.join($sets, ", ") +
        $wh.sql;
    for (def p in $wh.params) {
        $params[] = $p;
    }
    return Rendered{sql: $stmt, params: $params};
}

# buildDeleteWhere renders a bulk `DELETE FROM t WHERE ...` from a query's WHERE.
func buildDeleteWhere(s as Schema, q as Query, allRows as bool) as Rendered {
    checkWhereOnly($s, $q, "deleteWhere", $allRows);
    checkParams(len($q.params), "deleteWhere");
    def wh as Rendered init renderWhereClause($q, 1);
    return Rendered{sql: "DELETE FROM " + qi($s.table, $s.dialect) + $wh.sql, params: $wh.params};
}

# insertColumns is the schema columns (in schema order) any of the records
# sets: the column list of a multi-row INSERT.
func insertColumns(s as Schema, records as list of map of string to string) as list of string {
    def out as list of string init [];
    for (def c in $s.columns) {
        for (def rec in $records) {
            if (maps.has($rec, $c.name)) {
                $out[] = $c.name;
                break;
            }
        }
    }
    return $out;
}

# buildInsertManyChunk renders one multi-row INSERT for a slice of records over
# `cols`: a column a record does not set is written DEFAULT.
func buildInsertManyChunk(
    s as Schema,
    cols as list of string,
    records as list of map of string to string) as Rendered {
    def rowGroups as list of string init [];
    def params as list of string init [];
    def kinds as list of ColumnKind init rowKinds($cols, $s.columns);
    def n as int init 1;
    for (def rec in $records) {
        def phs as list of string init [];
        for (def i in 0..len($cols)) {
            def c as string init $cols[$i];
            if (maps.has($rec, $c)) {
                def b as Bound init bindValue($kinds[$i], $s.dialect, $n, $rec[$c], $c);
                $phs[] = $b.ph;
                $n = $n + 1;
                $params[] = $b.value;
            } else {
                $phs[] = "DEFAULT";
            }
        }
        $rowGroups[] = "(" + strings.join($phs, ", ") + ")";
    }
    checkParams(len($params), "insertMany");
    def stmt as string init "INSERT INTO " + qi($s.table, $s.dialect) + " (" +
        strings.join(quoteAll($cols, $s.dialect), ", ") + ") VALUES " +
        strings.join($rowGroups, ", ");
    return Rendered{sql: $stmt, params: $params};
}

# ---- row mapping ----

# QueryRows is a result set with its column list, so callers can tell a NULL
# column (absent from the row map) from one the projection does not carry.
def struct QueryRows {
    cols as list of string,
    rows as list of map of string to string
};

# mapRow reads the current cursor row into a map of column name to string value,
# each column the schema knows in the record form of its kind. A NULL column is
# left out of the map, so `maps.has` tells NULL from "". The column list is
# fetched once per call - `sql.columns` is O(ncols) and only valid before the
# first `sql.next`.
func mapRow(rows as sql.Rows, schemaCols as list of Column) as map of string to string {
    def cols as list of string init sql.columns($rows);
    return mapRowCols($rows, $cols, rowKinds($cols, $schemaCols));
}

# mapRowCols is `mapRow` against an already-fetched column list and their kinds,
# so `orm.all` can hoist both out of the row loop. Accessing columns by 0-based
# index avoids the per-access name scan the string form does (sql.md: "column of
# the current row by name (string) or 0-based index (int)").
func mapRowCols(
    rows as sql.Rows,
    cols as list of string,
    kinds as list of ColumnKind) as map of string to string {
    def out as map of string to string init {};
    def n as int init len($cols);
    def i as int init 0;
    while ($i < $n) {
        if (not sql.isNull($rows, $i)) {
            $out[$cols[$i]] = readValue($rows, $i, $kinds[$i], $cols[$i]);
        }
        $i = $i + 1;
    }
    return $out;
}

# ---- CRUD ----

/**
 * Insert a record. Only the columns present in `record` are written (so an
 * auto-generated primary key is simply omitted), and those in `opts.nulls`
 * as `NULL`.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param record {map of string to string} column name -> value
 * @param opts? {WriteOptions} `nulls`; left out, no column written NULL
 * @return {sql.Result} the affected-rows / last-insert-id result
 */
export func insert(
    session as Session,
    s as Schema,
    record as map of string to string,
    opts? as WriteOptions) as sql.Result {
    def r as Rendered init buildInsert($s, $record, $opts.nulls);
    return sessExec($session, $r.sql, $r.params);
}

/**
 * Find a single row by primary-key value, or an **empty map** when no row has
 * it (as `first` and `findBy`).
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param id {string} the primary-key value
 * @return {map of string to string} the row (column name -> value), or `{}` if none
 */
export func find(session as Session, s as Schema, id as string) as map of string to string {
    def r as Rendered init buildByKey("SELECT *", $s, $id);
    def rows as sql.Rows init sessQuery($session, $r.sql, $r.params);
    defer sql.closeRows($rows);
    if (not sql.next($rows)) {
        def empty as map of string to string init {};
        return $empty;
    }
    return mapRow($rows, $s.columns);
}

/**
 * Update a record, matched by its primary-key value (which the record must
 * carry). Every other present column is written, and those in `opts.nulls`
 * set `NULL`.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param record {map of string to string} the row, including the primary key
 * @param opts? {WriteOptions} `nulls`; left out, no column set NULL
 * @return {sql.Result} the affected-rows result
 * @throws {Error} kind "orm" when the record has no primary-key value
 */
export func update(
    session as Session,
    s as Schema,
    record as map of string to string,
    opts? as WriteOptions) as sql.Result {
    def r as Rendered init buildUpdate($s, $record, $opts.nulls);
    return sessExec($session, $r.sql, $r.params);
}

/**
 * Delete a row by primary-key value.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param id {string} the primary-key value
 * @return {sql.Result} the affected-rows result
 */
export func delete(session as Session, s as Schema, id as string) as sql.Result {
    def r as Rendered init buildByKey("DELETE", $s, $id);
    return sessExec($session, $r.sql, $r.params);
}

/**
 * Run a query and return every matching row.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param q {Query} the query (from the builder)
 * @return {list of map of string to string} the rows
 * @throws {Error} kind "orm" when two result columns share a name (a join's `SELECT *`: project
 *   with `select` / `selectAs`)
 */
export func all(session as Session, q as Query) as list of map of string to string {
    return runQuery($session, $q).rows;
}

# runQuery runs a query and returns its rows with the projection's column list.
func runQuery(session as Session, q as Query) as QueryRows {
    def r as Rendered init toSql($q);
    def rows as sql.Rows init sessQuery($session, $r.sql, $r.params);
    defer sql.closeRows($rows);
    def cols as list of string init sql.columns($rows);
    checkDistinctNames($cols);
    def kinds as list of ColumnKind init resultKinds($q, $cols);
    def out as list of map of string to string init [];
    repeat {
        if (not sql.next($rows)) {
            break;
        }
        $out[] = mapRowCols($rows, $cols, $kinds);
    } until (false);
    return QueryRows{cols: $cols, rows: $out};
}

# checkDistinctNames refuses a result with two columns of one name: the row map
# would keep the last one only (a join's `SELECT *` over two `id` columns).
func checkDistinctNames(cols as list of string) {
    def seen as map of string to bool init {};
    def dups as list of string init [];
    for (def c in $cols) {
        if (maps.has($seen, $c) and not lists.contains($dups, $c)) {
            $dups[] = $c;
        }
        $seen[$c] = true;
    }
    if (len($dups) > 0) {
        fail("the result has more than one column named " + strings.join($dups, ", ") +
            "; project the columns with orm.select / orm.selectAs");
    }
}

/**
 * The number of rows a query matches: `SELECT COUNT(*)` over its tables and
 * conditions, without its `orderBy` / `limit` / `offset`. A grouped or
 * distinct query counts its groups or distinct rows.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param q {Query} the query
 * @return {int} the row count
 */
export func countRows(session as Session, q as Query) as int {
    def r as Rendered init countSql($q);
    def rows as sql.Rows init sessQuery($session, $r.sql, $r.params);
    defer sql.closeRows($rows);
    if (not sql.next($rows)) {
        fail("countRows: the count query returned no row");
    }
    return sql.asInt($rows, 0);
}

# ---- eager loading (N+1 elimination) ----

/**
 * The loaded child rows for one eager-loaded relation: a parent-key -> child-rows
 * lookup, built once from a single batched query. Internal to a `Result`; read it
 * through `orm.related` / `orm.relatedOne`, not directly.
 * @field name {string} the relation name
 * @field parentKeyColumn {string} the base-row column whose value indexes the lookup
 * @field byParentKey {map of string to list of map of string to string} parent-key value -> its
 *   child rows
 */
export def struct RelationData {
    name as string,
    parentKeyColumn as string,
    byParentKey as map of string to list of map of string to string
};

/**
 * The result of `orm.load`: the base query's rows plus the eager-loaded relations.
 * Read the base rows with `orm.rows` and a row's related rows with `orm.related`
 * (has-many / many-to-many) or `orm.relatedOne` (belongs-to / has-one).
 * @field rows {list of map of string to string} the base query's rows
 * @field relations {list of RelationData} one entry per eager-loaded relation
 */
export def struct Result {
    rows as list of map of string to string,
    relations as list of RelationData
};

# baseKeyColumn is the base-row column that supplies the IN values (and indexes
# the lookup for the accessor).
func baseKeyColumn(rel as Relation) {
    match ($rel.kind) {
        when BelongsTo { return $rel.foreignKey; }
        when HasOne { return $rel.localKey; }
        when HasMany { return $rel.localKey; }
        when ManyToMany { return $rel.localKey; }
    }
}

# childKeyColumn is the fetched-child column to group by (equals a base row's
# baseKeyColumn value, by the foreign-key relationship). A many-to-many child
# carries the join table's key under PARENT_KEY.
func childKeyColumn(rel as Relation) {
    match ($rel.kind) {
        when BelongsTo { return $rel.localKey; }
        when HasOne { return $rel.foreignKey; }
        when HasMany { return $rel.foreignKey; }
        when ManyToMany { return PARENT_KEY; }
    }
}

# distinctKeys collects the distinct non-empty values of a column across rows,
# in first-seen order (the IN-list for a batched child query).
func distinctKeys(rows as list of map of string to string, col as string) {
    def seen as map of string to string init {};
    def out as list of string init [];
    for (def r in $rows) {
        if (maps.has($r, $col)) {
            def k as string init $r[$col];
            if ($k != "" and not maps.has($seen, $k)) {
                $seen[$k] = "1";
                $out[] = $k;
            }
        }
    }
    return $out;
}

# groupRows indexes rows by a column value -> the list of rows with that value.
# Key order is first-occurrence; within-group order is input order. Appending
# through the map (`$out[$k][] = $r`) grows the group's list in place, so this
# is O(N) however skewed the keys are.
func groupRows(rows as list of map of string to string, col as string) {
    def out as map of string to list of map of string to string init {};
    for (def r in $rows) {
        def k as string init $r[$col];
        if (not maps.has($out, $k)) {
            $out[$k] = [];
        }
        $out[$k][] = $r;
    }
    return $out;
}

# targetSchema is the related table's schema as the relation keeps it: its
# columns give each related value its kind.
func targetSchema(rel as Relation, key as string, dialect as Dialect) {
    return Schema{
        table: $rel.target,
        columns: $rel.targetColumns,
        primaryKey: $key,
        dialect: $dialect,
        relations: []
    };
}

# chunkKeys splits keys into batches of at most `size`, so a batched `WHERE fk IN
# (...)` never exceeds the per-statement placeholder ceiling. An empty input
# yields no chunks (so no query runs); each chunk is non-empty.
func chunkKeys(keys as list of string, size as int) {
    def out as list of list of string init [];
    def i as int init 0;
    def total as int init len($keys);
    while ($i < $total) {
        def end as int init $i + $size;
        if ($end > $total) {
            $end = $total;
        }
        $out[] = $keys[$i..$end];
        $i = $end;
    }
    return $out;
}

# fetchChildren runs the batched query for one relation and returns the child
# rows, splitting a large key set across several `IN (...)` statements so the
# placeholder count never exceeds MAX_QUERY_PARAMS (no query when there are no
# parent keys). So eager loading stays bounded even over a huge parent set.
func fetchChildren(session as Session, schema as Schema, rel as Relation, keys as list of string) {
    def out as list of map of string to string init [];
    for (def chunk in chunkKeys($keys, MAX_QUERY_PARAMS)) {
        for (def row in all($session, childQuery($schema, $rel, $chunk))) {
            $out[] = $row;
        }
    }
    return $out;
}

# childQuery is the batched query for a single (non-empty, bounded) key chunk.
# A many-to-many selects the target's columns and the join table's key under
# PARENT_KEY, read with the parent key's kind (`SELECT *` would let a join-table
# `id` replace the target's).
func childQuery(schema as Schema, rel as Relation, keys as list of string) as Query {
    match ($rel.kind) {
        when ManyToMany {
            def target as Schema init targetSchema($rel, $rel.foreignKey, $schema.dialect);
            # the join table's schema as far as orm knows it: its key to this
            # table, of this table's key kind (the key values are in its form)
            def parent as Column;
            $parent.name = $rel.throughLocalKey;
            $parent.kind = kindOf($schema.columns, $rel.localKey);
            $parent.nullable = true;
            def through as Schema init Schema{
                table: $rel.through,
                columns: [$parent],
                primaryKey: $rel.throughLocalKey,
                dialect: $schema.dialect,
                relations: []
            };
            def q as Query init join(
                from($target),
                $rel.through,
                $rel.through + "." + $rel.throughTargetKey,
                $rel.target + "." + $rel.foreignKey,
                JoinOptions{schema: $through});
            $q.selects[] = SelectItem{func: "", column: $rel.target + ".*", alias: ""};
            $q.selects[] = SelectItem{
                func: "",
                column: $rel.through + "." + $rel.throughLocalKey,
                alias: PARENT_KEY
            };
            return whereIn($q, $rel.through + "." + $rel.throughLocalKey, $keys);
        }
        when BelongsTo { return childIn($schema, $rel, $rel.localKey, $keys); }
        when HasOne { return childIn($schema, $rel, $rel.foreignKey, $keys); }
        when HasMany { return childIn($schema, $rel, $rel.foreignKey, $keys); }
    }
}

# childIn is `SELECT * FROM target WHERE col IN (keys)` (values parameterized).
func childIn(schema as Schema, rel as Relation, col as string, keys as list of string) as Query {
    return whereIn(from(targetSchema($rel, $col, $schema.dialect)), $col, $keys);
}

# checkKeyMatch refuses fetched rows whose key the server found equal to a base
# row's though the text differs (MySQL's default collation ignores case and
# accents): the lookup by text would leave them out without a word.
func checkKeyMatch(
    schema as Schema,
    rel as Relation,
    keys as list of string,
    grouped as map of string to list of map of string to string) {
    def asked as map of string to bool init {};
    for (def k in $keys) {
        $asked[$k] = true;
    }
    def folded as map of string to string init {};
    for (def k in maps.keys($grouped)) {
        if (not maps.has($asked, $k)) {
            failKeyMatch($rel, $k);
        }
        $folded[strings.lower($k)] = $k;
    }
    # Several base rows may spell one key differently, and only one of them finds
    # it. A column that is `exact` tells the spellings apart itself, and the join
    # table's collation is not known.
    if ($schema.dialect != Dialect.Mysql or $rel.kind == RelationKind.ManyToMany) {
        return;
    }
    def col as string init childKeyColumn($rel);
    for (def c in $rel.targetColumns) {
        if ($c.name == $col and ($c.exact or $c.kind != ColumnKind.String)) {
            return;
        }
    }
    for (def k in $keys) {
        if (not maps.has($grouped, $k) and maps.has($folded, strings.lower($k))) {
            failKeyMatch($rel, $k);
        }
    }
}

func failKeyMatch(rel as Relation, key as string) {
    fail("load: relation \"" + $rel.name + "\": the database matches the key \"" + $key +
        "\" with another spelling of it (its collation ignores case or accents); make the " +
        "key columns ColumnOptions.exact, or store one spelling");
}

# loadRelation runs one relation's batched query and builds its parent-key
# lookup; a many-to-many child row loses its PARENT_KEY column there.
func loadRelation(
    session as Session,
    schema as Schema,
    rel as Relation,
    baseRows as list of map of string to string) {
    def baseCol as string init baseKeyColumn($rel);
    def childCol as string init childKeyColumn($rel);
    def keys as list of string init distinctKeys($baseRows, $baseCol);
    def children as list of map of string to string init fetchChildren(
        $session,
        $schema,
        $rel,
        $keys);
    def grouped as map of string to list of map of string to string init groupRows(
        $children,
        $childCol);
    checkKeyMatch($schema, $rel, $keys, $grouped);
    if ($rel.kind == RelationKind.ManyToMany) {
        for (def k in maps.keys($grouped)) {
            def kids as list of map of string to string init [];
            for (def kid in $grouped[$k]) {
                $kids[] = maps.delete($kid, PARENT_KEY);
            }
            $grouped[$k] = $kids;
        }
    }
    return RelationData{name: $rel.name, parentKeyColumn: $baseCol, byParentKey: $grouped};
}

# plannedQueryCount returns how many SQL statements `load` issues for the given
# base rows: 1 (base) + one per key-chunk of each eager-loaded relation (the same
# key + chunking logic `load` runs). That is 1 + R for the usual case where each
# relation's key set fits one batch, growing only when a set exceeds
# MAX_QUERY_PARAMS.
func plannedQueryCount(schema as Schema, q as Query, baseRows as list of map of string to string) {
    def n as int init 1;
    for (def relName in $q.withRelations) {
        def rel as Relation init findRelation($schema, $relName);
        def keys as list of string init distinctKeys($baseRows, baseKeyColumn($rel));
        $n = $n + len(chunkKeys($keys, MAX_QUERY_PARAMS));
    }
    return $n;
}

/**
 * Run a query and eager-load its `orm.with`-marked relations in a **fixed 1 + R**
 * queries (R = relations requested): the base query once, then **one** batched
 * `WHERE fk IN (...)` per relation - never one query per row. Returns a `Result`
 * walked by `orm.rows` / `related` / `relatedOne`. Related rows are the target
 * table's columns, read by the target schema's kinds.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param schema {Schema} the base schema (declares the relations)
 * @param q {Query} the query, with relations marked by `orm.with`
 * @return {Result} the base rows plus the eager-loaded relations
 * @throws {Error} kind "orm" when the projection lacks a relation's key, two result columns
 *   share a name, or a related row's key equals a base row's only by the database's
 *   collation (`"ABC"` and `"abc"` on MySQL)
 */
export func load(session as Session, schema as Schema, q as Query) as Result {
    def base as QueryRows init runQuery($session, $q);
    def rds as list of RelationData init [];
    for (def relName in $q.withRelations) {
        def rel as Relation init findRelation($schema, $relName);
        def keyCol as string init baseKeyColumn($rel);
        if (not lists.contains($base.cols, $keyCol)) {
            fail("relation \"" + $relName + "\" needs the \"" + $keyCol +
                "\" column in the projection (eager loading reads the relation key)");
        }
        $rds[] = loadRelation($session, $schema, $rel, $base.rows);
    }
    return Result{rows: $base.rows, relations: $rds};
}

# findRelationData returns the loaded data for a relation, throwing if it was not
# eager-loaded.
func findRelationData(result as Result, name as string) {
    for (def rd in $result.relations) {
        if ($rd.name == $name) {
            return $rd;
        }
    }
    fail("relation \"" + $name + "\" was not eager-loaded (mark it with orm.with before orm.load)");
    return $result.relations[0];
}

/**
 * The base rows of a `Result` (the same rows `orm.all` would return).
 * @param result {Result} the load result
 * @return {list of map of string to string} the base rows
 */
export func rows(result as Result) as list of map of string to string {
    return $result.rows;
}

/**
 * The eager-loaded child rows of `row` for a has-many / many-to-many relation
 * (an empty list if the row has none). No query - a lookup into the `Result`.
 * @param result {Result} the load result
 * @param row {map of string to string} one base row (from `orm.rows`)
 * @param name {string} the relation name
 * @return {list of map of string to string} the related child rows
 */
export func related(
    result as Result,
    row as map of string to string,
    name as string) as list of map of string to string {
    def rd as RelationData init findRelationData($result, $name);
    def empty as list of map of string to string init [];
    # `load` made sure the projection carries the key column, so a row without
    # it has a NULL key, which matches no related row.
    if (not maps.has($row, $rd.parentKeyColumn)) {
        return $empty;
    }
    def key as string init $row[$rd.parentKeyColumn];
    if (maps.has($rd.byParentKey, $key)) {
        return $rd.byParentKey[$key];
    }
    return $empty;
}

/**
 * The single eager-loaded row of `row` for a belongs-to / has-one relation, or an
 * **empty map** when there is none (a null / unmatched foreign key). No query.
 * @param result {Result} the load result
 * @param row {map of string to string} one base row (from `orm.rows`)
 * @param name {string} the relation name
 * @return {map of string to string} the related row, or `{}` if none
 */
export func relatedOne(
    result as Result,
    row as map of string to string,
    name as string) as map of string to string {
    def kids as list of map of string to string init related($result, $row, $name);
    if (len($kids) > 0) {
        return $kids[0];
    }
    def empty as map of string to string init {};
    return $empty;
}

# ---- write path (upsert / batch / save / returning) ----

/**
 * Insert `record`, or update the conflicting row (Postgres `ON CONFLICT (cols)
 * DO UPDATE`, MySQL `ON DUPLICATE KEY UPDATE`): every column written that is
 * neither a conflict column nor in `opts.keep` is updated. `opts.doNothing`
 * inserts only when no row conflicts (`affected` 0 tells a conflict). Each
 * conflict column must be a schema column the record sets. On MySQL any unique
 * key fires the update, whichever columns are named: there the conflict
 * columns only choose what is not updated.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param record {map of string to string} the row to insert / update
 * @param conflictCols {list of string} the conflict-target columns (unique / PK; non-empty)
 * @param opts? {UpsertOptions} `keep`, `doNothing`, `nulls`; left out, every other column updated
 * @return {sql.Result} the affected-rows result
 * @throws {Error} kind "orm" for a conflict column the schema lacks or the record does not set,
 *   or `keep` with `doNothing`
 */
export func upsert(
    session as Session,
    s as Schema,
    record as map of string to string,
    conflictCols as list of string,
    opts? as UpsertOptions) as sql.Result {
    def r as Rendered init buildUpsert($s, $record, $conflictCols, $opts);
    return sessExec($session, $r.sql, $r.params);
}

/**
 * Insert many records in multi-row `INSERT`s. The records may set different
 * columns: a column some record sets and another does not is written `DEFAULT`
 * in the other's row. A batch whose placeholder count would exceed the
 * per-statement limit is split across several `INSERT`s (never silently
 * capped); wrap the call in `orm.transaction` for all-or-nothing.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param records {list of map of string to string} the rows to insert
 * @return {int} the number of records inserted
 * @throws {Error} kind "orm" for a key that is not a column, or when no record sets any column
 */
export func insertMany(
    session as Session,
    s as Schema,
    records as list of map of string to string) as int {
    if (len($records) == 0) {
        return 0;
    }
    validateSchema($s);
    for (def rec in $records) {
        checkRecordKeys($s, $rec, "insertMany");
    }
    def cols as list of string init insertColumns($s, $records);
    if (len($cols) == 0) {
        fail("insertMany: no record has a column to insert");
    }
    def maxRows as int init MAX_QUERY_PARAMS // len($cols);
    if ($maxRows < 1) {
        $maxRows = 1;
    }
    def total as int init len($records);
    def i as int init 0;
    while ($i < $total) {
        def end as int init $i + $maxRows;
        if ($end > $total) {
            $end = $total;
        }
        def r as Rendered init buildInsertManyChunk($s, $cols, $records[$i..$end]);
        $i = $end;
        sessExec($session, $r.sql, $r.params);
    }
    return $total;
}

/**
 * Insert `record` and return its primary-key value: the generated one (Postgres
 * `RETURNING pk`; MySQL `LAST_INSERT_ID` via the result's `lastId`), or the
 * record's own when it sets the key.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param record {map of string to string} the row to insert
 * @param opts? {WriteOptions} `nulls`; left out, no column written NULL
 * @return {string} the primary-key value
 * @throws {Error} kind "orm" on MySQL when the record sets no key and the server generated none
 *   (the key is not `autoIncrement`)
 */
export func insertReturning(
    session as Session,
    s as Schema,
    record as map of string to string,
    opts? as WriteOptions) as string {
    def r as Rendered init buildInsert($s, $record, $opts.nulls);
    match ($s.dialect) {
        when Postgres {
            def stmt as string init $r.sql + " RETURNING " + qi($s.primaryKey, $s.dialect);
            def rows as sql.Rows init sessQuery($session, $stmt, $r.params);
            defer sql.closeRows($rows);
            if (not sql.next($rows)) {
                fail("insertReturning: the insert returned no row");
            }
            return readValue($rows, 0, kindOf($s.columns, $s.primaryKey), $s.primaryKey);
        }
        when Mysql {
            def res as sql.Result init sessExec($session, $r.sql, $r.params);
            if (maps.has($record, $s.primaryKey)) {
                return $record[$s.primaryKey];
            }
            if ($res.lastId == 0) {
                fail("insertReturning: the server generated no key for " + $s.table + "." +
                    $s.primaryKey + " (not autoIncrement?) and the record sets none");
            }
            return convert.toString($res.lastId);
        }
    }
}

/**
 * Bulk-update every row matching a query's `WHERE`, setting `assignments`
 * (column -> value, bound as parameters; each a schema column) and the columns
 * of `opts.nulls` to `NULL`. Refuses (kind `"orm"`) a query with no `WHERE`
 * unless `opts.allRows`, one built for another table or dialect, and one that
 * sets any other clause (projection, distinct, join, groupBy, having, orderBy,
 * limit, offset, with), which this statement could not honour.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param assignments {map of string to string} the columns to set
 * @param q {Query} the query whose `WHERE` selects the rows
 * @param opts? {UpdateWhereOptions} `nulls`, `allRows`; left out, a `WHERE` is required
 * @return {sql.Result} the affected-rows result
 */
export func updateWhere(
    session as Session,
    s as Schema,
    assignments as map of string to string,
    q as Query,
    opts? as UpdateWhereOptions) as sql.Result {
    def r as Rendered init buildUpdateWhere($s, $assignments, $q, $opts);
    return sessExec($session, $r.sql, $r.params);
}

/**
 * Bulk-delete every row matching a query's `WHERE`. Refuses (kind `"orm"`) a
 * query with no `WHERE` unless `opts.allRows` (then every row goes), one
 * built for another table or dialect, and one that sets any other clause
 * (projection, distinct, join, groupBy, having, orderBy, limit, offset, with).
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param q {Query} the query whose `WHERE` selects the rows
 * @param opts? {WhereOptions} `allRows`; left out, a `WHERE` is required
 * @return {sql.Result} the affected-rows result
 */
export func deleteWhere(
    session as Session,
    s as Schema,
    q as Query,
    opts? as WhereOptions) as sql.Result {
    def r as Rendered init buildDeleteWhere($s, $q, $opts.allRows);
    return sessExec($session, $r.sql, $r.params);
}

/**
 * Insert `record` when it carries **no** primary key, else update it (matched by
 * the primary key). A Data-Mapper convenience - still no per-row method. (A new
 * row with an explicitly-assigned primary key should use `orm.insert`.)
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param record {map of string to string} the row
 * @param opts? {WriteOptions} `nulls`; left out, no column written NULL
 * @return {sql.Result} the affected-rows result
 * @throws {Error} kind "orm" for an empty primary-key value, which would update no row
 */
export func save(
    session as Session,
    s as Schema,
    record as map of string to string,
    opts? as WriteOptions) as sql.Result {
    if (maps.has($record, $s.primaryKey)) {
        if ($record[$s.primaryKey] == "") {
            fail("save: the record's primary key (" + $s.primaryKey + ") is empty; leave it out " +
                "to insert");
        }
        return update($session, $s, $record, $opts);
    }
    return insert($session, $s, $record, $opts);
}

# ---- finders ----

/**
 * The first row a query matches (adds `LIMIT 1`, unless its limit is 0), or an
 * **empty map** when there is none.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param q {Query} the query
 * @return {map of string to string} the first row, or `{}` if none
 */
export func first(session as Session, q as Query) as map of string to string {
    def matched as list of map of string to string init all($session, limitOne($q));
    if (len($matched) > 0) {
        return $matched[0];
    }
    def empty as map of string to string init {};
    return $empty;
}

/**
 * Whether a query matches any row: `SELECT 1 ... LIMIT 1`, fetching no column
 * (a projection with an aggregate, or a `distinct` one with an `offset` or
 * `orderBy`, is kept). The query's `offset` counts, and one with `limit` 0 matches
 * no row.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param q {Query} the query
 * @return {bool} true if at least one row matches
 */
export func exists(session as Session, q as Query) as bool {
    def r as Rendered init existsSql($q);
    def rows as sql.Rows init sessQuery($session, $r.sql, $r.params);
    defer sql.closeRows($rows);
    return sql.next($rows);
}

/**
 * The first row of the schema's table where `col = value`, or `{}` if none.
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param s {Schema} the schema
 * @param col {string} the column to match
 * @param value {string} the value to match
 * @return {map of string to string} the matching row, or `{}` if none
 */
export func findBy(
    session as Session,
    s as Schema,
    col as string,
    value as string) as map of string to string {
    return first($session, where(from($s), $col, "=", $value));
}

/**
 * The values of one column across every row a query matches (the column must be
 * in the projection; the default `SELECT *` includes it). A qualified name
 * (`authors.id`) matches the result column it comes back as (`id`).
 * @param session {Session} the session (`orm.session` or `orm.transaction`)
 * @param q {Query} the query
 * @param col {string} the column to pluck
 * @return {list of string} the column's value for each matching row
 * @throws {Error} kind "orm" when the column is not in the projection or is NULL in a row
 */
export func pluck(session as Session, q as Query, col as string) as list of string {
    def res as QueryRows init runQuery($session, $q);
    def name as string init resultName($col);
    if (not lists.contains($res.cols, $name)) {
        fail("pluck: column \"" + $col + "\" is not in the result (add it to the projection)");
    }
    def out as list of string init [];
    for (def r in $res.rows) {
        if (not maps.has($r, $name)) {
            fail("pluck: column \"" + $col + "\" is NULL in a row (filter with orm.whereNotNull)");
        }
        $out[] = $r[$name];
    }
    return $out;
}
