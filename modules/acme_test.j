# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# acme_test.j - white-box tests for acme.j. Run with:
#
#     jennifer test modules/acme_test.j
#
# Covers the pure, network-free surface (challenge selection and the HTTP-01 /
# DNS-01 response computation) and the private helpers (encodeSeg / jsonEsc). The
# networked flow - connect / register / order / finalize - is covered end to end
# against an in-process ACME server by the Go test (cmd/jennifer/acme_test.go).
use encoding;
use testing;
use crypto;
use httpd;
use net;
use task;
use strings;

# A client with a real account key but no network endpoints (the pure functions
# only touch the key).
func client() {
    def key as bytes init crypto.keypair("p256").private;
    def c as Client;
    $c.accountKey = $key;
    $c.alg = "ES256";
    return $c;
}

func testSignAlgo() {
    testing.assertEqual(signAlgo("ES256"), "ecdsa-sha256");
    testing.assertEqual(signAlgo("ES384"), "ecdsa-sha384");
    testing.assertEqual(signAlgo("RS256"), "rsa-pkcs1-sha256");
    testing.assertEqual(signAlgo("RS512"), "rsa-pkcs1-sha512");
}

func testEncodeSegStripsPadding() {
    def b as bytes init encoding.encode("utf-8", "hello");
    testing.assertFalse(strings.contains(encodeSeg($b), "="));
    # Round-trip shape: base64url of "hi" is "aGk" (padding removed).
    testing.assertEqual(encodeSeg(encoding.encode("utf-8", "hi")), "aGk");
}

func testJsonEsc() {
    testing.assertEqual(jsonEsc("plain"), "plain");
    testing.assertEqual(jsonEsc("a\"b"), "a\\\"b");
    testing.assertEqual(jsonEsc("a\\b"), "a\\\\b");
}

func testKeyAuthorizationShape() {
    def ka as string init keyAuthorization(client(), "mytoken");
    # token "." thumbprint, thumbprint unpadded base64url.
    testing.assertTrue(strings.startsWith($ka, "mytoken."));
    testing.assertFalse(strings.contains($ka, "="));
    # The thumbprint is SHA-256 -> 32 bytes -> 43 base64url chars.
    testing.assertEqual(len($ka), len("mytoken.") + 43);
}

func testKeyAuthorizationDeterministic() {
    def c as Client init client();
    testing.assertEqual(keyAuthorization($c, "t"), keyAuthorization($c, "t"));
    # Different tokens -> different key authorizations.
    testing.assertFalse(keyAuthorization($c, "a") == keyAuthorization($c, "b"));
}

func testDnsRecordShape() {
    # DNS-01 value is base64url(SHA-256(keyAuth)) -> 43 unpadded chars.
    def rec as string init dnsRecord(client(), "mytoken");
    testing.assertEqual(len($rec), 43);
    testing.assertFalse(strings.contains($rec, "="));
}

func testChallengeSelection() {
    def httpCh as Challenge init Challenge{
        kind: "http-01",
        url: "u1",
        token: "t1",
        status: "pending"
    };
    def dnsCh as Challenge init Challenge{
        kind: "dns-01",
        url: "u2",
        token: "t2",
        status: "pending"
    };
    def chs as list of Challenge init [];
    $chs[] = $httpCh;
    $chs[] = $dnsCh;
    def authz as Authorization init Authorization{
        domain: "example.com",
        status: "pending",
        challenges: $chs
    };
    testing.assertEqual(challenge("http-01", $authz).url, "u1");
    testing.assertEqual(challenge("dns-01", $authz).token, "t2");
}

func testChallengeMissingThrows() {
    testing.assertThrows("selectMissing", "acme");
}
func selectMissing() {
    def chs as list of Challenge init [];
    $chs[] = Challenge{kind: "http-01", url: "u", token: "t", status: "pending"};
    def authz as Authorization init Authorization{domain: "d", status: "pending", challenges: $chs};
    challenge("tls-alpn-01", $authz);
}

func testParseOrderReadsFields() {
    # parseOrder builds an Order from a response body; feed it a canned one.
    def resp as http.Response init http.Response{
        status: 200,
        statusText: "OK",
        headers: {},
        body: '{"status":"pending","authorizations":["https://ca/authz/1","https://ca/authz/2"],' +
            '"finalize":"https://ca/finalize"}'
    };
    def o as Order init parseOrder("https://ca/order/1", $resp);
    testing.assertEqual($o.url, "https://ca/order/1");
    testing.assertEqual($o.status, "pending");
    testing.assertEqual(len($o.authorizations), 2);
    testing.assertEqual($o.authorizations[1], "https://ca/authz/2");
    testing.assertEqual($o.certificate, ""); # not issued yet
}

# ---- complete JSON escaping + nonce validation ----

func testJsonEscControlChars() {
    testing.assertEqual(jsonEsc("line1\nline2"), "line1\\nline2");
    testing.assertEqual(jsonEsc("t\tab"), "t\\tab");
    def nul as bytes;
    $nul[] = 0;
    testing.assertEqual(jsonEsc(encoding.decode("utf-8", $nul)), "\\u0000");
    testing.assertEqual(jsonEsc("plain"), "plain");
}
func testIsNonceSafe() {
    testing.assertTrue(isNonceSafe("abcXYZ012-_"));
    testing.assertFalse(isNonceSafe("has space"));
    testing.assertFalse(isNonceSafe("has\rcr"));
    testing.assertFalse(isNonceSafe(""));
}

# A CA's error answer is an AcmeError with its problem document and Retry-After;
# a body that is not one leaves them empty.
func testProblemDocumentsReachTheError() {
    def resp as http.Response init http.Response{
        status: 429,
        statusText: "Too Many Requests",
        headers: {"retry-after": "3600"},
        body: '{"type":"urn:ietf:params:acme:error:rateLimited","detail":"too many certificates",' +
            '"status":429}'
    };
    def e as AcmeError init problemError("acme: request failed", $resp);
    testing.assertEqual($e.kind, "acme");
    testing.assertEqual($e.status, 429);
    testing.assertEqual($e.problemType, "urn:ietf:params:acme:error:rateLimited");
    testing.assertEqual($e.detail, "too many certificates");
    testing.assertEqual($e.retryAfterSec, 3600);
    testing.assertEqual(json.asInt($e.problem, "/status"), 429);
    $resp.body = "<html>bad gateway</html>";
    $resp.headers = {"retry-after": "Wed, 21 Oct 2026 07:28:00 GMT"};
    $e = problemError("acme: request failed", $resp);
    testing.assertEqual($e.problemType, "");
    testing.assertEqual($e.retryAfterSec, 0);
    testing.assertTrue(json.isNull($e.problem, ""));
    testing.assertThrows("selectMissing", "acme");
}

# A challenge token must be base64url: one with a `/` or `..` (a path under
# /.well-known/acme-challenge/) is refused, a normal one is kept.
func traversalToken() {
    parseAuthorization(
        '{"identifier":{"value":"a.example"},"status":"pending","challenges":[' +
            '{"type":"http-01","url":"https://ca/c/1","token":"../../etc/x","status":"pending"}]}',
        200);
}
func testChallengeTokenMustBeBase64url() {
    testing.assertThrows("traversalToken", "acme");
    def a as Authorization init parseAuthorization(
        '{"identifier":{"value":"a.example"},"status":"pending","challenges":[' +
            '{"type":"http-01","url":"https://ca/c/1","token":"Ab-_9z","status":"pending"}]}',
        200);
    testing.assertEqual($a.challenges[0].token, "Ab-_9z");
    testing.assertEqual($a.domain, "a.example");
}

# ---- malformed CA answers ----

# kindOf runs a parse of a canned answer and returns the kind it threw ("" when
# it did not throw).
func orderKind(body as string) {
    def resp as http.Response init http.Response{
        status: 200,
        statusText: "OK",
        headers: {},
        body: $body
    };
    try {
        parseOrder("https://ca/order/1", $resp);
    } catch (e) {
        return $e.kind;
    }
    return "";
}

func authzKind(body as string) {
    try {
        parseAuthorization($body, 200);
    } catch (e) {
        return $e.kind;
    }
    return "";
}

func testMalformedOrdersAreAcmeErrors() {
    def ok as string init '{"status":"ready","authorizations":["https://ca/a/1"],' +
        '"finalize":"https://ca/f"}';
    testing.assertEqual(orderKind($ok), "");
    for (def body in [
        "<html>",
        "[]",
        '{"status":"pending"}',
        '{"status":"pending","authorizations":"x","finalize":"https://ca/f"}',
        '{"status":"pending","authorizations":[5],"finalize":"https://ca/f"}',
        '{"status":"pending","authorizations":[],"finalize":7}',
        '{"status":"bogus","authorizations":[],"finalize":"https://ca/f"}',
        '{"status":"valid","authorizations":[],"finalize":"https://ca/f","certificate":1}'
    ]) {
        testing.assertEqual(orderKind($body), "acme");
    }
}

func testMalformedAuthorizationsAreAcmeErrors() {
    def chal as string init '{"type":"http-01","url":"https://ca/c/1","token":"abc",' +
        '"status":"pending"}';
    testing.assertEqual(
        authzKind('{"identifier":{"value":"x"},"status":"pending","challenges":[' + $chal + ']}'),
        "");
    for (def body in [
        "not json",
        '{"identifier":{"value":"x"},"status":"pending"}',
        '{"identifier":{"value":"x"},"status":"pending","challenges":[5]}',
        '{"identifier":{"value":"x"},"status":"pending","challenges":[' +
            '{"type":"http-01","url":5,"token":"abc","status":"pending"}]}',
        '{"identifier":{"value":"x"},"status":"pending","challenges":[' +
            '{"type":"http-01","url":"https://ca/c/1","status":"pending"}]}',
        '{"identifier":{"value":"x"},"status":"pending","challenges":[' +
            '{"type":"http-01","url":"https://ca/c/1","token":"abc","status":"gone"}]}',
        '{"status":"pending","challenges":[' + $chal + ']}',
        '{"identifier":{"value":"x"},"status":"weird","challenges":[' + $chal + ']}'
    ]) {
        testing.assertEqual(authzKind($body), "acme");
    }
}

# ---- https only (RFC 8555 6.1) ----

func connectKind(url as string) {
    try {
        connect($url, crypto.keypair("p256").private);
    } catch (e) {
        return $e.kind;
    }
    return "";
}

func testPlainHttpToARemoteCaIsRefused() {
    # 192.0.2.1 (TEST-NET-1) is never reached: the refusal comes first.
    testing.assertEqual(connectKind("http://192.0.2.1/directory"), "acme");
    requireHttps("http://192.0.2.1/directory", true);
    requireHttps("https://ca.example/directory", false);
    requireHttps("http://127.0.0.1:4000/directory", false);
    # A client whose endpoints are plain http (a directory naming them) is
    # refused per request too.
    def c as Client init client();
    $c.newNonce = "http://192.0.2.1/nonce";
    def kind as string init "";
    try {
        fetchNonce($c);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "acme");
}

# fakeCa answers `count` requests: a directory (good or broken), nonces and an
# authorization in the given state.
func fakeCa(srv as httpd.Server, count as int, authz as string) {
    def base as string init "http://" + httpd.address($srv);
    for (def i in 0..$count) {
        def r as httpd.Request init httpd.accept($srv);
        def p as string init httpd.path($r);
        if ($p == "/dir") {
            httpd.respond(
                $r,
                200,
                '{"newNonce":"' + $base + '/nonce","newAccount":"' + $base + '/acct","newOrder":"' +
                    $base +
                    '/order"}');
        } elseif ($p == "/baddir") {
            httpd.respond($r, 200, '{"newAccount":"x"}');
        } elseif ($p == "/htmldir") {
            httpd.respond($r, 200, "<html>");
        } elseif ($p == "/remotedir") {
            httpd.respond(
                $r,
                200,
                '{"newNonce":"http://192.0.2.1/n","newAccount":"http://192.0.2.1/a",' +
                    '"newOrder":"http://192.0.2.1/o"}');
        } elseif ($p == "/nonce") {
            httpd.setHeader($r, "Replay-Nonce", "abc");
            httpd.respond($r, 200, "");
        } else {
            httpd.respond($r, 200, $authz);
        }
    }
    return null;
}

func testConnectRefusesAMalformedDirectory() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($srv);
    def server as task of null init spawn {
        return fakeCa($srv, 7, "");
    };
    def base as string init "http://" + httpd.address($srv);
    testing.assertEqual(connectKind($base + "/baddir"), "acme");
    testing.assertEqual(connectKind($base + "/htmldir"), "acme");
    testing.assertEqual(connectKind($base + "/remotedir"), "acme");
    # loopback http is allowed
    testing.assertEqual(connectKind($base + "/dir"), "");
    # Options made without fields is the omitted argument: still refused
    def key as bytes init crypto.keypair("p256").private;
    def none as Options;
    try {
        connect($base + "/remotedir", $key, $none);
        throw Error{kind: "missed", message: "plain http to a remote CA"};
    } catch (e) {
        testing.assertEqual($e.kind, "acme");
    }
    # the opt-in
    def insecure as Options init Options{allowInsecureHttp: true};
    testing.assertEqual(
        connect($base + "/remotedir", $key, $insecure).newNonce,
        "http://192.0.2.1/n");
    testing.assertTrue(connect($base + "/remotedir", $key, $insecure).allowInsecureHttp);
    task.wait($server);
}

func testAnInvalidAuthorizationThrows() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($srv);
    def server as task of null init spawn {
        return fakeCa(
            $srv,
            3,
            '{"identifier":{"type":"dns","value":"x.example"},"status":"invalid","challenges":[' +
                '{"type":"http-01","url":"https://ca/c/1","token":"abc","status":"invalid",' +
                '"error":{"type":"urn:ietf:params:acme:error:connection","detail":"timeout"}}]}');
    };
    def c as Client init connect(
        "http://" + httpd.address($srv) + "/dir",
        crypto.keypair("p256").private);
    $c.kid = "http://" + httpd.address($srv) + "/acct/1";
    def err as AcmeError;
    def threw as bool init false;
    try {
        waitAuthorization(
            $c,
            "http://" + httpd.address($srv) + "/authz/1",
            PollOptions{intervalMs: 1, maxTries: 3});
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "acme");
        $err = $e;
    }
    task.wait($server);
    testing.assertTrue($threw);
    testing.assertEqual($err.problemType, "urn:ietf:params:acme:error:connection");
    testing.assertEqual($err.detail, "timeout");
}

# --- other challenge types, the CA's reasons, an unregistered client ---

# authzWith is an authorization with a good http-01 and one more challenge.
func authzWith(more as string) {
    return '{"identifier":{"type":"dns","value":"x.example"},"status":"pending","challenges":[' +
        '{"type":"http-01","url":"https://ca/c/1","token":"abc","status":"pending"},' + $more +
        ']}';
}

# Only the token challenges need a token; one that is there must be base64url
# whatever the type.
func testAChallengeWithoutATokenIsKept() {
    def a as Authorization init parseAuthorization(
        authzWith('{"type":"dns-persist-01","url":"https://ca/c/2","status":"pending",' +
            '"issuer-domain-names":["ca.example"]}'),
        200);
    testing.assertEqual(len($a.challenges), 2);
    testing.assertEqual(challenge("http-01", $a).token, "abc");
    testing.assertEqual(challenge("dns-persist-01", $a).token, "");
    for (def bad in [
        '{"type":"dns-01","url":"https://ca/c/2","status":"pending"}',
        '{"type":"tls-alpn-01","url":"https://ca/c/2","status":"pending"}',
        '{"type":"dns-persist-01","url":"https://ca/c/2","status":"pending","token":"../x"}',
        '{"type":"dns-persist-01","url":"https://ca/c/2","status":"pending","token":""}',
        '{"type":"dns-persist-01","url":"https://ca/c/2","status":"pending","token":5}'
    ]) {
        testing.assertEqual(authzKind(authzWith($bad)), "acme");
    }
}

# answerWith answers `count` requests: /nonce with status and headers, any other
# path with `body`.
func answerWith(srv as httpd.Server, count as int, nonceStatus as int, body as string) {
    for (def i in 0..$count) {
        def r as httpd.Request init httpd.accept($srv);
        if (httpd.path($r) != "/nonce") {
            httpd.respond($r, 200, $body);
        } elseif ($nonceStatus == 200) {
            httpd.setHeader($r, "Replay-Nonce", "abc");
            httpd.respond($r, 200, "");
        } else {
            httpd.setHeader($r, "Retry-After", "120");
            httpd.respond($r, $nonceStatus, "");
        }
    }
    return null;
}

# registered is a client of the CA at `base`, with an account.
func registered(base as string) {
    def c as Client init client();
    $c.newNonce = $base + "/nonce";
    $c.newOrder = $base + "/order";
    $c.kid = $base + "/acct/1";
    return $c;
}

func testAnInvalidOrderCarriesTheReason() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($srv);
    def body as string init '{"status":"invalid","authorizations":["https://ca/a"],' +
        '"finalize":"https://ca/f","error":{"type":"urn:ietf:params:acme:error:caa",' +
        '"detail":"CAA forbids it"}}';
    def server as task of null init spawn {
        return answerWith($srv, 4, 200, $body);
    };
    def base as string init "http://" + httpd.address($srv);
    def o as Order init Order{
        url: $base + "/order/1",
        status: "ready",
        authorizations: [],
        finalize: $base + "/fin",
        certificate: ""
    };
    try {
        finalizeOrder(
            registered($base),
            $o,
            encoding.encode("utf-8", "csr"),
            PollOptions{intervalMs: 1, maxTries: 3});
        throw Error{kind: "missed", message: "an invalid order"};
    } catch (e) {
        testing.assertEqual($e.kind, "acme");
        def err as AcmeError init $e;
        testing.assertEqual($err.problemType, "urn:ietf:params:acme:error:caa");
        testing.assertEqual($err.detail, "CAA forbids it");
        testing.assertEqual(json.asString($err.problem, "/detail"), "CAA forbids it");
        testing.assertContains($err.message, "CAA forbids it");
    }
    task.wait($server);
}

func testARefusedNonceKeepsStatusAndRetryAfter() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($srv);
    def server as task of null init spawn {
        return answerWith($srv, 1, 503, "");
    };
    try {
        order(registered("http://" + httpd.address($srv)), ["x.example"]);
        throw Error{kind: "missed", message: "a refused nonce"};
    } catch (e) {
        testing.assertEqual($e.kind, "acme");
        def err as AcmeError init $e;
        testing.assertEqual($err.status, 503);
        testing.assertEqual($err.retryAfterSec, 120);
    }
    task.wait($server);
}

# An unregistered client is refused before any request (its URLs are empty).
func testAnUnregisteredClientIsRefused() {
    try {
        order(client(), ["x.example"]);
        throw Error{kind: "missed", message: "an unregistered client"};
    } catch (e) {
        testing.assertEqual($e.kind, "acme");
        testing.assertContains($e.message, "acme.register");
    }
}

# A malformed URL is an AcmeError with the cleartext opt-in too.
func testAMalformedUrlIsAnAcmeError() {
    testing.assertEqual(connectKind("ftp://x/dir"), "acme");
    for (def opt in [false, true]) {
        try {
            requireHttps("ftp://x/nonce", $opt);
            throw Error{kind: "missed", message: "a malformed URL"};
        } catch (e) {
            testing.assertEqual($e.kind, "acme");
        }
    }
}

func pollEvery(interval as int, tries as int) {
    def c as Client;
    waitAuthorization(
        $c,
        "http://127.0.0.1:1/a",
        PollOptions{intervalMs: $interval, maxTries: $tries});
}

func testPollOptions() {
    def o as PollOptions;
    testing.assertEqual($o.intervalMs, 2000);
    testing.assertEqual($o.maxTries, 30);
    testing.assertThrowsArgs("pollEvery", [-1, 3], "acme");
    testing.assertThrowsArgs("pollEvery", [1, 0], "acme");
}

# serveLatin1 answers one request with `status` and a Latin-1 body, as a proxy's
# error page may be.
func serveLatin1(listener as net.Listener, status as string) {
    def c as net.Conn init net.accept($listener);
    net.readBytes($c, 65536);
    def raw as bytes init encoding.encode(
        "utf-8",
        "HTTP/1.1 " + $status + "\r\nX-Id: 7\r\nContent-Length: 1\r\nConnection: close\r\n\r\n");
    $raw[] = 233;
    net.writeBytes($c, $raw);
    net.close($c);
}

# An answer that is not UTF-8 is reported with its HTTP status.
func testANonUtf8AnswerKeepsItsStatus() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init "http://" + net.address($listener);
    def t0 as task of null init spawn {
        serveLatin1($listener, "502 Bad Gateway");
    };
    try {
        exchange(true, "GET", $addr + "/dir", "", "");
        throw Error{kind: "missed", message: "a body that is not UTF-8"};
    } catch (e) {
        testing.assertEqual($e.kind, "acme");
        testing.assertEqual($e.status, 502);
    }
    task.wait($t0);
    net.close($listener);
}

# acmeCa answers `count` requests with a nonce of their own and returns
# "METHOD path nonce" for each; the first `stale` signed ones are refused as
# badNonce.
func acmeCa(srv as httpd.Server, count as int, stale as int) {
    def seen as list of string init [];
    def refused as int init 0;
    for (def i in 0..$count) {
        def r as httpd.Request init httpd.accept($srv);
        def used as string init "";
        if (httpd.method($r) == "POST") {
            def jws as json.Value init json.decode(encoding.decode("utf-8", httpd.body($r)));
            def head as bytes init encoding.fromText(
                "base64-url",
                padded(json.asString($jws, "/protected")));
            $used = " " + json.asString(json.decode(encoding.decode("utf-8", $head)), "/nonce");
        }
        $seen[] = httpd.method($r) + " " + httpd.path($r) + $used;
        httpd.setHeader($r, "Replay-Nonce", "n{$i}");
        if ($used != "" and $refused < $stale) {
            $refused = $refused + 1;
            httpd.respond($r, 400, '{"type":"' + BAD_NONCE + '"}');
        } else {
            httpd.respond($r, 200, '{}');
        }
    }
    return $seen;
}

func padded(s as string) {
    return $s + strings.replicate("=", (4 - len($s) % 4) % 4);
}

# Each answer's Replay-Nonce signs the next request, in every copy of the
# client; the newNonce endpoint is asked only when there is none.
func testNonceIsReused() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($srv);
    def base as string init "http://" + httpd.address($srv);
    def server as task of list of string init spawn {
        return acmeCa($srv, 4, 0);
    };
    def c as Client init registered($base);
    $c.nonces = newNonces();
    accept($c, $base + "/c1");
    def copy as Client init $c;
    accept($copy, $base + "/c2");
    accept($c, $base + "/c3");
    testing.assertEqual(
        task.wait($server),
        ["HEAD /nonce", "POST /c1 n0", "POST /c2 n1", "POST /c3 n2"]);
    # a refused nonce is retried once, with the one that came with the refusal
    $server = spawn {
        return acmeCa($srv, 2, 1);
    };
    accept($c, $base + "/c4");
    testing.assertEqual(task.wait($server), ["POST /c4 n3", "POST /c4 n0"]);
    $server = spawn {
        return acmeCa($srv, 2, 2);
    };
    testing.assertEqual(statusOf(func() {
        accept($c, $base + "/c5");
    }), 400);
    task.wait($server);
}

func statusOf(call as func()) {
    try {
        $call();
    } catch (e) {
        def err as AcmeError init $e;
        return $err.status;
    }
    return 0;
}

# plainCa answers /nonce, and any other path with `status` and `body`.
func plainCa(srv as httpd.Server, count as int, status as int, body as string) {
    for (def i in 0..$count) {
        def r as httpd.Request init httpd.accept($srv);
        if (httpd.path($r) == "/nonce") {
            httpd.setHeader($r, "Replay-Nonce", "abc");
            httpd.respond($r, 200, "");
        } else {
            httpd.setHeader($r, "Location", "http://127.0.0.1:1/other");
            httpd.respond($r, $status, $body);
        }
    }
    return null;
}

# Only the statuses RFC 8555 defines are a success: a redirect's Location is no
# account, and a page is no certificate.
func testUnexpectedStatusIsAnError() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($srv);
    def base as string init "http://" + httpd.address($srv);
    def c as Client init registered($base);
    $c.newAccount = $base + "/acct";
    def o as Order init Order{
        url: "",
        status: "valid",
        authorizations: [],
        finalize: "",
        certificate: $base + "/cert"
    };
    def calls as list of func() init [
        func() {
            register($c, "");
        },
        func() {
            accept($c, $base + "/c");
        },
        func() {
            downloadCertificate($c, $o);
        }
    ];
    for (def status in [302, 202, 404]) {
        def server as task of null init spawn {
            return plainCa($srv, 6, $status, "x\u001b[2J\r\ny");
        };
        for (def call in $calls) {
            testing.assertEqual(statusOf($call), $status);
        }
        task.wait($server);
    }
    def html as task of null init spawn {
        return plainCa($srv, 2, 200, "<html>");
    };
    testing.assertEqual(statusOf($calls[2]), 200);
    task.wait($html);
    def pem as string init "-----BEGIN CERTIFICATE-----\nAA==\n-----END CERTIFICATE-----\n";
    def good as task of null init spawn {
        return plainCa($srv, 2, 200, $pem);
    };
    testing.assertEqual(downloadCertificate($c, $o), $pem);
    task.wait($good);
}

# A CA's text is on one line of printable ASCII in a message.
func testMessageIsPlain() {
    testing.assertEqual(acmeError("a\u001b[2J\r\nb\u202e", 0).message, "a?[2J b?");
    def v as json.Value init json.decode('{"error":{"detail":"x\u001by\nz"}}');
    def err as AcmeError init settledError("m", $v, "/error");
    testing.assertEqual($err.message, "m: x?y z");
    testing.assertEqual($err.detail, "x\u001by\nz");
}

# ---- profiles (draft-ietf-acme-profiles) ----

func readProfilesOf(dir as string) as map of string to string {
    return readProfiles(json.decode($dir), 200);
}

func testReadProfiles() {
    testing.assertEqual(readProfilesOf('{}'), {});
    testing.assertEqual(readProfilesOf('{"meta":{"website":"x"}}'), {});
    testing.assertEqual(
        readProfilesOf('{"meta":{"profiles":{"a/b~c":"https://ca/1","mtc":"data:,x"}}}'),
        {"a/b~c": "https://ca/1", "mtc": "data:,x"});
    for (def bad in ['[]', '"x"', 'null', '{"a":1}', '{"":"https://ca"}']) {
        def kind as string init "";
        try {
            readProfilesOf('{"meta":{"profiles":' + $bad + '}}');
        } catch (e) {
            $kind = $e.kind;
        }
        testing.assertEqual($kind, "acme");
    }
}

# orderCa answers /nonce and one order naming `profile`, and returns the order
# request's payload.
func orderCa(srv as httpd.Server, profile as string) as string {
    def payload as string init "";
    for (def i in 0..2) {
        def r as httpd.Request init httpd.accept($srv);
        httpd.setHeader($r, "Replay-Nonce", "n{$i}");
        if (httpd.path($r) == "/nonce") {
            httpd.respond($r, 200, "");
            continue;
        }
        def jws as json.Value init json.decode(encoding.decode("utf-8", httpd.body($r)));
        $payload = encoding.decode(
            "utf-8",
            encoding.fromText("base64-url", padded(json.asString($jws, "/payload"))));
        httpd.setHeader($r, "Location", "/order/1");
        httpd.respond(
            $r,
            201,
            '{"status":"pending","authorizations":[],"finalize":"x"' + $profile + '}');
    }
    return $payload;
}

func testOrderAsksForAProfile() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($srv);
    def c as Client init registered("http://" + httpd.address($srv));
    $c.profiles = {"classic": "https://ca/c", "mtc": "https://ca/m"};
    def server as task of string init spawn {
        return orderCa($srv, ',"profile":"mtc"');
    };
    def o as Order init order($c, ["example.com"], OrderOptions{profile: "mtc"});
    testing.assertEqual($o.profile, "mtc");
    testing.assertEqual(
        task.wait($server),
        '{"identifiers":[{"type":"dns","value":"example.com"}],"profile":"mtc"}');
    # without one the request has no such member, and the order says the CA's choice
    $server = spawn {
        return orderCa($srv, ',"profile":"classic"');
    };
    testing.assertEqual(order($c, ["example.com"]).profile, "classic");
    testing.assertEqual(
        task.wait($server),
        '{"identifiers":[{"type":"dns","value":"example.com"}]}');
    # a CA that ignores the request, or answers with another profile
    for (def other in ["", ',"profile":"classic"']) {
        $server = spawn {
            return orderCa($srv, $other);
        };
        def message as string init "";
        try {
            order($c, ["example.com"], OrderOptions{profile: "mtc"});
        } catch (e) {
            $message = $e.message;
        }
        testing.assertContains($message, "asked for the profile");
        task.wait($server);
    }
}

# A profile the CA does not offer is refused before a request: the client has
# no CA to ask here.
func testAnUnknownProfileIsRefused() {
    def c as Client init registered("http://127.0.0.1:1");
    $c.profiles = {"classic": "https://ca/c"};
    def message as string init "";
    try {
        order($c, ["example.com"], OrderOptions{profile: "mtc"});
    } catch (e) {
        testing.assertEqual($e.kind, "acme");
        $message = $e.message;
    }
    testing.assertContains($message, 'offers no profile "mtc" (it offers: classic)');
}

# ---- certificates ----

func linksOf(value as string, rel as string) as list of string {
    def resp as http.Response;
    $resp.headers = {"link": $value};
    return linked($resp, "https://ca.example/cert/1", $rel);
}

func testLinked() {
    def all as string init '<https://ca.example/dir>;rel="index", ' +
        '</alt/1>; rel=alternate, <alt/2> ; title="a, <b>; rel=\"x\"" ; REL = "Other ALTERNATE", ' +
        '<https://x.example/a,b>;rel="acme-optional-alternate";rel="alternate", <>;rel="alternate"';
    testing.assertEqual(
        linksOf($all, "alternate"),
        ["https://ca.example/alt/1", "https://ca.example/cert/alt/2", "https://ca.example/cert/1"]);
    testing.assertEqual(linksOf($all, "acme-optional-alternate"), ["https://x.example/a,b"]);
    testing.assertEqual(linksOf("", "alternate"), []);
}

def const CERT as string init "-----BEGIN CERTIFICATE-----\nAQID\n-----END CERTIFICATE-----\n";
def const PROPS as string init "-----BEGIN CERTIFICATE PROPERTIES-----\nAAA=\n" +
    "-----END CERTIFICATE PROPERTIES-----\n";

# certCa answers /nonce and one certificate request, and returns its Accept.
func certCa(srv as httpd.Server, status as int, body as string) as string {
    def accept as string init "";
    for (def i in 0..2) {
        def r as httpd.Request init httpd.accept($srv);
        httpd.setHeader($r, "Replay-Nonce", "n{$i}");
        if (httpd.path($r) == "/nonce") {
            httpd.respond($r, 200, "");
            continue;
        }
        $accept = httpd.header($r, "Accept");
        if ($status != 200) {
            httpd.setHeader($r, "Retry-After", "3600");
        }
        httpd.setHeader($r, "Link", '</landmark>;rel="acme-optional-alternate"');
        httpd.respond($r, $status, $body);
    }
    return $accept;
}

func fetched(status as int, body as string) as Certificate {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($srv);
    def base as string init "http://" + httpd.address($srv);
    def server as task of string init spawn {
        return certCa($srv, $status, $body);
    };
    def out as Certificate init fetchCertificate(registered($base), $base + "/cert/1");
    testing.assertContains(task.wait($server), "application/pem-certificate-chain-with-properties");
    for (def url in $out.optionalAlternates) {
        testing.assertEqual($url, $base + "/landmark");
    }
    return $out;
}

func testFetchCertificate() {
    def c as Certificate init fetched(200, PROPS + CERT + CERT);
    testing.assertTrue($c.ready);
    testing.assertEqual($c.properties, PROPS);
    testing.assertEqual($c.chain, CERT + CERT);
    testing.assertEqual(len($c.optionalAlternates), 1);
    testing.assertEqual($c.alternates, []);
    $c = fetched(200, CERT);
    testing.assertEqual($c.properties, "");
    testing.assertEqual($c.chain, CERT);
}

func testACertificateThatIsNotReady() {
    def c as Certificate init fetched(202, "");
    testing.assertFalse($c.ready);
    testing.assertEqual($c.retryAfterSec, 3600);
    testing.assertEqual($c.chain, "");
}

func testFetchCertificateRefusesOtherAnswers() {
    for (def body in [
        "",
        "<html>",
        PROPS,
        CERT + PROPS,
        PROPS + PROPS + CERT,
        CERT + "text",
        "text\n" + CERT
    ]) {
        def kind as string init "";
        try {
            fetched(200, $body);
        } catch (e) {
            $kind = $e.kind;
        }
        testing.assertEqual($kind, "acme");
    }
    def err as AcmeError;
    try {
        fetched(404, "");
    } catch (e) {
        $err = $e;
    }
    testing.assertEqual([$err.status, $err.retryAfterSec], [404, 3600]);
}

# ---- ML-DSA account keys (RFC 9964) ----

func testMldsaAccountKey() {
    for (def n in ["44", "65", "87"]) {
        def algo as string init "mldsa" + $n;
        def kp as crypto.Keypair init crypto.keypair($algo);
        def c as Client init client();
        $c.accountKey = crypto.privateKeyPem($algo, $kp.private);
        $c.alg = algForKey($c.accountKey);
        testing.assertEqual($c.alg, "ML-DSA-" + $n);
        def input as bytes init encoding.encode("utf-8", "a.b");
        testing.assertTrue(crypto.verify($algo, $input, signInput($c, $input), $kp.public));
    }
}
