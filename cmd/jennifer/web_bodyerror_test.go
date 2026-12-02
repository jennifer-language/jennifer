// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWebMalformedBody is the end-to-end gate for M29.29: a request body that
// cannot be read is the client's fault, answered 400 by the safety net (a
// web.WebError), a body past a parser cap 413, and neither is the 500 a
// handler fault gets. A handler that catches the WebError answers as it says;
// the onError hook sees it as an Error of kind "web".
func TestWebMalformedBody(t *testing.T) {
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
use strings;
use convert;
use encoding;
use kv;
import %q as web;
import %q as http;

# Handlers run in tasks the web module starts, which may read the program's
# globals but not change them: what they record goes into a kv store.
def observed as kv.Store init kv.open();
kv.set($observed, "kind", "none", 0);

func recordError(e as Error) {
    kv.set($observed, "kind", $e.kind, 0);
}

func showObserved(ctx as web.Context) {
    web.text($ctx, 200, kv.get($observed, "kind"));
}

func echoJson(ctx as web.Context) {
    def v as json.Value init web.bodyJson($ctx);
    web.text($ctx, 200, json.encode($v));
}

func echoForm(ctx as web.Context) {
    web.text($ctx, 200, web.formValue($ctx, "a"));
}

func countParts(ctx as web.Context) {
    web.text($ctx, 200, convert.toString(len(web.multipartForm($ctx))));
}

# A handler that catches the WebError answers as it chooses.
func ownAnswer(ctx as web.Context) {
    try {
        web.bodyJson($ctx);
        web.text($ctx, 200, "ok");
    } catch (e) {
        def we as web.WebError init $e;
        web.text($ctx, 422, $we.kind + " " + convert.toString($we.status));
    }
}

func csrfGate(ctx as web.Context) {
    if (not web.csrfCheck($ctx, "s3cret")) {
        web.text($ctx, 403, "forbidden");
        return false;
    }
    return true;
}

func boom(ctx as web.Context) {
    throw Error{kind: "runtime", message: "a handler fault"};
}

def app as web.App init web.new();
$app = web.onError($app, recordError);
$app = web.post($app, "/json", echoJson);
$app = web.post($app, "/form", echoForm);
$app = web.post($app, "/parts", countParts);
$app = web.post($app, "/own", ownAnswer);
$app = web.post($app, "/boom", boom);
$app = web.get($app, "/observed", showObserved);

def guarded as web.App init web.new();
$guarded = web.before($guarded, csrfGate);
$guarded = web.post($guarded, "/form", echoForm);

def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def base as string init "http://" + httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };
def srv2 as httpd.Server init httpd.listen("127.0.0.1:0");
def base2 as string init "http://" + httpd.address($srv2);
def server2 as task of null init spawn { web.serveOn($guarded, $srv2); };

def h as map of string to string init {};
def formCT as string init "application/x-www-form-urlencoded";
def r as http.Response;

# Valid bodies are unchanged.
$r = http.post($base + "/json", "application/json", "[1,2]", $h);
testing.assertEqual($r.status, 200);
testing.assertEqual($r.body, "[1,2]");
$r = http.post($base + "/form", $formCT, "a=x%%20y", $h);
testing.assertEqual($r.status, 200);
testing.assertEqual($r.body, "x y");

# Each malformed body kind is a 400 naming the reason.
$r = http.post($base + "/json", "application/json", "[1,", $h);
testing.assertEqual($r.status, 400);
testing.assertTrue(strings.startsWith($r.body, "400 web.bodyJson: malformed request body: "));
$r = http.post($base + "/form", $formCT, "a=%%zz", $h);
testing.assertEqual($r.status, 400);
testing.assertTrue(strings.startsWith($r.body, "400 web.form: malformed request body: "));
$r = http.post($base + "/form", $formCT, "a=100%%", $h);
testing.assertEqual($r.status, 400);
def rb as http.BytesResponse init http.sendBytes("POST", $base + "/form", {"Content-Type": $formCT}, encoding.fromText("hex", "613dff"), http.defaultOptions());
testing.assertEqual($rb.status, 400);
$rb = http.sendBytes("POST", $base + "/json", {"Content-Type": "application/json"}, encoding.fromText("hex", "22ff22"), http.defaultOptions());
testing.assertEqual($rb.status, 400);
$r = http.post($base + "/parts", "multipart/form-data; boundary=B", "--Bx\r\n--B--", $h);
testing.assertEqual($r.status, 400);
testing.assertTrue(strings.startsWith($r.body, "400 web.multipartForm: malformed request body: "));

# The onError hook sees the client fault as kind "web".
$r = http.get($base + "/observed", $h);
testing.assertEqual($r.body, "web");

# A caught WebError is answered as the handler says.
$r = http.post($base + "/own", "application/json", "[1,", $h);
testing.assertEqual($r.status, 422);
testing.assertEqual($r.body, "web 400");

# Past a parser cap: 413.
def many as string init "";
for (def i in 0..10001) {
    $many = $many + "a=1&";
}
$r = http.post($base + "/form", $formCT, $many, $h);
testing.assertEqual($r.status, 413);
testing.assertEqual($r.body, "413 content too large\n");

# A handler fault is still a 500.
$r = http.post($base + "/boom", "text/plain", "", $h);
testing.assertEqual($r.status, 500);

# csrfCheck on a malformed form body refuses with 400, not 500.
$r = http.post($base2 + "/form", $formCT, "csrf=%%zz", $h);
testing.assertEqual($r.status, 400);

httpd.shutdown($srv);
task.wait($server);
httpd.shutdown($srv2);
task.wait($server2);
`, webMod, httpMod)

	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web malformed-body program failed with code %d", code)
	}
}

// TestWebLimitOrigin: only a request body past a body parser's cap is the
// client's 413 (a WebError of kind "limit", not logged); a "limit" the server
// hit on its own work is a 500 and logged. A hook registered with
// web.onServerError is not called for a client fault (4xx), only for a 500.
func TestWebLimitOrigin(t *testing.T) {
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
use strings;
use convert;
use kv;
import %q as web;
import %q as http;

# Handlers run in tasks the web module starts, which may read the program's
# globals but not change them: what they record goes into a kv store.
def observed as kv.Store init kv.open();

func recordError(e as Error) {
    kv.set($observed, "kinds", kv.get($observed, "kinds") + "|" + $e.kind, 0);
}

func showObserved(ctx as web.Context) {
    web.text($ctx, 200, kv.get($observed, "kinds"));
}

func echoJson(ctx as web.Context) {
    web.text($ctx, 200, json.encode(web.bodyJson($ctx)));
}

func echoForm(ctx as web.Context) {
    web.text($ctx, 200, web.formValue($ctx, "a"));
}

# A handler that catches a body cap sees the generic kind and the status.
func ownLimit(ctx as web.Context) {
    try {
        web.form($ctx);
        web.text($ctx, 200, "ok");
    } catch (e) {
        def we as web.WebError init $e;
        web.text($ctx, 200, $we.kind + " " + convert.toString($we.status));
    }
}

func upstreamCap(ctx as web.Context) {
    throw Error{kind: "limit", message: "upstream cap reached"};
}

def app as web.App init web.new();
$app = web.onServerError($app, recordError);
$app = web.post($app, "/json", echoJson);
$app = web.post($app, "/form", echoForm);
$app = web.post($app, "/own", ownLimit);
$app = web.get($app, "/upstream", upstreamCap);
$app = web.get($app, "/observed", showObserved);

def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def base as string init "http://" + httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };
def h as map of string to string init {};
def formCT as string init "application/x-www-form-urlencoded";
def r as http.Response;

def many as string init "";
for (def i in 0..10001) {
    $many = $many + "a=1&";
}
$r = http.post($base + "/form", $formCT, $many, $h);
testing.assertEqual($r.status, 413);
testing.assertEqual($r.body, "413 content too large\n");
$r = http.post($base + "/own", $formCT, $many, $h);
testing.assertEqual($r.body, "limit 413");
$r = http.post($base + "/json", "application/json", "[1,", $h);
testing.assertEqual($r.status, 400);

# Client faults do not reach a web.onServerError hook.
$r = http.get($base + "/observed", $h);
testing.assertEqual($r.body, "");

# A cap the server hit on its own work is a 500, and reaches the hook.
$r = http.get($base + "/upstream", $h);
testing.assertEqual($r.status, 500);
$r = http.get($base + "/observed", $h);
testing.assertEqual($r.body, "|limit");

httpd.shutdown($srv);
task.wait($server);
`, webMod, httpMod)

	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stderr := runCapturingStderr(t, progPath)
	if code != 0 {
		t.Fatalf("web limit program failed with code %d; stderr:\n%s", code, stderr)
	}
	if n := strings.Count(stderr, "web: unhandled handler error:"); n != 1 || !strings.Contains(stderr, "upstream cap reached") {
		t.Fatalf("want exactly the upstream cap logged, got:\n%s", stderr)
	}
}
