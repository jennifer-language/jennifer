// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

// moduleWithRules are the bundled modules' xWith names 0.31.0 deprecates for
// x with an optional options argument (M32.13), removed in 0.32.0.
var moduleWithRules = []*Rule{
	moduleWith("acme", "connectWith", 3, "connect"),
	moduleWith("amqp", "publishWith", 5, "publish"),
	moduleWith("csv", "parseDialect", 2, "parse"),
	moduleWith("csv", "formatDialect", 2, "format"),
	moduleWith("csv", "formatSafeDialect", 2, "formatSafe"),
	moduleWith("csv", "readerDialect", 2, "reader"),
	moduleWith("csv", "writerDialect", 2, "writer"),
	moduleWith("flatdb", "openWith", 2, "open"),
	moduleWith("flatdb", "saveWith", 2, "save"),
	moduleWith("flatdb", "saveAsWith", 3, "saveAs"),
	moduleWith("flatdb", "lockWith", 2, "lock"),
	moduleWith("flatdb", "updateWith", 3, "update"),
	moduleWith("jwt", "verifyWith", 4, "verify"),
	moduleWith("jwt", "verifyWithKeysWith", 4, "verifyWithKeys"),
	moduleWith("jwt", "verifyJwksWith", 4, "verifyJwks"),
	moduleWith("label", "cabWith", 1, "cab"),
	moduleWith("ldap", "connectWith", 3, "connect"),
	moduleWith("ldap", "startTlsWith", 2, "startTls"),
	moduleWith("markdown", "parseWith", 2, "parse"),
	moduleWith("markdown", "toHtmlWith", 2, "toHtml"),
	moduleWith("markdown", "toPdfWith", 2, "toPdf"),
	moduleWith("myst", "parseWith", 2, "parse"),
	moduleWith("myst", "toHtmlWith", 2, "toHtml"),
	moduleWith("ntp", "queryWith", 2, "query"),
	moduleWith("oauth", "discoverTls", 5, "discover"),
	moduleWith("oauth", "discoverMetadataTls", 5, "discoverMetadata"),
	moduleWith("rst", "parseWith", 2, "parse"),
	moduleWith("rst", "toHtmlWith", 2, "toHtml"),
	moduleWith("s3", "getBytesWith", 4, "getBytes"),
	moduleWith("s3", "putWith", 5, "put"),
	moduleWith("s3", "putBytesWith", 5, "putBytes"),
	moduleWith("s3", "listObjectsWith", 3, "listObjects"),
	moduleWith("snmp", "clientWith", 3, "client"),
	moduleWith("soap", "parseWsdlWith", 2, "parseWsdl"),
	moduleWith("webdav", "getWith", 3, "get"),
	moduleWith("webdav", "putWith", 4, "put"),
	moduleWith("websocket", "connectWith", 2, "connect"),
	moduleWith("zmq", "connectWith", 3, "connect"),
	moduleWith("zmq", "listenWith", 3, "listen"),
}

// moduleDropRules are the bundled functions 0.31.0 deprecates for one that
// takes their arguments without the last (reordered where the replacement
// takes the threaded value first), removed in 0.32.0, followed by the
// moduleLiteralRules.
var moduleDropRules = append([]*Rule{
	// webapi.attach builds the guard install took as a function (M32.17) and
	// takes the app first, as web's calls do; the guard function the call named
	// is left unused. Only a call attach provably matches is rewritten
	// (planAttach).
	{Module: "webapi", Name: "install", Arity: 3, Since: v031, Removed: v032, Kind: KindSnippet,
		To: "{p}.attach(app, api)", plan: planAttach},
}, moduleLiteralRules...)

// moduleLiteralRules are the bundled constructors without arguments that
// return their struct's empty literal, which its declared field defaults
// (M32.12) make the default; 0.31.0 deprecates them, 0.32.0 removes them.
var moduleLiteralRules = []*Rule{
	moduleLiteral("barcode", "defaults", "Options"),
	moduleLiteral("ical", "calendar", "Calendar"),
	moduleLiteral("password", "schema", "Schema"),
	moduleLiteral("plot", "defaults", "Options"),
}

// moduleOrmRules are orm's column setters and its count builder, which 0.31.0
// deprecates for ColumnOptions and aggregate (M32.28), removed in 0.32.0. A
// setter is folded into the options of the `orm.column` call it decorates;
// one whose schema comes from elsewhere is listed.
var moduleOrmRules = []*Rule{
	ormSetter("notNull", 1, "notNull: true"),
	ormSetter("unique", 1, "unique: true"),
	ormSetter("autoIncrement", 1, "autoIncrement: true"),
	ormSetter("withDefault", 2, "hasDefault: true, default: value"),
	{Module: "orm", Name: "count", Arity: 2, Since: v031, Removed: v032, Kind: KindSnippet,
		To: `{p}.aggregate(q, "COUNT", "*", alias)`, plan: planOrmCount},
}

// ormSetter is the rule folding `orm.name(orm.column(...))` into the column's
// `orm.ColumnOptions{fields}`.
func ormSetter(name string, arity int, fields string) *Rule {
	return &Rule{Module: "orm", Name: name, Arity: arity, Since: v031, Removed: v032, Kind: KindSnippet,
		To: "{p}.column(s, name, kind, {p}.ColumnOptions{" + fields + "})", plan: planColumnSetter}
}

// moduleLiteral is the rule rewriting `mod.name()` to `mod.Typ{}`.
func moduleLiteral(module, name, typ string) *Rule {
	return &Rule{Module: module, Name: name, Since: v031, Removed: v032, Kind: KindSnippet,
		To: "{p}." + typ + "{}", plan: planLiteral(typ)}
}
