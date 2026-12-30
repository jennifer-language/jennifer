# `memcache` - a memcached client

Import with `import "memcache.j" as memcache;`. A client for a memcached
server, speaking its classic text protocol over the `net` system library.
Store with an expiration (`set` / `add`), read (`get`), remove (`delete`),
count atomically (`incr` / `decr`), and re-arm a key's expiry (`touch`).
memcached is a volatile cache (keys expire on their `exptime` and the
server evicts under memory pressure), so it suits sessions, rate limits, and
derived data, not a system of record. Because it uses `net`, this module needs
the default `jennifer` binary.

> **On `jennifer-tiny`:** "needs the default `jennifer` binary" refers to the
> stock tiny build, which ships without a network driver; it is not a TinyGo
> limitation. A `jennifer-tiny` rebuilt with a network stack runs this module
> too; see the
> [note on `net` and TinyGo](../technical/tinygo.md#net-on-tinygo-is-a-build-choice-not-a-hard-limit).

```jennifer
use io;
import "memcache.j" as memcache;

def mc as memcache.Session init memcache.connect(memcache.Options{
    host: "127.0.0.1", port: 11211});
memcache.set($mc, "greeting", "hello", 60);       # 60-second TTL
io.printf("%s\n", memcache.get($mc, "greeting")); # hello
memcache.quit($mc);
```

Runnable: [`examples/modules/memcache_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/memcache_demo.j).

## Surface

A session is stateful: `connect`, issue commands, `quit`. Every store carries
a TTL in **seconds**, `ttlSec` (`0` = never expire, until evicted). memcached reads
an exptime over 30 days (2,592,000 s) as a Unix time, so the module sends a
longer TTL as the current Unix time plus the TTL; `ttlSec` is always a TTL,
never an absolute time.

| Call / type                                  | Notes                                                              |
| -------------------------------------------- | ------------------------------------------------------------------ |
| `memcache.Options`                           | `host`, `port` (1 to 65535, no default; outside it `connect` throws kind `"memcache"` before connecting), `deadlineMs` (see [Timeouts](#timeouts)). Plaintext: the text protocol has no auth / TLS. |
| `memcache.Session`                           | A live session over one connection (from `connect`): `conn`, `timeoutMs`, `deadlineMs`. |
| `memcache.connect(opts)`                     | Open a session.                                                    |
| `memcache.set(session, key, value, ttlSec)` | Store `value` (replacing any existing), TTL `ttlSec` seconds. A negative `ttlSec` throws `"memcache"` here and in the calls below: the server would drop the value at once. |
| `memcache.setBytes(session, key, value, ttlSec)` | Store a raw `bytes` value byte-for-byte (binary counterpart to `set`). |
| `memcache.add(session, key, value, ttlSec)` | Store only if the key is **absent**; returns whether it stored.    |
| `memcache.get(session, key)`                 | The string value, or `""` when the key is absent / expired.        |
| `memcache.getBytes(session, key)`            | The raw `bytes` value (byte-exact; empty when absent) - for a binary value. |
| `memcache.getMulti(session, keys)`           | Fetch several keys in one round-trip -> `map of string to string` (missing keys absent). |
| `memcache.gets(session, key)`                | Read with a CAS token -> `memcache.Item` (`value`, `cas`, `found`), for a check-and-set. |
| `memcache.cas(session, key, value, ttlSec, casId)` | Store only if the CAS token still matches -> `"stored"` / `"exists"` / `"not_found"`. |
| `memcache.delete(session, key)`              | Remove the key; returns whether it existed.                        |
| `memcache.incr(session, key, delta)`         | Atomically add `delta`; the new value, or `-1` if the key is absent. |
| `memcache.decr(session, key, delta)`         | Atomically subtract `delta` (not below 0); `-1` if absent.         |
| `memcache.touch(session, key, ttlSec)`      | Re-arm the key's expiry; returns whether it existed.               |
| `memcache.quit(session)`                     | End the session and close; does nothing on a closed session.       |
| `memcache.kvStore(session)`                  | The session as a [`kvstore.Store`](kvstore.md), the distributed backend for `session` and `ratelimit`. |

## `add`, `incr`, and the primitives caches are built from

`add` stores only if the key does not already exist and reports which
happened: the atomic building block for a lock ("did I win the key?") or a
create-if-new. `incr` / `decr` are atomic server-side counters; memcached will
not create a missing counter, so `incr` on an absent key returns `-1` and the
caller decides whether to `add` an initial value:

```jennifer
def n as int init memcache.incr($mc, "hits", 1);
if ($n == -1) {                                  # first hit this window
    memcache.add($mc, "hits", "1", 60);
    $n = 1;
}
```

The [`ratelimit`](ratelimit.md) module builds on this `incr`-then-`add` shape,
and the [`session`](session.md) module mints a session with `add` + a TTL; both
sit on top of this client through `memcache.kvStore`.

## Errors

A protocol error reply (`ERROR` / `CLIENT_ERROR` / `SERVER_ERROR`) throws a
catchable `memcache.MemcacheError` (kind `"memcache"`) whose `reply` is that word
and `text` the server's explanation (`SERVER_ERROR out of memory ...` is worth a
retry, `CLIENT_ERROR` is not); `set` / `setBytes` also throw if the server does
not answer `STORED`. A key that is empty, longer than 250 bytes, or holds a
space, control byte or DEL throws a `MemcacheError` before anything is sent
(`reply` and `text` empty). A network failure surfaces as the underlying `net` error. A
server that closes mid-reply is kind `"closed"`; a value over 64 MiB or a reply
line over 64 KiB (its CRLF not counted) is kind `"limit"`.

Replies are read strictly: a `get` / `gets` reply is `VALUE <key> <flags>
<bytes>` blocks (plus `<cas>` for `gets`, nothing else) for keys that were
asked for, in request order, each value followed by CRLF, and an exact `END`
line. Anything else, a counter reply that is no number, or a line that is no
UTF-8 is a `MemcacheError` (`reply` and `text` empty), as is a value the
string verbs cannot decode as UTF-8. memcached counts to 2^64 - 1: a new counter
value over 2^63 - 1 does not fit an `int` and is a `MemcacheError` naming it.
The counter has changed, and the session stays open.

A failed read leaves the rest of its reply on the wire, where the next command
would read it as its own. So a timeout (of a read or a write), a malformed
reply, the cap or a peer close **closes the session**: every later call on it (and on its `kvStore`)
throws kind `"closed"`; connect again. A non-UTF-8 value is read whole first,
so it throws without closing.

## Binary values and check-and-set

`get` / `set` speak text: a value is decoded as UTF-8, and a non-UTF-8 value
throws. For an arbitrary binary value, use `setBytes` (a `bytes` value stored
byte-for-byte) and `getBytes` (`bytes`, never decoded); `getBytes` returns empty
`bytes` for a missing key.

`gets` + `cas` are the optimistic-concurrency primitive: `gets` returns the value
with a CAS token, and `cas` stores only if that token still matches (nobody
else changed the value meanwhile). The loop is `gets` -> compute -> `cas`, retry
on `"exists"`:

```jennifer
def it as memcache.Item init memcache.gets($mc, "counter");
def next as string init convert.toString(convert.toInt($it.value) + 1);
def r as string init memcache.cas($mc, "counter", $next, 0, $it.cas);
# r is "stored" (done), "exists" (someone else won - re-gets and retry), or
# "not_found" (the key expired).
```

`getMulti(session, keys)` fetches several keys in one round-trip as a `map of
string to string`, with missing keys absent (test with `maps.has`). An empty key list returns an
empty map without a request.

## Out of scope

- **A working subset**, not the full command set: no `append` / `prepend` or
  `stats`. The basics plus `gets` / `cas` and multi-key `get` cover caches,
  sessions, counters, and locks.
- **No binary protocol and no SASL auth.** Classic text protocol only.
- **No connection pool.** One `Session` is one connection.

## Timeouts

Every read, and every 64 KiB written, carries an idle timeout (default 30 s), so
a hung server fails with a catchable error instead of blocking the caller. `connect` sets
`Session.timeoutMs` (milliseconds); lower it for a tighter bound. `0` is the
default, `math.MAX_INT` no deadline, and a negative value throws
`"memcache"` before the command is sent:

```jennifer
def s as memcache.Session init memcache.connect($opts);
$s.timeoutMs = 5000;   # fail a read that stalls for 5 s
```

`deadlineMs` (`Options`, then `Session`) bounds a call as a whole, from its start
to the end of its reply, so a server that keeps sending a byte now and then is cut
off as well: kind `"timeout"`, and the session is closed. `0` (the default) and
`math.MAX_INT` are none, a negative value throws `"memcache"`.

## See also

- [net.md](../libraries/net.md) - the transport `memcache` builds on.
- [kvstore.md](kvstore.md) - the backend selector `kvStore` plugs into.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Key-value stores: kv, Redis and memcached](https://academy.jennifer-lang.dev/talks/mplx/key-value/) | get, set and check-and-set against memcached |

## API reference

Every exported function, struct and constant of `memcache`, with its signature, generated
from the module's doc comments: [the `memcache` API reference](../api/memcache.md).
