# `mqtt` - an MQTT 3.1.1 pub/sub client

Import with `import "mqtt.j" as mqtt;`. An **MQTT 3.1.1** publish/subscribe
client over the `net` library. MQTT packets are a 1-byte fixed header, a
variable remaining-length integer, then a length-prefixed payload; the module
builds and parses them with Jennifer's bitwise operators (`& | ^ ~ << >>`) and
`bytes`. It does QoS 0 and QoS 1
publish/subscribe (a synchronous PUBACK handshake), retained messages, a
Last-Will registered in the CONNECT, and `reconnect` for session resumption.
Because it uses `net`, this module needs the default **`jennifer`** binary.

> **On `jennifer-tiny`:** "needs the default `jennifer` binary" refers to the
> **stock** tiny build, which ships without a network driver - not a TinyGo
> limitation. A `jennifer-tiny` rebuilt with a network stack runs this module
> too; see the
> [note on `net` and TinyGo](../technical/tinygo.md#net-on-tinygo-is-a-build-choice-not-a-hard-limit).

```jennifer
use encoding;
use io;
import "mqtt.j" as mqtt;
import "transport.j" as transport;

def c as mqtt.Client init mqtt.connect(mqtt.Options{host: "127.0.0.1",
    port: 1883, clientId: "demo", keepaliveSec: 30,
    security: transport.Security.None, username: "", password: ""});
$c = mqtt.subscribe($c, "sensors/temp");
mqtt.publish($c, "sensors/temp", "21.5");
def m as mqtt.Message init mqtt.receive($c);
io.printf("%s -> %s\n", $m.topic, encoding.decode("utf-8", $m.payload));
mqtt.disconnect($c);
```

`subscribe` / `subscribeQos1` return an updated `Client` (they record the
subscription so `reconnect` can restore it), so reassign the result:
`$c = mqtt.subscribe($c, ...)`. A `Client` stays value-semantic - copies share
the socket handle and the queue of messages that arrived during an ack wait
(below), but each carries its own settings and subscription list.

Runnable: [`examples/modules/mqtt_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/mqtt_demo.j).

## Surface

A client is stateful: `connect`, subscribe / publish / receive, `disconnect`.

| Call / type                          | Notes                                                                 |
| ------------------------------------ | --------------------------------------------------------------------- |
| `mqtt.Options`                       | `host`, `port` (1 to 65535, no default; outside it `connect` throws kind `"mqtt"` before connecting), `clientId`, `keepaliveSec` (0 to 65535), `security`, `username`, `password`, `will`, `resumeSession`, `maxPending`, `maxPendingBytes`, `allowInsecureAuth` (default `false`). |
| `mqtt.Will`                          | A Last-Will: `topic` (`""` disables it), `payload` (bytes), `qos`, `retain`. |
| `mqtt.Subscription`                  | A tracked subscription: `topic`, `qos` (the granted QoS).             |
| `mqtt.Client`                        | A live connection (from `connect`), carrying the settings and tracked subscriptions `reconnect` needs, and the queue of messages that arrived during an ack wait. |
| `mqtt.Message`                       | A received message: `topic` (string), `payload` (bytes).              |
| `mqtt.connect(opts)`                 | Open a connection (with `opts.will` and `opts.resumeSession`), send CONNECT, check the CONNACK. |
| `mqtt.reconnect(client)`             | Re-dial, re-CONNECT with the stored settings, re-subscribe the tracked routes; returns a fresh `Client`. |
| `mqtt.subscribe(client, topic)`      | Subscribe at QoS 0, wait for the SUBACK, track it; returns an updated `Client`. |
| `mqtt.subscribeQos1(client, topic)`  | Subscribe requesting QoS 1 (parses the granted QoS), track it; returns an updated `Client`. |
| `mqtt.publish(client, topic, message, opts?)` | Publish a UTF-8 text message, at QoS 0 (fire and forget) unless `opts` says otherwise. |
| `mqtt.publishBytes(client, topic, payload, opts?)` | Publish a raw `bytes` payload. |
| `mqtt.PublishOptions` | `qos` 0 (default) or 1 (block for the matching PUBACK; another value is an `MqttError`), `retain` (default false). |
| `mqtt.receive(client)`               | Return the oldest queued message, else block until the next one arrives; returns a `Message` (PUBACKs a QoS-1 PUBLISH first). |
| `mqtt.poll(client, timeoutMs)`       | Return the oldest queued message, else poll up to `timeoutMs` ms (0: only a packet already there; negative is an `MqttError`); returns a `list of Message` of length 0 or 1 (PUBACKs a QoS-1 PUBLISH first). |
| `mqtt.ping(client)`                  | Send a PINGREQ keepalive (fire and forget).                            |
| `mqtt.disconnect(client)`            | Send DISCONNECT and close; does nothing on a closed connection.        |

`Options.security` is a [`transport.Security`](transport.md): `.None` (plaintext,
port 1883) or `.Tls` (implicit TLS, `mqtts`, port 8883); `.Starttls` is rejected
(MQTT has no in-band upgrade). Needs `import "transport.j" as transport;`.
`username` / `password` `""` omit the CONNECT credentials. CONNECT carries them
as they are, so a non-empty `username` or `password` over `.None` is refused
(kind `"mqtt"`, before connecting) unless `host` is a loopback host (`localhost`,
`127.0.0.0/8`, `::1`) or `allowInsecureAuth` is `true`. A `password` without a
`username` is refused as well (MQTT 3.1.1 does not allow it). A non-empty
`clientId` identifies the session to the broker. The zero `will` and
`resumeSession` (below) give a clean session with no Last-Will;
`maxPending` / `maxPendingBytes` set the queue caps (below).

## QoS 1: the PUBACK handshake

`publish` / `publishBytes` with `PublishOptions{qos: 1}` sends a PUBLISH with a
packet identifier, then blocks until the broker returns the matching **PUBACK**
(at-least-once delivery). If no PUBACK arrives within the wait window the
message is re-sent with the **DUP** (duplicate-delivery) flag set and the same
packet id, for at most 5 attempts 5 s apart; if none is acknowledged it
throws an `MqttError` (kind `"mqtt"`). Each publish (and each SUBSCRIBE) takes
the client's next packet id, 1 to 65535 and round again, shared by every copy
of the `Client`; the broker de-duplicates a re-sent PUBLISH by that id. A PUBACK
or SUBACK for another id (the late ack of an earlier, timed-out call) is
skipped, so it never completes the call waiting now.

On the receive side, `subscribeQos1(client, topic)` asks the broker for QoS 1
and records the QoS it **granted** (parsed from the SUBACK - a broker may
downgrade to QoS 0, or reject with `0x80`; a grant above the QoS asked for is
an `MqttError`). When a QoS-1 PUBLISH then arrives,
`receive` / `poll` send its PUBACK **before** returning the `Message`, so the
broker considers it delivered. At QoS 0 a publish is fire-and-forget, and a QoS-0 PUBLISH is returned without any acknowledgement.

```jennifer
$c = mqtt.subscribeQos1($c, "commands/#");
mqtt.publish($c, "commands/reboot", "now",
    mqtt.PublishOptions{qos: 1});                    # blocks for the PUBACK
def m as mqtt.Message init mqtt.receive($c);         # the queued message
```

### Messages that arrive during an ack wait

A broker does not hold back traffic while the client waits for an ack: the
message a QoS 1 publish sends to a topic the client subscribes to (as above), or
any message on an earlier subscription, can arrive before the PUBACK or SUBACK.
A QoS 1 publish, `subscribe` and `subscribeQos1` acknowledge such a PUBLISH
(QoS 1) and queue it on the `Client`; the next `receive` / `poll` returns the
queued messages first, in arrival order, before reading the socket. The queue is
shared by every copy of the `Client` (like the socket), so it does not matter
which copy the next `receive` gets, and `reconnect` moves what is still queued
to the new `Client`. It holds at most `opts.maxPending` messages and
`opts.maxPendingBytes` of payload: one more during a single wait throws kind
`"limit"` before its PUBACK, so the broker keeps a QoS-1 message the client
could not take.

| `Options` field | Default (`0`) | |
| --------------- | ------------- | - |
| `maxPending` | `mqtt.MAX_PENDING`, 1000 messages | `math.MAX_INT` lifts it; the queue then stops at 262,144 messages (the channel ceiling) |
| `maxPendingBytes` | `mqtt.MAX_PENDING_BYTES`, 67,108,864 bytes (64 MiB) | `math.MAX_INT` is unlimited |

Any positive value is the cap. A negative value makes `connect` throw an
`MqttError` (kind `"mqtt"`) before it dials.

### One client in several tasks

Tasks may share a `Client`: a `receive` or `poll` loop in one, publishes and
subscribes in another. One task at a time reads the socket, a packet per turn,
and hands an ack to the call that waits for it, so a QoS 1 publish returns as
soon as its PUBACK arrives even while another task sits in `receive`. Each call
keeps its own time limit: the publish's 5 s wait does not end the `receive`.
`subscribe` returns the updated `Client` only in the task that called it, so
keep the copy `reconnect` is called on there.

```jennifer
def reader as task of null init spawn {
    while (true) { # lint-disable: L105
        handle(mqtt.receive($c));
    }
};
mqtt.publish($c, "status", "up", mqtt.PublishOptions{qos: 1});
```

## Retained messages and the Last-Will

Any publish takes a **retain** flag, `PublishOptions{retain: true}`. A retained message is stored by the broker and
delivered to every future subscriber of the topic at subscribe time; publishing
an **empty** payload with `retain: true` clears the retained message.

A **Last-Will** is a message the broker publishes on the client's behalf if the
connection drops without a clean `disconnect`. Register it in the CONNECT with
`opts.will`; a `Will` with an empty `topic` (the zero value) sets no will.

```jennifer
$opts.will = mqtt.Will{topic: "clients/demo/status",
    payload: encoding.encode("utf-8", "offline"), qos: 1, retain: true};
$opts.resumeSession = true;                                       # persistent session
def c as mqtt.Client init mqtt.connect($opts);
mqtt.publish($c, "clients/demo/status", "online",
    mqtt.PublishOptions{retain: true});                           # clear on clean exit
```

## Reconnect and session resumption

`reconnect(client)` re-dials the broker, re-sends CONNECT with the client's
stored settings (`opts`, with the `Client`'s `will` and `cleanSession`), and
re-subscribes every subscription the client tracked (via `subscribe` /
`subscribeQos1`); it returns a **fresh `Client`** the caller reassigns
(`$c = mqtt.reconnect($c);`), best-effort closing the stale socket.

Session resumption is the broker's job, gated by the clean-session flag. Connect
with `opts.resumeSession` true (clean-session **false**) and the broker
keeps the session keyed by `clientId` across a drop (its subscriptions and any
queued QoS-1 messages) and reports it in the CONNACK's session-present bit. The
re-subscribe `reconnect` performs is idempotent in that case, and also covers a
clean-session client (`resumeSession` false), where the broker discarded the
session and the routes must be re-established from scratch. Reconnect timing
(when to give up and retry, backoff) is the caller's loop, like keepalive.

## Single-threaded poll with timeout

Jennifer has no handler callbacks, so a subscriber drives its own loop. `poll`
arms a read deadline (via [`net.setReadDeadline`](../libraries/net.md)) so one flow
can wait for a message and, when idle, do other work - send a keepalive, check a
clock - without dedicating a `spawn`ed reader. It returns a list of zero or one
message: empty when nothing arrived in the window, one `Message` when a PUBLISH
was received. Non-PUBLISH control packets (a PINGRESP) are consumed and reported
as an empty poll.

```jennifer
def running as bool init true;
def ticks as int init 0;
while ($running) {
    def msgs as list of mqtt.Message init mqtt.poll($c, 1000);
    if (len($msgs) > 0) {
        def m as mqtt.Message init $msgs[0];
        io.printf("%s -> %s\n", $m.topic,
            encoding.decode("utf-8", $m.payload));
    } else {
        $ticks = $ticks + 1;
        if ($ticks == 20) {    # ~20s idle
            mqtt.ping($c);     # keepalive; the PINGRESP is consumed by poll
            $ticks = 0;
        }
    }
}
```

`receive` is the blocking counterpart: it waits for the next PUBLISH with no
timeout, skipping any control packets in between.

Keepalive is the caller's job (call `ping` on your own cadence): the module
holds no timing state.

## Errors

A refused or failed exchange is an `mqtt.MqttError` (kind `"mqtt"`). `connect`
throws one when the broker refuses the connection, with the
CONNACK return code as `connackCode` (1 unacceptable protocol version, 2
identifier rejected, 3 server unavailable, 4 bad user name or password, 5 not
authorized) and named in the message, or does not answer with a CONNACK;
`subscribe` / `subscribeQos1` throw when the SUBACK reports failure (`0x80`),
with the subscription's `topic`; a QoS 1 publish throws when no PUBACK arrives
within the retry budget. The generic kinds are not `MqttError`s: a connection
that closes mid-packet is kind `"closed"` (`connection closed after N of M bytes`), a packet over the receive
cap `"limit"`, a stalled read `"timeout"` and a socket failure a `net.NetError`
(kind `"net"`). A failure after a packet's first byte (a stall, a close, a
cap, a malformed length) leaves the stream out of step, so the client also
closes the connection; later calls on it fail instead of misreading the rest
of that packet. A packet the broker may not send closes it as well, as MQTT 3.1.1
(section 4.8) requires, with an `MqttError`: a type a client never gets (or one
of the QoS 2 exchange), wrong fixed-header flags or length, a packet identifier
of 0, a remaining length not in its shortest form, a PUBLISH topic that is not
UTF-8. A failed write closes it too. Reconnect with `mqtt.reconnect`. `connect` refuses a
`keepaliveSec` outside 0 to 65535 and a `will.qos` outside 0 to 2 before it dials.
A `poll` whose
deadline elapses is not an error; it returns an empty list.

```jennifer
try {
    def c as mqtt.Client init mqtt.connect($opts);
} catch (e) {
    if ($e.kind == "mqtt" and ($e.connackCode == 4 or $e.connackCode == 5)) {
        io.printf("the broker refused the credentials\n");
    } else {
        throw $e;
    }
}
```

Check both codes for refused credentials: Mosquitto 2 answers a wrong user name
or password with code 5 (not authorized), not 4.

## Testing

The pure packet logic - the remaining-length varint encode / decode, the
length-prefixed string framing, the CONNECT builder (including the Last-Will and
clean-session flags), the QoS-1 PUBLISH builder (packet id + DUP / retain
flags), the PUBACK build / parse, the packet-id extraction, and the SUBACK
granted-QoS parse - is unit-tested in the overlay (`modules/mqtt_test.j`),
which also runs small spawned brokers for the messages that arrive during an ack
wait (queued by `subscribe` and a QoS 1 publish, kept by `reconnect`). The
networked connect / subscribe / publish / receive / poll round-trip (QoS 0 and
QoS 1, retained, will, reconnect) is covered end to end by an in-process
MQTT-broker fake in the Go test suite (`TestMqttPubSub`), so it runs in CI
without a broker install.

## Out of scope

MQTT 3.1.1 with QoS 0 and QoS 1. Not implemented:

- **QoS 2** exactly-once (PUBREC / PUBREL / PUBCOMP with persistent packet-id
  state). Subscriptions ask for QoS 1 at most, so a broker never delivers at
  QoS 2; one that does anyway (or grants QoS 2) gets an `MqttError` instead of
  a PUBACK, which QoS 2 does not use. The will may still ask for QoS 2: the
  broker publishes it, not the client.
- **Multiple in-flight QoS-1 messages.** A QoS 1 publish is synchronous (one
  message in flight); there is no pipelined sender with a packet-id window.
- **MQTT 5 properties.**

## Timeouts and limits

| Limit | Value |
| ----- | ----- |
| Dial (TCP or TLS) | 30 s |
| CONNECT and SUBSCRIBE handshakes (waiting for CONNACK / SUBACK) | 30 s |
| QoS 1 publish, PUBACK wait | 5 s per attempt, 5 attempts, then `MqttError` |
| `poll(client, ms)` | `ms` (0 waits at most 1 ms); `receive` blocks until a message arrives |
| The rest of a packet once its first byte is in | 30 s without a byte, then kind `"timeout"` |
| Writing a packet | 30 s, plus 30 s for each full MiB, then kind `"timeout"` |
| One packet | 64 MiB (the remaining-length varint is peer-declared), else kind `"limit"` |
| Messages queued during one ack wait | `opts.maxPending` (default 1000, at most 262,144) and `opts.maxPendingBytes` of payload (default 64 MiB), else kind `"limit"` |

## See also

- [net.md](../libraries/net.md) - the transport `mqtt` builds on, including
  `net.setReadDeadline` for the poll loop.
- [transport.md](transport.md) - the `Security` enum of `Options.security`.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Queues and messaging: Resque, AMQP, MQTT and ZeroMQ](https://academy.jennifer-lang.dev/talks/mplx/queues/) | topics, QoS 0 and 1, retained messages and last wills |

## API reference

Every exported function, struct and constant of `mqtt`, with its signature, generated
from the module's doc comments: [the `mqtt` API reference](../api/mqtt.md).
