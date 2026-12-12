// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// rawExchange sends a raw request and returns the status and body.
func rawExchange(t *testing.T, addr, req string) (int, string) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	fmt.Fprint(c, req)
	c.SetReadDeadline(time.Now().Add(testslow.Scale(3 * time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// httpd.header reads Host (which net/http keeps outside the header map) and
// joins repeated header lines; httpd.host is the requested host.
func TestHeaderHostAndRepeatedLines(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})
	serveOnce(srv, func(req Value) {
		h, _ := headerFn(noCtx, []Value{req, runtime.StringVal("host")})
		x, _ := headerFn(noCtx, []Value{req, runtime.StringVal("X-A")})
		ck, _ := headerFn(noCtx, []Value{req, runtime.StringVal("cookie")})
		host, _ := hostFn(noCtx, []Value{req})
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal(h.Str() + "|" + x.Str() + "|" + ck.Str() + "|" + host.Str())})
	})
	code, body := rawExchange(t, addr, "GET /h HTTP/1.1\r\nHost: example.test:8080\r\nX-A: 1\r\nX-A: 2\r\nCookie: a=1\r\nCookie: b=2\r\nConnection: close\r\n\r\n")
	if code != 200 || body != "example.test:8080|1, 2|a=1; b=2|example.test:8080" {
		t.Fatalf("got %d %q", code, body)
	}
}

// A malformed query (a bad percent escape, a `;` separator) is answered 400
// by the engine, as an invalid UTF-8 one is; url.Query dropped it silently.
func TestMalformedQueryIs400(t *testing.T) {
	ResetForTest()
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})
	serveLoop(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})
	for _, q := range []string{"a=%zz&a=2", "a=1;b=2"} {
		code, body := rawExchange(t, addr, "GET /x?"+q+" HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
		if code != 400 || body != "bad request: query is malformed\n" {
			t.Errorf("?%s: got %d %q", q, code, body)
		}
	}
	if code, _ := rawExchange(t, addr, "GET /x?a=1&b=%20 HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n"); code != 200 {
		t.Errorf("a well-formed query got %d", code)
	}
}

// httpd.serveFile serves the named file whatever the request URL ends in;
// http.ServeFile redirected a URL ending in /index.html to ./.
func TestServeFileIgnoresIndexHTMLURL(t *testing.T) {
	ResetForTest()
	fpath := filepath.Join(t.TempDir(), "a.html")
	if err := os.WriteFile(fpath, []byte("<p>a</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})
	serveOnce(srv, func(req Value) {
		_, _ = serveFileFn(noCtx, []Value{req, runtime.StringVal(fpath)})
	})
	code, body := rawExchange(t, addr, "GET /docs/index.html HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
	if code != 200 || body != "<p>a</p>" {
		t.Fatalf("got %d %q", code, body)
	}
}
