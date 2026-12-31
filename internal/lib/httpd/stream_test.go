// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	netlib "jennifer-lang.dev/jennifer/internal/lib/net"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
	"jennifer-lang.dev/jennifer/internal/types"
)

func headersVal(kv ...string) Value {
	var es []runtime.MapEntry
	for i := 0; i < len(kv); i += 2 {
		es = append(es, runtime.MapEntry{Key: runtime.StringVal(kv[i]), Value: runtime.StringVal(kv[i+1])})
	}
	str := types.PrimitiveType(types.TypeString)
	return runtime.MapVal(str, str, es)
}

// streamServer is a server with the options and its state and address.
func streamServer(t *testing.T, opts ...runtime.StructField) (Value, *serverState, string) {
	t.Helper()
	ResetForTest()
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(opts...)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { shutdownFn(noCtx, []Value{srv}) })
	st, err := resolveServer("test", srv.Fields()[0].Value.Int())
	if err != nil {
		t.Fatal(err)
	}
	return srv, st, st.addr
}

func tlsOpts(t *testing.T) []runtime.StructField {
	certPEM, keyPEM := selfSignedPEM(t)
	return []runtime.StructField{field("certPem", runtime.BytesVal(certPEM)), field("keyPem", runtime.BytesVal(keyPEM))}
}

func h2Client() *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true}}
}

func openTestStream(req Value, headers Value) (Value, error) {
	return respondStreamFn(noCtx, []Value{req, runtime.IntVal(200), headers})
}

func write(s Value, data string) error {
	_, err := writeFn(noCtx, []Value{s, runtime.StringVal(data)})
	return err
}

func flush(s Value) error {
	_, err := flushFn(noCtx, []Value{s})
	return err
}

func closeStream(s Value) error {
	_, err := closeFn(noCtx, []Value{s})
	return err
}

func setMs(fn runtime.Builtin, s Value, ms int64) error {
	_, err := fn(noCtx, []Value{s, runtime.IntVal(ms)})
	return err
}

func wantKind(t *testing.T, what string, err error, kind, text string) {
	t.Helper()
	got := "no error"
	if err != nil {
		got = thrownKind(t, err)
	}
	if got != kind || !strings.Contains(fmt.Sprint(err), text) {
		t.Errorf("%s: got %v (%s), want kind %q with %q", what, err, got, kind, text)
	}
}

// accepted sends one raw request and returns its connection and the request as
// the program gets it.
func accepted(t *testing.T, srv Value, addr, request string) (net.Conn, *bufio.Reader, Value) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_ = c.SetDeadline(time.Now().Add(testslow.Scale(20 * time.Second)))
	if _, err := io.WriteString(c, request); err != nil {
		t.Fatal(err)
	}
	req, err := acceptFn(noCtx, []Value{srv})
	if err != nil {
		t.Fatal(err)
	}
	return c, bufio.NewReader(c), req
}

const plainGet = "GET /s HTTP/1.1\r\nHost: x\r\n\r\n"

// Each flushed part reaches the client while the response is still open, over
// both protocols, and the connection serves the next request afterwards.
func TestStreamParts(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		var opts []runtime.StructField
		scheme, client := "http://", &http.Client{Transport: &http.Transport{}}
		if h2 {
			opts, scheme, client = tlsOpts(t), "https://", h2Client()
		}
		srv, st, addr := streamServer(t, opts...)
		for round := 0; round < 2; round++ {
			next := make(chan bool)
			errs := make(chan error, 8)
			serveOnce(srv, func(req Value) {
				_, _ = setHeaderFn(noCtx, []Value{req, runtime.StringVal("X-One"), runtime.StringVal("1")})
				s, err := openTestStream(req, headersVal("X-Two", "2"))
				errs <- err
				for _, part := range []string{"alpha", "beta"} {
					<-next
					errs <- write(s, part)
					errs <- flush(s)
				}
				<-next
				errs <- closeStream(s)
				errs <- closeStream(s) // a second close does nothing
			})
			resp, err := client.Get(scheme + addr + "/")
			if err != nil {
				t.Fatal(err)
			}
			if h2 != (resp.ProtoMajor == 2) || resp.Header.Get("X-One")+resp.Header.Get("X-Two") != "12" {
				t.Errorf("h2=%v: %s with headers %v", h2, resp.Proto, resp.Header)
			}
			if !h2 && (len(resp.TransferEncoding) != 1 || resp.TransferEncoding[0] != "chunked") {
				t.Errorf("transfer encoding %v, want chunked", resp.TransferEncoding)
			}
			for _, part := range []string{"alpha", "beta"} {
				next <- true
				got := make([]byte, len(part))
				if _, err := io.ReadFull(resp.Body, got); err != nil || string(got) != part {
					t.Fatalf("h2=%v: part %q, %v; want %q", h2, got, err, part)
				}
			}
			next <- true
			if rest, err := io.ReadAll(resp.Body); err != nil || len(rest) != 0 {
				t.Errorf("h2=%v: after close: %q, %v", h2, rest, err)
			}
			_ = resp.Body.Close()
			for i := 0; i < 7; i++ {
				if err := <-errs; err != nil {
					t.Errorf("h2=%v: call %d: %v", h2, i, err)
				}
			}
			waitFor(t, "the stream's place", func() bool { return st.streams.Load() == 0 })
		}
	}
}

// The bytes on the wire: the head, chunks and the last chunk.
func TestStreamChunksOnTheWire(t *testing.T) {
	srv, _, addr := streamServer(t)
	c, _, req := accepted(t, srv, addr, "GET / HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
	s, err := openTestStream(req, headersVal("Content-Type", "text/plain"))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"one", "three"} {
		if err := errors.Join(write(s, part), flush(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := closeStream(s); err != nil {
		t.Fatal(err)
	}
	all, _ := io.ReadAll(c)
	head, body, _ := strings.Cut(string(all), "\r\n\r\n")
	if !strings.HasPrefix(head, "HTTP/1.1 200 OK\r\n") || body != "3\r\none\r\n5\r\nthree\r\n0\r\n\r\n" {
		t.Errorf("head %q, body %q", head, body)
	}
	wantKind(t, "write after close", write(s, "x"), "closed", "already closed")
	_, err = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("x")})
	wantKind(t, "respond after the stream", err, "closed", "")
}

// A client that leaves ends the stream without a call from the program, whose
// next call says why once; the close after that is quiet.
func TestStreamClientGone(t *testing.T) {
	srv, st, addr := streamServer(t)
	c, _, req := accepted(t, srv, addr, plainGet)
	s, err := openTestStream(req, headersVal())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(st.sem); n != 0 {
		t.Errorf("the stream holds %d in-flight slots", n)
	}
	_ = c.Close()
	waitFor(t, "the stream to end with its client", func() bool { return st.streams.Load() == 0 })
	wantKind(t, "write", write(s, "x"), "closed", "client closed the connection")
	wantKind(t, "flush", flush(s), "closed", "client closed the connection")
	wantKind(t, "close", closeStream(s), "no error", "")

	// Nobody has told the program yet: close does.
	c, _, req = accepted(t, srv, addr, plainGet)
	s, err = openTestStream(req, headersVal())
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	waitFor(t, "the stream to end with its client", func() bool { return st.streams.Load() == 0 })
	wantKind(t, "close", closeStream(s), "closed", "client closed the connection")
	wantKind(t, "second close", closeStream(s), "no error", "")
}

// stalledWrites writes to a client that does not read until a write fails.
func stalledWrites(ctx runtime.BuiltinCtx, s Value) error {
	big := runtime.BytesVal(make([]byte, 8<<20))
	for i := 0; i < 64; i++ {
		if _, err := writeFn(ctx, []Value{s, big}); err != nil {
			return err
		}
	}
	return nil
}

func TestStreamTimeouts(t *testing.T) {
	srv, st, addr := streamServer(t, field("writeTimeoutMs", runtime.IntVal(200)))
	var client *bufio.Reader
	open := func() Value {
		t.Helper()
		_, r, req := accepted(t, srv, addr, plainGet)
		client = r
		s, err := openTestStream(req, headersVal())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	// The default idle timeout is writeTimeoutMs. It bounds a stalled write,
	// not a quiet program.
	s := open()
	time.Sleep(400 * time.Millisecond)
	if err := errors.Join(write(s, "still here"), flush(s)); err != nil {
		t.Errorf("a write after a pause: %v", err)
	}
	wantKind(t, "stalled write", stalledWrites(noCtx, s), "timeout", "stopped reading")
	wantKind(t, "the next write", write(s, "x"), "timeout", "stopped reading")
	wantKind(t, "close", closeStream(s), "no error", "")

	// The deadline ends a blocked write, with the idle timeout lifted.
	s = open()
	if err := errors.Join(setMs(setIdleTimeoutFn, s, 0), setMs(setWriteDeadlineFn, s, 500)); err != nil {
		t.Fatal(err)
	}
	wantKind(t, "write past the deadline", stalledWrites(noCtx, s), "timeout", "deadline passed")

	// And a stream nobody writes to.
	s = open()
	if err := setMs(setWriteDeadlineFn, s, 50); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the deadline to end a quiet stream", func() bool { return st.streams.Load() == 0 })
	wantKind(t, "close after the deadline", closeStream(s), "timeout", "deadline passed")
	// The client must not take it for a whole response.
	resp, err := http.ReadResponse(client, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(resp.Body); err == nil {
		t.Errorf("a stream cut by its deadline read as complete (%q)", b)
	}

	// Both can be lifted, and take no negative value.
	s = open()
	if err := errors.Join(setMs(setWriteDeadlineFn, s, 50), setMs(setWriteDeadlineFn, s, 0),
		setMs(setIdleTimeoutFn, s, math.MaxInt64), setMs(setWriteDeadlineFn, s, math.MaxInt64)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := errors.Join(write(s, "x"), closeStream(s)); err != nil {
		t.Errorf("after lifting the deadline: %v", err)
	}
	s = open()
	wantKind(t, "negative deadline", setMs(setWriteDeadlineFn, s, -1), "runtime", "must be >= 0")
	wantKind(t, "negative idle timeout", setMs(setIdleTimeoutFn, s, -1), "runtime", "must be >= 0")
}

// Over HTTP/2 a deadline that has passed resets a stream: one left over from an
// earlier write must not end a stream that is only quiet.
func TestStreamQuietHTTP2(t *testing.T) {
	srv, _, addr := streamServer(t, append(tlsOpts(t), field("writeTimeoutMs", runtime.IntVal(200)))...)
	errs := make(chan error, 1)
	serveOnce(srv, func(req Value) {
		s, err := openTestStream(req, headersVal())
		if err == nil {
			err = errors.Join(write(s, "a"), flush(s))
			time.Sleep(500 * time.Millisecond)
			err = errors.Join(err, write(s, "b"), closeStream(s))
		}
		errs <- err
	})
	resp, err := h2Client().Get("https://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, rerr := io.ReadAll(resp.Body)
	if err := <-errs; err != nil || rerr != nil || string(got) != "ab" {
		t.Errorf("got %q, %v; the program %v", got, rerr, err)
	}
}

// A cancelled task leaves a blocked write, and the stream with it; it can still
// close one it was not writing to.
func TestStreamCancel(t *testing.T) {
	srv, st, addr := streamServer(t)
	_, _, req := accepted(t, srv, addr, plainGet)
	s, err := openTestStream(req, headersVal())
	if err != nil {
		t.Fatal(err)
	}
	ctx := runtime.BuiltinCtx{Cancel: &runtime.TaskState{}}
	res := make(chan error, 1)
	go func() { res <- stalledWrites(ctx, s) }()
	time.Sleep(200 * time.Millisecond)
	ctx.Cancel.RequestCancel()
	wantKind(t, "cancelled write", <-res, "cancelled", "")
	waitFor(t, "the cancelled stream to end", func() bool { return st.streams.Load() == 0 })
	wantKind(t, "write after the cancel", write(s, "x"), "closed", "cancelled")

	_, r, req := accepted(t, srv, addr, plainGet)
	if s, err = openTestStream(req, headersVal()); err != nil {
		t.Fatal(err)
	}
	if _, err := closeFn(ctx, []Value{s}); err != nil {
		t.Errorf("close from a cancelled task: %v", err)
	}
	if resp, err := http.ReadResponse(r, nil); err != nil {
		t.Error(err)
	} else if _, err := io.ReadAll(resp.Body); err != nil {
		t.Errorf("the closed stream: %v", err)
	}
}

// maxStreams bounds streams and upgraded connections together. The refused
// request can still be answered.
func TestStreamCap(t *testing.T) {
	srv, st, addr := streamServer(t, field("maxStreams", runtime.IntVal(2)), field("maxInFlight", runtime.IntVal(1)))
	_, _, req := accepted(t, srv, addr, plainGet)
	s, err := openTestStream(req, headersVal())
	if err != nil {
		t.Fatal(err)
	}
	// The one in-flight slot is free again.
	_, _, req = accepted(t, srv, addr, upgradeGet)
	conn, err := upgradeFn(noCtx, []Value{req, runtime.IntVal(101), headersVal("Upgrade", "echo")})
	if err != nil {
		t.Fatal(err)
	}
	_, r, req := accepted(t, srv, addr, plainGet)
	_, err = openTestStream(req, headersVal())
	wantKind(t, "one stream too many", err, "limit", "maxStreams")
	if _, err := respondFn(noCtx, []Value{req, runtime.IntVal(503), runtime.StringVal("busy")}); err != nil {
		t.Errorf("respond after the refusal: %v", err)
	}
	if resp, err := http.ReadResponse(r, nil); err != nil || resp.StatusCode != 503 {
		t.Errorf("the refused request: %v, %v", resp, err)
	}
	closeNet(t, conn)
	closeNet(t, conn)
	if n := st.streams.Load(); n != 1 {
		t.Errorf("%d places taken after closing the upgraded connection twice, want 1", n)
	}
	if err := closeStream(s); err != nil {
		t.Error(err)
	}
	waitFor(t, "both places", func() bool { return st.streams.Load() == 0 })

	_, err = listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(field("maxStreams", runtime.IntVal(-1)))})
	wantKind(t, "a negative cap", err, "runtime", "maxStreams must be >= 0")
	if lim, err := resolveLimits(serverOpts{maxStreams: math.MaxInt64}); err != nil || lim.maxStreams != math.MaxInt64 {
		t.Errorf("no cap: %d, %v", lim.maxStreams, err)
	}
	if lim, err := resolveLimits(serverOpts{}); err != nil || lim.maxStreams != defaultMaxStreams {
		t.Errorf("the default cap: %d, %v", lim.maxStreams, err)
	}
}

// A declared Content-Length is kept: no byte more, and a close short of it
// breaks the connection instead of passing for a whole response.
func TestStreamContentLength(t *testing.T) {
	srv, _, addr := streamServer(t)
	_, r, req := accepted(t, srv, addr, plainGet)
	s, err := openTestStream(req, headersVal("Content-Length", "5"))
	if err != nil {
		t.Fatal(err)
	}
	wantKind(t, "a write too long", write(s, "123456"), "runtime", "Content-Length of 5")
	if err := errors.Join(write(s, "12"), write(s, "345"), closeStream(s)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(resp.Body); err != nil || string(b) != "12345" || resp.ContentLength != 5 {
		t.Errorf("got %q (%d), %v", b, resp.ContentLength, err)
	}

	_, r, req = accepted(t, srv, addr, plainGet)
	if s, err = openTestStream(req, headersVal("Content-Length", "5")); err != nil {
		t.Fatal(err)
	}
	if err := write(s, "12"); err != nil {
		t.Fatal(err)
	}
	wantKind(t, "a close too early", closeStream(s), "runtime", "only 2 bytes")
	wantKind(t, "the second close", closeStream(s), "no error", "")
	if resp, err = http.ReadResponse(r, nil); err == nil {
		_, err = io.ReadAll(resp.Body)
	}
	if err == nil {
		t.Error("the client took a cut response for a whole one")
	}

	_, _, req = accepted(t, srv, addr, plainGet)
	_, err = openTestStream(req, headersVal("Content-Length", "five"))
	wantKind(t, "a bad length", err, "runtime", "not a length")

	// A HEAD answer declares the length of the body it leaves out.
	_, r, req = accepted(t, srv, addr, "HEAD / HTTP/1.1\r\nHost: x\r\n\r\n")
	if s, err = openTestStream(req, headersVal("Content-Length", "5")); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(write(s, "12"), closeStream(s)); err != nil {
		t.Errorf("HEAD: %v", err)
	}
	if resp, err = http.ReadResponse(r, &http.Request{Method: "HEAD"}); err != nil || resp.ContentLength != 5 {
		t.Errorf("HEAD: %v, %v", resp, err)
	}
}

// Shutdown gives an open stream the grace period, then breaks it.
func TestStreamShutdown(t *testing.T) {
	old := shutdownGrace
	shutdownGrace = 200 * time.Millisecond
	defer func() { shutdownGrace = old }()
	srv, st, addr := streamServer(t)
	_, r, req := accepted(t, srv, addr, plainGet)
	s, err := openTestStream(req, headersVal())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan bool)
	go func() { _, _ = shutdownFn(noCtx, []Value{srv}); close(done) }()
	<-st.closing
	if err := errors.Join(write(s, "bye"), flush(s)); err != nil {
		t.Errorf("a write in the grace period: %v", err)
	}
	<-done
	waitFor(t, "the stream to end", func() bool { return st.streams.Load() == 0 })
	wantKind(t, "write after shutdown", write(s, "x"), "closed", "shut down")
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(resp.Body); err == nil || string(b) != "bye" {
		t.Errorf("the client got %q, %v; want bye and a broken transfer", b, err)
	}
}

func TestStreamRefusals(t *testing.T) {
	srv, _, addr := streamServer(t)
	_, _, req := accepted(t, srv, addr, plainGet)
	open := func(status int64, headers Value) error {
		_, err := respondStreamFn(noCtx, []Value{req, runtime.IntVal(status), headers})
		return err
	}
	wantKind(t, "101", open(101, headersVal()), "runtime", "out of range")
	wantKind(t, "204", open(204, headersVal()), "runtime", "no body")
	wantKind(t, "a header with a line break", open(200, headersVal("X", "a\r\nb")), "runtime", "control character")
	wantKind(t, "a bad header name", open(200, headersVal("a b", "x")), "runtime", "invalid header name")
	wantKind(t, "Transfer-Encoding", open(200, headersVal("transfer-encoding", "chunked")), "runtime", "set by the server")
	wantKind(t, "headers of another type", open(200, runtime.IntVal(1)), "runtime", "map of string to string")
	if v, _ := isOpenFn(noCtx, []Value{req}); !v.Bool() {
		t.Error("a refused call answered the request")
	}
	wantKind(t, "an unset stream", write(makeStream(0), "x"), "runtime", "unset")
	wantKind(t, "closing an unset stream", closeStream(makeStream(0)), "runtime", "unset")
	s, err := openTestStream(req, headersVal())
	if err != nil {
		t.Fatal(err)
	}
	_, err = writeFn(noCtx, []Value{s, runtime.IntVal(1)})
	wantKind(t, "a write of another type", err, "runtime", "string or bytes")
	_, err = openTestStream(req, headersVal())
	wantKind(t, "a second stream", err, "closed", "already answered")
}

// -------- upgrade --------

const upgradeGet = "GET /up HTTP/1.1\r\nHost: x\r\nConnection: keep-alive, Upgrade\r\nUpgrade: other, Echo\r\n\r\n"

func netCall(t *testing.T, name string, args ...Value) (Value, error) {
	t.Helper()
	reg := &grab{fns: map[string]runtime.Builtin{}}
	netlib.Install(reg)
	fn := reg.fns[name]
	if fn == nil {
		t.Fatalf("net has no %s", name)
	}
	return fn(noCtx, args)
}

// grab collects the functions a library registers.
type grab struct {
	runtime.Registry
	fns map[string]runtime.Builtin
}

func (g *grab) RegisterNamespaced(_, name string, fn runtime.Builtin)      { g.fns[name] = fn }
func (g *grab) RegisterNamespacedOwned(_, name string, fn runtime.Builtin) { g.fns[name] = fn }
func (g *grab) RegisterNamespacedStruct(string, string, []types.Field)     {}

func closeNet(t *testing.T, conn Value) {
	t.Helper()
	if _, err := netCall(t, "close", conn); err != nil {
		t.Error(err)
	}
}

// After the head the connection carries whatever both sides send, starting with
// what the client sent ahead; the server's timeouts and slots are out of it.
func TestUpgrade(t *testing.T) {
	srv, st, addr := streamServer(t, field("writeTimeoutMs", runtime.IntVal(100)))
	c, r, req := accepted(t, srv, addr, upgradeGet+"ahead")
	_, _ = setHeaderFn(noCtx, []Value{req, runtime.StringVal("X-One"), runtime.StringVal("1")})
	conn, err := upgradeFn(noCtx, []Value{req, runtime.IntVal(101), headersVal("Upgrade", "echo")})
	if err != nil {
		t.Fatal(err)
	}
	var head strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
		head.WriteString(line)
	}
	if want := "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\nX-One: 1\r\n"; head.String() != want {
		t.Errorf("head %q, want %q", head.String(), want)
	}
	waitFor(t, "the in-flight slot", func() bool { return len(st.sem) == 0 })
	time.Sleep(250 * time.Millisecond) // past writeTimeoutMs
	if _, err := io.WriteString(c, "more"); err != nil {
		t.Fatal(err)
	}
	got, err := netCall(t, "readN", conn, runtime.IntVal(9))
	if err != nil || string(got.Bytes()) != "aheadmore" {
		t.Errorf("the program read %q, %v", got.Bytes(), err)
	}
	if _, err := netCall(t, "writeBytes", conn, runtime.BytesVal([]byte("back"))); err != nil {
		t.Fatal(err)
	}
	back := make([]byte, 4)
	if _, err := io.ReadFull(r, back); err != nil || string(back) != "back" {
		t.Errorf("the client read %q, %v", back, err)
	}
	_, err = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal("x")})
	wantKind(t, "respond after the upgrade", err, "closed", "")

	// The connection is the program's: it outlives the server.
	if _, err := shutdownFn(noCtx, []Value{srv}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(c, "late"); err != nil {
		t.Fatal(err)
	}
	if got, err := netCall(t, "readN", conn, runtime.IntVal(4)); err != nil || string(got.Bytes()) != "late" {
		t.Errorf("after shutdown the program read %q, %v", got.Bytes(), err)
	}
	closeNet(t, conn)
	if _, err := r.ReadByte(); err != io.EOF {
		t.Errorf("after net.close the client reads %v, want EOF", err)
	}
	if n := st.streams.Load(); n != 0 {
		t.Errorf("%d places still taken", n)
	}
}

func TestUpgradeConnect(t *testing.T) {
	srv, _, addr := streamServer(t)
	_, r, req := accepted(t, srv, addr, "CONNECT db:5432 HTTP/1.1\r\nHost: db:5432\r\n\r\n")
	conn, err := upgradeFn(noCtx, []Value{req, runtime.IntVal(200), headersVal()})
	if err != nil {
		t.Fatal(err)
	}
	defer closeNet(t, conn)
	if line, _ := r.ReadString('\n'); line != "HTTP/1.1 200 OK\r\n" {
		t.Errorf("status line %q", line)
	}
}

func TestUpgradeRefusals(t *testing.T) {
	srv, st, addr := streamServer(t)
	up := func(req Value, status int64, headers Value) error {
		_, err := upgradeFn(noCtx, []Value{req, runtime.IntVal(status), headers})
		return err
	}
	_, _, req := accepted(t, srv, addr, upgradeGet)
	wantKind(t, "no Upgrade header", up(req, 101, headersVal()), "runtime", "needs an Upgrade header")
	wantKind(t, "a protocol not asked for", up(req, 101, headersVal("Upgrade", "websocket")), "runtime", "does not ask")
	wantKind(t, "200 for a GET", up(req, 200, headersVal("Upgrade", "echo")), "runtime", "status must be 101")
	wantKind(t, "a Content-Length", up(req, 101, headersVal("Upgrade", "echo", "Content-Length", "0")), "runtime", "no Content-Length")
	if v, _ := isOpenFn(noCtx, []Value{req}); !v.Bool() || st.streams.Load() != 0 {
		t.Error("a refused upgrade answered the request or took a place")
	}
	_, _, req = accepted(t, srv, addr, plainGet)
	wantKind(t, "a request without Upgrade", up(req, 101, headersVal("Upgrade", "echo")), "runtime", "does not ask")
	_, _, req = accepted(t, srv, addr, "GET / HTTP/1.0\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
	wantKind(t, "HTTP/1.0", up(req, 101, headersVal("Upgrade", "echo")), "runtime", "HTTP/1.0")

	srv, _, addr = streamServer(t, tlsOpts(t)...)
	errs := make(chan error, 1)
	serveOnce(srv, func(req Value) {
		errs <- up(req, 101, headersVal("Upgrade", "echo"))
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(426), runtime.StringVal("")})
	})
	resp, err := h2Client().Get("https://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	wantKind(t, "HTTP/2", <-errs, "runtime", "HTTP/2.0")
	if resp.StatusCode != 426 {
		t.Errorf("status %d after the refusal", resp.StatusCode)
	}
}

// streamEnded tells why a stream ended other than by httpd.close, also after
// the close that cleans up; maxStreams reads the server's limit back.
func TestStreamEnded(t *testing.T) {
	srv, _, addr := streamServer(t, field("maxStreams", runtime.IntVal(3)))
	if v, err := maxStreamsFn(runtime.BuiltinCtx{}, []Value{srv}); err != nil || v.Int() != 3 {
		t.Fatalf("maxStreams = %v, %v", v, err)
	}
	ended := func(s Value) string {
		t.Helper()
		v, err := streamEndedFn(runtime.BuiltinCtx{}, []Value{s})
		if err != nil {
			t.Fatal(err)
		}
		return v.Str()
	}
	for _, leaves := range []bool{false, true} {
		c, _, req := accepted(t, srv, addr, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
		s, err := openTestStream(req, headersVal())
		if err != nil {
			t.Fatal(err)
		}
		if got := ended(s); got != "" {
			t.Fatalf("an open stream has ended: %q", got)
		}
		want := ""
		if leaves {
			want = "closed"
			c.Close()
			for deadline := time.Now().Add(10 * time.Second); ended(s) == "" && time.Now().Before(deadline); {
				time.Sleep(time.Millisecond)
			}
			wantKind(t, "write", write(s, "x"), "closed", "client closed")
		}
		for range 2 {
			if err := closeStream(s); err != nil {
				t.Fatalf("close: %v", err)
			}
			if got := ended(s); got != want {
				t.Fatalf("after close: %q, want %q", got, want)
			}
		}
		c.Close()
	}
}
