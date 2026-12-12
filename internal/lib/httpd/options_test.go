// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"crypto/tls"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

func optsVal(fields ...runtime.StructField) Value {
	return runtime.NamespacedStructVal(LibraryName, "Options", fields)
}

func field(name string, v Value) runtime.StructField {
	return runtime.StructField{Name: name, Value: v}
}

// TestListenWithTLS (M29.48): httpd.Options.certPem / keyPem make listenWith
// serve TLS; one without the other is refused.
func TestListenWithTLS(t *testing.T) {
	ResetForTest()
	certPEM, keyPEM := selfSignedPEM(t)
	srv, err := listenWithFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(
		field("certPem", runtime.BytesVal(certPEM)),
		field("keyPem", runtime.BytesVal(keyPEM)))})
	if err != nil {
		t.Fatalf("listenWith TLS: %v", err)
	}
	defer shutdownFn(noCtx, []Value{srv})
	addr, _ := addressFn(noCtx, []Value{srv})
	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("tls")})
	})
	client := &http.Client{Timeout: testslow.Scale(3 * time.Second), Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	resp, err := client.Get("https://" + addr.Str() + "/")
	if err != nil {
		t.Fatalf("GET over TLS: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "tls" || resp.TLS == nil {
		t.Errorf("body = %q, TLS = %v", b, resp.TLS != nil)
	}

	_, err = listenWithFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(field("certPem", runtime.BytesVal(certPEM)))})
	if err == nil || !strings.Contains(err.Error(), "set both httpd.Options.certPem and keyPem") {
		t.Errorf("cert without key: %v", err)
	}
}

// TestEtagOption (M29.48): httpd.Options.etag makes serveFile and serveDir
// send a content ETag and answer a matching If-None-Match with 304; without
// it they send none.
func TestEtagOption(t *testing.T) {
	ResetForTest()
	dir := t.TempDir()
	content := []byte("<h1>cached</h1>")
	for _, name := range []string{"index.html", "a.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wantTag := sha256Tag(content)
	plain, plainAddr := startServer(t)
	defer shutdownFn(noCtx, []Value{plain})
	tagged, err := listenWithFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(field("etag", runtime.BoolVal(true)))})
	if err != nil {
		t.Fatal(err)
	}
	defer shutdownFn(noCtx, []Value{tagged})
	taggedAddr, _ := addressFn(noCtx, []Value{tagged})
	for _, c := range []struct {
		name    string
		srv     Value
		addr    string
		serve   func(req Value)
		wantTag string
		path    string
	}{
		{"serveFile plain", plain, plainAddr, func(req Value) {
			_, _ = serveFileFn(noCtx, []Value{req, runtime.StringVal(filepath.Join(dir, "index.html"))})
		}, "", "/"},
		{"serveFile etag", tagged, taggedAddr.Str(), func(req Value) {
			_, _ = serveFileFn(noCtx, []Value{req, runtime.StringVal(filepath.Join(dir, "index.html"))})
		}, wantTag, "/"},
		{"serveDir etag", tagged, taggedAddr.Str(), func(req Value) {
			_, _ = serveDirFn(noCtx, []Value{req, runtime.StringVal(dir)})
		}, wantTag, "/a.txt"},
	} {
		serveOnce(c.srv, c.serve)
		req, _ := http.NewRequest("GET", "http://"+c.addr+c.path, nil)
		req.Header.Set("If-None-Match", wantTag)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		_, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if got := resp.Header.Get("ETag"); got != c.wantTag {
			t.Errorf("%s: ETag %q, want %q", c.name, got, c.wantTag)
		}
		if wantStatus := map[bool]int{true: 304, false: 200}[c.wantTag != ""]; resp.StatusCode != wantStatus {
			t.Errorf("%s: status %d, want %d", c.name, resp.StatusCode, wantStatus)
		}
	}
}

// TestClosedServerAndRequest (M29.46): accept after shutdown, any call on a
// shut-down server and a call on an answered request are kind "closed"; a
// second shutdown does nothing.
func TestClosedServerAndRequest(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	got := make(chan Value, 1)
	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
		got <- req
	})
	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	req := <-got
	kindOf := func(err error) string {
		kind, _, _, _, _ := runtime.ClassifyError(err)
		return kind
	}
	_, err = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("again")})
	if k := kindOf(err); k != "closed" {
		t.Errorf("respond to an answered request: kind %q (%v)", k, err)
	}
	// The handler unregisters the request after writing the response.
	waitFor(t, "the handler to unregister the request", func() bool {
		_, err := methodFn(noCtx, []Value{req})
		return err != nil
	})
	_, err = methodFn(noCtx, []Value{req})
	if k := kindOf(err); k != "closed" {
		t.Errorf("method of a finished request: kind %q (%v)", k, err)
	}
	accepted := make(chan error, 1)
	go func() {
		_, err := acceptFn(noCtx, []Value{srv})
		accepted <- err
	}()
	waitParked(t, "select", "acceptFn", 1)
	if _, err := shutdownFn(noCtx, []Value{srv}); err != nil {
		t.Fatal(err)
	}
	if k := kindOf(<-accepted); k != "closed" {
		t.Errorf("accept woken by shutdown: kind %q", k)
	}
	if _, err := shutdownFn(noCtx, []Value{srv}); err != nil {
		t.Errorf("second shutdown: %v", err)
	}
	for name, fn := range map[string]runtime.Builtin{"accept": acceptFn, "address": addressFn, "maxInFlight": maxInFlightFn} {
		_, err := fn(noCtx, []Value{srv})
		if k := kindOf(err); k != "closed" {
			t.Errorf("%s after shutdown: kind %q (%v)", name, k, err)
		}
	}
}

// TestRemovedNames (M30.25): listenTLS / listenTLSWith (a certificate in
// httpd.Options instead) and serveFileEtag / serveDirEtag (httpd.Options.etag
// instead) are gone.
func TestRemovedNames(t *testing.T) {
	for _, name := range []string{"listenTLS", "listenTLSWith", "serveFileEtag", "serveDirEtag"} {
		prog, err := parser.Parse("use httpd; httpd." + name + "();")
		if err != nil {
			t.Fatal(err)
		}
		in := interpreter.New()
		Install(in)
		if err := in.Run(prog); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("httpd.%s: got %v, want an error naming it", name, err)
		}
	}
}
