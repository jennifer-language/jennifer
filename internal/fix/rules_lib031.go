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
	libWith("os", "spawnWith", "spawn"),
	libWith("protobuf", "decodeWith", "decode"),
	libWith("spi", "openWith", "open"),
	libWith("sql", "openWith", "open"),
	libWith("toml", "decodeWith", "decode"),
	libWith("xml", "decodeWith", "decode"),
	libWith("xml", "readerWith", "reader"),
	libWith("yaml", "decodeWith", "decode"),
}
