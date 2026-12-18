// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

// libWithRules are the builtin xWith names 0.31.0 deprecates for x with an
// optional options argument (M32.13), removed in 0.32.0.
var libWithRules = []*Rule{
	libWith("archive", "unpackWith", "unpack"),
	libWith("asn1", "decodeWith", "decode"),
	libWith("cbor", "decodeWith", "decode"),
	libWith("compress", "packWith", "pack"),
	libWith("compress", "unpackWith", "unpack"),
	libWith("compress", "streamWith", "stream"),
	libWith("decimal", "roundWith", "round"),
	libWith("decimal", "divRoundWith", "divRound"),
	libWith("fs", "watchWith", "watch"),
	libWith("heap", "newWith", "new"),
	libWith("httpd", "listenWith", "listen"),
	libWith("images", "decodeWith", "decode"),
	libWith("images", "encodeWith", "encode"),
	libWith("images", "resizeWith", "resize"),
	libWith("images", "fitWith", "fit"),
	libWith("json", "encodeWith", "encode"),
	libWith("json", "decodeWith", "decode"),
	libWith("ml", "logisticRegressionWith", "logisticRegression"),
	libWith("ml", "kMeansWith", "kMeans"),
	libWith("ml", "decisionTreeWith", "decisionTree"),
	libWith("ml", "decisionTreeRegressorWith", "decisionTreeRegressor"),
	libWith("ml", "randomForestWith", "randomForest"),
	libWith("ml", "randomForestRegressorWith", "randomForestRegressor"),
	libWith("msgpack", "decodeWith", "decode"),
	libWith("net", "connectWith", "connect"),
	libWith("net", "readAllWith", "readAll"),
	libWith("net", "lookupWith", "lookup"),
	libWith("net", "reverseLookupWith", "reverseLookup"),
	libWith("net", "startTLSWith", "startTLS"),
	libWith("os", "spawnWith", "spawn"),
	libWith("protobuf", "decodeWith", "decode"),
	libWith("spi", "openWith", "open"),
	libWith("serial", "openWith", "open"),
	libWith("sql", "openWith", "open"),
	libWith("toml", "decodeWith", "decode"),
	libWith("xml", "decodeWith", "decode"),
	libWith("xml", "readerWith", "reader"),
	libWith("yaml", "decodeWith", "decode"),
}

// libShapeRules031 are the call shapes and names M32.26 deprecates in serial
// and net, removed in 0.32.0: a positional setting or a second options struct
// moves into the one options struct, and connectTLS into connect.
var libShapeRules031 = []*Rule{
	{Lib: "serial", Name: "open", Arity: 2, Shape: true, Opts: "Options", Since: v031, Removed: v032, Kind: KindOptions,
		To:   "{p}.open(..., {p}.Options{baud: ...})",
		Old:  "`{p}.open(path, baud)`",
		Use:  "`{p}.open(path, {p}.Options{baud: ...})`",
		plan: planOptions("open", "Options", "baud")},
	{Lib: "net", Name: "startTLS", Arity: 2, Shape: true, Opts: "ConnectOptions", OldStruct: "TLSOptions",
		Since: v031, Removed: v032, Kind: KindOptions,
		To:   "{p}.startTLS(..., {p}.ConnectOptions{tlsOptions: ...})",
		Old:  "`{p}.startTLS(conn, {p}.TLSOptions{...})`",
		Use:  "`{p}.startTLS(conn, {p}.ConnectOptions{tlsOptions: ...})`",
		plan: planOptions("startTLS", "ConnectOptions", "tlsOptions")},
	{Lib: "net", Name: "connectTLS", Since: v031, Removed: v032, Kind: KindSnippet,
		To:   "{p}.connect(address, {p}.ConnectOptions{tls: true[, tlsOptions: ...]})",
		plan: planConnectTLS},
}

// planConnectTLS rewrites connectTLS(a[, t]) to connect(a,
// ConnectOptions{tls: true[, tlsOptions: t]}).
func planConnectTLS(c *planCtx) ([]Edit, error) {
	args := c.site.Call.Args
	switch len(args) {
	case 1:
		e, err := c.calleeEdit("connect")
		if err != nil {
			return nil, err
		}
		_, b, err := c.src.span(args[0])
		if err != nil {
			return nil, err
		}
		return []Edit{e, {b, b, ", " + c.p + ".ConnectOptions{tls: true}"}}, nil
	case 2:
		return c.wrapLast("connect", c.p+".ConnectOptions{tls: true, tlsOptions: ", "}")
	}
	return nil, unplaceable("connectTLS takes 1 or 2 arguments")
}
