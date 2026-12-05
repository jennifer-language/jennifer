# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Encode a MessagePack-RPC request, decode a response, and round-trip a map
 * with integer keys, binary data and a timestamp.
 * @module msgpack
 */

use io;
use encoding;
use time;
use msgpack;

func hex(b as bytes) as string {
    return encoding.toText("hex", $b);
}

# [type, msgid, method, params], as Neovim's RPC takes it.
def request as bytes init msgpack.encode(msgpack.list([0, 1, "nvim_eval", ["1 + 2"]]));
io.printf("request:  %s\n", hex($request));

# [type, msgid, error, result]
def response as msgpack.Value init msgpack.decode(encoding.fromText("hex", "940101c003"));
io.printf("response: %v\n", $response);
io.printf(
    "error:    %t, result %d\n",
    msgpack.isNull($response, "/2"),
    msgpack.asInt($response, "/3"));

# Each value takes its smallest format; map order is kept.
def raw as bytes init encoding.fromText("hex", "01ff");
def rec as msgpack.Value init msgpack.map({"name": "sensor", "raw": $raw});
$rec = msgpack.setIntKey($rec, "", 1, 300);
$rec = msgpack.set($rec, "/at", time.fromUnix(1363896240));
$rec = msgpack.set($rec, "/scale", 0.5);
io.printf("record:   %v\n", $rec);
io.printf("wire:     %s\n", hex(msgpack.encode($rec)));
io.printf("kinds:    %v\n", msgpack.keyKinds($rec));
io.printf("same:     %t\n", msgpack.decode(msgpack.encode($rec)) == $rec);

try {
    msgpack.decode(encoding.fromText("hex", "92c3d40100"));
} catch (e) {
    def me as msgpack.MsgpackError init $e;
    io.printf("error:    %s at offset %d\n", $me.kind, $me.offset);
}
