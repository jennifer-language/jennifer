# `cbor` - CBOR encode / decode

Enable with `use cbor;`. [CBOR](https://www.rfc-editor.org/rfc/rfc8949)
(RFC 8949) decode / encode onto the same opaque, library-owned value that
[`json`](json.md), [`toml`](toml.md) and [`yaml`](yaml.md) use, with the
**same read / walk / write surface, name for name**, addressed by JSON
Pointer. CBOR is the encoding under WebAuthn / passkeys, COSE (RFC 9052) and
CWT; its maps may use integer keys (a COSE key is `{1: 2, 3: -7, -1: 1, ...}`),
which `cbor` keeps as integers. `encode` writes the core deterministic
encoding, so equal values encode to equal bytes.

`cbor.decode(bytes)` returns an opaque `cbor.Value`; `%v` shows it in CBOR's
diagnostic notation (`{1: 2, "kid": h'0a0b'}`).

## Surface

The shared read and write builtins are listed, with their details, in
[json](json.md); in `cbor` they take and return `cbor.Value`.

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `cbor.decode(b, opts?)` | `cbor.Value` | Decode exactly one data item; trailing bytes are an error. `opts` is a `cbor.DecodeOptions{maxDepth, maxNodes}` with lower caps. `decodeWith(b, opts)` is a deprecated alias, removed in 0.32.0. |
| `cbor.encode(v)` | `bytes` | A `cbor.Value` or a native value, in deterministic encoding (below). |
| `cbor.typeOf(v[, ptr])` | `string` | `null` / `bool` / `int` / `float` / `string` / `bytes` / `datetime` / `list` / `map`, or `missing`. |
| `cbor.get` / `has` / `keys` / `length` | | As in `json`; `keys` lists an integer key in decimal (`"-1"`). |
| `cbor.keyKinds(v[, ptr])` | `list of string` | `"int"` or `"string"` per member of the addressed map, in `keys` order. |
| `cbor.asInt` / `asFloat` / `asDecimal` / `asString` / `asBool` / `isNull` | | As in `json`. |
| `cbor.asFloats` / `asInts` / `asStrings` | `list of ...` | A whole list in one call. |
| `cbor.asBytes(v[, ptr])` | `bytes` | A byte string. |
| `cbor.isDatetime(v[, ptr])` / `asDatetime(v[, ptr])` | `bool` / `time.Time` | Tags 0 and 1 (below). |
| `cbor.map([m])` / `cbor.list([xs])` | `cbor.Value` | Empty, or built from a Jennifer map / list; a map's `int` keys stay integers. |
| `cbor.scalar(x)` | `cbor.Value` | One scalar as a `cbor.Value`; a list or map throws. |
| `cbor.set` / `insert` / `append` / `remove` / `move` | `cbor.Value` | As in `json`; a `bytes` value is stored as a byte string. |
| `cbor.setIntKey(v, ptr, key, val)` | `cbor.Value` | Upsert the integer key `key` in the map at `ptr`. |

An integer key is addressed by its decimal pointer token: `cbor.asInt($key,
"/-1")`. `set` with a token that names an existing integer key replaces its
value; a new member added by `set` has a string key, so add integer keys with
`setIntKey` (or build the map from a Jennifer `map of int to ...`). A map
cannot hold both `1` and `"1"`.

```jennifer
use io;
use encoding;
use cbor;

def key as cbor.Value init cbor.map({1: 2, 3: -7});
$key = cbor.setIntKey($key, "", -1, 1);
$key = cbor.set($key, "/kid", encoding.fromText("hex", "0a0b"));
io.printf("%v\n", $key);    # {1: 2, 3: -7, -1: 1, "kid": h'0a0b'}
io.printf("%s\n", encoding.toText("hex", cbor.encode($key)));
# a4010203262001636b6964420a0b
io.printf("%d %v\n", cbor.asInt($key, "/3"), cbor.keyKinds($key));
# -7 ["int", "int", "int", "string"]
```

## Mapping

| CBOR | `typeOf` | Notes |
|---|---|---|
| unsigned / negative integer (major 0 / 1) | `int` | Outside int64 is an error. |
| byte string (major 2) | `bytes` | Read with `asBytes`. |
| text string (major 3) | `string` | Must be valid UTF-8 (each chunk of an indefinite-length one). |
| array, map (major 4 / 5) | `list`, `map` | Map keys: text strings and integers within int64. |
| tag 0 (RFC 3339 text), tag 1 (epoch seconds, integer or float) | `datetime` | `asDatetime` gives a `time.Time`; tag 1 is UTC. |
| tag 2 / 3 (bignum) | `int` | Only when the value fits int64. |
| tag 55799 (self-describe) | the enclosed item | Dropped; only at the start of the input. |
| `false` / `true` / `null` | `bool` / `null` | |
| half, single, double float | `float` | A NaN or infinity reads as `float`, but `asFloat` refuses it. |

Indefinite-length strings, arrays and maps decode. Everything else is a
decode error: any other tag (naming its number), `undefined` and the other simple values, a duplicate map key, a
key of another type, an integer or bignum outside int64.

## Encoding

`encode` writes RFC 8949 section 4.2.1 core deterministic encoding: the
shortest head for every integer and length, definite lengths only, map keys
sorted bytewise by their encoding (positive integers, then negative, then
text; a shorter key first),
and each float in the shortest of half, single and double precision that
holds it exactly (every NaN as `f97e00`). A decoded datetime is written back
with its tag and form; a `time.Time` becomes tag 0, RFC 3339 text in its own
offset. A `bytes` value is a byte string; a struct is a map of its fields.

```jennifer
io.printf("%s\n", encoding.toText("hex", cbor.encode([1.5, 100000.0, 1.1])));
# 83f93e00fa47c35000fb3ff199999999999a
```

## Decode caps

| Cap | Default (`jennifer` / `jennifer-tiny`) | `DecodeOptions` field |
|---|---|---|
| Nesting depth (arrays and maps) | 1000 / 64 | `maxDepth` |
| Nodes (data items) | 2,097,152 / 262,144 | `maxNodes` |

A declared length or count is checked against the remaining input, and a
count against the node budget, before anything is allocated, so a hostile
length field is a catchable error. What a container reserves for its items
comes from one budget of as many slots as the input has bytes, shared by
every level: nested headers that each declare the rest of the input reserve
it once, and the rest grow as their items are read. `decode`'s options lower the caps
as `json.decode`'s do: 0 keeps the default; a value above it, or a negative
one, is a `"runtime"` error.

### Errors

Every `"cbor"` error is a `cbor.CborError{kind, message, offset}`: `offset` is
the byte offset of the failing data item, `-1` for an accessor reading a
decoded value. `"limit"` and `"runtime"` are plain `Error`s.

```jennifer
try {
    cbor.decode(encoding.fromText("hex", "a2616101616102"));
} catch (e) {
    def ce as cbor.CborError init $e;
    io.printf("%s\n", $ce.message);
    # cbor.decode: duplicate map key "a" at offset 4
}
```

| Kind | Raised for |
|---|---|
| `"cbor"` | malformed input in `decode`: truncation, a reserved or invalid additional information value, a stray break, trailing bytes, invalid UTF-8, the unsupported items above; a value an accessor cannot return: an integer `asFloat` cannot hold exactly, a NaN or infinity, an `asDatetime` outside the `time.Time` range |
| `"limit"` | a reached cap (above) |
| `"runtime"` | misuse: a wrong argument, `DecodeOptions` out of range, an unencodable value (text that is not UTF-8), an accessor on a node of another type, a malformed pointer |

## See also

- [`json`](json.md): the shared surface in full.
- [`msgpack`](msgpack.md): MessagePack on the same tree.
- [`asn1`](asn1.md), [`protobuf`](protobuf.md): the other binary encodings.
