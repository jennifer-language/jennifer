# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# http_test.j - white-box tests for http.j's pure helpers. Run with:
#
#     jennifer test modules/http_test.j
#
# The overlay splices http.j in front of this file, so the tests reach its
# private URL parser, request builder, and response parser (including chunked
# decoding) by bare identifier. The networked request path is verified against
# an in-process HTTP server in the Go suite (TestHttpClient).
use encoding;
use testing;
use task;
use httpd;
use io;
use os;
use fs;
use convert;
use math;
use channel;

# --- test helpers: the parsing pieces of http.j put together over a whole
# response held in memory, as the tests below feed them ---

# headerEnd is the index of the CRLFCRLF ending a response head, -1 if none.
func headerEnd(buf as bytes) {
    return binary.indexOf($buf, CRLF2);
}

# buildRequest is a whole request: buildHead and the body.
func buildRequest(method as string, u as Url, headers as map of string to string, body as string) {
    def blen as int init 0;
    if (len($body) > 0) {
        $blen = len(encoding.encode("utf-8", $body));
    }
    return buildHead($method, $u, $headers, $blen) + $body;
}

# dechunk decodes a whole chunked body with the reader's ChunkScan.
func dechunk(body as bytes) {
    def st as ChunkScan init newChunkScan(0);
    $st = scanChunks($st, $body, 0);
    if ($st.mode != CHUNK_DONE) {
        throw chunkEnd($st);
    }
    return binary.join($st.parts);
}

# bodyOf cuts the body out of a raw response whose body starts at `start`, as
# readBody frames it.
func bodyOf(raw as bytes, start as int, headers as map of string to string) {
    def end as int init len($raw);
    if ($end > $start and isChunked($headers)) {
        return dechunk($raw[$start..$end]);
    }
    if (maps.has($headers, "content-length")) {
        def cl as int init contentLength($headers);
        if ($end - $start > $cl) {
            $end = $start + $cl;
        }
    }
    return $raw[$start..$end];
}

# parseRaw parses a complete raw response into a BytesResponse.
func parseRaw(raw as bytes) {
    def hend as int init headerEnd($raw);
    if ($hend < 0) {
        throw Error{kind: "http", message: "malformed response (no header terminator)"};
    }
    def lines as list of string init strings.split(bytesToStr($raw, 0, $hend), "\r\n");
    def sl as StatusLine init parseStatusLine($lines[0]);
    def headers as map of string to string init parseHeaders($lines);
    return BytesResponse{
        status: $sl.status,
        statusText: $sl.text,
        headers: $headers,
        body: bodyOf($raw, $hend + 4, $headers)
    };
}

# parseResponse is parseRaw with the body decoded as UTF-8.
func parseResponse(raw as bytes) {
    return textOf(parseRaw($raw));
}

# setCookiesFromRaw is each Set-Cookie line's value of a raw response's head.
func setCookiesFromRaw(raw as bytes) {
    def hend as int init headerEnd($raw);
    return headFields(strings.split(bytesToStr($raw, 0, $hend), "\r\n")).setCookies;
}

func testParseUrlHttp() {
    def u as Url init parseUrl("http://example.com/path?q=1");
    testing.assertEqual($u.scheme, "http");
    testing.assertEqual($u.host, "example.com");
    testing.assertEqual($u.port, 80);
    testing.assertEqual($u.path, "/path?q=1");
}

func testParseUrlHttpsPort() {
    def u as Url init parseUrl("https://api.test:8443/v/x");
    testing.assertEqual($u.scheme, "https");
    testing.assertEqual($u.host, "api.test");
    testing.assertEqual($u.port, 8443);
    testing.assertEqual($u.path, "/v/x");
}

func testParseUrlDefaults() {
    def u as Url init parseUrl("http://host"); # no path -> "/"
    testing.assertEqual($u.path, "/");
    def h as Url init parseUrl("https://host"); # https default port
    testing.assertEqual($h.port, 443);
}

# IPv6 literal hosts, userinfo, and fragments.
func testParseUrlBracketHostUserinfoFragment() {
    # Bracketed IPv6 with a port: the inner colons are not the port separator.
    def a as Url init parseUrl("http://[::1]:8080/x");
    testing.assertEqual($a.host, "[::1]");
    testing.assertEqual($a.port, 8080);
    testing.assertEqual($a.path, "/x");
    testing.assertEqual(hostHeader($a), "[::1]:8080");
    # Userinfo is stripped at the last '@'; the fragment never reaches the path.
    def b as Url init parseUrl("http://user:p@ss@host:9/p#frag");
    testing.assertEqual($b.host, "host");
    testing.assertEqual($b.port, 9);
    testing.assertEqual($b.path, "/p");
    # An IPv6 host with no port keeps its brackets and the scheme default.
    def c as Url init parseUrl("http://[fe80::1]/");
    testing.assertEqual($c.host, "[fe80::1]");
    testing.assertEqual($c.port, 80);
}

func testHostHeader() {
    testing.assertEqual(hostHeader(parseUrl("http://h/")), "h"); # default port omitted
    testing.assertEqual(hostHeader(parseUrl("https://h/")), "h");
    testing.assertEqual(hostHeader(parseUrl("http://h:8080/")), "h:8080");
}

func testCallerHostOnlyForTheSameAuthority() {
    # the URL's own host with the default port spelled out is sent as written
    def a as string init buildRequest(
        "GET",
        parseUrl("http://10.0.0.5/p"),
        {"host": "10.0.0.5:80"},
        "");
    testing.assertContains($a, "Host: 10.0.0.5:80\r\n");
    testing.assertFalse(strings.contains($a, "Host: 10.0.0.5\r\n"));
    def b as string init buildRequest(
        "GET",
        parseUrl("https://Scan.lan:8443/"),
        {"Host": "scan.LAN:8443"},
        "");
    testing.assertContains($b, "Host: scan.LAN:8443\r\n");
    # another host, or another port, is dropped for the default
    def c as string init buildRequest("GET", parseUrl("http://h/"), {"Host": "evil"}, "");
    testing.assertContains($c, "Host: h\r\n");
    testing.assertFalse(strings.contains($c, "evil"));
    def d as string init buildRequest("GET", parseUrl("http://h/"), {"Host": "h:81"}, "");
    testing.assertContains($d, "Host: h\r\n");
    testing.assertFalse(strings.contains($d, "h:81"));
}

func testBuildRequestGet() {
    def req as string init buildRequest("GET", parseUrl("http://h/p"), {}, "");
    testing.assertTrue(strings.startsWith($req, "GET /p HTTP/1.1\r\n"));
    testing.assertContains($req, "Host: h\r\n");
    testing.assertContains($req, "Connection: close\r\n");
    testing.assertContains($req, "User-Agent: jennifer-http\r\n");
    testing.assertTrue(strings.endsWith($req, "\r\n\r\n")); # no body
}

func testBuildRequestPostBody() {
    def hdrs as map of string to string init {"Content-Type": "application/json"};
    def req as string init buildRequest("POST", parseUrl("http://h/i"), $hdrs, '{}');
    testing.assertContains($req, "Content-Type: application/json\r\n");
    testing.assertContains($req, "Content-Length: 2\r\n"); # "{}" is 2 bytes
    testing.assertTrue(strings.endsWith($req, "\r\n\r\n\{\}"));
}

func testBuildRequestPatch() {
    def hdrs as map of string to string init {"Content-Type": "application/json"};
    def req as string init buildRequest("PATCH", parseUrl("http://h/i"), $hdrs, '{}');
    testing.assertTrue(strings.startsWith($req, "PATCH /i HTTP/1.1\r\n"));
    testing.assertContains($req, "Content-Length: 2\r\n");
}

func testBuildRequestOptions() {
    def req as string init buildRequest("OPTIONS", parseUrl("http://h/i"), {}, "");
    testing.assertTrue(strings.startsWith($req, "OPTIONS /i HTTP/1.1\r\n"));
    testing.assertTrue(strings.endsWith($req, "\r\n\r\n")); # no body
}

func testParseResponseContentLength() {
    def raw as bytes init encoding.encode(
        "utf-8",
        "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: 5\r\n\r\nhello");
    def r as Response init parseResponse($raw);
    testing.assertEqual($r.status, 200);
    testing.assertEqual($r.statusText, "OK");
    testing.assertEqual($r.headers["content-type"], "text/plain");
    testing.assertEqual($r.body, "hello");
}

func testParseResponseChunked() {
    def raw as bytes init encoding.encode(
        "utf-8",
        "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n" +
            "5\r\nhello\r\n6\r\n world\r\n0\r\n\r\n");
    def r as Response init parseResponse($raw);
    testing.assertEqual($r.body, "hello world");
}

func testParseResponseStatusText() {
    def raw as bytes init encoding.encode(
        "utf-8",
        "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n");
    def r as Response init parseResponse($raw);
    testing.assertEqual($r.status, 404);
    testing.assertEqual($r.statusText, "Not Found");
    testing.assertEqual($r.body, "");
}

# A status line with no reason phrase ("HTTP/1.1 200\r\n") must parse (the code
# is the whole remainder, the reason phrase empty) rather than throw.
func testParseResponseEmptyReasonPhrase() {
    def raw as bytes init encoding.encode("utf-8", "HTTP/1.1 200\r\nContent-Length: 0\r\n\r\n");
    def r as Response init parseResponse($raw);
    testing.assertEqual($r.status, 200);
    testing.assertEqual($r.statusText, "");
}

func testHeaderLookup() {
    def raw as bytes init encoding.encode(
        "utf-8",
        "HTTP/1.1 204 No Content\r\nX-Test: abc\r\n\r\n");
    def r as Response init parseResponse($raw);
    testing.assertEqual(header($r, "x-test"), "abc");
    testing.assertEqual(header($r, "X-TEST"), "abc"); # case-insensitive
    testing.assertEqual(header($r, "missing"), "");
}

# A header value carrying CRLF must be rejected: concatenated onto the wire it
# would inject an extra header or smuggle a second request (request splitting).
func injectViaHeaderValue() {
    def hdrs as map of string to string init {"X-Evil": "a\r\nX-Injected: yes"};
    buildRequest("GET", parseUrl("http://h/p"), $hdrs, "");
}

func injectViaHeaderName() {
    def hdrs as map of string to string init {"X\r\nInjected": "v"};
    buildRequest("GET", parseUrl("http://h/p"), $hdrs, "");
}

func injectViaPath() {
    def u as Url init Url{scheme: "http", host: "h", port: 80, path: "/p\r\nX-Injected: yes"};
    buildRequest("GET", $u, {}, "");
}

func testRejectsHeaderInjection() {
    testing.assertThrows("injectViaHeaderValue", "http");
    testing.assertThrows("injectViaHeaderName", "http");
    testing.assertThrows("injectViaPath", "http");
}

# ---- CRLF injection via the HTTP method ----

func injectMethod() {
    def u as Url init parseUrl("http://example.com/");
    buildRequest("GET\r\nX-Injected: 1", $u, {}, "");
}
func testMethodRejectsCrlf() {
    testing.assertThrows("injectMethod", "http");
}
func testCleanMethodAccepted() {
    def u as Url init parseUrl("http://example.com/");
    testing.assertContains(buildRequest("GET", $u, {}, ""), "GET / HTTP/1.1");
}
func testParseRawKeepsBinaryBody() {
    # parseRaw must return the body as raw bytes untouched - the whole point of
    # the byte path. Feed it a response whose body is not valid UTF-8 (a 0xff
    # byte) and confirm parseRaw preserves it, where parseResponse would throw.
    def head as bytes init encoding.encode("utf-8", "HTTP/1.1 200 OK\r\nContent-Length: 3\r\n\r\n");
    def raw as bytes init $head;
    $raw[] = 0xff; # invalid as UTF-8 lead byte
    $raw[] = 0x00;
    $raw[] = 0x41;
    def r as BytesResponse init parseRaw($raw);
    testing.assertEqual($r.status, 200);
    testing.assertEqual(len($r.body), 3);
    testing.assertEqual($r.body[0], 255);
    testing.assertEqual($r.body[1], 0);
    testing.assertEqual($r.body[2], 65);
}

func testParseUrlQueryOnly() {
    def u as Url init parseUrl("http://host?q=1&k=2");
    testing.assertEqual($u.host, "host");
    testing.assertEqual($u.path, "/?q=1&k=2");
    def u2 as Url init parseUrl("http://host:8080/p?x=1");
    testing.assertEqual($u2.host, "host");
    testing.assertEqual($u2.port, 8080);
    testing.assertEqual($u2.path, "/p?x=1");
}

# ---- Basic-auth helper ----

func testBasicAuth() {
    # base64("aladdin:opensesame")
    testing.assertEqual(basic("aladdin", "opensesame"), "Basic YWxhZGRpbjpvcGVuc2VzYW1l");
}

# ---- keep-alive request line: Connection header ----

func testBuildHeadKeepAlive() {
    def head as string init buildHeadConn("GET", parseUrl("http://h/p"), {}, 0, true);
    testing.assertEqual(strings.contains($head, "Connection: keep-alive"), true);
    def headClose as string init buildHeadConn("GET", parseUrl("http://h/p"), {}, 0, false);
    testing.assertEqual(strings.contains($headClose, "Connection: close"), true);
}

# ---- cookie jar ----

func testSetCookiesFromRawUnfolds() {
    # two Set-Cookie lines must survive as two entries (not comma-folded into one)
    def raw as bytes init encoding.encode(
        "utf-8",
        "HTTP/1.1 200 OK\r\n" +
            "Set-Cookie: a=1; Path=/\r\n" +
            "Set-Cookie: b=2; HttpOnly\r\n" +
            "Content-Length: 0\r\n\r\n");
    def cs as list of string init setCookiesFromRaw($raw);
    testing.assertEqual(len($cs), 2);
    testing.assertEqual($cs[0], "a=1; Path=/");
    testing.assertEqual($cs[1], "b=2; HttpOnly");
}

func testJarAddAndHeader() {
    def jar as map of string to string init {};
    $jar = jarAdd($jar, "a=1; Path=/");
    $jar = jarAdd($jar, "b=2; HttpOnly");
    $jar = jarAdd($jar, "a=9"); # replaces a
    testing.assertEqual($jar["a"], "9");
    testing.assertEqual($jar["b"], "2");
    # jarHeader joins name=value with "; " (insertion order: a then b)
    testing.assertEqual(jarHeader($jar), "a=9; b=2");
}

func testJarAddIgnoresMalformed() {
    def jar as map of string to string init {};
    $jar = jarAdd($jar, "novalue"); # no "=" -> ignored
    testing.assertEqual(len($jar), 0);
}

# ---- redirect classification + Location resolution ----

func testIsRedirect() {
    testing.assertEqual(isRedirect(301), true);
    testing.assertEqual(isRedirect(308), true);
    testing.assertEqual(isRedirect(200), false);
    testing.assertEqual(isRedirect(404), false);
}

# A cross-origin redirect hop keeps only the allowlisted headers (any case):
# Authorization, Cookie, a caller-set Host and every custom header, which may
# hold an API key, are dropped.
func testStripCredentialHeaders() {
    def h as map of string to string init {
        "authorization": "Bearer x",
        "COOKIE": "a=1",
        "Proxy-Authorization": "Basic eA==",
        "PRIVATE-TOKEN": "glpat-x",
        "X-API-Key": "k",
        "x-goog-api-key": "g",
        "api-key": "a",
        "Host": "api.example.com",
        "Accept": "application/json",
        "User-Agent": "j/1",
        "If-None-Match": "\"e1\"",
        "Range": "bytes=0-9"
    };
    def s as map of string to string init stripCredentialHeaders($h);
    testing.assertEqual(
        lists.sort(maps.keys($s)),
        ["Accept", "If-None-Match", "Range", "User-Agent"]);
}

# Origin comparison drives the cross-origin decision: same host/scheme = same
# origin; a different host is cross-origin (credentials would be dropped).
func testOriginComparison() {
    testing.assertTrue(originOf("https://api.example.com/a") ==
        originOf("https://api.example.com/b"));
    testing.assertFalse(originOf("https://api.example.com/a") ==
        originOf("https://evil.example.net/a"));
}

# authSeen answers one request per head and reports, for each, whether it
# carried an Authorization header.
func authSeen(listener as net.Listener, heads as list of string) {
    def seen as list of bool init [];
    for (def h in $heads) {
        def c as net.Conn init net.accept($listener);
        def raw as bytes init readRequest($c);
        def head as string init strings.lower(bytesToStr($raw, 0, headerEnd($raw)));
        $seen[] = strings.contains($head, "\r\nauthorization:");
        net.writeBytes($c, encoding.encode("utf-8", $h));
        net.close($c);
    }
    return $seen;
}

# crossOriginAuth follows a redirect from 127.0.0.1 to localhost (another
# origin, the same server) and returns which request carried Authorization.
func crossOriginAuth(allow as bool) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def port as string init strings.split(net.address($listener), ":")[1];
    def server as task of list of bool init spawn {
        return authSeen(
            $listener,
            [
                "HTTP/1.1 302 Moved\r\nLocation: http://localhost:" + $port +
                    "/b\r\nContent-Length: 0\r\n\r\n",
                "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"
            ]);
    };
    def o as Options;
    $o.maxRedirects = 1;
    $o.allowInsecureCrossOriginRedirect = $allow;
    def r as Response init send(
        "GET",
        "http://127.0.0.1:" + $port + "/a",
        {"Authorization": "Bearer t"},
        "",
        $o);
    def seen as list of bool init task.wait($server);
    net.close($listener);
    testing.assertEqual($r.status, 200);
    return $seen;
}

# A redirect to another origin drops the credentials unless
# allowInsecureCrossOriginRedirect is set.
func testCrossOriginRedirectCredentials() {
    testing.assertEqual(crossOriginAuth(false), [true, false]);
    testing.assertEqual(crossOriginAuth(true), [true, true]);
}

# Options.allowCrossOriginRedirect was removed in 0.30.0
# (allowInsecureCrossOriginRedirect replaces it): setting it is an error.
func testRemovedAllowCrossOriginRedirect() {
    def o as Options;
    def msg as string init "set";
    try {
        $o.allowCrossOriginRedirect = true; # lint-disable: L123
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "struct \"Options\" has no field \"allowCrossOriginRedirect\"");
}

func testResolveLocationAbsolute() {
    testing.assertEqual(resolveLocation("http://a.com/x", "https://b.com/y"), "https://b.com/y");
}

func testResolveLocationAbsolutePath() {
    testing.assertEqual(resolveLocation("http://a.com:8080/x/y", "/z"), "http://a.com:8080/z");
}

func testResolveLocationRelativePath() {
    testing.assertEqual(resolveLocation("http://a.com/x/y", "z"), "http://a.com/x/z");
}

func testResolveLocationNetworkPath() {
    testing.assertEqual(resolveLocation("https://a.com/x", "//b.com/y"), "https://b.com/y");
}

# ---- scheme refusal ----

# schemeError returns the message parseUrl throws for url, or "" if it parses.
func schemeError(url as string) {
    try {
        parseUrl($url);
    } catch (e) {
        testing.assertEqual($e.kind, "http");
        return $e.message;
    }
    return "";
}

func testParseUrlRefusesMissingScheme() {
    def msg as string init schemeError("hooks.example.com/services/T/B/secret");
    testing.assertContains($msg, "no scheme");
    testing.assertFalse(strings.contains($msg, "secret")); # the URL is kept out
}

func testParseUrlRefusesUnknownScheme() {
    testing.assertContains(
        schemeError("htps://hooks.example.com/secret"),
        "unsupported URL scheme");
    testing.assertContains(schemeError("ftp://example.com/x"), "unsupported URL scheme");
    testing.assertFalse(strings.contains(schemeError("htps://h/secret"), "secret"));
}

func testParseUrlSchemeIsCaseInsensitive() {
    testing.assertEqual(parseUrl("HTTPS://h/p").scheme, "https");
    testing.assertEqual(parseUrl("HTTPS://h/p").port, 443);
}

func testIsDowngrade() {
    testing.assertTrue(isDowngrade("https://a.com/x", "http://a.com/x"));
    testing.assertFalse(isDowngrade("http://a.com/x", "https://a.com/x"));
    testing.assertFalse(isDowngrade("https://a.com/x", "https://b.com/x"));
    testing.assertFalse(isDowngrade("http://a.com/x", "http://b.com/x"));
}

# ---- retry classification + backoff ----

func testIsRetryable() {
    testing.assertEqual(isRetryable(429), true);
    testing.assertEqual(isRetryable(503), true);
    testing.assertEqual(isRetryable(500), true);
    testing.assertEqual(isRetryable(404), false);
    testing.assertEqual(isRetryable(200), false);
}

func testRetryDelayExponential() {
    def eb as bytes;
    def r as BytesResponse init BytesResponse{status: 503, statusText: "x", headers: {}, body: $eb};
    # base 100ms doubles per attempt: 100, 200, 400
    testing.assertEqual(retryDelayMs($r, 0, 100), 100);
    testing.assertEqual(retryDelayMs($r, 1, 100), 200);
    testing.assertEqual(retryDelayMs($r, 2, 100), 400);
}

func testRetryDelayHonoursRetryAfter() {
    def eb as bytes;
    def r as BytesResponse init BytesResponse{
        status: 429,
        statusText: "x",
        headers: {"retry-after": "2"},
        body: $eb
    };
    # Retry-After 2s (2000ms) beats the 100ms base
    testing.assertEqual(retryDelayMs($r, 0, 100), 2000);
}

func testRetryDelayClamped() {
    def eb as bytes;
    def r as BytesResponse init BytesResponse{
        status: 429,
        statusText: "x",
        headers: {"retry-after": "99999"},
        body: $eb
    };
    testing.assertEqual(retryDelayMs($r, 0, 100), MAX_BACKOFF_MS);
}

# ---- chunked framing ----

func scanAll(text as string, step as int) {
    def b as bytes init encoding.encode("utf-8", $text);
    def st as ChunkScan init newChunkScan(0);
    def i as int init 0;
    while ($i < len($b)) {
        def end as int init $i + $step;
        if ($end > len($b)) {
            $end = len($b);
        }
        $st = scanChunks($st, $b[$i..$end], 0);
        $i = $end;
    }
    return $st.mode;
}

# The scan ends exactly after the terminal chunk and its trailers, however the
# bytes are split into reads, and data ending in CRLF does not fool it.
func testScanChunks() {
    def body as string init "5\r\nhello\r\n6;ext=1\r\nab\r\n\r\n\r\n0\r\nX-Sum: 1\r\n\r\n";
    for (def step in [1, 2, 3, 7, 1000]) {
        testing.assertEqual(scanAll($body, $step), 3);
        testing.assertEqual(scanAll($body[..len($body) - 2], $step), 2); # trailers not finished
    }
    # CRLFCRLF inside data: next size line awaited
    testing.assertEqual(scanAll("6\r\nab\r\n\r\n\r\n", 1000), 0);
    testing.assertThrows("scanBadSize", "http");
}

func scanBadSize() {
    scanAll("zz\r\nxyz\r\n0\r\n\r\n", 1000);
}

# A garbled size line or a chunk not ended by CRLF is an error, not a short body.
func testDechunkStrict() {
    testing.assertThrows("dechunkBadSize", "http");
    testing.assertThrows("dechunkEmptySize", "http");
    testing.assertThrows("dechunkNoCrlf", "http");
    testing.assertThrows("dechunkHugeSize", "http");
    def ok as bytes init dechunk(encoding.encode("utf-8", "3;x=y\r\nabc\r\n0\r\n\r\n"));
    testing.assertEqual(encoding.decode("utf-8", $ok), "abc");
}

func dechunkBadSize() {
    dechunk(encoding.encode("utf-8", "3\r\nabc\r\nzz\r\nxyz\r\n0\r\n\r\n"));
}

func dechunkEmptySize() {
    dechunk(encoding.encode("utf-8", "3\r\nabc\r\n\r\nxyz\r\n0\r\n\r\n"));
}

func dechunkNoCrlf() {
    dechunk(encoding.encode("utf-8", "3\r\nabcX\r\n0\r\n\r\n"));
}

func dechunkHugeSize() {
    dechunk(encoding.encode("utf-8", "ffffffffffffffffffff\r\nabc\r\n0\r\n\r\n"));
}

func testResponseClosesConn() {
    testing.assertEqual(responseClosesConn({"connection": "close"}, false, "GET", 200), true);
    testing.assertEqual(responseClosesConn({"content-length": "5"}, false, "GET", 200), false);
    testing.assertEqual(
        responseClosesConn({"transfer-encoding": "chunked"}, false, "GET", 200),
        false);
    # no framing header at all -> body ran to EOF -> connection is closed
    testing.assertEqual(responseClosesConn({}, false, "GET", 200), true);
    # an option list, and HTTP/1.0 (persistent only with keep-alive)
    testing.assertEqual(
        responseClosesConn(
            {"connection": "keep-alive, Close", "content-length": "5"},
            false,
            "GET",
            200),
        true);
    testing.assertEqual(responseClosesConn({"content-length": "5"}, true, "GET", 200), true);
    testing.assertEqual(
        responseClosesConn({"connection": "Keep-Alive", "content-length": "5"}, true, "GET", 200),
        false);
    # no body, whatever the headers say: nothing runs to the close
    testing.assertEqual(responseClosesConn({}, false, "DELETE", 204), false);
    testing.assertEqual(responseClosesConn({}, false, "GET", 304), false);
    testing.assertEqual(responseClosesConn({}, false, "HEAD", 200), false);
    testing.assertEqual(responseClosesConn({"connection": "close"}, false, "DELETE", 204), true);
    testing.assertEqual(responseClosesConn({}, false, "GET", 101), true);
}

# statusOf reads the code off a response head, with or without a reason phrase,
# and yields 0 for a line it cannot read (parseRaw then reports it).
func testStatusOf() {
    testing.assertEqual(statusOf("HTTP/1.1 304 Not Modified\r\nContent-Length: 3"), 304);
    testing.assertEqual(statusOf("HTTP/1.1 200\r\nContent-Length: 3"), 200);
    testing.assertEqual(statusOf("HTTP/1.1 100 Continue"), 100);
    testing.assertThrows("statusGarbage", "http");
    testing.assertThrows("statusLetters", "http");
}

func statusGarbage() {
    statusOf("garbage");
}

func statusLetters() {
    statusOf("HTTP/1.1 abc OK");
}

# hasNoBody: the HEAD answer and every 1xx / 204 / 304 carry no body.
func testHasNoBody() {
    testing.assertTrue(hasNoBody("HEAD", 200));
    testing.assertTrue(hasNoBody("head", 200));
    testing.assertTrue(hasNoBody("GET", 204));
    testing.assertTrue(hasNoBody("GET", 304));
    testing.assertTrue(hasNoBody("GET", 101));
    testing.assertFalse(hasNoBody("GET", 200));
    testing.assertFalse(hasNoBody("POST", 404));
}

# parseRaw does not dechunk an empty body: a HEAD answer may advertise chunked.
func testParseRawBodilessChunkedHead() {
    def r as BytesResponse init parseRaw(encoding.encode(
        "utf-8",
        "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n"));
    testing.assertEqual($r.status, 200);
    testing.assertEqual(len($r.body), 0);
}

# ---- hardening ----

func parseResponseText(text as string) {
    return parseRaw(encoding.encode("utf-8", $text));
}

func clNegative() {
    parseResponseText("HTTP/1.1 200 OK\r\nContent-Length: -5\r\n\r\nhello");
}

func clConflict() {
    parseResponseText("HTTP/1.1 200 OK\r\nContent-Length: 5\r\nContent-Length: 6\r\n\r\nhello");
}

func badStatus() {
    parseResponseText("HTTP/1.1 abc OK\r\n\r\n");
}

func testResponseFramingErrors() {
    testing.assertThrows("clNegative", "http");
    testing.assertThrows("clConflict", "http");
    testing.assertThrows("badStatus", "http");
    # two equal lengths fold to "5, 5", which is fine
    def r as BytesResponse init parseResponseText("HTTP/1.1 200 OK\r\nContent-Length: 5\r\n" +
        "Content-Length: 5\r\n\r\nhello!");
    testing.assertEqual(len($r.body), 5);
}

func urlNoHost() {
    parseUrl("http:///x");
}

func urlEmptyUserHost() {
    parseUrl("http://@/x");
}

func urlBadPort() {
    parseUrl("http://h:abc/");
}

func urlPortRange() {
    parseUrl("http://h:99999/");
}

func urlSpaceHost() {
    parseUrl("http://h x/");
}

func urlOpenBracket() {
    parseUrl("http://[::1/x");
}

func testParseUrlRefusesBadAuthority() {
    testing.assertThrows("urlNoHost", "http");
    testing.assertThrows("urlEmptyUserHost", "http");
    testing.assertThrows("urlBadPort", "http");
    testing.assertThrows("urlPortRange", "http");
    testing.assertThrows("urlSpaceHost", "http");
    testing.assertThrows("urlOpenBracket", "http");
    testing.assertEqual(parseUrl("http://h:/x").port, 80); # empty port: the default
    testing.assertEqual(parseUrl("https://h:65535/").port, 65535);
}

func targetWithSpace() {
    buildRequest("GET", parseUrl("http://h/a b"), {}, "");
}

func targetNoSlash() {
    buildRequest("GET", Url{scheme: "http", host: "h", port: 80, path: "items"}, {}, "");
}

func methodWithSpace() {
    buildRequest("GET /x", parseUrl("http://h/"), {}, "");
}

func headerNameNotToken() {
    buildRequest("GET", parseUrl("http://h/"), {"X Bad": "v"}, "");
}

func testRequestLineChecks() {
    testing.assertThrows("targetWithSpace", "http");
    testing.assertThrows("targetNoSlash", "http");
    testing.assertThrows("methodWithSpace", "http");
    testing.assertThrows("headerNameNotToken", "http");
    testing.assertContains(
        buildRequest("OPTIONS", Url{scheme: "http", host: "h", port: 80, path: "*"}, {}, ""),
        "OPTIONS * HTTP/1.1");
}

# An empty POST / PUT / PATCH says Content-Length: 0; GET does not; a caller's
# Transfer-Encoding is not sent next to our Content-Length.
func testFramingHeaders() {
    for (def m in ["POST", "PUT", "PATCH", "post"]) {
        testing.assertContains(
            buildRequest($m, parseUrl("http://h/x"), {}, ""),
            "Content-Length: 0\r\n");
    }
    testing.assertFalse(strings.contains(
        buildRequest("GET", parseUrl("http://h/x"), {}, ""),
        "Content-Length"));
    def req as string init buildRequest(
        "POST",
        parseUrl("http://h/x"),
        {"Transfer-Encoding": "chunked"},
        "abc");
    testing.assertFalse(strings.contains(strings.lower($req), "transfer-encoding"));
    testing.assertContains($req, "Content-Length: 3\r\n");
}

# Location values resolve per RFC 3986.
func testResolveLocationRfc() {
    def cur as string init "http://h/a/b?x=1";
    testing.assertEqual(resolveLocation($cur, "/next?u=http://x"), "http://h/next?u=http://x");
    testing.assertEqual(resolveLocation($cur, "?page=2"), "http://h/a/b?page=2");
    testing.assertEqual(resolveLocation($cur, "../c"), "http://h/c");
    testing.assertEqual(resolveLocation($cur, "./d"), "http://h/a/d");
    testing.assertEqual(resolveLocation($cur, " /e "), "http://h/e");
}

# Neither many attempts nor a huge Retry-After overflows; both clamp.
func testRetryDelayNoOverflow() {
    def none as BytesResponse init parseResponseText("HTTP/1.1 503 x\r\n\r\n");
    testing.assertEqual(retryDelayMs($none, 70, 250), MAX_BACKOFF_MS);
    def huge as BytesResponse init parseResponseText("HTTP/1.1 503 x\r\nRetry-After: " +
        "99999999999999999999\r\n\r\n");
    testing.assertEqual(retryDelayMs($huge, 0, 100), MAX_BACKOFF_MS);
}

# A timed-out exchange must not leave its late answer on the socket for the
# next exchange to read as its own.
func testExchangeAfterTimeoutReconnects() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    # timedOut: the client gave up on the first exchange; answered: the late
    # answer is on the wire.
    def timedOutCh as channel of bool init channel.make(1);
    def answered as channel of bool init channel.make(1);
    def server as task of null init spawn {
        def first as net.Conn init net.accept($listener);
        net.readBytes($first, 4096);
        channel.recvTimeout($timedOutCh, 30000);
        try {
            net.writeBytes(
                $first,
                encoding.encode("utf-8", "HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nfirst"));
        } catch (e) { # lint-disable: L103
            # the client has closed this socket
        }
        channel.send($answered, true);
        def second as net.Conn init net.accept($listener);
        net.readBytes($second, 4096);
        net.writeBytes(
            $second,
            encoding.encode("utf-8", "HTTP/1.1 200 OK\r\nContent-Length: 6\r\n\r\nsecond"));
        net.close($first);
        net.close($second);
    };
    def o as Options init defaultOptions();
    $o.timeoutMs = 200;
    def s as Session init connect("http://" + $addr + "/", $o);
    def timedOut as bool init false;
    try {
        exchange($s, "GET", "/one", {}, "");
    } catch (e) {
        $timedOut = true;
    }
    channel.send($timedOutCh, true);
    testing.assertTrue($timedOut);
    channel.recvTimeout($answered, 30000);
    def x as Exchange init exchange($s, "GET", "/two", {}, "");
    testing.assertEqual($x.response.body, "second");
    close($x.session);
    close($s); # already closed: not an error
    task.wait($server);
    net.close($listener);
}

# --- HTTP Digest -------------------------------------------------------------

# The value of one parameter in a Digest Authorization header.
func digestParam(auth as string, name as string) {
    for (def c in authChallenges($auth)) {
        if (maps.has($c.params, $name)) {
            return $c.params[$name];
        }
    }
    return "";
}

func testDigestRfc2617Vector() {
    def c as AuthChallenge init pickDigest(
        'Digest realm="testrealm@host.com", qop="auth,auth-int", ' +
            'nonce="dcd98b7102dd2f0e8b11d0f600bfb0c093", ' +
            'opaque="5ccc069c403ebaf9f0171e9517f40e41"');
    def a as string init digestAnswer(
        $c,
        "GET",
        "/dir/index.html",
        "Mufasa",
        "Circle Of Life",
        "",
        "0a4f113b");
    testing.assertEqual(digestParam($a, "response"), "6629fae49393a05397450978507c4ef1");
    testing.assertEqual(digestParam($a, "qop"), "auth");
    testing.assertEqual(digestParam($a, "nc"), "00000001");
    testing.assertEqual(digestParam($a, "opaque"), "5ccc069c403ebaf9f0171e9517f40e41");
    testing.assertEqual(digestParam($a, "uri"), "/dir/index.html");
}

# RFC 7616 section 3.9.1: the server offers SHA-256 and MD5; SHA-256 wins.
func testDigestRfc7616Vectors() {
    def common as string init 'realm="http-auth@example.org", qop="auth, auth-int", ' +
        'nonce="7ypf/xlj9XXwfDPEoM4URrv/xwf94BcCAzFZH4GiTo0v", ' +
        'opaque="FQhe/qaU925kfnzjCev0ciny7QMkPqMAFRtzCUYo5tdS"';
    def both as string init "Digest " + $common + ", algorithm=SHA-256, Digest " + $common +
        ", algorithm=MD5";
    def cnonce as string init "f2/wE4q74E6zIJEtWaHKaf5wv/H5QzzpXusqGemxURZJ";
    def a as string init digestAnswer(
        pickDigest($both),
        "GET",
        "/dir/index.html",
        "Mufasa",
        "Circle of Life",
        "",
        $cnonce);
    testing.assertEqual(digestParam($a, "algorithm"), "SHA-256");
    testing.assertEqual(
        digestParam($a, "response"),
        "753927fa0e85d155564e2e272a28d1802ca10daf4496794697cf8db5856cb6c1");
    def md5 as string init digestAnswer(
        pickDigest("Digest " + $common + ", algorithm=MD5"),
        "GET",
        "/dir/index.html",
        "Mufasa",
        "Circle of Life",
        "",
        $cnonce);
    testing.assertEqual(digestParam($md5, "response"), "8ca523f5e9506fed4657c9700eebdbec");
}

# Vectors computed independently (Python hashlib): userhash, -sess with
# auth-int, and the RFC 2069 form without qop.
func testDigestVariants() {
    def uh as string init digestAnswer(
        pickDigest('Digest realm="api@example.org", nonce="n", qop=auth, algorithm=SHA-256, ' +
            'userhash=true'),
        "GET",
        "/",
        "Jäsøn Doe",
        "pw",
        "",
        "c");
    testing.assertEqual(
        digestParam($uh, "username"),
        "5a1a8a47df5c298551b9b42ba9b05835174a5bd7d511ff7fe9191d8e946fc4e7");
    testing.assertContains($uh, "userhash=true");
    def si as string init digestAnswer(
        pickDigest('Digest realm="r", nonce="n1", qop="auth-int", algorithm=SHA-256-sess'),
        "POST",
        "/x",
        "u",
        "p",
        "body",
        "c1");
    testing.assertEqual(digestParam($si, "qop"), "auth-int");
    testing.assertEqual(
        digestParam($si, "response"),
        "25185ec7021622e83d7808a8e70fd8e1e44506a1a5e82790b39378ab99570d98");
    def legacy as string init digestAnswer(
        pickDigest('Digest realm="r", nonce="n1"'),
        "GET",
        "/a",
        "u",
        "p",
        "",
        "c");
    testing.assertEqual(digestParam($legacy, "response"), "fc75c2c23bd81c0757cb57651b2e61ad");
    testing.assertFalse(strings.contains($legacy, "cnonce"));
}

# Several challenges in one value (joined headers), commas and escaped quotes
# inside quoted strings, a token68 scheme before them.
func testDigestChallengeParsing() {
    def cs as list of AuthChallenge init authChallenges(
        'Basic abc==, Digest realm="a, b \"c\"", nonce=xyz, Bearer realm="x"');
    testing.assertEqual(len($cs), 3);
    testing.assertEqual($cs[1].scheme, "Digest");
    testing.assertEqual($cs[1].params["realm"], "a, b \"c\"");
    testing.assertEqual($cs[1].params["nonce"], "xyz");
    testing.assertEqual($cs[2].params["realm"], "x");
    # The quoted realm comes back escaped.
    def a as string init digestAnswer(
        pickDigest('Digest realm="a, b \"c\"", nonce=xyz'),
        "GET",
        "/",
        "u",
        "p",
        "",
        "c");
    testing.assertContains($a, 'realm="a, b \"c\""');
}

func noUsableDigest() {
    pickDigest('Basic realm="x", Digest realm="r", nonce="n", algorithm=SHA-512-256, Digest ' +
        'nonce="m", qop=other');
}

func injectedNonce() {
    digestAnswer(
        pickDigest("Digest realm=\"r\", nonce=\"a\r\nX-Evil: 1\""),
        "GET",
        "/",
        "u",
        "p",
        "",
        "c");
}

func testDigestRefusals() {
    testing.assertThrows("noUsableDigest", "http");
    testing.assertThrows("injectedNonce", "http");
    try {
        noUsableDigest();
    } catch (e) {
        testing.assertContains($e.message, "no Digest challenge");
    }
    try {
        injectedNonce();
    } catch (e) {
        testing.assertContains($e.message, "control character");
    }
}

# A loopback server that answers each request with the next canned reply and
# hands back the Authorization headers it saw.
func digestServer(srv as httpd.Server, replies as list of list of string) {
    def seen as list of string init [];
    for (def r in $replies) {
        def req as httpd.Request init httpd.accept($srv);
        $seen[] = httpd.header($req, "Authorization");
        if ($r[1] != "") {
            httpd.setHeader($req, "WWW-Authenticate", $r[1]);
        }
        httpd.respond($req, convert.toInt($r[0]), $r[2]);
    }
    return $seen;
}

func digestRun(replies as list of list of string, password as string) {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    def t as task of list of string init spawn {
        return digestServer($srv, $replies);
    };
    def url as string init "http://" + httpd.address($srv) + "/cam/snap?ch=1";
    def r as Response init sendDigestAuth(
        "GET",
        $url,
        {"Authorization": "Basic old"},
        "",
        "admin",
        $password,
        defaultOptions());
    def seen as list of string init task.wait($t);
    httpd.shutdown($srv);
    def out as list of string init [$r.body, convert.toString($r.status)];
    for (def a in $seen) {
        $out[] = $a;
    }
    return $out;
}

def const CHALLENGE as string init 'Digest realm="cam", qop="auth", nonce="n1", algorithm=MD5';

func testSendDigestRoundTrip() {
    def out as list of string init digestRun(
        [["401", CHALLENGE, "no"], ["200", "", "image"]],
        "secret");
    testing.assertEqual($out[0], "image");
    # The first request carried no credentials (the caller's Authorization is replaced).
    testing.assertEqual($out[2], "");
    def auth as string init $out[3];
    testing.assertEqual(digestParam($auth, "uri"), "/cam/snap?ch=1");
    testing.assertEqual(len(digestParam($auth, "cnonce")), 32);
    # The answer checks out against the server's own computation.
    def want as string init digestAnswer(
        pickDigest(CHALLENGE),
        "GET",
        "/cam/snap?ch=1",
        "admin",
        "secret",
        "",
        digestParam($auth, "cnonce"));
    testing.assertEqual($auth, $want);
}

func testSendDigestStaleNonceRetriesOnce() {
    def stale as string init 'Digest realm="cam", qop="auth", nonce="n2", stale=true';
    def out as list of string init digestRun(
        [
            ["401", CHALLENGE, ""],
            ["401", $stale, ""],
            ["200", "", "ok"]
        ],
        "secret");
    testing.assertEqual($out[0], "ok");
    testing.assertEqual(digestParam($out[4], "nonce"), "n2");
}

func testSendDigestWrongPasswordStopsAfterOneAnswer() {
    def out as list of string init digestRun(
        [["401", CHALLENGE, ""], ["401", CHALLENGE, "denied"]],
        "wrong");
    testing.assertEqual($out[1], "401");
    testing.assertEqual($out[0], "denied");
    testing.assertEqual(len($out), 4);
}

func testSendDigestBasicOnlyIsReturned() {
    def out as list of string init digestRun([["401", 'Basic realm="x"', "basic only"]], "pw");
    testing.assertEqual($out[1], "401");
    testing.assertEqual($out[0], "basic only");
}

# --- Retry-After as an HTTP-date (M28.69) --------------------------------

# A Retry-After date 10 s ahead, in each of the three HTTP-date forms, is a
# wait of about 10 s; the obsolete forms read as the IMF-fixdate does.
func testRetryAfterHttpDate() {
    def made as time.Time init time.utc();
    def at as time.Time init time.add($made, time.fromSeconds(10));
    def imf as string init time.format($at, "%a, %d %b %Y %H:%M:%S GMT");
    def ms as int init retryAfterMs($imf);
    # The wait shrinks by the time spent since `made`: on a loaded machine
    # that is no fixed amount, so the lower bound takes it off exactly.
    def spent as int init time.milliseconds(time.sub(time.utc(), $made));
    testing.assertTrue($ms > 8000 - $spent and $ms <= 10000);
    def rfc850 as string init time.format($at, "%A, %d-%b-") +
        time.format($at, "%Y")[2..4] + time.format($at, " %H:%M:%S GMT");
    testing.assertEqual(httpDateStamp($rfc850), httpDateStamp($imf));
    def day as string init time.format($at, "%d");
    if (strings.startsWith($day, "0")) {
        $day = " " + $day[1..];
    }
    def asctime as string init time.format($at, "%a %b ") + $day + time.format($at, " %H:%M:%S %Y");
    testing.assertEqual(httpDateStamp($asctime), httpDateStamp($imf));
    def eb as bytes;
    def r as BytesResponse init BytesResponse{
        status: 503,
        statusText: "x",
        headers: {"retry-after": $imf},
        body: $eb
    };
    def delay as int init retryDelayMs($r, 0, 100);
    $spent = time.milliseconds(time.sub(time.utc(), $made));
    testing.assertTrue($delay > 8000 - $spent and $delay <= 10000);
}

# The examples of RFC 9110 5.6.7, and a two-digit year read within 50 years.
func testHttpDateForms() {
    testing.assertEqual(httpDateStamp("Sun, 06 Nov 1994 08:49:37 GMT"), "06 Nov 1994 08:49:37");
    testing.assertEqual(httpDateStamp("Sunday, 06-Nov-94 08:49:37 GMT"), "06 Nov 1994 08:49:37");
    testing.assertEqual(httpDateStamp("Sun Nov  6 08:49:37 1994"), "06 Nov 1994 08:49:37");
    testing.assertEqual(httpDateStamp("Sun Nov 16 08:49:37 1994"), "16 Nov 1994 08:49:37");
    def soon as int init (time.year(time.utc()) + 10) % 100;
    def yy as string init convert.toString($soon);
    if ($soon < 10) {
        $yy = "0" + $yy;
    }
    testing.assertEqual(
        httpDateStamp("Monday, 01-Jan-" + $yy + " 00:00:00 GMT")[7..11],
        convert.toString(time.year(time.utc()) + 10));
}

# Delay-seconds: leading zeros do not make a number long (0000001 is 1 s, not
# the cap); a genuinely large one is clamped to the cap without overflowing.
func testRetryAfterSeconds() {
    testing.assertEqual(retryAfterMs("0000001"), 1000);
    testing.assertEqual(retryAfterMs("00000000000000000000002"), 2000);
    testing.assertEqual(retryAfterMs("0000000"), 0);
    testing.assertEqual(retryAfterMs("0"), 0);
    testing.assertEqual(retryAfterMs("5"), 5000);
    testing.assertEqual(retryAfterMs("31"), MAX_BACKOFF_MS);
    testing.assertEqual(retryAfterMs("99999999999999999999999"), MAX_BACKOFF_MS);
}

# A passed date waits 0, one past `time`'s range (2262) the cap; a malformed
# one counts as absent, so the backoff alone decides.
func testRetryAfterDateEdges() {
    testing.assertEqual(retryAfterMs("Sun, 06 Nov 1994 08:49:37 GMT"), 0);
    testing.assertEqual(retryAfterMs("Mon, 01 Jan 1900 00:00:00 GMT"), 0);
    testing.assertEqual(retryAfterMs("Fri, 01 Jan 3000 00:00:00 GMT"), MAX_BACKOFF_MS);
    testing.assertEqual(retryAfterMs("Thu, 01 Jan 2099 00:00:00 GMT"), MAX_BACKOFF_MS);
    for (def bad in [
        "sun, 06 Nov 1994 08:49:37 GMT",
        "Sun, 06 Nov 1994 08:49:37 UTC",
        "Sun, 6 Nov 1994 08:49:37 GMT",
        "Sun, 31 Feb 2030 08:49:37 GMT",
        "Sun, 06 Nov 2030 08:49:60 GMT",
        "Sun Nov 6 08:49:37 1994",
        "2030-11-06T08:49:37Z",
        "-5",
        "soon"
    ]) {
        testing.assertEqual(retryAfterMs($bad), -1);
        def eb as bytes;
        def r as BytesResponse init BytesResponse{
            status: 503,
            statusText: "x",
            headers: {"retry-after": $bad},
            body: $eb
        };
        testing.assertEqual(retryDelayMs($r, 0, 100), 100);
    }
}

# --- transport failures (M28.65) -------------------------------------------

# serveOnce accepts one connection on `listener`, reads the request, writes
# `reply` (none when empty), waits a little so it arrives, and then closes the
# connection, or aborts it (a reset) when `reset` is set.
func serveOnce(listener as net.Listener, reply as string, reset as bool) {
    def c as net.Conn init net.accept($listener);
    net.readBytes($c, 4096);
    if ($reply != "") {
        net.writeBytes($c, encoding.encode("utf-8", $reply));
        time.sleep(time.fromMilliseconds(100));
    }
    if ($reset) {
        net.abort($c);
    } else {
        net.close($c);
    }
}

# failureOf sends a GET to a server that answers with `reply` and then closes
# or resets, and returns "kind" or, for a NetError, "net op reason sent replied".
func failureOf(reply as string, reset as bool) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        serveOnce($listener, $reply, $reset);
    };
    def got as string init "no error";
    try {
        request("GET", "http://" + $addr + "/", {}, "");
    } catch (e) {
        $got = $e.kind;
        if ($e.kind == "net") {
            def ne as net.NetError init $e;
            $got = io.sprintf("net %s %s %v %v", $ne.op, $ne.reason, $ne.sent, $ne.replied);
        }
    }
    task.wait($server);
    net.close($listener);
    return $got;
}

# A server that closes or resets before any byte of its reply is a NetError
# saying the request was sent and nothing came back; one that cuts its reply
# short is kind "closed" (a reset: a NetError that says a reply came).
func testTransportFailureFacts() {
    testing.assertEqual(failureOf("", false), "net read closed true false");
    testing.assertEqual(failureOf("", true), "net read reset true false");
    testing.assertEqual(failureOf("HTTP/1.1 200 OK\r\n", false), "closed");
    testing.assertEqual(failureOf("HTTP/1.1 200 OK\r\n", true), "net read reset true true");
    testing.assertEqual(
        failureOf("HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nabc", true),
        "net read reset true true");
    testing.assertEqual(
        failureOf("HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nabc", false),
        "closed");
    testing.assertEqual(
        failureOf("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nab", false),
        "closed");
    testing.assertEqual(
        failureOf("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok", false),
        "no error");
}

# An uncapped body past net.readN's 256 MiB a call is read in pieces: a
# server that then closes early cuts the reply short ("closed"), not a runtime
# error from one oversized read.
func testUncappedBodyPastReadLimit() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        serveOnce($listener, "HTTP/1.1 200 OK\r\nContent-Length: 300000000\r\n\r\nabc", false);
    };
    def got as string init "no error";
    def o as Options;
    $o.timeoutMs = 5000;
    $o.maxBytes = math.MAX_INT;
    try {
        send("GET", "http://" + $addr + "/", {}, "", $o);
    } catch (e) {
        $got = $e.kind;
    }
    task.wait($server);
    net.close($listener);
    testing.assertEqual($got, "closed");
}

# A refused connection is a NetError of the connect, nothing sent.
func testRefusedIsNetError() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    net.close($listener);
    def got as string init "no error";
    try {
        request("GET", "http://" + $addr + "/", {}, "");
    } catch (e) {
        def ne as net.NetError init $e;
        $got = io.sprintf("%s %s %s %v %v", $ne.kind, $ne.op, $ne.reason, $ne.sent, $ne.replied);
    }
    testing.assertEqual($got, "net connect refused false false");
}

# --- one body copy less (M28.70) -------------------------------------------

# A Content-Length body read exactly, over-read, or with the head and body in
# one read comes back whole and cut at its length.
func testContentLengthBodyCut() {
    def r as BytesResponse init parseResponseText("HTTP/1.1 200 OK\r\nContent-Length: " +
        "3\r\n\r\nabcdef");
    testing.assertEqual(encoding.decode("utf-8", $r.body), "abc");
    def big as string init strings.replicate("x", 70000);
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        serveOnce(
            $listener,
            "HTTP/1.1 200 OK\r\nContent-Length: 70000\r\n\r\n" + $big + "trailing",
            false);
    };
    def got as Response init request("GET", "http://" + $addr + "/", {}, "");
    task.wait($server);
    net.close($listener);
    testing.assertEqual(len($got.body), 70000);
    testing.assertEqual($got.body, $big);
}

# A positive timeout bounds the connect too: an address that never answers
# (10.255.255.1 drops the SYN) fails in about the timeout, not in 30 s. Where
# it is unreachable outright the connect fails at once, which passes as well.
func testTimeoutBoundsConnect() {
    def t0 as time.Time init time.now();
    def kind as string init "no error";
    try {
        def o as Options;
        $o.timeoutMs = 300;
        send("GET", "http://10.255.255.1/", {}, "", $o);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertTrue($kind == "timeout" or $kind == "net");
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(10000));
}

# ---- strict response heads ----

# parseStrict parses `text` as a response and returns "ok" or the error kind.
func parseStrict(text as string) {
    try {
        parseResponseText($text);
    } catch (e) {
        return $e.kind;
    }
    return "ok";
}

# A malformed head is an error, kind "http": never a dropped line, a guessed
# protocol or an ignored transfer coding.
func testParseRawRejectsMalformedHeads() {
    testing.assertEqual(parseStrict("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok"), "ok");
    testing.assertEqual(parseStrict("HTTP/1.0 200\r\nContent-Length: 2\r\n\r\nok"), "ok");
    testing.assertEqual(
        parseStrict("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nGarbageLine\r\n\r\nok"),
        "http");
    testing.assertEqual(
        parseStrict("HTTP/1.1 200 OK\r\nX-A: 1\r\n  folded\r\nContent-Length: 2\r\n\r\nok"),
        "http");
    testing.assertEqual(parseStrict("FOO/9 200 OK\r\nContent-Length: 2\r\n\r\nok"), "http");
    testing.assertEqual(parseStrict("HTTP/2 200 OK\r\nContent-Length: 2\r\n\r\nok"), "http");
    testing.assertEqual(parseStrict("HTTP/1.1 200 OK\r\nContent-Length : 2\r\n\r\nok"), "http");
    testing.assertEqual(
        parseStrict("HTTP/1.1 200 OK\r\n: x\r\nContent-Length: 2\r\n\r\nok"),
        "http");
    testing.assertEqual(
        parseStrict("HTTP/1.1 200 OK\r\nX-A: a\rb\r\nContent-Length: 2\r\n\r\nok"),
        "http");
}

# Only chunked may be applied as a transfer coding (the client sends no TE
# header), and never next to a Content-Length.
func testParseRawRejectsTransferCodings() {
    testing.assertEqual(
        parseStrict("HTTP/1.1 200 OK\r\nTransfer-Encoding: Chunked\r\n\r\n2\r\nok\r\n0\r\n\r\n"),
        "ok");
    testing.assertEqual(
        parseStrict("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked, gzip\r\n\r\n2\r\n" +
            "ok\r\n0\r\n\r\n"),
        "http");
    testing.assertEqual(
        parseStrict("HTTP/1.1 200 OK\r\nTransfer-Encoding: gzip\r\nContent-Length: 2\r\n\r\nok"),
        "http");
    testing.assertEqual(
        parseStrict("HTTP/1.1 200 OK\r\nTransfer-Encoding: gzip, chunked\r\n\r\n2\r\n" +
            "ok\r\n0\r\n\r\n"),
        "http");
    testing.assertEqual(
        parseStrict("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nContent-Length: 2\r\n\r\n" +
            "2\r\nok\r\n0\r\n\r\n"),
        "http");
}

# A chunked trailer line follows the head's field-line rule: a line that is not
# `name: value` is kind "http" through send and stream alike, not a 200.
func testTrailerLinesAreFieldLines() {
    def good as string init CHUNKED_HEAD + "5\r\nhello\r\n0\r\nX-Sum: 1\r\n\r\n";
    testing.assertEqual(parseStrict($good), "ok");
    testing.assertEqual(failureOf($good, false), "no error");
    testing.assertEqual(joined(streamRun("GET", [$good], defaultOptions())), "hello");
    for (def bad in ["not a header line", "X-Sum : 1", " folded", "X-Sum: a\rb", ": empty name"]) {
        def raw as string init CHUNKED_HEAD + "5\r\nhello\r\n0\r\n" + $bad + "\r\n\r\n";
        testing.assertEqual(parseStrict($raw), "http");
        testing.assertEqual(failureOf($raw, false), "http");
        testing.assertEqual(streamRun("GET", [$raw], defaultOptions()).kind, "http");
    }
    # The trailer section must end in CRLF.
    testing.assertEqual(parseStrict(CHUNKED_HEAD + "5\r\nhello\r\n0\r\nX-Sum: 1\r\n"), "http");
}

func nonUtf8Head() {
    def raw as bytes init encoding.encode("utf-8", "HTTP/1.1 200 OK\r\nX-Bin: ");
    $raw[] = 255;
    parseRaw(binary.concat($raw, encoding.encode("utf-8", "\r\nContent-Length: 0\r\n\r\n")));
}

func nonUtf8Body() {
    def raw as bytes init encoding.encode("utf-8", "HTTP/1.1 200 OK\r\nContent-Length: 1\r\n\r\n");
    $raw[] = 255;
    parseResponse($raw);
}

# Bytes that are not UTF-8 in a head, or in a text Response's body, are a
# malformed response (kind "http"), not a runtime error.
func testNonUtf8IsHttpError() {
    testing.assertThrows("nonUtf8Head", "http");
    testing.assertThrows("nonUtf8Body", "http");
}

func testIsCleartextRemote() {
    testing.assertTrue(isCleartextRemote("http://192.0.2.7/api"));
    testing.assertTrue(isCleartextRemote("HTTP://example.com"));
    testing.assertTrue(isCleartextRemote("http://127.0.0.1@evil.example/"));
    testing.assertTrue(isCleartextRemote("http://127.0.0.256/"));
    testing.assertTrue(isCleartextRemote("http://localhost.evil.example/"));
    testing.assertFalse(isCleartextRemote("https://example.com/"));
    testing.assertFalse(isCleartextRemote("http://127.0.0.1:8080/"));
    testing.assertFalse(isCleartextRemote("http://127.9.8.7/"));
    testing.assertFalse(isCleartextRemote("http://LocalHost/"));
    testing.assertFalse(isCleartextRemote("http://[::1]:9/"));
    testing.assertThrows("cleartextNoScheme", "http");
}

func cleartextNoScheme() {
    isCleartextRemote("example.com/x");
}

# ---- stale keep-alive sockets ----

# serveIdleClose answers one request on each of two connections: the first
# with `first`, after which it closes the socket while the client holds it
# idle (a keep-alive timeout), the second with "two". It returns the request
# lines it saw. Each close is reported on `closed`.
func serveIdleClose(listener as net.Listener, accepts as int, closed as channel of bool) {
    def seen as list of string init [];
    for (def i in 0..$accepts) {
        def c as net.Conn init net.accept($listener);
        def req as string init encoding.decode("utf-8", net.readBytes($c, 4096));
        $seen[] = strings.split($req, "\r\n")[0];
        def body as string init "one";
        if ($i > 0) {
            $body = "two";
        }
        net.writeBytes(
            $c,
            encoding.encode("utf-8", "HTTP/1.1 200 OK\r\nContent-Length: 3\r\n\r\n" + $body));
        net.close($c);
        channel.send($closed, true);
    }
    return $seen;
}

# staleExchange runs one exchange, lets the server drop the idle socket, then
# sends `method` on it, returning the body or the error kind.
func staleExchange(method as string, headers as map of string to string, accepts as int) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def closed as channel of bool init channel.make($accepts);
    def server as task of list of string init spawn {
        return serveIdleClose($listener, $accepts, $closed);
    };
    def s as Session init connect("http://" + $addr, defaultOptions());
    def x as Exchange init exchange($s, "GET", "/a", {}, "");
    $s = $x.session;
    channel.recvTimeout($closed, 30000);
    time.sleep(time.fromMilliseconds(IDLE_CHECK_MS + 10));
    def got as string init "";
    try {
        $x = exchange($s, $method, "/b", $headers, "");
        $got = $x.response.body;
        close($x.session);
    } catch (e) {
        $got = $e.kind;
        close($s);
        if ($accepts > 1) {
            # No resend reached the server: feed it the connection it waits
            # for, so a regression fails the assertion instead of hanging.
            def unblock as net.Conn init net.connect($addr, net.ConnectOptions{timeoutMs: 1000});
            net.writeBytes($unblock, encoding.encode("utf-8", "NONE / HTTP/1.1\r\n\r\n"));
            net.setReadDeadline($unblock, 1000);
            net.readAll($unblock, net.ReadOptions{maxBytes: 4096});
            net.close($unblock);
        }
    }
    def seen as list of string init task.wait($server);
    net.close($listener);
    return $got + " " + strings.join($seen, ",");
}

# A reused socket the server closed while idle fails before any reply byte: an
# idempotent request (or one with an Idempotency-Key) is resent once on a new
# connection; a POST is not, since the server may already have acted on it.
func testExchangeResendsOnStaleKeepAlive() {
    testing.assertEqual(staleExchange("GET", {}, 2), "two GET /a HTTP/1.1,GET /b HTTP/1.1");
    testing.assertEqual(staleExchange("DELETE", {}, 2), "two GET /a HTTP/1.1,DELETE /b HTTP/1.1");
    testing.assertEqual(
        staleExchange("POST", {"Idempotency-Key": "k1"}, 2),
        "two GET /a HTTP/1.1,POST /b HTTP/1.1");
    # Seen closed before anything was written, so a POST is safe there too.
    testing.assertEqual(staleExchange("POST", {}, 2), "two GET /a HTTP/1.1,POST /b HTTP/1.1");
}

# serveDropped answers the first request of a connection and drops the second
# after reading it; with `again`, a second connection gets one answer.
func serveDropped(listener as net.Listener, again as bool) {
    def seen as list of string init [];
    def reply as bytes init encoding.encode(
        "utf-8",
        "HTTP/1.1 200 OK\r\nContent-Length: 3\r\n\r\ntwo");
    def c as net.Conn init net.accept($listener);
    $seen[] = requestLine($c);
    net.writeBytes($c, $reply);
    $seen[] = requestLine($c);
    net.close($c);
    if ($again) {
        $c = net.accept($listener);
        $seen[] = requestLine($c);
        net.writeBytes($c, $reply);
        net.close($c);
    }
    return $seen;
}

# requestLine reads one request and returns its method.
func requestLine(c as net.Conn) {
    return strings.split(encoding.decode("utf-8", readRequest($c)), " ")[0];
}

# droppedExchange is the outcome of a `method` request the server drops unanswered
# on a reused connection, and the methods the server saw.
func droppedExchange(method as string, again as bool) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of list of string init spawn {
        return serveDropped($listener, $again);
    };
    def s as Session init connect("http://" + $addr, defaultOptions());
    $s = exchange($s, "GET", "/", {}, "").session;
    def got as string init "";
    try {
        $got = exchange($s, $method, "/", {}, "").response.body;
    } catch (e) {
        $got = $e.kind;
    }
    def seen as list of string init task.wait($server);
    net.close($listener);
    return $got + " " + strings.join($seen, ",");
}

# A reused connection dropped after the request went out: the server may have
# acted on it, so only an idempotent request is sent again.
func testExchangeResendsAfterADrop() {
    testing.assertEqual(droppedExchange("GET", true), "two GET,GET,GET");
    testing.assertEqual(droppedExchange("POST", false), "net GET,POST");
}

# A fresh connection that closes without a reply is not retried: only a reused
# socket can be stale.
func testExchangeFreshCloseNotRetried() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        net.close(net.accept($listener));
        serveOnce($listener, "", false);
    };
    # A session whose socket is gone: exchange dials a fresh one, which the
    # server then closes unanswered.
    def s as Session init connect("http://" + $addr, defaultOptions());
    $s.open = false;
    net.close($s.conn);
    def got as string init "no error";
    try {
        exchange($s, "GET", "/", {}, "");
    } catch (e) {
        $got = $e.kind;
    }
    task.wait($server);
    net.close($listener);
    testing.assertEqual($got, "net");
}

# ---- sendBytes, Options.tlsOptions and the cap rule (M29.43) ----

# readRequest reads one request, its head and its Content-Length body, off `c`
# and returns it raw.
func readRequest(c as net.Conn) {
    def buf as bytes init net.readBytes($c, 4096);
    while (headerEnd($buf) < 0) {
        def more as bytes init net.readBytes($c, 4096);
        if (len($more) == 0) {
            throw Error{kind: "closed", message: "client closed before its request ended"};
        }
        $buf = binary.concat($buf, $more);
    }
    def hend as int init headerEnd($buf);
    def headers as map of string to string init parseHeaders(strings.split(
        bytesToStr($buf, 0, $hend),
        "\r\n"));
    def n as int init 0;
    if (maps.has($headers, "content-length")) {
        $n = convert.toInt($headers["content-length"]);
    }
    def end as int init $hend + 4 + $n;
    while (len($buf) < $end) {
        $buf = binary.concat($buf, net.readBytes($c, 4096));
    }
    return $buf[0..$end];
}

# serveSeq answers one connection per entry of `heads`: an empty entry echoes
# the request body in a 200, any other is written as the whole reply. Returns
# each request's request line.
func serveSeq(listener as net.Listener, heads as list of string) {
    def lines as list of string init [];
    for (def h in $heads) {
        def c as net.Conn init net.accept($listener);
        def raw as bytes init readRequest($c);
        def hend as int init headerEnd($raw);
        $lines[] = strings.split(bytesToStr($raw, 0, $hend), "\r\n")[0];
        if ($h == "") {
            def start as int init $hend + 4;
            def body as bytes init $raw[$start..len($raw)];
            def head as string init "HTTP/1.1 200 OK\r\nContent-Length: {len($body)}\r\n\r\n";
            net.writeBytes($c, binary.concat(encoding.encode("utf-8", $head), $body));
        } else {
            net.writeBytes($c, encoding.encode("utf-8", $h));
        }
        net.close($c);
    }
    return $lines;
}

# BINARY is a body no UTF-8 decoder accepts: NUL, 0xff, a lone continuation
# byte and a CRLF CRLF that must not end anything.
def const BINARY as string init "00ff800d0a0d0a41fe";

func testSendBytesRoundTripsBinary() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of list of string init spawn {
        return serveSeq($listener, [""]);
    };
    def body as bytes init encoding.fromText("hex", BINARY);
    def r as BytesResponse init sendBytes(
        "POST",
        "http://" + $addr + "/up",
        {"Content-Type": "application/octet-stream"},
        $body,
        defaultOptions());
    def lines as list of string init task.wait($server);
    net.close($listener);
    testing.assertEqual($r.status, 200);
    testing.assertEqual(encoding.toText("hex", $r.body), BINARY);
    testing.assertEqual($lines, ["POST /up HTTP/1.1"]);
}

# A 503 is retried, the 307 that follows is followed with method and body,
# and the final binary answer is returned raw.
func testSendBytesRetriesAndRedirects() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of list of string init spawn {
        return serveSeq(
            $listener,
            [
                "HTTP/1.1 503 Busy\r\nContent-Length: 0\r\n\r\n",
                "HTTP/1.1 307 Again\r\nLocation: /next\r\nContent-Length: 0\r\n\r\n",
                ""
            ]);
    };
    def o as Options;
    $o.maxRetries = 1;
    $o.maxRedirects = 1;
    $o.backoffMs = 1;
    def r as BytesResponse init sendBytes(
        "PUT",
        "http://" + $addr + "/first",
        {},
        encoding.fromText("hex", BINARY),
        $o);
    def lines as list of string init task.wait($server);
    net.close($listener);
    testing.assertEqual($r.status, 200);
    testing.assertEqual(encoding.toText("hex", $r.body), BINARY);
    testing.assertEqual(
        $lines,
        ["PUT /first HTTP/1.1", "PUT /first HTTP/1.1", "PUT /next HTTP/1.1"]);
}

# optionsError runs send with `o` against a closed port and returns the
# error's kind and message: the options are refused before any dial.
func optionsError(o as Options) {
    try {
        send("GET", "http://127.0.0.1:1/", {}, "", $o);
    } catch (e) {
        return $e.kind + ": " + $e.message;
    }
    return "no error";
}

func testOptionsCapRule() {
    def o as Options;
    $o.maxBytes = -1;
    testing.assertEqual(
        optionsError($o),
        "http: http: Options.maxBytes must be >= 0 " +
            "(0 = the 64 MiB default, math.MAX_INT = unlimited), got -1");
    $o.maxBytes = 0;
    $o.timeoutMs = -5;
    testing.assertContains(optionsError($o), "Options.timeoutMs must be >= 0");
    $o.timeoutMs = 0;
    $o.maxRetries = -1;
    testing.assertContains(optionsError($o), "Options.maxRetries must be >= 0");
    # the limits as the wire code takes them
    def lim as Limits init limitsOf(defaultOptions());
    testing.assertEqual($lim.timeoutMs, DEFAULT_TIMEOUT_MS);
    testing.assertEqual($lim.limit, MAX_BODY_BYTES);
    $o.maxRetries = 0;
    $o.timeoutMs = math.MAX_INT;
    $o.maxBytes = math.MAX_INT;
    $lim = limitsOf($o);
    testing.assertEqual($lim.timeoutMs, 0);
    testing.assertEqual($lim.limit, -1);
}

# No idle timeout (math.MAX_INT) still completes a request.
func testTimeoutMaxIntIsNone() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of list of string init spawn {
        return serveSeq($listener, [""]);
    };
    def o as Options;
    $o.timeoutMs = math.MAX_INT;
    def r as Response init send("POST", "http://" + $addr + "/", {}, "hi", $o);
    task.wait($server);
    net.close($listener);
    testing.assertEqual($r.body, "hi");
}

# A private CA and a certificate it signed for 127.0.0.1 (EC P-256, valid
# until 2126), shared with oauth_test.j.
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

# serveTlsOk answers `count` requests on a TLS server with "ok".
func serveTlsOk(srv as httpd.Server, count as int) {
    for (def i in 0..$count) {
        httpd.respond(httpd.accept($srv), 200, "ok");
    }
    return null;
}

# The private CA in tlsOptions.caCert authenticates the server; the zero
# options (the system roots) refuse it.
func testTlsOptionsCaCert() {
    def opts as httpd.Options;
    $opts.certPem = encoding.encode("utf-8", TEST_LEAF);
    $opts.keyPem = encoding.encode("utf-8", TEST_LEAF_KEY);
    def srv as httpd.Server init httpd.listen("127.0.0.1:0", $opts);
    defer httpd.shutdown($srv);
    def server as task of null init spawn {
        return serveTlsOk($srv, 2);
    };
    def url as string init "https://" + httpd.address($srv) + "/";
    def reason as string init "no error";
    try {
        send("GET", $url, {}, "", defaultOptions());
    } catch (e) {
        def ne as net.NetError init $e;
        $reason = $ne.reason;
    }
    testing.assertEqual($reason, "tls");
    def o as Options;
    $o.tlsOptions.caCert = encoding.encode("utf-8", TEST_CA);
    testing.assertEqual(send("GET", $url, {}, "", $o).body, "ok");
    def none as bytes;
    testing.assertEqual(len(sendBytes("GET", $url, {}, $none, $o).body), 2);
    task.wait($server);
}

# ---- streaming responses (M30.9) ----

# serveFrames accepts one connection, reads the request, writes each frame
# with `pauseMs` between them, and closes. Returns the request, raw.
func serveFrames(listener as net.Listener, frames as list of string, pauseMs as int) {
    def c as net.Conn init net.accept($listener);
    def req as bytes init readRequest($c);
    for (def f in $frames) {
        time.sleep(time.fromMilliseconds($pauseMs));
        try {
            net.writeBytes($c, encoding.encode("utf-8", $f));
        } catch (e) {
            # The client closed early: nothing left to write to.
            break;
        }
    }
    net.close($c);
    return $req;
}

# serveHeld accepts one connection, reads the request, writes `frames`, and
# keeps the connection open until `release` says so.
func serveHeld(listener as net.Listener, frames as list of string, release as channel of bool) {
    def c as net.Conn init net.accept($listener);
    readRequest($c);
    try {
        for (def f in $frames) {
            net.writeBytes($c, encoding.encode("utf-8", $f));
        }
    } catch (e) { # lint-disable: L103
        # the client closed early
    }
    channel.recvTimeout($release, 30000);
    net.close($c);
}

# StreamRun is what a streamed read saw: the status, each piece, and the error
# kind it ended with ("" when it ended with done).
def struct StreamRun {
    status as int,
    pieces as list of string,
    kind as string
};

# streamRun opens a stream to a server writing `frames` and reads it to the end.
func streamRun(method as string, frames as list of string, o as Options) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of bytes init spawn {
        return serveFrames($listener, $frames, 20);
    };
    def run as StreamRun init StreamRun{status: 0, pieces: [], kind: ""};
    try {
        def s as Stream init openStream($method, "http://" + $addr + "/", {}, "", $o);
        $run.status = $s.status;
        while (true) {
            def r as StreamRead init readStream($s);
            $s = $r.stream;
            if ($r.done) {
                testing.assertEqual(len($r.data), 0);
                testing.assertTrue($s.done);
                break;
            }
            testing.assertTrue(len($r.data) > 0);
            $run.pieces[] = encoding.decode("utf-8", $r.data);
        }
    } catch (e) {
        $run.kind = $e.kind;
    }
    task.wait($server);
    net.close($listener);
    return $run;
}

func joined(run as StreamRun) {
    return strings.join($run.pieces, "");
}

def const CHUNKED_HEAD as string init "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n";

# Chunked framing: one chunk a read, as each arrives; a size line, its CRLF and
# a chunk's data split across reads (a CR and its LF in two writes) still frame.
func testStreamChunked() {
    def a as StreamRun init streamRun(
        "GET",
        [CHUNKED_HEAD, "5\r\nhello\r\n", "6\r\n world\r\n", "0\r\n\r\n"],
        defaultOptions());
    testing.assertEqual($a.kind, "");
    testing.assertEqual($a.status, 200);
    testing.assertEqual($a.pieces, ["hello", " world"]);
    def b as StreamRun init streamRun(
        "GET",
        [
            CHUNKED_HEAD + "5\r",
            "\nhel",
            "lo\r",
            "\n3;ext=1\r\nabc\r\n0\r\n",
            "X-Trailer: t\r\n",
            "\r\n"
        ],
        defaultOptions());
    testing.assertEqual($b.kind, "");
    testing.assertEqual(joined($b), "helloabc");
}

# A chunk over 64 KiB comes back in pieces of at most 64 KiB.
func testStreamBigChunkInPieces() {
    def big as string init strings.replicate("x", 200000);
    def run as StreamRun init streamRun(
        "GET",
        [CHUNKED_HEAD + "30d40\r\n" + $big + "\r\n0\r\n\r\n"],
        defaultOptions());
    testing.assertEqual($run.kind, "");
    testing.assertEqual(joined($run), $big);
    for (def p in $run.pieces) {
        testing.assertTrue(len($p) <= 65536);
    }
}

# Content-Length framing stops at the length; a close ends a body without one.
func testStreamLengthAndClose() {
    def a as StreamRun init streamRun(
        "GET",
        ["HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nabc", "defg", "hijEXTRA"],
        defaultOptions());
    testing.assertEqual($a.kind, "");
    testing.assertEqual(joined($a), "abcdefghij");
    def b as StreamRun init streamRun(
        "GET",
        ["HTTP/1.1 200 OK\r\n\r\nab", "cd", "ef"],
        defaultOptions());
    testing.assertEqual($b.kind, "");
    testing.assertEqual(joined($b), "abcdef");
}

# The status and headers are there before the body is read: a 404 is a normal
# stream. A HEAD answer, a 204 and a zero length have no body: done at once.
func testStreamStatusAndBodiless() {
    def a as StreamRun init streamRun(
        "GET",
        ["HTTP/1.1 404 Not Found\r\nContent-Length: 4\r\n\r\nnope"],
        defaultOptions());
    testing.assertEqual($a.status, 404);
    testing.assertEqual(joined($a), "nope");
    def b as StreamRun init streamRun(
        "HEAD",
        ["HTTP/1.1 200 OK\r\nContent-Length: 99\r\n\r\n"],
        defaultOptions());
    testing.assertEqual($b.kind, "");
    testing.assertEqual($b.pieces, []);
    def c as StreamRun init streamRun("GET", ["HTTP/1.1 204 No Content\r\n\r\n"], defaultOptions());
    testing.assertEqual($c.status, 204);
    testing.assertEqual($c.pieces, []);
    def d as StreamRun init streamRun(
        "GET",
        ["HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"],
        defaultOptions());
    testing.assertEqual($d.pieces, []);
}

# A body cut short is kind "closed"; bad chunk framing is kind "http".
func testStreamCutAndMalformed() {
    def cut as list of string init ["HTTP/1.1 200 OK\r\nContent-Length: 9\r\n\r\nabc"];
    testing.assertEqual(streamRun("GET", $cut, defaultOptions()).kind, "closed");
    testing.assertEqual(
        streamRun("GET", [CHUNKED_HEAD + "5\r\nab"], defaultOptions()).kind,
        "closed");
    testing.assertEqual(
        streamRun("GET", [CHUNKED_HEAD + "5\r\nhello"], defaultOptions()).kind,
        "closed");
    testing.assertEqual(
        streamRun("GET", [CHUNKED_HEAD + "5\r\nhelloXX\r\n0\r\n\r\n"], defaultOptions()).kind,
        "http");
    testing.assertEqual(streamRun("GET", [CHUNKED_HEAD + "zz\r\n"], defaultOptions()).kind, "http");
    testing.assertEqual(
        streamRun("GET", [CHUNKED_HEAD + "5\nhello\r\n"], defaultOptions()).kind,
        "http");
}

# The body cap bounds the whole stream: a Content-Length over it fails on the
# first read (the status is already there, no body byte delivered), a chunk
# size as it arrives, a close-delimited body as it passes it. A chunk size
# line past 8 KiB is a cap too.
func testStreamCaps() {
    def o as Options;
    $o.maxBytes = 10;
    def over as StreamRun init streamRun(
        "GET",
        ["HTTP/1.1 503 Busy\r\nContent-Length: 11\r\n\r\n01234567890"],
        $o);
    testing.assertEqual($over.kind, "limit");
    testing.assertEqual($over.status, 503);
    testing.assertEqual($over.pieces, []);
    def a as StreamRun init streamRun(
        "GET",
        [CHUNKED_HEAD + "8\r\n12345678\r\n", "8\r\n12345678\r\n0\r\n\r\n"],
        $o);
    testing.assertEqual($a.kind, "limit");
    testing.assertEqual($a.pieces, ["12345678"]);
    testing.assertEqual(
        streamRun("GET", ["HTTP/1.1 200 OK\r\n\r\n123456", "7890X"], $o).kind,
        "limit");
    testing.assertEqual(
        streamRun("GET", [CHUNKED_HEAD + strings.replicate("0", 9000) + "1\r\n"], $o).kind,
        "limit");
    $o.maxBytes = 10;
    testing.assertEqual(
        streamRun("GET", ["HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\n0123456789"], $o).kind,
        "");
}

# The idle timeout bounds each read: a stream stalled past it is "timeout".
func testStreamIdleTimeout() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def release as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveHeld($listener, [CHUNKED_HEAD + "1\r\na\r\n"], $release);
    };
    def o as Options;
    $o.timeoutMs = 150;
    def got as list of string init [];
    def kind as string init "";
    try {
        def s as Stream init openStream("GET", "http://" + $addr + "/", {}, "", $o);
        while (true) {
            def r as StreamRead init readStream($s);
            $s = $r.stream;
            if ($r.done) {
                break;
            }
            $got[] = encoding.decode("utf-8", $r.data);
        }
    } catch (e) {
        $kind = $e.kind;
    }
    channel.send($release, true);
    task.wait($server);
    net.close($listener);
    testing.assertEqual($kind, "timeout");
}

# Closing a stream from another task ends a read blocked on it with "closed";
# closeStream after that, or twice, is safe.
func testStreamClosedFromAnotherTask() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def release as channel of bool init channel.make(1);
    def server as task of null init spawn {
        serveHeld($listener, [CHUNKED_HEAD + "2\r\nhi\r\n"], $release);
    };
    def s as Stream init openStream("GET", "http://" + $addr + "/", {}, "", defaultOptions());
    def r as StreamRead init readStream($s);
    $s = $r.stream;
    testing.assertEqual(encoding.decode("utf-8", $r.data), "hi");
    def shared as Stream init $s;
    # The server sends nothing more, so the read blocks until the close. The
    # pause aims the close at a read already blocked; a close that lands first
    # ends the read with "closed" all the same.
    def closer as task of null init spawn {
        time.sleep(time.fromMilliseconds(100));
        closeStream($shared);
    };
    def kind as string init "";
    try {
        readStream($s);
    } catch (e) {
        $kind = $e.kind;
    }
    task.wait($closer);
    closeStream($s);
    closeStream($s);
    channel.send($release, true);
    task.wait($server);
    net.close($listener);
    testing.assertEqual($kind, "closed");
}

# The request goes out as `send` writes it, with its body.
func testStreamSendsRequest() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of bytes init spawn {
        return serveFrames($listener, ["HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok"], 0);
    };
    def s as Stream init openStream(
        "POST",
        "http://" + $addr + "/v1/chat",
        {"Content-Type": "application/json"},
        '{"stream":true}',
        defaultOptions());
    closeStream($s);
    def req as string init encoding.decode("utf-8", task.wait($server));
    testing.assertTrue(strings.startsWith($req, "POST /v1/chat HTTP/1.1\r\n"));
    testing.assertContains($req, "Content-Length: 15\r\n");
    testing.assertTrue(strings.endsWith($req, "\r\n\r\n\{\"stream\":true\}"));
}

func streamWithRetries() {
    def o as Options;
    $o.maxRetries = 1;
    openStream("GET", "http://127.0.0.1:1/", {}, "", $o);
}

func streamWithRedirects() {
    def o as Options;
    $o.maxRedirects = 1;
    openStream("GET", "http://127.0.0.1:1/", {}, "", $o);
}

# openStream follows no redirects and makes no retries: asking for them is an
# error, not a silent no.
func testStreamRefusesPolicyOptions() {
    testing.assertThrows("streamWithRetries", "http");
    testing.assertThrows("streamWithRedirects", "http");
}

# ---- streaming request bodies (M30.10) ----

# scratchFile writes `data` to a new file in the temp directory.
func scratchFile(data as bytes) {
    def p as string init os.tempDir() + "/http_test_" + encoding.toText("hex", crypto.randBytes(8));
    fs.writeBytes($p, $data);
    return $p;
}

# echoed sends parts to a server that echoes the body and returns the request
# head and the echoed body.
func echoed(parts as list of multipart.BodyPart, headers as map of string to string) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of list of string init spawn {
        def c as net.Conn init net.accept($listener);
        def raw as bytes init readRequest($c);
        def hend as int init headerEnd($raw);
        def start as int init $hend + 4;
        def body as bytes init $raw[$start..len($raw)];
        def head as string init "HTTP/1.1 200 OK\r\nContent-Length: {len($body)}\r\n\r\n";
        net.writeBytes($c, binary.concat(encoding.encode("utf-8", $head), $body));
        net.close($c);
        return [bytesToStr($raw, 0, $hend)];
    };
    def r as Response init sendParts(
        "PUT",
        "http://" + $addr + "/u",
        $headers,
        $parts,
        defaultOptions());
    def head as list of string init task.wait($server);
    net.close($listener);
    return [$head[0], $r.body];
}

# A file goes out whole with its size as Content-Length, no chunked encoding.
func testSendFile() {
    def text as string init strings.replicate("0123456789abcdef", 200000) + "end";
    def p as string init scratchFile(encoding.encode("utf-8", $text));
    defer fs.remove($p);
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of list of string init spawn {
        return serveSeq($listener, [""]);
    };
    def r as Response init sendFile("PUT", "http://" + $addr + "/f", {}, $p, defaultOptions());
    task.wait($server);
    net.close($listener);
    testing.assertEqual($r.status, 200);
    testing.assertEqual($r.body, $text);
}

# Data and file pieces go out in order; Content-Length is their sum.
func testSendParts() {
    def p as string init scratchFile(encoding.encode("utf-8", "FILE"));
    defer fs.remove($p);
    def none as bytes;
    def parts as list of multipart.BodyPart init [
        multipart.BodyPart{data: encoding.encode("utf-8", "head-"), path: ""},
        multipart.BodyPart{data: $none, path: $p},
        multipart.BodyPart{data: encoding.encode("utf-8", "-tail"), path: ""}
    ];
    def got as list of string init echoed($parts, {"Content-Type": "text/plain"});
    testing.assertTrue(strings.endsWith($got[0], "\r\nContent-Length: 14"));
    testing.assertFalse(strings.contains(strings.lower($got[0]), "transfer-encoding"));
    testing.assertEqual($got[1], "head-FILE-tail");
}

# multipart.buildParts' pieces make a form body multipart.parse reads back.
func testSendPartsMultipart() {
    def p as string init scratchFile(encoding.encode("utf-8", "file body\r\nline 2"));
    defer fs.remove($p);
    def form as multipart.Streamed init multipart.buildParts([
        multipart.field("purpose", "upload"),
        multipart.fileFrom("file", "a.txt", "text/plain", $p),
        multipart.file("mem", "b.txt", "text/plain", encoding.encode("utf-8", "in memory"))
    ]);
    def got as list of string init echoed($form.parts, {"Content-Type": $form.contentType});
    def back as list of multipart.Part init multipart.parse(
        $form.contentType,
        encoding.encode("utf-8", $got[1]));
    testing.assertEqual(len($back), 3);
    testing.assertEqual(multipart.text($back[0]), "upload");
    testing.assertEqual($back[1].filename, "a.txt");
    testing.assertEqual(multipart.text($back[1]), "file body\r\nline 2");
    testing.assertEqual(multipart.text($back[2]), "in memory");
}

func fromDirectory() {
    sendFile("PUT", "http://127.0.0.1:1/", {}, os.tempDir(), defaultOptions());
}

func fromMissing() {
    sendFile(
        "PUT",
        "http://127.0.0.1:1/",
        {},
        os.tempDir() + "/no-such-file-http-test",
        defaultOptions());
}

func fromBoth() {
    def parts as list of multipart.BodyPart init [
        multipart.BodyPart{data: encoding.encode("utf-8", "x"), path: os.tempDir()}
    ];
    sendParts("PUT", "http://127.0.0.1:1/", {}, $parts, defaultOptions());
}

func fromFileWithRetries() {
    def o as Options;
    $o.maxRetries = 2;
    sendFile("PUT", "http://127.0.0.1:1/", {}, "/dev/null", $o);
}

# Only a regular file is sent (checked before connecting: port 1 is never
# dialled); a part sets data or path, not both; no retries.
func testSendFileRefusals() {
    testing.assertThrows("fromDirectory", "http");
    testing.assertThrows("fromMissing", "http");
    testing.assertThrows("fromBoth", "http");
    testing.assertThrows("fromFileWithRetries", "http");
    def fifo as string init os.tempDir() + "/http_test_fifo_" +
        encoding.toText("hex", crypto.randBytes(8));
    fs.mkfifo($fifo);
    defer fs.remove($fifo);
    def kind as string init "";
    try {
        sendFile("PUT", "http://127.0.0.1:1/", {}, $fifo, defaultOptions());
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "http");
}

# changedRun sends a 32 MiB file to a server that, once the head is in (the
# client then blocked writing into full socket buffers), grows or truncates
# the file, then drains the connection. Returns the error kind and message.
func changedRun(grow as bool) {
    def p as string init scratchFile(encoding.encode("utf-8", strings.replicate("x", 33554432)));
    defer fs.remove($p);
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        def c as net.Conn init net.accept($listener);
        def buf as bytes init net.readBytes($c, 4096);
        while (headerEnd($buf) < 0) {
            $buf = binary.concat($buf, net.readBytes($c, 4096));
        }
        if ($grow) {
            fs.appendString($p, "more");
        } else {
            fs.writeString($p, "");
        }
        try {
            while (len(net.readBytes($c, 65536)) > 0) {
                continue;
            }
        } catch (e) {
            # a reset when the client gives up: drained either way
            net.close($c);
            return;
        }
        net.close($c);
    };
    def got as string init "no error";
    try {
        sendFile("PUT", "http://" + $addr + "/", {}, $p, defaultOptions());
    } catch (e) {
        $got = $e.kind + ": " + $e.message;
    }
    task.wait($server);
    net.close($listener);
    return $got;
}

# A file that grows or shrinks while it is sent is an error.
func testSendFileChangedSize() {
    testing.assertTrue(strings.startsWith(changedRun(true), "http: http: file changed size"));
    testing.assertTrue(strings.startsWith(changedRun(false), "http: http: file changed size"));
}

# pieceBytes bounds each read below 64 KiB, under every framing.
func testStreamPieceBytes() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of bytes init spawn {
        return serveFrames($listener, [CHUNKED_HEAD + "a\r\n0123456789\r\n0\r\n\r\n"], 0);
    };
    def s as Stream init openStream("GET", "http://" + $addr + "/", {}, "", defaultOptions());
    $s.pieceBytes = 4;
    def pieces as list of string init [];
    while (true) {
        def r as StreamRead init readStream($s);
        $s = $r.stream;
        if ($r.done) {
            break;
        }
        $pieces[] = encoding.decode("utf-8", $r.data);
    }
    task.wait($server);
    net.close($listener);
    testing.assertEqual($pieces, ["0123", "4567", "89"]);
}

# A pieceBytes outside 0 to 65536 is refused, not clamped to 64 KiB, before
# anything is read: the stream is still usable once it is fixed.
func testStreamPieceBytesOutOfRange() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of bytes init spawn {
        return serveFrames($listener, [CHUNKED_HEAD + "2\r\nok\r\n0\r\n\r\n"], 0);
    };
    def o as Options init defaultOptions();
    $o.timeoutMs = 2000; # a read that should not happen fails, not hangs
    def s as Stream init openStream("GET", "http://" + $addr + "/", {}, "", $o);
    for (def bad in [-1, 65537]) {
        $s.pieceBytes = $bad;
        def kind as string init "";
        try {
            readStream($s);
        } catch (e) {
            $kind = $e.kind;
            testing.assertContains($e.message, "pieceBytes must be 0 to 65536");
        }
        testing.assertEqual($kind, "http");
    }
    $s.pieceBytes = 65536;
    def r as StreamRead init readStream($s);
    testing.assertEqual(encoding.decode("utf-8", $r.data), "ok");
    $s = $r.stream;
    while (not $r.done) {
        $r = readStream($s);
        $s = $r.stream;
    }
    task.wait($server);
    net.close($listener);
}

# ---- W-1: a failed write retires the session socket ----

# serveStalled answers the first request on its first connection, then stops
# reading it, so a large upload stalls; it returns the request line read on
# the next connection ("" when there is none).
func serveStalled(listener as net.Listener) {
    def first as net.Conn init net.accept($listener);
    readRequest($first);
    net.writeBytes(
        $first,
        encoding.encode("utf-8", "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok"));
    try {
        def second as net.Conn init net.accept($listener);
        def raw as bytes init readRequest($second);
        net.writeBytes(
            $second,
            encoding.encode("utf-8", "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok"));
        net.close($second);
        net.close($first);
        return strings.split(bytesToStr($raw, 0, headerEnd($raw)), "\r\n")[0];
    } catch (e) { # lint-disable: L103
        # the client never came back: the listener was closed
    }
    net.close($first);
    return "";
}

# A write that times out halfway through a body leaves the rest of the request
# unsent: the next exchange must not reuse that socket (its request would land
# in the middle of the body, credentials and all), but dial a new one.
func testFailedWriteClosesSessionSocket() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of string init spawn {
        return serveStalled($listener);
    };
    def o as Options init defaultOptions();
    $o.timeoutMs = 300;
    def s as Session init connect("http://" + $addr + "/", $o);
    def x as Exchange init exchange($s, "GET", "/a", {}, "");
    $s = $x.session;
    def kind as string init "none";
    try {
        exchange($s, "PUT", "/b", {}, strings.replicate("A", 64000000));
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "timeout");
    def status as int init 0;
    try {
        $x = exchange($s, "GET", "/c", {"Authorization": "Bearer t"}, "");
        $status = $x.response.status;
    } catch (e) {
        $status = -1;
    }
    net.close($listener);
    testing.assertEqual(task.wait($server), "GET /c HTTP/1.1");
    testing.assertEqual($status, 200);
    close($x.session);
}

# ---- W-3: repeated headers are joined once ----

# headersMillis is the fastest of three parseHeaders runs over `n` repeated
# Set-Cookie lines, in milliseconds.
func headersMillis(n as int) as int {
    def lines as list of string init ["HTTP/1.1 200 OK"];
    for (def i in 0..$n) {
        $lines[] = "Set-Cookie: c{$i}=v";
    }
    $lines[] = "X-One: 1";
    def best as int init -1;
    for (def r in 0..3) {
        def t0 as time.Time init time.now();
        def headers as map of string to string init parseHeaders($lines);
        def ms as int init time.milliseconds(time.sub(time.now(), $t0));
        testing.assertTrue(strings.startsWith($headers["set-cookie"], "c0=v, c1=v, c2=v"));
        testing.assertTrue(strings.endsWith($headers["set-cookie"], "c{$n - 1}=v"));
        testing.assertEqual($headers["x-one"], "1");
        if ($best < 0 or $ms < $best) {
            $best = $ms;
        }
    }
    return $best;
}

# 40,000 repeated lines take about 5 s here (15 s in a whole response) when
# each is appended to the joined string; collected in a list and joined once,
# eight times the lines take about eight times as long (64 if quadratic).
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testRepeatedHeadersLinear() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init headersMillis(5000);
        def big as int init headersMillis(40000);
        if ($big < 16 * $small + 100) {
            break;
        }
        $tries[] = "5000 in {$small} ms, 40000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# jarMillis is the fastest of three jarHeader runs over a jar of `n` cookies,
# in milliseconds.
func jarMillis(n as int) as int {
    def jar as map of string to string init {};
    for (def i in 0..$n) {
        $jar = jarAdd($jar, "c{$i}=v; Path=/");
    }
    def best as int init -1;
    for (def r in 0..3) {
        def t0 as time.Time init time.now();
        def h as string init jarHeader($jar);
        def ms as int init time.milliseconds(time.sub(time.now(), $t0));
        testing.assertTrue(strings.startsWith($h, "c0=v; c1=v"));
        testing.assertEqual(len(strings.split($h, "; ")), $n);
        if ($best < 0 or $ms < $best) {
            $best = $ms;
        }
    }
    return $best;
}

# The cookie header of a redirect chain is joined once too.
func testJarHeaderLinear() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init jarMillis(375);
        def big as int init jarMillis(3000);
        if ($big < 16 * $small + 100) {
            break;
        }
        $tries[] = "375 in {$small} ms, 3000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# ---- W-4: the chunks of a chunked body are capped ----

# chunkyServer answers one request with `n` 1-byte chunks.
func chunkyServer(listener as net.Listener, n as int) {
    def c as net.Conn init net.accept($listener);
    readRequest($c);
    def head as string init "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n";
    try {
        net.writeBytes(
            $c,
            encoding.encode("utf-8", $head + strings.replicate("1\r\nx\r\n", $n) + "0\r\n\r\n"));
    } catch (e) { # lint-disable: L103
        # the client gave up first
    }
    net.close($c);
}

func chunkyGet(n as int, maxBytes as int) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init net.address($listener);
    def server as task of null init spawn {
        chunkyServer($listener, $n);
    };
    defer task.wait($server);
    defer net.close($listener);
    def o as Options init defaultOptions();
    $o.maxBytes = $maxBytes;
    return send("GET", "http://" + $addr + "/", {}, "", $o);
}

# A body capped at 16 KiB takes 1024 chunks (one per 16 bytes of the cap, at
# least 1024); one more is a reached limit, however small the data.
func tooManyChunks() {
    chunkyGet(1025, 16384);
}

func testChunkCountCapped() {
    testing.assertThrows("tooManyChunks", "limit");
    testing.assertEqual(len(chunkyGet(1024, 16384).body), 1024);
}

# ---- digest challenges and response heads are read in linear time ----

# A 320 KB quoted nonce took 1.2 s read a character at a time.
func testLongDigestParamLinear() {
    def nonce as string init strings.replicate("a", 320000);
    def t0 as time.Time init time.now();
    def got as ParamValue init paramValue("\"" + $nonce + "\\\"x\", qop=auth", 0);
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(1000));
    testing.assertEqual($got.value, $nonce + "\"x");
    testing.assertEqual(paramValue("tok, x", 0).value, "tok");
    testing.assertEqual(paramValue("\"a\\", 0).value, "a\\");
    testing.assertEqual(paramValue("\"open", 0).value, "open");
}

# readHead resumes its terminator search near the end of what it had, so a
# CRLFCRLF split across reads at any point is still found.
func testHeadTerminatorSplitAcrossReads() {
    def head as string init "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok";
    def at as int init strings.indexOf($head, "\r\n\r\n");
    for (def cut in [$at, $at + 1, $at + 2, $at + 3]) {
        def listener as net.Listener init net.listen("127.0.0.1:0");
        def addr as string init net.address($listener);
        def frames as list of string init [$head[..$cut], $head[$cut..]];
        def server as task of bytes init spawn {
            return serveFrames($listener, $frames, 30);
        };
        def r as Response init request("GET", "http://" + $addr + "/", {}, "");
        task.wait($server);
        net.close($listener);
        testing.assertEqual($r.body, "ok");
    }
}

# ---- sessions: what a reused connection may carry ----

# serveReplies answers the requests of one connection with `replies` in turn, then
# reports whether the client closed it within 10 s.
func serveReplies(c as net.Conn, replies as list of string) as bool {
    defer net.close($c);
    for (def r in $replies) {
        readRequest($c);
        net.writeBytes($c, encoding.encode("iso-8859-1", $r));
    }
    net.setReadDeadline($c, 10000);
    try {
        return len(net.readBytes($c, 1)) == 0;
    } catch (e) {
        return $e.kind == "net";
    }
}

def const OK_REPLY as string init "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok";

# A session is closed on the caller's side and an exchange on it fails: the
# connection it dialed is closed, since the caller cannot reach it.
func testFailedExchangeLeavesNoConnection() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of bool init spawn {
        net.close(net.accept($listener));
        return serveReplies(
            net.accept($listener),
            ["HTTP/1.1 200 OK\r\nContent-Length: 1\r\n\r\nÿ"]);
    };
    def s as Session init connect("http://" + net.address($listener), defaultOptions());
    close($s);
    $s.open = false;
    def got as string init "no error";
    try {
        exchange($s, "GET", "/", {}, "");
    } catch (e) {
        $got = $e.kind;
    }
    testing.assertEqual($got, "http");
    testing.assertTrue(task.wait($server));
    net.close($listener);
    # A request that cannot be built opens none: nothing listens any more, so a
    # dial would be "net".
    try {
        exchange($s, "GET", "/bad path", {}, "");
    } catch (e) {
        $got = $e.message;
    }
    testing.assertContains($got, "request target contains whitespace");
}

# Bytes after a framed body are no answer to the next request, whether they
# came with it or later: the connection is dropped and the next one is new.
func testSurplusBytesRetireTheConnection() {
    def chunked as string init "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n" +
        "2\r\nok\r\n0\r\n\r\n";
    def extra as string init "HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\nEVIL";
    for (def first in [OK_REPLY, $chunked, "HTTP/1.1 204 No Content\r\n\r\n"]) {
        def listener as net.Listener init net.listen("127.0.0.1:0");
        def server as task of bool init spawn {
            def dropped as bool init serveReplies(net.accept($listener), [$first + $extra]);
            serveReplies(net.accept($listener), [OK_REPLY]);
            return $dropped;
        };
        def s as Session init connect("http://" + net.address($listener), defaultOptions());
        def x as Exchange init exchange($s, "GET", "/1", {}, "");
        testing.assertFalse($x.session.open);
        $x = exchange($x.session, "GET", "/2", {}, "");
        testing.assertEqual($x.response.body, "ok");
        testing.assertTrue($x.session.open);
        close($x.session);
        testing.assertTrue(task.wait($server));
        net.close($listener);
    }
}

func testLateSurplusRetiresTheConnection() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def go as channel of bool init channel.make(1);
    def sent as channel of bool init channel.make(1);
    def server as task of null init spawn {
        def c as net.Conn init net.accept($listener);
        readRequest($c);
        net.writeBytes($c, encoding.encode("utf-8", OK_REPLY));
        channel.recvTimeout($go, 10000);
        net.writeBytes(
            $c,
            encoding.encode("utf-8", "HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\nEVIL"));
        channel.send($sent, true);
        serveReplies(net.accept($listener), [OK_REPLY]);
        net.close($c);
    };
    def s as Session init connect("http://" + net.address($listener), defaultOptions());
    def x as Exchange init exchange($s, "GET", "/1", {}, "");
    testing.assertTrue($x.session.open);
    channel.send($go, true);
    channel.recvTimeout($sent, 10000);
    time.sleep(time.fromMilliseconds(IDLE_CHECK_MS + 10));
    # a POST too: nothing of it was sent on the old connection
    $x = exchange($x.session, "POST", "/2", {}, "data");
    testing.assertEqual($x.response.body, "ok");
    close($x.session);
    task.wait($server);
    net.close($listener);
}

# Answers without a body keep the connection.
func testBodilessAnswersKeepTheConnection() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of bool init spawn {
        return serveReplies(
            net.accept($listener),
            [
                "HTTP/1.1 204 No Content\r\n\r\n",
                "HTTP/1.1 304 Not Modified\r\n\r\n",
                "HTTP/1.1 200 OK\r\n\r\n",
                OK_REPLY
            ]);
    };
    def s as Session init connect("http://" + net.address($listener), defaultOptions());
    for (def method in ["DELETE", "GET", "HEAD"]) {
        $s = exchange($s, $method, "/", {}, "").session;
        testing.assertTrue($s.open);
    }
    def x as Exchange init exchange($s, "GET", "/", {}, "");
    testing.assertEqual($x.response.body, "ok");
    close($x.session);
    testing.assertTrue(task.wait($server));
    net.close($listener);
}

# cookieExchange runs one exchange whose answer sets `n` cookies: the jar's size
# or the error kind. The budget is that of the calling task.
func cookieExchange(n as int) {
    def head as list of string init ["HTTP/1.1 200 OK", "Content-Length: 0"];
    for (def i in 0..$n) {
        $head[] = "Set-Cookie: c{$i}=1; Path=/";
    }
    def reply as string init strings.join($head, "\r\n") + "\r\n\r\n";
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of bool init spawn {
        return serveReplies(net.accept($listener), [$reply]);
    };
    def s as Session init connect("http://" + net.address($listener), defaultOptions());
    def got as string init "";
    try {
        def x as Exchange init exchange($s, "GET", "/", {}, "");
        $got = convert.toString(len($x.session.jar));
    } catch (e) {
        $got = $e.kind;
    }
    close($s);
    task.wait($server);
    net.close($listener);
    return $got;
}

# The jar of a session grows without a copy per cookie, and holds at most 3000.
func testExchangeManyCookies() {
    def used as task of int init spawn {
        task.setAllocBudget(4000000000);
        testing.assertEqual(cookieExchange(3000), "3000");
        return task.allocatedBytes();
    };
    def n as int init task.wait($used);
    testing.assertEqual(
        "{$n} bytes, under 20 MB: {$n < 20000000}",
        "{$n} bytes, under 20 MB: true");
    testing.assertEqual(cookieExchange(3001), "limit");
}

# ---- an answer sent before the whole request was read ----

# serveEarly reads one request head and answers 413 without reading the body.
func serveEarly(listener as net.Listener) as null {
    def c as net.Conn init net.accept($listener);
    net.readBytes($c, 4096);
    net.writeBytes(
        $c,
        encoding.encode(
            "utf-8",
            "HTTP/1.1 413 Too Large\r\nConnection: close\r\nContent-Length: 3\r\n\r\nbig"));
    net.close($c);
    return;
}

func testEarlyAnswerIsReturned() {
    def body as string init strings.replicate("x", 16000000);
    def raw as bytes init encoding.encode("utf-8", $body);
    def o as Options;
    for (def how in ["send", "exchange", "stream", "parts"]) {
        def listener as net.Listener init net.listen("127.0.0.1:0");
        def url as string init "http://" + net.address($listener) + "/up";
        def server as task of null init spawn {
            serveEarly($listener);
        };
        def status as int init 0;
        if ($how == "send") {
            $status = send("POST", $url, {}, $body, $o).status;
        } elseif ($how == "exchange") {
            def x as Exchange init exchange(connect($url, $o), "POST", "/up", {}, $body);
            testing.assertFalse($x.session.open);
            $status = $x.response.status;
        } elseif ($how == "stream") {
            def st as Stream init openStream("POST", $url, {}, $body, $o);
            closeStream($st);
            $status = $st.status;
        } else {
            $status = sendParts(
                "POST",
                $url,
                {},
                [multipart.BodyPart{data: $raw, path: ""}],
                $o).status;
        }
        task.wait($server);
        net.close($listener);
        testing.assertEqual("{$how} {$status}", "{$how} 413");
    }
}

# ---- redirects, headers, Digest and Basic ----

# redirected sends `method` to a server that answers with `first` and then,
# when `then` is set, a second request with 200: the method seen then.
func redirected(method as string, first as string) {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of string init spawn {
        return serveSeq($listener, [$first, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"]);
    };
    def o as Options;
    $o.maxRedirects = 1;
    send($method, "http://" + net.address($listener) + "/", {}, "", $o);
    def lines as list of string init task.wait($server);
    net.close($listener);
    return strings.split($lines[1], " ")[0];
}

func testSeeOtherKeepsHead() {
    def see as string init "HTTP/1.1 303 See Other\r\nLocation: /ok\r\nContent-Length: 0\r\n\r\n";
    testing.assertEqual(redirected("HEAD", $see), "HEAD");
    testing.assertEqual(redirected("PUT", $see), "GET");
}

func badLocation() {
    resolveLocation("http://127.0.0.1/a", "http://h:b/");
}

func testMalformedLocation() {
    testing.assertThrows("badLocation", "http");
}

func dupHeader() {
    buildHead(
        "GET",
        parseUrl("http://127.0.0.1/"),
        {"authorization": "Bearer a", "Authorization": "Bearer b"},
        0);
}

# A header is sent once: the verbs' content type replaces the caller's in any
# case, and two keys differing only in case are refused.
func testHeadersDifferingInCase() {
    testing.assertEqual(
        replaceHeader({"content-type": "a", "X": "1"}, "Content-Type", "b"),
        {"X": "1", "Content-Type": "b"});
    testing.assertThrows("dupHeader", "http");
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of string init spawn {
        def c as net.Conn init net.accept($listener);
        defer net.close($c);
        def req as string init encoding.decode("utf-8", readRequest($c));
        net.writeBytes($c, encoding.encode("utf-8", OK_REPLY));
        return $req;
    };
    def url as string init "http://" + net.address($listener) + "/";
    post($url, "application/json", "x", {"content-type": "text/plain"});
    def req as string init strings.lower(task.wait($server));
    net.close($listener);
    testing.assertEqual(len(strings.split($req, "\r\ncontent-type:")), 2);
    testing.assertContains($req, "\r\ncontent-type: application/json\r\n");
}

func longChallenge() {
    pickDigest("Digest nonce=\"" + strings.replicate("\\a", 8200) + "\"");
}

func testDigestChallengeCap() {
    testing.assertThrows("longChallenge", "limit");
    def c as AuthChallenge init pickDigest("Digest nonce=\"a\\\"b\\\\c\", realm=\"r\"");
    testing.assertEqual($c.params["nonce"], "a\"b\\c");
    testing.assertEqual($c.params["realm"], "r");
    # sendDigestAuth reports it instead of returning the 401
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    def t as task of list of string init spawn {
        return digestServer(
            $srv,
            [["401", "Digest nonce=\"" + strings.replicate("a", 17000) + "\"", ""]]);
    };
    def got as string init "";
    try {
        sendDigestAuth(
            "GET",
            "http://" + httpd.address($srv) + "/",
            {},
            "",
            "u",
            "p",
            defaultOptions());
    } catch (e) {
        $got = $e.kind;
    }
    task.wait($t);
    httpd.shutdown($srv);
    testing.assertEqual($got, "limit");
}

func basicColon() {
    basic("a:b", "c");
}

func testBasicRefusesAColonInTheUser() {
    testing.assertThrows("basicColon", "http");
    testing.assertEqual(basic("a", "b:c"), "Basic YTpiOmM=");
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

# A text Response cannot hold the body: the error carries the response.
func testANonUtf8BodyKeepsTheResponse() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def addr as string init "http://" + net.address($listener);
    def t0 as task of null init spawn {
        serveLatin1($listener, "502 Bad Gateway");
    };
    try {
        request("GET", $addr + "/", {}, "");
        throw Error{kind: "missed", message: "a body that is not UTF-8"};
    } catch (e) {
        testing.assertEqual($e.kind, "http");
        testing.assertEqual($e.status, 502);
        testing.assertEqual($e.statusText, "Bad Gateway");
        testing.assertEqual($e.headers["x-id"], "7");
        testing.assertEqual(len($e.body), 1);
    }
    task.wait($t0);
    net.close($listener);
}

# ---- Options.socket and connectOver (M33.17) ----

# SOCKET_NAME is the socket's file name in a test's temporary directory.
def const SOCKET_NAME as string init "/s.sock";

# onSocket is Options sending to the socket at `path`.
func onSocket(path as string) as Options {
    def o as Options;
    $o.socket = "unix:" + $path;
    return $o;
}

# echoRequests answers `count` requests with "METHOD PATH HOST"; "/go" redirects
# to "/done", "/away" to another origin.
func echoRequests(srv as httpd.Server, count as int) {
    for (def i in 0..$count) {
        def r as httpd.Request init httpd.accept($srv);
        def path as string init httpd.path($r);
        if ($path == "/go") {
            httpd.setHeader($r, "Location", "/done");
            httpd.respond($r, 302, "");
        } elseif ($path == "/away") {
            httpd.setHeader($r, "Location", "http://other.invalid/x");
            httpd.respond($r, 302, "");
        } else {
            httpd.respond($r, 200, httpd.method($r) + " " + $path + " " + httpd.header($r, "Host"));
        }
    }
    return null;
}

func testSocketOption() {
    def dir as string init fs.makeTempDir();
    defer fs.removeAll($dir);
    def path as string init $dir + SOCKET_NAME;
    def srv as httpd.Server init httpd.listen("unix:" + $path);
    defer httpd.shutdown($srv);
    def server as task of null init spawn {
        return echoRequests($srv, 7);
    };
    def o as Options init onSocket($path);
    # Nothing listens on the URL's host: it only names the server.
    def url as string init "http://daemon.invalid/v1.47/info";
    testing.assertEqual(send("GET", $url, {}, "", $o).body, "GET /v1.47/info daemon.invalid");

    def st as Stream init openStream("GET", $url, {}, "", $o);
    testing.assertEqual($st.status, 200);
    closeStream($st);

    def s as Session init connect($url, $o);
    testing.assertEqual(exchange($s, "PUT", "/a", {}, "x").response.body, "PUT /a daemon.invalid");
    close($s);

    $o.maxRedirects = 3;
    testing.assertEqual(
        send("GET", "http://daemon.invalid/go", {}, "", $o).body,
        "GET /done daemon.invalid");
    def msg as string init "followed";
    try {
        $o.allowInsecureCrossOriginRedirect = true;
        send("GET", "http://daemon.invalid/away", {}, "", $o);
    } catch (e) {
        $msg = $e.kind + ": " + $e.message;
    }
    testing.assertEqual($msg, "http: http: refused redirect to another origin from Options.socket");
    $o = onSocket($path);
    testing.assertEqual(
        sendParts("POST", $url, {}, [], $o).body,
        "POST /v1.47/info daemon.invalid");
    task.wait($server);
}

func testSocketOptionRefused() {
    for (def bad in ["127.0.0.1:80", "/run/x.sock", "unix:", "unixgram:/run/x.sock"]) {
        def o as Options;
        $o.socket = $bad;
        def msg as string init "accepted " + $bad;
        try {
            send("GET", "http://localhost/", {}, "", $o);
        } catch (e) {
            $msg = $e.kind + ": " + $e.message;
        }
        testing.assertEqual(
            $msg,
            "http: http: Options.socket must be a unix: address (unix:/path)");
    }
}

# TLS over a socket, and over a given connection to it, verifies the URL's host.
func testTlsOverSocket() {
    def opts as httpd.Options;
    $opts.certPem = encoding.encode("utf-8", TEST_LEAF);
    $opts.keyPem = encoding.encode("utf-8", TEST_LEAF_KEY);
    def dir as string init fs.makeTempDir();
    defer fs.removeAll($dir);
    def path as string init $dir + SOCKET_NAME;
    def srv as httpd.Server init httpd.listen("unix:" + $path, $opts);
    defer httpd.shutdown($srv);
    def server as task of null init spawn {
        return serveTlsOk($srv, 2);
    };
    def o as Options init onSocket($path);
    $o.tlsOptions.caCert = encoding.encode("utf-8", TEST_CA);
    testing.assertEqual(send("GET", "https://127.0.0.1/", {}, "", $o).body, "ok");
    def given as Options;
    $given.tlsOptions = $o.tlsOptions;
    def s as Session init connectOver(net.connect("unix:" + $path), "https://127.0.0.1/", $given);
    testing.assertEqual(exchange($s, "GET", "/", {}, "").response.body, "ok");
    close($s);
    task.wait($server);

    def reasons as list of string init [];
    try {
        send("GET", "https://localhost/", {}, "", $o);
    } catch (e) {
        def ne as net.NetError init $e;
        $reasons[] = $ne.reason;
    }
    def c as net.Conn init net.connect("unix:" + $path);
    try {
        connectOver($c, "https://localhost/", $given);
    } catch (e) {
        def ne as net.NetError init $e;
        $reasons[] = $ne.reason;
    }
    net.close($c);
    testing.assertEqual($reasons, ["tls", "tls"]);
}

# CHILD_SERVER answers requests on stdin / stdout, and ends after three.
def const CHILD_SERVER as string init 'n=0
while [ $n -lt 3 ] && read -r method path rest; do
    while read -r line && [ "$line" != "$(printf "\r")" ]; do :; done
    n=$((n + 1))
    printf "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s" $((${#path} + 2)) "$n $path"
done';

func testConnectOverChild() {
    def p as os.Process init os.spawn(["sh", "-c", CHILD_SERVER], os.SpawnOptions{stdio: "conn"});
    def s as Session init connectOver($p.conn, "http://localhost/ignored");
    def bodies as list of string init [];
    for (def path in ["/a", "/bc", "/d"]) {
        def x as Exchange init exchange($s, "GET", $path, {}, "");
        $s = $x.session;
        $bodies[] = $x.response.body;
    }
    testing.assertEqual($bodies, ["1 /a", "2 /bc", "3 /d"]);
    testing.assertEqual(os.wait($p).exitCode, 0);
    # The child is gone: "closed" at once and on every later call, no redial.
    for (def i in 0..2) {
        def got as string init "answered";
        try {
            exchange($s, "GET", "/e", {}, "");
        } catch (e) {
            $got = $e.kind + ": " + $e.message;
        }
        testing.assertEqual(
            $got,
            "closed: http: the connection given to connectOver is closed; make a new one");
    }
    close($s);
}

func testConnectOverRefusesSocket() {
    def none as net.Conn;
    def msg as string init "accepted";
    try {
        connectOver($none, "http://localhost/", onSocket("/run/x.sock"));
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "connectOver takes no Options.socket");
}

# A given connection ends with the answer that says `Connection: close`.
func testConnectOverAfterClose() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    defer net.close($listener);
    def server as task of null init spawn {
        def c as net.Conn init net.accept($listener);
        readRequest($c);
        net.writeBytes(
            $c,
            encoding.encode(
                "utf-8",
                "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"));
        net.close($c);
        return null;
    };
    def s as Session init connectOver(net.connect(net.address($listener)), "http://localhost/");
    $s = exchange($s, "GET", "/", {}, "").session;
    testing.assertFalse($s.open);
    def kind as string init "none";
    try {
        exchange($s, "GET", "/", {}, "");
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "closed");
    task.wait($server);
}

# An `exchange` that failed closed the connection; the next one on the same
# session dials again, also right away.
func testExchangeReopensAfterFailure() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    defer net.close($listener);
    def server as task of null init spawn {
        for (def answer in ["garbage\r\n\r\n", "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok"]) {
            def c as net.Conn init net.accept($listener);
            readRequest($c);
            net.writeBytes($c, encoding.encode("utf-8", $answer));
            net.close($c);
        }
        return null;
    };
    def s as Session init connect("http://" + net.address($listener) + "/");
    def kind as string init "none";
    try {
        exchange($s, "GET", "/", {}, "");
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "http");
    $s.lastUsed = time.now(); # within IDLE_CHECK_MS, so the socket is not looked at
    testing.assertEqual(exchange($s, "POST", "/", {}, "").response.body, "ok");
    task.wait($server);
}

# A response httpd sends in parts, read part by part as it comes.
func testStreamFromHttpd() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($srv);
    def turn as channel of bool init channel.make(0);
    def server as task of null init spawn {
        def req as httpd.Request init httpd.accept($srv);
        def out as httpd.Stream init httpd.respondStream($req, 200, {"X-Kind": "parts"});
        for (def i in 1..4) {
            channel.recv($turn);
            httpd.write($out, "part {$i};");
            httpd.flush($out);
        }
        httpd.close($out);
        return null;
    };
    def st as Stream init openStream("GET", "http://" + httpd.address($srv) + "/", {}, "");
    testing.assertEqual($st.headers["x-kind"], "parts");
    for (def i in 1..4) {
        channel.send($turn, true);
        def part as StreamRead init readStream($st);
        testing.assertEqual(encoding.decode("utf-8", $part.data), "part {$i};");
        $st = $part.stream;
    }
    testing.assertTrue(readStream($st).done);
    task.wait($server);
}

# A reply that was read whole leaves the connection in step, whatever its body:
# exchange refuses one that is not UTF-8 and the session goes on, also over a
# given connection; exchangeBytes returns it.
func testANonTextBodyKeepsTheSession() {
    def png as string init "HTTP/1.1 200 OK\r\nContent-Length: 1\r\n\r\nÿ";
    def none as bytes;
    for (def given in [false, true]) {
        def listener as net.Listener init net.listen("127.0.0.1:0");
        def server as task of bool init spawn {
            return serveReplies(net.accept($listener), [OK_REPLY, $png, OK_REPLY, $png]);
        };
        def url as string init "http://" + net.address($listener);
        def s as Session;
        if ($given) {
            $s = connectOver(net.connect(net.address($listener)), $url);
        } else {
            $s = connect($url);
        }
        $s = exchange($s, "GET", "/1", {}, "").session;
        testing.assertThrowsArgs("exchange", [$s, "GET", "/2", {}, ""], "http");
        def x as Exchange init exchange($s, "GET", "/3", {}, "");
        testing.assertEqual($x.response.body, "ok");
        def b as BytesExchange init exchangeBytes($x.session, "GET", "/4", {}, $none);
        testing.assertEqual(encoding.toText("hex", $b.response.body), "ff");
        close($b.session);
        testing.assertTrue(task.wait($server));
        net.close($listener);
    }
}

# drip accepts one connection, reads the request, then writes `head` and one byte
# every 20 ms until the client leaves.
func drip(listener as net.Listener, head as string) {
    def c as net.Conn init net.accept($listener);
    defer net.close($c);
    try {
        readRequest($c);
        net.writeBytes($c, encoding.encode("utf-8", $head));
        while (true) { # lint-disable: L105
            net.writeBytes($c, encoding.encode("utf-8", "x"));
            time.sleep(time.fromMilliseconds(20));
        }
    } catch (e) { # lint-disable: L103
        # the client closed the connection
    }
}

func drain(s as Stream) {
    while (not $s.done) {
        $s = readStream($s).stream;
    }
}

# deadlineMs ends a call whose every read comes in time: a head, a body, a
# streamed body and a session's exchange that never end.
func testDeadlineBoundsTheWholeCall() {
    def o as Options;
    $o.deadlineMs = 200;
    def body as string init "HTTP/1.1 200 OK\r\nContent-Length: 1000000\r\n\r\n";
    for (def how in ["head", "body", "stream", "session"]) {
        def listener as net.Listener init net.listen("127.0.0.1:0");
        def url as string init "http://" + net.address($listener) + "/";
        def head as string init $body;
        if ($how == "head") {
            $head = "HTTP/1.1 200 ";
        }
        def server as task of null init spawn {
            drip($listener, $head);
        };
        def start as time.Time init time.now();
        match ($how) {
            when "stream" {
                testing.assertThrowsArgs("drain", [openStream("GET", $url, {}, "", $o)], "timeout");
            }
            when "session" {
                def s as Session init connect($url, $o);
                testing.assertThrowsArgs("exchange", [$s, "GET", "/", {}, ""], "timeout");
            }
            else { testing.assertThrowsArgs("send", ["GET", $url, {}, "", $o], "timeout"); }
        }
        testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < 5000);
        task.wait($server);
        net.close($listener);
    }
    $o.deadlineMs = -1;
    testing.assertContains(optionsError($o), "Options.deadlineMs must be >= 0");
}

# The deadline covers the retries and their waits, not each attempt.
func testDeadlineCoversRetries() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of list of string init spawn {
        return serveSeq(
            $listener,
            ["HTTP/1.1 503 Busy\r\nRetry-After: 20\r\nContent-Length: 0\r\n\r\n"]);
    };
    def o as Options;
    $o.maxRetries = 5;
    $o.deadlineMs = 200;
    def url as string init "http://" + net.address($listener) + "/";
    def start as time.Time init time.now();
    testing.assertThrowsArgs("send", ["GET", $url, {}, "", $o], "timeout");
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < 5000);
    task.wait($server);
    net.close($listener);
}

# A session's deadline is one per exchange: it neither runs on through a pause nor
# into the next exchange.
func testDeadlineIsPerExchange() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of bool init spawn {
        return serveReplies(net.accept($listener), [OK_REPLY, OK_REPLY]);
    };
    def o as Options;
    $o.deadlineMs = 400;
    def s as Session init connect("http://" + net.address($listener), $o);
    time.sleep(time.fromMilliseconds(450));
    def first as net.Conn init $s.conn;
    $s = exchange($s, "GET", "/1", {}, "").session;
    time.sleep(time.fromMilliseconds(450));
    $s = exchange($s, "GET", "/2", {}, "").session;
    testing.assertTrue($s.conn == $first);
    close($s);
    testing.assertTrue(task.wait($server));
    net.close($listener);
}

# A chunk-size line starts with the size; blanks may stand before a ";" only.
func testChunkSizeLineIsStrict() {
    testing.assertEqual(chunkSize("1f"), 31);
    testing.assertEqual(chunkSize("1f;a=b"), 31);
    testing.assertEqual(chunkSize("1f \t;a=b"), 31);
    for (def line in [" 5", "5 ", "\t5;a", "5 5;a", ";a", ""]) {
        testing.assertThrowsArgs("chunkSize", [$line], "http");
    }
}

# A capped stream takes as many chunks as a capped whole read.
func testStreamedChunksAreCapped() {
    def o as Options;
    $o.maxBytes = 5000;
    def many as string init CHUNKED_HEAD + strings.replicate("1\r\nx\r\n", MIN_CHUNKS);
    def end as string init "0\r\n\r\n";
    testing.assertEqual(streamRun("GET", [$many + $end], $o).kind, "");
    testing.assertEqual(streamRun("GET", [$many + "1\r\nx\r\n" + $end], $o).kind, "limit");
}

# A redirect that turns a POST into a GET drops the headers of the body with it.
func testARedirectDropsTheBodysHeaders() {
    def kept as map of string to string init withoutContent({
        "content-type": "text/plain",
        "Content-Encoding": "gzip",
        "Accept": "*/*"
    });
    testing.assertEqual($kept, {"Accept": "*/*"});
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def server as task of string init spawn {
        serveSeq(
            $listener,
            ["HTTP/1.1 303 See Other\r\nLocation: /next\r\nContent-Length: 0\r\n\r\n"]);
        def c as net.Conn init net.accept($listener);
        def raw as bytes init readRequest($c);
        net.writeBytes($c, encoding.encode("utf-8", OK_REPLY));
        net.close($c);
        return encoding.decode("utf-8", $raw);
    };
    def o as Options;
    $o.maxRedirects = 1;
    def url as string init "http://" + net.address($listener) + "/";
    send("POST", $url, {"Content-Type": "text/plain", "X-Kept": "1"}, "hi", $o);
    def seen as string init strings.lower(task.wait($server));
    testing.assertTrue(strings.startsWith($seen, "get /next "));
    testing.assertFalse(strings.contains($seen, "content-type"));
    testing.assertContains($seen, "x-kept: 1");
    net.close($listener);
}
