# `snmp` - SNMP v1 / v2c client

Import with `import "snmp.j" as snmp;`. An SNMP manager (client) that queries an
agent over UDP: `get`, `getNext`, `set`, and subtree `walk`, with community-string
authentication. The wire messages are ASN.1 BER, built and parsed with the
[`asn1`](../libraries/asn1.md) library; the transport is [`net`](../libraries/net.md)
UDP. Needs the default `jennifer` binary (`net`).

```jennifer
import "snmp.j" as snmp;
use io;

def c as snmp.Client init snmp.client("192.0.2.10", "public");
def vbs as list of snmp.Varbind init snmp.get($c, ["1.3.6.1.2.1.1.1.0"]);
io.printf("%s = %s\n", $vbs[0].oid, $vbs[0].value);   # sysDescr

# Walk a subtree.
for (def vb in snmp.walk($c, "1.3.6.1.2.1.1")) {
    io.printf("%s [%s] %s\n", $vb.oid, $vb.type, $vb.value);
}
```

Runnable: [`examples/modules/snmp_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/snmp_demo.j).

## Client

A `Client` has `address` (`"host:port"`), `community`, `version`, `timeoutMs`
(per attempt: 0 = 2000, `math.MAX_INT` = none, negative throws `"snmp"`), `retries` (extra attempts after the first) and
`maxWalkRows` (0 or less: the 400000 default, so a literal without it walks
like `client`), `maxWalkBytes` (0: 64 MiB, `math.MAX_INT` = unlimited, negative
throws `"snmp"`).

| Call | Returns | |
| ---- | ------- | - |
| `snmp.client(host, community, o?)` | `Client` | A client; an `snmp.Options` sets port, version, timing and walk cap (left out: port 161, SNMP v2c, 2s timeout, 1 retry). |

`host` is a host name or IP address without a port; an IPv6 literal (`"::1"`
or `"[::1]"`) is bracketed before the port is added. A host that carries a
port (`"192.0.2.10:1161"`, `"[::1]:161"`) throws `"snmp"`: the port goes in
`Options.port`.

| `Options` field | Default | |
| --------------- | ------- | - |
| `port` | 161 | the agent's UDP port, 1 to 65535; `0` throws `"snmp"` |
| `version1` | `false`: v2c | `true` speaks SNMP v1 |
| `timeoutMs` | `0`: 2000 | the receive timeout per attempt, in milliseconds; `math.MAX_INT` = none |
| `attempts` | `0`: 2 | requests sent before a timeout, the first included (1 = no retry) |
| `maxWalkRows` | `0`: 400000 | the most rows `walk` returns; `math.MAX_INT` = unlimited |
| `maxWalkBytes` | `0`: 64 MiB | the most bytes of OIDs and rendered values `walk` returns; `math.MAX_INT` = unlimited |

A negative field, or a `port` outside 1 to 65535, throws `"snmp"`.

Constants: `snmp.VERSION1` (`0`) and `snmp.VERSION2C` (`1`), the values
`Client.version` and `snmp.agent` take. v2c is the default; many older or
embedded devices (some printers, sensors) answer **v1 only** - if a query times
out, try `snmp.Options{version1: true, ...}`.

## Requests

Each call sends one PDU and returns the response bindings.

| Failure | Thrown |
| ------- | ------ |
| the agent reports an error status | `snmp.SnmpError`, kind `"snmp"`, with `errorStatus` (2 noSuchName, 6 noAccess, ...), its name as `statusName`, and the 1-based `errorIndex` of the varbind at fault (0 / `""` for other failures) |
| a malformed reply, a binding whose `number` is out of its type's range, or a reply that does not answer the request (below) | `snmp.SnmpError`, kind `"snmp"` |
| no answer within `timeoutMs`, after `retries` extra attempts | `Error`, generic kind `"timeout"` |
| a `walk` of more than `maxWalkRows` rows (400000 by default) or `maxWalkBytes` bytes (64 MiB) | `Error`, kind `"limit"` |
| a socket failure (an unresolvable address, a bind failure) | `net.NetError`, kind `"net"` |

| Call | Returns | |
| ---- | ------- | - |
| `snmp.get(c, oids)`       | `list of Varbind` | GET the given OIDs (a `list of string`). |
| `snmp.getNext(c, oids)`   | `list of Varbind` | GETNEXT: the binding lexically after each OID. |
| `snmp.set(c, varbinds)`   | `list of Varbind` | SET the bindings (build them with `intVar` / `stringVar` / `oidVar`); returns the agent's echo. |
| `snmp.walk(c, rootOid)`   | `list of Varbind` | Repeated GETNEXT from `rootOid` until the OID leaves the subtree or the agent signals the end of its MIB (`endOfMibView`; on v1 a `noSuchName` error at index 1, RFC 1157's end-of-MIB answer). |

A reply that carries the request's id is checked before its bindings are
returned: it must carry the client's community, and, unless it reports an
error status, one binding per requested OID, in order. For GET and SET each
binding names the requested OID; for GETNEXT a strictly greater one, or the
requested OID marked `endOfMibView`. Anything else throws `"snmp"`, so an empty
GETNEXT reply or one that does not advance fails a `walk` instead of ending it
early.

## Bindings

A returned `Varbind` carries the `oid`, the SNMP value `type`, a string `value`
rendering, and `number` (the integer for a numeric type, else `0`):

| `type` | `value` | `number` |
| ------ | ------- | -------- |
| `integer`      | decimal string | the value |
| `octetString`  | UTF-8 text if all printable, else `0x`-prefixed hex | `0` |
| `oid`          | dotted OID | `0` |
| `null`         | `""` | `0` |
| `counter32` / `gauge32` / `timeTicks` / `counter64` | decimal string (or `0x`-hex if `>= 2^63`) | the value (`0` if it exceeds int64) |
| `ipAddress`    | dotted `a.b.c.d` | `0` |
| `opaque`       | hex | `0` |
| `noSuchObject` / `noSuchInstance` / `endOfMibView` | `""` | `0` |

The unsigned types are range-checked both ways: `counter32`, `gauge32` and
`timeTicks` hold 0..2^32-1, `counter64` 0..2^64-1. A received value outside that
range (BER-negative, or too long) is a malformed reply, and building
(`varbind`, `agent`) or sending a binding whose `number` is outside it throws an
`SnmpError` (kind `"snmp"`). A received `counter64` from 2^63 on is sent as it is
when the binding is used again.

For a SET, build typed bindings:

| Call | Builds |
| ---- | ------ |
| `snmp.intVar(oid, n)`      | an `INTEGER` binding |
| `snmp.stringVar(oid, s)`   | an `OCTET STRING` binding |
| `snmp.oidVar(oid, target)` | an `OBJECT IDENTIFIER` binding |
| `snmp.varbind(oid, type, value, number)` | a binding of any type above |

## Agent (server)

The module is also an **agent** (server): it answers GET / GETNEXT / SET for a
MIB you supply: a hardware simulator for testing an SNMP tool, a
self-contained example (no external device), or a way to expose your own app's
metrics to an SNMP-native monitoring system.

```jennifer
import "snmp.j" as snmp;
use channel;
use net;
use task;

# A MIB: one binding per OID, any SNMP value type.
def a as snmp.Agent init snmp.agent("public", snmp.VERSION2C, [
    snmp.stringVar("1.3.6.1.2.1.1.1.0", "Jennifer SNMP agent"),
    snmp.varbind("1.3.6.1.2.1.1.3.0", "timeTicks", "", 424242),
    snmp.intVar("1.3.6.1.2.1.1.7.0", 72)
]);

# Serve on a loopback socket in a spawned task, then query it.
def sock as net.UDPSocket init net.listenUDP("127.0.0.1:16161");
def stop as channel of bool init channel.make(1);
def server as task of null init spawn { snmp.serveOn($a, $sock, $stop); };
def o as snmp.Options;
$o.port = 16161;
$o.attempts = 4;
def c as snmp.Client init snmp.client("127.0.0.1", "public", $o);
snmp.get($c, ["1.3.6.1.2.1.1.1.0"]);      # -> "Jennifer SNMP agent"
channel.send($stop, true);                # graceful shutdown ...
task.wait($server);                       # ... then join the agent
```

| Call | Returns | |
| ---- | ------- | - |
| `snmp.agent(community, version, bindings)` | `Agent` | Build an agent (`version` `snmp.VERSION1` or `snmp.VERSION2C`, anything else throws `"snmp"`) from a `list of Varbind` MIB (build entries with `varbind` / `intVar` / `stringVar` / `oidVar`), in any order. A malformed OID, two bindings with the same OID, or one that cannot be sent (an unknown `type`, a malformed address, a number out of range) throws `"snmp"`. |
| `snmp.serve(a, address)`  | *(blocks)* | Bind `address` (`":161"`) and serve forever. Run as the program's main loop, or in a `spawn`. |
| `snmp.serveOn(a, socket, stop)` | *(blocks)* | Serve on an already-bound `net.UDPSocket` until shut down (bind first, then `spawn` this, to avoid a start-up race). Stop it with `channel.send(stop, true)` on a `channel of bool` (capacity >= 1); the loop returns within ~250 ms, so `task.wait` the handle for a graceful join. |

The agent answers **GET** (a missing OID is a v2c `noSuchObject` exception, or a
v1 `noSuchName` error-status), **GETNEXT** (the next OID in numeric order - so
`walk` works; past the end is `endOfMibView`, or on v1 `noSuchName`), and
**SET** (replaces the value of an existing binding, octet for octet). A SET that
cannot be done changes nothing:

| SET error | v2c | v1 |
| --------- | --- | -- |
| an OID the MIB does not hold | `noCreation` (11) | `noSuchName` (2) |
| a value of no SNMP object type | `wrongType` (7) | `badValue` (3) |

A request with the wrong community, or a
malformed datagram, is dropped silently, as a real agent does.

> **Security.** Like any SNMP agent, this one is a UDP responder: a request can
> elicit a larger response (amplification), and the reply goes to the datagram's
> source address, which can be spoofed (reflection). The community string is
> plaintext (v1 / v2c has no real authentication). Treat the agent as a simulator
> / test tool or an internal-metrics endpoint - **do not expose it on an untrusted
> network** without a firewall or source allowlist in front of it.

Runnable:
[`examples/modules/snmp_agent_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/snmp_agent_demo.j)
runs an agent and a client in one process.

## Scope

- **SNMP v1 / v2c only**, no SNMPv3 / USM (user-based security). v1 / v2c has
  no privacy or integrity: the community travels in plaintext, and a response
  is matched only by request-id (a random 31-bit value), not by source address,
  so a network-level observer can read the community and a well-placed attacker
  can spoof a reply. A datagram that is not a Response with the request's id
  (junk, a late reply, a guess) is skipped, up to 64 per attempt, rather than
  failing the call. Treat the community as a filter, not a secret.
- **`number` is `int64`-bounded**, so a `Counter64` (or other unsigned type)
  whose value is `>= 2^63` is returned as a `0x`-prefixed hex `value` with
  `number` `0`, rather than a wrong negative number.
- **No MIB compiler.** OIDs are dotted numeric strings, and values are returned
  by SNMP type, not resolved to named objects.
- **The agent** answers GET / GETNEXT / SET but sends no traps / notifications
  and does not implement GETBULK (`walk` uses GETNEXT). `serve` / `serveOn`
  sort the MIB by OID once when they start, so a GET or GETNEXT is a binary
  search and a walk of the whole MIB is O(n log n) (5000 rows in about 3 s
  over loopback). Every OID in the MIB is **writable** by a client with the
  community; leave out of the bindings any OID you do not want settable.

## See also

The [`asn1`](../libraries/asn1.md) library (the BER/DER codec underneath) and
[`net`](../libraries/net.md) (the UDP transport); the module [index](index.md).

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Network toolbox: SNMP, NTP, LDAP and IP addresses](https://academy.jennifer-lang.dev/talks/mplx/nettools/) | get, walk, bandwidth from two samples and a small agent |

## API reference

Every exported function, struct and constant of `snmp`, with its signature, generated
from the module's doc comments: [the `snmp` API reference](../api/snmp.md).
