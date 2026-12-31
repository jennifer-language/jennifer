# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# web_test.j - white-box tests for web.j. Run with:
#
#     jennifer test modules/web_test.j
#
# The overlay splices web.j in first, so these tests reach its private helpers
# (splitPath, matchRoute) and the private Match struct by bare identifier, as
# well as the exported registration surface. The serving loop itself is covered
# by the Go integration test (cmd/jennifer/web_test.go) and the demo, since it
# needs a live listener. web.j already `use`s httpd / json / lists /
# maps / strings / convert / uuid, so the overlay only adds testing.
use testing;
use net;
use time;
use binary;
import "./http.j" as http;
import "./sse.j" as sse;

# Dummy handler func values to register as routes / middleware.
func hHome(ctx as Context) {
    return;
}
func hUser(ctx as Context) {
    return;
}

func testSplitPath() {
    testing.assertEqual(len(splitPath("/a/b/")), 2);
    testing.assertEqual(splitPath("/a/b")[0], "a");
    testing.assertEqual(splitPath("/a/b")[1], "b");
    testing.assertEqual(len(splitPath("/")), 0);
    testing.assertEqual(len(splitPath("")), 0);
}

# pathSegments, after matchRoute's collapse of "//" runs, gives the segments
# splitPath gives.
func testPathSegmentsIsSplitPath() {
    for (def p in [
        "",
        "/",
        "a",
        "/a",
        "a/",
        "/a/b/",
        "/a//b",
        "///",
        "//a///7//",
        "/x/y/z",
        "x//"
    ]) {
        def collapsed as string init regex.replace('/+', $p, "/");
        testing.assertEqual(pathSegments($collapsed), splitPath($p));
    }
}

# The root route is not split again per request, and still matches only "/".
func testRootRouteMatchesOnlyTheRoot() {
    def app as App init get(new(), "/", hHome);
    testing.assertEqual(len($app.routes[0].segs), 0);
    testing.assertTrue(matchRoute($app, "GET", "/").found);
    testing.assertTrue(matchRoute($app, "GET", "").found);
    testing.assertFalse(matchRoute($app, "GET", "/a").found);
}

# A Route built without `segs` is split when it is matched, however short its
# pattern: "a" is the one segment "a", not the root.
func testHandBuiltRouteIsSplit() {
    def r as Route init Route{method: "GET", pattern: "a", handler: hHome, segs: []};
    testing.assertTrue(matchPattern($r, ["a"]).found);
    testing.assertFalse(matchPattern($r, []).found);
    def root as Route init Route{method: "GET", pattern: "/", handler: hHome, segs: []};
    testing.assertTrue(matchPattern($root, []).found);
    testing.assertFalse(matchPattern($root, ["a"]).found);
}

func testMatchExact() {
    def app as App init new();
    $app = get($app, "/home", hHome);
    def m as Match init matchRoute($app, "GET", "/home");
    testing.assertTrue($m.found);
}

func testMatchParam() {
    def app as App init new();
    $app = get($app, "/users/:id", hUser);
    def m as Match init matchRoute($app, "GET", "/users/42");
    testing.assertTrue($m.found);
    testing.assertEqual($m.params["id"], "42");
}

func testMultiParam() {
    def app as App init new();
    $app = get($app, "/users/:uid/posts/:pid", hUser);
    def m as Match init matchRoute($app, "GET", "/users/7/posts/99");
    testing.assertEqual($m.params["uid"], "7");
    testing.assertEqual($m.params["pid"], "99");
}

func testMatchWildcard() {
    def app as App init new();
    $app = get($app, "/files/*path", hHome);
    def m as Match init matchRoute($app, "GET", "/files/a/b/c");
    testing.assertTrue($m.found);
    testing.assertEqual($m.params["path"], "a/b/c");
}

func testMatchWildcardPrefixEmpty() {
    def app as App init new();
    $app = get($app, "/files/*path", hHome);
    def m as Match init matchRoute($app, "GET", "/files");
    testing.assertTrue($m.found);
    testing.assertEqual($m.params["path"], "");
}

func testMatchSpaFallback() {
    def app as App init new();
    $app = get($app, "/*path", hHome);
    testing.assertEqual(
        matchRoute($app, "GET", "/deep/nested/page").params["path"],
        "deep/nested/page");
    testing.assertEqual(matchRoute($app, "GET", "/").params["path"], "");
}

func testWildcardPrecedence() {
    def app as App init new();
    $app = get($app, "/files/:id", hHome);
    $app = get($app, "/files/*path", hHome);
    # a single segment matches the specific :id route (registered first)
    def one as Match init matchRoute($app, "GET", "/files/report");
    testing.assertTrue(maps.has($one.params, "id"));
    testing.assertEqual($one.params["id"], "report");
    # a multi-segment path falls through to the wildcard
    def many as Match init matchRoute($app, "GET", "/files/a/b");
    testing.assertTrue(maps.has($many.params, "path"));
    testing.assertEqual($many.params["path"], "a/b");
}

# Routing bounds the path before splitting it: runs of "/" collapse, and a
# path past MAX_PATH_SEGMENTS segments matches nothing, wildcard included.
func testMatchBoundsTheSegments() {
    def app as App init new();
    $app = get($app, "/a/:id", hHome);
    $app = get($app, "/*path", hHome);
    def m as Match init matchRoute($app, "GET", "//a///7//");
    testing.assertEqual($m.params["id"], "7");
    testing.assertTrue(matchRoute($app, "GET", strings.replicate("/", 65536)).found);
    testing.assertTrue(matchRoute($app, "GET", strings.replicate("/x", MAX_PATH_SEGMENTS)).found);
    testing.assertFalse(
        matchRoute($app, "GET", strings.replicate("/x", MAX_PATH_SEGMENTS + 1)).found);
    testing.assertFalse(matchRoute($app, "GET", strings.replicate("/x", 32768)).found);
}

# A route's pattern is split once when it is registered or mounted.
func testRoutesKeepTheirSegments() {
    def sub as App init get(new(), "/deck/:name", hHome);
    def app as App init mount(new(), "/v1/", $sub);
    testing.assertEqual($sub.routes[0].segs, ["deck", ":name"]);
    testing.assertEqual($app.routes[0].segs, ["v1", "deck", ":name"]);
    testing.assertEqual(matchRoute($app, "GET", "/v1/deck/x").params["name"], "x");
    # a Route without segs is still matched from its pattern
    def bare as App init new();
    def r as Route;
    $r.method = "GET";
    $r.pattern = "/a/:id";
    $r.handler = hHome;
    $bare.routes[] = $r;
    testing.assertEqual(matchRoute($bare, "GET", "/a/3").params["id"], "3");
}

func testNoMatchPath() {
    def app as App init new();
    $app = get($app, "/home", hHome);
    def m as Match init matchRoute($app, "GET", "/nope");
    testing.assertFalse($m.found);
}

func testMethodMismatch() {
    def app as App init new();
    $app = get($app, "/home", hHome);
    def m as Match init matchRoute($app, "POST", "/home");
    testing.assertFalse($m.found);
}

func testRegistrationIsImmutable() {
    def app as App init new();
    def grown as App init get($app, "/home", hHome);
    testing.assertEqual(len($app.routes), 0);
    testing.assertEqual(len($grown.routes), 1);
}

func testVerbsSetMethod() {
    def app as App init new();
    $app = post($app, "/a", hHome);
    $app = delete($app, "/b", hHome);
    testing.assertEqual($app.routes[0].method, "POST");
    testing.assertEqual($app.routes[1].method, "DELETE");
}

func testBeforeRegisters() {
    def app as App init new();
    $app = before($app, hHome);
    testing.assertEqual(len($app.middleware), 1);
}

func testNotFoundSets() {
    def app as App init new();
    testing.assertFalse($app.hasNotFound);
    $app = notFound($app, hHome);
    testing.assertTrue($app.hasNotFound);
}

# A route, a middleware and the not-found handler given as func literals are
# stored like named functions; a matched literal runs with what it captured.
func testLiteralHandlers() {
    def seen as list of string init [];
    def tag as string init "users";
    def app as App init new();
    $app = get($app, "/users/:id", func(ctx as Context) {
        throw Error{kind: "seen", message: $tag};
    });
    $app = before($app, func(ctx as Context) as bool {
        return true;
    });
    $app = notFound($app, func(ctx as Context) {
        return;
    });
    testing.assertEqual(len($app.middleware), 1);
    testing.assertTrue($app.hasNotFound);
    def m as Match init matchRoute($app, "GET", "/users/7");
    testing.assertTrue($m.found);
    testing.assertEqual($m.params["id"], "7");
    def ctx as Context;
    try {
        def h as func init $m.handler;
        $h($ctx);
    } catch (e) {
        $seen[] = $e.message;
    }
    testing.assertEqual($seen, ["users"]);
}

# An undefined handler is a parse-time error at the call site (a bare name
# that is not a top-level function), so there is no runtime web.route rejection to
# test - the resolver's own tests cover it.

func testParseCookie() {
    testing.assertEqual(parseCookie("sid=abc; theme=dark", "theme"), "dark");
    testing.assertEqual(parseCookie("sid=abc; theme=dark", "sid"), "abc");
    testing.assertEqual(parseCookie("sid=abc", "sid"), "abc");
    testing.assertEqual(parseCookie("", "sid"), "");
    testing.assertEqual(parseCookie("a=1; b=2", "c"), "");
}

func testFormatSetCookieMinimal() {
    def o as CookieOptions;
    testing.assertEqual(formatSetCookie("sid", "abc", $o), "sid=abc");
}

func testFormatSetCookieFull() {
    def o as CookieOptions;
    $o.path = "/";
    $o.maxAgeSec = 3600;
    $o.httpOnly = true;
    $o.sameSite = "Lax";
    testing.assertEqual(
        formatSetCookie("sid", "abc", $o),
        "sid=abc; Path=/; Max-Age=3600; HttpOnly; SameSite=Lax");
}

func testFormatSetCookieExpire() {
    def o as CookieOptions;
    $o.maxAgeSec = -1;
    $o.secure = true;
    testing.assertEqual(formatSetCookie("sid", "", $o), "sid=; Max-Age=-1; Secure");
}

func testAcceptsGzip() {
    testing.assertTrue(acceptsGzip("gzip, deflate, br"));
    testing.assertTrue(acceptsGzip("gzip"));
    testing.assertFalse(acceptsGzip("deflate, br"));
    testing.assertFalse(acceptsGzip(""));
    # weights, `*` and case
    for (def yes in [
        "GZIP",
        "deflate , gzip;q=0.5",
        "x-gzip",
        "*",
        "br;q=0, *;q=0.1",
        "gzip;q=1.0"
    ]) {
        def took as bool init acceptsGzip($yes);
        testing.assertEqual("{$yes}: {$took}", "{$yes}: true");
    }
    for (def no in [
        "gzip;q=0",
        "gzip ; Q=0.000, br",
        "*;q=0",
        "gzip;q=0, *",
        "identity",
        "notgzip"
    ]) {
        def refused as bool init acceptsGzip($no);
        testing.assertEqual("{$no}: {$refused}", "{$no}: false");
    }
}

func testCsrfValid() {
    def secret as string init "topsecret";
    def rand as string init "sometoken";
    def good as string init $rand + "." + csrfSign($secret, $rand);
    testing.assertTrue(csrfValid($secret, $good));
    testing.assertFalse(csrfValid($secret, $rand + ".deadbeef")); # bad signature
    testing.assertFalse(csrfValid("othersecret", $good)); # wrong secret
    testing.assertFalse(csrfValid($secret, "nodot")); # malformed
    testing.assertFalse(csrfValid($secret, ""));
}

func testParseForm() {
    def f as map of string to string init encoding.parseForm("name=Jane+Doe&city=New%20York&flag=");
    testing.assertEqual($f["name"], "Jane Doe");
    testing.assertEqual($f["city"], "New York");
    testing.assertEqual($f["flag"], "");
    testing.assertEqual(len(encoding.parseForm("")), 0);
}

func testParseBasicAuth() {
    # base64("user:pass") = "dXNlcjpwYXNz"
    def ok as BasicCredentials init parseBasicAuth("Basic dXNlcjpwYXNz");
    testing.assertTrue($ok.present);
    testing.assertEqual($ok.user, "user");
    testing.assertEqual($ok.password, "pass");
    # scheme is case-insensitive
    testing.assertTrue(parseBasicAuth("basic dXNlcjpwYXNz").present);
    # wrong scheme / absent / malformed
    testing.assertFalse(parseBasicAuth("Bearer dXNlcjpwYXNz").present);
    testing.assertFalse(parseBasicAuth("").present);
    testing.assertFalse(parseBasicAuth("Basic !!!not-base64!!!").present);
}

func testParseBearer() {
    testing.assertEqual(parseBearer("Bearer abc.def.ghi"), "abc.def.ghi");
    testing.assertEqual(parseBearer("bearer tok"), "tok");
    testing.assertEqual(parseBearer("Basic dXNlcjpwYXNz"), "");
    testing.assertEqual(parseBearer(""), "");
}

func testCorsRegisters() {
    def app as App init new();
    testing.assertFalse(corsEnabled($app));
    def opts as CorsOptions;
    $opts.allowOrigin = "*";
    $opts.allowMethods = "GET, POST";
    def out as App init cors($app, $opts);
    testing.assertTrue(corsEnabled($out));
    testing.assertEqual($out.cors.allowOrigin, "*");
    # Registration is immutable: the original app is unchanged.
    testing.assertFalse(corsEnabled($app));
}

# M32.20: a negative CORS maxAgeSec is refused by web.cors and, set directly on
# the App, by serveOn, as is a negative allocBudget set directly.
func corsNegativeMaxAge() {
    def opts as CorsOptions;
    $opts.allowOrigin = "*";
    $opts.maxAgeSec = -1;
    cors(new(), $opts);
}
func serveNegativeField(app as App) {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    httpd.shutdown($srv);
    serveOn($app, $srv);
}
func serveNegativeAllocBudget() {
    def app as App init new();
    $app.allocBudget = -1;
    serveNegativeField($app);
}
func serveNegativeCorsMaxAge() {
    def app as App init new();
    $app.cors.allowOrigin = "*";
    $app.cors.maxAgeSec = -60;
    serveNegativeField($app);
}
func testNegativeCorsMaxAgeAndBudgetThrow() {
    testing.assertThrows("corsNegativeMaxAge", "web");
    testing.assertThrows("serveNegativeAllocBudget", "web");
    testing.assertThrows("serveNegativeCorsMaxAge", "web");
    # 0 stays valid (no header, no budget): it gets past the check to the
    # shut-down server, which throws kind "closed".
    try {
        serveNegativeField(new());
        throw Error{kind: "missed", message: "a closed server"};
    } catch (e) {
        testing.assertEqual($e.kind, "closed");
    }
}

# ---- CRLF injection in cookie Path / Domain ----

func injectCookiePath() {
    def o as CookieOptions init CookieOptions{
        path: "/a\r\nSet-Cookie: evil=1",
        domain: "",
        maxAgeSec: 0,
        httpOnly: false,
        secure: false,
        sameSite: ""
    };
    formatSetCookie("sid", "abc", $o);
}
func injectCookieDomain() {
    def o as CookieOptions init CookieOptions{
        path: "",
        domain: "x\r\nSet-Cookie: evil=1",
        maxAgeSec: 0,
        httpOnly: false,
        secure: false,
        sameSite: ""
    };
    formatSetCookie("sid", "abc", $o);
}
func testCookiePathRejectsCrlf() {
    testing.assertThrows("injectCookiePath", "web");
}
func testCookieDomainRejectsCrlf() {
    testing.assertThrows("injectCookieDomain", "web");
}
func testCleanCookieAccepted() {
    def o as CookieOptions init CookieOptions{
        path: "/",
        domain: "example.com",
        maxAgeSec: 0,
        httpOnly: true,
        secure: true,
        sameSite: "Lax"
    };
    testing.assertContains(formatSetCookie("sid", "abc", $o), "Path=/; Domain=example.com");
}

# ---- SameSite is one of the three values ----

func sameSiteCookie(v as string, secure as bool) {
    def o as CookieOptions;
    $o.sameSite = $v;
    $o.secure = $secure;
    return formatSetCookie("sid", "abc", $o);
}
func sameSiteInjected() {
    return sameSiteCookie("Lax; Domain=evil.example", false);
}
func sameSiteLowercase() {
    return sameSiteCookie("lax", false);
}
func sameSiteNoneInsecure() {
    return sameSiteCookie("None", false);
}
func testSameSiteValidated() {
    testing.assertThrows("sameSiteInjected", "web");
    testing.assertThrows("sameSiteLowercase", "web");
    testing.assertThrows("sameSiteNoneInsecure", "web");
    testing.assertEqual(sameSiteCookie("Strict", false), "sid=abc; SameSite=Strict");
    testing.assertEqual(sameSiteCookie("None", true), "sid=abc; Secure; SameSite=None");
    testing.assertEqual(sameSiteCookie("", false), "sid=abc");
}

# ---- Secure cookie default (session / CSRF hardening) ----

# The CSRF cookie is __Host- prefixed whenever it is Secure (unplantable from a
# sibling subdomain or over plaintext HTTP), plain "csrf" in insecure dev mode.
func testCsrfCookieName() {
    testing.assertEqual(csrfCookieName(), "__Host-csrf");
    os.setEnv("JENNIFER_WEB_INSECURE_COOKIES", "1");
    testing.assertEqual(csrfCookieName(), "csrf");
    os.setEnv("JENNIFER_WEB_INSECURE_COOKIES", "");
}

func testSecureCookiesDefaultOn() {
    # No opt-out env var set: framework cookies are Secure by default.
    testing.assertTrue(secureCookies());
}

func testSecureCookiesOptOut() {
    os.setEnv("JENNIFER_WEB_INSECURE_COOKIES", "1");
    testing.assertFalse(secureCookies());
    # Restore (empty reads as unset, so Secure is back on).
    os.setEnv("JENNIFER_WEB_INSECURE_COOKIES", "");
    testing.assertTrue(secureCookies());
}

# --- additions -------------------------------------------------------------

func hErr(err as Error) {
    return;
}

# A HEAD request matches a route registered with GET.
func testHeadFallsBackToGet() {
    def app as App init new();
    $app = get($app, "/home", hHome);
    def m as Match init matchRoute($app, "HEAD", "/home");
    testing.assertTrue($m.found);
    # A HEAD with no GET route still misses.
    testing.assertFalse(matchRoute($app, "HEAD", "/nope").found);
    # An explicit HEAD route still wins for HEAD (registered directly).
    def app2 as App init route(new(), "HEAD", "/ping", hHome);
    testing.assertTrue(matchRoute($app2, "HEAD", "/ping").found);
}

# web.onError sets the error handler.
func testOnErrorRegisters() {
    def app as App init onError(new(), hErr);
    testing.assertTrue($app.hasOnError);
    testing.assertFalse(new().hasOnError);
}

# hostOnly drops the port from both address forms and leaves a bare host alone.
func testHostOnly() {
    testing.assertEqual(hostOnly("192.0.2.7:53412"), "192.0.2.7");
    testing.assertEqual(hostOnly("[2001:db8::1]:53412"), "2001:db8::1");
    testing.assertEqual(hostOnly("[::1]:8080"), "::1");
    testing.assertEqual(hostOnly("192.0.2.7"), "192.0.2.7");
    testing.assertEqual(hostOnly("2001:db8::1"), "2001:db8::1");
    testing.assertEqual(hostOnly("example.com:443"), "example.com");
    testing.assertEqual(hostOnly(""), "");
}

func emptyCsrfSecret() {
    return csrfValid("", "r." + "00");
}
# An empty CSRF secret is a configuration error, not a key anyone can sign with.
func testCsrfEmptySecretRefused() {
    testing.assertThrows("emptyCsrfSecret", "web");
}

func formTooManyFields() {
    encoding.parseForm(strings.replicate("a=1&", 10001));
}
# M29.2: parseForm runs in Go (encoding.parseForm) with a field cap. It is
# strict: a malformed escape or a value that is not UTF-8 throws "encoding".
func formMalformed() {
    encoding.parseForm("k=100%");
}

func formNotUtf8() {
    encoding.parseForm("k=%FF");
}

func testParseFormGo() {
    testing.assertEqual(encoding.parseForm(strings.replicate("a=1&", 10000))["a"], "1");
    testing.assertThrows("formTooManyFields", "limit");
    testing.assertEqual(len(encoding.parseForm(strings.replicate("&", 100000))), 0);
    testing.assertEqual(encoding.parseForm("k=a%2Bb+c")["k"], "a+b c");
    testing.assertEqual(encoding.parseForm("k=100%25")["k"], "100%");
    testing.assertThrows("formMalformed", "encoding");
    testing.assertThrows("formNotUtf8", "encoding");
    def f as map of string to string init encoding.parseForm("b=1&a=2&b=3");
    testing.assertEqual(maps.keys($f), ["b", "a"]);
    testing.assertEqual($f["b"], "3");
    testing.assertEqual(parseCookie(strings.replicate(";", 65536) + "sid=x", "sid"), "x");
}

func zeroAllocBudget() {
    allocBudget(new(), 0);
}

func negativeAllocBudget() {
    allocBudget(new(), -1);
}

func overSmallBudget() {
    task.setAllocBudget(1000);
    def xs as list of int init [];
    for (def i in 0..1000000000) {
        $xs[] = $i;
    }
}

# M29.3: web.allocBudget sets the per-request budget; math.MAX_INT removes it,
# 0 or a negative value is a misconfiguration. overBudget tells the budget's
# "limit" (answered 500) from a cap's (413).
func testAllocBudget() {
    testing.assertEqual(new().allocBudget, 0);
    def app as App init allocBudget(new(), 1000);
    testing.assertEqual($app.allocBudget, 1000);
    testing.assertEqual(allocBudget($app, math.MAX_INT).allocBudget, 0);
    testing.assertThrows("zeroAllocBudget", "web");
    testing.assertThrows("negativeAllocBudget", "web");
    def t as task of bool init spawn {
        try {
            overSmallBudget();
        } catch (e) {
            return $e.kind == "limit" and overBudget($app) and not overBudget(new());
        }
        return false;
    };
    testing.assertTrue(task.wait($t));
}

# --- empty path segments ---

func hAdmin(ctx as Context) {
    text($ctx, 200, "admin " + path($ctx));
}

func gateAdmin(ctx as Context) {
    if (strings.startsWith(path($ctx), "/admin")) {
        text($ctx, 403, "denied");
        return false;
    }
    return true;
}

# onlyPlace is the place of a request handled outside a serve loop.
func onlyPlace() {
    def p as Place init Place{
        slots: channel.make(1),
        streaming: channel.make(1),
        maxStreams: 1,
        opened: channel.make(1)
    };
    channel.send($p.slots, true);
    return $p;
}

# statusFor sends `GET target` through handleOne and returns the status code.
func statusFor(app as App, target as string) {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    def addr as string init httpd.address($srv);
    def client as task of string init spawn {
        def c as net.Conn init net.connect($addr);
        net.writeBytes(
            $c,
            encoding.encode(
                "utf-8",
                "GET " + $target + " HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n"));
        def head as bytes init net.readBytes($c, 4096);
        net.close($c);
        return encoding.decode("utf-8", $head);
    };
    def req as httpd.Request init httpd.accept($srv);
    handleOne($app, $req, onlyPlace());
    def reply as string init task.wait($client);
    httpd.shutdown($srv);
    return strings.split($reply, " ")[1];
}

# Routing would read "//admin" as "/admin" while web.path and the middleware
# see "//admin": a prefix gate would let it through. It is refused with a 400
# before either runs.
func testEmptySegmentRefused() {
    def app as App init new();
    $app = before($app, gateAdmin);
    $app = get($app, "/admin", hAdmin);
    $app = get($app, "/open/*rest", hAdmin);
    testing.assertEqual(statusFor($app, "/admin"), "403");
    testing.assertEqual(statusFor($app, "//admin"), "400");
    testing.assertEqual(statusFor($app, "/open//x"), "400");
    testing.assertEqual(statusFor($app, "/open/x/"), "200");
}

# --- the served path, error answers, Vary ---

# replyFor sends `GET target` with extra header lines through handleOne and
# returns the whole answer, its bytes read as Latin-1.
func replyFor(app as App, target as string, headers as string) {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    def addr as string init httpd.address($srv);
    def client as task of string init spawn {
        def c as net.Conn init net.connect($addr);
        defer net.close($c);
        net.setIdleTimeout($c, 3000);
        net.writeBytes(
            $c,
            encoding.encode(
                "utf-8",
                "GET " + $target + " HTTP/1.1\r\nHost: x\r\nConnection: close\r\n" + $headers +
                    "\r\n"));
        return encoding.decode("iso-8859-1", net.readAll($c));
    };
    def req as httpd.Request init httpd.accept($srv);
    handleOne($app, $req, onlyPlace());
    def reply as string init task.wait($client);
    httpd.shutdown($srv);
    return $reply;
}

func gateExact(ctx as Context) {
    if (path($ctx) == "/admin" or path($ctx) == "/list/") {
        text($ctx, 403, "denied " + path($ctx));
        return false;
    }
    return true;
}

func hPath(ctx as Context) {
    text($ctx, 200, "path=" + path($ctx) + " raw=" + httpd.path($ctx.req));
}

# web.path names the route served, so a gate comparing it cannot be passed by
# adding or leaving out a trailing slash.
func testPathIsTheServedRoute() {
    def app as App init before(new(), gateExact);
    for (def pattern in ["/", "/admin", "/list/", "/user/:id", "/files/*rest"]) {
        $app = get($app, $pattern, hPath);
    }
    $app = notFound($app, hPath);
    testing.assertContains(replyFor($app, "/admin", ""), "denied /admin");
    testing.assertContains(replyFor($app, "/admin/", ""), "denied /admin");
    testing.assertContains(replyFor($app, "/list", ""), "denied /list/");
    testing.assertContains(replyFor($app, "/list/", ""), "denied /list/");
    testing.assertContains(replyFor($app, "/user/7/", ""), "path=/user/7 raw=/user/7/");
    testing.assertContains(replyFor($app, "/", ""), "path=/ raw=/");
    # under a wildcard, and where no route matched, the path stays as sent
    testing.assertContains(replyFor($app, "/files/a/", ""), "path=/files/a/ raw=/files/a/");
    testing.assertContains(replyFor($app, "/nope/", ""), "path=/nope/ raw=/nope/");
}

# hDies sets headers for a body it never sends.
func hDies(ctx as Context) {
    setHeader($ctx, "Cache-Control", "public, max-age=3600");
    setHeader($ctx, "Content-Encoding", "gzip");
    setHeader($ctx, "Content-Length", "99");
    setHeader($ctx, "ETag", "\"v1\"");
    setHeader($ctx, "X-Kept", "yes");
    throw WebError{kind: "web", message: "gone", status: 404};
}

func hForgets(ctx as Context) {
    setHeader($ctx, "Content-Encoding", "gzip");
    setHeader($ctx, "Content-Length", "99");
}

# An error answer carries none of the headers set for the body it replaces.
func testErrorAnswerDropsBodyHeaders() {
    def app as App init get(get(new(), "/dies", hDies), "/forgets", hForgets);
    def r as string init replyFor($app, "/dies", "");
    testing.assertTrue(strings.startsWith($r, "HTTP/1.1 404 "));
    testing.assertTrue(strings.endsWith($r, "404 gone\n"));
    testing.assertContains($r, "Cache-Control: no-store\r\n");
    testing.assertContains($r, "X-Kept: yes\r\n");
    for (def gone in ["max-age", "Content-Encoding", "Content-Length: 99", "Etag"]) {
        def sent as bool init strings.contains($r, $gone);
        testing.assertEqual("{$gone} {$sent}", "{$gone} false");
    }
    $r = replyFor($app, "/forgets", "");
    testing.assertTrue(strings.startsWith($r, "HTTP/1.1 500 "));
    testing.assertFalse(strings.contains($r, "Content-Encoding"));
}

func hGzip(ctx as Context) {
    setHeader($ctx, "Vary", "Cookie");
    sendGzip($ctx, 200, "hello");
}

# Vary adds up over the CORS policy, the handler and sendGzip.
func testVaryAddsUp() {
    def c as CorsOptions;
    $c.allowOrigin = "https://app.example";
    def app as App init cors(get(new(), "/gz", hGzip), $c);
    def r as string init replyFor($app, "/gz", "Accept-Encoding: gzip\r\n");
    testing.assertContains($r, "Vary: Origin, Cookie, Accept-Encoding\r\n");
    testing.assertContains($r, "Content-Encoding: gzip\r\n");
    $r = replyFor($app, "/gz", "Accept-Encoding: gzip;q=0\r\n");
    testing.assertTrue(strings.endsWith($r, "\r\n\r\nhello"));
    testing.assertEqual(mergeVary("Origin", "origin, Cookie"), "Origin, Cookie");
}

func csrfPage(ctx as Context) {
    text($ctx, 200, csrfToken($ctx, "s3cret") + "|" + csrfToken($ctx, "s3cret"));
}

# csrfReply is the token a page gets for a request with this CSRF cookie, and
# whether a cookie was set.
func csrfReply(app as App, held as string) {
    def headers as string init "";
    if ($held != "") {
        $headers = "Cookie: __Host-csrf=" + $held + "\r\n";
    }
    def r as string init replyFor($app, "/form", $headers);
    def tokens as list of string init strings.split(strings.split($r, "\r\n\r\n")[1], "|");
    testing.assertEqual($tokens[0], $tokens[1]);
    return [$tokens[0], convert.toString(strings.contains($r, "Set-Cookie:"))];
}

# A second tab keeps the first one's token valid; a cookie this app did not sign
# is replaced.
func testCsrfTokenKeepsAValidCookie() {
    def app as App init get(new(), "/form", csrfPage);
    def first as list of string init csrfReply($app, "");
    testing.assertEqual($first[1], "true");
    testing.assertEqual(csrfReply($app, $first[0]), [$first[0], "false"]);
    def forged as list of string init csrfReply($app, "abc.def");
    testing.assertEqual($forged[1], "true");
    testing.assertTrue($forged[0] != "abc.def");
}

# --- registration and settings checks ---

func unnamedWildcard() {
    get(new(), "/files/*", hPath);
}
func unnamedParam() {
    get(new(), "/user/:/x", hPath);
}
func unnamedMount() {
    mount(new(), "/:", get(new(), "/x", hPath));
}
func testUnnamedSegmentsRefused() {
    testing.assertThrows("unnamedWildcard", "web");
    testing.assertThrows("unnamedParam", "web");
    testing.assertThrows("unnamedMount", "web");
}

func cookieNamed(name as string) {
    def o as CookieOptions;
    return formatSetCookie($name, "v", $o);
}
func emptyCookieName() {
    cookieNamed("");
}
func equalsCookieName() {
    cookieNamed("a=b");
}
func testCookieNameIsAToken() {
    testing.assertThrows("emptyCookieName", "web");
    testing.assertThrows("equalsCookieName", "web");
    testing.assertEqual(cookieNamed("__Host-a.b"), "__Host-a.b=v");
}

func corsLineBreak() {
    def c as CorsOptions;
    $c.allowOrigin = "https://a\nb";
    cors(new(), $c);
}
func corsSetDirectly() {
    def app as App init new();
    $app.cors.allowHeaders = "X-A\r\nX-B";
    checkApp($app);
}
func testCorsValuesAreChecked() {
    testing.assertThrows("corsLineBreak", "web");
    testing.assertThrows("corsSetDirectly", "web");
}

# An error outside a handler reaches the onError hook.
func testLoopErrorsReachTheHook() {
    def seen as channel of string init channel.make(1);
    def app as App init onServerError(new(), func(e as Error) as null {
        channel.send($seen, $e.kind + " " + $e.message);
    });
    loopFailed($app, Error{kind: "x", message: "routing broke"});
    testing.assertEqual(channel.recvTimeout($seen, 1000), "x routing broke");
}

func testLogSafe() {
    testing.assertEqual(
        logSafe("/a\nFAKE\t" + convert.fromCodepoint(27) + "[31m\u0085é"),
        "/a?FAKE??[31m?é");
}

# serveOn returns when its server is shut down; any other end of the accept loop
# is an error, so a program does not exit as if it had been stopped.
func testServeOnEnds() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    def app as App init get(new(), "/", func(ctx as Context) {
        text($ctx, 200, "hi");
    });
    def stopped as task of null init spawn {
        serveOn($app, $srv);
        return null;
    };
    def c as net.Conn init net.connect(httpd.address($srv));
    net.setIdleTimeout($c, 3000);
    net.writeBytes(
        $c,
        encoding.encode("utf-8", "GET / HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n"));
    testing.assertContains(encoding.decode("utf-8", net.readAll($c)), "200 OK");
    net.close($c);
    httpd.shutdown($srv);
    task.wait($stopped);

    def other as httpd.Server init httpd.listen("127.0.0.1:0");
    defer httpd.shutdown($other);
    def cancelled as task of null init spawn {
        serveOn($app, $other);
        return null;
    };
    task.cancel($cancelled);
    try {
        task.wait($cancelled);
        throw Error{kind: "missed", message: "a cancelled server"};
    } catch (e) {
        testing.assertEqual($e.kind, "cancelled");
    }
}

# --- streaming ---

# A server on the app, in a task of its own, with the given limits.
def struct Serving {
    srv as httpd.Server,
    loop as task of null
};
func serving(app as App, maxInFlight as int, maxStreams as int) {
    def srv as httpd.Server init httpd.listen(
        "127.0.0.1:0",
        httpd.Options{maxInFlight: $maxInFlight, maxStreams: $maxStreams});
    def loop as task of null init spawn {
        serveOn($app, $srv);
        return null;
    };
    return Serving{srv: $srv, loop: $loop};
}
func stopServing(s as Serving) {
    httpd.shutdown($s.srv);
    task.wait($s.loop);
}

# asked opens a connection and sends `GET target`.
func asked(s as Serving, target as string) {
    def c as net.Conn init net.connect(httpd.address($s.srv));
    net.setIdleTimeout($c, 10000);
    net.writeBytes(
        $c,
        encoding.encode(
            "utf-8",
            "GET " + $target + " HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n"));
    return $c;
}
func readUntil(c as net.Conn, end as string) {
    def got as string init "";
    while (not strings.contains($got, $end)) {
        def piece as bytes init net.readBytes($c, 4096);
        if (len($piece) == 0) {
            throw Error{kind: "missed", message: "no " + $end + " in " + $got};
        }
        $got = $got + encoding.decode("utf-8", $piece);
    }
    return $got;
}
func answer(s as Serving, target as string) {
    def c as net.Conn init asked($s, $target);
    defer net.close($c);
    return encoding.decode("utf-8", net.readAll($c));
}

# The head and a flushed part arrive while the handler still runs, with the
# headers set on the context and the CORS policy's; the handler's return ends
# the response whole.
func testStreamInParts() {
    def go as channel of bool init channel.make(1);
    def late as channel of string init channel.make(1);
    def app as App init get(new(), "/parts", func(ctx as Context) {
        def o as CookieOptions;
        setHeader($ctx, "X-Own", "1");
        setCookie($ctx, "c", "v", $o);
        def out as ResponseStream init stream($ctx, 201, "text/plain");
        write($out, "one\n");
        flush($out);
        channel.recvTimeout($go, 10000);
        writeBytes($out, encoding.encode("utf-8", "two\n"));
        try {
            text($ctx, 200, "no");
        } catch (e) {
            channel.send($late, $e.kind);
        }
    });
    $app = cors(
        $app,
        CorsOptions{
            allowOrigin: "*",
            allowMethods: "",
            allowHeaders: "",
            allowCredentials: false,
            maxAgeSec: 0
        });
    def s as Serving init serving($app, 0, 0);
    def c as net.Conn init asked($s, "/parts");
    def head as string init readUntil($c, "one\n");
    for (def part in [
        "HTTP/1.1 201 ",
        "Content-Type: text/plain\r\n",
        "X-Own: 1\r\n",
        "Set-Cookie: c=v",
        "Access-Control-Allow-Origin: *\r\n",
        "Transfer-Encoding: chunked\r\n"
    ]) {
        testing.assertContains($head, $part);
    }
    channel.send($go, true);
    def rest as string init encoding.decode("utf-8", net.readAll($c));
    testing.assertContains($rest, "two\n");
    testing.assertTrue(strings.endsWith($rest, "0\r\n\r\n"));
    testing.assertEqual(channel.recvTimeout($late, 10000), "closed");
    net.close($c);
    stopServing($s);
}

func testStreamReadByHttp() {
    def app as App init get(new(), "/n", func(ctx as Context) {
        def out as ResponseStream init stream($ctx, 200, "text/plain");
        for (def i in 0..500) {
            write($out, "line {$i}\n");
        }
        close($out);
        close($out);
    });
    def s as Serving init serving($app, 0, 0);
    def st as http.Stream init http.openStream(
        "GET",
        "http://" + httpd.address($s.srv) + "/n",
        {},
        "",
        http.defaultOptions());
    def got as bytes;
    while (true) {
        def r as http.StreamRead init http.readStream($st);
        $st = $r.stream;
        if (len($r.data) == 0) {
            break;
        }
        $got = binary.concat($got, $r.data);
    }
    def lines as list of string init strings.split(encoding.decode("utf-8", $got), "\n");
    testing.assertEqual(len($lines), 501);
    testing.assertEqual($lines[499], "line 499");
    http.closeStream($st);
    stopServing($s);
}

func testEventsReadBySse() {
    def app as App init get(new(), "/events", func(ctx as Context) {
        def out as ResponseStream init events($ctx);
        for (def i in 1..4) {
            def ev as sse.Event;
            $ev.event = "tick";
            $ev.data = convert.toString($i);
            write($out, sse.format($ev));
            flush($out);
        }
    });
    def s as Serving init serving($app, 0, 0);
    def st as sse.Stream init sse.open(
        "GET",
        "http://" + httpd.address($s.srv) + "/events",
        {},
        "",
        http.defaultOptions());
    testing.assertEqual($st.headers["cache-control"], "no-store");
    testing.assertEqual($st.headers["x-accel-buffering"], "no");
    def seen as string init "";
    while (true) {
        def r as sse.Read init sse.next($st);
        $st = $r.stream;
        if ($r.done) {
            break;
        }
        $seen = $seen + $r.event.event + $r.event.data + " ";
    }
    testing.assertEqual($seen, "tick1 tick2 tick3 ");
    sse.close($st);
    stopServing($s);
}

# reporting is an app whose error handler sends each error's kind to `seen`.
func reporting(seen as channel of string) {
    return onError(new(), func(e as Error) as null {
        channel.send($seen, $e.kind);
    });
}

# A client that leaves ends the handler with "closed", which is no handler
# error; one that streams nothing more is only told by its next write.
func testClientLeavingIsNoError() {
    def seen as channel of string init channel.make(10);
    def ended as channel of string init channel.make(1);
    def app as App init get(reporting($seen), "/endless", func(ctx as Context) {
        def out as ResponseStream init events($ctx);
        try {
            while (true) { # lint-disable: L105
                write($out, "data: x\n\n");
                flush($out);
                time.sleep(time.fromMilliseconds(5));
            }
        } catch (e) {
            channel.send($ended, $e.kind);
            throw $e;
        }
    });
    $app = get($app, "/other", func(ctx as Context) {
        def out as ResponseStream init stream($ctx, 200, "text/plain");
        close($out);
        write($out, "after its end");
    });
    def s as Serving init serving($app, 0, 0);
    def c as net.Conn init asked($s, "/endless");
    readUntil($c, "data: x");
    net.close($c);
    testing.assertEqual(channel.recvTimeout($ended, 10000), "closed");
    # writing to a stream the handler closed is its own mistake
    testing.assertTrue(strings.endsWith(answer($s, "/other"), "0\r\n\r\n"));
    testing.assertEqual(channel.recvTimeout($seen, 10000), "closed");
    testing.assertEqual(channel.size($seen), 0);
    stopServing($s);
}

# A handler that throws breaks the response off, so that a part never passes
# for the whole, and the error is reported.
func testFailedStreamIsBrokenOff() {
    def seen as channel of string init channel.make(10);
    def app as App init get(reporting($seen), "/dies", func(ctx as Context) {
        def out as ResponseStream init stream($ctx, 200, "text/plain");
        write($out, "part");
        flush($out);
        throw Error{kind: "boom", message: "handler died"};
    });
    $app = get($app, "/short", func(ctx as Context) {
        setHeader($ctx, "Content-Length", "10");
        def out as ResponseStream init stream($ctx, 200, "text/plain");
        write($out, "part");
    });
    def s as Serving init serving($app, 0, 0);
    def got as string init "";
    try {
        $got = answer($s, "/dies");
    } catch (e) { # lint-disable: L103
        # a reset, which is as clear
    }
    testing.assertFalse(strings.contains($got, "0\r\n\r\n"));
    testing.assertEqual(channel.recvTimeout($seen, 10000), "boom");
    try {
        answer($s, "/short");
    } catch (e) { # lint-disable: L103
        # a reset, as above
    }
    testing.assertEqual(channel.recvTimeout($seen, 10000), "runtime");
    stopServing($s);
}

# statusOf is the status code of an answer.
func statusOf(reply as string) {
    return strings.split($reply, " ")[1];
}

# held opens `/hold`, again while the stream before has not given its place
# back: its worker does so just after the end of the response.
func held(s as Serving) {
    def by as time.Time init time.add(time.now(), time.fromSeconds(10));
    while (true) { # lint-disable: L105
        def c as net.Conn init asked($s, "/hold");
        try {
            readUntil($c, "held");
            return $c;
        } catch (e) {
            net.close($c);
            if ($e.kind != "missed" or time.after(time.now(), $by)) {
                throw $e;
            }
        }
        time.sleep(time.fromMilliseconds(5));
    }
}

# An open stream holds no place for requests; over maxStreams the request is
# answered 503, and a finished stream's place serves the next one.
func testOpenStreamsLeaveRoomForRequests() {
    def go as channel of bool init channel.make(1);
    def app as App init get(new(), "/hold", func(ctx as Context) {
        def out as ResponseStream init stream($ctx, 200, "text/plain");
        write($out, "held");
        flush($out);
        channel.recvTimeout($go, 10000);
    });
    $app = get($app, "/plain", func(ctx as Context) {
        text($ctx, 200, "hi");
    });
    def s as Serving init serving($app, 1, 1);
    for (def round in 0..3) {
        def c as net.Conn init held($s);
        testing.assertEqual(statusOf(answer($s, "/plain")), "200");
        def refused as string init answer($s, "/hold");
        testing.assertEqual(statusOf($refused), "503");
        testing.assertContains($refused, "Retry-After: 1\r\n");
        channel.send($go, true);
        net.readAll($c);
        net.close($c);
    }
    stopServing($s);
}

def const BUDGET_STEP as int init 700;

# A request gives its place back wherever its allocation budget ends: a budget
# too small for the routing, for the head, for a write. A place that is kept
# shows in the next request, which waits for good or gets a 503.
func testBudgetKeepsPlaces() {
    def app as App init get(new(), "/some", func(ctx as Context) {
        def out as ResponseStream init stream($ctx, 200, "text/plain");
        write($out, strings.replicate("x", 200));
        flush($out);
    });
    for (def i in 1..13) {
        def s as Serving init serving(allocBudget($app, $i * BUDGET_STEP), 1, 1);
        for (def round in 0..3) {
            def reply as string init "503 503";
            def by as time.Time init time.add(time.now(), time.fromSeconds(10));
            while (statusOf($reply) == "503" and time.before(time.now(), $by)) {
                try {
                    $reply = answer($s, "/some");
                } catch (e) {
                    # broken off, not left waiting
                    testing.assertNotEqual($e.kind, "timeout");
                    $reply = "cut off";
                }
            }
            testing.assertNotEqual(statusOf($reply), "503");
        }
        stopServing($s);
    }
}
