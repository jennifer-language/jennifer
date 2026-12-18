# orm's column setters 0.31.0 deprecates (M32.28) fold into the ColumnOptions
# of the orm.column call they decorate; count becomes aggregate. A setter
# whose schema is a variable or another function's result is listed.
import "orm.j" as orm;

def s as orm.Schema init orm.schema("users", "id", orm.Dialect.Postgres);
$s = orm.autoIncrement(orm.column($s, "id", orm.ColumnKind.Int));
$s = orm.unique(orm.notNull(orm.column($s, "email", orm.ColumnKind.String,
    orm.ColumnOptions{maxLength: 254})));
$s = orm.withDefault(orm.column($s, "active", orm.ColumnKind.Bool), "true");
$s = orm.withDefault(orm.column($s, "role", orm.ColumnKind.String, orm.ColumnOptions{}), "user");

func col(t as orm.Schema, name as string) as orm.Schema {
    return orm.column($t, $name, orm.ColumnKind.Int);
}
$s = orm.notNull(col($s, "age"));
$s = orm.column($s, "score", orm.ColumnKind.Int);
$s = orm.notNull($s);
$s = orm.notNull(orm.column($s, "rank", orm.ColumnKind.Int, orm.ColumnOptions{notNull: false}));

def q as orm.Query init orm.count(orm.from($s), "n");
