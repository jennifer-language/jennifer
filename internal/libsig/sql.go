// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addErrorStruct("sql", "SqlError")
	addDataKind("sql", "sql")
	add("sql", "-- note: MySQL / MariaDB and PostgreSQL, no SQLite. A remote host gets verified TLS (`allowInsecure` to weaken); values bind only through placeholders.")
	add("sql", `
-- full
open(string, string, sql.Options?) sql.Connection -- Opens a connection pool for the driver ("mysql" or "postgres") and DSN with the options, applying the TLS rules and pinging the server.
close(sql.Connection) null -- Closes the connection pool and the statements prepared on it; a second close does nothing.
stats(sql.Connection) sql.PoolStats -- Returns the pool's open, in-use and idle connections, and how often and how long calls waited for one.
# params: placeholder values, or one list spread into the parameter sequence
query(sql.Connection|sql.Tx, string, int|float|string|bool|bytes|null|list of any...) sql.Rows -- Runs the query on the connection or transaction with the placeholder parameters and returns a row cursor.
exec(sql.Connection|sql.Tx, string, int|float|string|bool|bytes|null|list of any...) sql.Result -- Runs the statement on the connection or transaction and returns the affected row count and last id, -1 where unknown.
next(sql.Rows) bool -- Advances the cursor to the next row; returns false at the end, which closes the cursor.
columns(sql.Rows) list of string -- Returns the column names of the result set.
asInt(sql.Rows, int|string) int -- Returns the current row's column, by name or 0-based index, as an int; a NULL column is an error.
asFloat(sql.Rows, int|string) float -- Returns the current row's column, by name or 0-based index, as a float; a NULL column is an error.
asString(sql.Rows, int|string) string -- Returns the current row's column, by name or 0-based index, as a string; a NULL column is an error.
asBool(sql.Rows, int|string) bool -- Returns the current row's column, by name or 0-based index, as a bool; a NULL column is an error.
asBytes(sql.Rows, int|string) bytes -- Returns the current row's column, by name or 0-based index, as bytes; a NULL column is an error.
isNull(sql.Rows, int|string) bool -- Reports whether the current row's column, by name or 0-based index, is SQL NULL.
closeRows(sql.Rows) null -- Closes the cursor early; does nothing on an already released cursor.
begin(sql.Connection) sql.Tx -- Starts a transaction, to pass as the target of query and exec.
commit(sql.Tx) null -- Commits and ends the transaction.
rollback(sql.Tx) null -- Rolls back and ends the transaction; does nothing on an already ended one.
prepare(sql.Connection, string) sql.Statement -- Prepares the statement on the connection for repeated runs.
queryStmt(sql.Statement, int|float|string|bool|bytes|null|list of any...) sql.Rows -- Runs the prepared query with the placeholder parameters and returns a row cursor.
execStmt(sql.Statement, int|float|string|bool|bytes|null|list of any...) sql.Result -- Runs the prepared statement with the placeholder parameters and returns the affected row count and last id.
closeStmt(sql.Statement) null -- Closes the prepared statement; a second close does nothing.
`)
}
