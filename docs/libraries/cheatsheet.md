# Cheatsheet - all builtins at a glance

Every built-in library function and constant, grouped by library, with its
call shape. Each library prefix links to the per-library page, which is
authoritative.

## Functions

| Call                                                  | What it does                                                                                                                        |
| ----------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------- |
| [`archive`](archive.md)`.pack(format, entries)`      | Bundle a `list of archive.Entry` into `bytes`; `format` `"tar"`/`"zip"`/`"tar.gz"`.                                              |
| [`archive`](archive.md)`.unpack(format, b)`          | Read a bundle back into a `list of archive.Entry` (256 MiB / 65536-entry caps; over a cap raises `Error{kind:"limit"}`).            |
| [`archive`](archive.md)`.unpack(format, b, opts)`| `unpack` with caller caps (`archive.UnpackOptions{maxTotalBytes, maxEntryBytes, maxEntries, skipSpecial}`; `0` = default, `math.MAX_INT` = unlimited, negative throws). |
| [`asn1`](asn1.md)`.decode(b)` / `.encode(v)`         | Parse BER `bytes` into an opaque `asn1.Value` / serialise one back to DER `bytes`.                                                 |
| [`asn1`](asn1.md)`.decode(b, o)` | `decode` under lower caps (`asn1.DecodeOptions{maxDepth, maxNodes}`; `0` = default). |
| [`asn1`](asn1.md)`.typeOf/tagClass/tagNumber/isConstructed(v[, ptr])` | Element type name / class / numeric tag / constructed-ness; pointer tokens are child indices (`"/0/2"`).       |
| [`asn1`](asn1.md)`.get(v[, ptr])` / `.has(v, ptr)` / `.length(v[, ptr])` | Sub-element as `asn1.Value` / whether a pointer resolves / child count of a constructed node.               |
| [`asn1`](asn1.md)`.asInt/asBool/asString/asBytes/asOid/isNull(v[, ptr])` | Read a leaf: integer/enum, boolean, string type or octets, raw octets, dotted OID, or whether `NULL`.       |
| [`asn1`](asn1.md)`.integer/enumerated/boolean/null/octetString(...)` | Build a primitive element.                                                                                       |
| [`asn1`](asn1.md)`.utf8String/printableString/ia5String/oid(s)` | Build a string / OID element.                                                                                         |
| [`asn1`](asn1.md)`.sequence(items)` / `.set(items)`  | Build a constructed element from a `list of asn1.Value`.                                                                           |
| [`asn1`](asn1.md)`.tagged(class, n, v)` / `.retag(class, n, v)` | EXPLICIT (wrap) / IMPLICIT (overwrite tag) context/application tagging; `class` `"context"`/`"application"`/... |
| [`binary`](binary.md)`.bitXor(data, key)` / `.bitAnd` / `.bitOr` | `data` XOR / AND / OR `key`, the key repeated over the data (a short key is a mask); the result has `data`'s length. |
| [`binary`](binary.md)`.bitNot(data)`                 | Every bit of `data` inverted.                                                                                                      |
| [`binary`](binary.md)`.concat(a, b)`                 | Join two `bytes` into a fresh `bytes` (O(len a + len b); in an accumulation loop use `binary.join`, or `net.readAll`/`readN` for a stream). |
| [`binary`](binary.md)`.contains(haystack, needle)`   | Whether `needle` occurs in `bytes` `haystack` (boolean sibling of `indexOf`).                                                       |
| [`binary`](binary.md)`.endsWith(b, suffix)`          | True iff `bytes` `b` ends with `suffix`.                                                                                            |
| [`binary`](binary.md)`.indexOf(haystack, needle [, from [, limit]])` | Byte index of the first `needle` at/after `from` (default `0`); `-1` if absent. `limit` (default `len`) bounds the search to `[from, limit)` so a bounded probe does not overscan. `from = idx + 1` makes find-all one O(n) pass.  |
| [`binary`](binary.md)`.join(parts [, sep])`          | Concatenate a `list of bytes` into one `bytes` in O(n) (optional `bytes` `sep` between pieces). The byte-data `strings.join`.       |
| [`binary`](binary.md)`.make(n [, fill])`             | Allocate `n` `bytes` each `fill` (byte `0`-`255`; default `0`): the `bytes` allocator (no literal). `n` capped at 256 MiB (32 MiB tiny). |
| [`binary`](binary.md)`.readInt(order, b, offset, size)` / `.readUint` / `.readFloat` | The signed / unsigned integer (size 1, 2, 4, 8) or float (4, 8) at `offset`; `order` `"le"` / `"be"`.        |
| [`binary`](binary.md)`.readInts(order, b, offset, count, size[, stride])` / `.readFloats` | `count` numbers `stride` bytes apart (default `size`), as a list; reads one column of a record block.   |
| [`binary`](binary.md)`.fromInt(order, n, size)` / `.fromUint` / `.fromFloat` | Encode one number as `size` bytes (int / uint 1, 2, 4, 8; float 4, 8); `order` `"le"` / `"be"`. |
| [`binary`](binary.md)`.fromInts(order, xs, size)` / `.fromFloats` | Encode every element of a list, back to back. |
| [`binary`](binary.md)`.reverseBits(data)`            | The bits of every byte mirrored, the bytes in the same order.                                                                      |
| [`binary`](binary.md)`.setInt(order, b, offset, n, size)` / `.setUint` / `.setFloat` | `b` with the number written at `offset`. |
| [`binary`](binary.md)`.split(b, sep)`                | Split `bytes` on a non-empty `sep` -> `list of bytes` (e.g. a MIME body on its boundary, one Go pass).                             |
| [`binary`](binary.md)`.startsWith(b, prefix)`        | True iff `bytes` `b` begins with `prefix`.                                                                                         |
| [`cbor`](cbor.md)`.decode(b)` / `.encode(v)` | CBOR (RFC 8949) `bytes` to an opaque `cbor.Value` / a value to its core deterministic encoding (shortest forms, sorted keys). |
| [`cbor`](cbor.md)`.decode(b, o)` | `decode` under lower caps (`cbor.DecodeOptions{maxDepth, maxNodes}`; `0` = default). Tags 0 / 1 as datetimes, bignums within int64, indefinite lengths; other tags, `undefined`, duplicate keys, integers outside int64 are kind `"cbor"` (`cbor.CborError{kind, message, offset}`). |
| [`cbor`](cbor.md)`.typeOf/get/has/keys/length/asInt/asFloat/asString/asBool/asDecimal/isNull(v[, ptr])` | The shared document surface of [`json`](json.md), by JSON Pointer; `typeOf` adds `bytes` and `datetime`. |
| [`cbor`](cbor.md)`.asFloats/asInts/asStrings(v[, ptr])` | Read a whole list in one call. |
| [`cbor`](cbor.md)`.asBytes(v[, ptr])` / `.asDatetime(v[, ptr])` / `.isDatetime(v[, ptr])` | A binary string as `bytes` / a datetime as `time.Time` / whether the node is one. |
| [`cbor`](cbor.md)`.keyKinds(v[, ptr])` | `"int"` / `"string"` per member of a map (an integer key is addressed by its decimal pointer token, `"/-1"`). |
| [`cbor`](cbor.md)`.setIntKey(v, ptr, key, val)` | Upsert an integer-keyed member of the map at `ptr`; returns a new `cbor.Value`. |
| [`cbor`](cbor.md)`.map([m])` / `.list([xs])` / `.set` / `.insert` / `.append` / `.remove` / `.move` | Build and edit as in `json`; a map's `int` keys stay integers, `bytes` stay binary. |
| [`channel`](channel.md)`.make(capacity)`             | New `channel of T`; capacity 0 = unbuffered, n = buffered. Type from the binding.                                                   |
| [`channel`](channel.md)`.send(ch, value)`            | Deep-copy `value` in and send (blocks per capacity); send on a closed channel is a catchable error.                                 |
| [`channel`](channel.md)`.recv(ch)`                   | Block and return the next value; throws (catchable) on a closed and drained channel.                                                |
| [`channel`](channel.md)`.recvTimeout(ch, ms)`        | `recv` waiting at most `ms`; else `Error{kind: "timeout"}`, nothing taken; `0` polls.                                               |
| [`channel`](channel.md)`.close(ch)` | Close the channel; a second close does nothing. Buffered values still drain. |
| [`channel`](channel.md)`.select(chs)`                | Fan-in: next value from any open channel; throws when all are closed and drained.                                                   |
| [`channel`](channel.md)`.selectTimeout(chs, ms)` | `select` waiting at most `ms`; else `Error{kind: "timeout"}`, nothing taken; `0` polls. |
| [`channel`](channel.md)`.size(ch)` / `.capacity(ch)` | Buffered value count / buffer capacity.                                                                                             |
| [`compress`](compress.md)`.discard(stream)`          | Drop a streaming compressor without returning output; releases its state. A no-op on a finalized or discarded stream. |
| [`compress`](compress.md)`.finalize(stream)`         | Close a streaming compressor; returns all compressed `bytes`.                                                                      |
| [`compress`](compress.md)`.pack(algo, b[, o])`  | Compress `bytes`; `algo` `"gzip"`/`"zlib"`/`"deflate"`/`"lzw"`; `PackOptions{level}` `"fast"`/`"default"`/`"best"` (also `stream`). |
| [`compress`](compress.md)`.stream(algo[, o])` | Start a streaming compressor -> `compress.Stream`; `PackOptions{level}` as for `pack`.                                  |
| [`compress`](compress.md)`.unpack(algo, b[, o])` | Decompress `bytes`, also `"ccittg4"` (`UnpackOptions{columns, rows, blackIs1, byteAlign}`), `"packbits"` and `"runlength"`; output past 256 MiB, or `compress.UnpackOptions{maxBytes}` (`0` = default, `math.MAX_INT` = none), raises `Error{kind:"limit"}`. zlib / deflate refuse trailing bytes; gzip reads every member. |
| [`compress`](compress.md)`.update(stream, b)`        | Feed one chunk into a streaming compressor.                                                                                        |
| [`convert`](convert.md)`.fromCodepoint(n)`            | One-rune string for Unicode code point `n` (whole range, 1-4 UTF-8 bytes); errors on out-of-range / surrogate.                      |
| [`convert`](convert.md)`.toBool(v)`                   | Canonical conversion to `bool` (`0`/`1`, `0.0`/`1.0`, `"true"`/`"false"`).                                                          |
| [`convert`](convert.md)`.toCodepoint(char)`           | Unicode code point (int) of a one-rune string; errors unless exactly one code point (not a grapheme cluster).                       |
| [`convert`](convert.md)`.toFloat(v)`                  | Convert to float (int→float, float identity, string parses, bool→1.0/0.0).                                                          |
| [`convert`](convert.md)`.toInt(v [, radix])`          | Convert to int (string parses, bool→1/0; an integral float converts, a fractional one throws: `math.trunc` / `round` / `floor` / `ceil` return the int); optional `radix` 2/8/10/16 for a string of bare digits. |
| [`convert`](convert.md)`.toString(v)`                 | Convert to string (always succeeds; uses the value's display form).                                                                 |
| [`convert`](convert.md)`.typeOf(v)`                   | Runtime kind as string (`"int"`, `"float"`, `"string"`, `"bool"`, `"null"`, `"list"`, `"map"`, `"object"`).                         |
| [`convert`](convert.md)`.objectType(v)`               | Specific registered name of an opaque object (e.g. `"json.Value"`); errors on a non-object.                                         |
| [`crc`](crc.md)`.compute(algo, b)`                    | One-shot checksum. `algo` is `"crc32"` or `"crc64"`. Returns big-endian bytes (4 or 8).                                             |
| [`crc`](crc.md)`.discard($s)` | Drop a `crc.Stream` without computing its checksum; on a finished stream it does nothing. |
| [`crc`](crc.md)`.finalize($s)`                        | Final checksum as big-endian bytes; consumes the handle (later use: kind `"closed"`).                                                                            |
| [`crc`](crc.md)`.stream(algo)`                        | Allocate a `crc.Stream` for `algo`; feed chunks via `crc.update` then close with `crc.finalize`.                                    |
| [`crc`](crc.md)`.update($s, $bytes)`                  | Feed one chunk into a `crc.Stream` (mutates by side effect).                                                                        |
| [`crypto`](crypto.md)`.deriveKey(algo, secret, salt, length, crypto.KdfParams)` | Every key derivation: `"hkdf-<hash>"` (`info`), `"pbkdf2-<hash>"` (`iterations`), `"argon2id"` (`time`, `memoryKiB`, `threads`), `"scrypt"` (`n`, `r`, `p`); no defaults. |
| [`crypto`](crypto.md)`.encrypt(algo, plaintext, key, nonce, aad)` / `.decrypt(algo, box, key, nonce, aad)` | Authenticated encryption, `"aes-gcm"` (key 16/24/32 bytes), `"chacha20-poly1305"` (key 32), both nonce 12, or `"xchacha20-poly1305"` (key 32, nonce 24) (never reuse one under a key), the 16-byte tag appended. A wrong key / nonce / aad or tampered box is an error. |
| [`crypto`](crypto.md)`.blockEncrypt(algo, data, key, iv)` / `.blockDecrypt(algo, data, key, iv)` | Block modes with no MAC, for interop: `"aes-ecb-nopad"`/`"aes-ecb-pkcs7"`/`"aes-cbc-nopad"`/`"aes-cbc-pkcs7"`/`"aes-ctr"`/`"aes-cfb"`, `"rc4"` (weak); `iv` 16 bytes, `null` for ECB and RC4. |
| [`crypto`](crypto.md)`.sign(algo, msg, privateKey)` / `.verify(algo, msg, sig, publicKey)` | `"ed25519"`, `"mldsa44/65/87"` (ML-DSA, post-quantum) (raw keys), `"rsa-pkcs1-sha256/384/512"` (PKCS#1 v1.5, PEM), `"rsa-pss-sha256/384/512"` (PSS, salt = hash length, PEM), `"ecdsa-sha256/384/512"` (JOSE R\|\|S, PEM). `verify` -> `bool`. RSA / ECDSA / ML-DSA default binary only. |
| [`crypto`](crypto.md)`.keypair(algo)` / `.publicKey(algo, privateKey)` | `crypto.Keypair{public, private}` for `"ed25519"`, `"x25519"`, `"mlkem768"`, `"mlkem1024"`, `"mlkem768x25519"`, `"mldsa44/65/87"` (raw bytes), `"rsa2048/3072/4096"`, `"p256"/"p384"/"p521"` (PEM: PKCS#8 / SEC1 private, PKIX public). |
| [`crypto`](crypto.md)`.agree("x25519", privateKey, peerPublic)` | X25519 shared secret (RFC 7748); run it through HKDF (`deriveKey`). A low-order peer key is an error. |
| [`crypto`](crypto.md)`.encapsulate(algo, publicKey)` / `.decapsulate(algo, ct, privateKey)` | Post-quantum KEM, `"mlkem768"` / `"mlkem1024"` (ML-KEM): `crypto.Encapsulation{ciphertext, sharedSecret}` / the 32-byte secret. Default binary only. |
| [`crypto`](crypto.md)`.wrap(algo, plaintext, publicKey)` / `.unwrap(algo, ct, privateKey)` | RSAES-OAEP key wrapping, `"rsa-oaep-sha256"` / `"rsa-oaep-sha1"` with PEM keys (default binary only), or `"nacl-sealedbox"` with raw X25519 keys (a sealed box anyone can make with the public key), or `"hpke-mlkem768x25519"` / `"hpke-mlkem1024p384"` / `"hpke-mlkem768p256"` (post-quantum hybrid HPKE, keys from `keypair` with the name after `hpke-`, default binary only). |
| [`crypto`](crypto.md)`.hashPassword(algo, password)` / `.verifyPassword(password, hash)`| Store a password: a self-describing hash string (`"argon2id"`, `"bcrypt"`, `"scrypt"`, fresh salt) / check one in constant time; parameters past the caps are `"limit"`; `password` is `bytes` (`encoding.encode("utf-8", s)`) |
| [`crypto`](crypto.md)`.jwkPublic($privPem)` / `.jwkToPem($jwkJson)` / `.csr($privPem, domains)` | Canonical public JWK JSON (RFC 7638; SHA-256 it for the thumbprint); the inverse `jwkToPem` (public JWK -> `PUBLIC KEY` PEM `bytes` for `crypto.verify`, so a JWKS `kid` resolves to a key); DER PKCS#10 CSR over a `list of string` of domains. For ACME / JWT. **Default binary only.** |
| [`crypto`](crypto.md)`.privateKeyPem(algo, key)` / `.publicKeyPem(algo, key)` / `.privateKeyFromPem(algo, pem)` / `.publicKeyFromPem(algo, pem)` | Raw `"ed25519"`, `"x25519"` and `"mldsa44"` / `65` / `87` keys as PKCS#8 / PKIX PEM and back, for `csr` and `httpd` (default binary only). |
| [`crypto`](crypto.md)`.mtweiKeygen()`                 | A client EC-SRP keypair (`crypto.Keypair`: 32-byte `private`, 33-byte `public`) for MikroTik MAC-Telnet login.                       |
| [`crypto`](crypto.md)`.mtweiId(user, password, salt)` | The 32-byte EC-SRP validator from the credentials and the router's 16-byte salt.                                                    |
| [`crypto`](crypto.md)`.mtweiClientKey(private, serverKey, clientKey, validator)` | The 32-byte EC-SRP login proof (RouterOS 6.43+/v7 MAC-Telnet).                                          |
| [`crypto`](crypto.md)`.randBytes(n)`                  | `n` crypto-grade random bytes (`0 <= n <= 64 MiB`).                                                                                           |
| [`crypto`](crypto.md)`.randInt(lo, hi)`               | Uniform crypto-grade int in the inclusive range `[lo, hi]` (rejection-sampled, unbiased; unseedable).                               |
| [`decimal`](decimal.md)`.from(x)`                    | A `decimal.Decimal` from a decimal string, an `int`, or a `float` (by its shortest form: `0.1` -> `0.1`). |
| [`decimal`](decimal.md)`.add(a, b)` / `.sub` / `.mul` | Exact arithmetic; operands may be Decimals, ints or decimal strings. |
| [`decimal`](decimal.md)`.div(a, b)` | Exact quotient, or an error when it has no finite decimal form (`divRound` takes a scale). |
| [`decimal`](decimal.md)`.round(d, scale[, o])` | Exactly `scale` places, `"half-even"` / by `RoundOptions{mode}`: `"half-up"` / `"half-down"` / `"up"` / `"down"` / `"ceiling"` / `"floor"`. |
| [`decimal`](decimal.md)`.divRound(a, b, scale[, o])` | The quotient at exactly `scale` places, `"half-even"` / by `RoundOptions{mode}` (`div(a, b)` is exact or throws). |
| [`decimal`](decimal.md)`.compare(a, b)` / `.sign(d)` / `.scale(d)` / `.isInteger(d)` | Ordering (-1 / 0 / 1), sign, digits after the point, no fractional part. |
| [`decimal`](decimal.md)`.neg` / `.abs` / `.normalize` / `.pow(d, n)` / `.sum(xs)` | Negate, absolute value, drop trailing zeros, exact integer power, sum of a list. |
| [`decimal`](decimal.md)`.toInt(d)` / `.toFloat(d)` | An exact `int` (errors on a fraction / overflow); the nearest `float`. |
| [`encoding`](encoding.md)`.codecs()`                  | Canonical character-codec names in registration order.                                                                              |
| [`encoding`](encoding.md)`.decode(codec, b)`          | Decode `bytes` from a character codec to a Jennifer string.                                                                         |
| [`encoding`](encoding.md)`.encode(codec, s)`          | Encode a Jennifer string into a character codec's bytes.                                                                            |
| [`encoding`](encoding.md)`.fromText(format, s)`       | Decode a binary-to-text format. `format`: `"hex"`, `"base32"`, `"base32-hex"`, `"base64"`, `"base64-url"`, `"ascii85"`, `"z85"`, `"quoted-printable"`, `"uri-percent"`, `"uri-form"`.                                                     |
| [`encoding`](encoding.md)`.isAscii(b)`                | True iff every byte in `b` is < 0x80.                                                                                               |
| [`encoding`](encoding.md)`.lenBytes(s)`               | UTF-8 byte length of `s` (pair with `len(s)` for rune count).                                                                       |
| [`encoding`](encoding.md)`.lenRunes(b)`               | Rune count of valid UTF-8 `bytes`; errors on invalid UTF-8.                                                                         |
| [`encoding`](encoding.md)`.parseCookies(header)`      | A `Cookie` header -> `map of string to string` (first of a repeated name wins); > 1000 cookies `"limit"`.                          |
| [`encoding`](encoding.md)`.parseForm(text)`           | A form body / query string -> `map of string to string`; > 10000 pairs `"limit"`, malformed `"encoding"`.                          |
| [`encoding`](encoding.md)`.parseMultipart(contentType, body)` | A `multipart/form-data` body -> `list of encoding.FormPart{name, filename, contentType, data}`; capped (`"limit"`).      |
| [`encoding`](encoding.md)`.toText(format, b)`         | Encode `bytes` as printable text. `format`: `"hex"`, `"base32"`, `"base32-hex"`, `"base64"`, `"base64-url"`, `"ascii85"`, `"z85"`, `"quoted-printable"`, `"uri-percent"`, `"uri-form"`.                                                   |
| [`fs`](fs.md)`.appendBytes(path, content)`            | Append `bytes` to `path`; creates the file if missing.                                                                              |
| [`fs`](fs.md)`.appendString(path, content)`           | Append UTF-8 `string` to `path`; creates the file if missing.                                                                       |
| [`fs`](fs.md)`.chmod(path, mode)`                     | Set permission bits (e.g. `0o600`); Unix/Linux. Rejected outside `[0, 0o7777]`.                                                     |
| [`fs`](fs.md)`.chown(path, uid, gid)`                 | Set owner / group (`-1` leaves unchanged); Unix/Linux, usually needs privilege.                                                    |
| [`fs`](fs.md)`.close($f)` | Close an `fs.File` handle; a second close does nothing, other use throws `"closed"`. |
| [`fs`](fs.md)`.eof($f)`                               | True iff the next read on `$f` would error or return partial. Sticky.                                                               |
| [`fs`](fs.md)`.exists(path)`                          | True if `path` resolves; permission errors still surface.                                                                           |
| [`fs`](fs.md)`.hasEvent($w)`                          | Whether an `fs.Watcher` has a queued change event (non-blocking peek).                                                              |
| [`fs`](fs.md)`.isDir(path)`                           | True iff `path` exists and is a directory.                                                                                          |
| [`fs`](fs.md)`.isFile(path)`                          | True iff `path` exists and is a regular file.                                                                                       |
| [`fs`](fs.md)`.list(path)`                            | Sorted entry names in `path`. Non-recursive; returns `list of string`.                                                              |
| [`fs`](fs.md)`.listBytes(path)` / `.walkBytes(path)` | `list` / `walk` with names as `bytes` (`list of bytes` / `list of fs.StatBytes`); `list` / `walk` throw `"fs"` on a name that is not UTF-8. |
| [`fs`](fs.md)`.mkdir(path)`                           | Create a single directory; errors if any parent is missing.                                                                         |
| [`fs`](fs.md)`.mkdirAll(path)`                        | Create `path` and every missing parent (like `mkdir -p`).                                                                           |
| [`fs`](fs.md)`.mkfifo(path[, mode])`                  | Create a named pipe (default `0600`); existing `path` errors. Unix only.                                                            |
| [`fs`](fs.md)`.next($w)`                              | Block for the next `fs.Event` (`path`, `kind`, `isDir`) from an `fs.Watcher`; errors when the watcher is closed.                    |
| [`fs`](fs.md)`.open(path, mode)`                      | Open `path` and return an `fs.File`. `mode`: `"read"`, `"write"`, `"append"`.                                                       |
| [`fs`](fs.md)`.readBytes(path)` / `.readBytes($f, n)` | Whole-file read (1 arg) or up to `n` bytes from handle (2 args). Partial + sticky-EOF on short handle reads.                        |
| [`fs`](fs.md)`.readChars($f, n)`                      | Up to `n` runes from handle, UTF-8 decoded. Partial + sticky-EOF on short reads.                                                    |
| [`fs`](fs.md)`.readLine($f)`                          | One line from handle, `\r\n` / `\n` stripped. Errors on EOF; check `fs.eof` first.                                                 |
| [`fs`](fs.md)`.readSecretBytes(path)` / `.readSecretString(path)` | Read a key / token file, refusing one others could read or replace (OpenSSH-style permission check); over 1 MiB is `"limit"`. |
| [`fs`](fs.md)`.readString(path)`                      | Whole file as UTF-8; invalid UTF-8 is a positioned runtime error.                                                                   |
| [`fs`](fs.md)`.realpath(path)`                        | Absolute, symlink-resolved canonical path (resolve `os.ARGS[0]` to find files beside the real script). Missing / unresolvable errors. |
| [`fs`](fs.md)`.readlink(path)`                        | A symlink's target, verbatim (not resolved; use `fs.realpath` to resolve). Non-symlink / missing errors.                            |
| [`fs`](fs.md)`.symlink(target, linkPath)`             | Create a symlink at `linkPath` pointing to `target` (like `ln -s target linkPath`). Existing `linkPath` errors.                      |
| [`fs`](fs.md)`.remove(path)`                          | Delete one file or empty directory. Non-empty dir errors.                                                                           |
| [`fs`](fs.md)`.removeAll(path)`                       | Recursive delete; a separate verb so the risky call is visible.                                                                     |
| [`fs`](fs.md)`.rename(old, new)`                      | Same-filesystem rename; cross-fs is a boundary error.                                                                               |
| [`fs`](fs.md)`.stat(path)`                            | Returns `fs.Stat` (`path`, `size`, `isDir`, `mtimeNanos`, `mode`). Missing path errors.                                             |
| [`fs`](fs.md)`.sync($f)`                              | Flush a write/append handle's data to the storage device (fsync); handle stays open. The "safe to remove the stick" step.          |
| [`fs`](fs.md)`.syncDir(path)`                        | fsync a directory, so a file created, renamed or removed in it survives a crash. |
| [`fs`](fs.md)`.seek($f, offset)` / `.tell($f)`        | Move a handle to `offset` bytes from the start / current position in bytes. |
| [`fs`](fs.md)`.walk(path)`                            | Depth-first, sorted, includes `path`. Returns `list of fs.Stat`. Skips symlinks below the root; unreadable subdirectories are not descended.          |
| [`fs`](fs.md)`.watch(path[, fs.WatchOptions{intervalMs}])` | Watch a file / dir (recursive) for changes -> `fs.Watcher` (`intervalMs` 0 = ~300 ms, else >= 20); pull with `fs.next` / `fs.hasEvent`, stop with `fs.close`. |
| [`fs`](fs.md)`.writeBytes(path, content)` / `.writeBytes($f, b)` | Whole-file overwrite (path form) or write via handle (fs.File form).                                                      |
| [`fs`](fs.md)`.writeString(path, content)` / `.writeString($f, s)` | Whole-file overwrite (path form) or write via handle (fs.File form).                                                    |
| [`fs`](fs.md)`.writeNew(path, content)`               | Create `path` with `content`, failing (catchable) if it exists (`O_EXCL`). Atomic test-and-set for a file lock.                     |
| [`fs`](fs.md)`.makeTempFile([dir[, prefix[, suffix]]])` | Create a unique empty file (atomic, `0600`); returns its path. `dir=""` = system temp; parent must exist. |
| [`fs`](fs.md)`.makeTempDir([dir[, prefix]])`          | Create a unique directory (atomic, `0700`); returns its path. Only the leaf is created (not `mkdir -p`).                            |
| [`gpio`](gpio.md)`.open(path)` / `.close(chip)` / `.setup(chip, pin, direction)` | Open a gpiochip -> `gpio.Chip` / release its lines and close it / request line `pin` with `gpio.IN` / `gpio.OUT`. Linux only. |
| [`gpio`](gpio.md)`.read(chip, pin)` / `.write(chip, pin, value)` / `.release(chip, pin)` | Read a line (0/1) / drive an output line / free it. |
| [`hash`](hash.md)`.compute(algo, b)`                  | One-shot digest. `algo` is `"md5"`, `"sha1"` (both non-cryptographic), `"sha256"`, `"sha384"`, `"sha512"`, `"sha3-224/256/384/512"`, `"blake2b-256/384/512"` or `"blake2s-256"`. Returns raw bytes.                             |
| [`hash`](hash.md)`.hmac(algo, message, key)`          | Keyed-hash MAC (RFC 2104) over the same algorithms; raw bytes out. For JWT / TOTP / SigV4 / webhook signatures.                     |
| [`hash`](hash.md)`.equal(a, b)`                       | Constant-time equality of two `bytes` (for MAC / token / digest checks); `false` on a length or content difference.                |
| [`hash`](hash.md)`.discard($s)`                       | Drop a `hash.Stream` without computing its digest; releases its state. A no-op on a finalized or discarded stream. |
| [`heap`](heap.md)`.new(keyFn)`                        | An empty `heap.Heap`, a value like a list; `keyFn(x)` returns an `int` / `float` / `string` / `bool` key. |
| [`heap`](heap.md)`.new(keyFn, opts)`                   | `new` with `heap.Options{order}`: `""`/`"min"` smallest first, `"max"` largest first (any key kind). |
| [`heap`](heap.md)`.push(h, x)` / `.pop(h)`            | A new heap with a copy of `x` / without the top element (O(log n)); equal keys leave in push order. |
| [`heap`](heap.md)`.peek(h)` / `.size(h)`              | A copy of the element with the smallest key (largest with `"max"`) / the number of elements. |
| [`hash`](hash.md)`.finalize($s)`                      | Final digest as bytes; consumes the handle (later calls error).                                                                     |
| [`hash`](hash.md)`.stream(algo)`                      | Allocate a `hash.Stream` for `algo`; feed chunks via `hash.update` then close with `hash.finalize`.                                 |
| [`hash`](hash.md)`.update($s, $bytes)`                | Feed one chunk into a `hash.Stream` (mutates by side effect).                                                                       |
| [`httpd`](httpd.md)`.listen(addr[, opts])` | Start an HTTP server -> `httpd.Server`; `httpd.Options{maxBodyBytes, maxInFlight, respondTimeoutMs, bodyTimeoutMs, writeTimeoutMs, maxHeaderBytes, dirListing, followSymlinks, etag, certPem, keyPem, minVersion, keyExchange, maxStreams, maxQueued, maxConnections}` (`certPem` + `keyPem`: HTTPS; `minVersion` `"auto"`/`"1.2"`/`"1.3"`, `keyExchange` `"default"`/`"hybrid"`/`"classical"`; `etag`: content-hash ETags from `serveFile` / `serveDir`; `0` = default). |
| [`httpd`](httpd.md)`.setMaxBufferBudget(bytes)` | Move the process-wide memory-guard ceiling (default 4 GiB) `listen` enforces; raise it for a big-RAM host, lower it for a small one (floored at 10 MiB). |
| [`httpd`](httpd.md)`.setMaxBufferBudgetFromRAM(fraction)` | Opt-in, cgroup-aware: set the budget to `fraction` of the detected machine limit (min of host RAM and cgroup limit) -> the bytes set; errors if undeterminable. |
| [`httpd`](httpd.md)`.address($srv)` / `.shutdown($srv)`  | Bound address of a server / graceful drain (unblocks parked `accept`).                                                            |
| [`httpd`](httpd.md)`.maxInFlight($srv)`                 | The server's in-flight request limit (bound a serve loop's workers to it).                                                         |
| [`httpd`](httpd.md)`.accept($srv)`                    | Block for the next request -> `httpd.Request` (the pull loop); throws `"closed"` once the server is shut down. |
| [`httpd`](httpd.md)`.method($req)` / `.path($req)` / `.query($req, name)` / `.rawQuery($req)` / `.header($req, name)` / `.body($req)` / `.remoteAddr($req)` | Read the accepted request (`query` / `header` -> `""` if absent; `rawQuery` = the query string as sent, no `?`; `body` -> `bytes`). |
| [`httpd`](httpd.md)`.host($req)`                      | The host the client asked for: the request line's authority, else the `Host` header. |
| [`httpd`](httpd.md)`.requestValue($req, key)` / `.setRequestValue($req, key, value)` | Read / write a request-scoped note (`""` if unset); scratch space to memoize a value computed once per request, never sent to the client. |
| [`httpd`](httpd.md)`.setHeader($req, name, value)` / `.respond($req, status, body)` | Set a response header / send the response once (`body` is string or bytes). |
| [`httpd`](httpd.md)`.isOpen($req)` / `.timedOut($req)` | `bool`: the request still awaits its answer / the engine answered `503` itself after the respond timeout. |
| [`httpd`](httpd.md)`.etag($req, tag)`                 | Set the `ETag` and honour a conditional GET -> `bool` (`true` = a `304` was sent, stop; handles `If-None-Match` list / `*` / `W/`).  |
| [`httpd`](httpd.md)`.respondStream($req, status, headers)` | Send the head -> `httpd.Stream`, then `.write($s, data)` / `.flush($s)` / `.close($s)`; `.setWriteDeadline($s, ms)` / `.setIdleTimeout($s, ms)` bound it. `"closed"` once the client is gone. |
| [`httpd`](httpd.md)`.upgrade($req, status, headers)` | Send a `101` head and take the HTTP/1.1 connection over -> `net.Conn`. |
| [`httpd`](httpd.md)`.serveFile($req, path)` / `.serveDir($req, root)` | Answer with a file / the file under `root` for the request path (`..` cannot escape `root`).                    |
| [`i2c`](i2c.md)`.open(path, addr)`                   | Open an I2C bus and select 7-bit slave `addr` -> `i2c.Bus`. Linux only. |
| [`i2c`](i2c.md)`.read($bus, n)` / `.write($bus, data)` | Read `n` raw bytes / write raw bytes to the selected slave. |
| [`i2c`](i2c.md)`.readReg($bus, reg, n)` / `.writeReg($bus, reg, data)` | Register read (set pointer, read back) / register write. |
| [`i2c`](i2c.md)`.writeRead($bus, data, n)`           | Write `data`, then read exactly `n` bytes in one combined transfer (repeated START, no STOP). |
| [`i2c`](i2c.md)`.close($bus)`                        | Close the bus. |
| [`images`](images.md)`.decode(data[, o])` | Decode PNG / JPEG / GIF `bytes` -> `images.Image`; over 64 Mpx (8 Mpx on `jennifer-tiny`), or `images.DecodeOptions{maxPixels}`, raises `Error{kind:"limit"}` from the header alone. |
| [`images`](images.md)`.info(data)`                    | Format and size from the header without decoding -> `images.Info{format, width, height}`. |
| [`images`](images.md)`.encode(format, img[, o])` | Encode to `"png"` / `"jpeg"` (`EncodeOptions{quality}` 1..100, default 90) / `"gif"` -> `bytes`. |
| [`images`](images.md)`.create(w, h[, color])`         | A new image filled with `color` (default transparent). |
| [`images`](images.md)`.fromPixels(w, h, data)` / `.pixels(img)` | Build from / export raw RGBA `bytes`, 4 per pixel, row by row. |
| [`images`](images.md)`.width(img)` / `.height(img)`   | The size in pixels. |
| [`images`](images.md)`.pixel(img, x, y)`              | One pixel -> `images.Color{r, g, b, a}`. |
| [`images`](images.md)`.colorPixels(img)` / `.alphaPixels(img)`| Export the RGB bytes (3 per pixel, alpha left out) / the alpha byte of each pixel, row by row.|
| [`images`](images.md)`.rgb(r, g, b)` / `.hex(s)` / `images.Color{r, g, b, a}` | Build an `images.Color`; `hex` takes `"#rgb"` / `"#rrggbb"` / `"#rrggbbaa"`; a literal's omitted `a` is 0. |
| [`images`](images.md)`.crop(img, x, y, w, h)`         | A rectangle inside the image. |
| [`images`](images.md)`.resize(img, w, h[, o])` | Scale; `0` for one side keeps the aspect; `ResizeOptions{filter}` `"catmullrom"` (default) / `"bilinear"` / `"nearest"`. |
| [`images`](images.md)`.fit(img, maxW, maxH[, o])` | Shrink to fit the box, keeping the aspect; never enlarges. |
| [`images`](images.md)`.rotate(img, degrees)` / `.flip(img, direction)` | Turn by a multiple of 90 clockwise / mirror `"horizontal"` or `"vertical"`. |
| [`images`](images.md)`.grayscale(img)` / `.threshold(img, level)` / `.dither(img)` | Luminance / black-and-white at a level / black-and-white by Floyd-Steinberg. |
| [`images`](images.md)`.fill(img, x, y, w, h, color)` / `.draw(dst, src, x, y)` | Paint a rectangle / composite one image onto another, alpha-blended and clipped. |
| [`intl`](intl.md)`.formatNumber(locale, value, digits)` | An `int` / `float` / `decimal.Decimal` with exactly `digits` (0-20) fraction digits, half-even, in the locale's CLDR separators and grouping. |
| [`intl`](intl.md)`.load(lang, catalog)`               | Merge a `map of string to string` into the catalog for `lang`; the first language loaded is the default.                            |
| [`intl`](intl.md)`.setLocale(lang)` / `.locale()`     | Set / read the current locale (e.g. `"de-AT"`; `locale()` is `""` until set); `setLocale` needs a loaded catalog for the tag or its language.                                                       |
| [`intl`](intl.md)`.tr(key[, params])`                 | Translate `key` (fallback: locale -> base language -> default -> the key); `params` (a `map`) fills `%name%` placeholders (`%%` escapes a literal `%`). |
| [`io`](io.md)`.capture(f)`                            | Call `f` and return what it wrote to stdout.                                                                                        |
| [`io`](io.md)`.eof()`                                 | True if and only if the next `io.readLine()` would error. Pair with `while (not io.eof()) {...}`.                                   |
| [`io`](io.md)`.readBytes(n)` / `.readChars(n)`         | Up to `n` bytes / runes from stdin (fewer at end of input).                                                                         |
| [`io`](io.md)`.printf(format, args...)`               | Format-string write to stdout. Verbs: `%d %f %s %t %v %a %%`; per-verb `\|key=value` modifiers (`pad`, `prec`, `base`, `null=*`, ...). |
| [`io`](io.md)`.eprintf(format, args...)`              | Like `printf`, but writes to **stderr** (diagnostics / logs that must not mix into stdout).                                        |
| [`io`](io.md)`.readLine()`                            | Read one line from stdin (trailing newline stripped). Errors at EOF; check `io.eof()` first.                                        |
| [`io`](io.md)`.readLine(prompt)`                      | Same as `io.readLine()` but writes `prompt` to stdout first.                                                                        |
| [`io`](io.md)`.readLines()`                           | Slurp all remaining stdin lines into a `list of string` (newlines stripped, LF/CRLF, OS-independent). Use the `readLine` loop for large streams. |
| [`io`](io.md)`.sprintf(format, args...)`              | Like `printf`, but returns the string. Same verbs and `\|key=value` modifiers.                                                      |
| `len(v)` *(language built-in)*                        | Structural length: rune count (string), element count (list), entry count (map), byte count (bytes).                                |
| [`json`](json.md)`.decode(s)`                         | Parse JSON text into an opaque `json.Value` handle (walk it with the accessors below).                                             |
| [`json`](json.md)`.decode(s, opts)`                   | `decode` under lower caps: `json.DecodeOptions{maxDepth, maxNodes}` (`0` keeps a default).                                         |
| [`json`](json.md)`.encode(v)`                         | Compact JSON string for an encodable value (struct/map -> object, `bytes` -> base64, `json.Value` round-trips; task / non-string keys error). |
| [`json`](json.md)`.encodePretty(v)`                   | Like `encode`, 2-space indented.                                                                                                    |
| [`json`](json.md)`.encode(v, opts)`                   | `encode` with a `json.EncodeOptions{indent, sortKeys, rawHtml, canonical}`; `canonical` is RFC 8785 (for signing / hashing).          |
| [`json`](json.md)`.mergePatch(target, patch)`         | RFC 7386 merge patch: patch objects merge, a `null` member removes, anything else replaces. Returns a new `json.Value`.             |
| [`json`](json.md)`.typeOf(v[, ptr])`                  | JSON type at an optional JSON Pointer: `null` `bool` `int` `float` `string` `list` `map`, or `missing`.                               |
| [`json`](json.md)`.get(v[, ptr])`                     | Sub-node at a JSON Pointer, as a `json.Value` (walk stays opaque; no pointer = the node itself).                                    |
| [`json`](json.md)`.has(v, ptr)`                       | Whether the JSON Pointer resolves to an existing node.                                                                              |
| [`json`](json.md)`.keys(v[, ptr])`                    | `list of string` keys of the addressed map, in document order.                                                                      |
| [`json`](json.md)`.length(v[, ptr])`                  | Element count of a list / entry count of a map at the pointer.                                                                      |
| [`json`](json.md)`.asInt(v[, ptr])` / `asFloat` / `asString` / `asBool` | Extract the addressed leaf as a typed value (strict; `asFloat` promotes an integral number).                    |
| [`json`](json.md)`.asFloats(v[, ptr])` / `asInts` / `asStrings`         | Read a whole list as `list of float` / `int` / `string` in one call, each element as the single reader does.    |
| [`json`](json.md)`.asDecimal(v[, ptr])`              | A number node as a `decimal.Decimal`. |
| [`json`](json.md)`.isNull(v[, ptr])`                  | Whether the addressed node is JSON `null`.                                                                                          |
| [`json`](json.md)`.map()` / `.list()`                 | A fresh empty JSON map / list `json.Value`: the explicit start of a document (writes never auto-vivify).                          |
| [`json`](json.md)`.map(m)` / `.list(xs)`              | A JSON map / list `json.Value` built from a Jennifer map / list in one step (linear; `json.Value` elements shared). |
| [`json`](json.md)`.set(v, ptr, val)`                  | Non-mutating: upsert a map key or replace an in-range list index; returns a new `json.Value`. Strict (no missing intermediates).   |
| [`json`](json.md)`.insert(v, ptr, val)`               | Insert into a list before index `ptr` (or `-` = at end); returns a new handle.                                                     |
| [`json`](json.md)`.append(v, ptr, val)`               | Push onto the list addressed by `ptr` (sugar for insert at `/.../-`).                                                              |
| [`json`](json.md)`.remove(v, ptr)`                    | Drop the map key or list element at `ptr`; returns a new handle.                                                                    |
| [`json`](json.md)`.move(v, from, to)`                 | Relocate the subtree at `from` to `to` (read, remove, then `set`).                                                                  |
| [`kv`](kv.md)`.open()`                                | A fresh in-memory `kv.Store` (reset each run).                                                                                      |
| [`kv`](kv.md)`.openFile(path)`                        | A `kv.Store` persisted to `path` (survives across runs; flush per mutation).                                                        |
| [`kv`](kv.md)`.set(store, key, value, ttl)`           | Store `value`, expiring in `ttl` seconds (`0` = never).                                                                            |
| [`kv`](kv.md)`.add(store, key, value, ttl)`           | Store only if absent; whether it stored (`bool`).                                                                                   |
| [`kv`](kv.md)`.get(store, key)`                       | The value, or `""` when absent / expired.                                                                                          |
| [`kv`](kv.md)`.has(store, key)`                       | Whether the key is present and unexpired (`bool`).                                                                                  |
| [`kv`](kv.md)`.keys(store[, prefix])`                 | The unexpired keys, sorted, optionally only those with `prefix` (`list of string`).                                                 |
| [`kv`](kv.md)`.delete(store, key)`                    | Remove the key; whether it existed (`bool`).                                                                                        |
| [`kv`](kv.md)`.touch(store, key, ttl)`                | Re-arm the expiry; whether it existed (`bool`).                                                                                     |
| [`kv`](kv.md)`.incr(store, key, delta)` | Add signed `delta`; the new value (an absent key starts at 0 and is created, without TTL). |
| [`kv`](kv.md)`.setValue(store, key, value, ttl)` / `.getValue(store, key)` | Store / read an opaque library value (`json.Value`, ...), shared not copied; in-memory stores only; `getValue` errors when absent. |
| [`kv`](kv.md)`.update(store, keys, fn)` | Read and write several keys in one step under the store's lock (one flush on `openFile`); `fn(cur)` returns a `kv.Update{set, delete, ttl}`; the keys' values after. |
| [`kv`](kv.md)`.close(store)` | Close this handle (a second close does nothing; other use: `"closed"`). |
| [`linalg`](linalg.md)`.dot(a, b)` / `.distance(a, b)` | Dot product / Euclidean distance of vectors (`list of float`) -> `float`. Length-checked.                                          |
| [`linalg`](linalg.md)`.cross(a, b)` / `.normalize(v)` | 3-D cross product of length-3 vectors / the unit vector `v / norm(v)` (zero vector errors) -> `list of float`.                      |
| [`linalg`](linalg.md)`.norm(x)`                       | L2 norm of a vector, or the Frobenius norm of a matrix -> `float` (polymorphic).                                                    |
| [`linalg`](linalg.md)`.scale(x, s)` / `.add(a, b)` / `.sub(a, b)` | Scalar multiply / element-wise sum / difference of a vector **or** a matrix (same shape).                              |
| [`linalg`](linalg.md)`.matmul(a, b)`                  | General product: matrix*matrix -> matrix; matrix*vector or vector*matrix -> vector; vector*vector errors (use `dot`).               |
| [`linalg`](linalg.md)`.transpose(m)` / `.trace(m)`    | Transpose of a `list of list of float` / trace (diagonal sum, square) -> `float`.                                                   |
| [`linalg`](linalg.md)`.determinant(m)`                | Determinant of a square matrix -> `float` (singular is `0`).                                                                        |
| [`linalg`](linalg.md)`.inverse(m)` / `.solve(a, b)`   | Matrix inverse / solve `a x = b`; a singular matrix is a catchable error.                                                            |
| [`linalg`](linalg.md)`.identity(n)` / `.zeros(r, c)` / `.shape(m)` | The `n x n` identity / an `r x c` zero matrix / `[rows, cols]` of a matrix (`list of int`).                            |
| [`lists`](lists.md)`.all(xs, fn)`                     | True if the `func` `fn(x)` is true for every element (true for empty). Short-circuits.                                              |
| [`lists`](lists.md)`.any(xs, fn)`                     | True if the `func` `fn(x)` is true for any element. Short-circuits.                                                                 |
| [`lists`](lists.md)`.concat(a, b)`                    | New list with `a`'s elements followed by `b`'s.                                                                                     |
| [`lists`](lists.md)`.contains(xs, item)`              | True if `item` appears in `xs` (haystack, needle).                                                                                  |
| [`lists`](lists.md)`.indexOf(xs, item)`               | Index of the first element equal to `item`, or `-1` (haystack, needle).                                                             |
| [`lists`](lists.md)`.filter(xs, fn)`                  | New list of the elements where the `func` `fn(x)` returns true.                                                                     |
| [`lists`](lists.md)`.find(xs, fn)`                    | First element where the `func` `fn(x)` is true; errors (catchable) if none.                                                          |
| [`lists`](lists.md)`.first(xs)`                       | Element at index 0. Empty input errors.                                                                                             |
| [`lists`](lists.md)`.last(xs)`                        | Element at the last index. Empty input errors.                                                                                      |
| [`lists`](lists.md)`.map(xs, fn)`                     | New list of `fn(x)` for each element (`fn` a `func`); result type checked at the binding.                                            |
| [`lists`](lists.md)`.mismatch(a, b [, from])`         | First index at/after `from` (default `0`) where the two lists differ (value, or only one has an element); `-1` if none. One native scan for "what changed". |
| [`lists`](lists.md)`.push(xs, item)`                  | New list with `item` appended.                                                                                                      |
| [`lists`](lists.md)`.range(start, end, step)`         | Half-open list of ints stepping by `step`; `end` excluded; `step` must match direction (`a..b` for step 1).                        |
| [`lists`](lists.md)`.reduce(xs, fn, init)`            | Fold left with the `func` `fn(acc, x)`, starting from `init`.                                                                        |
| [`lists`](lists.md)`.replicate(xs, n)`                | New list of `n` copies of `xs` concatenated (`replicate([false], $n)`); elements are deep copies.                                       |
| [`lists`](lists.md)`.reverse(xs)`                     | New list with elements reversed.                                                                                                    |
| [`lists`](lists.md)`.shuffle(xs)`                     | Fisher-Yates; respects `math.randSeed`. Non-mutating.                                                                               |
| [`lists`](lists.md)`.sort(xs)`                        | New ascending-sorted list. Numeric / string / bool elements; mixed errors.                                                          |
| [`lists`](lists.md)`.sortBy(xs, keyFn)`               | New list sorted ascending by the key the `func` `keyFn(x)` returns (a comparable scalar).                                            |
| [`lists`](lists.md)`.unique(xs)`                      | New list without repeats (`==`); the first occurrence stays in place. O(n) for scalars.                                            |
| [`lists`](lists.md)`.sortWith(xs, cmp)`               | New list sorted stably by the `func` `cmp(a, b)` -> `int` (< 0: `a` first, > 0: `b` first, 0: equal). For orders on several keys. |
| [`maps`](maps.md)`.delete(m, key)`                    | New map without `key`. Missing key errors (strict at boundaries).                                                                   |
| [`maps`](maps.md)`.has(m, key)`                       | True if map `m` contains `key`. The non-erroring companion to `$m[key]`.                                                            |
| [`maps`](maps.md)`.intersect(a, b)`                   | New map of `a`'s entries whose key is also in `b` (set intersection on `map of K to bool`).                                       |
| [`maps`](maps.md)`.keys(m)`                           | List of keys in insertion order.                                                                                                    |
| [`maps`](maps.md)`.merge(a, b)`                       | New map; `b`'s entries layered on top of `a`.                                                                                       |
| [`maps`](maps.md)`.values(m)`                         | List of values in insertion order.                                                                                                  |
| [`maps`](maps.md)`.without(m, keys)`                  | New map without every key in the list `keys` (one copy). Missing key errors.                                                        |
| [`meta`](meta.md)`.hasCapability(name)`               | Whether the build includes capability `name` (`"net"` / `"exec"` / `"sql"`; another name throws); the `# pragma-jennifer-capability:` set (`bool`).      |
| [`meta`](meta.md)`.call(name, args...)`               | Invoke a top-level function by runtime name (arity + types checked); errors / `exit` propagate.                                      |
| [`meta`](meta.md)`.defined(name)`                     | Whether a top-level function `name` exists (`bool`).                                                                                 |
| [`meta`](meta.md)`.callMain(name, args...)` / `.definedMain(name)` | Like `call` / `defined` but against the **entry program's** functions (a module reaching its host's handlers).             |
| [`ml`](ml.md)`.linearRegression(X, y)` / `.ridge(X, y, alpha)` | Fit OLS / L2-ridge regression -> ml.Model (regressor). |
| [`ml`](ml.md)`.kNN(X, y, k)` / `.naiveBayes(X, y)` | Fit a k-NN / Gaussian naive-Bayes classifier -> ml.Model. |
| [`ml`](ml.md)`.logisticRegression(X, y[, ml.LogisticOptions{learningRate, epochs}])` | Fit a binary (0/1) logistic classifier (gradient descent) -> ml.Model. |
| [`ml`](ml.md)`.decisionTree(X, y[, ml.TreeOptions{maxDepth}])` / `.randomForest(X, y[, ml.ForestOptions{nTrees, maxDepth}])` | Fit a CART tree / bagged forest classifier -> ml.Model. |
| [`ml`](ml.md)`.kMeans(X, k[, ml.KMeansOptions{maxIter}])` | Fit k-means clustering (k-means++ seed) -> ml.Model. Uses `math.randSeed`. |
| [`ml`](ml.md)`.pca(X, nComponents)` | Fit PCA (covariance eigendecomposition) -> ml.Model (transform). |
| [`ml`](ml.md)`.standardScaler(X)` / `.minMaxScaler(X)` | Fit a z-score / [0,1] feature scaler -> ml.Model (transform). |
| [`ml`](ml.md)`.predict(model, X)` | Predicted labels (int, classifier/cluster) or values (float, regressor) per row. |
| [`ml`](ml.md)`.transform(model, X)` / `.predictProba(model, X)` | Transform features (scaler/PCA) / positive-class probability (logistic). |
| [`ml`](ml.md)`.trainTestSplit(X, y, testFraction)` | Shuffle + split -> ml.Split{trainX,trainY,testX,testY}. Uses `math.randSeed`. |
| [`ml`](ml.md)`.kFold(nSamples, k)` | `k` contiguous CV folds -> list of ml.Fold{trainIdx, testIdx}. |
| [`ml`](ml.md)`.accuracy(yTrue, yPred)` | Fraction of exact matches. |
| [`ml`](ml.md)`.precision/recall/f1(yTrue, yPred [, positive])` | Binary classification metrics for the positive label (default 1). |
| [`ml`](ml.md)`.confusionMatrix(yTrue, yPred)` | ml.Confusion{labels, matrix} (rows=true, cols=predicted). |
| [`ml`](ml.md)`.rocAuc(yTrue, scores)` | Binary ROC-AUC from 0/1 labels and predicted scores (tie-aware). |
| [`ml`](ml.md)`.rmse/mae/r2(yTrue, yPred)` | Regression error metrics (r2 = coefficient of determination). |
| [`ml`](ml.md)`.lasso(X, y, alpha)` | Fit L1-regularized regression (coordinate descent; sparse coefficients) -> ml.Model. |
| [`ml`](ml.md)`.kNNRegressor(X, y, k)` / `.decisionTreeRegressor(X, y[, ml.TreeOptions{maxDepth}])` | Regression variants of k-NN / CART (predict a continuous value). |
| [`ml`](ml.md)`.randomForestRegressor(X, y[, ml.ForestOptions{nTrees, maxDepth}])` | Bagged regression trees -> ml.Model (regressor). |
| [`ml`](ml.md)`.coefficients(model)` / `.intercept(model)` | Read a linear/logistic model's learned weights / bias. |
| [`ml`](ml.md)`.centroids(model)` / `.components(model)` / `.explainedVariance(model)` | k-means centres / PCA axes / PCA per-component variance ratios. |
| [`ml`](ml.md)`.featureImportances(model)` | Gini feature importances of a tree / forest (sum to 1). |
| [`ml`](ml.md)`.polynomialFeatures(X, degree)` | Expand X to all monomials up to `degree` (+ bias); stateless. Degree in [1,8]. |
| [`ml`](ml.md)`.mse(yTrue, yPred)` / `.logLoss(yTrue, probas)` | Mean-squared error / binary cross-entropy. |
| [`msgpack`](msgpack.md)`.decode(b)` / `.encode(v)` | MessagePack `bytes` to an opaque `msgpack.Value` / a value in its smallest formats, map order kept. |
| [`msgpack`](msgpack.md)`.decode(b, o)` | `decode` under lower caps (`msgpack.DecodeOptions{maxDepth, maxNodes}`; `0` = default). The timestamp extension as datetime; other extension types, a uint 64 above int64, duplicate keys are kind `"msgpack"` (`msgpack.MsgpackError{kind, message, offset}`). |
| [`msgpack`](msgpack.md)`.typeOf/get/has/keys/length/asInt/asFloat/asString/asBool/asDecimal/isNull(v[, ptr])` | The shared document surface of [`json`](json.md), by JSON Pointer; `typeOf` adds `bytes` and `datetime`. |
| [`msgpack`](msgpack.md)`.asFloats/asInts/asStrings(v[, ptr])` | Read a whole list in one call. |
| [`msgpack`](msgpack.md)`.asBytes(v[, ptr])` / `.asDatetime(v[, ptr])` / `.isDatetime(v[, ptr])` | A binary string as `bytes` / a datetime as `time.Time` / whether the node is one. |
| [`msgpack`](msgpack.md)`.keyKinds(v[, ptr])` | `"int"` / `"string"` per member of a map (an integer key is addressed by its decimal pointer token, `"/-1"`). |
| [`msgpack`](msgpack.md)`.setIntKey(v, ptr, key, val)` | Upsert an integer-keyed member of the map at `ptr`; returns a new `msgpack.Value`. |
| [`msgpack`](msgpack.md)`.map([m])` / `.list([xs])` / `.set` / `.insert` / `.append` / `.remove` / `.move` | Build and edit as in `json`; a map's `int` keys stay integers, `bytes` stay binary. |
| [`net`](net.md)`.abort($conn)`                        | Close a TCP connection with a reset (RST) instead of an orderly close; for tests and fakes.                                         |
| [`net`](net.md)`.closeWrite($conn)` | End the sending direction (the peer reads the end of the stream) and keep reading. |
| [`net`](net.md)`.accept($listener)`                   | Block until a client connects to `$listener`; return the new `net.Conn`.                                                            |
| [`net`](net.md)`.address($h)`                         | Polymorphic. Conn -> peer address; Listener / UDPSocket -> local bound address.                                                     |
| [`net`](net.md)`.close($h)`                           | Polymorphic. Closes a `net.Conn`, `net.Listener`, or `net.UDPSocket`.                                                               |
| [`net`](net.md)`.connect(address)` | TCP client: dial `"host:port"` (or a `"unix:path"` socket) and return a `net.Conn`, within the default 30 s. |
| [`net`](net.md)`.connect(address, net.ConnectOptions)` | Connect with options: `timeoutMs` (0 = 30 s, `math.MAX_INT` = none), `tls`, `tlsOptions`, `serverName` (the name TLS verifies; the dialled host by default). |
| [`net`](net.md)`.startTLS($conn, net.ConnectOptions?)` | Upgrade an open plaintext `net.Conn` to TLS in place (STARTTLS) within the options' `timeoutMs` (30 s by default) and with their `tlsOptions`; host reused from connect; same handle. `net.TLSOptions` for caCert / skipVerify / minVersion / keyExchange. |
| [`net`](net.md)`.fdOf($h)` | Duplicate the descriptor behind an `fs.File`, `net.Conn`, `net.Listener` or `net.UDPSocket` as a `net.Fd`; the handle stays open. |
| [`net`](net.md)`.fdToFile($fd, mode)` | Adopt a `net.Fd` as an `fs.File` (`"read"`, `"write"`, `"append"`). |
| [`net`](net.md)`.fdToConn($fd)` | Adopt a connected stream socket's `net.Fd` as a `net.Conn`. |
| [`net`](net.md)`.fdToListener($fd)` | Adopt a listening socket's `net.Fd` as a `net.Listener`. |
| [`net`](net.md)`.inheritedFd(n)` | Socket activation: descriptor `3 + n` as a `net.Fd`, checked against `LISTEN_PID` / `LISTEN_FDS`. |
| [`net`](net.md)`.listen(address)`                     | Bind TCP `"host:port"` (use `":0"` for ephemeral) or a `"unix:path"` socket (`0660`). Returns a `net.Listener`.                     |
| [`net`](net.md)`.listenUDP(address)`                  | Bind a UDP socket, or a `"unixgram:path"` one (`"unixgram:"`: unbound). Returns a `net.UDPSocket`; usable as both client and server. |
| [`net`](net.md)`.lookup(host)` | DNS: resolve `host` to a `list of string` IPs, within the default 30 s. |
| [`net`](net.md)`.lookup(host, net.LookupOptions)` | `lookup` within the options' `timeoutMs`; with `dnsServers`, ask those DNS servers only (no hosts file, no search list). |
| [`net`](net.md)`.peerCred($conn)` | `net.Cred{pid, uid, gid}` of a `unix:` connection's peer (`SO_PEERCRED`); Linux only. |
| [`net`](net.md)`.readAll($conn[, o])` | Read to EOF, returning the whole stream as one `bytes` in a single Go loop (whole-body / object download). Capped at 256 MiB by default; `ReadOptions{maxBytes}` sets the cap, `math.MAX_INT` removes it; past the cap, kind `"limit"`. |
| [`net`](net.md)`.readBytes($conn, n)`                 | Read up to `n` bytes; blocks for at least one byte. Empty `bytes` once the peer closed (sticky EOF).                                |
| [`net`](net.md)`.readN($conn, n)` | Read **exactly** `n` bytes for a length-prefixed frame; a close before `n` bytes is a catchable error, not a truncated return. |
| [`net`](net.md)`.readWithFds($conn, n)` | Read up to `n` bytes of a `unix:` connection with the descriptors that came with them: `net.FdRead{data, fds}`. |
| [`net`](net.md)`.recvFrom($sock, n)`                  | Block for one UDP datagram, up to `n` bytes. Returns `net.Datagram{data, peer, truncated}` (`truncated`: it was longer than `n`). |
| [`net`](net.md)`.reverseLookup(ip)`                   | Reverse DNS: IP address to a `list of string` of hostnames.                                                                         |
| [`net`](net.md)`.reverseLookup(ip, net.LookupOptions)` | `reverseLookup` within the options' `timeoutMs`. |
| [`net`](net.md)`.sendTo($sock, peer, bytes)`          | Send one UDP datagram to `peer` (`"host:port"`).                                                                                    |
| [`net`](net.md)`.setBroadcast($sock, on)`             | Enable/disable `SO_BROADCAST` so a `sendTo` may target a broadcast address. Off by default; Linux/Unix only.                         |
| [`net`](net.md)`.bindToDevice($sock, iface)`          | Pin a UDP socket's egress/ingress to one interface via `SO_BINDTODEVICE` (`""` clears). The multi-homed-host fix a wildcard bind can't give. Linux-only; unprivileged on 5.7+ for an unbound socket, else `CAP_NET_RAW`. |
| [`net`](net.md)`.setIdleTimeout($conn, ms)` | Fail a read after `ms` without a byte, re-armed per underlying read (`0` clears); a steady transfer is never cut. With a read deadline, the first to pass fires. |
| [`net`](net.md)`.setReadDeadline($conn, ms)`          | Arm a read deadline `ms` ms out (`0` clears). The poll-with-timeout primitive: a read past it throws `kind: "timeout"`; writes stay usable. |
| [`net`](net.md)`.setWriteDeadline($conn, ms)`         | Arm a write deadline `ms` ms out (`0` clears). Bounds a slow send; reads untouched.                                                  |
| [`net`](net.md)`.writeBytes($conn, bytes)`            | Blocking write of every byte to a `net.Conn`.                                                                                       |
| [`net`](net.md)`.writeWithFds($conn, bytes, fds)` | Send bytes plus up to 253 `net.Fd` descriptors in one message over a `unix:` connection. |
| [`plugin`](plugin.md)`.load(path)` | Load a `.j` module from a path computed at run time (resolved like an `import` in the calling file), run it once, return a `plugin.Module{name, path}`; a later load returns the cached module. |
| [`plugin`](plugin.md)`.function(m, name)` | An exported function as a `func` value that runs in its module; call it at once with `plugin.function($m, name)(args)`. |
| [`plugin`](plugin.md)`.constant(m, name)` / `.has(m, name)` / `.exports(m)` | Read an exported constant / whether `name` is exported / every exported name, sorted. |
| [`protobuf`](protobuf.md)`.decode(b)` / `.encode(fields)` | One message level to a `list of protobuf.Field{number, wire, value, data}` in wire order / back to `bytes`. |
| [`protobuf`](protobuf.md)`.decode(b, o)` | `decode` under a lower field budget (`protobuf.DecodeOptions{maxFields}`; `0` = default). |
| [`protobuf`](protobuf.md)`.find(fields, n)` / `.first(fields, n)` | Every occurrence of field `n` / the first one (`"runtime"` error if none). |
| [`protobuf`](protobuf.md)`.asSint/asUint64/asBool/asFloat/asDouble/asString(f)` | Typed reading of a `Field`: zigzag or sfixed, unsigned (refuses >= 2^63), 0/1, float32, float64, UTF-8. |
| [`protobuf`](protobuf.md)`.asPacked(kind, f)` | A packed repeated scalar (`"int32"`, `"sint64"`, `"double"`, `"bool"`, ...) as a list; the unpacked form reads as one element. |
| [`protobuf`](protobuf.md)`.varintField/sintField/fixed32Field/fixed64Field(n, v)` | Build an int `Field`: as is, zigzag, 32-bit fixed, 64-bit fixed. |
| [`protobuf`](protobuf.md)`.floatField/doubleField/boolField/stringField/bytesField(n, x)` | Build a float32, float64, bool, UTF-8 string or bytes `Field`. |
| [`protobuf`](protobuf.md)`.messageField(n, fields)` / `.packedField(kind, n, values)` | Build a nested-message `Field` / a packed repeated scalar `Field`. |
| [`protobuf`](protobuf.md)`.varintBytes(v)` / `.readVarint(b, off)` | A varint as `bytes` / read one: `protobuf.VarintRead{value, next}`. |
| [`protobuf`](protobuf.md)`.delimited(m)` / `.readDelimited(b, off)` | Prefix a message with its varint length / read one: `protobuf.DelimitedRead{data, next}`. |
| [`regex`](regex.md)`.escape(s)`                       | Escape RE2 metacharacters so `s` matches literally when used as a pattern.                                                          |
| [`regex`](regex.md)`.find(pattern, s)`                | First match as `regex.Match`; sentinel with `start=-1` if no match.                                                                 |
| [`regex`](regex.md)`.findAll(pattern, s)`             | Every non-overlapping match; returns `list of regex.Match`.                                                                         |
| [`regex`](regex.md)`.matches(pattern, s)`             | True iff `pattern` matches somewhere in `s`.                                                                                        |
| [`regex`](regex.md)`.replace(pattern, s, replacement)` | Replace every match. `$1`, `${name}` expand to captured groups; `$$` is a literal `$`.                                             |
| [`regex`](regex.md)`.split(pattern, s)`               | Split `s` at every match; returns `list of string`.                                                                                 |
| [`serial`](serial.md)`.open(path, serial.Options?)` | Open a serial port in raw mode (9600 8N1 by default, or the `serial.Options`) -> `serial.Port`. Linux only. |
| [`serial`](serial.md)`.read($port, n)` / `.write($port, data)` | Read up to `n` bytes (blocks for >=1; a parity error: kind `"serial"`) / write all bytes (-> null). |
| [`serial`](serial.md)`.flush($port)` / `.close($port)` | Discard buffered I/O / close the port. |
| [`serial`](serial.md)`.setReadDeadline($port, ms)` / `.setWriteDeadline($port, ms)` | Arm (or with 0 clear) a read / write deadline; past it the call throws kind `"timeout"`. |
| [`spi`](spi.md)`.open(path[, spi.Options{mode, speedHz, bitsPerWord}])` | Open an SPI device -> `spi.Device` (defaults mode 0, 500 kHz, 8 bits). Linux only. |
| [`spi`](spi.md)`.transfer($dev, data)` / `.close($dev)` | Full-duplex exchange (out and in together) / close the device. |
| [`sql`](sql.md)`.open(driver, dsn[, sql.Options{allowInsecure, queryTimeoutMs, maxOpen, maxIdle, maxLifetimeMs, maxIdleTimeMs, caCert, certPem, keyPem}])` / `.stats($c)` / `.close($c)` | Open a MySQL / Postgres connection -> sql.Connection (a pool, 20 connections at most by default) / its `PoolStats` / close it. Verified TLS to another host; a weaker DSN mode needs `allowInsecure`. Default binary only. |
| [`sql`](sql.md)`.query(target, sql, params...)` / `.exec(target, sql, params...)` | Query -> sql.Rows / statement -> sql.Result{affected, lastId}. target = Connection or Tx; params bind through placeholders. |
| [`sql`](sql.md)`.next($rows)` / `.columns($rows)` / `.closeRows($rows)` | Advance the cursor (false at end) / column names / close early. |
| [`sql`](sql.md)`.asInt` / `.asFloat` / `.asString` / `.asBool` / `.asBytes($rows, col)` / `.isNull($rows, col)` | Read the current row's column (name or index), typed; a NULL column is an error (check isNull). |
| [`sql`](sql.md)`.begin($c)` / `.commit($tx)` / `.rollback($tx)` | Transaction: begin -> sql.Tx (a query/exec target), then commit / rollback. |
| [`sql`](sql.md)`.prepare($c, sql)` / `.queryStmt($s, ...)` / `.execStmt($s, ...)` / `.closeStmt($s)` | Prepared-statement lifecycle. |
| [`math`](math.md)`.abs(x)`                            | Absolute value of `x` (int→int, float→float).                                                                                       |
| [`math`](math.md)`.acos(x)` | Arccosine (radians); errors outside [-1, 1]. |
| [`math`](math.md)`.acosh(x)` | Inverse hyperbolic cosine; errors for x < 1. |
| [`math`](math.md)`.asin(x)` | Arcsine (radians); errors outside [-1, 1]. |
| [`math`](math.md)`.asinh(x)` | Inverse hyperbolic sine. |
| [`math`](math.md)`.atan(x)` | Arctangent (radians). |
| [`math`](math.md)`.atan2(y, x)` | Two-argument arctangent, quadrant-aware (radians). |
| [`math`](math.md)`.atanh(x)` | Inverse hyperbolic tangent; errors outside (-1, 1). |
| [`math`](math.md)`.beta(a, b)` | Beta function B(a,b)=gamma(a)gamma(b)/gamma(a+b); a, b > 0. |
| [`math`](math.md)`.cbrt(x)` | Real cube root (handles negatives). |
| [`math`](math.md)`.ceil(x)` | Smallest int >= `x`. Accepts int (identity) or float. |
| [`math`](math.md)`.comb(n, k)` | Binomial coefficient nCr (exact int); k>n is 0; errors on overflow. |
| [`math`](math.md)`.cos(x)` | Cosine (radians). |
| [`math`](math.md)`.cosh(x)` | Hyperbolic cosine; errors on overflow. |
| [`math`](math.md)`.erf(x)` | Error function. |
| [`math`](math.md)`.erfc(x)` | Complementary error function (1 - erf). |
| [`math`](math.md)`.exp(x)` | e^x; errors on overflow. |
| [`math`](math.md)`.expm1(x)` | e^x - 1, accurate for small x. |
| [`math`](math.md)`.factorial(n)` | n! (exact int); errors on negative n or overflow (n > 20). |
| [`math`](math.md)`.floor(x)` | Largest int <= `x`. Accepts int (identity) or float. |
| [`math`](math.md)`.gamma(x)` | Gamma function; errors at the poles (0, negative ints) and on overflow. |
| [`math`](math.md)`.gcd(a, b)` | Greatest common divisor (non-negative; gcd(0,0)=0). |
| [`math`](math.md)`.hypot(x, y)` | sqrt(x^2 + y^2) without intermediate overflow. |
| [`math`](math.md)`.lbeta(a, b)` | Natural log of the beta function, ln B(a,b); a, b > 0. |
| [`math`](math.md)`.lcm(a, b)` | Least common multiple (lcm(x,0)=0); errors on overflow. |
| [`math`](math.md)`.lgamma(x)` | ln\|gamma(x)\|; errors at the poles. |
| [`math`](math.md)`.ln(x)` | Natural logarithm; errors for x <= 0. |
| [`math`](math.md)`.log(x, base)` | Logarithm of x to an arbitrary base; errors for non-positive x/base or base 1. |
| [`math`](math.md)`.log10(x)` | Base-10 logarithm; errors for x <= 0. |
| [`math`](math.md)`.log1p(x)` | ln(1 + x), accurate for small x; errors for x <= -1. |
| [`math`](math.md)`.log2(x)` | Base-2 logarithm; errors for x <= 0. |
| [`math`](math.md)`.max(a, b)` | Larger of two numbers; mixed int/float promotes to float. |
| [`math`](math.md)`.min(a, b)` | Smaller of two numbers; mixed int/float promotes to float. |
| [`math`](math.md)`.perm(n, k)` | k-permutations of n (nPr, exact int); k>n is 0; errors on overflow. |
| [`math`](math.md)`.pow(x, y)` | `x` raised to `y`; always float. Errors on NaN/Inf-producing inputs. |
| [`math`](math.md)`.rand()` | Float in `[0, 1)` from the shared seedable (non-crypto) source. |
| [`math`](math.md)`.randInt(lo, hi)` | Int in `[lo, hi]` inclusive; errors if `lo > hi`. |
| [`math`](math.md)`.randSeed(n)` | Reseed the shared source for reproducible runs (also drives `lists.shuffle`; `uuid` / `password` use `crypto` instead). |
| [`math`](math.md)`.regBetaI(x, a, b)` | Regularized incomplete beta I_x(a,b) in [0,1] (CDF engine for beta / t / F / binomial); 0<=x<=1, a,b>0. |
| [`math`](math.md)`.regGammaP(a, x)` | Regularized lower incomplete gamma P(a,x) in [0,1] (gamma / chi-square CDF); a>0, x>=0. |
| [`math`](math.md)`.regGammaQ(a, x)` | Regularized upper incomplete gamma Q(a,x) = 1 - P(a,x). |
| [`math`](math.md)`.round(x)` | Round to nearest int (half away from zero). |
| [`math`](math.md)`.sign(x)` | -1 / 0 / 1 with the sign of x, preserving its type (int -> int, float -> float). |
| [`math`](math.md)`.sin(x)` | Sine (radians). |
| [`math`](math.md)`.sinh(x)` | Hyperbolic sine; errors on overflow. |
| [`math`](math.md)`.sqrt(x)` | Square root; always float. Errors on negative input. |
| [`math`](math.md)`.tan(x)` | Tangent (radians). |
| [`math`](math.md)`.tanh(x)` | Hyperbolic tangent. |
| [`math`](math.md)`.trunc(x)` | Round toward zero -> int; int argument is the identity. |
| [`os`](os.md)`.getEnv(name)`                          | Read environment variable `name`. Unset → empty string, no error. Non-UTF-8 value throws `"os"`.                                                                   |
| [`os`](os.md)`.getEnvBytes(name)` | The raw value as `bytes` (unset → empty). |
| [`os`](os.md)`.argsBytes()` | `os.ARGS` as `list of bytes`. |
| [`os`](os.md)`.setEnv(name, value)`                   | Set environment variable `name` for this process (and children it spawns). Invalid name errors.                                     |
| [`os`](os.md)`.unsetEnv(name)`                        | Remove environment variable `name` (not the same as setting it to `""`); no-op when unset.                                         |
| [`os`](os.md)`.hasEnv(name)`                          | Whether `name` is set, even to `""` (`bool`).                                                                                       |
| [`os`](os.md)`.listEnv(prefix?)` | The set variables' names, sorted, optionally only those starting with `prefix` (`list of string`). |
| [`os`](os.md)`.isTerminal(stream)`                    | Is `stream` (`"stdout"`/`"stderr"`/`"stdin"`) an interactive terminal? Pipe/file -> false.                                         |
| [`os`](os.md)`.cwd()`                                 | Absolute path of the current working directory.                                                                                     |
| [`os`](os.md)`.homeDir()`                             | Current user's home directory (`$HOME` / `%USERPROFILE%`).                                                                          |
| [`os`](os.md)`.tempDir()`                             | Temp-file directory (`$TMPDIR`/`/tmp`; `%TMP%` on Windows). Never errors.                                                          |
| [`os`](os.md)`.catchSignal(name)` / `.gotSignal(name)` | Opt into trapping a Unix signal (`"int"`/`"term"`/`"hup"`/`"usr2"`) / poll-and-clear whether it arrived. Cooperative; `"usr1"` reserved for `kill -USR1` diagnostics. |
| [`os`](os.md)`.kill(p)`                               | Send SIGTERM to spawned process `$p`.                                                                                               |
| [`os`](os.md)`.signal(p, name)`                       | Send `"term"` / `"kill"` / `"int"` / `"hup"` / `"quit"` / `"usr1"` / `"usr2"` to `$p` (its process group when spawned with `group: true`). |
| [`os`](os.md)`.poll(p)`                               | True if spawned process `$p` has exited (a following `os.wait` returns immediately).                                                |
| [`os`](os.md)`.release(p)`                            | Drop a finished process handle from the registry (frees captured output); errors if `$p` still runs.                                |
| [`os`](os.md)`.run(argv)`                             | Blocking: run `argv` to completion, return `os.Result{exitCode, stdout, stderr}`.                                                   |
| [`os`](os.md)`.runBytes(argv)`                        | Like `run`, returns `os.BytesResult{exitCode, stdout, stderr as bytes, truncated}` for binary output.                               |
| [`os`](os.md)`.spawn(argv[, os.SpawnOptions{stdout, stderr, stdio}])` | Non-blocking: start `argv`, return an `os.Process`; each stream `"capture"`, `"inherit"`, `"discard"` or a path; `stdio: "conn"` makes stdin and stdout `$p.conn`. |
| [`os`](os.md)`.wait(p)`                               | Block until spawned process `$p` exits; return `os.Result`. Idempotent.                                                             |
| [`os`](os.md)`.waitTimeout(p, ms)` / `.waitBytesTimeout(p, ms)` | `wait` / `waitBytes` waiting at most `ms`; else `"timeout"`, the child keeps running; `0` polls. |
| [`os`](os.md)`.waitBytes(p)`                          | Like `wait`, returns `os.BytesResult`. Either form may read the same handle.                                                        |
| [`path`](path.md)`.base(p)`                           | Last element of `p`. `""` -> `"."`, `"/"` -> `"/"`. OS-aware; not a filename sanitizer.                                             |
| [`path`](path.md)`.dir(p)`                            | All but the last element of `p`, cleaned. `"c.txt"` -> `"."`.                                                                       |
| [`path`](path.md)`.ext(p)`                            | File extension incl. the leading dot (`".txt"`), or `""`.                                                                           |
| [`path`](path.md)`.stem(p)`                           | Base name of `p` without its extension.                                                                                             |
| [`path`](path.md)`.join(a, b, ...)`                   | Join >= 1 elements with the separator and clean; empty elements dropped. Portable alternative to hardcoding `"/"`.                  |
| [`path`](path.md)`.clean(p)`                          | Shortest path equivalent to `p` (collapses `.`, `..`, repeated separators). `""` -> `"."`.                                          |
| [`path`](path.md)`.isAbs(p)`                          | Whether `p` is absolute (`bool`).                                                                                                   |
| [`path`](path.md)`.split(p)`                          | `[dir, file]` where `dir` keeps its trailing separator, so `dir + file == p`.                                                       |
| [`stats`](stats.md)`.mean(xs)` / `.median(xs)`        | Arithmetic mean / median of a `list of int`\|`float` -> `float`. Empty errors.                                                       |
| [`stats`](stats.md)`.variance(xs)` / `.stddev(xs)`    | Population variance / standard deviation -> `float`.                                                                                |
| [`stats`](stats.md)`.sampleVariance(xs)` / `.sampleStddev(xs)` | Sample (Bessel `n-1`) variance / stddev -> `float`. Needs >= 2 elements.                                                   |
| [`stats`](stats.md)`.mad(xs)`                         | Median absolute deviation (robust spread) -> `float`.                                                                              |
| [`stats`](stats.md)`.skewness(xs)` / `.kurtosis(xs)`  | Shape: population skewness / excess kurtosis (normal -> 0) -> `float`. Non-constant, >= 2.                                          |
| [`stats`](stats.md)`.percentile(xs, p)`               | The `p`-th percentile (`p` in `[0,100]`, linear interpolation) -> `float`.                                                          |
| [`stats`](stats.md)`.quartiles(xs)` / `.iqr(xs)`      | `[Q1,Q2,Q3]` (`list of float`) / interquartile range `p75-p25` (`float`).                                                          |
| [`stats`](stats.md)`.min(xs)` / `.max(xs)` / `.range(xs)` | Smallest / largest element / spread `max-min`; all preserve int/float kind. Empty errors.                                       |
| [`stats`](stats.md)`.sum(xs)`                         | Sum: `int` for an all-int list (overflow-checked), `float` otherwise; `sum([])` is `0`.                                            |
| [`stats`](stats.md)`.geometricMean(xs)` / `.harmonicMean(xs)` | Geometric / harmonic mean -> `float`. Every element must be `> 0`.                                                          |
| [`stats`](stats.md)`.weightedMean(xs, ws)`            | Weighted mean `sum(x*w)/sum(w)` -> `float`. Equal length; weights not summing to 0.                                                |
| [`stats`](stats.md)`.zscore(xs)`                      | Each element standardized `(x-mean)/stddev` -> `list of float`. Constant list errors.                                              |
| [`stats`](stats.md)`.mode(xs)` (elem) / `.modes(xs)` (list) | Most frequent element / every tied modal value; both preserve kind.                                                          |
| [`stats`](stats.md)`.correlation(xs, ys)` / `.covariance(xs, ys)` | Pearson correlation (`[-1,1]`) / population covariance of two equal-length lists -> `float`.                            |
| [`stats`](stats.md)`.sampleCovariance(xs, ys)`        | Sample (`n-1`) covariance -> `float`. Needs >= 2 elements.                                                                         |
| [`stats`](stats.md)`.describe(xs)`                    | One-call `stats.Summary{count, min, q1, median, mean, q3, max, stddev}`.                                                           |
| [`stats`](stats.md)`.normalPdf/normalCdf/normalQuantile(p,mean,sd)` | Normal density / CDF / inverse-CDF; `sd>0`, quantile `p` in (0,1). |
| [`stats`](stats.md)`.normalSample(mean, sd)` | One Normal(mean, sd) draw (uses `math.randSeed`). |
| [`stats`](stats.md)`.tCdf(x, df)` / `.tQuantile(p, df)` / `.tPdf(x, df)` | Student's t CDF / inverse / density; `df>0`. |
| [`stats`](stats.md)`.chiSquareCdf(x, df)` / `.chiSquareQuantile(p, df)` | Chi-square CDF / inverse; `x>=0`, `df>0`. |
| [`stats`](stats.md)`.fCdf(x, df1, df2)` / `.fQuantile(p, df1, df2)` | F CDF / inverse; `x>=0`, dfs `>0`. |
| [`stats`](stats.md)`.binomialPmf(k, n, p)` / `.binomialCdf(k, n, p)` | Binomial mass / CDF; `k`,`n` ints, `0<=p<=1`. |
| [`stats`](stats.md)`.poissonPmf(k, lambda)` / `.poissonCdf(k, lambda)` | Poisson mass / CDF; `k` int, `lambda>0`. |
| [`stats`](stats.md)`.linearRegression(xs, ys)` | Simple OLS -> `stats.Regression{slope, intercept, r, r2, stdErr, pValue, n}`. |
| [`stats`](stats.md)`.confidenceInterval(data, level)` | t-based CI for the mean -> `stats.Interval{lower, upper}`; `level` in (0,1). |
| [`stats`](stats.md)`.proportionCi(method, successes, n, level)` | Binomial-proportion CI; method `"wald"`/`"wilson"`/`"clopper-pearson"` -> `stats.Interval`. |
| [`stats`](stats.md)`.tTest(data, mu)` / `.tTest2(a, b)` | One-sample / two-sample (Welch) t-test -> `stats.Test{statistic, df1, df2, pValue}`. |
| [`stats`](stats.md)`.chiSquareTest(observed, expected)` | Chi-square goodness of fit -> `stats.Test`; expected counts `>0`. |
| [`stats`](stats.md)`.fTest(a, b)` / `.anova(groups)` | Two-sided F-test of variances / one-way ANOVA -> `stats.Test`. |
| [`stats`](stats.md)`.histogram(data, binEdges)` | Bin counts as NumPy `histogram`: `k+1` ascending edges -> `k` counts (`list of int`), bins `[e_i, e_i+1)`, the last closed; values outside are dropped. |
| [`term`](term.md)`.makeRaw(stream)` / `.restore(state)` | Enter / leave raw mode (unbuffered, no-echo) on a terminal (`"stdin"`); `makeRaw` returns a single-use `term.State`. Non-terminal errors. |
| [`term`](term.md)`.size(stream)`                      | The terminal's `term.Size{rows, cols}` (query `"stdout"`). **Errors** (catchable) off a terminal or when no window size is set; fall back. |
| [`term`](term.md)`.readByte()` | Next raw byte from stdin (`0`-`255`); throws `"closed"` at end of input. Bytes, not decoded keys. Refused in the REPL. |
| [`term`](term.md)`.readByteTimeout(ms)` | As `readByte`, but throws `"timeout"` when no byte arrives within `ms` (`0` polls). Tells a lone Escape from an escape sequence. Refused in the REPL. |
| [`testing`](testing.md)`.assertContains(hay, needle)` | Throw `Error{kind:"assertion"}` unless hay contains needle: substring / list element / map key.                                     |
| [`testing`](testing.md)`.assertEqual(actual, expected)` | Throw unless deeply equal (lists / maps / structs compare by value).                                                              |
| [`testing`](testing.md)`.assertFalse(cond)`           | Throw unless `cond` (a bool) is false.                                                                                              |
| [`testing`](testing.md)`.assertNotEqual(actual, expected)` | Throw unless not deeply equal.                                                                                                 |
| [`testing`](testing.md)`.assertThrows(name, kind)`    | Throw unless the named zero-arg function throws an `Error` of that `kind`.                                                            |
| [`testing`](testing.md)`.assertThrowsArgs(name, args, kind)` | As `assertThrows`, binding the list `args` to the function's parameters (no per-case wrapper function).                          |
| [`testing`](testing.md)`.assertTrue(cond)`            | Throw unless `cond` (a bool) is true.                                                                                              |
| [`testing`](testing.md)`.report(format, results)`     | Render results to `"text"`, `"tap"`, or `"junit"` (returns string).                                                                 |
| [`testing`](testing.md)`.reset()`                     | Clear the process-wide result accumulator.                                                                                          |
| [`testing`](testing.md)`.results()`                   | Snapshot of the accumulator as `list of testing.Result`.                                                                            |
| [`testing`](testing.md)`.run(name)`                   | Invoke a zero-arg user function by name; catch every failure mode into a `testing.Result`.                                            |
| [`testing`](testing.md)`.runArgs(name, args)`         | Like `run`, binding the `args` list to the function's parameters (arity + type checked).                                             |
| [`strings`](strings.md)`.chars(s)`                    | Split `s` into a `list of string`, one entry per Unicode code point.                                                                |
| [`strings`](strings.md)`.contains(s, sub)`            | True if `s` contains the substring `sub`.                                                                                           |
| [`strings`](strings.md)`.count(s, sub)`               | Number of non-overlapping occurrences of a non-empty `sub` in `s`.                                                                  |
| [`strings`](strings.md)`.endsWith(s, suffix)`         | True if `s` ends with `suffix`.                                                                                                     |
| [`strings`](strings.md)`.fold(s)`                     | Remove common Latin diacritics for a sort / search key (`Österreich` -> `Osterreich`); case preserved. Not full Unicode collation. |
| [`strings`](strings.md)`.graphemes(s)`                | Split `s` into extended grapheme clusters (UAX #29): the characters a reader sees. |
| [`strings`](strings.md)`.normalize(form, s)` / `.isNormalized(form, s)` | Unicode normalization (`"nfc"`, `"nfd"`, `"nfkc"`, `"nfkd"`); `nfc` makes `é` and `e` + U+0301 one string. |
| [`strings`](strings.md)`.indexOf(s, sub [, from])`    | Rune index of first `sub` in `s` at/after `from` (default `0`), or `-1`.                                                            |
| [`strings`](strings.md)`.lastIndexOf(s, sub)`         | Rune index of the last `sub` in `s`, or `-1` if absent.                                                                             |
| [`strings`](strings.md)`.join(parts[, sep])`          | Concatenate `list of string` `parts` with `sep` (default `""`) between them. Inverse of `strings.split`.                         |
| [`strings`](strings.md)`.lower(s)`                    | Lowercase `s` (Unicode-aware).                                                                                                      |
| [`strings`](strings.md)`.replicate(s, n)`             | `n` non-negative copies of `s` concatenated.                                                                                        |
| [`strings`](strings.md)`.replace(s, old, new)`        | Replace **all** occurrences of `old` in `s` with `new`.                                                                             |
| [`strings`](strings.md)`.split(s, sep)`               | Split `s` on non-empty `sep`; returns `list of string`.                                                                             |
| [`strings`](strings.md)`.startsWith(s, prefix)`       | True if `s` starts with `prefix`.                                                                                                   |
| [`strings`](strings.md)`.trim(s)`                     | Strip leading and trailing Unicode whitespace.                                                                                      |
| [`strings`](strings.md)`.trimLeft(s)`                 | Strip leading whitespace.                                                                                                           |
| [`strings`](strings.md)`.trimRight(s)`                | Strip trailing whitespace.                                                                                                          |
| [`strings`](strings.md)`.trimPrefix(s, prefix)` / `.trimSuffix(s, suffix)` | `s` without the exact affix, removed once; `s` unchanged when it does not carry it.                       |
| [`strings`](strings.md)`.trimSet(s, cutset)` / `.trimLeftSet` / `.trimRightSet` | Strip leading and/or trailing runes that occur in `cutset` (`trimRightSet("1.500", "0")` -> `1.5`).   |
| [`strings`](strings.md)`.upper(s)`                    | Uppercase `s` (Unicode-aware).                                                                                                      |
| [`task`](task.md)`.allocatedBytes()`                  | Bytes the calling task's allocation budget has counted (0 without one).                                                              |
| [`task`](task.md)`.cancel($t)`                        | Request cooperative cancellation of `$t`; the body stops at its next loop checkpoint. Non-blocking.                                 |
| [`task`](task.md)`.cancelled()`                       | Non-raising poll: true if the current spawn body has been cancelled (false on main).                                                |
| [`task`](task.md)`.discard($t)`                       | Mark a `task of T` fire-and-forget; suppresses exit-time loud-fail. Returns null.                                                   |
| [`task`](task.md)`.setAllocBudget(bytes)`             | Opt-in: count what the calling task (and tasks it spawns) allocates; past `bytes` throws `"limit"`. `math.MAX_INT` lifts.            |
| [`task`](task.md)`.poll($t)`                          | True if `$t` has finished (non-blocking).                                                                                           |
| [`task`](task.md)`.wait($t)`                          | Block until `$t` finishes; return its value or re-raise its error.                                                                  |
| [`task`](task.md)`.waitAll($ts)`                      | Block for all tasks in `$ts`; results in list order; re-raises the first error if any.                                              |
| [`task`](task.md)`.waitAllTimeout($ts, ms)` | Like `waitAll`, but throws `Error{kind: "timeout"}` if not all finish within `ms`; the tasks keep running. |
| [`task`](task.md)`.waitAny($ts)`                      | Block until any task in `$ts` is done; return its index.                                                                            |
| [`task`](task.md)`.waitAnyTimeout($ts, ms)`           | Like `waitAny`, but throws a catchable `Error{kind: "timeout"}` if none finishes within `ms`.                                       |
| [`task`](task.md)`.waitTimeout($t, ms)`               | Like `wait`, but throws a catchable `Error{kind: "timeout"}` if `$t` doesn't finish within `ms`.                                    |
| [`time`](time.md)`.add($t, $d)`                       | `time.Time` shifted by duration `$d`.                                                                                               |
| [`time`](time.md)`.addDays($t, n[, zone])` / `addMonths` / `addYears` | Calendar steps at the same wall clock; a day the month lacks becomes its last day. |
| [`time`](time.md)`.after($a, $b)`                     | True if `$a` is strictly later than `$b`.                                                                                           |
| [`time`](time.md)`.before($a, $b)`                    | True if `$a` is strictly earlier than `$b`.                                                                                         |
| [`time`](time.md)`.date(y, m, d[, zone])` / `.dateTime(y, m, d, h, mi, s[, zone])` | A `time.Time` from numbers, at UTC or in a zone; an impossible date is kind `"time"`. |
| [`time`](time.md)`.daysInMonth(y, m)` / `.isLeapYear(y)` | Days in a month, 28 to 31 / whether the year has a 29 February. |
| [`time`](time.md)`.day($t)`                           | Day of month, 1-31.                                                                                                                 |
| [`time`](time.md)`.equal($a, $b)`                     | True if `$a` and `$b` are the same UTC instant.                                                                                     |
| [`time`](time.md)`.format($t, layout)`                | Strftime-style format. Codes: `%Y %m %d %H %I %p %M %S %z %a %A %b %B %j %u %V %G %%`; numeric ones take `\|pad=N` (`%d\|pad=0` unpadded). |
| [`time`](time.md)`.fromHours(n)`                      | `time.Duration` of `n` hours.                                                                                                       |
| [`time`](time.md)`.fromIso(s)`                        | Parse RFC 3339; accepts `Z` or `+HH:MM`; optional fractional seconds.                                                               |
| [`time`](time.md)`.fromIsoWeek(y, week, weekday[, zone])` | Midnight of an ISO 8601 week date. |
| [`time`](time.md)`.fromMilliseconds(n)`               | `time.Duration` of `n` milliseconds.                                                                                                |
| [`time`](time.md)`.fromMinutes(n)`                    | `time.Duration` of `n` minutes.                                                                                                     |
| [`time`](time.md)`.fromSeconds(n)`                    | `time.Duration` of `n` seconds.                                                                                                     |
| [`time`](time.md)`.fromUnix(seconds)`                 | `time.Time` at the given Unix second.                                                                                               |
| [`time`](time.md)`.fromUnixMilliseconds(ms)`          | `time.Time` at the given Unix millisecond.                                                                                          |
| [`time`](time.md)`.fromUnixNanos(ns)`                 | `time.Time` at the given Unix nanosecond.                                                                                           |
| [`time`](time.md)`.hour($t)`                          | Hour 0-23.                                                                                                                          |
| [`time`](time.md)`.hours($d)`                         | Span as whole hours (int).                                                                                                          |
| [`time`](time.md)`.inZone($t, $z)`                    | Re-render `$t` in `$z`'s wall-clock; UTC instant is preserved. `$z` is a `time.Zone` or an IANA name (`"Europe/Vienna"`, daylight saving at that instant). |
| [`time`](time.md)`.hasZone(name)`                     | Whether `name` is an IANA zone `inZone` / `parseIn` accept.                                                   |
| [`time`](time.md)`.iso($t)`                           | RFC 3339 string: `Z` for UTC, `+HH:MM` otherwise; fractional seconds when non-zero.                                                 |
| [`time`](time.md)`.isoWeek($t)`                       | ISO 8601 week, 1 to 53; `isoWeekYear($t)` is the year it belongs to.                                                                |
| [`time`](time.md)`.local()`                           | Host's current `time.Zone` (name + offset).                                                                                         |
| [`time`](time.md)`.milliseconds($d)`                  | Span as whole milliseconds (int).                                                                                                   |
| [`time`](time.md)`.minute($t)`                        | Minute 0-59.                                                                                                                        |
| [`time`](time.md)`.minutes($d)`                       | Span as whole minutes (int).                                                                                                        |
| [`time`](time.md)`.month($t)`                         | Calendar month, January = 1.                                                                                                        |
| [`time`](time.md)`.nanosecond($t)`                    | Fractional second, 0-999_999_999.                                                                                                   |
| [`time`](time.md)`.now()`                             | Current instant in the host's local zone (`time.Time`).                                                                             |
| [`time`](time.md)`.parse(s, layout)`                  | Strict strftime-style parse. Same code set as format (`%j %u %V %G` are format-only).                                                 |
| [`time`](time.md)`.parseIn(s, layout, name)`         | `parse` of wall-clock text in an IANA zone; a daylight-saving gap takes the offset before it, an overlap the earlier instant. No `%z`. |
| [`time`](time.md)`.second($t)`                        | Second 0-59.                                                                                                                        |
| [`time`](time.md)`.seconds($d)`                       | Span as whole seconds (int).                                                                                                        |
| [`time`](time.md)`.sleep($d)` | Block the running task for `$d`. Zero returns at once; negative throws `"runtime"`. Returns null. |
| [`time`](time.md)`.startOf($t, unit[, zone])` | Start of the `"day"`, ISO `"week"`, `"month"` or `"year"`. |
| [`time`](time.md)`.sub($a, $b)`                       | Signed `time.Duration` between two `time.Time` values.                                                                              |
| [`time`](time.md)`.unix($t)`                          | Unix-second instant of `$t` (int).                                                                                                  |
| [`time`](time.md)`.unixMilliseconds($t)`              | Unix-millisecond instant of `$t` (int).                                                                                             |
| [`time`](time.md)`.unixNanos($t)`                     | Unix-nanosecond instant of `$t` (int).                                                                                              |
| [`time`](time.md)`.utc()`                             | Current instant in UTC (`time.Time`).                                                                                               |
| [`time`](time.md)`.weekday($t)`                       | ISO 8601 weekday: Monday = 1 ... Sunday = 7.                                                                                        |
| [`time`](time.md)`.year($t)`                          | Calendar year (int).                                                                                                                |
| [`time`](time.md)`.yearDay($t)`                       | Day of the year, 1-366.                                                                                                             |
| [`time`](time.md)`.zone(offset, name)`                | Build a `time.Zone` from an integer offset (seconds east of UTC) and a display name.                                                |
| [`toml`](toml.md)`.decode(s)`                         | Parse TOML text into an opaque `toml.Value` handle (walk it with the accessors below).                                             |
| [`toml`](toml.md)`.decode(s, o)` | `decode` under lower caps (`toml.DecodeOptions{maxDepth, maxNodes}`; `0` = default). |
| [`toml`](toml.md)`.encode(v)` / `.encodePretty(v)`    | TOML string for a `toml.Value` (or native map / list / scalar); `encodePretty` blank-lines sections. Null value / non-table root errors. |
| [`toml`](toml.md)`.typeOf(v[, ptr])`                  | Node type at an optional JSON Pointer: `null` `bool` `int` `float` `string` `list` `map` `datetime`, or `missing`.                    |
| [`toml`](toml.md)`.get(v[, ptr])`                     | Sub-node at a JSON Pointer, as a `toml.Value` (walk stays opaque; no pointer = the node itself).                                    |
| [`toml`](toml.md)`.has(v, ptr)`                       | Whether the JSON Pointer resolves to an existing node.                                                                              |
| [`toml`](toml.md)`.keys(v[, ptr])` / `.length(v[, ptr])` | `list of string` table keys in document order / element count of a list or table.                                               |
| [`toml`](toml.md)`.asInt(v[, ptr])` / `asFloat` / `asString` / `asBool` | Extract the addressed leaf as a typed value (strict; `asFloat` promotes an int).                                 |
| [`toml`](toml.md)`.asFloats(v[, ptr])` / `asInts` / `asStrings`         | Read a whole list as `list of float` / `int` / `string` in one call, each element as the single reader does.     |
| [`toml`](toml.md)`.asDecimal(v[, ptr])`              | A number node as a `decimal.Decimal`. |
| [`toml`](toml.md)`.asDatetime(v[, ptr])` / `.isDatetime(v[, ptr])` / `.asLocal(v[, ptr])` | An offset date-time as a `time.Time` (needs `use time;`) / whether the node is one / a local date-time, date or time as `toml.Local{year, month, day, hour, minute, second, nanosecond}`. |
| [`toml`](toml.md)`.map()` / `.list()`                 | A fresh empty table / array `toml.Value`: the explicit start of a document (writes never auto-vivify).                            |
| [`toml`](toml.md)`.map(m)` / `.list(xs)`              | A table / array `toml.Value` built from a Jennifer map / list in one step (linear; `toml.Value` elements shared). |
| [`toml`](toml.md)`.set(v, ptr, val)` / `.insert` / `.append` / `.remove` / `.move` | Non-mutating edits by JSON Pointer; each returns a new `toml.Value` (strict / no missing intermediates). |
| [`uuid`](uuid.md)`.v4()`                               | A new random (version 4) UUID.                                                                                                      |
| [`uuid`](uuid.md)`.v7()`                               | A new time-ordered (version 7) UUID.                                                                                                |
| [`uuid`](uuid.md)`.isValid(s)`                        | Whether `s` is a well-formed UUID string.                                                                                           |
| [`uuid`](uuid.md)`.parse(s)`                          | The 16 `bytes` of a UUID string; errors on malformed input.                                                                         |
| [`uuid`](uuid.md)`.version(s)`                        | Version digit (4, 7, ...; 0 for NIL); errors on malformed input.                                                                     |
| [`xml`](xml.md)`.decode(s[, o])` | Parse XML into an opaque `xml.Value` (root element); errors with line / column on malformed or not namespace-well-formed input. `xml.DecodeOptions{maxDepth, maxNodes, namespaces}` lowers the caps; `namespaces` (prefix -> URI) seeds bindings for a fragment. |
| [`xml`](xml.md)`.encode(v)` / `.encodePretty(v)`      | Serialize an `xml.Value` (compact / 2-space indented).                                                                              |
| [`xml`](xml.md)`.typeOf(node)`                        | `"element"` or `"text"`.                                                                                                            |
| [`xml`](xml.md)`.tag(node)`                           | The element's tag name as written (with prefix).                                                                                    |
| [`xml`](xml.md)`.localName(node)` / `.namespace(node)` | The tag without its prefix / the element's namespace URI (`""` for none).                                                          |
| [`xml`](xml.md)`.lookupPrefix(node, prefix)`          | The namespace URI bound to `prefix` at the element; errors when unbound.                                                           |
| [`xml`](xml.md)`.attrNS(node, uri, local)`            | The attribute named (uri, local), whatever its prefix; errors if absent. `xml.hasAttrNS(node, uri, local)` tests presence.         |
| [`xml`](xml.md)`.text(node)`                          | The element's concatenated direct character data (or a text node's string).                                                        |
| [`xml`](xml.md)`.attr(node, name)`                    | An attribute value; errors if absent. `xml.hasAttr(node, name)` tests presence.                                                     |
| [`xml`](xml.md)`.attrs(node)`                         | The attribute names (`list of string`, document order).                                                                            |
| [`xml`](xml.md)`.children(node)`                      | The element children (`list of xml.Value`; text excluded).                                                                         |
| [`xml`](xml.md)`.get(node, path[, ns])`               | First element matching an XPath-style path (`name`/`name[k]`/`*`/`*:local`, `/`-separated); errors if none. `ns` (prefix -> URI) makes `p:name` match by namespace. |
| [`xml`](xml.md)`.findAll(node, path[, ns])`           | Every element matching the path (`list of xml.Value`). `xml.has(node, path[, ns])` -> bool.                                        |
| [`xml`](xml.md)`.element(name)`                       | A fresh empty element `xml.Value` (namespace-unaware: name as written).                                                            |
| [`xml`](xml.md)`.elementNS(uri, qname)`               | A fresh empty element in namespace `uri`; `encode` declares the prefix where needed.                                              |
| [`xml`](xml.md)`.setAttr(node, name, value)`          | The element with the attribute added/updated (fresh handle).                                                                        |
| [`xml`](xml.md)`.setAttrNS(node, uri, qname, value)`  | The element with the namespaced attribute added/updated (fresh handle).                                                            |
| [`xml`](xml.md)`.setText(node, s)`                    | The element with its children replaced by one text node (fresh handle).                                                            |
| [`xml`](xml.md)`.append(parent, child)`               | The parent element with `child` appended (fresh handle).                                                                            |
| [`xml`](xml.md)`.reader(src[, o])` / `.close(r)` | Open a streaming `xml.Reader` over a string or bytes document (`o`: `xml.DecodeOptions`, lower caps, root namespaces) / release it early (optional; the garbage collector frees it). |
| [`xml`](xml.md)`.next(r)`                             | The next `xml.Event{kind, tag, text, depth, node}`: `"start"` / `"text"` / `"end"`, then `"eof"`.                                  |
| [`xml`](xml.md)`.nextElement(r, step[, ns])`          | The next element matching one path step (`name`/`*:local`/`*`), read whole: kind `"element"`, `node` its sub-tree; or `"eof"`.     |
| [`yaml`](yaml.md)`.decode(s)` / `.decodeAll(s)`       | Parse one YAML document (multi-doc errors) / every document of a `---` stream (`list of yaml.Value`), into opaque handles.          |
| [`yaml`](yaml.md)`.decode(s, o)` | `decode` under lower caps (`yaml.DecodeOptions{maxDepth, maxNodes}`; `0` = default). |
| [`yaml`](yaml.md)`.encode(v)` / `.encodePretty(v)`    | YAML string for a `yaml.Value` (or native map / list / scalar): flow (compact) vs block (readable) style.                           |
| [`yaml`](yaml.md)`.typeOf(v[, ptr])`                  | Node type at an optional JSON Pointer: `null` `bool` `int` `float` `string` `bytes` `list` `map` `datetime`, or `missing`.             |
| [`yaml`](yaml.md)`.get(v[, ptr])`                     | Sub-node at a JSON Pointer, as a `yaml.Value` (walk stays opaque; no pointer = the node itself).                                    |
| [`yaml`](yaml.md)`.has(v, ptr)`                       | Whether the JSON Pointer resolves to an existing node.                                                                              |
| [`yaml`](yaml.md)`.keys(v[, ptr])` / `.length(v[, ptr])` | `list of string` map keys in document order / element count of a list or map.                                                    |
| [`yaml`](yaml.md)`.asInt(v[, ptr])` / `asFloat` / `asString` / `asBool` / `isNull` | Extract the addressed leaf as a typed value (strict; `asFloat` promotes an int) / test for null.                    |
| [`yaml`](yaml.md)`.asFloats(v[, ptr])` / `asInts` / `asStrings`                    | Read a whole list as `list of float` / `int` / `string` in one call, each element as the single reader does.        |
| [`yaml`](yaml.md)`.asDecimal(v[, ptr])`              | A number node as a `decimal.Decimal`. |
| [`yaml`](yaml.md)`.asDatetime(v[, ptr])` / `.isDatetime(v[, ptr])` | A timestamp node as a `time.Time` (needs `use time;`) / whether the node is a timestamp.                            |
| [`yaml`](yaml.md)`.asBytes(v[, ptr])` | A `!!binary` node as `bytes`. |
| [`yaml`](yaml.md)`.map()` / `.list()`                 | A fresh empty mapping / sequence `yaml.Value`: the explicit start of a document (writes never auto-vivify).                        |
| [`yaml`](yaml.md)`.map(m)` / `.list(xs)`              | A mapping / sequence `yaml.Value` built from a Jennifer map / list in one step (linear; `yaml.Value` elements shared). |
| [`yaml`](yaml.md)`.set(v, ptr, val)` / `.insert` / `.append` / `.remove` / `.move` | Non-mutating edits by JSON Pointer; each returns a new `yaml.Value` (strict / no missing intermediates). |

## Constants

| Name                                       | Type           | Value                                                                                            |
| ------------------------------------------ | -------------- | ------------------------------------------------------------------------------------------------ |
| [`gpio`](gpio.md)`.IN` / `.OUT`            | `string`       | Line directions for `gpio.setup`: `"in"` / `"out"`. |
| [`math`](math.md)`.E`                      | `float`        | Euler's number, 2.718281828459045.                                                               |
| [`math`](math.md)`.MAX_INT` | `int` | The largest int, 9223372036854775807; an option's "none". |
| [`math`](math.md)`.MIN_INT` | `int` | The smallest int, -9223372036854775808. |
| [`math`](math.md)`.PI`                     | `float`        | π, 3.141592653589793.                                                                            |
| [`math`](math.md)`.TAU`                    | `float`        | τ = 2π, the full-turn constant, 6.283185307179586. |
| [`meta`](meta.md)`.BUILD`                  | `string`       | Which Go toolchain compiled the interpreter: `"go"` / `"tinygo"`.                                |
| [`meta`](meta.md)`.VERSION`                | `string`       | The interpreter's build version (e.g. `"0.28.0"`).                                               |
| [`meta`](meta.md)`.SYSMODDIR`              | `string`       | Resolved system module directory (`--sysmoddir` > `JENNIFER_SYSMODDIR` > build default).         |
| [`meta`](meta.md)`.CAPABILITIES`           | `list of string` | Host capabilities this build has, sorted: `["exec", "net", "sql"]` (standard) / `[]` (tiny).            |
| [`os`](os.md)`.ARCH`                       | `string`       | CPU architecture: `"amd64"`, `"arm64"`, `"wasm"`, ...                                            |
| [`os`](os.md)`.ARGS`                       | list of string | Argv. Index 0 is the script path, the rest are user args. Reading it throws `"os"` if an argument is not UTF-8 (`os.argsBytes()` for raw). |
| [`os`](os.md)`.DIRSEP`                     | `string`       | Path-component separator: `"/"` Unix, `"\\"` Windows.                                            |
| [`os`](os.md)`.EOL`                        | `string`       | Platform line ending. `"\n"` Unix-likes, `"\r\n"` Windows.                                       |
| [`os`](os.md)`.NCPU`                       | `int`          | Logical CPUs usable by the process (`runtime.NumCPU`). `1` on `jennifer-tiny` (single-thread scheduler). |
| [`os`](os.md)`.PATHSEP`                    | `string`       | PATH-list separator: `":"` Unix, `";"` Windows.                                                  |
| [`os`](os.md)`.PLATFORM`                   | `string`       | OS tag: `"linux"`, `"darwin"`, `"windows"`, ...                                                  |
| [`time`](time.md)`.PROGRAM_START`          | `time.Time`    | Captured the moment the time library installed; "since program launched" anchor.                 |
| [`time`](time.md)`.UTC`                    | `time.Zone`    | Canonical UTC: `Zone{offset: 0, name: "UTC"}`.                                                   |
| [`uuid`](uuid.md)`.NIL`                    | `string`       | The all-zero UUID `00000000-0000-0000-0000-000000000000`.                                        |

## Type-conversion calls

`int`, `float`, `string`, `bool`, `bytes` are type keywords (used in `def x
as int`) and never appear in expression position, not even followed by `(`:
`int("42")` is a parse error pointing at `convert.toInt("42")`. Use
`convert.toInt` / `toFloat` / `toString` / `toBool` (and
`encoding.encode("utf-8", s)` for `bytes`). See
[convert.md](convert.md#notes-on-the-verb-naming) for the naming detail.

## See also

- [index.md](index.md) - library catalog with code samples and the
  organizing principles; it links every per-library reference page.
- [../user-guide/imports.md](../user-guide/imports.md) - how to import a
  library in a Jennifer source file.
