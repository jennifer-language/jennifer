# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * A simple SNTP client (RFC 4330 / 5905): query a time server over UDP and get
 * back its time plus the local clock offset and round-trip delay. This is the
 * one-shot query half of NTP - it speaks the standard NTP wire protocol (the
 * 48-byte packet on port 123) but does not discipline the clock or run as a
 * daemon; it reports the measurement and leaves acting on it to the caller.
 *
 * The packet is packed / unpacked with `bytes` and the bitwise operators, and
 * NTP timestamps (seconds since 1900) are converted to `time.Time` through
 * `time`. Needs the default `jennifer` binary (`net`); a query throws an
 * `ntp.NtpError` (kind "ntp") on an unsound reply, or a
 * Kiss-o'-Death, whose code (`RATE`: back off, `DENY` / `RSTR`: stop asking
 * this server) is the `kissCode` field. No reply within the timeout is the
 * generic kind `"timeout"` (an `Error`); a socket failure (an unresolvable
 * host) is a `net.NetError` (kind `"net"`).
 * @module ntp
 * @note Never sets the clock.
 * @example
 * import "ntp.j" as ntp;
 * use io; use time;
 * def r as ntp.Result init ntp.query("pool.ntp.org");
 * io.printf("server time: %s  offset: %d ms\n", time.iso($r.serverTime),
 *     time.milliseconds($r.offset));
 */
use net;
use time;
use binary;
use convert;
use math;
use strings;

# NTP counts seconds from 1900-01-01; Unix time from 1970-01-01.
def const NTP_UNIX_OFFSET as int init 2208988800;
def const DEFAULT_TIMEOUT as int init 5000;
def const ONE_SECOND as int init 1000000000;
# MAX_STRAY bounds the datagrams a query discards (short, late, spoofed or
# answering another request), so a flood cannot hold the query until its deadline.
def const MAX_STRAY as int init 64;

/**
 * The result of a query.
 * @field serverTime {time.Time} the server's transmit time
 * @field offset {time.Duration} the local clock offset (server minus local)
 * @field delay {time.Duration} the measured round-trip delay
 */
export def struct Result {
    serverTime as time.Time,
    offset as time.Duration,
    delay as time.Duration
};

/**
 * A failed NTP query. Every error of kind `"ntp"` is one, so its fields are safe
 * to read once the kind matches.
 * @field kind {string} always `"ntp"`
 * @field message {string} what went wrong
 * @field kissCode {string} a Kiss-o'-Death's four-letter code (RFC 5905 7.4: `RATE` - poll less
 *   often; `DENY`, `RSTR` - stop querying this server; `INIT`, `STEP`, ...), non-printable bytes as
 *   `?`; "" for any other failure
 * @example
 * import "ntp.j" as ntp;
 * use io;
 * try {
 *     def r as ntp.Result init ntp.query("pool.ntp.org");
 * } catch (e) {
 *     if ($e.kind == "ntp" and ($e.kissCode == "DENY" or $e.kissCode == "RSTR")) {
 *         io.printf("the server refuses us; use another\n");
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct NtpError {
    kind as string,
    message as string,
    kissCode as string
};

func fail(msg as string) {
    throw NtpError{kind: "ntp", message: $msg, kissCode: ""};
}

# --- packet codec (private) -------------------------------------------------

# appendUint appends a 32-bit big-endian value to a byte buffer.
func appendUint(b as bytes, v as int) {
    $b[] = ($v >> 24) & 0xff;
    $b[] = ($v >> 16) & 0xff;
    $b[] = ($v >> 8) & 0xff;
    $b[] = $v & 0xff;
    return $b;
}

# readUint reads a 32-bit big-endian value at a byte offset.
func readUint(b as bytes, off as int) {
    return binary.readUint("be", $b, $off, 4);
}

# buildRequest builds a 48-byte client request (LI=0, version 4, mode 3 client)
# with the transmit timestamp set to the given instant.
func buildRequest(orig as time.Time) {
    def pkt as bytes;
    $pkt[] = 0x23;
    for (def i in 1..40) {
        $pkt[] = 0;
    }
    def secs as int init time.unix($orig) + NTP_UNIX_OFFSET;
    def frac as int init ((time.unixNanos($orig) % ONE_SECOND) << 32) // ONE_SECOND;
    $pkt = appendUint($pkt, $secs);
    $pkt = appendUint($pkt, $frac);
    return $pkt;
}

# readTimestamp decodes the 64-bit NTP timestamp at a byte offset into a Time.
# The 32-bit seconds wrap on 2036-02-07 (RFC 5905 eras): a value with the top
# bit clear is read as era 1, so 1968-2036 and 2036-2104 both decode.
func readTimestamp(b as bytes, off as int) {
    def secs as int init readUint($b, $off);
    if ($secs < 0x80000000) {
        $secs = $secs + 0x100000000;
    }
    def frac as int init readUint($b, $off + 4);
    def nanos as int init ($frac * ONE_SECOND) >> 32;
    return time.fromUnixNanos(($secs - NTP_UNIX_OFFSET) * ONE_SECOND + $nanos);
}

# answers tells whether a datagram is a reply to this request: at least 48
# bytes, with the originate timestamp echoing the request's transmit timestamp.
# Anything else (a late reply to an earlier query, a spoofed or stray packet) is
# discarded rather than failing the query.
func answers(resp as bytes, req as bytes) {
    return len($resp) >= 48 and $resp[24..32] == $req[40..48];
}

# checkReply applies the RFC 4330 section 5 sanity checks to a reply that
# `answers` the request (query discards any other datagram first): the mode
# must be server (4) or broadcast (5), a stratum of 0 is a Kiss-o'-Death whose
# code is in the reference id, the server must be synchronised (leap indicator
# not 3, stratum below 16), and the receive and transmit timestamps must be set.
# The Kiss-o'-Death check comes before the leap indicator: ntpd sends a KoD with
# LI=3, and its code is what the caller needs.
func checkReply(resp as bytes, address as string) {
    def mode as int init $resp[0] & 7;
    if ($mode != 4 and $mode != 5) {
        fail("reply from " + $address + " is not a server reply (mode {$mode})");
    }
    if ($resp[1] == 0) {
        # The kiss code is four ASCII letters (RATE, DENY, ...); anything else in
        # the reference id shows as '?'.
        def code as string init "";
        for (def i in 12..16) {
            def c as int init $resp[$i];
            if ($c >= 32 and $c < 127) {
                $code = $code + convert.fromCodepoint($c);
            } else {
                $code = $code + "?";
            }
        }
        throw NtpError{
            kind: "ntp",
            message: "server " + $address + " sent a Kiss-o'-Death (" + $code + ")",
            kissCode: $code
        };
    }
    if (($resp[0] >> 6) == 3) {
        fail("server " + $address + " is not synchronised");
    }
    if ($resp[1] >= 16) {
        fail("server " + $address + " is not synchronised (stratum " +
            convert.toString($resp[1]) + ")");
    }
    if (readUint($resp, 32) == 0 and readUint($resp, 36) == 0) {
        fail("reply from " + $address + " has no receive timestamp");
    }
    if (readUint($resp, 40) == 0 and readUint($resp, 44) == 0) {
        fail("reply from " + $address + " has no transmit timestamp");
    }
}

# --- query (exported) -------------------------------------------------------

/**
 * Settings for `query`. `Options{}` is what it does without them.
 * @field port {int} the server's UDP port, 1 to 65535 (default 123)
 * @field timeoutMs {int} how long the query may take, the name lookup included, in milliseconds
 *   (0 = the 5000 default; `math.MAX_INT` = no deadline; negative throws "ntp")
 * @example
 * import "ntp.j" as ntp;
 * def o as ntp.Options init ntp.Options{port: 1123, timeoutMs: 2000};
 * def r as ntp.Result init ntp.query("time.example.net", $o);
 */
export def struct Options {
    port as int init 123,
    timeoutMs as int
};

# serverAddress joins host and port into the address net.sendTo takes, with
# an IPv6 literal ("::1", or "[::1]" already bracketed) bracketed so its
# colons are not read as the port. A host carrying a port ("h:123",
# "[::1]:123") is refused: the port goes in Options.port.
func serverAddress(host as string, port as int) as string {
    if ($port < 1 or $port > 65535) {
        fail("ntp.query: Options.port must be 1-65535, got " + convert.toString($port));
    }
    def colons as int init len(strings.split($host, ":")) - 1;
    def bracketed as bool init strings.startsWith($host, "[") and strings.endsWith($host, "]");
    def inner as string init $host;
    if ($bracketed) {
        $inner = $host[1..len($host) - 1];
    }
    if ($inner == "" or strings.contains($inner, "[") or strings.contains($inner, "]") or
        ($bracketed and $colons < 2) or $colons == 1) {
        fail("ntp.query: host \"" + $host + "\" is not a host name or IP address" +
            " (a port goes in Options.port)");
    }
    if ($colons >= 2) {
        return "[" + $inner + "]:" + convert.toString($port);
    }
    return $host + ":" + convert.toString($port);
}

# resolve returns the IP address to query for a host; an IPv6 literal is one
# already.
func resolve(host as string, timeoutMs as int) as string {
    if (strings.contains($host, ":")) {
        return $host;
    }
    return pickAddress(net.lookup($host, net.LookupOptions{timeoutMs: $timeoutMs}));
}

# pickAddress is the first IPv4 address, or else the first one: the order in
# which net picks an address for a name.
func pickAddress(addresses as list of string) as string {
    for (def a in $addresses) {
        if (not strings.contains($a, ":")) {
            return $a;
        }
    }
    return $addresses[0];
}

/**
 * Query an NTP server, by default on port 123 with a 5-second timeout;
 * `Options` sets the port and the timeout.
 * @param host {string} the server host name or IP address, without a port
 *   (an IPv6 literal bare or in brackets; e.g. "pool.ntp.org", "::1")
 * @param o? {Options} the settings; left out, port 123 and a 5-second timeout
 * @return {Result} the server time, clock offset, and round-trip delay
 * @throws {NtpError} kind "ntp" on a malformed reply, an unsynchronised server
 *   (leap indicator 3, stratum 16 or above), a zero receive or transmit
 *   timestamp, a Kiss-o'-Death, a host that carries a port, a `port` outside
 *   1 to 65535 or a negative `timeoutMs`; no reply in time is an `Error` of
 *   kind "timeout", 64 discarded datagrams one of kind "limit", a socket
 *   failure a `net.NetError` (kind "net")
 */
export func query(host as string, o? as Options) as Result {
    serverAddress($host, $o.port); # refuses a bad host or port before any packet
    if ($o.timeoutMs < 0) {
        fail("ntp.query: Options.timeoutMs must be >= 0 " +
            "(0 = the 5000 default, math.MAX_INT = none), got " + convert.toString($o.timeoutMs));
    }
    def timeoutMs as int init $o.timeoutMs;
    if ($timeoutMs == 0) {
        $timeoutMs = DEFAULT_TIMEOUT;
    }
    # The name is resolved before the clock is read: the lookup is not part of
    # the round trip. One deadline covers both.
    def started as time.Time init time.now();
    def address as string init serverAddress(resolve($host, $timeoutMs), $o.port);
    # A read deadline of 0 is none.
    def deadlineMs as int init 0;
    if ($timeoutMs != math.MAX_INT) {
        $deadlineMs = $timeoutMs - time.milliseconds(time.sub(time.now(), $started));
        if ($deadlineMs <= 0) {
            throw Error{
                kind: "timeout",
                message: "ntp: resolving {$host} took the whole {$timeoutMs}ms"
            };
        }
    }
    def sock as net.UDPSocket init net.listenUDP(":0");
    defer net.close($sock); # closed however the query exits
    # Discarded datagrams do not extend the deadline.
    net.setReadDeadline($sock, $deadlineMs);
    def orig as time.Time init time.now();
    def req as bytes init buildRequest($orig);
    net.sendTo($sock, $address, $req);
    def resp as bytes;
    def dst as time.Time init $orig;
    def stray as int init 0;
    while (true) {
        try {
            def dg as net.Datagram init net.recvFrom($sock, 48);
            $resp = $dg.data;
            $dst = time.now();
        } catch (e) {
            # Only the read deadline is a missing reply; a socket failure, a
            # cancelled task and the other generic kinds go on as they are.
            if ($e.kind != "timeout") {
                throw $e;
            }
            def why as string init "";
            if ($stray > 0) {
                $why = " ({$stray} stray datagram(s) discarded)";
            }
            throw Error{
                kind: "timeout",
                message: "ntp: no response from {$address} within {$timeoutMs}ms" + $why
            };
        }
        if (answers($resp, $req)) {
            break;
        }
        $stray = $stray + 1;
        if ($stray >= MAX_STRAY) {
            throw Error{
                kind: "limit",
                message: "ntp: no reply from " + $address + " among " +
                    convert.toString(MAX_STRAY) + " datagrams"
            };
        }
    }
    checkReply($resp, $address);
    def rec as time.Time init readTimestamp($resp, 32);
    def xmt as time.Time init readTimestamp($resp, 40);
    def nOrig as int init time.unixNanos($orig);
    def nRec as int init time.unixNanos($rec);
    def nXmt as int init time.unixNanos($xmt);
    def nDst as int init time.unixNanos($dst);
    # offset = midpoint(receive, transmit) - midpoint(originate, destination);
    # delay  = (destination - originate) - (transmit - receive).
    def serverMid as time.Time init time.fromUnixNanos(($nRec + $nXmt) // 2);
    def localMid as time.Time init time.fromUnixNanos(($nOrig + $nDst) // 2);
    def offset as time.Duration init time.sub($serverMid, $localMid);
    def delayNanos as int init ($nDst - $nOrig) - ($nXmt - $nRec);
    def delay as time.Duration init time.sub(
        time.fromUnixNanos($delayNanos),
        time.fromUnixNanos(0));
    return Result{serverTime: $xmt, offset: $offset, delay: $delay};
}

/**
 * Query an NTP server with `Options` (port, timeout).
 * @param host {string} the server host name or IP address, without a port
 * @param o {Options} the settings
 * @return {Result} the server time, clock offset, and round-trip delay
 * @throws {NtpError} as `query`
 * @deprecated use `ntp.query`; removed in 0.32.0
 */
export func queryWith(host as string, o as Options) as Result {
    return query($host, $o);
}
