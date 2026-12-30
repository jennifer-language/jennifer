# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

/**
 * The shared connection-transport security mode, used by every network-client
 * module that opens a socket (`smtp`, `pop`, `imap`, `redis`, `amqp`, `mqtt`).
 * One closed enum instead of a stringly-typed `security` field per module, so a
 * value is typed and a typo is a compile-time error, not a silent plaintext
 * downgrade.
 *
 * `Security.None` is plaintext, `Security.Tls` is implicit TLS on connect, and
 * `Security.Starttls` is an in-band upgrade after connecting (SMTP STARTTLS,
 * POP3 STLS, IMAP STARTTLS). A module that has no in-band upgrade (`redis`,
 * `amqp`, `mqtt`) rejects `Security.Starttls` with a clear error rather than
 * treating it as anything else.
 *
 * Build a connection option with a variant directly:
 * `smtp.Options{security: transport.Security.Starttls, ...}` - which needs
 * `import "transport.j" as transport;` alongside the client module.
 * @module transport
 * @note `redis`, `amqp` and `mqtt` refuse `Starttls`.
 * @example
 * import "transport.j" as transport;
 * import "smtp.j" as smtp;
 * def o as smtp.Options init smtp.Options{
 *     host: "smtp.example.com", port: 587, security: transport.Security.Starttls,
 *     clientName: "me", user: "u", pass: "p", allowInsecureAuth: false};
 */

use regex;
use strings;
use time;
use math;

/**
 * A connection's transport security mode.
 * - `None` - plaintext (no encryption).
 * - `Tls` - implicit TLS negotiated on connect (SMTPS / POP3S / IMAPS / rediss / ...).
 * - `Starttls` - connect in plaintext, then upgrade in-band (SMTP STARTTLS, POP3
 *   STLS, IMAP STARTTLS). Only the protocols with an upgrade command accept it.
 */
export def enum Security {
    None,
    Tls,
    Starttls
};

/**
 * Whether a security mode encrypts the connection (`Tls` or `Starttls`). `None`
 * is the only unencrypted mode. Handy for a "refuse to send credentials over
 * plaintext" guard.
 * @param s {Security} the security mode
 * @return {bool} true if the connection is (or becomes) encrypted
 */
export func encrypted(s as Security) as bool {
    match ($s) {
        when None { return false; }
        when Tls { return true; }
        when Starttls { return true; }
    }
}

/**
 * Whether a connection's host is this machine, where credentials in clear text
 * never cross a network: `localhost`, 127.0.0.0/8 or `::1` (with or without
 * brackets). Any other name is false, also one that resolves to a loopback
 * address. The client modules exempt such a host from their "refuse to send
 * credentials over plaintext" guard.
 * @param host {string} the host, without a port
 * @return {bool} true for a loopback host
 * @example
 * transport.isLoopback("127.0.0.1");   # true
 * transport.isLoopback("192.0.2.7");   # false
 */
export func isLoopback(host as string) as bool {
    def h as string init strings.lower($host);
    if ($h == "localhost" or $h == "::1" or $h == "[::1]") {
        return true;
    }
    return regex.matches('^127(\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])){3}$', $h);
}

# --- received-data cap (shared across the wire-client modules) ----------------

/**
 * The tree-wide 64 MiB ceiling on a single received payload. A wire client that
 * reads a size (or grows a buffer) from an untrusted peer checks it against this
 * with `checkReceiveSize`, so a hostile server cannot drive the recover-less
 * interpreter to an unbounded allocation. One shared constant instead of a
 * per-module copy, so the whole client suite caps identically.
 */
export def const MAX_RECEIVED_BYTES as int init 67108864;

/**
 * Reject a received / declared size that is negative or exceeds
 * `MAX_RECEIVED_BYTES`, raising a catchable `Error` that names `what`: kind
 * `"transport"` for a negative size, `"limit"` for one above the cap. Call it
 * on a peer-declared body / literal size before reading it, and on an
 * accumulating buffer's length inside a read loop, so an endless or oversized
 * stream fails typed instead of exhausting memory.
 * @param n {int} the size to check (a declared size, or a running buffer length)
 * @param what {string} a short label for the message (e.g. "amqp message body")
 * @throws {Error} kind "transport" for a negative size, "limit" above `MAX_RECEIVED_BYTES`
 */
export func checkReceiveSize(n as int, what as string) as null {
    if ($n < 0) {
        throw Error{kind: "transport", message: "{$what} declares a negative size ({$n})"};
    }
    if ($n > MAX_RECEIVED_BYTES) {
        throw Error{
            kind: "limit",
            message: "{$what} exceeds the {MAX_RECEIVED_BYTES}-byte receive limit"
        };
    }
}

# --- whole-exchange deadline (shared across the wire-client modules) ----------

/**
 * When an exchange must be over, from `deadlineIn`. The clients whose
 * `Options` have a `deadlineMs` carry it through the reads and writes of one
 * call: their idle timeout (`timeoutMs`) bounds a stall, so a peer that sends a
 * byte now and then holds a call as long as it likes; this bounds the whole.
 * @field atMs {int} the instant in Unix milliseconds; 0 is no deadline
 */
export def struct Deadline {
    atMs as int init 0
};

/**
 * The deadline `ms` milliseconds from now. 0 and `math.MAX_INT` are none.
 * @param ms {int} the most an exchange may take, in milliseconds
 * @return {Deadline} the deadline
 * @throws {Error} kind "transport" for a negative `ms`
 * @example
 * def by as transport.Deadline init transport.deadlineIn(5000);
 * net.setReadDeadline($conn, transport.timeLeft($by, 30000, "myclient"));
 */
export func deadlineIn(ms as int) as Deadline {
    if ($ms < 0) {
        throw Error{kind: "transport", message: "transport.deadlineIn: ms must be >= 0, got {$ms}"};
    }
    def now as int init time.unixMilliseconds(time.now());
    if ($ms == 0 or $ms > math.MAX_INT - $now) {
        return Deadline{atMs: 0};
    }
    return Deadline{atMs: $now + $ms};
}

/**
 * How long the next read or write may wait: `timeoutMs`, or what is left until
 * the deadline when that is less. 0 means no limit, both for `timeoutMs` and in the
 * result, as `net.setReadDeadline` takes it.
 * @param by {Deadline} the exchange's deadline
 * @param timeoutMs {int} the idle timeout in milliseconds (0 = none)
 * @param what {string} the client, for the message (e.g. "redis")
 * @return {int} the milliseconds to wait, 0 for no limit
 * @throws {Error} kind "timeout" once the deadline has passed
 */
export func timeLeft(by as Deadline, timeoutMs as int, what as string) as int {
    if ($by.atMs == 0) {
        return $timeoutMs;
    }
    def left as int init $by.atMs - time.unixMilliseconds(time.now());
    if ($left <= 0) {
        throw Error{kind: "timeout", message: "{$what}: not done within deadlineMs"};
    }
    if ($timeoutMs > 0 and $timeoutMs < $left) {
        return $timeoutMs;
    }
    return $left;
}
