# `transport` - shared connection-security mode

Import with `import "transport.j" as transport;`. The connection **security
mode** shared by the socket clients `smtp`, `pop`, `imap`, `ldap`, `redis`,
`amqp` and `mqtt`: one typed value instead of a string `security` field per
module, so a typo is a compile-time error, not a silent plaintext downgrade.
Pure `.j` (an enum, three helpers and a constant); runs on **both** binaries.

```jennifer
import "transport.j" as transport;
import "smtp.j" as smtp;

def o as smtp.Options init smtp.Options{
    host: "smtp.example.com", port: 587,
    security: transport.Security.Starttls,
    clientName: "me", user: "u", pass: "p", allowInsecureAuth: false};
```

## The `Security` enum

`transport.Security` has three variants:

| Variant | Meaning |
| ------- | ------- |
| `Security.None` | Plaintext - no encryption. |
| `Security.Tls` | Implicit TLS negotiated on connect (SMTPS / POP3S / IMAPS / rediss / AMQPS / mqtts). |
| `Security.Starttls` | Connect in plaintext, then upgrade in-band (SMTP STARTTLS, POP3 STLS, IMAP STARTTLS). |

The **zero value** is `Security.None` (the first variant), so a zero-value
`Options` is plaintext.

Only the protocols with an in-band upgrade command accept `Starttls`: `smtp`,
`pop`, `imap` and `ldap`. `redis`, `amqp`, and `mqtt` have no such command and **reject**
`Security.Starttls` with a catchable `Error` instead of falling back to
plaintext; use `Security.Tls` for the TLS-on-connect port.

## Helpers

| Call | Returns | |
| ---- | ------- | - |
| `transport.encrypted(s)` | `bool` | `true` for `Tls` / `Starttls`, `false` for `None` |
| `transport.isLoopback(host)` | `bool` | `true` for `localhost`, `127.0.0.0/8` and `::1` (also `[::1]`); no name is resolved |

`smtp`, `pop`, `imap` and `ldap` use `encrypted` to refuse sending credentials over a `None`
connection unless `allowInsecureAuth` is set. `smtp`, `pop`, `imap`, `ldap`,
`redis`, `amqp`, `mqtt` and `zmq` exempt a host that `isLoopback` accepts, where
nothing crosses a network.

## Received-data cap

`transport.MAX_RECEIVED_BYTES` (64 MiB) is the tree-wide ceiling on a single
received payload, and `transport.checkReceiveSize(n, what)` enforces it: it
raises a catchable `Error{kind: "limit"}` naming `what` when `n` is over the cap,
and kind `"transport"` when it is negative (a malformed declared size). A wire
client calls it on a peer-declared body / literal size before reading, and on an
accumulating buffer's length inside a read loop, so a hostile or desynced server
cannot force an unbounded allocation, and every client caps identically.

```jennifer
import "transport.j" as transport;

def bodySize as int init 4096;                                # as the peer declared it
transport.checkReceiveSize($bodySize, "amqp message body");   # throws if > 64 MiB
```

## Whole-call deadline

An idle timeout bounds a stall; a peer that keeps sending a byte now and then never
stalls. The clients' `deadlineMs` bounds the call as a whole, and these two calls
turn it into the socket timeouts of the steps:

| Call | Returns | |
| ---- | ------- | - |
| `transport.deadlineIn(ms)` | `Deadline` | the deadline `ms` milliseconds from now; none for `0` and `math.MAX_INT`; negative throws `"transport"` |
| `transport.timeLeft(by, timeoutMs, what)` | `int` | how long the next read or write may wait: `timeoutMs` or what is left, whichever is less (`0` = no limit). Past the deadline it throws kind `"timeout"`, naming `what` |

```jennifer
use net;
import "transport.j" as transport;

func readBoth(conn as net.Conn) {
    def by as transport.Deadline init transport.deadlineIn(10000);
    net.setReadDeadline($conn, transport.timeLeft($by, 3000, "myclient"));
    def head as bytes init net.readN($conn, 4);
    net.setReadDeadline($conn, transport.timeLeft($by, 3000, "myclient"));
    return net.readN($conn, $head[3]);
}
```

## Why a separate module

The security mode is the one field shared verbatim across every socket client, so
it lives in one place instead of seven sibling enums. Jennifer has no
re-export, so a program that builds a client `Options` imports `transport`
alongside the client module.

## See also

- [smtp.md](smtp.md) / [pop.md](pop.md) / [imap.md](imap.md) - the mail clients (support all three modes).
- [redis.md](redis.md) / [amqp.md](amqp.md) / [mqtt.md](mqtt.md) - the store / broker clients (None / Tls).
- [ldap.md](ldap.md) - the LDAP client (None / Tls / Starttls).
- [net.md](../libraries/net.md) - the TLS transport underneath.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Email with Jennifer: SMTP, IMAP and POP3](https://academy.jennifer-lang.dev/talks/mplx/email/) | TLS and STARTTLS settings for SMTP, IMAP and POP3 |

## API reference

Every exported function, struct and constant of `transport`, with its signature, generated
from the module's doc comments: [the `transport` API reference](../api/transport.md).
