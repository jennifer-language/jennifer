# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * An AMQP 0-9-1 client over `net` for RabbitMQ and compatible brokers: the
 * connection handshake (SASL PLAIN), classic and quorum queues, exchanges and
 * bindings, publishing with properties, publisher confirms and mandatory
 * publishing, pulling with `get`, and server-pushed deliveries with `consume` /
 * `receiveDelivery` (prefetch with `qos`).
 *
 * One channel (1), heartbeats disabled. Every read has a 30 s idle timeout
 * except the wait for the next delivery, and a write to a broker that stops
 * reading fails after 30 s. A failure that leaves a reply unread (a timeout, a
 * protocol error, a broker `Close`) closes the connection: later calls throw
 * kind `"closed"`, and `close` does nothing. Do not issue other calls on a `Conn`
 * while a consumer is active: a delivery arriving in place of a reply is a
 * protocol error. A protocol error or a broker `Close` throws an
 * `amqp.AmqpError` (kind `"amqp"`); a broker `Close` carries its `replyCode`
 * (404 NOT_FOUND, 403 ACCESS_REFUSED, 406 PRECONDITION_FAILED, ...),
 * `replyText` and whether it closed the channel or the connection; bad
 * credentials are a connection close with 403 ACCESS_REFUSED. A socket
 * failure (refused, reset) is a `net.NetError` (kind `"net"`), a stall kind
 * `"timeout"`, a connection the broker drops mid-frame kind `"closed"`. Needs the default
 * `jennifer` binary (`net`).
 * @module amqp
 * @note `qos` before `consume`; `get` sets `empty` when no message is ready;
 *   after `confirmSelect`, `waitConfirm` once per publish.
 * @example
 * import "amqp.j" as amqp;
 * def o as amqp.Options init amqp.options("localhost", "guest", "guest");
 * def c as amqp.Conn init amqp.connect($o); # plaintext to a loopback host
 * amqp.declareQueue($c, "jobs", true);
 * amqp.publishText($c, "", "jobs", "hello");
 * def m as amqp.Message init amqp.get($c, "jobs", false);
 * if (not $m.empty) { amqp.ack($c, $m.deliveryTag); }
 * amqp.close($c);
 */
use encoding;
use net;
use binary;
use maps;
use strings;
use channel;
use math;
import "./transport.j" as transport;

# Frame types and the frame-end sentinel.
def const FRAME_METHOD as int init 1;
def const FRAME_HEADER as int init 2;
def const FRAME_BODY as int init 3;
def const FRAME_END as int init 206; # 0xCE

# Upper bound on a broker-declared frame size (64 MiB, the tree-wide house rule).
# `readFrame` takes a 32-bit size straight off the wire; without this ceiling a
# hostile or MITM'd broker declaring ~4 GiB would drive `readN` to OOM the
# recover-less interpreter.
def const MAX_FRAME_BYTES as int init 67108864;

# The single channel this client uses.
def const CHANNEL as int init 1;

# The connection-establishment timeout (ms): a slow / unreachable broker fails
# instead of blocking the dial forever.
def const CONNECT_TIMEOUT_MS as int init 30000;

# The idle timeout (ms) of every read except the wait for a pushed delivery: a
# broker that stops mid-reply (or a non-AMQP server) fails instead of hanging.
def const READ_TIMEOUT_MS as int init 30000;

# WRITE_CHUNK is the most bytes one write sends under one deadline of
# WRITE_TIMEOUT_MS: a broker that stops reading fails, a slow transfer goes on.
def const WRITE_CHUNK as int init 65536;
def const WRITE_TIMEOUT_MS as int init 30000;

# The publishMandatory publishes awaiting waitConfirm are kept in chunks of
# MANDATORY_CHUNK entries, the full ones on a channel of MANDATORY_CHUNKS, so
# that the confirm state, which every publish and confirm copies, holds only the
# chunk being filled and the one being consumed. At most MAX_MANDATORY are
# outstanding; one more is kind "limit".
def const MANDATORY_CHUNK as int init 64;
def const MANDATORY_CHUNKS as int init 1024;
def const MAX_MANDATORY as int init 65536;

# How many body-frame payloads readMessageBody holds before joining them.
def const BODY_BATCH as int init 1024;

# The most body frames of one message: BODY_FRAMES, and one for each KiB of the
# body; one more is kind "limit". The smallest frame-max gives about one per
# 4 KiB.
def const BODY_FRAMES as int init 4096;

# The smallest frame-max AMQP 0-9-1 allows (frame-min-size).
def const FRAME_MIN_SIZE as int init 4096;

# The longest AMQP short string (a 1-byte length prefix).
def const SHORTSTR_MAX as int init 255;

# Class ids.
def const CLS_CONNECTION as int init 10;
def const CLS_CHANNEL as int init 20;
def const CLS_EXCHANGE as int init 40;
def const CLS_QUEUE as int init 50;
def const CLS_BASIC as int init 60;
def const CLS_CONFIRM as int init 85;

# Method ids (per class).
def const CONN_START as int init 10;
def const CONN_STARTOK as int init 11;
def const CONN_TUNE as int init 30;
def const CONN_TUNEOK as int init 31;
def const CONN_OPEN as int init 40;
def const CONN_OPENOK as int init 41;
def const CONN_CLOSE as int init 50;
def const CONN_CLOSEOK as int init 51;
def const CH_OPEN as int init 10;
def const CH_OPENOK as int init 11;
def const CH_CLOSE as int init 40;
def const EX_DECLARE as int init 10;
def const EX_DECLAREOK as int init 11;
def const Q_DECLARE as int init 10;
def const Q_DECLAREOK as int init 11;
def const Q_BIND as int init 20;
def const Q_BINDOK as int init 21;
def const B_QOS as int init 10;
def const B_QOSOK as int init 11;
def const B_CONSUME as int init 20;
def const B_CONSUMEOK as int init 21;
def const B_CANCEL as int init 30;
def const B_CANCELOK as int init 31;
def const B_PUBLISH as int init 40;
def const B_RETURN as int init 50;
def const B_DELIVER as int init 60;
def const B_GET as int init 70;
def const B_GETOK as int init 71;
def const B_GETEMPTY as int init 72;
def const B_ACK as int init 80;
def const B_NACK as int init 120;
def const CONFIRM_SELECT as int init 10;
def const CONFIRM_SELECTOK as int init 11;

# The durable flag bit for Queue.Declare (and Exchange.Declare).
def const Q_DURABLE as int init 2;

# The no-ack flag bit (bit 1) for Basic.Consume.
def const B_NOACK as int init 2;

# The mandatory flag bit (bit 0) for Basic.Publish: the broker returns a message
# no queue takes (Basic.Return) instead of dropping it.
def const B_MANDATORY as int init 1;

# The largest Basic.Qos prefetch-count (an unsigned 16-bit field).
def const PREFETCH_MAX as int init 65535;

# The most deliveries cancelConsume collects while it waits for Cancel-Ok (as
# many as the largest prefetch); one more is kind "limit".
def const MAX_IN_FLIGHT as int init 65535;

# Content-header property-flag bit masks (Basic properties), most-significant
# bit first: content-type, delivery-mode, correlation-id, reply-to.
def const PROP_CONTENT_TYPE as int init 0x8000; # bit 15
def const PROP_DELIVERY_MODE as int init 0x1000; # bit 12
def const PROP_CORRELATION_ID as int init 0x0400; # bit 10
def const PROP_REPLY_TO as int init 0x0200; # bit 9

# delivery-mode 2 = persistent (survives a broker restart when the queue is durable).
def const DELIVERY_PERSISTENT as int init 2;

/**
 * Connection options.
 * @field host {string} the broker host
 * @field port {int} the broker port, 1-65535 (default 5672)
 * @field user {string} the username
 * @field password {string} the password
 * @field vhost {string} the virtual host (default "/"; "" is refused)
 * @field security {transport.Security} `transport.Security.None` (plaintext AMQP, the default) or
 *   `.Tls` (AMQPS - TLS on connect, verifying the broker certificate); `.Starttls` is rejected
 *   (AMQP has no in-band upgrade)
 * @field allowInsecureAuth {bool} send the SASL PLAIN credentials over `.None` to a host that is
 *   not loopback anyway (default false: a `user` or `password` over plaintext is refused)
 * @field deadlineMs {int} the most one call may take as a whole, in milliseconds
 *   (`Conn.deadlineMs`): 0 (the default) and `math.MAX_INT` are no such limit, negative throws
 *   "amqp"
 */
export def struct Options {
    host as string,
    port as int init 5672,
    user as string,
    password as string,
    vhost as string init "/",
    security as transport.Security,
    allowInsecureAuth as bool init false,
    deadlineMs as int init 0
};

# A publishMandatory publish in confirm mode, kept until waitConfirm reports
# it or a Basic.Return matches it (private).
def struct Sent {
    seq as int,
    exchange as string,
    routingKey as string
};

# A Basic.Return matched to its publish, until waitConfirm reports it (private).
def struct Returned {
    seq as int,
    err as AmqpError
};

# Publisher-confirm bookkeeping of a connection, shared by every copy of its
# Conn through `Conn.confirms` (private). `next` is the delivery tag of the next
# publish (from 1); waitConfirm has reported every publish up to `waited`;
# `covered` is the highest tag a `multiple` Basic.Ack / Basic.Nack confirmed;
# `single` holds other confirmed tags above `waited` (true ack, false nack);
# `returned` the matched Basic.Returns until waitConfirm reports them. The
# publishMandatory publishes not yet reported or returned form a FIFO in
# publish order: `front` from index `head` on, then the full chunks on
# `chunks` (`chunkCount` of them), then `back`; `sentCount` entries in all.
def struct ConfirmState {
    on as bool,
    next as int,
    waited as int,
    covered as int,
    single as map of int to bool,
    front as list of Sent,
    head as int,
    chunks as channel of list of Sent,
    chunkCount as int,
    back as list of Sent,
    sentCount as int,
    returned as list of Returned
};

/**
 * An open connection (single channel).
 * @field socket {net.Conn} the underlying connection
 * @field channel {int} the channel number (always 1)
 * @field frameMax {int} the negotiated maximum frame size (bytes)
 * @field confirms {channel of ConfirmState} the publisher-confirm state, shared by every copy
 * @field deadlineMs {int} the most one call may take from its start to the end of its reply, in
 *   milliseconds; past it kind "timeout", which closes the connection. 0 and `math.MAX_INT` are no
 *   such limit: a stall of 30 s still fails. Negative throws "amqp". `receiveDelivery` counts from
 *   the first byte of a delivery, not the wait for it
 */
export def struct Conn {
    socket as net.Conn,
    channel as int,
    frameMax as int,
    confirms as channel of ConfirmState,
    deadlineMs as int init 0
};

# newConn wraps an open socket, with confirm mode off.
func newConn(socket as net.Conn, frameMax as int) {
    def confirms as channel of ConfirmState init channel.make(1);
    channel.send($confirms, newConfirmState());
    return Conn{socket: $socket, channel: CHANNEL, frameMax: $frameMax, confirms: $confirms};
}

# newConfirmState is the confirm state of a new connection: confirm mode off,
# nothing published.
func newConfirmState() as ConfirmState {
    def single as map of int to bool init {};
    def front as list of Sent init [];
    def back as list of Sent init [];
    def returned as list of Returned init [];
    def chunks as channel of list of Sent init channel.make(MANDATORY_CHUNKS);
    return ConfirmState{
        on: false,
        next: 1,
        waited: 0,
        covered: 0,
        single: $single,
        front: $front,
        head: 0,
        chunks: $chunks,
        chunkCount: 0,
        back: $back,
        sentCount: 0,
        returned: $returned
    };
}

# mandatoryLimit is the error of one publishMandatory too many.
func mandatoryLimit() as Error {
    return Error{
        kind: "limit",
        message: "amqp: over {MAX_MANDATORY} publishMandatory messages await waitConfirm"
    };
}

# pushSent appends a publishMandatory entry to the FIFO. A full FIFO is kind
# "limit", thrown before the state changes.
func pushSent(st as ConfirmState, s as Sent) as ConfirmState { # lint-disable: L205
    if ($st.sentCount >= MAX_MANDATORY) {
        throw mandatoryLimit();
    }
    $st.sentCount = $st.sentCount + 1;
    if (len($st.back) >= MANDATORY_CHUNK) {
        channel.send($st.chunks, $st.back);
        $st.chunkCount = $st.chunkCount + 1;
        $st.back = [];
    }
    $st.back[] = $s;
    return $st;
}

# fillFront makes `front[head]` the oldest entry of the FIFO when there is one,
# taking the next chunk (or `back`) once `front` is used up.
func fillFront(st as ConfirmState) as ConfirmState {
    if ($st.head < len($st.front)) {
        return $st;
    }
    $st.head = 0;
    if ($st.chunkCount > 0) {
        $st.front = channel.recv($st.chunks);
        $st.chunkCount = $st.chunkCount - 1;
    } else {
        $st.front = $st.back;
        $st.back = [];
    }
    return $st;
}

/**
 * Queue metadata returned by declareQueue.
 * @field name {string} the queue name (the server's, for a server-named queue)
 * @field messageCount {int} the number of ready messages
 * @field consumerCount {int} the number of consumers
 */
export def struct QueueInfo {
    name as string,
    messageCount as int,
    consumerCount as int
};

/**
 * A message pulled with get.
 * @field empty {bool} true when the queue had no message (the other fields are zero)
 * @field deliveryTag {int} the delivery tag (pass to ack)
 * @field exchange {string} the exchange the message came from
 * @field routingKey {string} the routing key
 * @field body {bytes} the message body
 */
export def struct Message {
    empty as bool,
    deliveryTag as int,
    exchange as string,
    routingKey as string,
    body as bytes
};

/**
 * Message properties carried on a publish (all optional; a "" string or a false
 * flag omits that property from the wire, keeping the content header minimal).
 * @field contentType {string} the MIME content-type (e.g. "application/json"); "" omits it
 * @field persistent {bool} true sets delivery-mode 2 (persistent); false omits it (transient)
 * @field correlationId {string} the correlation id (request / reply matching); "" omits it
 * @field replyTo {string} the reply-to queue / routing key; "" omits it
 */
export def struct Properties {
    contentType as string,
    persistent as bool,
    correlationId as string,
    replyTo as string
};

/**
 * A message pushed by the broker via Basic.Deliver (returned by receiveDelivery).
 * @field consumerTag {string} the consumer tag the delivery is for
 * @field deliveryTag {int} the delivery tag (pass to ack / nack)
 * @field redelivered {bool} true if the broker has delivered this message before
 * @field exchange {string} the exchange the message came from
 * @field routingKey {string} the routing key
 * @field body {bytes} the message body
 */
export def struct Delivery {
    consumerTag as string,
    deliveryTag as int,
    redelivered as bool,
    exchange as string,
    routingKey as string,
    body as bytes
};

# A decoded method frame (private).
def struct Method {
    classId as int,
    methodId as int,
    args as bytes
};

# A decoded frame (private).
def struct Frame {
    ftype as int,
    channel as int,
    payload as bytes
};

/**
 * A failed AMQP operation. Every error of kind `"amqp"` is one, so its fields
 * are safe to read once the kind matches.
 * @field kind {string} always `"amqp"`
 * @field message {string} `amqp: ` and what failed, with the broker's reply code and text when it
 *   closed
 * @field scope {string} `"channel"` or `"connection"` when the broker closed it, `"return"` when it
 *   returned a mandatory message; "" for any other failure
 * @field replyCode {int} the broker's reply code (404 NOT_FOUND, 403 ACCESS_REFUSED, 406
 *   PRECONDITION_FAILED, 320 CONNECTION_FORCED, 312 NO_ROUTE for a return, ...); 0 when the broker
 *   did not close
 * @field replyText {string} the broker's reply text, "" when none
 * @field classId {int} the class of the method the broker refused; 0 when it named none
 * @field methodId {int} the method the broker refused; 0 when it named none
 * @example
 * try {
 *     amqp.declareExchange($c, "orders", "topic");
 * } catch (e) {
 *     if ($e.kind == "amqp" and $e.replyCode == 406) {
 *         io.printf("orders exists with another type\n");
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct AmqpError {
    kind as string,
    message as string,
    scope as string,
    replyCode as int,
    replyText as string,
    classId as int,
    methodId as int
};

func fail(msg as string) {
    throw AmqpError{
        kind: "amqp",
        message: "amqp: " + $msg,
        scope: "",
        replyCode: 0,
        replyText: "",
        classId: 0,
        methodId: 0
    };
}

# checkFrameSize rejects a broker-declared frame size outside [0, MAX_FRAME_BYTES]
# before it is used to size a read, and once frame-max is negotiated (`frameMax`;
# 0 before Connection.Tune and when the broker sets no limit) a payload
# over frameMax - 8 (the 7-byte header and the end octet count). Over either
# is the generic kind "limit".
func checkFrameSize(n as int, frameMax as int) {
    if ($n < 0) {
        fail("frame size out of range: {$n}");
    }
    if ($n > MAX_FRAME_BYTES) {
        throw Error{
            kind: "limit",
            message: "amqp: frame size {$n} exceeds the cap of {MAX_FRAME_BYTES} bytes"
        };
    }
    if ($frameMax > 0 and $n > $frameMax - 8) {
        throw Error{
            kind: "limit",
            message: "amqp: frame size {$n} exceeds the negotiated frame-max of {$frameMax} bytes"
        };
    }
    return;
}

func emptyBytes() {
    def b as bytes;
    return $b;
}

# --- options (exported) -----------------------------------------------------

/**
 * Default options for a broker: port 5672, vhost "/", security None (plaintext, so connect
 * refuses the credentials for a host that is not loopback unless
 * `withAllowInsecureAuth` or `.Tls` is set).
 * @param host {string} the broker host
 * @param user {string} the username
 * @param password {string} the password
 * @return {Options} the options
 */
export func options(host as string, user as string, password as string) as Options {
    return Options{
        host: $host,
        user: $user,
        password: $password,
        security: transport.Security.None
    };
}

/**
 * Copy options with a different port.
 * @param o {Options} the options
 * @param port {int} the port
 * @return {Options} a fresh options
 */
export func withPort(o as Options, port as int) as Options {
    def out as Options init $o;
    $out.port = $port;
    return $out;
}

/**
 * Copy options with a different virtual host.
 * @param o {Options} the options
 * @param vhost {string} the virtual host
 * @return {Options} a fresh options
 */
export func withVhost(o as Options, vhost as string) as Options {
    def out as Options init $o;
    $out.vhost = $vhost;
    return $out;
}

/**
 * Copy options with `allowInsecureAuth` set: the credentials then go over a
 * plaintext (`.None`) connection to any host, readable on the network. A
 * loopback host needs no opt-in.
 * @param o {Options} the options
 * @return {Options} a fresh options
 */
export func withAllowInsecureAuth(o as Options) as Options {
    def out as Options init $o;
    $out.allowInsecureAuth = true; # lint-disable: L124
    return $out;
}

# --- byte helpers (private) -------------------------------------------------

func appendBytes(dst as bytes, src as bytes) {
    return binary.concat($dst, $src);
}

func sliceBytes(src as bytes, start as int, end as int) {
    return $src[$start..$end];
}

func putOctet(b as bytes, v as int) {
    $b[] = $v & 0xff;
    return $b;
}

func putShort(b as bytes, v as int) {
    $b[] = ($v >> 8) & 0xff;
    $b[] = $v & 0xff;
    return $b;
}

func putLong(b as bytes, v as int) {
    $b[] = ($v >> 24) & 0xff;
    $b[] = ($v >> 16) & 0xff;
    $b[] = ($v >> 8) & 0xff;
    $b[] = $v & 0xff;
    return $b;
}

func putLongLong(b as bytes, v as int) {
    def s as int init 56;
    while ($s >= 0) {
        $b[] = ($v >> $s) & 0xff;
        $s = $s - 8;
    }
    return $b;
}

# putShortStr writes a short string. One over 255 bytes is an error: its length
# would wrap in the 1-byte prefix and desync the frame.
func putShortStr(b as bytes, s as string) {
    def raw as bytes init encoding.encode("utf-8", $s);
    def n as int init len($raw);
    if ($n > SHORTSTR_MAX) {
        fail("short string over {SHORTSTR_MAX} bytes ({$n})");
    }
    def out as bytes init putOctet($b, $n);
    return appendBytes($out, $raw);
}

func putLongStr(b as bytes, s as string) {
    def raw as bytes init encoding.encode("utf-8", $s);
    def out as bytes init putLong($b, len($raw));
    return appendBytes($out, $raw);
}

# putEmptyTable writes an empty AMQP field-table (a 4-byte zero length).
func putEmptyTable(b as bytes) {
    return putLong($b, 0);
}

# putStringTable writes an AMQP field-table whose every value is a long-string
# ('S' field-value type), preceded by the 4-byte table length. Used for queue
# arguments such as {"x-queue-type": "quorum"}.
func putStringTable(b as bytes, entries as map of string to string) {
    def body as bytes;
    for (def key in $entries) {
        $body = putShortStr($body, $key); # field name (shortstr)
        $body = putOctet($body, 83); # 'S' = long-string value type
        $body = putLongStr($body, $entries[$key]);
    }
    def out as bytes init putLong($b, len($body));
    return appendBytes($out, $body);
}

# need throws AmqpError when buf holds fewer than n bytes at off: a broker
# method or header cut short must not reach binary.readUint or an index,
# which would throw a runtime error instead.
func need(buf as bytes, off as int, n as int) {
    if ($off < 0 or $off + $n > len($buf)) {
        fail("short broker frame: {$n} bytes needed at offset {$off}, {len($buf)} present");
    }
    return;
}

func readOctet(buf as bytes, off as int) as int {
    need($buf, $off, 1);
    return $buf[$off];
}

func readShort(buf as bytes, off as int) as int {
    need($buf, $off, 2);
    return binary.readUint("be", $buf, $off, 2);
}

func readLong(buf as bytes, off as int) as int {
    need($buf, $off, 4);
    return binary.readUint("be", $buf, $off, 4);
}

# readLongLong reads an unsigned 64-bit field (body size, delivery tag). A
# value above 2^63 - 1 does not fit an int and is an AmqpError.
func readLongLong(buf as bytes, off as int) as int {
    need($buf, $off, 8);
    if ($buf[$off] > 127) {
        fail("64-bit field at offset {$off} is over 2^63 - 1");
    }
    return binary.readUint("be", $buf, $off, 8);
}

# readShortStr decodes the short-string (1-byte length prefix) at off. A string
# running past the end, or one that is not UTF-8, is an AmqpError.
func readShortStr(buf as bytes, off as int) as string {
    def n as int init readOctet($buf, $off);
    need($buf, $off + 1, $n);
    def raw as bytes init sliceBytes($buf, $off + 1, $off + 1 + $n);
    try {
        return encoding.decode("utf-8", $raw);
    } catch (e) {
        fail("short string at offset {$off} is not valid UTF-8");
    }
    return "";
}

# byteLen is the UTF-8 byte length of s (how far a short-string field advances).
func byteLen(s as string) {
    return len(encoding.encode("utf-8", $s));
}

# --- method encoders / decoders (pure, socket-free) -------------------------
#
# These build or parse the *arguments* portion of a method frame (everything
# after class-id + method-id), or a content header's property section. Kept pure
# so the overlay can assert them byte-exactly without a broker; the socket-facing
# API functions below wrap them with writeMethod / expectMethod.

# encodeExchangeDeclare builds Exchange.Declare args: reserved, exchange, type,
# flag octet (durable), empty arguments table.
func encodeExchangeDeclare(name as string, exType as string, durable as bool) {
    def args as bytes;
    $args = putShort($args, 0); # reserved-1
    $args = putShortStr($args, $name);
    $args = putShortStr($args, $exType);
    def flags as int init 0;
    if ($durable) {
        $flags = $flags | Q_DURABLE; # durable bit (bit 1)
    }
    $args = putOctet($args, $flags); # passive|durable|auto-delete|internal|no-wait
    return putEmptyTable($args);
}

# encodeQueueBind builds Queue.Bind args: reserved, queue, exchange, routing-key,
# no-wait bit, empty arguments table.
func encodeQueueBind(queue as string, exchange as string, routingKey as string) {
    def args as bytes;
    $args = putShort($args, 0); # reserved-1
    $args = putShortStr($args, $queue);
    $args = putShortStr($args, $exchange);
    $args = putShortStr($args, $routingKey);
    $args = putOctet($args, 0); # no-wait = false
    return putEmptyTable($args);
}

# encodeBasicConsume builds Basic.Consume args: reserved, queue, consumer-tag,
# flag octet (no-ack when autoAck), empty arguments table. An empty consumer-tag
# asks the broker to generate one (returned in Consume-Ok).
func encodeBasicConsume(queue as string, consumerTag as string, autoAck as bool) {
    def args as bytes;
    $args = putShort($args, 0); # reserved-1
    $args = putShortStr($args, $queue);
    $args = putShortStr($args, $consumerTag);
    def flags as int init 0;
    if ($autoAck) {
        $flags = $flags | B_NOACK; # no-ack bit (bit 1)
    }
    $args = putOctet($args, $flags); # no-local|no-ack|exclusive|no-wait
    return putEmptyTable($args);
}

# encodeBasicCancel builds Basic.Cancel args: consumer-tag, no-wait bit.
func encodeBasicCancel(consumerTag as string) {
    def args as bytes;
    $args = putShortStr($args, $consumerTag);
    $args = putOctet($args, 0); # no-wait = false
    return $args;
}

# encodeBasicNack builds Basic.Nack args: delivery-tag, flag octet (multiple,
# requeue).
func encodeBasicNack(deliveryTag as int, multiple as bool, requeue as bool) {
    def args as bytes;
    $args = putLongLong($args, $deliveryTag);
    def flags as int init 0;
    if ($multiple) {
        $flags = $flags | 1; # multiple bit (bit 0)
    }
    if ($requeue) {
        $flags = $flags | 2; # requeue bit (bit 1)
    }
    return putOctet($args, $flags);
}

# encodeBasicQos builds Basic.Qos args: prefetch-size (0, no byte limit),
# prefetch-count, global bit (false: the limit applies to each consumer).
func encodeBasicQos(prefetchCount as int) {
    def args as bytes;
    $args = putLong($args, 0); # prefetch-size
    $args = putShort($args, $prefetchCount);
    return putOctet($args, 0); # global = false
}

# encodeBasicPublish builds Basic.Publish args: reserved, exchange,
# routing-key, flag octet (mandatory; immediate is never set).
func encodeBasicPublish(exchange as string, routingKey as string, mandatory as bool) {
    def args as bytes;
    $args = putShort($args, 0); # reserved-1
    $args = putShortStr($args, $exchange);
    $args = putShortStr($args, $routingKey);
    def flags as int init 0;
    if ($mandatory) {
        $flags = $flags | B_MANDATORY;
    }
    return putOctet($args, $flags); # mandatory|immediate
}

# encodeClientProperties builds Connection.Start-Ok's client-properties table:
# {"capabilities": {"authentication_failure_close": true}}. With that
# capability RabbitMQ refuses a login with Connection.Close 403 ACCESS_REFUSED
# instead of dropping the socket.
func encodeClientProperties() {
    def caps as bytes;
    $caps = putShortStr($caps, "authentication_failure_close");
    $caps = putOctet($caps, 116); # 't' = boolean
    $caps = putOctet($caps, 1);
    def entry as bytes;
    $entry = putShortStr($entry, "capabilities");
    $entry = putOctet($entry, 70); # 'F' = field-table
    $entry = putLong($entry, len($caps));
    $entry = appendBytes($entry, $caps);
    def out as bytes;
    $out = putLong($out, len($entry));
    return appendBytes($out, $entry);
}

# returnedError builds the AmqpError for a Basic.Return: reply-code (short),
# reply-text, exchange, routing-key (shortstrs). The broker refused the
# Basic.Publish carrying the message (312 NO_ROUTE: no queue is bound for it).
func returnedError(args as bytes) {
    if (len($args) < 3 or len($args) < 3 + $args[2]) {
        fail("short Basic.Return");
    }
    def code as int init readShort($args, 0);
    def text as string init readShortStr($args, 2);
    def off as int init 3 + byteLen($text);
    def exchange as string init readShortStr($args, $off);
    $off = $off + 1 + byteLen($exchange);
    def routingKey as string init readShortStr($args, $off);
    return AmqpError{
        kind: "amqp",
        message: "amqp: broker returned the message published to exchange '{$exchange}' " +
            "with routing key '{$routingKey}': {$code} {$text}",
        scope: "return",
        replyCode: $code,
        replyText: $text,
        classId: CLS_BASIC,
        methodId: B_PUBLISH
    };
}

# encodeConfirmSelect builds Confirm.Select args: a single no-wait bit.
func encodeConfirmSelect() {
    def args as bytes;
    return putOctet($args, 0); # no-wait = false
}

# encodeProperties builds a content header's property section: the 16-bit
# property-flags word followed by each present property value, most-significant
# flag bit first (content-type, delivery-mode, correlation-id, reply-to). An
# unset field ("" / false) is omitted from both the flags and the value list, so
# a zero Properties encodes as the two-byte "0000" (no properties).
func encodeProperties(props as Properties) {
    def flags as int init 0;
    if ($props.contentType != "") {
        $flags = $flags | PROP_CONTENT_TYPE;
    }
    if ($props.persistent) {
        $flags = $flags | PROP_DELIVERY_MODE;
    }
    if ($props.correlationId != "") {
        $flags = $flags | PROP_CORRELATION_ID;
    }
    if ($props.replyTo != "") {
        $flags = $flags | PROP_REPLY_TO;
    }
    def out as bytes;
    $out = putShort($out, $flags);
    if ($props.contentType != "") {
        $out = putShortStr($out, $props.contentType);
    }
    if ($props.persistent) {
        $out = putOctet($out, DELIVERY_PERSISTENT);
    }
    if ($props.correlationId != "") {
        $out = putShortStr($out, $props.correlationId);
    }
    if ($props.replyTo != "") {
        $out = putShortStr($out, $props.replyTo);
    }
    return $out;
}

# decodeContentBodySize reads the 64-bit body-size from a content-header frame
# payload (class(2) weight(2) body-size(8) property-flags ...).
func decodeContentBodySize(payload as bytes) {
    return readLongLong($payload, 4);
}

# decodeDeliverMethod parses Basic.Deliver args (consumer-tag, delivery-tag,
# redelivered bit, exchange, routing-key) into a Delivery with an empty body;
# the body is filled from the following content-header + body frames.
func decodeDeliverMethod(args as bytes) {
    def consumerTag as string init readShortStr($args, 0);
    def off as int init 1 + byteLen($consumerTag);
    def deliveryTag as int init readLongLong($args, $off);
    $off = $off + 8;
    def redelivered as bool init (readOctet($args, $off) & 1) == 1;
    $off = $off + 1;
    def exchange as string init readShortStr($args, $off);
    $off = $off + 1 + byteLen($exchange);
    def routingKey as string init readShortStr($args, $off);
    def body as bytes;
    return Delivery{
        consumerTag: $consumerTag,
        deliveryTag: $deliveryTag,
        redelivered: $redelivered,
        exchange: $exchange,
        routingKey: $routingKey,
        body: $body
    };
}

# deliveryFrom decodes Basic.Deliver args and attaches an already-assembled body
# - the pure combination of a method frame + content header + body frame(s).
func deliveryFrom(args as bytes, body as bytes) {
    def d as Delivery init decodeDeliverMethod($args);
    $d.body = $body;
    return $d;
}

# --- frame I/O (private) ----------------------------------------------------

# readN reads exactly n bytes in one native loop. idleMs is the idle timeout,
# re-armed before each internal read (0 = wait without limit), `by` the deadline
# of the whole call. Its failures
# are generic kinds and go on as net threw them: a peer closing early
# "closed", a deadline "timeout", a socket failure (a reset: a net.NetError)
# "net", a cancelled task "cancelled".
func readN(socket as net.Conn, n as int, idleMs as int, by? as transport.Deadline) {
    net.setReadDeadline($socket, transport.timeLeft($by, 0, "amqp"));
    net.setIdleTimeout($socket, $idleMs);
    defer net.setIdleTimeout($socket, 0);
    return net.readN($socket, $n);
}

# writeAll sends `data` in WRITE_CHUNK pieces, each under a write deadline, so
# a broker that stops reading throws kind "timeout" instead of blocking without
# limit. A failed write may have sent part of a frame, so it closes the
# connection.
func writeAll(socket as net.Conn, data as bytes, timeoutMs as int, by? as transport.Deadline) {
    def n as int init len($data);
    try {
        for (def i as int init 0; $i < $n; $i = $i + WRITE_CHUNK) {
            net.setWriteDeadline($socket, transport.timeLeft($by, $timeoutMs, "amqp"));
            net.writeBytes($socket, $data[$i..math.min($i + WRITE_CHUNK, $n)]);
        }
        net.setWriteDeadline($socket, 0);
    } catch (e) {
        net.close($socket);
        throw $e;
    }
}

# writeFrame writes one framed unit (type + channel + size + payload + 0xCE).
func writeFrame(
    socket as net.Conn,
    ftype as int,
    channel as int,
    payload as bytes,
    by? as transport.Deadline) {
    def f as bytes;
    $f = putOctet($f, $ftype);
    $f = putShort($f, $channel);
    $f = putLong($f, len($payload));
    $f = appendBytes($f, $payload);
    $f = putOctet($f, FRAME_END);
    writeAll($socket, $f, WRITE_TIMEOUT_MS, $by);
}

# writeMethod writes a method frame (class + method + args).
func writeMethod(
    socket as net.Conn,
    channel as int,
    classId as int,
    methodId as int,
    args as bytes,
    by? as transport.Deadline) {
    def p as bytes;
    $p = putShort($p, $classId);
    $p = putShort($p, $methodId);
    $p = appendBytes($p, $args);
    writeFrame($socket, FRAME_METHOD, $channel, $p, $by);
}

# readFrame reads one framed unit off the socket. waitMs bounds the wait for its
# first byte (0 = none, for a pushed delivery); the rest of the frame always
# reads under READ_TIMEOUT_MS. `frameMax` is the negotiated frame-max (0: none).
#
# A failure closes the connection: what was not read would be taken for the next
# call's reply. Only a task cancelled while it waited for a delivery (waitMs 0),
# with no byte of one read, leaves it open and in step.
func readFrame(socket as net.Conn, waitMs as int, frameMax as int, by? as transport.Deadline) {
    return readRest($socket, readFirst($socket, $waitMs, $by), $frameMax, $by);
}

# readFirst waits for a frame's first byte.
func readFirst(socket as net.Conn, waitMs as int, by? as transport.Deadline) as bytes {
    try {
        return readN($socket, 1, $waitMs, $by);
    } catch (e) {
        if ($waitMs > 0 or $e.kind != "cancelled") {
            net.close($socket);
        }
        throw $e;
    }
}

# readRest reads the frame that starts with the byte in `first`.
func readRest(socket as net.Conn, first as bytes, frameMax as int, by as transport.Deadline) {
    try {
        return readFrameAfter($socket, $first, $frameMax, $by);
    } catch (e) {
        net.close($socket);
        throw $e;
    }
}

# readFrameAfter is readRest's reader.
func readFrameAfter(socket as net.Conn, first as bytes, frameMax as int, by as transport.Deadline) {
    def h as bytes init binary.concat($first, readN($socket, 6, READ_TIMEOUT_MS, $by));
    def ftype as int init $h[0];
    def channel as int init readShort($h, 1);
    def size as int init readLong($h, 3);
    # Only channel 0 (the connection) and the one opened here are in use.
    if ($channel != 0 and $channel != CHANNEL) {
        fail("frame on channel {$channel}, which is not open");
    }
    checkFrameSize($size, $frameMax);
    def payload as bytes;
    if ($size > 0) {
        $payload = readN($socket, $size, READ_TIMEOUT_MS, $by);
    }
    def end as bytes init readN($socket, 1, READ_TIMEOUT_MS, $by);
    if (not ($end[0] == FRAME_END)) {
        fail("bad frame terminator");
    }
    return Frame{ftype: $ftype, channel: $channel, payload: $payload};
}

# readMethod reads a method frame and splits out its class / method / args. A
# broker Connection.Close or Channel.Close (the way a broker reports an error:
# access refused, queue not found, ...) is thrown with its reply code and text.
# Any failure closes the connection.
func readMethod(socket as net.Conn, waitMs as int, frameMax as int, by? as transport.Deadline) {
    return methodIn($socket, readFrame($socket, $waitMs, $frameMax, $by));
}

# methodIn is the method a frame read off the socket carries.
func methodIn(socket as net.Conn, f as Frame) {
    try {
        return methodOf($f);
    } catch (e) {
        net.close($socket);
        throw $e;
    }
}

# methodOf is methodIn's decoder.
func methodOf(f as Frame) {
    if (not ($f.ftype == FRAME_METHOD)) {
        fail("expected a method frame, got frame type {$f.ftype}");
    }
    if (len($f.payload) < 4) {
        fail("short method frame");
    }
    def classId as int init readShort($f.payload, 0);
    def methodId as int init readShort($f.payload, 2);
    def args as bytes init sliceBytes($f.payload, 4, len($f.payload));
    if (($classId == CLS_CONNECTION and $methodId == CONN_CLOSE) or
        ($classId == CLS_CHANNEL and $methodId == CH_CLOSE)) {
        brokerClosed($classId, $args);
    }
    return Method{classId: $classId, methodId: $methodId, args: $args};
}

# brokerClosed throws the AmqpError a broker Close carries: reply-code
# (short), reply-text (shortstr), then the class-id and method-id (shorts) of
# the method that caused it.
func brokerClosed(classId as int, args as bytes) {
    def what as string init "connection";
    if ($classId == CLS_CHANNEL) {
        $what = "channel";
    }
    def err as AmqpError init AmqpError{
        kind: "amqp",
        message: "amqp: broker closed the {$what}",
        scope: $what,
        replyCode: 0,
        replyText: "",
        classId: 0,
        methodId: 0
    };
    if (len($args) < 3 or len($args) < 3 + $args[2]) {
        throw $err;
    }
    $err.replyCode = readShort($args, 0);
    $err.replyText = readShortStr($args, 2);
    $err.message = $err.message + ": {$err.replyCode} {$err.replyText}";
    def at as int init 3 + $args[2];
    if (len($args) >= $at + 4) {
        $err.classId = readShort($args, $at);
        $err.methodId = readShort($args, $at + 2);
    }
    throw $err;
}

# expectMethod reads a method frame and asserts its class / method. Another
# method is out of step (the reply is still on its way): the connection closes.
func expectMethod(
    socket as net.Conn,
    frameMax as int,
    classId as int,
    methodId as int,
    what as string,
    by? as transport.Deadline) {
    def m as Method init readMethod($socket, READ_TIMEOUT_MS, $frameMax, $by);
    if (not ($m.classId == $classId and $m.methodId == $methodId)) {
        net.close($socket);
        fail("expected " + $what + ", got class {$m.classId} method {$m.methodId}" +
            pendingHint($m));
    }
    return $m;
}

# pendingHint explains a method that arrives in place of a reply because the
# caller skipped a waitConfirm: a publisher confirm or a returned message.
func pendingHint(m as Method) {
    if ($m.classId == CLS_BASIC and ($m.methodId == B_ACK or $m.methodId == B_NACK)) {
        return " (a pending publisher confirm: call waitConfirm once per publish)";
    }
    if ($m.classId == CLS_BASIC and $m.methodId == B_RETURN) {
        return " (a returned mandatory message: call waitConfirm once per publish)";
    }
    return "";
}

# readMessageBody reads a content-header frame (for the body size) and the
# following body frame(s), assembling the whole body. Shared by get (Basic.Get-Ok)
# and receiveDelivery (Basic.Deliver). A failure closes the connection.
func readMessageBody(c as Conn, by? as transport.Deadline) {
    try {
        return assembleBody($c, $by);
    } catch (e) {
        net.close($c.socket);
        throw $e;
    }
}

# assembleBody is readMessageBody's reader.
func assembleBody(c as Conn, by as transport.Deadline) {
    def hf as Frame init readFrame($c.socket, READ_TIMEOUT_MS, $c.frameMax, $by);
    if (not ($hf.ftype == FRAME_HEADER) or len($hf.payload) < 12) {
        fail("expected a content-header frame");
    }
    def bodySize as int init decodeContentBodySize($hf.payload);
    # A broker-declared body size is untrusted: cap it before assembling, so a
    # hostile / desynced broker cannot drive an unbounded allocation. The
    # per-frame MAX_FRAME_BYTES check does not bound the aggregate body.
    transport.checkReceiveSize($bodySize, "amqp message body");
    # Collect each frame's payload and join once (binary.join, O(N) native) rather
    # than feeding every body byte through the interpreter. Every BODY_BATCH
    # payloads are joined into one entry of `parts`: a list entry costs far more
    # than a tiny payload, so a broker splitting a body into 1-byte frames would
    # otherwise use many times the body's size. The frames are counted, and an
    # empty one is refused: it brings the end of the body no nearer.
    def parts as list of bytes init [];
    def pending as list of bytes init [];
    def got as int init 0;
    def frames as int init 0;
    def maxFrames as int init BODY_FRAMES + $bodySize // 1024;
    while ($got < $bodySize) {
        def bf as Frame init readFrame($c.socket, READ_TIMEOUT_MS, $c.frameMax, $by);
        if (not ($bf.ftype == FRAME_BODY)) {
            fail("expected a body frame, got frame type {$bf.ftype}");
        }
        if (len($bf.payload) == 0) {
            fail("empty body frame before the end of the body");
        }
        $frames = $frames + 1;
        if ($frames > $maxFrames) {
            throw Error{
                kind: "limit",
                message: "amqp: a message body of {$bodySize} bytes in over {$maxFrames} frames"
            };
        }
        $pending[] = $bf.payload;
        if (len($pending) >= BODY_BATCH) {
            $parts[] = binary.join($pending);
            $pending = [];
        }
        $got = $got + len($bf.payload);
    }
    if ($got > $bodySize) {
        fail("body frames carry {$got} bytes, header declared {$bodySize}");
    }
    $parts[] = binary.join($pending);
    return binary.join($parts);
}

# writeContentAndBody writes a Basic content-header frame (class, weight,
# body-size, property section) then the body split into frames no larger than the
# negotiated frame-max. `propBytes` is the encoded property-flags + property list
# (a two-byte "0000" for no properties). Shared by publish and publishMandatory.
func writeContentAndBody(c as Conn, body as bytes, propBytes as bytes, by as transport.Deadline) {
    def hdr as bytes;
    $hdr = putShort($hdr, CLS_BASIC);
    $hdr = putShort($hdr, 0); # weight (always 0)
    $hdr = putLongLong($hdr, len($body));
    $hdr = appendBytes($hdr, $propBytes); # property-flags + property list
    writeFrame($c.socket, FRAME_HEADER, $c.channel, $hdr, $by);

    if (len($body) > 0) {
        # A single FRAME_BODY over the broker's limit (RabbitMQ default 131072)
        # triggers a connection-level error and drops the connection. Each frame
        # carries 8 octets of overhead (1 type + 2 channel + 4 size + 1 end), so
        # the payload budget is frameMax - 8. A frameMax of 0 means no limit.
        def maxPayload as int init 0;
        if ($c.frameMax > 0) {
            $maxPayload = $c.frameMax - 8;
        }
        if ($maxPayload <= 0 or len($body) <= $maxPayload) {
            writeFrame($c.socket, FRAME_BODY, $c.channel, $body, $by);
        } else {
            def off as int init 0;
            def total as int init len($body);
            while ($off < $total) {
                def stop as int init $off + $maxPayload;
                if ($stop > $total) {
                    $stop = $total;
                }
                writeFrame($c.socket, FRAME_BODY, $c.channel, sliceBytes($body, $off, $stop), $by);
                $off = $stop;
            }
        }
    }
}

# --- handshake (private) ----------------------------------------------------

# saslPlain builds the SASL PLAIN response: NUL user NUL password.
func saslPlain(user as string, password as string) {
    return "\0" + $user + "\0" + $password;
}

func handshake(socket as net.Conn, opts as Options, by as transport.Deadline) {
    # protocol header: "AMQP" 0 0 9 1
    def hdr as bytes;
    $hdr = appendBytes($hdr, encoding.encode("utf-8", "AMQP"));
    $hdr = putOctet($hdr, 0);
    $hdr = putOctet($hdr, 0);
    $hdr = putOctet($hdr, 9);
    $hdr = putOctet($hdr, 1);
    writeAll($socket, $hdr, WRITE_TIMEOUT_MS, $by);

    # Connection.Start (we ignore the server properties / mechanisms).
    expectMethod($socket, 0, CLS_CONNECTION, CONN_START, "Connection.Start", $by);

    # Connection.Start-Ok: client-properties(table) mechanism response locale.
    def sok as bytes;
    $sok = appendBytes($sok, encodeClientProperties());
    $sok = putShortStr($sok, "PLAIN");
    $sok = putLongStr($sok, saslPlain($opts.user, $opts.password));
    $sok = putShortStr($sok, "en_US");
    writeMethod($socket, 0, CLS_CONNECTION, CONN_STARTOK, $sok, $by);

    # Connection.Tune: echo channel-max / frame-max, disable heartbeat. Bad
    # credentials get Connection.Close 403 ACCESS_REFUSED here instead
    # (readMethod throws it), as Start-Ok advertised authentication_failure_close.
    def tune as Method init expectMethod(
        $socket,
        0,
        CLS_CONNECTION,
        CONN_TUNE,
        "Connection.Tune",
        $by);
    def channelMax as int init readShort($tune.args, 0);
    def frameMax as int init readLong($tune.args, 2);
    if ($frameMax != 0 and $frameMax < FRAME_MIN_SIZE) {
        fail("the broker offers a frame-max of {$frameMax} bytes, under the protocol's minimum " +
            "of {FRAME_MIN_SIZE}");
    }
    def tok as bytes;
    $tok = putShort($tok, $channelMax);
    $tok = putLong($tok, $frameMax);
    $tok = putShort($tok, 0);
    writeMethod($socket, 0, CLS_CONNECTION, CONN_TUNEOK, $tok, $by);

    # Connection.Open: virtual-host, reserved shortstr, reserved bit.
    def open as bytes;
    $open = putShortStr($open, $opts.vhost);
    $open = putShortStr($open, "");
    $open = putOctet($open, 0);
    writeMethod($socket, 0, CLS_CONNECTION, CONN_OPEN, $open, $by);
    expectMethod($socket, $frameMax, CLS_CONNECTION, CONN_OPENOK, "Connection.Open-Ok", $by);

    # Channel.Open on channel 1 (reserved shortstr).
    def cho as bytes;
    $cho = putShortStr($cho, "");
    writeMethod($socket, CHANNEL, CLS_CHANNEL, CH_OPEN, $cho, $by);
    expectMethod($socket, $frameMax, CLS_CHANNEL, CH_OPENOK, "Channel.Open-Ok", $by);
    # Return the negotiated frame-max so publish can split large bodies (0 = no
    # limit).
    return $frameMax;
}

# --- API (exported) ---------------------------------------------------------

# dial opens the transport per opts.security: plaintext AMQP, or AMQPS (TLS on
# connect, broker certificate verified). A connection timeout bounds the dial.
# connectOptions bounds the connect (and the TLS handshake) by CONNECT_TIMEOUT_MS
# and the connect call's deadline.
func connectOptions(tls as bool, by as transport.Deadline) {
    return net.ConnectOptions{
        timeoutMs: transport.timeLeft($by, CONNECT_TIMEOUT_MS, "amqp"),
        tls: $tls
    };
}

# callDeadline is the deadline of a call that starts now (Conn.deadlineMs).
func callDeadline(c as Conn) as transport.Deadline {
    checkDeadline("Conn", $c.deadlineMs);
    return transport.deadlineIn($c.deadlineMs);
}

# checkDeadline refuses a negative deadlineMs of `what` (Options or Conn).
func checkDeadline(what as string, ms as int) {
    if ($ms < 0) {
        fail("{$what}.deadlineMs must not be negative (0 = none), got {$ms}");
    }
}

func dial(opts as Options, by as transport.Deadline) {
    if ($opts.port < 1 or $opts.port > 65535) {
        fail("port must be 1-65535, got {$opts.port}");
    }
    if ($opts.vhost == "") {
        fail("vhost must not be empty");
    }
    # NUL separates the fields of SASL PLAIN: in a user name it would move the
    # rest into the password (RFC 4616 allows it in neither).
    if (strings.contains($opts.user, "\0") or strings.contains($opts.password, "\0")) {
        fail("user and password must not contain NUL");
    }
    if ((len($opts.user) > 0 or len($opts.password) > 0) and
        not transport.encrypted($opts.security) and
        not transport.isLoopback($opts.host) and
        not $opts.allowInsecureAuth) {
        fail("refusing to send PLAIN credentials over an unencrypted connection (security None); " +
            "use Tls, or set allowInsecureAuth to force");
    }
    def addr as string init "{$opts.host}:{$opts.port}";
    match ($opts.security) {
        when Tls { return net.connect($addr, connectOptions(true, $by)); }
        when None { return net.connect($addr, connectOptions(false, $by)); }
        when Starttls {
            fail("STARTTLS is not supported; use transport.Security.Tls (AMQPS) or .None");
        }
    }
}

/**
 * Connect to a broker and open a channel.
 * @param opts {Options} the connection options
 * @return {Conn} the open connection
 * @throws {AmqpError} kind "amqp" on a handshake failure, or before connecting on a `port`
 *   outside 1-65535, an empty `vhost`, a `user` or `password` with a NUL, a negative
 *   `deadlineMs`, `.Starttls`, or credentials over `.None` to a host that is
 *   not loopback without `allowInsecureAuth`
 */
export func connect(opts as Options) as Conn {
    checkDeadline("Options", $opts.deadlineMs);
    def by as transport.Deadline init transport.deadlineIn($opts.deadlineMs);
    def socket as net.Conn init dial($opts, $by);
    # A failed AMQP handshake must not leak the socket; on success the caller
    # owns the open connection.
    errdefer net.close($socket);
    def frameMax as int init handshake($socket, $opts, $by);
    def c as Conn init newConn($socket, $frameMax);
    $c.deadlineMs = $opts.deadlineMs;
    return $c;
}

/**
 * Declare a queue (idempotent). `durable` survives a broker restart.
 * @param c {Conn} the connection
 * @param name {string} the queue name ("" for a server-generated name)
 * @param durable {bool} whether the queue is durable
 * @return {QueueInfo} the queue name and message / consumer counts
 * @throws {AmqpError} kind "amqp" on failure
 */
export func declareQueue(c as Conn, name as string, durable as bool) as QueueInfo {
    def flags as int init 0;
    if ($durable) {
        $flags = $flags | Q_DURABLE;
    }
    def empty as bytes;
    return declareQueueImpl($c, $name, $flags, putEmptyTable($empty));
}

/**
 * Declare a quorum queue: a Raft-replicated queue type for high availability and
 * data safety. Sets the `x-queue-type=quorum` argument. Quorum queues are always
 * durable (there is no durable flag) and cannot be server-named, so `name` must
 * be non-empty. Re-declaring must use the same type, so do not also declare the
 * same name as a classic queue.
 * @param c {Conn} the connection
 * @param name {string} the queue name (non-empty)
 * @return {QueueInfo} the queue name and message / consumer counts
 * @throws {AmqpError} kind "amqp" on an empty name or a declare failure
 */
export func declareQuorumQueue(c as Conn, name as string) as QueueInfo {
    if ($name == "") {
        fail("declareQuorumQueue: a quorum queue must have a non-empty name (server-named quorum " +
            "queues are not allowed)");
    }
    def empty as bytes;
    def table as bytes init putStringTable($empty, {"x-queue-type": "quorum"});
    return declareQueueImpl($c, $name, Q_DURABLE, $table);
}

# declareQueueImpl issues Queue.Declare with pre-computed flags and a fully
# encoded arguments field-table, then parses Declare-Ok into a QueueInfo. Shared
# by declareQueue (empty arguments) and declareQuorumQueue (x-queue-type).
func declareQueueImpl(c as Conn, name as string, flags as int, table as bytes) {
    def args as bytes;
    $args = putShort($args, 0); # reserved
    $args = putShortStr($args, $name);
    $args = putOctet($args, $flags);
    $args = appendBytes($args, $table); # arguments field-table
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, $c.channel, CLS_QUEUE, Q_DECLARE, $args, $by);
    def ok as Method init expectMethod(
        $c.socket,
        $c.frameMax,
        CLS_QUEUE,
        Q_DECLAREOK,
        "Queue.Declare-Ok",
        $by);
    def qname as string init readShortStr($ok.args, 0);
    def off as int init 1 + byteLen($qname);
    def messageCount as int init readLong($ok.args, $off);
    def consumerCount as int init readLong($ok.args, $off + 4);
    return QueueInfo{name: $qname, messageCount: $messageCount, consumerCount: $consumerCount};
}

/**
 * Declare an exchange (idempotent, durable). `exType` is "direct", "topic", or
 * "fanout".
 * @param c {Conn} the connection
 * @param name {string} the exchange name
 * @param exType {string} the exchange type ("direct" / "topic" / "fanout")
 * @throws {AmqpError} kind "amqp" on failure
 */
export func declareExchange(c as Conn, name as string, exType as string) as null {
    def args as bytes init encodeExchangeDeclare($name, $exType, true);
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, $c.channel, CLS_EXCHANGE, EX_DECLARE, $args, $by);
    expectMethod($c.socket, $c.frameMax, CLS_EXCHANGE, EX_DECLAREOK, "Exchange.Declare-Ok", $by);
}

/**
 * Bind a queue to an exchange with a routing key. For a "fanout" exchange the
 * routing key is ignored; for "direct" it is matched exactly; for "topic" it is
 * a pattern (`*` / `#`).
 * @param c {Conn} the connection
 * @param queue {string} the queue name
 * @param exchange {string} the exchange name
 * @param pattern {string} the binding routing key / pattern
 * @throws {AmqpError} kind "amqp" on failure
 */
export func bindQueue(c as Conn, queue as string, exchange as string, pattern as string) as null {
    def args as bytes init encodeQueueBind($queue, $exchange, $pattern);
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, $c.channel, CLS_QUEUE, Q_BIND, $args, $by);
    expectMethod($c.socket, $c.frameMax, CLS_QUEUE, Q_BINDOK, "Queue.Bind-Ok", $by);
}

/**
 * Publish a message body to an exchange with a routing key, optionally
 * carrying message properties (content-type, persistence, correlation-id,
 * reply-to). Use exchange "" for the default exchange (routing key = queue
 * name). Build the property set with `Properties{...}`; an unset field ("" /
 * false) is omitted from the wire.
 * @param c {Conn} the connection
 * @param exchange {string} the exchange name ("" for the default)
 * @param routingKey {string} the routing key
 * @param body {bytes} the message body
 * @param props? {Properties} the message properties; left out, none
 * @throws {AmqpError} kind "amqp" on failure
 */
export func publish(
    c as Conn,
    exchange as string,
    routingKey as string,
    body as bytes,
    props? as Properties) as null {
    publishImpl($c, $exchange, $routingKey, $body, $props, false);
}

/**
 * Publish a message with the mandatory flag: a message no queue takes (no
 * binding matches its routing key) comes back to the publisher as a
 * Basic.Return instead of being dropped. Use it in confirm mode: the return
 * arrives before the publish's confirm, and `waitConfirm` throws it as an
 * `AmqpError` with `scope` `"return"` and `replyCode` 312 (NO_ROUTE). Outside
 * confirm mode nothing waits for the return, and the next call that reads a
 * reply fails on it.
 * @param c {Conn} the connection
 * @param exchange {string} the exchange name ("" for the default)
 * @param routingKey {string} the routing key
 * @param body {bytes} the message body
 * @param props? {Properties} the message properties
 * @throws {AmqpError} kind "amqp" on failure
 */
export func publishMandatory(
    c as Conn,
    exchange as string,
    routingKey as string,
    body as bytes,
    props? as Properties) as null {
    publishImpl($c, $exchange, $routingKey, $body, $props, true);
}

# publishImpl writes Basic.Publish, the content header and the body frames.
func publishImpl(
    c as Conn,
    exchange as string,
    routingKey as string,
    body as bytes,
    props as Properties,
    mandatory as bool) {
    # Everything that can be refused is encoded before a byte is written.
    def args as bytes init encodeBasicPublish($exchange, $routingKey, $mandatory);
    def propBytes as bytes init encodeProperties($props);
    def by as transport.Deadline init callDeadline($c);
    # The confirm state is held across the write, so delivery tags follow the
    # order publishes reach the wire.
    def st as ConfirmState init channel.recv($c.confirms);
    if ($st.on) {
        if ($mandatory) {
            if ($st.sentCount >= MAX_MANDATORY) {
                channel.send($c.confirms, $st);
                throw mandatoryLimit();
            }
            $st = pushSent($st, Sent{seq: $st.next, exchange: $exchange, routingKey: $routingKey});
        }
        $st.next = $st.next + 1;
    }
    try {
        writeMethod($c.socket, $c.channel, CLS_BASIC, B_PUBLISH, $args, $by);
        writeContentAndBody($c, $body, $propBytes, $by);
    } catch (e) {
        # Part of the message may be out, also when the task was cancelled
        # between two frames.
        net.close($c.socket);
        channel.send($c.confirms, $st);
        throw $e;
    }
    channel.send($c.confirms, $st);
}

/**
 * Publish a text message (UTF-8). Convenience over publish.
 * @param c {Conn} the connection
 * @param exchange {string} the exchange name ("" for the default)
 * @param key {string} the routing key
 * @param text {string} the message text
 * @throws {AmqpError} kind "amqp" on failure
 */
export func publishText(c as Conn, exchange as string, key as string, text as string) as null {
    publish($c, $exchange, $key, encoding.encode("utf-8", $text));
}

/**
 * Put the channel into publisher-confirm mode (Confirm.Select). After this, each
 * publish is confirmed by the broker; call waitConfirm once per publish to block
 * for that confirmation. A skipped waitConfirm leaves its confirm unread: the
 * next waitConfirm returns that older confirm, and any other call that reads a
 * reply (declare, get, consume, ...) fails on it, which closes the connection;
 * only `close` discards it.
 * Publishing a batch first and then calling waitConfirm once per publish works
 * too. Idempotent.
 * @param c {Conn} the connection
 * @throws {AmqpError} kind "amqp" on failure
 */
export func confirmSelect(c as Conn) as null {
    def args as bytes init encodeConfirmSelect();
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, $c.channel, CLS_CONFIRM, CONFIRM_SELECT, $args, $by);
    expectMethod($c.socket, $c.frameMax, CLS_CONFIRM, CONFIRM_SELECTOK, "Confirm.Select-Ok", $by);
    def st as ConfirmState init channel.recv($c.confirms);
    $st.on = true;
    channel.send($c.confirms, $st);
}

/**
 * Block for the broker's confirmation of the oldest publish not yet reported
 * (only valid after confirmSelect) and report it. Returns true on Basic.Ack (the
 * broker took responsibility for the message) and false on Basic.Nack (the
 * broker could not). One Basic.Ack / Basic.Nack with `multiple` set confirms
 * every publish up to its delivery tag; the later calls return those results
 * without reading. Calling it with no publish outstanding is an error.
 * A `publishMandatory` message the broker returned (no queue took it) throws
 * once its confirm has been read, so the channel stays usable.
 * @param c {Conn} the connection
 * @return {bool} true when confirmed, false when nacked
 * @throws {AmqpError} kind "amqp": scope "return" (312 NO_ROUTE) for a returned message
 */
export func waitConfirm(c as Conn) as bool {
    def got as Confirmed init nextConfirm($c);
    if (len($got.returned) > 0) {
        throw $got.returned[0];
    }
    return $got.ok;
}

# Confirmed is the confirm of one publish: whether the broker took it, and the
# error of its Basic.Return, if it came back (private).
def struct Confirmed {
    ok as bool,
    returned as list of AmqpError
};

# nextConfirm waits for the confirm of the oldest publish not yet reported.
func nextConfirm(c as Conn) as Confirmed {
    def by as transport.Deadline init callDeadline($c);
    def st as ConfirmState init channel.recv($c.confirms);
    def target as int init $st.waited + 1;
    if (not $st.on) {
        channel.send($c.confirms, $st);
        fail("waitConfirm before confirmSelect");
    }
    if ($target >= $st.next) {
        channel.send($c.confirms, $st);
        fail("waitConfirm with no publish awaiting a confirm");
    }
    # No try around the steps: `$st = confirmStep(..., $st)` then changes the
    # state in place. So a failure, or a cancelled task, loses it here, and the
    # connection with it.
    errdefer abandonConfirms($c);
    while (not confirmed($st, $target)) {
        $st = confirmStep($c, $st, $by);
    }
    def ok as bool init $target <= $st.covered;
    if (maps.has($st.single, $target)) {
        $ok = $st.single[$target];
        $st.single = maps.delete($st.single, $target);
    }
    $st.waited = $target;
    $st = dropMandatory($st, $target);
    def returned as list of Returned init [];
    def mine as list of AmqpError init [];
    for (def r in $st.returned) {
        if ($r.seq == $target) {
            $mine[] = $r.err;
        } else {
            $returned[] = $r;
        }
    }
    $st.returned = $returned;
    channel.send($c.confirms, $st);
    return Confirmed{ok: $ok, returned: $mine};
}

# confirmed reports whether the broker has confirmed delivery tag `tag`.
func confirmed(st as ConfirmState, tag as int) {
    return $tag <= $st.covered or maps.has($st.single, $tag);
}

# abandonConfirms closes the connection of a waitConfirm that failed and puts a
# confirm state in the place of the lost one, so other copies of the Conn do not
# wait for it: with a publish outstanding, whose waitConfirm then finds the
# connection closed.
func abandonConfirms(c as Conn) {
    net.close($c.socket);
    def st as ConfirmState init newConfirmState();
    $st.on = true;
    $st.next = 2;
    channel.send($c.confirms, $st);
}

# confirmStep reads one frame waitConfirm waits through - a Basic.Ack /
# Basic.Nack, or a Basic.Return with its content - and records it.
func confirmStep(c as Conn, st as ConfirmState, by as transport.Deadline) as ConfirmState {
    def m as Method init readMethod($c.socket, READ_TIMEOUT_MS, $c.frameMax, $by);
    if ($m.classId == CLS_BASIC and $m.methodId == B_RETURN) {
        def err as AmqpError init returnedError($m.args);
        def off as int init 3 + byteLen($err.replyText);
        def exchange as string init readShortStr($m.args, $off);
        $off = $off + 1 + byteLen($exchange);
        def routingKey as string init readShortStr($m.args, $off);
        readMessageBody($c, $by);
        return matchReturn($st, $exchange, $routingKey, $err);
    }
    if (not ($m.classId == CLS_BASIC and ($m.methodId == B_ACK or $m.methodId == B_NACK))) {
        fail("expected a publisher confirm (Basic.Ack / Basic.Nack), got class " +
            "{$m.classId} method {$m.methodId}");
    }
    if (len($m.args) < 9) {
        fail("short publisher confirm");
    }
    def tag as int init readLongLong($m.args, 0);
    return noteConfirm($st, $tag, ($m.args[8] & 1) == 1, $m.methodId == B_ACK);
}

# checkConfirm throws for a confirm of a tag never published or confirmed
# twice, a protocol error.
func checkConfirm(st as ConfirmState, tag as int) {
    if ($tag < 1 or $tag >= $st.next) {
        fail("publisher confirm for delivery tag {$tag}, but {$st.next - 1} publishes were sent");
    }
    if ($tag <= $st.covered or $tag <= $st.waited or maps.has($st.single, $tag)) {
        fail("publisher confirm for delivery tag {$tag} twice");
    }
    return;
}

# noteConfirm records a Basic.Ack (ok) or Basic.Nack for delivery tag `tag`;
# with `multiple` it confirms every unconfirmed tag up to `tag` as well. A tag
# never published or confirmed twice is a protocol error.
func noteConfirm(st as ConfirmState, tag as int, multiple as bool, ok as bool) as ConfirmState {
    checkConfirm($st, $tag);
    if (not $multiple) {
        $st.single[$tag] = $ok;
        return $st;
    }
    if (not $ok) {
        # every covered tag not confirmed one by one is nacked
        def from as int init $st.covered + 1;
        if ($st.waited + 1 > $from) {
            $from = $st.waited + 1;
        }
        for (def t in $from..$tag + 1) {
            if (not maps.has($st.single, $t)) {
                $st.single[$t] = false;
            }
        }
    }
    $st.covered = $tag;
    return $st;
}

# matchReturn records a Basic.Return against the publishMandatory entry it is
# for: the oldest unconfirmed one to the same exchange and routing key. The
# broker returns a message before it confirms it, and returns in publish
# order, so the entries ahead of the match can no longer be returned and leave
# the FIFO with it. A Return that matches no entry is a protocol error.
func matchReturn( # lint-disable: L205
    st as ConfirmState,
    exchange as string,
    routingKey as string,
    err as AmqpError) as ConfirmState {
    $st = fillFront($st);
    while ($st.head < len($st.front)) {
        def s as Sent init $st.front[$st.head];
        $st.head = $st.head + 1;
        $st.sentCount = $st.sentCount - 1;
        if (not confirmed($st, $s.seq) and $s.exchange == $exchange and
            $s.routingKey == $routingKey) {
            $st.returned[] = Returned{seq: $s.seq, err: $err};
            return $st;
        }
        $st = fillFront($st);
    }
    fail("Basic.Return for exchange '{$exchange}' routing key '{$routingKey}' matches no " +
        "unconfirmed publishMandatory");
    return $st;
}

# dropMandatory forgets the publishMandatory entries up to `tag` (reported).
func dropMandatory(st as ConfirmState, tag as int) as ConfirmState {
    $st = fillFront($st);
    while ($st.head < len($st.front) and $st.front[$st.head].seq <= $tag) {
        $st.head = $st.head + 1;
        $st.sentCount = $st.sentCount - 1;
        $st = fillFront($st);
    }
    return $st;
}

/**
 * Pull the next message from a queue with Basic.Get. When `autoAck` is false,
 * ack the returned message with `ack`.
 * @param c {Conn} the connection
 * @param queue {string} the queue name
 * @param autoAck {bool} whether the broker should auto-acknowledge
 * @return {Message} the message (its `empty` field is true when none was ready)
 * @throws {AmqpError} kind "amqp" on failure
 */
export func get(c as Conn, queue as string, autoAck as bool) as Message {
    def args as bytes;
    $args = putShort($args, 0); # reserved
    $args = putShortStr($args, $queue);
    def noAck as int init 0;
    if ($autoAck) {
        $noAck = 1;
    }
    $args = putOctet($args, $noAck);
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, $c.channel, CLS_BASIC, B_GET, $args, $by);

    def m as Method init readMethod($c.socket, READ_TIMEOUT_MS, $c.frameMax, $by);
    try {
        return messageFrom($c, $m, $by);
    } catch (e) {
        # the message body may still be on the wire
        net.close($c.socket);
        throw $e;
    }
}

# messageFrom decodes the reply `m` to Basic.Get, reading the content that
# follows a Get-Ok.
func messageFrom(c as Conn, m as Method, by as transport.Deadline) as Message {
    if ($m.classId == CLS_BASIC and $m.methodId == B_GETEMPTY) {
        return Message{
            empty: true,
            deliveryTag: 0,
            exchange: "",
            routingKey: "",
            body: emptyBytes()
        };
    }
    if (not ($m.classId == CLS_BASIC and $m.methodId == B_GETOK)) {
        fail("unexpected reply to Basic.Get");
    }
    # Get-Ok: delivery-tag(u64) redelivered(bit) exchange(shortstr) routing-key(shortstr)
    # message-count(u32)
    def deliveryTag as int init readLongLong($m.args, 0);
    def off as int init 9; # 8 (delivery-tag) + 1 (redelivered bit)
    def exchange as string init readShortStr($m.args, $off);
    $off = $off + 1 + byteLen($exchange);
    def routingKey as string init readShortStr($m.args, $off);

    # content header frame + body frame(s) carry the message body.
    def body as bytes init readMessageBody($c, $by);
    return Message{
        empty: false,
        deliveryTag: $deliveryTag,
        exchange: $exchange,
        routingKey: $routingKey,
        body: $body
    };
}

/**
 * Acknowledge a delivered message by its tag.
 * @param c {Conn} the connection
 * @param deliveryTag {int} the delivery tag from a got Message
 */
export func ack(c as Conn, deliveryTag as int) as null {
    def args as bytes;
    $args = putLongLong($args, $deliveryTag);
    $args = putOctet($args, 0); # multiple = false
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, $c.channel, CLS_BASIC, B_ACK, $args, $by);
}

/**
 * Negatively acknowledge a delivered message (Basic.Nack). With `requeue` true
 * the broker re-queues the message for redelivery; with false it is dropped (or
 * dead-lettered if configured). Nacks a single message (not "multiple").
 * @param c {Conn} the connection
 * @param deliveryTag {int} the delivery tag from a Message / Delivery
 * @param requeue {bool} whether the broker should re-queue the message
 */
export func nack(c as Conn, deliveryTag as int, requeue as bool) as null {
    def args as bytes init encodeBasicNack($deliveryTag, false, $requeue);
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, $c.channel, CLS_BASIC, B_NACK, $args, $by);
}

/**
 * Limit how many unacknowledged deliveries the broker pushes to each consumer
 * started on this channel afterwards (Basic.Qos prefetch-count). Call it before
 * `consume`: without it the broker pushes the whole queue at once, and a
 * consumer that crashes holds every message unacked until its connection
 * closes. `0` removes the limit. Does not affect `get`.
 * @param c {Conn} the connection
 * @param prefetchCount {int} the most unacked deliveries per consumer, 0 to 65535 (0 = no limit)
 * @throws {AmqpError} kind "amqp" on a count out of range or a refusal
 */
export func qos(c as Conn, prefetchCount as int) as null {
    if ($prefetchCount < 0 or $prefetchCount > PREFETCH_MAX) {
        fail("qos: prefetch count {$prefetchCount} outside 0..{PREFETCH_MAX}");
    }
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, $c.channel, CLS_BASIC, B_QOS, encodeBasicQos($prefetchCount), $by);
    expectMethod($c.socket, $c.frameMax, CLS_BASIC, B_QOSOK, "Basic.Qos-Ok", $by);
}

/**
 * Start a server-pushed subscription with Basic.Consume and return the consumer
 * tag (the broker generates one). Follow with receiveDelivery in a loop - wrap it
 * in a `spawn` so the pushed deliveries do not block the rest of the program.
 * When `autoAck` is false, ack (or nack) each Delivery by its deliveryTag.
 * @param c {Conn} the connection
 * @param queue {string} the queue name
 * @param autoAck {bool} whether the broker should auto-acknowledge each delivery
 * @return {string} the consumer tag (pass to cancelConsume)
 * @throws {AmqpError} kind "amqp" on failure
 */
export func consume(c as Conn, queue as string, autoAck as bool) as string {
    def args as bytes init encodeBasicConsume($queue, "", $autoAck);
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, $c.channel, CLS_BASIC, B_CONSUME, $args, $by);
    def ok as Method init expectMethod(
        $c.socket,
        $c.frameMax,
        CLS_BASIC,
        B_CONSUMEOK,
        "Basic.Consume-Ok",
        $by);
    return readShortStr($ok.args, 0);
}

/**
 * Block for the next server-pushed message (Basic.Deliver + content header + body
 * frame(s)) and return it as a Delivery. Only valid after consume. This is the
 * cooperative receive loop: there is no callback - the app calls receiveDelivery
 * repeatedly, typically from inside its own `spawn`, and acts on each Delivery.
 * A task cancelled while it waits leaves the connection open; any failure once a
 * delivery has started arriving closes it.
 * @param c {Conn} the connection
 * @return {Delivery} the next delivered message
 * @throws {AmqpError} kind "amqp" on a non-delivery frame or a dropped connection
 */
export func receiveDelivery(c as Conn) as Delivery {
    def first as bytes init readFirst($c.socket, 0);
    # The deadline starts with the delivery, not with the wait for it.
    def by as transport.Deadline init callDeadline($c);
    def m as Method init methodIn($c.socket, readRest($c.socket, $first, $c.frameMax, $by));
    if (not ($m.classId == CLS_BASIC and $m.methodId == B_DELIVER)) {
        net.close($c.socket);
        fail("expected Basic.Deliver, got class {$m.classId} method {$m.methodId}");
    }
    return readDelivery($c, $m, $by);
}

# readDelivery reads the content that follows the Basic.Deliver `m`. A failure
# closes the connection.
func readDelivery(c as Conn, m as Method, by as transport.Deadline) as Delivery {
    def body as bytes init readMessageBody($c, $by);
    try {
        return deliveryFrom($m.args, $body);
    } catch (e) {
        net.close($c.socket);
        throw $e;
    }
}

# checkInFlight refuses more deliveries, or bytes of their bodies, than
# cancelConsume holds.
func checkInFlight(count as int, size as int) {
    if ($count > MAX_IN_FLIGHT) {
        throw Error{
            kind: "limit",
            message: "amqp: over {MAX_IN_FLIGHT} deliveries in flight at cancelConsume"
        };
    }
    transport.checkReceiveSize($size, "amqp deliveries in flight at cancelConsume");
}

/**
 * Cancel a subscription started with consume (Basic.Cancel). After this the
 * broker sends no further deliveries for that consumer tag. Deliveries it had
 * already sent are returned, oldest first: handle and ack them, or nack them
 * with `requeue`. Left alone, the broker requeues them when the connection
 * closes; with `autoAck` they are gone from the queue, so handle them.
 * @param c {Conn} the connection
 * @param consumerTag {string} the consumer tag returned by consume
 * @return {list of Delivery} the deliveries received before the cancel took effect (often empty)
 * @throws {AmqpError} kind "amqp" on failure
 * @throws {Error} kind "limit" for over 65535 such deliveries or 64 MiB of bodies, which closes
 *   the connection (call `qos` before `consume` to bound them)
 */
export func cancelConsume(c as Conn, consumerTag as string) as list of Delivery {
    def args as bytes init encodeBasicCancel($consumerTag);
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, $c.channel, CLS_BASIC, B_CANCEL, $args, $by);
    def late as list of Delivery init [];
    def size as int init 0;
    while (true) { # lint-disable: L105
        def m as Method init readMethod($c.socket, READ_TIMEOUT_MS, $c.frameMax, $by);
        if ($m.classId == CLS_BASIC and $m.methodId == B_CANCELOK) {
            return $late;
        }
        if (not ($m.classId == CLS_BASIC and $m.methodId == B_DELIVER)) {
            net.close($c.socket);
            fail("expected Basic.Cancel-Ok, got class {$m.classId} method {$m.methodId}" +
                pendingHint($m));
        }
        def d as Delivery init readDelivery($c, $m, $by);
        $size = $size + len($d.body);
        $late[] = $d;
        try {
            checkInFlight(len($late), $size);
        } catch (e) {
            net.close($c.socket);
            throw $e;
        }
    }
}

# isClosed reports whether this side has closed the socket.
func isClosed(socket as net.Conn) as bool {
    try {
        net.setReadDeadline($socket, 0);
        return false;
    } catch (e) {
        return $e.kind == "closed";
    }
}

/**
 * Close the connection cleanly (Connection.Close) and shut the socket. Frames
 * the broker sent before it saw the Close are read and discarded on the way to
 * Close-Ok: publisher confirms nobody waited for, returned messages, and
 * deliveries to a consumer still active. Any other method is a protocol error.
 * On a connection already closed (by an earlier `close`, or by a failure) it
 * does nothing.
 * @param c {Conn} the connection
 * @throws {AmqpError} kind "amqp" on an unexpected reply
 */
export func close(c as Conn) as null {
    if (isClosed($c.socket)) {
        return;
    }
    # The socket is shut even when the polite Connection.Close dialogue throws
    # (a dead broker must not leak the fd).
    defer net.close($c.socket);
    def args as bytes;
    $args = putShort($args, 200); # reply code: OK
    $args = putShortStr($args, ""); # reply text
    $args = putShort($args, 0); # class-id
    $args = putShort($args, 0); # method-id
    def by as transport.Deadline init callDeadline($c);
    writeMethod($c.socket, 0, CLS_CONNECTION, CONN_CLOSE, $args, $by);
    def done as bool init false;
    while (not $done) {
        def m as Method init readMethod($c.socket, READ_TIMEOUT_MS, $c.frameMax, $by);
        if ($m.classId == CLS_CONNECTION and $m.methodId == CONN_CLOSEOK) {
            $done = true;
        } elseif ($m.classId == CLS_BASIC and ($m.methodId == B_ACK or $m.methodId == B_NACK)) {
            # an unread publisher confirm
        } elseif ($m.classId == CLS_BASIC and
            ($m.methodId == B_RETURN or $m.methodId == B_DELIVER)) {
            readMessageBody($c, $by); # a returned message / an in-flight delivery
        } else {
            fail("expected Connection.Close-Ok, got class {$m.classId} method {$m.methodId}");
        }
    }
}
