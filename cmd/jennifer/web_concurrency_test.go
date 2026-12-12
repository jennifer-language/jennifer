// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// TestWebConcurrentRequestsDoNotHeadOfLineBlock is the regression gate for
// spawn-per-request serving: a slow handler must not stall the requests behind
// it. A background request occupies a worker in a handler that blocks until
// the fast request has been answered; the fast request is sent once the slow
// handler has signalled that it runs. Serial handling (the old behaviour)
// queues the fast request behind a handler that never finishes, so it fails
// with its timeout; concurrent handling answers it.
//
// This is also the concurrent-dispatch smoke test: two handlers run at once,
// both reaching the entry program via meta.callMain, so it doubles as a
// -race check on the whole web dispatch path.
func TestWebConcurrentRequestsDoNotHeadOfLineBlock(t *testing.T) {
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
use channel;
import %q as web;
import %q as http;

def const ENTERED as channel of bool init channel.make(1);
def const RELEASE as channel of bool init channel.make(1);

func slowHandler(ctx as web.Context) {
    channel.send(ENTERED, true);
    channel.recv(RELEASE);
    web.text($ctx, 200, "slow");
}
func fastHandler(ctx as web.Context) { web.text($ctx, 200, "fast"); }

def app as web.App init web.new();
$app = web.get($app, "/slow", slowHandler);
$app = web.get($app, "/fast", fastHandler);

def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def addr as string init httpd.address($srv);
def server as task of null init spawn { web.serveOn($app, $srv); };

def h as map of string to string init {};

# Occupy a worker with the slow request in the background.
def slowReq as task of http.Response init spawn { return http.get("http://" + $addr + "/slow", $h); };

# The slow request is in its handler.
channel.recv(ENTERED);

# Serial handling would queue this behind the blocked slow handler until the
# timeout throws; concurrent handling answers it.
def o as http.Options;
$o.timeoutMs = %d;
def fast as http.Response init http.send("GET", "http://" + $addr + "/fast", $h, "", $o);
testing.assertEqual($fast.status, 200);
testing.assertEqual($fast.body, "fast");

# Release and drain the slow request and shut the server down cleanly.
channel.send(RELEASE, true);
def slowResp as http.Response init task.wait($slowReq);
testing.assertEqual($slowResp.body, "slow");
httpd.shutdown($srv);
task.wait($server);
`, webMod, httpMod, testslow.Scale(10*time.Second).Milliseconds())

	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("web concurrency probe failed with code %d", code)
	}
}
