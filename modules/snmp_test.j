# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

# White-box tests for modules/snmp.j. Run: jennifer test modules/snmp_test.j
#
# These exercise the pure, network-free message codec - build a request or a
# simulated response with encodeMessage, decode it with decodeMessage, and
# assert the fields and every value type round-trip. The live send/recv is
# driven against a loopback UDP server in the Go suite (cmd/jennifer/snmp_test.go).

use encoding;
use testing;

# Decode a GET request and confirm its shape: version, community, context-0 PDU,
# and each binding value encoded as NULL.
func testBuildGetRequest() {
    def vbs as list of Varbind init oidsToVarbinds(["1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1.5.0"]);
    def wire as bytes init encodeMessage(VERSION2C, "public", PDU_GET, 42, 0, 0, $vbs, true);

    def tree as asn1.Value init asn1.decode($wire);
    testing.assertEqual(asn1.asInt($tree, "/0"), VERSION2C);
    testing.assertEqual(asn1.asString($tree, "/1"), "public");

    def pdu as asn1.Value init asn1.get($tree, "/2");
    testing.assertEqual(asn1.tagClass($pdu), "context");
    testing.assertEqual(asn1.tagNumber($pdu), PDU_GET);
    testing.assertEqual(asn1.asInt($pdu, "/0"), 42);

    # Two bindings, each SEQUENCE { oid, NULL }.
    def vblist as asn1.Value init asn1.get($pdu, "/3");
    testing.assertEqual(asn1.length($vblist), 2);
    testing.assertEqual(asn1.asOid($vblist, "/0/0"), "1.3.6.1.2.1.1.1.0");
    testing.assertTrue(asn1.isNull($vblist, "/0/1"));
}

# Round-trip a simulated Response through decodeMessage and confirm the fields.
func testDecodeResponse() {
    def vbs as list of Varbind init [
        Varbind{oid: "1.3.6.1.2.1.1.3.0", type: "timeTicks", value: "", number: 7832124},
        Varbind{oid: "1.3.6.1.2.1.1.1.0", type: "octetString", value: "example agent", number: 0}
    ];
    def wire as bytes init encodeMessage(VERSION1, "public", PDU_RESPONSE, 99, 0, 0, $vbs, false);

    def resp as Message init decodeMessage($wire);
    testing.assertEqual($resp.requestId, 99);
    testing.assertEqual($resp.errorStatus, 0);
    testing.assertEqual(len($resp.varbinds), 2);
    testing.assertEqual($resp.varbinds[0].type, "timeTicks");
    testing.assertEqual($resp.varbinds[0].number, 7832124);
    testing.assertEqual($resp.varbinds[1].type, "octetString");
    testing.assertEqual($resp.varbinds[1].value, "example agent");
}

# Every value type survives an encode -> decode round-trip with the right type,
# string rendering, and numeric value.
func testValueTypesRoundTrip() {
    def vbs as list of Varbind init [
        Varbind{oid: "1.1", type: "integer", value: "-5", number: -5},
        Varbind{oid: "1.2", type: "octetString", value: "hello", number: 0},
        Varbind{oid: "1.3", type: "oid", value: "1.3.6.1.4.1.1602", number: 0},
        Varbind{oid: "1.4", type: "null", value: "", number: 0},
        Varbind{oid: "1.5", type: "counter32", value: "", number: 4000000000},
        Varbind{oid: "1.6", type: "gauge32", value: "", number: 12345},
        Varbind{oid: "1.7", type: "timeTicks", value: "", number: 100},
        Varbind{oid: "1.8", type: "ipAddress", value: "192.0.2.10", number: 0}
    ];
    def wire as bytes init encodeMessage(VERSION2C, "c", PDU_RESPONSE, 1, 0, 0, $vbs, false);
    def resp as Message init decodeMessage($wire);
    def got as list of Varbind init $resp.varbinds;

    testing.assertEqual($got[0].type, "integer");
    testing.assertEqual($got[0].number, -5);
    testing.assertEqual($got[1].type, "octetString");
    testing.assertEqual($got[1].value, "hello");
    testing.assertEqual($got[2].type, "oid");
    testing.assertEqual($got[2].value, "1.3.6.1.4.1.1602");
    testing.assertEqual($got[3].type, "null");
    testing.assertEqual($got[4].type, "counter32");
    testing.assertEqual($got[4].number, 4000000000);
    testing.assertEqual($got[4].value, "4000000000");
    testing.assertEqual($got[5].type, "gauge32");
    testing.assertEqual($got[5].number, 12345);
    testing.assertEqual($got[6].type, "timeTicks");
    testing.assertEqual($got[6].number, 100);
    testing.assertEqual($got[7].type, "ipAddress");
    testing.assertEqual($got[7].value, "192.0.2.10");
}

# An octet string that is not printable comes back as a hex rendering.
func testNonPrintableOctetString() {
    def raw as bytes;
    $raw[] = 0x00;
    $raw[] = 0x1b;
    $raw[] = 0xff;
    # Encode a real binary octet string directly, bypassing the string value path.
    def wire as bytes init encodeMessage(
        VERSION2C,
        "c",
        PDU_RESPONSE,
        1,
        0,
        0,
        [
            Varbind{
                oid: "1.1",
                type: "octetString",
                value: encoding.decode("utf-8", encoding.encode("utf-8", "AB")),
                number: 0
            }
        ],
        false);
    def resp as Message init decodeMessage($wire);
    testing.assertEqual($resp.varbinds[0].value, "AB");
    # Direct check of the hex fallback on binary content.
    testing.assertEqual(renderOctets($raw), "0x001bff");
    testing.assertTrue(isPrintable(encoding.encode("utf-8", "router-01")));
    testing.assertTrue(not isPrintable($raw));
}

# The error-status field is carried through decode (request would throw on it).
func testErrorStatusDecoded() {
    def vbs as list of Varbind init oidsToVarbinds(["1.3.6.1.2.1.1.1.0"]);
    def wire as bytes init encodeMessage(VERSION1, "public", PDU_RESPONSE, 7, 2, 1, $vbs, true);
    def resp as Message init decodeMessage($wire);
    testing.assertEqual($resp.errorStatus, 2);
    testing.assertEqual($resp.errorIndex, 1);
}

# SNMPv2c exception variants come back as their named types.
func testExceptionVariants() {
    # Build a message with an explicit context-1 exception in place of the value.
    def excSeq as asn1.Value init asn1.sequence([
        asn1.sequence([asn1.oid("1.1"), asn1.retag("context", 1, asn1.null())])
    ]);
    def pdu as asn1.Value init asn1.retag(
        "context",
        PDU_RESPONSE,
        asn1.sequence([asn1.integer(1), asn1.integer(0), asn1.integer(0), $excSeq]));
    def msg as bytes init asn1.encode(asn1.sequence([
        asn1.integer(VERSION2C),
        asn1.octetString(encoding.encode("utf-8", "c")),
        $pdu
    ]));
    def resp as Message init decodeMessage($msg);
    testing.assertEqual($resp.varbinds[0].type, "noSuchInstance");
}

func testIpAndSubtreeHelpers() {
    testing.assertEqual(renderIp(parseIp("10.0.2.15")), "10.0.2.15");
    testing.assertTrue(inSubtree("1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1"));
    testing.assertTrue(inSubtree("1.3.6.1.2.1.1", "1.3.6.1.2.1.1"));
    testing.assertTrue(not inSubtree("1.3.6.1.2.1.2.1.0", "1.3.6.1.2.1.1"));
    testing.assertTrue(not inSubtree("1.3.6.1.2.1.10.0", "1.3.6.1.2.1.1"));
}

# Malformed input and a bad IP are catchable snmp errors.
func injectGarbage() {
    def bad as bytes;
    $bad[] = 0x30;
    $bad[] = 0x01;
    $bad[] = 0x02;
    decodeMessage($bad);
}

func injectBadIp() {
    parseIp("1.2.3");
}

func injectBadValueType() {
    encodeValue(Varbind{oid: "1.1", type: "nope", value: "", number: 0});
}

func testErrorsAreCatchable() {
    testing.assertThrows("injectGarbage", "snmp");
    testing.assertThrows("injectBadIp", "snmp");
    testing.assertThrows("injectBadValueType", "snmp");
}

# --- agent (server) tests: drive handleRequest with encoded requests ---

# The OID comparator orders by numeric component, not lexically as strings.
func testCompareOid() {
    testing.assertEqual(compareOid("1.3.6.1.2.1.1.2.0", "1.3.6.1.2.1.1.10.0"), -1);
    testing.assertEqual(compareOid("1.3.6.1.2.1.1.10.0", "1.3.6.1.2.1.1.2.0"), 1);
    testing.assertEqual(compareOid("1.3.6.1", "1.3.6.1"), 0);
    testing.assertEqual(compareOid("1.3.6", "1.3.6.1"), -1);
    testing.assertEqual(compareOid("1.3.6.1", "1.3.6"), 1);
}

func testAgentGet() {
    def ag as Agent init agent(
        "public",
        VERSION2C,
        [
            stringVar("1.3.6.1.2.1.1.1.0", "example agent"),
            varbind("1.3.6.1.2.1.1.3.0", "timeTicks", "", 4200)
        ]);
    # An existing OID comes back with its value and the echoed request-id.
    def req as bytes init encodeMessage(
        VERSION2C,
        "public",
        PDU_GET,
        7,
        0,
        0,
        oidsToVarbinds(["1.3.6.1.2.1.1.1.0"]),
        true);
    def r as ServeResult init handleRequest(indexMib($ag.bindings), $ag, $req);
    def resp as Message init decodeMessage($r.reply);
    testing.assertEqual($resp.requestId, 7);
    testing.assertEqual($resp.varbinds[0].value, "example agent");
    # A missing OID is a v2c noSuchObject exception.
    def miss as bytes init encodeMessage(
        VERSION2C,
        "public",
        PDU_GET,
        8,
        0,
        0,
        oidsToVarbinds(["1.3.6.1.2.1.99.0"]),
        true);
    def rm as ServeResult init handleRequest(indexMib($ag.bindings), $ag, $miss);
    def respm as Message init decodeMessage($rm.reply);
    testing.assertEqual($respm.varbinds[0].type, "noSuchObject");
}

func testAgentGetNext() {
    def ag as Agent init agent(
        "public",
        VERSION2C,
        [
            stringVar("1.3.6.1.2.1.1.1.0", "a"),
            stringVar("1.3.6.1.2.1.1.2.0", "b"),
            stringVar("1.3.6.1.2.1.1.10.0", "c")
        ]);
    # GETNEXT from ...1.2.0 must return ...1.10.0 (10 follows 2 numerically).
    def req as bytes init encodeMessage(
        VERSION2C,
        "public",
        PDU_GETNEXT,
        1,
        0,
        0,
        oidsToVarbinds(["1.3.6.1.2.1.1.2.0"]),
        true);
    def r as ServeResult init handleRequest(indexMib($ag.bindings), $ag, $req);
    def resp as Message init decodeMessage($r.reply);
    testing.assertEqual($resp.varbinds[0].oid, "1.3.6.1.2.1.1.10.0");
    # GETNEXT from the subtree root returns the first entry.
    def root as bytes init encodeMessage(
        VERSION2C,
        "public",
        PDU_GETNEXT,
        2,
        0,
        0,
        oidsToVarbinds(["1.3.6.1.2.1.1"]),
        true);
    def rr as ServeResult init handleRequest(indexMib($ag.bindings), $ag, $root);
    def respr as Message init decodeMessage($rr.reply);
    testing.assertEqual($respr.varbinds[0].oid, "1.3.6.1.2.1.1.1.0");
    # GETNEXT past the last entry is endOfMibView.
    def endReq as bytes init encodeMessage(
        VERSION2C,
        "public",
        PDU_GETNEXT,
        3,
        0,
        0,
        oidsToVarbinds(["1.3.6.1.2.1.1.10.0"]),
        true);
    def re as ServeResult init handleRequest(indexMib($ag.bindings), $ag, $endReq);
    def respe as Message init decodeMessage($re.reply);
    testing.assertEqual($respe.varbinds[0].type, "endOfMibView");
}

func testAgentSet() {
    def ag as Agent init agent("public", VERSION2C, [intVar("1.3.6.1.2.1.1.7.0", 72)]);
    # SET updates the MIB: the returned ServeResult carries the bindings to replace.
    def setReq as bytes init encodeMessage(
        VERSION2C,
        "public",
        PDU_SET,
        1,
        0,
        0,
        [intVar("1.3.6.1.2.1.1.7.0", 100)],
        false);
    def mib as Mib init indexMib($ag.bindings);
    def r as ServeResult init handleRequest($mib, $ag, $setReq);
    testing.assertEqual(decodeMessage($r.reply).errorStatus, 0);
    for (def u in $r.updates) {
        $mib.items[$u.index].value = $u.value;
    }
    # A follow-up GET against the updated MIB reflects the new value.
    def getReq as bytes init encodeMessage(
        VERSION2C,
        "public",
        PDU_GET,
        2,
        0,
        0,
        oidsToVarbinds(["1.3.6.1.2.1.1.7.0"]),
        true);
    def r2 as ServeResult init handleRequest($mib, $ag, $getReq);
    def resp2 as Message init decodeMessage($r2.reply);
    testing.assertEqual($resp2.varbinds[0].number, 100);
    # SET on an unknown OID errors and leaves the MIB unchanged.
    def bad as bytes init encodeMessage(
        VERSION2C,
        "public",
        PDU_SET,
        3,
        0,
        0,
        [intVar("1.3.6.1.2.1.99.0", 1)],
        false);
    def r3 as ServeResult init handleRequest(indexMib($ag.bindings), $ag, $bad);
    def resp3 as Message init decodeMessage($r3.reply);
    testing.assertEqual($resp3.errorStatus, 11); # noCreation
    testing.assertEqual($resp3.errorIndex, 1);
}

# v1 has no noCreation: an unknown OID in a SET is noSuchName there.
func testAgentSetUnknownOidV1() {
    def ag as Agent init agent("public", VERSION2C, [intVar("1.3.6.1.2.1.1.7.0", 72)]);
    def bad as bytes init encodeMessage(
        VERSION1,
        "public",
        PDU_SET,
        3,
        0,
        0,
        [intVar("1.3.6.1.2.1.99.0", 1)],
        false);
    def r as ServeResult init handleRequest(indexMib($ag.bindings), $ag, $bad);
    testing.assertEqual(decodeMessage($r.reply).errorStatus, 2);
}

# A SET keeps the octets it carries, in its echo and in the MIB: bytes that are
# not printable, an opaque value, and a counter64 past int64. A value that is no
# object value is refused.
func testAgentSetKeepsOctets() {
    def oid as string init "1.3.6.1.4.1.1.0";
    def ag as Agent init agent("public", VERSION2C, [stringVar($oid, "x")]);
    def raw as bytes init encoding.fromText("hex", "000102ff");
    def big as bytes init encoding.fromText("hex", "00ffffffffffffffff");
    for (def value in [
        asn1.octetString($raw),
        asn1.retag("application", 4, asn1.octetString($raw)),
        asn1.retag("application", 6, asn1.octetString($big))
    ]) {
        def mib as Mib init indexMib($ag.bindings);
        def item as Item init Item{oid: $oid, value: $value};
        def r as ServeResult init handleRequest(
            $mib,
            $ag,
            encodeItems(VERSION2C, "public", PDU_SET, 5, 0, 0, [$item]));
        testing.assertEqual(
            $r.reply,
            encodeItems(VERSION2C, "public", PDU_RESPONSE, 5, 0, 0, [$item]));
        for (def u in $r.updates) {
            $mib.items[$u.index].value = $u.value;
        }
        def got as ServeResult init handleRequest(
            $mib,
            $ag,
            encodeMessage(VERSION2C, "public", PDU_GET, 6, 0, 0, oidsToVarbinds([$oid]), true));
        testing.assertEqual(
            $got.reply,
            encodeItems(VERSION2C, "public", PDU_RESPONSE, 6, 0, 0, [$item]));
    }
    def exception as Item init Item{oid: $oid, value: asn1.retag("context", 0, asn1.null())};
    def refused as ServeResult init handleRequest(
        indexMib($ag.bindings),
        $ag,
        encodeItems(VERSION2C, "public", PDU_SET, 7, 0, 0, [$exception]));
    testing.assertEqual(decodeMessage($refused.reply).errorStatus, 7); # wrongType
    testing.assertEqual(len($refused.updates), 0);
}

# A received counter64 past int64 can be sent on as it is.
func testBigCounter64RoundTrips() {
    def vb as Varbind init decodeUnsigned(6, [0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfe]);
    testing.assertEqual($vb.value, "0xfffffffffffffffe");
    testing.assertEqual(decodeValue("1.1", encodeValue($vb)).value, "0xfffffffffffffffe");
}

# agent refuses a binding whose reply it could never send.
func agentBadAddress() {
    agent("public", VERSION2C, [varbind("1.3.6.1.4.1.1.0", "ipAddress", "999.1.1.1", 0)]);
}
func agentTextAddress() {
    agent("public", VERSION2C, [varbind("1.3.6.1.4.1.1.0", "ipAddress", "a.b.c.d", 0)]);
}
func agentUnknownType() {
    agent("public", VERSION2C, [varbind("1.3.6.1.4.1.1.0", "counter", "", 1)]);
}
func agentBadOidValue() {
    agent("public", VERSION2C, [oidVar("1.3.6.1.4.1.1.0", "nonsense")]);
}
func testAgentRefusesWhatItCannotSend() {
    for (def name in [
        "agentBadAddress",
        "agentTextAddress",
        "agentUnknownType",
        "agentBadOidValue"
    ]) {
        testing.assertThrows($name, "snmp");
    }
}

# A negative retries throws instead of sending nothing.
func negativeRetries() {
    def c as Client init client("127.0.0.1", "public");
    $c.retries = -1;
    get($c, ["1.3.6.1.2.1.1.1.0"]);
}
func testNegativeRetriesThrows() {
    testing.assertThrows("negativeRetries", "snmp");
}

func testAgentWrongCommunityDropped() {
    def ag as Agent init agent("public", VERSION2C, [stringVar("1.1", "x")]);
    def req as bytes init encodeMessage(
        VERSION2C,
        "private",
        PDU_GET,
        1,
        0,
        0,
        oidsToVarbinds(["1.1"]),
        true);
    def r as ServeResult init handleRequest(indexMib($ag.bindings), $ag, $req);
    testing.assertEqual(len($r.reply), 0);
}

# The agent serves versions up to its configured one: a v1 agent drops a v2c
# request, a v2c agent accepts v1.
func testAgentVersionGate() {
    def v1agent as Agent init agent("public", VERSION1, [stringVar("1.1", "x")]);
    def req2c as bytes init encodeMessage(
        VERSION2C,
        "public",
        PDU_GET,
        1,
        0,
        0,
        oidsToVarbinds(["1.1"]),
        true);
    def dropped as ServeResult init handleRequest(indexMib($v1agent.bindings), $v1agent, $req2c);
    testing.assertEqual(len($dropped.reply), 0);

    def req1 as bytes init encodeMessage(
        VERSION1,
        "public",
        PDU_GET,
        2,
        0,
        0,
        oidsToVarbinds(["1.1"]),
        true);
    def served as ServeResult init handleRequest(indexMib($v1agent.bindings), $v1agent, $req1);
    testing.assertTrue(len($served.reply) > 0);

    def v2agent as Agent init agent("public", VERSION2C, [stringVar("1.1", "x")]);
    def acceptsV1 as ServeResult init handleRequest(indexMib($v2agent.bindings), $v2agent, $req1);
    testing.assertTrue(len($acceptsV1.reply) > 0);
}

# A Counter64 (or any unsigned type) beyond int64 is rendered as inspectable hex
# with number 0, never a silently-wrong negative number.
func testUnsignedBeyondInt64() {
    # 2^64 - 1 (a leading 0x00, then 8 octets of 0xFF): does not fit a signed int64.
    def maxc as bytes;
    $maxc[] = 0x00;
    def k as int init 0;
    while ($k < 8) {
        $maxc[] = 0xff;
        $k = $k + 1;
    }
    def elem as asn1.Value init asn1.retag("application", 6, asn1.octetString($maxc));
    def vb as Varbind init decodeValue("1.1", $elem);
    testing.assertEqual($vb.type, "counter64");
    testing.assertEqual($vb.value, "0xffffffffffffffff");
    testing.assertEqual($vb.number, 0);

    # 9 octets (a leading 0x00 for the unsigned 2^63 range) also falls back.
    def big9 as bytes;
    $big9[] = 0x00;
    $big9[] = 0x80;
    def z as int init 0;
    while ($z < 7) {
        $big9[] = 0x00;
        $z = $z + 1;
    }
    def elem9 as asn1.Value init asn1.retag("application", 6, asn1.octetString($big9));
    def vb9 as Varbind init decodeValue("1.2", $elem9);
    testing.assertEqual($vb9.number, 0);
    testing.assertTrue(strings.startsWith($vb9.value, "0x"));

    # A value within int64 range still decodes to a decimal number.
    def small as bytes;
    $small[] = 0x01;
    $small[] = 0x00;
    def elemS as asn1.Value init asn1.retag("application", 1, asn1.octetString($small));
    def vbS as Varbind init decodeValue("1.3", $elemS);
    testing.assertEqual($vbS.type, "counter32");
    testing.assertEqual($vbS.number, 256);
}

func decodeUnsigned(tag as int, content as list of int) {
    def b as bytes;
    for (def x in $content) {
        $b[] = $x;
    }
    return decodeValue("1.1", asn1.retag("application", $tag, asn1.octetString($b)));
}
func counter32Negative() {
    return decodeUnsigned(1, [0xff, 0xff, 0xff, 0xff]); # BER -1
}
func gauge32Over() {
    return decodeUnsigned(2, [0x01, 0x00, 0x00, 0x00, 0x00]); # 2^32
}
func timeTicksTooLong() {
    return decodeUnsigned(3, [0, 0, 0, 0, 0, 1]);
}
func counter64Over() {
    return decodeUnsigned(6, [0x01, 0, 0, 0, 0, 0, 0, 0, 0]); # 2^64
}
func counter64Negative() {
    return decodeUnsigned(6, [0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff]); # BER -1
}
func emptyCounter() {
    return decodeUnsigned(1, []);
}
func encodeCounter32Negative() {
    return encodeValue(Varbind{oid: "1.1", type: "counter32", value: "", number: -1});
}
func encodeGauge32Over() {
    return encodeValue(Varbind{oid: "1.1", type: "gauge32", value: "", number: 4294967296});
}
func encodeCounter64Negative() {
    return encodeValue(Varbind{oid: "1.1", type: "counter64", value: "", number: -5});
}
func varbindTimeTicksOver() {
    return varbind("1.1", "timeTicks", "", 4294967296 * 2 + 7);
}
func agentCounterNegative() {
    return agent(
        "public",
        VERSION1,
        [Varbind{oid: "1.1", type: "counter32", value: "", number: -1}]);
}

# Unsigned types are range-checked both ways: a decoded value outside
# 0..2^32-1 (0..2^64-1 for counter64), negative in BER, or empty is an error,
# and so is encoding (or building, or serving) a number outside the range.
func testUnsignedRangeChecks() {
    testing.assertThrows("counter32Negative", "snmp");
    testing.assertThrows("gauge32Over", "snmp");
    testing.assertThrows("timeTicksTooLong", "snmp");
    testing.assertThrows("counter64Over", "snmp");
    testing.assertThrows("counter64Negative", "snmp");
    testing.assertThrows("emptyCounter", "snmp");
    testing.assertThrows("encodeCounter32Negative", "snmp");
    testing.assertThrows("encodeGauge32Over", "snmp");
    testing.assertThrows("encodeCounter64Negative", "snmp");
    testing.assertThrows("varbindTimeTicksOver", "snmp");
    testing.assertThrows("agentCounterNegative", "snmp");
    # the edges are in range
    testing.assertEqual(decodeUnsigned(1, [0x00, 0xff, 0xff, 0xff, 0xff]).number, 4294967295);
    testing.assertEqual(decodeUnsigned(3, [0x00]).number, 0);
    testing.assertEqual(varbind("1.1", "gauge32", "", 4294967295).number, 4294967295);
    testing.assertEqual(
        decodeValue("1.1", encodeValue(varbind("1.1", "counter32", "", 4294967295))).number,
        4294967295);
}

use task;
use time;
use os;
use convert;
use math;

# An SNMPv1 walk ends at the agent's last object: v1 has no endOfMibView, so a
# GETNEXT past it is a noSuchName error at index 1, which ends the walk. Any
# other agent error still throws.
func testV1WalkEndsAtNoSuchName() {
    def ag as Agent init agent(
        "public",
        VERSION1,
        [
            stringVar("1.3.6.1.2.1.1.1.0", "descr"),
            varbind("1.3.6.1.2.1.2.1.0", "counter32", "", 5),
            varbind("1.3.6.1.2.1.2.2.0", "gauge32", "", 7)
        ]);
    def socket as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    def stop as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveOn($ag, $socket, $stop);
    };
    def c as Client init client(
        "127.0.0.1",
        "public",
        Options{
            port: portOf($socket),
            version1: true,
            timeoutMs: 2000,
            attempts: 2,
            maxWalkRows: 0
        });
    def all as list of Varbind init walk($c, "1.3.6.1.2.1.2");
    testing.assertEqual(len($all), 2);
    testing.assertEqual($all[1].number, 7);
    testing.assertEqual(len(walk($c, "1.3.6.1.2.1.1")), 1);
    def status as int init 0;
    try {
        get($c, ["1.3.6.1.2.1.9.9.0"]);
    } catch (e) {
        $status = $e.errorStatus;
    }
    testing.assertEqual($status, 2);
    channel.send($stop, true);
    task.wait($server);
    net.close($socket);
}

# --- full client <-> agent round-trip over a loopback UDP socket ---
# snmp.j `use`s net + channel; the agent is served in a spawned task on a
# pre-bound socket (no bind race), driving the client's get/getNext/walk/set.

func testClientAgentRoundTrip() {
    def ag as Agent init agent(
        "public",
        VERSION2C,
        [
            stringVar("1.3.6.1.2.1.1.1.0", "sysdescr"),
            stringVar("1.3.6.1.2.1.1.2.0", "middle"),
            stringVar("1.3.6.1.2.1.1.10.0", "last")
        ]);
    def socket as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    def stop as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveOn($ag, $socket, $stop);
    };

    def c as Client init client(
        "127.0.0.1",
        "public",
        Options{
            port: portOf($socket),
            version1: false,
            timeoutMs: 2000,
            attempts: 2,
            maxWalkRows: 0
        });

    def got as list of Varbind init get($c, ["1.3.6.1.2.1.1.1.0"]);
    testing.assertEqual($got[0].value, "sysdescr");

    def nxt as list of Varbind init getNext($c, ["1.3.6.1.2.1.1.1.0"]);
    testing.assertEqual($nxt[0].oid, "1.3.6.1.2.1.1.2.0");

    def all as list of Varbind init walk($c, "1.3.6.1.2.1.1");
    testing.assertEqual(len($all), 3);

    # A walk of exactly maxWalkRows rows passes; one row more is "limit".
    def capped as Client init client(
        "127.0.0.1",
        "public",
        Options{port: portOf($socket), version1: false, timeoutMs: 0, attempts: 0, maxWalkRows: 3});
    testing.assertEqual(len(walk($capped, "1.3.6.1.2.1.1")), 3);
    $capped.maxWalkRows = 2;
    try {
        walk($capped, "1.3.6.1.2.1.1");
        throw Error{kind: "missed", message: "a walk over maxWalkRows"};
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
        testing.assertContains($e.message, "maxWalkRows");
    }
    # The bytes of OIDs and values are capped as well.
    def walked as int init 0;
    for (def v in $all) {
        $walked = $walked + len($v.oid) + len($v.value);
    }
    $capped = $c;
    $capped.maxWalkBytes = $walked;
    testing.assertEqual(len(walk($capped, "1.3.6.1.2.1.1")), 3);
    $capped.maxWalkBytes = $walked - 1;
    testing.assertThrowsArgs("walk", [$capped, "1.3.6.1.2.1.1"], "limit");
    $capped.maxWalkBytes = -1;
    testing.assertThrowsArgs("walk", [$capped, "1.3.6.1.2.1.1"], "snmp");
    def bad as Options;
    $bad.maxWalkBytes = -1;
    testing.assertThrowsArgs("client", ["127.0.0.1", "public", $bad], "snmp");

    def sr as list of Varbind init set($c, [stringVar("1.3.6.1.2.1.1.1.0", "updated")]);
    testing.assertEqual($sr[0].value, "updated");

    channel.send($stop, true);
    task.wait($server);
    net.close($socket);
}

# A Client literal without maxWalkRows walks with the
# default cap, as client reads 0, instead of refusing the first row. Inside
# the module a literal must name every field; outside it the omitted field is
# 0, which the literal here spells out.
func testWalkLiteralWithoutMaxWalkRows() {
    def ag as Agent init agent(
        "public",
        VERSION2C,
        [stringVar("1.3.6.1.2.1.1.1.0", "a"), stringVar("1.3.6.1.2.1.1.2.0", "b")]);
    def socket as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    def stop as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveOn($ag, $socket, $stop);
    };
    def c as Client init Client{
        address: net.address($socket),
        community: "public",
        version: VERSION2C,
        timeoutMs: 2000,
        retries: 1,
        maxWalkRows: 0
    };
    testing.assertEqual(len(walk($c, "1.3.6.1.2.1.1")), 2);
    channel.send($stop, true);
    task.wait($server);
    net.close($socket);
}

# client() convenience + oidVar builder.
func testClientAndOidVarConstructors() {
    def c as Client init client("127.0.0.1", "public");
    testing.assertTrue(strings.contains($c.address, "127.0.0.1")); # default host:port
    def ov as Varbind init oidVar("1.3.6.1.2.1.1.2.0", "1.3.6.1.4.1.8072");
    testing.assertEqual($ov.type, "oid");
    testing.assertEqual($ov.value, "1.3.6.1.4.1.8072");
}

# An agent's error-status is an SnmpError with the status, its name and the
# index; another failure has none.
func testAgentErrorsAreSnmpErrors() {
    def e as SnmpError init agentError(2, 1);
    testing.assertEqual($e.kind, "snmp");
    testing.assertEqual($e.errorStatus, 2);
    testing.assertEqual($e.statusName, "noSuchName");
    testing.assertEqual($e.errorIndex, 1);
    testing.assertEqual($e.message, "agent returned error-status 2 (noSuchName) at index 1");
    testing.assertEqual(agentError(42, 3).statusName, "");
    try {
        fail("no answer");
        throw Error{kind: "missed", message: "a local failure"};
    } catch (err) {
        testing.assertEqual($err.kind, "snmp");
        testing.assertEqual($err.errorStatus, 0);
    }
}

# An unresolvable agent address is a net.NetError (kind "net"), passed on as
# it is, not an SnmpError.
func testASocketFailureIsANetError() {
    def c as Client init client(
        "no-such-host.invalid",
        "public",
        Options{port: 161, version1: false, timeoutMs: 200, attempts: 1, maxWalkRows: 0});
    try {
        get($c, ["1.3.6.1.2.1.1.1.0"]);
        throw Error{kind: "missed", message: "an unresolvable address"};
    } catch (e) {
        testing.assertEqual($e.kind, "net");
        testing.assertEqual($e.reason, "dns");
    }
}

# A cancelled task waiting for a reply ends with kind "cancelled", not an
# SnmpError, and the retries do not swallow it.
func testCancelledWaitIsCancelled() {
    def silent as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    def c as Client init client(
        "127.0.0.1",
        "public",
        Options{
            port: portOf($silent),
            version1: false,
            timeoutMs: 5000,
            attempts: 4,
            maxWalkRows: 0
        });
    def t as task of list of Varbind init spawn {
        return get($c, ["1.3.6.1.2.1.1.1.0"]);
    };
    # cancel once the first attempt is out: the get waits for its reply
    net.setReadDeadline($silent, 30000);
    net.recvFrom($silent, 65535);
    task.cancel($t);
    try {
        task.wait($t);
        throw Error{kind: "missed", message: "a cancelled get"};
    } catch (e) {
        testing.assertEqual($e.kind, "cancelled");
    }
    net.close($silent);
}

# An agent that answers no attempt is the generic kind "timeout" (not
# "snmp").
func testNoAnswerIsTimeout() {
    def silent as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    def o as Options init Options{
        port: portOf($silent),
        version1: false,
        timeoutMs: 50,
        attempts: 2,
        maxWalkRows: 0
    };
    def c as Client init client("127.0.0.1", "public", $o);
    try {
        get($c, ["1.3.6.1.2.1.1.1.0"]);
        throw Error{kind: "missed", message: "a silent agent"};
    } catch (e) {
        testing.assertEqual($e.kind, "timeout");
    }
    net.close($silent);
}

# A walk's step cap leaves room for a large chassis switch's ifTable and
# ifXTable (near 100,000 varbinds); about 250 MB of Varbinds at the cap.
func testWalkCap() {
    testing.assertEqual(MAX_WALK, 400000);
}

# The zero Options are client()'s settings; 0 resolves to the default, and
# math.MAX_INT is kept (Client.timeoutMs reads it as none).
func testClientWithZeroOptionsIsClient() {
    def o as Options;
    def c as Client init client("127.0.0.1", "public", $o);
    testing.assertEqual($c, client("127.0.0.1", "public"));
    testing.assertEqual($c.version, VERSION2C);
    testing.assertEqual($c.timeoutMs, 2000);
    testing.assertEqual($c.retries, 1);
    testing.assertEqual($c.maxWalkRows, MAX_WALK);
    $o.version1 = true;
    $o.timeoutMs = math.MAX_INT;
    $o.attempts = 1;
    $o.maxWalkRows = math.MAX_INT;
    $c = client("127.0.0.1", "public", $o);
    testing.assertEqual($c.version, VERSION1);
    testing.assertEqual($c.timeoutMs, math.MAX_INT);
    testing.assertEqual($c.retries, 0);
    testing.assertEqual($c.maxWalkRows, math.MAX_INT);
}

func negativeTimeout() {
    client(
        "127.0.0.1",
        "public",
        Options{port: 161, version1: false, timeoutMs: -1, attempts: 0, maxWalkRows: 0});
}

func negativeAttempts() {
    client(
        "127.0.0.1",
        "public",
        Options{port: 161, version1: false, timeoutMs: 0, attempts: -1, maxWalkRows: 0});
}

func negativeMaxWalkRows() {
    client(
        "127.0.0.1",
        "public",
        Options{port: 161, version1: false, timeoutMs: 0, attempts: 0, maxWalkRows: -1});
}

func agentBadVersion() {
    agent("public", 2, []);
}

func testBadOptionsThrowSnmp() {
    def fixtures as list of string init [
        "negativeTimeout",
        "negativeAttempts",
        "negativeMaxWalkRows",
        "agentBadVersion"
    ];
    for (def f in $fixtures) {
        testing.assertThrows($f, "snmp");
    }
}

# portOf is the port a socket bound to 127.0.0.1:0 got.
func portOf(sock as net.UDPSocket) {
    def parts as list of string init strings.split(net.address($sock), ":");
    return convert.toInt($parts[len($parts) - 1]);
}

# client takes a host without a port; Options.port sets
# the port (default 161), and an IPv6 literal is bracketed before it. Options
# made without fields is the omitted argument.
func testClientTakesAHostAndOptionsPort() {
    def o as Options;
    testing.assertEqual(client("192.0.2.10", "public", $o), client("192.0.2.10", "public"));
    testing.assertEqual(client("192.0.2.10", "public").address, "192.0.2.10:161");
    testing.assertEqual(client("::1", "public").address, "[::1]:161");
    testing.assertEqual(client("[::1]", "public", $o).address, "[::1]:161");
    testing.assertEqual(client("agent.example", "public", $o).address, "agent.example:161");
    $o.port = 1161;
    testing.assertEqual(client("192.0.2.10", "public", $o).address, "192.0.2.10:1161");
    testing.assertEqual(client("fe80::1", "public", $o).address, "[fe80::1]:1161");
}

# A host that carries a port, an empty host and a port outside 1-65535 are
# refused: the port goes in Options.port.
func testHostWithPortIsRefused() {
    def o as Options;
    for (def h in ["127.0.0.1:161", "[::1]:161", "[127.0.0.1]", "", "[]", "a]b"]) {
        try {
            client($h, "public", $o);
            throw Error{kind: "missed", message: "host " + $h};
        } catch (e) {
            testing.assertEqual($e.kind, "snmp");
            testing.assertContains($e.message, "Options.port");
        }
    }
    testing.assertEqual($o.port, 161);
    for (def p in [-1, 0, 65536]) {
        $o.port = $p;
        try {
            client("127.0.0.1", "public", $o);
            throw Error{kind: "missed", message: "port {$p}"};
        } catch (e) {
            testing.assertEqual($e.kind, "snmp");
            testing.assertContains($e.message, "Options.port");
        }
    }
}

# An agent whose GETNEXT does not advance makes walk throw "snmp" instead of
# returning the rows read so far as if the subtree ended there.
func testWalkRefusesNonAdvancingAgent() {
    def socket as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    def server as task of null init spawn {
        for (def i in 0..2) {
            def dg as net.Datagram init net.recvFrom($socket, 65535);
            def req as Message init decodeMessage($dg.data);
            net.sendTo(
                $socket,
                $dg.peer,
                encodeMessage(
                    $req.version,
                    $req.community,
                    PDU_RESPONSE,
                    $req.requestId,
                    0,
                    0,
                    [stringVar("1.3.6.1.2.1.1.1.0", "stuck")],
                    false));
        }
    };
    def c as Client init client(
        "127.0.0.1",
        "public",
        Options{
            port: portOf($socket),
            version1: false,
            timeoutMs: 2000,
            attempts: 1,
            maxWalkRows: 0
        });
    try {
        walk($c, "1.3.6.1.2.1.1");
        throw Error{kind: "missed", message: "a non-advancing walk"};
    } catch (e) {
        testing.assertEqual($e.kind, "snmp");
        testing.assertContains($e.message, "did not advance");
    }
    task.wait($server);
    net.close($socket);
}

# --- reply checks and the indexed agent ---

# answerOnce answers one request on socket with the given community ("" echoes
# the request's) and bindings.
func answerOnce(socket as net.UDPSocket, community as string, vbs as list of Varbind) {
    def dg as net.Datagram init net.recvFrom($socket, 65535);
    def req as Message init decodeMessage($dg.data);
    def comm as string init $community;
    if ($comm == "") {
        $comm = $req.community;
    }
    net.sendTo(
        $socket,
        $dg.peer,
        encodeMessage($req.version, $comm, PDU_RESPONSE, $req.requestId, 0, 0, $vbs, false));
    return null;
}

# replyError runs op against a fake agent that answers once with the given
# community and bindings, and returns the error it throws ("" when none).
func replyError(op as string, community as string, vbs as list of Varbind) as string {
    def socket as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    def server as task of null init spawn {
        answerOnce($socket, $community, $vbs);
        return;
    };
    def c as Client init client(
        "127.0.0.1",
        "public",
        Options{
            port: portOf($socket),
            version1: false,
            timeoutMs: 2000,
            attempts: 1,
            maxWalkRows: 0
        });
    def got as string init "";
    try {
        match ($op) {
            when "get" { get($c, ["1.3.6.1.2.1.1.1.0"]); }
            when "getNext" { getNext($c, ["1.3.6.1.2.1.1.1.0"]); }
            when "set" { set($c, [stringVar("1.3.6.1.2.1.1.1.0", "x")]); }
            else { walk($c, "1.3.6.1.2.1.1"); }
        }
    } catch (e) {
        $got = $e.kind + ": " + $e.message;
    }
    task.wait($server);
    net.close($socket);
    return $got;
}

# A reply must answer the request: the client's community, one binding per
# requested OID, the same OID for GET and SET, a greater one for GETNEXT. An
# empty GETNEXT reply does not end a walk as if the subtree were complete.
func testReplyMustAnswerTheRequest() {
    def ok as Varbind init stringVar("1.3.6.1.2.1.1.1.0", "a");
    def other as Varbind init stringVar("1.3.6.1.2.1.1.2.0", "b");
    testing.assertEqual(replyError("get", "", [$ok]), "");
    testing.assertContains(
        replyError("get", "", [$ok, $other]),
        "snmp: snmp: reply has 2 binding(s)");
    testing.assertContains(replyError("get", "", []), "snmp: snmp: reply has 0 binding(s)");
    testing.assertContains(replyError("get", "", [$other]), "is for 1.3.6.1.2.1.1.2.0");
    testing.assertContains(replyError("set", "", [$other]), "is for 1.3.6.1.2.1.1.2.0");
    testing.assertContains(replyError("get", "private", [$ok]), "another community");
    testing.assertEqual(replyError("getNext", "", [$other]), "");
    testing.assertContains(replyError("getNext", "", [$ok]), "did not advance");
    testing.assertContains(replyError("getNext", "", []), "reply has 0 binding(s)");
    testing.assertContains(replyError("walk", "", []), "reply has 0 binding(s)");
    # endOfMibView names the requested OID itself.
    def end as Varbind init Varbind{
        oid: "1.3.6.1.2.1.1.1.0",
        type: "endOfMibView",
        value: "",
        number: 0
    };
    testing.assertEqual(replyError("getNext", "", [$end]), "");
}

func duplicateBindings() {
    agent("public", VERSION2C, [stringVar("1.3.6.1", "a"), stringVar("1.3.6.1", "b")]);
}
func malformedBinding() {
    agent("public", VERSION2C, [stringVar("1.3.x", "a")]);
}
# The agent indexes its MIB once: bindings given in any order are served in OID
# order, and two bindings for one OID (or a malformed OID) are refused up front.
func testAgentIndexesItsMib() {
    testing.assertThrows("duplicateBindings", "snmp");
    testing.assertThrows("malformedBinding", "snmp");
    def m as Mib init indexMib([
        stringVar("1.3.6.1.10", "c"),
        stringVar("1.3.6.1.2.5", "b2"),
        stringVar("1.3.6.1.2", "b"),
        stringVar("1.3.6.1.1", "a")
    ]);
    def order as list of string;
    for (def item in $m.items) {
        $order[] = asn1.asString($item.value);
    }
    testing.assertEqual($order, ["a", "b", "b2", "c"]);
    testing.assertEqual(findEntry($m, "1.3.6.1.2"), 1);
    testing.assertEqual(findEntry($m, "1.3.6.1.3"), -1);
    testing.assertEqual(nextEntry($m, "1.3.6.1.2"), 2);
    testing.assertEqual(nextEntry($m, "1.3.6.1.2.5"), 3);
    testing.assertEqual(nextEntry($m, "1.3.6"), 0);
    testing.assertEqual(nextEntry($m, "1.3.6.1.10"), -1);
}

# Walking the built-in agent is linear: GETNEXT is a binary search over the MIB
# indexed once, not a scan that re-parses every OID (a 1000-row walk took 63 s).
func testAgentWalkIsLinear() {
    def rows as int init 800;
    def b as list of Varbind;
    for (def i in 0..$rows) {
        $b[] = intVar("1.3.6.1.4.1.9999.1.{$rows - $i}.0", $i);
    }
    def ag as Agent init agent("public", VERSION2C, $b);
    def socket as net.UDPSocket init net.listenUDP("127.0.0.1:0");
    def stop as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveOn($ag, $socket, $stop);
    };
    def c as Client init client(
        "127.0.0.1",
        "public",
        Options{
            port: portOf($socket),
            version1: false,
            timeoutMs: 5000,
            attempts: 1,
            maxWalkRows: 0
        });
    def t0 as time.Time init time.now();
    def all as list of Varbind init walk($c, "1.3.6.1.4.1.9999");
    def ms as int init time.milliseconds(time.sub(time.now(), $t0));
    channel.send($stop, true);
    task.wait($server);
    net.close($socket);
    testing.assertEqual(len($all), $rows);
    testing.assertEqual($all[0].oid, "1.3.6.1.4.1.9999.1.1.0");
    testing.assertTrue($ms < timeBudget(10000));
}

# timeBudget stretches a wall-clock upper bound by $JENNIFER_TEST_SLOWDOWN (a
# number >= 1, default 1; CI sets it on its slow jobs and the release
# workflow's QEMU rows). Any other value fails the test. Lower bounds are never
# stretched.
func timeBudget(ms as int) as int {
    def name as string init "JENNIFER_TEST_SLOWDOWN";
    def v as string init os.getEnv($name);
    if ($v == "") {
        return $ms;
    }
    def f as float init 0.0;
    try {
        $f = convert.toFloat($v);
    } catch (e) {
        if ($e.kind != "convert") {
            throw $e;
        }
    }
    testing.assertEqual("{$name}={$v} is >= 1: {$f >= 1.0}", "{$name}={$v} is >= 1: true");
    return math.ceil($ms * $f);
}

# Client.timeoutMs reads like Options.timeoutMs: 0 is the 2000 default,
# math.MAX_INT no deadline (net's 0), a negative value throws "snmp".
func negativeClientTimeout() {
    netTimeout(-1);
}

func testClientTimeoutFollowsTheCapRule() {
    testing.assertEqual(netTimeout(0), DEFAULT_TIMEOUT);
    testing.assertEqual(netTimeout(0), 2000);
    testing.assertEqual(netTimeout(math.MAX_INT), 0);
    testing.assertEqual(netTimeout(50), 50);
    testing.assertThrows("negativeClientTimeout", "snmp");
}

# A Client literal with a negative timeoutMs throws "snmp" before it sends.
func negativeClientTimeoutGet() {
    def c as Client init client("127.0.0.1", "public");
    $c.timeoutMs = -5;
    get($c, ["1.3.6.1.2.1.1.1.0"]);
}

func testNegativeClientTimeoutThrows() {
    testing.assertThrows("negativeClientTimeoutGet", "snmp");
}
