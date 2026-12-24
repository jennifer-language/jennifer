# `msgpack` - MessagePack encode / decode

Enable with `use msgpack;`. [MessagePack](https://github.com/msgpack/msgpack/blob/master/spec.md)
decode / encode onto the same opaque, library-owned value that
[`json`](json.md), [`toml`](toml.md), [`yaml`](yaml.md) and [`cbor`](cbor.md)
use, with the **same read / walk / write surface, name for name**, addressed
by JSON Pointer, plus `cbor`'s integer map keys. MessagePack is the encoding
of Neovim's RPC, fluentd and MessagePack-RPC.

`msgpack.decode(bytes)` returns an opaque `msgpack.Value`; `%v` shows it in
CBOR's diagnostic notation, a timestamp as `timestamp("2013-03-21T20:04:00Z")`.

## Surface

The shared read and write builtins are listed, with their details, in
[json](json.md); in `msgpack` they take and return `msgpack.Value`.

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `msgpack.decode(b, opts?)` | `msgpack.Value` | Decode exactly one object; trailing bytes are an error. `opts` is a `msgpack.DecodeOptions{maxDepth, maxNodes}` with lower caps. `decodeWith(b, opts)` is a deprecated alias, removed in 0.32.0. |
| `msgpack.encode(v)` | `bytes` | A `msgpack.Value` or a native value, each value in its smallest format. |
| `msgpack.typeOf(v[, ptr])` | `string` | `null` / `bool` / `int` / `float` / `string` / `bytes` / `datetime` / `list` / `map`, or `missing`. |
| `msgpack.get` / `has` / `keys` / `length` | | As in `json`; `keys` lists an integer key in decimal. |
| `msgpack.keyKinds(v[, ptr])` | `list of string` | `"int"` or `"string"` per member of the addressed map, in `keys` order. |
| `msgpack.asInt` / `asFloat` / `asDecimal` / `asString` / `asBool` / `isNull` | | As in `json`. |
| `msgpack.asFloats` / `asInts` / `asStrings` | `list of ...` | A whole list in one call. |
| `msgpack.asBytes(v[, ptr])` | `bytes` | A `bin`. |
| `msgpack.isDatetime(v[, ptr])` / `asDatetime(v[, ptr])` | `bool` / `time.Time` | The timestamp extension, in UTC. |
| `msgpack.map([m])` / `msgpack.list([xs])` | `msgpack.Value` | Empty, or built from a Jennifer map / list; a map's `int` keys stay integers. |
| `msgpack.scalar(x)` | `msgpack.Value` | One scalar as a `msgpack.Value`; a list or map throws. |
| `msgpack.set` / `insert` / `append` / `remove` / `move` | `msgpack.Value` | As in `json`; a `bytes` value is stored as a `bin`. |
| `msgpack.setIntKey(v, ptr, key, val)` | `msgpack.Value` | Upsert the integer key `key` in the map at `ptr`. |

Integer keys work as in [`cbor`](cbor.md): addressed by their decimal pointer
token, added with `setIntKey`, and a map cannot hold both `1` and `"1"`.

```jennifer
use io;
use encoding;
use msgpack;

# A MessagePack-RPC request: [type, msgid, method, params].
def req as bytes init msgpack.encode(msgpack.list([0, 1, "nvim_eval", ["1 + 2"]]));
io.printf("%s\n", encoding.toText("hex", $req));
# 940001a96e76696d5f6576616c91a531202b2032
def resp as msgpack.Value init msgpack.decode(encoding.fromText("hex", "940101c003"));
io.printf("%v %d\n", $resp, msgpack.asInt($resp, "/3"));    # [1, 1, null, 3] 3
```

## Mapping

| MessagePack | `typeOf` | Notes |
|---|---|---|
| positive / negative fixint, uint 8-64, int 8-64 | `int` | A uint 64 above int64 is an error. |
| float 32, float 64 | `float` | A NaN or infinity reads as `float`, but `asFloat` refuses it. |
| fixstr, str 8-32 | `string` | Must be valid UTF-8. |
| bin 8-32 | `bytes` | Read with `asBytes`. |
| fixarray, array 16 / 32 | `list` | |
| fixmap, map 16 / 32 | `map` | Keys: str and integers within int64. Order kept. |
| nil, false, true | `null`, `bool` | |
| timestamp (extension -1: 32, 64 and 96 bit) | `datetime` | Nanoseconds above 999999999 are an error. |

Any other extension type is a decode error naming it, as are a duplicate map
key, a key of another type and the never-used byte `0xc1`. A value in a wider
format than it needs decodes.

## Encoding

`encode` writes each value in its smallest format: the narrowest integer
form, `float 32` only when it holds the value exactly, the shortest `str`,
`bin`, array and map headers, and the smallest timestamp (32 bit for whole
seconds in 0 .. 2^32 - 1, 64 bit up to 2^34 - 1 seconds, else 96 bit). Map
members keep their order (MessagePack defines no canonical order). A
`time.Time` becomes a timestamp; its offset is dropped, as a timestamp names
only the instant. A `bytes` value is a `bin`; a struct is a map of its
fields.

```jennifer
def rec as msgpack.Value init msgpack.map({"scale": 0.5, "ratio": 0.1});
$rec = msgpack.setIntKey($rec, "", 1, 300);
io.printf("%s\n", encoding.toText("hex", msgpack.encode($rec)));
# 83a57363616c65ca3f000000a5726174696fcb3fb999999999999a01cd012c
```

## Decode caps

| Cap | Default (`jennifer` / `jennifer-tiny`) | `DecodeOptions` field |
|---|---|---|
| Nesting depth (arrays and maps) | 1000 / 64 | `maxDepth` |
| Nodes (objects) | 2,097,152 / 262,144 | `maxNodes` |

A declared length or count is checked against the remaining input, and a
count against the node budget, before anything is allocated. What a
container reserves for its items comes from one budget of as many slots as
the input has bytes, shared by every level: nested headers that each declare
the rest of the input reserve it once, and the rest grow as their items are
read. `decode`'s options
lower the caps as `json.decode`'s do.

### Errors

Every `"msgpack"` error is a `msgpack.MsgpackError{kind, message, offset}`:
`offset` is the byte offset of the failing object, `-1` for an accessor
reading a decoded value. `"limit"` and `"runtime"` are plain `Error`s.

```jennifer
try {
    msgpack.decode(encoding.fromText("hex", "92c3d40100"));
} catch (e) {
    def me as msgpack.MsgpackError init $e;
    io.printf("%s\n", $me.message);
    # msgpack.decode: unsupported extension type 1 at offset 2
}
```

| Kind | Raised for |
|---|---|
| `"msgpack"` | malformed input in `decode`: truncation, `0xc1`, trailing bytes, invalid UTF-8, the unsupported items above; a value an accessor cannot return: an integer `asFloat` cannot hold exactly, a NaN or infinity, an `asDatetime` outside the `time.Time` range |
| `"limit"` | a reached cap (above) |
| `"runtime"` | misuse: a wrong argument, `DecodeOptions` out of range, an unencodable value (text that is not UTF-8), an accessor on a node of another type, a malformed pointer |

## See also

- [`json`](json.md): the shared surface in full.
- [`cbor`](cbor.md): CBOR on the same tree.
