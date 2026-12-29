// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/memlimit"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// sha256Tag is the quoted strong ETag contentEtag produces for the given bytes.
func sha256Tag(b []byte) string {
	sum := sha256.Sum256(b)
	return "\"" + hex.EncodeToString(sum[:]) + "\""
}

// noCtx is a zero BuiltinCtx; the httpd builtins ignore it.
var noCtx runtime.BuiltinCtx

// startServer listens on an ephemeral port and returns the Server handle value
// and its bound address.
func startServer(t *testing.T) (Value, string) {
	t.Helper()
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0")})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addrV, err := addressFn(noCtx, []Value{srv})
	if err != nil {
		t.Fatalf("address: %v", err)
	}
	return srv, addrV.Str()
}

// startEtagServer is startServer with httpd.Options{etag: true}.
func startEtagServer(t *testing.T) (Value, string) {
	t.Helper()
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), runtime.NamespacedStructVal(LibraryName, "Options", []runtime.StructField{
		{Name: "etag", Value: runtime.BoolVal(true)},
	})})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addrV, err := addressFn(noCtx, []Value{srv})
	if err != nil {
		t.Fatalf("address: %v", err)
	}
	return srv, addrV.Str()
}

// serveOnce runs one accept + handler(req) pass in a goroutine.
func serveOnce(srv Value, handler func(req Value)) {
	go func() {
		req, err := acceptFn(noCtx, []Value{srv})
		if err != nil {
			return
		}
		handler(req)
	}()
}

// waitFor polls cond until it holds; the scaled deadline is only a failure
// bound.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(testslow.Scale(10 * time.Second))
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// waitParked waits until n goroutines the test started are parked in fn,
// their state starting with state ("select", "chan receive").
func waitParked(t *testing.T, state, fn string, n int) {
	t.Helper()
	waitFor(t, fmt.Sprintf("%d goroutine(s) parked in %s", n, fn), func() bool {
		return countParked(state, fn, t.Name()) >= n
	})
}

func countParked(state, fn, creator string) int {
	buf := make([]byte, 1<<16)
	for {
		k := goruntime.Stack(buf, true)
		if k < len(buf) {
			buf = buf[:k]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	n := 0
	for _, g := range strings.Split(string(buf), "\n\n") {
		header, frames, _ := strings.Cut(g, "\n")
		if strings.Contains(header, "["+state) && strings.Contains(frames, "."+fn+"(") &&
			strings.Contains(frames, "."+creator+" in goroutine") {
			n++
		}
	}
	return n
}

func TestRespondRoundTrip(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(201), runtime.StringVal("hello\n")})
	})

	resp, err := http.Get("http://" + addr + "/greet")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 {
		t.Errorf("status = %d, want 201", resp.StatusCode)
	}
	if string(body) != "hello\n" {
		t.Errorf("body = %q, want %q", string(body), "hello\n")
	}
}

func TestRequestAccessors(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	var gotMethod, gotPath, gotQuery, gotHeader, gotBody string
	var wg sync.WaitGroup
	wg.Add(1)
	serveOnce(srv, func(req Value) {
		defer wg.Done()
		m, _ := methodFn(noCtx, []Value{req})
		p, _ := pathFn(noCtx, []Value{req})
		q, _ := queryFn(noCtx, []Value{req, runtime.StringVal("x")})
		h, _ := headerFn(noCtx, []Value{req, runtime.StringVal("X-Test")})
		b, _ := bodyFn(noCtx, []Value{req})
		gotMethod, gotPath, gotQuery, gotHeader = m.Str(), p.Str(), q.Str(), h.Str()
		gotBody = string(b.Bytes())
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})

	req, _ := http.NewRequest("POST", "http://"+addr+"/users/42?x=1", strings.NewReader("payload"))
	req.Header.Set("X-Test", "yes")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	resp.Body.Close()
	wg.Wait()

	if gotMethod != "POST" {
		t.Errorf("method = %q", gotMethod)
	}
	if gotPath != "/users/42" {
		t.Errorf("path = %q", gotPath)
	}
	if gotQuery != "1" {
		t.Errorf("query x = %q", gotQuery)
	}
	if gotHeader != "yes" {
		t.Errorf("header X-Test = %q", gotHeader)
	}
	if gotBody != "payload" {
		t.Errorf("body = %q", gotBody)
	}
}

func TestSetHeaderAndByteBody(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	serveOnce(srv, func(req Value) {
		_, _ = setHeaderFn(noCtx, []Value{req, runtime.StringVal("Content-Type"), runtime.StringVal("application/json")})
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.BytesVal([]byte("{\"ok\":true}"))})
	})

	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "{\"ok\":true}" {
		t.Errorf("body = %q", string(body))
	}
}

func TestServeFile(t *testing.T) {
	ResetForTest()
	dir := t.TempDir()
	fpath := filepath.Join(dir, "index.html")
	if err := os.WriteFile(fpath, []byte("<h1>hi</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	serveOnce(srv, func(req Value) {
		_, _ = serveFileFn(noCtx, []Value{req, runtime.StringVal(fpath)})
	})

	resp, err := http.Get("http://" + addr + "/whatever")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "<h1>hi</h1>" {
		t.Errorf("body = %q", string(body))
	}
}

func TestDoubleRespondErrors(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	var secondErr error
	var wg sync.WaitGroup
	wg.Add(1)
	serveOnce(srv, func(req Value) {
		defer wg.Done()
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("first")})
		_, secondErr = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("second")})
	})
	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	resp.Body.Close()
	wg.Wait()
	if secondErr == nil {
		t.Error("expected an error on the second respond")
	}
}

func TestAcceptAfterShutdown(t *testing.T) {
	ResetForTest()
	srv, _ := startServer(t)
	if _, err := shutdownFn(noCtx, []Value{srv}); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	// The server is unregistered, so accept reports it is gone.
	if _, err := acceptFn(noCtx, []Value{srv}); err == nil {
		t.Error("expected accept to error after shutdown")
	}
}

func TestShutdownUnblocksAccept(t *testing.T) {
	ResetForTest()
	srv, _ := startServer(t)

	done := make(chan error, 1)
	go func() {
		_, err := acceptFn(noCtx, []Value{srv})
		done <- err
	}()
	waitParked(t, "select", "acceptFn", 1)
	if _, err := shutdownFn(noCtx, []Value{srv}); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Error("expected the parked accept to error on shutdown")
		}
	case <-time.After(testslow.Scale(2 * time.Second)):
		t.Error("accept did not unblock on shutdown")
	}
}

// TestUnixSocketListen serves over a Unix domain socket (httpd.listen("unix:..."))
// and drives it with an http.Client that dials the socket - the nginx
// reverse-proxy path.
func TestUnixSocketListen(t *testing.T) {
	ResetForTest()
	sock := filepath.Join(t.TempDir(), "httpd.sock")
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("unix:" + sock)})
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srv})

	// The bound address is the socket path.
	addrV, _ := addressFn(noCtx, []Value{srv})
	if addrV.Str() != sock {
		t.Errorf("address = %q, want %q", addrV.Str(), sock)
	}

	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("over-unix")})
	})

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}
	resp, err := client.Get("http://unix/whatever")
	if err != nil {
		t.Fatalf("GET over unix: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "over-unix" {
		t.Errorf("body = %q", string(body))
	}
}

// TestRespondRejectsBadStatus verifies an out-of-range status is a boundary
// error, not a net/http WriteHeader panic.
func TestRespondRejectsBadStatus(t *testing.T) {
	rs := &reqState{done: make(chan struct{}), status: 200}
	id := registerReq(rs)
	defer unregisterReq(id)
	req := makeRequest(id)
	if _, err := respondFn(noCtx, []Value{req, runtime.IntVal(0), runtime.StringVal("x")}); err == nil {
		t.Error("expected error for status 0")
	}
	if _, err := respondFn(noCtx, []Value{req, runtime.IntVal(1000), runtime.StringVal("x")}); err == nil {
		t.Error("expected error for status 1000")
	}
}

// TestRequestScratch round-trips the per-request scratch store: an unset key
// reads back "", a set key reads back its value, and a second set overwrites.
// This is the primitive web.csrfToken uses to memoize its token per request.
func TestRequestScratch(t *testing.T) {
	rs := &reqState{done: make(chan struct{}), status: 200}
	id := registerReq(rs)
	defer unregisterReq(id)
	req := makeRequest(id)

	// Absent key -> "".
	got, err := requestValueFn(noCtx, []Value{req, runtime.StringVal("k")})
	if err != nil {
		t.Fatalf("requestValue (absent): %v", err)
	}
	if got.Kind != runtime.KindString || got.Str() != "" {
		t.Fatalf("absent key: want empty string, got %v %q", got.Kind, got.Str())
	}

	// Set then read back.
	if _, err := setRequestValueFn(noCtx, []Value{req, runtime.StringVal("k"), runtime.StringVal("v1")}); err != nil {
		t.Fatalf("setRequestValue: %v", err)
	}
	got, err = requestValueFn(noCtx, []Value{req, runtime.StringVal("k")})
	if err != nil {
		t.Fatalf("requestValue (set): %v", err)
	}
	if got.Str() != "v1" {
		t.Fatalf("after set: want %q, got %q", "v1", got.Str())
	}

	// Overwrite.
	if _, err := setRequestValueFn(noCtx, []Value{req, runtime.StringVal("k"), runtime.StringVal("v2")}); err != nil {
		t.Fatalf("setRequestValue (overwrite): %v", err)
	}
	got, _ = requestValueFn(noCtx, []Value{req, runtime.StringVal("k")})
	if got.Str() != "v2" {
		t.Fatalf("after overwrite: want %q, got %q", "v2", got.Str())
	}
}

// TestServeDirRejectsBackslash: a request path carrying a
// backslash (a Windows separator that path.Clean's slash-only cleaning leaves
// intact but filepath.Join would resolve above root) is answered 400, not served.
func TestServeDirRejectsBackslash(t *testing.T) {
	rs := &reqState{
		done:   make(chan struct{}),
		status: 200,
		r:      &http.Request{URL: &url.URL{Path: `/..\..\secret.txt`}},
	}
	id := registerReq(rs)
	defer unregisterReq(id)
	req := makeRequest(id)
	if _, err := serveDirFn(noCtx, []Value{req, runtime.StringVal("/tmp/root")}); err != nil {
		t.Fatalf("serveDir returned an error instead of a 400 answer: %v", err)
	}
	<-rs.done
	if rs.status != http.StatusBadRequest {
		t.Errorf("status = %d, want %d (400)", rs.status, http.StatusBadRequest)
	}
	if rs.useServeFile {
		t.Error("a backslash path must not reach ServeFile")
	}
}

// TestSetCookieMultiple verifies that several Set-Cookie response headers are
// each preserved (emitted with Header().Add, not collapsed by Set) - the
// property the web module's cookie support relies on.
func TestSetCookieMultiple(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	serveOnce(srv, func(req Value) {
		_, _ = setHeaderFn(noCtx, []Value{req, runtime.StringVal("Set-Cookie"), runtime.StringVal("sid=abc; HttpOnly")})
		_, _ = setHeaderFn(noCtx, []Value{req, runtime.StringVal("Set-Cookie"), runtime.StringVal("theme=dark")})
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})

	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if cookies := resp.Header["Set-Cookie"]; len(cookies) != 2 {
		t.Fatalf("Set-Cookie count = %d, want 2 (%v)", len(cookies), cookies)
	}
}

// respond must copy a bytes body at the boundary: the socket write happens
// later, on the handler goroutine, so handing it the caller's backing lets a
// post-respond `$buf[i] = ...` mutation race the write (and corrupt the
// response). The Jennifer-visible symptom is a violation of value semantics.
func TestRespondCopiesBytesBody(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	serveOnce(srv, func(req Value) {
		buf := runtime.BytesVal([]byte("hello"))
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), buf})
		// Simulates `$buf[0] = 88;` right after httpd.respond returns.
		buf.Bytes()[0] = 'X'
	})

	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "hello" {
		t.Errorf("body = %q, want %q (post-respond mutation must not reach the wire)", string(body), "hello")
	}
}

// A request body over the buffering cap must be REJECTED (413), not silently
// truncated: a truncated-but-complete-looking body defeats body-signature
// verification and smuggles content past inspection. A body exactly at the
// cap still goes through whole.
func TestOversizeBodyRejectedNotTruncated(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	// One byte over the cap: the handler must answer 413 on its own (the
	// pull loop never sees the request, so no serveOnce here).
	over := bytes.Repeat([]byte("x"), int(defaultMaxBodyBytes)+1)
	resp, err := http.Post("http://"+addr+"/", "application/octet-stream", bytes.NewReader(over))
	if err != nil {
		t.Fatalf("POST over-cap: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("over-cap status = %d, want %d", resp.StatusCode, http.StatusRequestEntityTooLarge)
	}

	// Exactly at the cap: handed to the program complete.
	var gotLen int64
	serveOnce(srv, func(req Value) {
		b, err := bodyFn(noCtx, []Value{req})
		if err == nil {
			gotLen = int64(len(b.Bytes()))
		}
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})
	atCap := bytes.Repeat([]byte("y"), int(defaultMaxBodyBytes))
	resp2, err := http.Post("http://"+addr+"/", "application/octet-stream", bytes.NewReader(atCap))
	if err != nil {
		t.Fatalf("POST at-cap: %v", err)
	}
	io.Copy(io.Discard, resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != 200 {
		t.Errorf("at-cap status = %d, want 200", resp2.StatusCode)
	}
	if gotLen != defaultMaxBodyBytes {
		t.Errorf("at-cap body length seen by the program = %d, want %d", gotLen, defaultMaxBodyBytes)
	}
}

// optionsVal builds a httpd.Options struct value for the listen with options tests.
func optionsVal(maxBody, inFlight int64) Value {
	return optionsValRespond(maxBody, inFlight, 0)
}

// optionsValRespond is optionsVal with an explicit respondTimeoutMs.
func optionsValRespond(maxBody, inFlight, respondMs int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "Options", []runtime.StructField{
		{Name: "maxBodyBytes", Value: runtime.IntVal(maxBody)},
		{Name: "maxInFlight", Value: runtime.IntVal(inFlight)},
		{Name: "respondTimeoutMs", Value: runtime.IntVal(respondMs)},
	})
}

// resolveServerLimits is the memory guard: 0 selects a default, a negative or
// over-budget value is rejected, and the product is computed overflow-safely.
func TestResolveServerLimits(t *testing.T) {
	cases := []struct {
		name             string
		maxBody, inFlt   int64
		wantBody         int64
		wantInFlt        int
		wantErrSubstring string // "" = expect success
	}{
		{"both-default", 0, 0, defaultMaxBodyBytes, defaultMaxInFlight, ""},
		// Raising the body at the default concurrency is bounded by the budget:
		// 16 MiB * 256 = exactly 4 GiB is allowed (the ceiling is inclusive).
		{"raise-body-at-ceiling", 16 << 20, 0, 16 << 20, defaultMaxInFlight, ""},
		// A big body needs a matching concurrency cut: 100 MiB * 40 = 4000 MiB.
		{"repartition-for-big-body", 100 << 20, 40, 100 << 20, 40, ""},
		{"repartition", 26 << 20, 100, 26 << 20, 100, ""},
		{"body-default-when-zero", 0, 50, defaultMaxBodyBytes, 50, ""},
		{"negative-body", -1, 0, 0, 0, "maxBodyBytes must be >= 0"},
		{"negative-inflight", 0, -5, 0, 0, "maxInFlight must be >= 0"},
		{"inflight-over-ceiling", 0, maxInFlightCeiling + 1, 0, 0, "exceeds the ceiling"},
		{"single-body-over-budget", defaultBufferBudget + 1, 1, 0, 0, "on its own"},
		{"product-over-budget", 3 << 30, 256, 0, 0, "worst-case buffered memory exceeds"},
		// A huge body with a bounded inFlight must be rejected without an int64
		// multiply overflow (the single-body check fires first).
		{"overflow-guarded", 1 << 62, maxInFlightCeiling, 0, 0, "on its own"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotBody, gotInFlt, err := resolveServerLimits(tc.maxBody, tc.inFlt)
			if tc.wantErrSubstring != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil (body=%d inflight=%d)", tc.wantErrSubstring, gotBody, gotInFlt)
				}
				if !strings.Contains(err.Error(), tc.wantErrSubstring) {
					t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErrSubstring)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotBody != tc.wantBody || gotInFlt != tc.wantInFlt {
				t.Fatalf("resolveServerLimits = (%d, %d), want (%d, %d)", gotBody, gotInFlt, tc.wantBody, tc.wantInFlt)
			}
		})
	}
}

// The guard's product check must not overflow int64 when the operator raises
// the budget very high: a (maxBody, inFlight) whose true product exceeds the
// budget but whose int64 multiply would wrap must still be rejected.
func TestResolveServerLimitsNoOverflowAtHighBudget(t *testing.T) {
	ResetForTest()
	defer ResetForTest()
	// Raise the budget to 1<<62. maxBody 1<<50 is under it (passes the
	// single-body check), but 1<<50 * 65536 = 1<<66 overflows int64 - and is
	// genuinely far over the 1<<62 budget, so it must be rejected.
	bufferBudget.Store(1 << 62)
	if _, _, err := resolveServerLimits(1<<50, maxInFlightCeiling); err == nil {
		t.Fatal("a product that overflows int64 must still be rejected, not wrap past the guard")
	}
	// A pair whose product is exactly the raised budget is allowed (inclusive).
	if _, _, err := resolveServerLimits(1<<46, 1<<16); err != nil {
		t.Fatalf("product == budget should be allowed: %v", err)
	}
}

// A server opened with httpd.listen with options enforces ITS OWN body cap, not the
// package default: here a cap lowered to 1 KiB rejects a 2 KiB body (which the
// default 10 MiB server would accept) and admits a sub-cap body whole. Proves
// the per-server limit threads all the way to the handler.
func TestListenWithEnforcesPerServerBodyCap(t *testing.T) {
	ResetForTest()
	srvV, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsVal(1024, 0)})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srvV})
	addrV, _ := addressFn(noCtx, []Value{srvV})
	addr := addrV.Str()

	// Over the 1 KiB per-server cap: 413 on its own, and the message names the
	// actual limit so it is self-explaining.
	over := bytes.Repeat([]byte("x"), 2048)
	resp, err := http.Post("http://"+addr+"/", "application/octet-stream", bytes.NewReader(over))
	if err != nil {
		t.Fatalf("POST over-cap: %v", err)
	}
	msg, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("over-cap status = %d, want %d", resp.StatusCode, http.StatusRequestEntityTooLarge)
	}
	if !strings.Contains(string(msg), "1024") {
		t.Errorf("413 body %q should name the 1024-byte limit", strings.TrimSpace(string(msg)))
	}

	// Under the cap: handed to the program complete.
	var gotLen int64
	serveOnce(srvV, func(req Value) {
		b, err := bodyFn(noCtx, []Value{req})
		if err == nil {
			gotLen = int64(len(b.Bytes()))
		}
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})
	under := bytes.Repeat([]byte("y"), 512)
	resp2, err := http.Post("http://"+addr+"/", "application/octet-stream", bytes.NewReader(under))
	if err != nil {
		t.Fatalf("POST under-cap: %v", err)
	}
	io.Copy(io.Discard, resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != 200 {
		t.Errorf("under-cap status = %d, want 200", resp2.StatusCode)
	}
	if gotLen != 512 {
		t.Errorf("under-cap body length seen by the program = %d, want 512", gotLen)
	}
}

// The memory guard rejects an over-budget httpd.Options at listen time, and no
// server (nor its listening socket) leaks into the registry when it does.
func TestListenWithGuardRejectsOverBudget(t *testing.T) {
	ResetForTest()
	before := serverCount()
	// 3 GiB body at the default 256 concurrency = ~768 GiB worst case, far over
	// the 4 GiB ceiling.
	_, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsVal(3<<30, 0)})
	if err == nil {
		t.Fatal("expected listen to reject an over-budget Options, got nil")
	}
	if !strings.Contains(err.Error(), "worst-case buffered memory exceeds") {
		t.Errorf("error %q should explain the memory-budget rejection", err.Error())
	}
	if got := serverCount(); got != before {
		t.Errorf("a rejected listen leaked a server: count %d -> %d", before, got)
	}
}

// httpd.listen without options is httpd.listen with a zero Options: a budget
// lowered below the defaults' 256 x 10 MiB refuses both, with the same error.
func TestListenWithoutOptionsHonoursBudget(t *testing.T) {
	ResetForTest()
	defer ResetForTest()
	if _, err := setMaxBufferBudgetFn(noCtx, []Value{runtime.IntVal(defaultMaxBodyBytes)}); err != nil {
		t.Fatalf("setMaxBufferBudget: %v", err)
	}
	before := serverCount()
	_, bare := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0")})
	_, zero := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsVal(0, 0)})
	if bare == nil || zero == nil || bare.Error() != zero.Error() ||
		!strings.Contains(bare.Error(), "worst-case buffered memory exceeds") {
		t.Fatalf("listen(addr) = %v, listen(addr, Options{}) = %v; want the same budget error", bare, zero)
	}
	if got := serverCount(); got != before {
		t.Errorf("a rejected listen leaked a server: count %d -> %d", before, got)
	}
}

// httpd.setMaxBufferBudget raises (or lowers) the guard ceiling: a config the
// default 4 GiB budget rejects becomes allowed after the operator raises the
// budget to match the host's RAM, and a below-floor budget is refused.
func TestSetMaxBufferBudget(t *testing.T) {
	ResetForTest()
	defer ResetForTest() // restore the default for later tests

	// 5 GiB body is over the default 4 GiB budget on its own.
	if _, _, err := resolveServerLimits(5<<30, 1); err == nil {
		t.Fatal("5 GiB body should be rejected under the default 4 GiB budget")
	}

	// Raise the budget to 8 GiB (an 8 GiB VPS); now 5 GiB x 1 fits.
	if _, err := setMaxBufferBudgetFn(noCtx, []Value{runtime.IntVal(8 << 30)}); err != nil {
		t.Fatalf("setMaxBufferBudget(8 GiB): %v", err)
	}
	gotBody, gotInFlt, err := resolveServerLimits(5<<30, 1)
	if err != nil {
		t.Fatalf("5 GiB body should be allowed after raising the budget: %v", err)
	}
	if gotBody != 5<<30 || gotInFlt != 1 {
		t.Fatalf("resolveServerLimits = (%d, %d), want (%d, 1)", gotBody, gotInFlt, int64(5<<30))
	}

	// A below-floor budget is refused (would reject every listen with options).
	if _, err := setMaxBufferBudgetFn(noCtx, []Value{runtime.IntVal(1024)}); err == nil {
		t.Fatal("setMaxBufferBudget below the floor should error")
	}

	// An absurd fat-finger above the sanity ceiling is refused, not stored.
	if _, err := setMaxBufferBudgetFn(noCtx, []Value{runtime.IntVal(9000000000000000000)}); err == nil {
		t.Fatal("setMaxBufferBudget above the sanity ceiling should error")
	}
	// budgetFromLimit caps at the ceiling even for an absurd detected limit.
	if got := budgetFromLimit(1<<60, 1.0); got != maxBufferBudget {
		t.Errorf("budgetFromLimit(1<<60, 1.0) = %d, want ceiling %d", got, int64(maxBufferBudget))
	}
}

// budgetFromLimit applies the fraction and floors at one default body.
func TestBudgetFromLimit(t *testing.T) {
	if got := budgetFromLimit(8<<30, 0.5); got != 4<<30 {
		t.Errorf("budgetFromLimit(8 GiB, 0.5) = %d, want %d", got, int64(4)<<30)
	}
	if got := budgetFromLimit(8<<30, 1.0); got != 8<<30 {
		t.Errorf("budgetFromLimit(8 GiB, 1.0) = %d, want %d", got, int64(8)<<30)
	}
	// A tiny limit floors at one default body rather than going below it.
	if got := budgetFromLimit(1<<20, 0.5); got != minBufferBudget {
		t.Errorf("budgetFromLimit(1 MiB, 0.5) = %d, want floor %d", got, int64(minBufferBudget))
	}
}

// setMaxBufferBudgetFromRAM is opt-in: it validates the fraction, and on a Linux
// host it sets a sane positive budget (>= floor) and returns the bytes it chose.
func TestSetMaxBufferBudgetFromRAM(t *testing.T) {
	ResetForTest()
	defer ResetForTest()

	// Fraction out of range is rejected without touching the budget.
	for _, bad := range []Value{runtime.FloatVal(0), runtime.FloatVal(1.5), runtime.FloatVal(-0.1)} {
		if _, err := setMaxBufferBudgetFromRAMFn(noCtx, []Value{bad}); err == nil {
			t.Errorf("fraction %v should be rejected", bad)
		}
	}

	// On this Linux host, detection should succeed and set a floored, positive
	// budget no larger than the detected machine limit.
	limit, derr := memlimit.Detect()
	res, err := setMaxBufferBudgetFromRAMFn(noCtx, []Value{runtime.FloatVal(0.5)})
	if derr != nil {
		// Non-Linux / unusual host: the builtin must error cleanly, not panic.
		if err == nil {
			t.Skip("no machine memory limit detectable here; builtin returned without error")
		}
		t.Skipf("memory limit not detectable on this host: %v", derr)
	}
	if err != nil {
		t.Fatalf("setMaxBufferBudgetFromRAM(0.5): %v", err)
	}
	if res.Kind != runtime.KindInt || res.Int() < minBufferBudget || res.Int() > limit {
		t.Fatalf("budget = %v (%s), want an int in [%d, %d]", res, res.Kind, int64(minBufferBudget), limit)
	}
	if bufferBudget.Load() != res.Int() {
		t.Fatalf("live budget %d != returned %d", bufferBudget.Load(), res.Int())
	}
}

// A request that is accepted but never answered (the program threw between
// accept and respond, or is slow) must not park the handler goroutine and
// client forever: the engine answers 503 after respondTimeout and unparks.
func TestUnansweredRequestTimesOut(t *testing.T) {
	ResetForTest()
	old := respondTimeout
	respondTimeout = 150 * time.Millisecond
	defer func() { respondTimeout = old }()

	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	// Accept the request but deliberately never respond. Parked before the
	// request is sent, so the respond timer answers, not the admit timer.
	go func() {
		_, _ = acceptFn(noCtx, []Value{srv})
	}()
	waitParked(t, "select", "acceptFn", 1)

	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("unanswered request status = %d, want 503", resp.StatusCode)
	}
}

// A client that trickles its request body is dropped: the body read runs under
// bodyReadTimeout and answers 408 when it expires.
func TestSlowBodyTimesOut(t *testing.T) {
	ResetForTest()
	old := bodyReadTimeout
	bodyReadTimeout = 200 * time.Millisecond
	defer func() { bodyReadTimeout = old }()

	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	// Raw client: send headers declaring a body, then stall mid-body.
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	fmt.Fprintf(c, "POST / HTTP/1.1\r\nHost: %s\r\nContent-Length: 1000\r\n\r\npartial", addr)

	c.SetReadDeadline(time.Now().Add(testslow.Scale(5 * time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Errorf("stalled body status = %d, want 408", resp.StatusCode)
	}
}

// optionsValBody is optionsVal with an explicit bodyTimeoutMs.
func optionsValBody(maxBody, inFlight, bodyMs int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "Options", []runtime.StructField{
		{Name: "maxBodyBytes", Value: runtime.IntVal(maxBody)},
		{Name: "maxInFlight", Value: runtime.IntVal(inFlight)},
		{Name: "respondTimeoutMs", Value: runtime.IntVal(0)},
		{Name: "bodyTimeoutMs", Value: runtime.IntVal(bodyMs)},
	})
}

// trickle opens a connection that sends headers declaring a body, then one byte
// of it, and stalls.
func trickle(t *testing.T, addr string, contentLength int) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	fmt.Fprintf(c, "POST / HTTP/1.1\r\nHost: %s\r\nContent-Length: %d\r\n\r\n{", addr, contentLength)
	return c
}

// SECURITY: slow uploads must not stall the server. With every admission slot's
// worth of connections trickling a body (and more), an ordinary request is still
// answered at once, because the body is read before a slot is taken.
func TestSlowBodiesDoNotBlockOtherRequests(t *testing.T) {
	ResetForTest()
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsVal(0, 2)})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srv})
	addrV, _ := addressFn(noCtx, []Value{srv})
	addr := addrV.Str()
	st, err := resolveServer("test", srv.Fields()[0].Value.Int())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		c := trickle(t, addr, 60000)
		defer c.Close()
	}
	// Each trickling handler reserves its first chunk on entering the body read.
	waitFor(t, "6 trickling handlers reading", func() bool { return st.buffered.Load() >= 6*minBodyChunk })
	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})
	client := &http.Client{Timeout: testslow.Scale(3 * time.Second)}
	resp, err := client.Get("http://" + addr + "/health")
	if err != nil {
		t.Fatalf("GET with slow uploads pending: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
}

// httpd.Options.bodyTimeoutMs sets the whole-body deadline per server.
func TestBodyTimeoutOption(t *testing.T) {
	ResetForTest()
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsValBody(0, 0, 150)})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srv})
	addrV, _ := addressFn(noCtx, []Value{srv})
	start := time.Now()
	c := trickle(t, addrV.Str(), 1000)
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(testslow.Scale(5 * time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	resp.Body.Close()
	took := time.Since(start)
	if resp.StatusCode != http.StatusRequestTimeout || took < 150*time.Millisecond || took > testslow.Scale(2*time.Second) {
		t.Errorf("status = %d after %v, want 408 near 150 ms", resp.StatusCode, took)
	}
	if _, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsValBody(0, 0, -1)}); err == nil ||
		!strings.Contains(err.Error(), "bodyTimeoutMs") {
		t.Errorf("negative bodyTimeoutMs err = %v", err)
	}
}

// Body buffers are bounded by bytes held, not by slots: with a budget of one
// 1000-byte body (maxInFlight 1), a pending upload holding part of it leaves too
// little for a second body, which is answered 503 with Retry-After.
func TestBodyBufferBudget(t *testing.T) {
	ResetForTest()
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsVal(1000, 1)})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srv})
	addrV, _ := addressFn(noCtx, []Value{srv})
	addr := addrV.Str()
	st, err := resolveServer("test", srv.Fields()[0].Value.Int())
	if err != nil {
		t.Fatal(err)
	}
	c := trickle(t, addr, 900)
	defer c.Close()
	waitFor(t, "the trickling upload to reserve a buffer", func() bool { return st.buffered.Load() != 0 })
	resp, err := http.Post("http://"+addr+"/", "text/plain", strings.NewReader(strings.Repeat("x", 600)))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Errorf("status = %d (Retry-After %q), want 503 with Retry-After", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	c.Close()
	waitFor(t, "the budget to be returned", func() bool { return st.buffered.Load() == 0 })
}

// A request that is never pulled off the accept queue (the program is stuck
// between listen and accept) must not park its handler goroutine forever; it
// answers 503 after respondTimeout.
func TestNeverAcceptedRequestTimesOut(t *testing.T) {
	ResetForTest()
	old := respondTimeout
	respondTimeout = 150 * time.Millisecond
	defer func() { respondTimeout = old }()

	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	// No acceptFn call at all: the reqs channel is never drained.
	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("never-accepted request status = %d, want 503", resp.StatusCode)
	}
}

// A client that stops reading the response must not pin its handler (and its
// admission slot) forever: the per-response write deadline aborts the stalled
// write. Without it, a large body to a non-reading client blocks in w.Write
// until the connection dies on its own.
func TestSlowReadResponseTimesOut(t *testing.T) {
	ResetForTest()
	old := writeTimeout
	writeTimeout = 300 * time.Millisecond
	defer func() { writeTimeout = old }()

	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})
	assertStalledWriteAborted(t, srv, addr, "writeTimeout (300ms)")
}

// httpd.Options.writeTimeoutMs sets the write bound per server, in place of the
// 5 minute default.
func TestWriteTimeoutOption(t *testing.T) {
	ResetForTest()
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), runtime.NamespacedStructVal(LibraryName, "Options", []runtime.StructField{
		{Name: "writeTimeoutMs", Value: runtime.IntVal(300)},
	})})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srv})
	addrV, _ := addressFn(noCtx, []Value{srv})
	assertStalledWriteAborted(t, srv, addrV.Str(), "writeTimeoutMs (300ms)")

	_, err = listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), runtime.NamespacedStructVal(LibraryName, "Options", []runtime.StructField{
		{Name: "writeTimeoutMs", Value: runtime.IntVal(-1)},
	})})
	if err == nil || !strings.Contains(err.Error(), "writeTimeoutMs") {
		t.Errorf("negative writeTimeoutMs: err = %v", err)
	}
}

// assertStalledWriteAborted sends a large response to a client that does not
// read it and checks the server's write deadline (which must be well under a
// second, named by what) closes the connection.
func assertStalledWriteAborted(t *testing.T, srv Value, addr, what string) {
	t.Helper()
	// Body larger than the combined kernel send + receive buffers (wmem_max +
	// tcp_rmem max, ~36 MiB on this host), so the write genuinely blocks on a
	// non-reading client rather than being absorbed - only then does the
	// deadline get exercised.
	big := strings.Repeat("x", 128<<20)
	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal(big)})
	})

	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: %s\r\n\r\n", addr)

	// Do NOT read while the server writes (beyond one byte showing the write
	// has begun): the kernel buffers fill (~36 MiB) and the write blocks. Past
	// the write timeout the deadline must fire, aborting the write, ending the
	// handler and freeing its admission slot. Without it the handler stays in
	// w.Write and keeps the slot for as long as the client does not read.
	st, err := resolveServer("test", srv.Fields()[0].Value.Int())
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadDeadline(time.Now().Add(testslow.Scale(5 * time.Second)))
	if _, err := c.Read(make([]byte, 1)); err != nil {
		t.Fatalf("first byte: %v", err)
	}
	waitFor(t, what+" to abort the stalled write and free the slot", func() bool { return len(st.sem) == 0 })
	// The socket now holds the buffered prefix followed by EOF.
	c.SetReadDeadline(time.Now().Add(testslow.Scale(5 * time.Second)))
	buf := make([]byte, 64<<10)
	var readErr error
	for {
		_, readErr = c.Read(buf)
		if readErr != nil {
			break
		}
	}
	if os.IsTimeout(readErr) {
		t.Errorf("%s: the drain hit the read deadline (connection stayed open)", what)
	}
}

// An idle keep-alive connection must be closed by the server after
// idleTimeout: ReadHeaderTimeout does not bound the gap between requests, so
// without IdleTimeout a client could hold a goroutine + fd open forever by
// sending one request then idling (connection-exhaustion Slowloris).
func TestIdleKeepAliveTimesOut(t *testing.T) {
	ResetForTest()
	oldIdle := idleTimeout
	idleTimeout = 300 * time.Millisecond
	defer func() { idleTimeout = oldIdle }()

	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("hi")})
	})

	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	// One complete request/response, then go idle (send nothing more).
	fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: %s\r\n\r\n", addr)
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	// The idle connection must be closed by the server well inside this bound.
	c.SetReadDeadline(time.Now().Add(testslow.Scale(5 * time.Second)))
	start := time.Now()
	_, readErr := br.Read(make([]byte, 1))
	if os.IsTimeout(readErr) {
		t.Errorf("idle connection was not closed: read hit its deadline after %v", time.Since(start))
	}
	if elapsed := time.Since(start); elapsed > testslow.Scale(2*time.Second) {
		t.Errorf("idle close took %v (want ~idleTimeout)", elapsed)
	}
}

// TestEtagMatches pins the RFC 7232 If-None-Match parsing the engine does for
// httpd.etag: exact quoted, "*", comma list, and the W/ weak
// prefix a cache/proxy may add; a non-match and an empty header return false.
func TestEtagMatches(t *testing.T) {
	cases := []struct {
		inm    string
		want   bool
		reason string
	}{
		{`"v1"`, true, "exact quoted"},
		{`v1`, false, "an unquoted value is no entity-tag"},
		{`*`, true, "star matches any"},
		{`"v0", "v1"`, true, "comma list contains it"},
		{`W/"v1"`, true, "weak prefix stripped"},
		{`"v2"`, false, "different tag"},
		{``, false, "empty header"},
		{`"v10"`, false, "no substring false-positive"},
		{`"x,v1,y"`, false, "part of another tag"},
		{`v0, v1`, false, "unquoted list"},
		{`"v0`, false, "unterminated"},
		{`, ,"v0",W/ "v1"`, true, "empty list elements"},
	}
	for _, c := range cases {
		if got := etagMatches(c.inm, `"v1"`); got != c.want {
			t.Errorf("etagMatches(%q) = %v, want %v (%s)", c.inm, got, c.want, c.reason)
		}
	}
	for _, inm := range []string{`"a,b"`, `"x", "a,b"`, `W/"a,b", "x"`} {
		if !etagMatches(inm, `"a,b"`) {
			t.Errorf("etagMatches(%q) = false for the tag a,b", inm)
		}
	}
	if etagMatches("W/,", `""`) {
		t.Error("an empty tag matches a list without tags")
	}
}

// TestEtagHeaderLines: If-None-Match is a list header, so its tags may come in
// several lines.
func TestEtagHeaderLines(t *testing.T) {
	rs, req := bareReq(t, http.MethodGet, "/x", http.Header{"If-None-Match": {`"v0"`, `"v1"`}})
	if v, err := etagFn(noCtx, []Value{req, runtime.StringVal("v1")}); err != nil || !v.Bool() || rs.status != http.StatusNotModified {
		t.Errorf("etag = %v, %v, status %d; want a 304", v, err, rs.status)
	}
}

// TestEtagConditionalGET drives httpd.etag end to end: the first GET (no
// validator) gets the full body plus an ETag, and a second GET carrying that
// ETag as If-None-Match gets a bodyless 304 - and the handler sees etag return
// true so it stops.
func TestEtagConditionalGET(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	// First request: no If-None-Match, so etag returns false and the handler
	// sends the full body.
	var firstRet Value
	var wg sync.WaitGroup
	wg.Add(1)
	serveOnce(srv, func(req Value) {
		defer wg.Done()
		firstRet, _ = etagFn(noCtx, []Value{req, runtime.StringVal("v1")})
		if !firstRet.Bool() {
			_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("full body")})
		}
	})
	resp, err := http.Get("http://" + addr + "/asset")
	if err != nil {
		t.Fatalf("GET 1: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	wg.Wait()
	if firstRet.Bool() {
		t.Errorf("first etag() = true, want false (no If-None-Match)")
	}
	if resp.StatusCode != 200 || string(body) != "full body" {
		t.Errorf("first response = %d %q, want 200 %q", resp.StatusCode, string(body), "full body")
	}
	if et := resp.Header.Get("ETag"); et != `"v1"` {
		t.Errorf("first ETag = %q, want %q", et, `"v1"`)
	}

	// Second request: If-None-Match carries the tag, so etag claims a 304 and
	// returns true; the handler stops without sending a body.
	var secondRet Value
	wg.Add(1)
	serveOnce(srv, func(req Value) {
		defer wg.Done()
		secondRet, _ = etagFn(noCtx, []Value{req, runtime.StringVal("v1")})
		if !secondRet.Bool() {
			_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("full body")})
		}
	})
	req, _ := http.NewRequest("GET", "http://"+addr+"/asset", nil)
	req.Header.Set("If-None-Match", `"v1"`)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET 2: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	wg.Wait()
	if !secondRet.Bool() {
		t.Errorf("second etag() = false, want true (If-None-Match matched)")
	}
	if resp2.StatusCode != http.StatusNotModified {
		t.Errorf("second status = %d, want 304", resp2.StatusCode)
	}
	if len(body2) != 0 {
		t.Errorf("304 carried a body %q, want empty", string(body2))
	}
	if et := resp2.Header.Get("ETag"); et != `"v1"` {
		t.Errorf("304 ETag = %q, want %q (validator belongs on a 304)", et, `"v1"`)
	}
}

// TestServeFileEtag: serveFile on a server with Options.etag sets a
// content-hash ETag, and a conditional GET carrying it gets a bodyless 304
// (via http.ServeContent).
func TestServeFileEtag(t *testing.T) {
	ResetForTest()
	dir := t.TempDir()
	content := []byte("<h1>cached</h1>")
	fpath := filepath.Join(dir, "index.html")
	if err := os.WriteFile(fpath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	wantTag := sha256Tag(content)

	srv, addr := startEtagServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	serveOnce(srv, func(req Value) {
		_, _ = serveFileFn(noCtx, []Value{req, runtime.StringVal(fpath)})
	})
	resp, err := http.Get("http://" + addr + "/whatever")
	if err != nil {
		t.Fatalf("GET 1: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != string(content) {
		t.Errorf("first = %d %q, want 200 %q", resp.StatusCode, string(body), string(content))
	}
	if et := resp.Header.Get("ETag"); et != wantTag {
		t.Errorf("ETag = %q, want %q (quoted sha256)", et, wantTag)
	}

	serveOnce(srv, func(req Value) {
		_, _ = serveFileFn(noCtx, []Value{req, runtime.StringVal(fpath)})
	})
	req, _ := http.NewRequest("GET", "http://"+addr+"/whatever", nil)
	req.Header.Set("If-None-Match", wantTag)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET 2: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotModified {
		t.Errorf("conditional GET status = %d, want 304", resp2.StatusCode)
	}
	if len(body2) != 0 {
		t.Errorf("304 carried a body %q", string(body2))
	}
}

// TestServeFileEtagInvalidatesOnEdit: editing the file (new bytes + a later
// mtime) yields a new ETag - the mtime+size-keyed cache does not serve a stale
// digest.
func TestServeFileEtagInvalidatesOnEdit(t *testing.T) {
	ResetForTest()
	dir := t.TempDir()
	fpath := filepath.Join(dir, "a.txt")
	v1 := []byte("one")
	if err := os.WriteFile(fpath, v1, 0o644); err != nil {
		t.Fatal(err)
	}
	if tag := contentEtag(fpath); tag != sha256Tag(v1) {
		t.Fatalf("tag v1 = %q, want %q", tag, sha256Tag(v1))
	}
	// Rewrite with different bytes and force a later mtime so the change is
	// visible even if the two writes land in the same filesystem-time tick.
	v2 := []byte("two!!")
	if err := os.WriteFile(fpath, v2, 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(fpath, future, future); err != nil {
		t.Fatal(err)
	}
	if tag := contentEtag(fpath); tag != sha256Tag(v2) {
		t.Errorf("tag v2 = %q, want %q (stale cache not invalidated)", tag, sha256Tag(v2))
	}
}

// TestServeDirEtag: serveDir on a server with Options.etag maps the request
// path under root and sets a content ETag.
func TestServeDirEtag(t *testing.T) {
	ResetForTest()
	dir := t.TempDir()
	content := []byte("body{}")
	if err := os.WriteFile(filepath.Join(dir, "style.css"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	srv, addr := startEtagServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	serveOnce(srv, func(req Value) {
		_, _ = serveDirFn(noCtx, []Value{req, runtime.StringVal(dir)})
	})
	resp, err := http.Get("http://" + addr + "/style.css")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != string(content) {
		t.Errorf("response = %d %q, want 200 %q", resp.StatusCode, string(body), string(content))
	}
	if et := resp.Header.Get("ETag"); et != sha256Tag(content) {
		t.Errorf("ETag = %q, want %q", et, sha256Tag(content))
	}
}

// httpd.Options.respondTimeoutMs sets the deadline per server; a handler that
// replies after it gets an error naming the timeout (not a generic "not open"),
// and httpd.isOpen tells it the request is no longer waiting.
func TestRespondTimeoutOption(t *testing.T) {
	ResetForTest()
	// Long enough that the handler reads isOpen / timedOut before it passes.
	respond := testslow.Scale(500 * time.Millisecond)
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsValRespond(0, 0, respond.Milliseconds())})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srv})
	addrV, _ := addressFn(noCtx, []Value{srv})

	type late struct {
		openBefore, openAfter         bool
		timedOutBefore, timedOutAfter bool
		err                           error
	}
	got := make(chan late, 1)
	answered := make(chan struct{})
	go func() {
		req, err := acceptFn(noCtx, []Value{srv})
		if err != nil {
			got <- late{err: err}
			return
		}
		before, _ := isOpenFn(noCtx, []Value{req})
		tBefore, _ := timedOutFn(noCtx, []Value{req})
		<-answered // the client has its 503: the deadline has passed
		after, _ := isOpenFn(noCtx, []Value{req})
		tAfter, _ := timedOutFn(noCtx, []Value{req})
		_, rerr := respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("late")})
		got <- late{before.Bool(), after.Bool(), tBefore.Bool(), tAfter.Bool(), rerr}
	}()

	start := time.Now()
	resp, err := http.Get("http://" + addrV.Str() + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	close(answered)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", resp.StatusCode)
	}
	if took := time.Since(start); took < respond || took > respond+testslow.Scale(2*time.Second) {
		t.Errorf("answered after %v; the per-server %v deadline was not used", took, respond)
	}
	l := <-got
	if !l.openBefore || l.openAfter {
		t.Errorf("isOpen before/after the deadline = %t/%t, want true/false", l.openBefore, l.openAfter)
	}
	if l.timedOutBefore || !l.timedOutAfter {
		t.Errorf("timedOut before/after the deadline = %t/%t, want false/true", l.timedOutBefore, l.timedOutAfter)
	}
	if l.err == nil || !strings.Contains(l.err.Error(), "respond timeout") {
		t.Errorf("late respond error = %v, want one naming the respond timeout", l.err)
	}
	if k := thrownKind(t, l.err); k != "closed" {
		t.Errorf("late respond error kind = %q, want \"closed\"", k)
	}

	// A negative value is rejected (an unbounded wait would leak per request).
	if _, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsValRespond(0, 0, -1)}); err == nil {
		t.Error("respondTimeoutMs < 0 should be rejected")
	}
	// math.MAX_INT, "none" for other timeouts, is refused by name (M32.20).
	_, err = listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsValRespond(0, 0, math.MaxInt64)})
	if err == nil || !strings.Contains(err.Error(), "cannot be math.MAX_INT (no deadline)") {
		t.Errorf("respondTimeoutMs math.MAX_INT: err %v, want the bounded-timeout refusal", err)
	}
}

// rawRequest sends one raw HTTP/1.1 request line and returns the status code.
func rawRequest(t *testing.T, addr, requestLine string) int {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	fmt.Fprintf(c, "%s\r\nHost: x\r\nConnection: close\r\n\r\n", requestLine)
	c.SetReadDeadline(time.Now().Add(testslow.Scale(3 * time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatalf("%s: read response: %v", requestLine, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// serveLoop answers every accepted request with handler until the server stops.
func serveLoop(srv Value, handler func(req Value)) {
	go func() {
		for {
			req, err := acceptFn(noCtx, []Value{srv})
			if err != nil {
				return
			}
			handler(req)
		}
	}()
}

// A request without a body reserves no body buffer, so it is served even while
// uploads hold the whole budget (a health check must not get "server busy").
func TestBodilessRequestServedWhenBudgetFull(t *testing.T) {
	ResetForTest()
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optionsVal(1000, 1)})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srv})
	addrV, _ := addressFn(noCtx, []Value{srv})
	st, _ := resolveServer("test", srv.Fields()[0].Value.Int())
	c := trickle(t, addrV.Str(), 900)
	defer c.Close()
	waitFor(t, "the trickling upload to reserve a buffer", func() bool { return st.buffered.Load() != 0 })
	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})
	if got := rawRequest(t, addrV.Str(), "GET /health HTTP/1.1"); got != http.StatusOK {
		t.Errorf("GET while the budget is in use = %d, want 200", got)
	}
}

// A body with a declared Content-Length is buffered at that size (plus the one
// byte that detects an overlong body), not rounded up to the next doubling.
func TestKnownLengthBodyNotOverAllocated(t *testing.T) {
	st := &serverState{bufBudget: 1 << 20, serverLimits: serverLimits{maxBody: 1 << 20, bodyTimeout: time.Second}}
	rc := http.NewResponseController(httptest.NewRecorder())
	body, held, err := st.readBody(rc, strings.NewReader(strings.Repeat("x", 600)), 600)
	if err != nil || len(body) != 600 {
		t.Fatalf("readBody = %d bytes, %v", len(body), err)
	}
	if held != 601 || st.buffered.Load() != 601 {
		t.Errorf("held %d (budget used %d), want 601", held, st.buffered.Load())
	}
}

// SECURITY: serveDir never lists a directory unless the server opted in, and
// never serves a dotfile; `.well-known/` stays reachable.
func TestServeDirNoListingNoDotfiles(t *testing.T) {
	ResetForTest()
	dir := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".env", "SECRET=1")
	write(".git/config", "[core]")
	write("sub/.htpasswd", "u:p")
	write("sub/a.txt", "a")
	write("site/index.html", "<h1>hi</h1>")
	write(".well-known/acme-challenge/tok", "proof")
	serve := func(opts Value) string {
		srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), opts})
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		t.Cleanup(func() { shutdownFn(noCtx, []Value{srv}) })
		serveLoop(srv, func(req Value) { _, _ = serveDirFn(noCtx, []Value{req, runtime.StringVal(dir)}) })
		addrV, _ := addressFn(noCtx, []Value{srv})
		return addrV.Str()
	}
	addr := serve(optionsVal(0, 0))
	for path, want := range map[string]int{
		"/":                               http.StatusNotFound,
		"/sub/":                           http.StatusNotFound,
		"/sub/a.txt":                      http.StatusOK,
		"/site/":                          http.StatusOK,
		"/.env":                           http.StatusNotFound,
		"/.git/config":                    http.StatusNotFound,
		"/sub/.htpasswd":                  http.StatusNotFound,
		"/.well-known/acme-challenge/tok": http.StatusOK,
	} {
		if got := rawRequest(t, addr, "GET "+path+" HTTP/1.1"); got != want {
			t.Errorf("GET %s = %d, want %d", path, got, want)
		}
	}
	listing := runtime.NamespacedStructVal(LibraryName, "Options", []runtime.StructField{
		{Name: "dirListing", Value: runtime.BoolVal(true)},
	})
	addr = serve(listing)
	if got := rawRequest(t, addr, "GET /sub/ HTTP/1.1"); got != http.StatusOK {
		t.Errorf("GET /sub/ with dirListing = %d, want 200", got)
	}
	if got := rawRequest(t, addr, "GET /.git/config HTTP/1.1"); got != http.StatusNotFound {
		t.Errorf("GET /.git/config with dirListing = %d, want 404", got)
	}
}

// SECURITY: a decoded path with a `.` or `..` segment is refused before the
// program sees it, so neither httpd.path nor a route parameter can carry one.
func TestDotSegmentsRejected(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})
	seen := make(chan string, 8)
	serveLoop(srv, func(req Value) {
		p, _ := pathFn(noCtx, []Value{req})
		seen <- p.Str()
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})
	for _, line := range []string{
		"GET /a/../admin HTTP/1.1",
		"GET /static/..%2F..%2Fetc%2Fpasswd HTTP/1.1",
		"GET /./x HTTP/1.1",
		"GET /a/%2E%2E/b HTTP/1.1",
	} {
		if got := rawRequest(t, addr, line); got != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", line, got)
		}
	}
	if got := rawRequest(t, addr, "GET /a/..b/.c/x.y HTTP/1.1"); got != http.StatusOK {
		t.Errorf("dots inside names = %d, want 200", got)
	}
	if p := <-seen; p != "/a/..b/.c/x.y" {
		t.Errorf("program saw %q, want only the clean path", p)
	}
}

// setHeader rejects what net/http would silently drop or rewrite.
func TestSetHeaderRejectsInvalid(t *testing.T) {
	ResetForTest()
	rs := &reqState{done: make(chan struct{}), status: 200, r: &http.Request{URL: &url.URL{Path: "/"}}}
	id := registerReq(rs)
	defer unregisterReq(id)
	req := makeRequest(id)
	set := func(name, value string) error {
		_, err := setHeaderFn(noCtx, []Value{req, runtime.StringVal(name), runtime.StringVal(value)})
		return err
	}
	for _, name := range []string{"", "X A", "X-A: 1\r\nX-B", "Xé", "X(A)"} {
		if set(name, "v") == nil {
			t.Errorf("setHeader name %q accepted", name)
		}
	}
	for _, value := range []string{"v\r\nX-Injected: 1", "a\nb", "a\x00b", "a\x7fb"} {
		if set("X-A", value) == nil {
			t.Errorf("setHeader value %q accepted", value)
		}
	}
	if err := set("Set-Cookie", "a=b; Path=/\tx"); err != nil {
		t.Errorf("valid header rejected: %v", err)
	}
	if len(rs.respHeaders) != 1 {
		t.Errorf("headers stored = %d, want only the valid one", len(rs.respHeaders))
	}
}

// removeHeader drops every line of a name, whatever its case, and leaves the
// other headers; after the answer it is kind "closed".
func TestRemoveHeader(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})

	var late, bad error
	done := make(chan struct{})
	serveOnce(srv, func(req Value) {
		defer close(done)
		str := runtime.StringVal
		for _, h := range [][2]string{
			{"Content-Encoding", "gzip"}, {"content-encoding", "br"}, {"Content-Length", "99"},
			{"Set-Cookie", "a=1"}, {"Set-Cookie", "b=2"}, {"X-Keep", "yes"},
		} {
			_, _ = setHeaderFn(noCtx, []Value{req, str(h[0]), str(h[1])})
		}
		_, _ = etagFn(noCtx, []Value{req, str("v1")})
		for _, name := range []string{"CONTENT-ENCODING", "Content-Length", "Set-Cookie", "ETag", "X-Never-Set"} {
			if _, err := removeHeaderFn(noCtx, []Value{req, str(name)}); err != nil {
				t.Errorf("removeHeader %s: %v", name, err)
			}
		}
		_, bad = removeHeaderFn(noCtx, []Value{req, str("X A")})
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(500), str("no")})
		_, late = removeHeaderFn(noCtx, []Value{req, str("X-Keep")})
	})

	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	<-done
	for _, name := range []string{"Content-Encoding", "Set-Cookie", "ETag"} {
		if v := resp.Header.Values(name); len(v) != 0 {
			t.Errorf("%s still sent: %q", name, v)
		}
	}
	if v := resp.Header.Get("X-Keep"); v != "yes" {
		t.Errorf("X-Keep = %q", v)
	}
	if resp.StatusCode != 500 {
		t.Errorf("status = %d", resp.StatusCode)
	}
	if bad == nil {
		t.Error("an invalid name was accepted")
	}
	if k := thrownKind(t, late); k != "closed" {
		t.Errorf("after the answer: kind %q (%v), want closed", k, late)
	}
}

// httpd.etag rejects a tag that cannot sit inside the entity-tag quotes.
func TestEtagRejectsInvalidTag(t *testing.T) {
	ResetForTest()
	rs := &reqState{done: make(chan struct{}), status: 200, r: &http.Request{URL: &url.URL{Path: "/"}, Header: http.Header{}}}
	id := registerReq(rs)
	defer unregisterReq(id)
	req := makeRequest(id)
	for _, tag := range []string{`a"b`, "a b", "a\r\nb", "a\x7f"} {
		if _, err := etagFn(noCtx, []Value{req, runtime.StringVal(tag)}); err == nil {
			t.Errorf("etag %q accepted", tag)
		}
	}
	if _, err := etagFn(noCtx, []Value{req, runtime.StringVal("v1-abc/def")}); err != nil {
		t.Errorf("valid tag rejected: %v", err)
	}
}

// httpd.respond takes a final status only: a 1xx is informational.
func TestRespondRejectsInformationalStatus(t *testing.T) {
	ResetForTest()
	rs := &reqState{done: make(chan struct{}), status: 200, r: &http.Request{URL: &url.URL{Path: "/"}}}
	id := registerReq(rs)
	defer unregisterReq(id)
	req := makeRequest(id)
	for _, status := range []int64{100, 101, 103, 199, 1000} {
		if _, err := respondFn(noCtx, []Value{req, runtime.IntVal(status), runtime.StringVal("")}); err == nil {
			t.Errorf("respond %d accepted", status)
		}
	}
	if _, err := respondFn(noCtx, []Value{req, runtime.IntVal(204), runtime.StringVal("")}); err != nil {
		t.Errorf("respond 204: %v", err)
	}
}

// selfSignedPEM returns a throwaway certificate and key for 127.0.0.1.
func selfSignedPEM(t *testing.T) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})
}

// listen with options with a certificate honours the unix: prefix like listen does.
func TestListenTLSUnixSocket(t *testing.T) {
	ResetForTest()
	certPEM, keyPEM := selfSignedPEM(t)
	sock := filepath.Join(t.TempDir(), "tls.sock")
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("unix:" + sock), runtime.NamespacedStructVal(LibraryName, "Options", []runtime.StructField{
		{Name: "certPem", Value: runtime.BytesVal(certPEM)},
		{Name: "keyPem", Value: runtime.BytesVal(keyPEM)},
	})})
	if err != nil {
		t.Fatalf("listen TLS unix: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srv})
	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("tls")})
	})
	client := &http.Client{Timeout: testslow.Scale(3 * time.Second), Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}
	resp, err := client.Get("https://unix/")
	if err != nil {
		t.Fatalf("GET over unix TLS: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "tls" {
		t.Errorf("body = %q", b)
	}
}

// httpd.shutdown closes connections still busy after the grace period, so a
// shut-down server stops serving a long download.
func TestShutdownClosesBusyConnections(t *testing.T) {
	ResetForTest()
	old := shutdownGrace
	shutdownGrace = 100 * time.Millisecond
	defer func() { shutdownGrace = old }()
	srv, addr := startServer(t)
	const size = 64 << 20
	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.BytesVal(make([]byte, size))})
	})
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	one := make([]byte, 1)
	c.SetReadDeadline(time.Now().Add(testslow.Scale(3 * time.Second)))
	if _, err := c.Read(one); err != nil {
		t.Fatalf("first byte: %v", err)
	}
	start := time.Now()
	shutdownFn(noCtx, []Value{srv})
	if d := time.Since(start); d > testslow.Scale(2*time.Second) {
		t.Errorf("shutdown took %v", d)
	}
	c.SetReadDeadline(time.Now().Add(testslow.Scale(5 * time.Second)))
	n, err := io.Copy(io.Discard, c)
	if n >= size {
		t.Errorf("received the whole %d-byte download after shutdown", n)
	}
	if os.IsTimeout(err) {
		t.Errorf("connection still open after shutdown (%d bytes read)", n)
	}
}

// httpd.query parses the query string once per request, however many
// parameters the handler reads.
func TestQueryParsedOnce(t *testing.T) {
	var q []string
	for i := 0; i < 50; i++ {
		q = append(q, fmt.Sprintf("p%d=v%d", i, i))
	}
	rs := &reqState{r: httptest.NewRequest("GET", "/?"+strings.Join(q, "&"), nil), done: make(chan struct{}), status: 200}
	id := registerReq(rs)
	defer unregisterReq(id)
	args := []Value{makeRequest(id), runtime.StringVal("p25")}
	if v, err := queryFn(noCtx, args); err != nil || v.Str() != "v25" {
		t.Fatalf("query p25 = %q, %v", v.Str(), err)
	}
	if v, _ := queryFn(noCtx, []Value{args[0], runtime.StringVal("missing")}); v.Str() != "" {
		t.Errorf("query missing = %q", v.Str())
	}
	allocs := testing.AllocsPerRun(100, func() { _, _ = queryFn(noCtx, args) })
	if allocs > 2 {
		t.Errorf("httpd.query allocates %.0f times per call; the query string is re-parsed", allocs)
	}
}

// httpd.rawQuery returns the query string exactly as sent: still encoded, with
// repeated keys and their order intact, and "" when there is none.
func TestRawQuery(t *testing.T) {
	for target, want := range map[string]string{
		"/r?b=2&a=1&a=%20x&flag": "b=2&a=1&a=%20x&flag",
		"/r":                     "",
		"/r?":                    "",
	} {
		rs := &reqState{r: httptest.NewRequest("GET", target, nil), done: make(chan struct{}), status: 200}
		id := registerReq(rs)
		v, err := rawQueryFn(noCtx, []Value{makeRequest(id)})
		unregisterReq(id)
		if err != nil || v.Str() != want {
			t.Errorf("rawQuery(%s) = %q, %v; want %q", target, v.Str(), err, want)
		}
	}
}

// serveFile with Options.etag leaves the digest to the connection's
// goroutine: the program's handler returns without reading the file.
func TestServeFileEtagHashesOffCaller(t *testing.T) {
	ResetForTest()
	fpath := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(fpath, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	rs := &reqState{done: make(chan struct{}), status: 200, srv: &serverState{serverLimits: serverLimits{etag: true}}}
	id := registerReq(rs)
	defer unregisterReq(id)
	if _, err := serveFileFn(noCtx, []Value{makeRequest(id), runtime.StringVal(fpath)}); err != nil {
		t.Fatalf("serveFile: %v", err)
	}
	etagCacheMu.Lock()
	n := len(etagCache)
	etagCacheMu.Unlock()
	if n != 0 {
		t.Errorf("serveFile hashed the file on the caller (%d cache entries)", n)
	}
	if !rs.useServeFile || !rs.serveEtag {
		t.Errorf("request not marked for a content ETag: useServeFile=%v serveEtag=%v", rs.useServeFile, rs.serveEtag)
	}
}

// Concurrent requests for the same uncached file share one digest.
func TestContentEtagConcurrentMissesHashOnce(t *testing.T) {
	ResetForTest()
	fpath := filepath.Join(t.TempDir(), "a.bin")
	data := []byte("shared digest")
	if err := os.WriteFile(fpath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	var hashes sync.WaitGroup
	var mu sync.Mutex
	count := 0
	hashing := make(chan struct{}, 8)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	etagHashHook = func() {
		mu.Lock()
		count++
		mu.Unlock()
		hashing <- struct{}{}
		<-release
	}
	defer func() { etagHashHook = nil }()
	tags := make([]string, 8)
	for i := range tags {
		hashes.Add(1)
		go func(i int) {
			defer hashes.Done()
			tags[i] = contentEtag(fpath)
		}(i)
	}
	// Hold the first hash until the other 7 wait on its flight.
	select {
	case <-hashing:
	case <-time.After(testslow.Scale(10 * time.Second)):
		t.Fatal("no goroutine started hashing")
	}
	waitParked(t, "chan receive", "fileEtag", 7)
	unblock()
	hashes.Wait()
	for i, tag := range tags {
		if tag != sha256Tag(data) {
			t.Errorf("tag %d = %q, want %q", i, tag, sha256Tag(data))
		}
	}
	if count != 1 {
		t.Errorf("file hashed %d times for 8 concurrent misses, want 1", count)
	}
}

// shutdown frees the address before it returns, even straight after listen
// (before the serve goroutine has registered the listener).
func TestRelistenAfterShutdown(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	_, _ = shutdownFn(noCtx, []Value{srv})
	for i := 0; i < 100; i++ {
		s, err := listenFn(noCtx, []Value{runtime.StringVal(addr)})
		if err != nil {
			t.Fatalf("listen %d on %s after shutdown: %v", i, addr, err)
		}
		_, _ = shutdownFn(noCtx, []Value{s})
	}
}

// headerRequest sends a GET carrying one header of n bytes and returns the status.
func headerRequest(t *testing.T, addr string, n int) int {
	t.Helper()
	return rawRequest(t, addr, "GET / HTTP/1.1\r\nCookie: "+strings.Repeat("a=b;", n/4))
}

// Request headers are capped at 64 KiB by default (net/http allows 1 MiB), so
// header-only requests cannot grow memory past what the body budget bounds;
// httpd.Options.maxHeaderBytes raises or lowers the cap per server.
func TestMaxHeaderBytes(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})
	serveLoop(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})
	if got := headerRequest(t, addr, 8<<10); got != 200 {
		t.Errorf("8 KiB header: status %d, want 200", got)
	}
	if got := headerRequest(t, addr, 200<<10); got != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("200 KiB header: status %d, want 431", got)
	}

	opts := func(n int64) Value {
		return runtime.NamespacedStructVal(LibraryName, "Options", []runtime.StructField{
			{Name: "maxHeaderBytes", Value: runtime.IntVal(n)},
		})
	}
	big, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), opts(512 << 10)})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer shutdownFn(noCtx, []Value{big})
	bigAddr, _ := addressFn(noCtx, []Value{big})
	serveLoop(big, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})
	if got := headerRequest(t, bigAddr.Str(), 200<<10); got != 200 {
		t.Errorf("200 KiB header under a 512 KiB cap: status %d, want 200", got)
	}
	for _, bad := range []int64{-1, 2 << 20} {
		if _, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), opts(bad)}); err == nil || !strings.Contains(err.Error(), "maxHeaderBytes") {
			t.Errorf("maxHeaderBytes %d: err = %v", bad, err)
		}
	}
}

// bareReq registers a request state for method / path / headers, with no
// server behind it, for the accessors that only fill in the answer.
func bareReq(t *testing.T, method, p string, hdr http.Header) (*reqState, Value) {
	t.Helper()
	if hdr == nil {
		hdr = http.Header{}
	}
	rs := &reqState{
		done:   make(chan struct{}),
		status: 200,
		r:      &http.Request{Method: method, URL: &url.URL{Path: p}, Header: hdr},
	}
	id := registerReq(rs)
	t.Cleanup(func() { unregisterReq(id) })
	return rs, makeRequest(id)
}

// TestEtagWriteIsPreconditionFailed: a matching If-None-Match on a write is a
// failed precondition (412), not "not modified" (RFC 9110 13.1.2).
func TestEtagWriteIsPreconditionFailed(t *testing.T) {
	ResetForTest()
	for _, c := range []struct {
		method string
		want   int
	}{
		{http.MethodGet, http.StatusNotModified},
		{http.MethodHead, http.StatusNotModified},
		{http.MethodPut, http.StatusPreconditionFailed},
		{http.MethodPost, http.StatusPreconditionFailed},
	} {
		rs, req := bareReq(t, c.method, "/x", http.Header{"If-None-Match": {"*"}})
		ret, err := etagFn(noCtx, []Value{req, runtime.StringVal("v1")})
		if err != nil || !ret.Bool() {
			t.Fatalf("%s: etag = %v, %v; want true", c.method, ret, err)
		}
		if rs.status != c.want {
			t.Errorf("%s: status %d, want %d", c.method, rs.status, c.want)
		}
	}
}

// TestSetHeaderRefusesTransferEncoding: the engine frames the response.
func TestSetHeaderRefusesTransferEncoding(t *testing.T) {
	ResetForTest()
	_, req := bareReq(t, http.MethodGet, "/", nil)
	if _, err := setHeaderFn(noCtx, []Value{req, runtime.StringVal("transfer-encoding"), runtime.StringVal("gzip")}); err == nil {
		t.Fatal("setHeader accepted Transfer-Encoding")
	}
}

// TestRespondChecksContentLength: a Content-Length the body does not match is
// an error at respond, except where no body is sent (HEAD, 204, 304).
func TestRespondChecksContentLength(t *testing.T) {
	ResetForTest()
	cl := func(method string, status int64, declared, body string) error {
		_, req := bareReq(t, method, "/", nil)
		if _, err := setHeaderFn(noCtx, []Value{req, runtime.StringVal("Content-Length"), runtime.StringVal(declared)}); err != nil {
			t.Fatalf("setHeader: %v", err)
		}
		_, err := respondFn(noCtx, []Value{req, runtime.IntVal(status), runtime.StringVal(body)})
		return err
	}
	if err := cl(http.MethodGet, 200, "100", "short"); err == nil {
		t.Error("GET: a Content-Length of 100 for a 5-byte body was accepted")
	}
	if err := cl(http.MethodGet, 200, "5", "short"); err != nil {
		t.Errorf("GET: a correct Content-Length was refused: %v", err)
	}
	if err := cl(http.MethodHead, 200, "100", ""); err != nil {
		t.Errorf("HEAD: the length a GET would get was refused: %v", err)
	}
	if err := cl(http.MethodGet, 304, "100", ""); err != nil {
		t.Errorf("304: the length was refused: %v", err)
	}
}

// TestServeFileDirectoryNotListed: serveFile on a directory without an
// index.html is 404, as serveDir is, unless the server opted into listings.
func TestServeFileDirectoryNotListed(t *testing.T) {
	ResetForTest()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, etag := range []bool{false, true} {
		rs, req := bareReq(t, http.MethodGet, "/", nil)
		rs.srv = &serverState{serverLimits: serverLimits{etag: etag}}
		if _, err := serveFileFn(noCtx, []Value{req, runtime.StringVal(dir)}); err != nil {
			t.Fatalf("serveFile: %v", err)
		}
		if rs.status != http.StatusNotFound || rs.useServeFile {
			t.Errorf("status %d, useServeFile %v; want a 404 without ServeFile", rs.status, rs.useServeFile)
		}
	}
	rs, req := bareReq(t, http.MethodGet, "/", nil)
	rs.srv = &serverState{serverLimits: serverLimits{dirListing: true}}
	if _, err := serveFileFn(noCtx, []Value{req, runtime.StringVal(dir)}); err != nil {
		t.Fatalf("serveFile: %v", err)
	}
	if !rs.useServeFile {
		t.Error("with dirListing the directory should reach ServeFile")
	}
}

// thrownKind returns the kind a Jennifer program sees when a builtin returns
// err: it is thrown from a stub builtin and caught.
func thrownKind(t *testing.T, err error) string {
	t.Helper()
	prog, perr := parser.Parse(`use probe; try { probe.fail(); } catch (e) { probe.record($e.kind); }`)
	if perr != nil {
		t.Fatal(perr)
	}
	in := interpreter.New()
	var kind string
	in.RegisterNamespaced("probe", "fail", func(runtime.BuiltinCtx, []Value) (Value, error) { return runtime.Null(), err })
	in.RegisterNamespaced("probe", "record", func(_ runtime.BuiltinCtx, args []Value) (Value, error) {
		kind = args[0].Str()
		return runtime.Null(), nil
	})
	if rerr := in.Run(prog); rerr != nil {
		t.Fatalf("run: %v", rerr)
	}
	return kind
}
