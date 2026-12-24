# `asn1` - ASN.1 BER/DER

Enable with `use asn1;`. Encodes and decodes
[ASN.1](https://en.wikipedia.org/wiki/ASN.1) (Abstract Syntax Notation One) in
its BER / DER transfer encodings, the byte-level base of LDAP, SNMP and PKI
formats. It works like the other opaque-value libraries ([`json`](json.md) /
[`toml`](toml.md) / [`xml`](xml.md) / [`yaml`](yaml.md)): `decode` yields an
opaque `asn1.Value` walked with `(node, pointer)` accessors, with no coercion
into a typed struct. Values are built with typed constructors and serialised
with `encode`.

The codec is the library's own (Go's `encoding/asn1` is DER-only and
reflect-bound), so both binaries include it. `decode` accepts **BER** (indefinite
lengths, the alternative encodings LDAP / SNMP permit) but refuses the
encodings X.690 forbids in BER as well: a tag or OID sub-identifier padded
with a leading `0x80` octet, the high-tag-number form for a tag below 31, an
empty INTEGER / ENUMERATED or one with a redundant leading octet, a BOOLEAN
not one octet, a NULL with content, an empty or truncated OID, a constructed
BOOLEAN / INTEGER / ENUMERATED / NULL / OID, a primitive SEQUENCE / SET, and
end-of-contents octets outside an indefinite-length element (kind `"asn1"`).
`retag` to a universal tag runs the same checks, so content read under an
IMPLICIT tag reaches `asInt`, `asOid`, `asBool` or `isNull` only in a form
`decode` accepts.
`asString` refuses PrintableString / IA5String content outside the type's
character set, and a pointer index is digits without sign or leading zero.
`encode` emits DER lengths and tags, and sorts `SET` children by their encodings. Content of
decoded elements is re-emitted verbatim, so a BER-decoded value re-encodes as
DER only if its primitive content was already canonical.

```jennifer
use asn1;
use encoding;

# Build  SEQUENCE { INTEGER 42, OCTET STRING "hi", OID 1.2.840.113549 }
def msg as asn1.Value init asn1.sequence([
    asn1.integer(42),
    asn1.octetString(encoding.encode("utf-8", "hi")),
    asn1.oid("1.2.840.113549")
]);
def wire as bytes init asn1.encode($msg);          # DER bytes

def back as asn1.Value init asn1.decode($wire);
asn1.asInt($back, "/0");                            # 42
asn1.asString($back, "/1");                         # "hi"
asn1.asOid($back, "/2");                            # "1.2.840.113549"
```

## The tree and the pointer

A decoded `asn1.Value` is a tree of elements. Each element has a **tag** (a
*class*, one of `universal`, `application`, `context` or `private`, and a numeric
*tagNumber*), is either **primitive** (carrying content octets) or
**constructed** (carrying ordered child elements), and a `SEQUENCE` / `SET` is
the common constructed shape.

Accessors take the node and an optional **pointer** whose tokens are **child
indices**: `""` (or omitted) is the node itself, `"/0"` its first child, `"/2/1"`
the second child of its third child. (This is the child-index analogue of the
JSON Pointer the `json` family uses over map keys.)

## Reading

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `asn1.decode(bytes, opts?)`  | `asn1.Value` | Parse one BER element; trailing bytes are an error. `opts` is an `asn1.DecodeOptions{maxDepth, maxNodes}` with lower caps (see [Strictness and limits](#strictness-and-limits)). `decodeWith(bytes, opts)` is a deprecated alias, removed in 0.32.0. |
| `asn1.typeOf(v[, ptr])`      | `string`     | A friendly type: the universal type name (`integer`, `octetString`, `sequence`, ...) or the class (`context` / `application` / `private`) for a non-universal tag. |
| `asn1.tagClass(v[, ptr])`    | `string`     | `universal` / `application` / `context` / `private`. |
| `asn1.tagNumber(v[, ptr])`   | `int`        | The numeric tag. |
| `asn1.isConstructed(v[, ptr])`| `bool`      | Whether the element holds children (vs. content). |
| `asn1.length(v[, ptr])`      | `int`        | Child count of a constructed element (a primitive is an error). |
| `asn1.get(v[, ptr])`         | `asn1.Value` | The addressed sub-element, as an `asn1.Value` (the walk stays opaque). |
| `asn1.has(v, ptr)`           | `bool`       | Whether the pointer resolves. |
| `asn1.asInt(v[, ptr])`       | `int`        | An `INTEGER` / `ENUMERATED` as `int` (must fit `int64`). |
| `asn1.asBool(v[, ptr])`      | `bool`       | A `BOOLEAN`. |
| `asn1.asString(v[, ptr])`    | `string`     | A string type (`UTF8String` / `PrintableString` / `IA5String`) or an `OCTET STRING`, as UTF-8 (invalid UTF-8 is an error; use `asBytes`). |
| `asn1.asBytes(v[, ptr])`     | `bytes`      | The raw content octets of any primitive element. |
| `asn1.asOid(v[, ptr])`       | `string`     | An `OBJECT IDENTIFIER` as a dotted string. |
| `asn1.isNull(v[, ptr])`      | `bool`       | Whether the element is `NULL`. |

## Building and encoding

| Call | Builds |
| ---- | ------ |
| `asn1.integer(n)` / `asn1.enumerated(n)` | `INTEGER` / `ENUMERATED` from an `int`. |
| `asn1.boolean(b)`                        | `BOOLEAN`. |
| `asn1.null()`                            | `NULL`. |
| `asn1.octetString(bytes)`                | `OCTET STRING`. |
| `asn1.utf8String(s)` / `asn1.printableString(s)` / `asn1.ia5String(s)` | the named string type. `printableString` accepts only `A-Z a-z 0-9`, space and `'()+,-./:=?`; `ia5String` only ASCII. Other characters are an error. |
| `asn1.oid(dotted)`                       | `OBJECT IDENTIFIER` from a dotted string (`"1.3.6.1"`). |
| `asn1.sequence(items)` / `asn1.set(items)` | `SEQUENCE` / `SET` from a `list of asn1.Value`. `encode` writes a `SET`'s children in ascending order of their encodings (DER SET OF order), not list order. |
| `asn1.tagged(class, tagNumber, value)`   | **EXPLICIT** tag: a constructed `[class tagNumber]` wrapping `value` as its single child (its own tag intact). As a `"universal"` tag it must be one with a constructed form (not `BOOLEAN`, `INTEGER`, `ENUMERATED`, `NULL` or `OID`), else an `"asn1"` error. |
| `asn1.retag(class, tagNumber, value)`    | **IMPLICIT** tag: `value` with its outer tag replaced by `[class tagNumber]`, content and constructed-ness kept. To a `"universal"` tag, content or a form `decode` refuses for that type is an `"asn1"` error. Universal tag 0 (end of contents) is refused by both. |
| `asn1.encode(v)`                         | The DER `bytes` of an `asn1.Value`. |

`class` is `"universal"`, `"application"`, `"context"`, or `"private"`. EXPLICIT
vs. IMPLICIT tagging is the ASN.1 distinction the two builders capture: `tagged`
nests the original element inside the new tag; `retag` overwrites the tag in
place (as SNMP PDUs and many LDAP fields are defined).

## Strictness and limits

Malformed input is a catchable, positioned error: a truncated element, a length that runs past the buffer, an indefinite
length on a primitive, an unterminated indefinite element, trailing bytes after
the top-level value, and a leaf extractor called on the wrong element type.

| Limit | Default binary | `jennifer-tiny` | Error kind |
| ----- | -------------- | --------------- | ---------- |
| Nesting depth (`decode` and `encode`; `DecodeOptions.maxDepth`) | 1000 levels | 64 levels | `"limit"` |
| Elements one `decode` materialises, about 100 bytes each (`DecodeOptions.maxNodes`) | 2,097,152 | 262,144 | `"limit"` |
| Size of one `encode` result (e.g. a value reusing one sub-value many times) | 256 MiB | 32 MiB | `"limit"` |

`asn1.decode`'s options lower the two decode caps per call, as
`json.decode`'s do: 0 keeps the default; a value above it, or a negative one, is a
`"runtime"` error naming the allowed range. `maxDepth` counts the levels below
the top-level element (`maxDepth: 1` reads `SEQUENCE { INTEGER }`).

```jennifer
def msg as asn1.Value init asn1.decode($wire, asn1.DecodeOptions{maxDepth: 16, maxNodes: 4096});
```

### Errors

| Kind | Raised for |
|---|---|
| `"asn1"` | malformed input in `decode`: a truncated element, a length past the data, an indefinite length on a primitive, an unterminated indefinite element, trailing bytes, the forms listed above; the same forms from `retag` and `tagged` with a universal tag. Malformed content a leaf extractor reads: a text type that is not UTF-8, or a PrintableString / IA5String byte outside its character set (`asString`) |
| `"limit"` | a reached cap (above) |
| `"runtime"` | misuse: a wrong argument, `DecodeOptions` out of range, a builder value out of range, a leaf extractor on an element of another type, a pointer past the tree; content well-formed but past what the extractor returns (an `INTEGER` wider than 64 bits, an `OID` arc too large, an `OCTET STRING` that is not UTF-8 read with `asString`) |

## Scope

The library is BER decode and DER encode over the tree above, the base of
the [`ldap`](../modules/ldap.md) and [`snmp`](../modules/snmp.md) clients. It does not interpret schema
(no ASN.1-module compiler), and `asn1.asInt` is `int64`-bounded (read a larger
`INTEGER`, such as an SNMP `Counter64` near `2^64`, with `asBytes`).
