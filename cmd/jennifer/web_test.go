// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	encodinglib "jennifer-lang.dev/jennifer/internal/lib/encoding"
)

// A .j program builds a small app with the web framework, serves it on an
// ephemeral port in a spawned task, and acts as its own client. It asserts the
// full round-trip: an exact-route text response, a `:param` route returning
// JSON with the captured parameter, a middleware-set response header, and a 404
// for an unmatched path. This exercises the whole chain - httpd engine, route
// matching, and cross-module handler dispatch via a func value called in its
// home context (a web.Context built inside the module reaching a handler
// defined in this entry program).
func TestWebFrameworkRoundTrip(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
use json;
import %q as web;
import %q as http;

func showHome(ctx as web.Context) { web.text($ctx, 200, "home"); }
func showUser(ctx as web.Context) {
    def out as json.Value init json.map();
    $out = json.set($out, "/id", web.param($ctx, "id"));
    $out = json.set($out, "/method", web.method($ctx));
    $out = json.set($out, "/raw", web.rawQuery($ctx));
    web.sendJson($ctx, 200, $out);
}
func tagHeader(ctx as web.Context) { web.setHeader($ctx, "X-Powered-By", "jennifer/web"); return true; }

def app as web.App init web.new();
$app = web.before($app, tagHeader);
$app = web.get($app, "/", showHome);
$app = web.get($app, "/users/:id", showUser);

def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };

def h as map of string to string init {};
def home as http.Response init http.get("http://" + $addr + "/", $h);
testing.assertEqual($home.status, 200);
testing.assertEqual($home.body, "home");
testing.assertEqual(http.header($home, "X-Powered-By"), "jennifer/web");

def user as http.Response init http.get("http://" + $addr + "/users/42", $h);
testing.assertEqual($user.status, 200);
def doc as json.Value init json.decode($user.body);
testing.assertEqual(json.asString($doc, "/id"), "42");
testing.assertEqual(json.asString($doc, "/method"), "GET");
testing.assertEqual(json.asString($doc, "/raw"), "");

def withQuery as http.Response init http.get("http://" + $addr + "/users/7?b=2&a=1&a=%%20x", $h);
testing.assertEqual(json.asString(json.decode($withQuery.body), "/raw"), "b=2&a=1&a=%%20x");

def miss as http.Response init http.get("http://" + $addr + "/nope", $h);
testing.assertEqual($miss.status, 404);

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web framework program failed with code %d", code)
	}
}

// TestWebMiddlewareThrowKeepsServing proves a throwing middleware is contained
// to its own request (answered 500) and does NOT shut the server down: a
// following normal request still succeeds. A middleware throw must not reach
// serveOn's catch-all, which reads any error as a shutdown signal.
func TestWebMiddlewareThrowKeepsServing(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
import %q as web;
import %q as http;

# A middleware that throws only for the /boom path; returns true otherwise.
func guard(ctx as web.Context) {
    if (web.path($ctx) == "/boom") {
        throw Error{kind: "test", message: "middleware boom", file: "", line: 0, col: 0};
    }
    return true;
}
func showHome(ctx as web.Context) { web.text($ctx, 200, "home"); }

def app as web.App init web.new();
$app = web.before($app, guard);
$app = web.get($app, "/", showHome);
$app = web.get($app, "/boom", showHome);

def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };

def h as map of string to string init {};
# The throwing middleware request is contained: it returns 500, not a dropped
# connection.
def boom as http.Response init http.get("http://" + $addr + "/boom", $h);
testing.assertEqual($boom.status, 500);
# The server is still up: a normal request afterwards still succeeds.
def home as http.Response init http.get("http://" + $addr + "/", $h);
testing.assertEqual($home.status, 200);
testing.assertEqual($home.body, "home");

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web middleware-throw program failed with code %d", code)
	}
}

// TestWebOnErrorWrongArityStillAnswers covers an onError handler declared
// with the wrong arity. web.onError calls the hook with one argument (the
// thrown value); a two-parameter handler raises a catchable arity error inside
// dispatch's reporting try, so dispatch logs "onError handler failed" and the
// trailing ensureAnswered still returns 500. An uncatchable error there would
// leave the request unanswered until the client timed out.
func TestWebOnErrorWrongArityStillAnswers(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
import %q as web;
import %q as http;

func boom(ctx as web.Context) {
    throw Error{kind: "demo", message: "kaputt", file: "", line: 0, col: 0};
}
# One parameter too many: web.onError calls the hook with just the thrown value.
func report(ctx as web.Context, err as Error) {
    return null;
}
func showHome(ctx as web.Context) { web.text($ctx, 200, "home"); }

def app as web.App init web.new();
$app = web.get($app, "/boom", boom);
$app = web.get($app, "/", showHome);
$app = web.onError($app, report);

def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };

def h as map of string to string init {};
# The erroring route answers 500 rather than hanging the connection, even though
# the onError hook itself fails (wrong arity).
def boomResp as http.Response init http.get("http://" + $addr + "/boom", $h);
testing.assertEqual($boomResp.status, 500);
# The server is still healthy afterwards.
def home as http.Response init http.get("http://" + $addr + "/", $h);
testing.assertEqual($home.status, 200);
testing.assertEqual($home.body, "home");

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web onError wrong-arity program failed with code %d", code)
	}
}

// TestWebCookiesAndSession drives the cookie + session-id surface end to end: a
// handler resolves the session id via web.sessionId (minting + Set-Cookie on
// first use), counting hits in an app-owned store keyed by the id. The .j
// program acts as its own client: a first cookieless GET mints a session
// (counter 1, HttpOnly Set-Cookie), a second GET replaying that cookie hits the
// same session (counter 2), and a third cookieless GET starts a fresh one
// (counter 1). Proves web owns only the id cookie while the store stays the
// app's.
func TestWebCookiesAndSession(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
use convert;
use strings;
use kv;
import %q as web;
import %q as http;

# The app owns its session store (here a kv store keyed by id: handlers run
# in tasks, which cannot change the program's globals); web only manages the
# id cookie.
def store as kv.Store init kv.open();

func hit(ctx as web.Context) {
    def id as string init web.sessionId($ctx, "sid");
    def n as int init 0;
    if (kv.has($store, $id)) { $n = convert.toInt(kv.get($store, $id)); }
    $n = $n + 1;
    kv.set($store, $id, convert.toString($n), 0);
    web.text($ctx, 200, convert.toString($n));
}

def app as web.App init web.new();
$app = web.get($app, "/hit", hit);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };

def h as map of string to string init {};
def first as http.Response init http.get("http://" + $addr + "/hit", $h);
testing.assertEqual($first.status, 200);
testing.assertEqual($first.body, "1");
def sc as string init http.header($first, "Set-Cookie");
testing.assertTrue(strings.startsWith($sc, "sid="));
testing.assertTrue(strings.contains($sc, "HttpOnly"));

# Replay the cookie: same session, counter advances.
def pair as string init $sc[..strings.indexOf($sc, ";")];
def hc as map of string to string init {};
$hc["Cookie"] = $pair;
def second as http.Response init http.get("http://" + $addr + "/hit", $hc);
testing.assertEqual($second.body, "2");

# No cookie: a fresh session starts over.
def third as http.Response init http.get("http://" + $addr + "/hit", $h);
testing.assertEqual($third.body, "1");

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "sess.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web cookie/session program failed with code %d", code)
	}
}

// TestWebSessionValidation drives session validation end to end: a client-supplied session
// cookie that does not match the minted UUID shape is rejected and re-minted (so
// a planted cookie cannot fix the session id), while a valid UUID cookie is
// trusted and echoed back unchanged. renewSession rotates to a fresh id.
func TestWebSessionValidation(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
use strings;
use uuid;
import %q as web;
import %q as http;

func whoami(ctx as web.Context) { web.text($ctx, 200, web.sessionId($ctx, "sid")); }
func rotate(ctx as web.Context) { web.text($ctx, 200, web.renewSession($ctx, "sid")); }

def app as web.App init web.new();
$app = web.get($app, "/whoami", whoami);
$app = web.get($app, "/rotate", rotate);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };

# A bogus (non-UUID) cookie is discarded: a fresh valid UUID is returned and set.
def bogus as map of string to string init {};
$bogus["Cookie"] = "sid=not-a-uuid";
def r1 as http.Response init http.get("http://" + $addr + "/whoami", $bogus);
testing.assertEqual($r1.status, 200);
testing.assertTrue(uuid.isValid($r1.body));
testing.assertTrue(not ($r1.body == "not-a-uuid"));
testing.assertTrue(strings.startsWith(http.header($r1, "Set-Cookie"), "sid="));

# A valid UUID cookie is trusted: echoed back unchanged, no re-mint.
def good as map of string to string init {};
$good["Cookie"] = "sid=" + $r1.body;
def r2 as http.Response init http.get("http://" + $addr + "/whoami", $good);
testing.assertEqual($r2.body, $r1.body);

# renewSession rotates to a different valid id.
def r3 as http.Response init http.get("http://" + $addr + "/rotate", $good);
testing.assertTrue(uuid.isValid($r3.body));
testing.assertTrue(not ($r3.body == $r1.body));

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "sessval.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web session-validation program failed with code %d", code)
	}
}

// TestWebCors drives the CORS policy end to end: with web.cors set, a normal GET
// carries the Access-Control-Allow-Origin header, and an OPTIONS preflight is
// answered 204 with the configured Allow-Methods (before any route runs). Also
// exercises cross-module zero-value construction (`def o as web.CorsOptions;`).
func TestWebCors(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
import %q as web;
import %q as http;

func ok(ctx as web.Context) { web.text($ctx, 200, "ok"); }

def opts as web.CorsOptions;
$opts.allowOrigin = "*";
$opts.allowMethods = "GET, POST, OPTIONS";
$opts.allowHeaders = "Content-Type";
$opts.maxAgeSec = 600;

def app as web.App init web.new();
$app = web.cors($app, $opts);
$app = web.get($app, "/", ok);

def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };

def h as map of string to string init {};
def get as http.Response init http.get("http://" + $addr + "/", $h);
testing.assertEqual($get.status, 200);
testing.assertEqual($get.body, "ok");
testing.assertEqual(http.header($get, "Access-Control-Allow-Origin"), "*");

# A genuine CORS preflight carries Origin + Access-Control-Request-Method.
def ph as map of string to string init {"Origin": "http://example.com", "Access-Control-Request-Method": "POST"};
def pre as http.Response init http.request("OPTIONS", "http://" + $addr + "/", $ph, "");
testing.assertEqual($pre.status, 204);
testing.assertEqual(http.header($pre, "Access-Control-Allow-Methods"), "GET, POST, OPTIONS");
testing.assertEqual(http.header($pre, "Access-Control-Max-Age"), "600");

# A plain OPTIONS (no preflight headers) is NOT hijacked as CORS: it routes
# normally, so with no OPTIONS handler registered it 404s.
def plain as http.Response init http.request("OPTIONS", "http://" + $addr + "/", $h, "");
testing.assertEqual($plain.status, 404);

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "cors.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web cors program failed with code %d", code)
	}
}

// TestWebEtag drives the conditional-GET helper: a first GET returns 200 with an
// ETag header; a second GET replaying that ETag in If-None-Match is answered
// 304 with an empty body (web.etag short-circuits before the handler's body).
func TestWebEtag(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
import %q as web;
import %q as http;

func page(ctx as web.Context) {
    if (web.etag($ctx, "v1")) { return; }
    web.text($ctx, 200, "hello");
}

def app as web.App init web.new();
$app = web.get($app, "/", page);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };

def h as map of string to string init {};
def first as http.Response init http.get("http://" + $addr + "/", $h);
testing.assertEqual($first.status, 200);
testing.assertEqual($first.body, "hello");
testing.assertEqual(http.header($first, "ETag"), "\"v1\"");

def hc as map of string to string init {};
$hc["If-None-Match"] = "\"v1\"";
def second as http.Response init http.get("http://" + $addr + "/", $hc);
testing.assertEqual($second.status, 304);
testing.assertEqual(len($second.body), 0);

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "etag.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web etag program failed with code %d", code)
	}
}

// TestWebAuth drives the server-side auth helpers: a Basic-gated route returns
// 401 + a WWW-Authenticate challenge with no credentials and 200 with the right
// ones (built by the .j client via encoding), and a route echoes the extracted
// bearer token. The credential check stays app code; web only parses the header.
func TestWebAuth(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
use strings;
use convert;
use encoding;
import %q as web;
import %q as http;

func secret(ctx as web.Context) {
    def cred as web.BasicCredentials init web.basicAuth($ctx);
    if ($cred.present and $cred.user == "admin" and $cred.password == "s3cret") {
        web.text($ctx, 200, "welcome " + $cred.user);
        return;
    }
    web.setHeader($ctx, "WWW-Authenticate", "Basic realm=\"demo\"");
    web.text($ctx, 401, "unauthorized");
}
func token(ctx as web.Context) { web.text($ctx, 200, "token=" + web.bearerToken($ctx)); }

def app as web.App init web.new();
$app = web.get($app, "/secret", secret);
$app = web.get($app, "/token", token);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };

def none as map of string to string init {};
def denied as http.Response init http.get("http://" + $addr + "/secret", $none);
testing.assertEqual($denied.status, 401);
testing.assertTrue(strings.contains(http.header($denied, "WWW-Authenticate"), "Basic"));

def encoded as string init encoding.toText("base64", encoding.encode("utf-8", "admin:s3cret"));
def auth as map of string to string init {};
$auth["Authorization"] = "Basic " + $encoded;
def okResp as http.Response init http.get("http://" + $addr + "/secret", $auth);
testing.assertEqual($okResp.status, 200);
testing.assertEqual($okResp.body, "welcome admin");

def bt as map of string to string init {};
$bt["Authorization"] = "Bearer xyz.tok";
def tokResp as http.Response init http.get("http://" + $addr + "/token", $bt);
testing.assertEqual($tokResp.body, "token=xyz.tok");

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "auth.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web auth program failed with code %d", code)
	}
}

// TestWebFormAndResponses drives the request/response helpers: a form POST read
// via web.formValue, a JSON POST read via web.bodyJson, an html response
// (text/html), a redirect (302 + Location), and remoteAddr. The .j program is
// its own client.
func TestWebFormAndResponses(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
use strings;
use convert;
use json;
import %q as web;
import %q as http;

func submit(ctx as web.Context) { web.text($ctx, 200, "hi " + web.formValue($ctx, "name")); }
func api(ctx as web.Context) {
    def doc as json.Value init web.bodyJson($ctx);
    web.text($ctx, 200, "x=" + convert.toString(json.asInt($doc, "/x")));
}
func page(ctx as web.Context) { web.html($ctx, 200, "<h1>ok</h1>"); }
func old(ctx as web.Context) { web.redirect($ctx, 302, "/new"); }
func ip(ctx as web.Context) { web.text($ctx, 200, web.remoteAddr($ctx)); }

def app as web.App init web.new();
$app = web.post($app, "/submit", submit);
$app = web.post($app, "/api", api);
$app = web.get($app, "/page", page);
$app = web.get($app, "/old", old);
$app = web.get($app, "/ip", ip);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };
def base as string init "http://" + $addr;
def h as map of string to string init {};

def form as http.Response init http.post($base + "/submit", "application/x-www-form-urlencoded", "name=Jane+Doe", $h);
testing.assertEqual($form.body, "hi Jane Doe");

def apiResp as http.Response init http.post($base + "/api", "application/json", '{"x":5}', $h);
testing.assertEqual($apiResp.body, "x=5");

def pageResp as http.Response init http.get($base + "/page", $h);
testing.assertTrue(strings.contains(http.header($pageResp, "Content-Type"), "text/html"));

def red as http.Response init http.get($base + "/old", $h);
testing.assertEqual($red.status, 302);
testing.assertEqual(http.header($red, "Location"), "/new");

def ipResp as http.Response init http.get($base + "/ip", $h);
testing.assertTrue(strings.startsWith($ipResp.body, "127.0.0.1"));

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "reqresp.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web form/response program failed with code %d", code)
	}
}

// TestWebMultipartForm drives a multipart/form-data upload through
// web.multipartForm: the .j client builds a form (a field + a file) with the
// multipart module and POSTs it; the handler parses it back with
// web.multipartForm and echoes a summary. This also exercises cross-module
// struct identity - a multipart.Part flows entry -> web -> multipart and back.
func TestWebMultipartForm(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	mpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "multipart.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
use convert;
use encoding;
import %q as web;
import %q as http;
import %q as multipart;

func upload(ctx as web.Context) {
    def items as list of multipart.Part init web.multipartForm($ctx);
    def out as string init "";
    for (def p in $items) {
        if (multipart.isFile($p)) {
            $out = $out + "file:" + $p.name + "=" + $p.filename + "(" + convert.toString(len($p.data)) + ");";
        } else {
            $out = $out + "field:" + $p.name + "=" + multipart.text($p) + ";";
        }
    }
    web.text($ctx, 200, $out);
}

def app as web.App init web.new();
$app = web.post($app, "/upload", upload);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };
def base as string init "http://" + $addr;

def parts as list of multipart.Part init [
    multipart.field("name", "Jane Doe"),
    multipart.file("doc", "a.txt", "text/plain", encoding.encode("utf-8", "hello"))
];
def form as multipart.Built init multipart.buildBoundary($parts, "TESTBND");
def h as map of string to string init {};
def resp as http.Response init http.post($base + "/upload", $form.contentType, encoding.decode("utf-8", $form.body), $h);
testing.assertEqual($resp.body, "field:name=Jane Doe;file:doc=a.txt(5);");

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod, mpMod)

	progPath := filepath.Join(dir, "multipart.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web multipart program failed with code %d", code)
	}
}

// TestWebCsrf drives the CSRF flow: a GET mints a token (returned in the body,
// set in the __Host-csrf cookie); a guarded POST replaying the token in
// X-CSRF-Token plus the cookie is accepted, and a POST with neither, or with the
// token in a plain (plantable) "csrf" cookie, is rejected 403.
func TestWebCsrf(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
use strings;
import %q as web;
import %q as http;

def const SECRET as string init "topsecret";

func mint(ctx as web.Context) { web.text($ctx, 200, web.csrfToken($ctx, SECRET)); }
func submit(ctx as web.Context) {
    if (web.csrfCheck($ctx, SECRET)) {
        web.text($ctx, 200, "ok");
        return;
    }
    web.text($ctx, 403, "forbidden");
}

def app as web.App init web.new();
$app = web.get($app, "/form", mint);
$app = web.post($app, "/submit", submit);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };
def base as string init "http://" + $addr;
def none as map of string to string init {};

def minted as http.Response init http.get($base + "/form", $none);
testing.assertEqual($minted.status, 200);
def token as string init $minted.body;
def sc as string init http.header($minted, "Set-Cookie");
def pair as string init $sc[..strings.indexOf($sc, ";")];

def h as map of string to string init {};
$h["X-CSRF-Token"] = $token;
$h["Cookie"] = $pair;
def okResp as http.Response init http.post($base + "/submit", "text/plain", "", $h);
testing.assertEqual($okResp.status, 200);
testing.assertEqual($okResp.body, "ok");

# The cookie carries the __Host- prefix (Secure cookies are the default), so a
# sibling subdomain cannot plant it; a plain "csrf" cookie is not read.
testing.assertTrue(strings.startsWith($sc, "__Host-csrf="));
testing.assertContains($sc, "Path=/");
testing.assertContains($sc, "Secure");
$h["Cookie"] = "csrf=" + $token;
def planted as http.Response init http.post($base + "/submit", "text/plain", "", $h);
testing.assertEqual($planted.status, 403);

def denied as http.Response init http.post($base + "/submit", "text/plain", "", $none);
testing.assertEqual($denied.status, 403);

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "csrf.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web csrf program failed with code %d", code)
	}
}

// TestWebCsrfMultipart: an upload form cannot send X-CSRF-Token, so the
// check reads the "csrf" field of a multipart/form-data body; a file part of
// that name, a body without the field and a malformed body are refused.
func TestWebCsrfMultipart(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
use strings;
use convert;
import %q as web;
import %q as http;

def const SECRET as string init "topsecret";
def const TYPE as string init "multipart/form-data; boundary=B";

func mint(ctx as web.Context) { web.text($ctx, 200, web.csrfToken($ctx, SECRET)); }
func upload(ctx as web.Context) {
    if (web.csrfCheck($ctx, SECRET)) {
        web.text($ctx, 200, "ok " + convert.toString(len(web.multipartForm($ctx))));
        return;
    }
    web.text($ctx, 403, "forbidden");
}

func field(name as string, value as string) as string {
    return "--B\r\nContent-Disposition: form-data; name=\"" + $name + "\"\r\n\r\n" + $value +
        "\r\n";
}

func file(name as string, value as string) as string {
    return "--B\r\nContent-Disposition: form-data; name=\"" + $name +
        "\"; filename=\"a.txt\"\r\nContent-Type: text/plain\r\n\r\n" + $value + "\r\n";
}

def app as web.App init web.new();
$app = web.get($app, "/form", mint);
$app = web.post($app, "/upload", upload);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };
def base as string init "http://" + $addr;

def minted as http.Response init http.get($base + "/form", {});
def token as string init $minted.body;
def sc as string init http.header($minted, "Set-Cookie");
def h as map of string to string init {"Cookie": $sc[..strings.indexOf($sc, ";")]};

def ok as http.Response init http.post(
    $base + "/upload",
    TYPE,
    field("title", "x") + field("csrf", $token) + file("doc", "hello") + "--B--\r\n",
    $h);
testing.assertEqual($ok.status, 200);
testing.assertEqual($ok.body, "ok 3");

def asFile as http.Response init http.post(
    $base + "/upload",
    TYPE,
    file("csrf", $token) + "--B--\r\n",
    $h);
testing.assertEqual($asFile.status, 403);

def without as http.Response init http.post(
    $base + "/upload",
    TYPE,
    field("title", "x") + "--B--\r\n",
    $h);
testing.assertEqual($without.status, 403);

def malformed as http.Response init http.post(
    $base + "/upload",
    "multipart/form-data",
    field("csrf", $token) + "--B--\r\n",
    $h);
testing.assertEqual($malformed.status, 403);

# The token must still match the cookie.
def noCookie as http.Response init http.post(
    $base + "/upload",
    TYPE,
    field("csrf", $token) + "--B--\r\n",
    {});
testing.assertEqual($noCookie.status, 403);

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "csrf_multipart.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web csrf multipart program failed with code %d", code)
	}
}

// TestWebMultipartParsedOnce: a multipart body is parsed once per request.
// csrfCheck reading the token and the handler's web.multipartForm (called
// twice here) share the parse, with the same parts, and a malformed or capped
// body gives the same 403 / 400 / 413 as before; the parse count proves it.
func TestWebMultipartParsedOnce(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	mpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "multipart.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
use strings;
use convert;
import %q as web;
import %q as http;
import %q as multipart;

def const SECRET as string init "topsecret";
def const TYPE as string init "multipart/form-data; boundary=B";

func summary(parts as list of multipart.Part) as string {
    def out as string init "";
    for (def p in $parts) {
        if (multipart.isFile($p)) {
            $out = $out + $p.name + ":" + $p.filename + "(" + convert.toString(len($p.data)) + ");";
        } else {
            $out = $out + $p.name + "=" + multipart.text($p) + ";";
        }
    }
    return $out;
}

# twice reads the form twice; it answers the summary, or the error thrown.
func twice(ctx as web.Context) as string {
    def first as string init "";
    def second as string init "";
    try {
        $first = summary(web.multipartForm($ctx));
    } catch (e) {
        $first = $e.kind + " " + $e.message;
    }
    try {
        $second = summary(web.multipartForm($ctx));
    } catch (e) {
        $second = $e.kind + " " + $e.message;
    }
    if ($first != $second) {
        return "differ: " + $first + " | " + $second;
    }
    return $first;
}

func mint(ctx as web.Context) { web.text($ctx, 200, web.csrfToken($ctx, SECRET)); }
func upload(ctx as web.Context) {
    if (web.csrfCheck($ctx, SECRET)) {
        web.text($ctx, 200, twice($ctx));
        return;
    }
    web.text($ctx, 403, "forbidden");
}
func plain(ctx as web.Context) { web.text($ctx, 200, twice($ctx)); }

func field(name as string, value as string) as string {
    return "--B\r\nContent-Disposition: form-data; name=\"" + $name + "\"\r\n\r\n" + $value +
        "\r\n";
}

func file(name as string, value as string) as string {
    return "--B\r\nContent-Disposition: form-data; name=\"" + $name +
        "\"; filename=\"a.txt\"\r\nContent-Type: text/plain\r\n\r\n" + $value + "\r\n";
}

def app as web.App init web.new();
$app = web.get($app, "/form", mint);
$app = web.post($app, "/upload", upload);
$app = web.post($app, "/plain", plain);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };
def base as string init "http://" + $addr;

def minted as http.Response init http.get($base + "/form", {});
def token as string init $minted.body;
def sc as string init http.header($minted, "Set-Cookie");
def h as map of string to string init {"Cookie": $sc[..strings.indexOf($sc, ";")]};
def form as string init field("title", "x") + field("csrf", $token) + file("doc", "hello") +
    "--B--\r\n";
def many as list of string init [];
for (def i in 0..1001) {
    $many[] = field("a", "1");
}
def capped as string init strings.join($many, "") + "--B--\r\n";
def want as string init "title=x;csrf=" + $token + ";doc:a.txt(5);";

def r as http.Response init http.post($base + "/upload", TYPE, $form, $h);
testing.assertEqual($r.status, 200);
testing.assertEqual($r.body, $want);
$r = http.post($base + "/upload", "multipart/form-data", $form, $h);
testing.assertEqual($r.status, 403);
$r = http.post($base + "/upload", TYPE, $capped, $h);
testing.assertEqual($r.status, 413);

$r = http.post($base + "/plain", TYPE, $form, {});
testing.assertEqual($r.body, $want);
$r = http.post($base + "/plain", "multipart/form-data", $form, {});
testing.assertEqual(
    $r.body,
    "web web.multipartForm: malformed request body: multipart: encoding.parseMultipart: no boundary in Content-Type");
$r = http.post($base + "/plain", TYPE, $capped, {});
testing.assertEqual(
    $r.body,
    "limit web.multipartForm: request body too large: encoding.parseMultipart: more than 1000 parts");

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod, mpMod)

	progPath := filepath.Join(dir, "parsed_once.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	before := encodinglib.MultipartParsesForTest()
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web multipart parsed-once program failed with code %d", code)
	}
	// Six multipart requests, each body parsed once.
	if n := encodinglib.MultipartParsesForTest() - before; n != 6 {
		t.Errorf("%d multipart parses for 6 requests, want 6", n)
	}
}

// TestWebCsrfMultiForm pins the multi-form fix: a handler that mints a token
// once per form (here, twice in one request) must get the SAME token both times
// and emit exactly ONE csrf cookie, so every form on the page validates - not
// just the last. A fresh token and cookie per web.csrfToken call would fail
// every form but the final one.
func TestWebCsrfMultiForm(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
use strings;
import %q as web;
import %q as http;

def const SECRET as string init "topsecret";

# Two forms on one page: mint a token for each. The two calls must return the
# same token bound to one cookie.
func mint(ctx as web.Context) {
    def t1 as string init web.csrfToken($ctx, SECRET);
    def t2 as string init web.csrfToken($ctx, SECRET);
    web.text($ctx, 200, $t1 + "|" + $t2);
}
func submit(ctx as web.Context) {
    if (web.csrfCheck($ctx, SECRET)) {
        web.text($ctx, 200, "ok");
        return;
    }
    web.text($ctx, 403, "forbidden");
}

def app as web.App init web.new();
$app = web.get($app, "/form", mint);
$app = web.post($app, "/submit", submit);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };
def base as string init "http://" + $addr;
def none as map of string to string init {};

def minted as http.Response init http.get($base + "/form", $none);
testing.assertEqual($minted.status, 200);
def parts as list of string init strings.split($minted.body, "|");
testing.assertEqual(len($parts), 2);
# Idempotent: both forms carry the same token.
testing.assertEqual($parts[0], $parts[1]);

# Exactly one csrf cookie was set (split on "csrf=" yields 2 pieces for 1 hit;
# the old bug set two cookies -> 3 pieces).
def sc as string init http.header($minted, "Set-Cookie");
testing.assertEqual(len(strings.split($sc, "csrf=")), 2);

# The first form's token validates end-to-end against that single cookie.
def token as string init $parts[0];
def pair as string init $sc[..strings.indexOf($sc, ";")];
def h as map of string to string init {};
$h["X-CSRF-Token"] = $token;
$h["Cookie"] = $pair;
def okResp as http.Response init http.post($base + "/submit", "text/plain", "", $h);
testing.assertEqual($okResp.status, 200);
testing.assertEqual($okResp.body, "ok");

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "csrf_multiform.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web csrf multi-form program failed with code %d", code)
	}
}

// TestWebWildcard drives wildcard routes live: a `/static/*path` route captures
// the nested remainder, and a `/*page` catch-all (registered last) is the SPA
// fallback for everything else, including "/".
func TestWebWildcard(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prog := fmt.Sprintf(`use testing;
use httpd;
use task;
import %q as web;
import %q as http;

func files(ctx as web.Context) { web.text($ctx, 200, "path=" + web.param($ctx, "path")); }
func fallback(ctx as web.Context) { web.text($ctx, 200, "spa:" + web.param($ctx, "page")); }

def app as web.App init web.new();
$app = web.get($app, "/static/*path", files);
$app = web.get($app, "/*page", fallback);
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };
def base as string init "http://" + $addr;
def h as map of string to string init {};

def asset as http.Response init http.get($base + "/static/css/app.css", $h);
testing.assertEqual($asset.body, "path=css/app.css");

def spa as http.Response init http.get($base + "/some/deep/route", $h);
testing.assertEqual($spa.body, "spa:some/deep/route");

def root as http.Response init http.get($base + "/", $h);
testing.assertEqual($root.body, "spa:");

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)

	progPath := filepath.Join(dir, "wild.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web wildcard program failed with code %d", code)
	}
}

// TestWebLiteralHandlers serves routes, a middleware, the not-found handler and
// the onError hook given as func literals (M32.18) on web's worker tasks: a
// factory's literal serves what it captured, a global the main program changes
// is read live, and a literal assigning a global gets the "runtime" throw
// (answered 500, reported to the onError literal).
func TestWebLiteralHandlers(t *testing.T) {
	webMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "web.j"))
	if err != nil {
		t.Fatal(err)
	}
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	prog := fmt.Sprintf(`use testing;
use time;
use httpd;
use task;
use json;
use kv;
import %q as web;
import %q as http;

def store as kv.Store init kv.open();
def greeting as string init "hello";
def hits as int init 0;

func listing(doc as json.Value, path as string) as func(web.Context) {
    return func(ctx as web.Context) {
        web.sendJson($ctx, 200, json.get($doc, $path));
    };
}

func counter(name as string) as func(web.Context) {
    def label as string init "count:" + $name;
    return func(ctx as web.Context) {
        kv.incr($store, $label, 1);
        web.text($ctx, 200, $label + "=" + kv.get($store, $label) + " " + $greeting);
    };
}

def app as web.App init web.new();
$app = web.before($app, func(ctx as web.Context) as bool {
    web.setHeader($ctx, "X-Lit", "yes");
    return true;
});
$app = web.get($app, "/decks", listing(json.decode('{"decks": ["a", "b"]}'), "/decks"));
$app = web.get($app, "/count", counter("c"));
$app = web.get($app, "/write", func(ctx as web.Context) {
    $hits = $hits + 1;
    web.text($ctx, 200, "wrote");
});
$app = web.notFound($app, func(ctx as web.Context) {
    web.text($ctx, 404, "literal 404");
});
$app = web.onError($app, func(err as Error) {
    kv.set($store, "err", $err.kind, 0);
});

def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def base as string init "http://" + httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };
def h as map of string to string init {};

def r as http.Response init http.get($base + "/decks", $h);
testing.assertEqual($r.status, 200);
testing.assertEqual($r.body, '["a","b"]');
testing.assertEqual(http.header($r, "X-Lit"), "yes");
testing.assertEqual(http.get($base + "/count", $h).body, "count:c=1 hello");
$greeting = "changed";
testing.assertEqual(http.get($base + "/count", $h).body, "count:c=2 changed");
testing.assertEqual(http.get($base + "/write", $h).status, 500);
# The hook runs on the worker after the 500 is sent: wait for it.
def waits as int init 0;
while (kv.get($store, "err") == "" and $waits < 200) {
    time.sleep(time.fromMilliseconds(10));
    $waits = $waits + 1;
}
testing.assertEqual(kv.get($store, "err"), "runtime");
testing.assertEqual($hits, 0);
$r = http.get($base + "/nope", $h);
testing.assertEqual($r.status, 404);
testing.assertEqual($r.body, "literal 404");

httpd.shutdown($srv);
task.wait($server);`, webMod, httpMod)
	progPath := filepath.Join(t.TempDir(), "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web literal-handler program failed with code %d", code)
	}
}
