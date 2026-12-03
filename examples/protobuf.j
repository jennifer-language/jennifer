# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Build a Protocol Buffers message by field number, decode it again, read its
 * fields with the typed readers, and frame two messages as a length-delimited
 * stream.
 * @module protobuf
 */

use io;
use encoding;
use binary;
use protobuf;

# message Point { sint32 x = 1; sint32 y = 2; }
# message Shape {
#     string name = 1; repeated Point points = 2; repeated int32 tags = 3; bool closed = 4;
# }
def wire as bytes init protobuf.encode([
    protobuf.stringField(1, "triangle"),
    protobuf.messageField(2, [protobuf.sintField(1, 0), protobuf.sintField(2, 0)]),
    protobuf.messageField(2, [protobuf.sintField(1, 4), protobuf.sintField(2, -3)]),
    protobuf.packedField(3, "int32", [7, -1]),
    protobuf.boolField(4, true)
]);
io.printf("wire:   %s\n", encoding.toText("hex", $wire));

def shape as list of protobuf.Field init protobuf.decode($wire);
io.printf("fields: %d\n", len($shape));
io.printf("name:   %s\n", protobuf.asString(protobuf.first($shape, 1)));
for (def p in protobuf.find($shape, 2)) {
    def point as list of protobuf.Field init protobuf.decode($p.data);
    io.printf("point:  %d, %d\n", protobuf.asSint($point[0]), protobuf.asSint($point[1]));
}
io.printf("tags:   %v\n", protobuf.asPacked(protobuf.first($shape, 3), "int32"));
io.printf("closed: %t\n", protobuf.asBool(protobuf.first($shape, 4)));
io.printf("same:   %t\n", protobuf.decode(protobuf.encode($shape)) == $shape);

# Two messages, each prefixed with its varint length.
def small as bytes init protobuf.encode([protobuf.varintField(1, 150)]);
def stream as bytes init binary.join([protobuf.delimited($wire), protobuf.delimited($small)]);
def at as int init 0;
while ($at < len($stream)) {
    def m as protobuf.DelimitedRead init protobuf.readDelimited($stream, $at);
    io.printf("frame at %d: %d bytes\n", $at, len($m.data));
    $at = $m.next;
}

try {
    protobuf.decode(encoding.fromText("hex", "0b"));
} catch (e) {
    def pe as protobuf.ProtobufError init $e;
    io.printf("error:  %s (offset %d)\n", $pe.kind, $pe.offset);
}
