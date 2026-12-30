# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# ntp_test.j - white-box tests for ntp.j. Run with:
#
#     jennifer test modules/ntp_test.j
#
# These exercise the pure packet codec (appendUint / readUint / buildRequest /
# readTimestamp) with no network; the live query is driven against a fake UDP
# server in the Go suite (cmd/jennifer/ntp_test.go). ntp.j already `use`s time,
# so the overlay only adds testing.
use testing;
use task;

# appendUint appends a 32-bit big-endian value to a byte buffer.
func appendUint(b as bytes, v as int) {
    $b[] = ($v >> 24) & 0xff;
    $b[] = ($v >> 16) & 0xff;
    $b[] = ($v >> 8) & 0xff;
    $b[] = $v & 0xff;
    return $b;
}

# stamp is the 64-bit NTP timestamp of an instant.
func stamp(t as time.Time) as bytes {
    def b as bytes;
    $b = appendUint($b, time.unix($t) + NTP_UNIX_OFFSET);
    return appendUint($b, ((time.unixNanos($t) % ONE_SECOND) << 32) // ONE_SECOND);
}

func testAppendReadUintRoundTrip() {
    def buf as bytes;
    $buf = appendUint($buf, 0xdeadbeef);
    testing.assertEqual(readUint($buf, 0), 0xdeadbeef);
    $buf = appendUint($buf, 0);
    $buf = appendUint($buf, 4294967295); # 0xffffffff
    testing.assertEqual(readUint($buf, 4), 0);
    testing.assertEqual(readUint($buf, 8), 4294967295);
}

func testBuildRequestShape() {
    def req as bytes init buildRequest(stamp(time.fromUnix(1000000000)));
    testing.assertEqual(len($req), 48);
    testing.assertEqual($req[0], 0x23); # LI=0, VN=4, Mode=3 client
    testing.assertEqual($req[1], 0); # stratum
    testing.assertEqual($req[2], 0); # poll
}

# The transmit timestamp of a request is the nonce, not the clock.
func testBuildRequestSendsTheNonce() {
    def nonce as bytes init crypto.randBytes(8);
    testing.assertEqual(buildRequest($nonce)[40..], $nonce);
}

func testReadTimestampEpoch() {
    # NTP seconds == the 1900->1970 offset means Unix time zero.
    def buf as bytes;
    $buf = appendUint($buf, NTP_UNIX_OFFSET);
    $buf = appendUint($buf, 0);
    testing.assertEqual(time.unix(readTimestamp($buf, 0)), 0);
}

func testReadTimestampKnown() {
    def buf as bytes;
    $buf = appendUint($buf, NTP_UNIX_OFFSET + 1700000000);
    $buf = appendUint($buf, 0);
    testing.assertEqual(time.unix(readTimestamp($buf, 0)), 1700000000);
}

func testTimestampFractionRoundTripsToMillis() {
    # Half a second of fraction survives the pack / unpack to millisecond scale.
    def t as time.Time init time.fromUnixMilliseconds(1700000000500);
    def buf as bytes;
    $buf = appendUint($buf, time.unix($t) + NTP_UNIX_OFFSET);
    $buf = appendUint($buf, ((time.unixNanos($t) % 1000000000) << 32) // 1000000000);
    testing.assertEqual(time.unixMilliseconds(readTimestamp($buf, 0)), 1700000000500);
}

# reply builds a server reply to `req`: mode 4, stratum `stratum`, leap `li`,
# the request's transmit timestamp echoed as the originate timestamp.
func reply(req as bytes, li as int, stratum as int) {
    def r as bytes;
    $r[] = ($li << 6) | (4 << 3) | 4;
    $r[] = $stratum;
    for (def i in 2..12) {
        $r[] = 0;
    }
    for (def c in [82, 65, 84, 69]) { # "RATE"
        $r[] = $c;
    }
    for (def i in 16..24) {
        $r[] = 0;
    }
    $r = binary.concat($r, $req[40..48]);
    $r = binary.concat($r, $req[40..48]); # receive
    return binary.concat($r, $req[40..48]); # transmit
}

func kissOfDeath() {
    def req as bytes init buildRequest(stamp(time.now()));
    checkReply(reply($req, 0, 0), "x");
}
func unsynchronised() {
    def req as bytes init buildRequest(stamp(time.now()));
    checkReply(reply($req, 3, 2), "x");
}
func stratum16() {
    def req as bytes init buildRequest(stamp(time.now()));
    checkReply(reply($req, 0, 16), "x");
}
func zeroReceive() {
    def req as bytes init buildRequest(stamp(time.now()));
    def r as bytes init reply($req, 0, 2);
    for (def i in 32..40) {
        $r[$i] = 0;
    }
    checkReply($r, "x");
}
# A kiss-of-death and an unsynchronised server (leap indicator 3, or stratum
# 16) are refused, as is a reply with no receive timestamp; a well-formed reply
# passes. A reply that does not answer this request never reaches checkReply:
# query discards it (testStrayDatagramsAreSkipped).
func testReplyChecks() {
    testing.assertThrows("kissOfDeath", "ntp");
    testing.assertThrows("unsynchronised", "ntp");
    testing.assertThrows("stratum16", "ntp");
    testing.assertThrows("zeroReceive", "ntp");
    def req as bytes init buildRequest(stamp(time.now()));
    checkReply(reply($req, 0, 15), "x");
}

# serverAddress brackets an IPv6 literal before it adds the port.
func testServerAddressBracketsIpv6() {
    testing.assertEqual(serverAddress("::1", 123), "[::1]:123");
    testing.assertEqual(serverAddress("[::1]", 123), "[::1]:123");
    testing.assertEqual(serverAddress("pool.ntp.org", 123), "pool.ntp.org:123");
    testing.assertEqual(serverAddress("127.0.0.1", 123), "127.0.0.1:123");
    testing.assertEqual(serverAddress("::1", 1123), "[::1]:1123");
    testing.assertEqual(serverAddress("127.0.0.1", 65535), "127.0.0.1:65535");
}

# A host that carries a port, an empty host and a port outside 1-65535 are
# refused before any packet is sent: the port goes in Options.port.
func testHostWithPortIsRefused() {
    for (def h in ["127.0.0.1:123", "[::1]:123", "[127.0.0.1]", "", "[]", "a]b"]) {
        try {
            query($h, Options{port: 123, timeoutMs: 50});
            throw Error{kind: "missed", message: "host " + $h};
        } catch (e) {
            testing.assertEqual($e.kind, "ntp");
            testing.assertContains($e.message, "Options.port");
        }
    }
    for (def p in [-1, 0, 65536]) {
        try {
            query("127.0.0.1", Options{port: $p, timeoutMs: 50});
            throw Error{kind: "missed", message: "port {$p}"};
        } catch (e) {
            testing.assertEqual($e.kind, "ntp");
            testing.assertContains($e.message, "Options.port");
        }
    }
}

func queryPortZero() {
    def o as Options;
    $o.port = 0;
    $o.timeoutMs = 50;
    query("127.0.0.1", $o);
}

# Options declares port 123; an explicit 0 is refused.
func testOptionsDefaultPort() {
    def o as Options;
    testing.assertEqual($o.port, 123);
    testing.assertThrows("queryPortZero", "ntp");
}

# portOf is the port a socket bound to 127.0.0.1:0 got.
func portOf(sock as net.UDPSocket) {
    def parts as list of string init strings.split(net.address($sock), ":");
    return convert.toInt($parts[len($parts) - 1]);
}

# Timestamps past the 2036 rollover (era 1) decode forward, not back to 1900.
func testEraRollover() {
    def b as bytes;
    for (def v in [0, 0, 0, 1, 0, 0, 0, 0]) {
        $b[] = $v;
    }
    testing.assertEqual(time.unix(readTimestamp($b, 0)), 4294967296 + 1 - 2208988800);
}

# A Kiss-o'-Death is an NtpError with its code; another failure has none.
func testKissOfDeathCarriesItsCode() {
    try {
        kissOfDeath();
        throw Error{kind: "missed", message: "a kiss-of-death"};
    } catch (e) {
        testing.assertEqual($e.kind, "ntp");
        testing.assertEqual($e.kissCode, "RATE");
        testing.assertEqual($e.message, "server x sent a Kiss-o'-Death (RATE)");
    }
    try {
        unsynchronised();
        throw Error{kind: "missed", message: "an unsynchronised server"};
    } catch (e) {
        testing.assertEqual($e.kissCode, "");
    }
}

func kissOfDeathUnsynchronised() {
    def req as bytes init buildRequest(stamp(time.now()));
    checkReply(reply($req, 3, 0), "x");
}
# ntpd sends a Kiss-o'-Death with LI=3 (alarm): it is still reported as a KoD
# with its code, not as an unsynchronised server.
func testKissOfDeathWithAlarmLeap() {
    try {
        kissOfDeathUnsynchronised();
        throw Error{kind: "missed", message: "a kiss-of-death"};
    } catch (e) {
        testing.assertEqual($e.kind, "ntp");
        testing.assertEqual($e.kissCode, "RATE");
    }
}

# fakeServer answers one request on srv: first `stray` datagrams that do not
# answer it (a short one, then ones with a wrong originate), then the reply.
func fakeServer(srv as net.UDPSocket, stray as int) {
    def dg as net.Datagram init net.recvFrom($srv, 48);
    for (def i in 0..$stray) {
        if ($i == 0) {
            net.sendTo($srv, $dg.peer, binary.make(20, 0x24));
        } else {
            net.sendTo($srv, $dg.peer, reply(buildRequest(stamp(time.fromUnix($i))), 0, 2));
        }
    }
    net.sendTo($srv, $dg.peer, reply($dg.data, 0, 2));
    return null;
}

# A stray datagram (short, or answering another request) is discarded and the
# genuine reply behind it is used; a flood of them is bounded by MAX_STRAY
# (kind "limit").
func testStrayDatagramsAreSkipped() {
    def srv as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    def t as task of null init spawn {
        fakeServer($srv, 3);
        return;
    };
    def r as Result init query("127.0.0.1", Options{port: portOf($srv), timeoutMs: 2000});
    testing.assertTrue(time.unix($r.serverTime) > 0);
    task.wait($t);
    def flood as task of null init spawn {
        fakeServer($srv, MAX_STRAY + 1);
        return;
    };
    try {
        query("127.0.0.1", Options{port: portOf($srv), timeoutMs: 2000});
        throw Error{kind: "missed", message: "a stray flood"};
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
        testing.assertContains($e.message, "among 64 datagrams");
    }
    task.wait($flood);
    net.close($srv);
}

# A server that never answers is the generic kind "timeout" (not "ntp").
func testNoReplyIsTimeout() {
    def silent as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    try {
        query("127.0.0.1", Options{port: portOf($silent), timeoutMs: 50});
        throw Error{kind: "missed", message: "a silent server"};
    } catch (e) {
        testing.assertEqual($e.kind, "timeout");
    }
    net.close($silent);
}

# A negative timeout throws "ntp" before any packet is sent.
func testNegativeTimeoutThrows() {
    try {
        query("127.0.0.1", Options{port: 123, timeoutMs: -1});
        throw Error{kind: "missed", message: "a negative timeout"};
    } catch (e) {
        testing.assertEqual($e.kind, "ntp");
        testing.assertContains($e.message, "timeoutMs");
    }
}

# The address is resolved apart from the exchange, so a slow lookup is not
# measured as network delay; an address needs none.
func testResolve() {
    testing.assertEqual(resolve("127.0.0.1", 1000), "127.0.0.1");
    testing.assertEqual(resolve("::1", 1000), "::1");
    testing.assertEqual(resolve("[::1]", 1000), "[::1]");
    testing.assertEqual(pickAddress(["2001:db8::1", "192.0.2.1", "192.0.2.2"]), "192.0.2.1");
    testing.assertEqual(pickAddress(["2001:db8::1", "2001:db8::2"]), "2001:db8::1");
}
