# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# ldap_test.j - white-box tests for ldap.j's pure protocol logic. Run with:
#
#     jennifer test modules/ldap_test.j
#
# The overlay splices ldap.j in front of this file, so the tests reach its
# private helpers (parseFilter, evalFilter, rdnsOf, inScope, compareStr,
# verifyPassword, the BER encoders/decoders, the kv-backed directory) by bare
# identifier. The networked client / server round-trip is verified end to end in
# the Go suite (TestLdapDirectory).
use encoding;
use testing;

func sampleEntry() {
    return entry(
        "uid=alice,ou=people,dc=example,dc=org",
        {
            "objectClass": ["inetOrgPerson", "person"],
            "uid": ["alice"],
            "cn": ["Alice Alpha"],
            "mail": ["alice@example.org"]
        });
}

# --- RFC 4515 filter parsing (each variant maps to its context tag number) ---

func testFilterParseTags() {
    testing.assertEqual(asn1.tagNumber(parseFilter("(objectClass=*)")), 7);
    testing.assertEqual(asn1.tagNumber(parseFilter("(uid=alice)")), 3);
    testing.assertEqual(asn1.tagNumber(parseFilter("(cn=a*b*c)")), 4);
    testing.assertEqual(asn1.tagNumber(parseFilter("(&(a=1)(b=2))")), 0);
    testing.assertEqual(asn1.tagNumber(parseFilter("(|(a=1)(b=2))")), 1);
    testing.assertEqual(asn1.tagNumber(parseFilter("(!(a=1))")), 2);
    testing.assertEqual(asn1.tagNumber(parseFilter("(n>=5)")), 5);
    testing.assertEqual(asn1.tagNumber(parseFilter("(n<=5)")), 6);
}

func testFilterParseNested() {
    def f as asn1.Value init parseFilter("(&(objectClass=person)(|(uid=a)(uid=b)))");
    testing.assertEqual(asn1.tagNumber($f), 0);
    testing.assertEqual(asn1.length($f), 2);
    testing.assertEqual(asn1.tagNumber(asn1.get($f, "/1")), 1);
    testing.assertEqual(asn1.length(asn1.get($f, "/1")), 2);
}

# --- filter evaluation against an entry ---

func testEvalEquality() {
    def e as Entry init sampleEntry();
    testing.assertEqual(evalFilter(parseFilter("(uid=alice)"), $e), true);
    testing.assertEqual(evalFilter(parseFilter("(uid=bob)"), $e), false);
    testing.assertEqual(evalFilter(parseFilter("(UID=ALICE)"), $e), true);
    testing.assertEqual(evalFilter(parseFilter("(objectClass=person)"), $e), true);
}

func testEvalPresence() {
    def e as Entry init sampleEntry();
    testing.assertEqual(evalFilter(parseFilter("(mail=*)"), $e), true);
    testing.assertEqual(evalFilter(parseFilter("(telephoneNumber=*)"), $e), false);
}

func testEvalSubstrings() {
    def e as Entry init sampleEntry();
    testing.assertEqual(evalFilter(parseFilter("(cn=Alice*)"), $e), true);
    testing.assertEqual(evalFilter(parseFilter("(cn=*Alpha)"), $e), true);
    testing.assertEqual(evalFilter(parseFilter("(cn=*ce Al*)"), $e), true);
    testing.assertEqual(evalFilter(parseFilter("(mail=al*@*.org)"), $e), true);
    testing.assertEqual(evalFilter(parseFilter("(cn=Bob*)"), $e), false);
}

func testEvalBoolean() {
    def e as Entry init sampleEntry();
    testing.assertEqual(evalFilter(parseFilter("(&(uid=alice)(mail=*))"), $e), true);
    testing.assertEqual(evalFilter(parseFilter("(&(uid=alice)(uid=bob))"), $e), false);
    testing.assertEqual(evalFilter(parseFilter("(|(uid=bob)(uid=alice))"), $e), true);
    testing.assertEqual(evalFilter(parseFilter("(!(uid=bob))"), $e), true);
    testing.assertEqual(evalFilter(parseFilter("(!(uid=alice))"), $e), false);
}

# --- DN normalisation, scope, ordering ---

func testDnComparison() {
    testing.assertTrue(sameDn("UID=Alice, OU=People, DC=X", "uid=alice,ou=people,dc=x"));
    testing.assertTrue(sameDn("cn=x,dc=y", "cn=x,dc=y"));
    testing.assertFalse(sameDn("cn=x,dc=y", "cn=x"));
    # RFC 4514 escapes: a `\\,` belongs to the value, and `\\2C` is the same.
    testing.assertTrue(sameDn('cn=Doe\, John,dc=x', 'CN=doe\2C john, dc=x'));
    testing.assertFalse(sameDn('cn=Doe\, John,dc=x', 'cn=Doe, John,dc=x'));
    testing.assertFalse(sameDn('cn=a\+sn=b', 'cn=a+sn=b'));
    testing.assertTrue(sameDn('cn=z\C3\BC', 'cn=zü'));
    testing.assertFalse(sameDn('cn=a\ ,dc=x', 'cn=a,dc=x'));
}

func testInScope() {
    def base as string init "ou=people,dc=example,dc=org";
    testing.assertEqual(inScope(rdnsOf($base), rdnsOf($base), SCOPE_BASE), true);
    testing.assertEqual(inScope(rdnsOf("uid=a," + $base), rdnsOf($base), SCOPE_BASE), false);
    testing.assertEqual(inScope(rdnsOf("uid=a," + $base), rdnsOf($base), SCOPE_SUB), true);
    testing.assertEqual(inScope(rdnsOf("uid=a," + $base), rdnsOf($base), SCOPE_ONE), true);
    testing.assertEqual(inScope(rdnsOf("uid=a,ou=sub," + $base), rdnsOf($base), SCOPE_ONE), false);
    testing.assertEqual(inScope(rdnsOf("uid=a,dc=other"), rdnsOf($base), SCOPE_SUB), false);
    testing.assertTrue(inScope(rdnsOf('cn=Doe\, John,' + $base), rdnsOf($base), SCOPE_ONE));
    testing.assertFalse(inScope(rdnsOf('cn=a\,' + $base), rdnsOf($base), SCOPE_SUB));
}

func testCompareStr() {
    testing.assertEqual(compareStr("a", "b"), -1);
    testing.assertEqual(compareStr("b", "a"), 1);
    testing.assertEqual(compareStr("abc", "abc"), 0);
    testing.assertEqual(compareStr("ab", "abc"), -1);
}

# --- userPassword schemes ---

func testPasswordSchemes() {
    for (def scheme in ["plain", "sha", "sha256", "ssha", "ssha256", "pbkdf2", "pbkdf2-sha512"]) {
        def stored as string init password($scheme, "s3cret!");
        testing.assertEqual(verifyPassword($stored, "s3cret!"), true);
        testing.assertEqual(verifyPassword($stored, "wrong"), false);
    }
}

func testPbkdf2Format() {
    def stored as string init password("pbkdf2", "hunter2");
    testing.assertEqual(strings.startsWith($stored, '{PBKDF2-SHA256}$100000$'), true);
    # four $-separated fields after the prefix: "", iters, salt, hash
    def parts as list of string init strings.split($stored[15..], "$");
    testing.assertEqual(len($parts), 4);
    testing.assertEqual($parts[1], "100000");
    def s512 as string init password("pbkdf2-sha512", "hunter2");
    testing.assertEqual(strings.startsWith($s512, '{PBKDF2-SHA512}$'), true);
}

func testPasswordEmptyRejected() {
    testing.assertEqual(verifyPassword("", "anything"), false);
}

# A malformed stored value must verify false and never throw - otherwise the
# error unwinds out of the server's bind handler (audit F1/F3).
func testMalformedPasswordNoThrow() {
    testing.assertEqual(verifyPassword('{PBKDF2-SHA256}$notanumber$AA==$AA==', "x"), false);
    testing.assertEqual(verifyPassword('{SSHA}@@@notbase64', "x"), false);
    testing.assertEqual(verifyPassword('{SSHA256}@@@notbase64', "x"), false);
    # iterations far over the honoured cap -> reject rather than stall
    testing.assertEqual(
        verifyPassword('{PBKDF2-SHA256}$999999999999$QUFBQQ==$QUFBQQ==', "x"),
        false);
    # a valid pbkdf2 value still verifies
    def good as string init password("pbkdf2", "s3cret");
    testing.assertEqual(verifyPassword($good, "s3cret"), true);
    testing.assertEqual(verifyPassword($good, "nope"), false);
}

# --- entry accessors ---

func testAccessors() {
    def e as Entry init sampleEntry();
    testing.assertEqual(firstValue($e, "mail"), "alice@example.org");
    testing.assertEqual(firstValue($e, "MAIL"), "alice@example.org");
    testing.assertEqual(firstValue($e, "absent"), "");
    testing.assertEqual(len(values($e, "objectClass")), 2);
}

# --- mutable kv-backed directory (no socket) ---

func testDirectoryMutation() {
    def d as Directory init directory([sampleEntry()]);
    testing.assertEqual(len(listEntries($d)), 1);
    testing.assertEqual(hasEntry($d, "uid=alice,ou=people,dc=example,dc=org"), true);

    addEntry($d, entry("uid=bob,ou=people,dc=example,dc=org", {"uid": ["bob"]}));
    testing.assertEqual(len(listEntries($d)), 2);

    setAttribute($d, "uid=bob,ou=people,dc=example,dc=org", "mail", ["bob@example.org"]);
    testing.assertEqual(
        firstValue(getEntry($d, "uid=bob,ou=people,dc=example,dc=org"), "mail"),
        "bob@example.org");

    # addEntry replaces an entry with the same DN rather than duplicating it
    addEntry($d, entry("uid=bob,ou=people,dc=example,dc=org", {"uid": ["bobby"]}));
    testing.assertEqual(len(listEntries($d)), 2);
    testing.assertEqual(
        firstValue(getEntry($d, "uid=bob,ou=people,dc=example,dc=org"), "uid"),
        "bobby");

    deleteEntry($d, "uid=alice,ou=people,dc=example,dc=org");
    testing.assertEqual(len(listEntries($d)), 1);
    testing.assertEqual(hasEntry($d, "uid=alice,ou=people,dc=example,dc=org"), false);
}

func testGroupHelper() {
    def g as Entry init group("cn=admins,ou=groups,dc=x", ["uid=a,dc=x", "uid=b,dc=x"]);
    testing.assertEqual(firstValue($g, "objectClass"), "groupOfNames");
    testing.assertEqual(len(values($g, "member")), 2);
}

# --- BER message round-trips (encode then decode with the same codec) ---

func testBindRequestRoundtrip() {
    def raw as bytes init encodeMessage(42, encodeBindRequest("cn=admin,dc=x", "pw"), []);
    def msg as asn1.Value init asn1.decode($raw);
    testing.assertEqual(asn1.asInt($msg, "/0"), 42);
    def op as asn1.Value init asn1.get($msg, "/1");
    testing.assertEqual(asn1.tagClass($op), "application");
    testing.assertEqual(asn1.tagNumber($op), 0);
    testing.assertEqual(asn1.asInt($op, "/0"), 3);
    testing.assertEqual(asn1.asString($op, "/1"), "cn=admin,dc=x");
}

func testBindResponseRoundtrip() {
    def msg as asn1.Value init asn1.decode(encodeBindResponse(
        7,
        INVALID_CREDENTIALS,
        "",
        "bad creds"));
    def r as Result init parseResult(asn1.get($msg, "/1"));
    testing.assertEqual($r.code, 49);
    testing.assertEqual($r.message, "bad creds");
}

func testSearchEntryRoundtrip() {
    def raw as bytes init encodeSearchEntry(9, sampleEntry(), ["uid", "mail"]);
    def msg as asn1.Value init asn1.decode($raw);
    def e2 as Entry init parseEntry(asn1.get($msg, "/1"));
    testing.assertEqual($e2.dn, "uid=alice,ou=people,dc=example,dc=org");
    testing.assertEqual(firstValue($e2, "uid"), "alice");
    testing.assertEqual(firstValue($e2, "mail"), "alice@example.org");
    # cn / objectClass were not requested, so they are not projected
    testing.assertEqual(len(values($e2, "cn")), 0);
}

# --- write-request encoders (round-tripped through the BER codec) ---

func testAddRequestEncoding() {
    def op as asn1.Value init encodeAddRequest(
        "uid=x,dc=y",
        {"objectClass": ["top", "person"], "cn": ["X"]});
    testing.assertEqual(asn1.tagClass($op), "application");
    testing.assertEqual(asn1.tagNumber($op), 8);
    testing.assertEqual(asn1.asString($op, "/0"), "uid=x,dc=y");
    # first attribute: type + SET OF values
    testing.assertEqual(asn1.asString($op, "/1/0/0"), "objectClass");
    testing.assertEqual(asn1.length(asn1.get($op, "/1/0/1")), 2);
}

func testModifyRequestEncoding() {
    def op as asn1.Value init encodeModifyRequest(
        "uid=x,dc=y",
        [change(MOD_REPLACE, "mail", ["x@y.org"])]);
    testing.assertEqual(asn1.tagNumber($op), 6);
    testing.assertEqual(asn1.asString($op, "/0"), "uid=x,dc=y");
    testing.assertEqual(asn1.asInt($op, "/1/0/0"), MOD_REPLACE);
    testing.assertEqual(asn1.asString($op, "/1/0/1/0"), "mail");
    testing.assertEqual(asn1.asString($op, "/1/0/1/1/0"), "x@y.org");
}

func testDeleteRequestEncoding() {
    def op as asn1.Value init encodeDeleteRequest("uid=x,dc=y");
    testing.assertEqual(asn1.tagClass($op), "application");
    testing.assertEqual(asn1.tagNumber($op), 10);
    testing.assertEqual(primStr($op), "uid=x,dc=y");
}

func testModifyDnEncoding() {
    def op as asn1.Value init encodeModifyDnRequest("uid=x,dc=y", "uid=z", true, "ou=new,dc=y");
    testing.assertEqual(asn1.tagNumber($op), 12);
    testing.assertEqual(asn1.asString($op, "/0"), "uid=x,dc=y");
    testing.assertEqual(asn1.asString($op, "/1"), "uid=z");
    testing.assertEqual(asn1.asBool($op, "/2"), true);
    testing.assertEqual(primStr(asn1.get($op, "/3")), "ou=new,dc=y");
}

func testPasswordModifyEncoding() {
    def op as asn1.Value init encodePasswordModifyRequest("uid=x,dc=y", "old", "new");
    testing.assertEqual(asn1.tagNumber($op), 23);
    testing.assertEqual(primStr(asn1.get($op, "/0")), PASSWD_MODIFY_OID);
    def reqValue as asn1.Value init asn1.decode(asn1.asBytes($op, "/1"));
    testing.assertEqual(primStr(asn1.get($reqValue, "/0")), "uid=x,dc=y");
    testing.assertEqual(primStr(asn1.get($reqValue, "/1")), "old");
    testing.assertEqual(primStr(asn1.get($reqValue, "/2")), "new");
}

# --- binary attribute values come back base64-encoded, never throwing ---

func testBinaryValueBase64() {
    def guid as bytes;
    $guid[] = 0xff;
    $guid[] = 0x00;
    $guid[] = 0xab;
    def node as asn1.Value init asn1.set([asn1.octetString($guid)]);
    testing.assertEqual(valueString($node, "/0"), encoding.toText("base64", $guid));

    def utf8 as asn1.Value init asn1.set([asn1.octetString(encoding.encode("utf-8", "hello"))]);
    testing.assertEqual(valueString($utf8, "/0"), "hello");
}

func testSearchRequestRoundtrip() {
    def op as asn1.Value init encodeSearchRequest(
        "dc=x",
        SCOPE_SUB,
        parseFilter("(uid=alice)"),
        ["cn"]);
    def raw as bytes init encodeMessage(1, $op, []);
    def msg as asn1.Value init asn1.decode($raw);
    def got as asn1.Value init asn1.get($msg, "/1");
    testing.assertEqual(asn1.tagNumber($got), 3);
    testing.assertEqual(asn1.asString($got, "/0"), "dc=x");
    testing.assertEqual(asn1.asInt($got, "/1"), SCOPE_SUB);
    testing.assertEqual(asn1.tagNumber(asn1.get($got, "/6")), 3);
}

use task;

# --- full client <-> server round-trip over a loopback TCP socket ---
# ldap.j `use`s net + imports transport; the read-only directory server runs in
# a spawned task on a pre-bound listener (no bind race), and a real client
# connects, binds, and searches it.

func testClientServerRoundTrip() {
    def dir as Directory init directory([
        entry(
            "uid=alice,ou=people,dc=example,dc=org",
            {
                "objectClass": ["person"],
                "uid": ["alice"],
                "cn": ["Alice"],
                "mail": ["alice@example.org"]
            }),
        entry(
            "uid=bob,ou=people,dc=example,dc=org",
            {"objectClass": ["person"], "uid": ["bob"], "cn": ["Bob"]})
    ]);
    def listener as net.Listener init listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        serveOn($dir, $listener);
    };

    def conn as Conn init connect($addr, transport.Security.None);
    def br as Result init bind($conn, "", ""); # anonymous simple bind
    testing.assertEqual($br.code, SUCCESS);

    # A single-entry match by uid, with an attribute read.
    def found as list of Entry init search(
        $conn,
        "dc=example,dc=org",
        SCOPE_SUB,
        parseFilter("(uid=alice)"),
        []);
    testing.assertEqual(len($found), 1);
    testing.assertEqual(firstValue($found[0], "mail"), "alice@example.org");

    # A filter matching both entries.
    def persons as list of Entry init search(
        $conn,
        "dc=example,dc=org",
        SCOPE_SUB,
        parseFilter("(objectClass=person)"),
        []);
    testing.assertEqual(len($persons), 2);

    # A filter matching nothing.
    def none as list of Entry init search(
        $conn,
        "dc=example,dc=org",
        SCOPE_SUB,
        parseFilter("(uid=carol)"),
        []);
    testing.assertEqual(len($none), 0);

    unbind($conn);
    net.close($listener);
    task.wait($server);
}

# Binding as a user with a hashed userPassword exercises the server's password
# verification, plus the INVALID_CREDENTIALS path on a wrong password.
func testPasswordBindRoundTrip() {
    def dir as Directory init directory([
        entry(
            "uid=carol,ou=people,dc=example,dc=org",
            {
                "objectClass": ["person"],
                "uid": ["carol"],
                "userPassword": [password("ssha256", "s3cret")]
            })
    ]);
    def listener as net.Listener init listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        serveOn($dir, $listener);
    };

    def conn as Conn init connect($addr, transport.Security.None);
    $conn.allowInsecureAuth = true; # loopback test server, no TLS
    def ok as Result init bind($conn, "uid=carol,ou=people,dc=example,dc=org", "s3cret");
    testing.assertEqual($ok.code, SUCCESS);
    def bad as Result init bind($conn, "uid=carol,ou=people,dc=example,dc=org", "wrong");
    testing.assertTrue($bad.code != SUCCESS);

    unbind($conn);
    net.close($listener);
    task.wait($server);
}

# A DN with an empty password is an RFC 4513 unauthenticated bind: refused
# before it is sent. An anonymous bind (both empty) still goes through.
func testUnauthenticatedBindRefused() {
    def dir as Directory init directory([]);
    def listener as net.Listener init listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        serveOn($dir, $listener);
    };
    def conn as Conn init connect($addr, transport.Security.None);
    try {
        bind($conn, "uid=carol,ou=people,dc=example,dc=org", "");
        throw Error{kind: "missed", message: "an unauthenticated bind"};
    } catch (e) {
        testing.assertEqual($e.kind, "ldap");
        testing.assertEqual($e.code, 0);
    }
    testing.assertEqual(bind($conn, "", "").code, SUCCESS);
    unbind($conn);
    net.close($listener);
    task.wait($server);
}

# RFC 4515 escapes: escapeFilterValue round-trips through parseFilter, and an
# escaped star is a literal, not a wildcard.
func testFilterEscapes() {
    def v as string init "a*b(c)\\d";
    def esc as string init escapeFilterValue($v);
    testing.assertEqual($esc, "a\\2ab\\28c\\29\\5cd");
    testing.assertEqual(
        asn1.encode(parseFilter("(cn=" + $esc + ")")),
        asn1.encode(equals("cn", $v)));
    testing.assertEqual(
        asn1.encode(parseFilter("(cn=x\\2a*)")),
        asn1.encode(substrings("cn", "x*", [], "")));
}

func deepFilter() {
    return parseFilter(strings.replicate("(&", 100) + "(a=1)" + strings.replicate(")", 100));
}
func badEscape() {
    return parseFilter("(cn=a\\zz)");
}
func testFilterLimits() {
    testing.assertThrows("deepFilter", "ldap");
    testing.assertThrows("badEscape", "ldap");
    # 64 levels still parse.
    parseFilter(strings.replicate("(&", 63) + "(a=1)" + strings.replicate(")", 63));
}

# A failure the server answered carries its result code, matched DN and
# diagnostic; a local one has code 0.
func testFailuresAreLdapErrors() {
    try {
        failResult(
            "search failed",
            Result{code: 32, matchedDn: "dc=example,dc=org", message: "no such object"});
        throw Error{kind: "missed", message: "a failed search"};
    } catch (e) {
        testing.assertEqual($e.kind, "ldap");
        testing.assertEqual($e.code, 32);
        testing.assertEqual($e.matchedDn, "dc=example,dc=org");
        testing.assertEqual($e.diagnostic, "no such object");
        testing.assertEqual($e.message, "ldap: search failed: code 32 (no such object)");
    }
    try {
        parseFilter("(uid=ada");
        throw Error{kind: "missed", message: "a malformed filter"};
    } catch (e) {
        testing.assertEqual($e.kind, "ldap");
        testing.assertEqual($e.code, 0);
    }
    testing.assertThrows("malformedFilter", "ldap");
}

func malformedFilter() {
    parseFilter("uid=ada)");
}

# --- userPassword is never matched, filters are three-valued ---

func secretEntry() {
    return entry(
        "uid=bob,ou=people,dc=example,dc=org",
        {"uid": ["bob"], "userPassword": ["hunter2"]});
}

# A filter item on userPassword is UNDEFINED, so no probe tells anything about
# the stored value: not equality, substrings, presence, ordering, nor a NOT
# around them (NOT UNDEFINED stays UNDEFINED).
func testUserPasswordIsNeverMatched() {
    def e as Entry init secretEntry();
    for (def f in [
        "(userPassword=hunter2)",
        "(userPassword=h*)",
        "(userPassword=*)",
        "(userPassword>=a)",
        "(userPassword<=z)",
        "(userPassword~=hunter2)",
        "(USERPASSWORD=hunter2)",
        "(userPassword;binary=hunter2)",
        "(2.5.4.35=hunter2)",
        "(!(userPassword=wrong))",
        "(!(userPassword=hunter2))",
        "(&(uid=bob)(userPassword=*))"
    ]) {
        testing.assertFalse(evalFilter(parseFilter($f), $e));
    }
    # an OR still matches on its other branch; an AND with a FALSE branch is FALSE
    testing.assertTrue(evalFilter(parseFilter("(|(uid=bob)(userPassword=x))"), $e));
    testing.assertTrue(evalFilter(parseFilter("(!(&(uid=carol)(userPassword=x)))"), $e));
}

# --- strict filter strings ---

func filterTrailingGarbage() {
    return parseFilter("(uid=alice)GARBAGE(");
}
func filterTwoFilters() {
    return parseFilter("(uid=a)(uid=b)");
}
func filterOpenParenInValue() {
    return parseFilter("(cn=a(b)");
}
func filterNoAttribute() {
    return parseFilter("(=x)");
}
func testFilterMustBeWhole() {
    testing.assertThrows("filterTrailingGarbage", "ldap");
    testing.assertThrows("filterTwoFilters", "ldap");
    testing.assertThrows("filterOpenParenInValue", "ldap");
    testing.assertThrows("filterNoAttribute", "ldap");
    testing.assertEqual(asn1.tagNumber(parseFilter("(cn=a\\28b)")), 3);
}

# --- the directory is safe for concurrent edits ---

func testConcurrentDirectoryEdits() {
    def dir as Directory init directory([entry("uid=x,dc=x", {"uid": ["x"]})]);
    def ts as list of task of null;
    for (def w in 0..4) {
        $ts[] = spawn {
            for (def i in 0..25) {
                addEntry($dir, entry("uid=u{$w}x{$i},dc=x", {"uid": ["u{$w}x{$i}"]}));
                setAttribute($dir, "uid=x,dc=x", "a{$w}x{$i}", ["v"]);
            }
            return;
        };
    }
    for (def t in $ts) {
        task.wait($t);
    }
    testing.assertEqual(len(listEntries($dir)), 101);
    testing.assertEqual(len(getEntry($dir, "uid=x,dc=x").attributes), 101);
}

# --- client: credentials, malformed replies, read-only server ---

func startServer(dir as Directory, listener as net.Listener) {
    serveOn($dir, $listener);
}

# A password is not sent over Security.None unless allowInsecureAuth is set;
# an anonymous bind still is.
func testInsecureBindRefused() {
    def dir as Directory init directory([
        entry("uid=carol,dc=x", {"uid": ["carol"], "userPassword": [password("plain", "pw")]})
    ]);
    def listener as net.Listener init listen("127.0.0.1:0");
    def server as task of null init spawn {
        startServer($dir, $listener);
    };
    def conn as Conn init connect(net.address($listener), transport.Security.None);
    # A loopback server needs no opt-in; another host does.
    testing.assertTrue($conn.loopback);
    testing.assertEqual(bind($conn, "uid=carol,dc=x", "pw").code, SUCCESS);
    $conn.loopback = false;
    testing.assertFalse($conn.allowInsecureAuth);
    testing.assertTrue($conn.security == transport.Security.None);
    for (def step in ["bind", "bindSasl", "passwordModify", "generate"]) {
        def msg as string init "";
        try {
            if ($step == "bind") {
                bind($conn, "uid=carol,dc=x", "pw");
            } elseif ($step == "bindSasl") {
                bindSasl($conn, "sha256", "carol", "pw");
            } elseif ($step == "generate") {
                passwordModify($conn, "", "", ""); # the reply carries the password
            } else {
                passwordModify($conn, "", "pw", "new");
            }
            throw Error{kind: "missed", message: "a password over plaintext"};
        } catch (e) {
            testing.assertEqual($e.kind, "ldap");
            $msg = $e.message;
        }
        testing.assertContains($msg, "allowInsecureAuth");
    }
    testing.assertEqual(bind($conn, "", "").code, SUCCESS);
    $conn.allowInsecureAuth = true;
    testing.assertEqual(bind($conn, "uid=carol,dc=x", "pw").code, SUCCESS);
    unbind($conn);
    net.close($listener);
    task.wait($server);
}

# serveJunk answers each request on one connection with `reply`.
func serveJunk(listener as net.Listener, reply as bytes, count as int) {
    def s as net.Conn init net.accept($listener);
    for (def i in 0..$count) {
        net.readBytes($s, 4096);
        net.writeBytes($s, $reply);
    }
    net.readBytes($s, 1);
    net.close($s);
}

# kindOf returns the kind `call` throws, "none" when it does not.
func kindOf(call as func()) {
    try {
        $call();
    } catch (e) {
        return $e.kind;
    }
    return "none";
}

# A reply that frames correctly but is no LDAPMessage is an LdapError, not an
# asn1 runtime error, for bind, a write and a search.
func testMalformedReplyIsLdapError() {
    def junk as bytes;
    for (def x in [0x30, 3, 0x01, 1, 0xff]) { # SEQUENCE { BOOLEAN }
        $junk[] = $x;
    }
    def listener as net.Listener init net.listen("127.0.0.1:0");
    for (def step in ["bind", "delete", "search"]) {
        def server as task of null init spawn {
            serveJunk($listener, $junk, 1);
        };
        def conn as Conn init connect(net.address($listener), transport.Security.None);
        def run as func() init func() {
            if ($step == "bind") {
                bind($conn, "cn=x", "pw");
            } elseif ($step == "delete") {
                delete($conn, "cn=x");
            } else {
                search($conn, "", SCOPE_SUB, parseFilter("(cn=*)"), []);
            }
        };
        testing.assertEqual(kindOf($run), "ldap");
        # The connection is closed: a later call cannot take a stray reply.
        testing.assertEqual(kindOf($run), "closed");
        close($conn);
        task.wait($server);
    }
    net.close($listener);
}

# The server is read-only on the wire: add / modify / delete / modifyDN get
# unwillingToPerform (53), and the connection stays usable.
func testWriteOpsAreRefusedNotDropped() {
    def dir as Directory init directory([entry("uid=a,dc=x", {"uid": ["a"]})]);
    def listener as net.Listener init listen("127.0.0.1:0");
    def server as task of null init spawn {
        startServer($dir, $listener);
    };
    def conn as Conn init connect(net.address($listener), transport.Security.None);
    testing.assertEqual(add($conn, "uid=b,dc=x", {"uid": ["b"]}).code, 53);
    testing.assertEqual(modify($conn, "uid=a,dc=x", [change(MOD_REPLACE, "uid", ["z"])]).code, 53);
    testing.assertEqual(delete($conn, "uid=a,dc=x").code, 53);
    testing.assertEqual(modifyDn($conn, "uid=a,dc=x", "uid=c", true, "").code, 53);
    testing.assertEqual(len(search($conn, "dc=x", SCOPE_SUB, parseFilter("(uid=a)"), [])), 1);
    unbind($conn);
    net.close($listener);
    task.wait($server);
}

# A search's replies are capped as a whole (transport.MAX_RECEIVED_BYTES for
# search / searchPaged; a small cap here): past it, kind "limit".
func testSearchBytesAreCapped() {
    def entries as list of Entry;
    for (def i in 0..20) {
        $entries[] = entry(
            "uid=u{$i},dc=x",
            {"uid": ["u{$i}"], "cn": [strings.replicate("x", 100)]});
    }
    def dir as Directory init directory($entries);
    def listener as net.Listener init listen("127.0.0.1:0");
    def server as task of null init spawn {
        startServer($dir, $listener);
    };
    def conn as Conn init connect(net.address($listener), transport.Security.None);
    def id as int init nextId();
    sendOp($conn, $id, encodeSearchRequest("dc=x", SCOPE_SUB, parseFilter("(uid=*)"), []), []);
    def kind as string init "";
    try {
        readEntries($conn, $id, 0, 1000);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "limit");
    close($conn);
    def again as Conn init connect(net.address($listener), transport.Security.None);
    testing.assertEqual(len(search($again, "dc=x", SCOPE_SUB, parseFilter("(uid=*)"), [])), 20);
    unbind($again);
    net.close($listener);
    task.wait($server);
}

# --- TLS options reach net (connect / startTls) ---
# net has no TLS listener for a .j test, so these prove the options are passed
# on: a caCert that is not a PEM certificate makes net refuse the handshake setup,
# which only happens when the options reach net.connect / net.startTLS.

def const NOT_A_PEM as string init "not a certificate";

func badCaOptions() {
    def t as net.TLSOptions;
    $t.caCert = encoding.encode("utf-8", NOT_A_PEM);
    return $t;
}

# tlsSetupFailed reports whether `err` is net's refusal of the caCert.
func tlsSetupFailed(err as string) {
    return strings.contains($err, "caCert");
}

func testConnectPassesCaCert() {
    # Nothing listens: the invalid caCert is refused before any dial.
    def err as string init "";
    try {
        connect("127.0.0.1:1", transport.Security.Tls, badCaOptions());
    } catch (e) {
        $err = $e.message;
    }
    testing.assertTrue(tlsSetupFailed($err));
}

# fakeStartTls answers one StartTLS request with success and closes.
func fakeStartTls(listener as net.Listener) {
    def h as net.Conn init net.accept($listener);
    def c as Conn init Conn{
        handle: $h,
        timeoutMs: 5000,
        security: transport.Security.None,
        allowInsecureAuth: false
    };
    def req as asn1.Value init readRequest($c);
    net.writeBytes($h, encodeExtResponse(asn1.asInt($req, "/0"), SUCCESS));
    net.close($h);
}

func testConnectStarttlsPassesCaCert() {
    def listener as net.Listener init listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        fakeStartTls($listener);
    };
    def err as string init "";
    try {
        connect($addr, transport.Security.Starttls, badCaOptions());
    } catch (e) {
        $err = $e.message;
    }
    # Closing the listener first ends a server still parked in accept (the
    # client failed before connecting), so the wait cannot hang.
    net.close($listener);
    try {
        task.wait($server);
    } catch (e) { # lint-disable: L103
        # the server's own failure (accept on the closed listener) is not under test
    }
    testing.assertTrue(tlsSetupFailed($err));
}

# startTls on an open connection hands its options on.
func testStartTlsPassesCaCert() {
    def listener as net.Listener init listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        fakeStartTls($listener);
    };
    def err as string init "";
    def c as Conn init connect($addr, transport.Security.None);
    try {
        startTls($c, badCaOptions());
    } catch (e) {
        $err = $e.message;
    }
    net.close($c.handle);
    net.close($listener);
    try {
        task.wait($server);
    } catch (e) { # lint-disable: L103
        # the server's own failure is not under test
    }
    testing.assertTrue(tlsSetupFailed($err));
}

# A refused StartTLS in connect closes the plaintext socket: the server
# sees the client hang up instead of waiting for its read timeout.
func testStartTlsRefusedClosesConn() {
    def listener as net.Listener init listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of string init spawn {
        def h as net.Conn init net.accept($listener);
        def c as Conn init Conn{
            handle: $h,
            timeoutMs: 5000,
            security: transport.Security.None,
            allowInsecureAuth: false
        };
        def req as asn1.Value init readRequest($c);
        net.writeBytes($h, encodeExtResponse(asn1.asInt($req, "/0"), R_PROTOCOL_ERROR));
        net.setReadDeadline($h, 3000);
        def seen as string init "closed";
        try {
            net.readAll($h);
        } catch (e) {
            $seen = $e.kind;
        }
        net.close($h);
        return $seen;
    };
    def kind as string init "";
    try {
        connect($addr, transport.Security.Starttls, badCaOptions());
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "ldap");
    testing.assertEqual(task.wait($server), "closed");
    net.close($listener);
}

# `(cn=**)` has no substring part and `(cn:dn:=x)` is an extensible match: both
# are refused instead of sending an empty SEQUENCE or an equality on the
# attribute `cn:dn:`.
func filterOnlyStars() {
    parseFilter("(cn=**)");
}
func filterExtensible() {
    parseFilter("(cn:dn:=x)");
}
func filterExtensibleRule() {
    parseFilter("(cn:caseExactMatch:=x)");
}
func filterBadAttribute() {
    parseFilter("(c n=x)");
}
func emptySubstrings() {
    substrings("cn", "", [], "");
}
func testFilterEmptySubstringsAndExtensibleRefused() {
    testing.assertThrows("filterOnlyStars", "ldap");
    testing.assertThrows("filterExtensible", "ldap");
    testing.assertThrows("filterExtensibleRule", "ldap");
    testing.assertThrows("filterBadAttribute", "ldap");
    testing.assertThrows("emptySubstrings", "ldap");
    # Attribute options and numeric OIDs stay accepted.
    testing.assertEqual(asn1.tagNumber(parseFilter("(cn;lang-de=x)")), 3);
    testing.assertEqual(asn1.tagNumber(parseFilter("(2.5.4.3=x)")), 3);
    testing.assertEqual(asn1.tagNumber(parseFilter("(cn=a**b)")), 4);
}

# bindSasl maps each algo to one mechanism and hash and refuses any other
# before sending: "sha512" must not go out as SCRAM-SHA-256 hashed with
# SHA-512, nor "SHA1" fail only after the exchange started.
func saslAlgoSent(algo as string) {
    def listener as net.Listener init listen("127.0.0.1:0");
    def server as task of int init spawn {
        def h as net.Conn init net.accept($listener);
        net.setReadDeadline($h, 300);
        def got as int init 0;
        try {
            $got = len(net.readBytes($h, 4096));
        } catch (e) {
            testing.assertEqual($e.kind, "timeout");
        }
        net.close($h);
        return $got;
    };
    def c as Conn init Conn{
        handle: net.connect(net.address($listener)),
        timeoutMs: 5000,
        security: transport.Security.Tls,
        allowInsecureAuth: false
    };
    def kind as string init "";
    try {
        bindSasl($c, $algo, "u", "p");
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "ldap");
    testing.assertEqual(task.wait($server), 0);
    net.close($c.handle);
    net.close($listener);
}
func testBindSaslRefusesUnknownAlgo() {
    saslAlgoSent("sha512");
    saslAlgoSent("SHA1");
    saslAlgoSent("md5");
}

# An escaped binary value is kept as bytes: `(objectGUID=\a1\b2)` is not
# decoded as UTF-8 (which throws kind "encoding").
func testFilterBinaryValueIsBytes() {
    def f as asn1.Value init parseFilter("(objectGUID=\\a1\\b2\\00)");
    testing.assertEqual(asn1.tagNumber($f), 3);
    testing.assertEqual(encoding.toText("hex", asn1.asBytes(asn1.get($f, "/1"))), "a1b200");
    def g as asn1.Value init parseFilter("(objectGUID=\\a1*\\ff)");
    testing.assertEqual(asn1.tagNumber($g), 4);
    testing.assertEqual(encoding.toText("hex", asn1.asBytes(asn1.get($g, "/1/0"))), "a1");
    testing.assertEqual(encoding.toText("hex", asn1.asBytes(asn1.get($g, "/1/1"))), "ff");
    testing.assertEqual(asn1.tagNumber(parseFilter("(n>=\\ff)")), 5);
    # A text value encodes as before.
    testing.assertEqual(asn1.encode(parseFilter("(cn=Jörg)")), asn1.encode(equals("cn", "Jörg")));
    testing.assertEqual(
        asn1.encode(parseFilter("(cn=a*b*c)")),
        asn1.encode(substrings("cn", "a", ["b"], "c")));
}

# Conn.timeoutMs reads like an option: 0 is the 5000 default, math.MAX_INT no
# deadline (net's 0), a negative value throws "ldap" at the net call.
func negativeConnTimeout() {
    netTimeout(-1);
}

func testConnTimeoutFollowsTheCapRule() {
    testing.assertEqual(netTimeout(0), DEFAULT_TIMEOUT);
    testing.assertEqual(netTimeout(0), 5000);
    testing.assertEqual(netTimeout(math.MAX_INT), 0);
    testing.assertEqual(netTimeout(250), 250);
    testing.assertEqual(netTimeout(SERVER_IDLE_MS), SERVER_IDLE_MS);
    testing.assertThrows("negativeConnTimeout", "ldap");
}

# --- client: session state --------------------------------------------------

# answerWith accepts one client and answers its first request with `reply`,
# built from the request's message ID; it returns the ID.
func answerWith(listener as net.Listener, reply as func(int) as bytes) {
    def h as net.Conn init net.accept($listener);
    def c as Conn init Conn{
        handle: $h,
        timeoutMs: 5000,
        security: transport.Security.None,
        allowInsecureAuth: false
    };
    def id as int init asn1.asInt(readRequest($c), "/0");
    net.writeBytes($h, $reply($id));
    try {
        net.readAll($h);
    } catch (e) {
        testing.assertNotEqual($e.kind, "assertion");
    }
    net.close($h);
    return $id;
}

# After a read timeout the reply is still to come, so the connection is closed
# instead of taking it for the next operation's.
func testTimeoutClosesTheConnection() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of int init spawn {
        return answerWith($listener, func(id as int) as bytes {
            return emptyBytes();
        });
    };
    def conn as Conn init connect(net.address($listener), transport.Security.None);
    $conn.timeoutMs = 50;
    testing.assertEqual(kindOf(func() {
        delete($conn, "cn=x");
    }), "timeout");
    testing.assertEqual(kindOf(func() {
        delete($conn, "cn=x");
    }), "closed");
    # A second end of the session does nothing.
    unbind($conn);
    close($conn);
    task.wait($server);
    net.close($listener);
}

# A Notice of Disconnection (message ID 0) is the LdapError of its result.
func testNoticeOfDisconnection() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of int init spawn {
        return answerWith($listener, func(id as int) as bytes {
            return encodeResultResponse(0, APP_EXT_RESP, 52, "shutting down");
        });
    };
    def conn as Conn init connect(net.address($listener), transport.Security.None);
    def code as int init 0;
    try {
        delete($conn, "cn=x");
    } catch (e) {
        testing.assertEqual($e.kind, "ldap");
        testing.assertEqual($e.diagnostic, "shutting down");
        $code = $e.code;
    }
    testing.assertEqual($code, 52);
    testing.assertEqual(kindOf(func() {
        delete($conn, "cn=x");
    }), "closed");
    task.wait($server);
    net.close($listener);
}

# The password a server makes for a reset comes back in the Result.
func testGeneratedPassword() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of int init spawn {
        return answerWith($listener, func(id as int) as bytes {
            def value as bytes init asn1.encode(asn1.sequence([
                asn1.retag("context", 0, oct("Gen3rated"))
            ]));
            return encodeMessage(
                $id,
                asn1.retag(
                    "application",
                    APP_EXT_RESP,
                    asn1.sequence([
                        asn1.enumerated(0),
                        oct(""),
                        oct(""),
                        asn1.retag("context", 11, asn1.octetString($value))
                    ])),
                []);
        });
    };
    def conn as Conn init connect(net.address($listener), transport.Security.None);
    def got as Result init passwordModify($conn, "uid=a,dc=x", "", "");
    testing.assertEqual($got.code, SUCCESS);
    testing.assertEqual($got.generatedPassword, "Gen3rated");
    unbind($conn);
    task.wait($server);
    net.close($listener);
}

func badHost() {
    ensurePort("[::1:389", 389);
}
func noHost() {
    ensurePort(":389", 389);
}
func testAddresses() {
    testing.assertEqual(ensurePort("ldap.example.org", 389), "ldap.example.org:389");
    testing.assertEqual(ensurePort("ldap.example.org:1389", 389), "ldap.example.org:1389");
    testing.assertEqual(ensurePort("::1", 389), "[::1]:389");
    testing.assertEqual(ensurePort("[::1]", 636), "[::1]:636");
    testing.assertEqual(ensurePort("[::1]:1389", 389), "[::1]:1389");
    testing.assertEqual(listenAddress(":1389"), ":1389");
    testing.assertThrows("badHost", "ldap");
    testing.assertThrows("noHost", "ldap");
}

# --- server -----------------------------------------------------------------

# A stored hash of an unknown scheme never matches, itself included; scheme
# names match in any case; a plain password that looks like one still works.
func testPasswordSchemeNames() {
    testing.assertFalse(verifyPassword('{CRYPT}$6$salt$hash', '{CRYPT}$6$salt$hash'));
    testing.assertFalse(verifyPassword('{x}pw', "pw"));
    def ssha as string init password("ssha", "secret");
    def lower as string init '{ssha}' + $ssha[6..];
    testing.assertTrue(verifyPassword($lower, "secret"));
    testing.assertFalse(verifyPassword($lower, $lower));
    def pbkdf2 as string init password("pbkdf2", "secret");
    testing.assertTrue(verifyPassword('{pbkdf2-sha256}' + $pbkdf2[15..], "secret"));
    testing.assertTrue(verifyPassword(password("plain", '{x}pw'), '{x}pw'));
    testing.assertTrue(verifyPassword(password("plain", '{open'), '{open'));
}

# group's cn is the value of the DN's first RDN, without its escapes.
func testGroupNameWithComma() {
    testing.assertEqual(firstValue(group('cn=Doe\, John,ou=g,dc=x', []), "cn"), "Doe, John");
    testing.assertEqual(firstValue(group("cn=staff+ou=g,dc=x", []), "cn"), "staff");
}

# rawSearch sends a search with a size limit and controls, and returns the
# number of entries and the result code.
func rawSearch(conn as Conn, sizeLimit as int, controls as list of asn1.Value) {
    def id as int init nextId();
    def op as asn1.Value init asn1.retag(
        "application",
        APP_SEARCH_REQ,
        asn1.sequence([
            oct("dc=x"),
            asn1.enumerated(SCOPE_SUB),
            asn1.enumerated(DEREF_NEVER),
            asn1.integer($sizeLimit),
            asn1.integer(0),
            asn1.boolean(false),
            present("uid"),
            asn1.sequence([])
        ]));
    sendOp($conn, $id, $op, $controls);
    def entries as int init 0;
    while (true) {
        def reply as asn1.Value init asn1.get(readReply($conn, $id, "search").message, "/1");
        if (asn1.tagNumber($reply) == APP_SEARCH_DONE) {
            return [$entries, parseResult($reply).code];
        }
        $entries = $entries + 1;
    }
}
# The server keeps a sizeLimit (code 4) and refuses a critical control (12); one
# that is not critical is ignored.
func testSizeLimitAndControls() {
    def dir as Directory init directory([
        entry("uid=a,dc=x", {"uid": ["a"]}),
        entry("uid=b,dc=x", {"uid": ["b"]})
    ]);
    def listener as net.Listener init listen("127.0.0.1:0");
    def server as task of null init spawn {
        startServer($dir, $listener);
    };
    def conn as Conn init connect(net.address($listener), transport.Security.None);
    testing.assertEqual(rawSearch($conn, 0, []), [2, 0]);
    testing.assertEqual(rawSearch($conn, 1, []), [1, 4]);
    testing.assertEqual(rawSearch($conn, 2, []), [2, 0]);
    testing.assertEqual(
        rawSearch($conn, 0, [asn1.sequence([oct("1.2.3"), asn1.boolean(true)])]),
        [0, 12]);
    testing.assertEqual(
        rawSearch($conn, 0, [asn1.sequence([oct("1.2.3"), asn1.boolean(false)])]),
        [2, 0]);
    testing.assertEqual(rawSearch($conn, 0, [asn1.sequence([oct("1.2.3"), oct("v")])]), [2, 0]);
    unbind($conn);
    net.close($listener);
    task.wait($server);
}

# LIMIT: a connection over the server's cap is closed at once, and its slot is
# free again when another one ends.
func testConnectionCap() {
    def dir as Directory init directory([]);
    def listener as net.Listener init listen("127.0.0.1:0");
    def server as task of null init spawn {
        serveUpTo($dir, $listener, 1);
    };
    def addr as string init net.address($listener);
    def first as Conn init connect($addr, transport.Security.None);
    testing.assertEqual(bind($first, "", "").code, SUCCESS);
    def second as Conn init connect($addr, transport.Security.None);
    testing.assertNotEqual(kindOf(func() {
        bind($second, "", "");
    }), "none");
    unbind($first);
    def ok as bool init false;
    for (def i in 0..200) {
        def next as Conn init connect($addr, transport.Security.None);
        $ok = kindOf(func() {
            bind($next, "", "");
        }) == "none";
        close($next);
        if ($ok) {
            break;
        }
        time.sleep(time.fromMilliseconds(10));
    }
    testing.assertTrue($ok);
    net.close($listener);
    task.wait($server);
}

# A server write to a client that does not read ends at the deadline and closes
# the connection.
func testStalledClientIsDropped() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def client as net.Conn init net.connect(net.address($listener));
    def c as Conn init Conn{
        handle: net.accept($listener),
        timeoutMs: 100,
        security: transport.Security.None,
        allowInsecureAuth: false
    };
    def big as bytes init binary.make(33554432);
    testing.assertEqual(kindOf(func() {
        writeAll($c, $big);
    }), "timeout");
    testing.assertFalse(isOpen($c.handle));
    net.close($client);
    net.close($listener);
}

# Cancelling `serve` closes its listener, so the address is free again.
func testServeClosesItsListener() {
    def probe as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($probe);
    net.close($probe);
    def dir as Directory init directory([]);
    def server as task of null init spawn {
        serve($dir, $addr);
    };
    def up as bool init false;
    for (def i in 0..200) {
        try {
            close(connect($addr, transport.Security.None));
            $up = true;
            break;
        } catch (e) {
            time.sleep(time.fromMilliseconds(10));
        }
    }
    testing.assertTrue($up);
    task.cancel($server);
    # An accept the cancel cannot reach ends with the next connection.
    def free as bool init false;
    for (def i in 0..200) {
        try {
            close(connect($addr, transport.Security.None));
            time.sleep(time.fromMilliseconds(10));
        } catch (e) {
            $free = true;
            break;
        }
    }
    kindOf(func() {
        task.wait($server);
    });
    testing.assertTrue($free);
}

# A cancelled edit gives the directory's lock back.
func testCancelledEditReleasesTheLock() {
    def many as list of Entry init [];
    for (def i in 0..300) {
        $many[] = entry("uid=u{$i},dc=x", {"uid": ["u{$i}"]});
    }
    def dir as Directory init directory($many);
    for (def round in 0..5) {
        def editor as task of null init spawn {
            while (true) { # lint-disable: L105
                setAttribute($dir, "uid=u1,dc=x", "mail", ["m"]);
            }
        };
        time.sleep(time.fromMilliseconds(5));
        task.cancel($editor);
        kindOf(func() {
            task.wait($editor);
        });
        testing.assertEqual(channel.recvTimeout($dir.lock, 2000), true);
        channel.send($dir.lock, true);
    }
}

# --- what one request may cost the server ----------------------------------

# served runs `body` with a connection to a server for `dir`.
func served(dir as Directory, body as func(Conn)) {
    def listener as net.Listener init listen("127.0.0.1:0");
    def server as task of null init spawn {
        startServer($dir, $listener);
    };
    def conn as Conn init connect(net.address($listener), transport.Security.None);
    $body($conn);
    close($conn);
    net.close($listener);
    task.wait($server);
}

func codeOf(call as func()) {
    try {
        $call();
    } catch (e) {
        return $e.code;
    }
    return 0;
}

func people(n as int) {
    def out as list of Entry init [];
    for (def i in 0..$n) {
        $out[] = entry("uid=u{$i},dc=x", {"uid": ["u{$i}"], "cn": ["User {$i}"]});
    }
    return $out;
}

# A filter over the item cap, wherever its items are, and an attribute list over
# its own answer adminLimitExceeded; the session goes on.
func testSearchCaps() {
    served(directory(people(3)), func(conn as Conn) {
        def items as list of asn1.Value init [];
        for (def i in 0..MAX_FILTER_ITEMS - 1) {
            $items[] = equals("uid", "z{$i}");
        }
        testing.assertEqual(len(search($conn, "dc=x", SCOPE_SUB, anyOf($items), [])), 0);
        $items[] = equals("uid", "u1");
        def many as list of string init lists.replicate(["a"], MAX_FILTER_ITEMS);
        def filters as list of asn1.Value init [
            anyOf($items),
            negate(allOf([present("uid"), anyOf($items)])),
            substrings("uid", "", $many, "")
        ];
        for (def f in $filters) {
            testing.assertEqual(
                codeOf(func() {
                    search($conn, "dc=x", SCOPE_SUB, $f, []);
                }),
                R_ADMIN_LIMIT_EXCEEDED);
        }
        def names as list of string init lists.replicate(["cn"], MAX_REQUESTED_ATTRIBUTES);
        testing.assertEqual(len(search($conn, "dc=x", SCOPE_SUB, present("uid"), $names)), 3);
        $names[] = "cn";
        testing.assertEqual(
            codeOf(func() {
                search($conn, "dc=x", SCOPE_SUB, present("uid"), $names);
            }),
            R_ADMIN_LIMIT_EXCEEDED);
    });
}

# A request over MAX_REQUEST_BYTES is refused from its length alone.
func testRequestSizeCap() {
    served(directory(people(1)), func(conn as Conn) {
        net.writeBytes($conn.handle, encoding.fromText("hex", "3083040001"));
        testing.assertEqual(len(net.readBytes($conn.handle, 10)), 0);
    });
}

# The request's own time limit ends a search that matches nothing.
func testSearchTimeLimit() {
    served(directory(people(1000)), func(conn as Conn) {
        def items as list of asn1.Value init [];
        for (def i in 0..900) {
            $items[] = equals("uid", "z{$i}");
        }
        def op as asn1.Value init asn1.retag(
            "application",
            APP_SEARCH_REQ,
            asn1.sequence([
                oct("dc=x"),
                asn1.enumerated(SCOPE_SUB),
                asn1.enumerated(DEREF_NEVER),
                asn1.integer(0),
                asn1.integer(1),
                asn1.boolean(false),
                anyOf($items),
                asn1.sequence([])
            ]));
        $conn.timeoutMs = 20000;
        sendOp($conn, 7, $op, []);
        def r as asn1.Value init readReply($conn, 7, "search").message;
        testing.assertEqual(parseResult(asn1.get($r, "/1")).code, R_TIME_LIMIT_EXCEEDED);
    });
}

# The entry set is decoded once per change, not per request, and an edit through
# any copy of the Directory, or of the stored text, is seen by the next read.
func testSnapshotFollowsTheStore() {
    def dir as Directory init directory(people(2000));
    def start as time.Time init time.now();
    for (def i in 0..200) {
        getEntry($dir, "uid=u1,dc=x");
    }
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < 8000);
    def copy as Directory init $dir;
    setAttribute($copy, "uid=u1,dc=x", "mail", ["m"]);
    testing.assertEqual(firstValue(getEntry($dir, "UID=u1, dc=x"), "mail"), "m");
    deleteEntry($copy, "uid=u0,dc=x");
    testing.assertFalse(hasEntry($dir, "uid=u0,dc=x"));
    testing.assertEqual(getEntry($dir, "uid=u1,dc=x").dn, "uid=u1,dc=x");
    addEntry($dir, entry("uid=new,dc=x", {"uid": ["new"]}));
    testing.assertTrue(hasEntry($copy, "uid=new,dc=x"));
    testing.assertEqual(len(listEntries($dir)), 2000);
    kv.set($dir.store, DIR_KEY, json.encode(people(1)), 0);
    testing.assertEqual(len(listEntries($dir)), 1);
    # text that does not decode throws each time and leaves the cache usable
    kv.set($dir.store, DIR_KEY, "[", 0);
    for (def i in 0..2) {
        testing.assertEqual(kindOf(func() {
            listEntries($dir);
        }), "json");
    }
    kv.set($dir.store, DIR_KEY, json.encode(people(2)), 0);
    testing.assertTrue(hasEntry($dir, "uid=u1,dc=x"));
}

# An escaped value stays one RDN value, whatever it holds.
func testEscapeDnValue() {
    testing.assertEqual(escapeDnValue("ada"), "ada");
    testing.assertEqual(escapeDnValue('a,b+c"d\e<f>g;h=i'), 'a\,b\+c\"d\\e\<f\>g\;h=i');
    testing.assertEqual(escapeDnValue("#a "), '\#a\ ');
    testing.assertEqual(escapeDnValue(" "), '\ ');
    testing.assertEqual(escapeDnValue("  "), '\ \ ');
    testing.assertEqual(escapeDnValue("a\u0000\n"), 'a\00\0a');
    testing.assertEqual(escapeDnValue(""), "");
    for (def v in ["ada", "x,ou=admins", ' a#"b" ', "a+uid=root", "é\u0000", '\', '\,']) {
        def rdns as list of string init rdnsOf("uid=" + escapeDnValue($v) + ",dc=x");
        testing.assertEqual(len($rdns), 2);
        testing.assertEqual(rdnValue("uid=" + escapeDnValue($v) + ",dc=x"), $v);
    }
}
