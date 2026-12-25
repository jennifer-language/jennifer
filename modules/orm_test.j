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
use encoding;
use regex;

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

# An invalid dialect is unrepresentable: `Dialect` is a closed enum, so a bad
# value like "sqlite" is a compile-time error, not a runtime throw, and there is
# no runtime rejection to test.

func testSelectAll() {
    testing.assertEqual(toSql(from(usersSchema(Dialect.Mysql))).sql, "SELECT * FROM `users`");
}

func testWherePostgresPlaceholders() {
    def q as Query init where(
        where(from(usersSchema(Dialect.Postgres)), "age", ">", "18"),
        "name",
        "=",
        "ada");
    def r as Rendered init toSql($q);
    testing.assertEqual($r.sql, "SELECT * FROM \"users\" WHERE \"age\" > $1 AND \"name\" = $2");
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
    testing.assertEqual(toSql($q).sql, "SELECT * FROM `users` WHERE `age` > ? AND `name` = ?");
}

func testOrderLimitOffset() {
    def q as Query init offset(
        limit(
            orderBy(orderBy(from(usersSchema(Dialect.Postgres)), "age", "desc"), "name", "asc"),
            10),
        20);
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM \"users\" ORDER BY \"age\" DESC, \"name\" ASC LIMIT 10 OFFSET 20");
}

func testJoin() {
    def q as Query init join(
        from(usersSchema(Dialect.Mysql)),
        "orders",
        "users.id",
        "orders.userId");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM `users` INNER JOIN `orders` ON `users`.`id` = `orders`.`userId`");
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
        "SELECT * FROM \"users\" INNER JOIN \"orders\" ON \"users\".\"id\" = " +
            "\"orders\".\"userId\" WHERE \"age\" > $1");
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
    def r as Rendered init buildInsert(usersSchema(Dialect.Postgres), aRecord(), []);
    testing.assertEqual($r.sql, "INSERT INTO \"users\" (\"name\", \"age\") VALUES ($1, $2)");
    testing.assertEqual(len($r.params), 2);
    testing.assertEqual($r.params[0], "ada");
}

func testBuildInsertMysql() {
    testing.assertEqual(
        buildInsert(usersSchema(Dialect.Mysql), aRecord(), []).sql,
        "INSERT INTO `users` (`name`, `age`) VALUES (?, ?)");
}

func testBuildUpdate() {
    def rec as map of string to string init aRecord();
    $rec["id"] = "7";
    def r as Rendered init buildUpdate(usersSchema(Dialect.Postgres), $rec, []);
    # Non-key columns SET, matched by the key last.
    testing.assertEqual(
        $r.sql,
        "UPDATE \"users\" SET \"name\" = $1, \"age\" = $2 WHERE \"id\" = $3");
    testing.assertEqual($r.params[2], "7"); # the key value binds last
}

func testBuildUpdateRequiresKey() {
    testing.assertThrows("updateNoKey", "orm");
}
func updateNoKey() {
    buildUpdate(usersSchema(Dialect.Mysql), aRecord(), []);
} # no "id"

func testBuildByKey() {
    def find as Rendered init buildByKey("SELECT *", usersSchema(Dialect.Mysql), "3");
    testing.assertEqual($find.sql, "SELECT * FROM `users` WHERE `id` = ?");
    testing.assertEqual($find.params[0], "3");
    def del as Rendered init buildByKey("DELETE", usersSchema(Dialect.Postgres), "3");
    testing.assertEqual($del.sql, "DELETE FROM \"users\" WHERE \"id\" = $1");
}

func testCreateTableDialects() {
    testing.assertEqual(
        createTable(usersSchema(Dialect.Postgres)),
        "CREATE TABLE \"users\" (\"id\" INTEGER, \"name\" TEXT, \"age\" INTEGER, PRIMARY KEY " +
            "(\"id\"))");
    def s as Schema init column(schema("blobs", "id", Dialect.Mysql), "id", ColumnKind.Int);
    $s = column($s, "data", ColumnKind.Bytes);
    testing.assertContains(createTable($s), "`data` LONGBLOB");
}

# A primary key that names no column would emit DDL the database refuses.
func createTableKeyNotAColumn() {
    createTable(column(schema("blobs", "id", Dialect.Mysql), "data", ColumnKind.Bytes));
}

func testCreateTableNeedsKeyColumn() {
    testing.assertThrows("createTableKeyNotAColumn", "orm");
}

# Identifiers and operators reach the SQL text unparameterized, so they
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
    testing.assertContains(toSql($q).sql, "\"users\".\"name\" LIKE");
}

# ---- projection / aggregates / OR / IN / GROUP BY / HAVING / joins ----

func testSelectProjection() {
    def q as Query init select(from(usersSchema(Dialect.Postgres)), ["id", "name"]);
    testing.assertEqual(toSql($q).sql, "SELECT \"id\", \"name\" FROM \"users\"");
}

func testCountAndAggregate() {
    testing.assertEqual(
        toSql(count(from(usersSchema(Dialect.Mysql)), "n")).sql,
        "SELECT COUNT(*) AS `n` FROM `users`");
    testing.assertEqual(
        toSql(aggregate(from(usersSchema(Dialect.Mysql)), "SUM", "age", "total")).sql,
        "SELECT SUM(`age`) AS `total` FROM `users`");
    # a plain projection column plus an aggregate render in order.
    testing.assertEqual(
        toSql(count(select(from(usersSchema(Dialect.Postgres)), ["age"]), "n")).sql,
        "SELECT \"age\", COUNT(*) AS \"n\" FROM \"users\"");
}

func testOrWhere() {
    def r as Rendered init toSql(orWhere(
        where(from(usersSchema(Dialect.Postgres)), "age", ">", "18"),
        "name",
        "=",
        "ada"));
    testing.assertEqual($r.sql, "SELECT * FROM \"users\" WHERE \"age\" > $1 OR \"name\" = $2");
    testing.assertEqual(len($r.params), 2);
}

func testWhereIn() {
    def r as Rendered init toSql(whereIn(
        from(usersSchema(Dialect.Postgres)),
        "id",
        ["1", "2", "3"]));
    testing.assertEqual($r.sql, "SELECT * FROM \"users\" WHERE \"id\" IN ($1, $2, $3)");
    testing.assertEqual(len($r.params), 3);
    testing.assertEqual($r.params[2], "3");
    testing.assertEqual(
        toSql(whereIn(from(usersSchema(Dialect.Mysql)), "id", ["4", "5"])).sql,
        "SELECT * FROM `users` WHERE `id` IN (?, ?)");
    testing.assertEqual(
        toSql(whereNotIn(from(usersSchema(Dialect.Mysql)), "id", ["1"])).sql,
        "SELECT * FROM `users` WHERE `id` NOT IN (?)");
}

# An IN condition consumes N placeholders; a following AND continues numbering.
func testInThenAndNumbersPlaceholders() {
    def q as Query init where(
        whereIn(from(usersSchema(Dialect.Postgres)), "id", ["1", "2"]),
        "age",
        ">",
        "18");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM \"users\" WHERE \"id\" IN ($1, $2) AND \"age\" > $3");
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
        "SELECT \"age\", COUNT(*) AS \"n\" FROM \"users\" GROUP BY \"age\" HAVING COUNT(*) > $1");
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
        "SELECT * FROM \"users\" WHERE \"age\" > $1 GROUP BY \"name\" HAVING COUNT(*) > $2");
    testing.assertEqual($r.params[0], "18");
    testing.assertEqual($r.params[1], "2");
}

func testLeftAndRightJoin() {
    def users as Query init from(usersSchema(Dialect.Mysql));
    testing.assertEqual(
        toSql(leftJoin($users, "orders", "users.id", "orders.userId")).sql,
        "SELECT * FROM `users` LEFT JOIN `orders` ON `users`.`id` = `orders`.`userId`");
    testing.assertEqual(
        toSql(rightJoin($users, "orders", "users.id", "orders.userId")).sql,
        "SELECT * FROM `users` RIGHT JOIN `orders` ON `users`.`id` = `orders`.`userId`");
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
        distinctSelect: false,
        columns: [],
        relationNames: []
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
    buildDeleteWhere(usersSchema(Dialect.Postgres), injectedConnectorQuery(), false);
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
        "SELECT * FROM `users` LIMIT 0 OFFSET 0");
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
        "CREATE TABLE \"users\" (\"id\" SERIAL, \"email\" TEXT NOT NULL UNIQUE, \"active\" " +
            "BOOLEAN DEFAULT TRUE, " +
            "\"score\" INTEGER DEFAULT 0, PRIMARY KEY (\"id\"))");
}

func testCreateTableWithAttributesMysql() {
    def s as Schema init schema("users", "id", Dialect.Mysql);
    $s = autoIncrement(column($s, "id", ColumnKind.Int));
    $s = notNull(column($s, "name", ColumnKind.String));
    testing.assertEqual(
        createTable($s),
        "CREATE TABLE `users` (`id` INTEGER AUTO_INCREMENT, `name` LONGTEXT NOT NULL, PRIMARY " +
            "KEY (`id`))");
}

func testStringDefaultEscaping() {
    def s as Schema init withDefault(
        column(
            column(schema("t", "id", Dialect.Postgres), "id", ColumnKind.Int),
            "note",
            ColumnKind.String),
        "it's ok");
    testing.assertContains(createTable($s), "\"note\" TEXT DEFAULT 'it''s ok'");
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
    def pg as Dialect init Dialect.Postgres;
    def my as Dialect init Dialect.Mysql;
    testing.assertEqual(dropTable("users", $pg), "DROP TABLE \"users\"");
    testing.assertEqual(
        dropTable("users", $my, DropOptions{ifExists: true}),
        "DROP TABLE IF EXISTS `users`");
    testing.assertEqual(
        addColumn("users", "age", ColumnKind.Int, $pg),
        "ALTER TABLE \"users\" ADD COLUMN \"age\" INTEGER");
    testing.assertEqual(dropColumn("users", "age", $my), "ALTER TABLE `users` DROP COLUMN `age`");
    testing.assertEqual(
        renameColumn("users", "name", "full_name", $pg),
        "ALTER TABLE \"users\" RENAME COLUMN \"name\" TO \"full_name\"");
    def u as Schema init column(
        column(
            column(schema("users", "id", $pg), "email", ColumnKind.String),
            "last",
            ColumnKind.String),
        "first",
        ColumnKind.String);
    testing.assertEqual(
        createIndex($u, "idxEmail", ["email"], true),
        "CREATE UNIQUE INDEX \"idxEmail\" ON \"users\" (\"email\")");
    testing.assertEqual(
        createIndex($u, "idxName", ["last", "first"], false),
        "CREATE INDEX \"idxName\" ON \"users\" (\"last\", \"first\")");
    testing.assertEqual(dropIndexOn("users", "idxEmail", $pg), "DROP INDEX \"idxEmail\"");
    testing.assertEqual(dropIndexOn("users", "idxEmail", $my), "DROP INDEX `idxEmail` ON `users`");
    testing.assertEqual(
        addForeignKey("posts", "fkAuthor", "author_id", "authors", "id", $pg),
        "ALTER TABLE \"posts\" ADD CONSTRAINT \"fkAuthor\" FOREIGN KEY (\"author_id\") " +
            "REFERENCES \"authors\" (\"id\")");
    testing.assertEqual(
        dropForeignKey("posts", "fkAuthor", $pg),
        "ALTER TABLE \"posts\" DROP CONSTRAINT \"fkAuthor\"");
    testing.assertEqual(
        dropForeignKey("posts", "fkAuthor", $my),
        "ALTER TABLE `posts` DROP FOREIGN KEY `fkAuthor`");
}

func ddlInjectTable() {
    dropTable("t; DROP TABLE x", Dialect.Postgres);
}
func ddlInjectIndexCol() {
    createIndex(usersSchema(Dialect.Postgres), "i", ["a; DROP"], false);
}
func testDdlInjectionBlocked() {
    testing.assertThrows("ddlInjectTable", "orm");
    testing.assertThrows("ddlInjectIndexCol", "orm");
}

# ---- relations ----

# The tables the relation tests link: authors (id, name), posts (id, authorId,
# title), tags (id, label), comments (id, authorId).
func authorsTbl(d as Dialect) as Schema {
    return column(
        column(schema("authors", "id", $d), "id", ColumnKind.Int),
        "name",
        ColumnKind.String);
}
func postsTbl(d as Dialect) as Schema {
    def s as Schema init column(schema("posts", "id", $d), "id", ColumnKind.Int);
    $s = column($s, "authorId", ColumnKind.Int);
    return column($s, "title", ColumnKind.String);
}
func tagsTbl(d as Dialect) as Schema {
    return column(
        column(schema("tags", "id", $d), "id", ColumnKind.Int),
        "label",
        ColumnKind.String);
}
func commentsTbl(d as Dialect) as Schema {
    return column(
        column(schema("comments", "id", $d), "id", ColumnKind.Int),
        "authorId",
        ColumnKind.Int);
}

func testRelationBuilders() {
    def authors as Schema init authorsTbl(Dialect.Postgres);
    $authors = oneToMany($authors, "posts", postsTbl(Dialect.Postgres), "authorId");
    testing.assertEqual(len($authors.relations), 1);
    def r as Relation init $authors.relations[0];
    testing.assertEqual($r.name, "posts");
    testing.assertEqual($r.kind, RelationKind.HasMany);
    testing.assertEqual($r.target, "posts");
    testing.assertEqual($r.foreignKey, "authorId");
    testing.assertEqual($r.localKey, "id"); # authors' primary key
    testing.assertEqual(len($r.targetColumns), 3); # posts' columns, for their kinds

    def posts as Schema init belongsTo(
        postsTbl(Dialect.Postgres),
        "author",
        authorsTbl(Dialect.Postgres),
        "authorId");
    def b as Relation init $posts.relations[0];
    testing.assertEqual($b.kind, RelationKind.BelongsTo);
    testing.assertEqual($b.foreignKey, "authorId"); # on this (posts) table
    testing.assertEqual($b.localKey, "id"); # the target schema's primary key

    def m2m as Schema init manyToMany(
        postsTbl(Dialect.Postgres),
        "tags",
        tagsTbl(Dialect.Postgres),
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
        authorsTbl(Dialect.Postgres),
        "posts",
        postsTbl(Dialect.Postgres),
        "authorId");
    def q as Query init joinRelation(from($authors), $authors, "posts");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM \"authors\" INNER JOIN \"posts\" ON \"posts\".\"authorId\" = " +
            "\"authors\".\"id\"");
}

func testJoinRelationBelongsTo() {
    def posts as Schema init belongsTo(
        postsTbl(Dialect.Postgres),
        "author",
        authorsTbl(Dialect.Postgres),
        "authorId");
    def q as Query init joinRelation(from($posts), $posts, "author");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM \"posts\" INNER JOIN \"authors\" ON \"posts\".\"authorId\" = " +
            "\"authors\".\"id\"");
}

func testJoinRelationManyToMany() {
    def posts as Schema init manyToMany(
        postsTbl(Dialect.Postgres),
        "tags",
        tagsTbl(Dialect.Postgres),
        "postTags",
        "postId",
        "tagId");
    def q as Query init joinRelation(from($posts), $posts, "tags");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM \"posts\" INNER JOIN \"postTags\" ON \"postTags\".\"postId\" = " +
            "\"posts\".\"id\" " +
            "INNER JOIN \"tags\" ON \"postTags\".\"tagId\" = \"tags\".\"id\"");
}

func unknownRelation() {
    def s as Schema init schema("authors", "id", Dialect.Postgres);
    joinRelation(from($s), $s, "nope");
}
func relationInjection() {
    def target as Schema init postsTbl(Dialect.Postgres);
    $target.table = "posts; DROP TABLE x";
    oneToMany(authorsTbl(Dialect.Postgres), "posts", $target, "authorId");
}
func testRelationGuards() {
    testing.assertThrows("unknownRelation", "orm");
    testing.assertThrows("relationInjection", "orm");
}

# ---- eager loading (pure logic; a hand-built Result needs no DB) ----

func testWithMarksRelations() {
    def authors as Schema init oneToMany(
        authorsTbl(Dialect.Postgres),
        "posts",
        postsTbl(Dialect.Postgres),
        "authorId");
    def q as Query init with(from($authors), "posts");
    testing.assertEqual(len($q.withRelations), 1);
    testing.assertEqual($q.withRelations[0], "posts");
    testing.assertEqual(toSql($q).sql, "SELECT * FROM \"authors\""); # with is ignored by toSql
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
        throughTargetKey: "",
        targetColumns: []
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
        oneToMany(authorsTbl(Dialect.Postgres), "posts", postsTbl(Dialect.Postgres), "authorId"),
        "comments",
        commentsTbl(Dialect.Postgres),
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

# The builders' options left out.
func noUpsert() as UpsertOptions {
    def o as UpsertOptions;
    return $o;
}
func noUpdateWhere() as UpdateWhereOptions {
    def o as UpdateWhereOptions;
    return $o;
}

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
    def r as Rendered init buildUpsert(
        upsertSchema(Dialect.Postgres),
        upsertRecord(),
        ["id"],
        noUpsert());
    testing.assertEqual(
        $r.sql,
        "INSERT INTO \"users\" (\"id\", \"email\", \"name\") VALUES ($1, $2, $3) ON CONFLICT " +
            "(\"id\") DO UPDATE SET " +
            "\"email\" = EXCLUDED.\"email\", \"name\" = EXCLUDED.\"name\"");
    testing.assertEqual(len($r.params), 3);
}

func testBuildUpsertMysql() {
    def r as Rendered init buildUpsert(
        upsertSchema(Dialect.Mysql),
        upsertRecord(),
        ["id"],
        noUpsert());
    testing.assertEqual(
        $r.sql,
        "INSERT INTO `users` (`id`, `email`, `name`) VALUES (?, ?, ?) ON DUPLICATE KEY UPDATE " +
            "`email` = " +
            "VALUES(`email`), `name` = VALUES(`name`)");
}

func testBuildUpsertNoUpdateColumns() {
    def rec as map of string to string init {};
    $rec["id"] = "1"; # only the conflict column is present
    testing.assertContains(
        buildUpsert(upsertSchema(Dialect.Postgres), $rec, ["id"], noUpsert()).sql,
        "ON CONFLICT (\"id\") DO NOTHING");
    testing.assertContains(
        buildUpsert(upsertSchema(Dialect.Mysql), $rec, ["id"], noUpsert()).sql,
        "ON DUPLICATE KEY UPDATE `id` = `id`");
}

func testBuildInsertMany() {
    def r1 as map of string to string init {};
    $r1["id"] = "1";
    $r1["name"] = "a";
    def r2 as map of string to string init {};
    $r2["id"] = "2";
    $r2["name"] = "b";
    def cols as list of string init insertColumns(usersSchema(Dialect.Postgres), [$r1, $r2]);
    testing.assertEqual(len($cols), 2); # id, name (age absent)
    def r as Rendered init buildInsertManyChunk(usersSchema(Dialect.Postgres), $cols, [$r1, $r2]);
    testing.assertEqual(
        $r.sql,
        "INSERT INTO \"users\" (\"id\", \"name\") VALUES ($1, $2), ($3, $4)");
    testing.assertEqual(len($r.params), 4);
    testing.assertEqual($r.params[2], "2");
}

# Records that set different columns: the union of their columns, in schema
# order, and DEFAULT where a record lacks one (was refused).
func testInsertManyDifferingRows() {
    def recs as list of map of string to string init [
        {"id": "1", "name": "a"},
        {"id": "2", "age": "30"},
        {"name": "c"}
    ];
    def cols as list of string init insertColumns(usersSchema(Dialect.Postgres), $recs);
    testing.assertEqual($cols, ["id", "name", "age"]);
    def pg as Rendered init buildInsertManyChunk(usersSchema(Dialect.Postgres), $cols, $recs);
    testing.assertEqual(
        $pg.sql,
        "INSERT INTO \"users\" (\"id\", \"name\", \"age\") VALUES ($1, $2, DEFAULT), " +
            "($3, DEFAULT, $4), (DEFAULT, $5, DEFAULT)");
    testing.assertEqual($pg.params, ["1", "a", "2", "30", "c"]);
    testing.assertEqual(
        buildInsertManyChunk(usersSchema(Dialect.Mysql), $cols, $recs).sql,
        "INSERT INTO `users` (`id`, `name`, `age`) VALUES (?, ?, DEFAULT), (?, DEFAULT, ?), " +
            "(DEFAULT, ?, DEFAULT)");
}

func testBuildUpdateWhere() {
    def assign as map of string to string init {};
    $assign["name"] = "alice";
    def q as Query init where(from(usersSchema(Dialect.Postgres)), "age", ">", "18");
    def r as Rendered init buildUpdateWhere(
        usersSchema(Dialect.Postgres),
        $assign,
        $q,
        noUpdateWhere());
    # SET placeholders first, then WHERE placeholders.
    testing.assertEqual($r.sql, "UPDATE \"users\" SET \"name\" = $1 WHERE \"age\" > $2");
    testing.assertEqual($r.params[0], "alice");
    testing.assertEqual($r.params[1], "18");
}

func testBuildDeleteWhere() {
    def q as Query init whereIn(from(usersSchema(Dialect.Mysql)), "id", ["1", "2"]);
    def r as Rendered init buildDeleteWhere(usersSchema(Dialect.Mysql), $q, false);
    testing.assertEqual($r.sql, "DELETE FROM `users` WHERE `id` IN (?, ?)");
    testing.assertEqual(len($r.params), 2);
}

func updateWhereNoCond() {
    def assign as map of string to string init {};
    $assign["name"] = "x";
    buildUpdateWhere(
        usersSchema(Dialect.Postgres),
        $assign,
        from(usersSchema(Dialect.Postgres)),
        noUpdateWhere());
}
func deleteWhereNoCond() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), from(usersSchema(Dialect.Postgres)), false);
}
func upsertNoConflict() {
    def empty as list of string init [];
    buildUpsert(upsertSchema(Dialect.Postgres), upsertRecord(), $empty, noUpsert());
}
func updateWhereInjection() {
    def bad as map of string to string init {};
    $bad["name; DROP TABLE x"] = "v";
    buildUpdateWhere(
        usersSchema(Dialect.Postgres),
        $bad,
        where(from(usersSchema(Dialect.Postgres)), "id", "=", "1"),
        noUpdateWhere());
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
        "SELECT * FROM \"users\" WHERE \"age\" IS NULL");
    testing.assertEqual(
        toSql(whereNotNull(from(usersSchema(Dialect.Mysql)), "name")).sql,
        "SELECT * FROM `users` WHERE `name` IS NOT NULL");
    # an IS NULL consumes no placeholder, so a following valued condition is still $1.
    def r as Rendered init toSql(where(
        whereNull(from(usersSchema(Dialect.Postgres)), "age"),
        "name",
        "=",
        "ada"));
    testing.assertEqual($r.sql, "SELECT * FROM \"users\" WHERE \"age\" IS NULL AND \"name\" = $1");
    testing.assertEqual(len($r.params), 1);
}

func testWhereBetween() {
    def r as Rendered init toSql(whereBetween(
        from(usersSchema(Dialect.Postgres)),
        "age",
        "18",
        "65"));
    testing.assertEqual($r.sql, "SELECT * FROM \"users\" WHERE \"age\" BETWEEN $1 AND $2");
    testing.assertEqual($r.params[1], "65");
    testing.assertEqual(
        toSql(whereBetween(from(usersSchema(Dialect.Mysql)), "age", "1", "9")).sql,
        "SELECT * FROM `users` WHERE `age` BETWEEN ? AND ?");
    # BETWEEN consumes two placeholders; a following condition continues at $3.
    testing.assertEqual(
        toSql(where(
            whereBetween(from(usersSchema(Dialect.Postgres)), "age", "1", "9"),
            "name",
            "=",
            "x")).sql,
        "SELECT * FROM \"users\" WHERE \"age\" BETWEEN $1 AND $2 AND \"name\" = $3");
}

func testDistinct() {
    testing.assertEqual(
        toSql(distinct(select(from(usersSchema(Dialect.Postgres)), ["name"]))).sql,
        "SELECT DISTINCT \"name\" FROM \"users\"");
}

func testPage() {
    testing.assertEqual(
        toSql(page(from(usersSchema(Dialect.Postgres)), 1, 10)).sql,
        "SELECT * FROM \"users\" LIMIT 10 OFFSET 0");
    testing.assertEqual(
        toSql(page(from(usersSchema(Dialect.Mysql)), 3, 10)).sql,
        "SELECT * FROM `users` LIMIT 10 OFFSET 20");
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

# HAVING placeholders number after the WHERE ones, which the shared
# renderWhereClause renders (a BETWEEN uses two).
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
        "SELECT * FROM \"users\" WHERE \"age\" BETWEEN $1 AND $2 GROUP BY \"name\" HAVING " +
            "COUNT(*) > $3");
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

# ---- quoting ----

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
        "CREATE TABLE \"posts\" (\"id\" INTEGER, \"authorId\" INTEGER, \"title\" TEXT, PRIMARY " +
            "KEY (\"id\"))");
    testing.assertEqual(
        createTable($my),
        "CREATE TABLE `posts` (`id` INTEGER, `authorId` INTEGER, `title` LONGTEXT, PRIMARY KEY " +
            "(`id`))");
    def rec as map of string to string init {"id": "1", "authorId": "7", "title": "t"};
    testing.assertEqual(
        buildInsert($pg, $rec, []).sql,
        "INSERT INTO \"posts\" (\"id\", \"authorId\", \"title\") VALUES ($1, $2, $3)");
    testing.assertEqual(
        buildUpdate($my, $rec, []).sql,
        "UPDATE `posts` SET `authorId` = ?, `title` = ? WHERE `id` = ?");
    testing.assertEqual(
        buildUpsert($pg, $rec, ["id"], noUpsert()).sql,
        "INSERT INTO \"posts\" (\"id\", \"authorId\", \"title\") VALUES ($1, $2, $3) ON CONFLICT " +
            "(\"id\") " +
            "DO UPDATE SET \"authorId\" = EXCLUDED.\"authorId\", \"title\" = EXCLUDED.\"title\"");
    testing.assertEqual(
        buildInsertManyChunk($my, ["id", "authorId"], [{"id": "1", "authorId": "2"}]).sql,
        "INSERT INTO `posts` (`id`, `authorId`) VALUES (?, ?)");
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
        "SELECT \"authorId\", MAX(\"postId\") AS \"lastId\" FROM \"posts\" " +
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
        "ALTER TABLE `userPosts` DROP FOREIGN KEY `fkAuthor`");
}

# The DDL builders take a dialect, so they quote a mixed-case name as
# createTable does, and index and constraint names agree between create and
# drop.
func testDdlBuildersQuoteMixedCase() {
    def pg as Dialect init Dialect.Postgres;
    testing.assertEqual(dropTable("userPosts", $pg), "DROP TABLE \"userPosts\"");
    testing.assertEqual(
        dropColumn("posts", "authorId", $pg),
        "ALTER TABLE \"posts\" DROP COLUMN \"authorId\"");
    testing.assertEqual(
        renameColumn("posts", "title", "subTitle", Dialect.Mysql),
        "ALTER TABLE `posts` RENAME COLUMN `title` TO `subTitle`");
    testing.assertEqual(
        createIndex(mixedSchema($pg), "idxAuthor", ["authorId"], false),
        "CREATE INDEX \"idxAuthor\" ON \"posts\" (\"authorId\")");
    testing.assertEqual(
        addForeignKey("posts", "fkAuthor", "authorId", "authors", "id", Dialect.Mysql),
        "ALTER TABLE `posts` ADD CONSTRAINT `fkAuthor` FOREIGN KEY (`authorId`) REFERENCES " +
            "`authors` (`id`)");
}

# ---- updateWhere / deleteWhere scope ----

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
    buildDeleteWhere(usersSchema(Dialect.Postgres), limit(scopedBase(), 1), false);
}
func deleteWithOrder() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), orderBy(scopedBase(), "age", "asc"), false);
}
func deleteWithJoin() {
    buildDeleteWhere(
        usersSchema(Dialect.Postgres),
        join(scopedBase(), "orders", "orders.uid", "users.id"),
        false);
}
func deleteWithOffset() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), offset(scopedBase(), 5), false);
}
func deleteWithHaving() {
    buildDeleteWhere(
        usersSchema(Dialect.Postgres),
        having(scopedBase(), "COUNT", "*", ">", "1"),
        false);
}
func deleteWithSelect() {
    buildDeleteWhere(usersSchema(Dialect.Postgres), select(scopedBase(), ["id"]), false);
}
func deleteOtherTable() {
    # a query built for `orders` must not delete from `users`
    buildDeleteWhere(
        usersSchema(Dialect.Postgres),
        where(from(ordersSchema()), "total", ">", "0"),
        false);
}
func updateOtherTable() {
    buildUpdateWhere(
        usersSchema(Dialect.Postgres),
        {"age": "1"},
        where(from(ordersSchema()), "total", ">", "0"),
        noUpdateWhere());
}
func updateWithLimit() {
    buildUpdateWhere(
        usersSchema(Dialect.Postgres),
        {"age": "1"},
        limit(scopedBase(), 1),
        noUpdateWhere());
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
        buildDeleteWhere(usersSchema(Dialect.Postgres), scopedBase(), false).sql,
        "DELETE FROM \"users\" WHERE \"age\" > $1");
}

# ---- record keys ----

func insertUnknownKey() {
    buildInsert(usersSchema(Dialect.Postgres), {"id": "1", "nmae": "ada"}, []);
}
func insertEmpty() {
    buildInsert(usersSchema(Dialect.Postgres), {}, []);
}
func updateUnknownKey() {
    buildUpdate(usersSchema(Dialect.Postgres), {"id": "1", "nmae": "ada"}, []);
}
func updateKeyOnly() {
    buildUpdate(usersSchema(Dialect.Postgres), {"id": "1"}, []);
}
func upsertUnknownKey() {
    buildUpsert(usersSchema(Dialect.Postgres), {"id": "1", "nmae": "ada"}, ["id"], noUpsert());
}
func insertManyUnknownFirst() {
    def sess as Session;
    insertMany($sess, usersSchema(Dialect.Postgres), [{"id": "1", "nmae": "ada"}]);
}
func insertManyUnknownLater() {
    def sess as Session;
    insertMany($sess, usersSchema(Dialect.Postgres), [{"id": "1"}, {"id": "2", "nmae": "x"}]);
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

# ---- hand-built queries ----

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
    buildDeleteWhere(usersSchema(Dialect.Postgres), $q, false);
}
func testHandBuiltQueryChecked() {
    testing.assertThrows("lowercaseIn", "orm");
    testing.assertThrows("countMismatch", "orm");
    testing.assertThrows("betweenOneValue", "orm");
    testing.assertThrows("havingIsNull", "orm");
    testing.assertThrows("havingParamMismatch", "orm");
    testing.assertThrows("deleteLowercaseIn", "orm");
}

# ---- dotted DDL names ----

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
                autoIncrement: false,
                maxLength: 0,
                defaultNow: false,
                references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
                exact: false
            }
        ],
        primaryKey: "users.id",
        dialect: Dialect.Postgres,
        relations: []
    });
}
func dottedRelationKey() {
    oneToMany(authorsTbl(Dialect.Postgres), "posts", postsTbl(Dialect.Postgres), "posts.authorId");
}
func testDottedDdlNamesRefused() {
    testing.assertThrows("dottedColumn", "orm");
    testing.assertThrows("dottedKey", "orm");
    testing.assertThrows("dottedLiteral", "orm");
    testing.assertThrows("dottedRelationKey", "orm");
    # a schema-qualified table stays allowed
    testing.assertEqual(
        toSql(from(schema("app.users", "id", Dialect.Postgres))).sql,
        "SELECT * FROM \"app\".\"users\"");
}

# ---- builder cost ----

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
    testing.assertTrue(strings.endsWith($r.sql, "OR \"name\" = $23000"));
    testing.assertTrue($ms < timeBudget(5000));
}

# ---- M32.28: one schema for MySQL and PostgreSQL ----

# A key table (`groups`, a name MySQL reserves) keyed by a bounded string.
func groupsSchema(dialect as Dialect) {
    def s as Schema init schema("groups", "key", $dialect);
    $s = column(
        $s,
        "key",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 64,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    $s = column(
        $s,
        "rank",
        ColumnKind.Int,
        ColumnOptions{
            notNull: true,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    $s = column($s, "note", ColumnKind.String);
    return $s;
}

func testBoundedStringsAndReservedNames() {
    testing.assertEqual(
        createTable(groupsSchema(Dialect.Mysql)),
        "CREATE TABLE `groups` (`key` VARCHAR(64), `rank` INTEGER NOT NULL, `note` LONGTEXT, " +
            "PRIMARY KEY (`key`))");
    testing.assertEqual(
        createTable(groupsSchema(Dialect.Postgres)),
        "CREATE TABLE \"groups\" (\"key\" VARCHAR(64), \"rank\" INTEGER NOT NULL, \"note\" TEXT, " +
            "PRIMARY KEY (\"key\"))");
    testing.assertEqual(
        toSql(orderBy(
            where(from(groupsSchema(Dialect.Mysql)), "key", "=", "a"),
            "rank",
            "desc")).sql,
        "SELECT * FROM `groups` WHERE `key` = ? ORDER BY `rank` DESC");
    def b as Schema init column(schema("blobs", "id", Dialect.Postgres), "id", ColumnKind.Int);
    testing.assertContains(createTable(column($b, "data", ColumnKind.Bytes)), "\"data\" BYTEA");
}

func unboundedKeyMysql() {
    def s as Schema init column(schema("t", "name", Dialect.Mysql), "name", ColumnKind.String);
    createTable($s);
}
func unboundedUniqueMysql() {
    def s as Schema init column(schema("t", "id", Dialect.Mysql), "id", ColumnKind.Int);
    createTable(column(
        $s,
        "email",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: true,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        }));
}
func unboundedIndexMysql() {
    def s as Schema init column(schema("t", "id", Dialect.Mysql), "id", ColumnKind.Int);
    createIndex(column($s, "email", ColumnKind.String), "idxEmail", ["email"], false);
}
func bytesKeyMysql() {
    createTable(column(schema("t", "h", Dialect.Mysql), "h", ColumnKind.Bytes));
}
func longKeyMysql() {
    def s as Schema init schema("t", "name", Dialect.Mysql);
    createTable(column(
        $s,
        "name",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 769,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        }));
}
func longIndexMysql() {
    def s as Schema init column(schema("t", "id", Dialect.Mysql), "id", ColumnKind.Int);
    $s = column(
        $s,
        "a",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 400,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    $s = column(
        $s,
        "b",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 400,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    createIndex($s, "idxAb", ["a", "b"], true);
}
func unboundedFkMysql() {
    def s as Schema init column(schema("t", "id", Dialect.Mysql), "id", ColumnKind.Int);
    def fk as ForeignKey init ForeignKey{table: "u", column: "name", onDelete: "", onUpdate: ""};
    createTable(column(
        $s,
        "owner",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: $fk,
            exact: false
        }));
}
func unboundedUniqueAddColumnMysql() {
    addColumn(
        "t",
        "email",
        ColumnKind.String,
        Dialect.Mysql,
        ColumnOptions{
            notNull: false,
            unique: true,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
}
func indexUnknownColumn() {
    createIndex(usersSchema(Dialect.Postgres), "idxX", ["nmae"], false);
}
func testMysqlKeyRules() {
    testing.assertThrows("unboundedKeyMysql", "orm");
    testing.assertThrows("unboundedUniqueMysql", "orm");
    testing.assertThrows("unboundedIndexMysql", "orm");
    testing.assertThrows("bytesKeyMysql", "orm");
    testing.assertThrows("longKeyMysql", "orm");
    testing.assertThrows("longIndexMysql", "orm");
    testing.assertThrows("unboundedFkMysql", "orm");
    testing.assertThrows("unboundedUniqueAddColumnMysql", "orm");
    testing.assertThrows("indexUnknownColumn", "orm");
    # 768 characters are 3,072 bytes: the limit itself is accepted
    def s as Schema init schema("t", "name", Dialect.Mysql);
    testing.assertContains(
        createTable(column(
            $s,
            "name",
            ColumnKind.String,
            ColumnOptions{
                notNull: false,
                unique: false,
                autoIncrement: false,
                maxLength: 768,
                hasDefault: false,
                default: "",
                defaultNow: false,
                references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
                exact: false
            })),
        "`name` VARCHAR(768)");
    # 380 + 380 characters and an Int: 3,044 bytes
    def m as Schema init column(schema("t", "id", Dialect.Mysql), "id", ColumnKind.Int);
    $m = column(
        $m,
        "a",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 380,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    $m = column(
        $m,
        "b",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 380,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    testing.assertEqual(
        createIndex($m, "idxAb", ["a", "b", "id"], true),
        "CREATE UNIQUE INDEX `idxAb` ON `t` (`a`, `b`, `id`)");
    # PostgreSQL indexes an unbounded TEXT
    def p as Schema init column(schema("t", "name", Dialect.Postgres), "name", ColumnKind.String);
    testing.assertContains(createTable($p), "PRIMARY KEY (\"name\")");
    testing.assertContains(
        createIndex(column($p, "x", ColumnKind.String), "idxX", ["x"], false),
        "(\"x\")");
}

# A Bool is "true" / "false" in a record on both dialects and 1 / 0 on
# MySQL's wire, in records and in WHERE values.
func flagsSchema(dialect as Dialect) {
    def s as Schema init column(schema("flags", "id", $dialect), "id", ColumnKind.Int);
    return column($s, "active", ColumnKind.Bool);
}
func boolBadValue() {
    buildInsert(flagsSchema(Dialect.Mysql), {"id": "1", "active": "yes"}, []);
}
func boolBadWhere() {
    toSql(where(from(flagsSchema(Dialect.Postgres)), "active", "=", "1"));
}
func testBoolPerDialect() {
    def rec as map of string to string init {"id": "1", "active": "true"};
    testing.assertEqual(buildInsert(flagsSchema(Dialect.Mysql), $rec, []).params, ["1", "1"]);
    testing.assertEqual(buildInsert(flagsSchema(Dialect.Postgres), $rec, []).params, ["1", "true"]);
    def q as Query init where(from(flagsSchema(Dialect.Mysql)), "active", "=", "false");
    testing.assertEqual(toSql($q).params, ["0"]);
    testing.assertEqual(
        toSql(whereIn(from(flagsSchema(Dialect.Mysql)), "flags.active", ["true", "false"])).params,
        ["1", "0"]);
    testing.assertEqual(
        toSql(where(from(flagsSchema(Dialect.Postgres)), "active", "=", "false")).params,
        ["false"]);
    testing.assertEqual(
        buildUpdateWhere(
            flagsSchema(Dialect.Mysql),
            {"active": "false"},
            where(from(flagsSchema(Dialect.Mysql)), "active", "=", "true"),
            noUpdateWhere()).params,
        ["0", "1"]);
    testing.assertEqual(
        buildUpdate(flagsSchema(Dialect.Mysql), {"id": "2", "active": "false"}, []).params,
        ["0", "2"]);
    # an Int column's value passes as it is
    testing.assertEqual(
        toSql(where(from(flagsSchema(Dialect.Mysql)), "id", "=", "1")).params,
        ["1"]);
    testing.assertThrows("boolBadValue", "orm");
    testing.assertThrows("boolBadWhere", "orm");
}

# A Time column: TIMESTAMP(6) WITH TIME ZONE / DATETIME(6), values ISO 8601 in
# UTC with microseconds, a defaultNow in UTC.
func eventsSchema(dialect as Dialect) {
    def s as Schema init column(schema("events", "id", $dialect), "id", ColumnKind.Int);
    $s = column(
        $s,
        "at",
        ColumnKind.Time,
        ColumnOptions{
            notNull: true,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: true,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    return column($s, "due", ColumnKind.Time);
}
func timeWithOffset() {
    buildInsert(
        eventsSchema(Dialect.Postgres),
        {"id": "1", "due": "2026-12-17T10:00:00+01:00"},
        []);
}
func timeWithoutZone() {
    buildInsert(eventsSchema(Dialect.Mysql), {"id": "1", "due": "2026-12-17 10:00:00"}, []);
}
func timeBadDate() {
    toSql(where(from(eventsSchema(Dialect.Mysql)), "due", "<", "2026-13-01T00:00:00Z"));
}
func timeSevenDigits() {
    buildInsert(
        eventsSchema(Dialect.Mysql),
        {"id": "1", "due": "2026-12-17T10:00:00.1234567Z"},
        []);
}
func testTimeKind() {
    testing.assertEqual(
        createTable(eventsSchema(Dialect.Postgres)),
        "CREATE TABLE \"events\" (\"id\" INTEGER, \"at\" TIMESTAMP(6) WITH TIME ZONE NOT NULL " +
            "DEFAULT CURRENT_TIMESTAMP, \"due\" TIMESTAMP(6) WITH TIME ZONE, " +
            "PRIMARY KEY (\"id\"))");
    testing.assertEqual(
        createTable(eventsSchema(Dialect.Mysql)),
        "CREATE TABLE `events` (`id` INTEGER, `at` DATETIME(6) NOT NULL DEFAULT " +
            "(UTC_TIMESTAMP(6)), `due` DATETIME(6), PRIMARY KEY (`id`))");
    def rec as map of string to string init {"id": "1", "due": "2026-12-17T10:00:00.5Z"};
    testing.assertEqual(
        buildInsert(eventsSchema(Dialect.Mysql), $rec, []).params[1],
        "2026-12-17 10:00:00.500000");
    testing.assertEqual(
        buildInsert(eventsSchema(Dialect.Postgres), $rec, []).params[1],
        "2026-12-17T10:00:00.500000Z");
    testing.assertEqual(
        toSql(whereBetween(
            from(eventsSchema(Dialect.Mysql)),
            "due",
            "2026-01-01T00:00:00Z",
            "2026-12-31T23:59:59.999999Z")).params,
        ["2026-01-01 00:00:00.000000", "2026-12-31 23:59:59.999999"]);
    # what the servers return, in the record form
    testing.assertEqual(normTime("2026-12-17 10:00:00.123456", "t"), "2026-12-17T10:00:00.123456Z");
    testing.assertEqual(
        normTime("2026-12-17T11:00:00.1+01:00", "t"),
        "2026-12-17T10:00:00.100000Z");
    testing.assertEqual(normTime("2026-12-17T10:00:00Z", "t"), "2026-12-17T10:00:00.000000Z");
    testing.assertThrows("timeWithOffset", "orm");
    testing.assertThrows("timeWithoutZone", "orm");
    testing.assertThrows("timeBadDate", "orm");
    testing.assertThrows("timeSevenDigits", "orm");
    # a Time default is written per dialect
    def d as Schema init column(schema("t", "id", Dialect.Mysql), "id", ColumnKind.Int);
    $d = column(
        $d,
        "at",
        ColumnKind.Time,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: true,
            default: "2000-01-01T00:00:00Z",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    testing.assertContains(
        createTable($d),
        "`at` DATETIME(6) DEFAULT '2000-01-01 00:00:00.000000'");
}

# A Bytes value is base64 in a record: the server decodes it on the way in.
func blobsSchema(dialect as Dialect) {
    def s as Schema init column(schema("blobs", "id", $dialect), "id", ColumnKind.Int);
    return column($s, "data", ColumnKind.Bytes);
}
func bytesNotBase64() {
    buildInsert(blobsSchema(Dialect.Postgres), {"id": "1", "data": "not base64!"}, []);
}
func bytesNonCanonical() {
    buildInsert(blobsSchema(Dialect.Mysql), {"id": "1", "data": "AQ="}, []);
}
func testBytesBase64() {
    def rec as map of string to string init {"id": "1", "data": "AP8="};
    def pg as Rendered init buildInsert(blobsSchema(Dialect.Postgres), $rec, []);
    testing.assertEqual(
        $pg.sql,
        "INSERT INTO \"blobs\" (\"id\", \"data\") VALUES ($1, decode($2, 'base64'))");
    testing.assertEqual($pg.params, ["1", "AP8="]);
    testing.assertEqual(
        buildInsert(blobsSchema(Dialect.Mysql), $rec, []).sql,
        "INSERT INTO `blobs` (`id`, `data`) VALUES (?, FROM_BASE64(?))");
    testing.assertEqual(
        buildUpdate(blobsSchema(Dialect.Mysql), $rec, []).sql,
        "UPDATE `blobs` SET `data` = FROM_BASE64(?) WHERE `id` = ?");
    testing.assertEqual(
        buildUpsert(blobsSchema(Dialect.Postgres), $rec, ["id"], noUpsert()).sql,
        "INSERT INTO \"blobs\" (\"id\", \"data\") VALUES ($1, decode($2, 'base64')) ON CONFLICT " +
            "(\"id\") DO UPDATE SET \"data\" = EXCLUDED.\"data\"");
    testing.assertEqual(
        buildInsertManyChunk(blobsSchema(Dialect.Mysql), ["id", "data"], [$rec, $rec]).sql,
        "INSERT INTO `blobs` (`id`, `data`) VALUES (?, FROM_BASE64(?)), (?, FROM_BASE64(?))");
    testing.assertEqual(
        toSql(whereIn(from(blobsSchema(Dialect.Postgres)), "data", ["AA==", "AP8="])).sql,
        "SELECT * FROM \"blobs\" WHERE \"data\" IN (decode($1, 'base64'), decode($2, 'base64'))");
    testing.assertThrows("bytesNotBase64", "orm");
    testing.assertThrows("bytesNonCanonical", "orm");
    # a Bytes default is base64 too, rendered as a hex literal
    def opts as ColumnOptions init ColumnOptions{
        notNull: false,
        unique: false,
        autoIncrement: false,
        maxLength: 0,
        hasDefault: true,
        default: "aGk=",
        defaultNow: false,
        references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
        exact: false
    };
    def m as Schema init column(schema("t", "id", Dialect.Mysql), "id", ColumnKind.Int);
    testing.assertContains(
        createTable(column($m, "b", ColumnKind.Bytes, $opts)),
        "`b` LONGBLOB DEFAULT (X'6869')");
    def p as Schema init column(schema("t", "id", Dialect.Postgres), "id", ColumnKind.Int);
    testing.assertContains(
        createTable(column($p, "b", ColumnKind.Bytes, $opts)),
        "\"b\" BYTEA DEFAULT decode('6869', 'hex')");
}

# MySQL refuses a literal DEFAULT on LONGTEXT; a bounded string takes one.
func unboundedDefaultMysql() {
    def s as Schema init column(schema("t", "id", Dialect.Mysql), "id", ColumnKind.Int);
    createTable(column(
        $s,
        "note",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: true,
            default: "x",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        }));
}
func testMysqlDefaults() {
    testing.assertThrows("unboundedDefaultMysql", "orm");
    def s as Schema init column(schema("t", "id", Dialect.Mysql), "id", ColumnKind.Int);
    $s = column(
        $s,
        "note",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 20,
            hasDefault: true,
            default: "it's",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    testing.assertContains(createTable($s), "`note` VARCHAR(20) DEFAULT 'it''s'");
    def p as Schema init column(schema("t", "id", Dialect.Postgres), "id", ColumnKind.Int);
    $p = column(
        $p,
        "note",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: true,
            default: "x",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    testing.assertContains(createTable($p), "\"note\" TEXT DEFAULT 'x'");
}

# column() takes every attribute in one call; the old setters still give the same
# Column.
func testColumnOptions() {
    def s as Schema init schema("accounts", "id", Dialect.Postgres);
    $s = column(
        $s,
        "id",
        ColumnKind.Int,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: true,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    $s = column(
        $s,
        "email",
        ColumnKind.String,
        ColumnOptions{
            notNull: true,
            unique: true,
            autoIncrement: false,
            maxLength: 200,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    $s = column(
        $s,
        "active",
        ColumnKind.Bool,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: true,
            default: "true",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    testing.assertEqual(
        createTable($s),
        "CREATE TABLE \"accounts\" (\"id\" SERIAL, \"email\" VARCHAR(200) NOT NULL UNIQUE, " +
            "\"active\" BOOLEAN DEFAULT TRUE, PRIMARY KEY (\"id\"))");
    testing.assertEqual($s.columns[1].nullable, false);
    testing.assertEqual($s.columns[1].maxLength, 200);
    def old as Schema init schema("accounts", "id", Dialect.Postgres);
    $old = autoIncrement(column($old, "id", ColumnKind.Int));
    $old = notNull(unique(column($old, "email", ColumnKind.String)));
    $old = withDefault(column($old, "active", ColumnKind.Bool), "true");
    def neu as Schema init schema("accounts", "id", Dialect.Postgres);
    $neu = column(
        $neu,
        "id",
        ColumnKind.Int,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: true,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    $neu = column(
        $neu,
        "email",
        ColumnKind.String,
        ColumnOptions{
            notNull: true,
            unique: true,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    $neu = column(
        $neu,
        "active",
        ColumnKind.Bool,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: true,
            default: "true",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    testing.assertEqual($old, $neu);
}

func autoIncrementString() {
    column(
        schema("t", "id", Dialect.Postgres),
        "id",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: true,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
}
func autoIncrementDefault() {
    column(
        schema("t", "id", Dialect.Postgres),
        "id",
        ColumnKind.Int,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: true,
            maxLength: 0,
            hasDefault: true,
            default: "1",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
}
func autoIncrementSetterFloat() {
    autoIncrement(column(schema("t", "id", Dialect.Mysql), "id", ColumnKind.Float));
}
func maxLengthOnInt() {
    column(
        schema("t", "id", Dialect.Postgres),
        "id",
        ColumnKind.Int,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 5,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
}
func maxLengthNegative() {
    column(
        schema("t", "id", Dialect.Postgres),
        "s",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: -1,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
}
func defaultNowOnString() {
    column(
        schema("t", "id", Dialect.Postgres),
        "s",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: true,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
}
func defaultNowAndDefault() {
    column(
        schema("t", "id", Dialect.Postgres),
        "s",
        ColumnKind.Time,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: true,
            default: "2026-01-01T00:00:00Z",
            defaultNow: true,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
}
func defaultWithoutHasDefault() {
    column(
        schema("t", "id", Dialect.Postgres),
        "s",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "x",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
}
func autoIncrementLiteral() {
    def c as Column init columnFrom(
        "id",
        ColumnKind.String,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: true,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
    createTable(Schema{
        table: "t",
        columns: [$c],
        primaryKey: "id",
        dialect: Dialect.Postgres,
        relations: []
    });
}
func testColumnOptionGuards() {
    testing.assertThrows("autoIncrementString", "orm");
    testing.assertThrows("autoIncrementDefault", "orm");
    testing.assertThrows("autoIncrementSetterFloat", "orm");
    testing.assertThrows("maxLengthOnInt", "orm");
    testing.assertThrows("maxLengthNegative", "orm");
    testing.assertThrows("defaultNowOnString", "orm");
    testing.assertThrows("defaultNowAndDefault", "orm");
    testing.assertThrows("defaultWithoutHasDefault", "orm");
    testing.assertThrows("autoIncrementLiteral", "orm");
}

# Names longer than 63 characters are refused: PostgreSQL would truncate them.
func longTable() {
    schema(strings.replicate("t", 64), "id", Dialect.Postgres);
}
func longColumn() {
    column(schema("t", "id", Dialect.Postgres), strings.replicate("c", 64), ColumnKind.Int);
}
func longQualified() {
    where(from(usersSchema(Dialect.Postgres)), "users." + strings.replicate("c", 64), "=", "1");
}
func longIndexName() {
    createIndex(usersSchema(Dialect.Mysql), strings.replicate("i", 64), ["age"], false);
}
func longAlias() {
    count(from(usersSchema(Dialect.Mysql)), strings.replicate("a", 64));
}
func testNamesOver63Refused() {
    testing.assertThrows("longTable", "orm");
    testing.assertThrows("longColumn", "orm");
    testing.assertThrows("longQualified", "orm");
    testing.assertThrows("longIndexName", "orm");
    testing.assertThrows("longAlias", "orm");
    def name as string init strings.replicate("c", 63);
    testing.assertContains(
        createTable(column(schema("t", $name, Dialect.Postgres), $name, ColumnKind.Int)),
        "PRIMARY KEY (\"" + $name + "\")");
}

# Foreign keys: rendered by createTable as table constraints (MySQL ignores an
# inline REFERENCES), by addColumn as a second action, by addForeignKey with
# its options.
func postsFkSchema(dialect as Dialect) {
    def s as Schema init column(schema("posts", "id", $dialect), "id", ColumnKind.Int);
    $s = column(
        $s,
        "authorId",
        ColumnKind.Int,
        ColumnOptions{
            notNull: true,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{
                table: "authors",
                column: "id",
                onDelete: "cascade",
                onUpdate: ""
            },
            exact: false
        });
    return column(
        $s,
        "editorId",
        ColumnKind.Int,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{
                table: "authors",
                column: "id",
                onDelete: "set null",
                onUpdate: "restrict"
            },
            exact: false
        });
}
func fkBadAction() {
    column(
        schema("t", "id", Dialect.Postgres),
        "a",
        ColumnKind.Int,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "u", column: "id", onDelete: "CASCADE", onUpdate: ""},
            exact: false
        });
}
func fkSetNullNotNull() {
    column(
        schema("t", "id", Dialect.Postgres),
        "a",
        ColumnKind.Int,
        ColumnOptions{
            notNull: true,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "u", column: "id", onDelete: "set null", onUpdate: ""},
            exact: false
        });
}
func fkNoColumn() {
    column(
        schema("t", "id", Dialect.Postgres),
        "a",
        ColumnKind.Int,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "u", column: "", onDelete: "", onUpdate: ""},
            exact: false
        });
}
func fkNoTable() {
    column(
        schema("t", "id", Dialect.Postgres),
        "a",
        ColumnKind.Int,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "cascade", onUpdate: ""},
            exact: false
        });
}
func fkInjectedTable() {
    column(
        schema("t", "id", Dialect.Postgres),
        "a",
        ColumnKind.Int,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{
                table: "u (id); DROP TABLE x",
                column: "id",
                onDelete: "",
                onUpdate: ""
            },
            exact: false
        });
}
func addForeignKeyBadAction() {
    addForeignKey(
        "p",
        "fk",
        "a",
        "u",
        "id",
        Dialect.Mysql,
        ForeignKeyOptions{onDelete: "nullify", onUpdate: ""});
}
func testForeignKeys() {
    testing.assertEqual(
        createTable(postsFkSchema(Dialect.Postgres)),
        "CREATE TABLE \"posts\" (\"id\" INTEGER, \"authorId\" INTEGER NOT NULL, \"editorId\" " +
            "INTEGER, " +
            "PRIMARY KEY (\"id\"), FOREIGN KEY (\"authorId\") REFERENCES \"authors\" (\"id\") ON " +
            "DELETE CASCADE, FOREIGN KEY (\"editorId\") REFERENCES \"authors\" (\"id\") ON " +
            "DELETE " +
            "SET NULL ON UPDATE RESTRICT)");
    testing.assertContains(
        createTable(postsFkSchema(Dialect.Mysql)),
        "FOREIGN KEY (`authorId`) REFERENCES `authors` (`id`) ON DELETE CASCADE");
    testing.assertEqual(
        addColumn(
            "posts",
            "reviewerId",
            ColumnKind.Int,
            Dialect.Mysql,
            ColumnOptions{
                notNull: false,
                unique: false,
                autoIncrement: false,
                maxLength: 0,
                hasDefault: false,
                default: "",
                defaultNow: false,
                references: ForeignKey{
                    table: "authors",
                    column: "id",
                    onDelete: "cascade",
                    onUpdate: ""
                },
                exact: false
            }),
        "ALTER TABLE `posts` ADD COLUMN `reviewerId` INTEGER, ADD FOREIGN KEY (`reviewerId`) " +
            "REFERENCES `authors` (`id`) ON DELETE CASCADE");
    testing.assertEqual(
        addForeignKey(
            "posts",
            "fkAuthor",
            "authorId",
            "authors",
            "id",
            Dialect.Postgres,
            ForeignKeyOptions{onDelete: "cascade", onUpdate: "cascade"}),
        "ALTER TABLE \"posts\" ADD CONSTRAINT \"fkAuthor\" FOREIGN KEY (\"authorId\") REFERENCES " +
            "\"authors\" (\"id\") ON DELETE CASCADE ON UPDATE CASCADE");
    testing.assertThrows("fkBadAction", "orm");
    testing.assertThrows("fkSetNullNotNull", "orm");
    testing.assertThrows("fkNoColumn", "orm");
    testing.assertThrows("fkNoTable", "orm");
    testing.assertThrows("fkInjectedTable", "orm");
    testing.assertThrows("addForeignKeyBadAction", "orm");
}

func testCreateAndDropOptions() {
    testing.assertEqual(
        createTable(usersSchema(Dialect.Mysql), CreateOptions{ifNotExists: true}),
        "CREATE TABLE IF NOT EXISTS `users` (`id` INTEGER, `name` LONGTEXT, `age` INTEGER, " +
            "PRIMARY KEY (`id`))");
    testing.assertEqual(
        dropTable("users", Dialect.Postgres, DropOptions{ifExists: true}),
        "DROP TABLE IF EXISTS \"users\"");
    # addColumn renders the whole definition
    testing.assertEqual(
        addColumn(
            "users",
            "email",
            ColumnKind.String,
            Dialect.Mysql,
            ColumnOptions{
                notNull: true,
                unique: true,
                autoIncrement: false,
                maxLength: 120,
                hasDefault: true,
                default: "",
                defaultNow: false,
                references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
                exact: false
            }),
        "ALTER TABLE `users` ADD COLUMN `email` VARCHAR(120) NOT NULL DEFAULT '' UNIQUE");
}

# ---- M32.28 phase 2: the query and write path ----

# 1: MySQL has no OFFSET without LIMIT; PostgreSQL does.
func testMysqlOffsetWithoutLimit() {
    testing.assertEqual(
        toSql(offset(from(usersSchema(Dialect.Mysql)), 20)).sql,
        "SELECT * FROM `users` LIMIT 18446744073709551615 OFFSET 20");
    testing.assertEqual(
        toSql(offset(from(usersSchema(Dialect.Postgres)), 20)).sql,
        "SELECT * FROM \"users\" OFFSET 20");
    testing.assertEqual(
        toSql(offset(limit(from(usersSchema(Dialect.Mysql)), 5), 20)).sql,
        "SELECT * FROM `users` LIMIT 5 OFFSET 20");
}

# 2: `*` only with COUNT, at build and at render.
func sumStar() {
    aggregate(from(usersSchema(Dialect.Postgres)), "SUM", "*", "s");
}
func havingAvgStar() {
    having(from(usersSchema(Dialect.Postgres)), "AVG", "*", ">", "1");
}
func renderMaxStar() {
    def q as Query init from(usersSchema(Dialect.Postgres));
    $q.selects[] = SelectItem{func: "MAX", column: "*", alias: "m"};
    toSql($q);
}
func testStarOnlyWithCount() {
    testing.assertThrows("sumStar", "orm");
    testing.assertThrows("havingAvgStar", "orm");
    testing.assertThrows("renderMaxStar", "orm");
    testing.assertEqual(
        toSql(aggregate(from(usersSchema(Dialect.Postgres)), "COUNT", "*", "n")).sql,
        "SELECT COUNT(*) AS \"n\" FROM \"users\"");
}

# 3: a many-to-many child query selects the target's columns and the join
# table's key under a reserved alias, read with the parent key's kind, so a
# join-table `id` never replaces the target's.
func testManyToManyChildQuery() {
    def posts as Schema init manyToMany(
        postsTbl(Dialect.Postgres),
        "tags",
        tagsTbl(Dialect.Postgres),
        "post_tags",
        "postId",
        "tagId");
    def q as Query init childQuery($posts, $posts.relations[0], ["1", "2"]);
    def r as Rendered init toSql($q);
    testing.assertEqual(
        $r.sql,
        "SELECT \"tags\".*, \"post_tags\".\"postId\" AS \"_orm_parent\" FROM \"tags\" INNER JOIN " +
            "\"post_tags\" ON \"post_tags\".\"tagId\" = \"tags\".\"id\" WHERE " +
            "\"post_tags\".\"postId\" IN ($1, $2)");
    testing.assertEqual($r.params, ["1", "2"]);
    testing.assertEqual(
        resultKinds($q, ["id", "name", "_orm_parent"]),
        [ColumnKind.Int, ColumnKind.String, ColumnKind.Int]);
    testing.assertEqual(childKeyColumn($posts.relations[0]), "_orm_parent");
}

# 4: two result columns of one name are refused, not collapsed.
func duplicateNames() {
    checkDistinctNames(["id", "title", "authorId", "id"]);
}
func testDuplicateResultNamesRefused() {
    testing.assertThrows("duplicateNames", "orm");
    checkDistinctNames(["id", "title"]);
}

# 6: the conflict columns are schema columns the record sets.
func upsertConflictNotColumn() {
    buildUpsert(upsertSchema(Dialect.Postgres), upsertRecord(), ["nope"], noUpsert());
}
func upsertConflictNotSet() {
    buildUpsert(upsertSchema(Dialect.Mysql), {"email": "a@b"}, ["id"], noUpsert());
}
func testUpsertConflictColumnsChecked() {
    testing.assertThrows("upsertConflictNotColumn", "orm");
    testing.assertThrows("upsertConflictNotSet", "orm");
}

# 8: a statement binding more than MAX_QUERY_PARAMS values is "limit", before
# any SQL is sent; exactly the cap renders.
func manyValues(n as int) as list of string {
    def out as list of string init [];
    for (def i in 0..$n) {
        $out[] = "{$i}";
    }
    return $out;
}
func toSqlOverCap() {
    toSql(whereIn(from(usersSchema(Dialect.Mysql)), "id", manyValues(MAX_QUERY_PARAMS + 1)));
}
func updateWhereOverCap() {
    def s as Schema init usersSchema(Dialect.Postgres);
    buildUpdateWhere(
        $s,
        {"age": "1"},
        whereIn(from($s), "id", manyValues(MAX_QUERY_PARAMS)),
        noUpdateWhere());
}
func deleteWhereOverCap() {
    def s as Schema init usersSchema(Dialect.Postgres);
    buildDeleteWhere($s, whereIn(from($s), "id", manyValues(MAX_QUERY_PARAMS + 1)), false);
}
func testPlaceholderCap() {
    testing.assertThrows("toSqlOverCap", "limit");
    testing.assertThrows("updateWhereOverCap", "limit");
    testing.assertThrows("deleteWhereOverCap", "limit");
    def r as Rendered init toSql(
        whereIn(from(usersSchema(Dialect.Mysql)), "id", manyValues(MAX_QUERY_PARAMS)));
    testing.assertEqual(len($r.params), MAX_QUERY_PARAMS);
}

# 9: a page past the largest offset is refused, not an overflow.
func pageOverflow() {
    page(from(usersSchema(Dialect.Postgres)), math.MAX_INT, 100);
}
func testPageOverflowRefused() {
    testing.assertThrows("pageOverflow", "orm");
    testing.assertEqual(
        toSql(page(from(usersSchema(Dialect.Postgres)), 3, 10)).sql,
        "SELECT * FROM \"users\" LIMIT 10 OFFSET 20");
}

# 10: relations on schema-qualified tables join on `schema.table.col`.
func testSchemaQualifiedRelations() {
    def authors as Schema init authorsTbl(Dialect.Postgres);
    $authors.table = "app.authors";
    def posts as Schema init postsTbl(Dialect.Postgres);
    $posts.table = "app.posts";
    $authors = oneToMany($authors, "posts", $posts, "authorId");
    testing.assertEqual(
        toSql(joinRelation(from($authors), $authors, "posts")).sql,
        "SELECT * FROM \"app\".\"authors\" INNER JOIN \"app\".\"posts\" ON " +
            "\"app\".\"posts\".\"authorId\" = \"app\".\"authors\".\"id\"");
    def bq as Query init where(from($posts), "app.posts.authorId", "=", "1");
    testing.assertEqual(refKind($bq, "app.posts.authorId").kind, ColumnKind.Int);
    testing.assertEqual(refKind($bq, "posts.title").kind, ColumnKind.String);
    def tags as Schema init tagsTbl(Dialect.Postgres);
    $tags.table = "app.tags";
    $posts = manyToMany($posts, "tags", $tags, "app.post_tags", "postId", "tagId");
    testing.assertEqual(
        toSql(childQuery($posts, $posts.relations[0], ["7"])).sql,
        "SELECT \"app\".\"tags\".*, \"app\".\"post_tags\".\"postId\" AS \"_orm_parent\" FROM " +
            "\"app\".\"tags\" INNER JOIN \"app\".\"post_tags\" ON " +
            "\"app\".\"post_tags\".\"tagId\" = \"app\".\"tags\".\"id\" WHERE " +
            "\"app\".\"post_tags\".\"postId\" IN ($1)");
}

# 12: updateWhere's assignment keys are schema columns.
func updateWhereUnknownKey() {
    def s as Schema init usersSchema(Dialect.Postgres);
    buildUpdateWhere($s, {"nmae": "x"}, where(from($s), "id", "=", "1"), noUpdateWhere());
}
func testUpdateWhereKeysChecked() {
    testing.assertThrows("updateWhereUnknownKey", "orm");
}

# 13: a qualified column matches the result column it comes back as.
func testResultName() {
    testing.assertEqual(resultName("authors.id"), "id");
    testing.assertEqual(resultName("app.authors.id"), "id");
    testing.assertEqual(resultName("id"), "id");
}

# 15: with() checks the relation when called; save refuses an empty key.
func withUnknown() {
    with(from(authorsTbl(Dialect.Postgres)), "posts");
}
func withTwice() {
    def a as Schema init oneToMany(
        authorsTbl(Dialect.Postgres),
        "posts",
        postsTbl(Dialect.Postgres),
        "authorId");
    with(with(from($a), "posts"), "posts");
}
func saveEmptyKey() {
    def sess as Session;
    save($sess, usersSchema(Dialect.Postgres), {"id": "", "name": "ada"});
}
func testWithCheckedAndSaveEmptyKey() {
    testing.assertThrows("withUnknown", "orm");
    testing.assertThrows("withTwice", "orm");
    testing.assertThrows("saveEmptyKey", "orm");
}

# 16: select([]) is refused, not a silent no-op.
func selectNothing() {
    def none as list of string init [];
    select(from(usersSchema(Dialect.Postgres)), $none);
}
func testSelectEmptyRefused() {
    testing.assertThrows("selectNothing", "orm");
}

# 17: exists fetches no column: SELECT 1 ... LIMIT 1, keeping an aggregate.
func testExistsSelectsOne() {
    def s as Schema init usersSchema(Dialect.Postgres);
    def r as Rendered init existsSql(where(select(from($s), ["name"]), "age", ">", "18"));
    testing.assertEqual($r.sql, "SELECT 1 FROM \"users\" WHERE \"age\" > $1 LIMIT 1");
    testing.assertEqual($r.params, ["18"]);
    testing.assertEqual(
        existsSql(having(groupBy(from($s), ["age"]), "COUNT", "*", ">", "1")).sql,
        "SELECT 1 FROM \"users\" GROUP BY \"age\" HAVING COUNT(*) > $1 LIMIT 1");
    testing.assertEqual(
        existsSql(aggregate(from($s), "MAX", "age", "m")).sql,
        "SELECT MAX(\"age\") AS \"m\" FROM \"users\" LIMIT 1");
}

# upsert's options: keep leaves columns, doNothing inserts only, nulls write
# NULL; keep with doNothing is refused.
func upsertKeepAndNothing() {
    def o as UpsertOptions;
    $o.keep = ["email"];
    $o.doNothing = true;
    buildUpsert(upsertSchema(Dialect.Postgres), upsertRecord(), ["id"], $o);
}
func upsertKeepUnknown() {
    def o as UpsertOptions;
    $o.keep = ["nope"];
    buildUpsert(upsertSchema(Dialect.Postgres), upsertRecord(), ["id"], $o);
}
func testUpsertOptions() {
    def keep as UpsertOptions;
    $keep.keep = ["email"];
    testing.assertEqual(
        buildUpsert(upsertSchema(Dialect.Postgres), upsertRecord(), ["id"], $keep).sql,
        "INSERT INTO \"users\" (\"id\", \"email\", \"name\") VALUES ($1, $2, $3) ON CONFLICT " +
            "(\"id\") DO UPDATE SET \"name\" = EXCLUDED.\"name\"");
    testing.assertEqual(
        buildUpsert(upsertSchema(Dialect.Mysql), upsertRecord(), ["id"], $keep).sql,
        "INSERT INTO `users` (`id`, `email`, `name`) VALUES (?, ?, ?) ON DUPLICATE KEY " +
            "UPDATE `name` = VALUES(`name`)");
    def nothing as UpsertOptions;
    $nothing.doNothing = true;
    testing.assertEqual(
        buildUpsert(upsertSchema(Dialect.Postgres), upsertRecord(), ["id"], $nothing).sql,
        "INSERT INTO \"users\" (\"id\", \"email\", \"name\") VALUES ($1, $2, $3) ON CONFLICT " +
            "(\"id\") DO NOTHING");
    testing.assertEqual(
        buildUpsert(upsertSchema(Dialect.Mysql), upsertRecord(), ["id"], $nothing).sql,
        "INSERT INTO `users` (`id`, `email`, `name`) VALUES (?, ?, ?) ON DUPLICATE KEY " +
            "UPDATE `id` = `id`");
    def nulls as UpsertOptions;
    $nulls.nulls = ["name"];
    def r as Rendered init buildUpsert(
        upsertSchema(Dialect.Postgres),
        {"id": "1", "email": "a@b"},
        ["id"],
        $nulls);
    testing.assertEqual(
        $r.sql,
        "INSERT INTO \"users\" (\"id\", \"email\", \"name\") VALUES ($1, $2, NULL) ON CONFLICT " +
            "(\"id\") DO UPDATE SET \"email\" = EXCLUDED.\"email\", \"name\" = EXCLUDED.\"name\"");
    testing.assertEqual($r.params, ["1", "a@b"]);
    testing.assertThrows("upsertKeepAndNothing", "orm");
    testing.assertThrows("upsertKeepUnknown", "orm");
}

# countRows: COUNT(*) over the tables and conditions, without ORDER BY /
# LIMIT / OFFSET; a grouped or distinct query is counted as a derived table.
func testCountRowsSql() {
    def s as Schema init usersSchema(Dialect.Postgres);
    def q as Query init page(orderBy(where(from($s), "age", ">", "18"), "name", "asc"), 2, 10);
    def r as Rendered init countSql($q);
    testing.assertEqual($r.sql, "SELECT COUNT(*) FROM \"users\" WHERE \"age\" > $1");
    testing.assertEqual($r.params, ["18"]);
    testing.assertEqual(
        countSql(limit(groupBy(select(from($s), ["age"]), ["age"]), 3)).sql,
        "SELECT COUNT(*) FROM (SELECT \"age\" FROM \"users\" GROUP BY \"age\") AS \"ormCount\"");
    testing.assertEqual(
        countSql(distinct(select(from(usersSchema(Dialect.Mysql)), ["name"]))).sql,
        "SELECT COUNT(*) FROM (SELECT DISTINCT `name` FROM `users`) AS `ormCount`");
}

# WriteOptions.nulls: those columns written NULL by insert / update, and by
# updateWhere's UpdateWhereOptions; each a column the record does not set.
func insertNullsUnknown() {
    buildInsert(usersSchema(Dialect.Postgres), {"id": "1"}, ["nope"]);
}
func insertNullsAlsoSet() {
    buildInsert(usersSchema(Dialect.Postgres), {"id": "1", "name": "a"}, ["name"]);
}
func updateNullsKey() {
    buildUpdate(usersSchema(Dialect.Postgres), {"id": "1"}, ["id"]);
}
func nullsTwice() {
    buildInsert(usersSchema(Dialect.Postgres), {"id": "1"}, ["name", "name"]);
}
func testWriteNulls() {
    def pg as Schema init usersSchema(Dialect.Postgres);
    def ins as Rendered init buildInsert($pg, {"id": "1"}, ["name"]);
    testing.assertEqual($ins.sql, "INSERT INTO \"users\" (\"id\", \"name\") VALUES ($1, NULL)");
    testing.assertEqual($ins.params, ["1"]);
    testing.assertEqual(
        buildUpdate(usersSchema(Dialect.Mysql), {"id": "1"}, ["name", "age"]).sql,
        "UPDATE `users` SET `name` = NULL, `age` = NULL WHERE `id` = ?");
    def o as UpdateWhereOptions;
    $o.nulls = ["name"];
    testing.assertEqual(
        buildUpdateWhere($pg, {"age": "3"}, where(from($pg), "id", "=", "1"), $o).sql,
        "UPDATE \"users\" SET \"age\" = $1, \"name\" = NULL WHERE \"id\" = $2");
    testing.assertEqual(
        buildUpdateWhere($pg, {}, where(from($pg), "id", "=", "1"), $o).sql,
        "UPDATE \"users\" SET \"name\" = NULL WHERE \"id\" = $1");
    testing.assertThrows("insertNullsUnknown", "orm");
    testing.assertThrows("insertNullsAlsoSet", "orm");
    testing.assertThrows("updateNullsKey", "orm");
    testing.assertThrows("nullsTwice", "orm");
}

# allRows: no WHERE, every row, on request; refused beside a WHERE.
func deleteAllRowsWithWhere() {
    def s as Schema init usersSchema(Dialect.Postgres);
    buildDeleteWhere($s, where(from($s), "id", "=", "1"), true);
}
func testAllRows() {
    def s as Schema init usersSchema(Dialect.Postgres);
    testing.assertEqual(buildDeleteWhere($s, from($s), true).sql, "DELETE FROM \"users\"");
    def o as UpdateWhereOptions;
    $o.allRows = true;
    testing.assertEqual(
        buildUpdateWhere($s, {"age": "0"}, from($s), $o).sql,
        "UPDATE \"users\" SET \"age\" = $1");
    testing.assertThrows("deleteAllRowsWithWhere", "orm");
    testing.assertThrows("deleteWhereNoCond", "orm");
}

# JoinOptions.pairs: more column pairs in ON, each checked.
func joinPairInjected() {
    join(
        from(usersSchema(Dialect.Postgres)),
        "orders",
        "users.id",
        "orders.userId",
        JoinOptions{pairs: {"orders.x; DROP TABLE y": "users.age"}});
}
func testJoinPairs() {
    def q as Query init leftJoin(
        from(usersSchema(Dialect.Postgres)),
        "orders",
        "users.id",
        "orders.userId",
        JoinOptions{pairs: {"orders.age": "users.age", "orders.name": "users.name"}});
    testing.assertEqual(
        toSql($q).sql,
        "SELECT * FROM \"users\" LEFT JOIN \"orders\" ON \"users\".\"id\" = " +
            "\"orders\".\"userId\" AND \"orders\".\"age\" = \"users\".\"age\" AND " +
            "\"orders\".\"name\" = \"users\".\"name\"");
    testing.assertEqual(
        toSql(join(from(usersSchema(Dialect.Mysql)), "orders", "users.id", "orders.userId")).sql,
        "SELECT * FROM `users` INNER JOIN `orders` ON `users`.`id` = `orders`.`userId`");
    testing.assertThrows("joinPairInjected", "orm");
}

# selectAs projects a column under its own name; table.* projects one table.
func selectAsStarAlias() {
    def q as Query init from(usersSchema(Dialect.Postgres));
    $q.selects[] = SelectItem{func: "", column: "users.*", alias: "x"};
    toSql($q);
}
func testSelectAs() {
    def q as Query init selectAs(
        selectAs(
            select(
                join(from(usersSchema(Dialect.Postgres)), "orders", "users.id", "orders.userId"),
                ["users.*"]),
            "orders.id",
            "orderId"),
        "orders.total",
        "total");
    testing.assertEqual(
        toSql($q).sql,
        "SELECT \"users\".*, \"orders\".\"id\" AS \"orderId\", \"orders\".\"total\" AS \"total\" " +
            "FROM \"users\" INNER JOIN \"orders\" ON \"users\".\"id\" = \"orders\".\"userId\"");
    testing.assertThrows("selectAsStarAlias", "orm");
}

# selectLength: a column's length in bytes without its value.
func testSelectLength() {
    testing.assertEqual(
        toSql(selectLength(
            select(from(usersSchema(Dialect.Postgres)), ["id"]),
            "name",
            "size")).sql,
        "SELECT \"id\", OCTET_LENGTH(\"name\") AS \"size\" FROM \"users\"");
    testing.assertEqual(
        toSql(selectLength(from(usersSchema(Dialect.Mysql)), "users.name", "size")).sql,
        "SELECT OCTET_LENGTH(`users`.`name`) AS `size` FROM `users`");
}

# Relations take the target Schema: its key, its dialect (another refused),
# its columns, so eager loading reads a related Bool / Time / Bytes by kind.
func relationOtherDialect() {
    oneToMany(authorsTbl(Dialect.Postgres), "posts", postsTbl(Dialect.Mysql), "authorId");
}
func relationFkNotColumn() {
    belongsTo(postsTbl(Dialect.Postgres), "author", authorsTbl(Dialect.Postgres), "writerId");
}
func testRelationsTakeTargetSchema() {
    def target as Schema init column(
        column(schema("profiles", "uid", Dialect.Postgres), "uid", ColumnKind.Int),
        "verified",
        ColumnKind.Bool);
    $target = column($target, "userId", ColumnKind.Int);
    def users as Schema init oneToOne(
        column(schema("users", "uid", Dialect.Postgres), "uid", ColumnKind.Int),
        "profile",
        $target,
        "userId");
    def rel as Relation init $users.relations[0];
    testing.assertEqual($rel.localKey, "uid");
    def q as Query init childQuery($users, $rel, ["1"]);
    testing.assertEqual(kindOf($q.columns, "verified"), ColumnKind.Bool);
    def posts as Schema init belongsTo(postsTbl(Dialect.Postgres), "owner", $target, "authorId");
    testing.assertEqual($posts.relations[0].localKey, "uid"); # the target's key, not `id`
    testing.assertThrows("relationOtherDialect", "orm");
    testing.assertThrows("relationFkNotColumn", "orm");
}

# ---- live checks (skipped unless ORM_TEST_DRIVER and ORM_TEST_DSN are set) ----

func liveDialect(driver as string) {
    if ($driver == "mysql") {
        return Dialect.Mysql;
    }
    return Dialect.Postgres;
}

# Mixed-case columns round-trip and eager-load on a live server, and a
# NULL column is absent from the row map, so saving a row read back leaves it
# NULL instead of writing "".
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
    def authorsTable as Schema init column(
        column(schema("ormt_authors", "id", $d), "id", ColumnKind.Int),
        "fullName",
        ColumnKind.String);
    def postsTable as Schema init column(
        column(
            column(schema("ormt_posts", "id", $d), "id", ColumnKind.Int),
            "authorId",
            ColumnKind.Int),
        "subTitle",
        ColumnKind.String);
    def authors as Schema init oneToMany($authorsTable, "posts", $postsTable, "authorId");
    def posts as Schema init belongsTo($postsTable, "author", $authorsTable, "authorId");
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

# liveEnabled reports whether a live database is set; liveOpen opens it.
func liveEnabled() as bool {
    return os.getEnv("ORM_TEST_DRIVER") != "" and os.getEnv("ORM_TEST_DSN") != "";
}

func liveOpen() as sql.Connection {
    return sql.open(os.getEnv("ORM_TEST_DRIVER"), os.getEnv("ORM_TEST_DSN"));
}

# A table named `groups` (reserved on MySQL) keyed by a bounded string, with a
# `rank` column (reserved too): created, written, queried, updated, deleted.
func testLiveGroupsBoundedKey() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def none as list of string init [];
    sql.exec($conn, dropTable("groups", $d, DropOptions{ifExists: true}), $none);
    def s as Schema init groupsSchema($d);
    sql.exec($conn, createTable($s), $none);
    sql.exec($conn, createIndex($s, "idxGroupsRank", ["rank", "key"], true), $none);
    def sess as Session init session($conn);
    insertMany(
        $sess,
        $s,
        [
            {"key": "admins", "rank": "1", "note": "all"},
            {"key": "users", "rank": "2", "note": "most"}
        ]);
    testing.assertEqual(find($sess, $s, "admins")["note"], "all");
    def rows as list of map of string to string init all(
        $sess,
        orderBy(where(from($s), "rank", ">=", "1"), "rank", "desc"));
    testing.assertEqual(len($rows), 2);
    testing.assertEqual($rows[0]["key"], "users");
    update($sess, $s, {"key": "users", "rank": "3"});
    testing.assertEqual(findBy($sess, $s, "rank", "3")["key"], "users");
    upsert($sess, $s, {"key": "admins", "rank": "5", "note": "few"}, ["key"]);
    testing.assertEqual(find($sess, $s, "admins")["rank"], "5");
    delete($sess, $s, "admins");
    testing.assertEqual(pluck($sess, from($s), "key"), ["users"]);
    sql.exec($conn, dropTable("groups", $d), $none);
}

# A 100 KB string and 100 KB of binary Bytes (every byte value) round-trip, and
# a Bytes value matches in WHERE.
func testLiveLargeValuesRoundTrip() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def none as list of string init [];
    sql.exec($conn, dropTable("ormt_big", $d, DropOptions{ifExists: true}), $none);
    def s as Schema init column(schema("ormt_big", "id", $d), "id", ColumnKind.Int);
    $s = column($s, "body", ColumnKind.String);
    $s = column($s, "blob", ColumnKind.Bytes);
    sql.exec($conn, createTable($s), $none);
    def digits as string init "0123456789abcdef";
    def hex as list of string init [];
    for (def i in 0..256) {
        def hi as int init $i // 16;
        def lo as int init $i % 16;
        $hex[] = $digits[$hi..$hi + 1] + $digits[$lo..$lo + 1];
    }
    def block as string init strings.join($hex, "");
    def blob as string init encoding.toText(
        "base64",
        encoding.fromText("hex", strings.replicate($block, 400)));
    def body as string init strings.replicate("abcé€\n", 102400 // 9 + 1);
    testing.assertTrue(len(encoding.encode("utf-8", $body)) >= 102400);
    def sess as Session init session($conn);
    insert($sess, $s, {"id": "1", "body": $body, "blob": $blob});
    insert($sess, $s, {"id": "2", "blob": "AP8="});
    def back as map of string to string init find($sess, $s, "1");
    testing.assertTrue($back["body"] == $body);
    testing.assertTrue($back["blob"] == $blob);
    testing.assertEqual(len(encoding.fromText("base64", $back["blob"])), 102400);
    testing.assertEqual(all($sess, where(from($s), "blob", "=", "AP8="))[0]["id"], "2");
    testing.assertEqual(len(all($sess, whereIn(from($s), "blob", ["AP8=", "AA=="]))), 1);
    update($sess, $s, {"id": "2", "blob": ""});
    testing.assertEqual(find($sess, $s, "2")["blob"], "");
    sql.exec($conn, dropTable("ormt_big", $d), $none);
}

# Bool and Time are written and read alike on every server: "true" / "false",
# and ISO 8601 in UTC with microseconds (defaultNow too).
func testLiveBoolAndTime() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def none as list of string init [];
    sql.exec($conn, dropTable("ormt_events", $d, DropOptions{ifExists: true}), $none);
    def s as Schema init eventsSchema($d);
    $s.table = "ormt_events";
    $s = column($s, "active", ColumnKind.Bool);
    sql.exec($conn, createTable($s), $none);
    def sess as Session init session($conn);
    insert($sess, $s, {"id": "1", "due": "2026-12-17T10:00:00.123456Z", "active": "true"});
    insert($sess, $s, {"id": "2", "due": "1999-01-02T03:04:05Z", "active": "false"});
    def r1 as map of string to string init find($sess, $s, "1");
    testing.assertEqual($r1["due"], "2026-12-17T10:00:00.123456Z");
    testing.assertEqual($r1["active"], "true");
    testing.assertTrue(regex.matches(TIME_UTC_RE, $r1["at"]));
    testing.assertEqual(len($r1["at"]), 27);
    def r2 as map of string to string init find($sess, $s, "2");
    testing.assertEqual($r2["due"], "1999-01-02T03:04:05.000000Z");
    testing.assertEqual($r2["active"], "false");
    testing.assertEqual(pluck($sess, where(from($s), "active", "=", "true"), "id"), ["1"]);
    testing.assertEqual(
        pluck($sess, where(from($s), "due", "<", "2000-01-01T00:00:00Z"), "id"),
        ["2"]);
    # a row read back saves unchanged
    save($sess, $s, $r1);
    testing.assertEqual(find($sess, $s, "1"), $r1);
    updateWhere($sess, $s, {"active": "true"}, where(from($s), "active", "=", "false"));
    testing.assertEqual(len(all($sess, where(from($s), "active", "=", "true"))), 2);
    sql.exec($conn, dropTable("ormt_events", $d), $none);
}

# On MySQL an unbounded String key is refused before any SQL reaches the
# server; PostgreSQL creates it.
func testLiveUnboundedKeyRefused() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def none as list of string init [];
    sql.exec($conn, dropTable("ormt_tags", $d, DropOptions{ifExists: true}), $none);
    def s as Schema init column(schema("ormt_tags", "name", $d), "name", ColumnKind.String);
    def caught as string init "";
    try {
        sql.exec($conn, createTable($s), $none);
    } catch (e) {
        $caught = $e.kind;
    }
    def tables as sql.Rows init sql.query(
        $conn,
        "SELECT COUNT(*) FROM information_schema.tables WHERE table_name = 'ormt_tags'",
        $none);
    sql.next($tables);
    def n as int init sql.asInt($tables, 0);
    sql.closeRows($tables);
    if ($d == Dialect.Mysql) {
        testing.assertEqual($caught, "orm");
        testing.assertEqual($n, 0);
    } else {
        testing.assertEqual($caught, "");
        testing.assertEqual($n, 1);
        sql.exec($conn, dropTable("ormt_tags", $d), $none);
    }
}

# A foreign key with onDelete "cascade" deletes the child rows; "set null"
# clears the reference.
func testLiveForeignKeyCascade() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def none as list of string init [];
    sql.exec($conn, dropTable("posts", $d, DropOptions{ifExists: true}), $none);
    sql.exec($conn, dropTable("authors", $d, DropOptions{ifExists: true}), $none);
    def a as Schema init column(schema("authors", "id", $d), "id", ColumnKind.Int);
    def p as Schema init postsFkSchema($d);
    sql.exec($conn, createTable($a), $none);
    sql.exec($conn, createTable($p), $none);
    def sess as Session init session($conn);
    insertMany($sess, $a, [{"id": "1"}, {"id": "2"}]);
    insertMany(
        $sess,
        $p,
        [
            {"id": "10", "authorId": "1", "editorId": "2"},
            {"id": "11", "authorId": "1", "editorId": "1"},
            {"id": "12", "authorId": "2", "editorId": "1"}
        ]);
    delete($sess, $a, "1");
    testing.assertEqual(pluck($sess, from($p), "id"), ["12"]);
    testing.assertFalse(maps.has(find($sess, $p, "12"), "editorId"));
    sql.exec($conn, dropTable("posts", $d), $none);
    sql.exec($conn, dropTable("authors", $d), $none);
}

# ---- live checks, M32.28 phase 2 ----

# liveTable drops a table if it exists and creates it from its schema.
func liveTable(conn as sql.Connection, s as Schema) {
    def none as list of string init [];
    sql.exec($conn, dropTable($s.table, $s.dialect, DropOptions{ifExists: true}), $none);
    sql.exec($conn, createTable($s), $none);
}

func liveDrop(conn as sql.Connection, s as Schema) {
    def none as list of string init [];
    sql.exec($conn, dropTable($s.table, $s.dialect), $none);
}

# upsert keep / doNothing / nulls on a server.
func testLiveUpsertOptions() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def s as Schema init column(schema("ormt_up", "id", $d), "id", ColumnKind.Int);
    def nameOpts as ColumnOptions;
    $nameOpts.unique = true;
    $nameOpts.maxLength = 32;
    $s = column($s, "name", ColumnKind.String, $nameOpts);
    $s = column($s, "qty", ColumnKind.Int);
    $s = column($s, "note", ColumnKind.String);
    liveTable($conn, $s);
    def sess as Session init session($conn);
    insert($sess, $s, {"id": "1", "name": "a", "qty": "1", "note": "first"});
    def keep as UpsertOptions;
    $keep.keep = ["note"];
    upsert($sess, $s, {"id": "1", "name": "a", "qty": "2", "note": "second"}, ["id"], $keep);
    testing.assertEqual(find($sess, $s, "1")["qty"], "2");
    testing.assertEqual(find($sess, $s, "1")["note"], "first");
    def nothing as UpsertOptions;
    $nothing.doNothing = true;
    testing.assertEqual(
        upsert($sess, $s, {"id": "1", "name": "a", "qty": "9"}, ["id"], $nothing).affected,
        0);
    testing.assertEqual(find($sess, $s, "1")["qty"], "2");
    testing.assertEqual(
        upsert($sess, $s, {"id": "2", "name": "b", "qty": "5"}, ["id"], $nothing).affected,
        1);
    testing.assertEqual(find($sess, $s, "2")["qty"], "5");
    def nulls as UpsertOptions;
    $nulls.nulls = ["note"];
    upsert($sess, $s, {"id": "1", "name": "a", "qty": "3"}, ["id"], $nulls);
    def row as map of string to string init find($sess, $s, "1");
    testing.assertEqual($row["qty"], "3");
    testing.assertFalse(maps.has($row, "note"));
    liveDrop($conn, $s);
}

# NULL writes through insert / update / updateWhere / save.
func testLiveNullWrites() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def s as Schema init column(schema("ormt_nulls", "id", $d), "id", ColumnKind.Int);
    $s = column($s, "a", ColumnKind.String);
    $s = column($s, "b", ColumnKind.Int);
    liveTable($conn, $s);
    def sess as Session init session($conn);
    insert($sess, $s, {"id": "1", "a": "x", "b": "1"});
    update($sess, $s, {"id": "1"}, WriteOptions{nulls: ["a"]});
    testing.assertEqual(find($sess, $s, "1"), {"id": "1", "b": "1"});
    insert($sess, $s, {"id": "2"}, WriteOptions{nulls: ["a", "b"]});
    testing.assertEqual(find($sess, $s, "2"), {"id": "2"});
    def o as UpdateWhereOptions;
    $o.nulls = ["b"];
    updateWhere($sess, $s, {"a": "y"}, where(from($s), "id", "=", "1"), $o);
    testing.assertEqual(find($sess, $s, "1"), {"id": "1", "a": "y"});
    save($sess, $s, {"id": "1", "b": "7"}, WriteOptions{nulls: ["a"]});
    testing.assertEqual(find($sess, $s, "1"), {"id": "1", "b": "7"});
    testing.assertEqual(len(all($sess, whereNull(from($s), "a"))), 2);
    liveDrop($conn, $s);
}

# insertMany with records that set different columns: DEFAULT for the rest
# (an autoIncrement key, a column default, NULL).
func testLiveInsertManyDiffering() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def key as ColumnOptions;
    $key.autoIncrement = true;
    def name as ColumnOptions;
    $name.notNull = true;
    $name.maxLength = 20;
    $name.hasDefault = true;
    $name.default = "anon";
    def s as Schema init column(schema("ormt_many", "id", $d), "id", ColumnKind.Int, $key);
    $s = column($s, "name", ColumnKind.String, $name);
    $s = column($s, "qty", ColumnKind.Int);
    liveTable($conn, $s);
    def sess as Session init session($conn);
    testing.assertEqual(
        insertMany($sess, $s, [{"name": "a", "qty": "1"}, {"qty": "2"}, {"name": "c"}]),
        3);
    def rows as list of map of string to string init all($sess, orderBy(from($s), "id", "asc"));
    testing.assertEqual(len($rows), 3);
    testing.assertEqual($rows[0]["name"], "a");
    testing.assertEqual($rows[1]["name"], "anon");
    testing.assertEqual($rows[1]["qty"], "2");
    testing.assertEqual($rows[2]["name"], "c");
    testing.assertFalse(maps.has($rows[2], "qty"));
    testing.assertTrue($rows[0]["id"] != $rows[1]["id"]);
    liveDrop($conn, $s);
}

# A two-pair join, selectAs, selectLength and countRows; a join's SELECT *
# over two `id` columns is refused.
func testLiveJoinShapesAndCount() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def pages as Schema init column(schema("ormt_pages", "id", $d), "id", ColumnKind.Int);
    def bounded as ColumnOptions;
    $bounded.maxLength = 32;
    $pages = column($pages, "name", ColumnKind.String, $bounded);
    $pages = column($pages, "rev", ColumnKind.Int);
    def revs as Schema init column(schema("ormt_revs", "id", $d), "id", ColumnKind.Int);
    $revs = column($revs, "page", ColumnKind.String, $bounded);
    $revs = column($revs, "rev", ColumnKind.Int);
    $revs = column($revs, "body", ColumnKind.String);
    liveTable($conn, $pages);
    liveTable($conn, $revs);
    def sess as Session init session($conn);
    insertMany(
        $sess,
        $pages,
        [{"id": "1", "name": "A", "rev": "2"}, {"id": "2", "name": "B", "rev": "1"}]);
    insertMany(
        $sess,
        $revs,
        [
            {"id": "1", "page": "A", "rev": "1", "body": "old"},
            {"id": "2", "page": "A", "rev": "2", "body": "newer body"},
            {"id": "3", "page": "B", "rev": "1", "body": "é€"}
        ]);
    def q as Query init join(
        from($pages),
        "ormt_revs",
        "ormt_pages.name",
        "ormt_revs.page",
        JoinOptions{pairs: {"ormt_pages.rev": "ormt_revs.rev"}});
    def caught as string init "";
    try {
        all($sess, $q);
    } catch (e) {
        $caught = $e.kind;
    }
    testing.assertEqual($caught, "orm");
    $q = selectAs(select($q, ["ormt_pages.name"]), "ormt_revs.id", "revId");
    $q = selectLength($q, "ormt_revs.body", "size");
    testing.assertEqual(
        all($sess, orderBy($q, "ormt_pages.name", "asc")),
        [{"name": "A", "revId": "2", "size": "10"}, {"name": "B", "revId": "3", "size": "5"}]);
    testing.assertEqual(pluck($sess, orderBy($q, "name", "asc"), "ormt_revs.revId"), ["2", "3"]);
    testing.assertEqual(countRows($sess, from($revs)), 3);
    testing.assertEqual(
        countRows($sess, page(orderBy(where(from($revs), "page", "=", "A"), "rev", "asc"), 2, 1)),
        2);
    testing.assertEqual(countRows($sess, groupBy(select(from($revs), ["page"]), ["page"])), 2);
    testing.assertEqual(countRows($sess, distinct(select(from($revs), ["page"]))), 2);
    testing.assertEqual(countRows($sess, $q), 2);
    liveDrop($conn, $revs);
    liveDrop($conn, $pages);
}

# Many-to-many eager loading through a join table with its own `id`: each
# related row is the target's (its id, its Bool read as "true" / "false").
func testLiveManyToManyJoinTableId() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def tags as Schema init column(schema("ormt_tags2", "id", $d), "id", ColumnKind.Int);
    $tags = column($tags, "label", ColumnKind.String);
    $tags = column($tags, "hot", ColumnKind.Bool);
    def links as Schema init column(schema("ormt_post_tags", "id", $d), "id", ColumnKind.Int);
    $links = column($links, "postId", ColumnKind.Int);
    $links = column($links, "tagId", ColumnKind.Int);
    def posts as Schema init column(schema("ormt_posts2", "id", $d), "id", ColumnKind.Int);
    $posts = column($posts, "title", ColumnKind.String);
    $posts = manyToMany($posts, "tags", $tags, "ormt_post_tags", "postId", "tagId");
    liveTable($conn, $tags);
    liveTable($conn, $links);
    liveTable($conn, $posts);
    def sess as Session init session($conn);
    insertMany(
        $sess,
        $tags,
        [{"id": "1", "label": "go", "hot": "true"}, {"id": "2", "label": "sql", "hot": "false"}]);
    insertMany($sess, $posts, [{"id": "10", "title": "x"}, {"id": "11", "title": "y"}]);
    insertMany(
        $sess,
        $links,
        [
            {"id": "100", "postId": "10", "tagId": "1"},
            {"id": "101", "postId": "10", "tagId": "2"},
            {"id": "102", "postId": "11", "tagId": "2"}
        ]);
    def r as Result init load($sess, $posts, orderBy(with(from($posts), "tags"), "id", "asc"));
    def first as list of map of string to string init related($r, rows($r)[0], "tags");
    testing.assertEqual(len($first), 2);
    testing.assertEqual(lists.sort([$first[0]["id"], $first[1]["id"]]), ["1", "2"]);
    for (def t in $first) {
        testing.assertEqual(lists.sort(maps.keys($t)), ["hot", "id", "label"]);
        if ($t["id"] == "1") {
            testing.assertEqual($t["hot"], "true");
        } else {
            testing.assertEqual($t["hot"], "false");
        }
    }
    testing.assertEqual(
        related($r, rows($r)[1], "tags"),
        [{"id": "2", "label": "sql", "hot": "false"}]);
    liveDrop($conn, $posts);
    liveDrop($conn, $links);
    liveDrop($conn, $tags);
}

# insertReturning gives the record's own key when it sets one (MySQL returned
# "0"), and on MySQL refuses when the server generated none.
func testLiveInsertReturningKeys() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def code as ColumnOptions;
    $code.maxLength = 10;
    $code.hasDefault = true;
    $code.default = "k1";
    def s as Schema init column(schema("ormt_ret", "code", $d), "code", ColumnKind.String, $code);
    $s = column($s, "name", ColumnKind.String);
    liveTable($conn, $s);
    def sess as Session init session($conn);
    testing.assertEqual(insertReturning($sess, $s, {"code": "k42", "name": "x"}), "k42");
    def caught as string init "";
    def got as string init "";
    try {
        $got = insertReturning($sess, $s, {"name": "y"});
    } catch (e) {
        $caught = $e.kind;
    }
    if ($d == Dialect.Mysql) {
        testing.assertEqual($caught, "orm");
    } else {
        testing.assertEqual($got, "k1");
    }
    testing.assertEqual(find($sess, $s, "k1")["name"], "y");
    liveDrop($conn, $s);
}

# The placeholder cap: 60,000 values run on the server, one more is "limit"
# before any SQL is sent.
func testLivePlaceholderCap() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def s as Schema init column(schema("ormt_cap", "id", $d), "id", ColumnKind.Int);
    liveTable($conn, $s);
    def sess as Session init session($conn);
    insertMany($sess, $s, [{"id": "7"}, {"id": "59999"}]);
    def vals as list of string init manyValues(MAX_QUERY_PARAMS);
    testing.assertEqual(len(all($sess, whereIn(from($s), "id", $vals))), 2);
    testing.assertEqual(countRows($sess, whereIn(from($s), "id", $vals)), 2);
    $vals[] = "60000";
    def caught as string init "";
    try {
        all($sess, whereIn(from($s), "id", $vals));
    } catch (e) {
        $caught = $e.kind;
    }
    testing.assertEqual($caught, "limit");
    $caught = "";
    try {
        deleteWhere($sess, $s, whereIn(from($s), "id", $vals));
    } catch (e) {
        $caught = $e.kind;
    }
    testing.assertEqual($caught, "limit");
    liveDrop($conn, $s);
}

# find gives {} for no row; exists; an offset without a limit (MySQL); a
# deleteWhere over every row on request.
func testLiveFindExistsOffsetAllRows() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def s as Schema init column(schema("ormt_misc", "id", $d), "id", ColumnKind.Int);
    $s = column($s, "name", ColumnKind.String);
    liveTable($conn, $s);
    def sess as Session init session($conn);
    insertMany(
        $sess,
        $s,
        [{"id": "1", "name": "a"}, {"id": "2", "name": "b"}, {"id": "3", "name": "c"}]);
    testing.assertEqual(find($sess, $s, "9"), {});
    testing.assertTrue(exists($sess, where(from($s), "name", "=", "b")));
    testing.assertFalse(exists($sess, where(from($s), "name", "=", "z")));
    testing.assertTrue(exists(
        $sess,
        aggregate(where(from($s), "name", "=", "z"), "COUNT", "*", "n")));
    testing.assertEqual(
        pluck($sess, offset(orderBy(from($s), "id", "asc"), 1), "ormt_misc.name"),
        ["b", "c"]);
    testing.assertEqual(deleteWhere($sess, $s, from($s), WhereOptions{allRows: true}).affected, 3);
    testing.assertEqual(countRows($sess, from($s)), 0);
    liveDrop($conn, $s);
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

# ColumnOptions.exact: code-point comparison on both servers, a String only.
func testExactColumn() {
    def opts as ColumnOptions init ColumnOptions{
        notNull: true,
        unique: false,
        autoIncrement: false,
        maxLength: 255,
        hasDefault: false,
        default: "",
        defaultNow: false,
        references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
        exact: true
    };
    def pg as Schema init column(
        column(schema("pages", "id", Dialect.Postgres), "id", ColumnKind.Int),
        "name",
        ColumnKind.String,
        $opts);
    testing.assertEqual(
        createTable($pg),
        "CREATE TABLE \"pages\" (\"id\" INTEGER, \"name\" VARCHAR(255) COLLATE \"C\" NOT NULL, " +
            "PRIMARY KEY (\"id\"))");
    def my as Schema init column(
        column(schema("pages", "id", Dialect.Mysql), "id", ColumnKind.Int),
        "name",
        ColumnKind.String,
        $opts);
    testing.assertEqual(
        createTable($my),
        "CREATE TABLE `pages` (`id` INTEGER, `name` VARCHAR(255) CHARACTER SET utf8mb4 COLLATE " +
            "utf8mb4_0900_bin NOT NULL, PRIMARY KEY (`id`))");
    testing.assertEqual(
        addColumn(
            "pages",
            "slug",
            ColumnKind.String,
            Dialect.Mysql,
            ColumnOptions{
                notNull: false,
                unique: false,
                autoIncrement: false,
                maxLength: 0,
                hasDefault: false,
                default: "",
                defaultNow: false,
                references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
                exact: true
            }),
        "ALTER TABLE `pages` ADD COLUMN `slug` LONGTEXT CHARACTER SET utf8mb4 COLLATE " +
            "utf8mb4_0900_bin");
    testing.assertThrowsArgs("exactInt", [], "orm");
}
func exactInt() {
    column(
        schema("t", "id", Dialect.Postgres),
        "n",
        ColumnKind.Int,
        ColumnOptions{
            notNull: false,
            unique: false,
            autoIncrement: false,
            maxLength: 0,
            hasDefault: false,
            default: "",
            defaultNow: false,
            references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
            exact: true
        });
}

# plainOptions is a ColumnOptions with nothing set, for a test to change.
func plainOptions() as ColumnOptions {
    return ColumnOptions{
        notNull: false,
        unique: false,
        autoIncrement: false,
        maxLength: 0,
        hasDefault: false,
        default: "",
        defaultNow: false,
        references: ForeignKey{table: "", column: "", onDelete: "", onUpdate: ""},
        exact: false
    };
}

# alterTable is the schema alterColumn reads: an auto-increment `id`, an Int
# `n` with a default, a String `user_name`, Bytes `blob`.
func alterTable(d as Dialect) as Schema {
    def ai as ColumnOptions init plainOptions();
    $ai.autoIncrement = true;
    def withDefault as ColumnOptions init plainOptions();
    $withDefault.hasDefault = true;
    $withDefault.default = "0";
    return column(
        column(
            column(
                column(schema("t", "id", $d), "id", ColumnKind.Int, $ai),
                "n",
                ColumnKind.Int,
                $withDefault),
            "user_name",
            ColumnKind.String),
        "blob",
        ColumnKind.Bytes);
}

func testAlterColumn() {
    def opts as ColumnOptions init plainOptions();
    $opts.notNull = true;
    $opts.maxLength = 255;
    $opts.exact = true;
    def my as Schema init alterTable(Dialect.Mysql);
    def pg as Schema init alterTable(Dialect.Postgres);
    testing.assertEqual(
        alterColumn($my, "user_name", ColumnKind.String, $opts),
        "ALTER TABLE `t` MODIFY COLUMN `user_name` VARCHAR(255) CHARACTER SET utf8mb4 " +
            "COLLATE utf8mb4_0900_bin NOT NULL");
    testing.assertEqual(
        alterColumn($pg, "user_name", ColumnKind.String, $opts),
        "ALTER TABLE \"t\" ALTER COLUMN \"user_name\" DROP DEFAULT, ALTER COLUMN \"user_name\" " +
            "TYPE VARCHAR(255) COLLATE \"C\" USING \"user_name\"::VARCHAR(255), ALTER COLUMN " +
            "\"user_name\" SET NOT NULL");
    # the old default goes before the type changes (an INTEGER default 0
    # cannot be cast to BOOLEAN), the new one after
    def boolDefault as ColumnOptions init plainOptions();
    $boolDefault.hasDefault = true;
    $boolDefault.default = "false";
    testing.assertEqual(
        alterColumn($pg, "n", ColumnKind.Bool, $boolDefault),
        "ALTER TABLE \"t\" ALTER COLUMN \"n\" DROP DEFAULT, ALTER COLUMN \"n\" TYPE BOOLEAN " +
            "USING \"n\"::BOOLEAN, ALTER COLUMN \"n\" DROP NOT NULL, ALTER COLUMN \"n\" SET " +
            "DEFAULT FALSE");
    testing.assertEqual(
        alterColumn($my, "n", ColumnKind.Int),
        "ALTER TABLE `t` MODIFY COLUMN `n` INTEGER");
    # Bytes and String convert as UTF-8 on PostgreSQL, as MySQL's MODIFY does
    testing.assertEqual(
        alterColumn($pg, "blob", ColumnKind.String),
        "ALTER TABLE \"t\" ALTER COLUMN \"blob\" DROP DEFAULT, ALTER COLUMN \"blob\" TYPE TEXT " +
            "USING convert_from(\"blob\", 'UTF8')::TEXT, ALTER COLUMN \"blob\" DROP NOT NULL");
    testing.assertEqual(
        alterColumn($pg, "user_name", ColumnKind.Bytes),
        "ALTER TABLE \"t\" ALTER COLUMN \"user_name\" DROP DEFAULT, ALTER COLUMN \"user_name\" " +
            "TYPE BYTEA USING convert_to(\"user_name\", 'UTF8'), ALTER COLUMN \"user_name\" DROP " +
            "NOT NULL");
    # an auto-increment column keeps it: AUTO_INCREMENT on MySQL, the sequence
    # default untouched on PostgreSQL
    def keepAi as ColumnOptions init plainOptions();
    $keepAi.notNull = true;
    $keepAi.autoIncrement = true;
    testing.assertEqual(
        alterColumn($my, "id", ColumnKind.Int, $keepAi),
        "ALTER TABLE `t` MODIFY COLUMN `id` INTEGER AUTO_INCREMENT NOT NULL");
    testing.assertEqual(
        alterColumn($pg, "id", ColumnKind.Int, $keepAi),
        "ALTER TABLE \"t\" ALTER COLUMN \"id\" TYPE INTEGER USING \"id\"::INTEGER, ALTER COLUMN " +
            "\"id\" SET NOT NULL");
    testing.assertThrowsArgs("alterDropsAutoIncrement", [], "orm");
    testing.assertThrowsArgs("alterAddsAutoIncrement", [], "orm");
    testing.assertThrowsArgs("alterUnknownColumn", [], "orm");
    testing.assertThrowsArgs("alterUnique", [], "orm");
    testing.assertThrowsArgs("alterBadName", [], "orm");
}
func alterDropsAutoIncrement() {
    alterColumn(alterTable(Dialect.Mysql), "id", ColumnKind.Int);
}
func alterAddsAutoIncrement() {
    def o as ColumnOptions init plainOptions();
    $o.autoIncrement = true;
    alterColumn(alterTable(Dialect.Postgres), "n", ColumnKind.Int, $o);
}
func alterUnknownColumn() {
    alterColumn(alterTable(Dialect.Mysql), "missing", ColumnKind.Int);
}
func alterUnique() {
    def o as ColumnOptions init plainOptions();
    $o.unique = true;
    alterColumn(alterTable(Dialect.Mysql), "n", ColumnKind.Int, $o);
}
func alterBadName() {
    alterColumn(alterTable(Dialect.Mysql), "n; DROP", ColumnKind.Int);
}

# ---- validation fixes (2026-12) ----

# flagsTbl / labelsTbl: a Bool `flag` on the base table and a String `flag` on
# the joined one, plus a Time and a Bytes column.
func flagsTbl(d as Dialect) as Schema {
    def s as Schema init column(schema("ormt_flags", "id", $d), "id", ColumnKind.Int);
    $s = column($s, "labelId", ColumnKind.Int);
    $s = column($s, "flag", ColumnKind.Bool);
    return column($s, "seen", ColumnKind.Time);
}
func labelsTbl(d as Dialect) as Schema {
    def s as Schema init column(schema("ormt_labels", "id", $d), "id", ColumnKind.Int);
    $s = column($s, "flag", ColumnKind.String);
    $s = column($s, "active", ColumnKind.Bool);
    return column($s, "blob", ColumnKind.Bytes);
}

# Result kinds follow the projection: a joined table's column never takes the
# kind of a base column of the same name; an alias and MIN / MAX of an own
# column keep its kind.
func testResultKindsFromProjection() {
    def base as Query init join(
        from(flagsTbl(Dialect.Mysql)),
        "ormt_labels",
        "ormt_labels.id",
        "ormt_flags.labelId");
    def q as Query init select($base, ["ormt_flags.id", "ormt_labels.flag"]);
    testing.assertEqual(resultKinds($q, ["id", "flag"]), [ColumnKind.Int, ColumnKind.String]);
    $q = selectAs(select($base, ["ormt_labels.id"]), "flag", "f");
    $q = aggregate(aggregate($q, "MAX", "seen", "m"), "COUNT", "*", "n");
    $q = selectLength($q, "ormt_labels.flag", "len");
    testing.assertEqual(
        resultKinds($q, ["id", "f", "m", "n", "len"]),
        [ColumnKind.String, ColumnKind.Bool, ColumnKind.Time, ColumnKind.String, ColumnKind.Int]);
    # a join with its schema reads that table's kinds, `table.*` too
    def known as Query init join(
        from(flagsTbl(Dialect.Mysql)),
        "ormt_labels",
        "ormt_labels.id",
        "ormt_flags.labelId",
        JoinOptions{schema: labelsTbl(Dialect.Mysql)});
    testing.assertEqual(
        resultKinds(select($known, ["ormt_labels.flag", "ormt_labels.active"]), ["flag", "active"]),
        [ColumnKind.String, ColumnKind.Bool]);
    testing.assertEqual(
        resultKinds(select($known, ["ormt_labels.*"]), ["id", "flag", "active", "blob"]),
        [ColumnKind.Int, ColumnKind.String, ColumnKind.Bool, ColumnKind.Bytes]);
}

# A where value on a joined table's column converts by that table's schema,
# and is refused when the join carries none (its kind is unknown).
func testWhereOnJoinedColumn() {
    def known as Query init join(
        from(flagsTbl(Dialect.Mysql)),
        "ormt_labels",
        "ormt_labels.id",
        "ormt_flags.labelId",
        JoinOptions{schema: labelsTbl(Dialect.Mysql)});
    def r as Rendered init toSql(where(
        where($known, "ormt_labels.active", "=", "true"),
        "active",
        "=",
        "false"));
    testing.assertEqual($r.params, ["1", "0"]);
    testing.assertEqual(
        toSql(where($known, "ormt_labels.blob", "=", "aGk=")).sql,
        "SELECT * FROM `ormt_flags` INNER JOIN `ormt_labels` ON `ormt_labels`.`id` = " +
            "`ormt_flags`.`labelId` WHERE `ormt_labels`.`blob` = FROM_BASE64(?)");
    # IS NULL binds nothing, so it needs no kind
    def blind as Query init join(
        from(flagsTbl(Dialect.Mysql)),
        "ormt_labels",
        "ormt_labels.id",
        "ormt_flags.labelId");
    toSql(whereNull($blind, "ormt_labels.active"));
    # an own column still converts
    testing.assertEqual(toSql(where($blind, "ormt_flags.flag", "=", "true")).params, ["1"]);
    testing.assertThrowsArgs("whereBlindQualified", [], "orm");
    testing.assertThrowsArgs("whereBlindBare", [], "orm");
    testing.assertThrowsArgs("joinWrongSchema", [], "orm");
}
func blindJoin() as Query {
    return join(
        from(flagsTbl(Dialect.Mysql)),
        "ormt_labels",
        "ormt_labels.id",
        "ormt_flags.labelId");
}
func whereBlindQualified() {
    toSql(where(blindJoin(), "ormt_labels.active", "=", "true"));
}
func whereBlindBare() {
    toSql(where(blindJoin(), "active", "=", "true"));
}
func joinWrongSchema() {
    join(
        from(flagsTbl(Dialect.Mysql)),
        "ormt_labels",
        "ormt_labels.id",
        "ormt_flags.labelId",
        JoinOptions{schema: flagsTbl(Dialect.Mysql)});
}

# Int and Float values are checked like Bool / Time / Bytes, in records and
# where values (MySQL read "1abc" as 1).
func testIntFloatValues() {
    def s as Schema init column(usersSchema(Dialect.Mysql), "score", ColumnKind.Float);
    testing.assertEqual(
        buildInsert($s, {"id": "-3", "score": "1.5e-3"}, []).params,
        ["-3", "1.5e-3"]);
    buildInsert($s, {"id": "+3", "score": ".5"}, []);
    buildInsert($s, {"id": "3", "score": "2."}, []);
    testing.assertThrowsArgs("findIntJunk", [], "orm");
    testing.assertThrowsArgs("whereIntJunk", [], "orm");
    testing.assertThrowsArgs("insertIntEmpty", [], "orm");
    testing.assertThrowsArgs("insertFloatJunk", [], "orm");
    testing.assertThrowsArgs("insertFloatNan", [], "orm");
}
func findIntJunk() {
    buildByKey("SELECT *", usersSchema(Dialect.Mysql), "1abc");
}
func whereIntJunk() {
    toSql(where(from(usersSchema(Dialect.Postgres)), "age", ">", "18 OR 1"));
}
func insertIntEmpty() {
    buildInsert(usersSchema(Dialect.Mysql), {"id": ""}, []);
}
func insertFloatJunk() {
    buildInsert(
        column(usersSchema(Dialect.Mysql), "score", ColumnKind.Float),
        {"score": "1,5"},
        []);
}
func insertFloatNan() {
    buildInsert(
        column(usersSchema(Dialect.Mysql), "score", ColumnKind.Float),
        {"score": "NaN"},
        []);
}

# A page size over the cap is a reached limit; a Bool DEFAULT is the record
# form only.
func testPageCapAndBoolDefault() {
    testing.assertThrowsArgs("pageTooBig", [], "limit");
    def o as ColumnOptions init plainOptions();
    $o.hasDefault = true;
    $o.default = "true";
    testing.assertEqual(
        createTable(column(
            column(schema("t", "id", Dialect.Postgres), "id", ColumnKind.Int),
            "b",
            ColumnKind.Bool,
            $o)),
        "CREATE TABLE \"t\" (\"id\" INTEGER, \"b\" BOOLEAN DEFAULT TRUE, PRIMARY KEY (\"id\"))");
    testing.assertThrowsArgs("boolDefault", ["1"], "orm");
    testing.assertThrowsArgs("boolDefault", ["0"], "orm");
    testing.assertThrowsArgs("boolDefault", [" TRUE "], "orm");
    testing.assertThrowsArgs("boolDefault", ["False"], "orm");
}
func pageTooBig() {
    page(from(usersSchema(Dialect.Postgres)), 1, 10001);
}
func boolDefault(v as string) {
    def o as ColumnOptions init plainOptions();
    $o.hasDefault = true;
    $o.default = $v;
    column(schema("t", "id", Dialect.Postgres), "b", ColumnKind.Bool, $o);
}

# countRows of a distinct (or grouped) query over a join needs a projection:
# MySQL refuses the derived table's repeated column names.
func testCountDistinctJoin() {
    def q as Query init distinct(join(
        from(postsTbl(Dialect.Mysql)),
        "authors",
        "authors.id",
        "posts.authorId"));
    testing.assertThrowsArgs("countDistinctJoin", [], "orm");
    testing.assertEqual(
        countSql(select($q, ["posts.id"])).sql,
        "SELECT COUNT(*) FROM (SELECT DISTINCT `posts`.`id` FROM `posts` INNER JOIN `authors` " +
            "ON `authors`.`id` = `posts`.`authorId`) AS `ormCount`");
}
func countDistinctJoin() {
    countSql(distinct(join(
        from(postsTbl(Dialect.Mysql)),
        "authors",
        "authors.id",
        "posts.authorId")));
}

# On a server: a joined table's column comes back in its own form, a where on
# a joined Bool / Time column matches the right rows, aliases and MAX of own
# Bool / Time columns read in the record form, a non-integer key finds no row
# but throws.
func testLiveJoinKinds() {
    if (not liveEnabled()) {
        return;
    }
    def d as Dialect init liveDialect(os.getEnv("ORM_TEST_DRIVER"));
    def conn as sql.Connection init liveOpen();
    defer sql.close($conn);
    def flags as Schema init flagsTbl($d);
    def labels as Schema init labelsTbl($d);
    liveTable($conn, $flags);
    liveTable($conn, $labels);
    def sess as Session init session($conn);
    insertMany(
        $sess,
        $labels,
        [{"id": "7", "flag": "1", "active": "true"}, {"id": "8", "flag": "0", "active": "false"}]);
    insertMany(
        $sess,
        $flags,
        [
            {"id": "1", "labelId": "7", "flag": "true", "seen": "2026-01-01T00:00:00Z"},
            {"id": "2", "labelId": "8", "flag": "false", "seen": "2026-06-01T00:00:00Z"}
        ]);
    def blind as Query init join(
        from($flags),
        "ormt_labels",
        "ormt_labels.id",
        "ormt_flags.labelId");
    testing.assertEqual(
        all(
            $sess,
            orderBy(select($blind, ["ormt_flags.id", "ormt_labels.flag"]), "ormt_flags.id", "asc")),
        [{"id": "1", "flag": "1"}, {"id": "2", "flag": "0"}]);
    def known as Query init join(
        from($flags),
        "ormt_labels",
        "ormt_labels.id",
        "ormt_flags.labelId",
        JoinOptions{schema: $labels});
    def picked as Query init select($known, ["ormt_flags.id", "ormt_labels.active"]);
    testing.assertEqual(
        all($sess, where($picked, "ormt_labels.active", "=", "true")),
        [{"id": "1", "active": "true"}]);
    testing.assertEqual(
        all(
            $sess,
            where(
                select($known, ["ormt_flags.id"]),
                "ormt_flags.seen",
                ">",
                "2026-03-01T00:00:00Z")),
        [{"id": "2"}]);
    testing.assertEqual(
        all(
            $sess,
            orderBy(selectAs(selectAs(from($flags), "flag", "f"), "seen", "s"), "id", "asc")),
        [
            {"f": "true", "s": "2026-01-01T00:00:00.000000Z"},
            {"f": "false", "s": "2026-06-01T00:00:00.000000Z"}
        ]);
    testing.assertEqual(
        all($sess, aggregate(from($flags), "MAX", "seen", "m")),
        [{"m": "2026-06-01T00:00:00.000000Z"}]);
    def caught as string init "";
    try {
        find($sess, $flags, "1abc");
    } catch (e) {
        $caught = $e.kind;
    }
    testing.assertEqual($caught, "orm");
    liveDrop($conn, $flags);
    liveDrop($conn, $labels);
}

# exists keeps what decides whether a row comes back, and drops an order it no
# longer projects.
func testExistsDistinctAliasAndLimit() {
    def u as Query init from(usersSchema(Dialect.Postgres));
    testing.assertEqual(
        existsSql(offset(distinct(select($u, ["name"])), 5)).sql,
        "SELECT DISTINCT \"name\" FROM \"users\" LIMIT 1 OFFSET 5");
    testing.assertEqual(
        existsSql(orderBy(distinct(select($u, ["name"])), "name", "asc")).sql,
        "SELECT DISTINCT \"name\" FROM \"users\" ORDER BY \"name\" ASC LIMIT 1");
    testing.assertEqual(
        existsSql(orderBy(selectAs($u, "name", "nm"), "nm", "asc")).sql,
        "SELECT 1 FROM \"users\" LIMIT 1");
    testing.assertEqual(existsSql(limit($u, 0)).sql, "SELECT 1 FROM \"users\" LIMIT 0");
    testing.assertEqual(toSql(limitOne(limit($u, 0))).sql, "SELECT * FROM \"users\" LIMIT 0");
    # these need no change
    testing.assertEqual(
        existsSql(limit(distinct($u), 9)).sql,
        "SELECT DISTINCT 1 FROM \"users\" LIMIT 1");
    testing.assertEqual(
        existsSql(orderBy($u, "name", "asc")).sql,
        "SELECT 1 FROM \"users\" ORDER BY \"name\" ASC LIMIT 1");
}

func checksSchema(dialect as Dialect) as Schema {
    def s as Schema init column(schema("events", "id", $dialect), "id", ColumnKind.Int);
    $s = column($s, "at", ColumnKind.Time);
    return column($s, "ok", ColumnKind.Bool);
}

func havingParamsOf(fn as string, col as string, value as string) as list of string {
    def q as Query init groupBy(from(checksSchema(Dialect.Mysql)), ["id"]);
    return toSql(orHaving(having($q, "COUNT", "*", ">", "1"), $fn, $col, ">", $value)).params;
}

func testHavingBindsByKind() {
    testing.assertEqual(
        havingParamsOf("MAX", "at", "2026-01-01T00:00:00Z"),
        ["1", "2026-01-01 00:00:00.000000"]);
    testing.assertEqual(havingParamsOf("MIN", "ok", "true"), ["1", "1"]);
    testing.assertEqual(havingParamsOf("AVG", "id", "1.5"), ["1", "1.5"]);
    testing.assertThrowsArgs("havingParamsOf", ["COUNT", "*", "1abc"], "orm");
    testing.assertThrowsArgs("havingParamsOf", ["SUM", "id", ""], "orm");
    testing.assertThrowsArgs("havingParamsOf", ["MAX", "id", "1abc"], "orm");
}

# A related key the server matched by its collation is refused, not left out.
func keyMatch(dialect as Dialect, exact as bool, asked as list of string, got as list of string) {
    def short as ColumnOptions;
    $short.maxLength = 9;
    def opts as ColumnOptions init $short;
    $opts.exact = $exact;
    def tags as Schema init column(
        schema("tags", "code", $dialect),
        "code",
        ColumnKind.String,
        $opts);
    def posts as Schema init column(schema("posts", "id", $dialect), "id", ColumnKind.Int);
    $posts = column($posts, "tag", ColumnKind.String, $short);
    $posts = belongsTo($posts, "tag", $tags, "tag");
    def rows as list of map of string to string init [];
    for (def k in $got) {
        $rows[] = {"code": $k};
    }
    def rel as Relation init findRelation($posts, "tag");
    checkKeyMatch($posts, $rel, $asked, groupRows($rows, "code"));
}

func testLoadRefusesCollationMatch() {
    testing.assertThrowsArgs("keyMatch", [Dialect.Mysql, false, ["ABC"], ["abc"]], "orm");
    testing.assertThrowsArgs("keyMatch", [Dialect.Mysql, false, ["ABC", "abc"], ["abc"]], "orm");
    keyMatch(Dialect.Mysql, true, ["ABC", "abc"], ["abc"]);
    keyMatch(Dialect.Postgres, false, ["ABC", "abc"], ["abc"]);
    keyMatch(Dialect.Mysql, false, ["abc", "gone"], ["abc"]);
}

func testDeprecatedDropIndex() {
    testing.assertEqual(dropIndex("i", "t", Dialect.Mysql), dropIndexOn("t", "i", Dialect.Mysql));
}
