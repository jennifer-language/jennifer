# `ntp` - SNTP network-time client

Import with `import "ntp.j" as ntp;`. Query a time server over UDP and get back
its time plus the local clock **offset** and round-trip **delay**. A one-shot
**SNTP** client (RFC 4330 / 5905): it speaks the standard NTP wire protocol
(the 48-byte packet on port 123) but does not discipline the clock or run as a
daemon. It reports the measurement; acting on it is the caller's job. Needs the default `jennifer` binary (`net`).

```jennifer
import "ntp.j" as ntp;
use io; use time;

def r as ntp.Result init ntp.query("pool.ntp.org");
io.printf("server time: %s  offset: %d ms\n", time.iso($r.serverTime), time.milliseconds($r.offset));
```

Runnable: [`examples/modules/ntp_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/ntp_demo.j).

## Result

| Field | Type | |
| ----- | ---- | - |
| `serverTime` | `time.Time` | the server's transmit time |
| `offset` | `time.Duration` | local clock offset (server minus local) |
| `delay` | `time.Duration` | measured round-trip delay |

`offset` is computed from the four SNTP timestamps as
`((T2 - T1) + (T3 - T4)) / 2` and `delay` as `(T4 - T1) - (T3 - T2)`, where T1/T4
are the local send/receive instants and T2/T3 are the server's receive/transmit
timestamps. A positive `offset` means the local clock is behind the server.

## Query

| Call | Returns | |
| ---- | ------- | - |
| `ntp.query(host, o?)` | `Result` | query, with an `ntp.Options` port and timeout; left out, port 123 and a 5-second timeout. `queryWith` is a deprecated alias, removed in 0.32.0 |

`host` is a host name or IP address without a port; an IPv6 literal (`"::1"`
or `"[::1]"`) is bracketed before the port is added. A host that carries a
port (`"time.example.net:123"`, `"[::1]:123"`) throws `"ntp"`: the port goes
in `Options.port`.

| `Options` field | Default | |
| --------------- | ------- | - |
| `port` | 123 | the server's UDP port, 1 to 65535; `0` throws `"ntp"` |
| `timeoutMs` | `0`: 5000 | how long the query may take, name lookup included, in milliseconds; `math.MAX_INT` = no deadline, negative throws `"ntp"` |

A name is resolved before the request's timestamp is taken, so a slow lookup does
not show up in `offset` or `delay`. The first IPv4 address is queried, else the
first IPv6 one.

| Failure | Thrown |
| ------- | ------ |
| no reply, or no resolved name, within the timeout | `Error`, generic kind `"timeout"` |
| an unsound or unsynchronised reply, a Kiss-o'-Death; a host carrying a port, a `port` outside 1 to 65535, a negative `timeoutMs` | `ntp.NtpError`, kind `"ntp"` |
| 64 stray datagrams | `Error`, generic kind `"limit"` |
| a socket failure (an unresolvable host) | `net.NetError`, kind `"net"` |
| the task was cancelled | kind `"cancelled"` |

`NtpError` carries `kind`, `message` and `kissCode`: a Kiss-o'-Death's
four-letter code (RFC 5905 7.4), `""` for any other failure. `RATE` means poll
less often; `DENY` or `RSTR` mean stop querying that server.

A reply is checked as RFC 4330 asks: its originate timestamp must echo the
request's transmit timestamp, the mode must be server or broadcast, a stratum-0
Kiss-o'-Death is an error naming its code (checked first, since ntpd sends it
with leap indicator 3), the server must be synchronised (leap indicator not
3, stratum below 16), and the receive and transmit timestamps must be set. A datagram that does not answer this request (shorter than 48 bytes, or a
different originate timestamp: a late reply to another query, a blind spoof) is
discarded and the query keeps waiting until its deadline; after 64 such
datagrams it fails with kind `"limit"`. Timestamps past the February 2036 NTP
rollover decode correctly.

## Scope

- **Query, not discipline.** This measures the offset and hands it back; it does
  not step or slew the system clock (that is the OS / a daemon's job), and it
  does no server selection or filtering. A Kiss-o'-Death is reported, not
  retried; honour `RATE` by backing off.
- **One server per call.** Poll several servers and combine the results yourself
  to guard against a single bad source.
- **No authentication.** Plain SNTP; no symmetric-key or NTS-secured exchange.

## See also

- [net.md](../libraries/net.md) - the UDP surface (`listenUDP` / `sendTo` /
  `recvFrom` / `setReadDeadline`) the client is built on.
- [time.md](../libraries/time.md) - the `time.Time` / `time.Duration` the result
  is expressed in.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Network toolbox: SNMP, NTP, LDAP and IP addresses](https://academy.jennifer-lang.dev/talks/mplx/nettools/) | querying a server and warning on clock drift |

## API reference

Every exported function, struct and constant of `ntp`, with its signature, generated
from the module's doc comments: [the `ntp` API reference](../api/ntp.md).
