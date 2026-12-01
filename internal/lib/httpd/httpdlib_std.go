// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// Standard-Go implementation of the `httpd` library, wrapping `net/http`. Used
// by the default `jennifer` binary. Under TinyGo (`jennifer-tiny`),
// httpdlib_tinygo.go is selected instead and returns friendly runtime errors.
//
// The pull loop rests on one invariant that keeps it correct under `net/http`:
// **the ResponseWriter is only ever touched from the handler goroutine.**
// `httpd.respond` (called on the interpreter / accept side) does not write to
// the ResponseWriter; it fills in the pending status / headers / body on the
// shared request state and closes a `done` channel. The parked handler
// goroutine wakes on that channel and writes the response itself. Cross-
// goroutine ResponseWriter use - which `net/http` forbids - never happens.

package httpdlib

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/memlimit"
)

// parseListenAddr splits a listen address into a net.Listen network + address.
// A `unix:` prefix selects a Unix domain socket (`httpd.listen("unix:/run/app.sock")`),
// which reverse proxies like nginx can `proxy_pass` to; anything else is TCP.
func parseListenAddr(addr string) (string, string) {
	if strings.HasPrefix(addr, "unix:") {
		return "unix", strings.TrimPrefix(addr, "unix:")
	}
	return "tcp", addr
}

// defaultMaxBodyBytes caps how much request body the engine buffers per request
// when a server is opened without explicit limits (httpd.listen / listenTLS).
// The default keeps a runaway upload from exhausting memory; a server opened via
// httpd.listenWith / listenTLSWith can raise it (bounded by the guard in
// resolveServerLimits). Stored per-server on serverState.maxBody so the handler
// enforces the value this server was opened with, not a package constant.
const defaultMaxBodyBytes = 10 << 20 // 10 MiB

// readHeaderTimeout bounds how long a slow client may take to send request
// headers (Slowloris protection).
const readHeaderTimeout = 15 * time.Second

// defaultMaxHeaderBytes caps the request line plus headers
// (httpd.Options.maxHeaderBytes overrides it per server). Headers are read before the body
// budget applies, and a program parsing them (a Cookie header split into pairs)
// multiplies their size in memory, so Go's 1 MiB default lets a handful of
// header-only requests exhaust the process. 64 KiB is far above what browsers
// send (cookies are capped near 4 KiB each). Past it the client gets 431.
const defaultMaxHeaderBytes = 64 << 10

// maxHeaderBytesCeiling is the largest settable header cap: net/http's own
// default, so an option can restore it but not go beyond.
const maxHeaderBytesCeiling = 1 << 20

// bodyReadTimeout is the default bound on how long a client may take to deliver
// its whole request body (httpd.Options.bodyTimeoutMs overrides it per server).
// 60 s for up to maxBodyBytes still admits a ~1.4 Mbps uplink. The body is read
// before the request takes an admission slot, so a slow upload ties up only its
// own connection, never the server. A var so tests can lower it.
var bodyReadTimeout = 60 * time.Second

// bodyIdleTimeout bounds each read of the body: a client that sends nothing for
// this long is dropped even when the overall body timeout has time left.
var bodyIdleTimeout = 10 * time.Second

// minBodyChunk is the first body buffer size. The buffer doubles as data
// arrives, so a connection that trickles a few bytes holds a few hundred bytes,
// not a declared Content-Length's worth.
const minBodyChunk = 512

// writeTimeout is the default bound on how long the response write may take
// (httpd.Options.writeTimeoutMs overrides it per server). Like the body
// read, the write happens while holding an admission slot, so without this a
// client that stops reading the response (a slow-read Slowloris, or just a
// stalled large download) pins its slot until the socket send buffer drains -
// 256 such clients stall the whole server. Armed per-response via
// ResponseController rather than http.Server.WriteTimeout so it bounds the
// whole write from its start, not from request receipt, and can be generous
// enough for large legitimate downloads. A var so tests can lower it.
var writeTimeout = 5 * time.Minute

// idleTimeout bounds how long an idle keep-alive connection may sit between
// requests. ReadHeaderTimeout does not cover the idle gap, so without this a
// client can open many keep-alives, send one request each, then idle forever -
// a goroutine + fd per connection with no bound (connection-exhaustion
// Slowloris). A var so tests can lower it (read at server construction).
var idleTimeout = 2 * time.Minute

// respondTimeout is the default for how long a handler goroutine parks waiting
// for the program to answer an accepted request (httpd.Options.respondTimeoutMs
// overrides it per server). If the program does not respond in time - it threw
// between accept and respond, or the handler is slow - the engine answers 503
// and unparks, so the goroutine and client connection don't leak until server
// shutdown. It also bounds how long an admitted request waits to be accepted. A
// var so tests can lower it.
var respondTimeout = 60 * time.Second

// shutdownGrace is how long httpd.shutdown waits for in-flight requests to
// finish before it closes their connections. A var so tests can lower it.
var shutdownGrace = 5 * time.Second

// maxTimedOutIDs bounds the record of request ids the engine answered on its
// own after the respond timeout (timedOut). It only serves a clearer error to a
// handler that replies late, so old entries are simply forgotten.
const maxTimedOutIDs = 4096

// -------- Registries --------

// serverState holds one live listening server and the channel the handler
// goroutines hand accepted requests across.
type serverState struct {
	srv       *http.Server
	ln        net.Listener
	addr      string
	reqs      chan *reqState
	closing   chan struct{}
	closeOnce sync.Once
	// killed is closed when shutdown's grace period is over: a handler still
	// waiting for the program's answer to an accepted request stops waiting.
	// closing alone answers only requests not yet accepted.
	killed   chan struct{}
	killOnce sync.Once
	// sem bounds how many requests are in flight (body read, waiting for or
	// inside the program) at once. Its capacity is inFlight. A request takes a
	// slot only after its body has arrived, so slow uploads cannot hold them.
	sem chan struct{}
	// buffered is the body-buffer memory currently held by this server's
	// requests (bytes of allocated buffer), bounded by bufBudget = inFlight *
	// maxBody, the same worst case the slots used to bound. A body read that
	// would pass it is answered 503, so memory stays bounded however many
	// connections upload at once.
	buffered  atomic.Int64
	bufBudget int64
	serverLimits
}

// serverLimits are a server's resolved per-server limits: the defaults for
// httpd.listen, or httpd.Options for httpd.listenWith. inFlight equals cap(sem).
type serverLimits struct {
	maxBody  int64
	inFlight int
	// respondTimeout is the wait for the program to accept and then answer a
	// request (httpd.Options.respondTimeoutMs).
	respondTimeout time.Duration
	// bodyTimeout bounds the whole body read (httpd.Options.bodyTimeoutMs).
	bodyTimeout time.Duration
	// writeTimeout bounds the response write (httpd.Options.writeTimeoutMs).
	writeTimeout time.Duration
	// maxHeader caps the request line plus headers (httpd.Options.maxHeaderBytes).
	maxHeader int
	// dirListing lets serveDir answer a directory without an index.html with
	// a file listing (httpd.Options.dirListing); off, it is a 404.
	dirListing bool
	// followSymlinks lets serveDir follow a symlink to a target outside its
	// root (httpd.Options.followSymlinks); off, such a target is a 404.
	followSymlinks bool
	// etag makes serveFile / serveDir send a content ETag and answer a
	// matching If-None-Match with 304 (httpd.Options.etag).
	etag bool
}

// defaultLimits are httpd.listen's limits (read at call time, so tests that
// lower a timeout var see it).
func defaultLimits() serverLimits {
	return serverLimits{
		maxBody:        defaultMaxBodyBytes,
		inFlight:       defaultMaxInFlight,
		respondTimeout: respondTimeout,
		bodyTimeout:    bodyReadTimeout,
		writeTimeout:   writeTimeout,
		maxHeader:      defaultMaxHeaderBytes,
	}
}

// resolveLimits validates an httpd.Options into a server's limits; a 0 field
// selects that limit's default.
func resolveLimits(o serverOpts) (serverLimits, error) {
	maxBody, inFlight, err := resolveServerLimits(o.maxBody, o.inFlight)
	if err != nil {
		return serverLimits{}, err
	}
	respond, err := resolveMsOption("respondTimeoutMs", o.respondMs, respondTimeout)
	if err != nil {
		return serverLimits{}, err
	}
	body, err := resolveMsOption("bodyTimeoutMs", o.bodyMs, bodyReadTimeout)
	if err != nil {
		return serverLimits{}, err
	}
	write, err := resolveMsOption("writeTimeoutMs", o.writeMs, writeTimeout)
	if err != nil {
		return serverLimits{}, err
	}
	maxHeader := int64(defaultMaxHeaderBytes)
	switch {
	case o.maxHeader < 0:
		return serverLimits{}, fmt.Errorf("maxHeaderBytes must be >= 0 (0 selects the %d byte default), got %d", defaultMaxHeaderBytes, o.maxHeader)
	case o.maxHeader > maxHeaderBytesCeiling:
		return serverLimits{}, fmt.Errorf("maxHeaderBytes %d exceeds the ceiling of %d", o.maxHeader, maxHeaderBytesCeiling)
	case o.maxHeader > 0:
		maxHeader = o.maxHeader
	}
	return serverLimits{maxBody: maxBody, inFlight: inFlight, respondTimeout: respond, bodyTimeout: body, writeTimeout: write, maxHeader: int(maxHeader), dirListing: o.dirListing, followSymlinks: o.followSymlinks, etag: o.etag}, nil
}

// defaultMaxInFlight caps concurrent in-flight (body-buffered) requests for a
// server opened without explicit limits. Bounds worst-case buffered RSS to
// maxInFlight * maxBodyBytes. The per-request registry (reqStates) is bounded by
// it: registerReq runs only after a slot is acquired, and unregisterReq is
// deferred on the same handler. Stored per-server on serverState.inFlight.
const defaultMaxInFlight = 256

// maxInFlightCeiling hard-caps the per-server concurrency knob. A slot is a
// buffered-channel entry plus a potential concurrent handler goroutine, so an
// unbounded value would let httpd.listenWith disable admission control entirely
// (and size the sem channel absurdly); this ceiling keeps the goroutine / fd
// fan-out and the channel allocation sane regardless of the configured value.
const maxInFlightCeiling = 65536

// defaultBufferBudget is the initial ceiling on worst-case body-buffer RSS
// (inFlight * maxBody) that httpd.listenWith enforces. Set above the default
// configuration's product (256 * 10 MiB = 2.56 GiB) so a modestly larger upload
// cap is allowed out of the box, while a careless combination (a 1 GiB body at
// the default concurrency would arm ~256 GiB) is still caught. It is a
// typo-catcher, NOT a hardware limit: an operator who knows the host has the RAM
// raises it with httpd.setMaxBufferBudget (an 8 GiB VPS), and one on a tiny
// container lowers it to a tighter policy. Only listenWith is bounded by it;
// httpd.listen keeps the fixed defaults.
const defaultBufferBudget = 4 << 30 // 4 GiB

// bufferBudget is the live ceiling, settable via httpd.setMaxBufferBudget.
// Atomic because listenWith / the setter may be called from spawned tasks.
var bufferBudget atomic.Int64

// minBufferBudget floors the settable ceiling so it can never drop below one
// default-sized body: a lower value would make every non-trivial listenWith
// fail, which reads as a bug rather than a policy.
const minBufferBudget = defaultMaxBodyBytes

// maxBufferBudget caps the settable ceiling at 4 PiB - astronomically above any
// real machine (the largest servers are single-digit TiB), so it never
// constrains a legitimate value, but it rejects a nonsensical fat-finger (a
// mistyped 9e18) rather than storing it. The guard's product test is already
// overflow-safe via division regardless of the budget size; this is a
// separate sanity bound on the operator-supplied number itself.
const maxBufferBudget = 1 << 52 // 4 PiB

func init() { bufferBudget.Store(defaultBufferBudget) }

// maxServers bounds the live-server registry, the one httpd registry the
// earlier hardening pass left unbounded. A program that calls httpd.listen in a
// loop without a matching httpd.shutdown would otherwise grow `servers` (and
// hold each listening socket) for the process's life. Matches the 4096 bound
// the fs / net / os / compress / sql registries carry.
const maxServers = 4096

type respHeader struct{ key, value string }

// reqState is the shared state for one in-flight request. The handler goroutine
// creates it, parks on done, and writes the response; the interpreter side
// reads the request and fills in the response fields before closing done.
type reqState struct {
	id   int64
	r    *http.Request
	body []byte
	done chan struct{}
	srv  *serverState

	mu           sync.Mutex
	responded    bool
	timedOut     bool // the engine answered 503 itself after the respond timeout
	status       int
	respBody     []byte
	respHeaders  []respHeader
	useServeFile bool
	serveFile    string
	serveRoot    string            // serveDir contained in this root: serveFile is then a slash path relative to it
	serveEtag    bool              // set a content ETag before ServeFile (serveFileEtag / serveDirEtag)
	scratch      map[string]string // request-scoped key/value notes (httpd.requestValue / setRequestValue); nil until first write

	// query is the parsed query string, filled once on the first httpd.query
	// so a handler reading several parameters does not re-parse it per call.
	queryOnce sync.Once
	query     url.Values
}

var (
	serversMu    sync.Mutex
	servers      = map[int64]*serverState{}
	nextServerID int64

	reqsMu    sync.Mutex
	reqStates = map[int64]*reqState{}
	nextReqID int64
	// timedOut remembers (boundedly, oldest first out) the ids the engine
	// answered after the respond timeout, so a late reply gets an error that
	// says so rather than a generic "not open". Guarded by reqsMu.
	timedOut      = map[int64]bool{}
	timedOutOrder []int64
)

// ResetForTest wipes both registries between test runs.
func ResetForTest() {
	bufferBudget.Store(defaultBufferBudget)
	serversMu.Lock()
	for _, s := range servers {
		s.closeOnce.Do(func() { close(s.closing) })
		s.killOnce.Do(func() { close(s.killed) })
		if s.srv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = s.srv.Shutdown(ctx)
			cancel()
		}
	}
	servers = map[int64]*serverState{}
	nextServerID = 0
	serversMu.Unlock()

	reqsMu.Lock()
	reqStates = map[int64]*reqState{}
	nextReqID = 0
	timedOut = map[int64]bool{}
	timedOutOrder = nil
	reqsMu.Unlock()

	etagCacheMu.Lock()
	etagCache = map[string]etagCacheEntry{}
	etagHashing = map[string]*etagFlight{}
	etagCacheMu.Unlock()
}

// registerServer stores st under a fresh id. Ids start at 1: 0 is the id of a
// zero-value httpd.Server, which must not reach a live server.
func registerServer(st *serverState) int64 {
	serversMu.Lock()
	defer serversMu.Unlock()
	nextServerID++
	id := nextServerID
	servers[id] = st
	return id
}

// serverCount reports the number of live servers, for the pre-listen bound.
func serverCount() int {
	serversMu.Lock()
	defer serversMu.Unlock()
	return len(servers)
}

func resolveServer(fnName string, id int64) (*serverState, error) {
	serversMu.Lock()
	defer serversMu.Unlock()
	st, ok := servers[id]
	if !ok {
		if id == 0 {
			return nil, fmt.Errorf("%s: httpd.Server is unset (a zero value, not one httpd.listen returned)", fnName)
		}
		return nil, interpreter.KindedError("closed", fmt.Sprintf("%s: httpd.Server id %d is not running (already shut down, or never started)", fnName, id))
	}
	return st, nil
}

// registerReq stores rs under a fresh id, starting at 1 like registerServer.
func registerReq(rs *reqState) int64 {
	reqsMu.Lock()
	defer reqsMu.Unlock()
	nextReqID++
	id := nextReqID
	rs.id = id
	reqStates[id] = rs
	return id
}

func unregisterReq(id int64) {
	reqsMu.Lock()
	delete(reqStates, id)
	reqsMu.Unlock()
}

func resolveReq(fnName string, id int64) (*reqState, error) {
	reqsMu.Lock()
	defer reqsMu.Unlock()
	rs, ok := reqStates[id]
	if !ok {
		if id == 0 {
			return nil, fmt.Errorf("%s: httpd.Request is unset (a zero value, not one httpd.accept returned)", fnName)
		}
		if timedOut[id] {
			return nil, lateReplyErr(fnName)
		}
		return nil, interpreter.KindedError("closed", fmt.Sprintf("%s: httpd.Request id %d is not open (already responded, or never accepted)", fnName, id))
	}
	return rs, nil
}

// lateReplyMsg is the error a handler gets for writing to a request the engine
// already answered because the respond timeout passed. web recognises it (by
// httpd.timedOut and the kind) and drops the late reply instead of logging a
// handler error.
const lateReplyMsg = "request was already answered with 503 by the server, because the handler did not respond within the respond timeout (httpd.Options.respondTimeoutMs)"

// lateReplyErr is lateReplyMsg as an Error{kind: "closed"}: the request is
// closed to the program, so web tells it apart by kind, not by the text.
func lateReplyErr(fnName string) error {
	if fnName == "" {
		return interpreter.KindedError("closed", lateReplyMsg)
	}
	return interpreter.KindedError("closed", fnName+": "+lateReplyMsg)
}

// markTimedOut records that the engine answered id itself after the respond
// timeout. Bounded: past maxTimedOutIDs the oldest id is forgotten.
func markTimedOut(id int64) {
	reqsMu.Lock()
	defer reqsMu.Unlock()
	timedOut[id] = true
	timedOutOrder = append(timedOutOrder, id)
	if len(timedOutOrder) > maxTimedOutIDs {
		delete(timedOut, timedOutOrder[0])
		timedOutOrder = timedOutOrder[1:]
	}
}

// answeredErr is the error for a write to a request that is already answered:
// by the program itself, or by the engine after the respond timeout.
// The caller holds rs.mu.
func answeredErr(fnName string, rs *reqState) error {
	if rs.timedOut {
		return lateReplyErr(fnName)
	}
	msg := "request already answered"
	if fnName == "" {
		return interpreter.KindedError("closed", msg)
	}
	return interpreter.KindedError("closed", fnName+": "+msg)
}

// timedOutFn implements httpd.timedOut(req) -> bool: whether the engine itself
// answered the request with 503 because the program did not respond within the
// respond timeout. A handler (or web's dispatcher) uses it to tell "my reply came
// too late" from a real failure.
func timedOutFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.timedOut expects 1 argument (request), got %d", len(args))
	}
	id, err := extractID("httpd.timedOut", "Request", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	reqsMu.Lock()
	rs, ok := reqStates[id]
	marked := timedOut[id]
	reqsMu.Unlock()
	if ok {
		rs.mu.Lock()
		marked = marked || rs.timedOut
		rs.mu.Unlock()
	}
	return interpreter.BoolVal(marked), nil
}

// isOpenFn implements httpd.isOpen(req) -> bool: whether the request is still
// waiting for its answer. false once the program has responded, the engine has
// answered it after the respond timeout, or the server shut down - so a slow
// handler can check before doing work whose reply could no longer be sent.
func isOpenFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.isOpen expects 1 argument (request), got %d", len(args))
	}
	id, err := extractID("httpd.isOpen", "Request", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	reqsMu.Lock()
	rs, ok := reqStates[id]
	reqsMu.Unlock()
	if !ok {
		return interpreter.BoolVal(false), nil
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return interpreter.BoolVal(!rs.responded), nil
}

// -------- handler --------

// errBodyBudget reports a body read refused because the server's body-buffer
// budget is in use by other requests.
var errBodyBudget = errors.New("body buffer budget exhausted")

// readBody reads a request body of up to maxBody+1 bytes (one past the cap, so
// an over-limit body is detectable). The buffer starts at minBodyChunk and
// doubles, each growth reserved from the server's budget first; held is the
// reservation the caller returns when the request ends. A declared
// Content-Length (contentLength >= 0) caps the buffer at that size plus the one
// byte that detects a longer body, so a known-size body is not over-allocated.
// Each read waits at most bodyIdleTimeout, and the whole read at most the
// server's bodyTimeout.
func (st *serverState) readBody(rc *http.ResponseController, r io.Reader, contentLength int64) (buf []byte, held int64, err error) {
	// Saturating +1: a Content-Length of MaxInt64 must not wrap to MinInt64
	// (an empty body handed to the program as complete).
	limit := limits.LimitPlusOne(st.maxBody)
	if contentLength >= 0 && contentLength < st.maxBody {
		limit = contentLength + 1
	}
	deadline := time.Now().Add(st.bodyTimeout)
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	for int64(len(buf)) < limit {
		if len(buf) == cap(buf) {
			grow := int64(cap(buf))
			if grow < minBodyChunk {
				grow = minBodyChunk
			}
			if int64(cap(buf))+grow > limit {
				grow = limit - int64(cap(buf))
			}
			if !st.reserve(grow) {
				return buf, held, errBodyBudget
			}
			held += grow
			nb := make([]byte, len(buf), int64(cap(buf))+grow)
			copy(nb, buf)
			buf = nb
		}
		d := time.Now().Add(bodyIdleTimeout)
		if d.After(deadline) {
			d = deadline
		}
		_ = rc.SetReadDeadline(d)
		n, rerr := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if rerr == io.EOF {
			return buf, held, nil
		}
		if rerr != nil {
			return buf, held, rerr
		}
	}
	return buf, held, nil
}

// hasDotSegment reports whether a URL path has a `.` or `..` segment.
func hasDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// invalidRequestText names the first part of r that is malformed ("query":
// a bad percent escape or a `;` separator, which url.Query would drop
// silently) or not valid UTF-8 once decoded ("path", "query", "header NAME"),
// with the reason; it returns "" when all are valid. It also returns the
// decoded query (nil when there is none), so the accessors read the same.
func invalidRequestText(r *http.Request) (part, reason string, q url.Values) {
	if !utf8.ValidString(r.URL.Path) {
		return "path", "is not valid UTF-8", nil
	}
	if raw := r.URL.RawQuery; raw != "" {
		var err error
		if q, err = url.ParseQuery(raw); err != nil {
			return "query", "is malformed", nil
		}
		for k, vs := range q {
			if !utf8.ValidString(k) {
				return "query", "is not valid UTF-8", nil
			}
			for _, v := range vs {
				if !utf8.ValidString(v) {
					return "query", "is not valid UTF-8", nil
				}
			}
		}
	}
	for name, vs := range r.Header {
		for _, v := range vs {
			if !utf8.ValidString(v) {
				return "header " + name, "is not valid UTF-8", nil
			}
		}
	}
	return "", "", q
}

// reserve takes n bytes of the body-buffer budget, or reports false when that
// would pass it.
func (st *serverState) reserve(n int64) bool {
	for {
		cur := st.buffered.Load()
		if cur+n > st.bufBudget {
			return false
		}
		if st.buffered.CompareAndSwap(cur, cur+n) {
			return true
		}
	}
}

// makeHandler builds the net/http handler for a server. Each request runs on
// its own Go goroutine: it buffers the body, hands a reqState to the pull loop,
// parks until the interpreter responds (or the server shuts down), then writes
// the response from this goroutine.
func makeHandler(st *serverState) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A `.` or `..` segment in the decoded path (`/a/../b`, `/a%2F..%2Fb`)
		// never comes from a browser, which resolves them before sending. Handed
		// on, it would let a route parameter or a path built from httpd.path
		// climb out of the directory a handler means to read from, so it is
		// refused before the program sees it.
		if hasDotSegment(r.URL.Path) {
			w.Header().Set("Connection", "close")
			http.Error(w, "bad request: path contains a . or .. segment", http.StatusBadRequest)
			return
		}
		// The path, query and header accessors return strings, which must be
		// valid UTF-8. A request carrying other bytes (a decoded %FF, latin-1
		// obs-text) is refused here, before its body is read; the accessors'
		// own checks stay as a second line.
		part, reason, query := invalidRequestText(r)
		if part != "" {
			w.Header().Set("Connection", "close")
			http.Error(w, "bad request: "+part+" "+reason, http.StatusBadRequest)
			return
		}
		// Read the body first, outside the admission slots: a client trickling
		// its upload then holds only its own connection and the little it has
		// sent, never a slot the rest of the server needs. A request without a
		// body reserves nothing, so it is still served when uploads have used
		// up the body budget.
		rc := http.NewResponseController(w)
		var body []byte
		var held int64
		var rerr error
		if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
			body, held, rerr = st.readBody(rc, r.Body, r.ContentLength)
		}
		defer st.buffered.Add(-held)
		if rerr != nil {
			// Connection: close makes the server skip its keepalive body drain,
			// which would otherwise block on bytes that never arrive.
			w.Header().Set("Connection", "close")
			var ne net.Error
			switch {
			case rerr == errBodyBudget:
				w.Header().Set("Retry-After", "1")
				http.Error(w, "server busy: request body buffer is full", http.StatusServiceUnavailable)
			case errors.As(rerr, &ne) && ne.Timeout():
				http.Error(w, "request body not received in time", http.StatusRequestTimeout)
			default:
				// A mid-body disconnect leaves a truncated body; answer 400
				// rather than hand the program a silently-short request.
				http.Error(w, "error reading request body", http.StatusBadRequest)
			}
			return
		}
		if int64(len(body)) > st.maxBody {
			// It must be REJECTED with 413, never silently truncated - a
			// truncated-but-complete-looking body defeats body-signature
			// verification and smuggles content past inspection. Same drain
			// concern: the client may still be streaming the rest. Name the
			// actual limit so the rejection is self-explaining.
			w.Header().Set("Connection", "close")
			http.Error(w, fmt.Sprintf("request body exceeds the server's limit of %d bytes", st.maxBody), http.StatusRequestEntityTooLarge)
			return
		}
		// Admission control: bound how many requests are in flight at once.
		// Wait for a slot or bail on shutdown; the slot is held until the
		// response is written / the request times out.
		select {
		case st.sem <- struct{}{}:
			defer func() { <-st.sem }()
		case <-st.closing:
			http.Error(w, "server shutting down", http.StatusServiceUnavailable)
			return
		}
		rs := &reqState{r: r, body: body, done: make(chan struct{}), status: 200, srv: st}
		if query != nil {
			rs.queryOnce.Do(func() { rs.query = query })
		}
		id := registerReq(rs)
		defer unregisterReq(id)

		// One timer per wait, stopped as soon as its select returns, rather than
		// time.After (which leaves a 60 s timer in the runtime timer heap per
		// request even when another arm wins - GC pressure at high rps).
		admitTimer := time.NewTimer(st.respondTimeout)
		defer admitTimer.Stop()
		select {
		case st.reqs <- rs:
		case <-st.closing:
			http.Error(w, "server shutting down", http.StatusServiceUnavailable)
			return
		case <-admitTimer.C:
			// The program isn't draining the accept queue (stuck between
			// listen and accept, or accepting too slowly). Without this arm
			// the handler goroutine, its admission slot, and the client
			// connection would all park until server shutdown.
			http.Error(w, "server not accepting requests", http.StatusServiceUnavailable)
			return
		}
		admitTimer.Stop()

		// No closing arm: an accepted request keeps its respond timeout through
		// shutdown's grace period, and only killed (the grace period is over)
		// cuts it short.
		respondTimer := time.NewTimer(st.respondTimeout)
		defer respondTimer.Stop()
		select {
		case <-rs.done:
		case <-st.killed:
			rs.mu.Lock()
			claimed := !rs.responded
			rs.responded = true
			rs.mu.Unlock()
			if claimed {
				http.Error(w, "server shutting down", http.StatusServiceUnavailable)
				return
			}
		case <-respondTimer.C:
			// The program accepted this request but has not answered it - the
			// handler is slow, or it threw between accept and respond. Claim the
			// response so a late respond can't double-write, then answer 503 and
			// unpark - otherwise this handler goroutine and the client connection
			// leak until server shutdown. 503, not 500: the engine cannot tell a
			// slow handler from a failed one, and under overload (the common
			// cause) "unavailable, retry" is the truthful answer; a handler that
			// failed is answered 500 by the program itself (web does).
			rs.mu.Lock()
			claimed := !rs.responded
			rs.responded = true
			rs.timedOut = claimed
			rs.mu.Unlock()
			if claimed {
				markTimedOut(rs.id)
				http.Error(w, "handler did not respond in time", http.StatusServiceUnavailable)
				return
			}
			// The program responded within the timeout race window; fall
			// through and write its response (rs.done is closed / closing).
		}

		// Response I/O happens here, on the handler goroutine only.
		rs.mu.Lock()
		useFile, filePath, fileRoot := rs.useServeFile, rs.serveFile, rs.serveRoot
		withEtag := rs.serveEtag
		status, respBody := rs.status, rs.respBody
		headers := rs.respHeaders
		rs.mu.Unlock()

		// serveFileEtag / serveDirEtag: the content digest is computed here, on
		// the connection's goroutine, so hashing a large file never stalls the
		// program's handler, and before the write deadline is armed so it does
		// not eat the write budget.
		var contained *containedFS
		if useFile && fileRoot != "" {
			c, err := openContained(fileRoot)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer c.Close()
			contained = c
		}
		etag := ""
		if useFile && withEtag {
			if contained != nil {
				etag = contained.etag(filePath)
			} else {
				etag = contentEtag(filePath)
			}
		}

		// Bound the response write so a client that stops reading can't pin
		// this handler's admission slot (held until return) until the socket
		// send buffer drains. Armed here, at the start of the write, so a large
		// legitimate download gets the full write timeout rather than a budget
		// shared with request receipt.
		_ = rc.SetWriteDeadline(time.Now().Add(st.writeTimeout))

		// Apply the handler's headers first, so a Cache-Control / CORS /
		// Set-Cookie set before serveFile / serveDir is preserved (ServeFile
		// adds its own headers without clearing these).
		for _, h := range headers {
			// Set-Cookie is the canonical multi-value response header: a handler
			// may emit several. Add() keeps each; Set() (used for every other
			// header) would collapse them to the last one.
			if strings.EqualFold(h.key, "Set-Cookie") {
				w.Header().Add(h.key, h.value)
			} else {
				w.Header().Set(h.key, h.value)
			}
		}
		if useFile {
			// Set the content validator (serveFileEtag / serveDirEtag) before
			// ServeFile, so http.ServeContent honours If-None-Match against it and
			// answers 304 itself - it parses the RFC 7232 list / * / weak forms.
			if etag != "" {
				w.Header().Set("ETag", etag)
			}
			if contained != nil {
				contained.serve(w, r, filePath, st.dirListing)
				return
			}
			if st.dirListing {
				if fi, err := os.Stat(filePath); err == nil && fi.IsDir() {
					http.ServeFileFS(w, r, hideDotFS{root: filePath}, ".")
					return
				}
			}
			serveNamedFile(w, r, filePath)
			return
		}
		w.WriteHeader(status)
		if len(respBody) > 0 {
			_, _ = w.Write(respBody)
		}
	})
}

// -------- lifecycle --------

// resolveMsOption turns a millisecond httpd.Options timeout into a duration: 0
// selects def, a positive value is milliseconds, and a negative value is an
// error (an unbounded wait would leak a goroutine and a connection).
func resolveMsOption(name string, ms int64, def time.Duration) (time.Duration, error) {
	switch {
	case ms < 0:
		return 0, fmt.Errorf("%s must be >= 0 (0 selects the %d s default), got %d", name, int64(def/time.Second), ms)
	case ms == 0:
		return def, nil
	case ms > int64(math.MaxInt64/time.Millisecond):
		return 0, fmt.Errorf("%s %d is too large", name, ms)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// resolveServerLimits turns a caller's requested (maxBody, inFlight) - where 0
// means "use the built-in default" - into the concrete per-server limits, and is
// the memory guard: it rejects a negative value, an over-ceiling concurrency, or
// a combination whose worst-case buffered RSS (inFlight * maxBody) exceeds the
// live bufferBudget (settable via httpd.setMaxBufferBudget). The product is
// computed overflow-safely: a single body over the budget is rejected first, so
// the surviving factors are both bounded before the multiply.
func resolveServerLimits(maxBody, inFlight int64) (int64, int, error) {
	if maxBody < 0 {
		return 0, 0, fmt.Errorf("maxBodyBytes must be >= 0 (0 selects the %d MiB default), got %d", defaultMaxBodyBytes>>20, maxBody)
	}
	if inFlight < 0 {
		return 0, 0, fmt.Errorf("maxInFlight must be >= 0 (0 selects the default %d), got %d", defaultMaxInFlight, inFlight)
	}
	if maxBody == 0 {
		maxBody = defaultMaxBodyBytes
	}
	if inFlight == 0 {
		inFlight = defaultMaxInFlight
	}
	if inFlight > maxInFlightCeiling {
		return 0, 0, fmt.Errorf("maxInFlight %d exceeds the ceiling %d", inFlight, maxInFlightCeiling)
	}
	budget := bufferBudget.Load()
	if maxBody > budget {
		return 0, 0, fmt.Errorf("maxBodyBytes %d exceeds the %d MiB worst-case-memory budget on its own (raise it with httpd.setMaxBufferBudget if the host has the RAM)", maxBody, budget>>20)
	}
	// Reject when inFlight * maxBody > budget, expressed as maxBody >
	// budget/inFlight so the check never overflows int64 (a large settable
	// budget could make the direct product wrap negative and silently pass).
	// For positive integers the two forms are exactly equivalent: maxBody >
	// floor(budget/inFlight) iff maxBody*inFlight > budget. inFlight >= 1 here
	// (0 was replaced by the default above), so the division is safe.
	if maxBody > budget/inFlight {
		return 0, 0, fmt.Errorf("maxInFlight (%d) x maxBodyBytes (%d) of worst-case buffered memory exceeds the %d MiB budget; lower one of them, or raise the budget with httpd.setMaxBufferBudget if the host has the RAM", inFlight, maxBody, budget>>20)
	}
	return maxBody, int(inFlight), nil
}

// setMaxBufferBudgetFn sets the process-wide ceiling that httpd.listenWith's
// memory guard enforces (worst-case inFlight * maxBody). The default 4 GiB is a
// typo-catcher sized for a general host; an operator who knows the box's RAM
// raises it (an 8 GiB VPS) or lowers it (a small container). Process-wide, not
// per-server: several servers in one process share that RAM, so size the budget
// for their combined worst case. Floored at one default body so it can't be set
// to a value that rejects every listenWith.
func setMaxBufferBudgetFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.setMaxBufferBudget expects 1 argument (bytes), got %d", len(args))
	}
	n, err := takeIntArg("httpd.setMaxBufferBudget", args, 0, "bytes")
	if err != nil {
		return interpreter.Null(), err
	}
	if n < minBufferBudget {
		return interpreter.Null(), fmt.Errorf("httpd.setMaxBufferBudget: budget %d is below the %d MiB floor (one default-sized request body)", n, minBufferBudget>>20)
	}
	if n > maxBufferBudget {
		return interpreter.Null(), fmt.Errorf("httpd.setMaxBufferBudget: budget %d exceeds the %d TiB sanity ceiling (larger than any real machine - check the value)", n, maxBufferBudget>>40)
	}
	bufferBudget.Store(n)
	return interpreter.Null(), nil
}

// setMaxBufferBudgetFromRAMFn is the OPT-IN, cgroup-aware convenience: it sizes
// the memory-guard budget to `fraction` of the detected machine limit (the min
// of the host RAM and any cgroup memory limit, so it is container-correct) and
// returns the bytes it set, for logging. `fraction` is in (0, 1]; the operator
// owns the split with everything else on the box. It acts only when called - a
// plain httpd.listen keeps the fixed default - and errors (rather than guessing)
// on a host where the limit cannot be determined, pointing at the explicit
// setter. Floored at one default body via budgetFromLimit.
func setMaxBufferBudgetFromRAMFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.setMaxBufferBudgetFromRAM expects 1 argument (fraction in (0, 1]), got %d", len(args))
	}
	var frac float64
	switch args[0].Kind {
	case interpreter.KindFloat:
		frac = args[0].Float()
	case interpreter.KindInt:
		frac = float64(args[0].Int())
	default:
		return interpreter.Null(), fmt.Errorf("httpd.setMaxBufferBudgetFromRAM: fraction must be a float in (0, 1], got %s", args[0].Kind)
	}
	if !(frac > 0 && frac <= 1.0) {
		return interpreter.Null(), fmt.Errorf("httpd.setMaxBufferBudgetFromRAM: fraction must be > 0 and <= 1.0, got %v", frac)
	}
	limit, err := memlimit.Detect()
	if err != nil {
		return interpreter.Null(), fmt.Errorf("httpd.setMaxBufferBudgetFromRAM: %v; set an explicit budget with httpd.setMaxBufferBudget instead", err)
	}
	budget := budgetFromLimit(limit, frac)
	bufferBudget.Store(budget)
	return interpreter.IntVal(budget), nil
}

// doListen opens the listener for addr (TCP, or a unix: socket) with the shared
// stale-socket recovery and permission tightening, returning a friendly,
// fnName-prefixed error on failure.
func doListen(fnName, addr string) (net.Listener, error) {
	network, address := parseListenAddr(addr)
	if network == "unix" {
		if ln, err := listenUnixPrivate(fnName, address); ln != nil || err != nil {
			return ln, err
		}
	}
	ln, err := net.Listen(network, address)
	if err != nil {
		// A unix socket path from a prior crash lingers and makes Listen fail
		// with EADDRINUSE. Only clear it when it is provably stale: the path is
		// a socket AND nothing is listening (a probe dial is refused). This
		// avoids deleting a live server's socket (which would silently break it).
		if network == "unix" && isStaleUnixSocket(address) {
			_ = os.Remove(address)
			ln, err = net.Listen(network, address)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %v", fnName, err)
		}
	}
	if network == "unix" {
		// Fallback when the private-directory bind is unavailable (see
		// listenUnixPrivate): tighten after the fact, leaving a short window.
		_ = os.Chmod(address, 0o660)
	}
	return ln, nil
}

// listenUnixPrivate binds a unix socket at address with mode 0660 and no window
// in which it is connectable under a looser mode. net.Listen creates the socket
// as 0777 &^ umask, so a process with a permissive umask (0, or a container
// entrypoint that cleared it) would publish a world-connectable socket -
// bypassing the reverse proxy the unix: prefix exists to sit behind - until a
// later chmod. Instead the socket is bound inside a fresh 0700 directory beside
// address (unreachable to anyone else), tightened to 0660 there, then hard-linked
// into place; a link never replaces an existing file, so a live server's socket
// is not clobbered.
//
// It returns (nil, nil) when that route is unavailable (the private path is too
// long for a socket address, or the filesystem cannot link a socket) so the
// caller falls back to a direct bind plus chmod.
func listenUnixPrivate(fnName, address string) (net.Listener, error) {
	if _, err := os.Lstat(address); err == nil {
		// Same rule as the direct bind: only a provably stale socket is cleared.
		if !isStaleUnixSocket(address) {
			return nil, fmt.Errorf("%s: listen unix %s: bind: address already in use", fnName, address)
		}
		_ = os.Remove(address)
	}
	dir, err := os.MkdirTemp(filepath.Dir(address), ".httpd")
	if err != nil {
		return nil, nil
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", tmp)
	if err != nil {
		return nil, nil
	}
	ul := ln.(*net.UnixListener)
	// Closing must remove the published path, not the private one.
	ul.SetUnlinkOnClose(false)
	if err := os.Chmod(tmp, 0o660); err != nil {
		_ = ul.Close()
		return nil, nil
	}
	if err := os.Link(tmp, address); err != nil {
		_ = ul.Close()
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("%s: listen unix %s: bind: address already in use", fnName, address)
		}
		return nil, nil
	}
	return &unixListener{UnixListener: ul, path: address}, nil
}

// unixListener is a unix socket bound under a private name and published at
// path: Addr reports path, and Close removes it (once, as net.UnixListener
// would its own path).
type unixListener struct {
	*net.UnixListener
	path string
	once sync.Once
}

func (l *unixListener) Addr() net.Addr { return &net.UnixAddr{Name: l.path, Net: "unix"} }

func (l *unixListener) Close() error {
	err := l.UnixListener.Close()
	l.once.Do(func() { _ = os.Remove(l.path) })
	return err
}

// openServer opens a plaintext server on addr with the given resolved limits.
func openServer(fnName, addr string, lim serverLimits) (Value, error) {
	if serverCount() >= maxServers {
		return interpreter.Null(), limits.Capf("%s: too many open servers (limit %d); each httpd.listen needs a matching httpd.shutdown", fnName, maxServers)
	}
	ln, err := doListen(fnName, addr)
	if err != nil {
		return interpreter.Null(), err
	}
	st := newServer(ln, lim)
	go func() { _ = st.srv.Serve(ln) }()
	return makeServer(registerServer(st)), nil
}

func listenFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.listen expects 1 argument (address), got %d", len(args))
	}
	addr, err := takeStringArg("httpd.listen", args, 0, "address")
	if err != nil {
		return interpreter.Null(), err
	}
	return openServer("httpd.listen", addr, defaultLimits())
}

// listenWithFn is httpd.listen with an explicit httpd.Options; a 0 field
// selects that limit's default, and certPem + keyPem serve TLS.
func listenWithFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("httpd.listenWith expects 2 arguments (address, httpd.Options), got %d", len(args))
	}
	addr, err := takeStringArg("httpd.listenWith", args, 0, "address")
	if err != nil {
		return interpreter.Null(), err
	}
	o, err := takeOptionsArg("httpd.listenWith", args[1])
	if err != nil {
		return interpreter.Null(), err
	}
	lim, err := resolveLimits(o)
	if err != nil {
		return interpreter.Null(), fmt.Errorf("httpd.listenWith: %v", err)
	}
	if (len(o.certPem) > 0) != (len(o.keyPem) > 0) {
		return interpreter.Null(), fmt.Errorf("httpd.listenWith: set both httpd.Options.certPem and keyPem for TLS, or neither")
	}
	if len(o.certPem) > 0 {
		return openServerTLS("httpd.listenWith", addr, o.certPem, o.keyPem, lim)
	}
	return openServer("httpd.listenWith", addr, lim)
}

// isStaleUnixSocket reports whether path is a leftover unix socket with no live
// server behind it: the path is a socket file and a probe dial is refused. A
// path that isn't a socket, or one that accepts a connection, is left untouched
// so a second instance never deletes a running server's socket.
func isStaleUnixSocket(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return false
	}
	c, err := net.DialTimeout("unix", path, 100*time.Millisecond)
	if err != nil {
		return true // nobody is listening: the socket is stale
	}
	_ = c.Close()
	return false // a live server owns this socket
}

// openServerTLS opens a TLS server on addr with the given cert/key and resolved
// limits.
func openServerTLS(fnName, addr string, certPEM, keyPEM []byte, lim serverLimits) (Value, error) {
	if serverCount() >= maxServers {
		return interpreter.Null(), limits.Capf("%s: too many open servers (limit %d); each httpd.listen needs a matching httpd.shutdown", fnName, maxServers)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return interpreter.Null(), fmt.Errorf("%s: bad certificate / key pair: %v", fnName, err)
	}
	ln, err := doListen(fnName, addr)
	if err != nil {
		return interpreter.Null(), err
	}
	st := newServer(ln, lim)
	// Floor at TLS 1.2: 1.0/1.1 are deprecated (RFC 8996) and fail compliance
	// scans.
	st.srv.TLSConfig = &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}
	go func() { _ = st.srv.ServeTLS(ln, "", "") }()
	return makeServer(registerServer(st)), nil
}

func listenTLSFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 3 {
		return interpreter.Null(), fmt.Errorf("httpd.listenTLS expects 3 arguments (address, cert, key), got %d", len(args))
	}
	addr, err := takeStringArg("httpd.listenTLS", args, 0, "address")
	if err != nil {
		return interpreter.Null(), err
	}
	certPEM, err := takeBytesArg("httpd.listenTLS", args, 1, "cert")
	if err != nil {
		return interpreter.Null(), err
	}
	keyPEM, err := takeBytesArg("httpd.listenTLS", args, 2, "key")
	if err != nil {
		return interpreter.Null(), err
	}
	return openServerTLS("httpd.listenTLS", addr, certPEM, keyPEM, defaultLimits())
}

// listenTLSWithFn is httpd.listenTLS with a trailing httpd.Options for the
// per-server body / concurrency limits.
func listenTLSWithFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 4 {
		return interpreter.Null(), fmt.Errorf("httpd.listenTLSWith expects 4 arguments (address, cert, key, httpd.Options), got %d", len(args))
	}
	addr, err := takeStringArg("httpd.listenTLSWith", args, 0, "address")
	if err != nil {
		return interpreter.Null(), err
	}
	certPEM, err := takeBytesArg("httpd.listenTLSWith", args, 1, "cert")
	if err != nil {
		return interpreter.Null(), err
	}
	keyPEM, err := takeBytesArg("httpd.listenTLSWith", args, 2, "key")
	if err != nil {
		return interpreter.Null(), err
	}
	o, err := takeOptionsArg("httpd.listenTLSWith", args[3])
	if err != nil {
		return interpreter.Null(), err
	}
	lim, err := resolveLimits(o)
	if err != nil {
		return interpreter.Null(), fmt.Errorf("httpd.listenTLSWith: %v", err)
	}
	if len(o.certPem) > 0 || len(o.keyPem) > 0 {
		return interpreter.Null(), fmt.Errorf("httpd.listenTLSWith: the certificate is in the arguments; leave httpd.Options.certPem and keyPem empty (or use httpd.listenWith)")
	}
	return openServerTLS("httpd.listenTLSWith", addr, certPEM, keyPEM, lim)
}

// newServer builds the serverState + http.Server for an already-open listener,
// with the resolved per-server limits.
func newServer(ln net.Listener, lim serverLimits) *serverState {
	st := &serverState{
		ln:           ln,
		addr:         ln.Addr().String(),
		reqs:         make(chan *reqState),
		closing:      make(chan struct{}),
		killed:       make(chan struct{}),
		sem:          make(chan struct{}, lim.inFlight),
		bufBudget:    int64(lim.inFlight) * lim.maxBody,
		serverLimits: lim,
	}
	st.srv = &http.Server{
		Handler:           makeHandler(st),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    lim.maxHeader,
	}
	return st
}

func addressFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.address expects 1 argument (httpd.Server), got %d", len(args))
	}
	id, err := extractID("httpd.address", "Server", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	st, err := resolveServer("httpd.address", id)
	if err != nil {
		return interpreter.Null(), err
	}
	return interpreter.StringVal(st.addr), nil
}

// maxInFlightFn implements httpd.maxInFlight(srv): the server's in-flight
// request limit, so a serve loop can bound its own workers to match.
func maxInFlightFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.maxInFlight expects 1 argument (httpd.Server), got %d", len(args))
	}
	id, err := extractID("httpd.maxInFlight", "Server", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	st, err := resolveServer("httpd.maxInFlight", id)
	if err != nil {
		return interpreter.Null(), err
	}
	return interpreter.IntVal(int64(st.inFlight)), nil
}

func shutdownFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.shutdown expects 1 argument (httpd.Server), got %d", len(args))
	}
	id, err := extractID("httpd.shutdown", "Server", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	if id != 0 {
		serversMu.Lock()
		_, live := servers[id]
		serversMu.Unlock()
		if !live {
			return interpreter.Null(), nil // a second shutdown does nothing (M29.46)
		}
	}
	st, err := resolveServer("httpd.shutdown", id)
	if err != nil {
		// unset, or shut down by another task in between
		if id != 0 {
			return interpreter.Null(), nil
		}
		return interpreter.Null(), err
	}
	// Answer requests not yet accepted with 503 and wake accept() callers;
	// accepted requests keep shutdownGrace to be answered and written.
	st.closeOnce.Do(func() { close(st.closing) })
	ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := st.srv.Shutdown(ctx); err != nil {
		// The grace period ran out with requests still unanswered or
		// connections still busy (a long download under its write timeout):
		// release the handlers and close the connections, so a shut-down
		// server is down.
		st.killOnce.Do(func() { close(st.killed) })
		_ = st.srv.Close()
	}
	st.killOnce.Do(func() { close(st.killed) })
	// Shutdown closes only the listeners Serve has registered; one whose Serve
	// goroutine has not started yet stays bound until it does. Close it here so
	// the address is free when shutdown returns (a second Close is harmless).
	_ = st.ln.Close()
	serversMu.Lock()
	delete(servers, id)
	serversMu.Unlock()
	return interpreter.Null(), nil
}

// -------- pull loop --------

func acceptFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.accept expects 1 argument (httpd.Server), got %d", len(args))
	}
	id, err := extractID("httpd.accept", "Server", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	st, err := resolveServer("httpd.accept", id)
	if err != nil {
		return interpreter.Null(), err
	}
	select {
	case rs := <-st.reqs:
		return makeRequest(rs.id), nil
	case <-st.closing:
		return interpreter.Null(), interpreter.KindedError("closed", "httpd.accept: server has been shut down")
	}
}

// -------- request accessors --------

// reqText returns s as a string Value, or an error naming fnName and the
// offset of the first invalid UTF-8 byte: a request's path, query and header
// values are client-supplied bytes (Go decodes %FF and passes obs-text).
func reqText(fnName, s string) (Value, error) {
	if err := limits.CheckUTF8(fnName, s); err != nil {
		return interpreter.Null(), err
	}
	return interpreter.StringVal(s), nil
}

// reqField resolves a Request handle to its state for a read accessor.
func reqField(fnName string, args []Value) (*reqState, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("%s expects a httpd.Request argument", fnName)
	}
	id, err := extractID(fnName, "Request", args[0])
	if err != nil {
		return nil, err
	}
	return resolveReq(fnName, id)
}

func methodFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.method expects 1 argument (httpd.Request), got %d", len(args))
	}
	rs, err := reqField("httpd.method", args)
	if err != nil {
		return interpreter.Null(), err
	}
	return interpreter.StringVal(rs.r.Method), nil
}

func pathFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.path expects 1 argument (httpd.Request), got %d", len(args))
	}
	rs, err := reqField("httpd.path", args)
	if err != nil {
		return interpreter.Null(), err
	}
	return reqText("httpd.path", rs.r.URL.Path)
}

// rawQueryFn returns the request's query string as sent, without the "?":
// still percent-encoded, every key and repeat in order.
func rawQueryFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.rawQuery expects 1 argument (httpd.Request), got %d", len(args))
	}
	rs, err := reqField("httpd.rawQuery", args)
	if err != nil {
		return interpreter.Null(), err
	}
	return reqText("httpd.rawQuery", rs.r.URL.RawQuery)
}

func queryFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("httpd.query expects 2 arguments (httpd.Request, name), got %d", len(args))
	}
	rs, err := reqField("httpd.query", args)
	if err != nil {
		return interpreter.Null(), err
	}
	name, err := takeStringArg("httpd.query", args, 1, "name")
	if err != nil {
		return interpreter.Null(), err
	}
	rs.queryOnce.Do(func() { rs.query = rs.r.URL.Query() })
	return reqText("httpd.query", rs.query.Get(name))
}

func headerFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("httpd.header expects 2 arguments (httpd.Request, name), got %d", len(args))
	}
	rs, err := reqField("httpd.header", args)
	if err != nil {
		return interpreter.Null(), err
	}
	name, err := takeStringArg("httpd.header", args, 1, "name")
	if err != nil {
		return interpreter.Null(), err
	}
	// Repeated header lines are one value, joined with ", " (RFC 9110 5.3);
	// Cookie lines with "; " (RFC 9113 8.2.3: HTTP/2 splits the cookies over
	// several). net/http moves Host out of the header map into r.Host.
	switch http.CanonicalHeaderKey(name) {
	case "Host":
		return reqText("httpd.header", rs.r.Host)
	case "Cookie":
		return reqText("httpd.header", strings.Join(rs.r.Header.Values(name), "; "))
	}
	return reqText("httpd.header", strings.Join(rs.r.Header.Values(name), ", "))
}

// hostFn implements `httpd.host(req) -> string`: the Host the client asked
// for (the request line's authority, else the Host header).
func hostFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.host expects 1 argument (httpd.Request), got %d", len(args))
	}
	rs, err := reqField("httpd.host", args)
	if err != nil {
		return interpreter.Null(), err
	}
	return reqText("httpd.host", rs.r.Host)
}

func bodyFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.body expects 1 argument (httpd.Request), got %d", len(args))
	}
	rs, err := reqField("httpd.body", args)
	if err != nil {
		return interpreter.Null(), err
	}
	out := make([]byte, len(rs.body))
	copy(out, rs.body)
	return interpreter.BytesVal(out), nil
}

func remoteAddrFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("httpd.remoteAddr expects 1 argument (httpd.Request), got %d", len(args))
	}
	rs, err := reqField("httpd.remoteAddr", args)
	if err != nil {
		return interpreter.Null(), err
	}
	return interpreter.StringVal(rs.r.RemoteAddr), nil
}

// -------- response --------

func setHeaderFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 3 {
		return interpreter.Null(), fmt.Errorf("httpd.setHeader expects 3 arguments (httpd.Request, name, value), got %d", len(args))
	}
	rs, err := reqField("httpd.setHeader", args)
	if err != nil {
		return interpreter.Null(), err
	}
	name, err := takeStringArg("httpd.setHeader", args, 1, "name")
	if err != nil {
		return interpreter.Null(), err
	}
	value, err := takeStringArg("httpd.setHeader", args, 2, "value")
	if err != nil {
		return interpreter.Null(), err
	}
	// net/http drops a header with an invalid name and turns CR / LF in a value
	// into spaces, both silently; a lost or rewritten Set-Cookie should be an
	// error the handler sees instead.
	if !validHeaderName(name) {
		return interpreter.Null(), fmt.Errorf("httpd.setHeader: invalid header name %q (letters, digits and !#$%%&'*+-.^_`|~ only)", name)
	}
	if !validHeaderValue(value) {
		return interpreter.Null(), fmt.Errorf("httpd.setHeader: header %s value contains a control character (CR, LF, NUL, ...)", name)
	}
	// The engine frames the response; a Transfer-Encoding of the program's
	// would describe an encoding the body never gets.
	if strings.EqualFold(name, "Transfer-Encoding") {
		return interpreter.Null(), fmt.Errorf("httpd.setHeader: Transfer-Encoding is set by the server, not the program")
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.responded {
		return interpreter.Null(), answeredErr("httpd.setHeader", rs)
	}
	rs.respHeaders = append(rs.respHeaders, respHeader{key: name, value: value})
	return interpreter.Null(), nil
}

// validHeaderName reports whether s is an RFC 9110 token (a field name).
func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			continue
		}
		if !strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c)) {
			return false
		}
	}
	return true
}

// validHeaderValue reports whether s is a valid field value: no control
// character except horizontal tab.
func validHeaderValue(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 && c != '\t' || c == 0x7f {
			return false
		}
	}
	return true
}

// setRequestValueFn stores a request-scoped note. It is per-request scratch
// space (not a response header, not visible to the client): a place for a `.j`
// layer to memoize a value it must compute at most once per request. `web`
// uses it to make `web.csrfToken` idempotent - the first call mints the token
// and stashes it here; later calls in the same request read it back rather than
// minting a second token (which would reset the `csrf` cookie and invalidate
// every form already rendered). Guarded by rs.mu so it is safe if the request
// is handed to a `spawn`.
func setRequestValueFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 3 {
		return interpreter.Null(), fmt.Errorf("httpd.setRequestValue expects 3 arguments (httpd.Request, key, value), got %d", len(args))
	}
	rs, err := reqField("httpd.setRequestValue", args)
	if err != nil {
		return interpreter.Null(), err
	}
	key, err := takeStringArg("httpd.setRequestValue", args, 1, "key")
	if err != nil {
		return interpreter.Null(), err
	}
	value, err := takeStringArg("httpd.setRequestValue", args, 2, "value")
	if err != nil {
		return interpreter.Null(), err
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.scratch == nil {
		rs.scratch = map[string]string{}
	}
	rs.scratch[key] = value
	return interpreter.Null(), nil
}

// requestValueFn reads a note set by setRequestValueFn, or "" if none. The
// empty string doubles as "absent" - callers memoizing a non-empty value (a
// token, an id) treat "" as "not computed yet", which is all `web.csrfToken`
// needs; a caller wanting to store a legitimately-empty value should record a
// separate presence flag.
func requestValueFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("httpd.requestValue expects 2 arguments (httpd.Request, key), got %d", len(args))
	}
	rs, err := reqField("httpd.requestValue", args)
	if err != nil {
		return interpreter.Null(), err
	}
	key, err := takeStringArg("httpd.requestValue", args, 1, "key")
	if err != nil {
		return interpreter.Null(), err
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return interpreter.StringVal(rs.scratch[key]), nil
}

func respondFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 3 {
		return interpreter.Null(), fmt.Errorf("httpd.respond expects 3 arguments (httpd.Request, status, body), got %d", len(args))
	}
	rs, err := reqField("httpd.respond", args)
	if err != nil {
		return interpreter.Null(), err
	}
	status, err := takeIntArg("httpd.respond", args, 1, "status")
	if err != nil {
		return interpreter.Null(), err
	}
	// A final response needs a final status. net/http's WriteHeader panics
	// outside [100, 999], and a 1xx is informational: 101 would claim a
	// protocol switch that never happens, and any other 1xx is followed by an
	// implicit 200. Reject them at the boundary as a catchable error.
	if status < 200 || status > 999 {
		return interpreter.Null(), fmt.Errorf("httpd.respond: status %d out of range [200, 999] (a 1xx is not a final response)", status)
	}
	body, err := takeBodyArg("httpd.respond", args[2])
	if err != nil {
		return interpreter.Null(), err
	}
	rs.mu.Lock()
	if rs.responded {
		err := answeredErr("httpd.respond", rs)
		rs.mu.Unlock()
		return interpreter.Null(), err
	}
	if err := checkContentLength(rs, int(status), body); err != nil {
		rs.mu.Unlock()
		return interpreter.Null(), err
	}
	rs.responded = true
	rs.status = int(status)
	rs.respBody = body
	rs.mu.Unlock()
	close(rs.done)
	return interpreter.Null(), nil
}

// checkContentLength refuses a Content-Length the program set that disagrees
// with the body it responds with: the client would wait for bytes that never
// come, or read the excess as the next response. A HEAD answer and a status
// without a body (1xx, 204, 304) may declare the length a GET would get. The
// caller holds rs.mu.
func checkContentLength(rs *reqState, status int, body []byte) error {
	if rs.r.Method == http.MethodHead || status == http.StatusNoContent || status == http.StatusNotModified {
		return nil
	}
	for _, h := range rs.respHeaders {
		if strings.EqualFold(h.key, "Content-Length") && strings.TrimSpace(h.value) != fmt.Sprint(len(body)) {
			return fmt.Errorf("httpd.respond: the Content-Length header says %q, but the body is %d bytes", h.value, len(body))
		}
	}
	return nil
}

// etagMatches reports whether an If-None-Match header value matches the tag,
// per RFC 7232: "*" matches any current representation, the value is a comma
// list, and a weak-validator prefix (W/, which a cache or a gzip proxy may add)
// is stripped before comparing - so a 304 still fires behind a proxy that
// weakened the tag. quoted is the `"tag"` form; tag is the bare form (a lenient
// fallback for a client that sends the tag unquoted).
func etagMatches(inm, quoted, tag string) bool {
	trimmed := strings.TrimSpace(inm)
	if trimmed == "" {
		return false
	}
	if trimmed == "*" {
		return true
	}
	for _, part := range strings.Split(trimmed, ",") {
		cand := strings.TrimSpace(part)
		if strings.HasPrefix(cand, "W/") {
			cand = strings.TrimSpace(cand[2:])
		}
		if cand == quoted || cand == tag {
			return true
		}
	}
	return false
}

// validEtag reports whether tag can sit inside an entity-tag's quotes (RFC 9110
// etagc: any byte from 0x21 up except `"` and DEL).
func validEtag(tag string) bool {
	for i := 0; i < len(tag); i++ {
		if c := tag[i]; c <= 0x20 || c == '"' || c == 0x7f {
			return false
		}
	}
	return true
}

// etagFn sets an ETag validator and honours a conditional GET at the engine
// level, so a bare-httpd app gets the same conditional-request handling the
// `web` module exposes without re-parsing If-None-Match itself. It sets the
// `ETag` response header to the quoted tag and, when the request's
// If-None-Match matches, claims the response as 304 Not Modified and returns
// true (the handler should then stop); otherwise it returns false so the
// handler sends the full body. The ETag header is applied to both the 200 and
// the 304 (RFC 7232 wants the validator on a 304). `tag` is the app's choice of
// validator (a content hash, a row version, an mtime), so the engine hashes
// nothing.
func etagFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("httpd.etag expects 2 arguments (httpd.Request, tag), got %d", len(args))
	}
	rs, err := reqField("httpd.etag", args)
	if err != nil {
		return interpreter.Null(), err
	}
	tag, err := takeStringArg("httpd.etag", args, 1, "tag")
	if err != nil {
		return interpreter.Null(), err
	}
	if !validEtag(tag) {
		return interpreter.Null(), fmt.Errorf("httpd.etag: invalid tag %q (no quote, space or control character)", tag)
	}
	quoted := "\"" + tag + "\""
	inm := rs.r.Header.Get("If-None-Match")
	rs.mu.Lock()
	if rs.responded {
		err := answeredErr("httpd.etag", rs)
		rs.mu.Unlock()
		return interpreter.Null(), err
	}
	// Set the validator now, so it is present on whichever response follows.
	rs.respHeaders = append(rs.respHeaders, respHeader{key: "ETag", value: quoted})
	if etagMatches(inm, quoted, tag) {
		// A match means "not modified" only for a read. For a write (a PUT
		// with If-None-Match: * to create only) it is a failed precondition,
		// RFC 9110 13.1.2.
		rs.responded = true
		rs.status = http.StatusNotModified
		if rs.r.Method != http.MethodGet && rs.r.Method != http.MethodHead {
			rs.status = http.StatusPreconditionFailed
		}
		rs.respBody = nil
		rs.mu.Unlock()
		close(rs.done)
		return interpreter.BoolVal(true), nil
	}
	rs.mu.Unlock()
	return interpreter.BoolVal(false), nil
}

func serveFileFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("httpd.serveFile expects 2 arguments (httpd.Request, path), got %d", len(args))
	}
	rs, err := reqField("httpd.serveFile", args)
	if err != nil {
		return interpreter.Null(), err
	}
	p, err := takeStringArg("httpd.serveFile", args, 1, "path")
	if err != nil {
		return interpreter.Null(), err
	}
	if unlistedDir(rs, p) {
		return answerWithStatus(rs, http.StatusNotFound, "not found")
	}
	return answerWithFileEtag(rs, p, rs.srv != nil && rs.srv.etag)
}

func serveDirFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	rs, root, err := serveDirArgs("httpd.serveDir", args)
	if err != nil {
		return interpreter.Null(), err
	}
	full, ok, v, err := resolveDirPath(rs, root)
	if !ok {
		return v, err
	}
	return answerWithDirFile(rs, root, full, rs.srv != nil && rs.srv.etag)
}

// serveDirArgs validates the (httpd.Request, root) arguments shared by serveDir
// and serveDirEtag.
func serveDirArgs(fnName string, args []Value) (*reqState, string, error) {
	if len(args) != 2 {
		return nil, "", fmt.Errorf("%s expects 2 arguments (httpd.Request, root), got %d", fnName, len(args))
	}
	rs, err := reqField(fnName, args)
	if err != nil {
		return nil, "", err
	}
	root, err := takeStringArg(fnName, args, 1, "root")
	if err != nil {
		return nil, "", err
	}
	return rs, root, nil
}

// resolveDirPath applies serveDir's traversal guards to the request path under
// root and returns the resolved on-disk path. On a rejected path it answers the
// request (400 for a backslash, 404 for an escape) and returns ok=false with
// that answer's (value, error). Shared by serveDir and serveDirEtag.
func resolveDirPath(rs *reqState, root string) (string, bool, Value, error) {
	// A backslash never appears in a well-formed URL path. path.Clean treats only
	// '/' as a separator, so "/..\\..\\x" survives it intact - but on Windows
	// filepath.Join *does* split on '\\' and would resolve the ".." above root.
	// Reject the backslash outright rather than rely on the host separator.
	if strings.ContainsRune(rs.r.URL.Path, '\\') {
		v, err := answerWithStatus(rs, http.StatusBadRequest, "bad request")
		return "", false, v, err
	}
	// path.Clean on a rooted path collapses any ".." so the request cannot
	// escape root; then map slashes to the host separator under root.
	clean := path.Clean("/" + rs.r.URL.Path)
	full := filepath.Join(root, filepath.FromSlash(clean))
	// Defence in depth: re-verify the joined path is still under root on the host
	// filesystem before serving it.
	if rel, rerr := filepath.Rel(root, full); rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		v, err := answerWithStatus(rs, http.StatusNotFound, "not found")
		return "", false, v, err
	}
	// Dotfiles (`.env`, `.git/`, `.htpasswd`) are configuration and secrets, not
	// content: a path with a segment starting with `.` is not found. The one
	// exception is `.well-known/` (RFC 8615), which ACME challenges and other
	// discovery files live under.
	for _, seg := range strings.Split(clean, "/") {
		if strings.HasPrefix(seg, ".") && seg != ".well-known" {
			v, err := answerWithStatus(rs, http.StatusNotFound, "not found")
			return "", false, v, err
		}
	}
	if unlistedDir(rs, full) {
		v, err := answerWithStatus(rs, http.StatusNotFound, "not found")
		return "", false, v, err
	}
	return full, true, interpreter.Null(), nil
}

// hideDotFS serves the directory root for a dirListing server: its listing
// leaves out entries whose name starts with `.`, as serveDir refuses to serve
// them. Names reaching Open come from net/http (".", "./index.html").
type hideDotFS struct{ root string }

func (h hideDotFS) Open(name string) (iofs.File, error) {
	f, err := os.Open(filepath.Join(h.root, filepath.FromSlash(name)))
	if err != nil {
		return nil, err
	}
	return hideDotFile{f}, nil
}

// hideDotFile is an open file of hideDotFS: ReadDir skips dot entries.
type hideDotFile struct{ *os.File }

func (f hideDotFile) ReadDir(n int) ([]iofs.DirEntry, error) {
	var out []iofs.DirEntry
	for {
		ents, err := f.File.ReadDir(n)
		for _, e := range ents {
			if !strings.HasPrefix(e.Name(), ".") {
				out = append(out, e)
			}
		}
		// n <= 0 reads everything in one call; n > 0 reads on until it has
		// an entry to return or the directory is exhausted.
		if n <= 0 || len(out) > 0 || err != nil {
			return out, err
		}
	}
}

// serveNamedFile serves the file the program named. http.ServeFile would
// answer a request URL ending in "/index.html" with a redirect to "./"
// whatever file was named, so a regular file goes through http.ServeContent,
// which looks at nothing in the URL. A directory, or a file that cannot be
// opened, keeps http.ServeFile's handling (its redirect and listing rules,
// 404 / 403).
func serveNamedFile(w http.ResponseWriter, r *http.Request, name string) {
	f, err := os.Open(name)
	if err != nil {
		http.ServeFile(w, r, name)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		http.ServeFile(w, r, name)
		return
	}
	http.ServeContent(w, r, filepath.Base(name), fi.ModTime(), f)
}

// unlistedDir reports whether p is a directory http.ServeFile would list: one
// without an index.html, on a server that did not opt in with
// httpd.Options.dirListing. serveFile and serveDir answer it 404 instead.
func unlistedDir(rs *reqState, p string) bool {
	fi, err := os.Stat(p)
	if err != nil || !fi.IsDir() || (rs.srv != nil && rs.srv.dirListing) {
		return false
	}
	_, err = os.Stat(filepath.Join(p, "index.html"))
	return err != nil
}

func serveFileEtagFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("httpd.serveFileEtag expects 2 arguments (httpd.Request, path), got %d", len(args))
	}
	rs, err := reqField("httpd.serveFileEtag", args)
	if err != nil {
		return interpreter.Null(), err
	}
	p, err := takeStringArg("httpd.serveFileEtag", args, 1, "path")
	if err != nil {
		return interpreter.Null(), err
	}
	if unlistedDir(rs, p) {
		return answerWithStatus(rs, http.StatusNotFound, "not found")
	}
	return answerWithFileEtag(rs, p, true)
}

func serveDirEtagFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	rs, root, err := serveDirArgs("httpd.serveDirEtag", args)
	if err != nil {
		return interpreter.Null(), err
	}
	full, ok, v, err := resolveDirPath(rs, root)
	if !ok {
		return v, err
	}
	return answerWithDirFile(rs, root, full, true)
}

// etagCacheEntry is a file's cached strong validator, tied to the file image it
// was hashed from. A hit is trusted only when both mtime and size still match,
// so an edited file recomputes.
type etagCacheEntry struct {
	mtime int64 // ModTime().UnixNano()
	size  int64
	tag   string // quoted strong ETag, `"<hex sha256>"`
}

// etagCacheMax bounds the digest cache. A wrongly-evicted entry only costs a
// recompute (every hit is revalidated against mtime+size), never correctness.
const etagCacheMax = 4096

var (
	etagCacheMu sync.Mutex
	etagCache   = map[string]etagCacheEntry{}
	// etagHashing holds the digests being computed, so concurrent requests for
	// the same uncached file image wait for one hash instead of each reading
	// the whole file. Guarded by etagCacheMu.
	etagHashing = map[string]*etagFlight{}
)

// etagHashHook, when set, runs before each file digest is computed. Tests use
// it to count and pace hashes; it is nil in a running program.
var etagHashHook func()

// etagFlight is one in-progress digest of a file image; tag is set before done
// is closed ("" when the read failed).
type etagFlight struct {
	mtime, size int64
	done        chan struct{}
	tag         string
}

// contentEtag returns a strong ETag for the file at p, hashing its bytes at most
// once per (path, mtime, size) via etagCache - so a hot file is not re-hashed on
// every request, and concurrent misses share one hash (etagHashing). It returns "" (no error) when p is missing, a directory, or
// unreadable; the caller then serves without a content validator (ServeFile
// still applies Last-Modified and any 404). The tag is the quoted hex SHA-256 of
// the file content, so it is stable across replicas serving identical bytes
// (unlike an mtime, which is per-file-copy).
func contentEtag(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	return fileEtag(f, abs)
}

// fileEtag is contentEtag for an open file, cached under the absolute path abs.
func fileEtag(f *os.File, abs string) string {
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return ""
	}
	mtime, size := info.ModTime().UnixNano(), info.Size()
	etagCacheMu.Lock()
	if e, ok := etagCache[abs]; ok && e.mtime == mtime && e.size == size {
		etagCacheMu.Unlock()
		return e.tag
	}
	if fl, ok := etagHashing[abs]; ok && fl.mtime == mtime && fl.size == size {
		etagCacheMu.Unlock()
		<-fl.done
		return fl.tag
	}
	fl := &etagFlight{mtime: mtime, size: size, done: make(chan struct{})}
	etagHashing[abs] = fl
	etagCacheMu.Unlock()

	// Hash outside the lock so a slow read never stalls another request's lookup.
	if etagHashHook != nil {
		etagHashHook()
	}
	tag := ""
	h := sha256.New()
	if _, err := io.Copy(h, f); err == nil {
		tag = "\"" + hex.EncodeToString(h.Sum(nil)) + "\""
	}

	etagCacheMu.Lock()
	if etagHashing[abs] == fl {
		delete(etagHashing, abs)
	}
	fl.tag = tag
	close(fl.done)
	if tag == "" {
		etagCacheMu.Unlock()
		return ""
	}
	if _, present := etagCache[abs]; !present && len(etagCache) >= etagCacheMax {
		// Bounded map: drop one arbitrary entry before inserting a new key.
		for k := range etagCache {
			delete(etagCache, k)
			break
		}
	}
	etagCache[abs] = etagCacheEntry{mtime: mtime, size: size, tag: tag}
	etagCacheMu.Unlock()
	return tag
}

// answerWithStatus marks a request to be answered with a plain status + body
// from the handler goroutine (the error path for serveDir's traversal guards).
func answerWithStatus(rs *reqState, status int, body string) (Value, error) {
	rs.mu.Lock()
	if rs.responded {
		err := answeredErr("", rs)
		rs.mu.Unlock()
		return interpreter.Null(), err
	}
	rs.responded = true
	rs.status = status
	rs.respBody = []byte(body)
	rs.mu.Unlock()
	close(rs.done)
	return interpreter.Null(), nil
}

// answerWithFileEtag marks a request to be answered by ServeFile from the
// handler goroutine; with etag, plus a content ETag the handler sets before
// ServeFile (so http.ServeContent answers a matching If-None-Match with a 304).
// The digest is computed later, by the handler goroutine.
func answerWithFileEtag(rs *reqState, p string, etag bool) (Value, error) {
	rs.mu.Lock()
	if rs.responded {
		err := answeredErr("", rs)
		rs.mu.Unlock()
		return interpreter.Null(), err
	}
	rs.responded = true
	rs.useServeFile = true
	rs.serveFile = p
	rs.serveEtag = etag
	rs.mu.Unlock()
	close(rs.done)
	return interpreter.Null(), nil
}
