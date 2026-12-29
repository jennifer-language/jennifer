// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// echoPaths answers every request with its path until the server is shut down.
func echoPaths(srv Value) {
	go func() {
		for {
			req, err := acceptFn(noCtx, []Value{srv})
			if err != nil {
				return
			}
			p, _ := pathFn(noCtx, []Value{req})
			_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), p})
		}
	}()
}

// exchange writes raw in pieces of size step and returns "STATUS BODY" of every
// response until the server closes the connection or is quiet.
func exchange(t *testing.T, c net.Conn, raw string, step int) (answers []string, closed bool) {
	t.Helper()
	defer c.Close()
	for ; len(raw) > 0; raw = raw[min(step, len(raw)):] {
		if _, err := io.WriteString(c, raw[:min(step, len(raw))]); err != nil {
			break
		}
	}
	_ = c.SetReadDeadline(time.Now().Add(testslow.Scale(300 * time.Millisecond)))
	br := bufio.NewReader(c)
	for {
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			return answers, !os.IsTimeout(err)
		}
		b, _ := io.ReadAll(resp.Body)
		answers = append(answers, fmt.Sprintf("%d %s", resp.StatusCode, strings.TrimSpace(string(b))))
	}
}

// A request that states its body length in two ways is refused and nothing
// after it is read; one length keeps the connection in step.
func TestTwoBodyLengths(t *testing.T) {
	plain, _, plainAddr := streamServer(t)
	echoPaths(plain)
	secure, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(tlsOpts(t)...)})
	if err != nil {
		t.Fatal(err)
	}
	defer shutdownFn(noCtx, []Value{secure})
	secureAddr, _ := addressFn(noCtx, []Value{secure})
	echoPaths(secure)

	const next = "GET /next HTTP/1.1\r\nHost: x\r\n\r\n"
	const refused = "400 400 Bad Request"
	for _, c := range []struct {
		name, raw string
		want      []string
		closed    bool
	}{
		{"both", "POST /a HTTP/1.1\r\nHost: x\r\nContent-Length: 4\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n" + next, []string{refused}, true},
		{"both, other order and case", "POST /a HTTP/1.1\nHost: x\ntransfer-encoding: chunked\ncontent-length: 4\n\n0\r\n\r\n" + next, []string{refused}, true},
		{"both, on the second request", "POST /a HTTP/1.1\r\nHost: x\r\nContent-Length: 5\r\n\r\n\r\n\r\nxPOST /b HTTP/1.1\r\nHost: x\r\nContent-Length: 4\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n" + next, []string{"200 /a", refused}, true},
		{"HTTP/1.0 chunked", "POST /a HTTP/1.0\r\nHost: x\r\nConnection: keep-alive\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n" + next, []string{refused}, true},
		{"folded length", "POST /a HTTP/1.1\r\nHost: x\r\nContent-Length:\r\n 4\r\n\r\nabcd" + next, []string{refused}, true},
		{"chunked", "POST /a HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\n\r\n" + next, []string{"200 /a"}, true},
		{"length", "POST /a HTTP/1.1\r\nHost: x\r\nX: a\r\n Transfer-Encoding: chunked\r\nContent-Length: 28\r\n\r\nTransfer-Encoding: chunked\r\n" + next + next, []string{"200 /a", "200 /next", "200 /next"}, false},
	} {
		for _, step := range []int{1 << 20, 1} {
			for _, over := range []string{"tcp", "tls"} {
				var conn net.Conn
				if over == "tcp" {
					conn, err = net.Dial("tcp", plainAddr)
				} else {
					conn, err = tls.Dial("tcp", secureAddr.Str(), &tls.Config{InsecureSkipVerify: true})
				}
				if err != nil {
					t.Fatal(err)
				}
				got, closed := exchange(t, conn, c.raw, step)
				if fmt.Sprint(got) != fmt.Sprint(c.want) || closed != c.closed {
					t.Errorf("%s over %s, %d bytes a write: got %q closed=%v, want %q closed=%v", c.name, over, step, got, closed, c.want, c.closed)
				}
			}
		}
	}
}

// The program's own Connection header does not keep a chunked request's
// connection open.
func TestChunkedRequestAlwaysCloses(t *testing.T) {
	srv, _, addr := streamServer(t)
	serveOnce(srv, func(req Value) {
		_, _ = setHeaderFn(noCtx, []Value{req, runtime.StringVal("Connection"), runtime.StringVal("keep-alive")})
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("ok")})
	})
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	if got, closed := exchange(t, c, "POST /a HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n", 1000); fmt.Sprint(got) != "[200 ok]" || !closed {
		t.Errorf("got %q closed=%v", got, closed)
	}
}

// Past maxQueued a request is answered 503 at once, with Retry-After.
func TestQueueCap(t *testing.T) {
	srv, st, addr := streamServer(t, field("maxInFlight", runtime.IntVal(1)), field("maxQueued", runtime.IntVal(2)))
	const request = "GET /q HTTP/1.1\r\nHost: x\r\n\r\n"
	send := func() net.Conn {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		_, _ = io.WriteString(c, request)
		_ = c.SetReadDeadline(time.Now().Add(testslow.Scale(10 * time.Second)))
		return c
	}
	held := []net.Conn{send()}
	waitFor(t, "the slot to be taken", func() bool { return len(st.sem) == 1 })
	held = append(held, send(), send())
	waitFor(t, "two requests to queue", func() bool { return st.queued.Load() == 2 })

	resp, err := http.ReadResponse(bufio.NewReader(send()), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") != "1" {
		t.Errorf("over the cap: %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	echoPaths(srv)
	for i, c := range held {
		if resp, err := http.ReadResponse(bufio.NewReader(c), nil); err != nil || resp.StatusCode != 200 {
			t.Errorf("request %d: %v, %v", i, resp, err)
		}
	}
	waitFor(t, "the queue to empty", func() bool { return st.queued.Load() == 0 })
}

// Past maxConnections a client waits until another connection closes, and
// shutdown does not wait for a place.
func TestConnectionCap(t *testing.T) {
	srv, _, addr := streamServer(t, field("maxConnections", runtime.IntVal(1)))
	echoPaths(srv)
	get := func(c net.Conn, wait time.Duration) error {
		_ = c.SetReadDeadline(time.Now().Add(testslow.Scale(wait)))
		_, err := http.ReadResponse(bufio.NewReader(c), nil)
		return err
	}
	var conns []net.Conn
	for i := 0; i < 2; i++ {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_, _ = io.WriteString(c, "GET /c HTTP/1.1\r\nHost: x\r\n\r\n")
		conns = append(conns, c)
	}
	if err := get(conns[0], 5*time.Second); err != nil {
		t.Fatalf("first connection: %v", err)
	}
	if err := get(conns[1], 200*time.Millisecond); !os.IsTimeout(err) {
		t.Fatalf("second connection was served beside the first: %v", err)
	}
	_ = conns[0].Close()
	if err := get(conns[1], 5*time.Second); err != nil {
		t.Fatalf("second connection, after the first closed: %v", err)
	}
	start := time.Now()
	_, _ = shutdownFn(noCtx, []Value{srv})
	if d := time.Since(start); d > testslow.Scale(3*time.Second) {
		t.Errorf("shutdown took %v", d)
	}
}

func TestCountOptions(t *testing.T) {
	for _, c := range []struct {
		o                    serverOpts
		wantQueued, wantOpen int64
	}{
		{serverOpts{}, 1024, 10000},
		{serverOpts{inFlight: 1}, 1024, 10000},
		{serverOpts{inFlight: 10000, maxBody: 1000}, 40000, 10000 + 40000 + 256},
		{serverOpts{maxStreams: math.MaxInt64}, 1024, math.MaxInt64},
		{serverOpts{maxQueued: math.MaxInt64, maxConns: 5}, math.MaxInt64, 5},
	} {
		lim, err := resolveLimits(c.o)
		if err != nil || lim.maxQueued != c.wantQueued || lim.maxConns != c.wantOpen {
			t.Errorf("%+v: maxQueued %d, maxConns %d, %v; want %d, %d", c.o, lim.maxQueued, lim.maxConns, err, c.wantQueued, c.wantOpen)
		}
	}
	for _, o := range []serverOpts{{maxQueued: -1}, {maxConns: -1}} {
		if _, err := resolveLimits(o); err == nil {
			t.Errorf("%+v: a negative count was taken", o)
		}
	}
}

// A declared body over the cap is refused without a byte of it, or of the
// memory for it.
func TestDeclaredBodyOverCap(t *testing.T) {
	_, _, addr := streamServer(t, field("maxBodyBytes", runtime.IntVal(100)))
	code, body := rawExchange(t, addr, "POST /a HTTP/1.1\r\nHost: x\r\nContent-Length: 101\r\n\r\n")
	if code != 413 || !strings.Contains(body, "100 bytes") {
		t.Errorf("got %d %q", code, body)
	}
}

// The host of an absolute request line follows the rule for a Host header.
func TestRequestLineHost(t *testing.T) {
	srv, addr := startServer(t)
	defer shutdownFn(noCtx, []Value{srv})
	echoPaths(srv)
	for _, host := range []string{"a\xffb", "a%ffb", "a%20b", "caf%C3%A9"} {
		code, body := rawExchange(t, addr, "GET http://"+host+"/ HTTP/1.1\r\nHost: x\r\n\r\n")
		if code != 400 {
			t.Errorf("host %q: got %d %q, want 400", host, code, body)
		}
	}
	for _, host := range []string{"example.test:80", "[::1]:80"} {
		if code, body := rawExchange(t, addr, "GET http://"+host+"/p HTTP/1.1\r\nHost: x\r\n\r\n"); code != 200 || body != "/p" {
			t.Errorf("host %q: got %d %q", host, code, body)
		}
	}
}

// A client that fails a TLS handshake writes nothing to the program's stderr.
func TestNoLogLines(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	srv, _, addr := streamServer(t, tlsOpts(t)...)
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = exchange(t, c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n", 1000)
	_, _ = shutdownFn(noCtx, []Value{srv})
	if out.Len() > 0 {
		t.Errorf("logged %q", out.String())
	}
}

// Cancelling a task wakes its accept, and a cancelled task takes no request.
func TestAcceptCancelled(t *testing.T) {
	srv, _, addr := streamServer(t)
	state := &runtime.TaskState{}
	ctx := runtime.BuiltinCtx{Cancel: state}
	got := make(chan error, 1)
	go func() {
		_, err := acceptFn(ctx, []Value{srv})
		got <- err
	}()
	waitFor(t, "accept to wait", func() bool { return countParked("select", "acceptFn", "TestAcceptCancelled") > 0 })
	state.RequestCancel()
	select {
	case err := <-got:
		wantKind(t, "accept", err, "cancelled", "")
	case <-time.After(testslow.Scale(5 * time.Second)):
		t.Fatal("accept did not wake")
	}
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	waitFor(t, "a request to wait", func() bool { return countParked("select", "makeHandler.func1", "(*Server).Serve") > 0 })
	for i := 0; i < 50; i++ {
		_, err := acceptFn(ctx, []Value{srv})
		wantKind(t, "accept in a cancelled task", err, "cancelled", "")
	}
}

// Closing a stream another call has just ended does nothing.
func TestCloseOfEndedStream(t *testing.T) {
	ResetForTest()
	s := &streamState{ops: make(chan streamOp), ended: make(chan struct{}), stop: make(chan struct{})}
	streamsMu.Lock()
	s.id = 1
	streams[1] = s // as closeFn finds it before the other close is through
	streamsMu.Unlock()
	close(s.ended)
	if _, err := closeFn(noCtx, []Value{makeStream(1)}); err != nil {
		t.Errorf("close: %v", err)
	}
	if err := write(makeStream(1), "x"); err == nil {
		t.Error("write to an ended stream worked")
	} else {
		wantKind(t, "write", err, "closed", "already closed")
	}
}
