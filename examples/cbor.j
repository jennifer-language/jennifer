# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Read a COSE key (CBOR with integer map keys), build one, encode it in the
 * deterministic form, and round-trip a datetime.
 * @module cbor
 */

use io;
use encoding;
use time;
use cbor;

func hex(b as bytes) as string {
    return encoding.toText("hex", $b);
}

# An EC2 P-256 public key: {1: 2, 3: -7, -1: 1, -2: x, -3: y}, as WebAuthn
# hands it over.
def x as string init "65eda5a12577c2bae829437fe338701a10aaa375e1bb5b5de108de439c08551d";
def y as string init "1e52ed75701163f7f9e40ddf9f341b3dc9ba860af7e0ca7ca7e9eecd0084d19c";
def wire as bytes init encoding.fromText("hex", "a5010203262001215820" + $x + "225820" + $y);
def key as cbor.Value init cbor.decode($wire);
io.printf("labels: %v %v\n", cbor.keys($key), cbor.keyKinds($key));
io.printf(
    "kty %d, alg %d, crv %d\n",
    cbor.asInt($key, "/1"),
    cbor.asInt($key, "/3"),
    cbor.asInt($key, "/-1"));
io.printf("x:      %s\n", hex(cbor.asBytes($key, "/-2")));
io.printf("d:      %s\n", cbor.typeOf($key, "/-4"));

# Build one: int keys from a map literal or setIntKey, string keys with set.
def mine as cbor.Value init cbor.map({3: -7, 1: 2});
$mine = cbor.setIntKey($mine, "", -1, 1);
$mine = cbor.set($mine, "/kid", encoding.fromText("hex", "0a0b"));
io.printf("built:  %v\n", $mine);
io.printf("wire:   %s\n", hex(cbor.encode($mine)));
io.printf("same:   %t\n", cbor.decode(cbor.encode($mine)) == $mine);

# Floats take the shortest exact width; a time.Time becomes tag 0.
io.printf("floats: %s\n", hex(cbor.encode([1.5, 100000.0, 1.1])));
def at as cbor.Value init cbor.decode(cbor.encode(time.fromUnix(1363896240)));
io.printf("time:   %v %t\n", $at, cbor.asDatetime($at) == time.fromUnix(1363896240));

try {
    cbor.decode(encoding.fromText("hex", "a2616101616102"));
} catch (e) {
    def ce as cbor.CborError init $e;
    io.printf("error:  %s at offset %d\n", $ce.kind, $ce.offset);
}
