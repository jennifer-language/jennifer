// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && unix

package httpdlib

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// Requests whose clients hung up while they waited, for a slot or for the
// program, give up their goroutine and connection and never reach the program.
func TestWaitingRequestEndsWithItsClient(t *testing.T) {
	ResetForTest()
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(field("maxInFlight", runtime.IntVal(1)))})
	if err != nil {
		t.Fatal(err)
	}
	defer shutdownFn(noCtx, []Value{srv})
	addr, _ := addressFn(noCtx, []Value{srv})
	st, err := resolveServer("test", srv.Fields()[0].Value.Int())
	if err != nil {
		t.Fatal(err)
	}
	// The first of these gets the slot and waits for httpd.accept, the others
	// wait for the slot.
	var clients []net.Conn
	const n = 5
	for i := 0; i < n; i++ {
		c, err := net.Dial("tcp", addr.Str())
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte("GET /gone HTTP/1.1\r\nHost: x\r\n\r\n"))
		clients = append(clients, c)
	}
	inHandler := func() int { return countParked("select", "makeHandler.func1", "(*Server).Serve") }
	waitFor(t, "the requests to wait", func() bool { return len(st.sem) == 1 && inHandler() == n })
	for _, c := range clients {
		_ = c.Close()
	}
	waitFor(t, "the waiting requests to end", func() bool { return len(st.sem) == 0 && inHandler() == 0 })

	serveOnce(srv, func(req Value) {
		p, _ := pathFn(noCtx, []Value{req})
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), p})
	})
	resp, err := http.Get("http://" + addr.Str() + "/alive")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); string(b) != "/alive" {
		t.Errorf("the program got the request for %q first", b)
	}
}

// A FIFO (or a device) in a served tree is not found; opening it does not block.
func TestServeFIFO(t *testing.T) {
	ResetForTest()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"pipe", "sub/index.html"} {
		if err := syscall.Mkfifo(filepath.Join(root, p), 0o644); err != nil {
			t.Skipf("mkfifo: %v", err)
		}
	}
	client := &http.Client{Timeout: testslow.Scale(5 * time.Second)}
	for _, opts := range []Value{
		optsVal(),
		optsVal(field("etag", runtime.BoolVal(true)), field("followSymlinks", runtime.BoolVal(true))),
		optsVal(field("dirListing", runtime.BoolVal(true)), field("etag", runtime.BoolVal(true))),
	} {
		srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), opts})
		if err != nil {
			t.Fatal(err)
		}
		addr, _ := addressFn(noCtx, []Value{srv})
		get := func(serve func(req Value), path string) {
			t.Helper()
			serveOnce(srv, serve)
			resp, err := client.Get("http://" + addr.Str() + path)
			if err != nil {
				t.Errorf("%s: %v", path, err)
				// Give the blocked open its writer, so that the test can end.
				for _, p := range []string{"pipe", "sub/index.html"} {
					if f, err := os.OpenFile(filepath.Join(root, p), os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
						_ = f.Close()
					}
				}
				return
			}
			_ = resp.Body.Close()
			if path == "/pipe" && resp.StatusCode != http.StatusNotFound {
				t.Errorf("%s: status %d, want 404", path, resp.StatusCode)
			}
		}
		get(func(req Value) { _, _ = serveDirFn(noCtx, []Value{req, runtime.StringVal(root)}) }, "/pipe")
		get(func(req Value) { _, _ = serveDirFn(noCtx, []Value{req, runtime.StringVal(root)}) }, "/sub/")
		get(func(req Value) {
			_, _ = serveFileFn(noCtx, []Value{req, runtime.StringVal(filepath.Join(root, "pipe"))})
		}, "/pipe")
		get(func(req Value) {
			_, _ = serveFileFn(noCtx, []Value{req, runtime.StringVal(filepath.Join(root, "sub"))})
		}, "/sub/")
		_, _ = shutdownFn(noCtx, []Value{srv})
	}
}
