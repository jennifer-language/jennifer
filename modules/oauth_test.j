# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# oauth_test.j - white-box tests for oauth.j's pure helpers. Run with:
#
#     jennifer test modules/oauth_test.j
#
# The overlay splices oauth.j in front of this file, so the tests reach its
# private form-body builder, token parser, poll classifier, and expiry check by
# bare identifier (the clock is passed in as `nowUnix` so they are deterministic).
# The form encoding itself lives in the shared `uri` module (tested in
# uri_test.j). The networked grants (client-credentials / refresh / device flow)
# are verified against an in-process OAuth2 token endpoint in the Go suite
# (TestOauthFlows).
use encoding;
use testing;
use net;
use os;
use channel;
use task;

func testFormBody() {
    def p as map of string to string init {"grant_type": "client_credentials", "scope": "a b"};
    testing.assertEqual(formBody($p), "grant_type=client_credentials&scope=a+b");
}

func testTokenFromNode() {
    def node as json.Value init json.decode('{"access_token":"abc","token_type":"Bearer",' +
        '"expires_in":3600,"refresh_token":"r1","scope":"mail"}');
    def t as Token init tokenFromNode($node, 1000, 200);
    testing.assertEqual($t.accessToken, "abc");
    testing.assertEqual($t.tokenType, "Bearer");
    testing.assertEqual($t.refreshToken, "r1");
    testing.assertEqual($t.scope, "mail");
    testing.assertEqual($t.expiresAt, 4600); # nowUnix 1000 + 3600
}

func testTokenFromNodeDefaults() {
    def node as json.Value init json.decode('{"access_token":"x","token_type":"Bearer"}');
    def t as Token init tokenFromNode($node, 1000, 200);
    testing.assertEqual($t.tokenType, "Bearer");
    testing.assertEqual($t.refreshToken, "");
    testing.assertEqual($t.expiresAt, 0); # no expires_in -> unknown
}

func testParseTokenError() {
    def threw as bool init false;
    try {
        parseTokenBody('{"error":"invalid_grant","error_description":"bad token"}', 400, 1000);
    } catch (e) {
        $threw = true;
        testing.assertContains($e.message, "invalid_grant");
        testing.assertContains($e.message, "bad token");
        # an OAuthError: the provider's code, description and status as fields
        testing.assertEqual($e.kind, "oauth");
        testing.assertEqual($e.errorCode, "invalid_grant");
        testing.assertEqual($e.description, "bad token");
        testing.assertEqual($e.status, 400);
    }
    testing.assertTrue($threw);
}

# Failures that are not a provider's OAuth error are OAuthErrors too, with no
# error code: a non-JSON reply and a non-200 without an error keep the status;
# a local check has none.
func testOtherFailuresHaveNoErrorCode() {
    def cases as map of string to int init {
        "<html>bad gateway</html>": 502,
        '{"access_token":"x","token_type":"Bearer"}': 500
    };
    for (def body in maps.keys($cases)) {
        try {
            parseTokenBody($body, $cases[$body], 1000);
            throw Error{kind: "missed", message: $body};
        } catch (e) {
            testing.assertEqual($e.kind, "oauth");
            testing.assertEqual($e.errorCode, "");
            testing.assertEqual($e.status, $cases[$body]);
        }
    }
    try {
        fail("a local check");
    } catch (e) {
        testing.assertEqual($e.errorCode, "");
        testing.assertEqual($e.description, "");
        testing.assertEqual($e.status, 0);
        testing.assertEqual($e.message, "a local check");
    }
}

# A refused authorization carries the provider's code and description.
func testARefusedAuthorizationCarriesTheCode() {
    def req as AuthRequest init AuthRequest{
        url: "",
        state: "st4te",
        verifier: "v",
        redirectUri: "http://127.0.0.1:1/cb"
    };
    try {
        codeFromRedirect(
            $req,
            "http://127.0.0.1:1/cb?state=st4te&error=access_denied&error_description=User+said+no");
        throw Error{kind: "missed", message: "a refused authorization"};
    } catch (e) {
        testing.assertEqual($e.kind, "oauth");
        testing.assertEqual($e.errorCode, "access_denied");
        testing.assertEqual($e.description, "User said no");
        testing.assertEqual($e.status, 0);
    }
}

func testPollOutcome() {
    def ok as DevicePoll init pollOutcome(
        '{"access_token":"x","token_type":"Bearer","expires_in":60}',
        200,
        1000);
    testing.assertEqual($ok.state, "ok");
    testing.assertEqual($ok.token.accessToken, "x");
    testing.assertEqual($ok.token.expiresAt, 1060);
    testing.assertEqual(pollOutcome('{"error":"authorization_pending"}', 400, 0).state, "pending");
    testing.assertEqual(pollOutcome('{"error":"slow_down"}', 400, 0).state, "slow_down");
    def denied as DevicePoll init pollOutcome(
        '{"error":"access_denied","error_description":"no"}',
        400,
        0);
    testing.assertEqual(
        [
            $denied.state,
            $denied.errorCode,
            $denied.description,
            convert.toString($denied.status)
        ],
        ["failed", "access_denied", "no", "400"]);
    # GitHub answers an already-used device code with an HTML 500 page
    def page as DevicePoll init pollOutcome("<html>oops</html>", 500, 0);
    testing.assertEqual(
        [
            $page.state,
            $page.errorCode,
            $page.description,
            convert.toString($page.status)
        ],
        ["failed", "", "the reply is not JSON", "500"]);
    testing.assertEqual(pollOutcome("<html></html>", 200, 0).state, "failed");
    testing.assertEqual(pollOutcome('{"x":1}', 502, 0).description, "the reply has no error code");
    testing.assertEqual(
        pollFailure(pollOutcome("garbage", 200, 0)),
        "the reply is not JSON (HTTP 200)");
    testing.assertEqual(pollFailure($denied), "access_denied: no");
    for (def bad in [
        '{"error":{"x":1}}',
        '{"error":""}',
        '{"error":"a\nb"}',
        '{"error":"x","error_description":5}',
        '{"access_token":"x"}'
    ]) {
        def msg as string init "";
        try {
            pollOutcome($bad, 200, 0);
        } catch (e) {
            $msg = $e.kind;
        }
        testing.assertEqual($msg, "oauth");
    }
}

func testTokenExpired() {
    testing.assertFalse(tokenExpired(0, 1000)); # unknown expiry -> not expired
    testing.assertFalse(tokenExpired(2000, 1000)); # 1030 < 2000
    testing.assertTrue(tokenExpired(1020, 1000)); # 1030 >= 1020 (within 30s skew)
    testing.assertTrue(tokenExpired(1000, 1000)); # already past
}

# ---- JWT bearer grant (RFC 7523) ----

func testAssertionClaims() {
    def extra as json.Value init json.set(json.map(), "/scope", "a b");
    def c as json.Value init assertionClaims(
        "svc@example.com",
        "",
        "https://idp/token",
        300,
        $extra,
        1000);
    testing.assertEqual(json.asString($c, "/iss"), "svc@example.com");
    testing.assertFalse(json.has($c, "/sub")); # empty subject is left out
    testing.assertEqual(json.asString($c, "/aud"), "https://idp/token");
    testing.assertEqual(json.asInt($c, "/iat"), 1000);
    testing.assertEqual(json.asInt($c, "/exp"), 1300);
    testing.assertEqual(json.asString($c, "/scope"), "a b");
    def withSub as json.Value init assertionClaims(
        "i",
        "user@example.com",
        "a",
        60,
        json.map(),
        1000);
    testing.assertEqual(json.asString($withSub, "/sub"), "user@example.com");
}

func reservedExtraClaim() {
    def extra as json.Value init json.set(json.map(), "/exp", 9);
    assertionClaims("i", "", "a", 60, $extra, 1000);
}

func emptyIssuer() {
    assertionClaims("", "", "a", 60, json.map(), 1000);
}

func zeroLifetime() {
    assertionClaims("i", "", "a", 0, json.map(), 1000);
}

func listExtra() {
    assertionClaims("i", "", "a", 60, json.list(), 1000);
}

func testAssertionClaimsRejects() {
    testing.assertThrows("reservedExtraClaim", "oauth");
    testing.assertThrows("emptyIssuer", "oauth");
    testing.assertThrows("zeroLifetime", "oauth");
    testing.assertThrows("listExtra", "oauth");
}

func testJwtAssertionSigns() {
    def key as bytes init encoding.encode("utf-8", "an-assertion-secret-of-32-bytes!");
    def tok as string init jwtAssertion(
        "HS256",
        "i",
        "s",
        "https://idp/token",
        300,
        json.map(),
        $key,
        "k1");
    testing.assertEqual(json.asString(jwt.header($tok), "/kid"), "k1");
    def c as json.Value init jwt.verify("HS256", $tok, $key);
    testing.assertEqual(json.asString($c, "/sub"), "s");
    testing.assertEqual(json.asInt($c, "/exp") - json.asInt($c, "/iat"), 300);
}

func testJwtBearerParams() {
    def bare as Config init Config{
        tokenUrl: "t",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "",
        clientSecret: "",
        scope: "",
        tlsOptions: noTls()
    };
    def p as map of string to string init jwtBearerParams($bare, "A.B.C");
    testing.assertEqual($p["grant_type"], "urn:ietf:params:oauth:grant-type:jwt-bearer");
    testing.assertEqual($p["assertion"], "A.B.C");
    testing.assertEqual(len($p), 2); # no empty scope / client fields
    def full as Config init Config{
        tokenUrl: "t",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "id",
        clientSecret: "sec",
        scope: "x",
        tlsOptions: noTls()
    };
    def q as map of string to string init jwtBearerParams($full, "A.B.C");
    testing.assertEqual($q["scope"], "x");
    testing.assertEqual($q["client_id"], "id");
    testing.assertEqual($q["client_secret"], "sec");
}

# ---- token store permissions (0600) ----

func testSaveTightensPermissions() {
    def dir as string init fs.makeTempDir();
    # A fresh path: save creates it, makes it owner-only 0600 (384) and only
    # then writes the token.
    def path as string init $dir + "/token.json";
    def t as Token init Token{
        accessToken: "secret-access",
        tokenType: "Bearer",
        refreshToken: "r",
        scope: "",
        expiresAt: 0,
        idToken: "eyJ.id.tok",
        extra: {"instance_url": "https://eu1.example.com", "a/b~c": "1"}
    };
    save($path, $t);
    def st as fs.Stat init fs.stat($path);
    testing.assertEqual($st.mode, 384);
    # Round-trips.
    def back as Token init load($path);
    testing.assertEqual($back.accessToken, "secret-access");
    testing.assertEqual($back.idToken, "eyJ.id.tok");
    testing.assertEqual($back.extra, {"instance_url": "https://eu1.example.com", "a/b~c": "1"});
    fs.removeAll($dir);
}

# ---- token fields beyond the standard five ----

func testTokenKeepsIdTokenAndExtraFields() {
    def node as json.Value init json.decode('{"access_token":"a","token_type":"Bearer",' +
        '"id_token":"h.p.s",' +
        '"instance_url":"https://eu1.my.salesforce.com","ext_expires_in":7200,' +
        '"signed":true,"ratio":1.5,"nested":{"x":1},"list":[1],"none":null,"a/b~c":"k"}');
    def t as Token init tokenFromNode($node, 1000, 200);
    testing.assertEqual($t.idToken, "h.p.s");
    testing.assertEqual(
        $t.extra,
        {
            "instance_url": "https://eu1.my.salesforce.com",
            "ext_expires_in": "7200",
            "signed": "true",
            "ratio": "1.5",
            "a/b~c": "k"
        });
    def plain as Token init tokenFromNode(
        json.decode('{"access_token":"a","token_type":"bearer"}'),
        1000,
        200);
    testing.assertEqual($plain.idToken, "");
    testing.assertEqual(len($plain.extra), 0);
}

func testLoadReadsATokenFileFromBefore026() {
    def dir as string init fs.makeTempDir();
    def path as string init $dir + "/old.json";
    fs.writeNew(
        $path,
        '{"accessToken":"a","tokenType":"Bearer","refreshToken":"r","scope":"","expiresAt":5}');
    fs.chmod($path, 384);
    def t as Token init load($path);
    fs.removeAll($dir);
    testing.assertEqual($t.refreshToken, "r");
    testing.assertEqual($t.idToken, "");
    testing.assertEqual(len($t.extra), 0);
}

func testLoadPassesTheReadCapThrough() {
    # A sparse file past fs's whole-file read cap: fs throws kind "limit" on
    # its stat size, which load must not rewrap as "oauth".
    def dir as string init fs.makeTempDir();
    def path as string init $dir + "/big.json";
    def r as os.Result init os.run(["truncate", "-s", "300M", $path]);
    testing.assertEqual($r.exitCode, 0);
    fs.chmod($path, 384);
    def kind as string init "";
    try {
        load($path);
    } catch (e) {
        $kind = $e.kind;
    }
    # A missing file is still the module's own kind.
    def missing as string init "";
    try {
        load($dir + "/missing.json");
    } catch (e) {
        $missing = $e.kind;
    }
    fs.removeAll($dir);
    testing.assertEqual($kind, "limit");
    testing.assertEqual($missing, "oauth");
}

# ---- discovery ----

func testMetadataUrls() {
    testing.assertEqual(
        metadataUrls("https://accounts.google.com"),
        [
            "https://accounts.google.com/.well-known/openid-configuration",
            "https://accounts.google.com/.well-known/oauth-authorization-server"
        ]);
    testing.assertEqual(
        metadataUrls("https://id.example.com/realms/main/"),
        [
            "https://id.example.com/realms/main/.well-known/openid-configuration",
            "https://id.example.com/.well-known/oauth-authorization-server/realms/main"
        ]);
}

func testEndpointOk() {
    for (def ok in [
        "https://a.example/token",
        "http://127.0.0.1:8080/t",
        "http://localhost/t",
        "http://[::1]:9/t",
        "HTTPS://A/t"
    ]) {
        testing.assertTrue(endpointOk($ok));
    }
    for (def bad in [
        "http://a.example/token",
        "http://127.0.0.1.evil.example/",
        "https://",
        "ftp://a/t",
        "https://a b/t",
        "/token",
        ""
    ]) {
        testing.assertFalse(endpointOk($bad));
    }
}

# ---- client assertions ----

func testClientAssertion() {
    def key as bytes init encoding.encode("utf-8", "a-shared-secret-of-enough-length!");
    def a as string init clientAssertion("HS256", "app-1", "https://idp.example/token", $key, "k1");
    def c as json.Value init jwt.verify("HS256", $a, $key);
    testing.assertEqual(json.asString($c, "/iss"), "app-1");
    testing.assertEqual(json.asString($c, "/sub"), "app-1");
    testing.assertEqual(json.asString($c, "/aud"), "https://idp.example/token");
    testing.assertEqual(json.asInt($c, "/exp") - json.asInt($c, "/iat"), 300);
    testing.assertEqual(len(json.asString($c, "/jti")), 22);
    def b as string init clientAssertion("HS256", "app-1", "https://idp.example/token", $key, "k1");
    testing.assertFalse(json.asString(jwt.decode($b), "/jti") == json.asString($c, "/jti"));
    def cfg as Config init Config{
        tokenUrl: "t",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "app-1",
        clientSecret: "never-sent",
        scope: "",
        tlsOptions: noTls()
    };
    def p as map of string to string init clientAssertionParams($cfg, "A.B.C");
    testing.assertEqual(
        $p,
        {
            "grant_type": "client_credentials",
            "client_id": "app-1",
            "client_assertion_type": "urn:ietf:params:oauth:client-assertion-type:jwt-bearer",
            "client_assertion": "A.B.C"
        });
}

# ---- authorization code + PKCE ----

func testPkceChallenge() {
    # computed independently: base64url(sha256(verifier)), unpadded
    testing.assertEqual(
        challengeOf("dBjftJeZ4CVP-mJ92K9XyLHtyD3fhAgnzlYkKyqBVfE"),
        "3UENYDN5lPY1bNfkjUWF19xYY9RvyOLzg0sR0Sft7k4");
}

func testAuthorizeBuildsTheUrl() {
    def cfg as Config init Config{
        tokenUrl: "https://idp.example/token",
        deviceUrl: "",
        authorizeUrl: "https://idp.example/authorize?tenant=x",
        clientId: "app 1",
        clientSecret: "",
        scope: "openid email",
        tlsOptions: noTls()
    };
    def r as AuthRequest init authorize($cfg, "http://127.0.0.1:8765/callback");
    testing.assertEqual(len($r.state), 22);
    testing.assertEqual(len($r.verifier), 43);
    testing.assertEqual(
        $r.url,
        "https://idp.example/authorize?tenant=x&response_type=code&client_id=app+1" +
            "&redirect_uri=http%3A%2F%2F127.0.0.1%3A8765%2Fcallback&scope=openid+email" +
            "&state=" + $r.state + "&code_challenge=" + challengeOf($r.verifier) +
            "&code_challenge_method=S256");
    def again as AuthRequest init authorize($cfg, "http://127.0.0.1:8765/callback");
    testing.assertFalse($again.state == $r.state);
    testing.assertFalse($again.verifier == $r.verifier);
    for (def bad in ["", "http://127.0.0.1/cb#x", "http://a b/"]) {
        def msg as string init "";
        try {
            authorize($cfg, $bad);
        } catch (e) {
            $msg = $e.message;
        }
        testing.assertContains($msg, "authorize: the redirect URI must be");
    }
    $cfg.authorizeUrl = "";
    def msg2 as string init "";
    try {
        authorize($cfg, "http://127.0.0.1/cb");
    } catch (e) {
        $msg2 = $e.kind + ": " + $e.message;
    }
    testing.assertEqual($msg2, "oauth: authorize: the config has no authorizeUrl");
}

func testCodeFromRedirect() {
    def req as AuthRequest init AuthRequest{
        url: "",
        state: "st4te",
        verifier: "v",
        redirectUri: "http://127.0.0.1:1/cb"
    };
    testing.assertEqual(
        codeFromRedirect($req, "http://127.0.0.1:1/cb?code=c%2B1&state=st4te"),
        "c+1");
    testing.assertEqual(codeFromRedirect($req, "state=st4te&code=abc#frag"), "abc");
    def cases as map of string to string init {
        "http://127.0.0.1:1/cb?code=abc&state=other": "the redirect's state does not match",
        "http://127.0.0.1:1/cb?code=abc&state=st4": "the redirect's state does not match",
        "http://127.0.0.1:1/cb?code=abc&state=": "the redirect's state does not match",
        "http://127.0.0.1:1/cb?code=abc": "the redirect's state does not match",
        "http://127.0.0.1:1/cb?state=st4te&error=access_denied" +
            "&error_description=User+said+no": "authorization refused: access_denied: User said no",
        "http://127.0.0.1:1/cb?state=st4te": "the redirect carries no code",
        "http://127.0.0.1:1/cb?state=st4te&code=%zz": "the redirect's query is malformed"
    };
    for (def url in maps.keys($cases)) {
        def msg as string init "";
        try {
            codeFromRedirect($req, $url);
        } catch (e) {
            $msg = $e.kind + ": " + $e.message;
        }
        testing.assertContains($msg, "oauth: ");
        testing.assertContains($msg, $cases[$url]);
    }
    def cfg as Config init Config{
        tokenUrl: "t",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "id",
        clientSecret: "",
        scope: "",
        tlsOptions: noTls()
    };
    def verifier as string init strings.replicate("v", 43);
    testing.assertEqual(
        codeParams($cfg, "abc", $verifier, $req.redirectUri),
        {
            "grant_type": "authorization_code",
            "code": "abc",
            "redirect_uri": "http://127.0.0.1:1/cb",
            "client_id": "id",
            "code_verifier": $verifier
        });
    def refusals as list of list of string init [
        ["", $verifier, "http://127.0.0.1:1/cb", "the code is empty"],
        ["abc", "v", "http://127.0.0.1:1/cb", "the code verifier must be 43 to 128"],
        ["abc", strings.replicate("v", 129), "http://127.0.0.1:1/cb", "the code verifier must be"],
        [
            "abc",
            strings.replicate("v", 42) + "+",
            "http://127.0.0.1:1/cb",
            "the code verifier must be"
        ],
        ["abc", $verifier, "http://evil.example/cb", "the redirect URI is not usable"]
    ];
    for (def r in $refusals) {
        def msg as string init "";
        try {
            codeParams($cfg, $r[0], $r[1], $r[2]);
        } catch (e) {
            $msg = $e.kind + ": " + $e.message;
        }
        testing.assertContains($msg, "oauth: exchangeCode: " + $r[3]);
    }
}

# ---- strictness: malformed replies are oauth errors ----

# tokenError is the error `parseTokenBody` throws for a reply, as
# "kind: message"; "" if it accepts it.
func tokenError(body as string, status as int) {
    try {
        parseTokenBody($body, $status, 1000);
    } catch (e) {
        return $e.kind + ": " + $e.message;
    }
    return "";
}

func testMalformedTokenRepliesAreOauthErrors() {
    def cases as list of list of string init [
        ['{"token_type":"Bearer"}', "the token response has no access_token"],
        [
            '{"access_token":12345,"token_type":"Bearer"}',
            "the token response's access_token is not a string"
        ],
        ['{"access_token":"","token_type":"Bearer"}', "the token response's access_token is empty"],
        ['{"access_token":"A"}', "the token response has no token_type"],
        ['{"access_token":"A","token_type":""}', "the token response's token_type is empty"],
        [
            '{"access_token":"A","token_type":"Bearer","expires_in":315360001}',
            "expires_in must be a whole number"
        ],
        [
            '{"access_token":"A","token_type":"Bearer","expires_in":9223372036854775807}',
            "expires_in must be a whole number"
        ],
        [
            '{"access_token":"A","token_type":"Bearer","expires_in":"3599"}',
            "expires_in must be a whole number of seconds from 1 to 315360000, got \"3599\""
        ],
        [
            '{"access_token":"A","token_type":"Bearer","expires_in":3599.5}',
            "expires_in must be a whole number"
        ],
        [
            '{"access_token":"A","token_type":"Bearer","expires_in":0}',
            "expires_in must be a whole number"
        ],
        [
            '{"access_token":"A","token_type":"Bearer","expires_in":-5}',
            "expires_in must be a whole number"
        ],
        [
            '{"access_token":"A","token_type":"Bearer","scope":null}',
            "the token response's scope is not a string"
        ],
        [
            '{"access_token":"A","token_type":"Bearer","refresh_token":7}',
            "refresh_token is not a string"
        ],
        ['{"access_token":"A","token_type":"Bearer","id_token":{}}', "id_token is not a string"],
        ['[1,2]', "the token response is not a JSON object"],
        ['{"error":{"code":400}}', "malformed error response: error is not a string"],
        [
            '{"error":"x","error_description":5}',
            "malformed error response: error_description is not a string"
        ]
    ];
    for (def c in $cases) {
        def got as string init tokenError($c[0], 200);
        testing.assertContains($got, "oauth: ");
        testing.assertContains($got, $c[1]);
    }
    testing.assertEqual(
        tokenError("<html>bad gateway</html>", 502),
        "oauth: non-JSON response from the token endpoint (HTTP 502)");
    testing.assertEqual(
        tokenError('{"message":"down"}', 503),
        "oauth: the token endpoint answered HTTP 503");
    testing.assertEqual(
        tokenError('{"error":"x\u001b[31mred","error_description":"a\nb"}', 400),
        "oauth: x?[31mred: a?b");
}

func testDeviceRepliesAreChecked() {
    def ok as DeviceAuth init deviceFromNode(
        json.decode('{"device_code":"d","user_code":"WDJB-MJHT",' +
            '"verification_url":"https://g.co/device"}'),
        1000,
        200);
    testing.assertEqual($ok.verificationUri, "https://g.co/device");
    testing.assertEqual($ok.userCode, "WDJB-MJHT");
    testing.assertEqual($ok.intervalSec, 5);
    testing.assertEqual($ok.expiresAt, 1900);
    for (def bad in [
        '{"user_code":"u","verification_uri":"https://x"}',
        '{"device_code":"d","user_code":"u"}',
        '{"device_code":"d","user_code":"u","verification_uri":"https://x","interval":0}',
        '{"device_code":"d","user_code":5,"verification_uri":"https://x"}',
        '{"device_code":"","user_code":"u","verification_uri":"https://x"}',
        '{"device_code":"d","user_code":"U\u001b","verification_uri":"https://x"}',
        '{"device_code":"d","user_code":"' + strings.replicate("A", 65) +
            '","verification_uri":"https://x"}',
        '{"device_code":"d","user_code":"u","verification_uri":"javascript:alert(1)"}',
        '{"device_code":"d","user_code":"u","verification_uri":"http://evil.example/d"}',
        '{"device_code":"d","user_code":"u","verification_uri":"https://x","interval":601}',
        '{"device_code":"d","user_code":"u","verification_uri":"https://x","expires_in":86401}',
        '{"device_code":"d","user_code":"u","verification_uri":"https://x",' +
            '"expires_in":9223372036854775807}'
    ]) {
        def msg as string init "";
        try {
            deviceFromNode(json.decode($bad), 1000, 200);
        } catch (e) {
            $msg = $e.kind;
            def oe as OAuthError init $e;
            testing.assertEqual($oe.status, 200);
        }
        testing.assertEqual($msg, "oauth");
    }
}

func testRefreshSendsNoEmptySecret() {
    def pub as Config init Config{
        tokenUrl: "t",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "id",
        clientSecret: "",
        scope: "",
        tlsOptions: noTls()
    };
    testing.assertEqual(
        refreshParams($pub, "r"),
        {"grant_type": "refresh_token", "refresh_token": "r", "client_id": "id"});
    $pub.clientSecret = "s";
    testing.assertEqual(refreshParams($pub, "r")["client_secret"], "s");
}

func testExtraClaimNamesWithSlashes() {
    def extra as json.Value init json.set(json.map(), "/https:~1~1example.com~1claims", "v");
    $extra = json.set($extra, "/a~0b", "w");
    def c as json.Value init assertionClaims("iss", "", "aud", 60, $extra, 1000);
    testing.assertEqual(json.asString($c, "/https:~1~1example.com~1claims"), "v");
    testing.assertEqual(json.asString($c, "/a~0b"), "w");
}

# ---- URLs ----

func testEndpointsRefuseALoginPart() {
    for (def bad in [
        "http://localhost:1@127.0.0.2:4/token",
        "http://[::1]@evil.example/t",
        "http://127.0.0.1:80@evil.example/t",
        "https://@",
        "https://?",
        "https://#",
        "https:///token",
        "https://a.example/t#f",
        "https://u@a.example/t",
        "https://a.example:x/t"
    ]) {
        testing.assertFalse(endpointOk($bad));
    }
}

func testRedirectUris() {
    for (def ok in [
        "http://127.0.0.1:8765/cb",
        "http://[::1]:1/",
        "https://app.example/cb",
        "com.example.app:/callback",
        "com.example.app:/cb?x=1"
    ]) {
        testing.assertTrue(redirectOk($ok));
    }
    for (def bad in [
        "cb",
        "/cb",
        "http://evil.example/cb",
        "http://localhost@evil.example/",
        "myapp:/cb",
        "https://a.example/cb#x",
        "javascript:alert(1)",
        "http://127.0.0.1:1/caf%C3%A9",
        "http://127.0.0.1:1/x%2Fy",
        ""
    ]) {
        testing.assertFalse(redirectOk($bad));
    }
}

func testAuthorizeRefusesAnUnsafeAuthorizeUrl() {
    def cfg as Config init Config{
        tokenUrl: "https://idp.example/token",
        deviceUrl: "",
        authorizeUrl: "http://evil.example/a",
        clientId: "c",
        clientSecret: "",
        scope: "",
        tlsOptions: noTls()
    };
    def msg as string init "";
    try {
        authorize($cfg, "http://127.0.0.1:1/cb");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertEqual(
        $msg,
        "authorize: the authorizeUrl must be https, got http://evil.example/a");
}

func testAuthorizeParamsAddsParameters() {
    def cfg as Config init Config{
        tokenUrl: "https://idp.example/token",
        deviceUrl: "",
        authorizeUrl: "https://idp.example/authorize",
        clientId: "c",
        clientSecret: "",
        scope: "",
        tlsOptions: noTls()
    };
    def r as AuthRequest init authorizeParams(
        $cfg,
        "http://127.0.0.1:1/cb",
        {"access_type": "offline", "prompt": "consent"});
    testing.assertTrue(strings.endsWith(
        $r.url,
        "&code_challenge_method=S256&access_type=offline&prompt=consent"));
    for (def k in ["state", "redirect_uri", "code_challenge", "scope"]) {
        def msg as string init "";
        try {
            authorizeParams($cfg, "http://127.0.0.1:1/cb", {$k: "x"});
        } catch (e) {
            $msg = $e.message;
        }
        testing.assertEqual($msg, "authorize: an extra parameter may not set " + $k);
    }
}

# exchangeCodeRaw checks its parts before any request.
func testExchangeCodeRawChecksParts() {
    testing.assertThrows("exchangeEmptyCode", "oauth");
}
func rawConfig() {
    return Config{
        tokenUrl: "https://idp.example/token",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "c",
        clientSecret: "",
        scope: "",
        tlsOptions: noTls()
    };
}
func exchangeEmptyCode() {
    exchangeCodeRaw(rawConfig(), "", strings.replicate("v", 43), "http://127.0.0.1:1/cb");
}

# authorizeWith and exchangeCodeWith were removed in 0.30.0: calling one is an error.
func testRemovedFunctions() {
    for (def name in ["authorizeWith", "exchangeCodeWith"]) {
        def msg as string init "defined";
        try {
            testing.assertThrowsArgs($name, [], "oauth");
        } catch (e) {
            $msg = $e.message;
        }
        testing.assertContains($msg, "function \"{$name}\" is not defined");
    }
}

func testRedirectsAreCheckedStrictly() {
    def req as AuthRequest init AuthRequest{
        url: "",
        state: "S",
        verifier: "v",
        redirectUri: "http://127.0.0.1:8765/cb"
    };
    testing.assertEqual(codeFromRedirect($req, "HTTP://127.0.0.1:8765/cb?state=S&code=c"), "c");
    def cases as map of string to string init {
        "?code=one&state=S&code=two": "the redirect repeats code",
        "?state=S&state=S&code=x": "the redirect repeats state",
        "https://evil.example/cb?state=S&code=c": "the redirect goes to " +
            "https://evil.example/cb, not",
        "http://127.0.0.1:8765/other?state=S&code=c": "not to the redirect URI",
        "http://127.0.0.1:9999/cb?state=S&code=c": "not to the redirect URI",
        "?state=S&error=e%1Bx": "authorization refused: e?x"
    };
    for (def url in maps.keys($cases)) {
        def msg as string init "";
        try {
            codeFromRedirect($req, $url);
        } catch (e) {
            $msg = $e.kind + ": " + $e.message;
        }
        testing.assertContains($msg, "oauth: ");
        testing.assertContains($msg, $cases[$url]);
    }
}

func testLoadRefusesAMalformedFile() {
    def dir as string init fs.makeTempDir();
    def path as string init $dir + "/bad.json";
    fs.writeNew($path, '{"accessToken":5}');
    fs.chmod($path, 384);
    def msg as string init "";
    try {
        load($path);
    } catch (e) {
        $msg = $e.kind + ": " + $e.message;
    }
    fs.removeAll($dir);
    testing.assertEqual($msg, "oauth: saved token file is malformed: " + $path);
}

func testClientCredentialsSendNoEmptyFields() {
    def c as Config init Config{
        tokenUrl: "https://idp.example/token",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "id",
        clientSecret: "",
        scope: "",
        tlsOptions: noTls()
    };
    testing.assertEqual(clientParams($c), {"grant_type": "client_credentials", "client_id": "id"});
    $c.clientSecret = "s";
    $c.scope = "a b";
    testing.assertEqual(clientParams($c)["client_secret"], "s");
    testing.assertEqual(clientParams($c)["scope"], "a b");
}

func testGrantsRefuseAPlainHttpEndpoint() {
    for (def url in ["http://idp.example/token", "t", "https://user@idp.example/token"]) {
        def c as Config init Config{
            tokenUrl: $url,
            deviceUrl: $url,
            authorizeUrl: "",
            clientId: "id",
            clientSecret: "TOPSECRET",
            scope: "",
            tlsOptions: noTls()
        };
        def msg as string init "";
        try {
            clientCredentials($c);
        } catch (e) {
            $msg = $e.kind + ": " + $e.message;
        }
        testing.assertContains($msg, "oauth: the endpoint must be an https URL");
        $msg = "";
        try {
            deviceStart($c);
        } catch (e) {
            $msg = $e.kind + ": " + $e.message;
        }
        testing.assertContains($msg, "oauth: the endpoint must be an https URL");
    }
}

func testDeviceWaitRefusesABadInterval() {
    def c as Config init Config{
        tokenUrl: "https://idp.example/token",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "id",
        clientSecret: "",
        scope: "",
        tlsOptions: noTls()
    };
    for (def n in [0, -1, 601, 9223372036854775807]) {
        def d as DeviceAuth init DeviceAuth{
            deviceCode: "d",
            userCode: "u",
            verificationUri: "https://x",
            intervalSec: $n,
            expiresAt: 0
        };
        def msg as string init "";
        try {
            deviceWait($c, $d);
        } catch (e) {
            $msg = $e.kind + ": " + $e.message;
        }
        testing.assertContains($msg, "oauth: deviceWait: the interval must be from 1 to 600 s");
    }
}

func testSaveReplacesALinkWithoutFollowingIt() {
    def dir as string init fs.makeTempDir();
    defer fs.removeAll($dir);
    def target as string init $dir + "/target";
    fs.writeString($target, "keep");
    fs.symlink($target, $dir + "/token.json");
    def tok as Token init Token{
        accessToken: "A",
        tokenType: "Bearer",
        refreshToken: "",
        scope: "",
        expiresAt: 0,
        idToken: "",
        extra: {}
    };
    save($dir + "/token.json", $tok);
    testing.assertEqual(fs.readString($target), "keep");
    testing.assertEqual(load($dir + "/token.json").accessToken, "A");
    testing.assertEqual(fs.stat($dir + "/token.json").mode & 0o777, 0o600);
    testing.assertEqual(fs.list($dir), ["target", "token.json"]);
}

func testDeviceWaitRefusesAHandleWithoutExpiry() {
    def c as Config init Config{
        tokenUrl: "https://idp.example/token",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "id",
        clientSecret: "",
        scope: "",
        tlsOptions: noTls()
    };
    for (def at in [0, -5]) {
        def d as DeviceAuth init DeviceAuth{
            deviceCode: "d",
            userCode: "u",
            verificationUri: "https://x",
            intervalSec: 5,
            expiresAt: $at
        };
        def msg as string init "";
        try {
            deviceWait($c, $d);
        } catch (e) {
            $msg = $e.kind + ": " + $e.message;
        }
        testing.assertContains($msg, "oauth: deviceWait: the handle has no expiry");
    }
}

func testLoadRefusesAMissingFileAndAnUnusableToken() {
    def dir as string init fs.makeTempDir();
    defer fs.removeAll($dir);
    def msg as string init "";
    try {
        load($dir + "/missing.json");
    } catch (e) {
        $msg = $e.kind + ": " + $e.message;
    }
    testing.assertContains(
        $msg,
        "oauth: cannot read the saved token file " + $dir + "/missing.json");
    for (def bad in [
        '{"accessToken":"","tokenType":"Bearer","refreshToken":"","scope":"","expiresAt":0}',
        '{"accessToken":"a","tokenType":"","refreshToken":"","scope":"","expiresAt":0}',
        '{"accessToken":"a","tokenType":"Bearer","refreshToken":"","scope":"","expiresAt":-5}'
    ]) {
        fs.writeString($dir + "/t.json", $bad);
        fs.chmod($dir + "/t.json", 384);
        $msg = "";
        try {
            load($dir + "/t.json");
        } catch (e) {
            $msg = $e.kind + ": " + $e.message;
        }
        testing.assertContains($msg, "oauth: saved token file is malformed");
    }
}

func testAwaitCodeRefusesAnEscapedPath() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($srv);
    def req as AuthRequest init AuthRequest{
        url: "",
        state: "s",
        verifier: "",
        redirectUri: "http://" + httpd.address($srv) + "/caf%C3%A9"
    };
    def msg as string init "";
    try {
        awaitCode($req, $srv);
    } catch (e) {
        $msg = $e.kind + ": " + $e.message;
    }
    testing.assertContains(
        $msg,
        "oauth: awaitCode: the redirect URI's path may not hold a %-escape");
}

# noTls is the zero net.TLSOptions: verify against the system's roots.
func noTls() {
    def t as net.TLSOptions;
    return $t;
}

# A private CA and a certificate it signed for 127.0.0.1 (EC P-256, valid
# until 2126), for the TLS tests: made with openssl apart from the module.
def const TEST_CA as string init '-----BEGIN CERTIFICATE-----
MIIBeDCCAR6gAwIBAgIUOCAXCd5fXKjpkQhIBbaIeP01AgAwCgYIKoZIzj0EAwIw
ITEfMB0GA1UEAwwWamVubmlmZXIgb2F1dGggdGVzdCBDQTAgFw0yNjExMTMxOTQ5
NTJaGA8yMTI2MTAyMDE5NDk1MlowITEfMB0GA1UEAwwWamVubmlmZXIgb2F1dGgg
dGVzdCBDQTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABGQvmpaLOv9CGLE1Ilek
2V5XnOFNMwiBgZI09oYoS+WYlGtAB1dEOpxWwcnUEiF86AtiZ/uF8D0WFgezR57O
TEajMjAwMB0GA1UdDgQWBBR/0y8Q0tMNGRpKU7WXlKjv/XFX9TAPBgNVHRMBAf8E
BTADAQH/MAoGCCqGSM49BAMCA0gAMEUCID8BnkmGr+XWubXAa/9qbCa2X5QPYc25
EIDw/zQbMRODAiEAoDASeYeer2KQ+nQSgVDz3TBQryeY/UFDlTBxWexrO3M=
-----END CERTIFICATE-----
';
def const TEST_LEAF as string init '-----BEGIN CERTIFICATE-----
MIIBbDCCARKgAwIBAgIUQgPoiSZcpEV2h/SJCowHnZ0UC90wCgYIKoZIzj0EAwIw
ITEfMB0GA1UEAwwWamVubmlmZXIgb2F1dGggdGVzdCBDQTAgFw0yNjExMTMxOTQ5
NTJaGA8yMTI2MTAyMDE5NDk1MlowFDESMBAGA1UEAwwJMTI3LjAuMC4xMFkwEwYH
KoZIzj0CAQYIKoZIzj0DAQcDQgAE7SaWL/z/vlLLCG2AVE1IiinsofwT3tS0DgMv
jIBNpZ5PDjwKfykNKHkZKfKush1JwRQejYx55AFOBQ78uAbubqMzMDEwDwYDVR0R
BAgwBocEfwAAATAJBgNVHRMEAjAAMBMGA1UdJQQMMAoGCCsGAQUFBwMBMAoGCCqG
SM49BAMCA0gAMEUCIQD4nl9MEMwGys5vlzHn+7fRDJJ83emraZCEvU8Th/4KRwIg
MQNHaof4BWJUNUrb2IK41cgpDmUkoOZc81C88SXnpvs=
-----END CERTIFICATE-----
';
def const TEST_LEAF_KEY as string init '-----BEGIN PRIVATE KEY-----
MIGHAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBG0wawIBAQQghGp3k75AJPnKjPGA
HjIKGY1NAoZnrQpZgvnv8XQalZahRANCAATtJpYv/P++UssIbYBUTUiKKeyh/BPe
1LQOAy+MgE2lnk8OPAp/KQ0oeRkp8q6yHUnBFB6NjHnkAU4FDvy4Bu5u
-----END PRIVATE KEY-----
';

# serveTls answers `count` requests on a TLS server: the OpenID metadata for
# its own address, and a token for anything else.
func serveTls(srv as httpd.Server, count as int) {
    def issuer as string init "https://" + httpd.address($srv);
    for (def i in 0..$count) {
        def req as httpd.Request init httpd.accept($srv);
        if (httpd.path($req) == "/.well-known/openid-configuration") {
            httpd.respond(
                $req,
                200,
                json.encode(json.map({"issuer": $issuer, "token_endpoint": $issuer + "/token"})));
        } else {
            httpd.respond($req, 200, '{"access_token":"tok","token_type":"Bearer"}');
        }
    }
    return null;
}

func testTlsOptionsReachTheTokenEndpoint() {
    def srv as httpd.Server init httpd.listen(
        "127.0.0.1:0",
        httpd.Options{
            certPem: encoding.encode("utf-8", TEST_LEAF),
            keyPem: encoding.encode("utf-8", TEST_LEAF_KEY)
        });
    defer httpd.shutdown($srv);
    def server as task of null init spawn {
        return serveTls($srv, 4);
    };
    def c as Config init Config{
        tokenUrl: "https://" + httpd.address($srv) + "/token",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "id",
        clientSecret: "s",
        scope: "",
        tlsOptions: noTls()
    };
    # the zero value verifies against the system's roots, which lack the CA:
    # a TLS failure, http's net.NetError passed on as it is
    def msg as string init "";
    try {
        clientCredentials($c);
    } catch (e) {
        testing.assertEqual($e.reason, "tls");
        $msg = $e.kind + ": " + $e.message;
    }
    testing.assertContains($msg, "net: ");
    testing.assertContains($msg, "certificate");
    $c.tlsOptions = net.TLSOptions{skipVerify: false, caCert: encoding.encode("utf-8", TEST_CA)};
    testing.assertEqual(clientCredentials($c).accessToken, "tok");
    # discovery fetches with the options and hands them on in the Config
    def found as Config init discover(
        "https://" + httpd.address($srv),
        "id",
        "s",
        "openid",
        $c.tlsOptions);
    testing.assertEqual(len($found.tlsOptions.caCert), len(TEST_CA));
    testing.assertEqual(clientCredentials($found).accessToken, "tok");
    # the deprecated name still fetches with the options
    def old as Config init discoverTls(
        "https://" + httpd.address($srv),
        "id",
        "s",
        "openid",
        $c.tlsOptions);
    testing.assertEqual($old, $found);
    task.wait($server);
}

# A refused connection is http's net.NetError (kind "net"), passed on as it
# is, not an OAuthError.
func testARefusedConnectionIsANetError() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    net.close($listener);
    def tls as net.TLSOptions;
    try {
        fetch("GET", "http://" + $addr + "/token", {}, "", $tls);
        throw Error{kind: "missed", message: "a refused connection"};
    } catch (e) {
        testing.assertEqual($e.kind, "net");
        testing.assertEqual($e.reason, "refused");
    }
}

# A reply past json's nesting cap is kind "limit", not a non-JSON oauth error.
func testADecodingCapIsALimit() {
    def deep as string init strings.replicate("[", 1001);
    try {
        decodeReply($deep, 200, "token endpoint");
        throw Error{kind: "missed", message: "a decoding cap"};
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
    }
    try {
        pollOutcome($deep, 200, 0);
        throw Error{kind: "missed", message: "a decoding cap"};
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
    }
}

# Accept one request and answer it as told: "silent" says nothing until
# `release` says the client gave up, "short" promises more body than it sends,
# "big" sends a body over the cap; then it closes.
func misbehave(l as net.Listener, how as string, release as channel of bool) {
    def conn as net.Conn init net.accept($l);
    net.readBytes($conn, 65536);
    if ($how == "silent") {
        channel.recvTimeout($release, 30000);
    } elseif ($how == "short") {
        net.writeBytes(
            $conn,
            encoding.encode(
                "utf-8",
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n" +
                    "Content-Length: 100\r\n\r\n\{"));
    } else {
        net.writeBytes(
            $conn,
            encoding.encode(
                "utf-8",
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 300\r\n\r\n" +
                    strings.replicate(" ", 300)));
    }
    try {
        net.close($conn);
    } catch (e) {
        return 0;
    }
    return 0;
}

# A breached bound is the generic kind, not an OAuthError: a stalled read
# (idle 300 ms) and a request past its whole deadline (idle 2 s, all 300 ms)
# "timeout", a reply over the cap "limit", a reply cut short "closed".
func testBoundsAreGenericKinds() {
    def zero as Config;
    for (def c in [
        ["silent", "300", "2000", "timeout"],
        ["silent", "2000", "300", "timeout"],
        ["short", "300", "2000", "closed"],
        ["big", "300", "2000", "limit"]
    ]) {
        def l as net.Listener init net.listen("127.0.0.1:0");
        def how as string init $c[0];
        def release as channel of bool init channel.make(1);
        def t as task of int init spawn {
            return misbehave($l, $how, $release);
        };
        def totalMs as int init convert.toInt($c[2]);
        try {
            fetchWithin(
                "GET",
                "http://" + net.address($l) + "/token",
                {},
                "",
                $zero.tlsOptions,
                convert.toInt($c[1]),
                $totalMs,
                200);
            throw Error{kind: "missed", message: $how};
        } catch (e) {
            testing.assertEqual($how + " " + $e.kind, $how + " " + $c[3]);
            if ($totalMs == 300) {
                testing.assertContains($e.message, "did not answer within 300 ms");
            }
        }
        channel.send($release, true);
        task.wait($t);
        net.close($l);
    }
}

# Through fetch's own bounds: a reply cut short is kind "closed", rethrown as
# http threw it, not an OAuthError "the request to X failed".
func testAReplyCutShortIsClosed() {
    def zero as Config;
    def l as net.Listener init net.listen("127.0.0.1:0");
    def release as channel of bool init channel.make(1);
    def t as task of int init spawn {
        return misbehave($l, "short", $release);
    };
    try {
        fetch("GET", "http://" + net.address($l) + "/token", {}, "", $zero.tlsOptions);
        throw Error{kind: "missed", message: "a reply cut short"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
    task.wait($t);
    net.close($l);
}

# looseTempFiles counts the files in dir other than token.json that have a
# group or other permission bit.
func looseTempFiles(dir as string) {
    def loose as int init 0;
    for (def name in fs.list($dir)) {
        if ($name == "token.json") {
            continue;
        }
        try {
            if ((fs.stat($dir + "/" + $name).mode & 0o077) != 0) {
                $loose = $loose + 1;
            }
        } catch (e) { # lint-disable: L103
            # renamed away between the list and the stat
        }
    }
    return $loose;
}

# save's temporary file is owner-only from the moment it exists: a watcher
# that stats every temporary file it sees never finds group or other bits.
# It was created 0644 and only then chmodded to 0600, so another process could
# open it in between.
func testSaveTempFileIsNeverWorldReadable() {
    def dir as string init fs.makeTempDir();
    defer fs.removeAll($dir);
    def tok as Token init Token{
        accessToken: "A",
        tokenType: "Bearer",
        refreshToken: "",
        scope: "",
        expiresAt: 0,
        idToken: "",
        extra: {}
    };
    def stop as channel of bool init channel.make(1);
    def watcher as task of int init spawn {
        def loose as int init 0;
        def running as bool init true;
        while ($running) {
            try {
                $running = not channel.recvTimeout($stop, 0);
            } catch (e) {
                testing.assertEqual($e.kind, "timeout");
            }
            $loose = $loose + looseTempFiles($dir);
        }
        return $loose;
    };
    for (def i in 0..300) {
        save($dir + "/token.json", $tok);
    }
    channel.send($stop, true);
    testing.assertEqual(task.wait($watcher), 0);
}

# --- replies past int64, statuses, dropped polls ---

# failureOf parses a token reply and returns its OAuthError.
func failureOf(body as string, status as int) as OAuthError {
    try {
        parseTokenBody($body, $status, 1000);
    } catch (e) {
        testing.assertEqual($e.kind, "oauth");
        return $e;
    }
    throw Error{kind: "missed", message: "an oauth error"};
}

func testExpiresInPastInt64IsAnOauthError() {
    def e as OAuthError init failureOf(
        '{"access_token":"a","token_type":"b","expires_in":99999999999999999999999}',
        200);
    testing.assertEqual($e.status, 200);
}

# A malformed reply reports its status, and a provider's code that was read.
func testMalformedRepliesKeepStatusAndCode() {
    for (def bad in ['[]', '{"token_type":"b"}', '{"access_token":"a","token_type":5}']) {
        testing.assertEqual(failureOf($bad, 200).status, 200);
    }
    testing.assertEqual(failureOf('{"error":5}', 400).status, 400);
    def body as string init '{"error":"invalid_grant","error_description":null}';
    def e as OAuthError init failureOf($body, 400);
    testing.assertEqual($e.status, 400);
    testing.assertEqual($e.errorCode, "invalid_grant");
    try {
        pollOutcome($body, 400, 1000);
        throw Error{kind: "missed", message: "a malformed description"};
    } catch (p) {
        testing.assertEqual($p.kind, "oauth");
        def pe as OAuthError init $p;
        testing.assertEqual($pe.errorCode, "invalid_grant");
        testing.assertEqual($pe.status, 400);
    }
}

# loopbackConfig is a Config whose token endpoint is `l`.
func loopbackConfig(l as net.Listener) {
    return Config{
        tokenUrl: "http://" + net.address($l) + "/token",
        deviceUrl: "",
        authorizeUrl: "",
        clientId: "id",
        clientSecret: "",
        scope: "",
        tlsOptions: noTls()
    };
}

# A poll whose connection is dropped does not end the wait: the next one gets
# the token.
func testDeviceWaitSurvivesADroppedConnection() {
    def l as net.Listener init net.listen("127.0.0.1:0");
    defer net.close($l);
    def t as task of null init spawn {
        def first as net.Conn init net.accept($l);
        net.readBytes($first, 65536);
        net.close($first);
        def conn as net.Conn init net.accept($l);
        net.readBytes($conn, 65536);
        def body as string init '{"access_token":"tok","token_type":"bearer"}';
        net.writeBytes(
            $conn,
            encoding.encode(
                "utf-8",
                "HTTP/1.1 200 OK\r\nContent-Length: " + convert.toString(len($body)) +
                    "\r\nConnection: close\r\n\r\n" + $body));
        net.close($conn);
    };
    def d as DeviceAuth init DeviceAuth{
        deviceCode: "d",
        userCode: "u",
        verificationUri: "https://x",
        intervalSec: 1,
        expiresAt: nowUnix() + 120
    };
    testing.assertEqual(deviceWait(loopbackConfig($l), $d).accessToken, "tok");
    task.wait($t);
}

# With no answer until the code expires, the error is the expiry and names the
# cause.
func testDeviceWaitNamesTheLastFailure() {
    def l as net.Listener init net.listen("127.0.0.1:0");
    def cfg as Config init loopbackConfig($l);
    net.close($l);
    def d as DeviceAuth init DeviceAuth{
        deviceCode: "d",
        userCode: "u",
        verificationUri: "https://x",
        intervalSec: 1,
        expiresAt: nowUnix() + 1
    };
    try {
        deviceWait($cfg, $d);
        throw Error{kind: "missed", message: "an expired code"};
    } catch (e) {
        testing.assertEqual($e.kind, "oauth");
        testing.assertContains($e.message, "expired before approval; the last poll got no answer");
    }
}

# --- a bare redirect query, a huge lifetime, the token file's mode ---

func testBareRedirectQueryMayHoldAQuestionMark() {
    def req as AuthRequest init AuthRequest{
        url: "",
        state: "s",
        verifier: "",
        redirectUri: "http://127.0.0.1:8080/cb"
    };
    testing.assertEqual(codeFromRedirect($req, "code=SECRET?x&state=s"), "SECRET?x");
    testing.assertEqual(codeFromRedirect($req, "?code=a?b&state=s"), "a?b");
    testing.assertEqual(codeFromRedirect($req, "http://127.0.0.1:8080/cb?code=a?b&state=s"), "a?b");
    for (def other in [
        "http://127.0.0.1:8080/x=y?code=SECRET&state=s",
        "/cb?code=SECRET&state=s"
    ]) {
        try {
            codeFromRedirect($req, $other);
            throw Error{kind: "missed", message: "another target"};
        } catch (e) {
            testing.assertEqual($e.kind, "oauth");
            testing.assertContains($e.message, "not to the redirect URI");
            testing.assertFalse(strings.contains($e.message, "SECRET"));
        }
    }
}

func hugeLifetime() {
    assertionClaims("i", "", "a", math.MAX_INT, json.map(), 1000);
}

func testAHugeAssertionLifetimeIsRefused() {
    testing.assertThrows("hugeLifetime", "oauth");
}

func testLoadRefusesAFileOthersCanRead() {
    def dir as string init fs.makeTempDir();
    defer fs.removeAll($dir);
    def path as string init $dir + "/t.json";
    fs.writeNew(
        $path,
        '{"accessToken":"SECRET","tokenType":"b","refreshToken":"","scope":"","expiresAt":0}');
    fs.chmod($path, 420);
    try {
        load($path);
        throw Error{kind: "missed", message: "a readable token file"};
    } catch (e) {
        testing.assertEqual($e.kind, "oauth");
        testing.assertFalse(strings.contains($e.message, "SECRET"));
    }
    fs.chmod($path, 384);
    testing.assertEqual(load($path).accessToken, "SECRET");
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

# A reply that is not UTF-8 is reported with its HTTP status.
func testANonUtf8ReplyKeepsItsStatus() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init "http://" + net.address($listener);
    def t0 as task of null init spawn {
        serveLatin1($listener, "502 Bad Gateway");
    };
    try {
        def tls as net.TLSOptions;
        tokenRequest($addr + "/token", {"a": "b"}, $tls);
        throw Error{kind: "missed", message: "a body that is not UTF-8"};
    } catch (e) {
        testing.assertEqual($e.kind, "oauth");
        testing.assertEqual($e.status, 502);
    }
    task.wait($t0);
    net.close($listener);
}
