# `redis` - a Redis client (RESP2)

Import with `import "redis.j" as redis;`. A **Redis** client speaking
**RESP2** (the REdis Serialization Protocol) over the `net` system library.
Commands go out as RESP arrays of bulk strings; replies (`+OK`, `-ERR`,
`:int`, `$bulk`, `*array`) parse back into a `Reply`. Typed per-command
helpers (`get` / `set` / `incr` / `keys` / ...) cover the common path;
`command` sends any other command. Because it uses `net`, this module needs the
default **`jennifer`** binary.

> **On `jennifer-tiny`:** "needs the default `jennifer` binary" refers to the
> **stock** tiny build, which ships without a network driver - not a TinyGo
> limitation. A `jennifer-tiny` rebuilt with a network stack runs this module
> too; see the
> [note on `net` and TinyGo](../technical/tinygo.md#net-on-tinygo-is-a-build-choice-not-a-hard-limit).

```jennifer
use io;
import "redis.j" as redis;
import "transport.j" as transport;

def db as redis.Session init redis.connect(redis.Options{host: "127.0.0.1",
    port: 6379, security: transport.Security.None, user: "", password: "", db: 0});
redis.set($db, "greeting", "hello");
io.printf("%s\n", redis.get($db, "greeting"));     # hello
io.printf("visits: %d\n", redis.incr($db, "visits"));
redis.quit($db);
```

Runnable: [`examples/modules/redis_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/redis_demo.j).

## Surface

A session is stateful: `connect`, issue commands, `quit`.

| Call / type                          | Notes                                                                 |
| ------------------------------------ | --------------------------------------------------------------------- |
| `redis.Options`                      | `host`, `port` (1 to 65535, no default; outside it `connect` throws kind `"redis"` before connecting), `security`, `user`, `password`, `db`, `allowInsecureAuth` (default `false`), `maxPending`, `maxPendingBytes` (see [Pub/Sub](#pubsub)), `deadlineMs` (see [Timeouts and limits](#timeouts-and-limits)). |
| `redis.Session`                      | A live session over one connection (from `connect`).                  |
| `redis.Reply`                        | A parsed reply: `kind`, `str`, `num`, `items` (see below).            |
| `redis.Message`                      | A pushed pub/sub message: `kind`, `channel`, `pattern`, `payload`.    |
| `redis.ScanResult`                   | One `scan` page: `cursor` (`int`), `keys` (`list of string`).         |
| `redis.connect(opts)`                | Open a session; `AUTH` when `password` set, `SELECT` when `db > 0` (negative throws `"redis"`). |
| `redis.command(session, args)`       | Send any command (`list of string`); returns the raw `Reply`.         |
| `redis.commandBytes(session, args)`  | `command` for values that need not be UTF-8: the reply's values as `list of bytes` (a nil reply is `[]`, a nil element empty `bytes`; an array inside an array throws `"redis"`). |
| `redis.get(session, key)`            | `GET` - the string value, or `""` when the key is missing.            |
| `redis.set(session, key, value)`     | `SET`.                                                                 |
| `redis.getBytes(session, key)`       | `GET` returning raw `bytes` (byte-exact; empty when missing) - for a binary value. |
| `redis.setBytes(session, key, value)`| `SET` a raw `bytes` value byte-for-byte (a blob / compressed payload). |
| `redis.del(session, key)`            | `DEL` - number of keys removed (0 or 1).                              |
| `redis.exists(session, key)`         | `EXISTS` - `bool`.                                                    |
| `redis.incr(session, key)`           | `INCR` - the new value (`int`).                                       |
| `redis.decr(session, key)`           | `DECR` - the new value (`int`).                                       |
| `redis.keys(session, pattern)`       | `KEYS` - `list of string` matching a glob (production-unsafe; see below). |
| `redis.scan(session, cursor, pattern, count)` | `SCAN` - one `ScanResult` page (the production-safe walk).    |
| `redis.ping(session)`                | `PING` - the server's `"PONG"`.                                       |
| `redis.quit(session)`                | `QUIT` and close; does nothing on a closed session.                   |
| `redis.kvStore(session)`             | the session as a [`kvstore.Store`](kvstore.md) (`SET EX` / `GET` / `DEL` / `EXPIRE` or `PERSIST` / `SET NX EX` + `INCR`), the distributed backend for `session` and `ratelimit`; not on a subscribed session. |
| `redis.subscribe(session, channels)` | `SUBSCRIBE` to a `list of string` of channels; returns once the server confirmed it. |
| `redis.psubscribe(session, patterns)`| `PSUBSCRIBE` to a `list of string` of glob patterns; returns once confirmed. |
| `redis.unsubscribe(session, channels)` | `UNSUBSCRIBE` (`[]` leaves all channels); returns once confirmed.   |
| `redis.punsubscribe(session, patterns)` | `PUNSUBSCRIBE` (`[]` leaves all patterns); returns once confirmed. |
| `redis.publish(session, channel, message)` | `PUBLISH` - the number of subscribers that received it (`int`). |
| `redis.receiveMessage(session)`      | Block for the next `Message` push (pair with `spawn`).                |
| `redis.pipeline(session, commands)`  | Send `list of list of string`, read one `Reply` each (one round trip). |
| `redis.errorOf(reply)`               | The `RedisError` of an error `Reply` (one `pipeline` returned), to throw. |
| `redis.multi(session)`               | `MULTI` - begin a transaction.                                        |
| `redis.exec(session)`                | `EXEC` - run the queued commands; `list of Reply` (empty if aborted). |
| `redis.discard(session)`             | `DISCARD` - drop the queued transaction.                              |
| `redis.hset` / `hget` / `hgetAll` / `hdel` | Hash: `HSET` (new-field count), `HGET` (string), `HGETALL` (`map of string to string`), `HDEL` (removed count). |
| `redis.lpush` / `rpush` / `lrange` / `llen` / `lpop` | List: push (new length), `LRANGE start stop` (`list of string`, `0, -1` = all), `LLEN`, `LPOP` (string). |
| `redis.sadd` / `srem` / `smembers` / `sismember` / `scard` | Set: add / remove (count), `SMEMBERS` (`list of string`), `SISMEMBER` (`bool`), `SCARD` (`int`). |

`Options.security` is a [`transport.Security`](transport.md): `.None` (plaintext,
port 6379) or `.Tls` (implicit TLS, `rediss`); `.Starttls` is rejected (Redis has
no in-band upgrade). Needs `import "transport.j" as transport;`. `password` `""`
skips `AUTH`; `db` `0` (the server's default database) skips `SELECT`, and a
negative `db` throws `"redis"` before connecting. When a `user` is set alongside
`password`, `AUTH user password` (ACL) is sent; otherwise `AUTH password`. AUTH
sends the password as it is, so a non-empty `password` over `.None` is refused
(kind `"redis"`, before connecting) unless `host` is a loopback host
(`localhost`, `127.0.0.0/8`, `::1`) or `allowInsecureAuth` is `true`; use
`.Tls`, or set the opt-in for a server on a trusted network.

## The generic `command` and `Reply`

Every typed helper wraps `command`, which sends an arbitrary argument list and
returns the raw `Reply`; use it for any command without a helper:

```jennifer
def r as redis.Reply init redis.command($db, ["LPUSH", "queue", "job-1"]);
io.printf("list length now %d\n", $r.num);
def range as redis.Reply init redis.command($db, ["LRANGE", "queue", "0", "-1"]);
for (def item in $range.items) {
    io.printf("  %s\n", $item.str);
}
```

A `Reply` is walked by its `kind` and the matching field, the same shape a
[`json.Value`](../libraries/json.md) is walked with accessors:

| `kind`     | RESP source        | Read from    |
| ---------- | ------------------ | ------------ |
| `"string"` | `+simple` / `$bulk` | `.str`      |
| `"error"`  | `-ERR`             | `.str` (but see below) |
| `"int"`    | `:123`             | `.num`       |
| `"nil"`    | `$-1` / `*-1`      | (absent)     |
| `"array"`  | `*N`               | `.items` (a `list of Reply`) |

## Errors

A `-ERR` reply throws a catchable `redis.RedisError` (kind `"redis"`) at the
call site. Its `code` is the reply's first word - `ERR`, `WRONGTYPE`, `NOAUTH`,
`WRONGPASS`, `MOVED`, `LOADING`, `READONLY` - so a handler branches on it, not
on the text; a failure that is no error reply has `code` `""`:

```jennifer
try {
    redis.command($db, ["INCR", "greeting"]);   # greeting holds "hello"
} catch (e) {
    io.printf("redis said: %s\n", $e.message);  # ERR value is not an integer...
}
```

A failure that is no error reply has `code` `""`: a reply that breaks RESP2
framing (a bad integer or length, a length below `-1`, a bulk string not ending
in CRLF, a RESP3 or unknown type byte such as `HELLO 3` provokes), and a value
the string verbs cannot decode as UTF-8. Otherwise a network failure is the
underlying `net` error, a reply over a [limit](#timeouts-and-limits) kind
`"limit"`, and a server that closes the connection kind `"closed"`.

A failed read leaves the rest of its reply on the wire, where the next command
would read it as its own. So a timeout (of a read or a write), a cancelled task,
a malformed reply, a limit or a peer close **closes the session**: every later call on it (and on its copies and its
`kvStore`) throws kind `"closed"`; connect again. A non-UTF-8 value is read
whole first, so it throws without closing. A `receiveMessage` that times out
before any byte of a push arrived leaves the subscribed session open.

## Pub/Sub

`publish` sends a message on an ordinary connection and returns the number of
subscribers that received it. On the receiving side, `subscribe` /
`psubscribe` put a connection into **subscribed mode**, and `receiveMessage`
blocks for the next push:

```jennifer
# Subscriber (a dedicated connection).
def sub as redis.Session init redis.connect($opts);
redis.subscribe($sub, ["news", "weather"]);

# Publisher (an ordinary connection).
def n as int init redis.publish($db, "news", "hello");   # subscribers reached: 1

def msg as redis.Message init redis.receiveMessage($sub);
io.printf("[%s] %s\n", $msg.channel, $msg.payload);     # [news] hello
```

`subscribe`, `psubscribe`, `unsubscribe` and `punsubscribe` wait until the
server has acted on them: each sends its command followed by a `PING`, and
returns once the `PING`'s reply arrives (Redis answers a connection's commands
in order). So a message published after `subscribe` returns is delivered, and
none from a channel arrives after `unsubscribe` from it returns. A message that
arrives while one of them waits (the connection was already subscribed) is
kept, and `receiveMessage` returns it next, in the order the server sent it.
The queue is capped by two `Options` fields; one message more throws kind
`"limit"` and closes the session, whose queued messages can still be received:

| `Options` field | Default (`0`) | |
| --------------- | ------------- | - |
| `maxPending` | `redis.MAX_PENDING`, 65,536 messages | `math.MAX_INT` lifts it; the queue then stops at 262,144 messages (the channel ceiling) |
| `maxPendingBytes` | `redis.MAX_PENDING_BYTES`, 67,108,864 bytes (64 MiB) of payload | `math.MAX_INT` is unlimited |

A negative value makes `connect` throw kind `"redis"` before it dials.

A `Message` has `kind` (`"message"` for a channel push, `"pmessage"` for a
pattern push), `channel`, `pattern` (`""` for a plain message), and `payload`.
`receiveMessage` skips the `subscribe` / `unsubscribe` confirmation frames and
returns only real `message` / `pmessage` pushes; a server error reply throws a
catchable `RedisError` (kind `"redis"`, also from a subscribe call, e.g. for an
empty list), and a server that closes the connection, here or mid-reply in any
call, is the generic kind `"closed"`.

**A subscribed connection is restricted.** Once subscribed, the connection may
only run `(P)SUBSCRIBE` / `(P)UNSUBSCRIBE` / `PING` / `QUIT` until it is fully
unsubscribed - the server rejects any other command. Use a **separate**
connection for `publish` and normal commands. `unsubscribe($sub, [])` (an empty
list) leaves every channel; `punsubscribe($sub, [])` every pattern.

### The receive loop (with `spawn`)

`receiveMessage` is a plain blocking call - there are no handler callbacks.
The program opts into concurrency by wrapping the loop in its own `spawn`, so
it can keep working while messages arrive:

```jennifer
def worker as task of null init spawn {
    while (true) {
        def m as redis.Message init redis.receiveMessage($sub);
        handle($m.channel, $m.payload);
    }
};
```

The per-read idle timeout (`Session.timeoutMs`, milliseconds) bounds each wait:
lower it for a tighter poll and catch the `Error` a stalled read raises, or set
it to `math.MAX_INT` to block indefinitely.

Copies of a `Session` share its read state, so another task may `subscribe` or
`unsubscribe` on the session while the loop waits in `receiveMessage`: the
loop hands over the confirmation it reads and goes on waiting for messages.

## Pipelining

`pipeline` sends several commands in one write and reads exactly one reply per
command, so N commands cost a single network round trip instead of N:

```jennifer
def replies as list of redis.Reply init redis.pipeline($db, [
    ["SET", "a", "1"],
    ["INCR", "a"],
    ["GET", "a"],
]);
io.printf("a is now %s\n", $replies[2].str);   # 2
```

Unlike `command`, `pipeline` does **not** throw on a `-ERR` reply - a pipeline
can mix succeeding and failing commands, so each command's outcome is returned
in order and the caller inspects each `Reply` (an error reply has
`kind == "error"`); `redis.errorOf(reply)` is the `RedisError` `command`
would have thrown for it.

## Transactions

`multi` / `exec` / `discard` wrap `MULTI` / `EXEC` / `DISCARD`. Commands issued
between `multi` and `exec` are **queued** (each replies `+QUEUED`); `exec` runs
them atomically and returns one `Reply` per queued command, in order:

```jennifer
redis.multi($db);
redis.command($db, ["SET", "counter", "10"]); # +QUEUED
redis.command($db, ["INCR", "counter"]);      # +QUEUED
def results as list of redis.Reply init redis.exec($db);
io.printf("counter is %d\n", $results[1].num);   # 11
```

An aborted transaction (a `nil` `EXEC` reply) yields an empty list. `discard`
drops the queued commands without running them.

## `scan` vs `keys`

`keys` returns every match in one shot, but it **blocks the whole server**
while it walks the keyspace - fine for a small dev database, unsafe in
production. `scan` is the cursor-based iterator: it returns a page of keys and
the next cursor, so the server stays responsive. Start at cursor `0` and repeat
until the returned cursor is `0` again:

```jennifer
def cursor as int init 0;
repeat {
    def page as redis.ScanResult init redis.scan($db, $cursor, "user:*", 100);
    for (def k in $page.keys) {
        io.printf("%s\n", $k);
    }
    $cursor = $page.cursor;
} until ($cursor == 0);
```

Pass `pattern` `""` to skip the `MATCH` filter and `count` `0` to skip the
`COUNT` per-page hint (`COUNT` is advisory - a page may hold more or fewer
keys, and an empty page with a non-zero cursor is normal).

## Binary values: `setBytes` / `getBytes`

`get` / `set` speak **text**: RESP bulk lengths are byte counts, but the string
verbs decode a value as UTF-8, which is exact for keys, JSON payloads, and
counters, and **throws** on a non-UTF-8 value. For an arbitrary **binary** value - a serialized blob, a compressed payload, an image -
use `setBytes(session, key, value)` (a `bytes` value sent byte-for-byte) and
`getBytes(session, key)` (`bytes`, never decoded):

```jennifer
redis.setBytes($db, "blob", $rawBytes);             # any bytes, exact
def back as bytes init redis.getBytes($db, "blob"); # round-trips byte-for-byte
```

`getBytes` returns empty `bytes` for a missing key (use `exists` to tell that
from an empty value). The typed hash / list / set helpers are string-valued; for
a binary field / element / member, build the command with `command` and the same
byte-encoding the `setBytes` path uses, or store the blob at a plain key.

## Testing

The protocol logic - the RESP command encoder (text and the byte-exact
`encodeCommandBytes`), the simple-string / error / integer / bulk / nil /
array decoder against a local listener (including incomplete, leftover and
malformed replies), the session closed after a failed read, the
pub/sub command builders, the `message` / `pmessage` push classifier, the
pipeline encoder, and the SCAN reply reader - is unit-tested in the overlay
(`modules/redis_test.j`), as are, against in-process fake servers, a multi-MiB
reply, the reply cap, and the subscribe calls' wait for their confirmation. The
networked session, pub/sub delivery, pipelining, transactions, SCAN, the binary
`setBytes` / `getBytes` round-trip, and the typed hash / list / set helpers are
covered end to end by in-process RESP servers in
the Go test suite (`TestRedisCommands`, `TestRedisBinaryAndTyped`), so they run
in CI without a Redis install.

## Out of scope

- **A working subset**, not the full command set: strings, counters, keys,
  hashes, lists, sets, pub/sub, pipelining, transactions, and SCAN, plus the
  generic `command` for the rest (sorted sets, streams, ...).
- **RESP2 only, no RESP3.** Pub/sub pushes are read from the same connection
  as replies (the RESP2 model), not over a RESP3 out-of-band push channel.
- **No connection pool.** One `Session` is one connection; a subscribed
  connection needs its own session, separate from the one issuing `publish`
  and ordinary commands.
- **`rediss` TLS** rides `net`'s default certificate verification.

## Timeouts and limits

The initial connect is bounded by a connection-establishment timeout, so a slow
or unreachable server fails the dial instead of blocking. A single reply over
one of these limits is kind `"limit"`, thrown as soon as the header that
declares it is read, so a hostile server cannot make the program allocate
without bound:

| One reply | Limit |
| --------- | ----- |
| Size | 64 MiB |
| Values, those in nested arrays and the arrays included | 1,048,576 |
| Arrays inside arrays | 32 deep |
| A simple string, an error or a length line | 64 KiB |

A reply is read in time linear in its size (a 16 MiB value in tens of
milliseconds). Read a larger collection in parts (`LRANGE` with bounds, `HSCAN`,
`SSCAN`).

Every read, and every 64 KiB written, carries an idle timeout (default 30 s) so
a hung server fails with a catchable error instead of blocking the caller. `connect` sets
`Session.timeoutMs` (milliseconds); lower it for a tighter bound. `0` is the
default, `math.MAX_INT` no deadline, and a negative value throws `"redis"`
before the command is sent:

```jennifer
def s as redis.Session init redis.connect($opts);
$s.timeoutMs = 5000;   # fail a read that stalls for 5 s
```

A server that keeps sending a byte now and then never stalls. `deadlineMs`
(`Options`, then `Session`) bounds a call as a whole, from its start to the end of
its reply, `connect` with its `AUTH` and `SELECT` included; past it kind
`"timeout"`, and the session is closed. `0` (the default) and `math.MAX_INT` are
none, a negative value throws `"redis"`. `receiveMessage` counts from the first
byte of a message, not the wait for it. The wait of a blocking command (`BLPOP`)
does count: set a longer `deadlineMs` for it.

## See also

- [json.md](../libraries/json.md) - the same accessor-walked-reply shape.
- [net.md](../libraries/net.md) - the transport `redis` builds on.
- [kvstore.md](kvstore.md) - the backend selector `kvStore` plugs into.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Dynamic workloads: autoscaling Resque workers with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/autoscale/) | reading Resque queue lengths and the oldest job from Redis |
| [Key-value stores: kv, Redis and memcached](https://academy.jennifer-lang.dev/talks/mplx/key-value/) | strings, counters, hashes, pipelines, transactions and pub/sub |

## API reference

Every exported function, struct and constant of `redis`, with its signature, generated
from the module's doc comments: [the `redis` API reference](../api/redis.md).
