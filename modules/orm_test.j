# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# orm_test.j - white-box tests for orm.j. Run with:
#
#     jennifer test modules/orm_test.j
#
# Covers the entire query-builder-to-SQL surface (pure string generation) for
# both dialects, offline. Live CRUD against a real database is a separate,
# DB-gated integration test (cmd/jennifer/orm_test.go), not the unit overlay.
use testing;
use sql;
use time;
use strings;
use os;
use maps;
use convert;
use math;

# A three-column schema in a chosen dialect.
func usersSchema(dialect as Dialect) {
    return column(
        column(
            column(schema("users", "id", $dialect), "id", ColumnKind.Int),
            "name",
            ColumnKind.String),
        "age",
        ColumnKind.Int);
}

func testSchemaAndColumns() {
    def s as Schema init usersSchema(Dialect.Postgres);
    testing.assertEqual($s.table, "users");
    testing.assertEqual($s.primaryKey, "id");
    testing.assertEqual(len($s.columns), 3);
    testing.assertEqual($s.columns[1].name, "name");
    testing.assertEqual($s.columns[1].kind, ColumnKind.String);
}

# An invalid dialect is now unrepresentable: `Dialect` is a closed enum, so a
# bad value like "sqlite" is a compile-time error, not a runtime throw - which is
# exactly why the old testDialectRejected / badDialect pair was removed.

func testSelectAll() {
    testing.assertEqual(toSql(from(usersSchema(Dialect.Mysql))).sql, "SELECT * FROM users");
}

func testWherePostgresPlaceholders() {
    def q as Query init where(
        where(from(usersSchema(Dialect.Postgres)), "age", ">", "18"),
        "name",
        "=",
        "ada");
    def r as Rendered init toSql($q);
    testing.assertEqual($r.sql, "SELECT * FROM users WHERE age > $1 AND name = $2");
    testing.assertEqual(len($r.params), 2);
    testing.assertEqual($r.params[0], "18");
    testing.assertEqual($r.params[1], "ada");
}

func testWhereMysqlPlaceholders() {
    def q as Query init where(
        where(from(usersSchema(Dialect.Mysql)), "age", ">", "18"),
        "name",
        "=",
        "ada");
    testing.assertEqual(toSql($q).sql, "SELECT * FROM users WHERE age > ? AND name = ?");
}

func testOrderLimitOffset() {
    def q as Query init offset(
        limit(
            orderBy(orderBy(from(usersSchema(Dialect.Postgres)), "age", "desc"), "name", "asc"),
            10),
        20);
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM users ORDER BY age DESC, name ASC LIMIT 10 OFFSET 20");
}

func testJoin() {
    def q as Query init join(
        from(usersSchema(Dialect.Mysql)),
        "orders",
        "users.id",
        "orders.userId");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM users INNER JOIN orders ON users.id = orders.`userId`");
}

func testWhereAfterJoinNumbersPlaceholders() {
    # A join has no params, so the first WHERE placeholder is still $1.
    def q as Query init where(
        join(from(usersSchema(Dialect.Postgres)), "orders", "users.id", "orders.userId"),
        "age",
        ">",
        "21");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM users INNER JOIN orders ON users.id = orders.\"userId\" WHERE age > $1");
}

func testBuilderIsNonMutating() {
    def base as Query init from(usersSchema(Dialect.Mysql));
    def withWhere as Query init where($base, "id", "=", "1");
    testing.assertEqual(len($base.wheres), 0); # original untouched
    testing.assertEqual(len($withWhere.wheres), 1);
}

# ---- statement builders (private, pure) ----

func aRecord() {
    def r as map of string to string init {};
    $r["name"] = "ada";
    $r["age"] = "36";
    return $r;
}

func testBuildInsertOmitsAbsentColumns() {
    # The record has no "id" (auto-generated), so it is left out.
    def r as Rendered init buildInsert(usersSchema(Dialect.Postgres), aRecord());
    testing.assertEqual($r.sql, "INSERT INTO users (name, age) VALUES ($1, $2)");
    testing.assertEqual(len($r.params), 2);
    testing.assertEqual($r.params[0], "ada");
}

func testBuildInsertMysql() {
    testing.assertEqual(
        buildInsert(usersSchema(Dialect.Mysql), aRecord()).sql,
        "INSERT INTO users (name, age) VALUES (?, ?)");
}

func testBuildUpdate() {
    def rec as map of string to string init aRecord();
    $rec["id"] = "7";
    def r as Rendered init buildUpdate(usersSchema(Dialect.Postgres), $rec);
    # Non-key columns SET, matched by the key last.
    testing.assertEqual($r.sql, "UPDATE users SET name = $1, age = $2 WHERE id = $3");
    testing.assertEqual($r.params[2], "7"); # the key value binds last
}

func testBuildUpdateRequiresKey() {
    testing.assertThrows("updateNoKey", "orm");
}
func updateNoKey() {
    buildUpdate(usersSchema(Dialect.Mysql), aRecord());
} # no "id"

func testBuildByKey() {
    def find as Rendered init buildByKey("SELECT *", usersSchema(Dialect.Mysql), "3");
    testing.assertEqual($find.sql, "SELECT * FROM users WHERE id = ?");
    testing.assertEqual($find.params[0], "3");
    def del as Rendered init buildByKey("DELETE", usersSchema(Dialect.Postgres), "3");
    testing.assertEqual($del.sql, "DELETE FROM users WHERE id = $1");
}

func testCreateTableDialects() {
    testing.assertEqual(
        createTable(usersSchema(Dialect.Postgres)),
        "CREATE TABLE users (id INTEGER, name TEXT, age INTEGER, PRIMARY KEY (id))");
    def s as Schema init column(schema("blobs", "id", Dialect.Mysql), "id", ColumnKind.Int);
    $s = column($s, "data", ColumnKind.Bytes);
    testing.assertContains(createTable($s), "data BLOB");
}

# A primary key that names no column would emit DDL the database refuses.
func createTableKeyNotAColumn() {
    createTable(column(schema("blobs", "id", Dialect.Mysql), "data", ColumnKind.Bytes));
}

func testCreateTableNeedsKeyColumn() {
    testing.assertThrows("createTableKeyNotAColumn", "orm");
}

# OM-002: identifiers and operators reach the SQL text unparameterized, so they
# are validated at build time. Helpers for assertThrows (called by name).
func injectOp() {
    where(from(usersSchema(Dialect.Postgres)), "id", "= 1 OR 1=1 --", "7");
}
func injectCol() {
    where(from(usersSchema(Dialect.Postgres)), "id; DROP TABLE x", "=", "7");
}
func injectOrder() {
    orderBy(from(usersSchema(Dialect.Postgres)), "1; DROP TABLE users", "asc");
}
func injectTable() {
    schema("t; DROP TABLE x", "id", Dialect.Mysql);
}
func injectJoin() {
    join(from(usersSchema(Dialect.Postgres)), "other x", "a.b", "c.d");
}

func testIdentifierAndOperatorInjectionBlocked() {
    testing.assertThrows("injectOp", "orm");
    testing.assertThrows("injectCol", "orm");
    testing.assertThrows("injectOrder", "orm");
    testing.assertThrows("injectTable", "orm");
    testing.assertThrows("injectJoin", "orm");
    # a qualified `table.col` identifier and an allowlisted operator still render
    def q as Query init where(from(usersSchema(Dialect.Postgres)), "users.name", "like", "%a%");
    testing.assertContains(toSql($q).sql, "users.name LIKE");
}

# ---- projection / aggregates / OR / IN / GROUP BY / HAVING / joins ----

func testSelectProjection() {
    def q as Query init select(from(usersSchema(Dialect.Postgres)), ["id", "name"]);
    testing.assertEqual(toSql($q).sql, "SELECT id, name FROM users");
}

func testCountAndAggregate() {
    testing.assertEqual(
        toSql(count(from(usersSchema(Dialect.Mysql)), "n")).sql,
        "SELECT COUNT(*) AS n FROM users");
    testing.assertEqual(
        toSql(aggregate(from(usersSchema(Dialect.Mysql)), "SUM", "age", "total")).sql,
        "SELECT SUM(age) AS total FROM users");
    # a plain projection column plus an aggregate render in order.
    testing.assertEqual(
        toSql(count(select(from(usersSchema(Dialect.Postgres)), ["age"]), "n")).sql,
        "SELECT age, COUNT(*) AS n FROM users");
}

func testOrWhere() {
    def r as Rendered init toSql(orWhere(
        where(from(usersSchema(Dialect.Postgres)), "age", ">", "18"),
        "name",
        "=",
        "ada"));
    testing.assertEqual($r.sql, "SELECT * FROM users WHERE age > $1 OR name = $2");
    testing.assertEqual(len($r.params), 2);
}

func testWhereIn() {
    def r as Rendered init toSql(whereIn(
        from(usersSchema(Dialect.Postgres)),
        "id",
        ["1", "2", "3"]));
    testing.assertEqual($r.sql, "SELECT * FROM users WHERE id IN ($1, $2, $3)");
    testing.assertEqual(len($r.params), 3);
    testing.assertEqual($r.params[2], "3");
    testing.assertEqual(
        toSql(whereIn(from(usersSchema(Dialect.Mysql)), "id", ["a", "b"])).sql,
        "SELECT * FROM users WHERE id IN (?, ?)");
    testing.assertEqual(
        toSql(whereNotIn(from(usersSchema(Dialect.Mysql)), "id", ["1"])).sql,
        "SELECT * FROM users WHERE id NOT IN (?)");
}

# An IN condition consumes N placeholders; a following AND continues numbering.
func testInThenAndNumbersPlaceholders() {
    def q as Query init where(
        whereIn(from(usersSchema(Dialect.Postgres)), "id", ["1", "2"]),
        "age",
        ">",
        "18");
    testing.assertEqual(toSql($q).sql, "SELECT * FROM users WHERE id IN ($1, $2) AND age > $3");
}

func testGroupByHaving() {
    def r as Rendered init toSql(having(
        groupBy(count(select(from(usersSchema(Dialect.Postgres)), ["age"]), "n"), ["age"]),
        "COUNT",
        "*",
        ">",
        "5"));
    testing.assertEqual(
        $r.sql,
        "SELECT age, COUNT(*) AS n FROM users GROUP BY age HAVING COUNT(*) > $1");
    testing.assertEqual($r.params[0], "5");
}

# WHERE params are numbered / ordered before HAVING params.
func testHavingParamsAfterWhere() {
    def r as Rendered init toSql(having(
        groupBy(where(from(usersSchema(Dialect.Postgres)), "age", ">", "18"), ["name"]),
        "COUNT",
        "*",
        ">",
        "2"));
    testing.assertEqual(
        $r.sql,
        "SELECT * FROM users WHERE age > $1 GROUP BY name HAVING COUNT(*) > $2");
    testing.assertEqual($r.params[0], "18");
    testing.assertEqual($r.params[1], "2");
}

func testLeftAndRightJoin() {
    testing.assertEqual(
        toSql(leftJoin(from(usersSchema(Dialect.Mysql)), "orders", "users.id", "orders.userId")).sql,
        "SELECT * FROM users LEFT JOIN orders ON users.id = orders.`userId`");
    testing.assertEqual(
        toSql(rightJoin(from(usersSchema(Dialect.Mysql)), "orders", "users.id", "orders.userId")).sql,
        "SELECT * FROM users RIGHT JOIN orders ON users.id = orders.`userId`");
}

# ---- render-time validation: a hand-built literal cannot inject ----

func renderInjectedWhere() {
    def bad as Query init Query{
        table: "users",
        dialect: Dialect.Postgres,
        selects: [],
        wheres: [Condition{column: "id; DROP TABLE x", op: "=", connector: "AND", valueCount: 1}],
        params: ["1"],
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
        distinctSelect: false
    };
    toSql($bad);
}
func renderInjectedTable() {
    createTable(Schema{
        table: "u; DROP TABLE x",
        columns: [],
        primaryKey: "id",
        dialect: Dialect.Mysql,
        relations: []
    });
}
func testRenderTimeValidationBlocksInjection() {
    testing.assertThrows("renderInjectedWhere", "orm");
    testing.assertThrows("renderInjectedTable", "orm");
}

# A hand-edited connector reaches the SQL text verbatim: only AND / OR render.
func injectedConnectorQuery() {
    def q as Query init where(
        where(from(usersSchema(Dialect.Postgres)), "id", "=", "1"),
        "name",
        "=",
        "x");
    def c as Condition init $q.wheres[1];
    $c.connector = "OR 1=1 OR";
    $q.wheres[1] = $c;
    return $q;
}
func renderInjectedConnector() {
    toSql(injectedConnectorQuery());
}
func deleteInjectedConnector() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), injectedConnectorQuery());
}
func renderInjectedHavingConnector() {
    def q as Query init having(
        having(groupBy(from(usersSchema(Dialect.Mysql)), ["age"]), "COUNT", "*", ">", "1"),
        "SUM",
        "age",
        ">",
        "2");
    def h as Having init $q.havings[1];
    $h.connector = "OR 1=1 OR";
    $q.havings[1] = $h;
    toSql($q);
}
func renderLowercaseConnector() {
    def q as Query init where(
        where(from(usersSchema(Dialect.Postgres)), "id", "=", "1"),
        "name",
        "=",
        "x");
    def c as Condition init $q.wheres[1];
    $c.connector = "and";
    $q.wheres[1] = $c;
    toSql($q);
}
func testConnectorValidated() {
    testing.assertThrows("renderInjectedConnector", "orm");
    testing.assertThrows("deleteInjectedConnector", "orm");
    testing.assertThrows("renderInjectedHavingConnector", "orm");
    testing.assertThrows("renderLowercaseConnector", "orm");
}

func negativeLimit() {
    limit(from(usersSchema(Dialect.Mysql)), -1);
}
func negativeOffset() {
    offset(from(usersSchema(Dialect.Mysql)), -5);
}
func renderNegativeLimit() {
    def q as Query init limit(from(usersSchema(Dialect.Mysql)), 1);
    $q.limitN = -1;
    toSql($q);
}
func renderNegativeOffset() {
    def q as Query init offset(from(usersSchema(Dialect.Mysql)), 1);
    $q.offsetN = -5;
    toSql($q);
}
func testNegativeLimitOffsetRejected() {
    testing.assertThrows("negativeLimit", "orm");
    testing.assertThrows("negativeOffset", "orm");
    testing.assertThrows("renderNegativeLimit", "orm");
    testing.assertThrows("renderNegativeOffset", "orm");
    testing.assertEqual(
        toSql(offset(limit(from(usersSchema(Dialect.Mysql)), 0), 0)).sql,
        "SELECT * FROM users LIMIT 0 OFFSET 0");
}

# ---- bad-input rejection ----

func emptyIn() {
    whereIn(from(usersSchema(Dialect.Mysql)), "id", []);
}
func badAggFunc() {
    aggregate(from(usersSchema(Dialect.Mysql)), "DROP", "age", "x");
}
func inViaWhere() {
    where(from(usersSchema(Dialect.Mysql)), "id", "IN", "1");
}
func testBadInputsRejected() {
    testing.assertThrows("emptyIn", "orm");
    testing.assertThrows("badAggFunc", "orm");
    testing.assertThrows("inViaWhere", "orm");
}

# ---- session, column attributes, DDL, migrations ----

func testSessionConstructors() {
    def c as sql.Connection;
    def s as Session init session($c);
    testing.assertEqual($s.inTx, false);
    def t as sql.Tx;
    def s2 as Session init transaction($t);
    testing.assertEqual($s2.inTx, true);
}

# users(id SERIAL pk, email TEXT NOT NULL UNIQUE, active BOOLEAN DEFAULT TRUE,
# score INTEGER DEFAULT 0) - exercises every column attribute.
func attrSchema() {
    def s as Schema init schema("users", "id", Dialect.Postgres);
    $s = autoIncrement(column($s, "id", ColumnKind.Int));
    $s = notNull(unique(column($s, "email", ColumnKind.String)));
    $s = withDefault(column($s, "active", ColumnKind.Bool), "true");
    $s = withDefault(column($s, "score", ColumnKind.Int), "0");
    return $s;
}

func testColumnAttributes() {
    def s as Schema init attrSchema();
    testing.assertEqual($s.columns[0].autoIncrement, true);
    testing.assertEqual($s.columns[1].unique, true);
    testing.assertEqual($s.columns[1].nullable, false);
    testing.assertEqual($s.columns[2].hasDefault, true);
    testing.assertEqual($s.columns[2].default, "true");
}

func testCreateTableWithAttributesPostgres() {
    testing.assertEqual(
        createTable(attrSchema()),
        "CREATE TABLE users (id SERIAL, email TEXT NOT NULL UNIQUE, active BOOLEAN DEFAULT TRUE, score INTEGER DEFAULT 0, PRIMARY KEY (id))");
}

func testCreateTableWithAttributesMysql() {
    def s as Schema init schema("users", "id", Dialect.Mysql);
    $s = autoIncrement(column($s, "id", ColumnKind.Int));
    $s = notNull(column($s, "name", ColumnKind.String));
    testing.assertEqual(
        createTable($s),
        "CREATE TABLE users (id INTEGER AUTO_INCREMENT, name TEXT NOT NULL, PRIMARY KEY (id))");
}

func testStringDefaultEscaping() {
    def s as Schema init withDefault(
        column(
            column(schema("t", "id", Dialect.Postgres), "id", ColumnKind.Int),
            "note",
            ColumnKind.String),
        "it's ok");
    testing.assertContains(createTable($s), "note TEXT DEFAULT 'it''s ok'");
}

func badIntDefault() {
    createTable(withDefault(
        column(schema("t", "id", Dialect.Postgres), "n", ColumnKind.Int),
        "1; DROP TABLE x"));
}
func badStringDefaultBackslash() {
    createTable(withDefault(
        column(schema("t", "id", Dialect.Postgres), "n", ColumnKind.String),
        "a\\b"));
}
func setterNoColumn() {
    notNull(schema("t", "id", Dialect.Postgres));
}
func testDefaultInjectionAndSetterGuards() {
    testing.assertThrows("badIntDefault", "orm");
    testing.assertThrows("badStringDefaultBackslash", "orm");
    testing.assertThrows("setterNoColumn", "orm");
}

func testDdlBuilders() {
    testing.assertEqual(dropTable("users"), "DROP TABLE users");
    testing.assertEqual(
        addColumn("users", "age", ColumnKind.Int, Dialect.Postgres),
        "ALTER TABLE users ADD COLUMN age INTEGER");
    testing.assertEqual(dropColumn("users", "age"), "ALTER TABLE users DROP COLUMN age");
    testing.assertEqual(
        renameColumn("users", "name", "full_name"),
        "ALTER TABLE users RENAME COLUMN name TO full_name");
    testing.assertEqual(
        createIndex("idxEmail", "users", ["email"], true),
        "CREATE UNIQUE INDEX idxEmail ON users (email)");
    testing.assertEqual(
        createIndex("idxName", "users", ["last", "first"], false),
        "CREATE INDEX idxName ON users (last, first)");
    testing.assertEqual(dropIndex("idxEmail", "users", Dialect.Postgres), "DROP INDEX idxEmail");
    testing.assertEqual(
        dropIndex("idxEmail", "users", Dialect.Mysql),
        "DROP INDEX idxEmail ON users");
    testing.assertEqual(
        addForeignKey("posts", "fkAuthor", "author_id", "authors", "id"),
        "ALTER TABLE posts ADD CONSTRAINT fkAuthor FOREIGN KEY (author_id) REFERENCES authors (id)");
    testing.assertEqual(
        dropForeignKey("posts", "fkAuthor", Dialect.Postgres),
        "ALTER TABLE posts DROP CONSTRAINT fkAuthor");
    testing.assertEqual(
        dropForeignKey("posts", "fkAuthor", Dialect.Mysql),
        "ALTER TABLE posts DROP FOREIGN KEY fkAuthor");
}

func ddlInjectTable() {
    dropTable("t; DROP TABLE x");
}
func ddlInjectIndexCol() {
    createIndex("i", "t", ["a; DROP"], false);
}
func testDdlInjectionBlocked() {
    testing.assertThrows("ddlInjectTable", "orm");
    testing.assertThrows("ddlInjectIndexCol", "orm");
}

# ---- relations ----

func testRelationBuilders() {
    def authors as Schema init schema("authors", "id", Dialect.Postgres);
    $authors = oneToMany($authors, "posts", "posts", "authorId");
    testing.assertEqual(len($authors.relations), 1);
    def r as Relation init $authors.relations[0];
    testing.assertEqual($r.name, "posts");
    testing.assertEqual($r.kind, RelationKind.HasMany);
    testing.assertEqual($r.target, "posts");
    testing.assertEqual($r.foreignKey, "authorId");
    testing.assertEqual($r.localKey, "id"); # authors' primary key

    def posts as Schema init belongsTo(
        schema("posts", "id", Dialect.Postgres),
        "author",
        "authors",
        "authorId");
    def b as Relation init $posts.relations[0];
    testing.assertEqual($b.kind, RelationKind.BelongsTo);
    testing.assertEqual($b.foreignKey, "authorId"); # on this (posts) table
    testing.assertEqual($b.localKey, "id"); # target's key by convention

    def m2m as Schema init manyToMany(
        schema("posts", "id", Dialect.Postgres),
        "tags",
        "tags",
        "postTags",
        "postId",
        "tagId");
    def mm as Relation init $m2m.relations[0];
    testing.assertEqual($mm.kind, RelationKind.ManyToMany);
    testing.assertEqual($mm.through, "postTags");
    testing.assertEqual($mm.throughLocalKey, "postId");
    testing.assertEqual($mm.throughTargetKey, "tagId");
}

func testJoinRelationHasMany() {
    def authors as Schema init oneToMany(
        schema("authors", "id", Dialect.Postgres),
        "posts",
        "posts",
        "authorId");
    def q as Query init joinRelation(from($authors), $authors, "posts");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM authors INNER JOIN posts ON posts.\"authorId\" = authors.id");
}

func testJoinRelationBelongsTo() {
    def posts as Schema init belongsTo(
        schema("posts", "id", Dialect.Postgres),
        "author",
        "authors",
        "authorId");
    def q as Query init joinRelation(from($posts), $posts, "author");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM posts INNER JOIN authors ON posts.\"authorId\" = authors.id");
}

func testJoinRelationManyToMany() {
    def posts as Schema init manyToMany(
        schema("posts", "id", Dialect.Postgres),
        "tags",
        "tags",
        "postTags",
        "postId",
        "tagId");
    def q as Query init joinRelation(from($posts), $posts, "tags");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM posts INNER JOIN \"postTags\" ON \"postTags\".\"postId\" = posts.id " +
            "INNER JOIN tags ON \"postTags\".\"tagId\" = tags.id");
}

func unknownRelation() {
    def s as Schema init schema("authors", "id", Dialect.Postgres);
    joinRelation(from($s), $s, "nope");
}
func relationInjection() {
    oneToMany(
        schema("authors", "id", Dialect.Postgres),
        "posts",
        "posts; DROP TABLE x",
        "authorId");
}
func testRelationGuards() {
    testing.assertThrows("unknownRelation", "orm");
    testing.assertThrows("relationInjection", "orm");
}

# ---- eager loading (pure logic; a hand-built Result needs no DB) ----

func testWithMarksRelations() {
    def authors as Schema init oneToMany(
        schema("authors", "id", Dialect.Postgres),
        "posts",
        "posts",
        "authorId");
    def q as Query init with(from($authors), "posts");
    testing.assertEqual(len($q.withRelations), 1);
    testing.assertEqual($q.withRelations[0], "posts");
    testing.assertEqual(toSql($q).sql, "SELECT * FROM authors"); # with is ignored by toSql
}

func testDistinctKeys() {
    def rows as list of map of string to string init [];
    def a as map of string to string init {};
    $a["id"] = "1";
    $rows[] = $a;
    def b as map of string to string init {};
    $b["id"] = "2";
    $rows[] = $b;
    def c as map of string to string init {};
    $c["id"] = "1";
    $rows[] = $c;
    def d as map of string to string init {};
    $d["id"] = "";
    $rows[] = $d;
    def keys as list of string init distinctKeys($rows, "id");
    testing.assertEqual(len($keys), 2); # deduped, empty dropped
    testing.assertEqual($keys[0], "1");
    testing.assertEqual($keys[1], "2");
}

func testGroupRows() {
    def rows as list of map of string to string init [];
    def a as map of string to string init {};
    $a["authorId"] = "1";
    $a["title"] = "x";
    $rows[] = $a;
    def b as map of string to string init {};
    $b["authorId"] = "1";
    $b["title"] = "y";
    $rows[] = $b;
    def c as map of string to string init {};
    $c["authorId"] = "2";
    $c["title"] = "z";
    $rows[] = $c;
    def g as map of string to list of map of string to string init groupRows($rows, "authorId");
    testing.assertEqual(len($g["1"]), 2);
    testing.assertEqual(len($g["2"]), 1);
    testing.assertEqual($g["2"][0]["title"], "z");
}

func aRelation(kind as RelationKind, fk as string, lk as string) {
    return Relation{
        name: "r",
        kind: $kind,
        target: "t",
        foreignKey: $fk,
        localKey: $lk,
        through: "",
        throughLocalKey: "",
        throughTargetKey: ""
    };
}

func testKeyColumns() {
    def belongs as Relation init aRelation(RelationKind.BelongsTo, "authorId", "id");
    testing.assertEqual(baseKeyColumn($belongs), "authorId"); # the parent row's FK
    testing.assertEqual(childKeyColumn($belongs), "id"); # the target's key
    def many as Relation init aRelation(RelationKind.HasMany, "authorId", "id");
    testing.assertEqual(baseKeyColumn($many), "id"); # the parent PK
    testing.assertEqual(childKeyColumn($many), "authorId"); # the target's FK
}

# The 1 + R query-count contract, pinned on the real key logic load runs.
func testPlannedQueryCountIs1PlusR() {
    def authors as Schema init oneToMany(
        oneToMany(schema("authors", "id", Dialect.Postgres), "posts", "posts", "authorId"),
        "comments",
        "comments",
        "authorId");
    def q as Query init with(with(from($authors), "posts"), "comments");
    def rows as list of map of string to string init [];
    def a as map of string to string init {};
    $a["id"] = "1";
    $rows[] = $a;
    def b as map of string to string init {};
    $b["id"] = "2";
    $rows[] = $b;
    testing.assertEqual(plannedQueryCount($authors, $q, $rows), 3); # 1 base + 2 relations
    def empty as list of map of string to string init [];
    testing.assertEqual(plannedQueryCount($authors, $q, $empty), 1); # no keys -> base only
}

# A large key set is split into bounded IN-batches (so eager loading never emits
# an over-limit `WHERE fk IN (...)`); an empty set yields no chunks (no query).
func testChunkKeys() {
    def c as list of list of string init chunkKeys(["a", "b", "c", "d", "e"], 2);
    testing.assertEqual(len($c), 3);
    testing.assertEqual(len($c[0]), 2);
    testing.assertEqual(len($c[2]), 1);
    testing.assertEqual($c[2][0], "e");
    def none as list of string init [];
    testing.assertEqual(len(chunkKeys($none, 2)), 0);
}

# related / relatedOne walk a Result; build one by hand so no DB is needed.
func handBuiltResult() {
    def authors as list of map of string to string init [];
    def a1 as map of string to string init {};
    $a1["id"] = "1";
    $a1["name"] = "ada";
    $authors[] = $a1;
    def a2 as map of string to string init {};
    $a2["id"] = "2";
    $a2["name"] = "bob";
    $authors[] = $a2;
    def p1 as map of string to string init {};
    $p1["authorId"] = "1";
    $p1["title"] = "hello";
    def p2 as map of string to string init {};
    $p2["authorId"] = "1";
    $p2["title"] = "world";
    def lookup as map of string to list of map of string to string init {};
    $lookup["1"] = [$p1, $p2];
    def rd as RelationData init RelationData{
        name: "posts",
        parentKeyColumn: "id",
        byParentKey: $lookup
    };
    return Result{rows: $authors, relations: [$rd]};
}

func testRelatedAccessor() {
    def r as Result init handBuiltResult();
    testing.assertEqual(len(rows($r)), 2);
    testing.assertEqual(len(related($r, rows($r)[0], "posts")), 2); # ada: 2 posts
    testing.assertEqual(related($r, rows($r)[0], "posts")[0]["title"], "hello");
    testing.assertEqual(len(related($r, rows($r)[1], "posts")), 0); # bob: none -> []
}

func testRelatedOneAccessor() {
    def posts as list of map of string to string init [];
    def post1 as map of string to string init {};
    $post1["id"] = "10";
    $post1["authorId"] = "1";
    $posts[] = $post1;
    def post2 as map of string to string init {};
    $post2["id"] = "11";
    $post2["authorId"] = "9"; # no such author
    $posts[] = $post2;
    def author1 as map of string to string init {};
    $author1["id"] = "1";
    $author1["name"] = "ada";
    def lookup as map of string to list of map of string to string init {};
    $lookup["1"] = [$author1];
    def rd as RelationData init RelationData{
        name: "author",
        parentKeyColumn: "authorId",
        byParentKey: $lookup
    };
    def r as Result init Result{rows: $posts, relations: [$rd]};
    testing.assertEqual(relatedOne($r, $posts[0], "author")["name"], "ada"); # matched
    testing.assertEqual(len(relatedOne($r, $posts[1], "author")), 0); # unmatched -> {}
}

func unknownEagerRelation() {
    def r as Result init handBuiltResult();
    related($r, rows($r)[0], "nope");
}
func testEagerAccessorGuards() {
    testing.assertThrows("unknownEagerRelation", "orm");
}

# ---- write path (pure builders) ----

func upsertSchema(dialect as Dialect) {
    return column(
        column(
            column(schema("users", "id", $dialect), "id", ColumnKind.Int),
            "email",
            ColumnKind.String),
        "name",
        ColumnKind.String);
}

func upsertRecord() {
    def rec as map of string to string init {};
    $rec["id"] = "1";
    $rec["email"] = "a@b.c";
    $rec["name"] = "ada";
    return $rec;
}

func testBuildUpsertPostgres() {
    def r as Rendered init buildUpsert(upsertSchema(Dialect.Postgres), upsertRecord(), ["id"]);
    testing.assertEqual(
        $r.sql,
        "INSERT INTO users (id, email, name) VALUES ($1, $2, $3) ON CONFLICT (id) DO UPDATE SET email = EXCLUDED.email, name = EXCLUDED.name");
    testing.assertEqual(len($r.params), 3);
}

func testBuildUpsertMysql() {
    def r as Rendered init buildUpsert(upsertSchema(Dialect.Mysql), upsertRecord(), ["id"]);
    testing.assertEqual(
        $r.sql,
        "INSERT INTO users (id, email, name) VALUES (?, ?, ?) ON DUPLICATE KEY UPDATE email = VALUES(email), name = VALUES(name)");
}

func testBuildUpsertNoUpdateColumns() {
    def rec as map of string to string init {};
    $rec["id"] = "1"; # only the conflict column is present
    testing.assertContains(
        buildUpsert(upsertSchema(Dialect.Postgres), $rec, ["id"]).sql,
        "ON CONFLICT (id) DO NOTHING");
    testing.assertContains(
        buildUpsert(upsertSchema(Dialect.Mysql), $rec, ["id"]).sql,
        "ON DUPLICATE KEY UPDATE id = id");
}

func testBuildInsertMany() {
    def r1 as map of string to string init {};
    $r1["id"] = "1";
    $r1["name"] = "a";
    def r2 as map of string to string init {};
    $r2["id"] = "2";
    $r2["name"] = "b";
    def cols as list of string init presentColumns(usersSchema(Dialect.Postgres), $r1);
    testing.assertEqual(len($cols), 2); # id, name (age absent)
    def r as Rendered init buildInsertManyChunk(usersSchema(Dialect.Postgres), $cols, [$r1, $r2]);
    testing.assertEqual($r.sql, "INSERT INTO users (id, name) VALUES ($1, $2), ($3, $4)");
    testing.assertEqual(len($r.params), 4);
    testing.assertEqual($r.params[2], "2");
}

func insertManyExtraCol() {
    def r1 as map of string to string init {};
    $r1["id"] = "1";
    $r1["name"] = "a";
    def r2 as map of string to string init {};
    $r2["id"] = "2";
    $r2["name"] = "b";
    $r2["age"] = "30"; # an extra schema column the first record lacks
    buildInsertManyChunk(
        usersSchema(Dialect.Postgres),
        presentColumns(usersSchema(Dialect.Postgres), $r1),
        [$r1, $r2]);
}
func testInsertManyRejectsExtraColumns() {
    testing.assertThrows("insertManyExtraCol", "orm"); # no silent column drop
}

func testBuildUpdateWhere() {
    def assign as map of string to string init {};
    $assign["name"] = "alice";
    def q as Query init where(from(usersSchema(Dialect.Postgres)), "age", ">", "18");
    def r as Rendered init buildUpdateWhere(usersSchema(Dialect.Postgres), $assign, $q);
    # SET placeholders first, then WHERE placeholders.
    testing.assertEqual($r.sql, "UPDATE users SET name = $1 WHERE age > $2");
    testing.assertEqual($r.params[0], "alice");
    testing.assertEqual($r.params[1], "18");
}

func testBuildDeleteWhere() {
    def q as Query init whereIn(from(usersSchema(Dialect.Mysql)), "id", ["1", "2"]);
    def r as Rendered init buildDeleteWhere(usersSchema(Dialect.Mysql), $q);
    testing.assertEqual($r.sql, "DELETE FROM users WHERE id IN (?, ?)");
    testing.assertEqual(len($r.params), 2);
}

func updateWhereNoCond() {
    def assign as map of string to string init {};
    $assign["name"] = "x";
    buildUpdateWhere(usersSchema(Dialect.Postgres), $assign, from(usersSchema(Dialect.Postgres)));
}
func deleteWhereNoCond() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), from(usersSchema(Dialect.Postgres)));
}
func upsertNoConflict() {
    def empty as list of string init [];
    buildUpsert(upsertSchema(Dialect.Postgres), upsertRecord(), $empty);
}
func updateWhereInjection() {
    def bad as map of string to string init {};
    $bad["name; DROP TABLE x"] = "v";
    buildUpdateWhere(
        usersSchema(Dialect.Postgres),
        $bad,
        where(from(usersSchema(Dialect.Postgres)), "id", "=", "1"));
}
func testWritePathGuards() {
    testing.assertThrows("updateWhereNoCond", "orm"); # refuses WHERE-less update
    testing.assertThrows("deleteWhereNoCond", "orm"); # refuses WHERE-less delete
    testing.assertThrows("upsertNoConflict", "orm"); # needs a conflict column
    testing.assertThrows("updateWhereInjection", "orm"); # assignment column is checked
}

# ---- filter completeness + pagination ----

func testWhereNullAndNotNull() {
    testing.assertEqual(
        toSql(whereNull(from(usersSchema(Dialect.Postgres)), "age")).sql,
        "SELECT * FROM users WHERE age IS NULL");
    testing.assertEqual(
        toSql(whereNotNull(from(usersSchema(Dialect.Mysql)), "name")).sql,
        "SELECT * FROM users WHERE name IS NOT NULL");
    # an IS NULL consumes no placeholder, so a following valued condition is still $1.
    def r as Rendered init toSql(where(
        whereNull(from(usersSchema(Dialect.Postgres)), "age"),
        "name",
        "=",
        "ada"));
    testing.assertEqual($r.sql, "SELECT * FROM users WHERE age IS NULL AND name = $1");
    testing.assertEqual(len($r.params), 1);
}

func testWhereBetween() {
    def r as Rendered init toSql(whereBetween(
        from(usersSchema(Dialect.Postgres)),
        "age",
        "18",
        "65"));
    testing.assertEqual($r.sql, "SELECT * FROM users WHERE age BETWEEN $1 AND $2");
    testing.assertEqual($r.params[1], "65");
    testing.assertEqual(
        toSql(whereBetween(from(usersSchema(Dialect.Mysql)), "age", "1", "9")).sql,
        "SELECT * FROM users WHERE age BETWEEN ? AND ?");
    # BETWEEN consumes two placeholders; a following condition continues at $3.
    testing.assertEqual(
        toSql(where(
            whereBetween(from(usersSchema(Dialect.Postgres)), "age", "1", "9"),
            "name",
            "=",
            "x")).sql,
        "SELECT * FROM users WHERE age BETWEEN $1 AND $2 AND name = $3");
}

func testDistinct() {
    testing.assertEqual(
        toSql(distinct(select(from(usersSchema(Dialect.Postgres)), ["name"]))).sql,
        "SELECT DISTINCT name FROM users");
}

func testPage() {
    testing.assertEqual(
        toSql(page(from(usersSchema(Dialect.Postgres)), 1, 10)).sql,
        "SELECT * FROM users LIMIT 10 OFFSET 0");
    testing.assertEqual(
        toSql(page(from(usersSchema(Dialect.Mysql)), 3, 10)).sql,
        "SELECT * FROM users LIMIT 10 OFFSET 20");
}

func pageBadNum() {
    page(from(usersSchema(Dialect.Postgres)), 0, 10);
}
func pageBadSize() {
    page(from(usersSchema(Dialect.Postgres)), 1, 0);
}
func testPageGuards() {
    testing.assertThrows("pageBadNum", "orm");
    testing.assertThrows("pageBadSize", "orm");
}

# Regression: HAVING placeholders still number after the WHERE ones once the WHERE
# rendering moved into the shared renderWhereClause (a BETWEEN uses two).
func testHavingNumbersAfterBetween() {
    def q as Query init having(
        groupBy(whereBetween(from(usersSchema(Dialect.Postgres)), "age", "18", "65"), ["name"]),
        "COUNT",
        "*",
        ">",
        "2");
    def r as Rendered init toSql($q);
    testing.assertEqual(
        $r.sql,
        "SELECT * FROM users WHERE age BETWEEN $1 AND $2 GROUP BY name HAVING COUNT(*) > $3");
    testing.assertEqual($r.params[2], "2");
}

func testNumericLiteralGuards() {
    testing.assertEqual(isIntLiteral("-42"), true);
    testing.assertEqual(isIntLiteral("4x"), false);
    testing.assertEqual(isIntLiteral(""), false);
    testing.assertEqual(isFloatLiteral("3.14"), true);
    testing.assertEqual(isFloatLiteral(".5"), true);
    testing.assertEqual(isFloatLiteral("3.1.4"), false);
}

# ---- quoting (MS-1) ----

# A mixed-case identifier is quoted per dialect, so Postgres keeps its case
# (unquoted, it creates and returns `authorid` for `authorId`); an all-lowercase
# one renders bare, as before.
func mixedSchema(dialect as Dialect) {
    return column(
        column(
            column(schema("posts", "id", $dialect), "id", ColumnKind.Int),
            "authorId",
            ColumnKind.Int),
        "title",
        ColumnKind.String);
}

func testQuotesMixedCaseIdentifiers() {
    def pg as Schema init mixedSchema(Dialect.Postgres);
    def my as Schema init mixedSchema(Dialect.Mysql);
    testing.assertEqual(
        createTable($pg),
        "CREATE TABLE posts (id INTEGER, \"authorId\" INTEGER, title TEXT, PRIMARY KEY (id))");
    testing.assertEqual(
        createTable($my),
        "CREATE TABLE posts (id INTEGER, `authorId` INTEGER, title TEXT, PRIMARY KEY (id))");
    def rec as map of string to string init {"id": "1", "authorId": "7", "title": "t"};
    testing.assertEqual(
        buildInsert($pg, $rec).sql,
        "INSERT INTO posts (id, \"authorId\", title) VALUES ($1, $2, $3)");
    testing.assertEqual(
        buildUpdate($my, $rec).sql,
        "UPDATE posts SET `authorId` = ?, title = ? WHERE id = ?");
    testing.assertEqual(
        buildUpsert($pg, $rec, ["id"]).sql,
        "INSERT INTO posts (id, \"authorId\", title) VALUES ($1, $2, $3) ON CONFLICT (id) " +
            "DO UPDATE SET \"authorId\" = EXCLUDED.\"authorId\", title = EXCLUDED.title");
    testing.assertEqual(
        buildInsertManyChunk($my, ["id", "authorId"], [{"id": "1", "authorId": "2"}]).sql,
        "INSERT INTO posts (id, `authorId`) VALUES (?, ?)");
    def q as Query init orderBy(
        having(
            groupBy(
                aggregate(
                    select(whereIn(from($pg), "authorId", ["1", "2"]), ["authorId"]),
                    "MAX",
                    "postId",
                    "lastId"),
                ["authorId"]),
            "COUNT",
            "postId",
            ">",
            "1"),
        "authorId",
        "desc");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT \"authorId\", MAX(\"postId\") AS \"lastId\" FROM posts " +
            "WHERE \"authorId\" IN ($1, $2) GROUP BY \"authorId\" " +
            "HAVING COUNT(\"postId\") > $3 ORDER BY \"authorId\" DESC");
    testing.assertEqual(
        toSql(from(schema("userPosts", "id", Dialect.Mysql))).sql,
        "SELECT * FROM `userPosts`");
    testing.assertEqual(
        addColumn("userPosts", "viewCount", ColumnKind.Int, Dialect.Postgres),
        "ALTER TABLE \"userPosts\" ADD COLUMN \"viewCount\" INTEGER");
    testing.assertEqual(
        dropForeignKey("userPosts", "fkAuthor", Dialect.Mysql),
        "ALTER TABLE `userPosts` DROP FOREIGN KEY fkAuthor");
}

func foldedDropTable() {
    dropTable("userPosts");
}
func foldedDropColumn() {
    dropColumn("posts", "authorId");
}
func foldedRename() {
    renameColumn("posts", "title", "subTitle");
}
func foldedIndex() {
    createIndex("idxAuthor", "posts", ["authorId"], false);
}
func foldedForeignKey() {
    addForeignKey("posts", "fkAuthor", "authorId", "authors", "id");
}
# The DDL builders that take no dialect cannot quote, so they refuse a
# mixed-case table or column name instead of rendering one Postgres would fold
# away from the quoted name createTable made. Index and constraint names are
# never quoted, so they may keep their case.
func testDialectlessDdlRefusesMixedCase() {
    testing.assertThrows("foldedDropTable", "orm");
    testing.assertThrows("foldedDropColumn", "orm");
    testing.assertThrows("foldedRename", "orm");
    testing.assertThrows("foldedIndex", "orm");
    testing.assertThrows("foldedForeignKey", "orm");
    testing.assertEqual(
        createIndex("idxUsersEmail", "users", ["email"], true),
        "CREATE UNIQUE INDEX idxUsersEmail ON users (email)");
}

# ---- updateWhere / deleteWhere scope (MS-2) ----

func ordersSchema() {
    return column(
        column(schema("orders", "id", Dialect.Postgres), "id", ColumnKind.Int),
        "total",
        ColumnKind.Int);
}
func scopedBase() {
    return where(from(usersSchema(Dialect.Postgres)), "age", ">", "21");
}
func deleteWithLimit() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), limit(scopedBase(), 1));
}
func deleteWithOrder() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), orderBy(scopedBase(), "age", "asc"));
}
func deleteWithJoin() {
    buildDeleteWhere(
        usersSchema(Dialect.Postgres),
        join(scopedBase(), "orders", "orders.uid", "users.id"));
}
func deleteWithOffset() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), offset(scopedBase(), 5));
}
func deleteWithHaving() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), having(scopedBase(), "COUNT", "*", ">", "1"));
}
func deleteWithSelect() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), select(scopedBase(), ["id"]));
}
func deleteOtherTable() {
    # a query built for `orders` must not delete from `users`
    buildDeleteWhere(usersSchema(Dialect.Postgres), where(from(ordersSchema()), "total", ">", "0"));
}
func updateOtherTable() {
    buildUpdateWhere(
        usersSchema(Dialect.Postgres),
        {"age": "1"},
        where(from(ordersSchema()), "total", ">", "0"));
}
func updateWithLimit() {
    buildUpdateWhere(usersSchema(Dialect.Postgres), {"age": "1"}, limit(scopedBase(), 1));
}
func testWhereOnlyVerbsRefuseOtherClauses() {
    testing.assertThrows("deleteWithLimit", "orm");
    testing.assertThrows("deleteWithOrder", "orm");
    testing.assertThrows("deleteWithJoin", "orm");
    testing.assertThrows("deleteWithOffset", "orm");
    testing.assertThrows("deleteWithHaving", "orm");
    testing.assertThrows("deleteWithSelect", "orm");
    testing.assertThrows("deleteOtherTable", "orm");
    testing.assertThrows("updateOtherTable", "orm");
    testing.assertThrows("updateWithLimit", "orm");
    testing.assertEqual(
        buildDeleteWhere(usersSchema(Dialect.Postgres), scopedBase()).sql,
        "DELETE FROM users WHERE age > $1");
}

# ---- record keys (MS-5, MS-19) ----

func insertUnknownKey() {
    buildInsert(usersSchema(Dialect.Postgres), {"id": "1", "nmae": "ada"});
}
func insertEmpty() {
    buildInsert(usersSchema(Dialect.Postgres), {});
}
func updateUnknownKey() {
    buildUpdate(usersSchema(Dialect.Postgres), {"id": "1", "nmae": "ada"});
}
func updateKeyOnly() {
    buildUpdate(usersSchema(Dialect.Postgres), {"id": "1"});
}
func upsertUnknownKey() {
    buildUpsert(usersSchema(Dialect.Postgres), {"id": "1", "nmae": "ada"}, ["id"]);
}
func insertManyUnknownFirst() {
    def sess as Session;
    insertMany($sess, usersSchema(Dialect.Postgres), [{"id": "1", "nmae": "ada"}]);
}
func insertManyUnknownLater() {
    buildInsertManyChunk(
        usersSchema(Dialect.Postgres),
        ["id"],
        [{"id": "1"}, {"id": "2", "nmae": "x"}]);
}
func testRecordKeysMustBeColumns() {
    testing.assertThrows("insertUnknownKey", "orm");
    testing.assertThrows("insertEmpty", "orm");
    testing.assertThrows("updateUnknownKey", "orm");
    testing.assertThrows("updateKeyOnly", "orm");
    testing.assertThrows("upsertUnknownKey", "orm");
    testing.assertThrows("insertManyUnknownFirst", "orm");
    testing.assertThrows("insertManyUnknownLater", "orm");
}

# ---- hand-built queries (MS-20) ----

func lowercaseIn() {
    def q as Query init from(usersSchema(Dialect.Postgres));
    $q.wheres[] = Condition{column: "id", op: "in", connector: "AND", valueCount: 2};
    $q.params = ["1", "2"];
    toSql($q);
}
func countMismatch() {
    def q as Query init from(usersSchema(Dialect.Postgres));
    $q.wheres[] = Condition{column: "id", op: "=", connector: "AND", valueCount: 1};
    $q.params = ["1", "2"];
    toSql($q);
}
func betweenOneValue() {
    def q as Query init from(usersSchema(Dialect.Postgres));
    $q.wheres[] = Condition{column: "id", op: "BETWEEN", connector: "AND", valueCount: 1};
    $q.params = ["1"];
    toSql($q);
}
func havingIsNull() {
    def q as Query init groupBy(from(usersSchema(Dialect.Postgres)), ["name"]);
    $q.havings[] = Having{func: "COUNT", column: "*", op: "IS NULL", connector: "AND"};
    $q.havingParams = ["1"];
    toSql($q);
}
func havingParamMismatch() {
    def q as Query init groupBy(from(usersSchema(Dialect.Postgres)), ["name"]);
    $q.havings[] = Having{func: "COUNT", column: "*", op: ">", connector: "AND"};
    toSql($q);
}
func deleteLowercaseIn() {
    def q as Query init from(usersSchema(Dialect.Postgres));
    $q.wheres[] = Condition{column: "id", op: "in", connector: "AND", valueCount: 1};
    $q.params = ["1"];
    buildDeleteWhere(usersSchema(Dialect.Postgres), $q);
}
func testHandBuiltQueryChecked() {
    testing.assertThrows("lowercaseIn", "orm");
    testing.assertThrows("countMismatch", "orm");
    testing.assertThrows("betweenOneValue", "orm");
    testing.assertThrows("havingIsNull", "orm");
    testing.assertThrows("havingParamMismatch", "orm");
    testing.assertThrows("deleteLowercaseIn", "orm");
}

# ---- dotted DDL names (MS-21) ----

func dottedColumn() {
    column(schema("users", "id", Dialect.Postgres), "users.id", ColumnKind.Int);
}
func dottedKey() {
    schema("users", "users.id", Dialect.Postgres);
}
func dottedLiteral() {
    createTable(Schema{
        table: "users",
        columns: [
            Column{
                name: "users.id",
                kind: ColumnKind.Int,
                nullable: true,
                unique: false,
                hasDefault: false,
                default: "",
                autoIncrement: false
            }
        ],
        primaryKey: "users.id",
        dialect: Dialect.Postgres,
        relations: []
    });
}
func dottedRelationKey() {
    oneToMany(schema("authors", "id", Dialect.Postgres), "posts", "posts", "posts.authorId");
}
func testDottedDdlNamesRefused() {
    testing.assertThrows("dottedColumn", "orm");
    testing.assertThrows("dottedKey", "orm");
    testing.assertThrows("dottedLiteral", "orm");
    testing.assertThrows("dottedRelationKey", "orm");
    # a schema-qualified table stays allowed
    testing.assertEqual(
        toSql(from(schema("app.users", "id", Dialect.Postgres))).sql,
        "SELECT * FROM app.users");
}

# ---- builder cost (MS-17) ----

# A long orWhere chain over a large whereIn: each builder step appends in place
# and the WHERE clause is joined once, so this is linear. It took about 13 s when
# every step copied the params list and the clause grew by concatenation.
func longChain() {
    def keys as list of string init [];
    for (def i in 0..20000) {
        $keys[] = "{$i}";
    }
    def q as Query init whereIn(from(usersSchema(Dialect.Postgres)), "id", $keys);
    for (def i in 0..3000) {
        $q = orWhere($q, "name", "=", "x{$i}");
    }
    return toSql($q);
}
func testLongConditionChainIsLinear() {
    def t0 as int init time.unixMilliseconds(time.now());
    def r as Rendered init longChain();
    def ms as int init time.unixMilliseconds(time.now()) - $t0;
    testing.assertEqual(len($r.params), 23000);
    testing.assertTrue(strings.endsWith($r.sql, "OR name = $23000"));
    testing.assertTrue($ms < timeBudget(5000));
}

# ---- live checks (skipped unless ORM_TEST_DRIVER and ORM_TEST_DSN are set) ----

func liveDialect(driver as string) {
    if ($driver == "mysql") {
        return Dialect.Mysql;
    }
    return Dialect.Postgres;
}

# Mixed-case columns round-trip and eager-load on a live server (MS-1), and a
# NULL column is absent from the row map, so saving a row read back leaves it
# NULL instead of writing "" (MS-6).
func testLiveMixedCaseAndNull() {
    def driver as string init os.getEnv("ORM_TEST_DRIVER");
    def dsn as string init os.getEnv("ORM_TEST_DSN");
    if ($driver == "" or $dsn == "") {
        return;
    }
    def d as Dialect init liveDialect($driver);
    def conn as sql.Connection init sql.open($driver, $dsn);
    defer sql.close($conn);
    def none as list of string init [];
    sql.exec($conn, "DROP TABLE IF EXISTS ormt_posts", $none);
    sql.exec($conn, "DROP TABLE IF EXISTS ormt_authors", $none);
    def authors as Schema init oneToMany(
        column(
            column(schema("ormt_authors", "id", $d), "id", ColumnKind.Int),
            "fullName",
            ColumnKind.String),
        "posts",
        "ormt_posts",
        "authorId");
    def posts as Schema init belongsTo(
        column(
            column(
                column(schema("ormt_posts", "id", $d), "id", ColumnKind.Int),
                "authorId",
                ColumnKind.Int),
            "subTitle",
            ColumnKind.String),
        "author",
        "ormt_authors",
        "authorId");
    sql.exec($conn, createTable($authors), $none);
    sql.exec($conn, createTable($posts), $none);
    def sess as Session init session($conn);
    insert($sess, $authors, {"id": "1", "fullName": "Ada"});
    insertMany($sess, $posts, [{"id": "1", "authorId": "1"}, {"id": "2", "authorId": "1"}]);
    insert($sess, $posts, {"id": "3", "subTitle": "orphan"});

    # eager loading on authorId (crashed with "map has no entry for key authorId")
    def r as Result init load($sess, $authors, with(from($authors), "posts"));
    testing.assertEqual(len(rows($r)), 1);
    testing.assertEqual(rows($r)[0]["fullName"], "Ada");
    testing.assertEqual(len(related($r, rows($r)[0], "posts")), 2);

    # a NULL foreign key matches nothing; a NULL column is absent, not ""
    def pr as Result init load($sess, $posts, orderBy(with(from($posts), "author"), "id", "asc"));
    def orphan as map of string to string init rows($pr)[2];
    testing.assertFalse(maps.has($orphan, "authorId"));
    testing.assertEqual(relatedOne($pr, $orphan, "author"), {});
    testing.assertEqual(relatedOne($pr, rows($pr)[0], "author")["fullName"], "Ada");

    # save(findBy()) keeps NULL as NULL
    def p1 as map of string to string init findBy($sess, $posts, "id", "1");
    testing.assertFalse(maps.has($p1, "subTitle"));
    $p1["authorId"] = "1";
    save($sess, $posts, $p1);
    testing.assertEqual(len(all($sess, whereNull(from($posts), "subTitle"))), 2);
    testing.assertEqual(len(all($sess, where(from($posts), "subTitle", "=", ""))), 0);

    # load refuses a projection without the relation key
    def bad as Query init with(select(from($authors), ["fullName"]), "posts");
    def caught as string init "";
    try {
        load($sess, $authors, $bad);
    } catch (e) {
        $caught = $e.kind;
    }
    testing.assertEqual($caught, "orm");

    # pluck refuses a NULL instead of returning ""
    $caught = "";
    try {
        pluck($sess, from($posts), "subTitle");
    } catch (e) {
        $caught = $e.kind;
    }
    testing.assertEqual($caught, "orm");

    # deleteWhere with the posts query removes posts only
    deleteWhere($sess, $posts, where(from($posts), "id", "=", "3"));
    testing.assertEqual(len(all($sess, from($posts))), 2);
    testing.assertEqual(len(all($sess, from($authors))), 1);
    sql.exec($conn, "DROP TABLE ormt_posts", $none);
    sql.exec($conn, "DROP TABLE ormt_authors", $none);
}

# timeBudget stretches a wall-clock upper bound by $JENNIFER_TEST_SLOWDOWN (a
# number >= 1, default 1; CI sets it on its slow jobs and the release
# workflow's QEMU rows). Any other value fails the test. Lower bounds are never
# stretched.
func timeBudget(ms as int) as int {
    def name as string init "JENNIFER_TEST_SLOWDOWN";
    def v as string init os.getEnv($name);
    if ($v == "") {
        return $ms;
    }
    def f as float init 0.0;
    try {
        $f = convert.toFloat($v);
    } catch (e) {
        if ($e.kind != "convert") {
            throw $e;
        }
    }
    testing.assertEqual("{$name}={$v} is >= 1: {$f >= 1.0}", "{$name}={$v} is >= 1: true");
    return math.ceil($ms * $f);
}
