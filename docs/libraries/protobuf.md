# `protobuf` - Protocol Buffers wire format

Enable with `use protobuf;`. Reads and writes the
[Protocol Buffers](https://protobuf.dev/programming-guides/encoding/) binary
wire format without a schema, addressed by field number: the layer under
device protocols (ESPHome native API, Meshtastic), Prometheus remote write and
binary OTLP. `decode` turns one message level into a `list of protobuf.Field`
in wire order, `encode` writes such a list back, and typed readers and makers
cover the scalar mappings (zigzag, fixed, float, packed). Hand-rolled with no
dependency, so both binaries include it. gRPC (HTTP/2 framing) is not part of
it.

```jennifer
use io;
use protobuf;

# message Reading { string sensor = 1; sint32 delta = 2; repeated double values = 3; }
def wire as bytes init protobuf.encode([
    protobuf.stringField(1, "t1"),
    protobuf.sintField(2, -3),
    protobuf.packedField("double", 3, [20.5, 21.0])
]);

def msg as list of protobuf.Field init protobuf.decode($wire);
def sensor as string init protobuf.asString(protobuf.first($msg, 1));
io.printf("%s %d\n", $sensor, protobuf.asSint(protobuf.first($msg, 2))); # t1 -3
io.printf("%v\n", protobuf.asPacked("double", protobuf.first($msg, 3))); # [20.5, 21.0]
```

## Fields

`protobuf.Field{number as int, wire as string, value as int, data as bytes}`
is one field occurrence. Repeated fields stay one entry per occurrence and
unknown fields stay visible, so `decode(encode(f)) == f`.

| `wire` | Wire type | Carries | Protobuf types |
| --- | --- | --- | --- |
| `"varint"` | 0 | `value` | `int32 int64 uint32 uint64 sint32 sint64 bool enum` |
| `"fixed64"` | 1 | `value` (raw 64 bits) | `fixed64 sfixed64 double` |
| `"bytes"` | 2 | `data` | `string bytes`, nested messages, packed repeated scalars |
| `"fixed32"` | 5 | `value` (raw 32 bits, 0 to 2^32 - 1) | `fixed32 sfixed32 float` |

`value` holds a varint's 64 bits as an `int`: a negative `int32` / `int64`
(a 10-byte varint) reads as that negative number, a `uint64` at or above 2^63
reads negative (`asUint64` refuses it; `asText` reads it). The unused one of `value` / `data` is
`0` / empty. A nested message is `protobuf.decode($field.data)`, one level per
call. A field that occurs more than once where the schema has one value
(protobuf's "last one wins") is the last entry of `find`.

## Surface

| Call | Returns | Notes |
| --- | --- | --- |
| `protobuf.decode(b)` | `list of protobuf.Field` | One message level, in wire order. |
| `protobuf.decodeWith(b, protobuf.DecodeOptions{maxFields})` | `list of protobuf.Field` | `decode` under a lower field budget (below). |
| `protobuf.encode(fields)` | `bytes` | Writes the fields in order (minimal varints). |
| `protobuf.find(fields, n)` | `list of protobuf.Field` | Every occurrence of field `n`, in order; `[]` if none. |
| `protobuf.first(fields, n)` | `protobuf.Field` | The first occurrence; `"runtime"` error if none (`find` + `len` for an optional field). |
| `protobuf.asSint(f)` | `int` | The signed reading: `sint32` / `sint64` (zigzag) of a varint, `sfixed32` of a fixed32 (sign-extended), `sfixed64` of a fixed64. |
| `protobuf.asUint64(f)` | `int` | A varint, fixed32 or fixed64 as unsigned; a value above the `int` range (2^63 and up) is an error. |
| `protobuf.asBool(f)` | `bool` | A varint of `0` or `1`; any other value is kind `"protobuf"`. |
| `protobuf.asFloat(f)` / `asDouble(f)` | `float` | A fixed32 as `float`, a fixed64 as `double`; NaN or infinity is an error (Jennifer has neither). |
| `protobuf.asString(f)` | `string` | A `"bytes"` field holding valid UTF-8. |
| `protobuf.asPacked(kind, f)` | `list of int` / `float` / `bool` | A packed repeated scalar. A field of the scalar's own wire type (the unpacked form) reads as a one-element list, so `find` + `asPacked` reads either encoding. |
| `protobuf.asText(kind, f)` | `string` | One field of scalar `kind` as exact text (below): every value its kind allows, including those `asUint64` / `asFloat` / `asDouble` refuse. |
| `protobuf.asPackedText(kind, f)` | `list of string` | `asPacked`, each value as `asText` writes it. |
| `protobuf.varintField(n, v)` | `protobuf.Field` | `int32 int64 uint32 uint64 enum`: `v` as is (negative: 10 bytes). |
| `protobuf.sintField(n, v)` | `protobuf.Field` | `sint32` / `sint64` (zigzag). |
| `protobuf.fixed32Field(n, v)` | `protobuf.Field` | `fixed32` (0 to 2^32 - 1) or `sfixed32` (from -2^31). |
| `protobuf.fixed64Field(n, v)` | `protobuf.Field` | `fixed64` / `sfixed64` (raw bits). |
| `protobuf.floatField(n, x)` / `doubleField(n, x)` | `protobuf.Field` | A finite `float`; `floatField` rounds to the nearest float32 (`3.4028235e38` is the largest) and refuses a value that would round to an infinity. |
| `protobuf.boolField(n, b)` | `protobuf.Field` | Varint `0` / `1`. |
| `protobuf.stringField(n, s)` / `bytesField(n, b)` | `protobuf.Field` | Length-delimited. |
| `protobuf.messageField(n, fields)` | `protobuf.Field` | A nested message: `encode(fields)` as the payload. |
| `protobuf.packedField(kind, n, values)` | `protobuf.Field` | A packed repeated scalar from a `list of int` / `float` / `bool`, each value range-checked for `kind`. |
| `protobuf.varintBytes(v)` | `bytes` | `v`'s 64 bits as a varint. |
| `protobuf.readVarint(b, offset)` | `protobuf.VarintRead{value, next}` | The varint at `offset` and the offset after it. |
| `protobuf.delimited(message)` | `bytes` | `message` prefixed with its varint length. |
| `protobuf.readDelimited(b, offset)` | `protobuf.DelimitedRead{data, next}` | The length-prefixed message at `offset` and the offset after it. |

A field number is 1 to 2^29 - 1. `kind` for `asPacked` / `packedField` is a
protobuf scalar type: `"int32" "int64" "uint32" "uint64" "sint32" "sint64"
"enum" "bool" "fixed32" "sfixed32" "float" "fixed64" "sfixed64" "double"`.
`"bool"` reads and takes `bool`s, `"float"` / `"double"` `float`s, the rest
`int`s. A 32-bit kind refuses a value outside its range (for an `int32`
read, kind `"protobuf"`).

`varintBytes`, `readVarint`, `delimited` and `readDelimited` serve formats
that frame with varints outside a message, such as a stream of
length-delimited messages on a socket:

```jennifer
def at as int init 0;
while ($at < len($stream)) {
    def m as protobuf.DelimitedRead init protobuf.readDelimited($stream, $at);
    handle(protobuf.decode($m.data));
    $at = $m.next;
}
```

## Strictness and limits

`decode` refuses, with kind `"protobuf"`: a truncated tag, value or payload;
a varint longer than 10 bytes or overflowing 64 bits; field number 0 or
above 2^29 - 1; a length past the end of the input (checked before anything
is allocated); the group wire types 3 and 4 (deprecated since proto2), naming
the field; the unassigned wire types 6 and 7. Non-minimal (padded) varints are
valid protobuf and read. `encode` refuses (`"runtime"`) a `Field` it cannot
write as given: an unknown `wire`, a number out of range, `data` on a
non-`"bytes"` field, `value` on a `"bytes"` one, a fixed32 `value` past 32
bits.

| Limit | Default binary | `jennifer-tiny` | Error kind |
| --- | --- | --- | --- |
| Fields one `decode` returns | 1,048,576 | 131,072 | `"limit"` |
| Values one `asPacked` returns | 2,097,152 | 262,144 | `"limit"` |

Both come from the decode node budget the json, xml and toml decoders share
(2,097,152 nodes; 262,144 on `jennifer-tiny`). A `Field` costs two nodes,
since it takes about twice a node's memory; a packed value costs one. `decode`
checks the whole input and counts its fields before it builds anything, so an
input over the cap is refused without allocating the list.

`decodeWith(b, protobuf.DecodeOptions{maxFields})` lowers the field budget
for one call, as json's and cbor's `decodeWith` lower theirs: `0` keeps the
default, a value above it or a negative one is a `"runtime"` error, reaching
it throws `"limit"`. `decode(b)` is `decodeWith` with zero options. The
`asPacked` cap has no option: every value takes at least one byte of the
field's `data`, so `len($f.data)` bounds the count before the call.

Nesting is the caller's: each `decode` is one level, so there is no depth to
bound. The input size bounds the rest of the work.

### Errors

Every `"protobuf"` error is a `protobuf.ProtobufError{kind, message, offset}`:
`offset` is the byte offset of the failing field or varint in the input (for
`asPacked`, in the field's `data`), `-1` where the error is about a `Field`
value rather than input bytes. `"limit"` and `"runtime"` are plain `Error`s,
as every generic kind is.

```jennifer
try {
    def fs as list of protobuf.Field init protobuf.decode($wire);
} catch (e) {
    def pe as protobuf.ProtobufError init $e;
    io.printf("%s at byte %d\n", $pe.message, $pe.offset);
}
```

| Kind | Raised for |
|---|---|
| `"protobuf"` | malformed wire data in `decode` / `decodeWith`, `readVarint`, `readDelimited` (above); a `"bytes"` field that is not UTF-8 (`asString`); a bool other than 0 / 1 (`asBool`, `asPacked`, `asText`, `asPackedText`); a malformed packed payload or a value outside its 32-bit kind (`asPacked`, `asText`, `asPackedText`) |
| `"limit"` | the field budget or a lower `maxFields` (above); the `asPacked` value cap |
| `"runtime"` | misuse: a wrong argument, a field number or value out of range for a maker, an invalid `Field` given to `encode` or a reader; a reader on a field of another wire type; `first` with no such field; a well-formed value Jennifer cannot hold (a `uint64` / `fixed64` of 2^63 or more, a NaN or infinite float) in `asUint64`, `asFloat`, `asDouble` or `asPacked` |

## Values Jennifer cannot hold

Jennifer's `int` is signed 64-bit and its `float` has no NaN or infinity, so
the typed readers refuse a `uint64` / `fixed64` of 2^63 or more and a
non-finite `float` / `double`, as `binary`, `cbor` and `msgpack` do. The wire
data is valid, so the value is not lost: `asText(kind, f)` and
`asPackedText(kind, f)` give every value of every scalar kind as text, in
ProtoJSON's number form.

| Kind | Text |
| --- | --- |
| integer kinds | decimal digits; `uint64` / `fixed64` over their whole range (`"18446744073709551615"`) |
| `bool` | `"true"` / `"false"` |
| `float` / `double` | the shortest digits that read back as the same float32 / float64 (`"0.1"`, `"1e+30"`, `"-0"`); `"NaN"`, `"Infinity"`, `"-Infinity"` |

```jennifer
use protobuf;
use io;

def f as protobuf.Field init protobuf.varintField(1, -1); # uint64 max on the wire
io.printf("%s\n", protobuf.asText("uint64", $f)); # 18446744073709551615
```

Writing such a value needs no text form: `varintField` / `fixed64Field` take
the 64 bits as an `int` (2^64 - 1 is `-1`), and `fixed32Field` / `fixed64Field`
write a NaN or infinity from its IEEE 754 bits.

## Scope

Schema-free, by field number: there is no `.proto` parser, descriptor or
code generation, and no JSON mapping. Groups are refused. gRPC needs HTTP/2
and is a separate question.

## See also

- [binary.md](binary.md) - fixed-width integers and floats at an offset.
- [asn1.md](asn1.md) - the other binary encoding library (BER / DER).
- [cheatsheet.md](cheatsheet.md) - every builtin at a glance.
