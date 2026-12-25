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
