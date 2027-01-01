# `crypto` - security primitives

Enable with `use crypto;`. Crypto-grade randomness, key derivation, password
hashing, encryption, signatures, key agreement and key encapsulation.

Digests (MD5 / SHA-*), the keyed-hash MAC (`hash.hmac`) and the
constant-time compare (`hash.equal`) live in [`hash`](hash.md);
non-cryptographic checksums live in [`crc`](crc.md). `crypto` holds the
operations where predictability or a timing side channel is a vulnerability.

**One function per operation, the algorithm its first argument.** No
function name hides a fixed algorithm: `crypto.sign("ed25519", ...)`,
`crypto.sign("rsa-pss-sha256", ...)`, `crypto.keypair("p256")`. A new algorithm
is a new name, never a new function:

| Operation | Functions | Algorithms |
| --- | --- | --- |
| [Encryption](#encryption) | `encrypt` / `decrypt` | `"aes-gcm"`, `"chacha20-poly1305"`, `"xchacha20-poly1305"` |
| [Block cipher modes](#block-cipher-modes) (interop only) | `blockEncrypt` / `blockDecrypt` | `"aes-ecb-nopad"`, `"aes-ecb-pkcs7"`, `"aes-cbc-nopad"`, `"aes-cbc-pkcs7"`, `"aes-ctr"`, `"aes-cfb"`, `"rc4"` |
| [Signatures](#signatures) | `sign` / `verify` | `"ed25519"`, `"mldsa44"` / `65` / `87`, `"rsa-pkcs1-sha256"` / `384` / `512`, `"rsa-pss-sha256"` / `384` / `512`, `"ecdsa-sha256"` / `384` / `512` |
| [Keys](#keys) | `keypair` / `publicKey` | `"ed25519"`, `"x25519"`, `"mlkem768"`, `"mlkem1024"`, `"mlkem768x25519"`, `"mlkem1024p384"`, `"mlkem768p256"`, `"mldsa44"` / `65` / `87`, `"rsa2048"` / `3072` / `4096`, `"p256"` / `"p384"` / `"p521"` |
| [PEM keys](#pem-keys) | `privateKeyPem` / `publicKeyPem`, `privateKeyFromPem` / `publicKeyFromPem` | `"ed25519"`, `"x25519"`, `"mldsa44"` / `65` / `87` |
| [Key agreement](#key-agreement) | `agree` | `"x25519"` |
| [Key encapsulation](#key-encapsulation-ml-kem) | `encapsulate` / `decapsulate` | `"mlkem768"`, `"mlkem1024"` |
| [Key wrapping](#key-wrapping) | `wrap` / `unwrap` | `"rsa-oaep-sha1"`, `"rsa-oaep-sha256"`, `"nacl-sealedbox"`, `"hpke-mlkem768x25519"`, `"hpke-mlkem1024p384"`, `"hpke-mlkem768p256"` |
| [Password hashing](#password-hashing) | `hashPassword` / `verifyPassword` | `"argon2id"`, `"bcrypt"`, `"scrypt"` |

An unknown name is an error that lists the known ones.

**Pick a post-quantum algorithm for anything new.** RSA and elliptic curves
fall to a large quantum computer, and a recorded key exchange can be opened
later. [NIST's timelines](https://csrc.nist.gov/projects/crypto-transitions/timelines)
(30 December 2026):

| Names here | Status | Disallowed | Use instead |
| --- | --- | --- | --- |
| `"ed25519"`, `"ecdsa-sha256"` with a `"p256"` key | deprecated | after 2027 | `"mldsa65"`; where the other side cannot, `"ecdsa-sha384"` with a `"p384"` key |
| `"ecdsa-*"` with `"p384"` / `"p521"`, `"rsa-*"` | acceptable, deprecated after 2028 | after 2032 (planned) | `"mldsa65"` |
| `"x25519"`, `"nacl-sealedbox"` | not a NIST curve; as quantum-vulnerable as P-256 | - | `"hpke-mlkem768x25519"`, or `"mlkem768"` combined with X25519 |

After "disallowed", verifying old signatures and opening old data stays allowed.
A protocol that fixes its algorithm (ACME, JWT, Discord, GitHub's secrets) keeps it
until the protocol offers another. AES, SHA-2 and the password hashes are not affected.

**Weak algorithms are there for interop only.** A name a protocol or format
requires but that no new design should pick is offered by name, never as a
default, and every unknown-name list tags it `(weak)`:

| Name | Where | Required by |
| --- | --- | --- |
| `"hkdf-sha1"`, `"pbkdf2-sha1"` | `deriveKey` | SCRAM-SHA-1 (MongoDB, XMPP), legacy PBKDF2 stores |
| `"rsa-oaep-sha1"` | `wrap` / `unwrap` | formats that fix OAEP-SHA1 |
| `"aes-ecb-nopad"`, `"aes-ecb-pkcs7"` | `blockEncrypt` / `blockDecrypt` | legacy file formats and vendor protocols |
| `"rc4"` | `blockEncrypt` / `blockDecrypt` | PDF's standard security handler (revisions 2 to 4) |

md5 is not offered for key derivation at all; [`hash`](hash.md) keeps it (and
sha1), tagged non-cryptographic, for checksums.

`sign` / `verify` refuse `"rsa-sha256"` / `"rsa-sha384"` / `"rsa-sha512"`,
naming the `"rsa-pkcs1-sha*"` name that replaces each (the same signature).

Most of this is Go's standard library. ChaCha20-Poly1305, the sealed box,
password hashing and the Argon2id / scrypt KDFs come from
`golang.org/x/crypto`, the Go project's own extension: the library's one
dependency, taken so that no cipher is hand-rolled.
AES, ChaCha20-Poly1305, Ed25519, X25519, the sealed box and the password
functions work on **both binaries** (`jennifer` and `jennifer-tiny`). RSA and
ECDSA (`crypto/x509`), RSA-OAEP and the post-quantum algorithms (ML-KEM,
HPKE, ML-DSA: `crypto/mlkem`, `crypto/hpke`, `crypto/mldsa`) are
default-`jennifer` only: on `jennifer-tiny` those
algorithm names are an error naming the algorithm, as are `jwkPublic`,
`jwkToPem`, `csr` and the four PEM functions.

```jennifer
use io;
use crypto;
use encoding;

def token as bytes init crypto.randBytes(32);
io.printf("session token: %s\n", encoding.toText("base64-url", $token));
```

## Crypto-grade randomness

These draw from the operating system's cryptographically secure source and
are **not** seedable. [`math`](math.md)'s `rand` family is a fast, seedable
and therefore **predictable** PRNG for simulations and sampling.

| Call                   | Returns | Notes                                                        |
| ---------------------- | ------- | ------------------------------------------------------------ |
| `crypto.randBytes(n)`  | `bytes` | `n` secure random bytes (`0 <= n <= 64 MiB`; `0` yields empty bytes). |
| `crypto.randInt(lo, hi)` | `int` | A uniform int in the **inclusive** range `[lo, hi]`.        |

`crypto.randInt` has the shape of [`math.randInt`](math.md); use it when the
value guards something (a token, a nonce, a shuffle of secret material). It
uses rejection sampling, so the distribution is exactly uniform, without
modulo bias, across the full `int` range.

```jennifer
use crypto;

def dieRoll as int init crypto.randInt(1, 6);        # secure, unbiased
def key as bytes init crypto.randBytes(16);          # a 128-bit key
```

[`uuid`](uuid.md) draws its v4 / v7 randomness here, so a `uuid.v4()` is
unguessable, but it carries only 122 random bits in a fixed format meant for
identifiers. For a session id, bearer token or other secret use
`crypto.randBytes(32)` (256 bits), written out with `encoding.toText`.

## Constant-time comparison

Comparing a computed MAC or token against a supplied one is
[`hash.equal`](hash.md), next to `hash.hmac`: it has no early-out, so the
comparison does not leak how many leading bytes matched.

## Key derivation

One function turns a secret into keying material:

`crypto.deriveKey(algo, secret, salt, length, crypto.KdfParams) -> bytes`

| `algo` | `KdfParams` it takes | What it is |
| --- | --- | --- |
| `"hkdf-<hash>"` (`"hkdf-sha256"`, ...) | `info` (optional) | HKDF (RFC 5869): expand a **high-entropy** secret into `length` bytes. `salt` may be empty bytes. |
| `"pbkdf2-<hash>"` (`"pbkdf2-sha256"`, ...) | `iterations` | PBKDF2 (RFC 8018): stretch a **low-entropy** password over `iterations` rounds against `salt`. |
| `"argon2id"` | `time`, `memoryKiB`, `threads` | Argon2id (RFC 9106), memory-hard: `time` passes over `memoryKiB` of memory in `threads` lanes. |
| `"scrypt"` | `n`, `r`, `p` | scrypt (RFC 7914), memory-hard: `n` a power of two above 1, memory 128 x `r` x `n` bytes. |

`crypto.KdfParams` has the fields `info` (bytes) and `iterations`, `time`,
`memoryKiB`, `threads`, `n`, `r`, `p` (int); a literal names only the ones
its algorithm takes (`crypto.KdfParams{iterations: 600000}`). There are no
defaults, so that a release cannot change a cost under existing data: a
parameter the algorithm needs and is left out is an error, and so is one it
does not use.

Argon2id and scrypt are for formats that fix their parameters (age's
passphrase stanza, an existing key file); to store a password use
[`hashPassword`](#password-hashing), which picks the parameters and writes
them into the hash. Both need a salt of at least 8 bytes and are capped so a
typo cannot exhaust the machine: Argon2id at 1 GiB (128 MiB on
`jennifer-tiny`), 16 passes and 64 threads, scrypt at 1 GiB (128 MiB) and `p` 4.

The HKDF and PBKDF2 names carry the PRF hash, any [`hash`](hash.md) name
but `md5`:

| `<hash>` | Notes |
| --- | --- |
| `sha256`, `sha384`, `sha512` | SHA-2; `sha256` unless a protocol says otherwise |
| `sha3-224`, `sha3-256`, `sha3-384`, `sha3-512` | SHA-3 |
| `blake2b-256`, `blake2b-384`, `blake2b-512`, `blake2s-256` | BLAKE2, unkeyed, under HMAC |
| `sha1` (weak) | interop only: SCRAM-SHA-1 (MongoDB, XMPP), legacy PBKDF2 stores |

`"hkdf-md5"` / `"pbkdf2-md5"` are an error saying md5 is not offered for key
derivation. An unknown algorithm is a positioned error.

- **HKDF** derives one or more subkeys from material that is already
  strong (a shared secret, a master key). It is fast; do not use it to
  hash passwords.
- **PBKDF2** is for passwords: the `iterations` count makes each guess
  expensive, so pick the largest value the deployment can afford. The
  total work, `ceil(length / hashLen) x iterations`, is capped so an
  untrusted parameter (e.g. a hostile SCRAM server's `i=`) cannot pin a
  core for days; a single-block key allows up to 10^8 iterations (about
  15 s with sha256 and 45 s with sha512 on a 2020 desktop CPU; longer on
  small hardware), and a larger `length` proportionally fewer. `length`
  is also capped at 1 MiB; HKDF's is at most 255 x the hash size (8160
  bytes for sha256). SASL SCRAM (the [`sasl`](../modules/sasl.md)
  module) and password-based key wrapping use it.

```jennifer
use io;
use crypto;
use encoding;

def password as bytes init encoding.encode("utf-8", "correct horse");
def salt as bytes init crypto.randBytes(16);
def derived as bytes init crypto.deriveKey(
    "pbkdf2-sha256", $password, $salt, 32, crypto.KdfParams{iterations: 600000});
io.printf("derived key: %s\n", encoding.toText("hex", $derived));
```

## Password hashing

To store a password for later checking, keep its hash, never the password
or a fast digest of it.

| Call | Returns | Notes |
| --- | --- | --- |
| `crypto.hashPassword(algo, password)` | `string` | A self-describing hash with a fresh random salt: the algorithm, its parameters, the salt and the hash in one string. |
| `crypto.verifyPassword(password, hash)` | `bool` | Whether the password matches. The algorithm and parameters come from the hash (a `string`); the comparison is constant-time. |

The password is `bytes`, as `deriveKey`'s secret is: the program decides how
text becomes bytes (`encoding.encode("utf-8", input)`, normalised first if
it has to match another system's hashes). A `string` password is a
`"runtime"` error.

| `algo` | Hash | Parameters |
| --- | --- | --- |
| `"argon2id"` (use this) | `$argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>` | RFC 9106's second recommendation: 64 MiB, 3 passes, 4 lanes |
| `"bcrypt"` | `$2a$12$...` | cost 12; at most 72 bytes of password: `hashPassword` refuses more, `verifyPassword` answers `false` |
| `"scrypt"` | `$scrypt$ln=17,r=8,p=1$<salt>$<hash>` | N = 2^17, r 8, p 1 (128 MiB) |

The `$argon2id$` and `$scrypt$` strings are the PHC string format (unpadded
standard base64); `verifyPassword` also reads hashes other libraries wrote
in these forms (argon2-cffi, libsodium, PHP's `password_hash`, bcrypt's
`$2b$` / `$2y$`). A wrong password is `false`; a hash that is malformed,
of another kind, or asks for more work than the [key derivation](#key-derivation)
caps allow (bcrypt above cost 18) is an error. A bcrypt hash another library
made from the first 72 bytes of a longer password verifies with those 72 bytes
only, not with the whole password. PBKDF2 stays for protocols
that require it (SCRAM), not as a password store.

```jennifer
use crypto;
use encoding;
use io;

def password as bytes init encoding.encode("utf-8", "correct horse battery staple");
def stored as string init crypto.hashPassword("argon2id", $password);
io.printf("%t\n", crypto.verifyPassword($password, $stored));   # true
```

## Encryption

`crypto.encrypt` / `crypto.decrypt` are authenticated (AEAD) ciphers: the
ciphertext carries a tag, so tampering is detected rather than decrypted into
garbage.

| `algo` | Key | Nonce | Notes |
| --- | --- | --- | --- |
| `"aes-gcm"` | 16, 24 or 32 bytes | 12 bytes | AES-GCM; fast where the CPU has AES instructions |
| `"chacha20-poly1305"` | 32 bytes | 12 bytes | RFC 8439; fast without AES instructions (small ARM boards) |
| `"xchacha20-poly1305"` | 32 bytes | 24 bytes | the extended-nonce form: a random nonce per message is safe without a message count limit |

All three append a 16-byte tag. For your own data with random nonces,
`"xchacha20-poly1305"` is the simplest safe choice; the example below uses
AES-GCM, and the rules for its 12-byte nonce follow it.

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `crypto.encrypt(algo, plaintext, key, nonce, aad)` | `bytes` | The ciphertext with the 16-byte tag appended. `key` and `nonce` as in the table above; `aad` (data authenticated but not encrypted, such as a header) may be empty. |
| `crypto.decrypt(algo, box, key, nonce, aad)` | `bytes` | The plaintext. A wrong key, nonce or aad, or a tampered box, is one catchable **authentication error**. |

**The nonce must never repeat under one key.** Reusing one exposes the XOR of
the two plaintexts and lets an attacker forge messages. The usual way: a fresh
random nonce per message, stored in front of the box.

```jennifer
use crypto;
use binary;
use encoding;

def key as bytes init crypto.randBytes(32);          # keep this secret
def none as bytes init encoding.encode("utf-8", "");

# Seal: a fresh nonce per message, kept in front of the ciphertext.
def nonce as bytes init crypto.randBytes(12);
def sealed as bytes init crypto.encrypt("aes-gcm", encoding.encode("utf-8", "secret"), $key, $nonce, $none);
def box as bytes init binary.concat($nonce, $sealed);

# Open: split the nonce off again. Throws if anything was changed.
def back as bytes init crypto.decrypt("aes-gcm", $box[12..len($box)], $key, $box[0..12], $none);
```

Random 96-bit nonces can collide by the birthday bound, so NIST's guidance (SP
800-38D) caps one key at **2^32 messages** (~4 billion); rotate the key before
then. The key is caller-managed: store it, or derive it from a password with
`crypto.deriveKey("pbkdf2-sha256", ...)`. The
[`@deckyard/sealbox`](https://registry.jennifer-lang.dev/) deck wraps this
pattern (and formats such as Fernet) in a one-call `seal` / `open`.

## Block cipher modes

**For a protocol or file format you do not control; for your own data use
`encrypt`.** `crypto.blockEncrypt` / `crypto.blockDecrypt` are the NIST SP
800-38A modes with **no authentication**: a changed ciphertext decrypts to
changed plaintext (or a padding error) without anything noticing.

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `crypto.blockEncrypt(algo, data, key, iv)` | `bytes` | `key` 16, 24 or 32 bytes (`"rc4"`: 1 to 256); `iv` 16 bytes, and `null` for ECB and RC4. |
| `crypto.blockDecrypt(algo, data, key, iv)` | `bytes` | The inverse. |

| `algo` | Mode | Padding |
| --- | --- | --- |
| `"aes-ecb-nopad"` / `"aes-ecb-pkcs7"` | ECB, each block alone (identical blocks give identical output) | none / PKCS#7 |
| `"aes-cbc-nopad"` / `"aes-cbc-pkcs7"` | CBC | none / PKCS#7 |
| `"aes-ctr"` | CTR (a stream: any length) | none |
| `"aes-cfb"` | CFB-128 (a stream: any length) | none |
| `"rc4"` (weak) | the RC4 stream cipher (any length; encrypt and decrypt are the same keystream XOR), for legacy formats only | none |

The padding is part of the name, so it is always spelled out. With `-nopad`,
data that is not a multiple of 16 bytes is an error; a PKCS#7 padding that does
not check out on decrypt is an error (`bad padding`). An IV for ECB, or none
for the other modes, is an error.

To authenticate block-mode data, **encrypt then MAC**: compute
[`hash.hmac`](hash.md) over the IV and ciphertext with a second key, and check
it with `hash.equal` **before** decrypting. Checking first is what keeps a
padding oracle out: an attacker who can tell a padding error from a MAC error
can decrypt CBC ciphertext byte by byte. Formats MAC different inputs (Fernet
covers `version || timestamp || iv || ciphertext`), so there is no fixed
function for it; this is the shape:

```jennifer
def want as bytes init hash.hmac("sha256", binary.concat($iv, $ct), $macKey);
if (not hash.equal($want, $mac)) {
    throw Error{kind: "crypto", message: "authentication failed"};
}
def plain as bytes init crypto.blockDecrypt("aes-cbc-pkcs7", $ct, $encKey, $iv);
```

## Signatures

`crypto.sign` / `crypto.verify`, the algorithm first:

| `algo` | Keys | Signature |
| --- | --- | --- |
| `"ed25519"` | raw bytes: 64-byte private, 32-byte public | 64 bytes |
| `"mldsa44"` / `"mldsa65"` / `"mldsa87"` | raw bytes: 32-byte private (the FIPS 204 seed), 1312 / 1952 / 2592-byte public | ML-DSA (FIPS 204), pure (no pre-hash), empty context, hedged (randomised); 2420 / 3309 / 4627 bytes |
| `"rsa-pkcs1-sha256"` / `"rsa-pkcs1-sha384"` / `"rsa-pkcs1-sha512"` | PEM (private PKCS#1 or PKCS#8, public PKIX or PKCS#1) | RSASSA-PKCS1-v1_5 (RFC 8017), deterministic; JOSE `RS256` ... |
| `"rsa-pss-sha256"` / `"rsa-pss-sha384"` / `"rsa-pss-sha512"` | as above | RSASSA-PSS (RFC 8017): MGF1 with the same hash, salt as long as the hash (32 / 48 / 64 bytes), randomised; JOSE `PS256` ... `verify` takes no other salt length |
| `"ecdsa-sha256"` / `"ecdsa-sha384"` / `"ecdsa-sha512"` | PEM (private SEC1 or PKCS#8, public PKIX); the curve comes from the key | JOSE `R \|\| S`, fixed width (what JWT and WebCrypto use), not ASN.1 DER |

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `crypto.sign(algo, message, privateKey)` | `bytes` | The signature. |
| `crypto.verify(algo, message, signature, publicKey)` | `bool` | `false` on any mismatch, a wrong-length signature included. A key that is malformed or of the wrong type for `algo` is an error. |

```jennifer
use crypto;
use encoding;

def kp as crypto.Keypair init crypto.keypair("mldsa65");
def msg as bytes init encoding.encode("utf-8", "ship it");
def sig as bytes init crypto.sign("mldsa65", $msg, $kp.private);
def ok as bool init crypto.verify("mldsa65", $msg, $sig, $kp.public);   # true
```

For a new design pick `"mldsa65"`, the quantum-resistant set NIST recommends by
default (security category 3); `"mldsa44"` and `"mldsa87"` are categories 2 and
5. `"ed25519"` is for `jennifer-tiny`, which has no ML-DSA, and for protocols
that fix it; `"rsa-pkcs1-*"` is for verifiers that expect PKCS#1 v1.5 (JWT
`RS256`, most X.509 and SSH deployments). An ML-DSA
signature verifies under any FIPS 204 implementation given the same message
and an empty context; a verifier that expects HashML-DSA or a context string
does not accept it. ML-DSA is on the default binary only.

Publish the public key; keep the private key secret. An Ed25519 private key
whose public half (bytes 32-63) does not belong to its seed is refused: two
signatures of one message under such a key would reveal the private scalar. An
RSA key with a modulus over 16384 bits is an error of kind `"limit"` (`RSA
modulus too large`), since verify cost grows with the square of the size. The
[`jwt`](../modules/jwt.md) module's `EdDSA`, `RS*`, `PS*` and `ES*` algorithms
build on these.

## Keys

`crypto.keypair(algo)` makes a fresh `crypto.Keypair { public as bytes, private
as bytes }`; `crypto.publicKey(algo, privateKey)` gives the public key of a
stored private key, in the same form. Each algorithm keeps the form its
ecosystem uses:

| `algo` | `private` | `public` | Used by |
| --- | --- | --- | --- |
| `"ed25519"` | 64 raw bytes (seed and public half) | 32 raw bytes | `sign` / `verify` |
| `"x25519"` | 32 raw bytes | 32 raw bytes | `agree` |
| `"mlkem768"` / `"mlkem1024"` | 64 raw bytes (the FIPS 203 seed `d \|\| z`) | 1184 / 1568 raw bytes | `encapsulate` / `decapsulate` |
| `"mlkem768x25519"` | 32 raw bytes (the seed of draft-ietf-hpke-pq, expanded with SHAKE256) | 1216 raw bytes (ML-KEM-768 key `\|\|` X25519 key) | `wrap` / `unwrap` `"hpke-mlkem768x25519"` |
| `"mlkem1024p384"` | 32 raw bytes (the draft's seed) | 1665 raw bytes (ML-KEM-1024 key `\|\|` uncompressed P-384 point) | `wrap` / `unwrap` `"hpke-mlkem1024p384"` |
| `"mlkem768p256"` | 32 raw bytes (the draft's seed) | 1249 raw bytes (ML-KEM-768 key `\|\|` uncompressed P-256 point) | `wrap` / `unwrap` `"hpke-mlkem768p256"` |
| `"mldsa44"` / `"mldsa65"` / `"mldsa87"` | 32 raw bytes (the FIPS 204 seed) | 1312 / 1952 / 2592 raw bytes | `sign` / `verify` |
| `"rsa2048"` / `"rsa3072"` / `"rsa4096"` | PKCS#8 PEM | PKIX PEM | `sign` (`rsa-*`), `wrap` / `unwrap` |
| `"p256"` / `"p384"` / `"p521"` | SEC1 PEM | PKIX PEM | `sign` (`ecdsa-*`) |

`publicKey` checks the key against the name: a 2048-bit key for `"rsa3072"`,
or a P-256 key for `"p384"`, is an error. An Ed25519 key is not an X25519 key;
keep separate keypairs for signing and for key agreement.

Three more functions serve an [ACME](../modules/acme.md) client (default binary
only):

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `crypto.jwkPublic(privatePem)` | `string` | The **RFC 7638 canonical** public JWK JSON of an RSA, EC or ML-DSA key (members sorted, no whitespace). |
| `crypto.jwkToPem(jwkJson)` | `bytes` | The inverse: a public JWK (RSA `{kty, n, e}`, EC `{kty, crv, x, y}`, or ML-DSA `{kty, alg, pub}` with `kty` `AKP`, RFC 9964) as a PKIX `PUBLIC KEY` PEM, the form `verify` takes (an ML-DSA one goes through `publicKeyFromPem` first). Resolves a JWKS entry (by `kid`) to a verification key. The numbers are unpadded base64url in its canonical form, without line breaks, and have one width: `x` and `y` the curve's full size, `n` and `e` no leading zero byte (RFC 7518), so a key has one spelling. Curves `P-256` / `P-384` / `P-521`; an off-curve point or malformed JWK is an error, as are a member given twice or under another case (`"KTY"`), an even or sub-3 RSA exponent, and an even or sub-1024-bit modulus. |
| `crypto.csr(privatePem, domains)` | `bytes` | A DER PKCS#10 certificate-signing request over a `list of string` of domains (subject-alt DNS names; the first is the common name), signed with the key: RSA, EC, Ed25519 or ML-DSA (the last two as [PEM keys](#pem-keys)). |

`jwkPublic` is canonical, so its SHA-256 is the **JWK thumbprint** (RFC 7638),
the value ACME challenges are keyed on:

```jennifer
use crypto;
use encoding;
use hash;

def key as crypto.Keypair init crypto.keypair("p384");
def jwk as string init crypto.jwkPublic($key.private);       # {"crv":"P-384","kty":"EC",...}
def thumbprint as bytes init hash.compute("sha256", encoding.encode("utf-8", $jwk));
def csr as bytes init crypto.csr($key.private, ["example.com", "www.example.com"]);
```

## PEM keys

Every function that takes a PEM key reads exactly one block. Its type must be
one the function takes:

| Key | Block types |
| --- | --- |
| RSA private | `RSA PRIVATE KEY`, `PRIVATE KEY` |
| RSA public | `PUBLIC KEY`, `RSA PUBLIC KEY` |
| EC private | `EC PRIVATE KEY`, `PRIVATE KEY` |
| EC public | `PUBLIC KEY` |
| `csr`, `jwkPublic` | any private one above |
| `privateKeyFromPem` / `publicKeyFromPem` | `PRIVATE KEY` / `PUBLIC KEY` |

Text before the block is skipped, such as the "Bag Attributes" lines of
`openssl pkcs12`. A second block (a certificate beside its key), other data after
the block, header lines and an encrypted key are kind `"crypto"`.

`keypair` returns Ed25519, X25519 and ML-DSA keys as raw bytes. Certificate
tools, `crypto.csr` and `httpd.Options.keyPem` take PEM, so four functions
convert. RSA and EC keys are PEM already, and their names are refused here.
Default binary only.

| Call | Returns | Notes |
| --- | --- | --- |
| `crypto.privateKeyPem(algo, privateKey)` | `bytes` | A PKCS#8 `PRIVATE KEY` PEM. An ML-DSA key is written seed-only, the form Go's TLS and OpenSSL read. |
| `crypto.publicKeyPem(algo, publicKey)` | `bytes` | A PKIX `PUBLIC KEY` PEM. |
| `crypto.privateKeyFromPem(algo, pem)` | `bytes` | The raw private key, as `keypair` returns it. |
| `crypto.publicKeyFromPem(algo, pem)` | `bytes` | The raw public key. |

`algo` is `"ed25519"`, `"x25519"`, `"mldsa44"`, `"mldsa65"` or `"mldsa87"`. A
raw key of the wrong length is an error; a PEM that does not parse, a block of
the other kind, or a key of another algorithm or parameter set (an ML-DSA-44
key read as `"mldsa65"`) is kind `"crypto"`. An ML-DSA PEM key from OpenSSL
needs its seed-only form (`openssl pkey -in key.pem -provparam
ml-dsa.output_formats=seed-only`).

A post-quantum certificate request, which any CA tool signs; `httpd` then
serves the certificate with the same key PEM as `keyPem`:

```jennifer
use crypto;

def kp as crypto.Keypair init crypto.keypair("mldsa65");
def keyPem as bytes init crypto.privateKeyPem("mldsa65", $kp.private);   # store it owner-only
def csr as bytes init crypto.csr($keyPem, ["pq.example.internal"]);     # DER, for the CA
```

## Key agreement

`crypto.agree("x25519", privateKey, peerPublic)` is **X25519** Diffie-Hellman
(RFC 7748): two parties each make a keypair, swap public keys, and each
computes the same 32-byte shared secret from its own private key and the
other's public key, without the secret crossing the wire. It is the exchange
under Noise, age and WireGuard-style handshakes, and the classical half of a
hybrid with ML-KEM (below). A low-order peer key (one that would force an
all-zero secret, such as 32 zero bytes) is an error, so a hostile peer cannot
pin the secret to a known value.

```jennifer
use crypto;
use binary;

def alice as crypto.Keypair init crypto.keypair("x25519");
def bob as crypto.Keypair init crypto.keypair("x25519");
# ... each side sends its public key to the other ...
def a as bytes init crypto.agree("x25519", $alice.private, $bob.public);
def b as bytes init crypto.agree("x25519", $bob.private, $alice.public);   # == $a

# The raw secret is curve output, not a key: derive one, binding both public keys.
def info as bytes init binary.concat($alice.public, $bob.public);
def key as bytes init crypto.deriveKey("hkdf-sha256", $a, $salt, 32, crypto.KdfParams{info: $info});
```

X25519 on its own does not say **who** the peer is: anyone can send a public
key. Authenticate the exchange (sign the public keys, or pin the peer's public
key in advance), or a man in the middle can run one exchange with each side.

## EC-SRP (MikroTik MAC-Telnet / Winbox login)

`crypto.mtwei*` is the client side of the Elliptic-Curve Secure Remote Password
(EC-SRP) exchange RouterOS 6.43+ and all of v7 use for MAC-Telnet / Winbox login
(replacing the older MD5 salt). It is a port (`math/big` + `crypto/sha256`) of
the reference algorithm over Curve25519 in short-Weierstrass form, and works on
both binaries. The
[`@deckyard/mactelnet`](https://github.com/deckyard/deck-mactelnet)
deck drives these.

| Call | Returns | Notes |
| --- | --- | --- |
| `crypto.mtweiKeygen()` | `crypto.Keypair` | A client keypair: 32-byte `private` scalar, 33-byte compressed `public` key. |
| `crypto.mtweiId(user, password, salt)` | `bytes` | The 32-byte SRP validator `SHA256(salt + SHA256(user ":" password))`; `salt` is the router's 16-byte salt. |
| `crypto.mtweiClientKey(private, serverKey, clientKey, validator)` | `bytes` | The 32-byte authenticator sent as the login proof, from your `private`, the router's 33-byte `serverKey`, your 33-byte `clientKey`, and the `validator`. A `serverKey` off the curve, one crafted to collapse the shared point to infinity, or a `validator` that is zero modulo the group order is a catchable error, not a crash. |

The password itself never crosses the wire; only the derived proof does, and a
wrong password yields a proof the router will not match.

The curve arithmetic is `math/big`, so its running time depends on the private
key and the validator. Each login uses a new private key; the validator stays the
same, and an attacker who can time many logins precisely on the client's side
could learn about it. Do not run `mtweiClientKey` where others can trigger and
time it at will.

## Key encapsulation (ML-KEM)

`crypto.encapsulate` / `crypto.decapsulate` are **ML-KEM** (NIST FIPS 203,
formerly Kyber), a quantum-resistant **key encapsulation mechanism**: a fresh
random 32-byte shared secret for two parties, to run through HKDF
(`crypto.deriveKey`) and use with `crypto.encrypt`. Default binary only.

| `algo` | Security | Public key | Ciphertext |
| --- | --- | --- | --- |
| `"mlkem768"` | NIST category 3 (the recommended set) | 1184 bytes | 1088 bytes |
| `"mlkem1024"` | NIST category 5 (CNSA 2.0) | 1568 bytes | 1568 bytes |

| Call | Returns | Notes |
| --- | --- | --- |
| `crypto.encapsulate(algo, publicKey)` | `crypto.Encapsulation` | A fresh shared secret wrapped under `publicKey`: `ciphertext` (send it to the key holder) and `sharedSecret` (32 bytes, keep it). |
| `crypto.decapsulate(algo, ciphertext, privateKey)` | `bytes` | The 32-byte shared secret. A ciphertext made for another key yields a different, useless secret by design (implicit rejection), not an error; a malformed key or ciphertext length is an error. |

**To encrypt to a public key, use HPKE.** `crypto.wrap("hpke-mlkem768x25519",
...)` ([below](#hpke-post-quantum-hybrid)) is the one-call path: hybrid
ML-KEM-768 + X25519, so a break in either scheme alone is survivable (what TLS
1.3's `X25519MLKEM768` does), plus the KDF and AEAD. Use the raw KEM only for a
protocol that fixes its own construction:

```jennifer
use crypto;

def kp as crypto.Keypair init crypto.keypair("mlkem768");
def enc as crypto.Encapsulation init crypto.encapsulate("mlkem768", $kp.public);   # Alice
def bob as bytes init crypto.decapsulate("mlkem768", $enc.ciphertext, $kp.private); # Bob: == $enc.sharedSecret
def key as bytes init crypto.deriveKey("hkdf-sha256", $bob, $salt, 32, crypto.KdfParams{info: $info});
```

## Key wrapping

`crypto.wrap` / `crypto.unwrap` encrypt to the holder of a public key. For a
new design pick `"hpke-mlkem768x25519"` (post-quantum); `"nacl-sealedbox"` is
for `jennifer-tiny` and for services that take nothing else.

### RSA-OAEP

`"rsa-oaep-sha256"` / `"rsa-oaep-sha1"` are **RSAES-OAEP**: the usual way to
encrypt a symmetric key for the holder of an RSA key. Default binary only.

| Call | Returns | Notes |
| --- | --- | --- |
| `crypto.wrap(algo, plaintext, publicKey)` | `bytes` | `publicKey` is a PKIX or PKCS#1 PEM. The plaintext must be short (up to the key size minus 2 x hash size minus 2 bytes: 190 bytes for a 2048-bit key with SHA-256). |
| `crypto.unwrap(algo, ciphertext, privateKey)` | `bytes` | The plaintext. Every failure is the same `decryption failed` error, so the error tells an attacker nothing. |

`algo` is `"rsa-oaep-sha256"`, or `"rsa-oaep-sha1"` for formats that require it
(MGF1 with the same hash, empty label). SHA-1 is accepted here, for interop,
because OAEP does not rely on its collision resistance.

### Sealed box

`"nacl-sealedbox"` is libsodium's `crypto_box_seal`: an ephemeral X25519 key,
XSalsa20-Poly1305, and a nonce from BLAKE2b of both public keys. Anyone with
the recipient's public key can seal any length of data; only the private key
opens it, not even the sender. GitHub's Actions secrets API takes values in
this form. Keys are the raw 32-byte X25519 keys of `crypto.keypair("x25519")`.

| Call | Returns | Notes |
| --- | --- | --- |
| `crypto.wrap("nacl-sealedbox", plaintext, publicKey)` | `bytes` | The box: 48 bytes longer than the plaintext. A low-order public key is refused. |
| `crypto.unwrap("nacl-sealedbox", box, privateKey)` | `bytes` | The plaintext; a wrong key or a changed byte is one authentication error. |

### HPKE (post-quantum hybrid)

`"hpke-mlkem768x25519"` is **HPKE** (RFC 9180) over the hybrid KEM
MLKEM768-X25519 of draft-ietf-hpke-pq (KEM `0x647a`, also known as
X-Wing): any length of data, sealed to a public key, opened only
by its private key. Keys come from `crypto.keypair("mlkem768x25519")`. Default
binary only. Two more suites use the draft's NIST-curve hybrids (below).

| Parameter | Value |
| --- | --- |
| KEM | MLKEM768-X25519 (`0x647a`) |
| KDF | HKDF-SHA256 (`0x0001`) |
| AEAD | ChaCha20-Poly1305 (`0x0003`): the suite of the draft's test vectors, constant-time without AES hardware |
| Mode | base (no sender authentication, no PSK) |
| `info`, `aad` | empty |
| Box | `enc` (1120 bytes) `\|\|` AEAD ciphertext: 1136 bytes longer than the plaintext |

| Call | Returns | Notes |
| --- | --- | --- |
| `crypto.wrap("hpke-mlkem768x25519", plaintext, publicKey)` | `bytes` | The box; fresh randomness each call. A 1216-byte key that does not decode, or whose X25519 half is a low-order point, is refused. |
| `crypto.unwrap("hpke-mlkem768x25519", box, privateKey)` | `bytes` | The plaintext; a wrong key or a changed byte is one authentication error. |

```jennifer
use crypto;
use encoding;

def kp as crypto.Keypair init crypto.keypair("mlkem768x25519");
def box as bytes init crypto.wrap("hpke-mlkem768x25519", encoding.encode("utf-8", "secret"), $kp.public);
def plain as bytes init crypto.unwrap("hpke-mlkem768x25519", $box, $kp.private);
```

Any HPKE implementation with this suite (Go's `crypto/hpke`, for one) opens
the box with empty `info` and `aad`. A box for
another suite, or sealed with a non-empty `info`, does not open.

The NIST-curve suites work the same way, with keys from
`crypto.keypair` under the name in the last column:

| `algo` | KEM | KDF, AEAD | Box overhead | Keys |
| --- | --- | --- | --- | --- |
| `"hpke-mlkem1024p384"` | MLKEM1024-P384 (`0x0051`): ML-KEM-1024, the strength CNSA 2.0 asks for | HKDF-SHA384, AES-256-GCM (the draft's vector suite) | 1681 bytes (`enc` 1665) | `"mlkem1024p384"` |
| `"hpke-mlkem768p256"` | MLKEM768-P256 (`0x0050`), for deployments that require NIST curves | HKDF-SHA256, AES-256-GCM | 1169 bytes (`enc` 1153) | `"mlkem768p256"` |

A key of another suite is refused by its length; a public key whose curve
point is not on the curve is kind `"crypto"`.

## Errors and caps

### Errors

| Kind | Raised for |
|---|---|
| `"crypto"` | input data found bad: a `decrypt`, `unwrap` or `blockDecrypt` input that does not open (one message per function whatever the cause; `blockDecrypt` also unaligned ciphertext and `bad padding`, a sealed box shorter than its overhead); a PEM key that is not PEM, has something else around it (see [PEM keys](#pem-keys)), does not parse, or is of another type, size or curve than `algo` names; an Ed25519 private key whose public half does not match its seed; a low-order X25519 key (`agree`, sealed-box and HPKE `wrap`); an undecodable ML-KEM, hybrid KEM (MLKEM768-X25519, MLKEM1024-P384, MLKEM768-P256) or ML-DSA public key or an ML-KEM ciphertext of the wrong length; an HPKE box shorter than its overhead; a malformed JWK in `jwkToPem`; a malformed stored hash in `verifyPassword`; an EC-SRP server key off the curve or a degenerate shared point |
| `"limit"` | a reached cap (below) |
| `"runtime"` | misuse: a wrong argument type or count, an unknown algorithm name (the message lists the known ones), `"hkdf-md5"` / `"pbkdf2-md5"`, a negative `randBytes` length, `lo > hi`, a non-positive `iterations` or `length`, an HKDF length over 255 x the hash size (RFC 5869's maximum), a `KdfParams` field missing or not taken, a raw key, nonce or IV of the wrong size, an IV for ECB, unaligned plaintext for a `-nopad` mode, a plaintext too long for `encrypt` or `wrap`, a bcrypt password over 72 bytes in `hashPassword` |

`crypto.verify` returns `false` for a signature that does not match; only a
bad key raises. All errors are positioned at the call site.

The caps are kind `"limit"`:

| Cap | Limit |
| --- | ----- |
| `randBytes` length | 64 MiB |
| `deriveKey` length (PBKDF2, Argon2id, scrypt) | 1 MiB |
| PBKDF2 work (output blocks x iterations) | 10^8 |
| Argon2id | time 16, threads 64, memory 1,048,576 KiB (1 GiB; 128 MiB on `jennifer-tiny`) |
| scrypt | memory (128 x r x n) 1 GiB (128 MiB on `jennifer-tiny`), block (128 x r x p) 64 MiB (8 MiB), `p` 4 |
| `verifyPassword` | a stored hash's parameters pass the same caps, but scrypt `p` up to 16 (the cap before 0.28.0, so older hashes verify); bcrypt cost 18 |
| RSA modulus (any RSA key, `jwkToPem`) | 16384 bits |
| a key's PEM block (any function that takes one) | 16 KiB of DER; checked before the key is parsed |

The functions that draw randomness (`randBytes`, `randInt`, `keypair`, `sign`
with ECDSA or ML-DSA, `encapsulate`, `wrap`, `hashPassword`, `mtweiKeygen`; and `uuid.v4` / `v7`, which
share the source) raise a catchable `secure random source unavailable` error
if the operating system's random source cannot be read. There is no weak
fallback: the call fails rather than return predictable bytes. The standard
`jennifer` reads the `getrandom` system call and does not hit this in practice;
`jennifer-tiny` reads `/dev/urandom`, which a minimal container or embedded
image may lack (see [TinyGo notes](../technical/tinygo.md)).

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [A production web API in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/web-api/) | argon2id for API users and hashed tokens |
| [A web app in Jennifer from scratch](https://academy.jennifer-lang.dev/talks/mplx/web-app/) | argon2id password hashes for login |
| [Crypto, tokens and certificates with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/crypto/) | encryption, signatures, keypairs, CSRs and argon2id password hashes |
| [Jennifer 0.26: what's new, what's deprecated, what breaks](https://academy.jennifer-lang.dev/talks/mplx/release-0-26/) | the one-function-per-operation crypto API that 0.26 introduced |
| [Jennifer 0.27: what's new, what's deprecated, what breaks](https://academy.jennifer-lang.dev/talks/mplx/release-0-27/) | crypto.deriveKey replacing the separate key derivation functions |
| [Post-quantum cryptography with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/post-quantum/) | HPKE hybrid wrap, ML-KEM, ML-DSA and post-quantum TLS |
